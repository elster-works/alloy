package config

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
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

// A section always encodes as an object. Each call makes a private copy
// that merging and pruning can update without touching a published snapshot.
func sectionTree(v any) tree {
	out, err := decodeTree(marshalJSON(v))
	if err != nil {
		panic("config: decode own JSON: " + err.Error())
	}
	return out.(tree)
}

// Objects merge by key. Arrays, scalars and explicit nulls replace the value.
func mergeTree(base, overrides tree) {
	for key, value := range overrides {
		prev, ok1 := base[key].(tree)
		next, ok2 := value.(tree)
		if ok1 && ok2 {
			mergeTree(prev, next)
		} else {
			base[key] = value
		}
	}
}

// Omitted fields inherit the environment. Keep explicit nulls if they
// override a non-null default, and drop objects emptied by pruning.
func pruneDefaults(value, defaults tree) {
	for key, child := range value {
		def, present := defaults[key]
		if !present {
			continue
		}
		obj, ok1 := child.(tree)
		base, ok2 := def.(tree)
		if ok1 && ok2 {
			pruneDefaults(obj, base)
			if len(obj) > 0 {
				continue
			}
		} else if !reflect.DeepEqual(child, def) {
			continue
		}
		delete(value, key)
	}
}

func sectionOverrides(value, defaults any) tree {
	overrides := sectionTree(value)
	pruneDefaults(overrides, sectionTree(defaults))
	return overrides
}

// hasPath reports whether the tree holds a value (null included) at path.
func hasPath(t tree, path string) bool {
	for {
		key, rest, nested := strings.Cut(path, ".")
		value, ok := t[key]
		if !nested {
			return ok
		}
		t, _ = value.(tree)
		path = rest
	}
}
