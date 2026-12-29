package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// A choice of a VM that one route forgets does nothing for whoever copies
// that way: the size (rule 624), then the leftover checkpoint (rule 637).
func TestRoundRequestCarriesEveryChoice(t *testing.T) {
	yes := true
	plan := &mbPlan{}
	vm := &mbVM{DropCheckpoint: true, RDM: mbRDMLeave, Overrides: &mbOverrides{Quiesce: &yes, EjectMedia: &yes}}
	m := vmMachine{ID: "id", Name: "APP1", Datacenter: "dc"}
	copyRound, cutover := reflect.ValueOf(mbRoundRequest(plan, vm, m, false)), reflect.ValueOf(mbRoundRequest(plan, vm, m, true))
	// Every switch of a request, also one added later, must be set here.
	for i := 0; i < copyRound.NumField(); i++ {
		name := copyRound.Type().Field(i).Name
		if copyRound.Field(i).Kind() != reflect.Bool {
			continue
		}
		if copyRound.Field(i).Bool() != (name != "Cutover") {
			t.Errorf("a copy with every choice made has %s = %v", name, copyRound.Field(i).Bool())
		}
		if cutover.Field(i).Bool() != (name != "Quiesce") {
			t.Errorf("a cutover with every choice made has %s = %v", name, cutover.Field(i).Bool())
		}
	}
	if none := mbRoundRequest(plan, &mbVM{}, m, false); none.RemoveLeftover || none.LeavePhysicalRDM || none.EjectMedia || none.VMID != "id" || none.Name != "APP1" || none.Datacenter != "dc" {
		t.Errorf("without a choice: %+v", none)
	}
}

func TestBothRoutesUseTheSameRoundRequest(t *testing.T) {
	read := func(name string) string {
		body, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	for _, name := range []string{"movebatch_windows.go", "movebatch_remote_windows.go"} {
		if text := read(name); strings.Count(text, "mbRoundRequest(plan, vm, m, cutover)") != 1 || strings.Contains(text, "vmMoveRequest{") {
			t.Errorf("%s makes a round request of its own", name)
		}
	}
	// The way to another host adds to the request it is given.
	text := read("hyperv_remote_windows.go")
	start := strings.Index(text, ") hvRemoteRound(")
	if start < 0 || strings.Contains(text[start:], "vmMoveRequest{") {
		t.Error("hvRemoteRound makes a request of its own, which drops the VM's choices")
	}
}
