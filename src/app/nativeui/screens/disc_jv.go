package screens

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// jv is a JSON object read the way the page reads it: a missing or null
// field is empty, a number shows as the page's String(n), and vmArr's
// lists are never nil. The Directory view ports the page's dx* builders,
// which read the saved read field by field, so it keeps the read as this
// loose shape rather than a struct per kind.
type jv map[string]any

func jvParse(raw json.RawMessage) jv {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return jv{}
	}
	return jv(m)
}

// jvString is the page's String(v) for a JSON value ("" for null).
func jvString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e15 {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return ""
}

func (o jv) s(k string) string { return jvString(o[k]) }

func (o jv) n(k string) float64 {
	switch t := o[k].(type) {
	case float64:
		return t
	case string:
		f, _ := strconv.ParseFloat(t, 64)
		return f
	case bool:
		if t {
			return 1
		}
	}
	return 0
}

func (o jv) i(k string) int { return int(o.n(k)) }

// b is the page's truthiness of o[k].
func (o jv) b(k string) bool {
	switch t := o[k].(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	case nil:
		return false
	}
	return true
}

func (o jv) has(k string) bool { return o[k] != nil }

func (o jv) o(k string) jv {
	if m, ok := o[k].(map[string]any); ok {
		return jv(m)
	}
	return nil
}

func (o jv) a(k string) []jv {
	l, _ := o[k].([]any)
	out := make([]jv, 0, len(l))
	for _, v := range l {
		if m, ok := v.(map[string]any); ok {
			out = append(out, jv(m))
		}
	}
	return out
}

func (o jv) sa(k string) []string {
	l, _ := o[k].([]any)
	out := make([]string, 0, len(l))
	for _, v := range l {
		out = append(out, jvString(v))
	}
	return out
}

// dxLc is dxLc.
func dxLc(s string) string { return strings.ToLower(s) }

// dxParentDN drops the first part of a distinguished name, minding \, in
// names.
func dxParentDN(dn string) string {
	for i := 0; i < len(dn); i++ {
		if dn[i] == '\\' {
			i++
			continue
		}
		if dn[i] == ',' {
			return dn[i+1:]
		}
	}
	return ""
}

// dxRDN is the first part's value, unescaped.
func dxRDN(dn string) string {
	j := -1
	for i := 0; i < len(dn); i++ {
		if dn[i] == '\\' {
			i++
			continue
		}
		if dn[i] == ',' {
			j = i
			break
		}
	}
	f := dn
	if j >= 0 {
		f = dn[:j]
	}
	if e := strings.Index(f, "="); e >= 0 {
		f = f[e+1:]
	}
	var b strings.Builder
	for i := 0; i < len(f); i++ {
		if f[i] == '\\' && i+1 < len(f) {
			i++
		}
		b.WriteByte(f[i])
	}
	return b.String()
}

// dxClassKind maps an objectClass to the tree's kind.
func dxClassKind(c string) string {
	c = dxLc(c)
	switch {
	case c == "organizationalunit":
		return "ou"
	case c == "container" || c == "builtindomain":
		return "container"
	case c == "computer" || c == "group" || c == "contact":
		return c
	case strings.Contains(c, "managedserviceaccount"):
		return "msa"
	}
	return "user"
}

// dxJoin is vmJoin: the non-empty parts joined.
func dxJoin(parts []string, sep string) string {
	var keep []string
	for _, p := range parts {
		if p != "" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, sep)
}
