package main

import (
	"strings"
	"testing"
	"time"
)

// A VM taken out of its plan after its cutover, or whose plan was deleted,
// is still moved: it was listed as "Not configured" and offered for another
// move (rule 611).
func TestAMovedVMOutsideAPlanStillSaysCutOver(t *testing.T) {
	at := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	rec := func(id, state string, when time.Time) rbRecord {
		return rbRecord{Plan: "Wave 1", State: state, CutoverAt: when, Source: rbSource{Kind: "vmware", Server: "VC01.example.com", VMID: id}, New: rbNew{Host: "HV02"}}
	}
	moved := asMovedVMs([]rbRecord{
		rec("VM-1", rbStateReady, at),
		rec("vm-2", rbStateDone, at),
		rec("vm-3", rbStateDone, at), rec("vm-3", rbStateReady, at.Add(time.Hour)),
		rec("vm-4", rbStateReady, at), rec("vm-4", rbStateDone, at.Add(time.Hour)),
		{State: rbStateReady, CutoverAt: at, Source: rbSource{Kind: "agent", Server: "vc01.example.com", VMID: "vm-5"}},
	})
	inventory := &vmInventory{Server: "vc01.example.com"}
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		inventory.VMs = append(inventory.VMs, vmMachine{ID: "vm-" + id, Name: "APP0" + id, GuestHostName: "app0" + id + ".example.com", PowerState: "poweredOn"})
	}
	rows, summary := asBuild(asInput{Inventory: inventory, Moved: moved, Now: at.Add(24 * time.Hour)})
	got := map[string]asRow{}
	for _, row := range rows {
		got[row.VM] = row
	}
	for id, want := range map[string]string{"vm-1": asCutOver, "vm-2": asNotConfigured, "vm-3": asCutOver, "vm-4": asNotConfigured, "vm-5": asNotConfigured} {
		if got[id].State != want {
			t.Errorf("%s: %q, want %q", id, got[id].State, want)
		}
	}
	row := got["vm-1"]
	if row.StateText != "Cut over" || len(row.Actions) != 0 || !strings.Contains(row.Reason, "already moved by the migration plan Wave 1") || !strings.Contains(row.Reason, "HV02") || strings.Contains(row.Reason, "Nothing moves") {
		t.Errorf("the row says %q, %q, %v", row.StateText, row.Reason, row.Actions)
	}
	if row.Method != "Already moved" {
		t.Errorf("moved by: %q", row.Method)
	}
	// The same ID on another vCenter is another VM, and one that runs again
	// after its cutover can be moved.
	inventory.Server = "vc02.example.com"
	if rows, _ := asBuild(asInput{Inventory: inventory, Moved: moved, Now: at}); rows[0].Detail != "vc02.example.com" || rows[0].State != asNotConfigured {
		t.Errorf("a VM of another vCenter: %+v", rows[0])
	}
	inventory.Server, inventory.CollectedAt = "vc01.example.com", at.Add(2*time.Hour)
	if rows, _ := asBuild(asInput{Inventory: inventory, Moved: moved, Now: at}); rows[0].State != asNotConfigured {
		t.Errorf("an old VM that runs again: %+v", rows[0])
	}
	if summary.States[asCutOver] != 2 || summary.Scheduled != 0 {
		t.Errorf("summary: %+v", summary.States)
	}
}

// Out of its plan and renamed MIGRATED on the old host, a moved VM vanished
// from Jobs, and its Roll back with it (rule 618).
func TestARenamedMovedVMStaysInJobs(t *testing.T) {
	at := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	rec := rbRecord{ID: "r1", Name: "APP01", Plan: "Wave 1", State: rbStateReady, CutoverAt: at, Source: rbSource{Kind: "hyperv", Server: "HV01", VMID: "vm-1", Name: "APP01"}, New: rbNew{Host: "HV02"}}
	old := vmMachine{ID: "vm-1", Name: vmMigratedName("APP01"), PowerState: "poweredOff"}
	build := func(change func(*asInput)) []asRow {
		in := asInput{Inventory: &vmInventory{Server: "hv01", VMs: []vmMachine{old}, CollectedAt: at.Add(time.Hour)}, Moved: asMovedVMs([]rbRecord{rec}), Now: at.Add(2 * time.Hour)}
		if change != nil {
			change(&in)
		}
		rows, _ := asBuild(in)
		return rows
	}
	for name, change := range map[string]func(*asInput){
		"renamed":             nil,
		"another server read": func(in *asInput) { in.Inventory = &vmInventory{Server: "hv09"} },
		"no server read":      func(in *asInput) { in.Inventory = nil },
	} {
		rows := build(change)
		if len(rows) != 1 || rows[0].Name != "APP01" || rows[0].State != asCutOver || !strings.Contains(rows[0].Reason, "already moved by the migration plan Wave 1") {
			t.Errorf("%s: %+v", name, rows)
		}
	}
	for name, change := range map[string]func(*asInput){
		"still in its plan": func(in *asInput) {
			in.Plans = []mbPlanView{{ID: "p1", Name: "Wave 1", Server: "HV01", VMs: []mbVMView{{mbVM: mbVM{ID: "vm-1", Name: "APP01", State: mbDone}}}}}
		},
		"listed under its own name": func(in *asInput) { in.Inventory.VMs[0].Name = "APP01" },
	} {
		if rows := build(change); len(rows) != 1 {
			t.Errorf("%s: %+v", name, rows)
		}
	}
	if rows := build(func(in *asInput) { in.Now = at.Add(asMovedShown + time.Hour) }); len(rows) != 0 {
		t.Errorf("an old move is only on the Roll back page: %+v", rows)
	}
	if rows := build(func(in *asInput) { in.Inventory.VMs[0].PowerState = "poweredOn" }); len(rows) != 1 || !strings.Contains(rows[0].Reason, "started again") {
		t.Errorf("the old VM runs again: %+v", rows)
	}
}

// Before the next sync a stopped cutover isn't a failed copy (rule 611).
func TestAStoppedCutoverIsNotCalledFailed(t *testing.T) {
	vm := mbVM{ID: "vm-1", Name: "APP01", State: mbFailed, Seeded: true, Error: "a disk of the old VM is larger now", CutoverWhy: "a disk of the old VM is larger now"}
	for want, v := range map[string]mbVM{"Cutover stopped": vm, "Failed": func() mbVM { v := vm; v.Error = "the copy failed later"; return v }()} {
		rows, _ := asBuild(asInput{Now: time.Now(), Plans: []mbPlanView{{ID: "p1", Name: "Wave 1", VMs: []mbVMView{{mbVM: v}}}}})
		if len(rows) != 1 || rows[0].StateText != want {
			t.Errorf("want %q: %+v", want, rows)
		}
	}
}
