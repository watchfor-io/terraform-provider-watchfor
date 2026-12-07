package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// Monitor is a monitor as the API returns it. Volatile status fields (status,
// last check, incidents) are left out on purpose: they are not configuration.
type Monitor struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Type               string   `json:"type"`
	Target             string   `json:"target"`
	Description        *string  `json:"description"`
	IntervalSeconds    int64    `json:"interval_seconds"`
	Active             bool     `json:"active"`
	SchedulingStrategy string   `json:"scheduling_strategy"`
	Locations          []string `json:"locations"`
	// RequiredCapabilities are the location capabilities the monitor needs,
	// derived by the server from its settings.
	RequiredCapabilities []string `json:"required_capabilities"`
	Tags                 []string `json:"tags"`
	// Config is the type-specific config object with credentials redacted.
	// It stays raw JSON so numbers keep their exact form.
	Config json.RawMessage `json:"config"`
	// PingURL is set on heartbeat monitors only.
	PingURL *string `json:"ping_url"`
	// CreatedAt is an RFC 3339 timestamp in UTC with milliseconds, kept as
	// the API wrote it so that state holds exactly that string.
	CreatedAt string `json:"created_at"`

	// IgnoredConfigKeys and ConfigWarnings are present on create and update
	// responses only: config keys the monitor type does not use (dropped by
	// the server) and non-fatal notes about the saved config.
	IgnoredConfigKeys []string `json:"ignored_config_keys"`
	ConfigWarnings    []string `json:"config_warnings"`
}

// MonitorCreate is the body of POST /monitors. Nil fields are omitted and
// take the server's default.
type MonitorCreate struct {
	Name               string         `json:"name"`
	Type               string         `json:"type"`
	Target             *string        `json:"target,omitempty"`
	Interval           *int64         `json:"interval,omitempty"`
	Locations          []string       `json:"locations,omitempty"`
	SchedulingStrategy *string        `json:"schedulingStrategy,omitempty"`
	Tags               []string       `json:"tags,omitempty"`
	Description        *string        `json:"description,omitempty"`
	Config             map[string]any `json:"config,omitempty"`
	IsPaused           *bool          `json:"isPaused,omitempty"`
}

// MonitorUpdate is the body of PATCH /monitors/{id}. Zero fields are omitted
// (the stored value is kept). Config is merged by the server: a key that maps
// to nil is sent as JSON null and removes the stored key.
type MonitorUpdate struct {
	Name               Nullable[string]   `json:"name,omitzero"`
	Target             Nullable[string]   `json:"target,omitzero"`
	Description        Nullable[string]   `json:"description,omitzero"`
	Interval           Nullable[int64]    `json:"interval,omitzero"`
	SchedulingStrategy Nullable[string]   `json:"schedulingStrategy,omitzero"`
	Locations          Nullable[[]string] `json:"locations,omitzero"`
	Tags               Nullable[[]string] `json:"tags,omitzero"`
	Config             map[string]any     `json:"config,omitempty"`
}

// IsEmpty reports whether the update changes nothing.
func (u MonitorUpdate) IsEmpty() bool {
	return u.Name.IsZero() && u.Target.IsZero() && u.Description.IsZero() &&
		u.Interval.IsZero() && u.SchedulingStrategy.IsZero() &&
		u.Locations.IsZero() && u.Tags.IsZero() && len(u.Config) == 0
}

// CreateMonitor creates a monitor. idempotencyKey must be generated once per
// logical create (NewIdempotencyKey) so that retries cannot create twice.
func (c *Client) CreateMonitor(ctx context.Context, in MonitorCreate, idempotencyKey string) (*Monitor, error) {
	var out Monitor
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           "/monitors",
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	c.bulk.createdMonitor(out.ID)
	return &out, nil
}

