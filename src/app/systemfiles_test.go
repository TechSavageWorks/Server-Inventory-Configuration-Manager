package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sfTestMarker = "0123456789abcdef0123456789abcdef"

func TestSystemDriveMethodIsChosenByWhatThisComputerHas(t *testing.T) {
	used := int64(100) * vsGiB
	enough := vsSystemNeed(used)
	ok := vsSystemFacts{Used: used, Free: enough, WinRE: true}
	if m, why := vsChooseSystemMethod(ok); m != "files" || why == "" {
		t.Fatalf("enough room, WinRE: got %q %q", m, why)
	}
	for name, f := range map[string]vsSystemFacts{
		"short of space": {Used: used, Free: enough - 1, WinRE: true},
		"no WinRE":       {Used: used, Free: enough},
		"BitLocker":      {Used: used, Free: enough, WinRE: true, BitLocker: true},
		"from a VHD":     {Used: used, Free: enough, WinRE: true, FromVHD: true},
		"blocked":        {Used: used, Free: enough, WinRE: true, Block: "Robocopy cannot copy links here."},
	} {
		if m, why := vsChooseSystemMethod(f); m != "vhdx" || why == "" {
			t.Fatalf("%s: got %q %q", name, m, why)
		}
	}
}

func TestSystemDriveChoiceKeepsThePersonsChoiceWhileItFits(t *testing.T) {
	used := int64(50) * vsGiB
	fits := vsSystemFacts{Used: used, Free: vsSystemNeed(used), WinRE: true}
	short := vsSystemFacts{Used: used, Free: 1, WinRE: true}
	plan := &vsPlan{}
	if m, msg := vsSystemDecision(plan, fits, ""); m != "files" || msg != "" || plan.SystemSet {
		t.Fatalf("auto: %q %q set=%v", m, msg, plan.SystemSet)
	}
	if m, _ := vsSystemDecision(plan, fits, "vhdx"); m != "vhdx" || !plan.SystemSet {
		t.Fatalf("chosen vhdx: %q", m)
	}
	if m, _ := vsSystemDecision(plan, fits, ""); m != "vhdx" {
		t.Fatalf("a later read must keep the person's vhdx: %q", m)
	}
	if _, msg := vsSystemDecision(plan, short, "files"); msg == "" || plan.SystemMethod != "vhdx" {
		t.Fatalf("files that do not fit must be refused and change nothing: %q %q", msg, plan.SystemMethod)
	}
	if m, _ := vsSystemDecision(plan, fits, "files"); m != "files" || !plan.SystemSet {
		t.Fatalf("chosen files: %q", m)
	}
	if m, _ := vsSystemDecision(plan, short, ""); m != "vhdx" || plan.SystemSet || !strings.Contains(plan.SystemWhy, "no longer fits") {
		t.Fatalf("files that stop fitting fall back with why: %q %q", m, plan.SystemWhy)
	}
	if m, _ := vsSystemDecision(plan, fits, "auto"); m != "files" || plan.SystemSet {
		t.Fatalf("back to choose for me: %q", m)
	}
}

