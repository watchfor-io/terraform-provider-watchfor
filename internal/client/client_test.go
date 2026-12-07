package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-log/tflogtest"
	"golang.org/x/time/rate"
)

const testKey = "wf_live_0123456789abcdef0123456789abcdef01234567"

// recorder remembers the sleeps a client asked for instead of sleeping.
type recorder struct {
	mu     sync.Mutex
	sleeps []time.Duration
}

func (r *recorder) sleep(ctx context.Context, d time.Duration) error {
	r.mu.Lock()
	r.sleeps = append(r.sleeps, d)
	r.mu.Unlock()
	return ctx.Err()
}

func (r *recorder) total() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sum time.Duration
	for _, d := range r.sleeps {
		sum += d
	}
	return sum
}

// newTestClient returns a client for an httptest server whose sleeps are
// recorded, not slept. The limiter's clock is frozen, so a block set from a
// Retry-After is "waited out" by exactly one recorded sleep.
// forgetSessionOnCleanup drops c's session from the process-wide map when
// the test ends. httptest reuses ports: a later test on the same address
// must not inherit this one's identity, limiter or bulk support.
func forgetSessionOnCleanup(t *testing.T, c *Client) {
	t.Helper()
	t.Cleanup(func() {
		sessionsMu.Lock()
		defer sessionsMu.Unlock()
		for k, s := range sessions {
			if s == c.session {
				delete(sessions, k)
			}
		}
	})
}

func newTestClient(t *testing.T, handler http.HandlerFunc) (*Client, *recorder) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", APIKey: testKey, UserAgent: "terraform-provider-watchfor/test terraform/1.2.3"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	forgetSessionOnCleanup(t, c)
	rec := &recorder{}
	c.sleep = rec.sleep
	c.backoff = func(retry int) time.Duration { return time.Duration(retry) * time.Second }

	now := time.Now()
	var mu sync.Mutex
	c.session.limiter.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	c.session.limiter.sleep = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
		return rec.sleep(ctx, d)
	}
	return c, rec
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func TestParseBaseURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in      string
		want    string
		wantErr string
	}{
		{in: "https://watchfor.io/api/v1", want: "https://watchfor.io/api/v1"},
		{in: "https://watchfor.io/api/v1/", want: "https://watchfor.io/api/v1"},
		{in: " https://example.test/api/v1 ", want: "https://example.test/api/v1"},
		{in: "http://localhost:3000/api/v1", want: "http://localhost:3000/api/v1"},
		{in: "http://127.0.0.1:8080/api/v1", want: "http://127.0.0.1:8080/api/v1"},
		{in: "http://[::1]:8080/api/v1", want: "http://[::1]:8080/api/v1"},
		{in: "http://watchfor.io/api/v1", wantErr: "must use https"},
		{in: "http://localhost.example.com/api/v1", wantErr: "must use https"},
		{in: "ftp://watchfor.io/api/v1", wantErr: "must use https"},
		{in: "watchfor.io/api/v1", wantErr: "must be absolute"},
		{in: "https://user:pass@watchfor.io/api/v1", wantErr: "credentials"},
		{in: "https://watchfor.io/api/v1?x=1", wantErr: "query string"},
		{in: "https://watchfor.io/api/v1#frag", wantErr: "query string"},
		{in: "://bad", wantErr: "not a valid URL"},
	}
	for _, tt := range tests {
		got, err := ParseBaseURL(tt.in)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ParseBaseURL(%q) error = %v, want it to contain %q", tt.in, err, tt.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseBaseURL(%q): %v", tt.in, err)
			continue
		}
		if got.String() != tt.want {
			t.Errorf("ParseBaseURL(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestNewRequiresAPIKey(t *testing.T) {
	t.Parallel()
	if _, err := New(Config{APIKey: "  "}); err == nil {
		t.Fatal("New with a blank key succeeded")
	}
}

func TestRequestHeaders(t *testing.T) {
	t.Parallel()
	var got http.Header
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		gotBody, _ = io.ReadAll(r.Body)
		writeJSON(w, http.StatusCreated, map[string]any{"id": "m1"})
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{
		BaseURL:        srv.URL + "/api/v1/",
		APIKey:         testKey,
		OrganizationID: "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11",
		UserAgent:      "terraform-provider-watchfor/0.1.0 terraform/1.17.3",
	})
	if err != nil {
		t.Fatal(err)
	}
	target := "https://example.com"
	if _, err := c.CreateMonitor(context.Background(), MonitorCreate{Name: "n", Type: "http", Target: &target}, "tf-key-1"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"Authorization":           "Bearer " + testKey,
		"User-Agent":              "terraform-provider-watchfor/0.1.0 terraform/1.17.3",
		"Accept":                  "application/json",
		"Content-Type":            "application/json",
		"X-Watchfor-Organization": "0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11",
		"Idempotency-Key":         "tf-key-1",
	} {
		if got.Get(name) != want {
			t.Errorf("header %s = %q, want %q", name, got.Get(name), want)
		}
	}
	if want := `{"name":"n","type":"http","target":"https://example.com"}`; string(gotBody) != want {
		t.Errorf("body = %s, want %s", gotBody, want)
	}
}

