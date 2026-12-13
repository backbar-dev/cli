// Package shape describes the JSON a command prints, as a flat list of field
// paths and their JSON types, read from the Go types by reflection.
//
// The shapes are the output schemas. schemas/<command>.v<N>.json holds the
// shape each schema version promised, and a test fails when a field promised
// there has gone or changed type. Within a version, fields may only be added.
package shape

import (
	"reflect"
	"sort"
	"strings"
)

// Field is one path in a JSON document. Array elements are written "[]".
type Field struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

// Of returns the shape of v's type, sorted by path.
func Of(v any) []Field {
	var out []Field
	walk(reflect.TypeOf(v), "", &out, map[reflect.Type]bool{})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func join(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

func walk(t reflect.Type, path string, out *[]Field, seen map[reflect.Type]bool) {
	nullable := false
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
		nullable = true
	}
	add := func(typ string) {
		if nullable {
			typ += "|null"
		}
		if path != "" {
			*out = append(*out, Field{path, typ})
		}
	}
	switch t.Kind() {
	case reflect.Struct:
		add("object")
		if seen[t] {
			return
		}
		seen[t] = true
		defer delete(seen, t)
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			tag := f.Tag.Get("json")
			name, _, _ := strings.Cut(tag, ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			walk(f.Type, join(path, name), out, seen)
		}
	case reflect.Slice, reflect.Array:
		add("array")
		walk(t.Elem(), path+"[]", out, seen)
	case reflect.Map:
		add("object")
		walk(t.Elem(), path+".*", out, seen)
	case reflect.String:
		add("string")
	case reflect.Bool:
		add("boolean")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		add("integer")
	case reflect.Float32, reflect.Float64:
		add("number")
	case reflect.Interface:
		add("any")
	default:
		add(t.Kind().String())
	}
}

// Missing returns the fields of promised that current lacks or has retyped.
func Missing(promised, current []Field) []Field {
	have := map[string]string{}
	for _, f := range current {
		have[f.Path] = f.Type
	}
	var gone []Field
	for _, f := range promised {
		if have[f.Path] != f.Type {
			gone = append(gone, f)
		}
	}
	return gone
}
