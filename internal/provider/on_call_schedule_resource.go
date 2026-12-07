package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                   = (*onCallScheduleResource)(nil)
	_ resource.ResourceWithConfigure      = (*onCallScheduleResource)(nil)
	_ resource.ResourceWithImportState    = (*onCallScheduleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*onCallScheduleResource)(nil)
)

type onCallScheduleResource struct {
	client *client.Client
}

func newOnCallScheduleResource() resource.Resource {
	return &onCallScheduleResource{}
}

type onCallScheduleModel struct {
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Timezone     types.String `tfsdk:"timezone"`
	Enabled      types.Bool   `tfsdk:"enabled"`
	Layers       types.List   `tfsdk:"layer"`
	ForceDisable types.Bool   `tfsdk:"force_disable"`
	ForceDestroy types.Bool   `tfsdk:"force_destroy"`
}

type onCallLayerModel struct {
	Rotation       types.String `tfsdk:"rotation"`
	IntervalDays   types.Int64  `tfsdk:"interval_days"`
	HandoffTime    types.String `tfsdk:"handoff_time"`
	AnchorDate     types.String `tfsdk:"anchor_date"`
	ParticipantIDs types.List   `tfsdk:"participant_ids"`
	Restrictions   types.Object `tfsdk:"restrictions"`
}

type onCallRestrictionsModel struct {
	Start types.String `tfsdk:"start"`
	End   types.String `tfsdk:"end"`
	Days  types.Set    `tfsdk:"days"`
}

const rotationCustom = "custom"

var (
	onCallRestrictionsAttrTypes = map[string]attr.Type{
		"start": types.StringType,
		"end":   types.StringType,
		"days":  types.SetType{ElemType: types.Int64Type},
	}
	onCallLayerAttrTypes = map[string]attr.Type{
		"rotation":        types.StringType,
		"interval_days":   types.Int64Type,
		"handoff_time":    types.StringType,
		"anchor_date":     types.StringType,
		"participant_ids": types.ListType{ElemType: types.StringType},
		"restrictions":    types.ObjectType{AttrTypes: onCallRestrictionsAttrTypes},
	}
	onCallLayerType = types.ObjectType{AttrTypes: onCallLayerAttrTypes}
)

func (r *onCallScheduleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_on_call_schedule"
}

