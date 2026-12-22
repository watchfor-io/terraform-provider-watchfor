package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// What the API accepts in a home's settings and alerting.
var (
	homeUrgencies      = []string{"critical", "warning", "digest"}
	homeGoneSeverities = []string{"critical", "warning", "digest", "off"}

	homeCheckKeyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,47}$`)
)

// quietTimeValidator checks a bound of a home's quiet window: a time of
// day, or an empty string for no window.
type quietTimeValidator struct{}

func (quietTimeValidator) Description(ctx context.Context) string {
	return clockTimeValidator{}.Description(ctx) + ", or an empty string"
}

func (v quietTimeValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (quietTimeValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.ValueString() == "" {
		return // null, unknown, or no window
	}
	clockTimeValidator{}.ValidateString(ctx, req, resp)
}

// notEmptyBlock refuses a block without an argument: it would manage
// nothing and look as if it did.
type notEmptyBlock struct{}

func (notEmptyBlock) Description(context.Context) string {
	return "at least one argument must be set in this block"
}

func (v notEmptyBlock) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (notEmptyBlock) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return // no block
	}
	for _, v := range req.ConfigValue.Attributes() {
		if !v.IsNull() {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Empty block",
		"The "+req.Path.String()+" block sets nothing, so it would change nothing. Set at least one argument, or remove the block.")
}
