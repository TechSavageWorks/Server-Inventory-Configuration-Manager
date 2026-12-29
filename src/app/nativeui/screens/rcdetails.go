package screens

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// rcCheckLines is rcDetails' table: every check, failures first, with its
// result, what was expected and found, and why.
func rcCheckLines(rc *RoleCheckNow, size float64) []ui.Widget {
	var out []ui.Widget
	checks := append(rc.Checks[:0:0], rc.Checks...)
	order := map[string]int{"fail": 0, "warn": 1, "pass": 2}
	sort.SliceStable(checks, func(a, b int) bool { return order[checks[a].State] < order[checks[b].State] })
	for _, k := range checks {
		res := map[string]string{"pass": "Passed", "warn": "Look at this", "fail": "Failed"}[k.State]
		if res == "" {
			res = k.State
		}
		if rc.State == "unreached" && k.Name == "Reach Windows" && k.State == "fail" {
			res = "No answer"
		}
		tone := map[string]ui.Tone{"pass": ui.ToneGood, "warn": ui.ToneWarn, "fail": ui.ToneBad}[k.State]
		line := k.Name + ": " + res
		if k.Expected != "" {
			line += "; expected " + k.Expected
		}
		if k.Found != "" {
			line += "; found " + k.Found
		}
		if k.Why != "" {
			line += ". " + k.Why
		}
		l := ui.Text(line, size, ui.WeightNormal, tone)
		l.Wrap = true
		out = append(out, l)
	}
	return out
}

// RcEvidence is the text Copy the evidence puts on the clipboard: every
// check with what was expected and found, and what Windows reported.
func RcEvidence(x map[string]any, now time.Time) string {
	s := func(k string) string { v, _ := x[k].(string); return v }
	var roles []string
	if rs := jvList(x["roles"]); len(rs) > 0 {
		for _, r := range rs {
			if v, ok := r.(string); ok {
				roles = append(roles, v)
			}
		}
	}
	at := FmtWhen(s("finished"), now, false)
	if at == "" {
		at = FmtWhen(s("started"), now, false)
	}
	lines := []string{"Role checks of " + s("vm") + " (" + rcRolesText(roles) + "), " + at, s("message")}
	if cs := jvList(x["checks"]); len(cs) > 0 {
		for _, c := range cs {
			k, _ := c.(map[string]any)
			g := func(n string) string { v, _ := k[n].(string); return v }
			res := map[string]string{"pass": "passed", "warn": "look at this", "fail": "FAILED"}[g("state")]
			if res == "" {
				res = g("state")
			}
			l := "- " + g("name") + ": " + res
			if g("expected") != "" {
				l += "; expected " + g("expected")
			}
			if g("found") != "" {
				l += "; found " + g("found")
			}
			if g("why") != "" {
				l += ". " + g("why")
			}
			lines = append(lines, l)
		}
	}
	if raw, ok := x["raw"]; ok && raw != nil {
		b, _ := json.MarshalIndent(raw, "", " ")
		lines = append(lines, "", "What Windows reported:", string(b))
	}
	return strings.Join(lines, "\n")
}

// evidenceButton is rcDetails' Copy the evidence: it reads the full record
// (GET /api/rolecheck?vm=) and copies it for a ticket; done shows what
// happened beside the button.
func (j *Jobs) evidenceButton(name string, rc *RoleCheckNow, done *ui.Label) *ui.Button {
	b := ui.SecondaryButton("Copy the evidence", "", nil)
	b.Tooltip = "Copies every check with what was expected and found, and what Windows reported, for a ticket"
	b.OnClick = func() {
		api, post := j.api, j.Post
		go func() {
			var out struct {
				Check map[string]any `json:"check"`
			}
			err := api.Get(context.Background(), "/api/rolecheck?vm="+urlQuery(name), &out)
			fn := func() {
				switch {
				case err != nil:
					done.Text, done.Tone = err.Error(), ui.ToneBad
				default:
					x := out.Check
					if x == nil {
						raw, _ := json.Marshal(rc)
						_ = readJSON(raw, &x)
					}
					txt := RcEvidence(x, j.Now())
					if j.ctx != nil && j.ctx.Host != nil && j.ctx.Host.SetClipboardText(txt) {
						done.Text, done.Tone = "The role check evidence of "+name+" is copied.", ui.ToneGood
					} else {
						done.Text, done.Tone = "The clipboard could not be opened.", ui.ToneBad
					}
				}
				done.Hidden = false
				j.relayout()
			}
			if post != nil {
				post(fn)
			} else {
				fn()
			}
		}()
	}
	return b
}

