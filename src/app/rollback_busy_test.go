package main

import (
	"os"
	"strings"
	"testing"
)

// A roll back and work that starts the new VM never run together (rule 602):
// otherwise the new VM can come on beside the old one.
func TestRollBackAndWorkOnTheNewVMWaitForEachOther(t *testing.T) {
	const id = "4F6C1D6E-2B1A-4C55-9D3E-0F1E2D3C4B5A"
	rec := rbRecord{ID: "r1", Name: "APP01", New: rbNew{Kind: "hyperv", ID: strings.ToLower(id)}}
	list := []rbRecord{{ID: "r0", Name: "APP01", New: rbNew{Kind: "hyperv", ID: id}}, rec}
	if err := rbRunsFor(list, "r1", id); err == nil || !strings.Contains(err.Error(), "APP01 is being rolled back") {
		t.Fatalf("work on a VM that is rolled back is not refused: %v", err)
	}
	for _, c := range [][2]string{{"", id}, {"r1", "11111111-2222-3333-4444-555555555555"}, {"r1", ""}} {
		if err := rbRunsFor(list, c[0], c[1]); err != nil {
			t.Errorf("running %q, VM %q: %v", c[0], c[1], err)
		}
	}
	offline := guestFixStatus{VM: "APP01", HyperVID: id, Via: guestOfflineVia, State: guestFixRunning}
	if why := rbNewVMBusy(rec, []guestFixStatus{offline}, nil); !strings.Contains(why, "The fix-up is changing the disk") {
		t.Errorf("a roll back starts during a fix-up that starts the VM: %q", why)
	}
	if why := rbNewVMBusy(rec, nil, []tcRecord{{HyperVID: id, Busy: "going back"}}); !strings.Contains(why, "going back to its checkpoint") {
		t.Errorf("a roll back starts while the VM goes back to a checkpoint: %q", why)
	}
	// Windows already runs in the VM, so nothing starts it later.
	offline.State = guestFixWaiting
	if why := rbNewVMBusy(rec, []guestFixStatus{offline, {HyperVID: id, State: guestFixRunning, Via: "PowerShell Direct"}}, []tcRecord{{HyperVID: id, Busy: "removing"}}); why != "" {
		t.Errorf("a roll back waits without need: %q", why)
	}
	for file, want := range map[string]int{"guest_offline_windows.go": 2, "guest_autofix_windows.go": 1, "tcheckpoint_windows.go": 1, "movebatch_diagnose_windows.go": 2} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(string(data), "a.rollingBack("); got != want {
			t.Errorf("%s asks for a running roll back %d times, want %d", file, got, want)
		}
	}
}