// GetMonitor reads one monitor. With bulk reads on, it is answered from a
// batched request where the API supports that (see bulk.go).
func (c *Client) GetMonitor(ctx context.Context, id string) (*Monitor, error) {
	path := "/monitors/" + url.PathEscape(id)
	if entry, ok := c.bulk.monitor(ctx, id); ok {
		// A heartbeat's ping_url is part of state. If the list form of a
		// monitor ever comes without it, read the monitor itself. A
		// monitor already taken (read twice in one command) is read again.
		if m := c.bulk.takeMonitor(entry); m != nil && (m.Type != "heartbeat" || m.PingURL != nil) {
			return m, nil
		}
	}
	var out Monitor
	if err := c.do(ctx, request{method: http.MethodGet, path: path, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateMonitor applies a partial update and returns the stored monitor.
func (c *Client) UpdateMonitor(ctx context.Context, id string, in MonitorUpdate) (*Monitor, error) {
	defer c.bulk.writing(id)()
	var out Monitor
	if err := c.do(ctx, request{method: http.MethodPatch, path: "/monitors/" + url.PathEscape(id), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteMonitor deletes a monitor and everything it owns (alert rules,
// incidents, history). A monitor that is already gone is not an error.
func (c *Client) DeleteMonitor(ctx context.Context, id string) error {
	defer c.bulk.writing(id)()
	err := c.do(ctx, request{method: http.MethodDelete, path: "/monitors/" + url.PathEscape(id)})
	if IsNotFound(err) {
		return nil
	}
	return err
}

// SetMonitorPaused pauses or resumes a monitor. Both calls are idempotent on
// the server: pausing a paused monitor is a no-op.
func (c *Client) SetMonitorPaused(ctx context.Context, id string, paused bool) (*Monitor, error) {
	action := "resume"
	if paused {
		action = "pause"
	}
	defer c.bulk.writing(id)()
	var out Monitor
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           "/monitors/" + url.PathEscape(id) + "/" + action,
		idempotencyKey: NewIdempotencyKey(),
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// MonitorListOptions filters ListMonitors. Empty fields do not filter.
type MonitorListOptions struct {
	// Type is a monitor type id.
	Type string
	// Tag matches monitors carrying the tag.
	Tag string
	// Query is a case-insensitive substring of the name or target.
	Query string
}

// ListMonitors returns every monitor that matches opts, newest first.
func (c *Client) ListMonitors(ctx context.Context, opts MonitorListOptions) ([]Monitor, error) {
	q := url.Values{}
	if opts.Type != "" {
		q.Set("type", opts.Type)
	}
	if opts.Tag != "" {
		q.Set("tag", opts.Tag)
	}
	if opts.Query != "" {
		q.Set("q", opts.Query)
	}
	return listAll[Monitor](ctx, c, "/monitors", q)
}

// ListMonitorStatuses is ListMonitors with each monitor's status. Without
// include=config the listing has no `active`; whether a monitor is paused
// is its status, "paused".
func (c *Client) ListMonitorStatuses(ctx context.Context, opts MonitorListOptions) ([]MonitorStatus, error) {
	q := url.Values{}
	if opts.Type != "" {
		q.Set("type", opts.Type)
	}
	if opts.Tag != "" {
		q.Set("tag", opts.Tag)
	}
	if opts.Query != "" {
		q.Set("q", opts.Query)
	}
	return listAll[MonitorStatus](ctx, c, "/monitors", q)
}

// MonitorStatusPaused is the status of a paused monitor.
const MonitorStatusPaused = "paused"

// MonitorStatus is a monitor with what the API reports about its current
// state. It is what the watchfor_monitor data source reads; the resource
// deliberately does not, because none of it is configuration.
type MonitorStatus struct {
	Monitor

	// Status is up, degraded, down, paused or unknown.
	Status string `json:"status"`
	// StatusReason says why: critical_incident, failed_check, no_data, ok, …
	StatusReason string `json:"status_reason"`
	// StatusSince is when the open incident behind the status started.
	StatusSince *string `json:"status_since"`
	// Maintenance is true while a maintenance window covers the monitor.
	Maintenance bool `json:"maintenance"`
	// AlertsMuted is true while notifications are silenced.
	AlertsMuted      bool    `json:"alerts_muted"`
	AlertsMutedUntil *string `json:"alerts_muted_until"`
	// HasNotificationRoute is false when an incident would notify nobody.
	HasNotificationRoute *bool   `json:"has_notification_route"`
	UpdatedAt            string  `json:"updated_at"`
	LastCheck            *Check  `json:"last_check"`
	NextCheckEstimateAt  *string `json:"next_check_estimate_at"`
}

// Check is the most recent check of a monitor.
type Check struct {
	At         string  `json:"at"`
	Success    bool    `json:"success"`
	DurationMs int64   `json:"duration_ms"`
	Location   string  `json:"location"`
	Error      *string `json:"error"`
	StatusCode *int64  `json:"status_code"`
}

// GetMonitorStatus reads one monitor with its current status. It always
// asks the API: a status from a cache would be of no use.
func (c *Client) GetMonitorStatus(ctx context.Context, id string) (*MonitorStatus, error) {
	var out MonitorStatus
	if err := c.do(ctx, request{method: http.MethodGet, path: "/monitors/" + url.PathEscape(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// FindMonitorsByName returns the monitors whose name is exactly name. The
// API's search matches substrings of the name and of the target; the exact
// match is made here.
func (c *Client) FindMonitorsByName(ctx context.Context, name string) ([]Monitor, error) {
	candidates, err := c.ListMonitors(ctx, MonitorListOptions{Query: name})
	if err != nil {
		return nil, err
	}
	var out []Monitor
	for _, m := range candidates {
		if m.Name == name {
			out = append(out, m)
		}
	}
	return out, nil
}
