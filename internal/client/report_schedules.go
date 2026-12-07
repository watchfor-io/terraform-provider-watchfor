package client

import (
	"context"
	"net/http"
	"net/url"
)

// Report frequencies. Every organization has exactly one schedule of each.
const (
	ReportWeekly  = "weekly"
	ReportMonthly = "monthly"
)

// ReportSchedule is the schedule of the weekly or the monthly report email.
type ReportSchedule struct {
	Frequency  string   `json:"frequency"`
	Enabled    bool     `json:"enabled"`
	Recipients []string `json:"recipients"`
}

// ReportScheduleUpdate is the body of PATCH /reports/schedules/{frequency}.
// Zero fields are omitted and keep the stored value. At least one field
// must be set.
type ReportScheduleUpdate struct {
	Enabled    Nullable[bool]     `json:"enabled,omitzero"`
	Recipients Nullable[[]string] `json:"recipients,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u ReportScheduleUpdate) IsEmpty() bool {
	return u.Enabled.IsZero() && u.Recipients.IsZero()
}

// ListReportSchedules returns the weekly and the monthly schedule. The API
// always returns both: a schedule nobody has set is off, without recipients.
func (c *Client) ListReportSchedules(ctx context.Context) ([]ReportSchedule, error) {
	return listUnpaged[ReportSchedule](ctx, c, "/reports/schedules")
}

// GetReportSchedule reads the schedule of one frequency. The API has no
// request for a single schedule: this reads both.
func (c *Client) GetReportSchedule(ctx context.Context, frequency string) (*ReportSchedule, error) {
	all, err := c.ListReportSchedules(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Frequency == frequency {
			return &all[i], nil
		}
	}
	return nil, notListed("/reports/schedules", "Report schedule "+frequency)
}

// UpdateReportSchedule changes a schedule and returns it as stored. The API
// refuses to switch a schedule on without recipients (400) and switches it
// off when the last recipient is removed.
func (c *Client) UpdateReportSchedule(ctx context.Context, frequency string, in ReportScheduleUpdate) (*ReportSchedule, error) {
	var out ReportSchedule
	err := c.do(ctx, request{method: http.MethodPatch, path: "/reports/schedules/" + url.PathEscape(frequency), body: in, out: &out})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
