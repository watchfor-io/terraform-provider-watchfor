package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

// Resource identity (Terraform 1.12 and later, OpenTofu 1.12 and later).
//
// Every resource has an identity: the organization and the parts of its
// import ID, as typed values. Terraform stores it next to the state, imports
// by it (`import { identity = { … } }`), and `terraform query` returns it for
// each object a list resource finds.
//
// The identity is a function of the state: the attributes the import ID is
// made of. So it is not set by each resource, which could forget a code path,
// but by identifiedResource, which wraps every resource (see resources()) and
// derives the identity from whatever state the resource wrote. Import by
// identity is turned into the import ID and handed to the resource's own
// ImportState, so there is one place that validates IDs.

// identityAttrOrganization is the identity attribute every resource has.
const identityAttrOrganization = "organization_id"

// identityPart is one part of an import ID: a state attribute of the same
// name, a string (UUID, name) or a whole number (channel, schedule, policy).
type identityPart struct {
	name    string
	integer bool
	doc     string
}

// identitySpec describes the identity of a resource.
type identitySpec struct {
	// parts are the parts of the import ID in order, joined by "/".
	parts []identityPart
	// fixedImportID is the import ID of a resource there is one of per
	// organization (no parts), such as "default".
	fixedImportID string
}

func idPart(name, doc string) identityPart { return identityPart{name: name, doc: doc} }
func integerIDPart(name, doc string) identityPart {
	return identityPart{name: name, integer: true, doc: doc}
}

// byID is the identity of an object with a UUID.
func byID(object string) identitySpec {
	return identitySpec{parts: []identityPart{idPart("id", "ID of the "+object+" (UUID).")}}
}

// byIntegerID is the identity of an object with a numeric ID.
func byIntegerID(object string) identitySpec {
	return identitySpec{parts: []identityPart{integerIDPart("id", "ID of the "+object+".")}}
}

// schema is the identity schema. The organization is optional for import
// (left out, it is the provider's), except for a setting there is one of per
// organization, whose whole identity it is.
func (s identitySpec) schema() identityschema.Schema {
	org := identityschema.StringAttribute{
		RequiredForImport: true,
		Description: "ID of the organization (UUID). There is one of this object per organization. " +
			"An import with an organization other than the provider's is refused.",
	}
	if len(s.parts) > 0 {
		org = identityschema.StringAttribute{
			OptionalForImport: true,
			Description: "ID of the organization the object belongs to (UUID). Left out on import, the provider's organization; " +
				"an import with another organization is refused.",
		}
	}
	attrs := map[string]identityschema.Attribute{identityAttrOrganization: org}
	for _, p := range s.parts {
		if p.integer {
			attrs[p.name] = identityschema.Int64Attribute{RequiredForImport: true, Description: p.doc}
		} else {
			attrs[p.name] = identityschema.StringAttribute{RequiredForImport: true, Description: p.doc}
		}
	}
	return identityschema.Schema{Attributes: attrs}
}

// fromState sets the identity from the ID attributes of a state. It does
// nothing when the state is gone (the object was deleted) or an ID attribute
// is not known yet.
func (s identitySpec) fromState(ctx context.Context, org string, state tfsdk.State, identity *tfsdk.ResourceIdentity) diag.Diagnostics {
	var diags diag.Diagnostics
	if identity == nil || state.Raw.IsNull() || !state.Raw.IsKnown() || org == "" {
		return diags
	}
	values := make([]any, 0, len(s.parts))
	for _, p := range s.parts {
		if p.integer {
			var v types.Int64
			diags.Append(state.GetAttribute(ctx, path.Root(p.name), &v)...)
			if diags.HasError() || v.IsNull() || v.IsUnknown() {
				return diags
			}
			values = append(values, v)
		} else {
			var v types.String
			diags.Append(state.GetAttribute(ctx, path.Root(p.name), &v)...)
			if diags.HasError() || v.IsNull() || v.IsUnknown() {
				return diags
			}
			values = append(values, v)
		}
	}
	diags.Append(s.fromValues(ctx, org, values, identity)...)
	return diags
}

// fromValues sets the identity from known values of the parts, in order.
func (s identitySpec) fromValues(ctx context.Context, org string, values []any, identity *tfsdk.ResourceIdentity) diag.Diagnostics {
	var diags diag.Diagnostics
	diags.Append(identity.SetAttribute(ctx, path.Root(identityAttrOrganization), org)...)
	for i, p := range s.parts {
		diags.Append(identity.SetAttribute(ctx, path.Root(p.name), values[i])...)
	}
	return diags
}