func TestErrorEnvelope(t *testing.T) {
	t.Parallel()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/monitors/bad":
			writeError(w, http.StatusBadRequest, "invalid_request", "config.timeoutSeconds: must be at most 120")
		case "/api/v1/monitors/gone":
			writeError(w, http.StatusNotFound, "not_found", "Monitor not found")
		default:
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "<html>secret proxy page</html>")
		}
	})
	c.maxRetries = 0

	_, err := c.GetMonitor(context.Background(), "bad")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error %v is not an *APIError", err)
	}
	if apiErr.StatusCode != http.StatusBadRequest || apiErr.Code != CodeInvalidRequest || apiErr.Message != "config.timeoutSeconds: must be at most 120" {
		t.Errorf("unexpected APIError: %+v", apiErr)
	}
	if apiErr.Method != http.MethodGet || apiErr.Path != "/monitors/bad" {
		t.Errorf("APIError request = %s %s", apiErr.Method, apiErr.Path)
	}

	_, err = c.GetMonitor(context.Background(), "gone")
	if !IsNotFound(err) {
		t.Errorf("IsNotFound(%v) = false", err)
	}
	if IsConflict(err) {
		t.Errorf("IsConflict(%v) = true", err)
	}

	_, err = c.GetMonitor(context.Background(), "proxy")
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadGateway {
		t.Fatalf("error %v, want a 502 APIError", err)
	}
	if strings.Contains(err.Error(), "secret proxy page") {
		t.Errorf("a non-API response body leaked into the error: %v", err)
	}
}

func TestRetryIdempotentOn5xx(t *testing.T) {
	t.Parallel()
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		var calls atomic.Int32
		c, rec := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) < 3 {
				writeError(w, http.StatusServiceUnavailable, "internal_error", "try again")
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": "m1"})
		})
		if err := c.do(context.Background(), request{method: method, path: "/monitors/m1"}); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		if calls.Load() != 3 {
			t.Errorf("%s: %d attempts, want 3", method, calls.Load())
		}
		if got := rec.total(); got != 3*time.Second {
			t.Errorf("%s: slept %v, want 3s (1s + 2s backoff)", method, got)
		}
	}
}

func TestRetryGivesUp(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeError(w, http.StatusInternalServerError, "internal_error", "boom")
	})
	_, err := c.GetMonitor(context.Background(), "m1")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusInternalServerError {
		t.Fatalf("error = %v, want a 500 APIError", err)
	}
	if calls.Load() != 4 {
		t.Errorf("%d attempts, want 4 (1 + 3 retries)", calls.Load())
	}
}