func TestStagedSystemDriveCountsOnlyItsOwnData(t *testing.T) {
	p := vsPair{System: true, Base: 30 * vsGiB, Dest: `C:\Moved server\C\`}
	if got := vsLessBase(p, 45*vsGiB); got != 15*vsGiB {
		t.Fatalf("less base: %d", got)
	}
	if got := vsLessBase(p, 10*vsGiB); got != 0 {
		t.Fatalf("never below zero: %d", got)
	}
	if got := vsLessBase(vsPair{Base: 30 * vsGiB}, 45*vsGiB); got != 45*vsGiB {
		t.Fatalf("a data drive keeps its count: %d", got)
	}
	if got := vsStagedFree(&p, 100*vsGiB, 45*vsGiB); got != 115*vsGiB {
		t.Fatalf("what the stage holds counts as free: %d", got)
	}
	if got := vsStagedFree(nil, 100*vsGiB, 45*vsGiB); got != 100*vsGiB {
		t.Fatalf("no pair: %d", got)
	}
}

func TestFilesOnlySystemDriveCutoverRestartsAndSwaps(t *testing.T) {
	plan := &vsPlan{SystemMethod: "files", Pairs: []vsPair{{Letter: "C", System: true, Dest: `C:\Moved server\C\`}, {Letter: "D", Dest: `E:\`}}}
	if !vsFilesSystem(plan) {
		t.Fatal("files plan not recognised")
	}
	steps := lcSteps(plan)
	var titles []string
	for _, s := range steps {
		titles = append(titles, s.Title)
	}
	all := strings.Join(titles, " | ")
	if !strings.Contains(all, "end its replication") || !strings.Contains(all, "swap") || !strings.Contains(all, "Restart") {
		t.Fatalf("steps: %s", all)
	}
	plan.SystemMethod = "vhdx"
	if vsFilesSystem(plan) {
		t.Fatal("vhdx plan taken for files")
	}
}

func TestFilesOnlyJobNeedsNoBlockDisks(t *testing.T) {
	if !sfMarkerPattern.MatchString(sfTestMarker) || sfMarkerPattern.MatchString("ABC") {
		t.Fatal("marker pattern")
	}
	if sfReady(nil) || sfReady(&sfRecord{}) || !sfReady(&sfRecord{Entry: "{x}", Marker: sfTestMarker}) || sfReady(&sfRecord{Entry: "{x}", Marker: sfTestMarker, Removed: true}) {
		t.Fatal("sfReady")
	}
}

func swapTestVolume(t *testing.T, withWindows bool) string {
	t.Helper()
	root := t.TempDir()
	mk := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mk(`Windows/System32/config/SYSTEM`, "old")
	mk(`Users/a.txt`, "old user")
	mk(`bootmgr`, "boot")
	mk(`Recovery/x`, "recovery")
	stage := filepath.Join(vsStageFolderName, "C")
	if withWindows {
		mk(filepath.Join(stage, `Windows/System32/config/SYSTEM`), "moved")
	}
	mk(filepath.Join(stage, `Data/b.txt`), "moved data")
	if err := swapWriteJSON(filepath.Join(root, vsStageFolderName, "swap.json"), swapPlan{Marker: sfTestMarker, Stage: "C", Folder: vsStageFolderName}); err != nil {
		t.Fatal(err)
	}
	return root
}

func readText(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSwapMovesTheStagedFilesIntoPlaceAndKeepsTheOldOnes(t *testing.T) {
	root := swapTestVolume(t, true)
	if r, _ := swapFindRoot([]string{t.TempDir(), root}, sfTestMarker); r != root {
		t.Fatalf("root not found: %q", r)
	}
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, time.Local)
	res := swapSystem(root, sfTestMarker, now, nil)
	if !res.OK || res.Error != "" {
		t.Fatalf("swap failed: %+v", res)
	}
	if readText(t, filepath.Join(root, `Windows/System32/config/SYSTEM`)) != "moved" || readText(t, filepath.Join(root, `Data/b.txt`)) != "moved data" {
		t.Fatal("staged files not at the root")
	}
	if readText(t, filepath.Join(root, res.Before, `Windows/System32/config/SYSTEM`)) != "old" || readText(t, filepath.Join(root, res.Before, `Users/a.txt`)) != "old user" {
		t.Fatal("old files not kept")
	}
	if readText(t, filepath.Join(root, "bootmgr")) != "boot" || readText(t, filepath.Join(root, "Recovery/x")) != "recovery" {
		t.Fatal("boot files must stay")
	}
	if _, err := os.Stat(filepath.Join(root, vsStageFolderName, "swap-done.json")); err != nil {
		t.Fatal("swap.json not marked done")
	}
	if r, _ := swapFindRoot([]string{root}, sfTestMarker); r != "" {
		t.Fatal("a done swap must not run again")
	}
}

func TestSwapFinishesAfterAStopPartWay(t *testing.T) {
	root := swapTestVolume(t, true)
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, time.Local)
	// Plan the journal as the first try would, then move only the first item.
	moved := filepath.Join(root, vsStageFolderName)
	before := filepath.Join(root, "Before move 2026-12-09 1030")
	j := swapJournal{Marker: sfTestMarker, Before: filepath.Base(before), Phase: "moving", Moves: []swapMove{
		{From: filepath.Join(root, "Users"), To: filepath.Join(before, "Users")},
		{From: filepath.Join(root, "Windows"), To: filepath.Join(before, "Windows")},
		{From: filepath.Join(moved, "C", "Data"), To: filepath.Join(root, "Data")},
		{From: filepath.Join(moved, "C", "Windows"), To: filepath.Join(root, "Windows")},
	}}
	if err := os.MkdirAll(before, 0700); err != nil {
		t.Fatal(err)
	}
	if err := swapWriteJSON(filepath.Join(moved, "swap-journal.json"), j); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "Users"), filepath.Join(before, "Users")); err != nil {
		t.Fatal(err)
	}
	res := swapSystem(root, sfTestMarker, now, nil)
	if !res.OK {
		t.Fatalf("resume failed: %+v", res)
	}
	if readText(t, filepath.Join(root, `Windows/System32/config/SYSTEM`)) != "moved" || readText(t, filepath.Join(before, `Users/a.txt`)) != "old user" {
		t.Fatal("resume did not finish the moves")
	}
}

func TestSwapPutsEverythingBackOnAConflict(t *testing.T) {
	root := swapTestVolume(t, true)
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, time.Local)
	// A name the stage brings that is still at the root after the old files
	// moved: only a kept name can be, so plant one by hand in Before's way.
	before := filepath.Join(root, "Before move "+now.Local().Format("2006-01-02 1504"))
	if err := os.MkdirAll(filepath.Join(before, "Windows"), 0700); err != nil {
		t.Fatal(err)
	}
	res := swapSystem(root, sfTestMarker, now, nil)
	if res.OK || !res.RolledUp {
		t.Fatalf("expected a failed swap that was put back: %+v", res)
	}
	if readText(t, filepath.Join(root, `Windows/System32/config/SYSTEM`)) != "old" || readText(t, filepath.Join(root, `Users/a.txt`)) != "old user" {
		t.Fatal("old files not put back")
	}
	if readText(t, filepath.Join(root, vsStageFolderName, `C/Data/b.txt`)) != "moved data" {
		t.Fatal("staged files not put back")
	}
	if _, err := os.Stat(filepath.Join(root, vsStageFolderName, "swap-failed.json")); err != nil {
		t.Fatal("swap.json not marked failed")
	}
}

func TestSwapRefusesAStageWithoutWindows(t *testing.T) {
	root := swapTestVolume(t, false)
	res := swapSystem(root, sfTestMarker, time.Now(), nil)
	if res.OK || res.Moved != 0 || readText(t, filepath.Join(root, `Users/a.txt`)) != "old user" {
		t.Fatalf("a stage with no Windows must move nothing: %+v", res)
	}
}

// The job's own virtual disk copy of the system drive counts as room for its
// files only when the person chooses files, because choosing them removes it.
func TestFilesFitOnceTheVirtualDiskCopyCanGo(t *testing.T) {
	used := int64(396) * vsGiB
	f := vsSystemFacts{Used: used, Free: 46 * vsGiB, Reclaim: 414 * vsGiB, WinRE: true}
	if m, why := vsChooseSystemMethod(f); m != "vhdx" || !strings.Contains(why, "Choose its files") {
		t.Fatalf("auto must keep the copy and say files fit: %q %q", m, why)
	}
	plan := &vsPlan{}
	if m, msg := vsSystemDecision(plan, f, "files"); m != "files" || msg != "" || !plan.SystemSet {
		t.Fatalf("chosen files with the copy removable: %q %q", m, msg)
	}
	if need := vsSystemNeed(used); need > used+used/50+5*vsGiB+vsSwapReserve {
		t.Fatalf("margin too large: %d", need)
	}
}

func TestOnlyTheJobsIdleCopiesAreReclaimed(t *testing.T) {
	copies := []replCopyInfo{
		{Name: "C.vhdx", Job: "j1"},
		{Name: "D.vhdx", Job: "j1", Busy: true},
		{Name: "E.vhdx", Job: "j1", Held: "test failover"},
		{Name: "F.vhdx", Job: "j2"},
		{Name: "G.vhd", Job: "j1"},
	}
	got := vsReclaimCopies(copies, "j1")
	if len(got) != 1 || got[0].Name != "C.vhdx" {
		t.Fatalf("got %+v", got)
	}
}
