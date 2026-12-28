//go:build windows

package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestP7CapacityBeforeRehearsal(t *testing.T) {
	for _, tc := range []struct {
		max, saved int
		stage      string
		ok         bool
	}{
		{0, 61, "move", true}, {0, 62, "move", false}, {64, 63, "move", false}, {64, 62, "return", true}, {64, 63, "return", false}, {64, 63, "protect", true}, {64, 64, "protect", false},
		{65, 0, "move", false}, {96, 93, "move", false}, {-1, 3, "move", false}, {0, -1, "return", false}, {64, 1, "other", false}} {
		if err := tripCheckCapacity(tc.max, tc.saved, tripRemaining(tc.stage)); (err == nil) != tc.ok {
			t.Errorf("wrong result for %+v: %v", tc, err)
		}
	}
}

func TestP7CapacityKeepsPausedHistory(t *testing.T) {
	a, _, _, r, _ := replTestSetup(t)
	first := map[string]string{}
	for i := 0; i <= replMaxJobs; i++ {
		s := replTestSpec(r)
		s.Name = fmt.Sprintf("History%02d", i)
		for j := range s.Disks {
			s.Disks[j].Target = fmt.Sprintf("job%d-%d.vhdx", i, j)
		}
		v, e := a.SaveJob(s)
		if i == replMaxJobs {
			if e == nil || !strings.Contains(e.Error(), fmt.Sprintf("at most %d", replMaxJobs)) || v.Spec.ID != "" {
				t.Fatal("capacity no longer refuses a new job atomically")
			}
			break
		}
		if e != nil || v.Spec.ID == "" {
			t.Fatalf("save %d: %v", i, e)
		}
		if e = a.Action(v.Spec.ID, "pause"); e != nil {
			t.Fatal(e)
		}
		first[v.Spec.ID] = rvRevision(v.Spec)
	}
	if len(first) != replMaxJobs || len(a.Jobs()) != len(first) {
		t.Fatal("a job changed")
	}
	for _, v := range a.Jobs() {
		if v.Status.State != replStatePaused || first[v.Spec.ID] != rvRevision(v.Spec) {
			t.Fatal("paused plan lost or changed")
		}
	}
}
