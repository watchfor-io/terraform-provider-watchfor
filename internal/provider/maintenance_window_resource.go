package provider

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                   = (*maintenanceWindowResource)(nil)
	_ resource.ResourceWithConfigure      = (*maintenanceWindowResource)(nil)
	_ resource.ResourceWithImportState    = (*maintenanceWindowResource)(nil)
	_ resource.ResourceWithValidateConfig = (*maintenanceWindowResource)(nil)
)

// Values of on_destroy.
const (
	onDestroyDelete = "delete"
	onDestroyEnd    = "end"
)

const recurrenceOnce = "once"

type maintenanceWindowResource struct {
	client *client.Client
}

func newMaintenanceWindowResource() resource.Resource {
	return &maintenanceWindowResource{}
}

type maintenanceWindowModel struct {
	ID              types.String      `tfsdk:"id"`
	Name            types.String      `tfsdk:"name"`
	Description     types.String      `tfsdk:"description"`
	StartsAt        timetypes.RFC3339 `tfsdk:"starts_at"`
	DurationMinutes types.Int64       `tfsdk:"duration_minutes"`
	MonitorIDs      types.Set         `tfsdk:"monitor_ids"`
	MonitorTags     types.Set         `tfsdk:"monitor_tags"`
	Timezone        types.String      `tfsdk:"timezone"`
	Recurrence      types.String      `tfsdk:"recurrence"`
	RecurrenceUntil timetypes.RFC3339 `tfsdk:"recurrence_until"`
	SuppressAlerts  types.Bool        `tfsdk:"suppress_alerts"`
	ExcludeFromSLA  types.Bool        `tfsdk:"exclude_from_sla"`
	MarkMaintenance types.Bool        `tfsdk:"mark_maintenance"`
	Enabled         types.Bool        `tfsdk:"enabled"`
	OnDestroy       types.String      `tfsdk:"on_destroy"`
	AutoPublish     types.Bool        `tfsdk:"auto_publish"`
	StatusPageIDs   types.Set         `tfsdk:"status_page_ids"`
}

func (r *maintenanceWindowResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_maintenance_window"
}

