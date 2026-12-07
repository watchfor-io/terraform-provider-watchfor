package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                = (*contactGroupResource)(nil)
	_ resource.ResourceWithConfigure   = (*contactGroupResource)(nil)
	_ resource.ResourceWithImportState = (*contactGroupResource)(nil)
)

type contactGroupResource struct {
	client *client.Client
}

func newContactGroupResource() resource.Resource {
	return &contactGroupResource{}
}

type contactGroupModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Description  types.String `tfsdk:"description"`
	ContactIDs   types.Set    `tfsdk:"contact_ids"`
	ForceDestroy types.Bool   `tfsdk:"force_destroy"`
	IsDefault    types.Bool   `tfsdk:"is_default"`
	// EscalationPolicyID is last so that the struct reads as the schema
	// grew: the attribute came with the on-call resources.
	EscalationPolicyID types.Int64 `tfsdk:"escalation_policy_id"`
}

func (r *contactGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_contact_group"
}

func (r *contactGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A contact group: the contacts that are notified together. Monitors (`notification_group_ids`) and alert rules (`contact_group_id`) refer to groups, " +
			"never to single contacts.\n\n" +
			"The group owns its member list: `contact_ids` is the whole list, and a contact added to the group in the dashboard is removed by the next apply.\n\n" +
			"~> A new group notifies nobody until a notification channel delivers for it: add the group to `contact_group_ids` of a " +
			"[`watchfor_notification_channel`](notification_channel.md). The [Alert routing](../guides/alert-routing.md) guide shows the whole chain.\n\n" +
			"Every organization has one default group, which new monitors use. It cannot be deleted. To refer to it, use the " +
			"[`watchfor_contact_group`](../data-sources/contact_group.md) data source with `default = true`. " +
			"It can be imported to manage its name and members; destroying the resource then fails, so remove it from the state instead (a `removed` block).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the contact group (UUID).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the group, 1–100 characters, unique in the organization.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "What the group is for, up to 500 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 500)},
			},
			"contact_ids": schema.SetAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				MarkdownDescription: "IDs of the contacts in the group, at most 1000. This is the whole member list. Left out, the group has no members.",
				Validators: []validator.Set{
					setvalidator.SizeAtMost(1000),
					setvalidator.ValueStringsAre(uuidValidator{}),
				},
			},
			"escalation_policy_id": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "ID of the [escalation policy](escalation_policy.md) that starts when an incident alerts this group: its steps page whoever is on call. " +
					"Left out, the group has none, and its incidents only go to the group's notification channels. " +
					"Needs on-call in the organization's plan.",
				Validators: []validator.Int64{int64validator.AtLeast(1)},
			},
			"force_destroy": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Delete the group even while alert rules, monitors or notification channels use it. The references are removed with the group, " +
					"and the alert rules fall back to the notification groups of their monitor. Without it, destroying a group that is in use fails. " +
					"The value that counts is the one in the state: apply a change of `force_destroy` before destroying. Default `false`.",
			},
			"is_default": schema.BoolAttribute{
				Computed: true,
				MarkdownDescription: "Whether this is the organization's default group. Read-only: the default is chosen with " +
					"[`watchfor_default_contact_group`](default_contact_group.md).",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *contactGroupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *contactGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "A contact group is imported by its ID (a UUID). Got: "+req.ID)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *contactGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan contactGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := client.ContactGroupCreate{Name: plan.Name.ValueString(), ContactIDs: setStrings(plan.ContactIDs)}
	if known(plan.Description) {
		body.Description = plan.Description.ValueStringPointer()
	}
	if known(plan.EscalationPolicyID) {
		body.EscalationPolicyID = plan.EscalationPolicyID.ValueInt64Pointer()
	}
	created, err := r.client.CreateContactGroup(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		if client.IsConflict(err) {
			resp.Diagnostics.AddError("A contact group with this name exists", fmt.Sprintf(
				"The API refused to create the group: %s\n\nGroup names are unique in an organization. To manage the existing group with this resource, import it: "+
					"terraform import <address> <group id>. The `watchfor_contact_group` data source finds the ID by name.", apiMessage(err)))
			return
		}
		addAPIError(&resp.Diagnostics, "create the contact group", err)
		return
	}
	if problems := contactGroupMismatches(plan, created); len(problems) > 0 {
		// Rule 3: do not keep an object that differs from the configuration.
		if err := r.client.DeleteContactGroup(ctx, created.ID, false); err != nil {
			state := contactGroupApplied(plan, created)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the contact group that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the contact group as configured", storedDifferently(problems, "The contact group was not created."))
		return
	}
	state := contactGroupApplied(plan, created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *contactGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state contactGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	group, err := r.client.GetContactGroup(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read contact group "+state.ID.ValueString(), err)
		return
	}
	refreshed := contactGroupFromAPI(state, group, state.Name.IsNull())
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *contactGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state contactGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	patch := contactGroupChanges(plan, state)
	if patch.IsEmpty() {
		// Only force_destroy changed: it lives in the state alone.
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	updated, err := r.client.UpdateContactGroup(ctx, state.ID.ValueString(), patch)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update contact group "+state.ID.ValueString(), err)
		return
	}
	if problems := contactGroupMismatches(plan, updated); len(problems) > 0 {
		actual := contactGroupFromAPI(plan, updated, false)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the contact group as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next := contactGroupApplied(plan, updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *contactGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state contactGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	err := r.client.DeleteContactGroup(ctx, id, state.ForceDestroy.ValueBool())
	if err == nil {
		return
	}
	if summary, detail, ok := contactGroupDeleteConflict(state, err); ok {
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	addAPIError(&resp.Diagnostics, "delete contact group "+id, err)
}

// contactGroupDeleteConflict explains the two reasons the API refuses to
// delete a group (409), with the way out of each.
func contactGroupDeleteConflict(state contactGroupModel, err error) (summary, detail string, ok bool) {
	if !client.IsConflict(err) {
		return "", "", false
	}
	id, name := state.ID.ValueString(), state.Name.ValueString()
	if state.IsDefault.ValueBool() {
		return "The default contact group cannot be deleted", fmt.Sprintf(
			"Contact group %s (%s) is the default group of the organization. The API says: %s\n\n"+
				"To stop managing it without deleting it, remove it from the state: a `removed` block with `lifecycle { destroy = false }`, "+
				"or `terraform state rm`. To delete it, point `watchfor_default_contact_group` at another group first, apply, and destroy this one in a second step.",
			id, name, apiMessage(err)), true
	}
	return "The contact group is still in use", fmt.Sprintf(
		"The API refused to delete contact group %s (%s): %s\n\n"+
			"Either point the alert rules, monitors and notification channels at another group first, or set `force_destroy = true` on the resource, "+
			"apply, and destroy again: the references are then removed with the group.",
		id, name, apiMessage(err)), true
}

// contactGroupFromAPI maps an API contact group to the model. prior
// supplies what the API does not know: force_destroy, and whether the
// configuration spells "no members" as an empty set.
func contactGroupFromAPI(prior contactGroupModel, g *client.ContactGroup, importing bool) contactGroupModel {
	out := contactGroupModel{
		ID:           types.StringValue(g.ID),
		Name:         types.StringValue(g.Name),
		Description:  types.StringPointerValue(g.Description),
		ContactIDs:   setFromAPI(g.MemberIDs(), prior.ContactIDs, importing),
		ForceDestroy: types.BoolValue(false),
		IsDefault:    types.BoolValue(g.IsDefault),

		EscalationPolicyID: types.Int64PointerValue(g.EscalationPolicyID),
	}
	if !importing && known(prior.ForceDestroy) {
		out.ForceDestroy = prior.ForceDestroy
	}
	return out
}

// contactGroupApplied is the state after a write: the plan, with what only
// the server knows filled in.
func contactGroupApplied(plan contactGroupModel, g *client.ContactGroup) contactGroupModel {
	state := plan
	state.ID = types.StringValue(g.ID)
	// Planned from state on an update (rule 8): the default group changes
	// through watchfor_default_contact_group or the dashboard, and a refresh
	// picks that up.
	if plan.IsDefault.IsUnknown() {
		state.IsDefault = types.BoolValue(g.IsDefault)
	}
	return state
}

// contactGroupMismatches compares what the configuration set with what the
// API stored.
func contactGroupMismatches(plan contactGroupModel, g *client.ContactGroup) []string {
	stored := contactGroupFromAPI(plan, g, false)
	var out mismatchList
	out.check("name", plan.Name, stored.Name)
	out.check("description", plan.Description, stored.Description)
	out.check("contact_ids", plan.ContactIDs, stored.ContactIDs)
	out.check("escalation_policy_id", plan.EscalationPolicyID, stored.EscalationPolicyID)
	return out
}

// contactGroupChanges is the PATCH that takes a group from have to want.
func contactGroupChanges(want, have contactGroupModel) client.ContactGroupUpdate {
	var patch client.ContactGroupUpdate
	if !want.Name.Equal(have.Name) {
		patch.Name = client.Value(want.Name.ValueString())
	}
	patch.Description = stringChange(want.Description, have.Description)
	patch.ContactIDs = setChange(want.ContactIDs, have.ContactIDs)
	switch {
	case want.EscalationPolicyID.IsNull() && !have.EscalationPolicyID.IsNull():
		patch.EscalationPolicyID = client.Null[int64]()
	case known(want.EscalationPolicyID) && !want.EscalationPolicyID.Equal(have.EscalationPolicyID):
		patch.EscalationPolicyID = client.Value(want.EscalationPolicyID.ValueInt64())
	}
	return patch
}