func TestNoRetryFor501(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeError(w, http.StatusNotImplemented, "not_implemented", "coming soon")
	})
	if _, err := c.GetMonitor(context.Background(), "m1"); err == nil {
		t.Fatal("expected an error")
	}
	if calls.Load() != 1 {
		t.Errorf("%d attempts, want 1", calls.Load())
	}
}

func TestPostWithoutIdempotencyKeyIsNotRetried(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeError(w, http.StatusBadGateway, "internal_error", "upstream")
	})
	err := c.do(context.Background(), request{method: http.MethodPost, path: "/monitors", body: map[string]string{"name": "x"}})
	if err == nil {
		t.Fatal("expected an error")
	}
	if calls.Load() != 1 {
		t.Errorf("a POST without an Idempotency-Key was sent %d times", calls.Load())
	}
}

func TestPostWithIdempotencyKeyIsRetriedWithTheSameKey(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var keys, bodies []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		bodies = append(bodies, string(b))
		n := len(keys)
		mu.Unlock()
		switch n {
		case 1:
			writeError(w, http.StatusBadGateway, "internal_error", "upstream")
		case 2:
			writeError(w, http.StatusConflict, "conflict", "A request with this Idempotency-Key is still in progress — retry shortly")
		default:
			w.Header().Set("Idempotency-Replay", "true")
			writeJSON(w, http.StatusCreated, map[string]any{"id": "m1", "name": "n"})
		}
	})
	key := NewIdempotencyKey()
	m, err := c.CreateMonitor(context.Background(), MonitorCreate{Name: "n", Type: "http"}, key)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "m1" {
		t.Errorf("id = %q", m.ID)
	}
	if len(keys) != 3 {
		t.Fatalf("%d attempts, want 3", len(keys))
	}
	for i := range keys {
		if keys[i] != key {
			t.Errorf("attempt %d used key %q, want %q", i+1, keys[i], key)
		}
		if bodies[i] != bodies[0] {
			t.Errorf("attempt %d sent a different body", i+1)
		}
	}
}

func TestOrdinaryConflictIsNotRetried(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeError(w, http.StatusConflict, "conflict", "This monitor already has a critical rule for that metric")
	})
	_, err := c.CreateAlertRule(context.Background(), "m1", AlertRuleCreate{Name: "r"}, NewIdempotencyKey())
	if !IsConflict(err) {
		t.Fatalf("error = %v, want a conflict", err)
	}
	if calls.Load() != 1 {
		t.Errorf("%d attempts, want 1", calls.Load())
	}
}

// A 409 with Retry-After: another change of the organization holds the
// lock, nothing was written. It is waited out for every method, a POST
// without an idempotency key included.
func TestBusyConflictIsRetriedAfterRetryAfter(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, rec := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "2")
			writeError(w, http.StatusConflict, "conflict", "Another change is being saved right now. Try again in a moment.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": 7, "name": "Primary", "timezone": "UTC", "enabled": true, "layers": []any{}})
	})
	schedule, err := c.UpdateOnCallSchedule(context.Background(), 7, OnCallScheduleUpdate{Name: Value("Primary")}, false)
	if err != nil {
		t.Fatalf("error = %v, want the retried request to succeed", err)
	}
	if schedule.ID != 7 || calls.Load() != 2 {
		t.Errorf("schedule %d after %d attempts, want 7 after 2", schedule.ID, calls.Load())
	}
	if rec.total() != 2*time.Second {
		t.Errorf("waited %s, want the 2s of Retry-After", rec.total())
	}
}

func TestTransportErrorRetried(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			// Drop the connection without an answer.
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "m1"})
	})
	if _, err := c.GetMonitor(context.Background(), "m1"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Errorf("%d attempts, want 2", calls.Load())
	}
}

