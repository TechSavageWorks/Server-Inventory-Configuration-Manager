package screens

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strings"
	"sync"

	ui "serverinventory/src/app/nativeui"
)

// The roles of a server known only by its name (rolesByName): the page keeps
// the last plans and the last platform inventory it read, and every list that
// names a server looks its roles up there.

type roleBook struct {
	mu       sync.Mutex
	plansRaw []byte
	plans    map[string]vmRoles
	inv      map[string]vmRoles
	byID     map[string]vmRoles
}

var roleNames roleBook

// notePlans keeps the roles of the plans' VMs from a GET /api/plans answer.
func (b *roleBook) notePlans(raw []byte) {
	b.mu.Lock()
	same := b.plans != nil && bytes.Equal(raw, b.plansRaw)
	b.mu.Unlock()
	if same {
		return
	}
	var v struct {
		Plans []struct {
			VMs []struct {
				Name    string    `json:"name"`
				Roles   []string  `json:"roles"`
				RoleWhy string    `json:"roleWhy"`
				Found   []RoleHit `json:"found"`
			} `json:"vms"`
		} `json:"plans"`
	}
	if readJSON(raw, &v) != nil {
		return
	}
	m := map[string]vmRoles{}
	for _, p := range v.Plans {
		for _, x := range p.VMs {
			n := strings.ToLower(x.Name)
			if _, ok := m[n]; !ok && (x.Found != nil || x.Roles != nil) {
				m[n] = rolesOfServer(x.Roles, x.RoleWhy, x.Found)
			}
		}
	}
	b.mu.Lock()
	b.plans, b.plansRaw = m, append([]byte(nil), raw...)
	b.mu.Unlock()
}

// noteInventory keeps the roles of the VMs of a GET /api/vmware/inventory
// answer.
func (b *roleBook) noteInventory(raw []byte) {
	d := jvParse(raw)
	if d == nil {
		return
	}
	m, ids := map[string]vmRoles{}, map[string]vmRoles{}
	for _, vm := range d.o("inventory").a("vms") {
		n, r := strings.ToLower(vm.s("name")), rolesOfVM(vm)
		if _, ok := m[n]; !ok {
			m[n] = r
		}
		ids[vm.s("id")] = r
	}
	b.mu.Lock()
	b.inv, b.byID = m, ids
	b.mu.Unlock()
}

// of is rolesByName.
func (b *roleBook) of(name string) vmRoles {
	n := strings.ToLower(name)
	b.mu.Lock()
	defer b.mu.Unlock()
	if r, ok := b.plans[n]; ok {
		return r
	}
	return b.inv[n]
}

// ofVM is the roles of an inventory VM by its id.
func (b *roleBook) ofVM(id string) vmRoles {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.byID[id]
}

// rolesOfServer is the page's function of that name: what the server sent for a plan VM or a
// row. A name guess is only a suggestion.
func rolesOfServer(roles []string, why string, found []RoleHit) vmRoles {
	r := vmRoles{why: why}
	switch {
	case found != nil:
		for _, h := range found {
			r.hits = append(r.hits, vmRoleHit{h.Role, h.Evidence})
		}
	case strings.HasPrefix(why, "Named like"):
		r.suggest = roles
	default:
		for _, k := range roles {
			r.hits = append(r.hits, vmRoleHit{strings.ToLower(k), ""})
		}
	}
	return r.once()
}

// rolesOfRow is rolesOf for a row of Jobs.
func rolesOfRow(r JobRow) vmRoles {
	if r.Found != nil || r.Roles != nil {
		return rolesOfServer(r.Roles, r.RoleWhy, r.Found)
	}
	return roleNames.of(r.Name)
}

// once keeps each known role once, in the page's order.
func (r vmRoles) once() vmRoles {
	seen := map[string]bool{}
	var hits []vmRoleHit
	for _, h := range r.hits {
		if _, ok := ui.RoleKinds[h.role]; ok && !seen[h.role] {
			seen[h.role] = true
			hits = append(hits, h)
		}
	}
	rank := map[string]int{}
	for i, k := range vmRoleOrder {
		rank[k] = i
	}
	sort.SliceStable(hits, func(i, j int) bool { return rank[hits[i].role] < rank[hits[j].role] })
	r.hits = hits
	var sug []string
	for _, k := range r.suggest {
		if _, ok := ui.RoleKinds[k]; ok && !seen[k] {
			sug = append(sug, k)
		}
	}
	r.suggest = sug
	return r
}

