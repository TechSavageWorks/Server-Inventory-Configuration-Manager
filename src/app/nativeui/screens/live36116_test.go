package screens

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// Open in Jobs on a SQL or domain controller row goes to that row's plan
// (rule 600), also when the plans aren't read yet.
func TestPlanPickGoesToTheRowsPlan(t *testing.T) {
	second := strings.NewReplacer(`"id":"s1","name":"SQL01 to SQL02"`, `"id":"s2","name":"SQL03 to SQL04"`, `"name":"Orders"`, `"name":"Stock"`).Replace(sqPlanJSON)
	var a, b []json.RawMessage
	if json.Unmarshal([]byte(sqPlanJSON), &a) != nil || json.Unmarshal([]byte(second), &b) != nil {
		t.Fatal("plans")
	}
	both, _ := json.Marshal(append(a, b...))
	s, _, u, q := newSqTest(t, `"plans":`+string(both))
	u.Resize(ui.Size{W: 1366, H: 500})
	u.Layout()
	top := func(c ui.Widget) float64 {
		for _, w := range s.plans.Children {
			if w == c {
				return w.Base().Bounds.Y - s.scroll.Bounds.Y
			}
		}
		t.Fatal("the card is gone")
		return 0
	}
	s.Pick("s2")
	u.Layout()
	if s.paneKey != "s2|Stock" || math.Abs(top(s.cards["s2"])) > 1 {
		t.Fatalf("pane %q, card at %v", s.paneKey, top(s.cards["s2"]))
	}
	// The next read leaves what the user picks since.
	s.paneKey = "s1|Finance"
	s.render()
	if s.paneKey != "s1|Finance" {
		t.Fatal("a pick came back:", s.paneKey)
	}
	// Asked before the plans are read.
	st := s.state
	s.state, s.cards, s.plansSig = nil, nil, ""
	s.Pick("s2")
	s.state = st
	s.render()
	if s.paneKey != "s2|Stock" {
		t.Fatal("the early pick is lost:", s.paneKey)
	}
	_ = q

	d, _, du, _ := newDcTest(t, `"plans":[`+strings.TrimPrefix(dcPlanJSON[:strings.Index(dcPlanJSON, "],\n\"running\"")], `"plans":[`)+","+strings.Replace(strings.TrimPrefix(dcPlanJSON[:strings.Index(dcPlanJSON, "],\n\"running\"")], `"plans":[`), `"id":"p1"`, `"id":"p2"`, 1)+dcPlanJSON[strings.Index(dcPlanJSON, "],\n\"running\""):])
	du.Resize(ui.Size{W: 1366, H: 500})
	du.Layout()
	d.Pick("p2")
	du.Layout()
	if y := d.cards["p2"].Base().Bounds.Y - d.scroll.Bounds.Y; math.Abs(y) > 1 {
		t.Fatalf("the domain controller plan is at %v", y)
	}
	d.Pick("gone")
	d.render()
	if d.openPlan.id != "gone" {
		t.Fatal("a plan that isn't there yet is not waited for")
	}
}

// New migration offers the renaming for an old Hyper-V VM too (rule 599).
func TestNewMigrationRenamesTheOldHyperVVM(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	m := NewNewMigration(&hv2hvAPI{hv: hv2hvNew, hosts: `{"ok":true,"hosts":[],"target":{"host":"HV02"}}`})
	q := make(uiThread, 64)
	m.Post = q.post
	u := newSized(m, ui.Size{W: 1366, H: 900})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead && m.plans != nil })
	m.source = "vms"
	m.render()
	q.drain(func() bool { return m.inv != nil && m.vmList != nil })
	m.picks["a"] = true
	m.target, m.copyRoot = "hvremote", `D:\Copies`
	m.net["Old switch"] = &nwNet{Set: true}
	m.step = 2
	m.render()
	u.Layout()
	all := hbTexts(m)
	if !strings.Contains(all, `After cutover, rename the old Hyper-V VM "MIGRATED`) || !strings.Contains(all, "Rename the old VM") || strings.Contains(all, "adapters to not connect") {
		t.Fatal(all)
	}
	m.opts.RenameAfterHours = 48
	m.step = 4
	m.render()
	if all = hbTexts(m); !strings.Contains(all, "old VM renamed MIGRATED 2 days after cutover") {
		t.Fatal(all)
	}
	m.opts.MarkSource = false
	m.render()
	if all = hbTexts(m); !strings.Contains(all, "old VM keeps its name") {
		t.Fatal(all)
	}
}
