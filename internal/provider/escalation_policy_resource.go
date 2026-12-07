package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                   = (*escalationPolicyResource)(nil)
	_ resource.ResourceWithConfigure      = (*escalationPolicyResource)(nil)
	_ resource.ResourceWithImportState    = (*escalationPolicyResource)(nil)
	_ resource.ResourceWithValidateConfig = (*escalationPolicyResource)(nil)
)

type escalationPolicyResource struct {
	client *client.Client
}

func newEscalationPolicyResource() resource.Resource {
	return &escalationPolicyResource{}
}

type escalationPolicyModel struct {
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	RepeatCount  types.Int64  `tfsdk:"repeat_count"`
	Steps        types.List   `tfsdk:"step"`
	ForceDestroy types.Bool   `tfsdk:"force_destroy"`
}

type escalationStepModel struct {
	WaitMinutes types.Int64 `tfsdk:"wait_minutes"`
	Targets     types.List  `tfsdk:"target"`
}

type escalationTargetModel struct {
	ScheduleID types.Int64  `tfsdk:"schedule_id"`
	MemberID   types.String `tfsdk:"member_id"`
	ChannelID  types.Int64  `tfsdk:"channel_id"`
}

var (
	escalationTargetAttrTypes = map[string]attr.Type{
		"schedule_id": types.Int64Type,
		"member_id":   types.StringType,
		"channel_id":  types.Int64Type,
	}
	escalationTargetType    = types.ObjectType{AttrTypes: escalationTargetAttrTypes}
	escalationStepAttrTypes = map[string]attr.Type{
		"wait_minutes": types.Int64Type,
		"target":       types.ListType{ElemType: escalationTargetType},
	}
	escalationStepType = types.ObjectType{AttrTypes: escalationStepAttrTypes}
)

func (r *escalationPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_escalation_policy"
}

