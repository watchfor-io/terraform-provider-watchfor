package provider

import (
	"context"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Between the blocks of watchfor_home_alerting and the API.
//
// The API has every row with every field, and per check an override: the
// fields in which the check differs from its row. Its PATCH adds fields to
// an override or clears the whole of it; there is no request that removes
// one field. homeAlertingChanges turns "these fields, and not those any
// more" into at most two requests.

// homeAlertingWant is what the configuration sets, in the API's terms. A
// nil field is one the configuration leaves out.
type homeAlertingWant struct {
	rows            []client.HomeAlertRow // in the order of homeAlertingModel.rows
	overrides       []homeCheckWant       // sorted by key
	withoutOverride []string              // sorted
}

type homeCheckWant struct {
	key     string
	setting client.HomeAlertSetting
}

// homeAlertingWanted reads the configuration, which has no unknown values
// when it is applied.
func homeAlertingWanted(ctx context.Context, config homeAlertingModel) (homeAlertingWant, diag.Diagnostics) {
	var diags diag.Diagnostics
	want := homeAlertingWant{withoutOverride: setStrings(config.WithoutOverride)}
	for _, row := range config.rows() {
		if !known(*row.value) {
			continue
		}
		var m homeRowModel
		diags.Append(row.value.As(ctx, &m, objectAsOptions)...)
		want.rows = append(want.rows, client.HomeAlertRow{RowKey: row.key, HomeAlertSetting: client.HomeAlertSetting{
			Enabled: m.Enabled.ValueBoolPointer(), Urgency: m.Urgency.ValueStringPointer(), ContactGroupIDs: setStrings(m.ContactGroupIDs), QuietHours: m.QuietHours.ValueBoolPointer(),
		}})
	}
	overrides, d := homeCheckOverrides(ctx, config.CheckOverrides)
	diags.Append(d...)
	for _, o := range overrides {
		want.overrides = append(want.overrides, homeCheckWant{key: o.Key.ValueString(), setting: o.setting()})
	}
	slices.SortFunc(want.overrides, func(a, b homeCheckWant) int { return strings.Compare(a.key, b.key) })
	return want, diags
}

// homeCheckOverrides reads the check_override blocks.
func homeCheckOverrides(ctx context.Context, set types.Set) ([]homeCheckOverrideModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	if !known(set) {
		return nil, diags
	}
	out := make([]homeCheckOverrideModel, 0, len(set.Elements()))
	for _, elem := range set.Elements() {
		object, ok := elem.(types.Object)
		if !ok || !known(object) {
			continue
		}
		var m homeCheckOverrideModel
		diags.Append(object.As(ctx, &m, objectAsOptions)...)
		out = append(out, m)
	}
	return out, diags
}

func (o homeCheckOverrideModel) setting() client.HomeAlertSetting {
	return client.HomeAlertSetting{
		Enabled: o.Enabled.ValueBoolPointer(), Urgency: o.Urgency.ValueStringPointer(), ContactGroupIDs: setStrings(o.ContactGroupIDs),
		QuietHours: o.QuietHours.ValueBoolPointer(), GoneSeverity: o.GoneSeverity.ValueStringPointer(),
	}
}

func homeCheckKeys(a *client.HomeAlerting) []string {
	keys := make([]string, 0, len(a.Checks))
	for _, c := range a.Checks {
		keys = append(keys, c.Key)
	}
	slices.Sort(keys)
	return keys
}

// storedOverride returns the override of a check, empty when it has none,
// and whether the home has the check.
func storedOverride(a *client.HomeAlerting, key string) (client.HomeAlertSetting, bool) {
	for _, c := range a.Checks {
		if c.Key == key {
			if c.Override == nil {
				return client.HomeAlertSetting{}, true
			}
			return *c.Override, true
		}
	}
	return client.HomeAlertSetting{}, false
}

func storedRow(a *client.HomeAlerting, key string) client.HomeAlertSetting {
	for _, r := range a.Rows {
		if r.RowKey == key {
			return r.HomeAlertSetting
		}
	}
	return client.HomeAlertSetting{}
}

// unknownChecks returns the keys of overrides the home has no check for. A
// check in withoutOverride need not exist: it has no override then.
func (w homeAlertingWant) unknownChecks(a *client.HomeAlerting) []string {
	var out []string
	for _, o := range w.overrides {
		if _, ok := storedOverride(a, o.key); !ok {
			out = append(out, o.key)
		}
	}
	return out
}

// homeAlertingChanges returns the requests that bring the home to what the
// configuration sets, in order; none when nothing differs. had is the
// check_override blocks of the state: a field one of them set and the
// configuration no longer does goes back to the row. Fields that neither
// sets are left as they are, also when the override has to be cleared and
// written again.
func homeAlertingChanges(want homeAlertingWant, had []homeCheckOverrideModel, stored *client.HomeAlerting) []client.HomeAlertingUpdate {
	var first, second client.HomeAlertingUpdate
	for _, row := range want.rows {
		if change := settingDiff(row.HomeAlertSetting, storedRow(stored, row.RowKey)); !change.IsEmpty() {
			first.Rows = append(first.Rows, client.HomeAlertRow{RowKey: row.RowKey, HomeAlertSetting: change})
		}
	}

	wanted, prior := map[string]client.HomeAlertSetting{}, map[string]client.HomeAlertSetting{}
	for _, o := range want.overrides {
		wanted[o.key] = o.setting
	}
	for _, o := range had {
		prior[o.Key.ValueString()] = o.setting()
	}
	for _, key := range homeCheckKeys(stored) {
		have, _ := storedOverride(stored, key)
		target := overlaySetting(withoutFields(have, prior[key]), wanted[key])
		if slices.Contains(want.withoutOverride, key) {
			target = client.HomeAlertSetting{}
		}
		switch {
		case target.IsEmpty() && have.IsEmpty():
		case target.IsEmpty():
			first.Overrides = append(first.Overrides, client.HomeCheckOverrideUpdate{Key: key, Clear: true})
		case !withoutFields(have, target).IsEmpty(): // a field has to go
			first.Overrides = append(first.Overrides, client.HomeCheckOverrideUpdate{Key: key, Clear: true})
			second.Overrides = append(second.Overrides, client.HomeCheckOverrideUpdate{Key: key, HomeAlertSetting: target})
		default:
			if change := settingDiff(target, have); !change.IsEmpty() {
				first.Overrides = append(first.Overrides, client.HomeCheckOverrideUpdate{Key: key, HomeAlertSetting: change})
			}
		}
	}

	var out []client.HomeAlertingUpdate
	for _, u := range []client.HomeAlertingUpdate{first, second} {
		if !u.IsEmpty() {
			out = append(out, u)
		}
	}
	return out
}

// settingDiff returns the fields of want that have does not have as they
// are.
func settingDiff(want, have client.HomeAlertSetting) client.HomeAlertSetting {
	var out client.HomeAlertSetting
	if want.Enabled != nil && !equalPointers(want.Enabled, have.Enabled) {
		out.Enabled = want.Enabled
	}
	if want.Urgency != nil && !equalPointers(want.Urgency, have.Urgency) {
		out.Urgency = want.Urgency
	}
	if want.ContactGroupIDs != nil && (have.ContactGroupIDs == nil || !stringSet(want.ContactGroupIDs).Equal(stringSet(have.ContactGroupIDs))) {
		out.ContactGroupIDs = want.ContactGroupIDs
	}
	if want.QuietHours != nil && !equalPointers(want.QuietHours, have.QuietHours) {
		out.QuietHours = want.QuietHours
	}
	if want.GoneSeverity != nil && !equalPointers(want.GoneSeverity, have.GoneSeverity) {
		out.GoneSeverity = want.GoneSeverity
	}
	return out
}

// withoutFields returns s without the fields that are set in fields.
func withoutFields(s, fields client.HomeAlertSetting) client.HomeAlertSetting {
	if fields.Enabled != nil {
		s.Enabled = nil
	}
	if fields.Urgency != nil {
		s.Urgency = nil
	}
	if fields.ContactGroupIDs != nil {
		s.ContactGroupIDs = nil
	}
	if fields.QuietHours != nil {
		s.QuietHours = nil
	}
	if fields.GoneSeverity != nil {
		s.GoneSeverity = nil
	}
	return s
}

// overlaySetting returns s with the fields that are set in over.
func overlaySetting(s, over client.HomeAlertSetting) client.HomeAlertSetting {
	if over.Enabled != nil {
		s.Enabled = over.Enabled
	}
	if over.Urgency != nil {
		s.Urgency = over.Urgency
	}
	if over.ContactGroupIDs != nil {
		s.ContactGroupIDs = over.ContactGroupIDs
	}
	if over.QuietHours != nil {
		s.QuietHours = over.QuietHours
	}
	if over.GoneSeverity != nil {
		s.GoneSeverity = over.GoneSeverity
	}
	return s
}

func equalPointers[T comparable](a, b *T) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

// homeAlertingFromAPI maps the alerting of a home to the model. prior says
// which rows, checks and fields of checks are managed. On import that is
// everything: every row, and every override the home has.
func homeAlertingFromAPI(ctx context.Context, prior homeAlertingModel, a *client.HomeAlerting, importing bool) (homeAlertingModel, diag.Diagnostics) {
	out := prior
	out.ID = types.StringValue(prior.HomeID.ValueString())
	for _, row := range out.rows() {
		if importing || !row.value.IsNull() {
			*row.value = homeRowFromAPI(storedRow(a, row.key))
		}
	}

	if importing {
		overrides := make([]attr.Value, 0)
		for _, c := range a.Checks {
			if c.Override != nil && !c.Override.IsEmpty() {
				overrides = append(overrides, homeCheckOverrideFromAPI(c.Key, *c.Override))
			}
		}
		out.CheckOverrides = types.SetValueMust(homeCheckOverrideType, overrides)
		out.WithoutOverride = types.SetNull(types.StringType)
		return out, nil
	}

	// A check that is gone from the home drops out, which shows as a
	// difference: the configuration names something that is not there.
	models, diags := homeCheckOverrides(ctx, prior.CheckOverrides)
	overrides := make([]attr.Value, 0, len(models))
	for _, m := range models {
		have, ok := storedOverride(a, m.Key.ValueString())
		if !ok {
			continue
		}
		managed := m.setting()
		overrides = append(overrides, homeCheckOverrideFromAPI(m.Key.ValueString(), withoutFields(have, withoutFields(allHomeFields, managed))))
	}
	out.CheckOverrides = types.SetValueMust(homeCheckOverrideType, overrides)

	if known(prior.WithoutOverride) {
		var clean []string
		for _, key := range setStrings(prior.WithoutOverride) {
			if have, _ := storedOverride(a, key); have.IsEmpty() {
				clean = append(clean, key)
			}
		}
		out.WithoutOverride = stringSet(clean)
	}
	return out, diags
}

// allHomeFields has every field set; the values mean nothing.
var allHomeFields = client.HomeAlertSetting{Enabled: new(bool), Urgency: new(string), ContactGroupIDs: []string{}, QuietHours: new(bool), GoneSeverity: new(string)}

func homeRowFromAPI(s client.HomeAlertSetting) types.Object {
	return types.ObjectValueMust(homeRowAttrTypes, map[string]attr.Value{
		"enabled":           types.BoolPointerValue(s.Enabled),
		"urgency":           types.StringPointerValue(s.Urgency),
		"contact_group_ids": stringSet(s.ContactGroupIDs),
		"quiet_hours":       types.BoolPointerValue(s.QuietHours),
	})
}

func homeCheckOverrideFromAPI(key string, s client.HomeAlertSetting) types.Object {
	groups := types.SetNull(types.StringType)
	if s.ContactGroupIDs != nil {
		groups = stringSet(s.ContactGroupIDs)
	}
	return types.ObjectValueMust(homeCheckOverrideAttrTypes, map[string]attr.Value{
		"key":               types.StringValue(key),
		"enabled":           types.BoolPointerValue(s.Enabled),
		"urgency":           types.StringPointerValue(s.Urgency),
		"contact_group_ids": groups,
		"quiet_hours":       types.BoolPointerValue(s.QuietHours),
		"gone_severity":     types.StringPointerValue(s.GoneSeverity),
	})
}

// homeAlertingApplied returns the state after a write: the plan, with what
// the configuration left to the rows filled in.
func homeAlertingApplied(ctx context.Context, plan homeAlertingModel, a *client.HomeAlerting) (homeAlertingModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	fillUnknown(&plan.ID, types.StringValue(plan.HomeID.ValueString()))
	for _, row := range plan.rows() {
		if row.value.IsNull() {
			continue
		}
		var planned, stored homeRowModel
		diags.Append(row.value.As(ctx, &planned, objectAsOptions)...)
		diags.Append(homeRowFromAPI(storedRow(a, row.key)).As(ctx, &stored, objectAsOptions)...)
		fillUnknown(&planned.Enabled, stored.Enabled)
		fillUnknown(&planned.Urgency, stored.Urgency)
		fillUnknown(&planned.ContactGroupIDs, stored.ContactGroupIDs)
		fillUnknown(&planned.QuietHours, stored.QuietHours)
		value, d := types.ObjectValueFrom(ctx, homeRowAttrTypes, planned)
		diags.Append(d...)
		*row.value = value
	}
	return plan, diags
}

// homeAlertingMismatches compares what the configuration set with what the
// API stored.
func homeAlertingMismatches(want homeAlertingWant, a *client.HomeAlerting) []string {
	var out mismatchList
	for _, row := range want.rows {
		out.checkHomeSetting("`"+row.RowKey+"`: ", row.HomeAlertSetting, storedRow(a, row.RowKey))
	}
	for _, o := range want.overrides {
		stored, _ := storedOverride(a, o.key)
		out.checkHomeSetting("`check_override` of "+quoted(o.key)+": ", o.setting, stored)
	}
	for _, key := range want.withoutOverride {
		if stored, _ := storedOverride(a, key); !stored.IsEmpty() {
			out = append(out, "checks_without_override: the check "+quoted(key)+" still has a setting of its own")
		}
	}
	return out
}

func (m *mismatchList) checkHomeSetting(where string, want, stored client.HomeAlertSetting) {
	w, s := homeCheckOverrideFromAPI("", want).Attributes(), homeCheckOverrideFromAPI("", stored).Attributes()
	for _, name := range []string{"enabled", "urgency", "contact_group_ids", "quiet_hours", "gone_severity"} {
		m.check(where+name, w[name], s[name])
	}
}
