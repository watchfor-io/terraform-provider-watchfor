package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/objectvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                = (*statusPageComponentResource)(nil)
	_ resource.ResourceWithConfigure   = (*statusPageComponentResource)(nil)
	_ resource.ResourceWithImportState = (*statusPageComponentResource)(nil)
)

type statusPageComponentResource struct {
	client *client.Client
}

func newStatusPageComponentResource() resource.Resource {
	return &statusPageComponentResource{}
}

type statusPageComponentModel struct {
	ID           types.String `tfsdk:"id"`
	StatusPageID types.String `tfsdk:"status_page_id"`
	Name         types.String `tfsdk:"name"`
	Description  types.String `tfsdk:"description"`
	DisplayMode  types.String `tfsdk:"display_mode"`
	PublicCause  types.String `tfsdk:"public_cause"`
	GameDetails  types.String `tfsdk:"game_details"`
	MonitorIDs   types.Set    `tfsdk:"monitor_ids"`
	MonitorTags  types.Set    `tfsdk:"monitor_tags"`
	ThirdParty   types.Object `tfsdk:"third_party"`
}

// thirdPartyAttrTypes is the object type of `third_party`.
var thirdPartyAttrTypes = map[string]attr.Type{
	"service_slug": types.StringType,
	"components":   types.SetType{ElemType: types.StringType},
}

// thirdPartyParts returns the parts of a `third_party` object. ok is false when
// the object is null or unknown.
func thirdPartyParts(obj types.Object) (slug types.String, components types.Set, ok bool) {
	if obj.IsNull() || obj.IsUnknown() {
		return types.StringNull(), types.SetNull(types.StringType), false
	}
	attrs := obj.Attributes()
	slug, _ = attrs["service_slug"].(types.String)
	components, _ = attrs["components"].(types.Set)
	return slug, components, true
}

func (r *statusPageComponentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_page_component"
}

