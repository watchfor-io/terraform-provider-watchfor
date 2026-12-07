package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// ── watchfor_on_call_schedule ───────────────────────────────────────────────

var (
	_ datasource.DataSource                     = (*onCallScheduleDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*onCallScheduleDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*onCallScheduleDataSource)(nil)
)

type onCallScheduleDataSource struct {
	client *client.Client
}

func newOnCallScheduleDataSource() datasource.DataSource {
	return &onCallScheduleDataSource{}
}

type onCallScheduleDataModel struct {
	ID             types.Int64  `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	Timezone       types.String `tfsdk:"timezone"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	Layers         types.List   `tfsdk:"layers"`
	OnCall         types.Object `tfsdk:"on_call"`
	UpcomingShifts types.List   `tfsdk:"upcoming_shifts"`
	Overrides      types.List   `tfsdk:"overrides"`
}

var (
	onCallNowAttrTypes = map[string]attr.Type{
		"member_id": types.StringType,
		"name":      types.StringType,
		"email":     types.StringType,
		"until":     timetypes.RFC3339Type{},
		"reachable": types.BoolType,
	}
	onCallShiftAttrTypes = map[string]attr.Type{
		"member_id": types.StringType,
		"name":      types.StringType,
		"email":     types.StringType,
		"from":      timetypes.RFC3339Type{},
		"until":     timetypes.RFC3339Type{},
		"override":  types.BoolType,
	}
	onCallOverrideAttrTypes = map[string]attr.Type{
		"id":        types.Int64Type,
		"member_id": types.StringType,
		"from":      timetypes.RFC3339Type{},
		"until":     timetypes.RFC3339Type{},
		"active":    types.BoolType,
	}
)

func (d *onCallScheduleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_on_call_schedule"
}

func (d *onCallScheduleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One on-call schedule, found by `id` or by `name`: its definition, who is on call right now, the next shifts, and the overrides that are " +
			"running or still ahead.\n\n" +
			"`on_call`, `upcoming_shifts` and `overrides` are what the API says at the moment of the plan. They change by themselves as time passes, " +
			"so an output built from them changes between runs.",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "ID of the schedule (a whole number). Exactly one of `id` and `name` must be set.",
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Name of the schedule, exactly as it is stored. Exactly one of `id` and `name` must be set.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"timezone": schema.StringAttribute{Computed: true, MarkdownDescription: "IANA time zone the handoff times are in."},
			"enabled":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the schedule is in use. Switched off, nobody is on call on it."},
			"layers": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The rotation layers, in order. Where two cover the same time, the later one wins.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"rotation":      schema.StringAttribute{Computed: true, MarkdownDescription: "`daily`, `weekly` or `custom`."},
						"interval_days": schema.Int64Attribute{Computed: true, MarkdownDescription: "Days per turn of a `custom` rotation; null for `daily` and `weekly`."},
						"handoff_time":  schema.StringAttribute{Computed: true, MarkdownDescription: "Time of day of the handoff, `HH:MM` in the schedule's time zone."},
						"anchor_date":   schema.StringAttribute{Computed: true, MarkdownDescription: "Date the rotation counts from, `YYYY-MM-DD`."},
						"participant_ids": schema.ListAttribute{ElementType: types.StringType, Computed: true,
							MarkdownDescription: "IDs of the members who take turns, in rotation order."},
						"restrictions": schema.SingleNestedAttribute{
							Computed:            true,
							MarkdownDescription: "The part of the week the layer covers; null when it covers all of it.",
							Attributes: map[string]schema.Attribute{
								"start": schema.StringAttribute{Computed: true, MarkdownDescription: "Time of day the layer starts to cover, `HH:MM`."},
								"end":   schema.StringAttribute{Computed: true, MarkdownDescription: "Time of day the layer stops to cover, `HH:MM`."},
								"days": schema.SetAttribute{ElementType: types.Int64Type, Computed: true,
									MarkdownDescription: "ISO weekday numbers the layer covers (1 = Monday … 7 = Sunday); null for every day."},
							},
						},
					},
				},
			},
			"on_call": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "Who is on call right now. Null when the schedule is switched off or nobody is on shift.",
				Attributes: map[string]schema.Attribute{
					"member_id": schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the member."},
					"name":      schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the member; null for someone who has left the organization."},
					"email":     schema.StringAttribute{Computed: true, MarkdownDescription: "Email address of the member; null for someone who has left the organization."},
					"until": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true,
						MarkdownDescription: "When this shift ends: the next handoff, or the end of the override that covers it (RFC 3339, UTC)."},
					"reachable": schema.BoolAttribute{Computed: true, MarkdownDescription: memberReachable},
				},
			},
			"upcoming_shifts": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The next five shifts after the current one, in order. Times when nobody is on call are skipped.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"member_id": schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the member."},
						"name":      schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the member."},
						"email":     schema.StringAttribute{Computed: true, MarkdownDescription: "Email address of the member."},
						"from":      schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "Start of the shift (RFC 3339, UTC)."},
						"until":     schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "End of the shift (RFC 3339, UTC)."},
						"override":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the shift comes from an override and not from a rotation layer."},
					},
				},
			},
			"overrides": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The overrides that are running or still ahead, as the API lists them. An override that has ended is not listed.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":        schema.Int64Attribute{Computed: true, MarkdownDescription: "ID of the override."},
						"member_id": schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the member who is on call for the period."},
						"from":      schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "Start of the period (RFC 3339, UTC)."},
						"until":     schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "End of the period (RFC 3339, UTC)."},
						"active":    schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the override is running right now."},
					},
				},
			},
		},
	}
}

