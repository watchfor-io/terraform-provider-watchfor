package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                   = (*homeAlertingResource)(nil)
	_ resource.ResourceWithConfigure      = (*homeAlertingResource)(nil)
	_ resource.ResourceWithImportState    = (*homeAlertingResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*homeAlertingResource)(nil)
	_ resource.ResourceWithValidateConfig = (*homeAlertingResource)(nil)
)

type homeAlertingResource struct {
	client *client.Client
}

func newHomeAlertingResource() resource.Resource {
	return &homeAlertingResource{}
}

type homeAlertingModel struct {
	ID                types.String `tfsdk:"id"`
	HomeID            types.String `tfsdk:"home_id"`
	Unreachable       types.Object `tfsdk:"unreachable"`
	Safety            types.Object `tfsdk:"safety"`
	DevicesOffline    types.Object `tfsdk:"devices_offline"`
	BatteriesLow      types.Object `tfsdk:"batteries_low"`
	BatteriesCritical types.Object `tfsdk:"batteries_critical"`
	System            types.Object `tfsdk:"system"`
	Watches           types.Object `tfsdk:"watches"`
	CheckOverrides    types.Set    `tfsdk:"check_override"`
	WithoutOverride   types.Set    `tfsdk:"checks_without_override"`
}

// homeRow is one row block of a homeAlertingModel. The block has the name
// the API has for the row.
type homeRow struct {
	key   string
	value *types.Object
}

func (m *homeAlertingModel) rows() []homeRow {
	return []homeRow{
		{"unreachable", &m.Unreachable},
		{"safety", &m.Safety},
		{"devices_offline", &m.DevicesOffline},
		{"batteries_low", &m.BatteriesLow},
		{"batteries_critical", &m.BatteriesCritical},
		{"system", &m.System},
		{"watches", &m.Watches},
	}
}

type homeRowModel struct {
	Enabled         types.Bool   `tfsdk:"enabled"`
	Urgency         types.String `tfsdk:"urgency"`
	ContactGroupIDs types.Set    `tfsdk:"contact_group_ids"`
	QuietHours      types.Bool   `tfsdk:"quiet_hours"`
}

type homeCheckOverrideModel struct {
	Key             types.String `tfsdk:"key"`
	Enabled         types.Bool   `tfsdk:"enabled"`
	Urgency         types.String `tfsdk:"urgency"`
	ContactGroupIDs types.Set    `tfsdk:"contact_group_ids"`
	QuietHours      types.Bool   `tfsdk:"quiet_hours"`
	GoneSeverity    types.String `tfsdk:"gone_severity"`
}

var (
	homeRowAttrTypes = map[string]attr.Type{
		"enabled":           types.BoolType,
		"urgency":           types.StringType,
		"contact_group_ids": types.SetType{ElemType: types.StringType},
		"quiet_hours":       types.BoolType,
	}
	homeCheckOverrideAttrTypes = map[string]attr.Type{
		"key":               types.StringType,
		"enabled":           types.BoolType,
		"urgency":           types.StringType,
		"contact_group_ids": types.SetType{ElemType: types.StringType},
		"quiet_hours":       types.BoolType,
		"gone_severity":     types.StringType,
	}
	homeCheckOverrideType = types.ObjectType{AttrTypes: homeCheckOverrideAttrTypes}
)

func (r *homeAlertingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_home_alerting"
}

