package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource              = (*organizationDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*organizationDataSource)(nil)
)

type organizationDataSource struct {
	client *client.Client
}

func newOrganizationDataSource() datasource.DataSource {
	return &organizationDataSource{}
}

type organizationModel struct {
	ID    types.String `tfsdk:"id"`
	Name  types.String `tfsdk:"name"`
	Slug  types.String `tfsdk:"slug"`
	Scope types.String `tfsdk:"scope"`
}

func (d *organizationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization"
}

func (d *organizationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization the provider manages: the one its API key belongs to, or the one `organization_id` selects for an OAuth token. " +
			"Use it to check, before anything is changed, that a configuration is applied to the organization it was written for, " +
			"and that the key may write. It costs no request of its own: the provider asks the API who it is when it starts.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the organization (UUID)."},
			"name": schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the organization."},
			"slug": schema.StringAttribute{Computed: true, MarkdownDescription: "Slug of the organization, as in the dashboard's address, when it has one."},
			"scope": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Scope of the provider's credential: `write`, or `read` for one that can only read (data sources and `terraform plan`).",
			},
		},
	}
}

func (d *organizationDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *organizationDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	identity, err := d.client.Me(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "identify the API key", err)
		return
	}
	model := organizationModel{
		ID:    types.StringValue(identity.Organization.ID),
		Name:  types.StringValue(identity.Organization.Name),
		Slug:  types.StringNull(),
		Scope: types.StringValue(identity.Scope),
	}
	if identity.Organization.Slug != "" {
		model.Slug = types.StringValue(identity.Organization.Slug)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