func (r *statusPageComponentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A component of a status page: one line on the page, such as \"API\" or \"Website\". Its state is not set by hand; it follows what is behind it:\n\n" +
			"- **monitors**, chosen by ID (`monitor_ids`), by tag (`monitor_tags`), or both. A monitor that gets one of the tags later joins the component by itself, " +
			"which makes tags the better choice for a page built with Terraform;\n" +
			"- or **an external service** (`third_party`): the component mirrors the public status page of a provider you depend on, such as GitHub or Stripe. " +
			"A third-party component never changes the overall status of your page.\n\n" +
			"**Order.** A new component is placed last, and Terraform creates the components of a page at the same time, so their order on the page is not defined by this resource. " +
			"Set it with [`watchfor_status_page_component_order`](status_page_component_order.md).\n\n" +
			"Every monitor of a component is visible by name to whoever can open the page.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the component (UUID).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"status_page_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "ID of the status page the component is on. Changing it replaces the component.",
				Validators:          []validator.String{uuidValidator{}},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name shown on the page, 1–120 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 120)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Text shown with the component, up to 500 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 500)},
			},
			"display_mode": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "How much visitors see: `rolled_up` (one status line for the whole component), `collapsible_group` (that line, and the monitors behind a toggle) " +
					"or `expanded` (every monitor listed with its own state). Left out, a new component is `rolled_up`.",
				Validators:    []validator.String{stringvalidator.OneOf("rolled_up", "expanded", "collapsible_group")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"public_cause": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "How much an automatically published incident says about why this component fails: `hidden` (a generic \"service disruption\"), " +
					"`cause` (a category in plain words, such as \"Returning errors\", never a value) or `full` (the category and the detected value; for internal pages). " +
					"Left out, a new component uses `hidden`.",
				Validators:    []validator.String{stringvalidator.OneOf("hidden", "cause", "full")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"game_details": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "What the component shows about its game server monitors: `hidden` (status only), `live` (players, map and busiest hours) " +
					"or `live_join` (also the address to join). Left out, a new component uses `hidden`.",
				Validators:    []validator.String{stringvalidator.OneOf("hidden", "live", "live_join")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"monitor_ids": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "IDs of monitors of the organization that are on the component, up to 500. The `monitor_id` of a host puts that server on the component. " +
					"Cannot be used together with `third_party`.",
				Validators: []validator.Set{
					setvalidator.SizeAtMost(500),
					setvalidator.ValueStringsAre(uuidValidator{}),
				},
			},
			"monitor_tags": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "Every monitor that carries one of these tags is on the component, including monitors tagged later. Up to 20 tags, written as on the monitor: " +
					"lowercase letters, digits, `-` and `:`. Cannot be used together with `third_party`.",
				Validators: []validator.Set{
					setvalidator.SizeAtMost(20),
					setvalidator.ValueStringsAre(stringvalidator.RegexMatches(tagPattern,
						"must be 1–32 characters of lowercase letters, digits, '-' and ':', starting with a letter or digit, as tags of monitors are")),
				},
			},
		},
		// A block, not a nested attribute: Terraform checks the argument
		// names of a block, and drops an unknown name of an object value
		// without a message. `componets = […]` must not silently mean "the
		// whole service" (ARCHITECTURE.md, section 5).
		Blocks: map[string]schema.Block{
			"third_party": schema.SingleNestedBlock{
				MarkdownDescription: "Mirror the public status page of an external service instead of showing monitors. " +
					"The [`watchfor_third_party_services`](../data-sources/third_party_services.md) data source lists the services, " +
					"and [`watchfor_third_party_service`](../data-sources/third_party_service.md) the component names of one. " +
					"Cannot be used together with `monitor_ids` or `monitor_tags`.",
				Validators: []validator.Object{
					objectvalidator.ConflictsWith(path.MatchRoot("monitor_ids"), path.MatchRoot("monitor_tags")),
					requiredInBlock{argument: "service_slug"},
				},
				Attributes: map[string]schema.Attribute{
					"service_slug": schema.StringAttribute{
						Optional:            true, // required when the block is present: requiredInBlock
						MarkdownDescription: "Required. Slug of the service, e.g. `github`. A slug the catalog does not have fails the apply.",
						Validators:          []validator.String{stringvalidator.LengthBetween(1, 200)},
					},
					"components": schema.SetAttribute{
						ElementType: types.StringType,
						Optional:    true,
						MarkdownDescription: "Names of the parts of the service to show, exactly as the service's status page spells them, e.g. `API Requests`. Up to 100. " +
							"Left out, the component shows the overall status of the service. The API does not check the names: one that the service does not have matches nothing.",
						Validators: []validator.Set{
							setvalidator.SizeBetween(1, 100),
							setvalidator.ValueStringsAre(stringvalidator.LengthBetween(1, 200)),
						},
					},
				},
			},
		},
	}
}

