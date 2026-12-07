package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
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
	_ resource.Resource                = (*statusPageComponentOrderResource)(nil)
	_ resource.ResourceWithConfigure   = (*statusPageComponentOrderResource)(nil)
	_ resource.ResourceWithImportState = (*statusPageComponentOrderResource)(nil)
)

// reorderAttempts is how often the order is written when the set of
// components changes between reading it and writing the order (a component
// created by another resource of the same apply, or in the dashboard).
const reorderAttempts = 3

type statusPageComponentOrderResource struct {
	client *client.Client
}

func newStatusPageComponentOrderResource() resource.Resource {
	return &statusPageComponentOrderResource{}
}

type statusPageComponentOrderModel struct {
	ID           types.String `tfsdk:"id"`
	StatusPageID types.String `tfsdk:"status_page_id"`
	ComponentIDs types.List   `tfsdk:"component_ids"`
}

func (r *statusPageComponentOrderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_page_component_order"
}

func (r *statusPageComponentOrderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The order of the components on a status page, top first. Use one per status page.\n\n" +
			"Without this resource the components of a page are in the order they were created, and Terraform creates them at the same time: " +
			"the order is then arbitrary, and components created in the same instant can share one position, which leaves their order undefined.\n\n" +
			"**Why a resource of its own.** A component has no position that can be set. The API has one call for the order, and it takes the complete list of the page's components. " +
			"This resource is that call. The alternative, a `position` attribute on each component, was rejected: inserting one component would renumber every component after it, " +
			"so one change would show as many, and positions set by several resources at once collide. With a list, adding a component is one new " +
			"[`watchfor_status_page_component`](status_page_component.md) and one new line in `component_ids`; no other resource changes.\n\n" +
			"**What it manages** is the relative order of the components it lists, nothing else:\n\n" +
			"- The listed components appear in the order of `component_ids`.\n" +
			"- A component of the page that is not listed keeps the place it has. It is not moved, it is not an error and it never shows as a change. " +
			"A component added in the dashboard, or by another Terraform configuration, therefore does not disturb the plan. " +
			"Example: the page shows `A, X, B` and the list is `[B, A]`; the result is `B, X, A`.\n" +
			"- A change of the order made outside Terraform among the listed components is drift, and the next apply puts it back.\n\n" +
			"Destroying the resource changes nothing on the page: the components stay in the order they are in.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the status page; the order has no ID of its own.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"status_page_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "ID of the status page. Changing it replaces the resource, which leaves the old page as it is.",
				Validators:          []validator.String{uuidValidator{}},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"component_ids": schema.ListAttribute{
				ElementType: types.StringType,
				Required:    true,
				MarkdownDescription: "IDs of components of this page in the order they should appear, top first; each at most once, up to 200. " +
					"An ID that is not a component of the page fails the apply.",
				Validators: []validator.List{
					listvalidator.SizeBetween(1, 200),
					listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(uuidValidator{}),
				},
			},
		},
	}
}

func (r *statusPageComponentOrderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

// ImportState imports the order of a page by the page's ID. The imported
// list holds every component of the page.
func (r *statusPageComponentOrderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID",
			"The component order of a status page is imported by the ID of the status page (a UUID). Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("status_page_id"), req.ID)...)
}

func (r *statusPageComponentOrderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan statusPageComponentOrderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.write(ctx, plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = plan.StatusPageID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *statusPageComponentOrderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state statusPageComponentOrderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pageID := state.StatusPageID.ValueString()
	components, err := r.client.ListStatusPageComponents(ctx, pageID)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // the page was deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the components of status page "+pageID, err)
		return
	}
	onPage := statusPageComponentIDs(components)
	if state.ComponentIDs.IsNull() {
		// Import: the order of everything on the page.
		state.ComponentIDs = stringList(onPage)
	} else {
		// The listed components, in the order the page has them. One that
		// was deleted outside Terraform drops out, which shows as drift.
		state.ComponentIDs = stringList(listedInPageOrder(onPage, listStrings(state.ComponentIDs)))
	}
	state.ID = state.StatusPageID
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *statusPageComponentOrderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan statusPageComponentOrderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.write(ctx, plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = plan.StatusPageID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete only forgets the order: a page always has one, and there is
// nothing to put it back to.
func (r *statusPageComponentOrderResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

// write puts the listed components in the configured order and leaves every
// other component of the page where it is.
func (r *statusPageComponentOrderResource) write(ctx context.Context, plan statusPageComponentOrderModel) diag.Diagnostics {
	var diags diag.Diagnostics
	pageID := plan.StatusPageID.ValueString()
	wanted := listStrings(plan.ComponentIDs)

	for attempt := 1; ; attempt++ {
		components, err := r.client.ListStatusPageComponents(ctx, pageID)
		if err != nil {
			addAPIError(&diags, "read the components of status page "+pageID, err)
			return diags
		}
		onPage := statusPageComponentIDs(components)
		if missing := componentsNotOnPage(wanted, onPage); len(missing) > 0 {
			diags.AddAttributeError(path.Root("component_ids"), "Not components of this status page",
				fmt.Sprintf("Status page %s has no component with these IDs: %s.\n\nEvery ID in `component_ids` must be a component of that page. "+
					"A component of another page, or one that was deleted, cannot be ordered here.", pageID, strings.Join(missing, ", ")))
			return diags
		}

		// The call is made even when the page already shows this order: it
		// also gives every component a place of its own, which components
		// created at the same moment do not have.
		ordered, err := r.client.ReorderStatusPageComponents(ctx, pageID, mergedComponentOrder(onPage, wanted))
		if err != nil {
			// A component appeared or went between the two requests; the
			// API then refuses a list that is not complete.
			var apiErr *client.APIError
			if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest && attempt < reorderAttempts {
				continue
			}
			addAPIError(&diags, "set the component order of status page "+pageID, err)
			return diags
		}
		if got := listedInPageOrder(statusPageComponentIDs(ordered), wanted); !slices.Equal(got, wanted) {
			diags.AddError("The API did not store the component order as configured",
				fmt.Sprintf("Configured order: %s\nStored order: %s", strings.Join(wanted, ", "), strings.Join(got, ", ")))
		}
		return diags
	}
}

func statusPageComponentIDs(components []client.StatusPageComponent) []string {
	ids := make([]string, 0, len(components))
	for _, c := range components {
		ids = append(ids, c.ID)
	}
	return ids
}

// listedInPageOrder returns the members of listed in the order they have in
// onPage. Members that are not on the page are left out.
func listedInPageOrder(onPage, listed []string) []string {
	out := make([]string, 0, len(listed))
	for _, id := range onPage {
		if slices.Contains(listed, id) {
			out = append(out, id)
		}
	}
	return out
}

// mergedComponentOrder returns the complete order to send: the places that listed
// components have on the page are filled with them in the wanted order, and
// every other component keeps its place. Every member of wanted must be in
// onPage.
func mergedComponentOrder(onPage, wanted []string) []string {
	out := make([]string, 0, len(onPage))
	next := 0
	for _, id := range onPage {
		if slices.Contains(wanted, id) {
			out = append(out, wanted[next])
			next++
			continue
		}
		out = append(out, id)
	}
	return out
}

// componentsNotOnPage returns the members of ids that are not in onPage, in
// order.
func componentsNotOnPage(ids, onPage []string) []string {
	var out []string
	for _, id := range ids {
		if !slices.Contains(onPage, id) {
			out = append(out, id)
		}
	}
	return out
}
