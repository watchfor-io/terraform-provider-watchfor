package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// HomeStatePaused is the state of a home whose monitoring is paused.
const HomeStatePaused = "paused"

// ErrHomesUnavailable is returned by the homes methods when the API does not
// offer homes to the organization. The API then answers every homes path
// with the 404 of a path that does not exist; that must not be taken for a
// home that was deleted (IsNotFound is false for this error).
var ErrHomesUnavailable = errors.New("the API does not offer homes to this organization")

// Home is a home as the API returns it: one Home Assistant install. Home
// Assistant registers it and owns the list of its checks.
type Home struct {
	ID        string `json:"id"`
	MonitorID string `json:"monitor_id"`
	Platform  string `json:"platform"`
	// InstanceShort is the start of the install's ID, enough to tell two
	// installs apart.
	InstanceShort      string  `json:"instance_short"`
	Name               string  `json:"name"`
	PlatformVersion    *string `json:"platform_version"`
	IntegrationVersion *string `json:"integration_version"`
	State              string  `json:"state"`
	AliveSeconds       int64   `json:"alive_seconds"`
	SilenceSeconds     int64   `json:"silence_seconds"`
	TimeZone           string  `json:"time_zone"`
	// QuietStart and QuietEnd are both nil when the home has no quiet window.
	QuietStart    *string `json:"quiet_start"`
	QuietEnd      *string `json:"quiet_end"`
	DigestTime    string  `json:"digest_time"`
	GoneSeverity  string  `json:"gone_severity"`
	Private       bool    `json:"private"`
	Status        string  `json:"status"`
	LastReportAt  *string `json:"last_report_at"`
	ChecksCount   int64   `json:"checks_count"`
	ProblemsCount int64   `json:"problems_count"`
	DashboardURL  string  `json:"dashboard_url"`
	CreatedAt     string  `json:"created_at"`
}

// Paused reports whether the home's monitoring is paused.
func (h *Home) Paused() bool { return h.State == HomeStatePaused }

// HomeCheck is one check of a home, as Home Assistant registered it.
type HomeCheck struct {
	Key    string  `json:"key"`
	Origin string  `json:"origin"`
	Group  string  `json:"group"`
	Name   string  `json:"name"`
	Status string  `json:"status"`
	Since  *string `json:"since"`
	Paused bool    `json:"paused"`
}

