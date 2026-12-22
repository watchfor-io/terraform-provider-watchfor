package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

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
	_ datasource.DataSource                     = (*homeDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*homeDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*homeDataSource)(nil)
)

type homeDataSource struct {
	client *client.Client
}

func newHomeDataSource() datasource.DataSource {
	return &homeDataSource{}
}

// homeSummaryModel is what both homes data sources say about a home.
type homeSummaryModel struct {
	ID                 types.String      `tfsdk:"id"`
	Name               types.String      `tfsdk:"name"`
	MonitorID          types.String      `tfsdk:"monitor_id"`
	Platform           types.String      `tfsdk:"platform"`
	InstanceShort      types.String      `tfsdk:"instance_short"`
	PlatformVersion    types.String      `tfsdk:"platform_version"`
	IntegrationVersion types.String      `tfsdk:"integration_version"`
	State              types.String      `tfsdk:"state"`
	Status             types.String      `tfsdk:"status"`
	LastReportAt       timetypes.RFC3339 `tfsdk:"last_report_at"`
	ChecksCount        types.Int64       `tfsdk:"checks_count"`
	ProblemsCount      types.Int64       `tfsdk:"problems_count"`
	AliveSeconds       types.Int64       `tfsdk:"alive_seconds"`
	SilenceSeconds     types.Int64       `tfsdk:"silence_seconds"`
	TimeZone           types.String      `tfsdk:"time_zone"`
	QuietStart         types.String      `tfsdk:"quiet_start"`
	QuietEnd           types.String      `tfsdk:"quiet_end"`
	DigestTime         types.String      `tfsdk:"digest_time"`
	GoneSeverity       types.String      `tfsdk:"gone_severity"`
	Private            types.Bool        `tfsdk:"private"`
	DashboardURL       types.String      `tfsdk:"dashboard_url"`
	CreatedAt          timetypes.RFC3339 `tfsdk:"created_at"`
}

type homeCheckModel struct {
	Key    types.String      `tfsdk:"key"`
	Name   types.String      `tfsdk:"name"`
	Group  types.String      `tfsdk:"group"`
	Origin types.String      `tfsdk:"origin"`
	Status types.String      `tfsdk:"status"`
	Since  timetypes.RFC3339 `tfsdk:"since"`
	Paused types.Bool        `tfsdk:"paused"`
}

type homeDataModel struct {
	homeSummaryModel
	Checks []homeCheckModel `tfsdk:"checks"`
}

