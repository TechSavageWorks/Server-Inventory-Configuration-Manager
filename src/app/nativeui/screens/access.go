package screens

import (
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// What a screen reader is told about the controls that draw several places
// to press, or a state, by themselves (ui.AccParter).

func accOne(r ui.Rect, role ui.AccRole, name string, on, off bool) []ui.AccPart {
	return []ui.AccPart{{Role: role, Name: name, At: r, Picked: on, Disabled: off}}
}

func accTick(r ui.Rect, name string, on, off bool) []ui.AccPart {
	p := ui.AccPart{Role: ui.AccCheck, Name: name, At: r, Tick: ui.AccOff, Disabled: off}
	if on {
		p.Tick = ui.AccOn
	}
	return []ui.AccPart{p}
}

func (r *radioOpt) AccParts(*ui.Ctx) []ui.AccPart {
	return accOne(r.Bounds, ui.AccRadio, r.Text, r.On, r.Disabled)
}

func (r *ptRow) AccParts(*ui.Ctx) []ui.AccPart {
	return accOne(r.Bounds, ui.AccRadio, strings.TrimSpace(r.When+" "+r.Desc+" "+r.Size), r.On, r.OnPick == nil)
}

func (p *pickRow) AccParts(*ui.Ctx) []ui.AccPart {
	out := accOne(p.Bounds, ui.AccRadio, p.Title, p.On, p.Disabled)
	out[0].Help = strings.TrimSpace(p.Text + " " + p.Note)
	return out
}

func (p *mvPick) AccParts(*ui.Ctx) []ui.AccPart {
	return accOne(p.Bounds, ui.AccRadio, p.text, p.on, p.Disabled)
}

func (b *nrpChoice) AccParts(*ui.Ctx) []ui.AccPart {
	out := accOne(b.Bounds, ui.AccRadio, b.title, b.on, b.onPick == nil)
	out[0].Help = b.desc
	return out
}

func (b *trWindow) AccParts(*ui.Ctx) []ui.AccPart {
	return accOne(b.Bounds, ui.AccRadio, b.text, b.on, false)
}

func (c *trChoice) AccParts(*ui.Ctx) []ui.AccPart {
	out := accOne(c.Bounds, ui.AccRadio, c.label+", "+c.value, c.on, c.onClick == nil)
	out[0].Help = c.detail
	return out
}

func (b *vrFilter) AccParts(*ui.Ctx) []ui.AccPart {
	return accOne(b.Bounds, ui.AccRadio, "", b.on, b.onClick == nil)
}

func (p *drivePill) AccParts(*ui.Ctx) []ui.AccPart {
	return accOne(p.Bounds, ui.AccRadio, p.Text, p.On, false)
}

func (t *toggleSw) AccParts(*ui.Ctx) []ui.AccPart {
	return accTick(t.Bounds, t.Label, t.On, t.Disabled)
}

func (c *setCard) AccParts(*ui.Ctx) []ui.AccPart {
	out := accTick(c.Bounds, c.Title, c.Checked, c.Disabled)
	out[0].Help = c.Text
	return out
}

func (c *catCard) AccParts(*ui.Ctx) []ui.AccPart {
	return accTick(c.Bounds, c.Label, c.On, c.Disabled)
}

func (v *ViewPills) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for i, r := range v.rects {
		if i < len(v.Items) {
			out = append(out, accOne(r, ui.AccTab, v.Items[i][1], v.Items[i][0] == v.Selected, false)...)
		}
	}
	return out
}

func (n *vrNav) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for i, r := range n.rects {
		if i < len(n.items) {
			out = append(out, accOne(r, ui.AccTab, n.items[i][1], n.items[i][0] == n.active, n.disabled || n.onPick == nil)...)
		}
	}
	return out
}

