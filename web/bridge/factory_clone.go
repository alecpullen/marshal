package bridge

import (
	"encoding/json"
	"reflect"
	"strings"
)

// factoryDeepCopy returns a deep copy of v without a JSON round trip. Pointers,
// slices, maps and interfaces are duplicated; a struct is copied whole first,
// so unexported fields (time.Time's, for one) survive, and its exported
// reference-bearing fields are then duplicated.
func factoryDeepCopy[T any](v T) T {
	var out T
	src := reflect.ValueOf(&v).Elem()
	dst := reflect.ValueOf(&out).Elem()
	factoryCloneValue(dst, src)
	return out
}

func factoryCloneValue(dst, src reflect.Value) {
	switch src.Kind() {
	case reflect.Ptr:
		if src.IsNil() {
			return
		}
		n := reflect.New(src.Type().Elem())
		factoryCloneValue(n.Elem(), src.Elem())
		dst.Set(n)
	case reflect.Interface:
		if src.IsNil() {
			return
		}
		inner := src.Elem()
		c := reflect.New(inner.Type()).Elem()
		factoryCloneValue(c, inner)
		dst.Set(c)
	case reflect.Slice:
		if src.IsNil() {
			return
		}
		n := reflect.MakeSlice(src.Type(), src.Len(), src.Len())
		if src.Type().Elem().Kind() == reflect.Uint8 {
			reflect.Copy(n, src)
		} else {
			for i := 0; i < src.Len(); i++ {
				factoryCloneValue(n.Index(i), src.Index(i))
			}
		}
		dst.Set(n)
	case reflect.Map:
		if src.IsNil() {
			return
		}
		n := reflect.MakeMapWithSize(src.Type(), src.Len())
		it := src.MapRange()
		for it.Next() {
			val := reflect.New(src.Type().Elem()).Elem()
			factoryCloneValue(val, it.Value())
			n.SetMapIndex(it.Key(), val)
		}
		dst.Set(n)
	case reflect.Struct:
		dst.Set(src)
		for i := 0; i < src.NumField(); i++ {
			f := src.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			// A JSON round trip drops a "-" field and turns an empty
			// omitempty slice or map into nil; the copy does the same, so
			// the two stay interchangeable.
			tag := f.Tag.Get("json")
			if tag == "-" {
				dst.Field(i).SetZero()
				continue
			}
			switch src.Field(i).Kind() {
			case reflect.Ptr, reflect.Slice, reflect.Map, reflect.Interface, reflect.Struct, reflect.Array:
				factoryCloneValue(dst.Field(i), src.Field(i))
			}
			// A nil json.RawMessage marshals as null, and reads back as the
			// four bytes "null" unless the field is omitempty.
			if f.Type == factoryRawType && src.Field(i).IsNil() && !strings.Contains(tag, ",omitempty") {
				dst.Field(i).Set(reflect.ValueOf(json.RawMessage("null")))
			}
			if k := src.Field(i).Kind(); (k == reflect.Slice || k == reflect.Map) && src.Field(i).Len() == 0 && strings.Contains(tag, ",omitempty") {
				dst.Field(i).SetZero()
			}
		}
	case reflect.Array:
		for i := 0; i < src.Len(); i++ {
			factoryCloneValue(dst.Index(i), src.Index(i))
		}
	default:
		dst.Set(src)
	}
}

var factoryRawType = reflect.TypeOf(json.RawMessage(nil))
