// Package loose reads the engine's answers as the page reads them. Windows
// PowerShell writes a list with one item as that item alone and an empty one
// as null or an empty text; the page puts each through vmArr, so the native
// window must take them for lists too.
package loose

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
)

// Unmarshal is json.Unmarshal that takes one item for a list of one, and an
// empty text for an empty list. A value of another wrong kind is still
// reported, after everything else was filled in.
func Unmarshal(b []byte, out any) error {
	err := json.Unmarshal(b, out)
	var kind *json.UnmarshalTypeError
	if !errors.As(err, &kind) {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return err
	}
	v, changed := reshape(v, reflect.TypeOf(out))
	if !changed {
		return err
	}
	fixed, e := json.Marshal(v)
	if e != nil {
		return err
	}
	return json.Unmarshal(fixed, out)
}

var unmarshaler = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

// reshape gives v the lists that t wants and says whether anything changed.
func reshape(v any, t reflect.Type) (any, bool) {
	for t.Kind() == reflect.Pointer {
		if t.Implements(unmarshaler) {
			return v, false
		}
		t = t.Elem()
	}
	if v == nil || t.Implements(unmarshaler) || reflect.PointerTo(t).Implements(unmarshaler) {
		return v, false
	}
	switch t.Kind() {
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return v, false
		}
		if s, ok := v.(string); ok && s == "" {
			return nil, true
		}
		list, ok := v.([]any)
		changed := !ok
		if !ok {
			list = []any{v}
		}
		for i := range list {
			x, c := reshape(list[i], t.Elem())
			list[i], changed = x, changed || c
		}
		return list, changed
	case reflect.Map:
		return reshapeKeys(v, func(string) (reflect.Type, bool) { return t.Elem(), true })
	case reflect.Struct:
		fields := map[string]reflect.Type{}
		jsonFields(t, fields)
		return reshapeKeys(v, func(k string) (reflect.Type, bool) {
			f, ok := fields[strings.ToLower(k)]
			return f, ok
		})
	}
	return v, false
}

func reshapeKeys(v any, typeOf func(string) (reflect.Type, bool)) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return v, false
	}
	changed := false
	for k, x := range m {
		if t, ok := typeOf(k); ok {
			if y, c := reshape(x, t); c {
				m[k], changed = y, true
			}
		}
	}
	return m, changed
}

// jsonFields collects the fields of t by their JSON names in lower case, those
// of embedded structs too; an outer field wins over an embedded one.
func jsonFields(t reflect.Type, into map[string]reflect.Type) {
	var inner []reflect.Type
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			e := f.Type
			if e.Kind() == reflect.Pointer {
				e = e.Elem()
			}
			if e.Kind() == reflect.Struct {
				inner = append(inner, e)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if _, ok := into[strings.ToLower(name)]; !ok {
			into[strings.ToLower(name)] = f.Type
		}
	}
	for _, e := range inner {
		jsonFields(e, into)
	}
}
