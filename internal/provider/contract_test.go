package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

const (
	orgID     = "11111111-1111-4111-8111-111111111111"
	pageID    = "22222222-2222-4222-8222-222222222222"
	serviceID = "33333333-3333-4333-8333-333333333333"
)

type fields = map[string]any

type contract struct {
	mu              sync.Mutex
	t               *testing.T
	rows            map[string]fields
	scopes          []string
	serial, patches int
	deferDelete     bool
	rateLimitToken  bool
}

func newContract(t *testing.T) *contract {
	t.Helper()
	api := &contract{t: t, rows: map[string]fields{}, scopes: []string{"status:read", "status:write"}}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	t.Setenv("COTTO_ENDPOINT", server.URL+"/")
	t.Setenv("COTTO_API_TOKEN", "example-token")
	return api
}

func (a *contract) issue(row fields) string {
	a.serial++
	row["credentialPrefix"] = fmt.Sprintf("example-%d", a.serial)
	path := "check"
	if row["kind"] == "heartbeat" {
		path = "heartbeat"
	}
	return fmt.Sprintf("https://app.example.test/api/hooks/status/%s/example-%d-secret", path, a.serial)
}

func (a *contract) externalRotation() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, row := range a.rows {
		if row["kind"] == "alerts" {
			a.issue(row)
		}
	}
}

func (a *contract) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	send := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != nil {
			if err := json.NewEncoder(w).Encode(body); err != nil {
				a.t.Error(err)
			}
		}
	}
	reject := func() {
		a.t.Errorf("unexpected request to %s %s", r.Method, r.URL.Path)
		send(400, fields{"code": "status.invalid_check", "message": "Invalid request"})
	}
	if r.Header.Get("Authorization") != "Bearer example-token" {
		send(401, nil)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/v1/token" {
		if a.rateLimitToken {
			a.rateLimitToken = false
			w.Header().Set("Retry-After", "0")
			send(429, fields{"statusCode": 429, "message": "Too Many Requests"})
			return
		}
		send(200, fields{"organizationId": orgID, "name": "example", "scopes": a.scopes})
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/status/"), "/")
	if !strings.HasPrefix(r.URL.Path, "/api/v1/status/") ||
		!slices.Contains([]string{"pages", "services", "checks"}, parts[0]) ||
		len(parts) > 3 {
		reject()
		return
	}
	collection := parts[0]
	var row fields
	key := ""
	if len(parts) > 1 {
		if uuid.Validate(parts[1]) != nil {
			reject()
			return
		}
		key = collection + "/" + parts[1]
		row = a.rows[key]
		if row == nil {
			send(404, fields{"statusCode": 404, "message": "Not Found"})
			return
		}
		if len(parts) == 3 {
			if collection != "checks" || parts[2] != "rotate" || r.Method != "POST" || row["kind"] == "http" ||
				r.ContentLength > 0 {
				reject()
				return
			}
			hook := a.issue(row)
			send(200, fields{"id": row["id"], "credentialPrefix": row["credentialPrefix"], "hookUrl": hook})
			return
		}
		switch r.Method {
		case "GET":
			send(200, row)
			return
		case "DELETE":
			if a.deferDelete && collection == "checks" {
				a.deferDelete = false
				send(
					409,
					fields{
						"statusCode": 409,
						"code":       "status.check_deletion_deferred",
						"message":    "Retry after reconciliation.",
					},
				)
				return
			}
			delete(a.rows, key)
			send(204, nil)
			return
		case "PATCH":
			a.patches++
		default:
			reject()
			return
		}
	} else if r.Method != "POST" {
		reject()
		return
	}

	var input fields
	if r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&input) != nil {
		reject()
		return
	}
	create := r.Method == "POST"
	if create {
		id := uuid.NewString()
		key = collection + "/" + id
		row = fields{"id": id}
	}
	allowed := []string{"name", "description"}
	switch collection {
	case "pages":
		allowed = append(allowed, "slug", "published", "showUptimeBars")
		if create {
			maps.Copy(
				row,
				fields{
					"description":    "",
					"published":      false,
					"showUptimeBars": true,
					"state":          "operational",
					"revision":       "1",
					"publicUrl":      nil,
					"services":       []any{},
					"groups":         []any{},
					"notices":        []any{},
				},
			)
		}
	case "services":
		allowed = append(allowed, "manualState")
		if create {
			allowed = append(allowed, "statusPageId")
			maps.Copy(
				row,
				fields{
					"description":      "",
					"manualState":      "operational",
					"state":            "operational",
					"groupId":          nil,
					"boardComponentId": nil,
				},
			)
		}
	case "checks":
		allowed = []string{"enabled", "automationMode"}
		if create {
			allowed = append(allowed, "statusPageId", "kind", "serviceId")
			maps.Copy(
				row,
				fields{
					"enabled":          true,
					"automationMode":   "alert_only",
					"failureThreshold": float64(3),
					"credentialPrefix": nil,
					"name":             nil,
					"serviceId":        nil,
					"target":           nil,
					"intervalSec":      nil,
					"graceSec":         nil,
					"kind":             input["kind"],
				},
			)
		}
		switch row["kind"] {
		case "alerts":
			allowed = append(allowed, "name", "serviceId")
			if input["automationMode"] != nil && input["automationMode"] != "alert_only" {
				reject()
				return
			}
		case "webhook":
			allowed = append(allowed, "failureThreshold")
		case "heartbeat":
			allowed = append(allowed, "failureThreshold", "intervalSec", "graceSec")
			if input["failureThreshold"] != nil && input["failureThreshold"] != float64(1) {
				reject()
				return
			}
			if create {
				row["failureThreshold"] = float64(1)
				row["graceSec"] = float64(0)
			}
		case "http":
			allowed = append(allowed, "failureThreshold", "intervalSec", "target")
			row["graceSec"] = float64(0)
			if target, ok := input["target"].(fields); ok {
				if target["url"] == nil || target["expectedStatuses"] == nil ||
					(target["method"] != "GET" && target["method"] != "HEAD") ||
					(target["method"] == "HEAD" && target["keyword"] != nil) {
					reject()
					return
				}
				for k, v := range target {
					if !slices.Contains(
						[]string{"url", "method", "expectedStatuses", "keyword", "latencyThresholdMs"},
						k,
					) ||
						v == nil {
						reject()
						return
					}
				}
			}
		default:
			reject()
			return
		}
	}
	for k, v := range input {
		if !slices.Contains(allowed, k) || (v == nil && k != "serviceId") {
			reject()
			return
		}
	}
	maps.Copy(row, input)
	if collection != "pages" && row["statusPageId"] == nil {
		reject()
		return
	}
	if collection == "checks" &&
		((row["kind"] == "alerts" && row["name"] == nil) || (row["kind"] != "alerts" && row["serviceId"] == nil) || (row["kind"] == "http" && row["target"] == nil) || ((row["kind"] == "http" || row["kind"] == "heartbeat") && row["intervalSec"] == nil)) {
		reject()
		return
	}
	a.rows[key] = row
	if !create {
		send(200, row)
		return
	}
	result := maps.Clone(row)
	if collection == "checks" {
		result["hookUrl"] = nil
		if row["kind"] != "http" {
			result["hookUrl"] = a.issue(row)
			result["credentialPrefix"] = row["credentialPrefix"]
		}
	}
	send(201, result)
}