// homeSummaryAttributes are the attributes of a home both data sources
// have, all computed. The single-home data source overrides `id` and
// `name`, which are its arguments.
func homeSummaryAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":   schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the home (UUID)."},
		"name": schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the home."},
		"monitor_id": schema.StringAttribute{Computed: true,
			MarkdownDescription: "ID of the home's own monitor, which its incidents and uptime belong to: the ID to give a maintenance window."},
		"platform": schema.StringAttribute{Computed: true, MarkdownDescription: "What runs the home: `home_assistant`."},
		"instance_short": schema.StringAttribute{Computed: true,
			MarkdownDescription: "First 8 characters of the ID of the Home Assistant install, to tell two homes with the same name apart."},
		"platform_version":    schema.StringAttribute{Computed: true, MarkdownDescription: "Version of Home Assistant. Null when it is not known."},
		"integration_version": schema.StringAttribute{Computed: true, MarkdownDescription: "Version of the WatchFor integration in Home Assistant. Null when it is not known."},
		"state": schema.StringAttribute{Computed: true,
			MarkdownDescription: "`active`, `waiting_first_report`, `waiting_for_slot` (the plan has no room for another home) or `paused`."},
		"status":         schema.StringAttribute{Computed: true, MarkdownDescription: "`up`, `down` (Home Assistant is unreachable) or `unknown`."},
		"last_report_at": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the home last reported (RFC 3339, UTC). Null before the first report."},
		"checks_count":   schema.Int64Attribute{Computed: true, MarkdownDescription: "Number of checks the home has."},
		"problems_count": schema.Int64Attribute{Computed: true, MarkdownDescription: "Number of checks with a problem now."},
		"alive_seconds":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Seconds between two signs of life from Home Assistant. Set by the plan."},
		"silence_seconds": schema.Int64Attribute{Computed: true,
			MarkdownDescription: "Seconds without a sign of life after which the home is unreachable."},
		"time_zone": schema.StringAttribute{Computed: true, MarkdownDescription: "IANA time zone of the home, set in Home Assistant. The quiet window and the digest use it."},
		"quiet_start": schema.StringAttribute{Computed: true,
			MarkdownDescription: "Start of the quiet window, `HH:MM`. Null without a quiet window."},
		"quiet_end":   schema.StringAttribute{Computed: true, MarkdownDescription: "End of the quiet window, `HH:MM`. Null without a quiet window."},
		"digest_time": schema.StringAttribute{Computed: true, MarkdownDescription: "Time of day the daily digest is sent, `HH:MM`."},
		"gone_severity": schema.StringAttribute{Computed: true,
			MarkdownDescription: "How a check alerts whose sensors are gone from Home Assistant: `critical`, `warning`, `digest` or `off`."},
		"private": schema.BoolAttribute{Computed: true,
			MarkdownDescription: "Whether private mode is on in Home Assistant: names of devices and people stay there."},
		"dashboard_url": schema.StringAttribute{Computed: true, MarkdownDescription: "Address of the home's page in the dashboard."},
		"created_at":    schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the home was registered (RFC 3339, UTC)."},
	}
}

func (d *homeDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_home"
}

func (d *homeDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := homeSummaryAttributes()
	attrs["id"] = schema.StringAttribute{
		Optional: true, Computed: true,
		MarkdownDescription: "ID of the home (UUID). Exactly one of `id` and `name` must be set.",
		Validators:          []validator.String{uuidValidator{}},
	}
	attrs["name"] = schema.StringAttribute{
		Optional: true, Computed: true,
		MarkdownDescription: "Name of the home, exactly as it is stored. Names are not unique: the lookup fails when several homes have the name. " +
			"Exactly one of `id` and `name` must be set.",
		Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
	}
	attrs["checks"] = schema.ListNestedAttribute{
		Computed:            true,
		MarkdownDescription: "The checks of the home, sorted by key. Home Assistant decides which they are.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"key":  schema.StringAttribute{Computed: true, MarkdownDescription: "Key of the check, which `watchfor_home_alerting` refers to it by."},
			"name": schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the check."},
			"group": schema.StringAttribute{Computed: true,
				MarkdownDescription: "The alerting row the check belongs to: `safety`, `devices_offline`, `batteries_low`, `batteries_critical`, `system` or `watches`."},
			"origin": schema.StringAttribute{Computed: true, MarkdownDescription: "`preset` (comes with the integration) or `watch` (added in Home Assistant)."},
			"status": schema.StringAttribute{Computed: true, MarkdownDescription: "`ok`, `problem`, `paused` or `unknown`."},
			"since":  schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "Since when the check has its status (RFC 3339, UTC), when that is known."},
			"paused": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the check is paused in Home Assistant."},
		}},
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One home of the organization, looked up by `id` or by its exact `name`, with its checks. A home is one Home Assistant install, " +
			"registered by the WatchFor integration there.\n\n" +
			"Use it to give [`watchfor_home_settings`](../resources/home_settings.md) and [`watchfor_home_alerting`](../resources/home_alerting.md) the `home_id`, " +
			"and to look up the keys of the checks. The status attributes change with every report of the home; a value that depends on them changes with them.",
		Attributes: attrs,
	}
}