func (r *homeAlertingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Who is told about what in a home, how urgently and when.\n\n" +
			"A home is one Home Assistant install. Home Assistant registers it, decides what it checks and judges what is a problem; WatchFor decides who is told. " +
			"The checks are in seven rows, one block each: `unreachable`, `safety`, `devices_offline`, `batteries_low`, `batteries_critical`, `system` and `watches`. " +
			"One check can differ from its row, with a `check_override` block.\n\n" +
			"This resource takes over the alerting of a home that exists:\n\n" +
			"- **Create** changes the rows and checks the configuration names. It never creates a home. There is nothing to import first, though importing works.\n" +
			"- **Only what the configuration sets is managed.** A row without a block, and an argument left out of a block, keep the setting they have, and a change of them " +
			"in the dashboard is not a difference.\n" +
			"- **Removing a row block, or destroying the resource, changes nothing in WatchFor.** A row always has a setting, so there is nothing to go back to. " +
			"Removing a `check_override` block does change something: what the block had set follows the row again.\n" +
			"- Declare it at most once per home. Two of them for the same home overwrite each other.\n\n" +
			"WatchFor keeps the home's alert rules in step with these settings. Do not manage those rules with `watchfor_alert_rule`: the next change of the alerting overwrites them.\n\n" +
			"A contact group that a home tells is in use, and WatchFor does not delete it. As destroying this resource leaves the rows as they are, a group that is destroyed with it " +
			"needs `force_destroy` ([`watchfor_contact_group`](contact_group.md)).\n\n" +
			"The name, the quiet window and the other settings of the home are a resource of their own, [`watchfor_home_settings`](home_settings.md).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the home; its alerting has no ID of its own.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"home_id": homeIDAttribute(),
			"checks_without_override": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "Keys of checks that follow their row in everything. A setting of its own that one of them has, for example from the dashboard, is removed, " +
					"and shows as a difference when it is made again. Not needed to undo a `check_override` block: removing the block does that.",
				Validators: []validator.Set{setvalidator.SizeAtMost(64), setvalidator.ValueStringsAre(homeCheckKeyValidator())},
			},
		},
		// Blocks, not nested attributes: Terraform and OpenTofu drop an unknown
		// name in an object value without a word, and a misspelled argument
		// here is an alarm that reaches nobody. The names of a block's
		// arguments are checked.
		Blocks: map[string]schema.Block{
			"unreachable":        homeRowBlock("Home Assistant gave no sign of life for the home's `silence_seconds`: no power, no internet, or Home Assistant is not running."),
			"safety":             homeRowBlock("Water leaks, smoke, gas and CO, doors and windows."),
			"devices_offline":    homeRowBlock("Devices Home Assistant cannot reach, and the Zigbee coordinator."),
			"batteries_low":      homeRowBlock("Batteries that are getting low."),
			"batteries_critical": homeRowBlock("Batteries that are nearly empty."),
			"system":             homeRowBlock("Home Assistant itself: backups, updates and repairs, and the machine it runs on."),
			"watches":            homeRowBlock("The checks someone added in Home Assistant."),
			"check_override": schema.SetNestedBlock{
				MarkdownDescription: "How one check differs from its row. One block per check, at most 64. An argument that is left out is not managed: it follows the row, " +
					"or whatever the check was given elsewhere.",
				Validators: []validator.Set{setvalidator.SizeAtMost(64)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"key": schema.StringAttribute{
							Required: true,
							MarkdownDescription: "Key of the check, e.g. `smoke_gas_co`. The [`watchfor_home`](../data-sources/home.md) data source lists the checks of a home with their keys. " +
								"A key the home does not have fails the apply.",
							Validators: []validator.String{homeCheckKeyValidator()},
						},
						"enabled": schema.BoolAttribute{Optional: true, MarkdownDescription: "Whether anyone is told about this check."},
						"urgency": schema.StringAttribute{
							Optional: true, MarkdownDescription: "`critical`, `warning` or `digest`, as in a row.",
							Validators: []validator.String{stringvalidator.OneOf(homeUrgencies...)},
						},
						"contact_group_ids": schema.SetAttribute{
							ElementType: types.StringType, Optional: true,
							MarkdownDescription: "IDs of the contact groups to tell instead of the row's, up to 20. An empty set tells nobody.",
							Validators:          homeContactGroupValidators(),
						},
						"quiet_hours": schema.BoolAttribute{Optional: true, MarkdownDescription: "Whether a warning waits for the end of the home's quiet window."},
						"gone_severity": schema.StringAttribute{
							Optional: true,
							MarkdownDescription: "How this check alerts when its sensors are gone from Home Assistant: `critical`, `warning`, `digest` or `off`. " +
								"Left out, the home's `gone_severity` applies.",
							Validators: []validator.String{stringvalidator.OneOf(homeGoneSeverities...)},
						},
					},
				},
			},
		},
	}
}

func homeRowBlock(covers string) schema.SingleNestedBlock {
	return schema.SingleNestedBlock{
		MarkdownDescription: covers + " Without the block the row is not managed.",
		Validators:          []validator.Object{notEmptyBlock{}},
		// UseNonNullStateForUnknown: the arguments are null in the state while
		// the block is not in the configuration, and are filled when it is
		// added.
		Attributes: map[string]schema.Attribute{
			"enabled": schema.BoolAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Whether anyone is told.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
			},
			"urgency": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "`critical` (sent at once, always), `warning` (sent at once, or held in the quiet window with `quiet_hours`) or `digest` (in the daily digest).",
				Validators:          []validator.String{stringvalidator.OneOf(homeUrgencies...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
			},
			"contact_group_ids": schema.SetAttribute{
				ElementType: types.StringType, Optional: true, Computed: true,
				MarkdownDescription: "IDs of the contact groups to tell, up to 20. An empty set tells nobody.",
				Validators:          homeContactGroupValidators(),
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseNonNullStateForUnknown()},
			},
			"quiet_hours": schema.BoolAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Whether a warning waits for the end of the home's quiet window. Critical alerts never wait.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
			},
		},
	}
}

func homeCheckKeyValidator() validator.String {
	return stringvalidator.RegexMatches(homeCheckKeyPattern, "must be the key of a check: lower-case letters, digits and `_`, up to 48 characters")
}

func homeContactGroupValidators() []validator.Set {
	return []validator.Set{setvalidator.SizeAtMost(20), setvalidator.ValueStringsAre(uuidValidator{})}
}

func (r *homeAlertingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *homeAlertingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importHome(ctx, "The alerting of a home is", req, resp)
}

