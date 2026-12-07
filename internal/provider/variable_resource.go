package provider

import (
	"context"
	"fmt"
	"regexp"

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
	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
)

var (
	_ resource.Resource                   = (*variableResource)(nil)
	_ resource.ResourceWithConfigure      = (*variableResource)(nil)
	_ resource.ResourceWithImportState    = (*variableResource)(nil)
	_ resource.ResourceWithValidateConfig = (*variableResource)(nil)
)

// variableNamePattern is the API's rule for a variable name: the shell
// convention, so that a script reads the same name locally.
var variableNamePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

const variableValueMax = 4096

type variableResource struct {
	client *client.Client
}

func newVariableResource() resource.Resource {
	return &variableResource{}
}

type variableModel struct {
	Name           types.String `tfsdk:"name"`
	Secret         types.Bool   `tfsdk:"secret"`
	Value          types.String `tfsdk:"value"`
	ValueWO        types.String `tfsdk:"value_wo"`
	ValueWOVersion types.Int64  `tfsdk:"value_wo_version"`
}

func (r *variableResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_variable"
}

func (r *variableResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"name": schema.StringAttribute{
			Required: true,
			MarkdownDescription: "Name of the variable: capital letters, digits and `_`, starting with a letter, at most 64 characters (`LOGIN_EMAIL`). " +
				"Names the browser runtime uses are refused by the API (`PATH`, `CI`, `NODE_*`, `PLAYWRIGHT_*`, `PW_*`, `WF_*`, proxy variables). " +
				"The name is the identity of the variable: changing it replaces the resource.",
			Validators: []validator.String{
				stringvalidator.RegexMatches(variableNamePattern, "must be capital letters, digits and _, starting with a letter, at most 64 characters"),
			},
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"secret": schema.BoolAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Whether the variable is a secret: stored encrypted, never returned by the API, and masked in logs, errors, traces and screenshots of checks. " +
				"Left out, a new variable is a plain variable. Changing it keeps the variable and sends the value again.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
	}
	// The write-only pair is the provider's usual one. `value` is not the
	// helper's: for a plain variable it is an ordinary attribute that the
	// API returns, so the advice to prefer `value_wo` would be wrong there
	// (ValidateConfig gives it for secrets).
	for name, attr := range secret.Attributes(nil, "value", "The value of a secret, 1–4096 characters.") {
		if name != "value" {
			attrs[name] = attr
		}
	}
	attrs["value"] = schema.StringAttribute{
		Optional:  true,
		Sensitive: true,
		MarkdownDescription: "The value, 1–4096 characters; it cannot be blank. Exactly one of `value` and `value_wo` must be set.\n\n" +
			"For a plain variable this is the attribute to use: the API returns the value, so a change made outside Terraform is detected. " +
			"It is marked sensitive because variables often hold account names and URLs with tokens; wrap a reference in `nonsensitive()` to show it.\n\n" +
			"For a secret (`secret = true`) the value is stored in the Terraform state and is never read back, so a change made outside Terraform is not detected. " +
			"Use `value_wo` to keep it out of the state.",
		Validators: []validator.String{
			stringvalidator.LengthBetween(1, variableValueMax),
			stringvalidator.ConflictsWith(path.MatchRoot(secret.WriteOnlyName("value"))),
		},
	}

	resp.Schema = schema.Schema{
		MarkdownDescription: "An organization variable or secret. Checks read it by name: browser checks as `process.env.NAME`, " +
			"HTTP, API and MCP monitors as `{{NAME}}` in the URL, headers and body.\n\n" +
			"A plain variable has a readable `value`. A secret (`secret = true`) is write-only on the server; give it with `value_wo` and `value_wo_version` " +
			"so that it is not stored in the Terraform state either. See [State and secrets](../guides/state-and-secrets.md).\n\n" +
			"Changing or deleting a variable takes effect from the next run of the checks that read it. A check that reads a deleted variable gets nothing for it.\n\n" +
			"## Limits of the API\n\n" +
			"- The API creates a variable and replaces its value with the same request. So that an apply never overwrites a variable Terraform does not manage, " +
			"the provider reads the list first and refuses to create a name that exists; import it instead. Two applies that create the same name at the same moment are not told apart.\n" +
			"- The API has no request for one variable. Every refresh reads the whole list, once per Terraform command.\n" +
			"- After a secret is imported, its value is not in the state: the first apply sends it again.",
		Attributes: attrs,
	}
}

func (r *variableResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

// ImportState imports a variable by its name.
func (r *variableResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !variableNamePattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "A variable is imported by its name, e.g. LOGIN_EMAIL. Got: "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
}

func (r *variableResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config variableModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Value.IsNull() && config.ValueWO.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("value"), "The variable has no value",
			"Set `value`, or for a secret `value_wo` together with `value_wo_version`.")
		return
	}
	if config.Secret.IsUnknown() {
		return
	}
	isSecret := config.Secret.ValueBool() // false when left out
	if !isSecret && !config.ValueWO.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root(secret.WriteOnlyName("value")), "`value_wo` is for secrets",
			"The API returns the value of a plain variable, so there is nothing to keep out of the state. Set `secret = true`, or use `value`.")
	}
	if isSecret && !config.Value.IsNull() && req.ClientCapabilities.WriteOnlyAttributesAllowed {
		resp.Diagnostics.AddAttributeWarning(path.Root("value"), "Available Write-only Attribute Alternative",
			"The value of this secret is stored in the Terraform state. Use `value_wo` with `value_wo_version` to keep it out.")
	}
}

