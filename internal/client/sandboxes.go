package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// ErrSandboxesUnavailable is returned by the sandbox methods when the API
// does not offer sandboxes. It then answers every path of theirs with the
// 404 of a path that does not exist; that must not be taken for a group or
// a key that was deleted (IsNotFound is false for this error).
var ErrSandboxesUnavailable = errors.New("the API does not offer sandboxes")

// SandboxGroup is a group of sandboxes as the API returns it. The sandboxes
// in it come and go by themselves: the agent in each one reports to the
// group.
type SandboxGroup struct {
	ID string `json:"id"`
	// MonitorID is what the group's alert rules and incidents belong to. It
	// is the group's own ID.
	MonitorID string `json:"monitor_id"`
	Name      string `json:"name"`
	// Provider is where the sandboxes run. It only decides which setup code
	// the dashboard shows, and cannot be changed.
	Provider *string `json:"provider"`
	Paused   bool    `json:"paused"`

	// What the sandboxes report, and what the plan sets. For data sources
	// only.
	Running               int64             `json:"running"`
	TurnedAway            int64             `json:"turned_away"`
	Last24Hours           SandboxDay        `json:"last_24_hours"`
	OpenIncidents         []SandboxIncident `json:"open_incidents"`
	ReportIntervalSeconds int64             `json:"report_interval_seconds"`
	KeepDays              int64             `json:"keep_days"`
	FirstReportAt         *string           `json:"first_report_at"`

	CreatedAt    string `json:"created_at"`
	DashboardURL string `json:"dashboard_url"`
}

// SandboxDay counts the sandboxes of a group over the last 24 hours.
type SandboxDay struct {
	Started     int64 `json:"started"`
	Finished    int64 `json:"finished"`
	Failed      int64 `json:"failed"`
	Stopped     int64 `json:"stopped"`
	OutOfMemory int64 `json:"out_of_memory"`
}

// SandboxIncident is an open incident of a group.
type SandboxIncident struct {
	ID       string  `json:"id"`
	Severity string  `json:"severity"`
	RuleName *string `json:"rule_name"`
}

// SandboxGroupCreate is the body of POST /sandbox-groups. Without a
// provider the API stores "other".
type SandboxGroupCreate struct {
	Name     string  `json:"name"`
	Provider *string `json:"provider,omitempty"`
	Paused   bool    `json:"paused,omitempty"`
	// CreateKey false makes the group without a first key. It is always
	// sent: left out, the API makes one.
	CreateKey bool `json:"create_key"`
}

// SandboxGroupUpdate is the body of PATCH /sandbox-groups/{id}. Zero fields
// are omitted and keep the stored value; an update without any is a 400.
type SandboxGroupUpdate struct {
	Name   Nullable[string] `json:"name,omitzero"`
	Paused Nullable[bool]   `json:"paused,omitzero"`
}

// SandboxKey is a key of a group: the backend that starts the sandboxes
// signs a token for each of them with it.
type SandboxKey struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
	// Key is the key itself. The API returns it once, from the request that
	// makes the key, and stores a hash of it.
	Key *string `json:"key"`
}

func sandboxGroupPath(id string) string {
	return "/sandbox-groups/" + url.PathEscape(id)
}

func sandboxKeysPath(groupID string) string {
	return sandboxGroupPath(groupID) + "/keys"
}

// sandboxesError replaces the 404 of a path that does not exist, see
// ErrSandboxesUnavailable. Every other error is returned as it is.
func sandboxesError(err error) error {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && strings.HasPrefix(apiErr.Message, "Unknown API path") {
		return ErrSandboxesUnavailable
	}
	return err
}

func sandboxesRequest[T any](ctx context.Context, c *Client, req request) (*T, error) {
	var out T
	req.out = &out
	if err := c.do(ctx, req); err != nil {
		return nil, sandboxesError(err)
	}
	return &out, nil
}

// sandboxesDelete sends a DELETE. What is already gone is not an error.
func sandboxesDelete(ctx context.Context, c *Client, path string) error {
	err := sandboxesError(c.do(ctx, request{method: http.MethodDelete, path: path}))
	if IsNotFound(err) {
		return nil
	}
	return err
}

