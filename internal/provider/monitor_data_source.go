package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/monitortype"
)

var (
	_ datasource.DataSource                     = (*monitorDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*monitorDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*monitorDataSource)(nil)
)

type monitorDataSource struct {
	client *client.Client
}

func newMonitorDataSource() datasource.DataSource {
	return &monitorDataSource{}
}

type monitorDataModel struct {
	ID                   types.String         `tfsdk:"id"`
	Name                 types.String         `tfsdk:"name"`
	Type                 types.String         `tfsdk:"type"`
	Target               types.String         `tfsdk:"target"`
	Interval             types.Int64          `tfsdk:"interval"`
	Locations            types.Set            `tfsdk:"locations"`
	SchedulingStrategy   types.String         `tfsdk:"scheduling_strategy"`
	Tags                 types.Set            `tfsdk:"tags"`
	Description          types.String         `tfsdk:"description"`
	Paused               types.Bool           `tfsdk:"paused"`
	NotificationGroupIDs types.List           `tfsdk:"notification_group_ids"`
	RequiredCapabilities types.Set            `tfsdk:"required_capabilities"`
	ConfigJSON           jsontypes.Normalized `tfsdk:"config_json"`
	PingURL              types.String         `tfsdk:"ping_url"`
	CreatedAt            timetypes.RFC3339    `tfsdk:"created_at"`
	UpdatedAt            timetypes.RFC3339    `tfsdk:"updated_at"`
	Status               types.String         `tfsdk:"status"`
	StatusReason         types.String         `tfsdk:"status_reason"`
	StatusSince          timetypes.RFC3339    `tfsdk:"status_since"`
	Maintenance          types.Bool           `tfsdk:"maintenance"`
	AlertsMuted          types.Bool           `tfsdk:"alerts_muted"`
	AlertsMutedUntil     timetypes.RFC3339    `tfsdk:"alerts_muted_until"`
	HasNotificationRoute types.Bool           `tfsdk:"has_notification_route"`
	LastCheck            types.Object         `tfsdk:"last_check"`
}

var lastCheckAttrTypes = map[string]attr.Type{
	"at":          timetypes.RFC3339Type{},
	"success":     types.BoolType,
	"duration_ms": types.Int64Type,
	"location":    types.StringType,
	"error":       types.StringType,
	"status_code": types.Int64Type,
}

func (d *monitorDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitor"
}