func (r *maintenanceWindowResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A maintenance window: planned work on a set of monitors, once or on a daily, weekly or monthly schedule. " +
			"Checks keep running during a window. What changes is that alerts are muted (`suppress_alerts`), the monitors show a maintenance badge (`mark_maintenance`) " +
			"and the time does not count against uptime and SLA figures (`exclude_from_sla`).\n\n" +
			"A window covers the monitors in `monitor_ids` and every monitor that has one of `monitor_tags`, including monitors that get the tag later. " +
			"At least one of the two must name something.\n\n" +
			"The plan limits how many windows may be upcoming or running at the same time (`limits.max_maintenance_windows` of the " +
			"[`watchfor_plan`](../data-sources/plan.md) data source); windows that have ended do not count.\n\n" +
			"## What cannot be changed\n\n" +
			"The API sets `timezone`, `recurrence`, `recurrence_until` and `mark_maintenance` when the window is created and has no way to change them. " +
			"Changing one of them replaces the window: the old one is destroyed as `on_destroy` says and a new one is created.\n\n" +
			"Publishing a window on a status page (`auto_publish`, `status_page_ids`) is set in the dashboard only; the two attributes are read-only here.\n\n" +
			"## What destroy does\n\n" +
			"By default (`on_destroy = \"delete\"`) destroying the resource deletes the window. If it is running, it stops at once and alerts resume. " +
			"The API deletes the record of the window's past runs with it, and that record is what keeps maintenance time out of uptime and SLA figures: " +
			"**downtime during the runs of a deleted window counts again.**\n\n" +
			"With `on_destroy = \"end\"` the resource ends the window and leaves it in the organization, so that the time its runs covered stays excluded:\n\n" +
			"- a window that is running is ended now (the dashboard's *Complete now*): alerts resume, and the excluded time stops at this moment instead of at the planned end;\n" +
			"- a recurring window is also switched off (`enabled = false`), so that no further run starts;\n" +
			"- a window whose `starts_at` is still in the future has never run and is deleted.\n\n" +
			"A window that is kept this way stays visible in the dashboard, where it can be deleted. A one-off window that has ended does not count toward the plan's limit. " +
			"A recurring window that is switched off still does, until its `recurrence_until` has passed or it is deleted.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the maintenance window (UUID).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the window, 1–100 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "What the work is, up to 1000 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 1000)},
			},
			"starts_at": schema.StringAttribute{
				CustomType: timetypes.RFC3339Type{},
				Required:   true,
				MarkdownDescription: "Start of the window, or of its first run when it recurs: an RFC 3339 timestamp such as `2027-03-01T22:00:00Z` or `2027-03-02T00:00:00+02:00`. " +
					"A one-off window that has not started cannot be moved into the past.",
				PlanModifiers: []planmodifier.String{sameInstantModifier{}},
			},
			"duration_minutes": schema.Int64Attribute{
				Required:            true,
				MarkdownDescription: "Length of each run in minutes, 5–43200 (30 days).",
				Validators:          []validator.Int64{int64validator.Between(5, 43200)},
			},
			"monitor_ids": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "IDs of the monitors the window covers, at most 500. For a host, use the `monitor_id` of [`watchfor_host`](host.md). " +
					"The API refuses an ID that is not a monitor of the organization.",
				Validators: []validator.Set{
					setvalidator.SizeAtMost(500),
					setvalidator.ValueStringsAre(uuidValidator{}),
				},
			},
			"monitor_tags": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "The window covers every monitor that has one of these tags, also monitors that get the tag after the window was created. " +
					"At most 50 tags of 1–60 characters.",
				Validators: []validator.Set{
					setvalidator.SizeAtMost(50),
					setvalidator.ValueStringsAre(stringvalidator.LengthBetween(1, 60)),
				},
			},
			"timezone": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "IANA time zone name such as `Europe/Vilnius`. It decides at which local time the runs of a recurring window start when clocks change. " +
					"Left out, a new window uses `UTC`. Changing it replaces the window.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 64)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"recurrence": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "`once`, `daily`, `weekly` or `monthly`. Left out, a new window runs once. Changing it replaces the window.",
				Validators:          []validator.String{stringvalidator.OneOf(recurrenceOnce, "daily", "weekly", "monthly")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"recurrence_until": schema.StringAttribute{
				CustomType: timetypes.RFC3339Type{},
				Optional:   true,
				MarkdownDescription: "No run of a recurring window starts after this time (RFC 3339). It must be later than `starts_at`. " +
					"Left out, the window recurs until it is switched off or deleted. Changing it replaces the window.",
				PlanModifiers: []planmodifier.String{sameInstantModifier{}, stringplanmodifier.RequiresReplace()},
			},
			"suppress_alerts": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Mute alerts of the covered monitors while the window runs. Left out, a new window does (`true`).",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"exclude_from_sla": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Leave the time of the window's runs out of uptime and SLA figures. The setting applies to past runs too. " +
					"Left out, a new window does (`true`).",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"mark_maintenance": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Show the maintenance badge on the covered monitors while the window runs. Left out, a new window does (`true`). " +
					"Changing it replaces the window.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown(), boolplanmodifier.RequiresReplace()},
			},
			"enabled": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether the window runs. A window that is switched off starts no further run. Left out, the window keeps the state it has (a new window is on). " +
					"The API creates every window switched on, so `enabled = false` on a new window takes a second request.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"on_destroy": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString(onDestroyDelete),
				MarkdownDescription: "What destroying the resource does to the window: `delete` (default) deletes it together with the record of its past runs; " +
					"`end` ends it and keeps that record. See *What destroy does* above. The value that counts is the one in the state: " +
					"apply a change of `on_destroy` before destroying.",
				Validators: []validator.String{stringvalidator.OneOf(onDestroyDelete, onDestroyEnd)},
			},
			"auto_publish": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the window is announced on status pages. Set in the dashboard.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"status_page_ids": schema.SetAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the status pages the window is announced on. Set in the dashboard.",
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *maintenanceWindowResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *maintenanceWindowResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "A maintenance window is imported by its ID (a UUID). Got: "+req.ID)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ValidateConfig checks that the window covers something. The API refuses a
// window without monitors on create, and accepts an update that removes the
// last one, which leaves a window that does nothing.
func (r *maintenanceWindowResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config maintenanceWindowModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.MonitorIDs.IsUnknown() || config.MonitorTags.IsUnknown() {
		return
	}
	if len(config.MonitorIDs.Elements()) == 0 && len(config.MonitorTags.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("monitor_ids"), "The maintenance window covers no monitor",
			"Set `monitor_ids`, `monitor_tags` or both: at least one of them must name a monitor or a tag.")
	}
}

