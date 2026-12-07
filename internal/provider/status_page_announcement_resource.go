package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	_ resource.Resource                = (*statusPageAnnouncementResource)(nil)
	_ resource.ResourceWithConfigure   = (*statusPageAnnouncementResource)(nil)
	_ resource.ResourceWithImportState = (*statusPageAnnouncementResource)(nil)
)

// announcementResolved is the status that closes an announcement.
const announcementResolved = "resolved"

var announcementStatuses = []string{"investigating", "identified", "monitoring", announcementResolved}

type statusPageAnnouncementResource struct {
	client *client.Client
}

func newStatusPageAnnouncementResource() resource.Resource {
	return &statusPageAnnouncementResource{}
}

type statusPageAnnouncementModel struct {
	ID                   types.String      `tfsdk:"id"`
	StatusPageID         types.String      `tfsdk:"status_page_id"`
	Title                types.String      `tfsdk:"title"`
	Body                 types.String      `tfsdk:"body"`
	InitialStatus        types.String      `tfsdk:"initial_status"`
	Severity             types.String      `tfsdk:"severity"`
	AffectedComponentIDs types.Set         `tfsdk:"affected_component_ids"`
	AffectedMonitorIDs   types.Set         `tfsdk:"affected_monitor_ids"`
	ResolveOnDestroy     types.Object      `tfsdk:"resolve_on_destroy"`
	CreatedAt            timetypes.RFC3339 `tfsdk:"created_at"`
}

var resolveOnDestroyAttrTypes = map[string]attr.Type{
	"body": types.StringType,
}

// resolveBody returns the closing message of `resolve_on_destroy`, and
// whether the attribute is set.
func (m statusPageAnnouncementModel) resolveBody() (string, bool) {
	if m.ResolveOnDestroy.IsNull() || m.ResolveOnDestroy.IsUnknown() {
		return "", false
	}
	body, ok := m.ResolveOnDestroy.Attributes()["body"].(types.String)
	if !ok || !known(body) {
		return "", false
	}
	return body.ValueString(), true
}

func (r *statusPageAnnouncementResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_page_announcement"
}

