package screens

import (
	"context"
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// rpcoSum is rpcoSummary: a job's cutover plan, one line per choice. The
// Cut over window's Review shows it for the cutover about to start, and the
// job's Cutover readiness card (ready) shows it with each line opening the
// settings; after the cutover (post) the card shows the checklist and the
// moved server's own checks.
type rpcoSum struct {
	r             *Replicate
	agent, job    string
	box           *ui.Box
	ready, post   bool
	down, restart *ui.Checkbox
	// edit opens what a line is about; again redraws after a read.
	edit, again func()
}

func (q *rpcoSum) add(title, label, tone string) {
	row := rpcoRowW(title, label, tone)
	if q.edit != nil {
		row = newPressRow(title+": "+label, row, q.edit)
	}
	q.box.Children = append(q.box.Children, row)
}

// postRows are the card's lines after the cutover.
func (q *rpcoSum) postRows(e *RpcoEntry) {
	n := 0
	if e != nil {
		for _, on := range rpcoDefault(*e).Checked {
			if on {
				n++
			}
		}
	}
	word := "Verify replacement"
	if n > 0 {
		word = fmt.Sprintf("%d confirmed", n)
	}
	q.add("Post-cutover checklist", word, "check")
	c := &rpcoCtx{r: q.r, agent: q.agent, id: q.job}
	ac := acCached(c.acKey())
	if ac == nil || q.r.Now().Sub(ac.At) > 2*time.Minute {
		c.acFetch(nil, func(*acAnswer) { q.again() })
	}
	switch {
	case ac == nil:
		q.add("Moved server checks", "Checking", "auto")
	case ac.Err != "":
		q.add("Moved server checks", "Could not check: "+ac.Err, "check")
	default:
		bad, ok := 0, 0
		for _, x := range ac.Checks {
			switch x.Result {
			case "fail":
				bad++
			case "pass":
				ok++
			}
		}
		tone := "check"
		word := fmt.Sprintf("%d of %d pass", ok, len(ac.Checks))
		if bad > 0 {
			word, tone = fmt.Sprintf("%d failed", bad), "stop"
		} else if ok == len(ac.Checks) {
			tone = "ok"
		}
		q.add("Moved server checks", word, tone)
	}
}

func (q *rpcoSum) draw(e *RpcoEntry) {
	r := q.r
	_, j, ok := r.job(q.agent, q.job)
	if !ok {
		return
	}
	q.box.Children = nil
	add := q.add
	if q.post {
		q.postRows(e)
		r.relayout()
		return
	}
	if e == nil {
		add("Cutover settings", "Checking", "auto")
		r.relayout()
		return
	}
	p, s, st := rpcoDefault(*e), e.Settings, e.Status
	pv := st.Preview
	approved := s.Approved != "" && pv != nil && s.Approved == pv.Hash && pv.Block == ""
	live := r.net.livePlanFor(q.agent, j)
	if p.Name == "target" || p.Name == "new" {
		add("Computer name", "Rename to "+p.NewName+" after the move", "check")
	}
	switch p.Network {
	case "keep":
		add("Network", "Keep address", "ok")
	case "change":
		add("Network", "Configure "+p.Address, "check")
	default:
		add("Network", "Decide at cutover", "check")
	}
	dns, dnsTone := "Review and approve", "check"
	switch {
	case !s.Enabled:
		dns, dnsTone = "No update", ""
	case st.State == "failed":
		dns = "Review error"
	case pv != nil && pv.Block != "":
		dns = "Review records"
	case approved && s.Auto:
		dns, dnsTone = "Approved - automatic", "auto"
	case approved:
		dns, dnsTone = "Approved - manual", "ok"
	}
	add("DNS records", dns, dnsTone)
	storage := map[string]string{"match": "Match after startup", "custom": "Custom limits", "review": "Review after startup", "skip": "Leave unchanged", "later": "Decide at cutover"}[p.Storage]
	stTone := "check"
	if p.Storage == "skip" {
		stTone = ""
	}
	add("Shadow copies", storage, stTone)
	if p.Target != "" && p.Target != r.vssTarget(j) {
		add("Target changed", "Review settings", "check")
	}
	if q.ready {
		rb := "Not applicable"
		switch {
		case st.Record != "" && !st.Undone:
			rb = "Original records saved"
		case s.Enabled:
			rb = "Saved before changes"
		}
		add("DNS rollback", rb, "")
	} else {
		if live != nil {
			add("Final synchronization", "Disk and file copies", "auto")
		} else {
			add("Final synchronization", "Final round", "auto")
		}
		src := "source server"
		if a, ok := r.agent(q.agent); ok {
			src = svcName(a)
		}
		add("Source server", src, "")
		svc := strings.Join(j.Spec.StopServices, ", ")
		if svc == "" {
			svc = "None selected"
		}
		add("Services to stop", svc, "")
		down := j.Spec.ShutdownAfterCutover
		if live != nil {
			down = q.down.Checked
		}
		add("Shut down source", map[bool]string{true: "Automatic", false: "Manual"}[down], "")
		start := "Manual"
		if live != nil && q.restart.Checked {
			start = "Automatic restart"
		}
		add("Start replacement", start, "")
		add("After startup", "Verify services and backups", "check")
	}
	q.serviceRows(j)
	r.relayout()
}

// serviceRows is rpcoServiceRows: each service the cutover stops as its
// agent reads it now, and the ones someone stopped by hand (rule 291).
func (q *rpcoSum) serviceRows(j RpJob) {
	r := q.r
	names := j.Spec.StopServices
	if len(names) == 0 {
		return
	}
	add := func(title, label, tone string) { q.box.Children = append(q.box.Children, rpcoRowW(title, label, tone)) }
	if r.svcCache == nil {
		r.svcCache = map[string]*rpcoSvcHit{}
	}
	hit := r.svcCache[q.agent]
	fresh := hit != nil && hit.loaded && r.Now().Sub(hit.at) < time.Minute
	if !fresh {
		if hit == nil || !hit.busy {
			if hit == nil {
				hit = &rpcoSvcHit{}
				r.svcCache[q.agent] = hit
			}
			hit.busy = true
			agent := q.agent
			go func() {
				ctx, c := context.WithTimeout(context.Background(), time.Minute)
				defer c()
				var out struct {
					Services        []rpcoSvcRow `json:"services"`
					RestoresStopped bool         `json:"restoresStopped"`
				}
				err := r.api.Post(ctx, "/api/repl/agent", map[string]any{"action": "services", "id": agent}, &out)
				r.onUI(func() {
					h := &rpcoSvcHit{at: r.Now(), loaded: true, rows: map[string]rpcoSvcRow{}, restores: out.RestoresStopped}
					if err != nil {
						h.err = err.Error()
					}
					for _, s := range out.Services {
						h.rows[strings.ToLower(s.Name)] = s
					}
					r.svcCache[agent] = h
					q.again()
				})
			}()
		}
		if !hit.loaded {
			add("Source services", "Checking", "auto")
			return
		}
	}
	if hit.err != "" {
		add("Source services", "Could not read: "+hit.err, "check")
		return
	}
	js := j.Status.State
	quiet := js == "cutting-over" || js == "cut-over"
	var byHand []string
	if !quiet {
		for _, n := range names {
			if strings.EqualFold(hit.rows[strings.ToLower(n)].State, "stopped") {
				byHand = append(byHand, n)
			}
		}
	}
	if len(byHand) > 0 {
		lead := fmt.Sprintf("%d services were", len(byHand))
		if len(byHand) == 1 {
			lead = "1 service was"
		}
		t := "Start them on the old server before Cut over, or update its agent so the app starts them"
		if hit.restores {
			t = "The app will still check and start them on the new server"
		}
		add(lead+" already stopped by someone", t, "check")
	}
	for _, n := range names {
		row := hit.rows[strings.ToLower(n)]
		label := row.State
		if label == "" {
			label = "Not found"
		}
		if row.State != "" && row.StartType != "" && !strings.EqualFold(row.State, "running") {
			label += ", starts " + strings.ToLower(row.StartType)
		}
		if row.Usual != "" && !quiet {
			label += " (usually " + strings.ToLower(row.Usual)
			if hit.restores {
				label += "; set back at Cut over"
			}
			label += ")"
		}
		tone := "check"
		if strings.EqualFold(row.State, "running") && row.Usual == "" {
			tone = "ok"
		}
		add(n+" on the source", label, tone)
	}
}

// pressRow is a line that opens something (button.rpco-row).
type pressRow struct {
	ui.Node
	run func()
}

func newPressRow(label string, child ui.Widget, run func()) *pressRow {
	p := &pressRow{run: run}
	p.Children = []ui.Widget{child}
	p.Focusable, p.Cursor, p.Label = true, ui.CursorHand, label
	return p
}

func (p *pressRow) Measure(x *ui.Ctx, a ui.Size) ui.Size { return ui.MeasureOf(x, p.Children[0], a) }
func (p *pressRow) Layout(x *ui.Ctx, r ui.Rect) {
	p.Bounds = r
	p.Children[0].Layout(x, r)
}
func (p *pressRow) Paint(x *ui.Ctx, c ui.Canvas) {
	if x.Hovered(p) {
		c.FillRect(p.Bounds, ui.Hex("#4682dc").WithAlpha(0.09))
	}
	ui.PaintChildren(x, c, &p.Node)
	if x.FocusVisible(p) {
		c.StrokeRoundRect(p.Bounds, 4, 2, x.Theme.Accent.WithAlpha(0.5))
	}
}
func (p *pressRow) Event(x *ui.Ctx, e *ui.Event) bool {
	return (&ui.Button{OnClick: p.run, Node: p.Node}).Event(x, e)
}
