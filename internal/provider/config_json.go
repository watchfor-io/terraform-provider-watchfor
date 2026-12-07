package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"

	"github.com/watchfor-io/terraform-provider-watchfor/internal/secret"
)

// This file holds the JSON side of the monitors' config_json, the escape
// hatch for config keys the typed settings do not know yet. It follows the
// same subset semantics as the typed settings: state keeps the keys the
// configuration set, with the server's values for exactly those keys.

// parseJSONObject decodes a JSON object, keeping numbers exact.
func parseJSONObject(s string) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the value must be a JSON object, e.g. jsonencode({ someKey = 1 })")
	}
	return obj, nil
}

// projectJSON returns the server's value for what the user set: the same
// shape as user, with each leaf taken from server.
//
//   - Objects are projected key by key onto the user's keys; a key the
//     server does not have is dropped (a user null for an absent key stays).
//   - Arrays of the same length are projected element by element; otherwise
//     the server's array is returned whole.
//   - A string the server masks keeps the user's value.
//   - Numbers that are equal keep the user's spelling (1 and 1.0).
func projectJSON(user, server any) any {
	switch u := user.(type) {
	case map[string]any:
		s, ok := server.(map[string]any)
		if !ok {
			return server
		}
		out := make(map[string]any, len(u))
		for k, uv := range u {
			sv, present := s[k]
			switch {
			case present:
				out[k] = projectJSON(uv, sv)
			case uv == nil:
				out[k] = nil
			}
		}
		return out
	case []any:
		s, ok := server.([]any)
		if !ok || len(s) != len(u) {
			return server
		}
		out := make([]any, len(u))
		for i := range u {
			out[i] = projectJSON(u[i], s[i])
		}
		return out
	case string:
		if s, ok := server.(string); ok && secret.IsMask(s) && u != "" {
			return u
		}
		return server
	case json.Number:
		if s, ok := server.(json.Number); ok && sameNumber(u, s) {
			return u
		}
		return server
	default:
		return server
	}
}

func sameNumber(a, b json.Number) bool {
	if a.String() == b.String() {
		return true
	}
	af, errA := a.Float64()
	bf, errB := b.Float64()
	return errA == nil && errB == nil && af == bf
}

// jsonEqual reports whether two decoded JSON values are the same.
func jsonEqual(a, b any) bool {
	return reflect.DeepEqual(a, b)
}

// marshalJSONObject encodes obj with sorted keys.
func marshalJSONObject(obj map[string]any) (string, error) {
	out, err := json.Marshal(obj)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// configJSONChanges returns the keys an update must send to get from the
// prior config_json to the planned one: changed and new keys with their
// value, removed keys with nil.
func configJSONChanges(prior, plan map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range plan {
		if was, ok := prior[k]; !ok || !jsonEqual(was, v) {
			out[k] = v
		}
	}
	for k := range prior {
		if _, ok := plan[k]; !ok {
			out[k] = nil
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
