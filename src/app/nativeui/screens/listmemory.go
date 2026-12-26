package screens

import (
	"encoding/json"
	"math"

	ui "serverinventory/src/app/nativeui"
)

// listMemory keeps a list's column widths and sort in the remembered
// places under the page's table key (place.colw[key], place.sort[key]), so
// both windows show the list the same way.
type listMemory struct {
	places func() *Places
	key    func() string
	// own holds them for this run while there are no places.
	widths map[string]float64
	title  string
	desc   bool
}

// remember gives l the page table key's widths and sort.
func remember(l *ui.List, key string, places func() *Places) {
	l.Memory = &listMemory{places: places, key: func() string { return key }}
}

// ServeTables makes every small table remember its sort and widths here
// too, and the account fields the names typed into them.
func (p *Places) ServeTables() {
	acctPlaces = p
	ui.TableMemory = func(key string) ui.ListMemory {
		return &listMemory{places: func() *Places { return p }, key: func() string { return key }}
	}
}

// saved is the store; nil keeps them for this run only.
func (m *listMemory) saved() *Places {
	if m.places == nil {
		return nil
	}
	return m.places()
}

func (m *listMemory) ListWidths() map[string]float64 {
	if p := m.saved(); p != nil {
		return p.listWidths(m.key())
	}
	return m.widths
}

func (m *listMemory) SetListWidths(w map[string]float64) {
	m.widths = w
	if p := m.saved(); p != nil {
		p.setListWidths(m.key(), w)
	}
}

func (m *listMemory) ListSort() (string, bool) {
	if p := m.saved(); p != nil {
		return p.listSort(m.key())
	}
	return m.title, m.desc
}

func (m *listMemory) SetListSort(title string, desc bool) {
	m.title, m.desc = title, desc
	if p := m.saved(); p != nil {
		p.setListSort(m.key(), title, desc)
	}
}

func (p *Places) readWidths() {
	if p.widths != nil {
		return
	}
	p.widths = map[string]map[string]float64{}
	var all map[string]json.RawMessage
	_ = json.Unmarshal(p.m["colw"], &all)
	for k, raw := range all {
		var cols map[string]json.RawMessage
		_ = json.Unmarshal(raw, &cols)
		w := map[string]float64{}
		for label, v := range cols {
			var n json.Number
			if json.Unmarshal(v, &n) != nil {
				continue
			}
			if f, err := n.Float64(); err == nil && f >= 24 && f <= 4000 && len(label) < 120 {
				w[label] = math.Round(f)
			}
		}
		if len(w) > 0 {
			p.widths[k] = w
		}
	}
}

func (p *Places) listWidths(key string) map[string]float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.readWidths()
	return p.widths[key]
}

func (p *Places) setListWidths(key string, w map[string]float64) {
	p.mu.Lock()
	p.readWidths()
	if len(w) == 0 {
		delete(p.widths, key)
	} else {
		p.widths[key] = w
	}
	p.m["colw"], _ = json.Marshal(p.widths)
	p.mu.Unlock()
	p.save()
}

// listSort is place.sort[key], [title, 1 or -1].
func (p *Places) listSort(key string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sorts == nil {
		p.sorts = map[string]listSorted{}
		var all map[string]json.RawMessage
		_ = json.Unmarshal(p.m["sort"], &all)
		for k, raw := range all {
			var one []json.RawMessage
			var title string
			var dir int
			if json.Unmarshal(raw, &one) == nil && len(one) >= 2 && json.Unmarshal(one[0], &title) == nil && json.Unmarshal(one[1], &dir) == nil && (dir == 1 || dir == -1) {
				p.sorts[k] = listSorted{title, dir < 0}
			}
		}
	}
	s := p.sorts[key]
	return s.title, s.desc
}

func (p *Places) setListSort(key, title string, desc bool) {
	p.mu.Lock()
	all := map[string]json.RawMessage{}
	_ = json.Unmarshal(p.m["sort"], &all)
	if title == "" {
		delete(all, key)
	} else {
		dir := 1
		if desc {
			dir = -1
		}
		all[key], _ = json.Marshal([]any{title, dir})
	}
	p.m["sort"], _ = json.Marshal(all)
	p.sorts = nil
	p.mu.Unlock()
	p.save()
}

type listSorted struct {
	title string
	desc  bool
}
