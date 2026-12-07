package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/client"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// uuidValidator checks that a string is a UUID, the form of every WatchFor
// object id.
type uuidValidator struct{}

func (uuidValidator) Description(context.Context) string         { return "must be a UUID" }
func (uuidValidator) MarkdownDescription(context.Context) string { return "must be a UUID" }

func (uuidValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !uuidPattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid ID", "The value must be a UUID such as 0b0f4a52-4a4c-4d54-9f43-3f0c2f0e7a11, got: "+req.ConfigValue.ValueString())
	}
}

// baseURLValidator applies the client's rules for the API URL: https, or
// http for localhost only.
type baseURLValidator struct{}

func (baseURLValidator) Description(context.Context) string {
	return "must be an https URL (http is accepted for localhost)"
}

func (v baseURLValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (baseURLValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := client.ParseBaseURL(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid WatchFor API URL", "The "+err.Error()+".")
	}
}

// requiredInBlock makes one argument of a single nested block required.
// `Required` on the attribute cannot do it: the framework then asks for the
// argument also when the block is absent. The attribute is Optional in the
// schema, and its description starts with "Required.".
type requiredInBlock struct {
	argument string
}

func (v requiredInBlock) Description(context.Context) string {
	return "the argument " + v.argument + " is required in this block"
}

func (v requiredInBlock) MarkdownDescription(context.Context) string {
	return "the argument `" + v.argument + "` is required in this block"
}

func (v requiredInBlock) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return // no block
	}
	if value, ok := req.ConfigValue.Attributes()[v.argument]; ok && value.IsNull() {
		resp.Diagnostics.AddAttributeError(req.Path, "Missing required argument",
			fmt.Sprintf("The argument %q is required in a %s block, but no definition was found.", v.argument, req.Path.String()))
	}
}