func (d *monitorDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One monitor, looked up by `id` or by its exact `name`, with what the monitor resources (`watchfor_http_monitor`, …) leave out on purpose: " +
			"the current status and the full config as the server has it.\n\n" +
			"Use it to reference a monitor that is managed elsewhere (`monitor_id` of an alert rule), or to read a setting the server chose. " +
			"The status attributes change with every check; a value that depends on them changes with them.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "ID of the monitor (UUID). Exactly one of `id` and `name` must be set.",
				Validators:          []validator.String{uuidValidator{}},
			},
			"name": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Name of the monitor, exactly as it is stored. Names are not unique in WatchFor: the lookup fails when several monitors have the name. " +
					"Exactly one of `id` and `name` must be set.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"type":   schema.StringAttribute{Computed: true, MarkdownDescription: "Monitor type, e.g. `http`."},
			"target": schema.StringAttribute{Computed: true, MarkdownDescription: "What is checked. Null for a `heartbeat` monitor: its target is the ping path, which contains the monitor's token (see `ping_url`)."},
			"interval": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "Seconds between checks. For a `heartbeat` monitor: the period of its schedule.",
			},
			"locations": schema.SetAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the probe locations that run the checks.",
			},
			"scheduling_strategy": schema.StringAttribute{Computed: true, MarkdownDescription: "`roundrobin`, `random` or `parallel`."},
			"tags": schema.SetAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "Tags of the monitor. Empty when it has none.",
			},
			"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Free text shown with the monitor. Null when it has none."},
			"paused":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether checks are paused."},
			"notification_group_ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the contact groups that are notified about this monitor's incidents, in order.",
			},
			"required_capabilities": schema.SetAttribute{
				ElementType: types.StringType,
				Computed:    true,
				MarkdownDescription: "Location capabilities the monitor needs, derived by the server from its settings: `ipv6`, `port25`, `chromium`, `playwright`, … " +
					"Every location of the monitor must have them.",
			},
			"config_json": schema.StringAttribute{
				CustomType: jsontypes.NormalizedType{},
				Computed:   true,
				MarkdownDescription: "The monitor's whole `config` object as the API returns it, as JSON: every setting with the server's defaults filled in, under the API's own " +
					"key names. Credentials are masked (`[redacted]`). Read a value with `jsondecode(…)`. The [Monitor types](../guides/monitor-types.md) guide " +
					"and the `watchfor_monitor_types` data source map the keys to the resource's arguments.",
			},
			"ping_url": schema.StringAttribute{
				Computed:            true,
				Sensitive:           true,
				MarkdownDescription: "`heartbeat` monitors only: the URL the monitored job calls. Anyone who has it can report for the job. Null for every other type.",
			},
			"created_at": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the monitor was created (RFC 3339, UTC)."},
			"updated_at": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the monitor was last changed (RFC 3339, UTC)."},
			"status": schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Current status: `up`, `degraded`, `down`, `paused` or `unknown` (no check yet). `down` means a confirmed critical incident is open; " +
					"a failed check that is not confirmed yet is `degraded`.",
			},
			"status_reason": schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Why the status is what it is: `ok`, `critical_incident`, `warning_incident`, `failed_check`, `confirming`, `paused`, `no_data` or `resuming`. " +
					"The API may add values.",
			},
			"status_since": schema.StringAttribute{
				CustomType:          timetypes.RFC3339Type{},
				Computed:            true,
				MarkdownDescription: "When the open incident behind the status started. Null without an open incident.",
			},
			"maintenance":            schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether an active maintenance window covers the monitor."},
			"alerts_muted":           schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether notifications of the monitor are muted."},
			"alerts_muted_until":     schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the mute ends. Null when not muted, or muted without an end."},
			"has_notification_route": schema.BoolAttribute{Computed: true, MarkdownDescription: "`false` when an incident of this monitor would notify nobody: no contact group of the monitor or its rules is served by an enabled channel."},
			"last_check": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The most recent check. Null when the monitor has not been checked yet.",
				Attributes: map[string]schema.Attribute{
					"at":          schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the check ran (RFC 3339, UTC)."},
					"success":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the probe reached the target and got an answer. An answer that then fails an alert rule (an HTTP 500) is still `true` here; see `status`."},
					"duration_ms": schema.Int64Attribute{Computed: true, MarkdownDescription: "Duration of the check in milliseconds."},
					"location":    schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the location the check ran from."},
					"error":       schema.StringAttribute{Computed: true, MarkdownDescription: "The error of a failed check. Null when it succeeded."},
					"status_code": schema.Int64Attribute{Computed: true, MarkdownDescription: "HTTP status code, for `http` and `api` monitors. Null otherwise."},
				},
			},
		},
	}
}

