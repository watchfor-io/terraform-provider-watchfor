// Package secret is the one way this provider models a credential the API
// accepts but never returns (a monitor password, a status page password, the
// value of a secret variable).
//
// A secret named `password` is three attributes:
//
//   - `password_wo` — write-only (Terraform 1.11+, OpenTofu 1.11+): sent to
//     the API, never stored in the plan or the state;
//   - `password_wo_version` — a number kept in state; changing it is what
//     tells Terraform to send `password_wo` again, because a write-only
//     value cannot be compared with anything;
//   - `password` — sensitive and stored in state, for Terraform versions
//     without write-only attributes.
//
// At most one of `password` and `password_wo` may be set. The value is never
// read back: the API returns a mask for it.
package secret

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Mask is what the API returns in place of a stored credential of a
// monitor. Sending it back means "keep the stored value".
const Mask = "[redacted]"

// ChannelMask is the same for notification channels.
const ChannelMask = "__redacted__"

// IsMask reports whether a value read from the API is a mask, not a value.
func IsMask(s string) bool {
	return s == Mask || s == ChannelMask
}

const (
	writeOnlySuffix = "_wo"
	versionSuffix   = "_wo_version"
)

// WriteOnlyName returns the name of the write-only attribute of a secret.
func WriteOnlyName(name string) string { return name + writeOnlySuffix }

// VersionName returns the name of the version attribute of a secret.
func VersionName(name string) string { return name + versionSuffix }

// Attributes returns the three attributes of an optional secret. They are
// siblings: add them to the same attribute map. parent names the single
// nested attributes that map sits in, outermost first; it is empty for the
// resource root. description says what the secret is, as a sentence.
func Attributes(parent []string, name, description string) map[string]schema.Attribute {
	wo, version := WriteOnlyName(name), VersionName(name)
	// Absolute expressions: PreferWriteOnlyAttribute does not resolve a
	// relative one against the attribute it is attached to.
	sibling := func(attr string) path.Expression {
		if len(parent) == 0 {
			return path.MatchRoot(attr)
		}
		expr := path.MatchRoot(parent[0])
		for _, p := range parent[1:] {
			expr = expr.AtName(p)
		}
		return expr.AtName(attr)
	}
	return map[string]schema.Attribute{
		name: schema.StringAttribute{
			Optional:  true,
			Sensitive: true,
			MarkdownDescription: description + " The API never returns it, so a change made outside Terraform is not detected. " +
				"The value is stored in the Terraform state; with Terraform 1.11 or later use `" + wo + "` instead. Conflicts with `" + wo + "`.",
			Validators: []validator.String{
				stringvalidator.LengthAtLeast(1),
				stringvalidator.ConflictsWith(sibling(wo)),
				onlyWhenSet{stringvalidator.PreferWriteOnlyAttribute(sibling(wo))},
			},
		},
		wo: schema.StringAttribute{
			Optional:  true,
			Sensitive: true,
			WriteOnly: true,
			MarkdownDescription: description + " Write-only: sent to the API and never stored in the plan or the state " +
				"(needs Terraform 1.11 or later). It is sent when the resource is created, when `" + version + "` changes, " +
				"and again whenever the API asks for the credential to be re-entered. Requires `" + version + "`.",
			Validators: []validator.String{
				stringvalidator.LengthAtLeast(1),
				stringvalidator.AlsoRequires(sibling(version)),
			},
		},
		version: schema.Int64Attribute{
			Optional: true,
			MarkdownDescription: "Change this number to send `" + wo + "` again, for example after rotating the credential. " +
				"The number itself has no meaning. Requires `" + wo + "`.",
			Validators: []validator.Int64{
				int64validator.AlsoRequires(sibling(wo)),
			},
		},
	}
}