// testCheckBox is mpTestCheckBox: the SQL Server checks on a plan VM's
// test VM, which gate its cutover.
func (j *Jobs) testCheckBox(p *PlanMore, v *PlanVMMore) ui.Widget {
	tc := v.TestCheck
	rc, name, st, ok := j.testCheckNow(v)
	if !ok {
		return nil
	}
	pg := rcProgress(rc, j.Now())
	text := ""
	var kids []ui.Widget
	switch {
	case pg != nil:
		text = pg.text
	case st != "":
		if rc != nil {
			text = rc.Message
		}
		if text == "" && tc != nil {
			text = tc.Message
		}
	default:
		where := name
		if where == "" {
			where = "the test VM"
		}
		text = "not checked yet. The checks run inside " + where + " once it starts, and only read; the cutover waits until they pass."
	}
	kids = append(kids, heldLine("SQL Server on the test VM:", text, nil))
	if pg != nil && len(pg.bits) > 0 {
		kids = append(kids, mvNote(strings.Join(pg.bits, " · ")))
	}
	if st == "account" && v.Test != nil && j.after != nil {
		kids = append(kids, NewGuestAutoPanel(j.api, j.Post, j.after.GuestAuto, j.after.SignedInAccount))
	}
	if rc != nil && len(rc.Checks) > 0 && pg == nil {
		kids = append(kids, rcCheckLines(rc, 12)...)
		done := ui.Text("", 12, ui.WeightNormal, ui.ToneGood)
		done.Hidden = true
		var acts []ui.Widget
		if rc.State != "waiting" && rc.State != "running" {
			run := ui.SecondaryButton("Run the role checks again", "", func() { j.postThen("/api/rolecheck", map[string]any{"vm": name}) })
			run.Tooltip = "Reads the roles again inside Windows on the new VM. Changes nothing."
			acts = append(acts, run)
		}
		acts = append(acts, j.evidenceButton(name, rc, done), done)
		kids = append(kids, stateRow(acts...))
	}
	if b := j.testRunButton(p, v); b != nil {
		kids = append(kids, stateRow(b))
	}
	return ui.VBox(0, kids...)
}

// testCheckNow is what is known of the SQL Server check on a plan VM's test
// VM: the running or last check, the test VM's name and the state.
func (j *Jobs) testCheckNow(v *PlanVMMore) (rc *RoleCheckNow, name, st string, ok bool) {
	tc := v.TestCheck
	if v.State == "done" || (tc == nil && (v.Test == nil || !contains(v.Roles, "sql"))) {
		return nil, "", "", false
	}
	if v.Test != nil {
		name = v.Test.Name
	}
	if name == "" && tc != nil {
		name = tc.TestVM
	}
	if j.after != nil && name != "" {
		for i := range j.after.RoleChecks {
			if strings.EqualFold(j.after.RoleChecks[i].VM, name) {
				rc = &j.after.RoleChecks[i]
			}
		}
	}
	if rc != nil {
		st = rc.State
	}
	if st == "" && tc != nil {
		st = tc.State
	}
	return rc, name, st, true
}

// testRunButton runs those checks (data-mp-testchecks); nil without a test
// VM or while they run.
func (j *Jobs) testRunButton(p *PlanMore, v *PlanVMMore) *ui.Button {
	rc, name, st, ok := j.testCheckNow(v)
	if !ok || v.Test == nil || rcProgress(rc, j.Now()) != nil {
		return nil
	}
	b := ui.SecondaryButton("Run the checks on the test VM", "", nil)
	if st == "failed" || st == "account" || st == "skipped" || st == "unreached" {
		b = ui.PrimaryButton("Run the checks on the test VM", nil)
	}
	b.Tooltip = "Reads, inside Windows on " + name + ", whether SQL Server came up. Changes nothing."
	plan, id := p.ID, v.ID
	b.OnClick = func() {
		b.Disabled = true
		j.note = "Checking SQL Server on the test VM (read only)..."
		j.planPost(map[string]any{"action": "testChecks", "id": plan, "vmIds": []string{id}})
	}
	return b
}