func TestRateLimitedHonoursRetryAfter(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, rec := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "7")
			w.Header().Set("X-RateLimit-Limit", "60")
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "7")
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Rate limit exceeded — slow down")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": "m1"})
	})
	// A POST without an Idempotency-Key: a 429 was not processed, so it is
	// safe to send again.
	if err := c.do(context.Background(), request{method: http.MethodPost, path: "/monitors", body: map[string]string{"name": "x"}}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Errorf("%d attempts, want 2", calls.Load())
	}
	if got := rec.total(); got != 7*time.Second {
		t.Errorf("waited %v, want the 7s the server asked for", got)
	}
}

// A full window: the API says "retry in a second" again and again while no
// slot is free. The call must outlast it, not give up after a few seconds.
func TestRateLimitedWithShortHintsOutlastsTheWindow(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, rec := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 6 {
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Rate limit exceeded — slow down")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "credential", "scope": "write", "organization": map[string]any{"id": "o1", "name": "Acme"}})
	})
	if _, err := c.Me(context.Background()); err != nil {
		t.Fatalf("GET /me after six 429s: %v", err)
	}
	if calls.Load() != 7 {
		t.Errorf("%d attempts, want 7", calls.Load())
	}
	// 1 + 2 + 4 + 8 + 16 + 30: each wait at least twice the one before.
	if got := rec.total(); got != 61*time.Second {
		t.Errorf("waited %v, want 61s", got)
	}
}

// A key that stays rate limited: the call gives up after about two and a
// half minutes of waiting, with the API's error.
func TestRateLimitedForeverIsAnError(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, rec := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Rate limit exceeded — slow down")
	})
	_, err := c.GetMonitor(context.Background(), "m1")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("error = %v, want a 429 APIError", err)
	}
	// 1 + 2 + 4 + 8 + 16 + 30 + 30 + 30 = 121 s; one more would pass 150 s.
	if got := rec.total(); got != 121*time.Second || calls.Load() != 9 {
		t.Errorf("waited %v in %d attempts, want 121s in 9", got, calls.Load())
	}
}

func TestRateLimitedTooLongIsAnError(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "3600")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Rate limit exceeded — slow down")
	})
	_, err := c.GetMonitor(context.Background(), "m1")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("error = %v, want a 429 APIError", err)
	}
	if apiErr.RetryAfter != time.Hour {
		t.Errorf("RetryAfter = %v, want 1h", apiErr.RetryAfter)
	}
	if calls.Load() != 1 {
		t.Errorf("%d attempts, want 1", calls.Load())
	}
}

func TestExhaustedBudgetHeaderPausesNextRequest(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, rec := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("RateLimit-Limit", "60")
			w.Header().Set("RateLimit-Remaining", "0")
			w.Header().Set("RateLimit-Reset", "12")
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "m1"})
	})
	for range 2 {
		if _, err := c.GetMonitor(context.Background(), "m1"); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec.total(); got != 12*time.Second {
		t.Errorf("waited %v before the second request, want 12s", got)
	}
}

func TestContextCancelledDuringBackoff(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusBadGateway, "internal_error", "upstream")
	})
	c.sleep = func(ctx context.Context, d time.Duration) error {
		cancel()
		return ctx.Err()
	}
	_, err := c.GetMonitor(ctx, "m1")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestContextCancelledBeforeRequest(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.GetMonitor(ctx, "m1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if calls.Load() != 0 {
		t.Errorf("a request was sent on a canceled context")
	}
}

func TestPagination(t *testing.T) {
	t.Parallel()
	var queries []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		switch r.URL.Query().Get("cursor") {
		case "":
			writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]string{{"id": "a"}, {"id": "b"}}, "has_more": true, "next_cursor": "c1"})
		case "c1":
			writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]string{{"id": "c"}}, "has_more": true, "next_cursor": "c2"})
		case "c2":
			writeJSON(w, http.StatusOK, map[string]any{"data": []map[string]string{{"id": "d"}}, "has_more": false, "next_cursor": nil})
		}
	})
	monitors, err := c.ListMonitors(context.Background(), MonitorListOptions{Type: "http", Query: "tf-acc-"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range monitors {
		ids = append(ids, m.ID)
	}
	if got := strings.Join(ids, ","); got != "a,b,c,d" {
		t.Errorf("ids = %s, want a,b,c,d", got)
	}
	want := []string{
		"limit=100&q=tf-acc-&type=http",
		"cursor=c1&limit=100&q=tf-acc-&type=http",
		"cursor=c2&limit=100&q=tf-acc-&type=http",
	}
	if fmt.Sprint(queries) != fmt.Sprint(want) {
		t.Errorf("queries = %v, want %v", queries, want)
	}
}

func TestPaginationWithoutCursorIsAnError(t *testing.T) {
	t.Parallel()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}, "has_more": true})
	})
	if _, err := c.ListMonitors(context.Background(), MonitorListOptions{}); err == nil {
		t.Fatal("expected an error for has_more without next_cursor")
	}
}

