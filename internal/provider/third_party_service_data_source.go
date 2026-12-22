package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource                     = (*thirdPartyServiceDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*thirdPartyServiceDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*thirdPartyServiceDataSource)(nil)
)

type thirdPartyServiceDataSource struct {
	client *client.Client
}

func newThirdPartyServiceDataSource() datasource.DataSource {
	return &thirdPartyServiceDataSource{}
}

type thirdPartyServiceModel struct {
	Slug          types.String `tfsdk:"slug"`
	Name          types.String `tfsdk:"name"`
	Category      types.String `tfsdk:"category"`
	StatusPageURL types.String `tfsdk:"status_page_url"`
	Components    types.List   `tfsdk:"components"`
}

func (d *thirdPartyServiceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_third_party_service"
}

func (d *thirdPartyServiceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One external service a status page component can mirror, found by its slug or its name, with the component names its status page lists. " +
			"Those names are what `third_party.components` of a [`watchfor_status_page_component`](../resources/status_page_component.md) takes.\n\n" +
			"The names come from the service's own status page as WatchFor last read it, so they change when the service renames or adds a component. " +
			"The component resource does not check names against this list: use this data source to look them up, or to check them in a `precondition`.",
		Attributes: map[string]schema.Attribute{
			"slug": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Slug of the service, e.g. `github`. Exactly one of `slug` and `name` must be set.",
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 200),
				},
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Name of the service, e.g. `GitHub`. Matched as a whole, not case-sensitive. Exactly one of `slug` and `name` must be set.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"category":        schema.StringAttribute{Computed: true, MarkdownDescription: "Category of the service, e.g. `Developer`."},
			"status_page_url": schema.StringAttribute{Computed: true, MarkdownDescription: "Address of the service's own status page."},
			"components": schema.ListAttribute{
				ElementType: types.StringType,
				Computed:    true,
				MarkdownDescription: "The component names of the service, in the order its status page lists them. " +
					"Empty when the service's status page could not be read; the data source then adds a warning.",
			},
		},
	}
}

func (d *thirdPartyServiceDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("slug"), path.MatchRoot("name")),
	}
}

func (d *thirdPartyServiceDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *thirdPartyServiceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model thirdPartyServiceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	slug := model.Slug.ValueString()
	if !known(model.Slug) {
		name := model.Name.ValueString()
		all, err := d.client.ListThirdPartyServices(ctx)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list the third-party services", err)
			return
		}
		var matches []string
		for _, s := range all {
			if strings.EqualFold(s.Name, name) {
				matches = append(matches, s.Slug)
			}
		}
		switch len(matches) {
		case 1:
			slug = matches[0]
		case 0:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Third-party service not found",
				fmt.Sprintf("The catalog has no service named %q. The `watchfor_third_party_services` data source lists the services with their names and slugs.", name))
			return
		default:
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Several third-party services match",
				fmt.Sprintf("The catalog has %d services named %q; use `slug` with one of: %s.", len(matches), name, strings.Join(matches, ", ")))
			return
		}
	}

	service, err := d.client.GetThirdPartyService(ctx, slug)
	if client.IsNotFound(err) {
		resp.Diagnostics.AddAttributeError(path.Root("slug"), "Third-party service not found",
			fmt.Sprintf("The catalog has no service with the slug %q. The `watchfor_third_party_services` data source lists the services with their names and slugs.", slug))
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read third-party service "+slug, err)
		return
	}
	if service.ComponentsError {
		resp.Diagnostics.AddWarning("The component names of "+service.Name+" could not be read",
			"WatchFor could not read the status page of "+service.Name+" ("+service.StatusPageURL+") just now, so `components` is empty. "+
				"The service itself can still be mirrored; run the plan again later for the names.")
	}

	model.Slug = types.StringValue(service.Slug)
	model.Name = types.StringValue(service.Name)
	model.Category = types.StringValue(service.Category)
	model.StatusPageURL = types.StringValue(service.StatusPageURL)
	model.Components = stringList(service.Components)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
