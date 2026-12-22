package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// The two resources of a home, watchfor_home_settings and
// watchfor_home_alerting, take over a home that exists. Home Assistant
// registers a home and owns its list of checks: the provider never creates
// or deletes a home and never writes its checks. See ARCHITECTURE.md,
// section 17.

var (
	_ resource.Resource                   = (*homeSettingsResource)(nil)
	_ resource.ResourceWithConfigure      = (*homeSettingsResource)(nil)
	_ resource.ResourceWithImportState    = (*homeSettingsResource)(nil)
	_ resource.ResourceWithValidateConfig = (*homeSettingsResource)(nil)
)

type homeSettingsResource struct {
	client *client.Client
}

func newHomeSettingsResource() resource.Resource {
	return &homeSettingsResource{}
}

type homeSettingsModel struct {
	ID             types.String `tfsdk:"id"`
	HomeID         types.String `tfsdk:"home_id"`
	Name           types.String `tfsdk:"name"`
	SilenceSeconds types.Int64  `tfsdk:"silence_seconds"`
	QuietStart     types.String `tfsdk:"quiet_start"`
	QuietEnd       types.String `tfsdk:"quiet_end"`
	DigestTime     types.String `tfsdk:"digest_time"`
	GoneSeverity   types.String `tfsdk:"gone_severity"`
	Paused         types.Bool   `tfsdk:"paused"`
}

func (r *homeSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_home_settings"
}

func (r *homeSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	unchanged := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The settings of a home: its name, when it counts as unreachable, its quiet window, the time of its daily digest, and whether it is paused. " +
			"Who is told about what is a resource of its own, [`watchfor_home_alerting`](home_alerting.md).\n\n" +
			"A home is one Home Assistant install. Home Assistant registers it and decides what it checks, so this resource takes over a home that exists:\n\n" +
			"- **Create** changes the settings of the home `home_id` that the configuration sets. It never creates a home. There is nothing to import first, though importing works.\n" +
			"- **Only what the configuration sets is managed.** An argument that is left out keeps the value the home has, and a change of it in the dashboard is not a difference.\n" +
			"- **Destroying it changes nothing in WatchFor.** The home stays, with the settings it has.\n" +
			"- Declare it at most once per home. Two of them for the same home overwrite each other.\n\n" +
			"When the home is deleted, in the dashboard or by Home Assistant, the resource leaves the state with the next refresh.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the home; its settings have no ID of their own.",
				PlanModifiers:       unchanged,
			},
			"home_id": homeIDAttribute(),
			"name": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Name of the home, 1–120 characters. Home Assistant gives a new home its name and leaves a name that was changed later alone, " +
					"with one exception: when private mode is switched on there, it renames the home to `Home`.",
				Validators:    []validator.String{stringvalidator.UTF8LengthBetween(1, 120)},
				PlanModifiers: unchanged,
			},
			"silence_seconds": schema.Int64Attribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Seconds without a sign of life from Home Assistant after which the home is unreachable, 120–86400. " +
					"It must be at least 60 more than the period of those signs, which the plan sets (`alive_seconds` of the [`watchfor_home`](../data-sources/home.md) data source).",
				Validators:    []validator.Int64{int64validator.Between(120, 86400)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"quiet_start": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Start of the quiet window, `HH:MM` (24 h) in the home's time zone. Warnings of rows with `quiet_hours` wait until the window ends; " +
					"critical alerts never wait. Requires `quiet_end`. A start after the end runs past midnight (`22:00` to `07:00`). " +
					"An empty string in both means no quiet window.",
				Validators:    []validator.String{quietTimeValidator{}, stringvalidator.AlsoRequires(path.MatchRoot("quiet_end"))},
				PlanModifiers: unchanged,
			},
			"quiet_end": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "End of the quiet window, `HH:MM`, or an empty string for no quiet window. Requires `quiet_start`.",
				Validators:          []validator.String{quietTimeValidator{}, stringvalidator.AlsoRequires(path.MatchRoot("quiet_start"))},
				PlanModifiers:       unchanged,
			},
			"digest_time": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Time of day the daily digest is sent, `HH:MM` (24 h) in the home's time zone.",
				Validators:          []validator.String{clockTimeValidator{}},
				PlanModifiers:       unchanged,
			},
			"gone_severity": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "How a check alerts whose sensors are gone from Home Assistant: `critical`, `warning`, `digest` or `off`. " +
					"One check can differ, with `gone_severity` in its `check_override` of `watchfor_home_alerting`.",
				Validators:    []validator.String{stringvalidator.OneOf(homeGoneSeverities...)},
				PlanModifiers: unchanged,
			},
			"paused": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether monitoring of the home is paused: no alerts, and its open incidents are closed. Its checks, alerting and history stay. " +
					"After a resume the home is in state `waiting_first_report` until Home Assistant reports again. " +
					"Home Assistant can pause the home too, when the integration is removed there; with `paused = false` the next apply resumes it. " +
					"Leave the argument out to keep whatever state the home is in.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// homeIDAttribute is the argument both home resources point with.
func homeIDAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Required: true,
		MarkdownDescription: "ID of the home, from the [`watchfor_home`](../data-sources/home.md) data source or the address of its page in the dashboard. " +
			"Changing it replaces the resource, which leaves the old home as it is.",
		Validators:    []validator.String{uuidValidator{}},
		PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
}

func (r *homeSettingsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *homeSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importHome(ctx, "The settings of a home are", req, resp)
}

// importHome imports a resource of a home by the home's ID. `id` stays null,
// which is how Read knows an import.
func importHome(ctx context.Context, what string, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", what+" imported by the ID of the home (a UUID). Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("home_id"), req.ID)...)
}

func (r *homeSettingsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config homeSettingsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !known(config.QuietStart) || !known(config.QuietEnd) {
		return
	}
	start, end := config.QuietStart.ValueString(), config.QuietEnd.ValueString()
	switch {
	case (start == "") != (end == ""):
		resp.Diagnostics.AddAttributeError(path.Root("quiet_end"), "Half a quiet window",
			"`quiet_start` and `quiet_end` go together: two times, or an empty string in both for no quiet window.")
	case start != "" && start == end:
		resp.Diagnostics.AddAttributeError(path.Root("quiet_end"), "Empty quiet window",
			"A window that ends at the time it starts covers nothing. For no quiet window, set both to an empty string.")
	}
}

func (r *homeSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config homeSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, plan, config, &resp.State, &resp.Diagnostics)
}

func (r *homeSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state homeSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.HomeID.ValueString()
	home, err := r.client.GetHome(ctx, id)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // the home was deleted
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read home "+id, err)
		return
	}
	refreshed := homeSettingsFromAPI(state.HomeID, home)
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *homeSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, config homeSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, plan, config, &resp.State, &resp.Diagnostics)
}

// Delete only stops managing the settings: the home belongs to Home
// Assistant, and there is no "no settings" to go back to.
func (r *homeSettingsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state homeSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.AddWarning("The home is unchanged",
		"Home "+quoted(state.Name.ValueString())+" ("+state.HomeID.ValueString()+") stays, with the settings it has. Terraform no longer manages them.")
}

// write brings the settings the configuration sets to the home. What the
// configuration leaves out is in the plan as a value from the state, or
// unknown; it is never sent.
func (r *homeSettingsResource) write(ctx context.Context, plan, config homeSettingsModel, state stateSetter, diags *diag.Diagnostics) {
	id := plan.HomeID.ValueString()
	home, err := r.client.GetHome(ctx, id)
	if !homeFound(id, err, diags) {
		return
	}
	if change := homeSettingsChanges(config, home); !change.IsEmpty() {
		home, err = r.client.UpdateHome(ctx, id, change)
		if err != nil {
			addAPIError(diags, "change the settings of home "+id, err)
			return
		}
	}
	if known(config.Paused) && config.Paused.ValueBool() != home.Paused() {
		home, err = r.client.SetHomePaused(ctx, id, config.Paused.ValueBool())
		if err != nil {
			addAPIError(diags, map[bool]string{true: "pause", false: "resume"}[config.Paused.ValueBool()]+" home "+id, err)
			return
		}
	}
	if problems := homeSettingsMismatches(config, home); len(problems) > 0 {
		// There is nothing to remove again: state gets what is stored, so
		// that the next plan shows the difference.
		stored := homeSettingsFromAPI(plan.HomeID, home)
		diags.Append(state.Set(ctx, &stored)...)
		diags.AddError("The API did not store the settings of the home as configured",
			storedDifferently(problems, "The home was changed to the stored values shown above."))
		return
	}
	applied := homeSettingsApplied(plan, home)
	diags.Append(state.Set(ctx, &applied)...)
}

