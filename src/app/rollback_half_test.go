package main

import (
	"strings"
	"testing"
	"time"
)

// A roll back whose old VM did not start left both VMs off, and Jobs said
// "Rolled back: the old VM runs again" with Migrate again as the next step
// (rule 621; fault 240 of the Hyper-V lab).
func TestARollbackWithoutItsOldVMIsNotRolledBack(t *testing.T) {
	const stopped = "The new VM is off, but the old VM did not start. Follow the steps below."
	const dns = "app01 is back on the old VM, but the DNS records were not put back."
	fake := &mbFakeTarget{}
	runner, now := mbTestRunner(t, fake)
	runner.target = &mbRBFakeTarget{mbFakeTarget: fake}
	plan, _ := runner.Create("Wave 1", "vc.example.com", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2}, mbVMs("app01"))
	runner.Sweep()
	_ = runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, *now)
	runner.Sweep()
	look := func() (asRow, mbSummary, string) {
		plans, _, _ := runner.View()
		return asPlanRow(plans[0], plans[0].VMs[0], *now), plans[0].Summary, plans[0].VMs[0].HyperVID
	}
	_, _, newID := look()
	runner.MarkRolledBack("Wave 1", newID, "app01", "HV02", stopped, true, *now)
	row, sum, _ := look()
	if row.State != asRolledBack || row.StateText != asHalfBack || !strings.Contains(row.Reason, "nobody can use this server") || strings.Contains(row.Reason, "Migrate again") || strings.Contains(row.Reason, "runs again") {
		t.Fatalf("row %+v", row)
	}
	if sum.RolledBack != 1 || sum.HalfBack != 1 || sum.Done != 0 {
		t.Fatalf("summary %+v", sum)
	}
	if ev := alEventFromRow(alRolledBack, row, *now); ev.Severity != "error" || ev.Title != asHalfBack {
		t.Fatalf("alert %+v", ev)
	}
	for _, again := range []bool{true, false} {
		if err := runner.BeginRollbackAction(plan.ID, "vm-app01", again); err == nil || !strings.Contains(err.Error(), "partly rolled back") {
			t.Fatalf("again %v: %v", again, err)
		}
	}
	// Roll back again that starts the old VM finishes it, and so does one
	// that only leaves the DNS records.
	for _, done := range []struct {
		message string
		partial bool
	}{{dns, true}, {"app01 is rolled back.", false}} {
		runner.MarkRolledBack("Wave 1", newID, "app01", "HV02", done.message, done.partial, *now)
		if row, sum, _ := look(); row.StateText != "Rolled back" || sum.HalfBack != 0 || !strings.Contains(row.Reason, "the old VM runs again") || !strings.Contains(row.Reason, "Migrate again") {
			t.Fatalf("%q: row %+v summary %+v", done.message, row, sum)
		}
	}

	// Its checkpoint stays until the old VM runs.
	r := tcRecord{ID: "c1", VM: "app01", HyperVID: newID, Created: now.Add(-3 * time.Hour)}
	if mode, hold := tcJudgeReady(tcReadyInput{Record: r, HalfBack: true, Now: *now}); mode != "" || !strings.Contains(hold, "old VM does not run yet") {
		t.Fatalf("checkpoint: %q %q", mode, hold)
	}

	// Out of its plan it is listed as partly rolled back too.
	rec := rbRecord{ID: "r1", Name: "app01", Plan: "Wave 1", State: rbStatePartial, Message: stopped, CutoverAt: *now, Source: rbSource{Kind: "hyperv", Server: "HV01", VMID: "vm-1", Name: "app01"}, New: rbNew{Host: "HV02"}}
	rows, _ := asBuild(asInput{Moved: asMovedVMs([]rbRecord{rec}), Now: now.Add(time.Hour)})
	if len(rows) != 1 || rows[0].State != asRolledBack || rows[0].StateText != asHalfBack {
		t.Fatalf("rows %+v", rows)
	}
	rec.Message = dns
	if left := asMovedVMs([]rbRecord{rec}); len(left) != 0 {
		t.Fatalf("back on the old VM: %+v", left)
	}
}

// The log ends with what the row shows: never "rolled back" while both VMs
// are off (tools lab, 2026-12-29).
func TestThePlanLogLineSaysPartlyRolledBack(t *testing.T) {
	rec := rbRecord{Name: "app01", Plan: "Wave 1", State: rbStatePartial, Message: "The new VM is off, but the old VM did not start. Follow the steps below."}
	if line := rbPlanLogLine(rec); !strings.HasPrefix(line, "Partly rolled back.") || !strings.Contains(line, "Roll back again") || strings.Contains(line, "Migrate again") {
		t.Error(line)
	}
	rec.Message = "app01" + rbBackBut + "the DNS records were not put back."
	if line := rbPlanLogLine(rec); !strings.Contains(line, "as rolled back in part; Migrate again") {
		t.Error(line)
	}
	rec.State = rbStateDone
	if line := rbPlanLogLine(rec); !strings.Contains(line, "shows app01 as rolled back; Migrate again") {
		t.Error(line)
	}
}
