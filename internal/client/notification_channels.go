package client

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
)

// NotificationChannel is a notification channel as the API returns it.
// Unlike every other object, a channel's ID is an integer.
type NotificationChannel struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Enabled        bool     `json:"enabled"`
	IsDefault      bool     `json:"is_default"`
	SeverityFilter []string `json:"severity_filter"`
	// Config holds the settings of the channel's type with secrets and
	// delivery addresses masked, plus keys the server derives
	// (contact_group_ids, an email channel's recipients). It stays raw JSON.
	Config json.RawMessage `json:"config"`
	// ContactGroupIDs are the contact groups the channel delivers for.
	ContactGroupIDs []string `json:"contact_group_ids"`
	// CreatedAt is kept as the API wrote it (RFC 3339, UTC).
	CreatedAt string `json:"created_at"`

	// Warnings is present on create and update responses only: the save
	// went through, but the channel needs a second look.
	Warnings []string `json:"warnings"`
}

// NotificationChannelCreate is the body of POST /notification-channels.
// Nil fields are omitted and take the server's default.
type NotificationChannelCreate struct {
	Name   string            `json:"name"`
	Type   string            `json:"type"`
	Config map[string]string `json:"config,omitempty"`
	// ContactGroupIDs: nil = the organization's default group, an empty
	// slice = no group.
	ContactGroupIDs *[]string `json:"contactGroupIds,omitempty"`
	SeverityFilter  []string  `json:"severityFilter,omitempty"`
	Enabled         *bool     `json:"enabled,omitempty"`
}

// NotificationChannelUpdate is the body of PATCH /notification-channels/{id}.
// Zero fields are omitted and keep the stored value. Config is merged by the
// server: a key that maps to nil is sent as JSON null and removes the key.
type NotificationChannelUpdate struct {
	Name            Nullable[string]   `json:"name,omitzero"`
	Config          map[string]*string `json:"config,omitempty"`
	ContactGroupIDs Nullable[[]string] `json:"contactGroupIds,omitzero"`
	SeverityFilter  Nullable[[]string] `json:"severityFilter,omitzero"`
	Enabled         Nullable[bool]     `json:"enabled,omitzero"`
	// IsDefault can only be set to true: the default moves to this channel.
	IsDefault Nullable[bool] `json:"isDefault,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u NotificationChannelUpdate) IsEmpty() bool {
	return u.Name.IsZero() && len(u.Config) == 0 && u.ContactGroupIDs.IsZero() &&
		u.SeverityFilter.IsZero() && u.Enabled.IsZero() && u.IsDefault.IsZero()
}

// NotificationChannelTest is the outcome of a test notification. A delivery
// the provider refused is OK false with the reason: a result, not an error.
type NotificationChannelTest struct {
	ChannelID int64   `json:"channel_id"`
	Severity  string  `json:"severity"`
	OK        bool    `json:"ok"`
	Error     *string `json:"error"`
}

func notificationChannelPath(id int64) string {
	return "/notification-channels/" + strconv.FormatInt(id, 10)
}

// CreateNotificationChannel creates a channel and links it to contact
// groups. A second channel of the same type and name is a 409.
func (c *Client) CreateNotificationChannel(ctx context.Context, in NotificationChannelCreate, idempotencyKey string) (*NotificationChannel, error) {
	var out NotificationChannel
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           "/notification-channels",
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetNotificationChannel reads one channel.
func (c *Client) GetNotificationChannel(ctx context.Context, id int64) (*NotificationChannel, error) {
	var out NotificationChannel
	if err := c.do(ctx, request{method: http.MethodGet, path: notificationChannelPath(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListNotificationChannels returns every channel of the organization,
// newest first.
func (c *Client) ListNotificationChannels(ctx context.Context) ([]NotificationChannel, error) {
	return listAll[NotificationChannel](ctx, c, "/notification-channels", nil)
}

// UpdateNotificationChannel applies a partial update and returns the
// stored channel.
func (c *Client) UpdateNotificationChannel(ctx context.Context, id int64, in NotificationChannelUpdate) (*NotificationChannel, error) {
	var out NotificationChannel
	if err := c.do(ctx, request{method: http.MethodPatch, path: notificationChannelPath(id), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteNotificationChannel deletes a channel and its routes. A channel
// that is already gone is not an error. The organization's default channel
// cannot be deleted (409).
func (c *Client) DeleteNotificationChannel(ctx context.Context, id int64) error {
	err := c.do(ctx, request{method: http.MethodDelete, path: notificationChannelPath(id)})
	if IsNotFound(err) {
		return nil
	}
	return err
}

// TestNotificationChannel sends one test notification through a channel.
// The API allows one test per channel per minute; a second one is a 429
// that the client waits out like any other.
func (c *Client) TestNotificationChannel(ctx context.Context, id int64, severity string) (*NotificationChannelTest, error) {
	var body any
	if severity != "" {
		body = map[string]string{"severity": severity}
	}
	var out NotificationChannelTest
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           notificationChannelPath(id) + "/test",
		body:           body,
		idempotencyKey: NewIdempotencyKey(),
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