func (r *escalationPolicyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An escalation policy: who is paged about an incident, in which order, and how long each step waits for an acknowledgement.\n\n" +
			"A policy runs when an incident alerts a contact group that names it: set `escalation_policy_id` on a " +
			"[`watchfor_contact_group`](contact_group.md). A policy that no group names does nothing. " +
			"The [On-call](../guides/on-call.md) guide shows the whole chain.\n\n" +
			"A step pages its targets together. A target is whoever is on call on a schedule, one member, or a notification channel.\n\n" +
			"## A target that no longer exists\n\n" +
			"When a schedule, a member or a channel that a step pages is deleted outside Terraform, the step stays and pages nobody. " +
			"The provider shows that as drift: the target is missing from the refreshed state, and the plan proposes to add it again. " +
			"Applying that plan fails with an error that names the target, as long as it does not exist; create it again or remove it from the step.",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "ID of the policy. A whole number.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the policy, 1–100 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"repeat_count": schema.Int64Attribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "How many times the whole chain of steps runs again while the incident is not acknowledged, 0–5. " +
					"Left out, the policy keeps the value it has (a new policy does not repeat).",
				Validators:    []validator.Int64{int64validator.Between(0, 5)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"force_destroy": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Delete the policy even while a contact group uses it. The groups are detached: their incidents then notify the group's channels " +
					"without an escalation. Without it, destroying a policy that is in use fails. Not needed when the groups are in the same configuration: " +
					"Terraform detaches them first. The value that counts is the one in the state: apply a change of `force_destroy` before destroying. Default `false`.",
			},
		},
		// Blocks, not lists of objects: the names of a block's arguments
		// are checked, the names in an object value are not (see the
		// on-call schedule).
		Blocks: map[string]schema.Block{
			"step": schema.ListNestedBlock{
				MarkdownDescription: "A step. One to ten `step` blocks, in the order they run.",
				Validators:          []validator.List{listvalidator.IsRequired(), listvalidator.SizeAtMost(10)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"wait_minutes": schema.Int64Attribute{
							Required: true,
							MarkdownDescription: "Minutes to wait before this step pages its targets, 0–1440: after the incident opened for the first step, " +
								"after the previous step for the others. A step is skipped once the incident is acknowledged.",
							Validators: []validator.Int64{int64validator.Between(0, 1440)},
						},
					},
					Blocks: map[string]schema.Block{
						"target": schema.ListNestedBlock{
							MarkdownDescription: "Who the step pages. One to ten `target` blocks, all paged at the same time. " +
								"Each sets exactly one of `schedule_id`, `member_id` and `channel_id`.",
							Validators: []validator.List{listvalidator.IsRequired(), listvalidator.SizeAtMost(10)},
							NestedObject: schema.NestedBlockObject{
								Attributes: map[string]schema.Attribute{
									"schedule_id": schema.Int64Attribute{
										Optional:            true,
										MarkdownDescription: "ID of an on-call schedule: whoever is on call on it when the step runs.",
										Validators:          []validator.Int64{int64validator.AtLeast(1)},
									},
									"member_id": schema.StringAttribute{
										Optional:            true,
										MarkdownDescription: "ID of one member of the organization.",
										Validators:          []validator.String{memberIDValidator{}},
									},
									"channel_id": schema.Int64Attribute{
										Optional:            true,
										MarkdownDescription: "ID of a notification channel.",
										Validators:          []validator.Int64{int64validator.AtLeast(1)},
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

func (r *escalationPolicyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *escalationPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, ok := parseIntegerID(req.ID)
	if !ok {
		resp.Diagnostics.AddError("Invalid import ID", "An escalation policy is imported by its ID, a whole number such as 45. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// ValidateConfig checks that every target names exactly one thing to page.
// Unknown values are skipped: a target whose three IDs are all unknown or
// null except one that is unknown is fine.
func (r *escalationPolicyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config escalationPolicyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !known(config.Steps) {
		return
	}
	for i, stepValue := range config.Steps.Elements() {
		stepObject, ok := stepValue.(types.Object)
		if !ok || !known(stepObject) {
			continue
		}
		var step escalationStepModel
		if stepObject.As(ctx, &step, objectAsOptions).HasError() || !known(step.Targets) {
			continue
		}
		for j, targetValue := range step.Targets.Elements() {
			targetObject, ok := targetValue.(types.Object)
			if !ok || !known(targetObject) {
				continue
			}
			var target escalationTargetModel
			if targetObject.As(ctx, &target, objectAsOptions).HasError() {
				continue
			}
			set := 0
			for _, v := range []attr.Value{target.ScheduleID, target.MemberID, target.ChannelID} {
				if !v.IsNull() {
					set++
				}
			}
			if set != 1 {
				resp.Diagnostics.AddAttributeError(path.Root("step").AtListIndex(i).AtName("target").AtListIndex(j), "A target pages exactly one thing",
					fmt.Sprintf("Set exactly one of `schedule_id`, `member_id` and `channel_id`; this target sets %d. To page two things in one step, write two `target` blocks.", set))
			}
		}
	}
}

func (r *escalationPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan escalationPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	steps, diags := escalationStepsToAPI(ctx, plan.Steps)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := client.EscalationPolicyCreate{Name: plan.Name.ValueString(), Steps: steps}
	if known(plan.RepeatCount) {
		body.RepeatCount = plan.RepeatCount.ValueInt64Pointer()
	}

	created, err := r.client.CreateEscalationPolicy(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		addAPIError(&resp.Diagnostics, "create the escalation policy", err)
		return
	}
	state := escalationPolicyApplied(plan, created)
	if problems := escalationPolicyMismatches(plan, created); len(problems) > 0 {
		outcome := "The policy was not created."
		if err := r.client.DeleteEscalationPolicy(ctx, created.ID, false); err != nil {
			outcome = "The policy exists with the stored values shown above."
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the escalation policy that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the escalation policy as configured", storedDifferently(problems, outcome))
		return
	}
	// The API's warnings are not passed on here. A policy that was just
	// created has one, always the same: no contact group uses it yet. That
	// cannot be otherwise (a group can name the policy only once it has an
	// ID), and in a configuration the group follows in the same apply.
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *escalationPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state escalationPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	policy, err := r.client.GetEscalationPolicy(ctx, state.ID.ValueInt64())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("read escalation policy %d", state.ID.ValueInt64()), err)
		return
	}
	refreshed := escalationPolicyFromAPI(state, policy)
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *escalationPolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state escalationPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueInt64()

	var patch client.EscalationPolicyUpdate
	if !plan.Name.Equal(state.Name) {
		patch.Name = client.Value(plan.Name.ValueString())
	}
	if known(plan.RepeatCount) && !plan.RepeatCount.Equal(state.RepeatCount) {
		patch.RepeatCount = client.Value(plan.RepeatCount.ValueInt64())
	}
	if !plan.Steps.Equal(state.Steps) {
		// The API replaces the steps as a whole.
		steps, diags := escalationStepsToAPI(ctx, plan.Steps)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		patch.Steps = steps
	}
	if patch.IsEmpty() {
		// Only force_destroy changed: it lives in the state alone.
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}

	updated, err := r.client.UpdateEscalationPolicy(ctx, id, patch)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("update escalation policy %d", id), err)
		return
	}
	if gone := missingTargets(updated); len(gone) > 0 {
		// The API does not check again a target the policy already had:
		// it saves the step, and the step pages nobody. The state keeps
		// saying that the target is missing.
		actual := escalationPolicyFromAPI(plan, updated)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The escalation policy pages something that no longer exists", fmt.Sprintf(
			"Escalation policy %d was saved, but these targets do not exist any more, and the steps that name them page nobody:\n\n  - %s\n\n"+
				"Create the schedule, member or channel again, or remove the target from the step.", id, strings.Join(gone, "\n  - ")))
		return
	}
	if problems := escalationPolicyMismatches(plan, updated); len(problems) > 0 {
		actual := escalationPolicyFromAPI(plan, updated)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the escalation policy as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	addWarnings(&resp.Diagnostics, "Escalation policy saved with a warning", updated.Warnings)
	next := escalationPolicyApplied(plan, updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *escalationPolicyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state escalationPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueInt64()
	err := r.client.DeleteEscalationPolicy(ctx, id, state.ForceDestroy.ValueBool())
	if client.IsConflict(err) {
		resp.Diagnostics.AddError("The escalation policy is still in use", fmt.Sprintf(
			"The API refused to delete escalation policy %d: %s\n\n"+
				"Remove `escalation_policy_id` from those contact groups first. When they are in this configuration, Terraform does that by itself: "+
				"this error then means that a group outside the configuration uses the policy. To delete it anyway, set `force_destroy = true`, apply, "+
				"and destroy again; the groups are then detached.", id, apiMessage(err)))
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("delete escalation policy %d", id), err)
	}
}

// escalationPolicyFromAPI maps an API policy to the model. prior supplies
// force_destroy, which the API does not know.
func escalationPolicyFromAPI(prior escalationPolicyModel, p *client.EscalationPolicy) escalationPolicyModel {
	out := escalationPolicyModel{
		ID:           types.Int64Value(p.ID),
		Name:         types.StringValue(p.Name),
		RepeatCount:  types.Int64Value(p.RepeatCount),
		Steps:        escalationStepsFromAPI(p.Steps),
		ForceDestroy: types.BoolValue(false),
	}
	if known(prior.ForceDestroy) {
		out.ForceDestroy = prior.ForceDestroy
	}
	return out
}

// escalationPolicyApplied is the state after a write: the plan, with what
// only the server knows filled in.
func escalationPolicyApplied(plan escalationPolicyModel, p *client.EscalationPolicy) escalationPolicyModel {
	state := plan
	state.ID = types.Int64Value(p.ID)
	if plan.RepeatCount.IsUnknown() {
		state.RepeatCount = types.Int64Value(p.RepeatCount)
	}
	return state
}

// escalationPolicyMismatches compares what the configuration set with what
// the API stored.
func escalationPolicyMismatches(plan escalationPolicyModel, p *client.EscalationPolicy) []string {
	stored := escalationPolicyFromAPI(plan, p)
	var out mismatchList
	out.check("name", plan.Name, stored.Name)
	out.check("repeat_count", plan.RepeatCount, stored.RepeatCount)
	out.check("step", plan.Steps, stored.Steps)
	return out
}

// escalationStepsFromAPI maps the steps of an API policy to the list of the
// model.
//
// A target whose object no longer exists (the API returns it without a
// name, and it pages nobody) is left out. The state then differs from a
// configuration that still names it, which is the truth: the plan shows the
// target as missing instead of a policy that looks intact.
func escalationStepsFromAPI(steps []client.EscalationStep) types.List {
	elems := make([]attr.Value, 0, len(steps))
	for _, s := range steps {
		targets := make([]attr.Value, 0, len(s.Targets))
		for _, t := range s.Targets {
			if !t.Exists() {
				continue
			}
			target := map[string]attr.Value{
				"schedule_id": types.Int64Null(),
				"member_id":   types.StringNull(),
				"channel_id":  types.Int64Null(),
			}
			switch t.Type {
			case client.EscalationTargetSchedule:
				target["schedule_id"] = types.Int64PointerValue(t.ScheduleID)
			case client.EscalationTargetMember:
				target["member_id"] = types.StringPointerValue(t.UserID)
			case client.EscalationTargetChannel:
				target["channel_id"] = types.Int64PointerValue(t.ChannelID)
			default:
				// A target kind this version of the provider does not
				// know: it cannot be written back, so it is not claimed.
				continue
			}
			targets = append(targets, types.ObjectValueMust(escalationTargetAttrTypes, target))
		}
		elems = append(elems, types.ObjectValueMust(escalationStepAttrTypes, map[string]attr.Value{
			"wait_minutes": types.Int64Value(s.WaitMinutes),
			"target":       types.ListValueMust(escalationTargetType, targets),
		}))
	}
	return types.ListValueMust(escalationStepType, elems)
}

// missingTargets describes the targets of a policy whose object no longer
// exists.
func missingTargets(p *client.EscalationPolicy) []string {
	var out []string
	for i, s := range p.Steps {
		for _, t := range s.Targets {
			if t.Exists() {
				continue
			}
			what := "a target of an unknown kind"
			switch {
			case t.ScheduleID != nil:
				what = fmt.Sprintf("on-call schedule %d", *t.ScheduleID)
			case t.UserID != nil:
				what = "member " + *t.UserID
			case t.ChannelID != nil:
				what = fmt.Sprintf("notification channel %d", *t.ChannelID)
			}
			out = append(out, fmt.Sprintf("step %d: %s", i+1, what))
		}
	}
	return out
}

// escalationStepsToAPI is the `steps` of a create or update.
func escalationStepsToAPI(ctx context.Context, list types.List) ([]client.EscalationStepInput, diag.Diagnostics) {
	var steps []escalationStepModel
	diags := list.ElementsAs(ctx, &steps, false)
	if diags.HasError() {
		return nil, diags
	}
	out := make([]client.EscalationStepInput, 0, len(steps))
	for _, s := range steps {
		var targets []escalationTargetModel
		diags.Append(s.Targets.ElementsAs(ctx, &targets, false)...)
		step := client.EscalationStepInput{WaitMinutes: s.WaitMinutes.ValueInt64(), Targets: make([]client.EscalationTargetInput, 0, len(targets))}
		for _, t := range targets {
			switch {
			case known(t.ScheduleID):
				step.Targets = append(step.Targets, client.EscalationTargetInput{Type: client.EscalationTargetSchedule, ScheduleID: t.ScheduleID.ValueInt64Pointer()})
			case known(t.MemberID):
				step.Targets = append(step.Targets, client.EscalationTargetInput{Type: client.EscalationTargetMember, UserID: t.MemberID.ValueStringPointer()})
			case known(t.ChannelID):
				step.Targets = append(step.Targets, client.EscalationTargetInput{Type: client.EscalationTargetChannel, ChannelID: t.ChannelID.ValueInt64Pointer()})
			}
		}
		out = append(out, step)
	}
	return out, diags
}
