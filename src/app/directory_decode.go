package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// Windows PowerShell 5.1 writes an array that it holds wrapped in a PSObject
// as {"value":[...],"Count":n} instead of [...] (System.Array's own type data
// adds Count), and a wrapped DateTime as {"value":"...","DisplayHint":2,
// "DateTime":"..."}. A client's domain answered gpos that way on 3.5.24:
// "json: cannot unmarshal object into Go struct field dxAD.gpos of type
// string", and the whole read was thrown away. dxUnwrapPS turns those back
// into the plain value, everywhere in an answer.

// dxPSWrapper returns the plain value of a PowerShell wrapper object.
func dxPSWrapper(m map[string]any) (any, bool) {
	var value any
	hasValue := false
	for k, v := range m {
		switch strings.ToLower(k) {
		case "value":
			value, hasValue = v, true
		case "count", "displayhint", "datetime", "length":
		default:
			return nil, false
		}
	}
	if !hasValue || len(m) < 2 {
		return nil, false
	}
	switch value.(type) {
	case []any, string, nil:
		return value, true
	}
	return nil, false
}

func dxUnwrapPS(v any) any {
	switch t := v.(type) {
	case map[string]any:
		if plain, ok := dxPSWrapper(t); ok {
			return dxUnwrapPS(plain)
		}
		for k, item := range t {
			t[k] = dxUnwrapPS(item)
		}
		return t
	case []any:
		for i, item := range t {
			t[i] = dxUnwrapPS(item)
		}
		return t
	}
	return v
}

// dxFieldNames are the plain names of the lists in a domain or Exchange
// answer, for the warning that says which part was left out.
var dxFieldNames = map[string]string{
	"gpos": "Group Policy objects", "ous": "organizational units", "dcs": "domain controllers",
	"sites": "sites", "siteLinks": "site links", "trusts": "trusts", "dnsZones": "DNS zones",
	"admins": "administrators", "dhcpServers": "DHCP servers", "domainLinks": "Group Policy links of the domain",
	"staleUsers": "stale user accounts", "staleComputers": "stale computer accounts",
	"servers": "Exchange servers", "databases": "mailbox databases", "dags": "availability groups",
	"receiveConnectors": "receive connectors", "sendConnectors": "send connectors",
	"certificates": "certificates", "mailboxes": "mailboxes", "acceptedDomains": "accepted domains",
}

func dxFieldName(key string) string {
	if n, ok := dxFieldNames[key]; ok {
		return n
	}
	return key
}

// dxDecodeRead decodes a read's answer into v (a pointer to a struct). It
// never throws a whole read away for one part it does not understand:
// PowerShell wrappers are unwrapped first, then an entry of a list that still
// does not fit is left out, and a field that does not fit is left empty. Each
// part left out is returned as a plain warning, so the saved read says so.
func dxDecodeRead(raw []byte, v any) ([]string, error) {
	if err := json.Unmarshal(raw, v); err == nil {
		return nil, nil
	}
	var tree any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	top, ok := dxUnwrapPS(tree).(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the answer is not an object")
	}
	typ := reflect.TypeOf(v).Elem()
	// A failed Unmarshal can leave parts of a field it gave up on in v, so
	// every later attempt decodes into a cleared destination.
	reset := func() { reflect.ValueOf(v).Elem().Set(reflect.Zero(typ)) }
	clean, _ := json.Marshal(top)
	reset()
	if err := json.Unmarshal(clean, v); err == nil {
		return nil, nil
	}
	fits := func(key string, val any) bool {
		one, err := json.Marshal(map[string]any{key: val})
		if err != nil {
			return false
		}
		return json.Unmarshal(one, reflect.New(typ).Interface()) == nil
	}
	keys := make([]string, 0, len(top))
	for k := range top {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var warnings []string
	for _, k := range keys {
		val := top[k]
		if fits(k, val) {
			continue
		}
		if list, ok := val.([]any); ok {
			kept := make([]any, 0, len(list))
			for _, item := range list {
				if fits(k, []any{item}) {
					kept = append(kept, item)
				}
			}
			if fits(k, kept) {
				top[k] = kept
				dropped := len(list) - len(kept)
				warnings = append(warnings, fmt.Sprintf("%d of the %d %s read were in a form this version did not expect and were left out; the rest of the read was saved.", dropped, len(list), dxFieldName(k)))
				continue
			}
		}
		delete(top, k)
		warnings = append(warnings, fmt.Sprintf("The %s were in a form this version did not expect and were left out; the rest of the read was saved.", dxFieldName(k)))
	}
	clean, _ = json.Marshal(top)
	reset()
	if err := json.Unmarshal(clean, v); err != nil {
		return warnings, err
	}
	return warnings, nil
}
