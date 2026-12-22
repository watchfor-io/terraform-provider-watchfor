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
	_ datasource.DataSource              = (*homesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*homesDataSource)(nil)
)

type homesDataSource struct {
	client *client.Client
}

func newHomesDataSource() datasource.DataSource {
	return &homesDataSource{}
}

type homesModel struct {
	IDs   types.List         `tfsdk:"ids"`
	Homes []homeSummaryModel `tfsdk:"homes"`
}

func (d *homesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_homes"
}

func (d *homesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every home of the organization, without checks. A home is one Home Assistant install. " +
			"The [`watchfor_home`](home.md) data source reads one home with its checks.",
		Attributes: map[string]schema.Attribute{
			"ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the homes, in the order of `homes`.",
			},
			"homes": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The homes, sorted by name, then by ID.",
				NestedObject:        schema.NestedAttributeObject{Attributes: homeSummaryAttributes()},
			},
		},
	}
}

func (d *homesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *homesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	homes, err := d.client.ListHomes(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the homes", err)
		return
	}
	sort.Slice(homes, func(i, j int) bool {
		if homes[i].Name != homes[j].Name {
			return homes[i].Name < homes[j].Name
		}
		return homes[i].ID < homes[j].ID
	})
	model := homesModel{Homes: make([]homeSummaryModel, 0, len(homes))}
	ids := make([]string, 0, len(homes))
	for i := range homes {
		ids = append(ids, homes[i].ID)
		model.Homes = append(model.Homes, homeSummary(&homes[i], &resp.Diagnostics))
	}
	model.IDs = stringList(ids)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