// Twin returns the attributes of a string that is usually not a credential
// but sometimes is: an HTTP header value, gRPC metadata. Three siblings, as
// for a secret, with one difference: `name` is not sensitive and is read
// back like any value, because most values are not credentials (an Accept
// header) and Terraform writes a sensitive value as `null` into the
// configuration it generates on import, which would leave every imported
// header without its value. `name_wo` keeps a value that is a credential
// out of the plan and the state. Exactly one of `name` and `name_wo` is set.
//
// The attributes are for a nested object: the sibling paths are relative.
// plain are the validators of the value itself.
func Twin(name, description string, plain []validator.String) map[string]schema.Attribute {
	wo, version := WriteOnlyName(name), VersionName(name)
	sibling := func(attr string) path.Expression { return path.MatchRelative().AtParent().AtName(attr) }
	return map[string]schema.Attribute{
		name: schema.StringAttribute{
			Optional: true,
			MarkdownDescription: description + " Stored in the Terraform state and shown in plans. For a credential use `" + wo +
				"` instead, which is neither (Terraform 1.11 or later). Exactly one of `" + name + "` and `" + wo + "` must be set.",
			Validators: append(append([]validator.String{}, plain...), stringvalidator.ExactlyOneOf(sibling(wo))),
		},
		wo: schema.StringAttribute{
			Optional:  true,
			Sensitive: true,
			WriteOnly: true,
			MarkdownDescription: "The value as a write-only argument, for a credential: sent to the API and never stored in the plan or the state " +
				"(needs Terraform 1.11 or later). It is sent when the list it is in is sent: on create, when `" + version + "` changes, " +
				"and whenever another entry of the list changes. Requires `" + version + "`.",
			Validators: []validator.String{stringvalidator.AlsoRequires(sibling(version))},
		},
		version: schema.Int64Attribute{
			Optional: true,
			MarkdownDescription: "Change this number to send `" + wo + "` again, for example after rotating the credential. " +
				"The number itself has no meaning. Requires `" + wo + "`.",
			Validators: []validator.Int64{int64validator.AlsoRequires(sibling(wo))},
		},
	}
}

// Input is what the three attributes of one secret hold where they can be
// read: the stored attribute and the version in prior state and in the plan,
// the write-only value in the configuration (the only place it exists).
// For a create, leave the Prior fields at their zero value.
type Input struct {
	PriorPlain   types.String
	PriorVersion types.Int64
	PlanPlain    types.String
	PlanVersion  types.Int64
	ConfigWO     types.String
}

// Action is what to do with a secret in a request.
type Action uint8

const (
	// Keep leaves the secret out of the request; the API keeps what it has.
	Keep Action = iota
	// Set sends the returned value.
	Set
	// Remove sends null, which deletes the stored credential.
	Remove
)

// Decide returns what a create or update request must do with the secret.
//
// resend forces a configured secret to be sent even though it did not
// change. Use it when the same request changes what the credential is used
// with (host, port, TLS mode, login): the API then refuses the request
// unless the credential comes with it.
func Decide(in Input, resend bool) (Action, string) {
	hadPlain := isSet(in.PriorPlain)
	hadWriteOnly := !in.PriorVersion.IsNull() && !in.PriorVersion.IsUnknown()

	switch {
	case isSet(in.PlanPlain):
		if !hadPlain || !in.PriorPlain.Equal(in.PlanPlain) || resend {
			return Set, in.PlanPlain.ValueString()
		}
		return Keep, ""
	case isSet(in.ConfigWO):
		if !hadWriteOnly || !in.PriorVersion.Equal(in.PlanVersion) || resend {
			return Set, in.ConfigWO.ValueString()
		}
		return Keep, ""
	case hadPlain || hadWriteOnly:
		return Remove, ""
	default:
		return Keep, ""
	}
}

func isSet(v types.String) bool {
	return !v.IsNull() && !v.IsUnknown()
}

// onlyWhenSet runs a string validator only for a value that is set.
//
// stringvalidator.PreferWriteOnlyAttribute matches its path expressions
// against the whole configuration before it looks at the value, so it costs
// two walks of the configuration for every secret attribute of every typed
// block of every monitor, set or not (its siblings ConflictsWith and
// AlsoRequires return at once for a null value). In a plan of thousands of
// monitors it was a large share of the provider's CPU. A null or unknown
// value can never draw its warning, so skipping it changes no result.
type onlyWhenSet struct{ validator.String }

func (v onlyWhenSet) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	v.String.ValidateString(ctx, req, resp)
}
