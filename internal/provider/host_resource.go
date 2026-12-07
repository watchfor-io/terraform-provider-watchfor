package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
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
	_ resource.Resource                = (*hostResource)(nil)
	_ resource.ResourceWithConfigure   = (*hostResource)(nil)
	_ resource.ResourceWithImportState = (*hostResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*hostResource)(nil)
)

// hostNamePattern is the API's rule for a host name.
var hostNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

type hostResource struct {
	client *client.Client
}

func newHostResource() resource.Resource {
	return &hostResource{}
}

type hostModel struct {
	ID               types.String      `tfsdk:"id"`
	Name             types.String      `tfsdk:"name"`
	Description      types.String      `tfsdk:"description"`
	RotationTriggers types.Map         `tfsdk:"rotation_triggers"`
	Token            types.String      `tfsdk:"token"`
	MonitorID        types.String      `tfsdk:"monitor_id"`
	CreatedAt        timetypes.RFC3339 `tfsdk:"created_at"`
}

func (r *hostResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_host"
}

func (r *hostResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A host: a server that runs the WatchFor agent and reports its CPU, memory, disks and services. " +
			"Creating the resource registers the host and issues the `token` the agent on the server authenticates with. " +
			"The host reads `never` in the dashboard until the agent sends its first batch.\n\n" +
			"A new host gets a monitor of its own (`monitor_id`) with the default rules *Agent Silent*, *Disk Almost Full* and *Memory Pressure*, " +
			"routed to the default contact group. " +
			"Destroying the resource removes the host with that monitor, its incidents and its metric history, and the token stops working.\n\n" +
			"## The token\n\n" +
			"The API returns the token once, when the host is created or the token is rotated, and stores only a hash of it. " +
			"The provider therefore keeps the token in the Terraform state, marked sensitive: without it there would be nothing to hand to the server. " +
			"Protect the state accordingly, and pass the token on to a secret store or to the instance's provisioning, preferably through a write-only argument.\n\n" +
			"An ephemeral resource cannot do this job. The API can issue a token but cannot read one, and Terraform opens an ephemeral resource in every plan and apply: " +
			"each run would issue a new token and disconnect the agent.\n\n" +
			"To rotate the token without replacing the host, change `rotation_triggers`. The new token is in the state after the apply; " +
			"the old one stops working within a minute, so deliver the new one in the same run.\n\n" +
			"## Limits of the API\n\n" +
			"- The API cannot change a host. `name` and `description` can be edited in the dashboard only, so changing either here replaces the host: " +
			"a new host with a new token, without the history of the old one. A rename made in the dashboard shows up as such a replacement in the next plan; " +
			"put the new name into the configuration to avoid it.\n" +
			"- An imported host has no `token` in the state (it cannot be read). Adding `rotation_triggers` after the import rotates the token: " +
			"do that when the new token can be delivered to the server.\n" +
			"- Tags of a host come from the agent's configuration file, not from the API.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the host (UUID).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Name shown in WatchFor; the server's hostname is a good choice. 1–253 characters: letters, digits, `.`, `_` and `-`, starting with a letter or digit. " +
					"Unique among the hosts of the organization. Changing it replaces the host.",
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 253),
					stringvalidator.RegexMatches(hostNamePattern, "must be letters, digits, dot, underscore and dash, starting with a letter or digit"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Notes shown under the name: what the server runs, who owns it. Up to 500 characters. Changing it replaces the host.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 500)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"rotation_triggers": schema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "Arbitrary values that rotate the token when they change, for example `{ rotation = time_rotating.agent.id }` or `{ version = \"2\" }`. " +
					"Any change of the map, including adding or removing it, issues a new token in place; the host and its history stay. " +
					"The values themselves mean nothing to WatchFor.",
			},
			"token": schema.StringAttribute{
				Computed:  true,
				Sensitive: true,
				MarkdownDescription: "The agent's token. Known after the host is created and after each rotation; null for an imported host until its first rotation. " +
					"Stored in the Terraform state.",
			},
			"monitor_id": schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "ID of the host's own monitor: its alert rules, incidents and uptime belong to it. " +
					"Use it in `monitor_ids` of a [`watchfor_maintenance_window`](maintenance_window.md) to cover the host. " +
					"It is not a monitor and is not listed among the monitors.",
			},
			"created_at": schema.StringAttribute{
				CustomType:          timetypes.RFC3339Type{},
				Computed:            true,
				MarkdownDescription: "When the host was added (RFC 3339).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *hostResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *hostResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "A host is imported by its ID (a UUID). Got: "+req.ID)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ModifyPlan plans the two computed values that can be null in state, which
// UseStateForUnknown leaves unknown: the token (null after an import) and
// the monitor ID. The token is unknown exactly when it will be rotated.
func (r *hostResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state hostModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Name.Equal(state.Name) || !plan.Description.Equal(state.Description) {
		return // a replacement: everything computed is new
	}
	if plan.RotationTriggers.Equal(state.RotationTriggers) {
		plan.Token = state.Token
	} else {
		plan.Token = types.StringUnknown()
	}
	plan.MonitorID = state.MonitorID
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

func (r *hostResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan hostModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := client.HostCreate{Name: plan.Name.ValueString()}
	if known(plan.Description) {
		body.Description = plan.Description.ValueStringPointer()
	}
	host, err := r.client.CreateHost(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		if client.IsConflict(err) {
			resp.Diagnostics.AddError("A host with this name exists", r.hostConflictDetail(ctx, plan.Name.ValueString(), err))
			return
		}
		addAPIError(&resp.Diagnostics, "create the host", err)
		return
	}
	if problems := hostMismatches(plan, host); len(problems) > 0 {
		// Rule 3: do not keep an object that differs from the configuration.
		if err := r.client.DeleteHost(ctx, host.ID); err != nil {
			state := hostApplied(plan, host, types.StringNull())
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the host that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the host as configured", storedDifferently(problems, "The host was not created."))
		return
	}

	token := types.StringPointerValue(host.Token)
	if host.Token == nil || *host.Token == "" {
		// The create had to be repeated, and the API answers a repeat
		// without the token. The host is new, no agent uses a token yet.
		rotated, err := r.client.RotateHostToken(ctx, host.ID)
		if err != nil {
			// It exists; keep it in state (tainted) rather than orphan it.
			state := hostApplied(plan, host, types.StringNull())
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "get a token for the new host "+host.ID, err)
			return
		}
		token = types.StringPointerValue(rotated.Token)
	}
	state := hostApplied(plan, host, token)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// hostConflictDetail explains a 409 on create and, when the host can be
// found, gives the ID to import.
func (r *hostResource) hostConflictDetail(ctx context.Context, name string, conflict error) string {
	id := "<host id>"
	if hosts, err := r.client.ListHosts(ctx, ""); err == nil {
		for _, h := range hosts {
			if h.Name == name {
				id = h.ID
				break
			}
		}
	}
	return fmt.Sprintf("The API refused to add the host: %s\n\nHost names are unique in an organization. To manage the existing host with this resource, import it: "+
		"terraform import <address> %s\n\nAn imported host has no token in the state; see the resource documentation.", apiMessage(conflict), id)
}

func (r *hostResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state hostModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	host, err := r.client.GetHost(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // removed outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read host "+state.ID.ValueString(), err)
		return
	}
	refreshed := hostFromAPI(state, host)
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

// Update is reached only for a change of rotation_triggers: every other
// attribute replaces the host.
func (r *hostResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state hostModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	next := plan
	if !plan.RotationTriggers.Equal(state.RotationTriggers) {
		rotated, err := r.client.RotateHostToken(ctx, state.ID.ValueString())
		if err != nil {
			addAPIError(&resp.Diagnostics, "rotate the token of host "+state.ID.ValueString(), err)
			return
		}
		next.Token = types.StringPointerValue(rotated.Token)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *hostResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state hostModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteHost(ctx, state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, "remove host "+state.ID.ValueString(), err)
	}
}

// hostFromAPI maps an API host to the model. prior supplies what the API
// does not return: the token and the rotation triggers. Both are null for
// an imported host.
func hostFromAPI(prior hostModel, h *client.Host) hostModel {
	return hostModel{
		ID:               types.StringValue(h.ID),
		Name:             types.StringValue(h.Name),
		Description:      types.StringPointerValue(h.Description),
		RotationTriggers: prior.RotationTriggers,
		Token:            prior.Token,
		MonitorID:        types.StringPointerValue(h.MonitorID),
		CreatedAt:        instantFromAPI(&h.CreatedAt, prior.CreatedAt),
	}
}

// hostApplied is the state after a create: the plan, with what only the
// server knows filled in.
func hostApplied(plan hostModel, h *client.Host, token types.String) hostModel {
	stored := hostFromAPI(plan, h)
	state := plan
	state.ID = stored.ID
	state.Token = token
	state.MonitorID = stored.MonitorID
	state.CreatedAt = stored.CreatedAt
	return state
}

// hostMismatches compares what the configuration set with what the API
// stored.
func hostMismatches(plan hostModel, h *client.Host) []string {
	stored := hostFromAPI(plan, h)
	var out mismatchList
	out.check("name", plan.Name, stored.Name)
	out.check("description", plan.Description, stored.Description)
	return out
}
