package settings

import (
	"fmt"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework-validators/float64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
)

// Block returns the settings block of the type, to be added to the schema
// under name: a single nested block whose arguments are all optional and
// carry no defaults.
//
// It is a block, not a nested attribute, for one reason: Terraform and
// OpenTofu check the argument names of a block against the schema, and
// drop unknown names from an attribute's object value without a word. A
// misspelled setting must be an error (docs/ARCHITECTURE.md, section 9).
// In state the two are the same: an object, null when the block is absent.
func (t Type) Block(name, description string) schema.SingleNestedBlock {
	return schema.SingleNestedBlock{
		MarkdownDescription: description,
		Attributes:          attributes(t.Fields, []string{name}),
	}
}

// AttrTypes returns the attribute types of the settings object.
func (t Type) AttrTypes() map[string]attr.Type {
	return attrTypes(t.Fields)
}

// attributes builds the schema of fields. parent is the path of the
// settings object for its direct children and nil for nested objects.
func attributes(fields []Field, parent []string) map[string]schema.Attribute {
	out := make(map[string]schema.Attribute, len(fields))
	for _, f := range fields {
		if f.Secret {
			maps.Copy(out, secret.Attributes(parent, f.Attr, f.Description))
			continue
		}
		if f.WriteOnlyTwin {
			maps.Copy(out, secret.Twin(f.Attr, f.Description, stringValidators(f, false)))
			continue
		}
		out[f.Attr] = attribute(f, parent != nil)
	}
	return out
}

func attribute(f Field, topLevel bool) schema.Attribute {
	// An argument of the block itself is never required in the schema: the
	// framework would demand it even when the block is absent. A resource
	// that cannot do without one checks that in ValidateConfig (see the
	// notification channel). Nested attributes can be required.
	required := f.Required && !topLevel
	optional := !required
	switch f.Kind {
	case KindString:
		return schema.StringAttribute{Required: required, Optional: optional, Sensitive: f.Sensitive, MarkdownDescription: f.Description, Validators: stringValidators(f, topLevel)}
	case KindBool:
		return schema.BoolAttribute{Required: required, Optional: optional, MarkdownDescription: f.Description}
	case KindInt:
		var validators []validator.Int64
		if len(f.IntEnum) > 0 {
			validators = append(validators, int64validator.OneOf(f.IntEnum...))
		}
		if v := intRange(f.Min, f.Max); v != nil {
			validators = append(validators, v)
		}
		return schema.Int64Attribute{Required: required, Optional: optional, MarkdownDescription: f.Description, Validators: validators}
	case KindFloat:
		var validators []validator.Float64
		if v := floatRange(f.Min, f.Max); v != nil {
			validators = append(validators, v)
		}
		return schema.Float64Attribute{Required: required, Optional: optional, MarkdownDescription: f.Description, Validators: validators}
	case KindStringSet:
		var validators []validator.Set
		if f.MinItems > 0 {
			validators = append(validators, setvalidator.SizeAtLeast(f.MinItems))
		}
		if f.MaxItems > 0 {
			validators = append(validators, setvalidator.SizeAtMost(f.MaxItems))
		}
		if len(f.ElemEnum) > 0 {
			validators = append(validators, setvalidator.ValueStringsAre(stringvalidator.OneOf(f.ElemEnum...)))
		}
		return schema.SetAttribute{Required: required, Optional: optional, ElementType: types.StringType, MarkdownDescription: f.Description, Validators: validators}
	case KindIntSet:
		var validators []validator.Set
		if f.MinItems > 0 {
			validators = append(validators, setvalidator.SizeAtLeast(f.MinItems))
		}
		if f.MaxItems > 0 {
			validators = append(validators, setvalidator.SizeAtMost(f.MaxItems))
		}
		if v := intRange(f.ElemMin, f.ElemMax); v != nil {
			validators = append(validators, setvalidator.ValueInt64sAre(v))
		}
		return schema.SetAttribute{Required: required, Optional: optional, ElementType: types.Int64Type, MarkdownDescription: f.Description, Validators: validators}
	case KindFloatMap:
		var validators []validator.Map
		if v := floatRange(f.ElemMin, f.ElemMax); v != nil {
			validators = append(validators, mapvalidator.ValueFloat64sAre(v))
		}
		return schema.MapAttribute{Required: required, Optional: optional, ElementType: types.Float64Type, MarkdownDescription: f.Description, Validators: validators}
	case KindObject:
		return schema.SingleNestedAttribute{Required: required, Optional: optional, MarkdownDescription: f.Description, Attributes: attributes(f.Fields, nil)}
	case KindObjectList:
		var validators []validator.List
		if f.MinItems > 0 {
			validators = append(validators, listvalidator.SizeAtLeast(f.MinItems))
		}
		if f.MaxItems > 0 {
			validators = append(validators, listvalidator.SizeAtMost(f.MaxItems))
		}
		return schema.ListNestedAttribute{Required: required, Optional: optional, MarkdownDescription: f.Description, Validators: validators,
			NestedObject: schema.NestedAttributeObject{Attributes: attributes(f.Fields, nil)}}
	case KindObjectMap:
		return schema.MapNestedAttribute{Required: required, Optional: optional, MarkdownDescription: f.Description,
			NestedObject: schema.NestedAttributeObject{Attributes: attributes(f.Fields, nil)}}
	default:
		panic(fmt.Sprintf("settings: field %q has unknown kind %d", f.Attr, f.Kind))
	}
}

