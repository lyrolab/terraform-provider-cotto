package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	baseURL, token string
	http           *http.Client
	wait           func(context.Context, time.Duration) error
}

func New(endpoint, token string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
		u.RawQuery != "" ||
		u.Fragment != "" ||
		u.ForceQuery {
		return nil, errors.New("use an HTTP or HTTPS endpoint without credentials, query parameters or fragments")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("set api_token or COTTO_API_TOKEN to a non-empty Cotto API token")
	}
	return &Client{
		baseURL: strings.TrimRight(endpoint, "/") + "/api/v1/", token: token,
		http: &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		wait: wait,
	}, nil
}

type APIError struct {
	Status int
	Code   string
}

func (e *APIError) Error() string {
	// Both fields in the API error envelope can contain request data.
	return fmt.Sprintf("Cotto returned HTTP %d.", e.Status)
}

func IsNotFound(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

func IsDeletionDeferred(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == http.StatusConflict && e.Code == "status.check_deletion_deferred"
}

func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func retryDelay(value string, attempt int, now time.Time) time.Duration {
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return max(0, date.Sub(now))
	}
	return time.Second << attempt
}

func (c *Client) Do(ctx context.Context, method, path string, input, output any) error {
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return errors.New("could not encode the Cotto request")
		}
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
		if err != nil {
			return errors.New("could not construct the Cotto request")
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("request to Cotto failed, check the endpoint and network connectivity")
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < 3 {
			_ = resp.Body.Close()
			if err := c.wait(ctx, retryDelay(resp.Header.Get("Retry-After"), attempt, time.Now())); err != nil {
				return err
			}
			continue
		}
		defer func() { _ = resp.Body.Close() }()
		decoder := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			var envelope struct {
				Code    string          `json:"code"`
				Message json.RawMessage `json:"message"`
			}
			_ = decoder.Decode(&envelope)
			return &APIError{Status: resp.StatusCode, Code: envelope.Code}
		}
		if output != nil && decoder.Decode(output) != nil {
			return errors.New("invalid response from Cotto")
		}
		return nil
	}
}
