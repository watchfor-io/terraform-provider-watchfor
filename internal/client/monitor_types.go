package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
)

// MonitorTypes reads the monitor type catalog as the API serves it now
// (GET /meta/monitor-types). The provider's own knowledge of the types is
// the snapshot in package catalog, taken when the provider was built; this
// is the live list, for the watchfor_monitor_types data source.
func (c *Client) MonitorTypes(ctx context.Context) (*catalog.Catalog, error) {
	var raw json.RawMessage
	if err := c.do(ctx, request{method: http.MethodGet, path: "/meta/monitor-types", out: &raw}); err != nil {
		return nil, err
	}
	cat, err := catalog.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("GET /meta/monitor-types: %w", err)
	}
	return cat, nil
}
