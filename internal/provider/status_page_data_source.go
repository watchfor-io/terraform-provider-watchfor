package provider

import (
	"context"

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
)

var (
	_ datasource.DataSource                     = (*statusPageDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*statusPageDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*statusPageDataSource)(nil)
)

type statusPageDataSource struct {
	client *client.Client
}

func newStatusPageDataSource() datasource.DataSource {
	return &statusPageDataSource{}
}

// statusPageSummaryModel is what both status page data sources say about a
// page. The tfsdk tags match statusPageSummaryAttrTypes.
type statusPageSummaryModel struct {
	ID                   types.String      `tfsdk:"id"`
	Slug                 types.String      `tfsdk:"slug"`
	Name                 types.String      `tfsdk:"name"`
	Description          types.String      `tfsdk:"description"`
	Public               types.Bool        `tfsdk:"public"`
	PasswordProtected    types.Bool        `tfsdk:"password_protected"`
	HasLogo              types.Bool        `tfsdk:"has_logo"`
	LogoPosition         types.String      `tfsdk:"logo_position"`
	AutoPublishIncidents types.Bool        `tfsdk:"auto_publish_incidents"`
	DimUntrackedDays     types.Bool        `tfsdk:"dim_untracked_days"`
	Theme                types.String      `tfsdk:"theme"`
	URL                  types.String      `tfsdk:"url"`
	CreatedAt            timetypes.RFC3339 `tfsdk:"created_at"`
	UpdatedAt            timetypes.RFC3339 `tfsdk:"updated_at"`
}

type statusPageDataModel struct {
	statusPageSummaryModel
	ComponentIDs types.List `tfsdk:"component_ids"`
	Components   types.List `tfsdk:"components"`
}

var statusPageComponentAttrTypes = map[string]attr.Type{
	"id":           types.StringType,
	"name":         types.StringType,
	"description":  types.StringType,
	"display_mode": types.StringType,
	"public_cause": types.StringType,
	"game_details": types.StringType,
	"monitor_ids":  types.SetType{ElemType: types.StringType},
	"monitor_tags": types.SetType{ElemType: types.StringType},
	"third_party":  types.ObjectType{AttrTypes: thirdPartyAttrTypes},
}

// statusPageSummaryAttributes are the attributes of a page both data
// sources have, all computed. The single-page data source overrides `id`
// and `slug`, which are its arguments.
func statusPageSummaryAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the status page (UUID)."},
		"slug":        schema.StringAttribute{Computed: true, MarkdownDescription: "Slug of the page: the last part of its address."},
		"name":        schema.StringAttribute{Computed: true, MarkdownDescription: "Title of the page."},
		"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Text shown under the title, when the page has one."},
		"public": schema.BoolAttribute{Computed: true,
			MarkdownDescription: "Whether visitors can open the page. A page that is not public is a draft only members of the organization see."},
		"password_protected": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether visitors must enter a password. The password itself is never returned."},
		"has_logo":           schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether a logo was uploaded, which is done in the dashboard."},
		"logo_position":      schema.StringAttribute{Computed: true, MarkdownDescription: "Where the logo sits in the header: `left`, `center` or `right`."},
		"auto_publish_incidents": schema.BoolAttribute{Computed: true,
			MarkdownDescription: "Whether confirmed incidents on monitors of the page's components appear on the page by themselves."},
		"dim_untracked_days": schema.BoolAttribute{Computed: true,
			MarkdownDescription: "Whether days before a component's monitor existed show as \"no data\" instead of as 100 % uptime."},
		"theme":      schema.StringAttribute{Computed: true, MarkdownDescription: "`light`, `dark` or `auto`."},
		"url":        schema.StringAttribute{Computed: true, MarkdownDescription: "Public address of the page."},
		"created_at": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true, MarkdownDescription: "When the page was created (RFC 3339, UTC)."},
		"updated_at": schema.StringAttribute{CustomType: timetypes.RFC3339Type{}, Computed: true,
			MarkdownDescription: "When the settings of the page were last changed (RFC 3339, UTC). Changes of components and announcements do not count."},
	}
}

func (d *statusPageDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_page"
}

func (d *statusPageDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := statusPageSummaryAttributes()
	attrs["id"] = schema.StringAttribute{
		Optional:            true,
		Computed:            true,
		MarkdownDescription: "ID of the status page (UUID). Exactly one of `id` and `slug` must be set.",
		Validators: []validator.String{
			uuidValidator{},
		},
	}
	attrs["slug"] = schema.StringAttribute{
		Optional:            true,
		Computed:            true,
		MarkdownDescription: "Slug of the page: the last part of its address. Exactly one of `id` and `slug` must be set.",
		Validators:          []validator.String{stringvalidator.LengthBetween(3, 50)},
	}
	attrs["component_ids"] = schema.ListAttribute{
		ElementType:         types.StringType,
		Computed:            true,
		MarkdownDescription: "IDs of the components in the order the page shows them, top first.",
	}
	attrs["components"] = schema.ListNestedAttribute{
		Computed:            true,
		MarkdownDescription: "The components of the page in the order the page shows them, top first.",
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"id":           schema.StringAttribute{Computed: true, MarkdownDescription: "ID of the component (UUID)."},
				"name":         schema.StringAttribute{Computed: true, MarkdownDescription: "Name shown on the page."},
				"description":  schema.StringAttribute{Computed: true, MarkdownDescription: "Text shown with the component, when it has one."},
				"display_mode": schema.StringAttribute{Computed: true, MarkdownDescription: "`rolled_up`, `collapsible_group` or `expanded`."},
				"public_cause": schema.StringAttribute{Computed: true, MarkdownDescription: "How much an automatically published incident says about the cause: `hidden`, `cause` or `full`."},
				"game_details": schema.StringAttribute{Computed: true, MarkdownDescription: "What the component shows about game server monitors: `hidden`, `live` or `live_join`."},
				"monitor_ids":  schema.SetAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "IDs of the monitors chosen by ID."},
				"monitor_tags": schema.SetAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Tags whose monitors are on the component."},
				"third_party": schema.SingleNestedAttribute{
					Computed:            true,
					MarkdownDescription: "The external service the component mirrors; null for a component that shows monitors.",
					Attributes: map[string]schema.Attribute{
						"service_slug": schema.StringAttribute{Computed: true, MarkdownDescription: "Slug of the service."},
						"components": schema.SetAttribute{ElementType: types.StringType, Computed: true,
							MarkdownDescription: "The parts of the service the component shows; empty for the overall status of the service."},
					},
				},
			},
		},
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One status page of the organization, found by its ID or by its slug, with its components in display order. " +
			"Use it to add components to a page that is managed elsewhere, for example one that was set up in the dashboard with its logo.",
		Attributes: attrs,
	}
}