// ValidateConfig checks what belongs together in the check_override blocks.
// Unknown values are skipped.
func (r *homeAlertingResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config homeAlertingModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	overrides, diags := homeCheckOverrides(ctx, config.CheckOverrides)
	resp.Diagnostics.Append(diags...)
	at := path.Root("check_override")
	without := setStrings(config.WithoutOverride)
	seen := map[string]bool{}
	for _, o := range overrides {
		if !known(o.Key) {
			continue
		}
		key := o.Key.ValueString()
		if seen[key] {
			resp.Diagnostics.AddAttributeError(at, "Several overrides of one check", "The check "+quoted(key)+" has more than one `check_override` block. Put everything into one.")
		}
		seen[key] = true
		if o.Enabled.IsNull() && o.Urgency.IsNull() && o.ContactGroupIDs.IsNull() && o.QuietHours.IsNull() && o.GoneSeverity.IsNull() {
			resp.Diagnostics.AddAttributeError(at, "Empty override",
				"The `check_override` block of the check "+quoted(key)+" sets nothing. Set at least one argument besides `key`. "+
					"For a check that must follow its row in everything, use `checks_without_override`.")
		}
		if slices.Contains(without, key) {
			resp.Diagnostics.AddAttributeError(path.Root("checks_without_override"), "Conflicting settings of one check",
				"The check "+quoted(key)+" is in `checks_without_override` and has a `check_override` block. It can have only one of them.")
		}
	}
}

// ModifyPlan says what removing a row block does, which the plan itself
// shows as a deletion.
func (r *homeAlertingResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return // create or destroy
	}
	var state, plan homeAlertingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !state.HomeID.Equal(plan.HomeID) {
		return
	}
	var dropped []string
	planned := plan.rows()
	for i, row := range state.rows() {
		if !row.value.IsNull() && planned[i].value.IsNull() {
			dropped = append(dropped, "`"+row.key+"`")
		}
	}
	if len(dropped) > 0 {
		resp.Diagnostics.AddWarning("Rows of the home's alerting are no longer managed",
			"The configuration of home "+plan.HomeID.ValueString()+" has no block any more for: "+strings.Join(dropped, ", ")+". "+
				"These rows keep the setting they have in WatchFor. To switch a row off, keep its block with `enabled = false`.")
	}
}

func (r *homeAlertingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config homeAlertingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, plan, config, types.SetNull(homeCheckOverrideType), &resp.State, &resp.Diagnostics)
}

func (r *homeAlertingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state homeAlertingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.HomeID.ValueString()
	alerting, err := r.client.GetHomeAlerting(ctx, id)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // the home was deleted
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the alerting of home "+id, err)
		return
	}
	refreshed, diags := homeAlertingFromAPI(ctx, state, alerting, state.ID.IsNull())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *homeAlertingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, config, state homeAlertingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(ctx, plan, config, state.CheckOverrides, &resp.State, &resp.Diagnostics)
}

// Delete only stops managing the alerting: a row always has a setting, and
// a home whose alarms went quiet because a resource was removed would be
// the worst of the choices.
func (r *homeAlertingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state homeAlertingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.AddWarning("The alerting of the home is unchanged",
		"The rows and checks of home "+state.HomeID.ValueString()+" keep the settings they have, including the contact groups they tell. Terraform no longer manages them.")
}

// write brings the alerting the configuration sets to the home. prior is
// the check_override blocks of the state: what they set and the
// configuration no longer does goes back to the row.
func (r *homeAlertingResource) write(ctx context.Context, plan, config homeAlertingModel, prior types.Set, state stateSetter, diags *diag.Diagnostics) {
	id := plan.HomeID.ValueString()
	stored, err := r.client.GetHomeAlerting(ctx, id)
	if !homeFound(id, err, diags) {
		return
	}
	want, d := homeAlertingWanted(ctx, config)
	diags.Append(d...)
	had, d := homeCheckOverrides(ctx, prior)
	diags.Append(d...)
	if diags.HasError() {
		return
	}
	if missing := want.unknownChecks(stored); len(missing) > 0 {
		diags.AddAttributeError(path.Root("check_override"), "Not checks of this home",
			fmt.Sprintf("Home %s has no check with these keys: %s.\n\nHome Assistant decides what a home checks: a check can be added, removed or renamed there. "+
				"The home has now: %s.", id, strings.Join(missing, ", "), strings.Join(homeCheckKeys(stored), ", ")))
		return
	}
	for _, change := range homeAlertingChanges(want, had, stored) {
		stored, err = r.client.UpdateHomeAlerting(ctx, id, change)
		if err != nil {
			addAPIError(diags, "change the alerting of home "+id, err)
			return
		}
	}
	if problems := homeAlertingMismatches(want, stored); len(problems) > 0 {
		// There is nothing to remove again: state gets what is stored, so
		// that the next plan shows the difference.
		actual, d := homeAlertingFromAPI(ctx, plan, stored, false)
		diags.Append(d...)
		diags.Append(state.Set(ctx, &actual)...)
		diags.AddError("The API did not store the alerting of the home as configured",
			storedDifferently(problems, "The home was changed to the stored values shown above."))
		return
	}
	applied, d := homeAlertingApplied(ctx, plan, stored)
	diags.Append(d...)
	if diags.HasError() {
		return
	}
	diags.Append(state.Set(ctx, &applied)...)
}
