package client

import (
	"context"
	"errors"
	"net/http"
)

// Identity is what GET /me says about the credential.
type Identity struct {
	Organization *Organization `json:"organization"`
	// Scope is ScopeRead or ScopeWrite.
	Scope string `json:"scope"`
}

// Organization is the organization a credential acts on.
type Organization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// Me identifies the credential (GET /me). The answer is kept for the life of
// the process, so configuring the provider several times costs one request.
// Once it is known that the key is read-only, writes fail locally with a
// ReadOnlyKeyError instead of a round trip that ends in a 403.
func (c *Client) Me(ctx context.Context) (*Identity, error) {
	c.session.mu.Lock()
	cached := c.session.identity
	c.session.mu.Unlock()
	if cached != nil {
		return cached, nil
	}

	var id Identity
	if err := c.do(ctx, request{method: http.MethodGet, path: "/me", out: &id}); err != nil {
		return nil, err
	}
	if id.Organization == nil || id.Organization.ID == "" {
		return nil, errors.New("GET /me: the credential is not attached to an organization")
	}

	c.session.mu.Lock()
	c.session.identity = &id
	c.session.mu.Unlock()
	return &id, nil
}

// knownScope returns the credential's scope when Me has been called, else "".
func (c *Client) knownScope() string {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	if c.session.identity == nil {
		return ""
	}
	return c.session.identity.Scope
}