// HomeUpdate is the body of PATCH /homes/{id}. Zero fields are omitted and
// keep the stored value. QuietStart and QuietEnd go together: both a time,
// or both null for no quiet window.
type HomeUpdate struct {
	Name           Nullable[string] `json:"name,omitzero"`
	SilenceSeconds Nullable[int64]  `json:"silence_seconds,omitzero"`
	QuietStart     Nullable[string] `json:"quiet_start,omitzero"`
	QuietEnd       Nullable[string] `json:"quiet_end,omitzero"`
	DigestTime     Nullable[string] `json:"digest_time,omitzero"`
	GoneSeverity   Nullable[string] `json:"gone_severity,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u HomeUpdate) IsEmpty() bool {
	return u.Name.IsZero() && u.SilenceSeconds.IsZero() && u.QuietStart.IsZero() && u.QuietEnd.IsZero() &&
		u.DigestTime.IsZero() && u.GoneSeverity.IsZero()
}

// HomeAlertSetting is who is told about something in a home, how urgently
// and when. A nil field is not set: in an update it keeps the stored value,
// in a check's override it follows the check's row. An empty, non-nil
// ContactGroupIDs tells nobody.
type HomeAlertSetting struct {
	Enabled         *bool    `json:"enabled,omitempty"`
	Urgency         *string  `json:"urgency,omitempty"`
	ContactGroupIDs []string `json:"contact_group_ids,omitzero"`
	QuietHours      *bool    `json:"quiet_hours,omitempty"`
	// GoneSeverity exists in a check's override only.
	GoneSeverity *string `json:"gone_severity,omitempty"`
}

// IsEmpty reports whether no field is set.
func (s HomeAlertSetting) IsEmpty() bool {
	return s.Enabled == nil && s.Urgency == nil && s.ContactGroupIDs == nil && s.QuietHours == nil && s.GoneSeverity == nil
}

// HomeAlertRow is one row of a home's alerting: the setting of a group of
// checks, or of the home being unreachable.
type HomeAlertRow struct {
	RowKey string `json:"row_key"`
	HomeAlertSetting
}

// HomeCheckAlerting is one check in a home's alerting. Override is nil when
// the check follows its row.
type HomeCheckAlerting struct {
	Key      string            `json:"key"`
	Override *HomeAlertSetting `json:"override"`
}

// HomeAlerting is the answer of GET and PATCH /homes/{id}/alerting: every
// row, and every check the home has now.
type HomeAlerting struct {
	Rows   []HomeAlertRow      `json:"rows"`
	Checks []HomeCheckAlerting `json:"checks"`
}

// HomeCheckOverrideUpdate changes the override of one check. Its fields are
// added to the stored override; Clear removes the whole override and goes
// without fields. So one field of an override cannot be removed in one
// request.
type HomeCheckOverrideUpdate struct {
	Key   string `json:"key"`
	Clear bool   `json:"clear,omitempty"`
	HomeAlertSetting
}

// HomeAlertingUpdate is the body of PATCH /homes/{id}/alerting. A row or a
// check may be in it once.
type HomeAlertingUpdate struct {
	Rows      []HomeAlertRow            `json:"rows,omitempty"`
	Overrides []HomeCheckOverrideUpdate `json:"overrides,omitempty"`
}

// IsEmpty reports whether the update changes nothing.
func (u HomeAlertingUpdate) IsEmpty() bool {
	return len(u.Rows) == 0 && len(u.Overrides) == 0
}

func homePath(id string) string {
	return "/homes/" + url.PathEscape(id)
}

// homesError replaces the 404 of a path that does not exist, see
// ErrHomesUnavailable. Every other error is returned as it is.
func homesError(err error) error {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && strings.HasPrefix(apiErr.Message, "Unknown API path") {
		return ErrHomesUnavailable
	}
	return err
}

// ListHomes returns the organization's homes, newest first.
func (c *Client) ListHomes(ctx context.Context) ([]Home, error) {
	homes, err := listAll[Home](ctx, c, "/homes", nil)
	return homes, homesError(err)
}

// GetHome reads one home.
func (c *Client) GetHome(ctx context.Context, id string) (*Home, error) {
	return homesRequest[Home](ctx, c, request{method: http.MethodGet, path: homePath(id)})
}

// UpdateHome applies a partial update of a home's settings and returns the
// stored home.
func (c *Client) UpdateHome(ctx context.Context, id string, in HomeUpdate) (*Home, error) {
	return homesRequest[Home](ctx, c, request{method: http.MethodPatch, path: homePath(id), body: in})
}

// SetHomePaused pauses or resumes a home and returns it. Doing what is
// already done changes nothing, so the request can be repeated.
func (c *Client) SetHomePaused(ctx context.Context, id string, paused bool) (*Home, error) {
	verb := "/resume"
	if paused {
		verb = "/pause"
	}
	return homesRequest[Home](ctx, c, request{
		method: http.MethodPost,
		path:   homePath(id) + verb,
		body: struct {
			Reason string `json:"reason"`
		}{Reason: "user"},
		idempotencyKey: NewIdempotencyKey(),
	})
}

// ListHomeChecks returns the checks a home has now.
func (c *Client) ListHomeChecks(ctx context.Context, id string) ([]HomeCheck, error) {
	out, err := homesRequest[struct {
		Checks []HomeCheck `json:"checks"`
	}](ctx, c, request{method: http.MethodGet, path: homePath(id) + "/checks"})
	if err != nil {
		return nil, err
	}
	return out.Checks, nil
}

// GetHomeAlerting reads who is told about what in a home.
func (c *Client) GetHomeAlerting(ctx context.Context, id string) (*HomeAlerting, error) {
	return homesRequest[HomeAlerting](ctx, c, request{method: http.MethodGet, path: homePath(id) + "/alerting"})
}

// UpdateHomeAlerting applies a partial update and returns the whole
// alerting as stored.
func (c *Client) UpdateHomeAlerting(ctx context.Context, id string, in HomeAlertingUpdate) (*HomeAlerting, error) {
	return homesRequest[HomeAlerting](ctx, c, request{method: http.MethodPatch, path: homePath(id) + "/alerting", body: in})
}

func homesRequest[T any](ctx context.Context, c *Client, req request) (*T, error) {
	var out T
	req.out = &out
	if err := c.do(ctx, req); err != nil {
		return nil, homesError(err)
	}
	return &out, nil
}
