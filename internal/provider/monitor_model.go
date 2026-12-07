package provider

import (
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/monitortype"
)

// monitorFromAPI maps an API monitor to the resource model.
//
// prior is what the configuration manages: the previous state on a refresh,
// the plan after a write. It decides which optional attributes are tracked
// (subset semantics): an attribute that is null in prior stays null, one
// that is set takes the server's value. With importing true there is no
// prior and everything the server has is read.
func monitorFromAPI(prior monitorModel, m *client.Monitor, importing bool) (monitorModel, diag.Diagnostics) {
	var diags diag.Diagnostics

	cfg, err := monitortype.DecodeConfig(m.Config)
	if err != nil {
		diags.AddError("Unexpected API response", "Monitor "+m.ID+": "+err.Error())
		return prior, diags
	}

	out := monitorModel{
		ID:                 types.StringValue(m.ID),
		Name:               types.StringValue(m.Name),
		Type:               types.StringValue(m.Type),
		Target:             publicTarget(m.Type, m.Target),
		Interval:           types.Int64Value(m.IntervalSeconds),
		Locations:          stringSet(m.Locations),
		SchedulingStrategy: types.StringValue(m.SchedulingStrategy),
		Paused:             types.BoolValue(!m.Active),
		Description:        types.StringNull(),
		Tags:               types.SetNull(types.StringType),
		PingURL:            types.StringPointerValue(m.PingURL),
		CreatedAt:          timetypes.NewRFC3339Null(),
		ConfigJSON:         jsontypes.NewNormalizedNull(),
	}
	// Timestamps go to state as the API wrote them (RFC 3339, UTC).
	if m.CreatedAt != "" {
		createdAt, d := timetypes.NewRFC3339Value(m.CreatedAt)
		diags.Append(d...)
		if d.HasError() {
			return prior, diags
		}
		out.CreatedAt = createdAt
	}
	if m.Description != nil && *m.Description != "" {
		out.Description = types.StringValue(*m.Description)
	}
	// No tags is null, unless the configuration says `tags = []`.
	if len(m.Tags) > 0 || (!importing && !prior.Tags.IsNull()) {
		out.Tags = stringSet(m.Tags)
	}

	// Alerting settings every type has. The three numbers follow the same
	// subset rule as the per-type settings: some types get a default from
	// the server (a browser monitor confirms after 2 checks), and a value
	// the configuration does not set must not show as a change.
	out.NotificationGroupIDs = stringList(configStrings(cfg[keyNotificationGroupIDs]))
	out.ConfirmationThreshold = types.Int64Null()
	out.DurationWindow = types.Int64Null()
	out.RepeatIntervalSeconds = types.Int64Null()
	if importing || !prior.ConfirmationThreshold.IsNull() {
		out.ConfirmationThreshold = configInt(cfg[keyConfirmationThreshold])
	}
	if importing || !prior.DurationWindow.IsNull() {
		out.DurationWindow = configInt(cfg[keyDurationWindow])
	}
	if importing || !prior.RepeatIntervalSeconds.IsNull() {
		out.RepeatIntervalSeconds = configInt(cfg[keyRepeatIntervalSeconds])
	}

	// The settings of the monitor's type follow the configuration.
	out.Settings = types.ObjectNull(map[string]attr.Type{})
	if mt, ok := monitortype.Lookup(m.Type); ok {
		priorSettings := prior.Settings
		if priorSettings.IsNull() {
			priorSettings = types.ObjectNull(mt.AttrTypes()) // the model's zero value has no attribute types
		}
		out.Settings = mt.Flatten(priorSettings, cfg, importing)
	}

	// config_json: the server's values for the keys the configuration set.
	// It is never filled on import: which of the server's keys are "extra"
	// is not something the server can tell.
	if !importing && known(prior.ConfigJSON) {
		user, err := parseJSONObject(prior.ConfigJSON.ValueString())
		if err != nil {
			diags.AddError("Invalid config_json in state", err.Error())
			return prior, diags
		}
		projected, _ := projectJSON(user, cfg).(map[string]any)
		if jsonEqual(user, projected) {
			out.ConfigJSON = prior.ConfigJSON
		} else {
			encoded, err := marshalJSONObject(projected)
			if err != nil {
				diags.AddError("Unexpected API response", "Monitor "+m.ID+": encoding config: "+err.Error())
				return prior, diags
			}
			out.ConfigJSON = jsontypes.NewNormalizedValue(encoded)
		}
	}
	return out, diags
}

// configStrings reads a JSON array of strings from the API's config.
func configStrings(v any) []string {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// configInt reads a whole number from the API's config; anything else is
// null.
func configInt(v any) types.Int64 {
	n, ok := v.(json.Number)
	if !ok {
		return types.Int64Null()
	}
	i, err := n.Int64()
	if err != nil {
		return types.Int64Null()
	}
	return types.Int64Value(i)
}

// publicTarget is the target as the provider exposes it: null for a
// heartbeat monitor, whose target is its ping path with the monitor's token
// in it. The token is in ping_url, which is sensitive; a plain attribute
// would put it into plans, generated configuration and outputs.
func publicTarget(monitorType, target string) types.String {
	if monitorType == typeHeartbeat {
		return types.StringNull()
	}
	return types.StringValue(target)
}
