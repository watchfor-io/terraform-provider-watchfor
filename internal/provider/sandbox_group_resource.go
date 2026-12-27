package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
)

var (
	_ resource.Resource                = (*sandboxGroupResource)(nil)
	_ resource.ResourceWithConfigure   = (*sandboxGroupResource)(nil)
	_ resource.ResourceWithImportState = (*sandboxGroupResource)(nil)
)

// sandboxProviders are the values the API takes for `provider`.
var sandboxProviders = []string{"e2b", "vercel", "modal", "daytona", "docker", "kubernetes", "other"}

type sandboxGroupResource struct {
	client *client.Client
}

func newSandboxGroupResource() resource.Resource {
	return &sandboxGroupResource{}
}

type sandboxGroupModel struct {
	ID              types.String      `tfsdk:"id"`
	Name            types.String      `tfsdk:"name"`
	SandboxProvider types.String      `tfsdk:"sandbox_provider"`
	Paused          types.Bool        `tfsdk:"paused"`
	MonitorID       types.String      `tfsdk:"monitor_id"`
	DashboardURL    types.String      `tfsdk:"dashboard_url"`
	CreatedAt       timetypes.RFC3339 `tfsdk:"created_at"`
}

func (r *sandboxGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sandbox_group"
}

func (r *sandboxGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	unchanged := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A group of sandboxes: one kind of work, such as \"Coding agents\", with its own keys and alert rules. " +
			"A sandbox is a machine that lives for minutes, at E2B, Vercel, Modal, Daytona, in Docker, Kubernetes or anywhere else. " +
			"The agent `sandhopper` in it reports to the group.\n\n" +
			"The sandboxes themselves are not resources: they appear in the group when they report and are never created here. " +
			"To let them report, the group needs a key: [`watchfor_sandbox_key`](sandbox_key.md). See the [Sandboxes](../guides/sandboxes.md) guide.\n\n" +
			"**Destroying a group deletes everything in it:** its keys, sandboxes, alert rules, incidents and history. Sandboxes that still run are refused from then on.\n\n" +
			"## The first key\n\n" +
			"WatchFor makes a key together with every group. The provider revokes that key right after it creates the group and never stores it, " +
			"so that the working keys of a new group are the `watchfor_sandbox_key` resources of the configuration and nothing else. " +
			"The Activity Log of the organization shows both. Keys of an imported group are left alone.\n\n" +
			"## Alert rules\n\n" +
			"A new group has four default rules, all warnings: *Out of Memory*, *Disk Almost Full*, *Forgotten Sandbox* and *Can't Reach an Address*. They notify the default contact group. " +
			"Rules of a group are [`watchfor_alert_rule`](alert_rule.md) resources with `monitor_id` set to the `monitor_id` of the group: " +
			"with `adopt_system_rule = true` for a default rule, without it for one of your own. The [Sandboxes](../guides/sandboxes.md#alert-rules) guide lists the metrics.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "ID of the group (UUID).",
				PlanModifiers:       unchanged,
			},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Name of the group, 1–80 characters on one line, without spaces at the ends. " +
					"Unique among the groups of the organization; letter case makes no difference there.",
				Validators: []validator.String{sandboxNameValidator{maxLength: 80}},
			},
			"sandbox_provider": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Where the sandboxes run: `" + strings.Join(sandboxProviders, "`, `") + "`. It is `provider` in the API, a name Terraform keeps for itself. " +
					"It only decides which setup code the dashboard shows; sandboxes of every provider can report to the group. Left out, a new group gets `other`. " +
					"The API cannot change it, so **changing it replaces the group and deletes its history**.",
				Validators:    []validator.String{stringvalidator.OneOf(sandboxProviders...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"paused": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether the group is paused: reports of its sandboxes are refused, nobody is alerted and its open incidents are closed. Its keys, rules and history stay. " +
					"Left out, a new group is not paused, and a group that is paused or resumed in the dashboard stays as it is.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"monitor_id": schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "ID that the alert rules and incidents of the group belong to: the `monitor_id` of a [`watchfor_alert_rule`](alert_rule.md). " +
					"The group is not listed among the monitors.",
				PlanModifiers: unchanged,
			},
			"dashboard_url": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Address of the group's page in the dashboard.",
				PlanModifiers:       unchanged,
			},
			"created_at": schema.StringAttribute{
				CustomType:          timetypes.RFC3339Type{},
				Computed:            true,
				MarkdownDescription: "When the group was created (RFC 3339).",
				PlanModifiers:       unchanged,
			},
		},
	}
}

