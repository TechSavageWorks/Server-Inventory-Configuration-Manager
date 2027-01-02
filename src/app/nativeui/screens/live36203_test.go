package screens

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// leftEditor opens the editor of a job whose D: is copied as files.
func leftEditor(t *testing.T, left bool) (*Replicate, *rpAPI, *ui.UI, uiThread, *rpEditor) {
	t.Helper()
	rpMotionOff(t)
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	r.state.Local = json.RawMessage(`{"computer":"TGT01","addresses":["10.47.0.20"]}`)
	_, j, _ := r.job("a1", "j1")
	j.Spec.Receiver = RpReceiver{Address: "10.47.0.20:44380"}
	j.Spec.Disks = nil
	e := r.openEditor("a1", &j)
	q.drain(func() bool { return e.disks != nil })
	d := VSPair{Letter: "D", Dest: `X:\`, Bytes: 5 << 30}
	if left {
		d.Dest, d.LeftOut = "", true
	}
	e.fv.at[e.tid()] = &VSState{Plan: &VSPlan{Job: "j1", Agent: "a1", Source: "SQL01", Pairs: []VSPair{{Letter: "C", System: true}, d}}}
	e.picks = map[string]*rpDiskPick{}
	e.renderDisks()
	return r, api, u, q, e
}

func dataDisk(t *testing.T, e *rpEditor) RpSrcDisk {
	t.Helper()
	for _, d := range e.disks {
		if len(e.diskPairs(d)) == 1 {
			return d
		}
	}
	t.Fatalf("no disk with D: in %+v", e.disks)
	return RpSrcDisk{}
}

// A drive left out on purpose stays unticked when the job opens again, and
// unticking a copied drive asks first and ends its copy (rule 743).
func TestADriveIsLeftOut(t *testing.T) {
	_, _, _, _, e := leftEditor(t, true)
	if d := dataDisk(t, e); e.filesDefault(d, false) || e.picks[d.ID].On {
		t.Error("a drive that was left out is ticked again")
	}

	_, api, u, q, e := leftEditor(t, false)
	d := dataDisk(t, e)
	if !e.filesDefault(d, false) {
		t.Fatal("a copied drive is not ticked")
	}
	if len(e.untickedPairs()) != 0 {
		t.Error("ticked, and already leaving")
	}
	e.picks[d.ID].On = false
	gone := e.untickedPairs()
	if len(gone) != 1 {
		t.Fatalf("unticked: %v", gone)
	}
	e.leaveOut(gone, []string{"D:"})
	if e.status.Text != "Leaving D: out…" {
		t.Errorf("status %q", e.status.Text)
	}
	q.drain(func() bool { return strings.Contains(fmt.Sprint(api.posted()), "letter:D") })
	if s := fmt.Sprint(api.posted()); !strings.Contains(s, "action:set") || !strings.Contains(s, "dest: ") {
		t.Errorf("posted %s", s)
	}
	_ = u
}

func TestNotCopiedAsksFirst(t *testing.T) {
	_, api, u, q, e := leftEditor(t, false)
	st := e.fv.at[e.tid()]
	n := len(api.posted())
	e.fv.destChanged(st.Plan.Pairs[1], "", st)
	o := u.Overlays()
	top := o[len(o)-1].Widget
	s := textOf(top)
	for _, want := range []string{"D: stays on the old server: the app stops copying it, and the cutover does not bring it over.", "If you choose the drive again later, the copy starts with a full comparison.", "This counts at once, before you choose Save."} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in %q", want, s)
		}
	}
	if len(api.posted()) != n {
		t.Fatal("posted before the answer")
	}
	findButton(top, "Leave out").OnClick()
	q.drain(func() bool { return len(api.posted()) > n })
	if s := leaveOutText([]string{"D:", "E:"})[0]; s != "D:, E: stay on the old server: the app stops copying them, and the cutover does not bring them over." {
		t.Error(s)
	}
}

// The Cut over window has a tick for drives that the new server does not get.
func TestCutOverNamesDrivesLeftBehind(t *testing.T) {
	r, a, _, _, j := newCpTest(t, true)
	r.openCutForm("a1", "j1")
	w := r.cut
	if w == nil {
		t.Fatal("no window")
	}
	pl := r.net.livePlanFor("a1", *j)
	if pl == nil {
		t.Fatal("no plan")
	}
	j.Spec.FilesOnly, j.Spec.Disks = true, nil
	w.sync()
	if w.left.Hidden || w.left.Checked || w.left.Text != "E: is not copied. Its files stay on the old server, and the new server does not get them." {
		t.Fatalf("%v %q", w.left.Hidden, w.left.Text)
	}
	n := len(a.posted())
	w.scheduleLive(*j, pl, r.Now(), "9:00 PM")
	w.shutdown.Checked = true
	w.scheduleLive(*j, pl, r.Now(), "9:00 PM")
	if !strings.HasPrefix(w.status.Text, "Tick that E: stays on the old server, or close this window and choose under Change where it goes.") || len(a.posted()) != n {
		t.Errorf("status %q", w.status.Text)
	}
	w.left.Checked = true
	if w.leftMissing(*j, pl) {
		t.Error("ticked and still refused")
	}
	pl.Pairs = append(pl.Pairs, VSPair{Letter: "F"})
	if w.sync(); w.left.Checked || !strings.HasPrefix(w.left.Text, "E:, F: are not copied. Their files") {
		t.Errorf("another drive: %v %q", w.left.Checked, w.left.Text)
	}
	j.Spec.FilesOnly, j.Spec.Disks = false, make([]RpDiskMap, 1)
	if w.sync(); !strings.HasSuffix(w.left.Text, "unless a disk of this job holds them.") {
		t.Error(w.left.Text)
	}
	j.Spec.Disks = make([]RpDiskMap, 2)
	if w.sync(); !w.left.Hidden {
		t.Error("two disks, nothing left out")
	}
	w.rehearse, j.Spec.Disks = true, nil
	if w.sync(); !w.left.Hidden {
		t.Error("shown for a rehearsal")
	}
}

// The cutover's warnings name every late file, and the job and its alert
// point there (rule 742).
func TestEveryLateFileIsNamed(t *testing.T) {
	rpMotionOff(t)
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	var cv LcView
	if err := json.Unmarshal([]byte(`{"agent":"a1","job":"j1","done":true,"steps":[{"id":"shutdown","state":"done","warnings":{"count":1,"items":["6 files were saved too late."],"files":["D:\\a.txt","D:\\b.txt","D:\\c.txt","D:\\d.txt","E:\\e.txt","E:\\f.txt"]}}]}`), &cv); err != nil {
		t.Fatal(err)
	}
	_, j, _ := r.job("a1", "j1")
	rpTargetForJob(r.state, j).Live.Info = &RpTargetInfo{LiveCut: &cv}
	ag := &r.state.Agents[0]
	ag.Live.Reachable = true
	ag.Live.Alerts = []RpAlert{{Job: "j1", Kind: "late-changes", Text: "E:\\e.txt"}, {Job: "j1", Kind: "rpo", Text: "old"}}
	its := r.openAlertItems()
	if its[0].alert.Text != rpLateWords || its[1].alert.Text != "old" || ag.Live.Alerts[0].Text != "E:\\e.txt" {
		t.Errorf("%+v", its)
	}
	j.Status.State, j.Status.Message = "cut-over", "Cut over. Saved on this server after the last copy: E:\\e.txt. This server still has it."
	if s := r.jobMessage(*ag, j); s != "Cut over. "+rpLateWords {
		t.Error(s)
	}
	tl := r.lcTimeline(&cv, lcOpts{Agent: "a1", Job: "j1"})
	var all *ui.LinkButton
	ui.Walk(tl, func(w ui.Widget) bool {
		if l, ok := w.(*ui.LinkButton); ok && l.Text == "Show all" {
			all = l
		}
		return true
	})
	if all == nil {
		t.Fatal("no Show all")
	}
	all.OnClick()
	o := u.Overlays()
	if s := textOf(o[len(o)-1].Widget); !strings.Contains(s, "6 files in full:") || !strings.Contains(s, "E:\\f.txt") {
		t.Error(s)
	}
}
