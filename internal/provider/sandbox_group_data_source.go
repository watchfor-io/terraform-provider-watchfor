package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource                     = (*sandboxGroupDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*sandboxGroupDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*sandboxGroupDataSource)(nil)
)

type sandboxGroupDataSource struct {
	client *client.Client
}

func newSandboxGroupDataSource() datasource.DataSource {
	return &sandboxGroupDataSource{}
}

// sandboxGroupSummaryModel is what both data sources say about a group.
type sandboxGroupSummaryModel struct {
	ID                    types.String           `tfsdk:"id"`
	Name                  types.String           `tfsdk:"name"`
	SandboxProvider       types.String           `tfsdk:"sandbox_provider"`
	Paused                types.Bool             `tfsdk:"paused"`
	MonitorID             types.String           `tfsdk:"monitor_id"`
	Running               types.Int64            `tfsdk:"running"`
	TurnedAway            types.Int64            `tfsdk:"turned_away"`
	Last24Hours           *sandboxDayModel       `tfsdk:"last_24_hours"`
	OpenIncidents         []sandboxIncidentModel `tfsdk:"open_incidents"`
	ReportIntervalSeconds types.Int64            `tfsdk:"report_interval_seconds"`
	KeepDays              types.Int64            `tfsdk:"keep_days"`
	FirstReportAt         timetypes.RFC3339      `tfsdk:"first_report_at"`
	DashboardURL          types.String           `tfsdk:"dashboard_url"`
	CreatedAt             timetypes.RFC3339      `tfsdk:"created_at"`
}

type sandboxDayModel struct {
	Started     types.Int64 `tfsdk:"started"`
	Finished    types.Int64 `tfsdk:"finished"`
	Failed      types.Int64 `tfsdk:"failed"`
	Stopped     types.Int64 `tfsdk:"stopped"`
	OutOfMemory types.Int64 `tfsdk:"out_of_memory"`
}

type sandboxIncidentModel struct {
	ID       types.String `tfsdk:"id"`
	Severity types.String `tfsdk:"severity"`
	RuleName types.String `tfsdk:"rule_name"`
}

type sandboxKeyDataModel struct {
	ID         types.String      `tfsdk:"id"`
	Name       types.String      `tfsdk:"name"`
	CreatedAt  timetypes.RFC3339 `tfsdk:"created_at"`
	LastUsedAt timetypes.RFC3339 `tfsdk:"last_used_at"`
}

type sandboxGroupDataModel struct {
	sandboxGroupSummaryModel
	Keys []sandboxKeyDataModel `tfsdk:"keys"`
}

// sandboxGroupSummaryAttributes are the attributes of a group both data
// sources have, all computed. The data source of one group overrides `id`
// and `name`, which are its arguments.
func sandboxGroupSummaryAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":   schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the group (UUID)."},
		"name": schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the group."},
		"sandbox_provider": schema.StringAttribute{Computed: true,
			MarkdownDescription: "Where its sandboxes run, as chosen when the group was created: `e2b`, `vercel`, `modal`, `daytona`, `docker`, `kubernetes` or `other`. Null when it is not known."},
		"paused": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the group is paused: reports are refused and nobody is alerted."},
		"monitor_id": schema.StringAttribute{Computed: true,
			MarkdownDescription: "ID that the alert rules and incidents of the group belong to: the `monitor_id` of a [`watchfor_alert_rule`](../resources/alert_rule.md)."},
		"running": schema.Int64Attribute{Computed: true, MarkdownDescription: "Number of sandboxes running now."},
		"turned_away": schema.Int64Attribute{Computed: true,
			MarkdownDescription: "Number of sandboxes that tried to report in the last 5 minutes and got no place, because as many were running as the plan allows."},
		"last_24_hours": schema.SingleNestedAttribute{
			Computed:            true,
			MarkdownDescription: "The sandboxes of the last 24 hours, counted.",
			Attributes: map[string]schema.Attribute{
				"started":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Started."},
				"finished": schema.Int64Attribute{Computed: true, MarkdownDescription: "Ended cleanly."},
				"failed":   schema.Int64Attribute{Computed: true, MarkdownDescription: "The command ended with an error code or was killed."},
				"stopped": schema.Int64Attribute{Computed: true,
					MarkdownDescription: "Went quiet without a goodbye. Most sandbox providers end a sandbox that way, so it is no error by itself."},
				"out_of_memory": schema.Int64Attribute{Computed: true, MarkdownDescription: "Ran out of memory. Many of them go on after it."},
			},
		},
		"open_incidents": schema.ListNestedAttribute{
			Computed:            true,
			MarkdownDescription: "The open incidents of the group.",
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id":        schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the incident."},
				"severity":  schema.StringAttribute{Computed: true, MarkdownDescription: "`critical` or `warning`."},
				"rule_name": schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the alert rule that opened it. Null when the rule is gone."},
			}},
		},
		"report_interval_seconds": schema.Int64Attribute{Computed: true, MarkdownDescription: "Seconds between two reports of a sandbox. Set by the plan."},
		"keep_days":               schema.Int64Attribute{Computed: true, MarkdownDescription: "Days a sandbox that is over stays in the list. Set by the plan."},
		"first_report_at": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true,
			MarkdownDescription: "When a sandbox first reported to the group (RFC 3339, UTC). Null when none has."},
		"dashboard_url": schema.StringAttribute{Computed: true, MarkdownDescription: "Address of the group's page in the dashboard."},
		"created_at":    schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the group was created (RFC 3339, UTC)."},
	}
}

