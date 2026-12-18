package main

import (
	"strings"
	"testing"
)

// Rule 329: with the application check on, the cutover stops the database
// it proves before the final copy; with nothing stopped, the review warns.
func TestIsolationStopsTheOldServersWritersBeforeTheFinalCopy(t *testing.T) {
	base := replJobSpec{ID: "job-1", NoStopFor: "agent"}
	next, added, warning := accessWriterPlan(base, accessChoice{Applications: true})
	if len(added) != 1 || added[0] != "MSSQLSERVER" || !lrContains(next.StopServices, "MSSQLSERVER") || next.NoStopFor != "" || warning != "" {
		t.Fatalf("writer not stopped: %+v %v %q", next, added, warning)
	}
	if len(base.StopServices) != 0 || base.NoStopFor != "agent" {
		t.Fatal("the reviewed job was changed in place")
	}
	if err := checkCutoverServices(append([]string(nil), next.StopServices...)); err != nil {
		t.Fatalf("the cutover refuses the added stop: %v", err)
	}
	again, added, _ := accessWriterPlan(next, accessChoice{Applications: true})
	if len(added) != 0 || len(again.StopServices) != 1 {
		t.Fatalf("a listed writer was added twice: %v %v", again.StopServices, added)
	}
	listed := replJobSpec{StopServices: []string{"mssqlserver", "OrdersApp"}}
	if _, added, warning = accessWriterPlan(listed, accessChoice{Applications: true}); len(added) != 0 || warning != "" {
		t.Fatalf("case of a listed service ignored: %v %q", added, warning)
	}
	next, added, warning = accessWriterPlan(base, accessChoice{})
	if len(added) != 0 || len(next.StopServices) != 0 || next.NoStopFor != "agent" || warning != accessWritersWarning {
		t.Fatalf("no application check and nothing stopped must warn: %v %q", added, warning)
	}
	if _, _, warning = accessWriterPlan(listed, accessChoice{}); warning != "" {
		t.Fatalf("a job that stops services must not warn: %q", warning)
	}
	for _, text := range []string{accessWritersWarning, accessWriterNote([]string{"MSSQLSERVER"})} {
		if strings.Contains(text, "SIMM") || !strings.Contains(text, "final copy") {
			t.Fatalf("message: %q", text)
		}
	}
	if accessWriterNote(nil) != "" {
		t.Fatal("note without a change")
	}
}
