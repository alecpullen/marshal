package config

import (
	"encoding/json"
	"reflect"
	"strings"

	"marshal/internal/llm/routing"
)

// UnmarshalConfigJSON decodes a Config that crossed the client seam as JSON.
//
// Pricing is a concrete *pricing.ModelPricing on the sparse override table and
// on each resolved model spec, so encoding/json decodes it directly: no
// post-decode coercion is needed.
func UnmarshalConfigJSON(data []byte, cfg *Config) error {
	return json.Unmarshal(data, cfg)
}

// UnmarshalLayersJSON is UnmarshalConfigJSON for each of the layers' three
// configs.
func UnmarshalLayersJSON(data []byte, layers *Layers) error {
	return json.Unmarshal(data, layers)
}

// UnmarshalModelOverridesJSON decodes a sparse override map that crossed the
// client seam as JSON.
func UnmarshalModelOverridesJSON(data []byte, overrides *map[string]routing.ModelOverride) error {
	return json.Unmarshal(data, overrides)
}

// PathType is the Go type of the value SaveUserConfigValue can write at the
// dotted TOML path: the Config field's type there with any pointer removed.
// It walks struct fields by their toml tag, through pointers, and through a
// string-keyed map's element type, so a path into a map entry that does not
// exist yet still has a type. It reports false for a path that names nothing.
func PathType(dottedPath string) (reflect.Type, bool) {
	t := reflect.TypeOf(Config{})
	for _, seg := range strings.Split(dottedPath, ".") {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		switch t.Kind() {
		case reflect.Struct:
			ft, ok := fieldTypeByTOMLTag(t, seg)
			if !ok {
				return nil, false
			}
			t = ft
		case reflect.Map:
			if t.Key().Kind() != reflect.String {
				return nil, false
			}
			t = t.Elem()
		default:
			return nil, false
		}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Interface {
		// A field typed any has no type to decode into: a JSON value would
		// arrive as a map[string]any and silently lose the pointer the field
		// holds. Reporting no type makes the write fail loudly instead.
		return nil, false
	}
	return t, true
}

// fieldTypeByTOMLTag is fieldByTOMLTag for a type instead of a value: it
// matches a struct field by its toml tag, falling back to the lowercased field
// name.
func fieldTypeByTOMLTag(t reflect.Type, name string) (reflect.Type, bool) {
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("toml")
		if tag == "" {
			tag = strings.ToLower(t.Field(i).Name)
		}
		if tag == name || strings.Split(tag, ",")[0] == name {
			return t.Field(i).Type, true
		}
	}
	return nil, false
}