func (r *sandboxGroupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *sandboxGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "A group of sandboxes is imported by its ID (a UUID). Got: "+req.ID)
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *sandboxGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sandboxGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := client.SandboxGroupCreate{Name: plan.Name.ValueString()}
	if known(plan.SandboxProvider) {
		body.Provider = plan.SandboxProvider.ValueStringPointer()
	}
	group, err := r.client.CreateSandboxGroup(ctx, body, client.NewIdempotencyKey())
	if err != nil {
		if client.IsConflict(err) {
			resp.Diagnostics.AddAttributeError(path.Root("name"), "A group of sandboxes with this name exists", r.conflictDetail(ctx, plan.Name.ValueString(), err))
			return
		}
		addAPIError(&resp.Diagnostics, "create the group of sandboxes", err)
		return
	}
	r.revokeFirstKey(ctx, group, &resp.Diagnostics)

	// The API creates every group running.
	if plan.Paused.ValueBool() {
		paused, err := r.client.UpdateSandboxGroup(ctx, group.ID, client.SandboxGroupUpdate{Paused: client.Value(true)})
		if err != nil {
			// It exists; keep it in state (tainted) rather than orphan it.
			partial := sandboxGroupFromAPI(plan, group)
			resp.Diagnostics.Append(resp.State.Set(ctx, &partial)...)
			addAPIError(&resp.Diagnostics, "pause the new group of sandboxes "+group.ID, err)
			return
		}
		group = paused
	}

	state := sandboxGroupApplied(plan, group)
	if problems := sandboxGroupMismatches(plan, group); len(problems) > 0 {
		// Rule 3: do not keep an object that differs from the configuration.
		outcome := "The group was not created."
		if err := r.client.DeleteSandboxGroup(ctx, group.ID); err != nil {
			outcome = "The group exists with the stored values shown above."
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the group of sandboxes that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the group of sandboxes as configured", storedDifferently(problems, outcome))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// revokeFirstKey revokes the key the API made together with the group. The
// provider does not store it, so nobody has it, and it would take one of
// the few places for keys. The group is complete without this: a failure is
// a warning.
func (r *sandboxGroupResource) revokeFirstKey(ctx context.Context, group *client.SandboxGroup, diags *diag.Diagnostics) {
	key := group.FirstKey
	if key == nil || key.ID == "" {
		return
	}
	if err := r.client.RevokeSandboxKey(ctx, group.ID, key.ID); err != nil {
		diags.AddWarning("The first key of the new group still works", fmt.Sprintf(
			"WatchFor makes a key together with every group. The provider could not revoke the one of group %s: %s\n\n"+
				"Nobody has this key, but it takes one of the places for working keys. Revoke %s (ID %s) on the Settings tab of the group in the dashboard.",
			group.ID, describeAPIError(err), quoted(key.Name), key.ID))
	}
}

// conflictDetail explains a 409 on create and, when the group can be found,
// gives the ID to import.
func (r *sandboxGroupResource) conflictDetail(ctx context.Context, name string, conflict error) string {
	id := "<group id>"
	if groups, err := r.client.ListSandboxGroups(ctx); err == nil {
		for _, g := range groups {
			if strings.EqualFold(g.Name, name) {
				id = g.ID
				break
			}
		}
	}
	return fmt.Sprintf("The API refused to create the group: %s\n\nNames of groups are unique in an organization, whatever their letter case. "+
		"To manage the existing group with this resource, import it: terraform import <address> %s", apiMessage(conflict), id)
}

func (r *sandboxGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sandboxGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	group, err := r.client.GetSandboxGroup(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read group of sandboxes "+state.ID.ValueString(), err)
		return
	}
	refreshed := sandboxGroupFromAPI(state, group)
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *sandboxGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, config sandboxGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Everything the configuration sets, changed or not: the API does
	// nothing for a value it has, and what somebody changed since the
	// refresh is put right too. `paused` that is left out is not sent.
	change := client.SandboxGroupUpdate{Name: client.Value(plan.Name.ValueString())}
	if known(config.Paused) {
		change.Paused = client.Value(plan.Paused.ValueBool())
	}
	id := plan.ID.ValueString()
	group, err := r.client.UpdateSandboxGroup(ctx, id, change)
	if err != nil {
		if client.IsConflict(err) {
			resp.Diagnostics.AddAttributeError(path.Root("name"), "A group of sandboxes with this name exists",
				"The API refused to rename the group: "+apiMessage(err)+"\n\nNames of groups are unique in an organization, whatever their letter case.")
			return
		}
		addAPIError(&resp.Diagnostics, "change group of sandboxes "+id, err)
		return
	}
	want := plan
	want.Paused = config.Paused
	if problems := sandboxGroupMismatches(want, group); len(problems) > 0 {
		stored := sandboxGroupFromAPI(plan, group)
		resp.Diagnostics.Append(resp.State.Set(ctx, &stored)...)
		resp.Diagnostics.AddError("The API did not store the group of sandboxes as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next := sandboxGroupApplied(plan, group)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *sandboxGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sandboxGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteSandboxGroup(ctx, state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, "delete group of sandboxes "+state.ID.ValueString(), err)
	}
}

// sandboxGroupFromAPI maps an API group to the model. prior supplies the
// spelling of the timestamp.
func sandboxGroupFromAPI(prior sandboxGroupModel, g *client.SandboxGroup) sandboxGroupModel {
	return sandboxGroupModel{
		ID:              types.StringValue(g.ID),
		Name:            types.StringValue(g.Name),
		SandboxProvider: types.StringPointerValue(g.Provider),
		Paused:          types.BoolValue(g.Paused),
		MonitorID:       types.StringValue(g.MonitorID),
		DashboardURL:    types.StringValue(g.DashboardURL),
		CreatedAt:       instantFromAPI(&g.CreatedAt, prior.CreatedAt),
	}
}

// sandboxGroupApplied is the state after a write: the plan, with what the
// configuration left to the server filled in.
func sandboxGroupApplied(plan sandboxGroupModel, g *client.SandboxGroup) sandboxGroupModel {
	stored := sandboxGroupFromAPI(plan, g)
	fillUnknown(&plan.ID, stored.ID)
	fillUnknown(&plan.SandboxProvider, stored.SandboxProvider)
	fillUnknown(&plan.Paused, stored.Paused)
	fillUnknown(&plan.MonitorID, stored.MonitorID)
	fillUnknown(&plan.DashboardURL, stored.DashboardURL)
	fillUnknown(&plan.CreatedAt, stored.CreatedAt)
	return plan
}

// sandboxGroupMismatches compares what the configuration set with what the
// API stored.
func sandboxGroupMismatches(want sandboxGroupModel, g *client.SandboxGroup) []string {
	stored := sandboxGroupFromAPI(want, g)
	var out mismatchList
	out.check("name", want.Name, stored.Name)
	out.check("sandbox_provider", want.SandboxProvider, stored.SandboxProvider)
	out.check("paused", want.Paused, stored.Paused)
	return out
}