func (d *statusPageDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("slug")),
	}
}

func (d *statusPageDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *statusPageDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model statusPageDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := model.ID.ValueString()
	if !known(model.ID) {
		// The API has no lookup by slug; the list of pages is short.
		slug := model.Slug.ValueString()
		pages, err := d.client.ListStatusPages(ctx)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list the status pages", err)
			return
		}
		for _, p := range pages {
			if p.Slug == slug {
				id = p.ID
				break
			}
		}
		if id == "" {
			resp.Diagnostics.AddAttributeError(path.Root("slug"), "Status page not found",
				"The organization has no status page with the slug \""+slug+"\". A slug is matched exactly, in lowercase. "+
					"A page of another organization cannot be read, even when its address is public.")
			return
		}
	}

	page, err := d.client.GetStatusPage(ctx, id)
	if client.IsNotFound(err) {
		resp.Diagnostics.AddAttributeError(path.Root("id"), "Status page not found", "The organization has no status page with the ID "+id+".")
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read status page "+id, err)
		return
	}

	summary, diags := statusPageSummary(page)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	model.statusPageSummaryModel = summary

	ids := make([]string, 0, len(page.Components))
	components := make([]attr.Value, 0, len(page.Components))
	for i := range page.Components {
		c := &page.Components[i]
		ids = append(ids, c.ID)
		thirdParty := types.ObjectNull(thirdPartyAttrTypes)
		if c.ThirdParty != nil && c.ThirdParty.ServiceSlug != "" {
			thirdParty = types.ObjectValueMust(thirdPartyAttrTypes, map[string]attr.Value{
				"service_slug": types.StringValue(c.ThirdParty.ServiceSlug),
				"components":   stringSet(c.ThirdParty.Components),
			})
		}
		components = append(components, types.ObjectValueMust(statusPageComponentAttrTypes, map[string]attr.Value{
			"id":           types.StringValue(c.ID),
			"name":         types.StringValue(c.Name),
			"description":  statusPageText(c.Description),
			"display_mode": types.StringValue(c.DisplayMode),
			"public_cause": types.StringValue(c.PublicCause),
			"game_details": types.StringValue(c.GameDetails),
			"monitor_ids":  stringSet(c.MonitorIDs),
			"monitor_tags": stringSet(c.MonitorTags),
			"third_party":  thirdParty,
		}))
	}
	model.ComponentIDs = stringList(ids)
	model.Components = types.ListValueMust(types.ObjectType{AttrTypes: statusPageComponentAttrTypes}, components)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// statusPageSummary maps an API status page to what the data sources say
// about a page.
func statusPageSummary(p *client.StatusPage) (statusPageSummaryModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	out := statusPageSummaryModel{
		ID:                   types.StringValue(p.ID),
		Slug:                 types.StringValue(p.Slug),
		Name:                 types.StringValue(p.Name),
		Description:          statusPageText(p.Description),
		Public:               types.BoolValue(p.Public),
		PasswordProtected:    types.BoolValue(p.PasswordProtected),
		HasLogo:              types.BoolValue(p.HasLogo),
		LogoPosition:         types.StringValue(p.LogoPosition),
		AutoPublishIncidents: types.BoolValue(p.AutoPublishIncidents),
		DimUntrackedDays:     types.BoolValue(p.DimUntrackedDays),
		Theme:                types.StringValue(p.Theme),
		URL:                  types.StringValue(p.URL),
		CreatedAt:            timetypes.NewRFC3339Null(),
		UpdatedAt:            timetypes.NewRFC3339Null(),
	}
	for _, ts := range []struct {
		raw string
		to  *timetypes.RFC3339
	}{{p.CreatedAt, &out.CreatedAt}, {p.UpdatedAt, &out.UpdatedAt}} {
		if ts.raw == "" {
			continue
		}
		value, d := timetypes.NewRFC3339Value(ts.raw)
		diags.Append(d...)
		if !d.HasError() {
			*ts.to = value
		}
	}
	return out, diags
}

// statusPageText returns a string value, or null for nil and for the empty
// string, which the API stores for "none" in some places.
func statusPageText(s *string) types.String {
	if s == nil || *s == "" {
		return types.StringNull()
	}
	return types.StringValue(*s)
}