func (d *monitorDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *monitorDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *monitorDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config monitorDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := config.ID.ValueString()
	if known(config.Name) {
		name := config.Name.ValueString()
		matches, err := d.client.FindMonitorsByName(ctx, name)
		if err != nil {
			addAPIError(&resp.Diagnostics, "look up the monitor named "+quoted(name), err)
			return
		}
		switch len(matches) {
		case 0:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Monitor not found",
				"No monitor of this organization is named "+quoted(name)+". The name must match exactly, including case.")
			return
		case 1:
			id = matches[0].ID
		default:
			ids := make([]string, len(matches))
			for i, m := range matches {
				ids[i] = m.ID
			}
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Several monitors have this name",
				fmt.Sprintf("%d monitors are named %s: %s. Look the monitor up by `id` instead.", len(matches), quoted(name), strings.Join(ids, ", ")))
			return
		}
	}

	m, err := d.client.GetMonitorStatus(ctx, id)
	if client.IsNotFound(err) {
		resp.Diagnostics.AddAttributeError(path.Root("id"), "Monitor not found", "This organization has no monitor with the ID "+id+".")
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read monitor "+id, err)
		return
	}

	state, diags := monitorDataFromAPI(m)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func monitorDataFromAPI(m *client.MonitorStatus) (monitorDataModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	cfg, err := monitortype.DecodeConfig(m.Config)
	if err != nil {
		diags.AddError("Unexpected API response", "Monitor "+m.ID+": "+err.Error())
		return monitorDataModel{}, diags
	}
	encoded, err := marshalJSONObject(cfg)
	if err != nil {
		diags.AddError("Unexpected API response", "Monitor "+m.ID+": encoding config: "+err.Error())
		return monitorDataModel{}, diags
	}

	out := monitorDataModel{
		ID:                   types.StringValue(m.ID),
		Name:                 types.StringValue(m.Name),
		Type:                 types.StringValue(m.Type),
		Target:               publicTarget(m.Type, m.Target),
		Interval:             types.Int64Value(m.IntervalSeconds),
		Locations:            stringSet(m.Locations),
		SchedulingStrategy:   types.StringValue(m.SchedulingStrategy),
		Tags:                 stringSet(m.Tags),
		Description:          types.StringNull(),
		Paused:               types.BoolValue(!m.Active),
		NotificationGroupIDs: stringList(configStrings(cfg[keyNotificationGroupIDs])),
		RequiredCapabilities: stringSet(m.RequiredCapabilities),
		ConfigJSON:           jsontypes.NewNormalizedValue(encoded),
		PingURL:              types.StringPointerValue(m.PingURL),
		CreatedAt:            timestamp(&m.CreatedAt, &diags),
		UpdatedAt:            timestamp(&m.UpdatedAt, &diags),
		Status:               types.StringValue(m.Status),
		StatusReason:         types.StringValue(m.StatusReason),
		StatusSince:          timestamp(m.StatusSince, &diags),
		Maintenance:          types.BoolValue(m.Maintenance),
		AlertsMuted:          types.BoolValue(m.AlertsMuted),
		AlertsMutedUntil:     timestamp(m.AlertsMutedUntil, &diags),
		HasNotificationRoute: types.BoolPointerValue(m.HasNotificationRoute),
		LastCheck:            types.ObjectNull(lastCheckAttrTypes),
	}
	if m.Description != nil && *m.Description != "" {
		out.Description = types.StringValue(*m.Description)
	}
	if c := m.LastCheck; c != nil {
		out.LastCheck = types.ObjectValueMust(lastCheckAttrTypes, map[string]attr.Value{
			"at":          timestamp(&c.At, &diags),
			"success":     types.BoolValue(c.Success),
			"duration_ms": types.Int64Value(c.DurationMs),
			"location":    types.StringValue(c.Location),
			"error":       types.StringPointerValue(c.Error),
			"status_code": types.Int64PointerValue(c.StatusCode),
		})
	}
	return out, diags
}

// timestamp converts an API timestamp to state, as the API wrote it. A nil
// or empty value is null; one that is not RFC 3339 is null with a warning,
// so that a format change in the API does not fail a read.
func timestamp(v *string, diags *diag.Diagnostics) timetypes.RFC3339 {
	if v == nil || *v == "" {
		return timetypes.NewRFC3339Null()
	}
	value, d := timetypes.NewRFC3339Value(*v)
	if d.HasError() {
		diags.AddWarning("Unexpected timestamp from the API", "The value "+quoted(*v)+" is not an RFC 3339 timestamp and was read as null.")
		return timetypes.NewRFC3339Null()
	}
	return value
}

func quoted(s string) string {
	return fmt.Sprintf("%q", s)
}
