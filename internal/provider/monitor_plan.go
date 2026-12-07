package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
)

// ValidateConfig checks config_json: it may hold only keys that have no
// attribute. Everything else is in the schema. Only config_json is read, not
// the whole configuration: this runs for every monitor on every plan.
func (r *monitorResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var raw jsontypes.Normalized
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("config_json"), &raw)...)
	if resp.Diagnostics.HasError() || !known(raw) {
		return
	}
	extra, err := parseJSONObject(raw.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("config_json"), "Invalid config_json", err.Error())
		return
	}
	for _, key := range sortedKeys(extra) {
		if attr, ok := alertingArguments[key]; ok {
			resp.Diagnostics.AddAttributeError(path.Root("config_json"), "config_json key has an attribute",
				fmt.Sprintf("%q is the `%s` attribute of the monitor; set it there.", key, attr))
			continue
		}
		for _, f := range r.spec.settings.Fields {
			if f.Key == key || f.Attr == key {
				resp.Diagnostics.AddAttributeError(path.Root("config_json"), "config_json key has an attribute",
					fmt.Sprintf("%q is the `settings.%s` attribute; set it there. `config_json` is only for keys this provider version has no attribute for.", key, f.Attr))
			}
		}
	}
}

// ModifyPlan warns when a monitor whose settings hold a credential gets a
// new target: the apply sends the credential to it. Every other planned
// value is settled by the schema's plan modifiers.
//
// It returns at once for a create, a destroy, a type without credentials
// and a plan without changes, and otherwise reads single attributes, not the
// whole plan: it runs for every monitor on every plan.
func (r *monitorResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !r.spec.secrets || !r.spec.target || req.Plan.Raw.IsNull() || req.State.Raw.IsNull() || req.Plan.Raw.Equal(req.State.Raw) {
		return
	}
	var planTarget, stateTarget types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("target"), &planTarget)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("target"), &stateTarget)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(planTarget) && !planTarget.Equal(stateTarget) && r.hasCredentials(ctx, req.Plan, &resp.Diagnostics) {
		resp.Diagnostics.AddAttributeWarning(path.Root("target"), "The monitor's credentials are sent to the new target",
			"The target changes, and the API never uses a stored credential for another address: the apply sends the monitor's credentials again, "+
				"with the new target. Check that the new target is meant to receive them.")
	}
}

// hasCredentials reports whether the monitor's settings in the plan hold a
// credential: a stored value, or a write-only one (its version is set).
func (r *monitorResource) hasCredentials(ctx context.Context, plan tfsdk.Plan, diags *diag.Diagnostics) bool {
	var obj types.Object
	diags.Append(plan.GetAttribute(ctx, path.Root("settings"), &obj)...)
	if obj.IsNull() || obj.IsUnknown() {
		return false
	}
	attrs := obj.Attributes()
	for _, f := range r.spec.settings.Fields {
		if !f.Secret {
			continue
		}
		for _, name := range []string{f.Attr, secret.VersionName(f.Attr)} {
			if v, ok := attrs[name]; ok && !v.IsNull() {
				return true
			}
		}
	}
	return false
}
