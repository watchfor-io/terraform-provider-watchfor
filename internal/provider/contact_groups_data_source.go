package provider

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource              = (*contactGroupsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*contactGroupsDataSource)(nil)
)

type contactGroupsDataSource struct {
	client *client.Client
}

func newContactGroupsDataSource() datasource.DataSource {
	return &contactGroupsDataSource{}
}

type contactGroupsModel struct {
	IDs    types.List `tfsdk:"ids"`
	Groups types.List `tfsdk:"groups"`
}

var contactGroupAttrTypes = map[string]attr.Type{
	"id":           types.StringType,
	"name":         types.StringType,
	"description":  types.StringType,
	"is_default":   types.BoolType,
	"member_count": types.Int64Type,
}

func (d *contactGroupsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_contact_groups"
}

func (d *contactGroupsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every contact group of the organization. The members of a group are read with the " +
			"[`watchfor_contact_group`](contact_group.md) data source.",
		Attributes: map[string]schema.Attribute{
			"ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the groups, in the order of `groups`.",
			},
			"groups": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The groups, sorted by name, then by ID.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":           schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the group (UUID)."},
						"name":         schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the group."},
						"description":  schema.StringAttribute{Computed: true, MarkdownDescription: "Description of the group, when it has one."},
						"is_default":   schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is the organization's default group."},
						"member_count": schema.Int64Attribute{Computed: true, MarkdownDescription: "Number of contacts in the group."},
					},
				},
			},
		},
	}
}

func (d *contactGroupsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *contactGroupsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	groups, err := d.client.ListContactGroups(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the contact groups", err)
		return
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].Name != groups[j].Name {
			return groups[i].Name < groups[j].Name
		}
		return groups[i].ID < groups[j].ID
	})

	ids := make([]string, 0, len(groups))
	objects := make([]attr.Value, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, g.ID)
		objects = append(objects, types.ObjectValueMust(contactGroupAttrTypes, map[string]attr.Value{
			"id":           types.StringValue(g.ID),
			"name":         types.StringValue(g.Name),
			"description":  types.StringPointerValue(g.Description),
			"is_default":   types.BoolValue(g.IsDefault),
			"member_count": types.Int64Value(g.MemberCount),
		}))
	}
	model := contactGroupsModel{
		IDs:    stringList(ids),
		Groups: types.ListValueMust(types.ObjectType{AttrTypes: contactGroupAttrTypes}, objects),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
