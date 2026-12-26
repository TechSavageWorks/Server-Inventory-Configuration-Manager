package screens

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// Remembered places (rule 104): each Discovery connection keeps its tree
// view, open branches, open page and tabs, searches, filter and scroll.
// Reading it again, switching back or opening the application again returns
// to the same place (place.inv in ui-place.json, shared with the page).

// vmInvPlace is one entry of place.inv.
type vmInvPlace struct {
	View    string            `json:"view"`
	Open    map[string]bool   `json:"open"`
	ShowAll map[string]bool   `json:"showAll"`
	Stack   []vmInvPlaceRef   `json:"stack"`
	Tabs    map[string]string `json:"tabs"`
	Find    string            `json:"find"`
	Filter  string            `json:"filter"`
	Search  string            `json:"search"`
	TreeTop float64           `json:"treeTop"`
	PageTop float64           `json:"pageTop"`
	At      int64             `json:"at"`
}

// vmInvPlaceRef is a page's vmRef: {kind, id} or {kind, key}. A license's
// key is a number there.
type vmInvPlaceRef struct{ vmRef }

func (r vmInvPlaceRef) MarshalJSON() ([]byte, error) {
	m := map[string]any{"kind": r.kind}
	if r.id != "" {
		m["id"] = r.id
	}
	if r.key != "" {
		m["key"] = r.key
		if n, err := strconv.Atoi(r.key); err == nil && r.kind == "license" {
			m["key"] = n
		}
	}
	return json.Marshal(m)
}

func (r *vmInvPlaceRef) UnmarshalJSON(b []byte) error {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil // an entry of another shape is left out (applyPlace)
	}
	text := func(k string) string {
		switch v := m[k].(type) {
		case string:
			return v
		case float64:
			return strconv.Itoa(int(v))
		}
		return ""
	}
	r.vmRef = vmRef{kind: text("kind"), id: text("id"), key: text("key")}
	return nil
}

// vmInvPlacesMax is how many connections are remembered (placeSave).
const vmInvPlacesMax = 32

// vmInvPlaceKey is placeKeyOf.
func vmInvPlaceKey(inv jv) string {
	if inv == nil {
		return ""
	}
	return strings.ToLower(inv.s("server")) + "|" + inv.s("serverType")
}

func (v *vmInv) placeOf(key string) *vmInvPlace {
	if key == "" || v.s.Places == nil {
		return nil
	}
	var all map[string]json.RawMessage
	_ = json.Unmarshal(v.s.Places.Raw("inv"), &all)
	p := &vmInvPlace{}
	if all[key] == nil || json.Unmarshal(all[key], p) != nil {
		return nil
	}
	return p
}

// applyPlace is placeInvApply.
func (v *vmInv) applyPlace(p *vmInvPlace) {
	if vmInvViewNames[p.View] != "" {
		v.view = p.View
	}
	v.opened, v.showAll, v.objTab = map[string]bool{"root": true}, map[string]bool{}, map[string]string{}
	for k, on := range p.Open {
		v.opened[k] = on
	}
	for k, on := range p.ShowAll {
		v.showAll[k] = on
	}
	for k, t := range p.Tabs {
		v.objTab[k] = t
	}
	v.stack = nil
	for _, r := range p.Stack {
		if r.kind != "" {
			v.stack = append(v.stack, r.vmRef)
		}
	}
	if len(v.stack) == 0 {
		v.stack = []vmRef{{kind: "root"}}
	}
	v.find.SetValue(p.Find)
	v.q = strings.ToLower(strings.TrimSpace(p.Find))
	v.search.SetValue(p.Search)
	v.filter = p.Filter
	if v.filter == "all" {
		v.filter = ""
	}
	v.s.counts.filter = v.filter
}

// snapshot is placeInvSnapshot: it keeps the place shown, when it changed.
func (v *vmInv) snapshot() {
	if v.placeKey == "" || v.s.Places == nil {
		return
	}
	p := vmInvPlace{View: v.view, Open: map[string]bool{}, ShowAll: map[string]bool{}, Tabs: map[string]string{},
		Find: v.find.Value, Filter: v.filter, Search: v.search.Value, TreeTop: v.tree.ScrollTop(), PageTop: v.scroll.Offset}
	if p.Filter == "" {
		p.Filter = "all"
	}
	for k, on := range v.opened {
		p.Open[k] = on
	}
	for k, on := range v.showAll {
		p.ShowAll[k] = on
	}
	for k, t := range v.objTab {
		p.Tabs[k] = t
	}
	from := 0
	if len(v.stack) > 12 {
		from = len(v.stack) - 12
	}
	for _, r := range v.stack[from:] {
		p.Stack = append(p.Stack, vmInvPlaceRef{r})
	}
	p.At = v.placed.At
	if reflect.DeepEqual(p, v.placed) {
		return
	}
	p.At = v.s.now().UnixMilli()
	v.placed = p
	var all map[string]json.RawMessage
	_ = json.Unmarshal(v.s.Places.Raw("inv"), &all)
	if all == nil {
		all = map[string]json.RawMessage{}
	}
	all[v.placeKey], _ = json.Marshal(p)
	if len(all) > vmInvPlacesMax {
		at := func(k string) int64 {
			var x struct {
				At int64 `json:"at"`
			}
			_ = json.Unmarshal(all[k], &x)
			return x.At
		}
		keys := make([]string, 0, len(all))
		for k := range all {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return at(keys[i]) > at(keys[j]) })
		for _, k := range keys[vmInvPlacesMax:] {
			delete(all, k)
		}
	}
	v.s.Places.SetRaw("inv", all)
}
