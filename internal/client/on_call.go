package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// ── Members ─────────────────────────────────────────────────────────────────

// Member is a member of the organization: a person with an account. On-call
// layers, overrides and escalation steps refer to members by ID.
type Member struct {
	ID    string  `json:"id"`
	Name  *string `json:"name"`
	Email string  `json:"email"`
	Role  string  `json:"role"`
	// Reachable says whether the member can be paged: an enabled on-call
	// contact method, or an app device with on-call pages on.
	Reachable bool   `json:"reachable"`
	JoinedAt  string `json:"joined_at"`
}

// ListMembers returns every member of the organization, by name. The API
// returns the list whole.
func (c *Client) ListMembers(ctx context.Context) ([]Member, error) {
	return listUnpaged[Member](ctx, c, "/members")
}

// FindMemberByEmail returns the member with the address (any letter case),
// or nil when the organization has none.
func (c *Client) FindMemberByEmail(ctx context.Context, email string) (*Member, error) {
	var p page[Member]
	if err := c.do(ctx, request{method: http.MethodGet, path: "/members", query: url.Values{"email": {email}}, out: &p}); err != nil {
		return nil, err
	}
	if len(p.Data) == 0 {
		return nil, nil //nolint:nilnil // "nobody has this address" is an answer, not an error
	}
	return &p.Data[0], nil
}

// ── On-call schedules ───────────────────────────────────────────────────────

// OnCallPerson is a member as the on-call API embeds one. Name and Email
// are nil for a member who has left the organization.
type OnCallPerson struct {
	ID    string  `json:"id"`
	Name  *string `json:"name"`
	Email *string `json:"email"`
}

// OnCallRestrictions limits a layer to part of the week. Start and End
// (HH:MM) come together or not at all; Days are ISO weekdays, 1 = Monday.
type OnCallRestrictions struct {
	Start *string `json:"start"`
	End   *string `json:"end"`
	Days  []int64 `json:"days"`
}

// OnCallLayer is one rotation layer of a schedule as the API returns it.
type OnCallLayer struct {
	ID       int64  `json:"id"`
	Position int64  `json:"position"`
	Rotation string `json:"rotation"`
	// IntervalDays is 1 for daily and 7 for weekly, whatever was sent.
	IntervalDays   int64               `json:"interval_days"`
	HandoffTime    string              `json:"handoff_time"`
	AnchorDate     string              `json:"anchor_date"`
	ParticipantIDs []string            `json:"participant_ids"`
	Restrictions   *OnCallRestrictions `json:"restrictions"`
}

// OnCallCurrent is who is on call on a schedule right now.
type OnCallCurrent struct {
	UserID    string  `json:"user_id"`
	Name      *string `json:"name"`
	Email     *string `json:"email"`
	Until     *string `json:"until"`
	Reachable bool    `json:"reachable"`
}

// OnCallShift is one staffed block of a schedule's timeline.
type OnCallShift struct {
	User     OnCallPerson `json:"user"`
	From     string       `json:"from"`
	Until    string       `json:"until"`
	Override bool         `json:"override"`
}

// OnCallSchedule is an on-call schedule as the API returns it. Its ID is an
// integer.
type OnCallSchedule struct {
	ID       int64         `json:"id"`
	Name     string        `json:"name"`
	Timezone string        `json:"timezone"`
	Enabled  bool          `json:"enabled"`
	Layers   []OnCallLayer `json:"layers"`
	// Overrides are the overrides that are running or still ahead. One that
	// has ended is not listed any more.
	Overrides []OnCallOverride `json:"overrides"`
	// CurrentOnCall and UpcomingShifts come with reads only, never with the
	// answer to a write.
	CurrentOnCall  *OnCallCurrent `json:"current_on_call"`
	UpcomingShifts []OnCallShift  `json:"upcoming_shifts"`
	// Warnings come with the answer to a write only.
	Warnings []string `json:"warnings"`
}

// OnCallRestrictionsInput is OnCallRestrictions in a request.
type OnCallRestrictionsInput struct {
	Start *string `json:"start,omitempty"`
	End   *string `json:"end,omitempty"`
	Days  []int64 `json:"days,omitempty"`
}

