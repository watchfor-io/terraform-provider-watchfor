package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// Operational requests on monitors that the actions send: an immediate
// check, its result, and pausing or resuming many monitors at once.

// CheckNowAck is the answer to POST /monitors/{id}/check-now: the check was
// handed to a probe. Its result arrives later in ListChecks.
type CheckNowAck struct {
	MonitorID string `json:"monitor_id"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

// CheckNow dispatches one immediate check of a monitor. The plan allows a
// number of them per monitor per hour; over that the API answers 429 with
// NextAllowedAt set, which is not retried. 409: no location of the monitor
// can run it right now, nothing was spent.
func (c *Client) CheckNow(ctx context.Context, id, idempotencyKey string) (*CheckNowAck, error) {
	var out CheckNowAck
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           "/monitors/" + url.PathEscape(id) + "/check-now",
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CheckRun is one probe run of a monitor, as GET /monitors/{id}/checks lists it.
type CheckRun struct {
	RunID     string `json:"run_id"`
	Timestamp string `json:"timestamp"`
	// Success means the probe reached the target and got an answer; it says
	// nothing about the answer's content.
	Success      bool    `json:"success"`
	Error        *string `json:"error"`
	DurationMS   float64 `json:"duration_ms"`
	LocationName *string `json:"location_name"`
	StatusCode   *int64  `json:"status_code"`
}

// RecentChecks returns the newest checks of a monitor from the last hour,
// newest first: one page of at most limit (1–100).
func (c *Client) RecentChecks(ctx context.Context, id string, limit int) ([]CheckRun, error) {
	var page struct {
		Data []CheckRun `json:"data"`
	}
	err := c.do(ctx, request{
		method: http.MethodGet,
		path:   "/monitors/" + url.PathEscape(id) + "/checks",
		query:  url.Values{"hours": {"1"}, "limit": {strconv.Itoa(limit)}},
		out:    &page,
	})
	if err != nil {
		return nil, err
	}
	return page.Data, nil
}

// BulkAction is what POST /monitors/bulk does to the monitors.
type BulkAction string

// The bulk actions the provider sends.
const (
	BulkPause  BulkAction = "pause"
	BulkResume BulkAction = "resume"
)

// MaxBulkMonitors is how many IDs one bulk request takes.
const MaxBulkMonitors = 100

// BulkResult is the answer to POST /monitors/bulk.
type BulkResult struct {
	Succeeded []string `json:"succeeded"`
	// Skipped are IDs the organization has no monitor with.
	Skipped []string `json:"skipped"`
	// ChecksQueued (resume) are the monitors that got an immediate check.
	ChecksQueued []string `json:"checks_queued"`
}

// BulkMonitors pauses or resumes up to MaxBulkMonitors monitors in one
// request. Pausing closes the monitors' open incidents. Both are safe to
// repeat; the idempotency key makes a retry replay the first answer.
func (c *Client) BulkMonitors(ctx context.Context, action BulkAction, ids []string, idempotencyKey string) (*BulkResult, error) {
	defer c.bulk.writing(ids...)()
	body := struct {
		Action BulkAction `json:"action"`
		IDs    []string   `json:"ids"`
	}{action, ids}
	var out BulkResult
	err := c.do(ctx, request{method: http.MethodPost, path: "/monitors/bulk", body: body, idempotencyKey: idempotencyKey, out: &out})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
