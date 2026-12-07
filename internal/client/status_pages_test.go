package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// Posting a timeline entry is the one PATCH that must not be repeated: a
// second request would post a second entry.
func TestPostAnnouncementUpdateIsSentOnce(t *testing.T) {
	t.Parallel()
	var posts, edits atomic.Int32
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, posting := body["status"]; posting {
			posts.Add(1)
		} else {
			edits.Add(1)
		}
		writeError(w, http.StatusBadGateway, CodeInternalError, "upstream failed")
	})

	if _, err := c.PostAnnouncementUpdate(context.Background(), "page", "ann", "All clear.", "resolved"); err == nil {
		t.Fatal("PostAnnouncementUpdate: no error for a 502")
	}
	if got := posts.Load(); got != 1 {
		t.Errorf("the timeline entry was sent %d times, want once", got)
	}

	// An edit of the notice is repeatable and keeps its retries, also
	// after a post was sent through the same client.
	if _, err := c.UpdateAnnouncement(context.Background(), "page", "ann", AnnouncementUpdate{Title: Value("New title")}); err == nil {
		t.Fatal("UpdateAnnouncement: no error for a 502")
	}
	if got := edits.Load(); got != defaultMaxRetries+1 {
		t.Errorf("the edit was sent %d times, want %d", got, defaultMaxRetries+1)
	}
}

// A rate-limited post was not processed, so it is repeated like any other
// request.
func TestPostAnnouncementUpdateWaitsOutRateLimit(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, rec := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "7")
			writeError(w, http.StatusTooManyRequests, CodeRateLimited, "slow down")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": "ann", "status": "resolved"})
	})
	got, err := c.PostAnnouncementUpdate(context.Background(), "page", "ann", "All clear.", "resolved")
	if err != nil {
		t.Fatalf("PostAnnouncementUpdate: %v", err)
	}
	if got.Status != "resolved" || calls.Load() != 2 {
		t.Errorf("status = %q after %d calls, want resolved after 2", got.Status, calls.Load())
	}
	if rec.total() < 7*time.Second {
		t.Errorf("waited %s, want at least the Retry-After of 7s", rec.total())
	}
}

func TestStatusPageRequests(t *testing.T) {
	t.Parallel()
	type seen struct {
		method, path, idempotencyKey string
		body                         string
	}
	var requests []seen
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		requests = append(requests, seen{r.Method, r.URL.Path, r.Header.Get(headerIdempotencyKey), string(raw)})
		switch {
		case r.Method == http.MethodDelete:
			writeError(w, http.StatusNotFound, CodeNotFound, "gone")
		case r.URL.Path == "/api/v1/status-pages/p/components/reorder":
			writeJSON(w, http.StatusOK, map[string]any{"object": "list", "has_more": false, "data": []map[string]any{{"id": "b"}, {"id": "a"}}})
		default:
			writeJSON(w, http.StatusOK, map[string]any{"id": "x"})
		}
	})
	ctx := context.Background()

	// A removed description and password are JSON null; untouched fields
	// are absent.
	if _, err := c.UpdateStatusPage(ctx, "p", StatusPageUpdate{Description: Null[string](), Password: Null[string](), IsPublic: Value(false)}); err != nil {
		t.Fatal(err)
	}
	// A list that is emptied is [], and a service that is no longer
	// mirrored is null.
	if _, err := c.UpdateStatusPageComponent(ctx, "p", "c", StatusPageComponentUpdate{
		MonitorTags:           Value([]string{}),
		ThirdPartyServiceSlug: Null[string](),
	}); err != nil {
		t.Fatal(err)
	}
	ordered, err := c.ReorderStatusPageComponents(ctx, "p", []string{"b", "a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ordered) != 2 || ordered[0].ID != "b" {
		t.Errorf("reorder returned %+v", ordered)
	}
	// Deleting what is already gone is not an error.
	for _, del := range []func() error{
		func() error { return c.DeleteStatusPage(ctx, "p") },
		func() error { return c.DeleteStatusPageComponent(ctx, "p", "c") },
		func() error { return c.DeleteAnnouncement(ctx, "p", "a") },
	} {
		if err := del(); err != nil {
			t.Errorf("delete of a missing object: %v", err)
		}
	}

	want := []seen{
		{http.MethodPatch, "/api/v1/status-pages/p", "", `{"description":null,"isPublic":false,"password":null}`},
		{http.MethodPatch, "/api/v1/status-pages/p/components/c", "", `{"monitorTags":[],"thirdPartyServiceSlug":null}`},
		{http.MethodPost, "/api/v1/status-pages/p/components/reorder", "set", `{"componentIds":["b","a"]}`},
		{http.MethodDelete, "/api/v1/status-pages/p", "", ""},
		{http.MethodDelete, "/api/v1/status-pages/p/components/c", "", ""},
		{http.MethodDelete, "/api/v1/status-pages/p/announcements/a", "", ""},
	}
	if len(requests) != len(want) {
		t.Fatalf("%d requests, want %d: %+v", len(requests), len(want), requests)
	}
	for i, w := range want {
		got := requests[i]
		if got.method != w.method || got.path != w.path || got.body != w.body || (got.idempotencyKey != "") != (w.idempotencyKey != "") {
			t.Errorf("request %d = %+v, want %+v", i, got, w)
		}
	}
}