// roleSpace is the room the short badges of roles take after a name.
func roleSpace(x *ui.Ctx, roles vmRoles) float64 {
	w := 0.0
	for _, h := range roles.hits {
		w += ui.NewRoleBadge(h.role, false).Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W + 6
	}
	return w
}

// paintRolesAt paints the short badges from px on, as many as fit the cell
// (roleAfter in a list row), and returns where the next thing starts.
func paintRolesAt(x *ui.Ctx, c ui.Canvas, roles vmRoles, px float64, cell ui.Rect, spot func(ui.Rect, string)) float64 {
	for _, h := range roles.hits {
		ch := ui.NewRoleBadge(h.role, false)
		s := ch.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)})
		if px+s.W > cell.Right() {
			break
		}
		ch.Layout(x, ui.Rect{X: px, Y: cell.Y + (cell.H-s.H)/2, W: s.W, H: s.H})
		ch.Paint(x, c)
		if spot != nil {
			spot(ch.Bounds, roles.tip(h))
		}
		px += s.W + 6
	}
	return px
}

// tip is what a role badge says: the role, what showed it and why it counts.
func (r vmRoles) tip(h vmRoleHit) string {
	t := ui.RoleKinds[h.role].Name
	if h.evidence != "" {
		t += ": " + h.evidence
	}
	if r.why != "" {
		t += ". " + r.why
	}
	return t
}

// tipSpots remembers what the parts of a column's painted cells say.
type tipSpots map[string][]tipSpot

type tipSpot struct {
	at   ui.Rect
	text string
}

func (s tipSpots) add(key string, at ui.Rect, text string) {
	s[key] = append(s[key], tipSpot{at, text})
}

// under is the text of the part of key's cell at p.
func (s tipSpots) under(key string, p ui.Point) string {
	for _, t := range s[key] {
		if t.at.Contains(p) {
			return t.text
		}
	}
	return ""
}

// withRoles draws a name column as the name with its role badges after it.
func withRoles(col *ui.ListColumn, roles func(key string) vmRoles, after ...func(key string) *ui.Chip) *ui.ListColumn {
	return withRolesNote(col, roles, nil, after...)
}

// withRolesNote is withRoles with small muted words after the badges, and
// their tooltip. They and the name share what room there is.
func withRolesNote(col *ui.ListColumn, roles func(key string) vmRoles, note func(key string) (text, tip string), after ...func(key string) *ui.Chip) *ui.ListColumn {
	noteOf := func(k string) (string, string) {
		if note == nil {
			return "", ""
		}
		return note(k)
	}
	noteFont := func(x *ui.Ctx) ui.Font { return x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightNormal) }
	font := func(x *ui.Ctx) ui.Font {
		if col.Mono {
			return x.Theme.MonoFont(12.5, col.Weight)
		}
		return x.Theme.SansFont(x.FzSize(12.5, 10.5), col.Weight)
	}
	spots := tipSpots{}
	col.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		if t := spots.under(k, p); t != "" {
			return t
		}
		return col.Text(k)
	}
	col.FitW = func(x *ui.Ctx, k string) float64 {
		// .dp-name is at most clamp(140px, 18vw, 300px).
		most := math.Max(140, math.Min(300, 0.18*x.ViewW()))
		w := math.Min(most, x.Measure(font(x), col.Text(k)).W) + 4 + roleSpace(x, roles(k))
		for _, a := range after {
			if ch := a(k); ch != nil {
				w += ch.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W + 6
			}
		}
		if t, _ := noteOf(k); t != "" {
			w += x.Measure(noteFont(x), t).W + 6
		}
		return w
	}
	col.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		delete(spots, k)
		f, r := font(x), roles(k)
		// What stands after the badges keeps its room; the name gives way.
		var ends []*ui.Chip
		room := cell.W - roleSpace(x, r) - 4
		for _, a := range after {
			if ch := a(k); ch != nil {
				ends = append(ends, ch)
				room -= ch.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W + 6
			}
		}
		words, tip := noteOf(k)
		nameRoom := math.Max(40, room)
		if words != "" {
			// Both keep a part when they don't fit side by side.
			noteW := c.MeasureText(noteFont(x), words).W + 6
			nameRoom = math.Max(40, room-math.Min(noteW, room/2))
		}
		name := ui.TextFits(c, f, col.Text(k), nameRoom)
		ink := x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText)
		if col.BodyInk {
			ink = x.Theme.BodyInk()
		}
		ui.TextCentered(c, f, ink, cell.X, cell, name)
		px := paintRolesAt(x, c, r, cell.X+c.MeasureText(f, name).W+6, cell, func(at ui.Rect, t string) { spots.add(k, at, t) })
		if words != "" {
			left := room - c.MeasureText(f, name).W - 6
			if t := ui.TextFits(c, noteFont(x), words, left); left > 12 && t != "" {
				w := c.MeasureText(noteFont(x), t).W
				ui.TextCentered(c, noteFont(x), x.Theme.Themed(hintInk, ui.TwinText), px, cell, t)
				spots.add(k, ui.Rect{X: px, Y: cell.Y, W: w, H: cell.H}, tip)
				px += w + 6
			}
		}
		for _, ch := range ends {
			w := paintChipAt(x, c, ch, px, cell)
			if w > 0 {
				spots.add(k, ch.Bounds, ch.Tooltip)
				px += w + 6
			}
		}
	}
	return col
}

