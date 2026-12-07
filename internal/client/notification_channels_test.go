package client

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestNotificationChannelBodies(t *testing.T) {
	var bodies []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, r.Method+" "+r.URL.Path+" "+string(raw))
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/notification-channels/8":
			writeError(w, http.StatusNotFound, "not_found", "Notification channel not found.")
		case r.Method == http.MethodDelete:
			writeJSON(w, http.StatusOK, map[string]any{"object": "deleted", "id": "7"})
		case r.URL.Path == "/api/v1/notification-channels/7/test":
			writeJSON(w, http.StatusOK, map[string]any{"object": "notification_channel_test", "channel_id": 7, "severity": "warning", "ok": false, "error": "connection refused"})
		default:
			writeJSON(w, http.StatusOK, map[string]any{
				"id": 7, "name": "Ops", "type": "ntfy", "enabled": true, "is_default": false,
				"severity_filter": []string{"critical"}, "contact_group_ids": []string{},
				"config":   map[string]any{"topic": "ops", "token": "__redacted__", "contact_group_ids": []string{}},
				"warnings": []string{"This channel is not linked to a contact group."},
			})
		}
	})
	ctx := context.Background()

	// Create: unset fields are left to the server; an empty group list is
	// sent as such (it means "no group", not "the default group").
	noGroups := []string{}
	created, err := c.CreateNotificationChannel(ctx, NotificationChannelCreate{Name: "Ops", Type: "ntfy", Config: map[string]string{"topic": "ops"}}, "key-1")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != 7 || len(created.Warnings) != 1 || created.ContactGroupIDs == nil {
		t.Errorf("created = %+v", created)
	}
	if _, err := c.CreateNotificationChannel(ctx, NotificationChannelCreate{Name: "Ops", Type: "email", ContactGroupIDs: &noGroups}, "key-2"); err != nil {
		t.Fatal(err)
	}

	// Update: only what is set; a nil config value is JSON null (remove).
	topic := "ops-2"
	if _, err := c.UpdateNotificationChannel(ctx, 7, NotificationChannelUpdate{
		Config:          map[string]*string{"topic": &topic, "token": nil},
		ContactGroupIDs: Value([]string{}),
		IsDefault:       Value(true),
	}); err != nil {
		t.Fatal(err)
	}

	result, err := c.TestNotificationChannel(ctx, 7, "warning")
	if err != nil {
		t.Fatal(err)
	}
	if result.OK || result.Error == nil || *result.Error != "connection refused" {
		t.Errorf("test result = %+v", result)
	}

	// A channel that is already gone is deleted.
	if err := c.DeleteNotificationChannel(ctx, 7); err != nil {
		t.Errorf("delete: %v", err)
	}
	if err := c.DeleteNotificationChannel(ctx, 8); err != nil {
		t.Errorf("delete of a missing channel: %v", err)
	}

	want := []string{
		`POST /api/v1/notification-channels {"name":"Ops","type":"ntfy","config":{"topic":"ops"}}`,
		`POST /api/v1/notification-channels {"name":"Ops","type":"email","contactGroupIds":[]}`,
		`PATCH /api/v1/notification-channels/7 {"config":{"token":null,"topic":"ops-2"},"contactGroupIds":[],"isDefault":true}`,
		`POST /api/v1/notification-channels/7/test {"severity":"warning"}`,
		`DELETE /api/v1/notification-channels/7 `,
		`DELETE /api/v1/notification-channels/8 `,
	}
	if len(bodies) != len(want) {
		t.Fatalf("requests = %q", bodies)
	}
	for i := range want {
		if bodies[i] != want[i] {
			t.Errorf("request %d:\n got %s\nwant %s", i, bodies[i], want[i])
		}
	}
	if !(NotificationChannelUpdate{}).IsEmpty() || (NotificationChannelUpdate{Enabled: Value(false)}).IsEmpty() {
		t.Error("IsEmpty is wrong")
	}
}
