package provider

import (
	"context"
	"math"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource              = (*planDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*planDataSource)(nil)
)

type planDataSource struct {
	client *client.Client
}

func newPlanDataSource() datasource.DataSource {
	return &planDataSource{}
}

type planModel struct {
	Name    types.String `tfsdk:"name"`
	Limits  types.Object `tfsdk:"limits"`
	Usage   types.Object `tfsdk:"usage"`
	AIAgent types.Object `tfsdk:"ai_agent"`
}

// planFieldKind is the type of a field of `limits` or `usage`.
type planFieldKind uint8

const (
	planNumber    planFieldKind = iota // integer
	planFlag                           // boolean
	planNumberMap                      // object of integers, keyed by monitor type
	planStringSet                      // array of strings
)

// planField is one field of GET /plan. The attribute has the API's name.
type planField struct {
	name        string
	kind        planFieldKind
	description string
}

// planLimits and planUsage are the fields the data source exposes, in the
// order of the documentation. A field the API adds later is ignored until
// it is listed here; one it stops sending reads as null.
var planLimits = []planField{
	{"max_monitors", planNumber, "Monitors. A host's own monitor does not count."},
	{"max_monitors_by_type", planNumberMap, "Limits per monitor type, inside `max_monitors`. A type that is not in the map has no limit of its own."},
	{"min_interval_seconds", planNumber, "Shortest check interval, in seconds."},
	{"min_interval_seconds_by_type", planNumberMap, "Shortest check interval per monitor type, in seconds."},
	{"max_members", planNumber, "Members of the organization."},
	{"max_status_pages", planNumber, "Status pages."},
	{"max_contacts", planNumber, "Contacts."},
	{"max_contact_groups", planNumber, "Contact groups."},
	{"max_maintenance_windows", planNumber, "Maintenance windows that are upcoming or running. Windows that have ended do not count."},
	{"max_on_call_schedules", planNumber, "On-call schedules."},
	{"max_regions", planNumber, "Regions one monitor may be checked from."},
	{"max_locations", planNumber, "Locations one monitor may be checked from."},
	{"allow_city_selection", planFlag, "Whether a monitor may be checked from single cities. If not, it is checked from every location of each region it uses."},
	{"max_parallel_monitors", planNumber, "Monitors with the `parallel` scheduling strategy."},
	{"allowed_strategies", planStringSet, "Values of a monitor's `scheduling_strategy` the plan allows."},
	{"allow_postmortems", planFlag, "Whether post-mortems are part of the plan."},
	{"allow_incident_comments", planFlag, "Whether incident comments are part of the plan."},
	{"api_requests_per_minute", planNumber, "Requests per minute of one API key. 0 means the plan has no API access."},
	{"allow_prometheus_metrics", planFlag, "Whether the Prometheus metrics endpoint is part of the plan."},
	{"run_now_per_hour", planNumber, "On-demand checks per monitor per hour."},
	{"max_hosts", planNumber, "Hosts (servers with the WatchFor agent)."},
	{"max_browser_checks", planNumber, "Monitors of the type `playwright` (browser checks)."},
	{"max_browser_check_runs_per_month", planNumber, "Scheduled browser-check runs in 30 days, projected from interval and locations."},
	{"allow_ssl_grade", planFlag, "Whether `ssl` monitors may track the TLS grade."},
	{"max_playwright_timeout_seconds", planNumber, "Longest run of one browser check, in seconds."},
	{"max_playwright_locations", planNumber, "Locations one browser check may run from at once."},
	{"playwright_test_runs_per_hour", planNumber, "Test runs of browser-check scripts per organization per hour."},
	{"max_integrity_pages_per_monitor", planNumber, "Pages one `integrity` monitor may watch."},
	{"max_integrity_browser_monitors", planNumber, "`integrity` monitors in browser mode."},
	{"allow_integrity_script_content", planFlag, "Whether `integrity` monitors may hash external scripts."},
	{"max_ports_per_monitor", planNumber, "Ports one `ports` monitor may check. 0 means the plan has no `ports` monitors."},
	{"max_seo_pages_per_monitor", planNumber, "Pages one `seo` monitor may check. 0 means the plan has no `seo` monitors."},
	{"max_homes", planNumber, "Homes (Home Assistant installs), extra homes included."},
	{"home_alive_seconds", planNumber, "How often Home Assistant reports that it is alive, in seconds."},
	{"max_sandbox_groups", planNumber, "Groups of sandboxes."},
	{"max_running_sandboxes", planNumber, "Sandboxes that are watched at the same time in the whole organization."},
	{"sandbox_report_interval_seconds", planNumber, "Seconds between two reports of one sandbox."},
	{"sandbox_keep_days", planNumber, "Days a finished sandbox stays in the list."},
}