func (r *maintenanceWindowResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan maintenanceWindowModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := client.MaintenanceWindowCreate{
		Name:            plan.Name.ValueString(),
		StartsAt:        plan.StartsAt.ValueString(),
		DurationMinutes: plan.DurationMinutes.ValueInt64(),
		MonitorIDs:      setStrings(plan.MonitorIDs),
		MonitorTags:     setStrings(plan.MonitorTags),
	}
	if known(plan.Description) {
		body.Description = plan.Description.ValueStringPointer()
	}
	if known(plan.Timezone) {
		body.Timezone = plan.Timezone.ValueStringPointer()
	}
	if known(plan.Recurrence) {
		body.Recurrence = plan.Recurrence.ValueStringPointer()
	}
	if known(plan.RecurrenceUntil) {
		body.RecurrenceUntil = plan.RecurrenceUntil.ValueStringPointer()
	}
	if known(plan.SuppressAlerts) {
		body.SuppressAlerts = plan.SuppressAlerts.ValueBoolPointer()
	}
	if known(plan.MarkMaintenance) {
		body.MarkMaintenance = plan.MarkMaintenance.ValueBoolPointer()
	}
	if known(plan.ExcludeFromSLA) {
		body.ExcludeFromSLA = plan.ExcludeFromSLA.ValueBoolPointer()
	}

	window, err := r.client.CreateMaintenanceWindow(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		addAPIError(&resp.Diagnostics, "create the maintenance window", err)
		return
	}
	// The API creates every window switched on.
	if known(plan.Enabled) && !plan.Enabled.ValueBool() {
		disabled, err := r.client.UpdateMaintenanceWindow(ctx, window.ID, client.MaintenanceWindowUpdate{Enabled: client.Value(false)})
		if err != nil {
			addAPIError(&resp.Diagnostics, "switch off the new maintenance window "+window.ID, err)
			// It exists; keep it in state (tainted) rather than orphan it.
			partial := maintenanceWindowApplied(plan, window)
			partial.Enabled = types.BoolValue(true)
			resp.Diagnostics.Append(resp.State.Set(ctx, &partial)...)
			return
		}
		window = disabled
	}

	if problems := maintenanceWindowMismatches(plan, window); len(problems) > 0 {
		// Rule 3: do not keep an object that differs from the configuration.
		if err := r.client.DeleteMaintenanceWindow(ctx, window.ID); err != nil {
			state := maintenanceWindowApplied(plan, window)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the maintenance window that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the maintenance window as configured",
			storedDifferently(problems, "The maintenance window was not created."))
		return
	}
	state := maintenanceWindowApplied(plan, window)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *maintenanceWindowResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state maintenanceWindowModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	window, err := r.client.GetMaintenanceWindow(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read maintenance window "+state.ID.ValueString(), err)
		return
	}
	refreshed := maintenanceWindowFromAPI(state, window, state.Name.IsNull())
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *maintenanceWindowResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state maintenanceWindowModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	patch := maintenanceWindowChanges(plan, state)
	if patch.IsEmpty() {
		// Only on_destroy changed: it lives in the state alone.
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	window, err := r.client.UpdateMaintenanceWindow(ctx, state.ID.ValueString(), patch)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update maintenance window "+state.ID.ValueString(), err)
		return
	}
	if problems := maintenanceWindowMismatches(plan, window); len(problems) > 0 {
		actual := maintenanceWindowFromAPI(plan, window, false)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the maintenance window as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next := maintenanceWindowApplied(plan, window)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *maintenanceWindowResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state maintenanceWindowModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if state.OnDestroy.ValueString() == onDestroyEnd {
		kept, err := r.end(ctx, id)
		if err != nil {
			addAPIError(&resp.Diagnostics, "end maintenance window "+id, err)
			return
		}
		if kept {
			return
		}
	}
	if err := r.client.DeleteMaintenanceWindow(ctx, id); err != nil {
		addAPIError(&resp.Diagnostics, "delete maintenance window "+id, err)
	}
}

// end is what on_destroy = "end" does. It reports whether the window was
// kept; when not (it has never run, so there is nothing to keep), the
// caller deletes it.
func (r *maintenanceWindowResource) end(ctx context.Context, id string) (bool, error) {
	window, err := r.client.GetMaintenanceWindow(ctx, id)
	if client.IsNotFound(err) {
		return true, nil // already gone
	}
	if err != nil {
		return false, err
	}
	if start, err := time.Parse(time.RFC3339, window.StartsAt); err != nil || start.After(time.Now()) {
		return false, err
	}
	// Whether a run is in progress is not read from `state`: in the first
	// minute of a run the API still reports `upcoming`, and ends the run
	// all the same. A window that is not running answers 409.
	if _, err := r.client.CompleteMaintenanceWindow(ctx, id); err != nil && !client.IsConflict(err) {
		if client.IsNotFound(err) {
			return true, nil
		}
		return false, err
	}
	if window.Recurrence != recurrenceOnce && window.Enabled {
		_, err := r.client.UpdateMaintenanceWindow(ctx, id, client.MaintenanceWindowUpdate{Enabled: client.Value(false)})
		if err != nil && !client.IsNotFound(err) {
			return false, err
		}
	}
	return true, nil
}

// maintenanceWindowFromAPI maps an API window to the model. prior supplies
// what the API does not know: the spelling of the two timestamps, whether
// the configuration writes an empty `monitor_ids` or `monitor_tags`, and
// on_destroy.
func maintenanceWindowFromAPI(prior maintenanceWindowModel, w *client.MaintenanceWindow, importing bool) maintenanceWindowModel {
	out := maintenanceWindowModel{
		ID:              types.StringValue(w.ID),
		Name:            types.StringValue(w.Name),
		Description:     types.StringPointerValue(w.Description),
		StartsAt:        instantFromAPI(&w.StartsAt, prior.StartsAt),
		DurationMinutes: types.Int64Value(w.DurationMinutes),
		MonitorIDs:      setFromAPI(w.MonitorIDs, prior.MonitorIDs, importing),
		MonitorTags:     setFromAPI(w.MonitorTags, prior.MonitorTags, importing),
		Timezone:        types.StringValue(w.Timezone),
		Recurrence:      types.StringValue(w.Recurrence),
		RecurrenceUntil: instantFromAPI(w.RecurrenceUntil, prior.RecurrenceUntil),
		SuppressAlerts:  types.BoolValue(w.SuppressAlerts),
		ExcludeFromSLA:  types.BoolValue(w.ExcludeFromSLA),
		MarkMaintenance: types.BoolValue(w.MarkMaintenance),
		Enabled:         types.BoolValue(w.Enabled),
		OnDestroy:       types.StringValue(onDestroyDelete),
		AutoPublish:     types.BoolValue(w.AutoPublish),
		StatusPageIDs:   stringSet(w.StatusPageIDs),
	}
	if !importing && known(prior.OnDestroy) {
		out.OnDestroy = prior.OnDestroy
	}
	return out
}

// maintenanceWindowApplied is the state after a write: the plan, with the
// values only the server knows filled in.
func maintenanceWindowApplied(plan maintenanceWindowModel, w *client.MaintenanceWindow) maintenanceWindowModel {
	stored := maintenanceWindowFromAPI(plan, w, false)
	state := plan
	state.ID = stored.ID
	if plan.Timezone.IsUnknown() {
		state.Timezone = stored.Timezone
	}
	if plan.Recurrence.IsUnknown() {
		state.Recurrence = stored.Recurrence
	}
	if plan.SuppressAlerts.IsUnknown() {
		state.SuppressAlerts = stored.SuppressAlerts
	}
	if plan.ExcludeFromSLA.IsUnknown() {
		state.ExcludeFromSLA = stored.ExcludeFromSLA
	}
	if plan.MarkMaintenance.IsUnknown() {
		state.MarkMaintenance = stored.MarkMaintenance
	}
	if plan.Enabled.IsUnknown() {
		state.Enabled = stored.Enabled
	}
	// Dashboard-only values: planned from state on an update (rule 8), a
	// refresh picks up a change.
	if plan.AutoPublish.IsUnknown() {
		state.AutoPublish = stored.AutoPublish
	}
	if plan.StatusPageIDs.IsUnknown() {
		state.StatusPageIDs = stored.StatusPageIDs
	}
	return state
}

// maintenanceWindowMismatches compares the attributes the configuration set
// with what the API stored. Timestamps are compared as instants:
// maintenanceWindowFromAPI keeps the plan's spelling of an equal one.
func maintenanceWindowMismatches(plan maintenanceWindowModel, w *client.MaintenanceWindow) []string {
	stored := maintenanceWindowFromAPI(plan, w, false)
	var out mismatchList
	out.check("name", plan.Name, stored.Name)
	out.check("description", plan.Description, stored.Description)
	out.check("starts_at", plan.StartsAt, stored.StartsAt)
	out.check("duration_minutes", plan.DurationMinutes, stored.DurationMinutes)
	out.check("monitor_ids", plan.MonitorIDs, stored.MonitorIDs)
	out.check("monitor_tags", plan.MonitorTags, stored.MonitorTags)
	out.check("timezone", plan.Timezone, stored.Timezone)
	out.check("recurrence", plan.Recurrence, stored.Recurrence)
	out.check("recurrence_until", plan.RecurrenceUntil, stored.RecurrenceUntil)
	out.check("suppress_alerts", plan.SuppressAlerts, stored.SuppressAlerts)
	out.check("exclude_from_sla", plan.ExcludeFromSLA, stored.ExcludeFromSLA)
	out.check("mark_maintenance", plan.MarkMaintenance, stored.MarkMaintenance)
	out.check("enabled", plan.Enabled, stored.Enabled)
	return out
}

// maintenanceWindowChanges is the PATCH that takes a window from have to
// want. Attributes the API cannot change are not in it: a change of one of
// them replaces the resource.
func maintenanceWindowChanges(want, have maintenanceWindowModel) client.MaintenanceWindowUpdate {
	var patch client.MaintenanceWindowUpdate
	if !want.Name.Equal(have.Name) {
		patch.Name = client.Value(want.Name.ValueString())
	}
	patch.Description = stringChange(want.Description, have.Description)
	if known(want.StartsAt) && !sameInstant(want.StartsAt.ValueString(), have.StartsAt.ValueString()) {
		patch.StartsAt = client.Value(want.StartsAt.ValueString())
	}
	if !want.DurationMinutes.Equal(have.DurationMinutes) {
		patch.DurationMinutes = client.Value(want.DurationMinutes.ValueInt64())
	}
	patch.MonitorIDs = setChange(want.MonitorIDs, have.MonitorIDs)
	patch.MonitorTags = setChange(want.MonitorTags, have.MonitorTags)
	if known(want.SuppressAlerts) && !want.SuppressAlerts.Equal(have.SuppressAlerts) {
		patch.SuppressAlerts = client.Value(want.SuppressAlerts.ValueBool())
	}
	if known(want.ExcludeFromSLA) && !want.ExcludeFromSLA.Equal(have.ExcludeFromSLA) {
		patch.ExcludeFromSLA = client.Value(want.ExcludeFromSLA.ValueBool())
	}
	if known(want.Enabled) && !want.Enabled.Equal(have.Enabled) {
		patch.Enabled = client.Value(want.Enabled.ValueBool())
	}
	return patch
}

// sameInstant reports whether two RFC 3339 timestamps are the same moment,
// whatever their UTC offset and fraction: `2027-03-01T22:00:00Z` and
// `2027-03-02T00:00:00.000+02:00`.
func sameInstant(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	return errA == nil && errB == nil && ta.Equal(tb)
}

// instantFromAPI maps a timestamp of the API to state. The API answers in
// UTC with milliseconds; state keeps the spelling of the configuration
// (prior) for the same moment. Nothing, or a value that is no timestamp,
// is null (rule 7).
func instantFromAPI(api *string, prior timetypes.RFC3339) timetypes.RFC3339 {
	if api == nil {
		return timetypes.NewRFC3339Null()
	}
	if known(prior) && sameInstant(prior.ValueString(), *api) {
		return prior
	}
	if _, err := time.Parse(time.RFC3339, *api); err != nil {
		return timetypes.NewRFC3339Null()
	}
	return timetypes.NewRFC3339ValueMust(*api) // exactly as the API wrote it
}

// sameInstantModifier keeps the timestamp of the prior state when the
// configuration writes the same moment in another way, so that an imported
// window, whose state has the API's spelling, does not show a change.
type sameInstantModifier struct{}

func (sameInstantModifier) Description(context.Context) string {
	return "Two spellings of one moment are the same value."
}

func (m sameInstantModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (sameInstantModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !known(req.StateValue) || !known(req.PlanValue) || req.PlanValue.Equal(req.StateValue) {
		return
	}
	if sameInstant(req.PlanValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}
