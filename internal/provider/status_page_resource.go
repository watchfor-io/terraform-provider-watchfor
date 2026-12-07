package provider

import (
	"context"
	"fmt"
	"maps"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
)

var (
	_ resource.Resource                   = (*statusPageResource)(nil)
	_ resource.ResourceWithConfigure      = (*statusPageResource)(nil)
	_ resource.ResourceWithImportState    = (*statusPageResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*statusPageResource)(nil)
	_ resource.ResourceWithValidateConfig = (*statusPageResource)(nil)
)

// statusPageSlugPattern is the form the API stores a slug in. The API trims
// and lowercases what it gets, so only the stored form is accepted here.
var statusPageSlugPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{1,48}[a-z0-9])?$`)

// Bounds of the visitor password, as the API documents them.
const (
	statusPagePasswordMin = 6
	statusPagePasswordMax = 200
)

type statusPageResource struct {
	client *client.Client
}

func newStatusPageResource() resource.Resource {
	return &statusPageResource{}
}

type statusPageModel struct {
	ID                   types.String      `tfsdk:"id"`
	Slug                 types.String      `tfsdk:"slug"`
	Name                 types.String      `tfsdk:"name"`
	Description          types.String      `tfsdk:"description"`
	Public               types.Bool        `tfsdk:"public"`
	Password             types.String      `tfsdk:"password"`
	PasswordWO           types.String      `tfsdk:"password_wo"`
	PasswordWOVersion    types.Int64       `tfsdk:"password_wo_version"`
	PasswordProtected    types.Bool        `tfsdk:"password_protected"`
	AutoPublishIncidents types.Bool        `tfsdk:"auto_publish_incidents"`
	DimUntrackedDays     types.Bool        `tfsdk:"dim_untracked_days"`
	Theme                types.String      `tfsdk:"theme"`
	LogoPosition         types.String      `tfsdk:"logo_position"`
	URL                  types.String      `tfsdk:"url"`
	CreatedAt            timetypes.RFC3339 `tfsdk:"created_at"`
}

// passwordManaged reports whether the model has a visitor password under
// Terraform's control: the stored attribute, or the version of the
// write-only one.
func (m statusPageModel) passwordManaged() bool {
	return !m.Password.IsNull() || !m.PasswordWOVersion.IsNull()
}

func (r *statusPageResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_page"
}

func (r *statusPageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "ID of the status page (UUID).",
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
		"slug": schema.StringAttribute{
			Required: true,
			MarkdownDescription: "The last part of the page's address: 3–50 lowercase letters, digits and dashes, not starting or ending with a dash. " +
				"It is unique across all of WatchFor, not only in your organization. Some words are reserved, on their own and as one part between dashes " +
				"(`internal`, `admin`, `support`, `api`, `app`, names of brands, and more: `acme-internal` is refused), and so are two dashes in a row and a slug of digits only. " +
				"A slug that is taken or reserved fails the apply with the API's message. " +
				"Changing it moves the page to a new address, see *Changing the slug* above.",
			Validators: []validator.String{
				stringvalidator.LengthBetween(3, 50),
				stringvalidator.RegexMatches(statusPageSlugPattern, "must be lowercase letters, digits and dashes, and must not start or end with a dash"),
			},
		},
		"name": schema.StringAttribute{
			Required:            true,
			MarkdownDescription: "Title of the page, 1–120 characters.",
			Validators:          []validator.String{stringvalidator.LengthBetween(1, 120)},
		},
		"description": schema.StringAttribute{
			Optional:            true,
			MarkdownDescription: "Text shown under the title, up to 2000 characters.",
			Validators:          []validator.String{stringvalidator.LengthBetween(1, 2000)},
		},
		"public": schema.BoolAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Whether visitors can open the page. `false` makes it a draft: the address answers \"not found\" to everyone except signed-in members of the organization, " +
				"who see a preview. A password does not open a page that is not public. Left out, a new page is public.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"password_protected": schema.BoolAttribute{
			Computed: true,
			MarkdownDescription: "Whether visitors must enter a password to see the page. This is the only thing the API tells about the password: " +
				"if it reads `false` while this resource sets a password, the password was removed outside Terraform, and the next apply sets it again.",
		},
		"auto_publish_incidents": schema.BoolAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Whether a confirmed incident on a monitor of one of the page's components appears on the page by itself, and is closed there when the monitor recovers. " +
				"Left out, a new page has it on.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"dim_untracked_days": schema.BoolAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Whether the days before a component's monitor existed show as \"no data\" in the uptime history instead of as 100 % uptime. " +
				"Left out, a new page has it on.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"theme": schema.StringAttribute{
			Optional:            true,
			Computed:            true,
			MarkdownDescription: "`light`, `dark`, or `auto` (follows the visitor's system setting). Left out, a new page uses `auto`.",
			Validators:          []validator.String{stringvalidator.OneOf("light", "dark", "auto")},
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
		"logo_position": schema.StringAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Where the logo sits in the page header: `left`, `center` or `right`. It has an effect once a logo is uploaded, which is done in the dashboard. " +
				"Left out, a new page uses `left`.",
			Validators:    []validator.String{stringvalidator.OneOf("left", "center", "right")},
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
		"url": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "Public address of the page. It is derived from `slug` and changes with it.",
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
		"created_at": schema.StringAttribute{
			CustomType:          timetypes.RFC3339Type{},
			Computed:            true,
			MarkdownDescription: "When the page was created (RFC 3339, UTC).",
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
	}
	maps.Copy(attrs, secret.Attributes(nil, "password",
		fmt.Sprintf("Password visitors must enter to see the page, %d–%d characters. WatchFor stores a hash of it.", statusPagePasswordMin, statusPagePasswordMax)))

	resp.Schema = schema.Schema{
		MarkdownDescription: "A status page: a public page that shows your users whether your services work. " +
			"What the page lists are its components ([`watchfor_status_page_component`](status_page_component.md)), each backed by monitors or by the status page of an external service; " +
			"[`watchfor_status_page_component_order`](status_page_component_order.md) puts them in order. " +
			"The [status page guide](../guides/status-page.md) builds a complete page. The number of status pages is limited by the organization's plan.\n\n" +
			"**Changing the slug.** The slug is the address of the page (`url`). Changing `slug` updates the page in place: its ID, components, announcements and uptime history stay. But:\n\n" +
			"- the old address stops working at once, and nothing redirects from it;\n" +
			"- everything that points at the old address breaks: links, bookmarks, embedded badges, and readers of the page's JSON and RSS feeds;\n" +
			"- the old slug is free again, for any WatchFor organization.\n\n" +
			"A plan that changes the slug carries a warning that says so.\n\n" +
			"**The password.** The API never returns the password, only whether one is set (`password_protected`). A password that was changed outside Terraform is therefore not detected; " +
			"one that was removed is, and the next apply sets it again. An imported page keeps the password it has until the configuration sets one. " +
			"Removing `password` or `password_wo` from the configuration removes the password from the page.\n\n" +
			"**What the provider does not manage.**\n\n" +
			"- The logo. The API has no upload: a logo is added in the dashboard, in the settings of the page. The provider never touches it; `logo_position` sets where it sits, " +
			"and the [`watchfor_status_page`](../data-sources/status_page.md) data source tells whether a page has one (`has_logo`).\n" +
			"- The address. A page is served under its slug; there is no custom domain setting.\n" +
			"- Maintenance notices. Planned maintenance shows on a page when a maintenance window is published to it, which is done in the dashboard. " +
			"See [`watchfor_status_page_announcement`](status_page_announcement.md) for what can be announced from Terraform.",
		Attributes: attrs,
	}
}

func (r *statusPageResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *statusPageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID",
			"A status page is imported by its ID (a UUID), not by its slug. The ID is in the address of the page's editor in the dashboard, "+
				"in GET /status-pages, and in the `watchfor_status_page` data source, which finds a page by slug. Got: "+req.ID)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ValidateConfig checks the length of the password. The shared secret
// attributes only refuse an empty one; the API wants 6–200 characters.
func (r *statusPageResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config statusPageModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	check := func(name string, value types.String) {
		if !known(value) {
			return
		}
		if n := len([]rune(value.ValueString())); n < statusPagePasswordMin || n > statusPagePasswordMax {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid password length",
				fmt.Sprintf("The password of a status page has %d–%d characters; this one has %d.", statusPagePasswordMin, statusPagePasswordMax, n))
		}
	}
	check("password", config.Password)
	check(secret.WriteOnlyName("password"), config.PasswordWO)
}

func (r *statusPageResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return // destroy
	}
	var plan statusPageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var state statusPageModel
	creating := req.State.Raw.IsNull()
	if !creating {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	// password_protected follows from the configuration: a password that is
	// set makes it true, one that Terraform managed and no longer sets makes
	// it false, and a password Terraform never managed stays as it is.
	switch {
	case plan.Password.IsUnknown() || plan.PasswordWOVersion.IsUnknown():
		// Whether there will be a password is known at apply.
		plan.PasswordProtected = types.BoolUnknown()
	case plan.passwordManaged():
		plan.PasswordProtected = types.BoolValue(true)
	case creating || state.passwordManaged():
		plan.PasswordProtected = types.BoolValue(false)
	default:
		plan.PasswordProtected = state.PasswordProtected
	}

	// The address is derived from the slug: a slug that changes, or is not
	// known before the apply, leaves the address unknown.
	switch {
	case creating:
	case plan.Slug.IsUnknown():
		plan.URL = types.StringUnknown()
	case !plan.Slug.Equal(state.Slug):
		plan.URL = types.StringUnknown()
		resp.Diagnostics.AddAttributeWarning(path.Root("slug"), "The status page moves to a new address",
			fmt.Sprintf("Changing the slug from %q to %q changes the address of the page. The old address (%s) stops working as soon as this is applied, "+
				"without a redirect: links, embedded badges and feed readers that use it break, and the old slug becomes available to any WatchFor organization.",
				state.Slug.ValueString(), plan.Slug.ValueString(), state.URL.ValueString()))
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

func (r *statusPageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config statusPageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...) // write-only values exist only here
	if resp.Diagnostics.HasError() {
		return
	}

	body := client.StatusPageCreate{
		Slug: plan.Slug.ValueString(),
		Name: plan.Name.ValueString(),
	}
	if known(plan.Description) {
		body.Description = plan.Description.ValueStringPointer()
	}
	if known(plan.Public) {
		body.IsPublic = plan.Public.ValueBoolPointer()
	}
	if known(plan.AutoPublishIncidents) {
		body.AutoPublishIncidents = plan.AutoPublishIncidents.ValueBoolPointer()
	}
	if known(plan.DimUntrackedDays) {
		body.DimUntrackedDays = plan.DimUntrackedDays.ValueBoolPointer()
	}
	if known(plan.Theme) {
		body.Theme = plan.Theme.ValueStringPointer()
	}
	if known(plan.LogoPosition) {
		body.LogoPosition = plan.LogoPosition.ValueStringPointer()
	}
	password, value := secret.Decide(secret.Input{
		PlanPlain:   plan.Password,
		PlanVersion: plan.PasswordWOVersion,
		ConfigWO:    config.PasswordWO,
	}, false)
	if password == secret.Set {
		body.Password = &value
	}

	created, err := r.client.CreateStatusPage(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		if client.IsConflict(err) {
			resp.Diagnostics.AddAttributeError(path.Root("slug"), "The slug is not available", slugConflictDetail(plan.Slug.ValueString(), err))
			return
		}
		addAPIError(&resp.Diagnostics, "create the status page", err)
		return
	}
	state, diags := statusPageApplied(plan, created)
	resp.Diagnostics.Append(diags...)
	if problems := statusPageMismatches(plan, created, password); len(problems) > 0 {
		// Rule 3: do not keep a page that differs from the configuration.
		if err := r.client.DeleteStatusPage(ctx, created.ID); err != nil {
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the status page that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the status page as configured", storedDifferently(problems, "The status page was not created."))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func slugConflictDetail(slug string, err error) string {
	return fmt.Sprintf("The API refused the slug %q: %s\n\n"+
		"A slug is unique across all WatchFor organizations, and brand, system and abuse-prone words are reserved. Choose another one. "+
		"If the page with this slug is yours, import it instead of creating it: terraform import <address> <status page id>.",
		slug, apiMessage(err))
}

func (r *statusPageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state statusPageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	page, err := r.client.GetStatusPage(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read status page "+state.ID.ValueString(), err)
		return
	}
	refreshed, diags := statusPageFromAPI(state, page)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *statusPageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config statusPageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()

	patch := statusPageChanges(plan, state)
	// A password that was removed outside Terraform is null in the
	// refreshed state (statusPageFromAPI), so it counts as new here and is
	// sent again.
	password, value := secret.Decide(secret.Input{
		PriorPlain:   state.Password,
		PriorVersion: state.PasswordWOVersion,
		PlanPlain:    plan.Password,
		PlanVersion:  plan.PasswordWOVersion,
		ConfigWO:     config.PasswordWO,
	}, false)
	switch password {
	case secret.Set:
		patch.Password = client.Value(value)
	case secret.Remove:
		patch.Password = client.Null[string]()
	case secret.Keep:
	}

	if patch.IsEmpty() {
		// Nothing to send: a password that was unknown at plan time turned
		// out to be the one the page already has.
		next := plan
		if next.PasswordProtected.IsUnknown() {
			next.PasswordProtected = state.PasswordProtected
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
		return
	}
	updated, err := r.client.UpdateStatusPage(ctx, id, patch)
	if err != nil {
		if client.IsConflict(err) && !patch.Slug.IsZero() {
			resp.Diagnostics.AddAttributeError(path.Root("slug"), "The slug is not available", slugConflictDetail(plan.Slug.ValueString(), err))
			return
		}
		addAPIError(&resp.Diagnostics, "update status page "+id, err)
		return
	}
	if problems := statusPageMismatches(plan, updated, password); len(problems) > 0 {
		actual, diags := statusPageFromAPI(plan, updated)
		resp.Diagnostics.Append(diags...)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the status page as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next, diags := statusPageApplied(plan, updated)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *statusPageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state statusPageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteStatusPage(ctx, state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, "delete status page "+state.ID.ValueString(), err)
	}
}

// statusPageFromAPI maps an API status page to the model. prior supplies the
// password attributes, which the API never returns. Everything else a page
// has is read, so an import needs no special case.
func statusPageFromAPI(prior statusPageModel, p *client.StatusPage) (statusPageModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	out := statusPageModel{
		ID:                   types.StringValue(p.ID),
		Slug:                 types.StringValue(p.Slug),
		Name:                 types.StringValue(p.Name),
		Description:          types.StringNull(),
		Public:               types.BoolValue(p.Public),
		Password:             types.StringNull(),
		PasswordWO:           types.StringNull(), // write-only: never in state
		PasswordWOVersion:    types.Int64Null(),
		PasswordProtected:    types.BoolValue(p.PasswordProtected),
		AutoPublishIncidents: types.BoolValue(p.AutoPublishIncidents),
		DimUntrackedDays:     types.BoolValue(p.DimUntrackedDays),
		Theme:                types.StringValue(p.Theme),
		LogoPosition:         types.StringValue(p.LogoPosition),
		URL:                  types.StringValue(p.URL),
		CreatedAt:            timetypes.NewRFC3339Null(),
	}
	if p.Description != nil && *p.Description != "" {
		out.Description = types.StringValue(*p.Description)
	}
	// The password cannot be read. It stays what state has, unless the page
	// has none any more: then it was removed outside Terraform, and a null
	// here is what makes the next plan set it again.
	if p.PasswordProtected {
		if known(prior.Password) {
			out.Password = prior.Password
		}
		if known(prior.PasswordWOVersion) {
			out.PasswordWOVersion = prior.PasswordWOVersion
		}
	}
	if p.CreatedAt != "" {
		createdAt, d := timetypes.NewRFC3339Value(p.CreatedAt)
		diags.Append(d...)
		if !d.HasError() {
			out.CreatedAt = createdAt
		}
	}
	return out, diags
}

// statusPageApplied returns the state after a successful write: the plan,
// with the values only the server knows filled in.
func statusPageApplied(plan statusPageModel, p *client.StatusPage) (statusPageModel, diag.Diagnostics) {
	stored, diags := statusPageFromAPI(plan, p)
	state := plan
	state.ID = stored.ID
	state.URL = stored.URL
	state.CreatedAt = stored.CreatedAt
	state.PasswordWO = types.StringNull()
	if plan.Public.IsUnknown() {
		state.Public = stored.Public
	}
	if plan.PasswordProtected.IsUnknown() {
		state.PasswordProtected = stored.PasswordProtected
	}
	if plan.AutoPublishIncidents.IsUnknown() {
		state.AutoPublishIncidents = stored.AutoPublishIncidents
	}
	if plan.DimUntrackedDays.IsUnknown() {
		state.DimUntrackedDays = stored.DimUntrackedDays
	}
	if plan.Theme.IsUnknown() {
		state.Theme = stored.Theme
	}
	if plan.LogoPosition.IsUnknown() {
		state.LogoPosition = stored.LogoPosition
	}
	return state, diags
}

// statusPageMismatches compares the attributes the configuration set with
// what the API stored. password is what the request did with the password.
func statusPageMismatches(plan statusPageModel, p *client.StatusPage, password secret.Action) []string {
	stored, _ := statusPageFromAPI(plan, p)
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
	check("slug", plan.Slug, stored.Slug)
	check("name", plan.Name, stored.Name)
	check("description", plan.Description, stored.Description)
	check("public", plan.Public, stored.Public)
	check("auto_publish_incidents", plan.AutoPublishIncidents, stored.AutoPublishIncidents)
	check("dim_untracked_days", plan.DimUntrackedDays, stored.DimUntrackedDays)
	check("theme", plan.Theme, stored.Theme)
	check("logo_position", plan.LogoPosition, stored.LogoPosition)
	// The password itself cannot be compared; whether the page has one can,
	// when this request set or removed it.
	switch {
	case password == secret.Set && !p.PasswordProtected:
		out = append(out, "password: the request set one, the API reports that the page has none")
	case password == secret.Remove && p.PasswordProtected:
		out = append(out, "password: the request removed it, the API reports that the page still has one")
	}
	return out
}

// statusPageChanges returns the PATCH that takes a page from have to want,
// without the password, which Update decides.
func statusPageChanges(want, have statusPageModel) client.StatusPageUpdate {
	var patch client.StatusPageUpdate
	if !want.Slug.Equal(have.Slug) {
		patch.Slug = client.Value(want.Slug.ValueString())
	}
	if !want.Name.Equal(have.Name) {
		patch.Name = client.Value(want.Name.ValueString())
	}
	switch {
	case want.Description.IsNull() && !have.Description.IsNull():
		patch.Description = client.Null[string]() // removed from the configuration
	case known(want.Description) && !want.Description.Equal(have.Description):
		patch.Description = client.Value(want.Description.ValueString())
	}
	if known(want.Public) && !want.Public.Equal(have.Public) {
		patch.IsPublic = client.Value(want.Public.ValueBool())
	}
	if known(want.AutoPublishIncidents) && !want.AutoPublishIncidents.Equal(have.AutoPublishIncidents) {
		patch.AutoPublishIncidents = client.Value(want.AutoPublishIncidents.ValueBool())
	}
	if known(want.DimUntrackedDays) && !want.DimUntrackedDays.Equal(have.DimUntrackedDays) {
		patch.DimUntrackedDays = client.Value(want.DimUntrackedDays.ValueBool())
	}
	if known(want.Theme) && !want.Theme.Equal(have.Theme) {
		patch.Theme = client.Value(want.Theme.ValueString())
	}
	if known(want.LogoPosition) && !want.LogoPosition.Equal(have.LogoPosition) {
		patch.LogoPosition = client.Value(want.LogoPosition.ValueString())
	}
	return patch
}
