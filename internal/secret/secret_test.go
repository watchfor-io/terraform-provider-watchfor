package secret

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestAttributes(t *testing.T) {
	t.Parallel()
	attrs := Attributes([]string{"imap"}, "password", "Mailbox password.")
	if len(attrs) != 3 {
		t.Fatalf("got %d attributes, want 3", len(attrs))
	}
	plain, ok := attrs["password"].(schema.StringAttribute)
	if !ok || !plain.Optional || !plain.Sensitive || plain.WriteOnly || plain.Computed {
		t.Errorf("password = %+v", attrs["password"])
	}
	wo, ok := attrs["password_wo"].(schema.StringAttribute)
	if !ok || !wo.Optional || !wo.Sensitive || !wo.WriteOnly || wo.Computed {
		t.Errorf("password_wo = %+v", attrs["password_wo"])
	}
	version, ok := attrs["password_wo_version"].(schema.Int64Attribute)
	if !ok || !version.Optional || version.Sensitive || version.Computed {
		t.Errorf("password_wo_version = %+v", attrs["password_wo_version"])
	}
	if WriteOnlyName("x") != "x_wo" || VersionName("x") != "x_wo_version" {
		t.Error("attribute names changed; they are part of the public schema")
	}
}

func TestDecide(t *testing.T) {
	t.Parallel()
	str, num := types.StringValue, types.Int64Value
	null, nullNum := types.StringNull(), types.Int64Null()

	tests := []struct {
		name      string
		in        Input
		resend    bool
		want      Action
		wantValue string
	}{
		{"nothing configured, nothing stored", Input{null, nullNum, null, nullNum, null}, false, Keep, ""},
		{"nothing configured, resend", Input{null, nullNum, null, nullNum, null}, true, Keep, ""},

		{"create with the stored attribute", Input{null, nullNum, str("a"), nullNum, null}, false, Set, "a"},
		{"stored attribute unchanged", Input{str("a"), nullNum, str("a"), nullNum, null}, false, Keep, ""},
		{"stored attribute unchanged, resend", Input{str("a"), nullNum, str("a"), nullNum, null}, true, Set, "a"},
		{"stored attribute changed", Input{str("a"), nullNum, str("b"), nullNum, null}, false, Set, "b"},
		{"stored attribute removed", Input{str("a"), nullNum, null, nullNum, null}, false, Remove, ""},

		{"create with write-only", Input{null, nullNum, null, num(1), str("w")}, false, Set, "w"},
		{"write-only, same version", Input{null, num(1), null, num(1), str("w2")}, false, Keep, ""},
		{"write-only, same version, resend", Input{null, num(1), null, num(1), str("w2")}, true, Set, "w2"},
		{"write-only, version bumped", Input{null, num(1), null, num(2), str("w2")}, false, Set, "w2"},
		{"write-only removed", Input{null, num(1), null, nullNum, null}, false, Remove, ""},

		{"switch from stored to write-only", Input{str("a"), nullNum, null, num(1), str("w")}, false, Set, "w"},
		{"switch from write-only to stored", Input{null, num(3), str("a"), nullNum, null}, false, Set, "a"},

		{"unknown plan value is not a value", Input{null, nullNum, types.StringUnknown(), nullNum, null}, false, Keep, ""},
	}
	for _, tt := range tests {
		got, value := Decide(tt.in, tt.resend)
		if got != tt.want || value != tt.wantValue {
			t.Errorf("%s: Decide = (%d, %q), want (%d, %q)", tt.name, got, value, tt.want, tt.wantValue)
		}
	}
}

// countingString records whether it was called.
type countingString struct{ calls *int }

func (c countingString) Description(context.Context) string         { return "" }
func (c countingString) MarkdownDescription(context.Context) string { return "" }
func (c countingString) ValidateString(context.Context, validator.StringRequest, *validator.StringResponse) {
	*c.calls++
}

// The write-only preference check costs two walks of the whole configuration
// per call; it must not run for a secret that is not set (in a plan of
// thousands of monitors it was a large share of the provider's CPU).
func TestOnlyWhenSetSkipsNullAndUnknown(t *testing.T) {
	t.Parallel()
	calls := 0
	v := onlyWhenSet{countingString{&calls}}
	for _, val := range []types.String{types.StringNull(), types.StringUnknown()} {
		v.ValidateString(context.Background(), validator.StringRequest{ConfigValue: val}, &validator.StringResponse{})
	}
	if calls != 0 {
		t.Fatalf("the wrapped validator ran %d times for null/unknown values, want 0", calls)
	}
	v.ValidateString(context.Background(), validator.StringRequest{ConfigValue: types.StringValue("s3cret")}, &validator.StringResponse{})
	if calls != 1 {
		t.Fatalf("the wrapped validator ran %d times for a set value, want 1", calls)
	}
}

// The secret attribute keeps the write-only preference (wrapped).
func TestSecretKeepsTheWriteOnlyPreference(t *testing.T) {
	t.Parallel()
	plain := Attributes(nil, "token", "Token.")["token"].(schema.StringAttribute)
	found := false
	for _, v := range plain.Validators {
		if w, ok := v.(onlyWhenSet); ok && strings.Contains(w.MarkdownDescription(context.Background()), "WriteOnly") || ok && strings.Contains(w.Description(context.Background()), "write-only") {
			found = true
		}
	}
	if !found {
		t.Error("the plain secret attribute lost its PreferWriteOnlyAttribute validator")
	}
}
