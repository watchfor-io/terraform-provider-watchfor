package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                = (*alertRuleResource)(nil)
	_ resource.ResourceWithConfigure   = (*alertRuleResource)(nil)
	_ resource.ResourceWithImportState = (*alertRuleResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*alertRuleResource)(nil)
)

// ruleRegions are the regions a rule can be scoped to.
var ruleRegions = []string{"europe", "north-america", "south-america", "asia", "middle-east", "africa", "oceania"}

type alertRuleResource struct {
	client *client.Client
}

func newAlertRuleResource() resource.Resource {
	return &alertRuleResource{}
}

type alertRuleModel struct {
	ID               types.String `tfsdk:"id"`
	MonitorID        types.String `tfsdk:"monitor_id"`
	Name             types.String `tfsdk:"name"`
	Metric           types.String `tfsdk:"metric"`
	Operator         types.String `tfsdk:"operator"`
	Value            types.String `tfsdk:"value"`
	Severity         types.String `tfsdk:"severity"`
	FailureThreshold types.Int64  `tfsdk:"failure_threshold"`
	MinFailedProbes  types.Int64  `tfsdk:"min_failed_probes"`
	DurationWindow   types.Int64  `tfsdk:"duration_window"`
	ContactGroupID   types.String `tfsdk:"contact_group_id"`
	Regions          types.Set    `tfsdk:"regions"`
	Enabled          types.Bool   `tfsdk:"enabled"`
	AdoptSystemRule  types.Bool   `tfsdk:"adopt_system_rule"`
	IsSystem         types.Bool   `tfsdk:"is_system"`
}

func (r *alertRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_alert_rule"
}

func (r *alertRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An alert rule of a monitor: the condition that opens an incident.\n\n" +
			"A monitor has at most one rule per metric, severity and region scope. Every new monitor already has the default rules of its type " +
			"(for example *Availability Check* on almost every type); these are **system rules**: they can be changed and switched off, not deleted. " +
			"To manage one, set `adopt_system_rule = true`: the resource then takes over the existing rule instead of creating a second one, " +
			"which the API would refuse with a conflict.\n\n" +
			"`confirmation_threshold`, `duration_window` and `notification_group_ids` of the monitor overwrite `failure_threshold`, `duration_window` and " +
			"`contact_group_id` of all its rules whenever they change. Manage each of these on the monitor or on the rules, not both.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the alert rule (UUID).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"monitor_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "ID of the monitor the rule belongs to. Changing it replaces the rule.",
				Validators:          []validator.String{uuidValidator{}},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the rule, shown in incidents and notifications. 1–200 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 200)},
			},
			"metric": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The metric the rule watches, as listed per monitor type in [Monitor types](../guides/monitor-types.md), e.g. `success`, " +
					"`response_time` or `metrics['ssl.days_until_expiry']`. The short form `ssl.days_until_expiry` is accepted and means the same. " +
					"The metric of a system rule cannot be changed; with `adopt_system_rule` a change replaces the resource.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 100)},
				PlanModifiers: []planmodifier.String{sameMetricModifier{}},
			},
			"operator": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Comparison: `>`, `<`, `>=`, `<=`, `==`, `!=` for numbers and booleans; `not_in_groups` or `in_groups` for HTTP status groups. " +
					"[Monitor types](../guides/monitor-types.md) lists the usual operator per metric.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 20)},
			},
			"value": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The threshold, always a string: `\"2000\"`, `\"false\"`, or a JSON list of status groups such as " +
					"`jsonencode([\"2xx\", \"3xx\"])`. The same JSON in another spelling (spaces) is the same value and shows no difference.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 200)},
				PlanModifiers: []planmodifier.String{sameRuleValueModifier{}},
			},
			"severity": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "`critical` (the monitor counts as down) or `warning` (degraded). Left out, a new rule is `critical`.",
				Validators:          []validator.String{stringvalidator.OneOf("critical", "warning")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"failure_threshold": schema.Int64Attribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Consecutive failing checks before an incident opens, 1–100. Left out, the rule follows the monitor's `confirmation_threshold`, " +
					"or the default of the type (3 for most). The monitor's `confirmation_threshold` overwrites this value when it changes.",
				Validators: []validator.Int64{int64validator.Between(1, 100)},
			},
			"min_failed_probes": schema.Int64Attribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "How many locations must fail for the rule to count as failing, 1–100 and at most the number of locations of the monitor. " +
					"Left out, a new rule uses 1.",
				Validators:    []validator.Int64{int64validator.Between(1, 100)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"duration_window": schema.Int64Attribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Seconds the condition must last before the rule fires, 0–86400. Left out, the rule follows the monitor's `duration_window`, else 0. " +
					"The monitor's `duration_window` overwrites this value when it changes.",
				Validators: []validator.Int64{int64validator.Between(0, 86400)},
			},
			"contact_group_id": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "A contact group notified about this rule's incidents in addition to the monitor's notification groups. Left out, the rule keeps the group " +
					"the API gave it: for a new rule the monitor's first notification group. The monitor's `notification_group_ids` overwrites this value when it changes.",
				Validators: []validator.String{uuidValidator{}},
			},
			"regions": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "Judge the rule only from checks made in these regions: `" + strings.Join(ruleRegions, "`, `") + "`. Only for network-distance metrics " +
					"(latency, packet loss, jitter; marked in [Monitor types](../guides/monitor-types.md)). Left out, the rule covers all regions.",
				Validators: []validator.Set{
					setvalidator.SizeBetween(1, 20),
					setvalidator.ValueStringsAre(stringvalidator.OneOf(ruleRegions...)),
				},
			},
			"enabled": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Whether the rule is evaluated. Left out, the rule keeps the state it has (a new rule is on). Switching a rule off resolves its open incident.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"adopt_system_rule": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Take over the system rule the monitor already has for this `metric` instead of creating a rule. The rule is updated to match this resource. " +
					"Because a system rule cannot be deleted, destroying the resource switches the rule off (`enabled = false`) and leaves it on the monitor. " +
					"Changing this attribute replaces the resource.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"is_system": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether this is one of the default rules the monitor was created with.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *alertRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