// headRoles is the badges a details pane's head shows beside its chip
// (dpChips): whole names, with the name-only suggestions.
func headRoles(roles vmRoles) []ui.Widget {
	if b := roles.badges(true); b != nil {
		return b.Children
	}
	return nil
}

// roleAPI passes everything through and keeps the roles its answers name.
type roleAPI struct{ API }

// WithRoles makes every screen's reads of the plans and the inventory feed
// the roles the lists show, and reads both once now.
func WithRoles(api API) API {
	r := roleAPI{api}
	go func() {
		var raw json.RawMessage
		_ = discGet(r, "/api/vmware/inventory", &raw)
		_ = discGet(r, "/api/plans", &raw)
	}()
	return r
}

// Stream is the client's own, for the screens that ask the API for it.
func (r roleAPI) Stream(ctx context.Context, method, path string, body any) (io.ReadCloser, error) {
	s, ok := r.API.(interface {
		Stream(ctx context.Context, method, path string, body any) (io.ReadCloser, error)
	})
	if !ok {
		return nil, errors.New("this connection has no streams")
	}
	return s.Stream(ctx, method, path, body)
}

// Post hears of a one-off task's start (rule 524).
func (r roleAPI) Post(ctx context.Context, path string, body, out any) error {
	err := r.API.Post(ctx, path, body, out)
	if err == nil {
		earlierRun.started(path)
	}
	return err
}

func (r roleAPI) Get(ctx context.Context, path string, out any) error {
	if path != "/api/plans" && path != "/api/vmware/inventory" {
		return r.API.Get(ctx, path, out)
	}
	t := teeJSON{out: out}
	if err := r.API.Get(ctx, path, &t); err != nil {
		return err
	}
	if path == "/api/plans" {
		roleNames.notePlans(t.raw)
	} else {
		roleNames.noteInventory(t.raw)
	}
	return nil
}

// teeJSON keeps an answer as it came while it fills out. The client hears
// of a value of the wrong kind as if out were asked for alone.
type teeJSON struct {
	raw []byte
	out any
}

func (t *teeJSON) UnmarshalJSON(b []byte) error {
	t.raw = append([]byte(nil), b...)
	if t.out == nil {
		return nil
	}
	return readJSON(b, t.out)
}

// bkRoles is the roles of a backup row's VM: by its old name, else by its
// new one.
func bkRoles(v BkVM) vmRoles {
	if r := roleNames.of(v.Name); len(r.hits) > 0 {
		return r
	}
	return roleNames.of(v.shown())
}
