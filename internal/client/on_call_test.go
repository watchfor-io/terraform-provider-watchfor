package client

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestOnCallRequests(t *testing.T) {
	var seen []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		line := r.Method + " " + r.URL.Path
		if r.URL.RawQuery != "" {
			line += "?" + r.URL.RawQuery
		}
		seen = append(seen, line+" "+string(raw))
		switch {
		case r.URL.Path == "/api/v1/members":
			data := []any{}
			if r.URL.Query().Get("email") != "nobody@example.com" {
				data = append(data, map[string]any{"id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1", "name": nil, "email": "ada@example.com", "role": "owner", "reachable": true})
			}
			writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": false})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/on-call/schedules/41":
			writeError(w, http.StatusNotFound, "not_found", "On-call schedule not found.")
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/on-call/schedules/40":
			writeJSON(w, http.StatusOK, map[string]any{"object": "deleted", "id": "40", "warnings": []string{"Was still paged by escalation policy \"Critical\" (id 45)."}})
		case r.Method == http.MethodDelete:
			writeError(w, http.StatusNotFound, "not_found", "Not found.")
		case r.URL.Path == "/api/v1/on-call/schedules/40/overrides":
			writeJSON(w, http.StatusCreated, map[string]any{"id": 44, "schedule_id": 40, "user": map[string]any{"id": "u"}, "from": "2026-12-07T18:00:00.000Z", "until": "2026-12-08T08:00:00.000Z"})
		case r.URL.Path == "/api/v1/on-call/escalation-policies" || r.URL.Path == "/api/v1/on-call/escalation-policies/45":
			writeJSON(w, http.StatusOK, map[string]any{"id": 45, "name": "Critical", "repeat_count": 2, "steps": []any{
				map[string]any{"position": 0, "wait_minutes": 0, "targets": []any{
					map[string]any{"type": "oncall", "schedule_id": 40, "name": nil},
					map[string]any{"type": "user", "user_id": "u", "name": nil, "email": "ada@example.com"},
				}},
			}})
		default:
			writeJSON(w, http.StatusOK, map[string]any{
				"id": 40, "name": "Primary", "timezone": "UTC", "enabled": true,
				"layers":    []any{map[string]any{"id": 41, "rotation": "weekly", "interval_days": 7, "handoff_time": "09:00", "anchor_date": "2026-11-30", "participant_ids": []string{"u"}, "restrictions": nil}},
				"overrides": []any{map[string]any{"id": 44, "schedule_id": 40, "user": map[string]any{"id": "u"}, "from": "2026-12-07T18:00:00.000Z", "until": "2026-12-08T08:00:00.000Z", "active": false}},
			})
		}
	})
	ctx := context.Background()

	// Members.
	if m, err := c.FindMemberByEmail(ctx, "ADA@example.com"); err != nil || m == nil || m.Name != nil || m.Email != "ada@example.com" {
		t.Errorf("FindMemberByEmail = %+v, %v", m, err)
	}
	if m, err := c.FindMemberByEmail(ctx, "nobody@example.com"); err != nil || m != nil {
		t.Errorf("FindMemberByEmail of nobody = %+v, %v; want nil, nil", m, err)
	}

	// Schedules: camelCase in, snake_case out; unset fields are left out.
	interval, handoff, start, end := int64(3), "18:00", "18:00", "08:00"
	if _, err := c.CreateOnCallSchedule(ctx, OnCallScheduleCreate{Name: "Primary", Timezone: "UTC", Layers: []OnCallLayerInput{
		{Rotation: "weekly", AnchorDate: "2026-11-30", Participants: []string{"u"}},
		{Rotation: "custom", IntervalDays: &interval, HandoffTime: &handoff, AnchorDate: "2026-12-01", Participants: []string{"u"},
			Restrictions: &OnCallRestrictionsInput{Start: &start, End: &end, Days: []int64{6, 7}}},
	}}, "key-1"); err != nil {
		t.Fatal(err)
	}
	// force is sent only when asked for.
	if _, err := c.UpdateOnCallSchedule(ctx, 40, OnCallScheduleUpdate{Enabled: Value(false)}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateOnCallSchedule(ctx, 40, OnCallScheduleUpdate{Enabled: Value(false)}, true); err != nil {
		t.Fatal(err)
	}
	if warnings, err := c.DeleteOnCallSchedule(ctx, 40, true); err != nil || len(warnings) != 1 {
		t.Errorf("DeleteOnCallSchedule = %v, %v; want one warning", warnings, err)
	}
	if warnings, err := c.DeleteOnCallSchedule(ctx, 41, false); err != nil || warnings != nil {
		t.Errorf("DeleteOnCallSchedule of a missing schedule = %v, %v", warnings, err)
	}

	// Overrides are read through their schedule.
	if _, err := c.CreateOnCallOverride(ctx, 40, OnCallOverrideCreate{UserID: "u", From: "2026-12-07T20:00:00+02:00", Until: "2026-12-08T10:00:00+02:00"}, "key-2"); err != nil {
		t.Fatal(err)
	}
	if o, err := c.FindOnCallOverride(ctx, 40, 44); err != nil || o == nil || o.From != "2026-12-07T18:00:00.000Z" {
		t.Errorf("FindOnCallOverride = %+v, %v", o, err)
	}
	if o, err := c.FindOnCallOverride(ctx, 40, 99); err != nil || o != nil {
		t.Errorf("FindOnCallOverride of an override that is not listed = %+v, %v; want nil, nil", o, err)
	}
	if err := c.DeleteOnCallOverride(ctx, 40, 99); err != nil {
		t.Errorf("DeleteOnCallOverride of an ended override: %v", err)
	}

	// Policies.
	schedule, member, channel := int64(40), "u", int64(7)
	policy, err := c.CreateEscalationPolicy(ctx, EscalationPolicyCreate{Name: "Critical", Steps: []EscalationStepInput{
		{WaitMinutes: 0, Targets: []EscalationTargetInput{{Type: EscalationTargetSchedule, ScheduleID: &schedule}}},
		{WaitMinutes: 10, Targets: []EscalationTargetInput{{Type: EscalationTargetMember, UserID: &member}, {Type: EscalationTargetChannel, ChannelID: &channel}}},
	}}, "key-3")
	if err != nil {
		t.Fatal(err)
	}
	// A schedule that is gone has no name; a member without a name still
	// has an address.
	if targets := policy.Steps[0].Targets; targets[0].Exists() || !targets[1].Exists() {
		t.Errorf("Exists() = %v, %v; want false, true", targets[0].Exists(), targets[1].Exists())
	}
	if err := c.DeleteEscalationPolicy(ctx, 45, true); err != nil {
		t.Errorf("DeleteEscalationPolicy of a missing policy: %v", err)
	}

	want := []string{
		`GET /api/v1/members?email=ADA%40example.com `,
		`GET /api/v1/members?email=nobody%40example.com `,
		`POST /api/v1/on-call/schedules {"name":"Primary","timezone":"UTC","layers":[{"rotation":"weekly","anchorDate":"2026-11-30","participants":["u"]},` +
			`{"rotation":"custom","intervalDays":3,"handoffTime":"18:00","anchorDate":"2026-12-01","participants":["u"],"restrictions":{"start":"18:00","end":"08:00","days":[6,7]}}]}`,
		`PATCH /api/v1/on-call/schedules/40 {"enabled":false}`,
		`PATCH /api/v1/on-call/schedules/40?force=true {"enabled":false}`,
		`DELETE /api/v1/on-call/schedules/40?force=true `,
		`DELETE /api/v1/on-call/schedules/41 `,
		`POST /api/v1/on-call/schedules/40/overrides {"userId":"u","from":"2026-12-07T20:00:00+02:00","until":"2026-12-08T10:00:00+02:00"}`,
		`GET /api/v1/on-call/schedules/40 `,
		`GET /api/v1/on-call/schedules/40 `,
		`DELETE /api/v1/on-call/schedules/40/overrides/99 `,
		`POST /api/v1/on-call/escalation-policies {"name":"Critical","steps":[{"waitMinutes":0,"targets":[{"type":"oncall","scheduleId":40}]},` +
			`{"waitMinutes":10,"targets":[{"type":"user","userId":"u"},{"type":"channel","channelId":7}]}]}`,
		`DELETE /api/v1/on-call/escalation-policies/45?force=true `,
	}
	if len(seen) != len(want) {
		t.Fatalf("%d requests, want %d:\n%q", len(seen), len(want), seen)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Errorf("request %d:\n got %s\nwant %s", i, seen[i], want[i])
		}
	}
	if !(OnCallScheduleUpdate{}).IsEmpty() || (OnCallScheduleUpdate{Layers: []OnCallLayerInput{{}}}).IsEmpty() ||
		!(EscalationPolicyUpdate{}).IsEmpty() || (EscalationPolicyUpdate{RepeatCount: Value(int64(0))}).IsEmpty() ||
		(ContactGroupUpdate{EscalationPolicyID: Null[int64]()}).IsEmpty() {
		t.Error("IsEmpty is wrong")
	}
}
