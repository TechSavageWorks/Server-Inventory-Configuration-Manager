package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func swapCheckPlan() *vsPlan {
	return &vsPlan{Source: "OLD01", Agent: "a1", Job: "j1", SystemMethod: "files",
		Pairs: []vsPair{{Letter: "C", System: true, Dest: `C:\Moved server\C`}, {Letter: "D", Dest: `D:\`}}}
}

// The Windows swap is part of the cutover's readiness and is checked before
// the old server is stopped (rule 292).
func TestReadinessChecksTheWindowsSwapBeforeTheCutover(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	in := rdyTestInput(now)
	if _, ok := rdySwapCheck(in, now); ok {
		t.Fatal("a job without a files stage has no swap check")
	}
	in.Plan = swapCheckPlan()
	in.SwapSupported = true
	c, _ := rdySwapCheck(in, now)
	if c.Status != rdyUnknown || !c.Required || c.Action != "swapcheck" {
		t.Fatalf("unchecked %+v", c)
	}
	in.SwapCheck = &sfCheck{At: now.Add(-time.Minute), Job: "j1", Blocks: []string{"BitLocker protects C:."}}
	r := rdyEvaluate(in)
	if c := rdyFind(t, r, "swap"); c.Status != rdyFail || c.Action != "swapcheck" || !strings.Contains(c.Detail, "BitLocker") {
		t.Fatalf("blocked %+v", c)
	}
	if r.Decision != rdyBlocked || rdyGate(r, "") == nil || !rdyRereadWorth(r) {
		t.Fatalf("a swap that cannot run must block the cutover: %s", r.Decision)
	}
	in.SwapCheck = &sfCheck{At: now.Add(-time.Minute), Job: "j1", Notes: []string{"Kept in Before move."}}
	if c := rdyFind(t, rdyEvaluate(in), "swap"); c.Status != rdyPass || !strings.Contains(c.Detail, "Before move") {
		t.Fatalf("pass %+v", c)
	}
	in.SwapCheck.At = now.Add(-2 * time.Hour)
	if c := rdyFind(t, rdyEvaluate(in), "swap"); c.Status != rdyStale || c.Action != "swapcheck" {
		t.Fatalf("old check %+v", c)
	}
	in.SwapCheck = &sfCheck{At: now, Job: "other"}
	if c := rdyFind(t, rdyEvaluate(in), "swap"); c.Status != rdyUnknown {
		t.Fatalf("another job's check %+v", c)
	}
	in.SwapSupported = false
	if c := rdyFind(t, rdyEvaluate(in), "swap"); c.Status != rdyNA {
		t.Fatalf("an older target %+v", c)
	}
}

func TestSwapCheckNeedsTheVirtIODriversBeforeTheOldServerStops(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	facts := &bhFacts{Notes: []string{"n"}, GuestDrivers: &bhGuestDrivers{KVM: true, PlatformName: "Scale HyperCore", Missing: []bhMissingDevice{{VirtIO: true}}}}
	c := sfCheckFrom(facts, nil, "j1", `C:\Moved server\C`, false, now)
	if c.Fix != "drivers" || len(c.Blocks) != 1 || !strings.Contains(c.Blocks[0], "Scale HyperCore") {
		t.Fatalf("drivers %+v", c)
	}
	if sfCheckProblem(&c, "j1", now) == "" {
		t.Fatal("missing drivers must stop the cutover")
	}
	err := sfCheckGateError(&c, sfCheckProblem(&c, "j1", now), false)
	if !strings.Contains(err.Error(), "Nothing was stopped") || !strings.Contains(err.Error(), "Download the drivers") {
		t.Fatalf("gate %v", err)
	}
	if err := sfCheckGateError(&c, "x", true); !strings.Contains(err.Error(), "not shut down") {
		t.Fatalf("shutdown gate %v", err)
	}
	ready := sfCheckFrom(facts, nil, "j1", "", true, now)
	if ready.Fix != "" || sfCheckProblem(&ready, "j1", now) != "" {
		t.Fatalf("drivers here %+v", ready)
	}
	failed := sfCheckFrom(nil, errors.New("access denied"), "j1", "", false, now)
	if failed.Error == "" || !strings.Contains(sfCheckProblem(&failed, "j1", now), "could not run") {
		t.Fatalf("failed %+v", failed)
	}
	if sfCheckProblem(nil, "j1", now) == "" || sfCheckProblem(&ready, "j2", now) == "" || sfCheckProblem(&ready, "j1", now.Add(time.Hour)) == "" {
		t.Fatal("missing, another job's and old checks must not pass")
	}
}

// A refused cutover reads its readiness again and names what changed.
func TestReadinessRefusalNamesWhatChanged(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	in := rdyTestInput(now)
	in.Plan = swapCheckPlan()
	before := rdyRevisionParts(in)
	oldRev := rdyEvaluate(in).Revision
	in.View.Spec.StopServices = []string{"W3SVC", "MSSQLSERVER"}
	in.Plan.Pairs[1].Dest = `E:\`
	after := rdyRevisionParts(in)
	res := rdyEvaluate(in)
	changed := rdyChanged(before, after)
	if len(changed) != 2 || changed[0] != "the drives" || changed[1] != "the services to stop" {
		t.Fatalf("changed %v", changed)
	}
	if rdyChanged(nil, after) != nil || len(rdyChanged(after, after)) != 0 {
		t.Fatal("unknown or equal parts")
	}
	res.Decision = rdyReview
	e := rdyRefusal(rdyGate(res, oldRev), res, oldRev, changed)
	if !strings.Contains(e.Error(), "the drives and the services to stop changed") || e.Result.Revision != res.Revision {
		t.Fatalf("refusal %v", e)
	}
	var s rdyStore
	s.remember(oldRev, before)
	if s.partsOf(oldRev)["drives"] != before["drives"] || s.partsOf("nope") != nil {
		t.Fatal("remember")
	}
}

// Rule 488: ticking Restart and pressing Cut over now is one decision.
func TestTheChoiceConfirmedWithTheCutoverIsNoChange(t *testing.T) {
	in := rdyTestInput(time.Now())
	in.Plan = swapCheckPlan()
	before := rdyRevisionParts(in)
	in.Plan.Restart = !in.Plan.Restart
	chosen := &rdyChosen{Shutdown: in.Plan.Shutdown, Restart: in.Plan.Restart}
	if !rdyOnlyChosen(before, rdyRevisionParts(in), in.Plan, chosen) {
		t.Fatal("the confirmed choice was taken for a change")
	}
	if rdyOnlyChosen(before, rdyRevisionParts(in), in.Plan, nil) || rdyOnlyChosen(before, rdyRevisionParts(in), in.Plan, &rdyChosen{Shutdown: chosen.Shutdown, Restart: !chosen.Restart}) {
		t.Fatal("a choice nobody confirmed must be reviewed")
	}
	in.Plan.Pairs[1].Dest = `E:\`
	if rdyOnlyChosen(before, rdyRevisionParts(in), in.Plan, chosen) {
		t.Fatal("other changes must be reviewed")
	}
}

// Undo the C: swap: the computer's own files come back from Before move and
// the moved server's go back to the stage (rule 292).
func TestSwapUndoPutsTheOwnWindowsBack(t *testing.T) {
	root := swapTestVolume(t, true)
	now := time.Date(2026, 12, 16, 10, 30, 0, 0, time.Local)
	var armed []string
	defer func(f func(string, bool) error) { swapArmBoot = f }(swapArmBoot)
	swapArmBoot = func(entry string, arm bool) error {
		armed = append(armed, entry+map[bool]string{true: "+", false: "-"}[arm])
		return nil
	}
	moved := filepath.Join(root, vsStageFolderName)
	entry := "{11111111-2222-3333-4444-555555555555}"
	if err := swapWriteJSON(filepath.Join(moved, "swap.json"), swapPlan{Marker: sfTestMarker, Stage: "C", Folder: vsStageFolderName, Entry: entry}); err != nil {
		t.Fatal(err)
	}
	res := swapSystem(root, sfTestMarker, now, nil)
	if !res.OK || len(armed) != 2 || armed[0] != entry+"+" || armed[1] != entry+"-" {
		t.Fatalf("swap %+v armed %v", res, armed)
	}
	// The moved server ran and wrote a page file at the root.
	if err := os.WriteFile(filepath.Join(root, "pagefile.sys"), []byte("pf"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, why := swapUndoReady(root); why != "" {
		t.Fatal(why)
	}
	if got, marker := swapDoneEntry(root); got != entry || marker != sfTestMarker {
		t.Fatalf("done entry %q %q", got, marker)
	}
	if _, err := swapWriteUndo(root, entry, "test", now); err == nil {
		t.Fatal("an undo with no swap image must be refused")
	}
	for _, n := range []string{"swap.wim", "boot.sdi"} {
		p := filepath.Join(root, "SIMMSwap", n)
		_ = os.MkdirAll(filepath.Dir(p), 0700)
		_ = os.WriteFile(p, []byte("x"), 0600)
	}
	if _, err := swapWriteUndo(root, entry, "test", now); err != nil {
		t.Fatal(err)
	}
	if r, _ := swapFindUndo([]string{t.TempDir(), root}, sfTestMarker); r != root {
		t.Fatal("undo request not found")
	}
	armed = nil
	u := swapUndo(root, sfTestMarker, now.Add(time.Hour), nil)
	if !u.OK || len(armed) != 2 {
		t.Fatalf("undo %+v armed %v", u, armed)
	}
	if readText(t, filepath.Join(root, `Windows/System32/config/SYSTEM`)) != "old" || readText(t, filepath.Join(root, `Users/a.txt`)) != "old user" {
		t.Fatal("own Windows not back")
	}
	if readText(t, filepath.Join(moved, `C/Windows/System32/config/SYSTEM`)) != "moved" || readText(t, filepath.Join(moved, `C/pagefile.sys`)) != "pf" {
		t.Fatal("moved server's files not kept in the stage")
	}
	if readText(t, filepath.Join(root, "bootmgr")) != "boot" {
		t.Fatal("boot files must stay")
	}
	if _, err := os.Stat(filepath.Join(root, res.Before)); !os.IsNotExist(err) {
		t.Fatal("the emptied Before move folder should go")
	}
	if _, err := os.Stat(filepath.Join(moved, "undo-done.json")); err != nil {
		t.Fatal("undo.json not marked done")
	}
	if _, why := swapUndoReady(root); !strings.Contains(why, "already undone") {
		t.Fatalf("a second undo: %q", why)
	}
	if r, _ := swapFindUndo([]string{root}, sfTestMarker); r != "" {
		t.Fatal("a done undo must not run again")
	}
}

func TestSwapUndoFinishesAfterAPowerCut(t *testing.T) {
	root := swapTestVolume(t, true)
	now := time.Date(2026, 12, 16, 10, 30, 0, 0, time.Local)
	res := swapSystem(root, sfTestMarker, now, nil)
	if !res.OK {
		t.Fatal(res.Error)
	}
	moved := filepath.Join(root, vsStageFolderName)
	if err := swapWriteJSON(filepath.Join(moved, "undo.json"), swapUndoRequest{Marker: sfTestMarker}); err != nil {
		t.Fatal(err)
	}
	// The first try planned its journal and moved one item, then the power went.
	before := filepath.Join(root, res.Before)
	j := swapJournal{Marker: sfTestMarker, Before: res.Before, Stage: "C", Phase: "moving", Moves: []swapMove{
		{From: filepath.Join(root, "Data"), To: filepath.Join(moved, "C", "Data")},
		{From: filepath.Join(root, "Windows"), To: filepath.Join(moved, "C", "Windows")},
		{From: filepath.Join(before, "Users"), To: filepath.Join(root, "Users")},
		{From: filepath.Join(before, "Windows"), To: filepath.Join(root, "Windows")},
	}}
	if err := swapWriteJSON(filepath.Join(moved, "undo-journal.json"), j); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "Data"), filepath.Join(moved, "C", "Data")); err != nil {
		t.Fatal(err)
	}
	u := swapUndo(root, sfTestMarker, now, nil)
	if !u.OK || u.Moved != 4 {
		t.Fatalf("resume %+v", u)
	}
	if readText(t, filepath.Join(root, `Windows/System32/config/SYSTEM`)) != "old" || readText(t, filepath.Join(moved, `C/Data/b.txt`)) != "moved data" {
		t.Fatal("resumed undo did not finish")
	}
	var sj swapJournal
	data, _ := os.ReadFile(filepath.Join(moved, "swap-journal.json"))
	if json.Unmarshal(data, &sj) != nil || sj.Phase != "undone" {
		t.Fatalf("swap journal %+v", sj)
	}
}

func TestSwapUndoRefusesWithoutTheOwnWindows(t *testing.T) {
	root := swapTestVolume(t, true)
	if _, why := swapUndoReady(root); why == "" {
		t.Fatal("no swap yet must be refused")
	}
	res := swapSystem(root, sfTestMarker, time.Date(2026, 12, 16, 10, 30, 0, 0, time.Local), nil)
	if err := os.RemoveAll(filepath.Join(root, res.Before, "Windows")); err != nil {
		t.Fatal(err)
	}
	if _, why := swapUndoReady(root); !strings.Contains(why, "no longer") {
		t.Fatalf("why %q", why)
	}
	_ = swapWriteJSON(filepath.Join(root, vsStageFolderName, "undo.json"), swapUndoRequest{Marker: sfTestMarker})
	if u := swapUndo(root, sfTestMarker, time.Now(), nil); u.OK || u.Moved != 0 {
		t.Fatalf("undo without the own Windows must move nothing: %+v", u)
	}
	if readText(t, filepath.Join(root, `Windows/System32/config/SYSTEM`)) != "moved" {
		t.Fatal("moved server must stay")
	}
}

// The Prepare rehearsal (rule 307) the cutover reads comes from the last
// swap check: only that job's, only when it ran, and failing on any write
// the rehearsal could not fix.
func TestPrepareRehearsalFromSwapCheck(t *testing.T) {
	now := time.Now()
	if _, err := sfRehearsalFrom(nil, "j"); err == nil {
		t.Fatal("no check must mean no rehearsal")
	}
	if _, err := sfRehearsalFrom(&sfCheck{At: now, Job: "j"}, "j"); err == nil {
		t.Fatal("a check that did not rehearse must not count")
	}
	if _, err := sfRehearsalFrom(&sfCheck{At: now, Job: "other", Rehearsed: true}, "j"); err == nil {
		t.Fatal("another job's rehearsal must not count")
	}
	r, err := sfRehearsalFrom(&sfCheck{At: now, Job: "j", Rehearsed: true, RehearsalSeconds: 3, Blocks: []string{"Windows Update waits."}}, "j")
	if err != nil || !r.OK || !r.InjectsStorage || r.Seconds != 3 {
		t.Fatalf("clean rehearsal: %+v %v", r, err)
	}
	r, err = sfRehearsalFrom(&sfCheck{At: now, Job: "j", Rehearsed: true, Blocks: []string{sfRehearsalPrefix + "the swap folder: denied"}}, "j")
	if err != nil || r.OK || !strings.Contains(r.Detail, "swap folder") {
		t.Fatalf("failed write: %+v %v", r, err)
	}
	f := &bhFacts{Rehearsed: true, RehearsalSeconds: 4}
	if c := sfCheckFrom(f, nil, "j", `C:\Moved server\C`, true, now); !c.Rehearsed || c.RehearsalSeconds != 4 {
		t.Fatalf("sfCheckFrom lost the rehearsal: %+v", c)
	}
}

// Winre.wim is Hidden and System: Get-Item finds it only with -Force
// (lab run 2026-12-16, rule 306's driver check never ran).
func TestWinreListingReadsAHiddenImage(t *testing.T) {
	b, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "$info = Get-Item -LiteralPath $Wim -Force -ErrorAction SilentlyContinue") {
		t.Fatal("Get-WinreListing must read the hidden recovery image with -Force")
	}
}
