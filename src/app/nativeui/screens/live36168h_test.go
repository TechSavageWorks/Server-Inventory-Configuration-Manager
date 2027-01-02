package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A server never starts from copies without one of its disks unless that is
// confirmed (rule 685).
func TestStartFromCopiesKeepsAServersDisksTogether(t *testing.T) {
	on := true
	f := NewCopiesFailover(&fvAPI{})
	f.Post = make(uiThread, 64).post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 1400})
	const old, next = "2026-12-21T14:00:00Z", "2026-12-21T15:00:00Z"
	d := func(n, gen int, at string, busy bool) FvCopy {
		return FvCopy{Name: []string{"APP01-disk0.vhdx", "APP01-disk1.vhdx"}[n], Generation: gen, RecoveryPoint: at, Round: at, Busy: busy, Complete: !busy, Job: "j1"}
	}
	show := func(c ...FvCopy) { f.st = &FvState{Folder: `D:\Replicas`, HyperV: &on, Copies: c}; f.render() }
	ticked := func(want string) {
		t.Helper()
		if got := strings.Join(f.checked(), ","); got != want {
			t.Fatalf("ticked %q", got)
		}
	}
	both := "APP01-disk0.vhdx,APP01-disk1.vhdx"
	wait := "Waiting for APP01-disk0.vhdx to finish. All disks of the server are needed."
	// The data disk of a first copy is whole while the boot disk is written.
	show(d(0, 0, old, true), d(1, 2, old, false))
	ticked(both)
	if f.whyDisabled() != wait || !f.startBtn.Disabled {
		t.Fatal(f.whyDisabled())
	}
	f.gen.Value = "2"
	show(d(0, 1, old, false), d(1, 2, old, false))
	if f.gen.Value != "1" {
		t.Fatal("the boot disk decides the firmware once it is whole")
	}
	if f.startBtn.Disabled {
		t.Fatal(f.why.Text)
	}
	// A later round keeps the ticks.
	show(d(0, 0, old, true), d(1, 2, old, false))
	ticked(both)
	if f.why.Text != wait || !f.startBtn.Disabled {
		t.Fatal(f.why.Text)
	}
	show(d(0, 1, next, false), d(1, 2, old, false))
	if !strings.Contains(f.why.Text, "different replication rounds") {
		t.Fatal(f.why.Text)
	}
	show(d(0, 1, next, false), d(1, 2, next, false))
	if f.startBtn.Disabled || !f.without.Hidden {
		t.Fatal(f.why.Text)
	}
	if req, _ := f.StartRequest(); req["without"] != nil {
		t.Fatal(req)
	}
	// A disk left out by hand is named and needs its own tick.
	f.touched = true
	delete(f.chosen, "APP01-disk1.vhdx")
	f.chosenChanged()
	if !strings.HasPrefix(f.why.Text, "APP01-disk1.vhdx belongs to this server too and is not ticked.") || f.without.Hidden || !f.startBtn.Disabled {
		t.Fatal(f.why.Text)
	}
	f.without.Checked = true
	f.sync()
	if f.startBtn.Disabled {
		t.Fatal(f.why.Text)
	}
	req, _ := f.StartRequest()
	if w, _ := req["without"].([]string); len(w) != 1 || w[0] != "APP01-disk1.vhdx" {
		t.Fatal(req)
	}
	// The tick counts for that disk only.
	f.chosen["APP01-disk1.vhdx"] = true
	f.chosenChanged()
	delete(f.chosen, "APP01-disk1.vhdx")
	f.chosenChanged()
	if f.without.Checked {
		t.Fatal("an old confirmation came back")
	}
	// A copy that is in use loses its tick.
	c := d(0, 1, next, false)
	c.Held = "APP01-TEST"
	f.chosen["APP01-disk0.vhdx"] = true
	show(c, d(1, 2, next, false))
	if f.chosen["APP01-disk0.vhdx"] {
		t.Fatal("a held copy stays ticked")
	}
}
