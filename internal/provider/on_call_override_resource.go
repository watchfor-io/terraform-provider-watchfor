package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                   = (*onCallOverrideResource)(nil)
	_ resource.ResourceWithConfigure      = (*onCallOverrideResource)(nil)
	_ resource.ResourceWithImportState    = (*onCallOverrideResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*onCallOverrideResource)(nil)
	_ resource.ResourceWithValidateConfig = (*onCallOverrideResource)(nil)
)

// maxOverride is the longest period an override can cover.
const maxOverride = 90 * 24 * time.Hour

type onCallOverrideResource struct {
	client *client.Client
	// now is the clock; a test can set it.
	now func() time.Time
}

func newOnCallOverrideResource() resource.Resource {
	return &onCallOverrideResource{now: time.Now}
}

type onCallOverrideModel struct {
	ID         types.Int64       `tfsdk:"id"`
	ScheduleID types.Int64       `tfsdk:"schedule_id"`
	MemberID   types.String      `tfsdk:"member_id"`
	From       timetypes.RFC3339 `tfsdk:"from"`
	Until      timetypes.RFC3339 `tfsdk:"until"`
}

func (r *onCallOverrideResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_on_call_override"
}

func (r *onCallOverrideResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An override of an on-call schedule: one member is on call from `from` until `until`, whatever the rotation says.\n\n" +
			"**Most overrides do not belong in Terraform.** Someone swaps a shift on Tuesday afternoon; that is done in the dashboard or the app, in a minute, " +
			"by the people concerned. Manage an override here when it is known in advance and should be reviewed like the rest of the configuration: " +
			"cover for planned leave, a public holiday, a release weekend, a change freeze during which one person takes every page.\n\n" +
			"An override cannot be changed, only deleted and created again: every argument replaces the resource.\n\n" +
			"## When the override has ended\n\n" +
			"The API lists the overrides of a schedule that are running or still ahead. One that has ended is no longer there. " +
			"The provider keeps an ended override in the state as it is: the plan stays empty, and nothing is created again. " +
			"Remove the block from the configuration when convenient; destroying an ended override does nothing and succeeds. " +
			"An override that disappears *before* its end was deleted outside Terraform, and the next plan creates it again for the time that is left.",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "ID of the override. A whole number.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"schedule_id": schema.Int64Attribute{
				Required:            true,
				MarkdownDescription: "ID of the on-call schedule. Changing it replaces the override.",
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"member_id": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "ID of the member who is on call for the period. The API refuses an override for a member who is on call for the whole period anyway. " +
					"Changing it replaces the override.",
				Validators:    []validator.String{memberIDValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"from": schema.StringAttribute{
				CustomType: timetypes.RFC3339Type{},
				Required:   true,
				MarkdownDescription: "Start of the period, RFC 3339 with an offset: `2026-12-24T08:00:00+02:00` or `2026-12-24T06:00:00Z`. " +
					"The same instant written another way is not a change. Changing it replaces the override.",
				PlanModifiers: []planmodifier.String{sameInstantModifier{}, stringplanmodifier.RequiresReplace()},
			},
			"until": schema.StringAttribute{
				CustomType: timetypes.RFC3339Type{},
				Required:   true,
				MarkdownDescription: "End of the period, RFC 3339 with an offset. After `from`, at most 90 days after it, and in the future when the override is created. " +
					"Changing it replaces the override.",
				PlanModifiers: []planmodifier.String{sameInstantModifier{}, stringplanmodifier.RequiresReplace()},
			},
		},
	}
}

