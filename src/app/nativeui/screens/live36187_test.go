package screens

import (
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// While the old server is silent, the row and the drive's card of a cutover
// say so and name no comparison (rule 715).
func TestASilentCutoverSaysNoAnswer(t *testing.T) {
	rpMotionOff(t)
	r, _, _, _ := newRpTest(t)
	now := r.Now()
	r.state.Agents[0].Live.Jobs[0].Status.State = "cutting-over"
	since := now.Add(-time.Minute).Format(time.RFC3339)
	d := LcDrive{Letter: "D", State: "running", NoAnswer: since, Reason: "the old server does not answer"}
	row := func(d LcDrive, running bool) rpProgress {
		cutOnTarget(t, r, &LcView{Running: running, Steps: []LcStep{{ID: "drives", State: "running", Drives: []LcDrive{d}}}})
		return r.progressFor("a1", r.state.Agents[0].Live.Jobs[0], nil)
	}
	p := row(d, true)
	if p.Word != "Cutover: no answer" || p.Tone != "warning" || p.Side != "Old server silent since "+rpClock(since, now) {
		t.Fatalf("%+v", p)
	}
	d2 := d
	d2.NoAnswer = ""
	if p = row(d2, true); p.Word == "Cutover: no answer" || p.Tone != "active" {
		t.Fatalf("%+v", p)
	}
	chip := func(d LcDrive) string {
		out := ""
		ui.Walk(lcDriveCard(d, now), func(w ui.Widget) bool {
			if c, ok := w.(*ui.Chip); ok && out == "" {
				out = c.Text
			}
			return true
		})
		return out
	}
	if s := chip(d); s != "No answer" {
		t.Fatal(s)
	}
	if s := chip(LcDrive{Letter: "D", Method: "walk", Reason: "x"}); s != "Full check" {
		t.Fatal(s)
	}
	if s := chip(LcDrive{Letter: "D"}); s != "Change journal" {
		t.Fatal(s)
	}
}
