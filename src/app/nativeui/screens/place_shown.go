package screens

import (
	"encoding/json"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The tab and tools shown last (place.top and place.tools, rule 104):
// opening the application again returns to them.

// placeTools are the tools a saved place may name, with the native tool
// each one opens: the page has a few of its own that this window shows
// inside another.
var placeTools = map[string]map[string]string{
	"discovery": {"server": "server", "others": "server", "collection": "server", "directory": "directory", "environment": "environment", "hosts": "hosts"},
	"migration": {"wizard": "wizard", "servers": "servers", "plans": "servers", "history": "servers", "replicate": "replicate", "convert": "convert", "dcmove": "dcmove",
		"sqlmove": "sqlmove", "restore": "restore", "shares": "shares", "files": "files", "plan": "plan", "movevms": "movevms", "failover": "failover",
		"guest": "guest", "diskcopy": "diskcopy", "backups": "backups", "rollback": "rollback", "hvbuild": "hvbuild"},
}

// Shown is the area to open at ("" for the usual one) and each area's last
// tool. Reports opens at Discovery, as in the page.
func (p *Places) Shown() (area string, tools map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var top string
	var saved map[string]any
	_ = json.Unmarshal(p.m["top"], &top)
	_ = json.Unmarshal(p.m["tools"], &saved)
	tools = map[string]string{}
	for a, known := range placeTools {
		if id, ok := saved[a].(string); ok && known[id] != "" {
			tools[a] = known[id]
			if a == "discovery" && known[id] == "server" {
				p.pick("srv", id) // the view of Servers it was left at
			}
		}
	}
	switch top {
	case "discovery", "report":
		area = "discovery"
	case "migration":
		area = "migration"
	}
	return area, tools
}

// SetShown remembers the area shown and each area's tool.
func (p *Places) SetShown(area string, tools map[string]string) {
	top, _ := json.Marshal(area)
	p.mu.Lock()
	if tools["discovery"] == "server" {
		// The page names Servers' views as tools of their own.
		named := map[string]string{"discovery": "others"}
		for k, v := range tools {
			if k != "discovery" {
				named[k] = v
			}
		}
		var picks map[string]any
		_ = json.Unmarshal(p.m["pick"], &picks)
		if v, _ := picks["srv"].(string); v != "" {
			named["discovery"] = v
		}
		tools = named
	}
	b, _ := json.Marshal(tools)
	same := string(p.m["top"]) == string(top) && string(p.m["tools"]) == string(b)
	p.m["top"], p.m["tools"] = top, b
	p.mu.Unlock()
	if !same {
		p.save()
	}
}

// vmScrollIDs name the inventory's tree and page: their scroll belongs to
// the connection's place (place.inv), not to the screen's.
var vmScrollIDs = []string{"vmInvTree", "vmDrawerBody"}

// KeepScroll is placeKeepScroll: where the parts of the screen key names
// were when it was left (place.scroll[key]).
func (p *Places) KeepScroll(key string, root ui.Widget) {
	list := ui.ScrollPlaces(root, vmScrollIDs...)
	all := map[string]json.RawMessage{}
	_ = json.Unmarshal(p.Raw("scroll"), &all)
	if len(list) == 0 && all[key] == nil {
		return
	}
	delete(all, key)
	if len(list) > 0 {
		var out [][]any
		for _, s := range list {
			out = append(out, []any{s.Path, s.Top, 0})
		}
		all[key], _ = json.Marshal(out)
	}
	p.SetRaw("scroll", all)
}

// Scroll is place.scroll[key].
func (p *Places) Scroll(key string) []ui.ScrollPlace {
	var all map[string][][]any
	_ = json.Unmarshal(p.Raw("scroll"), &all)
	var out []ui.ScrollPlace
	for _, x := range all[key] {
		if len(x) < 2 {
			continue
		}
		path, _ := x[0].(string)
		top, _ := x[1].(float64)
		if path != "" && top > 0 {
			out = append(out, ui.ScrollPlace{Path: path, Top: top})
		}
	}
	return out
}

// ArriveScroll is placeArrive: it scrolls the screen root back to key's
// place, again while it fills in, as long as current says it still shows.
func (p *Places) ArriveScroll(x *ui.Ctx, key string, root ui.Widget, post func(func()), current func() bool) {
	list := p.Scroll(key)
	if len(list) == 0 {
		return
	}
	r := ui.NewScrollRestore(root, list)
	r.Try(x)
	for _, ms := range []int{60, 150, 500, 1200, 2500} {
		time.AfterFunc(time.Duration(ms)*time.Millisecond, func() {
			post(func() {
				if current() {
					r.Try(x)
				}
			})
		})
	}
}

// PlaceKey names the screen shown in place.scroll, as the page does.
func PlaceKey(area, tool string) string {
	if area == "report" {
		return "tab:report"
	}
	return "tool:" + tool
}