func TestMeIsCachedAndReadOnlyKeysFailLocally(t *testing.T) {
	t.Parallel()
	var meCalls, writes atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/me" {
			meCalls.Add(1)
			writeJSON(w, http.StatusOK, map[string]any{
				"object":       "api_key_identity",
				"organization": map[string]string{"id": "org-1", "name": "Acme", "slug": "acme"},
				"scope":        "read",
			})
			return
		}
		if r.Method != http.MethodGet {
			writes.Add(1)
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "m1"})
	})
	ctx := context.Background()
	for range 3 {
		id, err := c.Me(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if id.Scope != ScopeRead || id.Organization.Name != "Acme" {
			t.Errorf("identity = %+v", id)
		}
	}
	if meCalls.Load() != 1 {
		t.Errorf("GET /me was sent %d times, want 1", meCalls.Load())
	}

	if _, err := c.GetMonitor(ctx, "m1"); err != nil {
		t.Errorf("a read with a read-only key failed: %v", err)
	}
	_, err := c.UpdateMonitor(ctx, "m1", MonitorUpdate{Name: Value("x")})
	if !IsReadOnlyKey(err) {
		t.Fatalf("error = %v, want a ReadOnlyKeyError", err)
	}
	if err := c.DeleteMonitor(ctx, "m1"); !IsReadOnlyKey(err) {
		t.Fatalf("error = %v, want a ReadOnlyKeyError", err)
	}
	if writes.Load() != 0 {
		t.Errorf("%d write requests reached the server with a read-only key", writes.Load())
	}
}

func TestMeWithoutOrganization(t *testing.T) {
	t.Parallel()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"organization": nil, "scope": "write"})
	})
	if _, err := c.Me(context.Background()); err == nil {
		t.Fatal("expected an error for an identity without an organization")
	}
}

func TestDeleteTreatsNotFoundAsDone(t *testing.T) {
	t.Parallel()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "Monitor not found")
	})
	if err := c.DeleteMonitor(context.Background(), "m1"); err != nil {
		t.Errorf("DeleteMonitor: %v", err)
	}
	if err := c.DeleteAlertRule(context.Background(), "m1", "r1"); err != nil {
		t.Errorf("DeleteAlertRule: %v", err)
	}
}

func TestPauseAndResume(t *testing.T) {
	t.Parallel()
	var paths []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if r.Header.Get("Idempotency-Key") == "" {
			t.Errorf("%s without an Idempotency-Key", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "m1", "active": strings.HasSuffix(r.URL.Path, "resume")})
	})
	m, err := c.SetMonitorPaused(context.Background(), "m1", true)
	if err != nil || m.Active {
		t.Fatalf("pause: %v, active=%v", err, m != nil && m.Active)
	}
	m, err = c.SetMonitorPaused(context.Background(), "m1", false)
	if err != nil || !m.Active {
		t.Fatalf("resume: %v", err)
	}
	if got := strings.Join(paths, ", "); got != "POST /api/v1/monitors/m1/pause, POST /api/v1/monitors/m1/resume" {
		t.Errorf("paths = %s", got)
	}
}

