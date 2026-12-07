package provider

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ datasource.DataSource              = (*locationsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*locationsDataSource)(nil)
)

type locationsDataSource struct {
	client *client.Client
}

func newLocationsDataSource() datasource.DataSource {
	return &locationsDataSource{}
}

type locationsModel struct {
	Region      types.String `tfsdk:"region"`
	CountryCode types.String `tfsdk:"country_code"`
	Browser     types.Bool   `tfsdk:"browser"`
	Capability  types.String `tfsdk:"capability"`
	IDs         types.List   `tfsdk:"ids"`
	Locations   types.List   `tfsdk:"locations"`
}

var locationAttrTypes = map[string]attr.Type{
	"id":           types.StringType,
	"name":         types.StringType,
	"city":         types.StringType,
	"region":       types.StringType,
	"country":      types.StringType,
	"country_code": types.StringType,
	"browser":      types.BoolType,
	"capabilities": types.SetType{ElemType: types.StringType},
}

func (d *locationsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_locations"
}

func (d *locationsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The probe locations monitors can be checked from, optionally filtered. Use `ids` for the `locations` of a monitor resource (`watchfor_http_monitor`, …).\n\n" +
			"A city can have two locations: a monitoring location and a browser location (`browser = true`), which runs the browser-based monitor types. " +
			"For every other monitor type filter with `browser = false`.",
		Attributes: map[string]schema.Attribute{
			"region": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Only locations in this region, e.g. `Europe`, `North America`, `Asia`. Not case-sensitive.",
			},
			"country_code": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Only locations in this country: an ISO 3166-1 alpha-2 code such as `DE`. Not case-sensitive.",
			},
			"browser": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "`false` for monitoring locations only, `true` for browser locations only. Left out, both are returned.",
			},
			"capability": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Only locations with this capability: `ipv6` (reaches IPv6 targets), `port25` (outbound SMTP on port 25), `chromium` " +
					"(Core Web Vitals and browser-mode page integrity) or `playwright` (browser checks).",
			},
			"ids": schema.ListAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "IDs of the matching locations, in the order of `locations`.",
			},
			"locations": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The matching locations, sorted by name, then by ID.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":           schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the location (UUID)."},
						"name":         schema.StringAttribute{Computed: true, MarkdownDescription: "Display name, e.g. `Frankfurt, Germany`."},
						"city":         schema.StringAttribute{Computed: true, MarkdownDescription: "City, when the location has one."},
						"region":       schema.StringAttribute{Computed: true, MarkdownDescription: "Region, e.g. `Europe`."},
						"country":      schema.StringAttribute{Computed: true, MarkdownDescription: "Country name."},
						"country_code": schema.StringAttribute{Computed: true, MarkdownDescription: "ISO 3166-1 alpha-2 country code."},
						"browser":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is a browser location."},
						"capabilities": schema.SetAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "What the location's network can do: `ipv6`, `port25`, `chromium`, `playwright`, …"},
					},
				},
			},
		},
	}
}

func (d *locationsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *locationsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model locationsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	all, err := d.client.ListLocations(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the probe locations", err)
		return
	}

	var matching []client.Location
	for _, loc := range all {
		if known(model.Region) && !strings.EqualFold(loc.Region, model.Region.ValueString()) {
			continue
		}
		if known(model.CountryCode) && !strings.EqualFold(loc.CountryCode, model.CountryCode.ValueString()) {
			continue
		}
		if known(model.Browser) && loc.Browser != model.Browser.ValueBool() {
			continue
		}
		if known(model.Capability) && !slices.Contains(loc.Capabilities, model.Capability.ValueString()) {
			continue
		}
		matching = append(matching, loc)
	}
	sort.SliceStable(matching, func(i, j int) bool {
		if matching[i].Name != matching[j].Name {
			return matching[i].Name < matching[j].Name
		}
		return matching[i].ID < matching[j].ID
	})

	ids := make([]string, 0, len(matching))
	objects := make([]attr.Value, 0, len(matching))
	for _, loc := range matching {
		ids = append(ids, loc.ID)
		objects = append(objects, types.ObjectValueMust(locationAttrTypes, map[string]attr.Value{
			"id":           types.StringValue(loc.ID),
			"name":         types.StringValue(loc.Name),
			"city":         types.StringPointerValue(loc.City),
			"region":       types.StringValue(loc.Region),
			"country":      types.StringValue(loc.Country),
			"country_code": types.StringValue(loc.CountryCode),
			"browser":      types.BoolValue(loc.Browser),
			"capabilities": stringSet(loc.Capabilities),
		}))
	}
	model.IDs = stringList(ids)
	model.Locations = types.ListValueMust(types.ObjectType{AttrTypes: locationAttrTypes}, objects)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
