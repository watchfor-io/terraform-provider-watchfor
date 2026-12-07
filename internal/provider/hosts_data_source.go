package provider

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource              = (*hostsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*hostsDataSource)(nil)
)

type hostsDataSource struct {
	client *client.Client
}

func newHostsDataSource() datasource.DataSource {
	return &hostsDataSource{}
}

type hostsModel struct {
	Status types.String `tfsdk:"status"`
	IDs    types.List   `tfsdk:"ids"`
	Hosts  types.List   `tfsdk:"hosts"`
}

var hostAttrTypes = map[string]attr.Type{
	"id":                    types.StringType,
	"name":                  types.StringType,
	"description":           types.StringType,
	"monitor_id":            types.StringType,
	"status":                types.StringType,
	"last_seen_at":          types.StringType,
	"agent_version":         types.StringType,
	"os":                    types.StringType,
	"kernel":                types.StringType,
	"arch":                  types.StringType,
	"tags":                  types.SetType{ElemType: types.StringType},
	"push_interval_seconds": types.Int64Type,
	"created_at":            types.StringType,
}

func (d *hostsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_hosts"
}

func (d *hostsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The hosts of the organization: servers that run the WatchFor agent. Hosts that were removed are not listed. " +
			"A host's `monitor_id` is what a maintenance window refers to.\n\n" +
			"Agent tokens are never part of this data source: the API does not return them.",
		Attributes: map[string]schema.Attribute{
			"status": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Only hosts in this state: `online`, `stale` (late), `offline` or `never` (the agent has not reported yet). " +
					"Left out, all hosts are returned.",
				Validators: []validator.String{stringvalidator.OneOf("online", "stale", "offline", "never")},
			},
			"ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the matching hosts, in the order of `hosts`.",
			},
			"hosts": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The matching hosts, sorted by name, then by ID.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":            schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the host (UUID)."},
						"name":          schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the host."},
						"description":   schema.StringAttribute{Computed: true, MarkdownDescription: "Notes on the host, when it has any."},
						"monitor_id":    schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the host's own monitor, which its alert rules, incidents and uptime belong to."},
						"status":        schema.StringAttribute{Computed: true, MarkdownDescription: "`online`, `stale`, `offline` or `never`."},
						"last_seen_at":  schema.StringAttribute{Computed: true, MarkdownDescription: "When the agent last reported (RFC 3339); null before the first report."},
						"agent_version": schema.StringAttribute{Computed: true, MarkdownDescription: "Version of the agent, once it has reported."},
						"os":            schema.StringAttribute{Computed: true, MarkdownDescription: "Operating system the agent reports."},
						"kernel":        schema.StringAttribute{Computed: true, MarkdownDescription: "Kernel version the agent reports."},
						"arch":          schema.StringAttribute{Computed: true, MarkdownDescription: "CPU architecture the agent reports."},
						"tags": schema.SetAttribute{
							ElementType:         types.StringType,
							Computed:            true,
							MarkdownDescription: "Tags from the agent's configuration file, as `key=value` strings.",
						},
						"push_interval_seconds": schema.Int64Attribute{Computed: true, MarkdownDescription: "Seconds between two reports of the agent. Set by the plan."},
						"created_at":            schema.StringAttribute{Computed: true, MarkdownDescription: "When the host was added (RFC 3339)."},
					},
				},
			},
		},
	}
}

func (d *hostsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *hostsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model hostsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	hosts, err := d.client.ListHosts(ctx, model.Status.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the hosts", err)
		return
	}
	sort.SliceStable(hosts, func(i, j int) bool {
		if hosts[i].Name != hosts[j].Name {
			return hosts[i].Name < hosts[j].Name
		}
		return hosts[i].ID < hosts[j].ID
	})

	ids := make([]string, 0, len(hosts))
	objects := make([]attr.Value, 0, len(hosts))
	for _, h := range hosts {
		ids = append(ids, h.ID)
		objects = append(objects, types.ObjectValueMust(hostAttrTypes, map[string]attr.Value{
			"id":                    types.StringValue(h.ID),
			"name":                  types.StringValue(h.Name),
			"description":           types.StringPointerValue(h.Description),
			"monitor_id":            types.StringPointerValue(h.MonitorID),
			"status":                types.StringValue(h.Status),
			"last_seen_at":          types.StringPointerValue(h.LastSeenAt),
			"agent_version":         types.StringPointerValue(h.AgentVersion),
			"os":                    types.StringPointerValue(h.OS),
			"kernel":                types.StringPointerValue(h.Kernel),
			"arch":                  types.StringPointerValue(h.Arch),
			"tags":                  stringSet(h.Tags),
			"push_interval_seconds": types.Int64Value(h.PushIntervalSeconds),
			"created_at":            types.StringValue(h.CreatedAt),
		}))
	}
	model.IDs = stringList(ids)
	model.Hosts = types.ListValueMust(types.ObjectType{AttrTypes: hostAttrTypes}, objects)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
