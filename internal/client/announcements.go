package client

import (
	"context"
	"net/http"
	"net/url"
)

// Announcement is an incident notice on a status page as the API returns
// it.
type Announcement struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
	// Body is the opening message. Later timeline entries do not change it.
	Body string `json:"body"`
	// Status is the current status: the status of the newest timeline entry.
	Status               string   `json:"status"`
	Severity             string   `json:"severity"`
	AffectedComponentIDs []string `json:"affected_component_ids"`
	AffectedMonitorIDs   []string `json:"affected_monitor_ids"`
	// SourceIncidentID is set when WatchFor published the notice itself,
	// from a confirmed incident.
	SourceIncidentID *int64 `json:"source_incident_id"`
	// Updates is the public timeline, oldest first. The first entry is the
	// opening message with the opening status.
	Updates    []AnnouncementUpdateEntry `json:"updates"`
	ResolvedAt *string                   `json:"resolved_at"`
	CreatedAt  string                    `json:"created_at"`
}

// AnnouncementUpdateEntry is one entry of an announcement's timeline.
type AnnouncementUpdateEntry struct {
	ID        string `json:"id"`
	Body      string `json:"body"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

// AnnouncementCreate is the body of POST /status-pages/{id}/announcements.
// Nil fields are omitted and take the server's default.
type AnnouncementCreate struct {
	Title                string   `json:"title"`
	Body                 string   `json:"body"`
	Status               *string  `json:"status,omitempty"`
	Severity             *string  `json:"severity,omitempty"`
	AffectedComponentIDs []string `json:"affectedComponentIds,omitempty"`
	AffectedMonitorIDs   []string `json:"affectedMonitorIds,omitempty"`
}

// AnnouncementUpdate is the body of a PATCH
// /status-pages/{id}/announcements/{announcementId} that edits the notice.
// Zero fields are omitted and keep the stored value; the lists replace the
// stored ones. The timeline is not touched (see PostAnnouncementUpdate).
type AnnouncementUpdate struct {
	Title                Nullable[string]   `json:"title,omitzero"`
	Severity             Nullable[string]   `json:"severity,omitzero"`
	AffectedComponentIDs Nullable[[]string] `json:"affectedComponentIds,omitzero"`
	AffectedMonitorIDs   Nullable[[]string] `json:"affectedMonitorIds,omitzero"`
}

// IsEmpty reports whether the update changes nothing.
func (u AnnouncementUpdate) IsEmpty() bool {
	return u.Title.IsZero() && u.Severity.IsZero() && u.AffectedComponentIDs.IsZero() && u.AffectedMonitorIDs.IsZero()
}

func announcementsPath(pageID string) string {
	return statusPagePath(pageID) + "/announcements"
}

func announcementPath(pageID, announcementID string) string {
	return announcementsPath(pageID) + "/" + url.PathEscape(announcementID)
}

// ListAnnouncements returns the incident notices of a page, newest first,
// removed ones excluded.
func (c *Client) ListAnnouncements(ctx context.Context, pageID string) ([]Announcement, error) {
	return listAll[Announcement](ctx, c, announcementsPath(pageID), nil)
}

// CreateAnnouncement publishes an incident notice on a status page.
func (c *Client) CreateAnnouncement(ctx context.Context, pageID string, in AnnouncementCreate, idempotencyKey string) (*Announcement, error) {
	var out Announcement
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           announcementsPath(pageID),
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetAnnouncement reads one announcement with its timeline. The answer is a
// 404 when the announcement was removed, or its page does not exist.
func (c *Client) GetAnnouncement(ctx context.Context, pageID, announcementID string) (*Announcement, error) {
	var out Announcement
	if err := c.do(ctx, request{method: http.MethodGet, path: announcementPath(pageID, announcementID), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateAnnouncement edits the title, severity and affected components and
// monitors of an announcement and returns the stored announcement.
func (c *Client) UpdateAnnouncement(ctx context.Context, pageID, announcementID string, in AnnouncementUpdate) (*Announcement, error) {
	var out Announcement
	if err := c.do(ctx, request{method: http.MethodPatch, path: announcementPath(pageID, announcementID), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// PostAnnouncementUpdate appends an entry to the public timeline of an
// announcement and moves the announcement to status; "resolved" closes it.
//
// This is the one PATCH of the API that is not safe to repeat: the endpoint
// takes no idempotency key, and a second request posts a second entry. It
// is therefore sent once, without the retries after a 5xx or a transport
// error that every other PATCH gets. After an error the caller cannot know
// whether the entry was posted and must read the announcement before
// trying again.
func (c *Client) PostAnnouncementUpdate(ctx context.Context, pageID, announcementID, body, status string) (*Announcement, error) {
	var out Announcement
	err := c.withoutRetries().do(ctx, request{
		method: http.MethodPatch,
		path:   announcementPath(pageID, announcementID),
		body:   map[string]string{"body": body, "status": status},
		out:    &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteAnnouncement removes an announcement from the public page. A
// removed announcement cannot be read or restored through the API. One that
// is already gone is not an error.
func (c *Client) DeleteAnnouncement(ctx context.Context, pageID, announcementID string) error {
	err := c.do(ctx, request{method: http.MethodDelete, path: announcementPath(pageID, announcementID)})
	if IsNotFound(err) {
		return nil
	}
	return err
}
