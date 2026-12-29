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
	if rows, _ := asBuild(asInput{Inventory: inventory, Moved: moved, Now: at}); rows[0].State != asNotConfigured {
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
