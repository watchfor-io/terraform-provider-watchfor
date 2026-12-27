package provider

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource              = (*sandboxGroupsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*sandboxGroupsDataSource)(nil)
)

type sandboxGroupsDataSource struct {
	client *client.Client
}

func newSandboxGroupsDataSource() datasource.DataSource {
	return &sandboxGroupsDataSource{}
}

type sandboxGroupsModel struct {
	IDs    types.List                 `tfsdk:"ids"`
	Groups []sandboxGroupSummaryModel `tfsdk:"groups"`
}

func (d *sandboxGroupsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sandbox_groups"
}

func (d *sandboxGroupsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every group of sandboxes of the organization, without keys. " +
			"The [`watchfor_sandbox_group`](sandbox_group.md) data source reads one group with its keys.",
		Attributes: map[string]schema.Attribute{
			"ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the groups, in the order of `groups`.",
			},
			"groups": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The groups, sorted by name, then by ID.",
				NestedObject:        schema.NestedAttributeObject{Attributes: sandboxGroupSummaryAttributes()},
			},
		},
	}
}

func (d *sandboxGroupsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *sandboxGroupsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	groups, err := d.client.ListSandboxGroups(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the groups of sandboxes", err)
		return
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Name != groups[j].Name {
			return groups[i].Name < groups[j].Name
		}
		return groups[i].ID < groups[j].ID
	})
	model := sandboxGroupsModel{Groups: make([]sandboxGroupSummaryModel, 0, len(groups))}
	ids := make([]string, 0, len(groups))
	for i := range groups {
		ids = append(ids, groups[i].ID)
		model.Groups = append(model.Groups, sandboxGroupSummary(&groups[i], &resp.Diagnostics))
	}
	model.IDs = stringList(ids)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
