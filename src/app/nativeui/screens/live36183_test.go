package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A drive whose old server went silent says so in its row, its card and its
// details (rule 708).
func TestASilentOldServerIsNamed(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	p := VSPair{Letter: "D", Dest: "E:", State: "running", UsedBytes: 100 << 30, DestUsed: 40 << 30, NoAnswer: "2027-01-02T11:58:00Z"}
	pl := &VSPlan{Source: "BIRCH", Pairs: []VSPair{p}}
	want := "The old server BIRCH has not answered since " + FmtWhen(p.NoAnswer, now, false) + ". The copy of D: goes on by itself once it answers. Check that the server is on and its network works."
	if s := stateText(p, pl, "E:", now); s.text != "No answer from the old server" || s.title != want || s.cls != "run" {
		t.Errorf("row %+v", s)
	}
	it := PairItem(p, "", pl, "BIRCH", now)
	if it.Badge != "No answer" || it.Tone != "warning" {
		t.Errorf("card %q %q", it.Badge, it.Tone)
	}
	if tone, title, text := PairDiag(it, "BIRCH"); tone != "warning" || title != "Waiting for BIRCH" || text != strings.Replace(want, "The old server BIRCH", "BIRCH", 1) {
		t.Errorf("details %q %q %q", tone, title, text)
	}
	if _, title, text := PairDiag(it, ""); title != "Waiting for the old server" || !strings.HasPrefix(text, "The old server has not") {
		t.Errorf("details without a name %q %q", title, text)
	}
	j := RpJob{Spec: RpSpec{FilesOnly: true}}
	j.Status.State = "idle"
	j.files = rpPlanDrives(pl, "idle", now)
	if pr, ok := filesProgress(j); !ok || pr.Word != "No answer" || pr.Line != want {
		t.Errorf("progress %+v", pr)
	}
	// An answer, or Go's empty time, says nothing.
	p.NoAnswer = "0001-01-01T00:00:00Z"
	pl.Pairs[0] = p
	if it = PairItem(p, "", pl, "BIRCH", now); it.Badge == "No answer" || it.Silent != "" || rpPlanDrives(pl, "idle", now).silent != nil {
		t.Error("an empty time counts as silence")
	}
}

// A cutover whose old server is silent estimates nothing, and there is
// nothing to finish while its last copy isn't done (rule 709).
func TestACutoverWaitsForASilentServer(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	d := LcDrive{Letter: "D", State: "running", EtaSec: 90, BytesDone: 1, BytesTotal: 2}
	cv := &LcView{Running: true, Steps: []LcStep{{ID: "drives", State: "running", Drives: []LcDrive{d, {Letter: "E", EtaSec: 30}}}}}
	if p := lcProgress(cv); p.Eta != 120 {
		t.Fatal(p.Eta)
	}
	silent := func(d LcDrive) string {
		out := ""
		ui.Walk(lcDriveCard(d, now), func(w ui.Widget) bool {
			if f, ok := w.(*lcFacts); ok && f.rows[0][0] == "Old server" {
				out = f.rows[0][1]
			}
			return true
		})
		return out
	}
	if silent(d) != "" {
		t.Fatal("silent without a reason")
	}
	cv.Steps[0].Drives[0].NoAnswer = "2027-01-02T11:58:00Z"
	if p := lcProgress(cv); p.Eta != -1 || p.Pct != 25 {
		t.Fatalf("%+v", p)
	}
	if s := silent(cv.Steps[0].Drives[0]); s != "Not answering since 11:58 AM" {
		t.Fatal(s)
	}
}

func TestNothingToFinishBeforeTheLastCopy(t *testing.T) {
	rpMotionOff(t)
	r, _, _, _ := newRpTest(t)
	r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
	has := func(state string) bool {
		cutOnTarget(t, r, &LcView{Steps: []LcStep{{ID: "cutover", State: "done"}, {ID: "drives", State: state}, {ID: "prepare"}}})
		rpTargetForJob(r.state, r.state.Agents[0].Live.Jobs[0]).Live.Info.VolSyncPlan = &VSPlan{Agent: "a1", Job: "j1", Pairs: []VSPair{{Letter: "D", Dest: "E:"}}}
		r.showPane()
		for _, g := range r.tasks.Groups {
			for _, x := range g.Tasks {
				if x.Text == "Finish the move…" {
					return true
				}
			}
		}
		return false
	}
	if has("failed") || has("running") {
		t.Error("Finish the move is offered while the last copy isn't done")
	}
	if !has("done") {
		t.Error("Finish the move is gone after the last copy")
	}
}
