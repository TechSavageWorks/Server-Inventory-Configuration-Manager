package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type askAllAPI struct{ fakeAPI }

func (a *askAllAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/plans") {
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","settings":{"node":"HV01"},"vms":[
 {"id":"missed","name":"MISSED","state":"ready","seeded":true,"cutoverMissed":"2026-12-20T18:00:00Z"},
 {"id":"overdue","name":"OVERDUE","state":"ready","seeded":true,"paused":true,"cutoverAt":"2026-12-20T18:00:00Z","cutoverBlocked":"The plan is paused, so its cutover did not start."},
 {"id":"gate","name":"GATE","state":"ready","seeded":true,"gate":{"blocks":["A backup is running."]}},
 {"id":"ready","name":"READY","state":"ready","seeded":true},
 {"id":"testing","name":"TESTING","state":"testing","seeded":true,"test":{"name":"TESTING-test"}},
 {"id":"failed","name":"FAILED","state":"failed","seeded":true,"error":"Cutover failed: the job ended early"},
 {"id":"left","name":"LEFT","state":"failed","seeded":true,"leftover":{"canClean":true,"fromCutover":true,"createError":"The VM could not join the cluster."}},
 {"id":"done","name":"DONE","state":"done","seeded":true,"cutOver":"2026-12-20T18:00:00Z"},
 {"id":"back","name":"BACK","state":"done","seeded":true,"rolledBack":{"at":"2026-12-21T07:40:00Z","newId":"9c1e","newName":"BACK","host":"HV01"}}]}]}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

// Every button of every row, its details and the windows they open is
// pressed without ticking a box. None may start a cutover, a rollback or a
// delete (screen lab, point 18: Cut over now in the row did).
func TestNoCutoverRollbackOrDeleteWithoutTheBox(t *testing.T) {
	loadCatalog(t)
	was, motion := ui.ConfirmStyle, ui.Motion
	ui.ConfirmStyle, ui.Motion = "tick", &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.ConfirmStyle, ui.Motion = was, motion }()
	all := []string{"cutover", "install", "createjob", "test", "sync", "pause", "resume", "cancelcutover", "resumecutover", "rollback", "delete", "remove", "endtest"}
	var rows []JobRow
	for id, state := range map[string]string{"missed": "ready", "overdue": "paused", "gate": "ready", "ready": "insync", "testing": "testing", "failed": "failed", "left": "failed", "done": "cutover", "back": "rolledback"} {
		r := JobRow{Key: "plan:p1|" + id, Kind: "plan", Plan: "p1", VM: id, PlanName: "Wave 1", Name: strings.ToUpper(id), State: state, StateText: state, Percent: -1, Seeded: true, Actions: all}
		switch id {
		case "missed":
			r.CutoverMissed, r.Reason = missedText, missedText
		case "left":
			r.Leftover = &Leftover{CanClean: true, FromCutover: true, CreateError: "The VM could not join the cluster."}
		}
		rows = append(rows, r)
	}
	for _, missed := range []string{"", missedText} {
		name := map[string]string{"": "JOB", missedText: "JOBMISSED"}[missed]
		rows = append(rows, JobRow{Key: "job:a1|" + name, Kind: "job", Agent: "a1", Job: name, Name: name, State: "insync", StateText: "In sync", Percent: -1, Seeded: true, CutoverMissed: missed, Actions: all})
	}
	for _, hint := range []string{"", "warn"} {
		rs := append([]JobRow{}, rows...)
		for i := range rs {
			if rs[i].Kind == "plan" && hint != "" {
				rs[i].PlanHint, rs[i].PlanTone = "Needs you", hint
			}
		}
		api := &askAllAPI{fakeAPI{rows: rs}}
		j := NewJobs(api)
		q := make(uiThread, 256)
		j.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		j.load()
		q.drain(func() bool { return len(j.keys) == len(rs) && j.plansMore != nil })
		var presses []func()
		var buttons func(ui.Widget)
		buttons = func(w ui.Widget) {
			if w == nil || w.Base().Hidden {
				return
			}
			switch b := w.(type) {
			case *ui.Button:
				if !b.Disabled && b.OnClick != nil {
					presses = append(presses, b.OnClick)
				}
			}
			for _, k := range w.Base().Children {
				buttons(k)
			}
		}
		pressed, asked := 0, 0
		for _, r := range rs {
			show := func() {
				j.list.Selected = r.Key
				j.showPane()
				u.Layout()
			}
			gather := func() []func() {
				show()
				presses = nil
				if _, run := j.rowFix(j.row(r.Key)); run != nil {
					presses = append(presses, run)
				}
				for _, g := range j.tasks.Groups {
					for _, k := range g.Tasks {
						if !k.Disabled && k.OnClick != nil {
							presses = append(presses, k.OnClick)
						}
					}
				}
				buttons(j.body)
				return presses
			}
			n := len(gather())
			if n < 3 {
				t.Fatalf("%s has only %d buttons", r.Name, n)
			}
			for i := 0; i < n; i++ {
				ps := gather()
				if i >= len(ps) {
					break
				}
				before := len(u.Overlays())
				ps[i]()
				pressed++
				u.Layout()
				opened := append([]*ui.Overlay{}, u.Overlays()...)
				if before > len(opened) {
					before = len(opened)
				}
				for _, o := range opened[before:] {
					asked++
					presses = nil
					buttons(o.Widget)
					for _, run := range append([]func(){}, presses...) {
						run()
					}
				}
				for len(u.Overlays()) > 0 {
					u.CloseOverlay(u.Overlays()[len(u.Overlays())-1])
				}
				q.flushNow()
			}
		}
		q.flush()
		if asked < 20 {
			t.Errorf("only %d windows opened for %d presses", asked, pressed)
		}
		for _, p := range api.posted() {
			a, _ := p["action"].(string)
			switch strings.ToLower(a) {
			case "sync", "pause", "resume", "test", "endtest", "gatecheck", "testchecks", "cancelcutover", "placement", "checkgate", "verify", "run", "checkleftover", "checkoldvm", "diagnose", "findtest", "cutoverspace": // copies and checks only
			default:
				t.Errorf("sent without the box: %v", p)
			}
		}
	}
}

// flushNow runs the work queued now.
func (q uiThread) flushNow() {
	for {
		select {
		case fn := <-q:
			fn()
		default:
			return
		}
	}
}
