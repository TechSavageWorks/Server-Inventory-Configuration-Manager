package screens

import (
	"testing"
)

// While a finished roll back cleans up the new VM, the headline says that the
// old VM runs again (rule 613).
func TestRollBackCleanUpHeadline(t *testing.T) {
	rb := &RBRecord{State: "running", Steps: []RBStep{{Key: "start", Title: "Start the old VM", State: "running"}}}
	if _, head, short := acHead(nil, "HV02", nil, rb); head != "Rolling back to the old VM: the new VM is turned off first." || short != "Rolling back" {
		t.Fatal(head, short)
	}
	rb.Steps[0].State = "ok"
	rb.Steps = append(rb.Steps, RBStep{Key: "cleanup", Title: "The old VM runs again; cleaning up the new one", State: "running"})
	if tone, head, _ := acHead(nil, "HV02", nil, rb); head != "The old VM runs again; cleaning up the new one." || tone != "warning" {
		t.Fatal(tone, head)
	}
}