func stringValidators(f Field, topLevel bool) []validator.String {
	if len(f.Enum) > 0 {
		return []validator.String{stringvalidator.OneOf(f.Enum...)}
	}
	minLen := f.MinLen
	if topLevel && minLen < 1 {
		// "" and "not set" are the same to the API for most settings, and
		// it stores neither; null is the one way to say "not set" here.
		minLen = 1
	}
	switch {
	case f.MaxLen > 0:
		return []validator.String{stringvalidator.LengthBetween(minLen, f.MaxLen)}
	case minLen > 0:
		return []validator.String{stringvalidator.LengthAtLeast(minLen)}
	default:
		return nil
	}
}

func intRange(lo, hi *float64) validator.Int64 {
	switch {
	case lo != nil && hi != nil:
		return int64validator.Between(int64(*lo), int64(*hi))
	case lo != nil:
		return int64validator.AtLeast(int64(*lo))
	case hi != nil:
		return int64validator.AtMost(int64(*hi))
	default:
		return nil
	}
}

func floatRange(lo, hi *float64) validator.Float64 {
	switch {
	case lo != nil && hi != nil:
		return float64validator.Between(*lo, *hi)
	case lo != nil:
		return float64validator.AtLeast(*lo)
	case hi != nil:
		return float64validator.AtMost(*hi)
	default:
		return nil
	}
}

func attrTypes(fields []Field) map[string]attr.Type {
	out := make(map[string]attr.Type, len(fields))
	for _, f := range fields {
		if f.Secret || f.WriteOnlyTwin {
			out[f.Attr] = types.StringType
			out[secret.WriteOnlyName(f.Attr)] = types.StringType
			out[secret.VersionName(f.Attr)] = types.Int64Type
			continue
		}
		out[f.Attr] = fieldType(f)
	}
	return out
}

func fieldType(f Field) attr.Type {
	switch f.Kind {
	case KindString:
		return types.StringType
	case KindBool:
		return types.BoolType
	case KindInt:
		return types.Int64Type
	case KindFloat:
		return types.Float64Type
	case KindStringSet:
		return types.SetType{ElemType: types.StringType}
	case KindIntSet:
		return types.SetType{ElemType: types.Int64Type}
	case KindFloatMap:
		return types.MapType{ElemType: types.Float64Type}
	case KindObject:
		return objectType(f)
	case KindObjectList:
		return types.ListType{ElemType: objectType(f)}
	case KindObjectMap:
		return types.MapType{ElemType: objectType(f)}
	default:
		panic(fmt.Sprintf("settings: field %q has unknown kind %d", f.Attr, f.Kind))
	}
}

func objectType(f Field) types.ObjectType {
	return types.ObjectType{AttrTypes: attrTypes(f.Fields)}
}