// ImportState imports a rule by "<monitor_id>/<rule_id>".
func (r *alertRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	monitorID, ruleID, ok := strings.Cut(req.ID, "/")
	if !ok || !uuidPattern.MatchString(monitorID) || !uuidPattern.MatchString(ruleID) {
		resp.Diagnostics.AddError("Invalid import ID",
			"An alert rule is imported by <monitor_id>/<rule_id>, both UUIDs, e.g. 0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11/7c1d2e3f-4a5b-4c6d-8e7f-9a0b1c2d3e4f. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("monitor_id"), monitorID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), ruleID)...)
}

func (r *alertRuleResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state alertRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if state.IsSystem.ValueBool() && known(plan.AdoptSystemRule) && !plan.AdoptSystemRule.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("adopt_system_rule"), "This is a system rule",
			fmt.Sprintf("Alert rule %s (%s) is one of the default rules of its monitor. Set `adopt_system_rule = true` to manage it: "+
				"a system rule cannot be deleted, so the resource has to know that destroying it means switching the rule off.",
				state.ID.ValueString(), state.Name.ValueString()))
		return
	}

	// The API refuses a new metric on a system rule; adopting the system
	// rule of another metric is a different rule, hence a replacement.
	if state.AdoptSystemRule.ValueBool() && known(plan.Metric) && !catalog.Get().SameMetric(plan.Metric.ValueString(), state.Metric.ValueString()) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("metric"))
	}

	// Attributes left to the server keep their value across an update of
	// the rule itself. (They change only when the monitor's own alerting
	// attributes change, which a refresh picks up.) UseStateForUnknown
	// cannot be used for this: it leaves a null state value unknown, and
	// contact_group_id is null for a rule without a group.
	if plan.FailureThreshold.IsUnknown() {
		plan.FailureThreshold = state.FailureThreshold
	}
	if plan.DurationWindow.IsUnknown() {
		plan.DurationWindow = state.DurationWindow
	}
	if plan.ContactGroupID.IsUnknown() {
		plan.ContactGroupID = state.ContactGroupID
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

func (r *alertRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan alertRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	monitorID := plan.MonitorID.ValueString()

	var rule *client.AlertRule
	adopted := plan.AdoptSystemRule.ValueBool()
	if adopted {
		existing, ok := r.findSystemRule(ctx, plan, resp)
		if !ok {
			return
		}
		rule = existing
		if patch := ruleChanges(plan, ruleModelFromAPI(alertRuleModel{}, existing, true)); !patch.IsEmpty() {
			updated, err := r.client.UpdateAlertRule(ctx, monitorID, existing.ID, patch)
			if err != nil {
				addAPIError(&resp.Diagnostics, fmt.Sprintf("update the adopted system rule %q (%s)", existing.Name, existing.ID), err)
				return
			}
			rule = updated
		}
	} else {
		body := client.AlertRuleCreate{
			Name:     plan.Name.ValueString(),
			Metric:   plan.Metric.ValueString(),
			Operator: plan.Operator.ValueString(),
			Value:    plan.Value.ValueString(),
			Regions:  setStrings(plan.Regions),
		}
		if known(plan.Severity) {
			body.Severity = plan.Severity.ValueString()
		}
		if known(plan.FailureThreshold) {
			body.FailureThreshold = plan.FailureThreshold.ValueInt64Pointer()
		}
		if known(plan.MinFailedProbes) {
			body.MinFailedProbes = plan.MinFailedProbes.ValueInt64Pointer()
		}
		if known(plan.DurationWindow) {
			body.DurationWindow = plan.DurationWindow.ValueInt64Pointer()
		}
		if known(plan.ContactGroupID) {
			body.ContactGroupID = plan.ContactGroupID.ValueStringPointer()
		}
		created, err := r.client.CreateAlertRule(ctx, monitorID, body, client.NewIdempotencyKey())
		if err != nil {
			if client.IsConflict(err) {
				resp.Diagnostics.AddError("The monitor already has a rule for this metric", ruleConflictDetail(plan, err))
				return
			}
			addAPIError(&resp.Diagnostics, "create the alert rule", err)
			return
		}
		rule = created
		// The API creates every rule switched on.
		if known(plan.Enabled) && !plan.Enabled.ValueBool() {
			disabled, err := r.client.UpdateAlertRule(ctx, monitorID, created.ID, client.AlertRuleUpdate{Enabled: client.Value(false)})
			if err != nil {
				addAPIError(&resp.Diagnostics, "switch off the new alert rule "+created.ID, err)
				// It exists; keep it in state (tainted) rather than orphan it.
				partial := ruleApplied(plan, created)
				partial.Enabled = types.BoolValue(true)
				resp.Diagnostics.Append(resp.State.Set(ctx, &partial)...)
				return
			}
			disabled.Warnings = append(created.Warnings, disabled.Warnings...)
			rule = disabled
		}
	}

	state := ruleApplied(plan, rule)
	if problems := ruleMismatches(plan, rule); len(problems) > 0 {
		outcome := "The rule was not created."
		if adopted {
			outcome = "The system rule was updated with the stored values shown above."
			actual := ruleModelFromAPI(plan, rule, false)
			resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		} else if err := r.client.DeleteAlertRule(ctx, monitorID, rule.ID); err != nil {
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the alert rule that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the alert rule as configured", storedDifferently(problems, outcome))
		return
	}
	addRuleWarnings(rule, resp)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// findSystemRule returns the system rule adopt_system_rule points at: the
// monitor's system rule for the metric; when the type has a warning and a
// critical rule for one metric, the one with the configured severity.
func (r *alertRuleResource) findSystemRule(ctx context.Context, plan alertRuleModel, resp *resource.CreateResponse) (*client.AlertRule, bool) {
	monitorID := plan.MonitorID.ValueString()
	rules, err := r.client.ListAlertRules(ctx, monitorID)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the alert rules of monitor "+monitorID, err)
		return nil, false
	}
	cat := catalog.Get()
	var system, matches []client.AlertRule
	for _, rule := range rules {
		if !rule.IsSystem {
			continue
		}
		system = append(system, rule)
		if cat.SameMetric(rule.Metric, plan.Metric.ValueString()) {
			matches = append(matches, rule)
		}
	}
	if len(matches) > 1 && known(plan.Severity) {
		var bySeverity []client.AlertRule
		for _, rule := range matches {
			if rule.Severity == plan.Severity.ValueString() {
				bySeverity = append(bySeverity, rule)
			}
		}
		matches = bySeverity
	}
	if len(matches) == 1 {
		return &matches[0], true
	}

	var listed []string
	for _, rule := range system {
		listed = append(listed, fmt.Sprintf("%q: metric %s, severity %s", rule.Name, rule.Metric, rule.Severity))
	}
	have := "The monitor has no system rules."
	if len(listed) > 0 {
		have = "System rules of the monitor:\n  - " + strings.Join(listed, "\n  - ")
	}
	problem := fmt.Sprintf("Monitor %s has no system rule for the metric %s.", monitorID, plan.Metric.ValueString())
	if len(matches) != 1 && len(listed) > 0 && anySameMetric(system, plan.Metric.ValueString()) {
		problem = fmt.Sprintf("Monitor %s has several system rules for the metric %s; set `severity` to the one to adopt.", monitorID, plan.Metric.ValueString())
	}
	resp.Diagnostics.AddAttributeError(path.Root("adopt_system_rule"), "No system rule to adopt",
		problem+" "+have+"\n\nSet `metric` (and `severity`) to match one of them, or remove `adopt_system_rule` to create a rule of your own.")
	return nil, false
}

func anySameMetric(rules []client.AlertRule, metric string) bool {
	for _, rule := range rules {
		if catalog.Get().SameMetric(rule.Metric, metric) {
			return true
		}
	}
	return false
}

func ruleConflictDetail(plan alertRuleModel, err error) string {
	return fmt.Sprintf("The API refused to create the rule: %s\n\n"+
		"A monitor has at most one rule per metric, severity and region scope, and every new monitor already has the default rules of its type "+
		"(system rules), which occupy those slots. To manage the existing rule with this resource:\n\n"+
		"  - if it is a system rule, add `adopt_system_rule = true`: the resource then takes the rule over instead of creating one;\n"+
		"  - otherwise import it: terraform import <address> %s/<rule id> (the rule's ID is in the message above).\n\n"+
		"To keep both rules, give this one another `severity` or, for a network-distance metric, `regions` that do not overlap.",
		apiMessage(err), plan.MonitorID.ValueString())
}

func (r *alertRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state alertRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.client.GetAlertRule(ctx, state.MonitorID.ValueString(), state.ID.ValueString())
	if client.IsNotFound(err) {
		// The rule, or its whole monitor, was deleted outside Terraform.
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read alert rule "+state.ID.ValueString(), err)
		return
	}
	refreshed := ruleModelFromAPI(state, rule, state.Name.IsNull())
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *alertRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state alertRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	patch := ruleChanges(plan, state)
	if patch.IsEmpty() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	rule, err := r.client.UpdateAlertRule(ctx, state.MonitorID.ValueString(), state.ID.ValueString(), patch)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update alert rule "+state.ID.ValueString(), err)
		return
	}
	if problems := ruleMismatches(plan, rule); len(problems) > 0 {
		actual := ruleModelFromAPI(plan, rule, false)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the alert rule as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next := ruleApplied(plan, rule)
	for _, w := range rule.Warnings {
		resp.Diagnostics.AddWarning("This alert rule cannot fire as the monitor is set up", w)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *alertRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state alertRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	monitorID, ruleID := state.MonitorID.ValueString(), state.ID.ValueString()

	// A system rule cannot be deleted. Destroying the resource that manages
	// one switches it off, which is as close to "gone" as the API allows.
	if state.IsSystem.ValueBool() || state.AdoptSystemRule.ValueBool() {
		_, err := r.client.UpdateAlertRule(ctx, monitorID, ruleID, client.AlertRuleUpdate{Enabled: client.Value(false)})
		if err != nil && !client.IsNotFound(err) {
			addAPIError(&resp.Diagnostics, "switch off system rule "+ruleID, err)
		}
		return
	}
	if err := r.client.DeleteAlertRule(ctx, monitorID, ruleID); err != nil {
		addAPIError(&resp.Diagnostics, "delete alert rule "+ruleID, err)
	}
}

func addRuleWarnings(rule *client.AlertRule, resp *resource.CreateResponse) {
	for _, w := range rule.Warnings {
		resp.Diagnostics.AddWarning("This alert rule cannot fire as the monitor is set up", w)
	}
}

// ruleChanges returns the PATCH that takes a rule from have to want. Only
// attributes whose planned value is known and differs are sent.
func ruleChanges(want, have alertRuleModel) client.AlertRuleUpdate {
	var patch client.AlertRuleUpdate
	if !want.Name.Equal(have.Name) {
		patch.Name = client.Value(want.Name.ValueString())
	}
	if !catalog.Get().SameMetric(want.Metric.ValueString(), have.Metric.ValueString()) {
		patch.Metric = client.Value(want.Metric.ValueString())
	}
	if !want.Operator.Equal(have.Operator) {
		patch.Operator = client.Value(want.Operator.ValueString())
	}
	if !want.Value.Equal(have.Value) {
		patch.Value = client.Value(want.Value.ValueString())
	}
	if known(want.Severity) && !want.Severity.Equal(have.Severity) {
		patch.Severity = client.Value(want.Severity.ValueString())
	}
	if known(want.FailureThreshold) && !want.FailureThreshold.Equal(have.FailureThreshold) {
		patch.FailureThreshold = client.Value(want.FailureThreshold.ValueInt64())
	}
	if known(want.MinFailedProbes) && !want.MinFailedProbes.Equal(have.MinFailedProbes) {
		patch.MinFailedProbes = client.Value(want.MinFailedProbes.ValueInt64())
	}
	if known(want.DurationWindow) && !want.DurationWindow.Equal(have.DurationWindow) {
		patch.DurationWindow = client.Value(want.DurationWindow.ValueInt64())
	}
	if known(want.ContactGroupID) && !want.ContactGroupID.Equal(have.ContactGroupID) {
		patch.ContactGroupID = client.Value(want.ContactGroupID.ValueString())
	}
	switch {
	case want.Regions.IsNull() && !have.Regions.IsNull():
		patch.Regions = client.Value([]string{})
	case known(want.Regions) && !want.Regions.Equal(have.Regions):
		patch.Regions = client.Value(setStrings(want.Regions))
	}
	if known(want.Enabled) && !want.Enabled.Equal(have.Enabled) {
		patch.Enabled = client.Value(want.Enabled.ValueBool())
	}
	return patch
}

// ruleModelFromAPI maps an API rule to the resource model. prior supplies
// what the API does not know: the metric as the configuration spells it,
// whether `regions` is set, and adopt_system_rule.
func ruleModelFromAPI(prior alertRuleModel, rule *client.AlertRule, importing bool) alertRuleModel {
	out := alertRuleModel{
		ID:               types.StringValue(rule.ID),
		MonitorID:        types.StringValue(rule.MonitorID),
		Name:             types.StringValue(rule.Name),
		Metric:           types.StringValue(rule.Metric),
		Operator:         types.StringValue(rule.Operator),
		Value:            types.StringValue(rule.Value),
		Severity:         types.StringValue(rule.Severity),
		FailureThreshold: types.Int64Value(rule.FailureThreshold),
		MinFailedProbes:  types.Int64Value(rule.MinFailedProbes),
		DurationWindow:   types.Int64Value(rule.DurationWindowSeconds),
		ContactGroupID:   types.StringNull(),
		Regions:          types.SetNull(types.StringType),
		Enabled:          types.BoolValue(rule.Enabled),
		IsSystem:         types.BoolValue(rule.IsSystem),
		// An imported system rule is managed the way adopt_system_rule
		// manages one.
		AdoptSystemRule: types.BoolValue(rule.IsSystem),
	}
	if rule.ContactGroup != nil && rule.ContactGroup.ID != "" {
		out.ContactGroupID = types.StringValue(rule.ContactGroup.ID)
	}
	if len(rule.Regions) > 0 {
		out.Regions = stringSet(rule.Regions)
	}
	if !importing {
		if known(prior.AdoptSystemRule) {
			out.AdoptSystemRule = prior.AdoptSystemRule
		}
		// The API stores `ns.name` as `metrics['ns.name']`; state keeps the
		// spelling of the configuration.
		if known(prior.Metric) && catalog.Get().SameMetric(prior.Metric.ValueString(), rule.Metric) {
			out.Metric = prior.Metric
		}
		// A JSON value in another spelling (the API writes the default
		// rules' `["2xx", "3xx"]` with spaces, jsonencode writes none).
		if known(prior.Value) && sameRuleValue(prior.Value.ValueString(), rule.Value) {
			out.Value = prior.Value
		}
	}
	return out
}

// ruleApplied returns the state after a successful write: the plan, with
// the values only the server knows filled in.
func ruleApplied(plan alertRuleModel, rule *client.AlertRule) alertRuleModel {
	stored := ruleModelFromAPI(plan, rule, false)
	state := plan
	state.ID = stored.ID
	state.IsSystem = stored.IsSystem
	if plan.Severity.IsUnknown() {
		state.Severity = stored.Severity
	}
	if plan.FailureThreshold.IsUnknown() {
		state.FailureThreshold = stored.FailureThreshold
	}
	if plan.MinFailedProbes.IsUnknown() {
		state.MinFailedProbes = stored.MinFailedProbes
	}
	if plan.DurationWindow.IsUnknown() {
		state.DurationWindow = stored.DurationWindow
	}
	if plan.ContactGroupID.IsUnknown() {
		state.ContactGroupID = stored.ContactGroupID
	}
	if plan.Enabled.IsUnknown() {
		state.Enabled = stored.Enabled
	}
	return state
}

// ruleMismatches compares the attributes the configuration set with what
// the API stored.
func ruleMismatches(plan alertRuleModel, rule *client.AlertRule) []string {
	stored := ruleModelFromAPI(plan, rule, false)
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
	check("metric", plan.Metric, stored.Metric)
	check("operator", plan.Operator, stored.Operator)
	check("value", plan.Value, stored.Value)
	check("severity", plan.Severity, stored.Severity)
	check("failure_threshold", plan.FailureThreshold, stored.FailureThreshold)
	check("min_failed_probes", plan.MinFailedProbes, stored.MinFailedProbes)
	check("duration_window", plan.DurationWindow, stored.DurationWindow)
	check("contact_group_id", plan.ContactGroupID, stored.ContactGroupID)
	check("regions", plan.Regions, stored.Regions)
	check("enabled", plan.Enabled, stored.Enabled)
	return out
}

// sameRuleValue reports whether two rule values are the same: equal, or
// both JSON with the same content.
func sameRuleValue(a, b string) bool {
	if a == b {
		return true
	}
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

// sameRuleValueModifier keeps the value of the prior state when the
// configuration has the same JSON in another spelling. Configuration
// generated for an imported default rule writes `jsonencode(["2xx","3xx"])`,
// which is `["2xx","3xx"]`, while the API stored `["2xx", "3xx"]`.
type sameRuleValueModifier struct{}

func (sameRuleValueModifier) Description(context.Context) string {
	return "Two spellings of the same JSON value are the same value."
}

func (m sameRuleValueModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (sameRuleValueModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !known(req.StateValue) || !known(req.PlanValue) || req.PlanValue.Equal(req.StateValue) {
		return
	}
	if sameRuleValue(req.PlanValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

// sameMetricModifier keeps the metric of the prior state when the
// configuration names the same metric in another spelling
// (`heartbeat.missed` and `metrics['heartbeat.missed']`), so that an
// imported rule does not show a change.
type sameMetricModifier struct{}

func (sameMetricModifier) Description(context.Context) string {
	return "Two spellings of one metric are the same value."
}

func (m sameMetricModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (sameMetricModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !known(req.StateValue) || !known(req.PlanValue) || req.PlanValue.Equal(req.StateValue) {
		return
	}
	if catalog.Get().SameMetric(req.PlanValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}