func (r *onCallScheduleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An on-call schedule: who is on call when. A schedule is a time zone and one to five rotation layers (`layer` blocks); each layer hands the shift " +
			"from one member to the next, in the order of `participant_ids`.\n\n" +
			"A schedule pages nobody by itself. An [escalation policy](escalation_policy.md) names it in a step, and a " +
			"[contact group](contact_group.md) starts the policy. The [On-call](../guides/on-call.md) guide shows the whole chain.\n\n" +
			"Participants are members of the organization, people with an account. Look their IDs up with the " +
			"[`watchfor_member`](../data-sources/member.md) data source. Members are invited in the dashboard.\n\n" +
			"The number of schedules is limited by the plan (`watchfor_plan`).",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "ID of the schedule. A whole number.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the schedule, 1–100 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"timezone": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "IANA time zone the handoff times are in, in its exact spelling: `Europe/Vilnius`, `America/New_York`, `UTC`. " +
					"Names are case-sensitive, and a fixed offset such as `+02:00` is not a time zone. The provider checks the name at plan time.",
				Validators: []validator.String{timeZoneValidator{}},
			},
			"enabled": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether the schedule is in use. Switched off, nobody is on call on it, and it still counts against the plan's schedules. " +
					"Left out, the schedule keeps the state it has (a new schedule is on). Switching off a schedule that an escalation policy pages needs `force_disable`.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"force_disable": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Allow `enabled = false` while an escalation policy pages the schedule. The steps that page it then page nobody, " +
					"which the API reports in a warning. Without it, switching off a schedule that is paged fails. Default `false`.",
			},
			"force_destroy": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Delete the schedule even while an escalation policy pages it. The steps that page it stay, and page nobody. " +
					"Without it, destroying a schedule that is paged fails. Not needed when the policies are in the same configuration: Terraform changes or " +
					"destroys them first. The value that counts is the one in the state: apply a change of `force_destroy` before destroying. Default `false`.",
			},
		},
		// Blocks, not a list of objects: Terraform and OpenTofu drop an
		// unknown name in an object value without a word, and a misspelled
		// `restrictions` would silently put someone on call around the
		// clock. The names of a block's arguments are checked.
		Blocks: map[string]schema.Block{
			"layer": schema.ListNestedBlock{
				MarkdownDescription: "A rotation layer. One to five `layer` blocks, and their order matters: where two layers cover the same time, the later one wins. " +
					"A typical schedule has one layer; a second one overrides it for part of the week (nights, weekends).",
				Validators: []validator.List{listvalidator.IsRequired(), listvalidator.SizeAtMost(5)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"rotation": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "How long one turn is: `daily`, `weekly`, or `custom` (then `interval_days` says how many days).",
							Validators:          []validator.String{stringvalidator.OneOf("daily", "weekly", rotationCustom)},
						},
						"interval_days": schema.Int64Attribute{
							Optional:            true,
							MarkdownDescription: "Days per turn, 1–90. Required with `rotation = \"custom\"`, and not accepted with `daily` or `weekly`.",
							Validators:          []validator.Int64{int64validator.Between(1, 90)},
						},
						"handoff_time": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "Time of day the shift passes to the next participant, `HH:MM` (24 h) in the schedule's time zone.",
							Validators:          []validator.String{clockTimeValidator{}},
						},
						"anchor_date": schema.StringAttribute{
							Required: true,
							MarkdownDescription: "Date the rotation counts from, `YYYY-MM-DD`: on this day, at `handoff_time`, the first participant starts. " +
								"The date can be in the past; it fixes who is on call on every later day.",
							Validators: []validator.String{calendarDateValidator{}},
						},
						"participant_ids": schema.ListAttribute{
							ElementType: types.StringType,
							Required:    true,
							MarkdownDescription: "IDs of the members who take turns, 1–50, in rotation order. Each must be a member of the organization. " +
								"A member can be in the list once.",
							Validators: []validator.List{
								listvalidator.SizeBetween(1, 50),
								listvalidator.UniqueValues(),
								listvalidator.ValueStringsAre(memberIDValidator{}),
							},
						},
					},
					Blocks: map[string]schema.Block{
						"restrictions": schema.SingleNestedBlock{
							MarkdownDescription: "Limits the layer to part of the week. Without the block, the layer covers all of it. " +
								"Set `start` and `end`, `days`, or all three.",
							Attributes: map[string]schema.Attribute{
								"start": schema.StringAttribute{
									Optional:            true,
									MarkdownDescription: "Time of day the layer starts to cover, `HH:MM`. Requires `end`. A `start` after `end` runs past midnight (`18:00` to `08:00`).",
									Validators:          []validator.String{clockTimeValidator{}, stringvalidator.AlsoRequires(path.MatchRelative().AtParent().AtName("end"))},
								},
								"end": schema.StringAttribute{
									Optional:            true,
									MarkdownDescription: "Time of day the layer stops to cover, `HH:MM`. Requires `start`.",
									Validators:          []validator.String{clockTimeValidator{}, stringvalidator.AlsoRequires(path.MatchRelative().AtParent().AtName("start"))},
								},
								"days": schema.SetAttribute{
									ElementType:         types.Int64Type,
									Optional:            true,
									MarkdownDescription: "Days of the week the layer covers, as ISO weekday numbers: 1 = Monday … 7 = Sunday. Left out, every day.",
									Validators: []validator.Set{
										setvalidator.SizeAtLeast(1),
										setvalidator.ValueInt64sAre(int64validator.Between(1, 7)),
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func (r *onCallScheduleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *onCallScheduleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, ok := parseIntegerID(req.ID)
	if !ok {
		resp.Diagnostics.AddError("Invalid import ID", "An on-call schedule is imported by its ID, a whole number such as 40. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// parseIntegerID parses the ID of an object whose IDs are whole numbers.
func parseIntegerID(s string) (int64, bool) {
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0
}

// ValidateConfig checks what one attribute's validator cannot: what belongs
// together inside a layer. Unknown values are skipped.
func (r *onCallScheduleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config onCallScheduleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !known(config.Layers) {
		return
	}
	for i, elem := range config.Layers.Elements() {
		object, ok := elem.(types.Object)
		if !ok || !known(object) {
			continue
		}
		var layer onCallLayerModel
		if object.As(ctx, &layer, objectAsOptions).HasError() {
			continue
		}
		at := path.Root("layer").AtListIndex(i)
		if known(layer.Rotation) {
			custom := layer.Rotation.ValueString() == rotationCustom
			switch {
			case custom && layer.IntervalDays.IsNull():
				resp.Diagnostics.AddAttributeError(at.AtName("interval_days"), "Missing interval of a custom rotation",
					"A layer with `rotation = \"custom\"` needs `interval_days`: how many days one turn lasts (1–90).")
			case !custom && known(layer.IntervalDays):
				resp.Diagnostics.AddAttributeError(at.AtName("interval_days"), "interval_days is for custom rotations",
					fmt.Sprintf("A `%s` rotation turns every %s; the API ignores `interval_days` for it. Remove the attribute, or use `rotation = \"custom\"`.",
						layer.Rotation.ValueString(), map[bool]string{true: "day", false: "7 days"}[layer.Rotation.ValueString() == "daily"]))
			}
		}
		if known(layer.Restrictions) {
			var restrictions onCallRestrictionsModel
			if !layer.Restrictions.As(ctx, &restrictions, objectAsOptions).HasError() &&
				restrictions.Start.IsNull() && restrictions.End.IsNull() && restrictions.Days.IsNull() {
				resp.Diagnostics.AddAttributeError(at.AtName("restrictions"), "Empty restrictions",
					"`restrictions` limits the layer to part of the week: set `start` and `end`, `days`, or all three. To cover the whole week, remove the block.")
			}
		}
	}
}

func (r *onCallScheduleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan onCallScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	layers, diags := onCallLayersToAPI(ctx, plan.Layers)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := client.OnCallScheduleCreate{Name: plan.Name.ValueString(), Timezone: plan.Timezone.ValueString(), Layers: layers}
	if known(plan.Enabled) {
		body.Enabled = plan.Enabled.ValueBoolPointer()
	}

	created, err := r.client.CreateOnCallSchedule(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		addAPIError(&resp.Diagnostics, "create the on-call schedule", err)
		return
	}
	state := onCallScheduleApplied(plan, created)
	if problems := onCallScheduleMismatches(plan, created); len(problems) > 0 {
		outcome := "The schedule was not created."
		if _, err := r.client.DeleteOnCallSchedule(ctx, created.ID, false); err != nil {
			outcome = "The schedule exists with the stored values shown above."
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the on-call schedule that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the on-call schedule as configured", storedDifferently(problems, outcome))
		return
	}
	addWarnings(&resp.Diagnostics, "On-call schedule saved with a warning", created.Warnings)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *onCallScheduleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state onCallScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	schedule, err := r.client.GetOnCallSchedule(ctx, state.ID.ValueInt64())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("read on-call schedule %d", state.ID.ValueInt64()), err)
		return
	}
	refreshed := onCallScheduleFromAPI(state, schedule)
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *onCallScheduleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state onCallScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueInt64()

	var patch client.OnCallScheduleUpdate
	if !plan.Name.Equal(state.Name) {
		patch.Name = client.Value(plan.Name.ValueString())
	}
	if !plan.Timezone.Equal(state.Timezone) {
		patch.Timezone = client.Value(plan.Timezone.ValueString())
	}
	switchOff := false
	if known(plan.Enabled) && !plan.Enabled.Equal(state.Enabled) {
		patch.Enabled = client.Value(plan.Enabled.ValueBool())
		switchOff = !plan.Enabled.ValueBool()
	}
	if !plan.Layers.Equal(state.Layers) {
		// The API replaces the layers as a whole.
		layers, diags := onCallLayersToAPI(ctx, plan.Layers)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		patch.Layers = layers
	}
	if patch.IsEmpty() {
		// Only force_disable or force_destroy changed: they live in the
		// state alone.
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}

	// Never forced silently: only when the configuration says so, and only
	// for the request that switches the schedule off.
	updated, err := r.client.UpdateOnCallSchedule(ctx, id, patch, switchOff && plan.ForceDisable.ValueBool())
	if err != nil {
		if client.IsConflict(err) && switchOff {
			resp.Diagnostics.AddError("The on-call schedule is still paged", fmt.Sprintf(
				"The API refused to switch off on-call schedule %d: %s\n\n"+
					"Switched off, the escalation steps that page this schedule page nobody. Remove the schedule from those steps first, "+
					"or set `force_disable = true` to switch it off anyway.", id, apiMessage(err)))
			return
		}
		addAPIError(&resp.Diagnostics, fmt.Sprintf("update on-call schedule %d", id), err)
		return
	}
	if problems := onCallScheduleMismatches(plan, updated); len(problems) > 0 {
		actual := onCallScheduleFromAPI(plan, updated)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the on-call schedule as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	addWarnings(&resp.Diagnostics, "On-call schedule saved with a warning", updated.Warnings)
	next := onCallScheduleApplied(plan, updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *onCallScheduleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state onCallScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueInt64()
	warnings, err := r.client.DeleteOnCallSchedule(ctx, id, state.ForceDestroy.ValueBool())
	if client.IsConflict(err) {
		resp.Diagnostics.AddError("The on-call schedule is still paged", fmt.Sprintf(
			"The API refused to delete on-call schedule %d: %s\n\n"+
				"Remove the schedule from the steps of those escalation policies first. When they are in this configuration, Terraform does that by itself: "+
				"this error then means that a policy outside the configuration pages the schedule. To delete it anyway, set `force_destroy = true`, apply, "+
				"and destroy again; the steps then page nobody.", id, apiMessage(err)))
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("delete on-call schedule %d", id), err)
		return
	}
	addWarnings(&resp.Diagnostics, "On-call schedule deleted with a warning", warnings)
}

// addWarnings passes the warnings of a write answer on to the user.
func addWarnings(diags *diag.Diagnostics, summary string, warnings []string) {
	for _, w := range warnings {
		diags.AddWarning(summary, w)
	}
}

// onCallScheduleFromAPI maps an API schedule to the model. prior supplies
// what the API does not know: the two force attributes, and how the
// configuration spells "every day".
func onCallScheduleFromAPI(prior onCallScheduleModel, s *client.OnCallSchedule) onCallScheduleModel {
	out := onCallScheduleModel{
		ID:           types.Int64Value(s.ID),
		Name:         types.StringValue(s.Name),
		Timezone:     types.StringValue(s.Timezone),
		Enabled:      types.BoolValue(s.Enabled),
		Layers:       onCallLayersFromAPI(s.Layers),
		ForceDisable: types.BoolValue(false),
		ForceDestroy: types.BoolValue(false),
	}
	if known(prior.ForceDisable) {
		out.ForceDisable = prior.ForceDisable
	}
	if known(prior.ForceDestroy) {
		out.ForceDestroy = prior.ForceDestroy
	}
	return out
}

// onCallScheduleApplied is the state after a write: the plan, with what
// only the server knows filled in.
func onCallScheduleApplied(plan onCallScheduleModel, s *client.OnCallSchedule) onCallScheduleModel {
	state := plan
	state.ID = types.Int64Value(s.ID)
	if plan.Enabled.IsUnknown() {
		state.Enabled = types.BoolValue(s.Enabled)
	}
	return state
}

// onCallScheduleMismatches compares what the configuration set with what
// the API stored.
func onCallScheduleMismatches(plan onCallScheduleModel, s *client.OnCallSchedule) []string {
	stored := onCallScheduleFromAPI(plan, s)
	var out mismatchList
	out.check("name", plan.Name, stored.Name)
	out.check("timezone", plan.Timezone, stored.Timezone)
	out.check("enabled", plan.Enabled, stored.Enabled)
	out.check("layer", plan.Layers, stored.Layers)
	return out
}

// onCallLayersFromAPI maps the layers of an API schedule to the list of the
// model. The API's own defaults are left out so that they match a
// configuration that does not set them: interval_days of a daily or weekly
// rotation (always 1 and 7), restrictions that restrict nothing, and the
// empty list of days that means "every day".
func onCallLayersFromAPI(layers []client.OnCallLayer) types.List {
	elems := make([]attr.Value, 0, len(layers))
	for _, l := range layers {
		interval := types.Int64Null()
		if l.Rotation == rotationCustom {
			interval = types.Int64Value(l.IntervalDays)
		}
		restrictions := types.ObjectNull(onCallRestrictionsAttrTypes)
		if rs := l.Restrictions; rs != nil && (rs.Start != nil || rs.End != nil || len(rs.Days) > 0) {
			days := types.SetNull(types.Int64Type)
			if len(rs.Days) > 0 {
				values := make([]attr.Value, 0, len(rs.Days))
				for _, d := range rs.Days {
					values = append(values, types.Int64Value(d))
				}
				days = types.SetValueMust(types.Int64Type, values)
			}
			restrictions = types.ObjectValueMust(onCallRestrictionsAttrTypes, map[string]attr.Value{
				"start": types.StringPointerValue(rs.Start),
				"end":   types.StringPointerValue(rs.End),
				"days":  days,
			})
		}
		participants := make([]attr.Value, 0, len(l.ParticipantIDs))
		for _, id := range l.ParticipantIDs {
			participants = append(participants, types.StringValue(id))
		}
		elems = append(elems, types.ObjectValueMust(onCallLayerAttrTypes, map[string]attr.Value{
			"rotation":        types.StringValue(l.Rotation),
			"interval_days":   interval,
			"handoff_time":    types.StringValue(l.HandoffTime),
			"anchor_date":     types.StringValue(l.AnchorDate),
			"participant_ids": types.ListValueMust(types.StringType, participants),
			"restrictions":    restrictions,
		}))
	}
	return types.ListValueMust(onCallLayerType, elems)
}

// onCallLayersToAPI is the `layers` of a create or update.
func onCallLayersToAPI(ctx context.Context, list types.List) ([]client.OnCallLayerInput, diag.Diagnostics) {
	var layers []onCallLayerModel
	diags := list.ElementsAs(ctx, &layers, false)
	if diags.HasError() {
		return nil, diags
	}
	out := make([]client.OnCallLayerInput, 0, len(layers))
	for _, l := range layers {
		in := client.OnCallLayerInput{
			Rotation:     l.Rotation.ValueString(),
			HandoffTime:  l.HandoffTime.ValueStringPointer(),
			AnchorDate:   l.AnchorDate.ValueString(),
			Participants: listStrings(l.ParticipantIDs),
		}
		if known(l.IntervalDays) {
			in.IntervalDays = l.IntervalDays.ValueInt64Pointer()
		}
		if known(l.Restrictions) {
			var rs onCallRestrictionsModel
			diags.Append(l.Restrictions.As(ctx, &rs, objectAsOptions)...)
			restrictions := &client.OnCallRestrictionsInput{
				Start: rs.Start.ValueStringPointer(),
				End:   rs.End.ValueStringPointer(),
			}
			if known(rs.Days) {
				diags.Append(rs.Days.ElementsAs(ctx, &restrictions.Days, false)...)
			}
			in.Restrictions = restrictions
		}
		out = append(out, in)
	}
	return out, diags
}