func (r *onCallOverrideResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

// ImportState takes <schedule_id>/<override_id>.
func (r *onCallOverrideResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	scheduleText, overrideText, found := strings.Cut(req.ID, "/")
	scheduleID, okSchedule := parseIntegerID(scheduleText)
	overrideID, okOverride := parseIntegerID(overrideText)
	if !found || !okSchedule || !okOverride {
		resp.Diagnostics.AddError("Invalid import ID",
			"An on-call override is imported by <schedule_id>/<override_id>, two whole numbers such as 40/44. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("schedule_id"), scheduleID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), overrideID)...)
}

// ValidateConfig checks the period as far as it can be checked without a
// clock: the end is after the start, and at most 90 days after it.
func (r *onCallOverrideResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config onCallOverrideModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !known(config.From) || !known(config.Until) {
		return
	}
	from, d1 := config.From.ValueRFC3339Time()
	until, d2 := config.Until.ValueRFC3339Time()
	if d1.HasError() || d2.HasError() {
		return // reported by the type
	}
	switch {
	case !until.After(from):
		resp.Diagnostics.AddAttributeError(path.Root("until"), "The override ends before it starts",
			fmt.Sprintf("`until` (%s) must be after `from` (%s).", config.Until.ValueString(), config.From.ValueString()))
	case until.Sub(from) > maxOverride:
		resp.Diagnostics.AddAttributeError(path.Root("until"), "The override is longer than 90 days",
			fmt.Sprintf("An override can cover at most 90 days; this one covers %d. For a longer change, edit the rotation of the schedule.",
				int(until.Sub(from).Hours()/24)))
	}
}

// ModifyPlan refuses to create an override that has already ended. It is a
// plan-time check and not a validator, because a configuration may contain
// an override that ended after it was created: that one is in the state,
// and is left alone.
func (r *onCallOverrideResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return // destroy
	}
	var plan onCallOverrideModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !known(plan.Until) {
		return
	}
	creating := req.State.Raw.IsNull()
	if !creating {
		var state onCallOverrideModel
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		// A changed argument replaces the override, which creates one.
		creating = !plan.ScheduleID.Equal(state.ScheduleID) || !plan.MemberID.Equal(state.MemberID) ||
			!sameInstant(plan.From.ValueString(), state.From.ValueString()) || !sameInstant(plan.Until.ValueString(), state.Until.ValueString())
	}
	if !creating {
		return
	}
	until, diags := plan.Until.ValueRFC3339Time()
	if diags.HasError() {
		return
	}
	if !until.After(r.now()) {
		resp.Diagnostics.AddAttributeError(path.Root("until"), "The override has already ended",
			fmt.Sprintf("`until` (%s) is in the past, and an override that has ended cannot be created. Remove the resource, or give it a period that is still ahead.",
				plan.Until.ValueString()))
	}
}

func (r *onCallOverrideResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan onCallOverrideModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	scheduleID := plan.ScheduleID.ValueInt64()
	created, err := r.client.CreateOnCallOverride(ctx, scheduleID, client.OnCallOverrideCreate{
		UserID: plan.MemberID.ValueString(),
		From:   plan.From.ValueString(),
		Until:  plan.Until.ValueString(),
	}, client.NewIdempotencyKey())
	if err != nil {
		if client.IsConflict(err) {
			resp.Diagnostics.AddError("The period already has an override", fmt.Sprintf(
				"The API refused to add the override to on-call schedule %d: %s\n\n"+
					"A schedule can have one override at a time. Change the period, or bring the existing override under Terraform: "+
					"terraform import <address> %d/<override id>. The `watchfor_on_call_schedule` data source lists the overrides of a schedule.",
				scheduleID, apiMessage(err), scheduleID))
			return
		}
		addAPIError(&resp.Diagnostics, fmt.Sprintf("add the override to on-call schedule %d", scheduleID), err)
		return
	}

	state := plan
	state.ID = types.Int64Value(created.ID)
	if problems := onCallOverrideMismatches(plan, created); len(problems) > 0 {
		outcome := "The override was not created."
		if err := r.client.DeleteOnCallOverride(ctx, scheduleID, created.ID); err != nil {
			outcome = "The override exists with the stored values shown above."
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the override that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the override as configured", storedDifferently(problems, outcome))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *onCallOverrideResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state onCallOverrideModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	scheduleID, id := state.ScheduleID.ValueInt64(), state.ID.ValueInt64()
	importing := state.MemberID.IsNull()

	override, err := r.client.FindOnCallOverride(ctx, scheduleID, id)
	if client.IsNotFound(err) {
		if importing {
			resp.Diagnostics.AddError("On-call schedule not found", fmt.Sprintf("This organization has no on-call schedule with the ID %d.", scheduleID))
			return
		}
		resp.State.RemoveResource(ctx) // the schedule is gone, and its overrides with it
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("read on-call schedule %d", scheduleID), err)
		return
	}

	if override == nil {
		// Not listed: the override has ended, or it was deleted.
		if importing {
			resp.Diagnostics.AddError("On-call override not found", fmt.Sprintf(
				"On-call schedule %d has no override with the ID %d that is running or still ahead. An override that has ended cannot be imported: "+
					"the API no longer returns it.", scheduleID, id))
			return
		}
		if until, diags := state.Until.ValueRFC3339Time(); !diags.HasError() && !until.After(r.now()) {
			// It ran its course. There is nothing left to manage, and
			// nothing to create again: the state stays as it is.
			return
		}
		resp.State.RemoveResource(ctx) // deleted before its end, outside Terraform
		return
	}

	refreshed := onCallOverrideModel{
		ID:         types.Int64Value(override.ID),
		ScheduleID: types.Int64Value(scheduleID),
		MemberID:   types.StringValue(override.User.ID),
		From:       instantFromAPI(&override.From, state.From),
		Until:      instantFromAPI(&override.Until, state.Until),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

// Update is never called: every argument replaces the resource.
func (r *onCallOverrideResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan onCallOverrideModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *onCallOverrideResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state onCallOverrideModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// An override that has ended, or was deleted, is a 404, which the
	// client takes for done.
	if err := r.client.DeleteOnCallOverride(ctx, state.ScheduleID.ValueInt64(), state.ID.ValueInt64()); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("delete override %d of on-call schedule %d", state.ID.ValueInt64(), state.ScheduleID.ValueInt64()), err)
	}
}

// onCallOverrideMismatches compares what the configuration set with what
// the API stored. Instants are compared as moments, not as text.
func onCallOverrideMismatches(plan onCallOverrideModel, o *client.OnCallOverride) []string {
	var out mismatchList
	out.check("member_id", plan.MemberID, types.StringValue(o.User.ID))
	for _, f := range []struct {
		name   string
		want   timetypes.RFC3339
		stored string
	}{{"from", plan.From, o.From}, {"until", plan.Until, o.Until}} {
		if !sameInstant(f.want.ValueString(), f.stored) {
			out.add(f.name, f.want.String(), types.StringValue(f.stored))
		}
	}
	return out
}