// OnCallLayerInput is one layer in a create or update. Its position is its
// index in the list.
type OnCallLayerInput struct {
	Rotation string `json:"rotation"`
	// IntervalDays is required for the custom rotation and ignored for the
	// others.
	IntervalDays *int64 `json:"intervalDays,omitempty"`
	// HandoffTime nil takes the server's default (09:00).
	HandoffTime  *string                  `json:"handoffTime,omitempty"`
	AnchorDate   string                   `json:"anchorDate"`
	Participants []string                 `json:"participants"`
	Restrictions *OnCallRestrictionsInput `json:"restrictions,omitempty"`
}

// OnCallScheduleCreate is the body of POST /on-call/schedules.
type OnCallScheduleCreate struct {
	Name     string             `json:"name"`
	Timezone string             `json:"timezone"`
	Layers   []OnCallLayerInput `json:"layers"`
	Enabled  *bool              `json:"enabled,omitempty"`
}

// OnCallScheduleUpdate is the body of PATCH /on-call/schedules/{id}. Zero
// fields keep the stored value. Layers, when set, replaces every layer.
type OnCallScheduleUpdate struct {
	Name     Nullable[string]   `json:"name,omitzero"`
	Timezone Nullable[string]   `json:"timezone,omitzero"`
	Enabled  Nullable[bool]     `json:"enabled,omitzero"`
	Layers   []OnCallLayerInput `json:"layers,omitempty"`
}

// IsEmpty reports whether the update changes nothing.
func (u OnCallScheduleUpdate) IsEmpty() bool {
	return u.Name.IsZero() && u.Timezone.IsZero() && u.Enabled.IsZero() && len(u.Layers) == 0
}

func onCallSchedulePath(id int64) string {
	return "/on-call/schedules/" + strconv.FormatInt(id, 10)
}

func forceQuery(force bool) url.Values {
	if !force {
		return nil
	}
	return url.Values{"force": {"true"}}
}

// ListOnCallSchedules returns every schedule of the organization with its
// definition and its resolved state. The API returns the list whole.
func (c *Client) ListOnCallSchedules(ctx context.Context) ([]OnCallSchedule, error) {
	return listUnpaged[OnCallSchedule](ctx, c, "/on-call")
}

