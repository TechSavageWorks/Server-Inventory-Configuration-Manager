package main

import (
	"reflect"
	"testing"
)

// A size chosen in New migration was checked at Start and then lost: Create
// built each VM from a list of fields without it (rule 623; fault 242 of the
// Hyper-V lab). Everything the request sets for a VM must be in the saved plan.
func TestANewPlanKeepsEverythingChosenForItsVMs(t *testing.T) {
	runner, now := mbTestRunner(t, &mbFakeTarget{})
	want := mbVMs("app01")[0]
	want.Wave, want.Method = 3, mbMethodOffline
	want.Size = &mbSize{MemoryMB: 8192, CPUs: 2, Dynamic: true, MinMB: 4096, MaxMB: 16384}
	plan, err := runner.Create("Wave 1", "vc.example.com", mbSettings{StartAt: now.AddDate(0, 0, 1), SyncMinutes: 30, Concurrency: 2}, []mbVM{want})
	if err != nil {
		t.Fatal(err)
	}
	want.State = mbWaiting
	if got := *plan.VMs[0]; !reflect.DeepEqual(got, want) {
		t.Fatalf("the plan holds %+v\nchosen was %+v", got, want)
	}
	views, _, _ := runner.View()
	if size := views[0].VMs[0].Size; size == nil || size.MemoryMB != 8192 || size.CPUs != 2 {
		t.Fatalf("size %+v", size)
	}
}