func TestUpdateBodies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   any
		want string
	}{
		{"empty monitor update", MonitorUpdate{}, `{}`},
		{
			"monitor update with null and removed config key",
			MonitorUpdate{
				Name:        Value("n"),
				Description: Null[string](),
				Tags:        Value([]string{}),
				Config:      map[string]any{"timeoutSeconds": 10, "requestBody": nil},
			},
			`{"name":"n","description":null,"tags":[],"config":{"requestBody":null,"timeoutSeconds":10}}`,
		},
		{"empty rule update", AlertRuleUpdate{}, `{}`},
		{
			"rule update",
			AlertRuleUpdate{Enabled: Value(false), ContactGroupID: Null[string](), Regions: Value([]string{"europe"}), FailureThreshold: Value(int64(2))},
			`{"failureThreshold":2,"contactGroupId":null,"regions":["europe"],"enabled":false}`,
		},
	}
	for _, tt := range tests {
		got, err := json.Marshal(tt.in)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if string(got) != tt.want {
			t.Errorf("%s:\n got %s\nwant %s", tt.name, got, tt.want)
		}
	}
	if !(MonitorUpdate{}).IsEmpty() || (MonitorUpdate{Config: map[string]any{"a": nil}}).IsEmpty() {
		t.Error("MonitorUpdate.IsEmpty is wrong")
	}
	if !(AlertRuleUpdate{}).IsEmpty() || (AlertRuleUpdate{Enabled: Value(false)}).IsEmpty() {
		t.Error("AlertRuleUpdate.IsEmpty is wrong")
	}
}

func TestSecretsNeverLogged(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	ctx := tflogtest.RootLogger(context.Background(), &logs)

	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		// An error message that (wrongly) echoes the credential must still
		// not reach the log.
		writeError(w, http.StatusBadGateway, "internal_error", "upstream rejected "+r.Header.Get("Authorization"))
	})
	c.maxRetries = 1
	_, err := c.UpdateMonitor(ctx, "m1", MonitorUpdate{Config: map[string]any{"authPassword": "hunter2-very-secret"}})
	if err == nil {
		t.Fatal("expected an error")
	}
	// What a resource might log by mistake with the client's masking applied.
	masked := maskSecrets(ctx, testKey)
	tflog.Debug(masked, "configured with "+testKey, map[string]any{"key": testKey, "other": "wf_live_ffffffffffffffffffffffffffffffffffffffff"})

	out := logs.String()
	if out == "" {
		t.Fatal("no log output captured")
	}
	for _, secret := range []string{testKey, "hunter2-very-secret", "wf_live_ffffffff"} {
		if strings.Contains(out, secret) {
			t.Errorf("log output contains %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, `"path":"/monitors/m1"`) {
		t.Errorf("request log line missing:\n%s", out)
	}
}

// The request log says how long each attempt waited for the rate limiter:
// with thousands of resources that wait is most of an apply's duration, and
// nothing else shows it.
func TestRequestLogCarriesLimiterWait(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	ctx := tflogtest.RootLogger(context.Background(), &logs)

	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"data": Monitor{ID: "m1"}})
	})
	// One request at a time, the next one 250 ms later: far more than the
	// first request takes on a busy machine.
	c.session.limiter.bucket = rate.NewLimiter(rate.Every(250*time.Millisecond), 1)
	for range 2 {
		if _, err := c.GetMonitor(ctx, "m1"); err != nil {
			t.Fatalf("GetMonitor: %v", err)
		}
	}

	entries, err := tflogtest.MultilineJSONDecode(&logs)
	if err != nil {
		t.Fatalf("decoding the log: %v", err)
	}
	var waits []float64
	for _, e := range entries {
		if e["@message"] != "WatchFor API request" {
			continue
		}
		w, ok := e["wait_ms"].(float64)
		if !ok {
			t.Fatalf("request log line without a numeric wait_ms: %v", e)
		}
		waits = append(waits, w)
	}
	if len(waits) != 2 {
		t.Fatalf("got %d request log lines, want 2", len(waits))
	}
	if waits[0] > 30 {
		t.Errorf("first request waited %v ms for an idle limiter", waits[0])
	}
	if waits[1] < 150 {
		t.Errorf("second request logged a wait of %v ms, want about 250", waits[1])
	}
}

