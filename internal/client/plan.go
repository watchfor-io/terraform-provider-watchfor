package client

import (
	"context"
	"net/http"
)

// Plan is the organization's plan with its limits and the current usage.
//
// Limits and Usage are kept as decoded JSON: the set of limits grows with
// the product, and a limit this client does not know must not break it.
// A limit of -1 means unlimited, 0 means the plan does not include the
// feature. Limits is nil when the organization has no plan record.
type Plan struct {
	Name    string         `json:"name"`
	Limits  map[string]any `json:"limits"`
	Usage   map[string]any `json:"usage"`
	AIAgent map[string]any `json:"ai_agent"`
}

// GetPlan reads the organization's plan (GET /plan).
func (c *Client) GetPlan(ctx context.Context) (*Plan, error) {
	var out Plan
	if err := c.do(ctx, request{method: http.MethodGet, path: "/plan", out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}
