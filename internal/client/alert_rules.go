package client

import (
	"context"
	"net/http"
	"net/url"
)

// AlertRule is an alert rule as the API returns it.
type AlertRule struct {
	ID                    string             `json:"id"`
	MonitorID             string             `json:"monitor_id"`
	Name                  string             `json:"name"`
	Metric                string             `json:"metric"`
	Operator              string             `json:"operator"`
	Value                 string             `json:"value"`
	Severity              string             `json:"severity"`
	FailureThreshold      int64              `json:"failure_threshold"`
	MinFailedProbes       int64              `json:"min_failed_probes"`
	DurationWindowSeconds int64              `json:"duration_window_seconds"`
	Regions               []string           `json:"regions"`
	Enabled               bool               `json:"enabled"`
	IsSystem              bool               `json:"is_system"`
	ContactGroup          *ContactGroupBrief `json:"contact_group"`

	// Warnings is present on create and update responses only: reasons the
	// saved rule cannot fire as the monitor is set up today.
	Warnings []string `json:"warnings"`
}

// ContactGroupBrief is the id and name of a contact group, as embedded in
// other objects.
type ContactGroupBrief struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AlertRuleCreate is the body of POST /monitors/{id}/alert-rules. A rule is
// always created enabled; switch it off with UpdateAlertRule.
type AlertRuleCreate struct {
	Name             string   `json:"name"`
	Metric           string   `json:"metric"`
	Operator         string   `json:"operator"`
	Value            string   `json:"value"`
	Severity         string   `json:"severity,omitempty"`
	FailureThreshold *int64   `json:"failureThreshold,omitempty"`
	MinFailedProbes  *int64   `json:"minFailedProbes,omitempty"`
	DurationWindow   *int64   `json:"durationWindow,omitempty"`
	ContactGroupID   *string  `json:"contactGroupId,omitempty"`
	Regions          []string `json:"regions,omitempty"`
}

// AlertRuleUpdate is the body of PATCH /monitors/{id}/alert-rules/{ruleId}.
// Zero fields are omitted and keep the stored value.
type AlertRuleUpdate struct {
	Name             Nullable[string]   `json:"name,omitzero"`
	Metric           Nullable[string]   `json:"metric,omitzero"`
	Operator         Nullable[string]   `json:"operator,omitzero"`
	Value            Nullable[string]   `json:"value,omitzero"`
	Severity         Nullable[string]   `json:"severity,omitzero"`
	FailureThreshold Nullable[int64]    `json:"failureThreshold,omitzero"`
	MinFailedProbes  Nullable[int64]    `json:"minFailedProbes,omitzero"`
	DurationWindow   Nullable[int64]    `json:"durationWindow,omitzero"`
	ContactGroupID   Nullable[string]   `json:"contactGroupId,omitzero"`
	Regions          Nullable[[]string] `json:"regions,omitzero"`
	Enabled          Nullable[bool]     `json:"enabled,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u AlertRuleUpdate) IsEmpty() bool {
	return u.Name.IsZero() && u.Metric.IsZero() && u.Operator.IsZero() &&
		u.Value.IsZero() && u.Severity.IsZero() && u.FailureThreshold.IsZero() &&
		u.MinFailedProbes.IsZero() && u.DurationWindow.IsZero() &&
		u.ContactGroupID.IsZero() && u.Regions.IsZero() && u.Enabled.IsZero()
}

func alertRulesPath(monitorID string) string {
	return "/monitors/" + url.PathEscape(monitorID) + "/alert-rules"
}

func alertRulePath(monitorID, ruleID string) string {
	return alertRulesPath(monitorID) + "/" + url.PathEscape(ruleID)
}

// ListAlertRules returns every alert rule of a monitor, system rules
// included. The API returns this list whole.
func (c *Client) ListAlertRules(ctx context.Context, monitorID string) ([]AlertRule, error) {
	if entry, ok := c.bulk.monitor(ctx, monitorID); ok {
		return append([]AlertRule(nil), entry.rules...), nil
	}
	return listUnpaged[AlertRule](ctx, c, alertRulesPath(monitorID))
}

// CreateAlertRule creates an alert rule on a monitor. A monitor has at most
// one rule per metric, severity and region scope: a second one is a 409.
func (c *Client) CreateAlertRule(ctx context.Context, monitorID string, in AlertRuleCreate, idempotencyKey string) (*AlertRule, error) {
	defer c.bulk.writing(monitorID)()
	var out AlertRule
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           alertRulesPath(monitorID),
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetAlertRule reads one alert rule. With bulk reads on, it is answered
// from the rules that came with the monitor (see bulk.go).
func (c *Client) GetAlertRule(ctx context.Context, monitorID, ruleID string) (*AlertRule, error) {
	if entry, ok := c.bulk.monitor(ctx, monitorID); ok {
		for i := range entry.rules {
			if entry.rules[i].ID == ruleID {
				rule := entry.rules[i]
				return &rule, nil
			}
		}
		// The monitor is there and has no such rule.
		return nil, notFound(http.MethodGet, alertRulePath(monitorID, ruleID), "Alert rule")
	}
	var out AlertRule
	if err := c.do(ctx, request{method: http.MethodGet, path: alertRulePath(monitorID, ruleID), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateAlertRule applies a partial update and returns the stored rule.
func (c *Client) UpdateAlertRule(ctx context.Context, monitorID, ruleID string, in AlertRuleUpdate) (*AlertRule, error) {
	defer c.bulk.writing(monitorID)()
	var out AlertRule
	if err := c.do(ctx, request{method: http.MethodPatch, path: alertRulePath(monitorID, ruleID), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteAlertRule deletes an alert rule. A rule that is already gone is not
// an error. System rules cannot be deleted (403); disable them instead.
func (c *Client) DeleteAlertRule(ctx context.Context, monitorID, ruleID string) error {
	defer c.bulk.writing(monitorID)()
	err := c.do(ctx, request{method: http.MethodDelete, path: alertRulePath(monitorID, ruleID)})
	if IsNotFound(err) {
		return nil
	}
	return err
}
