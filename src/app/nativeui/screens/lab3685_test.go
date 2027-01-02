package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// The suggested name is never a file of the source, and a plan shows only its
// own conversion (rule 527).
func TestConvertNeverSuggestsItsSourceOrShowsAnotherPlansRun(t *testing.T) {
	const one, onex = `E:\Images\one.vhd`, `E:\Images\one.vhdx`
	state := func(serial, status string) string {
		return `{"convert":{"status":"` + status + `","task":"convert","serial":` + serial + `,"target":"E:\\Images\\one.vhdx","message":"Converted.","result":{"target":"E:\\Images\\one.vhdx","passes":1},"formats":` + cvFormatsJSON + `}}`
	}
	api := &cvAPI{state: state("4", "success")}
	c := NewConvert(api)
	c.OpenRow(true) // before the first state
	c.load()
	if !c.prog.Hidden || !c.HidesLast() || c.send.path.Value != "" || c.fix.path.Value != "" {
		t.Fatalf("the last run shows at first: %v %q %q", c.prog.Hidden, c.send.path.Value, c.fix.path.Value)
	}
	c.OpenRow(false)
	if c.prog.Hidden || c.HidesLast() || c.send.path.Value != onex || c.fix.path.Value != onex {
		t.Fatalf("its own run: %v %q %q", c.prog.Hidden, c.send.path.Value, c.fix.path.Value)
	}
	c.source.SetValue(one)
	c.target.SetValue(onex)
	c.OpenRow(true)
	if v := c.source.Value + c.target.Value + c.send.path.Value + c.send.name.Value + c.fix.path.Value; v != "" || !c.prog.Hidden || !c.openFolder.Hidden {
		t.Fatalf("another plan's files stay: %q", v)
	}
	c.load()
	if !c.prog.Hidden {
		t.Fatal("the last run comes back with the next state")
	}
	api.state = state("5", "success")
	if c.load(); c.prog.Hidden || c.HidesLast() {
		t.Fatal("a new run stays hidden")
	}

	c.info, c.suggested = &CvInfo{Chain: []string{`d:\vms\app\APP.vmdk`}}, `D:\VMs\app\app.vhdx`
	c.targetEdited = false
	if c.chooseFormat("vmdk"); c.target.Value != `D:\VMs\app\app-converted.vmdk` {
		t.Fatalf("suggested %q", c.target.Value)
	}
	if c.chooseFormat("qcow2"); c.target.Value != `D:\VMs\app\app.qcow2` {
		t.Fatalf("suggested %q", c.target.Value)
	}
}

func TestJobsTellsConvertWhoseRunItOpens(t *testing.T) {
	j := NewJobs(roleAPI{&rerunAPI{}})
	defer ForgetEarlierRun()
	j.OpenTask = func(string) {}
	var got []bool
	j.ConvertRow = func(hide bool) { got = append(got, hide) }
	for _, r := range []JobRow{{Key: "task:convert", StateText: "Finished"}, {Key: "task:convert", StateText: "Ready to start"}, {Key: "task:past:convert:8", StateText: "Finished"}, {Key: "task:restore", StateText: "Ready to start"}} {
		r.Kind = "task"
		j.openTask(r).OnClick()
	}
	if len(got) != 3 || got[0] || !got[1] || !got[2] {
		t.Fatalf("hide %v", got)
	}
}

// A roll back that stopped half way says that nobody can use the database and
// offers both ways on (rule 526).
func TestSqlRollBackThatStoppedHalfWayOffersTheNewDatabase(t *testing.T) {
	d := SqDB{Name: "Payroll", State: "done", NewOff: true, Error: "Nobody can use Payroll now."}
	if h := sqRowHint(d); h != "Offline: nobody can use it" {
		t.Errorf("hint %q", h)
	}
	if _, next := sqTrack(d); next != "Roll back again, or use the new database" {
		t.Errorf("next %q", next)
	}
	s, api, u, q := newSqTest(t, `"plans":[]`)
	p := &SqPlan{ID: "q1", Databases: []SqDB{d, {Name: "HR", State: "done"}}}
	p.Source.Server, p.Target.Server = "SQL01", "SQL02"
	find := func(bs []dpBtn, label string) *dpBtn {
		for i := range bs {
			if bs[i].Label == label {
				return &bs[i]
			}
		}
		return nil
	}
	bs := s.dbActions(p, p.Databases[:1], false, false)
	use, back := find(bs, "Use the new database…"), find(bs, "Roll back…")
	if use == nil || use.Disabled || back == nil || back.Disabled {
		t.Fatalf("buttons %+v", bs)
	}
	if b := find(s.dbActions(p, p.Databases, true, false), "Use the new database…"); b == nil || !b.Disabled {
		t.Error("offered for a database in use, too")
	}
	if find(s.dbActions(p, p.Databases[1:], false, false), "Use the new database…") != nil {
		t.Error("offered for a database in use")
	}
	use.OnClick()
	u.Layout()
	o := u.Overlays()
	var text []string
	var goB *ui.Button
	ui.Walk(o[len(o)-1].Widget, func(w ui.Widget) bool {
		switch x := w.(type) {
		case *ui.Label:
			text = append(text, x.Text)
		case *ui.Button:
			if x.Text == "Use the new database" {
				goB = x
			}
		}
		return true
	})
	if all := strings.Join(text, " "); !strings.Contains(all, "keep users away") || goB == nil {
		t.Fatalf("question %q", all)
	}
	goB.OnClick()
	q.drain(func() bool { return api.last("/api/sql/action") != nil })
	if r := api.last("/api/sql/action"); r["action"] != "keepnew" || r["names"].([]any)[0] != "Payroll" {
		t.Fatalf("sent %v", r)
	}
}

// While both servers are read again, the last step says so and nothing starts
// from what it showed before (rule 525).
func TestSqlLastStepWaitsWhileBothServersAreReadAgain(t *testing.T) {
	s, api, _, q := newSqTest(t, `"plans":[],"read":`+sqReadJSON)
	s.pickAll.OnChange(true)
	s.goStep(4)
	if s.checkB.Disabled {
		t.Fatal("Check the plan is off")
	}
	set := func(state string, done func() bool) {
		api.mu.Lock()
		api.state = state
		api.mu.Unlock()
		go s.load()
		q.drain(done)
	}
	set(`"plans":[],"reading":true,"read":`+sqReadJSON, func() bool { return s.state.Reading })
	if !s.checkB.Disabled || !s.startB.Disabled || !strings.HasPrefix(s.startStatus.Text, "Reading both servers again") || s.startStatus.Hidden {
		t.Fatalf("while reading: %v %v %q", s.checkB.Disabled, s.startB.Disabled, s.startStatus.Text)
	}
	set(`"plans":[],"read":`+sqReadJSON, func() bool { return !s.state.Reading })
	if s.checkB.Disabled || s.startStatus.Text != "" {
		t.Fatalf("afterward: %v %q", s.checkB.Disabled, s.startStatus.Text)
	}
}
