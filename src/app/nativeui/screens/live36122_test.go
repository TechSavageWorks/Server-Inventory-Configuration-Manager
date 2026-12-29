package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A cutover that stopped before the shutdown says so everywhere, and does
// not promise that it copies again by itself (rule 611).
func TestAStoppedCutoverIsNamedEverywhere(t *testing.T) {
	why := "The cutover did not go on: a disk of the old VM is larger now."
	v := PlanVMMore{Name: "WEB01", State: "failed", Seeded: true, Error: why, CutoverWhy: why}
	short, next := planTrackWords(v, nil, time.Now())
	if short != "Cutover stopped" || next != "Next: see the reason below, sync now, then cut over again." {
		t.Fatal(short, next)
	}
	if text, tone := RowHint(JobRow{Kind: "plan", State: "failed", StateText: "Cutover stopped", Reason: why}); text != "Cutover stopped" || tone != "bad" {
		t.Fatal(text, tone)
	}
	v.Error = "The copy failed."
	if short, _ = planTrackWords(v, nil, time.Now()); short != "Retrying" {
		t.Fatal("another failure since", short)
	}
}

// Taking a moved VM out says that the plan forgets its cutover (rule 611).
func TestTakeOutAsks(t *testing.T) {
	withStyle(t, "tick")
	for state, want := range map[string]string{
		"done":  "WEB01 is moved to Hyper-V. Nothing changes on the old or the new VM, but the plan forgets the cutover",
		"ready": "The app stops copying WEB01. The disks copied so far stay where they are",
	} {
		api := &fakeAPI{rows: sampleRows()}
		j := NewJobs(api)
		q := make(uiThread, 32)
		j.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		u.Layout()
		j.takeOut(&PlanMore{ID: "p1", Name: "Wave 1"}, &PlanVMMore{ID: "v1", Name: "WEB01", State: state})
		u.Layout()
		if len(u.Overlays()) == 0 {
			t.Fatal("no question")
		}
		text := ""
		ui.Walk(u.Overlays()[0].Widget, func(w ui.Widget) bool {
			if l, ok := w.(*ui.Label); ok {
				text += l.Text + "\n"
			}
			return true
		})
		if !strings.Contains(text, want) {
			t.Fatal(text)
		}
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "takeout-"+state)
	}
}