func (r *variableResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config variableModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()

	// PUT creates or replaces. A create must not replace.
	existing, err := r.client.ListVariables(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list the variables", err)
		return
	}
	for _, v := range existing {
		if v.Name == name {
			kind := "variable"
			if v.Secret {
				kind = "secret"
			}
			resp.Diagnostics.AddAttributeError(path.Root("name"), "The variable exists", fmt.Sprintf(
				"The organization already has a %s named %s. Creating it here would overwrite its value. "+
					"To manage it with this resource, import it: terraform import <address> %s", kind, name, name))
			return
		}
	}

	body, ok := variablePut(variableModel{}, plan, config, &resp.Diagnostics)
	if !ok {
		return
	}
	stored, err := r.client.PutVariable(ctx, name, body)
	if err != nil {
		addAPIError(&resp.Diagnostics, "create variable "+name, err)
		return
	}
	if problems := variableMismatches(plan, stored); len(problems) > 0 {
		// Rule 3: do not keep an object that differs from the configuration.
		if err := r.client.DeleteVariable(ctx, name); err != nil {
			state := variableApplied(plan, stored)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			addAPIError(&resp.Diagnostics, "remove the variable that was created with different values", err)
		}
		resp.Diagnostics.AddError("The API did not store the variable as configured", storedDifferently(problems, "The variable was not created."))
		return
	}
	state := variableApplied(plan, stored)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *variableResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state variableModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	stored, err := r.client.GetVariable(ctx, state.Name.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read variable "+state.Name.ValueString(), err)
		return
	}
	// After an import only the name is in state.
	refreshed := variableFromAPI(state, stored, state.Secret.IsNull())
	resp.Diagnostics.Append(resp.State.Set(ctx, &refreshed)...)
}

func (r *variableResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config variableModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()
	body, ok := variablePut(state, plan, config, &resp.Diagnostics)
	if !ok {
		return
	}
	stored, err := r.client.PutVariable(ctx, name, body)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update variable "+name, err)
		return
	}
	if problems := variableMismatches(plan, stored); len(problems) > 0 {
		actual := variableFromAPI(plan, stored, false)
		resp.Diagnostics.Append(resp.State.Set(ctx, &actual)...)
		resp.Diagnostics.AddError("The API did not store the variable as configured",
			storedDifferently(problems, "The update was applied with the stored values shown above."))
		return
	}
	next := variableApplied(plan, stored)
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *variableResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state variableModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteVariable(ctx, state.Name.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, "delete variable "+state.Name.ValueString(), err)
	}
}

// variablePut builds the PUT body that takes a variable from prior (the
// zero model for a create) to plan. The write-only value exists only in
// config.
func variablePut(prior, plan, config variableModel, diags *diag.Diagnostics) (client.VariablePut, bool) {
	var body client.VariablePut
	if known(plan.Secret) {
		body.Secret = plan.Secret.ValueBoolPointer()
	}
	// The API wants the value again whenever a variable changes between
	// plain and secret.
	kindChanges := known(prior.Secret) && known(plan.Secret) && !plan.Secret.Equal(prior.Secret)
	action, value := secret.Decide(secret.Input{
		PriorPlain:   prior.Value,
		PriorVersion: prior.ValueWOVersion,
		PlanPlain:    plan.Value,
		PlanVersion:  plan.ValueWOVersion,
		ConfigWO:     config.ValueWO,
	}, kindChanges)
	switch action {
	case secret.Set:
		body.Value = &value
	case secret.Keep:
		// Nothing about the value changed. A secret keeps its stored value
		// when none is sent; a plain variable must always come with one.
		if known(plan.Value) && !plan.Secret.ValueBool() {
			body.Value = plan.Value.ValueStringPointer()
		}
	case secret.Remove:
		// ValidateConfig requires a value; this is reached only when the
		// value is unknown until apply and then turns out to be null.
		diags.AddError("The variable has no value", "Neither `value` nor `value_wo` has a value. A variable cannot exist without one.")
		return body, false
	}
	return body, true
}

// variableFromAPI maps an API variable to the model. prior supplies what
// the API does not return: the value of a secret and the version of the
// write-only value.
func variableFromAPI(prior variableModel, v *client.Variable, importing bool) variableModel {
	out := variableModel{
		Name:           types.StringValue(v.Name),
		Secret:         types.BoolValue(v.Secret),
		Value:          types.StringNull(),
		ValueWO:        types.StringNull(), // write-only: never in state
		ValueWOVersion: types.Int64Null(),
	}
	if !importing {
		out.ValueWOVersion = prior.ValueWOVersion
	}
	switch {
	case v.Secret:
		// Never returned: keep what the configuration gave.
		if !importing {
			out.Value = prior.Value
		}
	case importing || !prior.Value.IsNull():
		out.Value = types.StringPointerValue(v.Value)
	}
	return out
}

// variableApplied is the state after a write: the plan, with the kind the
// server chose when the configuration left it out.
func variableApplied(plan variableModel, v *client.Variable) variableModel {
	state := plan
	state.ValueWO = types.StringNull()
	if plan.Secret.IsUnknown() {
		state.Secret = types.BoolValue(v.Secret)
	}
	return state
}

// variableMismatches compares what the configuration set with what the API
// stored. The value of a secret cannot be compared.
func variableMismatches(plan variableModel, v *client.Variable) []string {
	var out mismatchList
	out.check("name", plan.Name, types.StringValue(v.Name))
	out.check("secret", plan.Secret, types.BoolValue(v.Secret))
	if !v.Secret && known(plan.Value) && (v.Value == nil || *v.Value != plan.Value.ValueString()) {
		// Sensitive: say that it differs, not what either side is.
		out = append(out, "value: the API stored a value that differs from the configured one")
	}
	return out
}
