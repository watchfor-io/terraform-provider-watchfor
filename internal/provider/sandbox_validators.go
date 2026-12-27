package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// sandboxNameValidator checks the name of a group of sandboxes or of a key.
// The API does not refuse a name with invisible characters or spaces at the
// ends: it cleans it and stores something else than the configuration says.
// That would fail the apply (rule 3), so it is refused here.
type sandboxNameValidator struct{ maxLength int }

func (v sandboxNameValidator) Description(context.Context) string {
	return fmt.Sprintf("must be 1–%d visible characters on one line, without spaces at the ends or two in a row", v.maxLength)
}

func (v sandboxNameValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v sandboxNameValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if !known(req.ConfigValue) {
		return
	}
	name := req.ConfigValue.ValueString()
	stored := cleanedName(name)
	if stored == "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid name", "The name "+v.Description(ctx)+". Got nothing visible.")
		return
	}
	if stored != name {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid name",
			"The name "+v.Description(ctx)+". WatchFor would store "+quoted(name)+" as "+quoted(stored)+": use that instead.")
		return
	}
	// The API counts UTF-16 units: most characters are one, an emoji is two.
	if n := len(utf16.Encode([]rune(name))); n > v.maxLength {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid name", fmt.Sprintf("The name %s. Got %d.", v.Description(ctx), n))
	}
}

// blankMarks are characters without a glyph that Unicode does not count
// among the format characters: the combining grapheme joiner, the Hangul
// fillers, the Khmer inherent vowels and the variation selectors.
var blankMarks = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x034f, Hi: 0x034f, Stride: 1},
		{Lo: 0x115f, Hi: 0x1160, Stride: 1},
		{Lo: 0x17b4, Hi: 0x17b5, Stride: 1},
		{Lo: 0x180b, Hi: 0x180f, Stride: 1},
		{Lo: 0x3164, Hi: 0x3164, Stride: 1},
		{Lo: 0xfe00, Hi: 0xfe0f, Stride: 1},
		{Lo: 0xffa0, Hi: 0xffa0, Stride: 1},
	},
	R32: []unicode.Range32{{Lo: 0xe0100, Hi: 0xe01ef, Stride: 1}},
}

var spaceRuns = regexp.MustCompile(`\p{Zs}{2,}`)

// cleanedName is what the API makes of a name: control characters and line
// breaks become spaces, characters that show nothing go, runs of spaces
// become one space, and the ends are trimmed.
func cleanedName(name string) string {
	visible := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		case unicode.In(r, unicode.Cf, blankMarks):
			return -1
		default:
			return r
		}
	}, name)
	return strings.TrimSpace(spaceRuns.ReplaceAllString(visible, " "))
}
