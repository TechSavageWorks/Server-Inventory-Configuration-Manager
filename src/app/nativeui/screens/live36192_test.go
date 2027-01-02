package screens

import (
	"context"
	"errors"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Names, formats and messages stay right (rule 723).
func TestThePlanNameFollowsTheOtherPlans(t *testing.T) {
	m := NewNewMigration(&nwAPI{pfAPI{fakeAPI{}}})
	m.source, m.target, m.method, m.step = "roles", "winserver", "servermove", 4
	m.as = &JobsState{}
	m.fillName(m.defaultTaskPlanName)
	first, sig := m.name, m.signature()
	m.plans = &PlansState{Plans: []Plan{{ID: "p1", Name: strings.ToUpper(first)}}}
	if m.signature() == sig {
		t.Error("Review is not drawn again")
	}
	m.fillName(m.defaultTaskPlanName)
	if m.name != first+" (2)" {
		t.Error(m.name)
	}
	m.name = first // typed: it differs from the name given last
	if m.fillName(m.defaultTaskPlanName); m.name != first {
		t.Error("a typed name changed to", m.name)
	}
	m.autoName, m.busy = first, true
	if m.fillName(m.defaultTaskPlanName); m.name != first {
		t.Error("the name changed during Start")
	}
}

func TestTheImageFormatFollowsThePlatform(t *testing.T) {
	m := NewNewMigration(&nwAPI{pfAPI{fakeAPI{}}})
	m.source, m.method = "images", "convert"
	o := m.o()
	for target, want := range map[string]string{"here": "vhdx", "vsphere": "vmdk", "proxmox": "qcow2", "nutanix": "vhdx"} {
		if m.target = target; m.imgFormat() != want {
			t.Error(target, m.imgFormat())
		}
	}
	said := func() string {
		var out []string
		m.otherChecks(func(s, t, fix string) { out = append(out, s+": "+t+"|"+fix) })
		return strings.Join(out, "\n")
	}
	m.target = "vsphere"
	o.ImgTarget = `E:\Converted\app01.VHDX`
	if s := said(); !strings.Contains(s, "block: The converted disk is named app01.VHDX, but the chosen format is VMDK. End the name in .vmdk in Where, or choose another format in How.|where") {
		t.Error(s)
	}
	o.ImgFormat, o.ImgFormatSet = "vhdx", true
	if s := said(); !strings.Contains(s, "ok: Output format: VHDX, verified after writing.") {
		t.Error(s)
	}
	o.ImgFormat = "raw"
	for name, ok := range map[string]bool{`E:\a.img`: true, `E:\a.raw`: true, `E:\a.vmdk`: false, `E:\folder.vmdk\a`: true, "": true, `E:\srv.example`: true} {
		if o.ImgTarget = name; (m.imgNameWhy() == "") != ok {
			t.Error(name, m.imgNameWhy())
		}
	}
}

func TestAnUnreadOldServerStopsReview(t *testing.T) {
	m := NewNewMigration(&nwAPI{pfAPI{fakeAPI{}}})
	m.source, m.target, m.method = "roles", "winserver", "servermove"
	o := m.o()
	o.RoleOld, o.bad["role"], o.msg["role"] = "WEB01", true, "The name does not exist."
	said := func() string {
		var out []string
		m.otherChecks(func(s, t, fix string) { out = append(out, s+": "+t+"|"+fix) })
		return strings.Join(out, "\n")
	}
	if s := said(); !strings.Contains(s, "block: WEB01 could not be read, so there is nothing to move yet. The name does not exist.|what") {
		t.Error(s)
	}
	f := m.roleOldField()
	f.OnChange("WEB01 ")
	if !o.bad["role"] {
		t.Error("a space is no other name")
	}
	f.OnChange("WEB02")
	if s := said(); o.bad["role"] || o.RoleOld != "WEB02" || strings.Contains(s, "could not be read") {
		t.Error(s)
	}
}

func TestStatusKeepsWhatTheStepsSaid(t *testing.T) {
	m := NewNewMigration(&nwAPI{pfAPI{fakeAPI{}}})
	m.source, m.target, m.method, m.step, m.reached = "roles", "winserver", "servermove", 4, 4
	m.o().RoleOld = "WEB01"
	m.renderStepper()
	m.o().RoleOld = ""
	m.step, m.reached = 5, 5
	if m.renderStepper(); m.stepper.Steps[0].Sum != "WEB01" {
		t.Errorf("%q", m.stepper.Steps[0].Sum)
	}
	m.openStatus("p1")
	if m.renderStepper(); m.stepper.Steps[0].Sum != "" {
		t.Errorf("another migration's words: %q", m.stepper.Steps[0].Sum)
	}
}

type fvFailAPI struct {
	fvAPI
	fail bool
}

func (a *fvFailAPI) Get(ctx context.Context, path string, out any) error {
	if a.fail && strings.HasPrefix(path, "/api/repl/failover") {
		return errors.New("The target did not answer.")
	}
	return a.fvAPI.Get(ctx, path, out)
}

func TestAReadErrorGoesOnceTheReadWorks(t *testing.T) {
	rpMotionOff(t)
	api := &fvFailAPI{fail: true}
	f := NewCopiesFailover(api)
	q := make(uiThread, 64)
	f.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 900})
	f.load(false, false)
	q.drain(func() bool { return f.status.Text != "" })
	api.fail = false
	f.load(false, true)
	q.drain(func() bool { return f.st != nil })
	if f.status.Text != "" || !f.status.Hidden {
		t.Error(f.status.Text)
	}
	f.say("WEB01 was created.", false)
	f.lastSeen = ""
	f.st = nil
	f.load(false, true)
	q.drain(func() bool { return f.st != nil })
	if f.status.Text != "WEB01 was created." {
		t.Error("another message was cleared")
	}
}

func TestOnlyOpenConsolesCount(t *testing.T) {
	c := NewConsoles(&fvAPI{}, func(fn func()) { fn() })
	shown := -1
	c.OnHidden = func(n int) { shown = n }
	gone := &cnSession{key: "a", id: "1", view: &ConsoleView{Status: "connected"}}
	c.sessions = []*cnSession{gone, {key: "b", pending: true}}
	if c.render(); c.Count() != 2 || shown != 2 {
		t.Error(c.Count(), shown)
	}
	gone.view.Status = "failed"
	if c.render(); c.Count() != 1 || shown != 1 {
		t.Error(c.Count(), shown)
	}
}
