package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A failover that the old server called off goes on copying with one button
// (rule 710, faults 406 and 407).
func TestACalledOffFailoverStartsTheCopiesAgain(t *testing.T) {
	r, a, u, q, j := newCpTest(t, true)
	cv := &LcView{Agent: "a1", Job: "j1", Failover: true, StartedAgain: "2027-01-02T10:00:00Z",
		Error: "the old server was started again. Choose Start drive copies to go on copying from it",
		Steps: []LcStep{{ID: "prepare", State: "failed"}, {ID: "restart"}}}
	r.vs.Cutover = cv
	show := func() []string {
		r.attachDrives()
		r.refresh()
		r.showPane()
		u.Layout()
		var tasks []string
		for _, g := range r.tasks.Groups {
			for _, x := range g.Tasks {
				tasks = append(tasks, x.Text)
			}
		}
		if r.tasks.Primary != nil {
			tasks = append(tasks, r.tasks.Primary.Text)
		}
		return tasks
	}
	offersCut := func(tasks []string) bool {
		s := strings.Join(tasks, "|")
		return strings.Contains(s, "Cut over") || strings.Contains(s, "the cutover…") || strings.Contains(s, cutLosing)
	}
	if tasks := show(); offersCut(tasks) || r.canOpenCut("a1", "j1", *j) {
		t.Errorf("Cut over is offered: %v", tasks)
	}
	n := r.rowNeed(r.state.Agents[0], *j)
	if n.Hint != "Drive copies stopped" || n.Fix != "Start drive copies" || !strings.HasPrefix(n.Tip, "The old server came back before the failover finished") {
		t.Fatalf("row %+v", n)
	}
	if b := findButton(r.lcFixButton("a1", "j1"), "Start drive copies"); b == nil {
		t.Error("the stopped failover's one fix isn't Start drive copies")
	}
	if s := hbTexts(r.body); strings.Contains(s, "choose Continue the cutover") {
		t.Error("it still asks to continue", s)
	}
	nativeuitest.SVG(u, ui.Size{W: 1366, H: 768})
	if _, ok := r.fixAt["copies:j|a1|j1"]; !ok {
		t.Error("no button in the row")
	}
	// A paused job, and one without a drive plan, have it too.
	j.Status.State = "paused"
	r.vs.Plan = nil
	show()
	if !r.copiesEnded("a1", *j) {
		t.Error("not for a job without a drive plan")
	}
	r.startCopies("a1", "j1")
	q.drain(func() bool { return len(posts(a, "resumecopies")) == 1 && !r.busy })
	if p := posts(a, "resumecopies"); len(p) != 1 || p[0]["agent"] != "a1" || p[0]["job"] != "j1" {
		t.Fatal(a.posted())
	}
	// Any other end of the record is not one that was called off.
	for name, x := range map[string]LcView{
		"a cutover":   {StartedAgain: cv.StartedAgain},
		"running":     {Failover: true, Running: true, CameBack: cv.StartedAgain},
		"done":        {Failover: true, Done: true, CameBack: cv.StartedAgain},
		"rolled back": {Failover: true, RolledBack: cv.StartedAgain, CameBack: cv.StartedAgain},
		"still off":   {Failover: true, CameBack: "0001-01-01T00:00:00Z"},
	} {
		x := x
		if x.calledOff() {
			t.Error(name, "counts as called off")
		}
	}
	if !(&LcView{Failover: true, CameBack: cv.StartedAgain}).calledOff() {
		t.Error("the old server came back and it isn't called off")
	}
}

func TestVerifiedBeforeTheStop(t *testing.T) {
	p := VSPair{Letter: "D", Dest: "E:", State: "failed", SyncedFiles: 5, SyncedBytes: 1 << 20}
	has := func(label string) bool {
		rows, _ := VerifyRows(p, "BIRCH")
		for _, x := range rows {
			if x[0] == label {
				return true
			}
		}
		return false
	}
	if !has("Verified on BIRCH") {
		t.Error("no verified row")
	}
	p.Half = &VSHalf{Own: []string{"a.bin"}}
	if !has("Verified before the stop on BIRCH") {
		t.Error("the verified row doesn't say it is from before the stop")
	}
}
