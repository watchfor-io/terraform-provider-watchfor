package client

import (
	"context"
	"net/http"
	"net/url"
)

// ThirdPartyService is an external service whose public status page a
// status page component can mirror.
type ThirdPartyService struct {
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Category      string `json:"category"`
	StatusPageURL string `json:"status_page_url"`
	// LogoURL is a path on the WatchFor site, not an absolute URL.
	LogoURL string `json:"logo_url"`
	// Components are the component names the service's status page lists.
	// Present on GetThirdPartyService only.
	Components []string `json:"components"`
	// ComponentsError is true when the service's status page could not be
	// read just now; Components is then empty. GetThirdPartyService only.
	ComponentsError bool `json:"components_error"`
}

// ListThirdPartyServices returns the catalog of services, in catalog order,
// without their components. The API returns this list whole.
func (c *Client) ListThirdPartyServices(ctx context.Context) ([]ThirdPartyService, error) {
	return listUnpaged[ThirdPartyService](ctx, c, "/third-party-services")
}

// GetThirdPartyService reads one service with the component names its
// status page lists.
func (c *Client) GetThirdPartyService(ctx context.Context, slug string) (*ThirdPartyService, error) {
	var out ThirdPartyService
	if err := c.do(ctx, request{method: http.MethodGet, path: "/third-party-services/" + url.PathEscape(slug), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}