func (w *srvSwitch) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for i, r := range w.rects {
		if i < len(w.Items) {
			p := accOne(r, ui.AccTab, w.Items[i], i == w.Active, false)[0]
			if i < len(w.Badges) {
				p.Help = w.Badges[i]
			}
			out = append(out, p)
		}
	}
	return out
}

func (s *dxStrip) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for i, r := range s.rects {
		if i < len(s.Items) {
			it := s.Items[i]
			out = append(out, accOne(r, ui.AccTab, strings.TrimSpace(it.Label+" "+it.Count), it.ID == s.Active, false)...)
		}
	}
	return out
}

func (s *dsSwitch) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for i, it := range s.Items {
		out = append(out, accOne(s.item(i), ui.AccTab, it[1], i == s.Active, false)...)
	}
	return out
}

func (t *vmConnTabs) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for _, s := range t.spots {
		role := ui.AccTab
		if s.add != "" {
			role = ui.AccButton
		}
		p := accOne(s.r, role, "", s.sel, s.disabled)[0]
		p.Help = s.tip
		out = append(out, p)
		if !s.close.Empty() {
			c := accOne(s.close, ui.AccButton, s.closeTip, false, s.closeOff)[0]
			if c.Name == "" {
				c.Name = "Close " + s.server
			}
			out = append(out, c)
		}
	}
	return out
}

func (s *growStrip) AccParts(*ui.Ctx) (out []ui.AccPart) {
	if s.total <= 0 {
		return nil
	}
	for _, pc := range s.order() {
		on := s.selected != nil && *s.selected == pc.id
		out = append(out, accOne(s.box(pc), ui.AccRadio, pc.label, on, s.onPick == nil)...)
	}
	return out
}

func (n *setNav) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for i, r := range n.rects {
		if i < len(n.items) {
			out = append(out, accOne(r, ui.AccTab, n.items[i].label, n.items[i].id == n.s.tab, false)...)
		}
	}
	if n.s.o.OpenAlerts != nil {
		out = append(out, accOne(n.alert, ui.AccButton, "", false, false)...)
	}
	return out
}

func (g *GoBar) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for i, r := range g.pills {
		if i < len(g.Waves) {
			out = append(out, accOne(r, ui.AccButton, waveName(g.Waves[i].Wave)+": "+g.Waves[i].Verdict, false, g.OnOpen == nil)...)
		}
	}
	return out
}

func (p *actPop) AccParts(x *ui.Ctx) (out []ui.AccPart) {
	for i, row := range p.rows() {
		out = append(out, ui.AccPart{Role: ui.AccMenuItem, Name: row.it.Name, Help: row.it.Meta, At: row.r, Active: i == p.hover})
	}
	if r := p.linkRect(x); !r.Empty() {
		out = append(out, ui.AccPart{Role: ui.AccMenuItem, At: r, Active: p.hover == -2})
	}
	return out
}

func (p *appMenuPop) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for _, row := range p.rows() {
		if row.item == nil {
			continue
		}
		it := row.item
		a := ui.AccPart{Role: ui.AccMenuItem, Name: it.Text, Help: strings.TrimSpace(it.Kbd + " " + it.Why), At: row.r, Disabled: it.Disabled, Active: row.index == p.active}
		if it.Checked {
			a.Tick = ui.AccOn
		}
		out = append(out, a)
	}
	return out
}

func (p *CmdPalette) AccParts(*ui.Ctx) (out []ui.AccPart) {
	for _, row := range p.rows {
		r := ui.Rect{X: p.listR.X, Y: p.listR.Y + row.y - p.scroll, W: p.listR.W, H: row.h}
		if row.item < 0 || r.Bottom() < p.listR.Y || r.Y > p.listR.Bottom() {
			continue
		}
		it := p.items[row.item]
		out = append(out, ui.AccPart{Role: ui.AccRow, Name: it.Title, Help: strings.TrimSpace(it.Group + " " + it.Sub + " " + it.Hint), At: r, Picked: row.item == p.active, Active: row.item == p.active})
	}
	return out
}
