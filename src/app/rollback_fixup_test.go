package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// A roll back turns the new VM off on purpose, so its fix-up may not ask
// anybody to start it, nor report anything later (rule 604).
func TestARollBackEndsTheFixUpOfItsNewVM(t *testing.T) {
	const id = "4F6C1D6E-2B1A-4C55-9D3E-0F1E2D3C4B5A"
	board := &guestFixBoard{}
	waiting := guestFixStatus{VM: "APP01", HyperVID: id, Via: guestOfflineVia, State: guestFixWaiting, Started: time.Now(), LastTry: "APP01 is Off"}
	board.Set(waiting)
	board.Set(guestFixStatus{VM: "APP02", HyperVID: "11111111-2222-3333-4444-555555555555", State: guestFixWaiting})
	board.Hold(strings.ToLower(id))
	got := board.Get("APP01")
	if got.State != guestFixSkipped || !got.RolledBack || got.LastTry != "" || !strings.Contains(got.Message, "rolled back") {
		t.Fatalf("the fix-up still asks for the new VM: %+v", got)
	}
	if board.Get("APP02").State != guestFixWaiting {
		t.Error("another VM's fix-up was ended")
	}
	board.Tried("APP01", "APP01 is Off")
	board.Update("APP01", guestFixRunning, "Windows answers")
	board.Set(guestFixStatus{VM: "APP01", HyperVID: id, State: guestFixFailed, Message: "did not report"})
	if got = board.Get("APP01"); got.State != guestFixSkipped || got.LastTry != "" {
		t.Errorf("the ended fix-up came back during the roll back: %+v", got)
	}
	// The new VM could not be turned off, so it is still the server.
	board.Release(id, true)
	if got = board.Get("APP01"); got.State != guestFixFailed || got.Message != "did not report" || got.RolledBack {
		t.Errorf("the fix-up's own end is lost after a failed roll back: %+v", got)
	}
	// A new fix-up after a finished roll back counts again.
	board.Hold(id)
	if board.Release(id, false); board.Held(id) {
		t.Error("the VM is still held")
	}
	if board.Set(waiting); board.Get("APP01").State != guestFixWaiting {
		t.Error("a new fix-up doesn't show")
	}
	if board.Hold(""); board.Held("") {
		t.Error("a VM without an ID is held")
	}
}

// After a roll back the old Linux server answers at the address the fix-up
// waits for; it must never be changed (rule 604).
func TestALinuxFixUpStopsWhenItsVMIsRolledBack(t *testing.T) {
	data, err := os.ReadFile("linux_fixup_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	dial, run := strings.Index(text, "lxDialUntil(ctx, target, lxFixupWait"), strings.Index(text, "a.lxRunOn(client, target, key, options, true)")
	if dial < 0 || run < dial || strings.Count(text[dial:run], "a.fixups.Held(hyperVID)") != 2 {
		t.Error("the wait and the start of the Linux fix-up must both ask for a roll back")
	}
}

// The script after cutover may switch DNS or a load balancer, so it never runs
// for a server that is back on its old VM (rule 604).
func TestARollBackClosesTheWaitingCutoverSteps(t *testing.T) {
	const id = "4F6C1D6E-2B1A-4C55-9D3E-0F1E2D3C4B5A"
	var board cxBoard
	steps := []cxStep{{Key: cxStepPre, State: cxDone}, {Key: cxStepDNS, State: cxWaiting}, {Key: cxStepPost, State: cxPending}}
	board.Start(cxStatus{VM: "APP01", HyperVID: id, Steps: steps})
	board.Start(cxStatus{VM: "APP02", HyperVID: "11111111-2222-3333-4444-555555555555", Steps: []cxStep{{Key: cxStepPost, State: cxPending}}})
	board.RolledBack(strings.ToLower(id))
	got := board.Get("APP01")
	if got.Steps[0].State != cxDone || got.Steps[1].State != cxSkipped || got.Steps[2].State != cxSkipped || !strings.Contains(got.Steps[2].Message, "rolled back") {
		t.Errorf("steps after the roll back: %+v", got.Steps)
	}
	if board.Get("APP02").Steps[0].State != cxPending {
		t.Error("another VM's script was closed")
	}
	cutover := time.Now()
	list := []rbRecord{{Name: "APP01", New: rbNew{Kind: "hyperv", ID: id}, State: rbStateDone, Finished: cutover.Add(time.Minute)}}
	if rbDoneFor(list, strings.ToLower(id), cutover) == nil {
		t.Error("a rolled back VM may still get its script")
	}
	if err := rbDoneFor(list, id, cutover.Add(time.Hour)); err != nil {
		t.Errorf("a later cutover of the same VM is refused: %v", err)
	}
	if list[0].State = rbStateReady; rbDoneFor(list, id, cutover) != nil {
		t.Error("a VM that is not rolled back is refused")
	}
	data, err := os.ReadFile("cutover_actions_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, name := range []string{"cxRunAfter(name", "cxRunPost(name", "cxApplyDNS(name"} {
		body := text[strings.Index(text, "func (a *application) "+name):]
		if body = body[:strings.Index(body[1:], "\nfunc ")]; !strings.Contains(body, "a.rolledBack(") {
			t.Errorf("%s must ask for a roll back itself", name)
		}
	}
}
