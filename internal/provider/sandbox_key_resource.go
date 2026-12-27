package provider

import (
	"context"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var (
	_ resource.Resource                = (*sandboxKeyResource)(nil)
	_ resource.ResourceWithConfigure   = (*sandboxKeyResource)(nil)
	_ resource.ResourceWithImportState = (*sandboxKeyResource)(nil)
)

// sandboxKeyIDPattern is the form of a key's ID, the part of the key between
// the underscores.
var sandboxKeyIDPattern = regexp.MustCompile(`^[a-z0-9]{12}$`)

type sandboxKeyResource struct {
	client *client.Client
}

func newSandboxKeyResource() resource.Resource {
	return &sandboxKeyResource{}
}

type sandboxKeyModel struct {
	ID               types.String      `tfsdk:"id"`
	GroupID          types.String      `tfsdk:"group_id"`
	Name             types.String      `tfsdk:"name"`
	RotationTriggers types.Map         `tfsdk:"rotation_triggers"`
	Key              types.String      `tfsdk:"key"`
	CreatedAt        timetypes.RFC3339 `tfsdk:"created_at"`
}

func (r *sandboxKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sandbox_key"
}

func (r *sandboxKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A key of a [`watchfor_sandbox_group`](sandbox_group.md). The backend that starts the sandboxes keeps the key as `WATCHFOR_KEY` " +
			"and signs a token with it for each sandbox. A group can have 5 working keys.\n\n" +
			"**Never put the key into a sandbox that runs code you do not trust.** Such code can read everything in its sandbox. Give the sandbox its token instead: " +
			"it works for that sandbox only and can do nothing but send its numbers. See the [Sandboxes](../guides/sandboxes.md) guide.\n\n" +
			"The API cannot change a key, so every argument replaces it. Destroying the resource revokes the key: it and every token it signed stop working within half a minute.\n\n" +
			"## The key in the state\n\n" +
			"The API returns the key once, when it is made, and stores only a hash of it. The provider therefore keeps it in the Terraform state as `key`, marked sensitive: " +
			"without it there would be nothing to hand to the backend. **Anyone who can read the state can read the key.** Protect the state accordingly, " +
			"and pass the key on to a secret store, preferably through a write-only argument.\n\n" +
			"An ephemeral resource cannot do this job. The API can make a key but cannot read one, and Terraform opens an ephemeral resource in every plan and apply: " +
			"each run would make a new key.\n\n" +
			"## Rotation\n\n" +
			"Change a value in `rotation_triggers` to replace the key. By default Terraform revokes the old key before it makes the new one, and reports fail in between. " +
			"With `create_before_destroy` the new key comes first; the group needs a free place for it. The old key is still revoked in the same apply, " +
			"so hand the new one to the backend in that apply too.\n\n" +
			"For a rotation without any gap, use two resources: add the second one, apply, give it to the backend, wait until the tokens that the first one signed have expired, then remove the first. " +
			"`keys` of the [`watchfor_sandbox_group`](../data-sources/sandbox_group.md) data source says when each key was last used.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the key: 12 letters and digits, which are also the part of the key after `wfsk_`. Not a secret.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"group_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "ID of the group the key belongs to. Changing it replaces the key.",
				Validators:          []validator.String{uuidValidator{}},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Name of the key, 1–60 characters on one line, without spaces at the ends: who uses it, such as `Production backend`. " +
					"Two keys of a group may have the same name. Changing it replaces the key.",
				Validators:    []validator.String{sandboxNameValidator{maxLength: 60}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"rotation_triggers": schema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "Arbitrary values that replace the key when they change, for example `{ rotation = time_rotating.sandboxes.id }` or `{ version = \"2\" }`. " +
					"Adding or removing the map is a change too. The values themselves mean nothing to WatchFor.",
				PlanModifiers: []planmodifier.Map{mapplanmodifier.RequiresReplace()},
			},
			"key": schema.StringAttribute{
				Computed:            true,
				Sensitive:           true,
				MarkdownDescription: "The key itself, starting with `wfsk_`. Stored in the Terraform state. Null for an imported key, which cannot be read.",
			},
			"created_at": schema.StringAttribute{
				CustomType:          timetypes.RFC3339Type{},
				Computed:            true,
				MarkdownDescription: "When the key was made (RFC 3339).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *sandboxKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

// ImportState takes <group_id>/<key_id>.
func (r *sandboxKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	groupID, keyID, _ := strings.Cut(req.ID, "/")
	if strings.HasPrefix(req.ID, "wfsk_") || strings.HasPrefix(keyID, "wfsk_") {
		// Not repeated in the message: it would end up in logs.
		resp.Diagnostics.AddError("Invalid import ID", "This is a key, not its ID. The ID is the 12 letters and digits after `wfsk_`. "+
			"A key of a group is imported by <group_id>/<key_id>.")
		return
	}
	if !uuidPattern.MatchString(groupID) || !sandboxKeyIDPattern.MatchString(keyID) {
		resp.Diagnostics.AddError("Invalid import ID",
			"A key of a group of sandboxes is imported by <group_id>/<key_id>, e.g. 7d0c2f7e-52c5-4a0e-9d7e-0f6b1f6f4a11/k3v9x2m7q4ab. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("group_id"), groupID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), keyID)...)
}

func (r *sandboxKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sandboxKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	groupID := plan.GroupID.ValueString()
	key, err := r.client.CreateSandboxKey(ctx, groupID, plan.Name.ValueString())
	if client.IsNotFound(err) {
		resp.Diagnostics.AddAttributeError(path.Root("group_id"), "Group of sandboxes not found", "This organization has no group of sandboxes with the ID "+groupID+".")
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "make a key for group of sandboxes "+groupID, err)
		return
	}
	state := sandboxKeyFromAPI(plan, key)
	state.Name = plan.Name
	state.Key = types.StringPointerValue(key.Key)

	var problems mismatchList
	problems.check("name", plan.Name, types.StringValue(key.Name))
	if len(problems) > 0 {
		// Rule 3: do not keep an object that differs from the configuration.
		outcome := "The key was not created."
		if err := r.client.RevokeSandboxKey(ctx, groupID, key.ID); err != nil {
			outcome = "The key exists with the stored values shown above."
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "revoke the key that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the key as configured", storedDifferently(problems, outcome))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Read finds the key in the list of the group's working keys: the API has no
// request that reads one. A key that is not in it was revoked.
func (r *sandboxKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sandboxKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	groupID := state.GroupID.ValueString()
	keys, err := r.client.ListSandboxKeys(ctx, groupID)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // the group is gone, and its keys with it
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the keys of group of sandboxes "+groupID, err)
		return
	}
	for i := range keys {
		if keys[i].ID == state.ID.ValueString() {
			refreshed := sandboxKeyFromAPI(state, &keys[i])
			resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
			return
		}
	}
	resp.State.RemoveResource(ctx) // revoked outside Terraform
}

// Update is never called: every argument replaces the key.
func (r *sandboxKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan sandboxKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sandboxKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sandboxKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	groupID, id := state.GroupID.ValueString(), state.ID.ValueString()
	if err := r.client.RevokeSandboxKey(ctx, groupID, id); err != nil {
		addAPIError(&resp.Diagnostics, "revoke key "+id+" of group of sandboxes "+groupID, err)
	}
}

// sandboxKeyFromAPI maps an API key to the model. prior supplies what the
// API does not return: the group, the triggers and the key itself. The last
// two are null for an imported key.
func sandboxKeyFromAPI(prior sandboxKeyModel, k *client.SandboxKey) sandboxKeyModel {
	return sandboxKeyModel{
		ID:               types.StringValue(k.ID),
		GroupID:          prior.GroupID,
		Name:             types.StringValue(k.Name),
		RotationTriggers: prior.RotationTriggers,
		Key:              prior.Key,
		CreatedAt:        instantFromAPI(&k.CreatedAt, prior.CreatedAt),
	}
}
