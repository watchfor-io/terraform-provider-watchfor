package client

import (
	"context"
	"net/http"
	"net/url"
)

// Contact is a person who can be notified, as the API returns it.
type Contact struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email string  `json:"email"`
	Phone *string `json:"phone"`
	// CreatedAt is an RFC 3339 timestamp. Sweepers use it; it is not part
	// of the resource.
	CreatedAt string `json:"created_at"`
}

// ContactCreate is the body of POST /contacts. Group membership is managed
// on the contact group, never here.
type ContactCreate struct {
	Name  string  `json:"name"`
	Email string  `json:"email"`
	Phone *string `json:"phone,omitempty"`
}

// ContactUpdate is the body of PATCH /contacts/{id}. Zero fields are omitted
// and keep the stored value.
type ContactUpdate struct {
	Name  Nullable[string] `json:"name,omitzero"`
	Email Nullable[string] `json:"email,omitzero"`
	Phone Nullable[string] `json:"phone,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u ContactUpdate) IsEmpty() bool {
	return u.Name.IsZero() && u.Email.IsZero() && u.Phone.IsZero()
}

func contactPath(id string) string {
	return "/contacts/" + url.PathEscape(id)
}

// ListContacts returns every contact of the organization, newest first.
func (c *Client) ListContacts(ctx context.Context) ([]Contact, error) {
	return listAll[Contact](ctx, c, "/contacts", nil)
}

// CreateContact creates a contact. An email address that another contact of
// the organization has, in any letter case, is a 409.
func (c *Client) CreateContact(ctx context.Context, in ContactCreate, idempotencyKey string) (*Contact, error) {
	var out Contact
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           "/contacts",
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetContact reads one contact.
func (c *Client) GetContact(ctx context.Context, id string) (*Contact, error) {
	var out Contact
	if err := c.do(ctx, request{method: http.MethodGet, path: contactPath(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateContact applies a partial update and returns the stored contact.
func (c *Client) UpdateContact(ctx context.Context, id string, in ContactUpdate) (*Contact, error) {
	var out Contact
	if err := c.do(ctx, request{method: http.MethodPatch, path: contactPath(id), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteContact deletes a contact and takes it out of every group. A
// contact that is already gone is not an error.
func (c *Client) DeleteContact(ctx context.Context, id string) error {
	err := c.do(ctx, request{method: http.MethodDelete, path: contactPath(id)})
	if IsNotFound(err) {
		return nil
	}
	return err
}