func (r *statusPageAnnouncementResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An announcement on a status page: a notice with a title, a message and a severity, shown at the top of the page and on the components it affects.\n\n" +
			"An announcement is an **incident notice**; the API publishes no other kind. While it is open, the page shows its overall status as degraded " +
			"(severity `minor` or `major`) or as a major outage (`critical`), and the affected components show the same. Once resolved it moves to the page's history.\n\n" +
			"**What fits this resource** is a notice whose text is known in advance and whose life follows a change you make with Terraform:\n\n" +
			"- a known limitation that lasts a while (\"Exports are delayed while we move storage\"), published with the change that causes it and closed with the change that ends it;\n" +
			"- a notice a pipeline publishes around a risky step: `apply` publishes it, `destroy` closes it.\n\n" +
			"Creating the resource publishes the notice. `title`, `severity` and the affected components and monitors can be changed afterwards. " +
			"Destroying it removes the notice from the page, or, with `resolve_on_destroy`, closes it with a last message and keeps it in the history.\n\n" +
			"**What does not belong in Terraform:**\n\n" +
			"- **The response to an unplanned incident.** Updates are posted as people learn more, by whoever is on call, in the dashboard, through the API or by an AI agent. " +
			"An entry of the timeline is an event with a time, not configuration: it cannot be edited or taken back, so there is no state for Terraform to converge on. " +
			"This resource therefore posts no updates and does not read them: `body` and `initial_status` say how the announcement opens, " +
			"and an update posted elsewhere, including one that resolves the announcement, is not drift.\n" +
			"- **Notices WatchFor publishes itself.** With `auto_publish_incidents` on the page, a confirmed incident on a monitor of a component appears on the page " +
			"and is closed when the monitor recovers. Those notices belong to WatchFor; importing one is refused.\n" +
			"- **Scheduled maintenance.** A maintenance notice has a start and an end, is listed as planned work and does not mark the page as degraded. " +
			"It comes from a maintenance window that is published to the page, and publishing a window to a status page is not in the API: it is done in the dashboard. " +
			"Do not use this resource for planned work, because an open announcement marks the page as degraded from the moment it is created.\n\n" +
			"**Removed outside Terraform.** An announcement that was removed in the dashboard no longer exists for the API, and the next apply publishes it again. " +
			"Take the resource out of the configuration when the notice is no longer wanted.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the announcement (UUID).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"status_page_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "ID of the status page the announcement is on. Changing it replaces the announcement.",
				Validators:          []validator.String{uuidValidator{}},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"title": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Title of the announcement, 1–200 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 200)},
			},
			"body": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The opening message, 1–5000 characters: the first entry of the public timeline. The API cannot change a posted entry, " +
					"so changing it replaces the announcement: the old one is removed from the page and a new one is published.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 5000)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"initial_status": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The status the announcement opens with: `investigating`, `identified`, `monitoring` or `resolved`. " +
					"`resolved` publishes a notice that is closed from the start and appears in the history only. Left out, an announcement opens as `investigating`. " +
					"The API calls this field `status`; it is named differently here because it stays what it was when the announcement was published, " +
					"while updates posted later move the status the page shows. Changing it replaces the announcement.",
				Validators: []validator.String{stringvalidator.OneOf(announcementStatuses...)},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"severity": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "`minor`, `major` or `critical`. While the announcement is open, `minor` and `major` show the page and the affected components as degraded, " +
					"`critical` as down. Left out, a new announcement is `minor`.",
				Validators:    []validator.String{stringvalidator.OneOf("minor", "major", "critical")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"affected_component_ids": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "IDs of the components of this page the announcement is about, up to 200. Left out, the announcement is about the page as a whole. " +
					"Components of another page are refused.",
				Validators: []validator.Set{
					setvalidator.SizeAtMost(200),
					setvalidator.ValueStringsAre(uuidValidator{}),
				},
			},
			"affected_monitor_ids": schema.SetAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				MarkdownDescription: "Narrows the announcement to these monitors inside the affected components, up to 500. Left out, it covers every monitor of those components.",
				Validators: []validator.Set{
					setvalidator.SizeAtMost(500),
					setvalidator.ValueStringsAre(uuidValidator{}),
				},
			},
			"created_at": schema.StringAttribute{
				CustomType:          timetypes.RFC3339Type{},
				Computed:            true,
				MarkdownDescription: "When the announcement was published (RFC 3339, UTC).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		// A block, so that a misspelled argument is an error and not a
		// silently ignored name (ARCHITECTURE.md, section 5).
		Blocks: map[string]schema.Block{
			"resolve_on_destroy": schema.SingleNestedBlock{
				MarkdownDescription: "Close the announcement when the resource is destroyed, instead of removing it from the page. " +
					"The provider then posts `body` as the last entry of the timeline with the status `resolved`, and the announcement stays in the history of the page. " +
					"An announcement that is already resolved is left as it is. This is behavior of the provider at destroy time only: adding or changing the block sends nothing to the API, " +
					"and it must have been applied before the resource is destroyed. Replacing the resource (a changed `body`) closes the old announcement the same way.",
				Validators: []validator.Object{requiredInBlock{argument: "body"}},
				Attributes: map[string]schema.Attribute{
					"body": schema.StringAttribute{
						Optional:            true, // required when the block is present: requiredInBlock
						MarkdownDescription: "Required. The closing message, 1–5000 characters, e.g. `The migration is complete.`",
						Validators:          []validator.String{stringvalidator.LengthBetween(1, 5000)},
					},
				},
			},
		},
	}
}

