package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	_ resource.Resource                = (*contactResource)(nil)
	_ resource.ResourceWithConfigure   = (*contactResource)(nil)
	_ resource.ResourceWithImportState = (*contactResource)(nil)
)

// emailShape is what every email address has. The API decides what a valid
// address is; this only catches a value that cannot be one.
var emailShape = regexp.MustCompile(`^[^\s@]+@[^\s@]+$`)

type contactResource struct {
	client *client.Client
}

func newContactResource() resource.Resource {
	return &contactResource{}
}

type contactModel struct {
	ID    types.String `tfsdk:"id"`
	Name  types.String `tfsdk:"name"`
	Email types.String `tfsdk:"email"`
	Phone types.String `tfsdk:"phone"`
}

func (r *contactResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_contact"
}

func (r *contactResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A contact: a person who can be notified about incidents.\n\n" +
			"A contact is notified through the contact groups it is a member of. Membership is managed on the group " +
			"(`contact_ids` of [`watchfor_contact_group`](contact_group.md)), not here. Deleting a contact takes it out of every group.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the contact (UUID).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the person, 1–100 characters.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"email": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Email address. It is unique among the contacts of the organization, whatever the letter case: " +
					"the API refuses an address another contact has.",
				Validators: []validator.String{
					stringvalidator.LengthBetween(3, 254),
					stringvalidator.RegexMatches(emailShape, "must be an email address"),
				},
			},
			"phone": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Phone number, up to 30 characters: digits with an optional leading `+`; spaces, dashes, dots and brackets may separate them, " +
					"e.g. `+1 555 0100`. Left out, the contact has no phone number.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 30)},
			},
		},
	}
}

func (r *contactResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *contactResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "A contact is imported by its ID (a UUID). Got: "+req.ID)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *contactResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan contactModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := client.ContactCreate{Name: plan.Name.ValueString(), Email: plan.Email.ValueString()}
	if known(plan.Phone) {
		body.Phone = plan.Phone.ValueStringPointer()
	}
	created, err := r.client.CreateContact(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		addAPIError(&resp.Diagnostics, "create the contact", err)
		return
	}
	if problems := contactMismatches(plan, created); len(problems) > 0 {
		// Rule 3: do not keep an object that differs from the configuration.
		if err := r.client.DeleteContact(ctx, created.ID); err != nil {
			state := contactApplied(plan, created)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the contact that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the contact as configured", storedDifferently(problems, "The contact was not created."))
		return
	}
	state := contactApplied(plan, created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *contactResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state contactModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	contact, err := r.client.GetContact(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read contact "+state.ID.ValueString(), err)
		return
	}
	refreshed := contactFromAPI(contact)
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *contactResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state contactModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	patch := contactChanges(plan, state)
	if patch.IsEmpty() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	updated, err := r.client.UpdateContact(ctx, state.ID.ValueString(), patch)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update contact "+state.ID.ValueString(), err)
		return
	}
	if problems := contactMismatches(plan, updated); len(problems) > 0 {
		actual := contactFromAPI(updated)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the contact as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next := contactApplied(plan, updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *contactResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state contactModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteContact(ctx, state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, "delete contact "+state.ID.ValueString(), err)
	}
}

// contactFromAPI maps an API contact to the model. Nothing about a contact
// is known to the configuration only.
func contactFromAPI(c *client.Contact) contactModel {
	return contactModel{
		ID:    types.StringValue(c.ID),
		Name:  types.StringValue(c.Name),
		Email: types.StringValue(c.Email),
		Phone: types.StringPointerValue(c.Phone), // null when the contact has none
	}
}

// contactApplied is the state after a write: the plan with the ID.
func contactApplied(plan contactModel, c *client.Contact) contactModel {
	state := plan
	state.ID = types.StringValue(c.ID)
	return state
}

// contactMismatches compares what the configuration set with what the API
// stored.
func contactMismatches(plan contactModel, c *client.Contact) []string {
	stored := contactFromAPI(c)
	var out mismatchList
	out.check("name", plan.Name, stored.Name)
	out.check("email", plan.Email, stored.Email)
	out.check("phone", plan.Phone, stored.Phone)
	return out
}

// contactChanges is the PATCH that takes a contact from have to want.
func contactChanges(want, have contactModel) client.ContactUpdate {
	var patch client.ContactUpdate
	if !want.Name.Equal(have.Name) {
		patch.Name = client.Value(want.Name.ValueString())
	}
	if !want.Email.Equal(have.Email) {
		patch.Email = client.Value(want.Email.ValueString())
	}
	patch.Phone = stringChange(want.Phone, have.Phone)
	return patch
}