// Terraform cancels the context of every running operation on the first
// Ctrl-C. A create that has already reached the API is not undone by that;
// if the client dropped the connection, the monitor would exist without a
// place in the state and the next apply would create a second one.
func TestWriteOnTheWireSurvivesCancellation(t *testing.T) {
	t.Parallel()
	onTheWire := make(chan struct{})
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		close(onTheWire)
		// The API is still working on it when the cancellation arrives.
		time.Sleep(150 * time.Millisecond)
		writeJSON(w, http.StatusCreated, Monitor{ID: "m-created"})
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-onTheWire
		cancel()
	}()

	m, err := c.CreateMonitor(ctx, MonitorCreate{Name: "site", Type: "http"}, NewIdempotencyKey())
	if err != nil {
		t.Fatalf("a create that reached the API was reported as failed: %v", err)
	}
	if m.ID != "m-created" {
		t.Errorf("id = %q, want the id the API answered with", m.ID)
	}
	if ctx.Err() == nil {
		t.Fatal("the context was not canceled while the request was on the wire")
	}
}

// A read has nothing to lose: it stops with the context.
func TestReadStopsWithTheContext(t *testing.T) {
	t.Parallel()
	onTheWire := make(chan struct{})
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		close(onTheWire)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-onTheWire
		cancel()
	}()
	start := time.Now()
	if _, err := c.GetMonitorStatus(ctx, "m1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("the read did not stop promptly")
	}
}

// A request that is canceled while it waits for the rate limiter never
// left: the error says so, because "was anything created?" is the first
// question after an interrupted apply.
func TestCancelledWhileWaitingIsReportedAsNotSent(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeJSON(w, http.StatusCreated, Monitor{ID: "m1"})
	})
	c.session.limiter.sleep = sleepContext // really wait, so that the cancellation ends it
	c.session.limiter.block(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	_, err := c.CreateMonitor(ctx, MonitorCreate{Name: "site", Type: "http"}, NewIdempotencyKey())
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "not sent") || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("error does not say that the request was not sent: %v", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to wrap the context's error", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the API received %d requests, want 0", n)
	}
}

func TestIdempotencyKeysAreUnique(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for range 100 {
		k := NewIdempotencyKey()
		if seen[k] || !strings.HasPrefix(k, "tf-") || len(k) != 35 {
			t.Fatalf("bad or repeated idempotency key %q", k)
		}
		seen[k] = true
	}
}

// A redirect is not followed: the API key would go along with it. The error
// names where the server pointed, so that base_url can be corrected.
func TestRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	var followed atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{"organization": map[string]any{"id": "o1"}, "scope": "write"})
	}))
	t.Cleanup(target.Close)
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/api/v1/me", http.StatusMovedPermanently)
	})
	_, err := c.Me(t.Context())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusMovedPermanently || !strings.Contains(apiErr.Message, target.URL+"/api/v1/me") {
		t.Fatalf("err = %v, want a 301 that names the redirect target", err)
	}
	if n := followed.Load(); n != 0 {
		t.Errorf("the redirect was followed %d times", n)
	}
}

// An email address in a query (a member looked up by email) is personal
// data: the request log does not carry it.
func TestRequestLogLeavesOutEmailAddresses(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	ctx := tflogtest.RootLogger(context.Background(), &logs)
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": []any{}})
	})
	if _, err := c.FindMemberByEmail(ctx, "person@example.com"); err != nil && !IsNotFound(err) {
		t.Logf("FindMemberByEmail: %v", err)
	}
	if strings.Contains(logs.String(), "person@example.com") || strings.Contains(logs.String(), "person%40example.com") {
		t.Errorf("the request log contains the email address:\n%s", logs.String())
	}
}
