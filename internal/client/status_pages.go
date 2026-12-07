package client

import (
	"context"
	"net/http"
	"net/url"
)

// StatusPage is a status page as the API returns it. The live fields of
// GET /status-pages/{id} (overall status, component statuses) are left out:
// they are not configuration.
type StatusPage struct {
	ID          string  `json:"id"`
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Public      bool    `json:"public"`
	// PasswordProtected reports whether a visitor password is set. The
	// password itself is never returned.
	PasswordProtected bool `json:"password_protected"`
	// HasLogo reports whether a logo was uploaded, which only the dashboard
	// can do.
	HasLogo              bool   `json:"has_logo"`
	LogoPosition         string `json:"logo_position"`
	AutoPublishIncidents bool   `json:"auto_publish_incidents"`
	DimUntrackedDays     bool   `json:"dim_untracked_days"`
	Theme                string `json:"theme"`
	// URL is the public address of the page, derived from the slug.
	URL            string `json:"url"`
	ComponentCount int64  `json:"component_count"`
	// Components is present on single-page responses only, in display order.
	Components []StatusPageComponent `json:"components"`
	// CreatedAt and UpdatedAt are RFC 3339 timestamps in UTC with
	// milliseconds, kept as the API wrote them.
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// StatusPageCreate is the body of POST /status-pages. Nil fields are omitted
// and take the server's default. Components are created through their own
// endpoint, never inline.
type StatusPageCreate struct {
	Slug                 string  `json:"slug"`
	Name                 string  `json:"name"`
	Description          *string `json:"description,omitempty"`
	IsPublic             *bool   `json:"isPublic,omitempty"`
	Password             *string `json:"password,omitempty"`
	AutoPublishIncidents *bool   `json:"autoPublishIncidents,omitempty"`
	DimUntrackedDays     *bool   `json:"dimUntrackedDays,omitempty"`
	Theme                *string `json:"theme,omitempty"`
	LogoPosition         *string `json:"logoPosition,omitempty"`
}

// StatusPageUpdate is the body of PATCH /status-pages/{id}. Zero fields are
// omitted and keep the stored value. Password: a value sets it, null removes
// it.
type StatusPageUpdate struct {
	Slug                 Nullable[string] `json:"slug,omitzero"`
	Name                 Nullable[string] `json:"name,omitzero"`
	Description          Nullable[string] `json:"description,omitzero"`
	IsPublic             Nullable[bool]   `json:"isPublic,omitzero"`
	Password             Nullable[string] `json:"password,omitzero"`
	AutoPublishIncidents Nullable[bool]   `json:"autoPublishIncidents,omitzero"`
	DimUntrackedDays     Nullable[bool]   `json:"dimUntrackedDays,omitzero"`
	Theme                Nullable[string] `json:"theme,omitzero"`
	LogoPosition         Nullable[string] `json:"logoPosition,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u StatusPageUpdate) IsEmpty() bool {
	return u.Slug.IsZero() && u.Name.IsZero() && u.Description.IsZero() &&
		u.IsPublic.IsZero() && u.Password.IsZero() && u.AutoPublishIncidents.IsZero() &&
		u.DimUntrackedDays.IsZero() && u.Theme.IsZero() && u.LogoPosition.IsZero()
}

func statusPagePath(id string) string {
	return "/status-pages/" + url.PathEscape(id)
}

// ListStatusPages returns every status page of the organization, oldest
// first, without their components. The API returns this list whole. It has
// no filter: a page is found by its slug by looking through the list.
func (c *Client) ListStatusPages(ctx context.Context) ([]StatusPage, error) {
	return listUnpaged[StatusPage](ctx, c, "/status-pages")
}

// CreateStatusPage creates a status page. The slug is unique across all
// organizations: a taken or reserved slug is a 409.
func (c *Client) CreateStatusPage(ctx context.Context, in StatusPageCreate, idempotencyKey string) (*StatusPage, error) {
	var out StatusPage
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           "/status-pages",
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetStatusPage reads one status page with its components in display order.
func (c *Client) GetStatusPage(ctx context.Context, id string) (*StatusPage, error) {
	var out StatusPage
	if err := c.do(ctx, request{method: http.MethodGet, path: statusPagePath(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateStatusPage applies a partial update and returns the stored page.
func (c *Client) UpdateStatusPage(ctx context.Context, id string, in StatusPageUpdate) (*StatusPage, error) {
	var out StatusPage
	if err := c.do(ctx, request{method: http.MethodPatch, path: statusPagePath(id), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteStatusPage deletes a status page with its components and
// announcements. A page that is already gone is not an error.
func (c *Client) DeleteStatusPage(ctx context.Context, id string) error {
	err := c.do(ctx, request{method: http.MethodDelete, path: statusPagePath(id)})
	if IsNotFound(err) {
		return nil
	}
	return err
}
