package client

import (
	"context"
	"net/http"
	"net/url"
)

// StatusPageComponent is a component of a status page as the API returns
// it. The live status of GET /status-pages/{id} is left out.
type StatusPageComponent struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	// Position is the place in the display order, top first. Positions are
	// not always consecutive, and components created at the same moment can
	// share one until the order is set.
	Position    int64    `json:"position"`
	DisplayMode string   `json:"display_mode"`
	PublicCause string   `json:"public_cause"`
	GameDetails string   `json:"game_details"`
	MonitorIDs  []string `json:"monitor_ids"`
	MonitorTags []string `json:"monitor_tags"`
	// ThirdParty is set when the component mirrors an external service's
	// status page instead of showing monitors.
	ThirdParty *StatusPageThirdParty `json:"third_party"`
}

// StatusPageThirdParty is the external service a component mirrors.
type StatusPageThirdParty struct {
	ServiceSlug string `json:"service_slug"`
	// Components are the parts of the service the component shows; empty
	// means its overall status.
	Components []string `json:"components"`
}

// StatusPageComponentCreate is the body of POST
// /status-pages/{id}/components. Nil fields are omitted and take the
// server's default. A new component is placed last.
type StatusPageComponentCreate struct {
	Name                  string   `json:"name"`
	Description           *string  `json:"description,omitempty"`
	DisplayMode           *string  `json:"displayMode,omitempty"`
	PublicCause           *string  `json:"publicCause,omitempty"`
	GameDetails           *string  `json:"gameDetails,omitempty"`
	MonitorIDs            []string `json:"monitorIds,omitempty"`
	MonitorTags           []string `json:"monitorTags,omitempty"`
	ThirdPartyServiceSlug *string  `json:"thirdPartyServiceSlug,omitempty"`
	ThirdPartyComponents  []string `json:"thirdPartyComponents,omitempty"`
}

// StatusPageComponentUpdate is the body of PATCH
// /status-pages/{id}/components/{componentId}. Zero fields are omitted and
// keep the stored value; lists replace the stored ones.
type StatusPageComponentUpdate struct {
	Name                  Nullable[string]   `json:"name,omitzero"`
	Description           Nullable[string]   `json:"description,omitzero"`
	DisplayMode           Nullable[string]   `json:"displayMode,omitzero"`
	PublicCause           Nullable[string]   `json:"publicCause,omitzero"`
	GameDetails           Nullable[string]   `json:"gameDetails,omitzero"`
	MonitorIDs            Nullable[[]string] `json:"monitorIds,omitzero"`
	MonitorTags           Nullable[[]string] `json:"monitorTags,omitzero"`
	ThirdPartyServiceSlug Nullable[string]   `json:"thirdPartyServiceSlug,omitzero"`
	ThirdPartyComponents  Nullable[[]string] `json:"thirdPartyComponents,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u StatusPageComponentUpdate) IsEmpty() bool {
	return u.Name.IsZero() && u.Description.IsZero() && u.DisplayMode.IsZero() &&
		u.PublicCause.IsZero() && u.GameDetails.IsZero() && u.MonitorIDs.IsZero() &&
		u.MonitorTags.IsZero() && u.ThirdPartyServiceSlug.IsZero() && u.ThirdPartyComponents.IsZero()
}

func statusPageComponentsPath(pageID string) string {
	return statusPagePath(pageID) + "/components"
}

func statusPageComponentPath(pageID, componentID string) string {
	return statusPageComponentsPath(pageID) + "/" + url.PathEscape(componentID)
}

// ListStatusPageComponents returns the components of a page in display
// order. The API returns this list whole.
func (c *Client) ListStatusPageComponents(ctx context.Context, pageID string) ([]StatusPageComponent, error) {
	return listUnpaged[StatusPageComponent](ctx, c, statusPageComponentsPath(pageID))
}

// CreateStatusPageComponent adds a component at the end of a page.
func (c *Client) CreateStatusPageComponent(ctx context.Context, pageID string, in StatusPageComponentCreate, idempotencyKey string) (*StatusPageComponent, error) {
	var out StatusPageComponent
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           statusPageComponentsPath(pageID),
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetStatusPageComponent reads one component. The answer is a 404 when the
// component, or its page, does not exist.
func (c *Client) GetStatusPageComponent(ctx context.Context, pageID, componentID string) (*StatusPageComponent, error) {
	var out StatusPageComponent
	if err := c.do(ctx, request{method: http.MethodGet, path: statusPageComponentPath(pageID, componentID), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateStatusPageComponent applies a partial update and returns the stored
// component.
func (c *Client) UpdateStatusPageComponent(ctx context.Context, pageID, componentID string, in StatusPageComponentUpdate) (*StatusPageComponent, error) {
	var out StatusPageComponent
	if err := c.do(ctx, request{method: http.MethodPatch, path: statusPageComponentPath(pageID, componentID), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteStatusPageComponent removes a component from its page. A component
// that is already gone is not an error.
func (c *Client) DeleteStatusPageComponent(ctx context.Context, pageID, componentID string) error {
	err := c.do(ctx, request{method: http.MethodDelete, path: statusPageComponentPath(pageID, componentID)})
	if IsNotFound(err) {
		return nil
	}
	return err
}

// ReorderStatusPageComponents sets the display order of a page.
// componentIDs must list every component of the page exactly once, top
// first; the API refuses anything else. It returns the components in the
// new order.
//
// The call sets absolute positions, so repeating it changes nothing. It
// carries an idempotency key for that reason only: the client retries a
// POST after a 5xx or a transport error only when it has one.
func (c *Client) ReorderStatusPageComponents(ctx context.Context, pageID string, componentIDs []string) ([]StatusPageComponent, error) {
	var out page[StatusPageComponent]
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           statusPageComponentsPath(pageID) + "/reorder",
		body:           map[string][]string{"componentIds": componentIDs},
		idempotencyKey: NewIdempotencyKey(),
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return out.Data, nil
}
