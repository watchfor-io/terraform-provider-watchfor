package client

import "encoding/json"

// Nullable is a JSON field with three states, as PATCH bodies need them:
//
//   - the zero value is omitted from the body (keep the stored value),
//   - Null[T]() is sent as JSON null (remove the stored value),
//   - Value(v) is sent as v.
//
// Fields of this type must carry the `omitzero` JSON option.
type Nullable[T any] struct {
	set   bool
	null  bool
	value T
}

// Value returns a Nullable that is sent as v.
func Value[T any](v T) Nullable[T] {
	return Nullable[T]{set: true, value: v}
}

// Null returns a Nullable that is sent as JSON null.
func Null[T any]() Nullable[T] {
	return Nullable[T]{set: true, null: true}
}

// IsZero reports whether the field is omitted from the body. encoding/json
// calls it for fields tagged `omitzero`.
func (n Nullable[T]) IsZero() bool {
	return !n.set
}

// MarshalJSON implements json.Marshaler.
func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if !n.set || n.null {
		return []byte("null"), nil
	}
	return json.Marshal(n.value)
}