func (d *sandboxGroupDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sandbox_group"
}

func (d *sandboxGroupDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := sandboxGroupSummaryAttributes()
	attrs["id"] = schema.StringAttribute{
		Optional: true, Computed: true,
		MarkdownDescription: "ID of the group (UUID). Exactly one of `id` and `name` must be set.",
		Validators:          []validator.String{uuidValidator{}},
	}
	attrs["name"] = schema.StringAttribute{
		Optional: true, Computed: true,
		MarkdownDescription: "Name of the group, exactly as it is stored. Exactly one of `id` and `name` must be set.",
		Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
	}
	attrs["keys"] = schema.ListNestedAttribute{
		Computed:            true,
		MarkdownDescription: "The working keys of the group, oldest first. The keys themselves are not in it: WatchFor cannot read them.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the key, the second half of its import ID."},
			"name":         schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the key."},
			"created_at":   schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the key was made (RFC 3339, UTC)."},
			"last_used_at": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When a sandbox last reported with the key or a token it signed (RFC 3339, UTC). Null before that."},
		}},
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One group of sandboxes, looked up by `id` or by its exact `name`, with its working keys. " +
			"[`watchfor_sandbox_group`](../resources/sandbox_group.md) says what a group is.\n\n" +
			"The numbers change with the reports of the sandboxes; a value that depends on them changes with them. The sandboxes themselves are not in it.",
		Attributes: attrs,
	}
}

func (d *sandboxGroupDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *sandboxGroupDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *sandboxGroupDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model sandboxGroupDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	group := d.find(ctx, model, &resp.Diagnostics)
	if group == nil {
		return
	}
	keys, err := d.client.ListSandboxKeys(ctx, group.ID)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the keys of group of sandboxes "+group.ID, err)
		return
	}
	model.sandboxGroupSummaryModel = sandboxGroupSummary(group, &resp.Diagnostics)
	model.Keys = make([]sandboxKeyDataModel, 0, len(keys))
	for i := range keys {
		k := &keys[i]
		model.Keys = append(model.Keys, sandboxKeyDataModel{
			ID: types.StringValue(k.ID), Name: types.StringValue(k.Name),
			CreatedAt: timestamp(&k.CreatedAt, &resp.Diagnostics), LastUsedAt: timestamp(k.LastUsedAt, &resp.Diagnostics),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// find looks the group up by the argument that is set, and returns nil
// after an error.
func (d *sandboxGroupDataSource) find(ctx context.Context, config sandboxGroupDataModel, diags *diag.Diagnostics) *client.SandboxGroup {
	if known(config.ID) {
		id := config.ID.ValueString()
		group, err := d.client.GetSandboxGroup(ctx, id)
		if client.IsNotFound(err) {
			diags.AddAttributeError(path.Root("id"), "Group of sandboxes not found", "This organization has no group of sandboxes with the ID "+id+".")
			return nil
		}
		if err != nil {
			addAPIError(diags, "read group of sandboxes "+id, err)
			return nil
		}
		return group
	}

	// The API has no lookup by name; the list says all this data source
	// does. Names are unique.
	name := config.Name.ValueString()
	groups, err := d.client.ListSandboxGroups(ctx)
	if err != nil {
		addAPIError(diags, "look up the group of sandboxes named "+quoted(name), err)
		return nil
	}
	for i := range groups {
		if groups[i].Name == name {
			return &groups[i]
		}
	}
	diags.AddAttributeError(path.Root("name"), "Group of sandboxes not found",
		"No group of sandboxes of this organization is named "+quoted(name)+". The name must match exactly, including case.")
	return nil
}

// sandboxGroupSummary maps an API group to what the data sources say about
// one.
func sandboxGroupSummary(g *client.SandboxGroup, diags *diag.Diagnostics) sandboxGroupSummaryModel {
	incidents := make([]sandboxIncidentModel, 0, len(g.OpenIncidents))
	for _, i := range g.OpenIncidents {
		incidents = append(incidents, sandboxIncidentModel{
			ID: types.StringValue(i.ID), Severity: types.StringValue(i.Severity), RuleName: types.StringPointerValue(i.RuleName),
		})
	}
	return sandboxGroupSummaryModel{
		ID:              types.StringValue(g.ID),
		Name:            types.StringValue(g.Name),
		SandboxProvider: types.StringPointerValue(g.Provider),
		Paused:          types.BoolValue(g.Paused),
		MonitorID:       types.StringValue(g.MonitorID),
		Running:         types.Int64Value(g.Running),
		TurnedAway:      types.Int64Value(g.TurnedAway),
		Last24Hours: &sandboxDayModel{
			Started:     types.Int64Value(g.Last24Hours.Started),
			Finished:    types.Int64Value(g.Last24Hours.Finished),
			Failed:      types.Int64Value(g.Last24Hours.Failed),
			Stopped:     types.Int64Value(g.Last24Hours.Stopped),
			OutOfMemory: types.Int64Value(g.Last24Hours.OutOfMemory),
		},
		OpenIncidents:         incidents,
		ReportIntervalSeconds: types.Int64Value(g.ReportIntervalSeconds),
		KeepDays:              types.Int64Value(g.KeepDays),
		FirstReportAt:         timestamp(g.FirstReportAt, diags),
		DashboardURL:          types.StringValue(g.DashboardURL),
		CreatedAt:             timestamp(&g.CreatedAt, diags),
	}
}
