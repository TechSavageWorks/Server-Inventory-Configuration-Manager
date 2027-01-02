package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// After a lost connection no service is blamed (rule 729).
func TestFilesOfALostConnection(t *testing.T) {
	rpMotionOff(t)
	lost := []VSFailedFile{{Path: `D:\Data\a.mdf`, Code: "59", Size: 10}, {Path: `D:\Data\b.txt`, Code: "1236", Size: 5}, {Path: `D:\Data\c.txt`, Code: "32"}}
	if !FileErrorKind(lost).AllLost() || FileErrorKind(lost[2:]).AllLost() || FileErrorKind(append(lost[:3:3], VSFailedFile{Path: `D:\x`, Code: "5"})).AllLost() {
		t.Error("which files count as lost")
	}
	n := newDriveInspectorForTest(t)
	it := n.item()
	it.Files, it.ErrKind, it.Waiting = lost, FileErrorKind(lost), 3
	n.render()
	words := func() string {
		s := hbTexts(n.files.sec)
		ui.Walk(n.files.list, func(w ui.Widget) bool {
			if l, ok := w.(*oneLine); ok {
				s += l.Text + "\n"
			}
			return true
		})
		return s
	}
	s := words()
	if !strings.Contains(s, "Connection lost") || !strings.Contains(s, "3 files") || !strings.Contains(s, lostNote) || strings.Contains(s, "SQL Server") || !n.files.copyEx.Hidden || n.retry.Text != "Copy again" || !n.primary.Hidden {
		t.Error(s, n.retry.Text, n.primary.Hidden)
	}
	it.Files, it.ErrKind = lost[2:], FileErrorKind(lost[2:])
	n.render()
	if s = words(); strings.Contains(s, "Connection lost") || !strings.Contains(s, groupedNote) || n.files.copyEx.Hidden {
		t.Error(s)
	}
}

func TestARolledBackCutoverStartsAnew(t *testing.T) {
	r, _, _, _, j := newCpTest(t, true)
	j.Status.State = "idle"
	cv := &LcView{Agent: "a1", Job: "j1", Error: "The last copy stopped."}
	r.vs.Cutover = cv
	if s, _ := r.cutOpenText("a1", "j1", *j); s != "Continue the cutover…" {
		t.Fatal(s)
	}
	cv.RolledBack = "2027-01-02T10:00:00Z"
	if s, _ := r.cutOpenText("a1", "j1", *j); s != "Cut over…" {
		t.Error(s)
	}
}

func TestFinishedStepsKeepTheirWarnings(t *testing.T) {
	r, _, u, _, _ := newCpTest(t, true)
	r.ctx = &u.Ctx
	cv := &LcView{Agent: "a1", Job: "j1", Running: true}
	if err := readJSON([]byte(`[{"id":"drives","state":"done","warnings":{"count":2,"items":["D: 1 file was not copied."]}},{"id":"shutdown","state":"running"}]`), &cv.Steps); err != nil {
		t.Fatal(err)
	}
	say := "Final copy: D: 1 file was not copied."
	if s := hbTexts(r.lcTimeline(cv, lcOpts{Agent: "a1", Job: "j1"})); !strings.Contains(s, say) || !strings.Contains(s, "2 warnings") {
		t.Error(s)
	}
	cv.Running, cv.RolledBack = false, "2027-01-02T10:00:00Z"
	if s := hbTexts(r.lcTimeline(cv, lcOpts{Agent: "a1", Job: "j1"})); strings.Contains(s, say) {
		t.Error("still there after the roll back")
	}
}
