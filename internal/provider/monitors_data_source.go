package provider

import (
	"context"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/catalog"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource              = (*monitorsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*monitorsDataSource)(nil)
)

type monitorsDataSource struct {
	client *client.Client
}

func newMonitorsDataSource() datasource.DataSource {
	return &monitorsDataSource{}
}

type monitorsModel struct {
	Type       types.String `tfsdk:"type"`
	Tag        types.String `tfsdk:"tag"`
	NamePrefix types.String `tfsdk:"name_prefix"`
	IDs        types.List   `tfsdk:"ids"`
	Monitors   types.List   `tfsdk:"monitors"`
}

var monitorSummaryAttrTypes = map[string]attr.Type{
	"id":          types.StringType,
	"name":        types.StringType,
	"type":        types.StringType,
	"target":      types.StringType,
	"description": types.StringType,
	"interval":    types.Int64Type,
	"tags":        types.ListType{ElemType: types.StringType},
	"paused":      types.BoolType,
}

func (d *monitorsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitors"
}

func (d *monitorsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The monitors of the organization, optionally of one type, with one tag, or with a name prefix: their IDs, names and targets. " +
			"Settings and status of one monitor are read with the [`watchfor_monitor`](monitor.md) data source.\n\n" +
			"Uses: `for_each` over monitors that Terraform does not manage (a maintenance window or a status page component for every monitor of a team), " +
			"a `check` that no monitor of a tag is paused, the IDs for `import` blocks. Monitors of hosts are not listed; see [`watchfor_hosts`](hosts.md).",
		Attributes: map[string]schema.Attribute{
			"type": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Only monitors of this type, e.g. `http`.",
				Validators:          []validator.String{stringvalidator.OneOf(catalog.Get().TypeIDs()...)},
			},
			"tag": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Only monitors with this tag.",
				Validators:          []validator.String{stringvalidator.RegexMatches(tagPattern, "must be a tag: lower-case letters, digits, `:` and `-`, up to 32 characters")},
			},
			"name_prefix": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Only monitors whose name starts with this text (letter case matters).",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the monitors, in the order of `monitors`.",
			},
			"monitors": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The monitors, sorted by name, then by ID.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the monitor (UUID)."},
						"name":        schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the monitor."},
						"type":        schema.StringAttribute{Computed: true, MarkdownDescription: "Monitor type."},
						"target":      schema.StringAttribute{Computed: true, MarkdownDescription: "What the monitor checks: a URL, a host name, an address. Null for a `heartbeat` monitor, whose ping path contains its token."},
						"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description, when it has one."},
						"interval":    schema.Int64Attribute{Computed: true, MarkdownDescription: "Seconds between checks."},
						"tags":        schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Tags, sorted."},
						"paused":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the monitor is paused."},
					},
				},
			},
		},
	}
}

func (d *monitorsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *monitorsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model monitorsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	monitors, err := d.client.ListMonitorStatuses(ctx, client.MonitorListOptions{
		Type: model.Type.ValueString(), Tag: model.Tag.ValueString(), Query: model.NamePrefix.ValueString(),
	})
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the monitors", err)
		return
	}
	kept := monitors[:0]
	for _, m := range monitors {
		if strings.HasPrefix(m.Name, model.NamePrefix.ValueString()) {
			kept = append(kept, m)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].Name != kept[j].Name {
			return kept[i].Name < kept[j].Name
		}
		return kept[i].ID < kept[j].ID
	})

	ids := make([]string, 0, len(kept))
	objects := make([]attr.Value, 0, len(kept))
	for _, m := range kept {
		tags := append([]string(nil), m.Tags...)
		sort.Strings(tags)
		ids = append(ids, m.ID)
		objects = append(objects, types.ObjectValueMust(monitorSummaryAttrTypes, map[string]attr.Value{
			"id":          types.StringValue(m.ID),
			"name":        types.StringValue(m.Name),
			"type":        types.StringValue(m.Type),
			"target":      publicTarget(m.Type, m.Target),
			"description": types.StringPointerValue(m.Description),
			"interval":    types.Int64Value(m.IntervalSeconds),
			"tags":        stringList(tags),
			"paused":      types.BoolValue(m.Status == client.MonitorStatusPaused),
		}))
	}
	model.IDs = stringList(ids)
	model.Monitors = types.ListValueMust(types.ObjectType{AttrTypes: monitorSummaryAttrTypes}, objects)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