func (d *onCallScheduleDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *onCallScheduleDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *onCallScheduleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config onCallScheduleDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var schedule *client.OnCallSchedule
	if known(config.Name) {
		name := config.Name.ValueString()
		all, err := d.client.ListOnCallSchedules(ctx)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list the on-call schedules", err)
			return
		}
		var matches []string
		for i := range all {
			if all[i].Name == name {
				schedule = &all[i]
				matches = append(matches, strconv.FormatInt(all[i].ID, 10))
			}
		}
		switch len(matches) {
		case 0:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "On-call schedule not found",
				"No on-call schedule of this organization is named "+quoted(name)+". The name must match exactly, including case.")
			return
		case 1:
		default:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Several on-call schedules have this name",
				fmt.Sprintf("%d schedules are named %s (IDs %s). Look the schedule up by `id`.", len(matches), quoted(name), strings.Join(matches, ", ")))
			return
		}
	} else {
		id := config.ID.ValueInt64()
		s, err := d.client.GetOnCallSchedule(ctx, id)
		if client.IsNotFound(err) {
			resp.Diagnostics.AddAttributeError(path.Root("id"), "On-call schedule not found",
				"This organization has no on-call schedule with the ID "+strconv.FormatInt(id, 10)+".")
			return
		}
		if err != nil {
			addAPIError(&resp.Diagnostics, fmt.Sprintf("read on-call schedule %d", id), err)
			return
		}
		schedule = s
	}

	state := onCallScheduleDataModel{
		ID:             types.Int64Value(schedule.ID),
		Name:           types.StringValue(schedule.Name),
		Timezone:       types.StringValue(schedule.Timezone),
		Enabled:        types.BoolValue(schedule.Enabled),
		Layers:         onCallLayersFromAPI(schedule.Layers),
		OnCall:         onCallNow(schedule.CurrentOnCall, &resp.Diagnostics),
		UpcomingShifts: types.ListValueMust(types.ObjectType{AttrTypes: onCallShiftAttrTypes}, onCallShifts(schedule.UpcomingShifts, &resp.Diagnostics)),
		Overrides:      types.ListValueMust(types.ObjectType{AttrTypes: onCallOverrideAttrTypes}, onCallOverrides(schedule.Overrides, &resp.Diagnostics)),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func onCallNow(current *client.OnCallCurrent, diags *diag.Diagnostics) types.Object {
	if current == nil {
		return types.ObjectNull(onCallNowAttrTypes)
	}
	return types.ObjectValueMust(onCallNowAttrTypes, map[string]attr.Value{
		"member_id": types.StringValue(current.UserID),
		"name":      types.StringPointerValue(current.Name),
		"email":     types.StringPointerValue(current.Email),
		"until":     timestamp(current.Until, diags),
		"reachable": types.BoolValue(current.Reachable),
	})
}

func onCallShifts(shifts []client.OnCallShift, diags *diag.Diagnostics) []attr.Value {
	out := make([]attr.Value, 0, len(shifts))
	for _, s := range shifts {
		out = append(out, types.ObjectValueMust(onCallShiftAttrTypes, map[string]attr.Value{
			"member_id": types.StringValue(s.User.ID),
			"name":      types.StringPointerValue(s.User.Name),
			"email":     types.StringPointerValue(s.User.Email),
			"from":      timestamp(&s.From, diags),
			"until":     timestamp(&s.Until, diags),
			"override":  types.BoolValue(s.Override),
		}))
	}
	return out
}

func onCallOverrides(overrides []client.OnCallOverride, diags *diag.Diagnostics) []attr.Value {
	out := make([]attr.Value, 0, len(overrides))
	for _, o := range overrides {
		out = append(out, types.ObjectValueMust(onCallOverrideAttrTypes, map[string]attr.Value{
			"id":        types.Int64Value(o.ID),
			"member_id": types.StringValue(o.User.ID),
			"from":      timestamp(&o.From, diags),
			"until":     timestamp(&o.Until, diags),
			"active":    types.BoolValue(o.Active),
		}))
	}
	return out
}

// ── watchfor_on_call_schedules ──────────────────────────────────────────────

var (
	_ datasource.DataSource              = (*onCallSchedulesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*onCallSchedulesDataSource)(nil)
)

type onCallSchedulesDataSource struct {
	client *client.Client
}

func newOnCallSchedulesDataSource() datasource.DataSource {
	return &onCallSchedulesDataSource{}
}

type onCallSchedulesDataModel struct {
	IDs       types.List `tfsdk:"ids"`
	Schedules types.List `tfsdk:"schedules"`
}

var onCallScheduleSummaryAttrTypes = map[string]attr.Type{
	"id":                types.Int64Type,
	"name":              types.StringType,
	"timezone":          types.StringType,
	"enabled":           types.BoolType,
	"on_call_member_id": types.StringType,
	"on_call_email":     types.StringType,
}

func (d *onCallSchedulesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_on_call_schedules"
}

func (d *onCallSchedulesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The on-call schedules of the organization, each with who is on call right now. " +
			"Read one schedule with `watchfor_on_call_schedule` for its layers, shifts and overrides.",
		Attributes: map[string]schema.Attribute{
			"ids": schema.ListAttribute{
				ElementType:         types.Int64Type,
				Computed:            true,
				MarkdownDescription: "IDs of the schedules, in the order of `schedules`.",
			},
			"schedules": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The schedules, sorted by ID (oldest first).",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":       schema.Int64Attribute{Computed: true, MarkdownDescription: "ID of the schedule."},
						"name":     schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the schedule."},
						"timezone": schema.StringAttribute{Computed: true, MarkdownDescription: "IANA time zone of the schedule."},
						"enabled":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the schedule is in use."},
						"on_call_member_id": schema.StringAttribute{Computed: true,
							MarkdownDescription: "ID of the member who is on call right now; null when nobody is."},
						"on_call_email": schema.StringAttribute{Computed: true,
							MarkdownDescription: "Email address of the member who is on call right now; null when nobody is."},
					},
				},
			},
		},
	}
}

