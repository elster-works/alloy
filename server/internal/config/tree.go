package config

import (
	"bytes"
	"encoding/json"
	"reflect"
)

// Saved overrides are a JSON object
// holding only the fields (nested for objects) that differ from the
// defaults. These helpers work on decoded JSON trees (map[string]any,
// []any, json.Number, string, bool, nil) so layering and diffing do not
// depend on what the Go types look like.

// tree is a decoded JSON object.
type tree = map[string]any

func marshalJSON(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		// Only plain structs, maps, slices and scalars pass through here.
		panic("config: marshal: " + err.Error())
	}
	return data
}

// decodeTree decodes JSON keeping numbers as json.Number, so large integers
// keep their precision and equal values compare equal.
func decodeTree(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// toTree converts a section value to its JSON tree.
func toTree(v any) any {
	out, err := decodeTree(marshalJSON(v))
	if err != nil {
		panic("config: decode own JSON: " + err.Error())
	}
	return out
}

// mergeTree lays override over base. Objects merge key by key; anything
// else, arrays and null included, replaces the base value whole.
func mergeTree(base, override any) any {
	baseObj, ok1 := base.(tree)
	overObj, ok2 := override.(tree)
	if !ok1 || !ok2 {
		return override
	}
	merged := make(tree, len(baseObj)+len(overObj))
	for key, value := range baseObj {
		merged[key] = value
	}
	for key, value := range overObj {
		if prev, ok := merged[key]; ok {
			merged[key] = mergeTree(prev, value)
		} else {
			merged[key] = value
		}
	}
	return merged
}

// diffTree returns the parts of value that differ from defaults, and false
// when there are none. A key value leaves out is not an override: it falls
// back to the default, so clearing an optional field hands it back to the
// environment. A null that differs from its default is an override.
func diffTree(value, defaults any) (any, bool) {
	valueObj, ok1 := value.(tree)
	defaultObj, ok2 := defaults.(tree)
	if ok1 && ok2 {
		out := tree{}
		for key, child := range valueObj {
			def, present := defaultObj[key]
			if !present {
				out[key] = child
				continue
			}
			if override, ok := diffTree(child, def); ok {
				out[key] = override
			}
		}
		return out, len(out) > 0
	}
	if reflect.DeepEqual(value, defaults) {
		return nil, false
	}
	return value, true
}

// sectionOverrides is diffTree for a whole section: always an object, empty
// when nothing differs.
func sectionOverrides(value, defaults any) tree {
	out, ok := diffTree(toTree(value), toTree(defaults))
	if obj, isObj := out.(tree); ok && isObj {
		return obj
	}
	return tree{}
}

// hasPath reports whether the tree holds a value (null included) at path.
func hasPath(t tree, path []string) bool {
	var current any = t
	for _, key := range path {
		obj, ok := current.(tree)
		if !ok {
			return false
		}
		if current, ok = obj[key]; !ok {
			return false
		}
	}
	return true
}