// homeFound reports whether a home that is about to be written was read,
// and explains a home that is not there.
func homeFound(id string, err error, diags *diag.Diagnostics) bool {
	switch {
	case client.IsNotFound(err):
		diags.AddAttributeError(path.Root("home_id"), "Home not found",
			"This organization has no home with the ID "+id+".\n\n"+
				"Terraform cannot create a home: Home Assistant registers it when the WatchFor integration is set up there.")
		return false
	case err != nil:
		addAPIError(diags, "read home "+id, err)
		return false
	}
	return true
}

// homeSettingsFromAPI maps an API home to the model. The ID keeps the
// configuration's spelling.
func homeSettingsFromAPI(homeID types.String, h *client.Home) homeSettingsModel {
	return homeSettingsModel{
		ID:             types.StringValue(h.ID),
		HomeID:         homeID,
		Name:           types.StringValue(h.Name),
		SilenceSeconds: types.Int64Value(h.SilenceSeconds),
		QuietStart:     quietTimeFromAPI(h.QuietStart),
		QuietEnd:       quietTimeFromAPI(h.QuietEnd),
		DigestTime:     types.StringValue(h.DigestTime),
		GoneSeverity:   types.StringValue(h.GoneSeverity),
		Paused:         types.BoolValue(h.Paused()),
	}
}

// quietTimeFromAPI returns "" for no quiet window. A null could not be told
// from an argument that is left out, which means "not managed".
func quietTimeFromAPI(v *string) types.String {
	if v == nil {
		return types.StringValue("")
	}
	return types.StringValue(*v)
}

// homeSettingsApplied returns the state after a write: the plan, with the
// values the configuration left to the home filled in.
func homeSettingsApplied(plan homeSettingsModel, h *client.Home) homeSettingsModel {
	stored := homeSettingsFromAPI(plan.HomeID, h)
	fillUnknown(&plan.ID, stored.ID)
	fillUnknown(&plan.Name, stored.Name)
	fillUnknown(&plan.SilenceSeconds, stored.SilenceSeconds)
	fillUnknown(&plan.QuietStart, stored.QuietStart)
	fillUnknown(&plan.QuietEnd, stored.QuietEnd)
	fillUnknown(&plan.DigestTime, stored.DigestTime)
	fillUnknown(&plan.GoneSeverity, stored.GoneSeverity)
	fillUnknown(&plan.Paused, stored.Paused)
	return plan
}

// homeSettingsMismatches compares what the configuration set with what the
// API stored.
func homeSettingsMismatches(config homeSettingsModel, h *client.Home) []string {
	stored := homeSettingsFromAPI(config.HomeID, h)
	var out mismatchList
	out.check("name", config.Name, stored.Name)
	out.check("silence_seconds", config.SilenceSeconds, stored.SilenceSeconds)
	out.check("quiet_start", config.QuietStart, stored.QuietStart)
	out.check("quiet_end", config.QuietEnd, stored.QuietEnd)
	out.check("digest_time", config.DigestTime, stored.DigestTime)
	out.check("gone_severity", config.GoneSeverity, stored.GoneSeverity)
	out.check("paused", config.Paused, stored.Paused)
	return out
}

// configuredString is the PATCH field of a string the configuration may
// leave to the home: omitted when it does, or when nothing changes.
func configuredString(config, stored types.String) client.Nullable[string] {
	if !known(config) || config.Equal(stored) {
		return client.Nullable[string]{}
	}
	return client.Value(config.ValueString())
}

// homeSettingsChanges returns the PATCH body: what the configuration sets
// and the home has differently.
func homeSettingsChanges(config homeSettingsModel, h *client.Home) client.HomeUpdate {
	stored := homeSettingsFromAPI(config.HomeID, h)
	out := client.HomeUpdate{
		Name:         configuredString(config.Name, stored.Name),
		DigestTime:   configuredString(config.DigestTime, stored.DigestTime),
		GoneSeverity: configuredString(config.GoneSeverity, stored.GoneSeverity),
	}
	if known(config.SilenceSeconds) && !config.SilenceSeconds.Equal(stored.SilenceSeconds) {
		out.SilenceSeconds = client.Value(config.SilenceSeconds.ValueInt64())
	}
	// The window is sent as a whole; the API refuses half of one.
	if known(config.QuietStart) && known(config.QuietEnd) &&
		(!config.QuietStart.Equal(stored.QuietStart) || !config.QuietEnd.Equal(stored.QuietEnd)) {
		if config.QuietStart.ValueString() == "" {
			out.QuietStart, out.QuietEnd = client.Null[string](), client.Null[string]()
		} else {
			out.QuietStart = client.Value(config.QuietStart.ValueString())
			out.QuietEnd = client.Value(config.QuietEnd.ValueString())
		}
	}
	return out
}
