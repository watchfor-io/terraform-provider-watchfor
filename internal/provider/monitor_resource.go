package provider

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/monitortype"
)

var (
	_ resource.Resource                   = (*monitorResource)(nil)
	_ resource.ResourceWithConfigure      = (*monitorResource)(nil)
	_ resource.ResourceWithImportState    = (*monitorResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*monitorResource)(nil)
	_ resource.ResourceWithValidateConfig = (*monitorResource)(nil)
)

// API config keys of the alerting settings every monitor type has. They are
// top-level attributes of the resource.
const (
	keyNotificationGroupIDs  = "notificationGroupIds"
	keyConfirmationThreshold = "confirmationThreshold"
	keyDurationWindow        = "durationWindow"
	keyRepeatIntervalSeconds = "repeatIntervalSeconds"
)

const typeHeartbeat = "heartbeat"

// tagPattern is what the API stores a tag as: it lowercases what it gets, so
// only the stored form is accepted here.
var tagPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9:-]{0,31}$`)

// monitorResource is the resource of one monitor type (monitor_spec.go).
type monitorResource struct {
	client *client.Client
	spec   *monitorSpec
}

// newMonitorResource returns the constructor of the resource of one type.
func newMonitorResource(spec *monitorSpec) func() resource.Resource {
	return func() resource.Resource { return &monitorResource{spec: spec} }
}

func (r *monitorResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.spec.resourceName()
}

func (r *monitorResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = monitorSchema(r.spec)
}

// monitorSchema is the schema of the resource of one monitor type.
func monitorSchema(s *monitorSpec) schema.Schema {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "ID of the monitor (UUID).",
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
		"name": schema.StringAttribute{
			Required:            true,
			MarkdownDescription: "Name shown in the dashboard and in notifications, 1–50 characters.",
			Validators: []validator.String{
				stringvalidator.LengthBetween(1, 50),
				stringvalidator.RegexMatches(regexp.MustCompile(`^\S(.*\S)?$`), "must not start or end with whitespace"),
			},
		},
		"tags": schema.SetAttribute{
			ElementType:         types.StringType,
			Optional:            true,
			MarkdownDescription: "Up to 10 tags: lowercase letters, digits, `-` and `:`, 1–32 characters each, e.g. `prod`, `team:web`.",
			Validators: []validator.Set{
				setvalidator.SizeAtMost(10),
				setvalidator.ValueStringsAre(stringvalidator.RegexMatches(tagPattern,
					"must be 1–32 characters of lowercase letters, digits, '-' and ':', starting with a letter or digit")),
			},
		},
		"description": schema.StringAttribute{
			Optional:            true,
			MarkdownDescription: "Free text shown with the monitor, up to 500 characters.",
			Validators:          []validator.String{stringvalidator.LengthBetween(1, 500)},
		},
		"paused": schema.BoolAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Whether checks are paused. Pausing closes the monitor's open incidents. Left out, the monitor keeps the state it has " +
				"(a new monitor runs); set `false` to resume a monitor that was paused.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"notification_group_ids": schema.ListAttribute{
			ElementType: types.StringType,
			Optional:    true,
			Computed:    true,
			MarkdownDescription: "IDs of the contact groups that are notified about this monitor's incidents. Left out, a new monitor gets the organization's default group. " +
				"An empty list means nobody is notified. Changing it also sets the contact group of every alert rule of the monitor to the first group.",
			Validators: []validator.List{
				listvalidator.ValueStringsAre(uuidValidator{}),
				listvalidator.UniqueValues(),
			},
			PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
		},
		"confirmation_threshold": schema.Int64Attribute{
			Optional: true,
			MarkdownDescription: "Consecutive failed checks before an incident opens, 1–100, for every alert rule of the monitor. Left out, it is not tracked: " +
				"the monitor keeps the server's default for its type and each rule its own `failure_threshold`. Setting it overwrites `failure_threshold` " +
				"on all rules: manage the count here or on the rules, not both.",
			Validators: []validator.Int64{int64validator.Between(1, 100)},
		},
		"duration_window": schema.Int64Attribute{
			Optional: true,
			MarkdownDescription: "Seconds a failing condition must last before it alerts, 0–86400, for every alert rule of the monitor. Setting it overwrites " +
				"`duration_window` on all rules: manage it here or on the rules, not both.",
			Validators: []validator.Int64{int64validator.Between(0, 86400)},
		},
		"repeat_interval_seconds": schema.Int64Attribute{
			Optional: true,
			MarkdownDescription: "Repeat the notification while an incident stays open, in whole hours given as seconds: 3600 (1 h) to 86400 (24 h). " +
				"Left out, an incident is notified once.",
			Validators: []validator.Int64{int64validator.Between(0, 86400)},
		},
		"config_json": schema.StringAttribute{
			CustomType: jsontypes.NormalizedType{},
			Optional:   true,
			MarkdownDescription: "Advanced. Extra keys for the API's `config` object, as a JSON object (`jsonencode({ … })`), for a setting the API has " +
				"and this provider version does not yet expose as an attribute. A key that has an attribute is refused here. Only the keys you list are " +
				"managed; removing a key resets it on the server.",
		},
		"created_at": schema.StringAttribute{
			CustomType:          timetypes.RFC3339Type{},
			Computed:            true,
			MarkdownDescription: "When the monitor was created (RFC 3339, UTC).",
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
	}
	if s.target {
		hint := "What is checked"
		if f := s.catalog.TargetFormat; f != "" {
			hint += ": " + strings.TrimSuffix(f, ".")
		}
		if e := s.catalog.TargetExample; e != "" {
			hint += ", e.g. `" + e + "`"
		}
		attrs["target"] = schema.StringAttribute{
			Required:            true,
			MarkdownDescription: hint + ".",
			Validators:          []validator.String{stringvalidator.LengthBetween(1, 2048)},
		}
	}
	if s.interval {
		attrs["interval"] = schema.Int64Attribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Seconds between checks, 1–86400. The plan sets a minimum per type. Left out, the API picks the type's default " +
				"(60 for most types), raised to the plan's minimum, and the monitor keeps it.",
			Validators:    []validator.Int64{int64validator.Between(1, 86400)},
			PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
		}
	}
	switch s.locations {
	case locationsRequired:
		attrs["locations"] = schema.SetAttribute{
			ElementType: types.StringType,
			Required:    true,
			MarkdownDescription: "IDs of the probe locations that run the checks, at least one (see the `watchfor_locations` data source). " +
				"Use monitoring locations: a browser location is accepted only by the browser-based types.",
			Validators: []validator.Set{
				setvalidator.SizeBetween(1, 200),
				setvalidator.ValueStringsAre(uuidValidator{}),
			},
		}
	case locationsServer:
		attrs["locations"] = schema.SetAttribute{
			ElementType:         types.StringType,
			Computed:            true,
			MarkdownDescription: "IDs of the probe locations that run the checks. WatchFor chooses them for this type: it runs from WatchFor's own network.",
			PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
		}
	case locationsNone:
	}
	if s.locations != locationsNone {
		attrs["scheduling_strategy"] = schema.StringAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Which locations run each check: `roundrobin` (one location per check, in turn), `random` (one location per check, at random) " +
				"or `parallel` (every location on every check; depends on the plan). Left out, the API uses `roundrobin`.",
			Validators:    []validator.String{stringvalidator.OneOf("roundrobin", "random", "parallel")},
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}
	if s.pingURL {
		attrs["ping_url"] = schema.StringAttribute{
			Computed:  true,
			Sensitive: true,
			MarkdownDescription: "The URL the monitored job calls to report in, assigned by the API. Anyone who has it can report for the job, " +
				"so it is sensitive; the state holds it (see [State and secrets](../guides/state-and-secrets.md)).",
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}

	blocks := map[string]schema.Block{}
	if s.hasSettings {
		blocks["settings"] = s.settings.Block("settings", monitortype.BlockDescription(s.settings))
	}
	return schema.Schema{
		MarkdownDescription: monitorDescription(s),
		Attributes:          attrs,
		Blocks:              blocks,
	}
}

// monitorDescription is the first part of a monitor resource's page.
func monitorDescription(s *monitorSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s monitor, type `%s`. %s.\n\n", s.catalog.Label, s.name, strings.TrimSuffix(strings.TrimSpace(s.catalog.Description), "."))
	switch {
	case !s.target:
		b.WriteString("The API assigns the ping path when the monitor is created; the URL to call is the sensitive `ping_url`. " +
			"The schedule the pings are expected on is in `settings`.\n\n")
	case s.locations == locationsServer:
		b.WriteString("WatchFor runs this type from its own network: it has no `locations` to set.\n\n")
	}
	if s.hasSettings {
		b.WriteString("Settings follow subset semantics: an argument of `settings` you leave out keeps the server's default and is not tracked, " +
			"so server defaults never show as changes. Removing an argument you had set resets it to the server default. " +
			"A misspelled argument and a value of the wrong type or outside its range are errors at `terraform validate`. " +
			"Inside a list or map of objects Terraform drops an attribute name it does not know without a message: use the names on this page there.\n\n")
	}
	if len(s.catalog.DefaultAlertRules) > 0 {
		fmt.Fprintf(&b, "A new monitor comes with the default alert rules of its type (see [Monitor types](../guides/monitor-types.md#%s)); "+
			"manage them with `watchfor_alert_rule`.", s.name)
	} else {
		fmt.Fprintf(&b, "Its metrics and alert rules are listed in [Monitor types](../guides/monitor-types.md#%s).", s.name)
	}
	return b.String()
}

func (r *monitorResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *monitorResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "A monitor is imported by its ID (a UUID), e.g. 0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11. Got: "+req.ID)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *monitorResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	plan, diags := r.spec.readModel(ctx, req.Plan)
	resp.Diagnostics.Append(diags...)
	config, diags := r.spec.readModel(ctx, req.Config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := client.MonitorCreate{
		Name: plan.Name.ValueString(),
		Type: r.spec.name,
	}
	if known(plan.Target) {
		body.Target = plan.Target.ValueStringPointer()
	}
	if known(plan.Interval) {
		body.Interval = plan.Interval.ValueInt64Pointer()
	}
	if known(plan.Locations) {
		body.Locations = setStrings(plan.Locations)
	}
	if known(plan.SchedulingStrategy) {
		body.SchedulingStrategy = plan.SchedulingStrategy.ValueStringPointer()
	}
	if known(plan.Tags) {
		body.Tags = setStrings(plan.Tags)
	}
	if known(plan.Description) {
		body.Description = plan.Description.ValueStringPointer()
	}
	if known(plan.Paused) {
		body.IsPaused = plan.Paused.ValueBoolPointer()
	}

	cfg := map[string]any{}
	if obj, mt, ok := plan.settingsOf(); ok {
		configObj, _, _ := config.settingsOf()
		maps.Copy(cfg, mt.Expand(obj, configObj))
	}
	if known(plan.NotificationGroupIDs) {
		cfg[keyNotificationGroupIDs] = listStrings(plan.NotificationGroupIDs)
	}
	if known(plan.ConfirmationThreshold) {
		cfg[keyConfirmationThreshold] = plan.ConfirmationThreshold.ValueInt64()
	}
	if known(plan.DurationWindow) {
		cfg[keyDurationWindow] = plan.DurationWindow.ValueInt64()
	}
	if known(plan.RepeatIntervalSeconds) {
		cfg[keyRepeatIntervalSeconds] = plan.RepeatIntervalSeconds.ValueInt64()
	}
	if known(plan.ConfigJSON) {
		extra, err := parseJSONObject(plan.ConfigJSON.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("config_json"), "Invalid config_json", err.Error())
			return
		}
		maps.Copy(cfg, extra)
	}
	if len(cfg) > 0 {
		body.Config = cfg
	}

	// One key for the whole create: a retry after a lost response replays
	// the first result instead of creating a second monitor.
	created, err := r.client.CreateMonitor(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		addAPIError(&resp.Diagnostics, "create the monitor", err)
		return
	}

	// The API saved the monitor. If it did not save it the way the
	// configuration says, keeping it would mean a difference on every later
	// plan — so it is removed again and the difference is reported.
	state, problems, diags := r.applied(ctx, plan, created)
	resp.Diagnostics.Append(diags...)
	if len(problems) > 0 || diags.HasError() {
		if err := r.client.DeleteMonitor(ctx, created.ID); err != nil {
			// Could not clean up: keep it in state (tainted) so that
			// Terraform knows about it.
			resp.Diagnostics.Append(r.spec.writeState(ctx, &resp.State, state)...)
			addAPIError(&resp.Diagnostics, "remove the monitor that was created with different values", err)
		}
		if len(problems) > 0 {
			resp.Diagnostics.AddError("The API did not store the monitor as configured", storedDifferently(problems, "The monitor was not created."))
		}
		return
	}
	for _, w := range created.ConfigWarnings {
		resp.Diagnostics.AddWarning("Monitor saved with a warning", w)
	}
	resp.Diagnostics.Append(r.spec.writeState(ctx, &resp.State, state)...)
}

func (r *monitorResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	state, diags := r.spec.readModel(ctx, req.State)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	m, err := r.client.GetMonitor(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		// Deleted outside Terraform: drop it from state so the next plan
		// proposes to create it again.
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read monitor "+state.ID.ValueString(), err)
		return
	}

	if m.Type != r.spec.name {
		// An import of another type's monitor; a monitor never changes type.
		resp.Diagnostics.AddError("Monitor of another type",
			fmt.Sprintf("Monitor %s is a `%s` monitor, and this resource is for `%s` monitors. Import it as `watchfor_%s_monitor`.",
				m.ID, m.Type, r.spec.name, m.Type))
		return
	}

	// After `terraform import` only the ID is in state: there is no
	// configuration to take a subset from, so everything is read.
	importing := state.Name.IsNull()
	refreshed, diags := monitorFromAPI(state, m, importing)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.spec.writeState(ctx, &resp.State, refreshed)...)
}

func (r *monitorResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	plan, diags := r.spec.readModel(ctx, req.Plan)
	resp.Diagnostics.Append(diags...)
	state, diags := r.spec.readModel(ctx, req.State)
	resp.Diagnostics.Append(diags...)
	config, diags := r.spec.readModel(ctx, req.Config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()

	var patch client.MonitorUpdate
	if !plan.Name.Equal(state.Name) {
		patch.Name = client.Value(plan.Name.ValueString())
	}
	targetChanged := known(plan.Target) && !plan.Target.Equal(state.Target)
	if targetChanged {
		patch.Target = client.Value(plan.Target.ValueString())
	}
	switch {
	case plan.Description.IsNull() && !state.Description.IsNull():
		patch.Description = client.Null[string]()
	case known(plan.Description) && !plan.Description.Equal(state.Description):
		patch.Description = client.Value(plan.Description.ValueString())
	}
	if known(plan.Interval) && !plan.Interval.Equal(state.Interval) {
		patch.Interval = client.Value(plan.Interval.ValueInt64())
	}
	if known(plan.SchedulingStrategy) && !plan.SchedulingStrategy.Equal(state.SchedulingStrategy) {
		patch.SchedulingStrategy = client.Value(plan.SchedulingStrategy.ValueString())
	}
	if known(plan.Locations) && !plan.Locations.Equal(state.Locations) {
		patch.Locations = client.Value(setStrings(plan.Locations))
	}
	switch {
	case plan.Tags.IsNull() && !state.Tags.IsNull():
		patch.Tags = client.Value([]string{})
	case known(plan.Tags) && !plan.Tags.Equal(state.Tags):
		tags := setStrings(plan.Tags)
		if tags == nil {
			tags = []string{}
		}
		patch.Tags = client.Value(tags)
	}

	cfg := map[string]any{}
	if obj, mt, ok := plan.settingsOf(); ok {
		stateObj, _, _ := state.settingsOf()
		configObj, _, _ := config.settingsOf()
		maps.Copy(cfg, mt.ExpandChanges(stateObj, obj, configObj, targetChanged))
	}
	if known(plan.NotificationGroupIDs) && !plan.NotificationGroupIDs.Equal(state.NotificationGroupIDs) {
		ids := listStrings(plan.NotificationGroupIDs)
		if ids == nil {
			ids = []string{}
		}
		cfg[keyNotificationGroupIDs] = ids
	}
	for key, pair := range map[string][2]types.Int64{
		keyConfirmationThreshold: {plan.ConfirmationThreshold, state.ConfirmationThreshold},
		keyDurationWindow:        {plan.DurationWindow, state.DurationWindow},
		keyRepeatIntervalSeconds: {plan.RepeatIntervalSeconds, state.RepeatIntervalSeconds},
	} {
		want, have := pair[0], pair[1]
		switch {
		case want.IsNull() && !have.IsNull():
			cfg[key] = nil
		case known(want) && !want.Equal(have):
			cfg[key] = want.ValueInt64()
		}
	}
	if !plan.ConfigJSON.Equal(state.ConfigJSON) {
		was, err := optionalJSONObject(state.ConfigJSON)
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("config_json"), "Invalid config_json in state", err.Error())
			return
		}
		want, err := optionalJSONObject(plan.ConfigJSON)
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("config_json"), "Invalid config_json", err.Error())
			return
		}
		maps.Copy(cfg, configJSONChanges(was, want))
	}
	if len(cfg) > 0 {
		patch.Config = cfg
	}

	var latest *client.Monitor
	if !patch.IsEmpty() {
		updated, err := r.client.UpdateMonitor(ctx, id, patch)
		if err != nil {
			addAPIError(&resp.Diagnostics, "update monitor "+id, err)
			return
		}
		latest = updated
		for _, w := range updated.ConfigWarnings {
			resp.Diagnostics.AddWarning("Monitor saved with a warning", w)
		}
	}
	if known(plan.Paused) && !plan.Paused.Equal(state.Paused) {
		toggled, err := r.client.SetMonitorPaused(ctx, id, plan.Paused.ValueBool())
		if err != nil {
			// The PATCH above was applied; record that before failing.
			if latest != nil {
				if partial, _, diags := r.applied(ctx, plan, latest); !diags.HasError() {
					partial.Paused = state.Paused
					resp.Diagnostics.Append(r.spec.writeState(ctx, &resp.State, partial)...)
				}
			}
			action := "resume"
			if plan.Paused.ValueBool() {
				action = "pause"
			}
			addAPIError(&resp.Diagnostics, action+" monitor "+id, err)
			return
		}
		if latest == nil {
			latest = toggled
		} else {
			latest.Active = toggled.Active
		}
	}
	if latest == nil {
		// Nothing the API stores changed (for example only a write-only
		// version that needed no request).
		resp.Diagnostics.Append(r.spec.writeState(ctx, &resp.State, plan)...)
		return
	}

	next, problems, diags := r.applied(ctx, plan, latest)
	resp.Diagnostics.Append(diags...)
	if diags.HasError() {
		return
	}
	if len(problems) > 0 {
		// The update is on the server. Store what the server has, so the
		// next plan shows exactly the difference reported here.
		if actual, diags := monitorFromAPI(plan, latest, false); !diags.HasError() {
			resp.Diagnostics.Append(r.spec.writeState(ctx, &resp.State, actual)...)
		}
		resp.Diagnostics.AddError("The API did not store the monitor as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	resp.Diagnostics.Append(r.spec.writeState(ctx, &resp.State, next)...)
}

func (r *monitorResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteMonitor(ctx, id.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, "delete monitor "+id.ValueString(), err)
	}
}

// applied returns the state after a successful create or update, and the
// ways in which the API stored something else than the plan asked for.
//
// State is the plan with the values only the server knows filled in. Values
// the configuration set are stored as planned, never as echoed by the API:
// if the two differ that is reported in problems, not written to state.
func (r *monitorResource) applied(ctx context.Context, plan monitorModel, m *client.Monitor) (monitorModel, []string, diag.Diagnostics) {
	stored, diags := monitorFromAPI(plan, m, false)
	if diags.HasError() {
		return plan, nil, diags
	}

	var problems []string
	if len(m.IgnoredConfigKeys) > 0 {
		problems = append(problems, fmt.Sprintf("config_json: %s monitors do not use the key(s) %s; the API dropped them",
			m.Type, strings.Join(m.IgnoredConfigKeys, ", ")))
	}
	problems = append(problems, topLevelMismatches(ctx, plan, stored)...)
	if obj, mt, ok := plan.settingsOf(); ok {
		storedObj, _, _ := stored.settingsOf()
		mt.Name = "settings" // the block's name in messages
		problems = append(problems, mt.Mismatches(obj, storedObj)...)
	}

	state := plan
	state.ID = stored.ID
	state.CreatedAt = stored.CreatedAt
	state.PingURL = stored.PingURL
	// Optional attributes the configuration left to the server.
	if plan.Target.IsUnknown() {
		state.Target = stored.Target
	}
	if plan.Interval.IsUnknown() {
		state.Interval = stored.Interval
	}
	if plan.Locations.IsUnknown() {
		state.Locations = stored.Locations
	}
	if plan.SchedulingStrategy.IsUnknown() {
		state.SchedulingStrategy = stored.SchedulingStrategy
	}
	if plan.Paused.IsUnknown() {
		state.Paused = stored.Paused
	}
	if plan.NotificationGroupIDs.IsUnknown() {
		state.NotificationGroupIDs = stored.NotificationGroupIDs
	}
	return state, problems, nil
}

// topLevelMismatches compares the top-level attributes the configuration
// set with what the API stored.
func topLevelMismatches(ctx context.Context, plan, stored monitorModel) []string {
	var out []string
	check := func(name string, want, got attr.Value) {
		if !known(want) || want.Equal(got) {
			return
		}
		shown := "nothing"
		if !got.IsNull() {
			shown = got.String()
		}
		out = append(out, fmt.Sprintf("%s: configured %s, the API stored %s", name, want.String(), shown))
	}
	check("name", plan.Name, stored.Name)
	check("target", plan.Target, stored.Target)
	check("interval", plan.Interval, stored.Interval)
	check("scheduling_strategy", plan.SchedulingStrategy, stored.SchedulingStrategy)
	check("description", plan.Description, stored.Description)
	check("paused", plan.Paused, stored.Paused)
	check("tags", plan.Tags, stored.Tags)
	check("notification_group_ids", plan.NotificationGroupIDs, stored.NotificationGroupIDs)
	check("confirmation_threshold", plan.ConfirmationThreshold, stored.ConfirmationThreshold)
	check("duration_window", plan.DurationWindow, stored.DurationWindow)
	check("repeat_interval_seconds", plan.RepeatIntervalSeconds, stored.RepeatIntervalSeconds)

	if known(plan.Locations) && !plan.Locations.Equal(stored.Locations) {
		out = append(out, fmt.Sprintf("locations: configured %s, the API stored %s. The API replaces a browser location by the monitoring location of the same city "+
			"for monitor types that do not run in a browser. Use the stored IDs (the `watchfor_locations` data source with `browser = false`).",
			plan.Locations.String(), stored.Locations.String()))
	}
	if known(plan.ConfigJSON) && !plan.ConfigJSON.Equal(stored.ConfigJSON) {
		if equal, _ := plan.ConfigJSON.StringSemanticEquals(ctx, stored.ConfigJSON); !equal {
			out = append(out, fmt.Sprintf("config_json: configured %s, the API stored %s", plan.ConfigJSON.ValueString(), stored.ConfigJSON.ValueString()))
		}
	}
	return out
}

func storedDifferently(problems []string, outcome string) string {
	return "The API accepted the request but stored something else than the configuration says:\n\n  - " +
		strings.Join(problems, "\n  - ") +
		"\n\n" + outcome + " Change the configuration to the stored form; otherwise every plan would show this difference."
}

func optionalJSONObject(v jsontypes.Normalized) (map[string]any, error) {
	if !known(v) {
		return map[string]any{}, nil
	}
	return parseJSONObject(v.ValueString())
}
