package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	c, err := New(s.URL+"///", "example-secret")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRateLimit(t *testing.T) {
	var delays []time.Duration
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		b, err := io.ReadAll(r.Body)
		if err != nil || string(b) != `{"name":"example"}` || r.URL.Path != "/api/v1/status/pages" ||
			r.Header.Get("Authorization") != "Bearer example-secret" {
			t.Error("request was not replayed correctly")
		}
		if calls == 1 {
			w.Header().Set("Retry-After", "7")
		}
		if calls < 4 {
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(201)
	})
	c.wait = func(_ context.Context, d time.Duration) error { delays = append(delays, d); return nil }
	if err := c.Do(t.Context(), "POST", "status/pages", map[string]string{"name": "example"}, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(delays, []time.Duration{7 * time.Second, 2 * time.Second, 4 * time.Second}) {
		t.Fatal(delays)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if retryDelay(now.Add(time.Minute).Format(http.TimeFormat), 0, now) != time.Minute ||
		retryDelay("bad", 0, now) != time.Second {
		t.Fatal("incorrect Retry-After handling")
	}
}

func TestRetryLimitAndCancellation(t *testing.T) {
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(429)
	})
	if err := c.Do(t.Context(), "GET", "token", nil, nil); err == nil || calls != 4 {
		t.Fatalf("calls=%d, error=%v", calls, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.wait = func(ctx context.Context, _ time.Duration) error { cancel(); return wait(ctx, time.Hour) }
	if !errors.Is(c.Do(ctx, "GET", "token", nil, nil), context.Canceled) {
		t.Fatal("retry ignored cancellation")
	}
}

func TestErrors(t *testing.T) {
	for _, tc := range []struct {
		status            int
		code              string
		missing, deferred bool
	}{
		{404, "", true, false}, {409, "status.check_deletion_deferred", false, true}, {409, "example-secret", false, false}, {400, "status.check_deletion_deferred", false, false}, {200, "", false, false},
	} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			if tc.status == 200 {
				_, _ = io.WriteString(w, "example-secret")
				return
			}
			_, _ = fmt.Fprintf(
				w,
				`{"statusCode":%d,"code":%q,"message":"example-secret","hookUrl":"https://app.example.test/private"}`,
				tc.status,
				tc.code,
			)
		})
		var out struct{}
		err := c.Do(t.Context(), "GET", "token", nil, &out)
		if err == nil || IsNotFound(err) != tc.missing || IsDeletionDeferred(err) != tc.deferred {
			t.Fatalf("bad error classification for %d", tc.status)
		}
		if strings.Contains(err.Error(), "example-secret") || strings.Contains(err.Error(), "private") {
			t.Fatal("secret in diagnostic")
		}
	}
}

func TestInvalidConfig(t *testing.T) {
	for _, tc := range [][2]string{{"https://app.example.test", "  "}, {"https://example-secret@app.example.test", "token"}, {"", "token"}} {
		if _, err := New(tc[0], tc[1]); err == nil || strings.Contains(err.Error(), "example-secret") {
			t.Fatal("invalid configuration handling")
		}
	}
}
