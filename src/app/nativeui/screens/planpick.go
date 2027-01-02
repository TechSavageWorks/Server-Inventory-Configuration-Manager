package screens

import "time"

// planPick is the plan that Open in Jobs asked for (rule 600). It waits for
// the plans to be read, ten seconds at the longest (asShowPlanCard).
type planPick struct {
	id    string
	until time.Time
}

// want asks for a plan; an empty id asks for none.
func (p *planPick) want(id string, now time.Time) { p.id, p.until = id, now.Add(10*time.Second) }

// take is the plan asked for once has says it is there, or "".
func (p *planPick) take(now time.Time, has func(id string) bool) string {
	id := p.id
	if id == "" {
		return ""
	}
	if now.After(p.until) {
		p.id = ""
		return ""
	}
	if !has(id) {
		return ""
	}
	p.id = ""
	return id
}

// Pick shows a plan: its card at the top, its first database with an error or
// a missed cutover, else its first, in the details pane.
func (s *SqlMove) Pick(id string) {
	s.openPlan.want(id, s.Now())
	if s.state != nil {
		s.showPick()
		s.relayout()
	}
}

func (s *SqlMove) showPick() {
	id := s.openPlan.take(s.Now(), func(id string) bool { return s.cards[id] != nil })
	if id == "" {
		return
	}
	s.scroll.ShowTop(s.cards[id])
	for i := range s.state.Plans {
		p := &s.state.Plans[i]
		if p.ID != id || len(p.Databases) == 0 {
			continue
		}
		name := p.Databases[0].Name
		for _, d := range p.Databases {
			if d.Error != "" || d.missed() {
				name = d.Name
				break
			}
		}
		s.paneKey = id + "|" + name
		s.paneRender()
	}
}

// Pick shows a plan: its card at the top.
func (d *DomainControllers) Pick(id string) {
	d.openPlan.want(id, d.Now())
	if d.state != nil {
		d.showPick()
		d.relayout()
	}
}

func (d *DomainControllers) showPick() {
	if id := d.openPlan.take(d.Now(), func(id string) bool { return d.cards[id] != nil }); id != "" {
		d.scroll.ShowTop(d.cards[id])
	}
}
