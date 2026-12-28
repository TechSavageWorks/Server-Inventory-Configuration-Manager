package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Discovery's Migrate in New migration opens the wizard on VMs with the
// movable ones ticked, also when the inventory is read after the call.
func TestNewMigrationStartWithVMs(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &nwAPI{pfAPI{fakeAPI{}}}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.StartWithVMs([]string{"vm-1", "vm-4", "vm-8", "vm-9", "vm-404"})
	if m.source != "vms" || m.step != 0 || m.pendingVMs == nil {
		t.Fatal(m.source, m.step, m.pendingVMs)
	}
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.inv != nil && m.plans != nil && m.pendingVMs == nil })
	// A VM already in a plan, the template, the blocked VM and the unknown
	// id stay unticked.
	if !m.picks["vm-4"] || m.picks["vm-1"] || m.picks["vm-8"] || m.picks["vm-9"] || m.picks["vm-404"] || len(m.picks) != 1 {
		t.Fatal(m.picks)
	}
	// A second call once the inventory is here ticks at once and drops the
	// earlier ticks.
	m.StartWithVMs([]string{"vm-6"})
	if m.pendingVMs != nil || m.picks["vm-4"] || !m.picks["vm-6"] {
		t.Fatal(m.picks, m.pendingVMs)
	}
}
