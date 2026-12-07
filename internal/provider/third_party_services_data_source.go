package provider

import (
	"context"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource              = (*thirdPartyServicesDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*thirdPartyServicesDataSource)(nil)
)

type thirdPartyServicesDataSource struct {
	client *client.Client
}

func newThirdPartyServicesDataSource() datasource.DataSource {
	return &thirdPartyServicesDataSource{}
}

type thirdPartyServicesModel struct {
	Category types.String             `tfsdk:"category"`
	Slugs    types.List               `tfsdk:"slugs"`
	Services []thirdPartyServiceBrief `tfsdk:"services"`
}

type thirdPartyServiceBrief struct {
	Slug          types.String `tfsdk:"slug"`
	Name          types.String `tfsdk:"name"`
	Category      types.String `tfsdk:"category"`
	StatusPageURL types.String `tfsdk:"status_page_url"`
}

func (d *thirdPartyServicesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_third_party_services"
}

func (d *thirdPartyServicesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The external services whose public status page a status page component can mirror (GitHub, Cloudflare, Stripe, …), optionally filtered by category. " +
			"A `slug` from here is what `third_party.service_slug` of a [`watchfor_status_page_component`](../resources/status_page_component.md) takes. " +
			"The catalog is maintained by WatchFor; the [`watchfor_third_party_service`](third_party_service.md) data source lists the component names of one service.",
		Attributes: map[string]schema.Attribute{
			"category": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Only services of this category, e.g. `Developer`, `Cloud`, `Payments`, `Email`. Not case-sensitive.",
			},
			"slugs": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "Slugs of the matching services, in the order of `services`.",
			},
			"services": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The matching services, sorted by slug.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"slug":            schema.StringAttribute{Computed: true, MarkdownDescription: "Slug of the service, e.g. `github`."},
						"name":            schema.StringAttribute{Computed: true, MarkdownDescription: "Name of the service, e.g. `GitHub`."},
						"category":        schema.StringAttribute{Computed: true, MarkdownDescription: "Category, e.g. `Developer`."},
						"status_page_url": schema.StringAttribute{Computed: true, MarkdownDescription: "Address of the service's own status page."},
					},
				},
			},
		},
	}
}

func (d *thirdPartyServicesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *thirdPartyServicesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model thirdPartyServicesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	all, err := d.client.ListThirdPartyServices(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the third-party services", err)
		return
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Slug < all[j].Slug })

	slugs := make([]string, 0, len(all))
	model.Services = make([]thirdPartyServiceBrief, 0, len(all))
	for _, s := range all {
		if known(model.Category) && !strings.EqualFold(s.Category, model.Category.ValueString()) {
			continue
		}
		slugs = append(slugs, s.Slug)
		model.Services = append(model.Services, thirdPartyServiceBrief{
			Slug:          types.StringValue(s.Slug),
			Name:          types.StringValue(s.Name),
			Category:      types.StringValue(s.Category),
			StatusPageURL: types.StringValue(s.StatusPageURL),
		})
	}
	model.Slugs = stringList(slugs)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