// importID turns an identity given to `import { identity = … }` into the
// import ID the resource's ImportState understands.
func (s identitySpec) importID(ctx context.Context, org string, identity *tfsdk.ResourceIdentity) (string, diag.Diagnostics) {
	var diags diag.Diagnostics
	var orgValue types.String
	diags.Append(identity.GetAttribute(ctx, path.Root(identityAttrOrganization), &orgValue)...)
	if diags.HasError() {
		return "", diags
	}
	if known(orgValue) && orgValue.ValueString() != "" && !strings.EqualFold(orgValue.ValueString(), org) {
		diags.AddAttributeError(path.Root(identityAttrOrganization), "Object of another organization",
			fmt.Sprintf("The identity names organization %s, but the provider manages organization %s (the organization of its API key, or `organization_id`). "+
				"Import the object with a provider configured for its organization.", orgValue.ValueString(), org))
		return "", diags
	}
	if len(s.parts) == 0 {
		return s.fixedImportID, diags
	}
	ids := make([]string, 0, len(s.parts))
	for _, p := range s.parts {
		if p.integer {
			var v types.Int64
			diags.Append(identity.GetAttribute(ctx, path.Root(p.name), &v)...)
			if diags.HasError() {
				return "", diags
			}
			if !known(v) {
				diags.AddAttributeError(path.Root(p.name), "Missing identity attribute", "`"+p.name+"` is required to import by identity.")
				return "", diags
			}
			ids = append(ids, strconv.FormatInt(v.ValueInt64(), 10))
		} else {
			var v types.String
			diags.Append(identity.GetAttribute(ctx, path.Root(p.name), &v)...)
			if diags.HasError() {
				return "", diags
			}
			if !known(v) || v.ValueString() == "" {
				diags.AddAttributeError(path.Root(p.name), "Missing identity attribute", "`"+p.name+"` is required to import by identity.")
				return "", diags
			}
			ids = append(ids, v.ValueString())
		}
	}
	return strings.Join(ids, "/"), diags
}

var (
	_ resource.Resource                   = (*identifiedResource)(nil)
	_ resource.ResourceWithConfigure      = (*identifiedResource)(nil)
	_ resource.ResourceWithImportState    = (*identifiedResource)(nil)
	_ resource.ResourceWithIdentity       = (*identifiedResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*identifiedResource)(nil)
	_ resource.ResourceWithValidateConfig = (*identifiedResource)(nil)
)

// identifiedResource adds an identity to a resource. Everything else is the
// resource's own: the wrapper forwards every call and, after a create, read
// or update, derives the identity from the state the resource wrote.
//
// It implements ModifyPlan and ValidateConfig for every resource and
// forwards them where the resource has them; for a resource without them
// they do nothing, which is what the framework does when they are absent.
type identifiedResource struct {
	inner  resource.Resource
	spec   identitySpec
	org    string
	client *client.Client
}

// identified returns a constructor of the resource with an identity.
func identified(newResource func() resource.Resource, spec identitySpec) func() resource.Resource {
	return func() resource.Resource { return &identifiedResource{inner: newResource(), spec: spec} }
}

func (r *identifiedResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	r.inner.Metadata(ctx, req, resp)
}

func (r *identifiedResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	r.inner.Schema(ctx, req, resp)
}

func (r *identifiedResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = r.spec.schema()
}

func (r *identifiedResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c, ok := r.inner.(resource.ResourceWithConfigure); ok {
		c.Configure(ctx, req, resp)
	}
	if data, ok := req.ProviderData.(*providerData); ok && data != nil {
		r.client = data.client
		if data.identity != nil && data.identity.Organization != nil {
			r.org = data.identity.Organization.ID
		}
	}
}

func (r *identifiedResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.inner.Create(ctx, req, resp)
	resp.Diagnostics.Append(r.spec.fromState(ctx, r.org, resp.State, resp.Identity)...)
}

func (r *identifiedResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	r.inner.Read(ctx, req, resp)
	state := resp.State
	if state.Raw.IsNull() {
		// The object is gone and the resource removed itself from the state.
		// The framework (1.19) still requires an identity after every read
		// without errors. Terraform 1.12+ sends the stored one, which stays;
		// Terraform 1.11, and a state written before identities existed, send
		// none: give the identity of the object that was there.
		state = tfsdk.State{Schema: req.State.Schema, Raw: req.State.Raw}
	}
	resp.Diagnostics.Append(r.spec.fromState(ctx, r.org, state, resp.Identity)...)
}

func (r *identifiedResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.inner.Update(ctx, req, resp)
	resp.Diagnostics.Append(r.spec.fromState(ctx, r.org, resp.State, resp.Identity)...)
}

func (r *identifiedResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	r.inner.Delete(ctx, req, resp)
}

// ImportState imports by ID as the resource always did; an import by
// identity is turned into the same ID first.
func (r *identifiedResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importer, ok := r.inner.(resource.ResourceWithImportState)
	if !ok {
		resp.Diagnostics.AddError("Import not supported", "This resource cannot be imported. This is a bug in the provider; please report it.")
		return
	}
	if req.ID == "" && req.Identity != nil && !req.Identity.Raw.IsNull() {
		id, diags := r.spec.importID(ctx, r.org, req.Identity)
		resp.Diagnostics.Append(diags...)
		if diags.HasError() {
			return
		}
		req.ID = id
	}
	importer.ImportState(ctx, req, resp)
}

func (r *identifiedResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if m, ok := r.inner.(resource.ResourceWithModifyPlan); ok {
		m.ModifyPlan(ctx, req, resp)
	}
}

func (r *identifiedResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	if v, ok := r.inner.(resource.ResourceWithValidateConfig); ok {
		v.ValidateConfig(ctx, req, resp)
	}
}
