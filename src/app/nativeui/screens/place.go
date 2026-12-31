package screens

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Places is the page's remembered places (ui-place.json through
// /api/ui-place), shared with the page so a choice made in either window
// is kept for this Windows account. The page saves the whole object, so
// Places reads it first and writes back every key it did not change.
type Places struct {
	api API
	mu  sync.Mutex
	m   map[string]json.RawMessage
	ok  bool
	// panes are the details panes read from m so far (Pane).
	panes map[string]ui.PaneState
	// widths are place.colw as read from m so far (listMemory).
	widths map[string]map[string]float64
	sorts  map[string]listSorted
	// After schedules a save; tests run it at once.
	After func(time.Duration, func())
	timer *time.Timer
}

// NewPlaces makes the store; call Load before reading it.
func NewPlaces(api API) *Places { return &Places{api: api, m: map[string]json.RawMessage{}} }

// Load reads the saved places, once: screens call it as they open, and a
// second reading would undo what changed since and is not saved yet, such as
// the screen just opened (migration lab, point 354). Until it succeeds nothing
// is saved, so a slow start never overwrites them with empty ones (as
// placeLoad).
func (p *Places) Load() error {
	p.mu.Lock()
	done := p.ok
	p.mu.Unlock()
	if done {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out struct {
		Place map[string]json.RawMessage `json:"place"`
	}
	if err := p.api.Get(ctx, "/api/ui-place", &out); err != nil {
		return err
	}
	p.mu.Lock()
	if !p.ok { // another screen's reading may have come first
		if out.Place != nil {
			p.m = out.Place
		}
		p.ok, p.panes, p.widths, p.sorts = true, nil, nil, nil
	}
	p.mu.Unlock()
	return nil
}

// Cols is place.cols[key]: the columns chosen on or off by hand.
func (p *Places) Cols(key string) map[string]bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	var all map[string]map[string]bool
	_ = json.Unmarshal(p.m["cols"], &all)
	out := map[string]bool{}
	for k, v := range all[key] {
		out[k] = v
	}
	return out
}

// SetCols replaces place.cols[key] (an empty map removes it) and saves.
func (p *Places) SetCols(key string, cols map[string]bool) {
	p.mu.Lock()
	all := map[string]map[string]bool{}
	_ = json.Unmarshal(p.m["cols"], &all)
	if len(cols) == 0 {
		delete(all, key)
	} else {
		all[key] = cols
	}
	b, _ := json.Marshal(all)
	p.m["cols"] = b
	p.mu.Unlock()
	p.save()
}

// Pick is place.pick[key] (a remembered choice such as the Jobs view).
func (p *Places) Pick(key string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var all map[string]any
	_ = json.Unmarshal(p.m["pick"], &all)
	s, _ := all[key].(string)
	return s
}

// SetPick sets place.pick[key] and saves.
func (p *Places) SetPick(key, value string) {
	p.mu.Lock()
	p.pick(key, value)
	if key == "srv" {
		var tools map[string]any
		_ = json.Unmarshal(p.m["tools"], &tools)
		if id, _ := tools["discovery"].(string); placeTools["discovery"][id] == "server" {
			tools["discovery"] = value
			p.m["tools"], _ = json.Marshal(tools)
		}
	}
	p.mu.Unlock()
	p.save()
}

// pick sets place.pick[key]; the caller holds the lock.
func (p *Places) pick(key, value string) {
	all := map[string]any{}
	_ = json.Unmarshal(p.m["pick"], &all)
	if value == "" {
		delete(all, key)
	} else {
		all[key] = value
	}
	p.m["pick"], _ = json.Marshal(all)
}

// tabOrderStrips and tabOrderTabs are how many strips and tabs a saved order may name (tmSave).
const (
	tabOrderStrips = 50
	tabOrderTabs   = 64
)

// Order is place.order[key]: the order a strip's tabs were put in, nil
// while they stand in their original one.
func (p *Places) Order(key string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var all map[string][]string
	_ = json.Unmarshal(p.m["order"], &all)
	return all[key]
}

// SetOrder replaces place.order[key] (nil puts back the original order)
// and saves.
func (p *Places) SetOrder(key string, ids []string) {
	p.mu.Lock()
	all := map[string][]string{}
	_ = json.Unmarshal(p.m["order"], &all)
	delete(all, key)
	if len(ids) > 0 {
		if len(ids) > tabOrderTabs {
			ids = ids[:tabOrderTabs]
		}
		if len(all) >= tabOrderStrips {
			keys := make([]string, 0, len(all))
			for k := range all {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			delete(all, keys[0])
		}
		all[key] = ids
	}
	b, _ := json.Marshal(all)
	p.m["order"] = b
	p.mu.Unlock()
	p.save()
}

// TabMover makes the strip whose order is kept under key movable. ids are
// the tabs shown, in the order shown.
func (p *Places) TabMover(key string, ids func() []string, rects func() []ui.Rect) *ui.TabMover {
	return &ui.TabMover{
		Rects: rects,
		Move:  func(from, to int) { p.SetOrder(key, ui.MoveID(ids(), from, to)) },
		Saved: func() bool { return len(p.Order(key)) > 0 },
		Reset: func() { p.SetOrder(key, nil) },
	}
}

// Seen is place.info[key]: something shown once, kept across restarts.
// known is false until the saved places were read.
func (p *Places) Seen(key string) (seen, known bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var all map[string]json.RawMessage
	_ = json.Unmarshal(p.m["info"], &all)
	_, seen = all[key]
	return seen, p.ok
}

// SetSeen sets place.info[key] and saves.
func (p *Places) SetSeen(key string) {
	p.mu.Lock()
	all := map[string]json.RawMessage{}
	_ = json.Unmarshal(p.m["info"], &all)
	all[key] = json.RawMessage("1")
	b, _ := json.Marshal(all)
	p.m["info"] = b
	p.mu.Unlock()
	p.save()
}

// save posts the places 1.2 s after the last change, as placeSave.
func (p *Places) save() {
	p.mu.Lock()
	ok, after := p.ok, p.After
	if ok && after == nil {
		if p.timer != nil {
			p.timer.Stop()
		}
		p.timer = time.AfterFunc(1200*time.Millisecond, p.post)
	}
	p.mu.Unlock()
	if ok && after != nil {
		after(1200*time.Millisecond, p.post)
	}
}

// Flush saves a change that still waits for its moment: the window closes
// (a tool opened just before was forgotten; migration lab, point 354).
func (p *Places) Flush() {
	p.mu.Lock()
	waits := p.timer != nil && p.timer.Stop()
	p.mu.Unlock()
	if waits {
		p.post()
	}
}

func (p *Places) post() {
	p.mu.Lock()
	body := map[string]json.RawMessage{}
	for k, v := range p.m {
		body[k] = v
	}
	if _, has := body["schema"]; !has {
		body["schema"] = json.RawMessage("1")
	}
	p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = p.api.Post(ctx, "/api/ui-place", body, nil)
}

// Raw is one top-level remembered value as JSON (nil when none).
func (p *Places) Raw(key string) json.RawMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append(json.RawMessage(nil), p.m[key]...)
}

// SetRaw replaces one top-level remembered value and saves.
func (p *Places) SetRaw(key string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	p.mu.Lock()
	p.m[key], p.panes, p.widths, p.sorts = b, nil, nil, nil
	p.mu.Unlock()
	p.save()
}