func (r *statusPageAnnouncementResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

// ImportState imports an announcement by "<status_page_id>/<announcement_id>".
func (r *statusPageAnnouncementResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	pageID, announcementID, ok := strings.Cut(req.ID, "/")
	if !ok || !uuidPattern.MatchString(pageID) || !uuidPattern.MatchString(announcementID) {
		resp.Diagnostics.AddError("Invalid import ID",
			"A status page announcement is imported by <status_page_id>/<announcement_id>, both UUIDs, "+
				"e.g. 5d1f0c3a-9b7e-4c21-8f64-2a6b1e0d9c35/8c2e7f1a-6b5d-4e39-a4c1-0d9b8a7f6e5c. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("status_page_id"), pageID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), announcementID)...)
}

func (r *statusPageAnnouncementResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan statusPageAnnouncementModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pageID := plan.StatusPageID.ValueString()

	body := client.AnnouncementCreate{
		Title:                plan.Title.ValueString(),
		Body:                 plan.Body.ValueString(),
		AffectedComponentIDs: setStrings(plan.AffectedComponentIDs),
		AffectedMonitorIDs:   setStrings(plan.AffectedMonitorIDs),
	}
	if known(plan.InitialStatus) {
		body.Status = plan.InitialStatus.ValueStringPointer()
	}
	if known(plan.Severity) {
		body.Severity = plan.Severity.ValueStringPointer()
	}

	created, err := r.client.CreateAnnouncement(ctx, pageID, body, client.NewIdempotencyKey())
	if err != nil {
		addAPIError(&resp.Diagnostics, "publish the status page announcement", err)
		return
	}
	state, diags := statusPageAnnouncementApplied(plan, created)
	resp.Diagnostics.Append(diags...)
	if problems := statusPageAnnouncementMismatches(plan, created); len(problems) > 0 {
		// Rule 3: do not keep an announcement that differs from the
		// configuration.
		if err := r.client.DeleteAnnouncement(ctx, pageID, created.ID); err != nil {
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the announcement that was published with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the announcement as configured", storedDifferently(problems, "The announcement was removed from the page again."))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *statusPageAnnouncementResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state statusPageAnnouncementModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	importing := state.Title.IsNull()
	announcement, err := r.client.GetAnnouncement(ctx, state.StatusPageID.ValueString(), state.ID.ValueString())
	if client.IsNotFound(err) {
		// Removed outside Terraform, or the whole page is gone.
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read status page announcement "+state.ID.ValueString(), err)
		return
	}
	if importing && announcement.SourceIncidentID != nil {
		resp.Diagnostics.AddError("This announcement is published by WatchFor",
			fmt.Sprintf("Announcement %s (%q) was published automatically from incident %d of a monitor, because the status page has `auto_publish_incidents` on. "+
				"WatchFor updates and closes such a notice itself; it cannot be managed with Terraform.",
				announcement.ID, announcement.Title, *announcement.SourceIncidentID))
		return
	}
	refreshed, diags := statusPageAnnouncementFromAPI(state, announcement, importing)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *statusPageAnnouncementResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state statusPageAnnouncementModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pageID, id := state.StatusPageID.ValueString(), state.ID.ValueString()

	patch := statusPageAnnouncementChanges(plan, state)
	if patch.IsEmpty() {
		// Only resolve_on_destroy changed: it lives in state alone.
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	updated, err := r.client.UpdateAnnouncement(ctx, pageID, id, patch)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update status page announcement "+id, err)
		return
	}
	if problems := statusPageAnnouncementMismatches(plan, updated); len(problems) > 0 {
		actual, diags := statusPageAnnouncementFromAPI(plan, updated, false)
		resp.Diagnostics.Append(diags...)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the announcement as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next, diags := statusPageAnnouncementApplied(plan, updated)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *statusPageAnnouncementResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state statusPageAnnouncementModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pageID, id := state.StatusPageID.ValueString(), state.ID.ValueString()

	closing, resolve := state.resolveBody()
	if !resolve {
		if err := r.client.DeleteAnnouncement(ctx, pageID, id); err != nil {
			addAPIError(&resp.Diagnostics, "remove status page announcement "+id, err)
		}
		return
	}

	// Posting the closing entry cannot be repeated safely, so look first:
	// a destroy that is run again after an error must not post it twice.
	current, err := r.client.GetAnnouncement(ctx, pageID, id)
	if client.IsNotFound(err) {
		return // removed outside Terraform, or the page is gone
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read status page announcement "+id+" before closing it", err)
		return
	}
	if current.Status == announcementResolved {
		return
	}
	if _, err := r.client.PostAnnouncementUpdate(ctx, pageID, id, closing, announcementResolved); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Could not close status page announcement "+id,
			describeAPIError(err)+"\n\nThe closing message is sent once and never repeated automatically, because a second request would post it twice. "+
				"Run the destroy again: the provider first checks whether the announcement is resolved, and posts the message only if it is not.")
	}
}

// statusPageAnnouncementFromAPI maps an API announcement to the model.
// prior supplies what the API does not know: the page, resolve_on_destroy,
// and whether an empty list is `[]` or "not set" in the configuration.
func statusPageAnnouncementFromAPI(prior statusPageAnnouncementModel, a *client.Announcement, importing bool) (statusPageAnnouncementModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	out := statusPageAnnouncementModel{
		ID:           types.StringValue(a.ID),
		StatusPageID: prior.StatusPageID,
		Title:        types.StringValue(a.Title),
		Body:         types.StringValue(a.Body),
		// The opening status is the status of the first timeline entry;
		// the announcement's own status moves with every later entry.
		InitialStatus:        types.StringValue(a.Status),
		Severity:             types.StringValue(a.Severity),
		AffectedComponentIDs: types.SetNull(types.StringType),
		AffectedMonitorIDs:   types.SetNull(types.StringType),
		ResolveOnDestroy:     types.ObjectNull(resolveOnDestroyAttrTypes),
		CreatedAt:            timetypes.NewRFC3339Null(),
	}
	if len(a.Updates) > 0 && a.Updates[0].Status != "" {
		out.InitialStatus = types.StringValue(a.Updates[0].Status)
	}
	if len(a.AffectedComponentIDs) > 0 || (!importing && !prior.AffectedComponentIDs.IsNull()) {
		out.AffectedComponentIDs = stringSet(a.AffectedComponentIDs)
	}
	if len(a.AffectedMonitorIDs) > 0 || (!importing && !prior.AffectedMonitorIDs.IsNull()) {
		out.AffectedMonitorIDs = stringSet(a.AffectedMonitorIDs)
	}
	if !importing && !prior.ResolveOnDestroy.IsUnknown() && !prior.ResolveOnDestroy.IsNull() {
		out.ResolveOnDestroy = prior.ResolveOnDestroy
	}
	if a.CreatedAt != "" {
		createdAt, d := timetypes.NewRFC3339Value(a.CreatedAt)
		diags.Append(d...)
		if !d.HasError() {
			out.CreatedAt = createdAt
		}
	}
	return out, diags
}

// statusPageAnnouncementApplied returns the state after a successful write:
// the plan, with the values only the server knows filled in.
func statusPageAnnouncementApplied(plan statusPageAnnouncementModel, a *client.Announcement) (statusPageAnnouncementModel, diag.Diagnostics) {
	stored, diags := statusPageAnnouncementFromAPI(plan, a, false)
	state := plan
	state.ID = stored.ID
	state.CreatedAt = stored.CreatedAt
	if plan.InitialStatus.IsUnknown() {
		state.InitialStatus = stored.InitialStatus
	}
	if plan.Severity.IsUnknown() {
		state.Severity = stored.Severity
	}
	return state, diags
}

// statusPageAnnouncementMismatches compares the attributes the
// configuration set with what the API stored.
func statusPageAnnouncementMismatches(plan statusPageAnnouncementModel, a *client.Announcement) []string {
	stored, _ := statusPageAnnouncementFromAPI(plan, a, false)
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
	check("title", plan.Title, stored.Title)
	check("body", plan.Body, stored.Body)
	check("initial_status", plan.InitialStatus, stored.InitialStatus)
	check("severity", plan.Severity, stored.Severity)
	check("affected_component_ids", plan.AffectedComponentIDs, stored.AffectedComponentIDs)
	check("affected_monitor_ids", plan.AffectedMonitorIDs, stored.AffectedMonitorIDs)
	return out
}

// statusPageAnnouncementChanges returns the PATCH that takes an
// announcement from have to want. body and initial_status are not in it:
// they replace the resource.
func statusPageAnnouncementChanges(want, have statusPageAnnouncementModel) client.AnnouncementUpdate {
	var patch client.AnnouncementUpdate
	if !want.Title.Equal(have.Title) {
		patch.Title = client.Value(want.Title.ValueString())
	}
	if known(want.Severity) && !want.Severity.Equal(have.Severity) {
		patch.Severity = client.Value(want.Severity.ValueString())
	}
	if !want.AffectedComponentIDs.IsUnknown() && !slices.Equal(setStrings(want.AffectedComponentIDs), setStrings(have.AffectedComponentIDs)) {
		patch.AffectedComponentIDs = client.Value(statusPageList(setStrings(want.AffectedComponentIDs)))
	}
	if !want.AffectedMonitorIDs.IsUnknown() && !slices.Equal(setStrings(want.AffectedMonitorIDs), setStrings(have.AffectedMonitorIDs)) {
		patch.AffectedMonitorIDs = client.Value(statusPageList(setStrings(want.AffectedMonitorIDs)))
	}
	return patch
}