// CreateOnCallSchedule creates a schedule. The plan's schedule limit is a
// 403; a participant who is not a member is a 400 that names them.
func (c *Client) CreateOnCallSchedule(ctx context.Context, in OnCallScheduleCreate, idempotencyKey string) (*OnCallSchedule, error) {
	var out OnCallSchedule
	err := c.do(ctx, request{method: http.MethodPost, path: "/on-call/schedules", body: in, idempotencyKey: idempotencyKey, out: &out})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetOnCallSchedule reads one schedule: its definition, who is on call now
// and the next shifts.
func (c *Client) GetOnCallSchedule(ctx context.Context, id int64) (*OnCallSchedule, error) {
	var out OnCallSchedule
	if err := c.do(ctx, request{method: http.MethodGet, path: onCallSchedulePath(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateOnCallSchedule applies a partial update. Switching off a schedule
// that an escalation policy pages is a 409 unless force is set.
func (c *Client) UpdateOnCallSchedule(ctx context.Context, id int64, in OnCallScheduleUpdate, force bool) (*OnCallSchedule, error) {
	var out OnCallSchedule
	if err := c.do(ctx, request{method: http.MethodPatch, path: onCallSchedulePath(id), query: forceQuery(force), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// deleted is the answer to a DELETE that can carry warnings.
type deleted struct {
	Warnings []string `json:"warnings"`
}

// DeleteOnCallSchedule deletes a schedule with its layers and overrides. A
// schedule that an escalation policy pages is a 409 unless force is set;
// forced, the returned warnings name the steps that now page nobody. A
// schedule that is already gone is not an error.
func (c *Client) DeleteOnCallSchedule(ctx context.Context, id int64, force bool) ([]string, error) {
	var out deleted
	err := c.do(ctx, request{method: http.MethodDelete, path: onCallSchedulePath(id), query: forceQuery(force), out: &out})
	if IsNotFound(err) {
		return nil, nil
	}
	return out.Warnings, err
}

// ── Overrides ───────────────────────────────────────────────────────────────

// OnCallOverride puts one member on call on a schedule for a period,
// whatever the rotation says.
type OnCallOverride struct {
	ID         int64        `json:"id"`
	ScheduleID int64        `json:"schedule_id"`
	User       OnCallPerson `json:"user"`
	// From and Until are RFC 3339, UTC, with milliseconds.
	From   string `json:"from"`
	Until  string `json:"until"`
	Active bool   `json:"active"`
}

// OnCallOverrideCreate is the body of POST /on-call/schedules/{id}/overrides.
type OnCallOverrideCreate struct {
	UserID string `json:"userId"`
	From   string `json:"from"`
	Until  string `json:"until"`
}

// CreateOnCallOverride adds an override. A period that has ended, is longer
// than 90 days or changes nothing is a 400; one that overlaps another
// override of the schedule is a 409.
func (c *Client) CreateOnCallOverride(ctx context.Context, scheduleID int64, in OnCallOverrideCreate, idempotencyKey string) (*OnCallOverride, error) {
	var out OnCallOverride
	err := c.do(ctx, request{
		method:         http.MethodPost,
		path:           onCallSchedulePath(scheduleID) + "/overrides",
		body:           in,
		idempotencyKey: idempotencyKey,
		out:            &out,
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// FindOnCallOverride returns an override of a schedule, or nil when the
// schedule does not list it: the override was deleted, or it has ended (the
// API lists running and upcoming overrides only, and has no request that
// reads one). A schedule that does not exist is a not-found error.
func (c *Client) FindOnCallOverride(ctx context.Context, scheduleID, overrideID int64) (*OnCallOverride, error) {
	schedule, err := c.GetOnCallSchedule(ctx, scheduleID)
	if err != nil {
		return nil, err
	}
	for i := range schedule.Overrides {
		if schedule.Overrides[i].ID == overrideID {
			return &schedule.Overrides[i], nil
		}
	}
	return nil, nil //nolint:nilnil // "not listed" is an answer, not an error
}

// DeleteOnCallOverride removes an override; the rotation applies again from
// that moment. An override, or a schedule, that is already gone is not an
// error.
func (c *Client) DeleteOnCallOverride(ctx context.Context, scheduleID, overrideID int64) error {
	err := c.do(ctx, request{
		method: http.MethodDelete,
		path:   onCallSchedulePath(scheduleID) + "/overrides/" + strconv.FormatInt(overrideID, 10),
	})
	if IsNotFound(err) {
		return nil
	}
	return err
}

// ── Escalation policies ─────────────────────────────────────────────────────

// Escalation target types.
const (
	EscalationTargetSchedule = "oncall"
	EscalationTargetMember   = "user"
	EscalationTargetChannel  = "channel"
)

// EscalationTarget is who a step pages: whoever is on call on a schedule, a
// member, or a notification channel. Exactly one of the three IDs is set,
// the one Type names.
type EscalationTarget struct {
	Type       string  `json:"type"`
	ScheduleID *int64  `json:"schedule_id"`
	UserID     *string `json:"user_id"`
	ChannelID  *int64  `json:"channel_id"`
	// Name is the name of what the target points at, and Email the address
	// of a member. Both are nil when the target no longer exists: it then
	// pages nobody. (A member without a name still has an address.)
	Name  *string `json:"name"`
	Email *string `json:"email"`
}

// Exists reports whether what the target points at still exists.
func (t EscalationTarget) Exists() bool {
	return t.Name != nil || t.Email != nil
}

// EscalationStep is one step of a policy. Steps run in list order.
type EscalationStep struct {
	WaitMinutes int64              `json:"wait_minutes"`
	Targets     []EscalationTarget `json:"targets"`
}

// EscalationPolicyGroup is a contact group that starts a policy.
type EscalationPolicyGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// EscalationPolicy is an escalation policy as the API returns it. Its ID is
// an integer.
type EscalationPolicy struct {
	ID          int64            `json:"id"`
	Name        string           `json:"name"`
	RepeatCount int64            `json:"repeat_count"`
	Steps       []EscalationStep `json:"steps"`
	// ContactGroups are the groups whose alerts start the policy. Read-only:
	// a group is linked through its own escalationPolicyId.
	ContactGroups []EscalationPolicyGroup `json:"contact_groups"`
	// Warnings come with the answer to a write only.
	Warnings []string `json:"warnings"`
}

// EscalationTargetInput is a target in a create or update.
type EscalationTargetInput struct {
	Type       string  `json:"type"`
	ScheduleID *int64  `json:"scheduleId,omitempty"`
	UserID     *string `json:"userId,omitempty"`
	ChannelID  *int64  `json:"channelId,omitempty"`
}

// EscalationStepInput is a step in a create or update. Its position is its
// index in the list.
type EscalationStepInput struct {
	WaitMinutes int64                   `json:"waitMinutes"`
	Targets     []EscalationTargetInput `json:"targets"`
}

// EscalationPolicyCreate is the body of POST /on-call/escalation-policies.
type EscalationPolicyCreate struct {
	Name        string                `json:"name"`
	RepeatCount *int64                `json:"repeatCount,omitempty"`
	Steps       []EscalationStepInput `json:"steps"`
}

// EscalationPolicyUpdate is the body of PATCH
// /on-call/escalation-policies/{id}. Zero fields keep the stored value.
// Steps, when set, replaces every step.
type EscalationPolicyUpdate struct {
	Name        Nullable[string]      `json:"name,omitzero"`
	RepeatCount Nullable[int64]       `json:"repeatCount,omitzero"`
	Steps       []EscalationStepInput `json:"steps,omitempty"`
}

// IsEmpty reports whether the update changes nothing.
func (u EscalationPolicyUpdate) IsEmpty() bool {
	return u.Name.IsZero() && u.RepeatCount.IsZero() && len(u.Steps) == 0
}

func escalationPolicyPath(id int64) string {
	return "/on-call/escalation-policies/" + strconv.FormatInt(id, 10)
}

// ListEscalationPolicies returns every escalation policy of the
// organization, by name. The API returns the list whole.
func (c *Client) ListEscalationPolicies(ctx context.Context) ([]EscalationPolicy, error) {
	return listUnpaged[EscalationPolicy](ctx, c, "/on-call/escalation-policies")
}

// CreateEscalationPolicy creates a policy. A target that is not the
// organization's is a 400 that names it.
func (c *Client) CreateEscalationPolicy(ctx context.Context, in EscalationPolicyCreate, idempotencyKey string) (*EscalationPolicy, error) {
	var out EscalationPolicy
	err := c.do(ctx, request{method: http.MethodPost, path: "/on-call/escalation-policies", body: in, idempotencyKey: idempotencyKey, out: &out})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetEscalationPolicy reads one policy.
func (c *Client) GetEscalationPolicy(ctx context.Context, id int64) (*EscalationPolicy, error) {
	var out EscalationPolicy
	if err := c.do(ctx, request{method: http.MethodGet, path: escalationPolicyPath(id), out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateEscalationPolicy applies a partial update and returns the stored
// policy.
func (c *Client) UpdateEscalationPolicy(ctx context.Context, id int64, in EscalationPolicyUpdate) (*EscalationPolicy, error) {
	var out EscalationPolicy
	if err := c.do(ctx, request{method: http.MethodPatch, path: escalationPolicyPath(id), body: in, out: &out}); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteEscalationPolicy deletes a policy. A policy that a contact group
// uses is a 409 unless force is set: then the groups are detached. A policy
// that is already gone is not an error.
func (c *Client) DeleteEscalationPolicy(ctx context.Context, id int64, force bool) error {
	err := c.do(ctx, request{method: http.MethodDelete, path: escalationPolicyPath(id), query: forceQuery(force)})
	if IsNotFound(err) {
		return nil
	}
	return err
}
