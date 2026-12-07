package client

import (
	"context"
	"net/http"
	"net/url"
)

// ContactGroup is a contact group as the API returns it.
type ContactGroup struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	IsDefault   bool    `json:"is_default"`
	// EscalationPolicyID is the escalation policy that starts when an
	// incident alerts the group; nil when it has none.
	EscalationPolicyID *int64 `json:"escalation_policy_id"`
	MemberCount        int64  `json:"member_count"`
	// CreatedAt is an RFC 3339 timestamp. Sweepers use it; it is not part
	// of the resource.
	CreatedAt string `json:"created_at"`
	// Members comes with a single group (create, get, update), not with the
	// list.
	Members []ContactGroupMember `json:"members"`
}

// ContactGroupMember is a contact as embedded in its group.
type ContactGroupMember struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// MemberIDs returns the IDs of the group's members.
func (g *ContactGroup) MemberIDs() []string {
	ids := make([]string, 0, len(g.Members))
	for _, m := range g.Members {
		ids = append(ids, m.ID)
	}
	return ids
}

// ContactGroupCreate is the body of POST /contact-groups.
type ContactGroupCreate struct {
	Name        string   `json:"name"`
	Description *string  `json:"description,omitempty"`
	ContactIDs  []string `json:"contactIds,omitempty"`
	// EscalationPolicyID nil creates the group without a policy.
	EscalationPolicyID *int64 `json:"escalationPolicyId,omitempty"`
}

// ContactGroupUpdate is the body of PATCH /contact-groups/{id}. Zero fields
// are omitted and keep the stored value; ContactIDs replaces the member
// list.
type ContactGroupUpdate struct {
	Name        Nullable[string]   `json:"name,omitzero"`
	Description Nullable[string]   `json:"description,omitzero"`
	ContactIDs  Nullable[[]string] `json:"contactIds,omitzero"`
	// EscalationPolicyID null detaches the group from its policy.
	EscalationPolicyID Nullable[int64] `json:"escalationPolicyId,omitzero"`
	// IsDefault can only be set to true: the default moves to this group.
	IsDefault Nullable[bool] `json:"isDefault,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u ContactGroupUpdate) IsEmpty() bool {
	return u.Name.IsZero() && u.Description.IsZero() && u.ContactIDs.IsZero() && u.EscalationPolicyID.IsZero() && u.IsDefault.IsZero()
}

func contactGroupPath(id string) string {
	return "/contact-groups/" + url.PathEscape(id)
}

// ListContactGroups returns every contact group of the organization, without
// their members (MemberCount is set).
func (c *Client) ListContactGroups(ctx context.Context) ([]ContactGroup, error) {
	return listAll[ContactGroup](ctx, c, "/contact-groups", nil)
}

// CreateContactGroup creates a contact group. A name another group of the
// organization has is a 409.
func (c *Client) CreateContactGroup(ctx context.Context, in ContactGroupCreate, idempotencyKey string) (*ContactGroup, error) {
	var out ContactGroup
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           "/contact-groups",
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetContactGroup reads one contact group with its members.
func (c *Client) GetContactGroup(ctx context.Context, id string) (*ContactGroup, error) {
	var out ContactGroup
	if err := c.do(ctx, request{method: http.MethodGet, path: contactGroupPath(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateContactGroup applies a partial update and returns the stored group
// with its members.
func (c *Client) UpdateContactGroup(ctx context.Context, id string, in ContactGroupUpdate) (*ContactGroup, error) {
	var out ContactGroup
	if err := c.do(ctx, request{method: http.MethodPatch, path: contactGroupPath(id), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteContactGroup deletes a contact group. The default group is a 409,
// and so is a group that alert rules, monitors or notification channels
// still use, unless force is set: then those references are removed with
// the group. A group that is already gone is not an error.
func (c *Client) DeleteContactGroup(ctx context.Context, id string, force bool) error {
	req := request{method: http.MethodDelete, path: contactGroupPath(id)}
	if force {
		req.query = url.Values{"force": {"true"}}
	}
	err := c.do(ctx, req)
	if IsNotFound(err) {
		return nil
	}
	return err
}
