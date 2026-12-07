// The file is not named maintenance_windows.go: Go would build a file with
// that suffix for Windows only.

package client

import (
	"context"
	"net/http"
	"net/url"
)

// Lifecycle states of a maintenance window (MaintenanceWindow.State).
const (
	MaintenanceActive   = "active"
	MaintenanceUpcoming = "upcoming"
	MaintenanceEnded    = "ended"
	MaintenanceDisabled = "disabled"
)

// MaintenanceWindow is a maintenance window as the API returns it.
type MaintenanceWindow struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     *string  `json:"description"`
	MonitorIDs      []string `json:"monitor_ids"`
	MonitorTags     []string `json:"monitor_tags"`
	StartsAt        string   `json:"starts_at"`
	DurationMinutes int64    `json:"duration_minutes"`
	Timezone        string   `json:"timezone"`
	Recurrence      string   `json:"recurrence"`
	RecurrenceUntil *string  `json:"recurrence_until"`
	SuppressAlerts  bool     `json:"suppress_alerts"`
	ExcludeFromSLA  bool     `json:"exclude_from_sla"`
	MarkMaintenance bool     `json:"mark_maintenance"`
	Enabled         bool     `json:"enabled"`
	// AutoPublish and StatusPageIDs are set in the dashboard only.
	AutoPublish   bool     `json:"auto_publish"`
	StatusPageIDs []string `json:"status_page_ids"`
	// CreatedAt is an RFC 3339 timestamp. Sweepers use it; it is not part
	// of the resource.
	CreatedAt string `json:"created_at"`
	// State changes with time (one of the Maintenance… constants). It is
	// what decides how a window is ended; it never goes into resource state.
	State string `json:"state"`
}

// MaintenanceWindowCreate is the body of POST /maintenance-windows. A window
// is always created enabled; switch it off with UpdateMaintenanceWindow.
type MaintenanceWindowCreate struct {
	Name            string   `json:"name"`
	Description     *string  `json:"description,omitempty"`
	StartsAt        string   `json:"startsAt"`
	DurationMinutes int64    `json:"durationMinutes"`
	MonitorIDs      []string `json:"monitorIds,omitempty"`
	MonitorTags     []string `json:"monitorTags,omitempty"`
	Timezone        *string  `json:"timezone,omitempty"`
	Recurrence      *string  `json:"recurrence,omitempty"`
	RecurrenceUntil *string  `json:"recurrenceUntil,omitempty"`
	SuppressAlerts  *bool    `json:"suppressAlerts,omitempty"`
	MarkMaintenance *bool    `json:"markMaintenance,omitempty"`
	ExcludeFromSLA  *bool    `json:"excludeFromSla,omitempty"`
}

// MaintenanceWindowUpdate is the body of PATCH /maintenance-windows/{id}.
// Zero fields are omitted and keep the stored value. The time zone, the
// recurrence and the maintenance badge cannot be changed after creation.
type MaintenanceWindowUpdate struct {
	Name            Nullable[string]   `json:"name,omitzero"`
	Description     Nullable[string]   `json:"description,omitzero"`
	StartsAt        Nullable[string]   `json:"startsAt,omitzero"`
	DurationMinutes Nullable[int64]    `json:"durationMinutes,omitzero"`
	MonitorIDs      Nullable[[]string] `json:"monitorIds,omitzero"`
	MonitorTags     Nullable[[]string] `json:"monitorTags,omitzero"`
	SuppressAlerts  Nullable[bool]     `json:"suppressAlerts,omitzero"`
	ExcludeFromSLA  Nullable[bool]     `json:"excludeFromSla,omitzero"`
	Enabled         Nullable[bool]     `json:"enabled,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u MaintenanceWindowUpdate) IsEmpty() bool {
	return u.Name.IsZero() && u.Description.IsZero() && u.StartsAt.IsZero() &&
		u.DurationMinutes.IsZero() && u.MonitorIDs.IsZero() && u.MonitorTags.IsZero() &&
		u.SuppressAlerts.IsZero() && u.ExcludeFromSLA.IsZero() && u.Enabled.IsZero()
}

func maintenanceWindowPath(id string) string {
	return "/maintenance-windows/" + url.PathEscape(id)
}

// ListMaintenanceWindows returns every maintenance window of the
// organization, latest start first, ended ones included.
func (c *Client) ListMaintenanceWindows(ctx context.Context) ([]MaintenanceWindow, error) {
	return listAll[MaintenanceWindow](ctx, c, "/maintenance-windows", nil)
}

// CreateMaintenanceWindow schedules a window. The plan limits how many
// windows may be upcoming or running at once (403 beyond it).
func (c *Client) CreateMaintenanceWindow(ctx context.Context, in MaintenanceWindowCreate, idempotencyKey string) (*MaintenanceWindow, error) {
	var out MaintenanceWindow
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           "/maintenance-windows",
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetMaintenanceWindow reads one window.
func (c *Client) GetMaintenanceWindow(ctx context.Context, id string) (*MaintenanceWindow, error) {
	var out MaintenanceWindow
	if err := c.do(ctx, request{method: http.MethodGet, path: maintenanceWindowPath(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateMaintenanceWindow applies a partial update and returns the stored
// window.
func (c *Client) UpdateMaintenanceWindow(ctx context.Context, id string, in MaintenanceWindowUpdate) (*MaintenanceWindow, error) {
	var out MaintenanceWindow
	if err := c.do(ctx, request{method: http.MethodPatch, path: maintenanceWindowPath(id), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteMaintenanceWindow deletes a window together with the record of its
// past runs; a running window stops muting alerts at once. A window that is
// already gone is not an error.
func (c *Client) DeleteMaintenanceWindow(ctx context.Context, id string) error {
	err := c.do(ctx, request{method: http.MethodDelete, path: maintenanceWindowPath(id)})
	if IsNotFound(err) {
		return nil
	}
	return err
}

// CompleteMaintenanceWindow ends a running window now and keeps it: alerts
// resume, and the time excluded from uptime stops here instead of at the
// planned end. A recurring window ends only its current run. A window that
// is not running is a 409 (IsConflict) and nothing changes.
func (c *Client) CompleteMaintenanceWindow(ctx context.Context, id string) (*MaintenanceWindow, error) {
	var out MaintenanceWindow
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           maintenanceWindowPath(id) + "/complete",
		idempotencyKey: NewIdempotencyKey(),
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
