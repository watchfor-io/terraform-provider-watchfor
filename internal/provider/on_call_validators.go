package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/tz"
)

// timeZoneValidator checks that a string is the name of an IANA time zone
// in its exact spelling, which is what the on-call API takes: it refuses
// "america/new_york" and a fixed offset such as "+02:00".
type timeZoneValidator struct{}

func (timeZoneValidator) Description(context.Context) string {
	return "must be an IANA time zone name in its exact spelling, such as Europe/Vilnius"
}

func (v timeZoneValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (timeZoneValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	name := req.ConfigValue.ValueString()
	switch result, canonical := tz.Lookup(name); result {
	case tz.Exact:
	case tz.WrongCase:
		resp.Diagnostics.AddAttributeError(req.Path, "Time zone in the wrong letter case",
			fmt.Sprintf("Time zone names are case-sensitive: use %q, not %q.", canonical, name))
	default:
		detail := fmt.Sprintf("%q is not the name of a time zone. Use an IANA name such as \"Europe/Vilnius\", \"America/New_York\" or \"UTC\"; "+
			"a fixed offset such as \"+02:00\" is not accepted.", name)
		if canonical != "" {
			detail += fmt.Sprintf(" Did you mean %q?", canonical)
		}
		resp.Diagnostics.AddAttributeError(req.Path, "Unknown time zone", detail+" (Checked against "+tz.Source()+".)")
	}
}

var clockTimePattern = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// clockTimeValidator checks that a string is a time of day as HH:MM (24 h).
type clockTimeValidator struct{}

func (clockTimeValidator) Description(context.Context) string {
	return "must be a time of day as HH:MM (24 h), such as 09:00"
}

func (v clockTimeValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (clockTimeValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if v := req.ConfigValue.ValueString(); !clockTimePattern.MatchString(v) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid time of day",
			fmt.Sprintf("The value must be HH:MM in 24-hour form, with both digits of the hour (\"09:00\", \"18:30\"), got: %q", v))
	}
}

// calendarDateValidator checks that a string is a date that exists, as
// YYYY-MM-DD.
type calendarDateValidator struct{}

func (calendarDateValidator) Description(context.Context) string {
	return "must be a calendar date as YYYY-MM-DD"
}

func (v calendarDateValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (calendarDateValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	v := req.ConfigValue.ValueString()
	if _, err := time.Parse("2006-01-02", v); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid date",
			fmt.Sprintf("The value must be a date that exists, as YYYY-MM-DD (\"2026-12-01\"), got: %q", v))
	}
}

// memberIDValidator checks that a string is the ID of a member as the API
// stores it: a UUID in lower case.
type memberIDValidator struct{}

func (memberIDValidator) Description(context.Context) string {
	return "must be a member ID (a UUID in lower case)"
}

func (v memberIDValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (memberIDValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	v := req.ConfigValue.ValueString()
	switch {
	case !uuidPattern.MatchString(v):
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid member ID",
			"The value must be the ID of a member of the organization, a UUID. The `watchfor_member` data source finds it by email. Got: "+v)
	case v != strings.ToLower(v):
		resp.Diagnostics.AddAttributeError(req.Path, "Member ID in upper case",
			"The API stores member IDs in lower case, and an upper-case ID would show as a change on every plan. Use: "+strings.ToLower(v))
	}
}
