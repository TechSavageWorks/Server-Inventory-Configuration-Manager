package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// Each VM of the platform queue has its Move panel, the console of the VM
// made for it and its own log (renderNwQueue).
func TestQueueRowButtons(t *testing.T) {
	m := &NewMigration{target: "proxmox"}
	var console ConsoleTarget
	log := ""
	m.OpenConsole = func(_ *ui.Ctx, c ConsoleTarget) { console = c }
	m.OpenVMLog = func(name string) { log = name }
	texts := func(w ui.Widget) (out []*ui.Button) {
		for _, c := range w.Base().Children {
			out = append(out, c.(*ui.Button))
		}
		return
	}
	var vm NwVM
	vm.ID, vm.Name = "vm-1", "APP01"
	open := func() *ui.Button { return ui.SecondaryButton("Open", "", nil) }
	if b := texts(m.tbRowButtons(open(), vm, PickMade{}, false)); len(b) != 2 || b[1].Text != "Log" {
		t.Fatalf("a VM not created yet has %d buttons", len(b))
	}
	made := PickMade{}
	made.VM.ID = "101"
	b := texts(m.tbRowButtons(open(), vm, made, true))
	if len(b) != 3 || b[1].Text != "Console" || b[2].Text != "Log" {
		t.Fatalf("a created VM has %d buttons", len(b))
	}
	b[1].OnClick()
	b[2].OnClick()
	if (console != ConsoleTarget{Platform: "proxmox", ID: "101", Name: "APP01"}) || log != "APP01" {
		t.Fatalf("console %+v, log %q", console, log)
	}
}