func (r *statusPageComponentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

// ImportState imports a component by "<status_page_id>/<component_id>".
func (r *statusPageComponentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	pageID, componentID, ok := strings.Cut(req.ID, "/")
	if !ok || !uuidPattern.MatchString(pageID) || !uuidPattern.MatchString(componentID) {
		resp.Diagnostics.AddError("Invalid import ID",
			"A status page component is imported by <status_page_id>/<component_id>, both UUIDs, "+
				"e.g. 5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35/1e9a4b7c-3d2f-4a68-b5c0-7f8e6d5c4b3a. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("status_page_id"), pageID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), componentID)...)
}

func (r *statusPageComponentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan statusPageComponentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pageID := plan.StatusPageID.ValueString()

	body := client.StatusPageComponentCreate{
		Name:        plan.Name.ValueString(),
		MonitorIDs:  setStrings(plan.MonitorIDs),
		MonitorTags: setStrings(plan.MonitorTags),
	}
	if known(plan.Description) {
		body.Description = plan.Description.ValueStringPointer()
	}
	if known(plan.DisplayMode) {
		body.DisplayMode = plan.DisplayMode.ValueStringPointer()
	}
	if known(plan.PublicCause) {
		body.PublicCause = plan.PublicCause.ValueStringPointer()
	}
	if known(plan.GameDetails) {
		body.GameDetails = plan.GameDetails.ValueStringPointer()
	}
	if slug, components, ok := thirdPartyParts(plan.ThirdParty); ok {
		body.ThirdPartyServiceSlug = slug.ValueStringPointer()
		body.ThirdPartyComponents = setStrings(components)
	}

	created, err := r.client.CreateStatusPageComponent(ctx, pageID, body, client.NewIdempotencyKey())
	if err != nil {
		addAPIError(&resp.Diagnostics, "create the status page component", err)
		return
	}
	state := statusPageComponentApplied(plan, created)
	if problems := statusPageComponentMismatches(plan, created); len(problems) > 0 {
		// Rule 3: do not keep a component that differs from the configuration.
		if err := r.client.DeleteStatusPageComponent(ctx, pageID, created.ID); err != nil {
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the status page component that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the status page component as configured", storedDifferently(problems, "The component was not created."))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *statusPageComponentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state statusPageComponentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	component, err := r.client.GetStatusPageComponent(ctx, state.StatusPageID.ValueString(), state.ID.ValueString())
	if client.IsNotFound(err) {
		// The component, or its whole page, was deleted outside Terraform.
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read status page component "+state.ID.ValueString(), err)
		return
	}
	refreshed := statusPageComponentFromAPI(state, component, state.Name.IsNull())
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *statusPageComponentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state statusPageComponentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pageID, id := state.StatusPageID.ValueString(), state.ID.ValueString()

	patch := statusPageComponentChanges(plan, state)
	if patch.IsEmpty() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	updated, err := r.client.UpdateStatusPageComponent(ctx, pageID, id, patch)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update status page component "+id, err)
		return
	}
	if problems := statusPageComponentMismatches(plan, updated); len(problems) > 0 {
		actual := statusPageComponentFromAPI(plan, updated, false)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the status page component as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next := statusPageComponentApplied(plan, updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *statusPageComponentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state statusPageComponentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteStatusPageComponent(ctx, state.StatusPageID.ValueString(), state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, "delete status page component "+state.ID.ValueString(), err)
	}
}

// statusPageComponentFromAPI maps an API component to the model. prior
// supplies what the API does not return (the page) and whether an empty
// list is `[]` or "not set" in the configuration. With importing true there
// is no prior.
func statusPageComponentFromAPI(prior statusPageComponentModel, c *client.StatusPageComponent, importing bool) statusPageComponentModel {
	out := statusPageComponentModel{
		ID:           types.StringValue(c.ID),
		StatusPageID: prior.StatusPageID,
		Name:         types.StringValue(c.Name),
		Description:  types.StringNull(),
		DisplayMode:  types.StringValue(c.DisplayMode),
		PublicCause:  types.StringValue(c.PublicCause),
		GameDetails:  types.StringValue(c.GameDetails),
		MonitorIDs:   types.SetNull(types.StringType),
		MonitorTags:  types.SetNull(types.StringType),
		ThirdParty:   types.ObjectNull(thirdPartyAttrTypes),
	}
	if c.Description != nil && *c.Description != "" {
		out.Description = types.StringValue(*c.Description)
	}
	// An empty list is null, unless the configuration says `[]`.
	if len(c.MonitorIDs) > 0 || (!importing && !prior.MonitorIDs.IsNull()) {
		out.MonitorIDs = stringSet(c.MonitorIDs)
	}
	if len(c.MonitorTags) > 0 || (!importing && !prior.MonitorTags.IsNull()) {
		out.MonitorTags = stringSet(c.MonitorTags)
	}
	if c.ThirdParty != nil && c.ThirdParty.ServiceSlug != "" {
		components := types.SetNull(types.StringType)
		if len(c.ThirdParty.Components) > 0 {
			components = stringSet(c.ThirdParty.Components)
		}
		out.ThirdParty = types.ObjectValueMust(thirdPartyAttrTypes, map[string]attr.Value{
			"service_slug": types.StringValue(c.ThirdParty.ServiceSlug),
			"components":   components,
		})
	}
	return out
}

// statusPageComponentApplied returns the state after a successful write:
// the plan, with the values only the server knows filled in.
func statusPageComponentApplied(plan statusPageComponentModel, c *client.StatusPageComponent) statusPageComponentModel {
	stored := statusPageComponentFromAPI(plan, c, false)
	state := plan
	state.ID = stored.ID
	if plan.DisplayMode.IsUnknown() {
		state.DisplayMode = stored.DisplayMode
	}
	if plan.PublicCause.IsUnknown() {
		state.PublicCause = stored.PublicCause
	}
	if plan.GameDetails.IsUnknown() {
		state.GameDetails = stored.GameDetails
	}
	return state
}

// statusPageComponentMismatches compares the attributes the configuration
// set with what the API stored.
func statusPageComponentMismatches(plan statusPageComponentModel, c *client.StatusPageComponent) []string {
	stored := statusPageComponentFromAPI(plan, c, false)
	var out []string
	check := func(name string, want, got attr.Value) {
		if !known(want) || want.Equal(got) {
			return
		}
		shown := "nothing"
		if !got.IsNull() {
			shown = got.String()
		}
		out = append(out, fmt.Sprintf("%s: configured %s, the API stored %s", name, want.String(), shown))
	}
	check("name", plan.Name, stored.Name)
	check("description", plan.Description, stored.Description)
	check("display_mode", plan.DisplayMode, stored.DisplayMode)
	check("public_cause", plan.PublicCause, stored.PublicCause)
	check("game_details", plan.GameDetails, stored.GameDetails)
	check("monitor_ids", plan.MonitorIDs, stored.MonitorIDs)
	check("monitor_tags", plan.MonitorTags, stored.MonitorTags)
	check("third_party", plan.ThirdParty, stored.ThirdParty)
	if plan.ThirdParty.IsNull() && !stored.ThirdParty.IsNull() {
		out = append(out, "third_party: the configuration sets none, the API stored "+stored.ThirdParty.String())
	}
	return out
}

// statusPageComponentChanges returns the PATCH that takes a component from
// have to want. A list that the configuration no longer sets is emptied.
func statusPageComponentChanges(want, have statusPageComponentModel) client.StatusPageComponentUpdate {
	var patch client.StatusPageComponentUpdate
	if !want.Name.Equal(have.Name) {
		patch.Name = client.Value(want.Name.ValueString())
	}
	switch {
	case want.Description.IsNull() && !have.Description.IsNull():
		patch.Description = client.Null[string]()
	case known(want.Description) && !want.Description.Equal(have.Description):
		patch.Description = client.Value(want.Description.ValueString())
	}
	if known(want.DisplayMode) && !want.DisplayMode.Equal(have.DisplayMode) {
		patch.DisplayMode = client.Value(want.DisplayMode.ValueString())
	}
	if known(want.PublicCause) && !want.PublicCause.Equal(have.PublicCause) {
		patch.PublicCause = client.Value(want.PublicCause.ValueString())
	}
	if known(want.GameDetails) && !want.GameDetails.Equal(have.GameDetails) {
		patch.GameDetails = client.Value(want.GameDetails.ValueString())
	}
	if !want.MonitorIDs.IsUnknown() && !slices.Equal(setStrings(want.MonitorIDs), setStrings(have.MonitorIDs)) {
		patch.MonitorIDs = client.Value(statusPageList(setStrings(want.MonitorIDs)))
	}
	if !want.MonitorTags.IsUnknown() && !slices.Equal(setStrings(want.MonitorTags), setStrings(have.MonitorTags)) {
		patch.MonitorTags = client.Value(statusPageList(setStrings(want.MonitorTags)))
	}

	wantSlug, wantComponents, wantThirdParty := thirdPartyParts(want.ThirdParty)
	haveSlug, haveComponents, haveThirdParty := thirdPartyParts(have.ThirdParty)
	switch {
	case want.ThirdParty.IsUnknown():
	case !wantThirdParty && haveThirdParty:
		// The API keeps the component names of a service it no longer
		// mirrors; clear them, so that they do not come back with the next
		// service.
		patch.ThirdPartyServiceSlug = client.Null[string]()
		patch.ThirdPartyComponents = client.Value([]string{})
	case wantThirdParty:
		if !haveThirdParty || !wantSlug.Equal(haveSlug) {
			patch.ThirdPartyServiceSlug = client.Value(wantSlug.ValueString())
		}
		if !haveThirdParty || !slices.Equal(setStrings(wantComponents), setStrings(haveComponents)) {
			patch.ThirdPartyComponents = client.Value(statusPageList(setStrings(wantComponents)))
		}
	}
	return patch
}

// statusPageList returns values as a list for a PATCH body: an empty list
// must be sent as [], never as null.
func statusPageList(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