func (d *homeDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *homeDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *homeDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model homeDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	home := d.find(ctx, model, &resp.Diagnostics)
	if home == nil {
		return
	}
	checks, err := d.client.ListHomeChecks(ctx, home.ID)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the checks of home "+home.ID, err)
		return
	}
	sort.Slice(checks, func(i, j int) bool { return checks[i].Key < checks[j].Key })

	model.homeSummaryModel = homeSummary(home, &resp.Diagnostics)
	model.Checks = make([]homeCheckModel, 0, len(checks))
	for i := range checks {
		c := &checks[i]
		model.Checks = append(model.Checks, homeCheckModel{
			Key: types.StringValue(c.Key), Name: types.StringValue(c.Name), Group: types.StringValue(c.Group), Origin: types.StringValue(c.Origin),
			Status: types.StringValue(c.Status), Since: timestamp(c.Since, &resp.Diagnostics), Paused: types.BoolValue(c.Paused),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// find looks the home up by the argument that is set, and returns nil after
// an error.
func (d *homeDataSource) find(ctx context.Context, config homeDataModel, diags *diag.Diagnostics) *client.Home {
	if known(config.ID) {
		id := config.ID.ValueString()
		home, err := d.client.GetHome(ctx, id)
		if client.IsNotFound(err) {
			diags.AddAttributeError(path.Root("id"), "Home not found", "This organization has no home with the ID "+id+".")
			return nil
		}
		if err != nil {
			addAPIError(diags, "read home "+id, err)
			return nil
		}
		return home
	}

	// The API has no lookup by name; the list says all a single read does.
	name := config.Name.ValueString()
	homes, err := d.client.ListHomes(ctx)
	if err != nil {
		addAPIError(diags, "look up the home named "+quoted(name), err)
		return nil
	}
	var matches []*client.Home
	var ids []string
	for i := range homes {
		if homes[i].Name == name {
			matches = append(matches, &homes[i])
			ids = append(ids, homes[i].ID)
		}
	}
	switch len(matches) {
	case 0:
		diags.AddAttributeError(path.Root("name"), "Home not found",
			"No home of this organization is named "+quoted(name)+". The name must match exactly, including case.")
		return nil
	case 1:
		return matches[0]
	default:
		diags.AddAttributeError(path.Root("name"), "Several homes have this name",
			fmt.Sprintf("%d homes are named %s: %s. Look the home up by `id` instead.", len(matches), quoted(name), strings.Join(ids, ", ")))
		return nil
	}
}

// homeSummary maps an API home to what the data sources say about one.
func homeSummary(h *client.Home, diags *diag.Diagnostics) homeSummaryModel {
	return homeSummaryModel{
		ID:                 types.StringValue(h.ID),
		Name:               types.StringValue(h.Name),
		MonitorID:          types.StringValue(h.MonitorID),
		Platform:           types.StringValue(h.Platform),
		InstanceShort:      types.StringValue(h.InstanceShort),
		PlatformVersion:    types.StringPointerValue(h.PlatformVersion),
		IntegrationVersion: types.StringPointerValue(h.IntegrationVersion),
		State:              types.StringValue(h.State),
		Status:             types.StringValue(h.Status),
		LastReportAt:       timestamp(h.LastReportAt, diags),
		ChecksCount:        types.Int64Value(h.ChecksCount),
		ProblemsCount:      types.Int64Value(h.ProblemsCount),
		AliveSeconds:       types.Int64Value(h.AliveSeconds),
		SilenceSeconds:     types.Int64Value(h.SilenceSeconds),
		TimeZone:           types.StringValue(h.TimeZone),
		QuietStart:         types.StringPointerValue(h.QuietStart),
		QuietEnd:           types.StringPointerValue(h.QuietEnd),
		DigestTime:         types.StringValue(h.DigestTime),
		GoneSeverity:       types.StringValue(h.GoneSeverity),
		Private:            types.BoolValue(h.Private),
		DashboardURL:       types.StringValue(h.DashboardURL),
		CreatedAt:          timestamp(&h.CreatedAt, diags),
	}
}
