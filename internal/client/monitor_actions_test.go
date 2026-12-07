package client

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// A 429 over the plan's budget of immediate checks says when the next check
// is allowed. It is not the request rate limit: it is returned at once, and
// the other requests of the key are not held back.
func TestCheckNowOverBudgetIsNotRetried(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get(headerIdempotencyKey) == "" {
			t.Error("check-now sent without an Idempotency-Key")
		}
		w.Header().Set("Retry-After", "30")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]string{
			"code": "rate_limited", "message": "check-now budget used", "next_allowed_at": "2026-12-06T18:00:00.000Z",
		}})
	})
	_, err := c.CheckNow(t.Context(), "m1", NewIdempotencyKey())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.NextAllowedAt != "2026-12-06T18:00:00.000Z" {
		t.Fatalf("err = %v, want the API error with next_allowed_at", err)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("sent %d requests, want 1", n)
	}
	c.session.limiter.mu.Lock()
	blocked := c.session.limiter.blockedUntil
	c.session.limiter.mu.Unlock()
	if blocked.After(time.Now()) {
		t.Error("a budget refusal paused every request of the key")
	}
}

func TestBulkMonitorsBody(t *testing.T) {
	t.Parallel()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/monitors/bulk" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["action"] != "resume" || len(body["ids"].([]any)) != 2 {
			t.Errorf("body = %v", body)
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "bulk_result", "action": "resume", "succeeded": []string{"a"}, "skipped": []string{"b"}, "checks_queued": []string{"a"}})
	})
	got, err := c.BulkMonitors(t.Context(), BulkResume, []string{"a", "b"}, NewIdempotencyKey())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Succeeded) != 1 || len(got.Skipped) != 1 || len(got.ChecksQueued) != 1 {
		t.Errorf("result = %+v", got)
	}
}

func TestRecentChecksQuery(t *testing.T) {
	t.Parallel()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("hours") != "1" || q.Get("limit") != "5" {
			t.Errorf("query = %v", q)
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": []any{map[string]any{"run_id": "r1", "timestamp": "2026-12-06T17:00:00.000Z", "success": true}}})
	})
	checks, err := c.RecentChecks(t.Context(), "m1", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || checks[0].RunID != "r1" || !checks[0].Success {
		t.Errorf("checks = %+v", checks)
	}
}