func (d *onCallSchedulesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *onCallSchedulesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	all, err := d.client.ListOnCallSchedules(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the on-call schedules", err)
		return
	}
	sortByID(all, func(s client.OnCallSchedule) int64 { return s.ID })
	ids := []attr.Value{}
	schedules := []attr.Value{}
	for _, s := range all {
		memberID, email := types.StringNull(), types.StringNull()
		if s.CurrentOnCall != nil {
			memberID, email = types.StringValue(s.CurrentOnCall.UserID), types.StringPointerValue(s.CurrentOnCall.Email)
		}
		ids = append(ids, types.Int64Value(s.ID))
		schedules = append(schedules, types.ObjectValueMust(onCallScheduleSummaryAttrTypes, map[string]attr.Value{
			"id":                types.Int64Value(s.ID),
			"name":              types.StringValue(s.Name),
			"timezone":          types.StringValue(s.Timezone),
			"enabled":           types.BoolValue(s.Enabled),
			"on_call_member_id": memberID,
			"on_call_email":     email,
		}))
	}
	state := onCallSchedulesDataModel{
		IDs:       types.ListValueMust(types.Int64Type, ids),
		Schedules: types.ListValueMust(types.ObjectType{AttrTypes: onCallScheduleSummaryAttrTypes}, schedules),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// ── watchfor_escalation_policy ──────────────────────────────────────────────

var (
	_ datasource.DataSource                     = (*escalationPolicyDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*escalationPolicyDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*escalationPolicyDataSource)(nil)
)

type escalationPolicyDataSource struct {
	client *client.Client
}

func newEscalationPolicyDataSource() datasource.DataSource {
	return &escalationPolicyDataSource{}
}

type escalationPolicyDataModel struct {
	ID              types.Int64  `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	RepeatCount     types.Int64  `tfsdk:"repeat_count"`
	Steps           types.List   `tfsdk:"steps"`
	ContactGroupIDs types.Set    `tfsdk:"contact_group_ids"`
}

var (
	escalationTargetDataAttrTypes = map[string]attr.Type{
		"schedule_id": types.Int64Type,
		"member_id":   types.StringType,
		"channel_id":  types.Int64Type,
		"name":        types.StringType,
		"exists":      types.BoolType,
	}
	escalationStepDataAttrTypes = map[string]attr.Type{
		"wait_minutes": types.Int64Type,
		"targets":      types.ListType{ElemType: types.ObjectType{AttrTypes: escalationTargetDataAttrTypes}},
	}
)

func (d *escalationPolicyDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_escalation_policy"
}

func (d *escalationPolicyDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One escalation policy, found by `id` or by `name`: its steps, and the contact groups that start it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "ID of the policy (a whole number). Exactly one of `id` and `name` must be set.",
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Name of the policy, exactly as it is stored. Exactly one of `id` and `name` must be set.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"repeat_count": schema.Int64Attribute{Computed: true,
				MarkdownDescription: "How many times the chain of steps runs again while the incident is not acknowledged."},
			"steps": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The steps, in the order they run.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"wait_minutes": schema.Int64Attribute{Computed: true, MarkdownDescription: "Minutes the step waits before it pages its targets."},
						"targets": schema.ListNestedAttribute{
							Computed:            true,
							MarkdownDescription: "Who the step pages. Each target has one of `schedule_id`, `member_id` and `channel_id`.",
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"schedule_id": schema.Int64Attribute{Computed: true, MarkdownDescription: "ID of an on-call schedule, for a target that pages whoever is on call."},
									"member_id":   schema.StringAttribute{Computed: true, MarkdownDescription: "ID of a member, for a target that pages one person."},
									"channel_id":  schema.Int64Attribute{Computed: true, MarkdownDescription: "ID of a notification channel, for a target that sends to a channel."},
									"name":        schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the schedule, member or channel; null when it no longer exists."},
									"exists": schema.BoolAttribute{Computed: true,
										MarkdownDescription: "Whether the schedule, member or channel still exists. A target that does not exist pages nobody."},
								},
							},
						},
					},
				},
			},
			"contact_group_ids": schema.SetAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the contact groups whose incidents start this policy. Empty: the policy does nothing.",
			},
		},
	}
}

func (d *escalationPolicyDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *escalationPolicyDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *escalationPolicyDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config escalationPolicyDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var policy *client.EscalationPolicy
	if known(config.Name) {
		name := config.Name.ValueString()
		all, err := d.client.ListEscalationPolicies(ctx)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list the escalation policies", err)
			return
		}
		var matches []string
		for i := range all {
			if all[i].Name == name {
				policy = &all[i]
				matches = append(matches, strconv.FormatInt(all[i].ID, 10))
			}
		}
		switch len(matches) {
		case 0:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Escalation policy not found",
				"No escalation policy of this organization is named "+quoted(name)+". The name must match exactly, including case.")
			return
		case 1:
		default:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Several escalation policies have this name",
				fmt.Sprintf("%d policies are named %s (IDs %s). Look the policy up by `id`.", len(matches), quoted(name), strings.Join(matches, ", ")))
			return
		}
	} else {
		id := config.ID.ValueInt64()
		p, err := d.client.GetEscalationPolicy(ctx, id)
		if client.IsNotFound(err) {
			resp.Diagnostics.AddAttributeError(path.Root("id"), "Escalation policy not found",
				"This organization has no escalation policy with the ID "+strconv.FormatInt(id, 10)+".")
			return
		}
		if err != nil {
			addAPIError(&resp.Diagnostics, fmt.Sprintf("read escalation policy %d", id), err)
			return
		}
		policy = p
	}

	steps := make([]attr.Value, 0, len(policy.Steps))
	for _, s := range policy.Steps {
		targets := make([]attr.Value, 0, len(s.Targets))
		for _, t := range s.Targets {
			targets = append(targets, types.ObjectValueMust(escalationTargetDataAttrTypes, map[string]attr.Value{
				"schedule_id": types.Int64PointerValue(t.ScheduleID),
				"member_id":   types.StringPointerValue(t.UserID),
				"channel_id":  types.Int64PointerValue(t.ChannelID),
				"name":        types.StringPointerValue(t.Name),
				"exists":      types.BoolValue(t.Exists()),
			}))
		}
		steps = append(steps, types.ObjectValueMust(escalationStepDataAttrTypes, map[string]attr.Value{
			"wait_minutes": types.Int64Value(s.WaitMinutes),
			"targets":      types.ListValueMust(types.ObjectType{AttrTypes: escalationTargetDataAttrTypes}, targets),
		}))
	}
	state := escalationPolicyDataModel{
		ID:              types.Int64Value(policy.ID),
		Name:            types.StringValue(policy.Name),
		RepeatCount:     types.Int64Value(policy.RepeatCount),
		Steps:           types.ListValueMust(types.ObjectType{AttrTypes: escalationStepDataAttrTypes}, steps),
		ContactGroupIDs: stringSet(escalationPolicyGroupIDs(policy)),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func escalationPolicyGroupIDs(p *client.EscalationPolicy) []string {
	ids := make([]string, 0, len(p.ContactGroups))
	for _, g := range p.ContactGroups {
		ids = append(ids, g.ID)
	}
	return ids
}

// ── watchfor_escalation_policies ────────────────────────────────────────────

var (
	_ datasource.DataSource              = (*escalationPoliciesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*escalationPoliciesDataSource)(nil)
)

type escalationPoliciesDataSource struct {
	client *client.Client
}

func newEscalationPoliciesDataSource() datasource.DataSource {
	return &escalationPoliciesDataSource{}
}

type escalationPoliciesDataModel struct {
	IDs      types.List `tfsdk:"ids"`
	Policies types.List `tfsdk:"policies"`
}

var escalationPolicySummaryAttrTypes = map[string]attr.Type{
	"id":                types.Int64Type,
	"name":              types.StringType,
	"repeat_count":      types.Int64Type,
	"step_count":        types.Int64Type,
	"contact_group_ids": types.SetType{ElemType: types.StringType},
}

func (d *escalationPoliciesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_escalation_policies"
}

func (d *escalationPoliciesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The escalation policies of the organization. Read one policy with `watchfor_escalation_policy` for its steps.",
		Attributes: map[string]schema.Attribute{
			"ids": schema.ListAttribute{
				ElementType:         types.Int64Type,
				Computed:            true,
				MarkdownDescription: "IDs of the policies, in the order of `policies`.",
			},
			"policies": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The policies, sorted by ID (oldest first).",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":           schema.Int64Attribute{Computed: true, MarkdownDescription: "ID of the policy."},
						"name":         schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the policy."},
						"repeat_count": schema.Int64Attribute{Computed: true, MarkdownDescription: "How many times the chain of steps runs again."},
						"step_count":   schema.Int64Attribute{Computed: true, MarkdownDescription: "Number of steps."},
						"contact_group_ids": schema.SetAttribute{ElementType: types.StringType, Computed: true,
							MarkdownDescription: "IDs of the contact groups whose incidents start the policy. Empty: the policy does nothing."},
					},
				},
			},
		},
	}
}

func (d *escalationPoliciesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *escalationPoliciesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	all, err := d.client.ListEscalationPolicies(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the escalation policies", err)
		return
	}
	sortByID(all, func(p client.EscalationPolicy) int64 { return p.ID })
	ids := []attr.Value{}
	policies := []attr.Value{}
	for i := range all {
		p := &all[i]
		ids = append(ids, types.Int64Value(p.ID))
		policies = append(policies, types.ObjectValueMust(escalationPolicySummaryAttrTypes, map[string]attr.Value{
			"id":                types.Int64Value(p.ID),
			"name":              types.StringValue(p.Name),
			"repeat_count":      types.Int64Value(p.RepeatCount),
			"step_count":        types.Int64Value(int64(len(p.Steps))),
			"contact_group_ids": stringSet(escalationPolicyGroupIDs(p)),
		}))
	}
	state := escalationPoliciesDataModel{
		IDs:      types.ListValueMust(types.Int64Type, ids),
		Policies: types.ListValueMust(types.ObjectType{AttrTypes: escalationPolicySummaryAttrTypes}, policies),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