// ListSandboxGroups returns the organization's groups, newest first.
func (c *Client) ListSandboxGroups(ctx context.Context) ([]SandboxGroup, error) {
	groups, err := listAll[SandboxGroup](ctx, c, "/sandbox-groups", nil)
	return groups, sandboxesError(err)
}

// GetSandboxGroup reads one group. Its keys are not part of it.
func (c *Client) GetSandboxGroup(ctx context.Context, id string) (*SandboxGroup, error) {
	return sandboxesRequest[SandboxGroup](ctx, c, request{method: http.MethodGet, path: sandboxGroupPath(id)})
}

// CreateSandboxGroup makes a group with its default alert rules and returns
// it with its first key, which the API always makes along with it. A name
// another group of the organization has, in any letter case, is a 409.
func (c *Client) CreateSandboxGroup(ctx context.Context, in SandboxGroupCreate, idempotencyKey string) (*SandboxGroup, error) {
	return sandboxesRequest[SandboxGroup](ctx, c, request{
		method:         http.MethodPost,
		path:           "/sandbox-groups",
		body:           in,
		idempotencyKey: idempotencyKey,
	})
}

// UpdateSandboxGroup renames a group, pauses or resumes it, and returns the
// stored group.
func (c *Client) UpdateSandboxGroup(ctx context.Context, id string, in SandboxGroupUpdate) (*SandboxGroup, error) {
	return sandboxesRequest[SandboxGroup](ctx, c, request{method: http.MethodPatch, path: sandboxGroupPath(id), body: in})
}

// DeleteSandboxGroup deletes a group with its keys, sandboxes, alert rules,
// incidents and history. A group that is already gone is not an error.
func (c *Client) DeleteSandboxGroup(ctx context.Context, id string) error {
	return sandboxesDelete(ctx, c, sandboxGroupPath(id))
}

// ListSandboxKeys returns the working keys of a group, oldest first, without
// the keys themselves. The API returns this list whole.
func (c *Client) ListSandboxKeys(ctx context.Context, groupID string) ([]SandboxKey, error) {
	keys, err := listUnpaged[SandboxKey](ctx, c, sandboxKeysPath(groupID))
	return keys, sandboxesError(err)
}

// GetSandboxKey reads one working key, without the key itself. A key that
// was revoked, or whose group is gone, is a 404.
func (c *Client) GetSandboxKey(ctx context.Context, groupID, keyID string) (*SandboxKey, error) {
	return sandboxesRequest[SandboxKey](ctx, c, request{
		method: http.MethodGet,
		path:   sandboxKeysPath(groupID) + "/" + url.PathEscape(keyID),
	})
}

// CreateSandboxKey makes a key for a group and returns it with the key
// itself. A group has at most 5 working keys: one more is a 400.
//
// A repeated request is answered without the key itself, which nobody can
// read any more. That key is revoked and another one made.
func (c *Client) CreateSandboxKey(ctx context.Context, groupID, name string) (*SandboxKey, error) {
	for range 2 {
		out, err := sandboxesRequest[SandboxKey](ctx, c, request{
			method: http.MethodPost,
			path:   sandboxKeysPath(groupID),
			body: struct {
				Name string `json:"name"`
			}{Name: name},
			idempotencyKey: NewIdempotencyKey(),
		})
		if err != nil {
			return nil, err
		}
		if out.Key != nil && *out.Key != "" {
			return out, nil
		}
		if err := c.RevokeSandboxKey(ctx, groupID, out.ID); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("POST " + sandboxKeysPath(groupID) + ": the API did not return the new key")
}

// RevokeSandboxKey revokes a key. It and every token it signed stop working
// within half a minute. A key that is already revoked is not an error.
func (c *Client) RevokeSandboxKey(ctx context.Context, groupID, keyID string) error {
	return sandboxesDelete(ctx, c, sandboxKeysPath(groupID)+"/"+url.PathEscape(keyID))
}