var planUsage = []planField{
	{"monitors", planNumber, "Monitors of all types, against `limits.max_monitors`."},
	{"monitors_by_type", planNumberMap, "Monitors per type, against `limits.max_monitors_by_type`. A type without monitors is not in the map."},
	{"status_pages", planNumber, "Status pages."},
	{"contacts", planNumber, "Contacts."},
	{"contact_groups", planNumber, "Contact groups."},
	{"maintenance_windows", planNumber, "Maintenance windows that are upcoming or running."},
	{"members", planNumber, "Members of the organization."},
	{"hosts", planNumber, "Hosts that have not been removed."},
	{"on_call_schedules", planNumber, "On-call schedules."},
	{"browser_checks", planNumber, "Monitors of the type `playwright`."},
	{"browser_check_runs_per_month", planNumber, "Scheduled browser-check runs in 30 days, projected from the active checks."},
	{"homes", planNumber, "Homes that hold a place, against `limits.max_homes`."},
	{"sandbox_groups", planNumber, "Groups of sandboxes, paused ones too, against `limits.max_sandbox_groups`."},
	{"running_sandboxes", planNumber, "Sandboxes that run now, against `limits.max_running_sandboxes`."},
}

var planAgent = []planField{
	{"enabled", planFlag, "Whether the AI Agent is switched on for the organization."},
	{"credits_left", planNumber, "Credits the organization has now. They never expire."},
	{"plan_credits", planNumber, "Credits the plan brings, once: not a monthly amount."},
}

func (k planFieldKind) attrType() attr.Type {
	switch k {
	case planFlag:
		return types.BoolType
	case planNumberMap:
		return types.MapType{ElemType: types.Int64Type}
	case planStringSet:
		return types.SetType{ElemType: types.StringType}
	default:
		return types.Int64Type
	}
}

func planAttrTypes(fields []planField) map[string]attr.Type {
	out := make(map[string]attr.Type, len(fields))
	for _, f := range fields {
		out[f.name] = f.kind.attrType()
	}
	return out
}

func planAttributes(fields []planField) map[string]schema.Attribute {
	out := make(map[string]schema.Attribute, len(fields))
	for _, f := range fields {
		switch f.kind {
		case planFlag:
			out[f.name] = schema.BoolAttribute{Computed: true, MarkdownDescription: f.description}
		case planNumberMap:
			out[f.name] = schema.MapAttribute{ElementType: types.Int64Type, Computed: true, MarkdownDescription: f.description}
		case planStringSet:
			out[f.name] = schema.SetAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: f.description}
		default:
			out[f.name] = schema.Int64Attribute{Computed: true, MarkdownDescription: f.description}
		}
	}
	return out
}

func (d *planDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_plan"
}

func (d *planDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's plan: its limits and how much of them is in use. " +
			"Use it in a `precondition` or a `check` block to stop a plan that would exceed a limit before anything is created, " +
			"instead of failing half-way through an apply with a 403.\n\n" +
			"In `limits`, **-1 means unlimited** and **0 means the plan does not include the feature**; a positive number is the cap. " +
			"A comparison therefore has to allow for -1, as the example does.\n\n" +
			"`usage` is read when Terraform plans. Objects created by the same apply are not in it.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the plan, e.g. `Free`, `Pro`, `Business`."},
			"limits": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The limits of the plan. -1 = unlimited, 0 = not included. Null when the organization has no plan record.",
				Attributes:          planAttributes(planLimits),
			},
			"usage": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "What the organization uses now.",
				Attributes:          planAttributes(planUsage),
			},
			"ai_agent": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The AI Agent in the dashboard and the app.",
				Attributes:          planAttributes(planAgent),
			},
		},
	}
}

func (d *planDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *planDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	plan, err := d.client.GetPlan(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the plan", err)
		return
	}
	model := planModel{
		Name:    types.StringValue(plan.Name),
		Limits:  types.ObjectNull(planAttrTypes(planLimits)),
		Usage:   planObject(planUsage, plan.Usage),
		AIAgent: planObject(planAgent, plan.AIAgent),
	}
	if plan.Limits != nil {
		model.Limits = planObject(planLimits, plan.Limits)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// planObject converts decoded JSON to the object of fields. A field that is
// missing, or has another type than expected, is null (rule 7).
func planObject(fields []planField, values map[string]any) types.Object {
	attrs := make(map[string]attr.Value, len(fields))
	for _, f := range fields {
		v := values[f.name]
		switch f.kind {
		case planFlag:
			attrs[f.name] = types.BoolNull()
			if b, ok := v.(bool); ok {
				attrs[f.name] = types.BoolValue(b)
			}
		case planNumberMap:
			attrs[f.name] = types.MapNull(types.Int64Type)
			if m, ok := v.(map[string]any); ok {
				elems := make(map[string]attr.Value, len(m))
				for key, raw := range m {
					if n := jsonInt(raw); !n.IsNull() {
						elems[key] = n
					}
				}
				attrs[f.name] = types.MapValueMust(types.Int64Type, elems)
			}
		case planStringSet:
			attrs[f.name] = types.SetNull(types.StringType)
			if list, ok := v.([]any); ok {
				var items []string
				for _, raw := range list {
					if s, ok := raw.(string); ok {
						items = append(items, s)
					}
				}
				attrs[f.name] = stringSet(items)
			}
		default:
			attrs[f.name] = jsonInt(v)
		}
	}
	return types.ObjectValueMust(planAttrTypes(fields), attrs)
}

// jsonInt converts a decoded JSON number that is a whole number to an
// Int64; anything else is null.
func jsonInt(v any) types.Int64 {
	f, ok := v.(float64)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return types.Int64Null()
	}
	return types.Int64Value(int64(f))
}
