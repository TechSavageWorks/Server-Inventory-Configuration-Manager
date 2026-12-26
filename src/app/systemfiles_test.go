package main

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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
	f := vsSystemFacts{Used: 100 * vsGiB, Staged: 15 * vsGiB}
	if need, _ := f.space(); need != vsSystemNeed(f.Used)-15*vsGiB {
		t.Fatalf("only staged data reduces remaining need: %d", need)
	}
	f.Staged = 0
	if need, _ := f.space(); need != vsSystemNeed(f.Used) {
		t.Fatalf("no stage: %d", need)
	}
}

func TestSystemCopySpaceExcludesShadowStorageAndCountsStageOnce(t *testing.T) {
	gb := func(n float64) int64 { return int64(n * float64(vsGiB)) }
	f := vsSystemFacts{Used: gb(711.5), Shadow: gb(196.06), Listed: gb(477), Staged: gb(477), Free: gb(61.1), WinRE: true}
	need, why := f.space()
	if need != vsSystemNeed(f.Used-f.Shadow)-f.Staged || need < gb(47.5) || need > gb(47.7) || !strings.Contains(why, "196.1 GB") || !strings.Contains(why, "477.0 GB") {
		t.Fatalf("space = %s, %q", vsGB(need), why)
	}
	plan := &vsPlan{SystemMethod: "vhdx"}
	if m, err := vsSystemDecision(plan, f, "files"); m != "files" || err != "" || !plan.SystemSet || !strings.Contains(plan.SystemWhy, "47.6 GB") {
		t.Fatalf("could not reselect: %q %q %#v", m, err, plan)
	}
	for _, change := range []func(*vsSystemFacts){
		func(v *vsSystemFacts) { v.Staged = 0 },
		func(v *vsSystemFacts) { v.Shadow = 0 },
		func(v *vsSystemFacts) { v.Free = need - 1 },
		func(v *vsSystemFacts) { v.WinRE = false },
		func(v *vsSystemFacts) { v.BitLocker = true },
		func(v *vsSystemFacts) { v.FromVHD = true },
		func(v *vsSystemFacts) { v.Shadow = v.Used + 1 },
		func(v *vsSystemFacts) { v.Shadow = -1 },
		func(v *vsSystemFacts) { v.Listed = gb(550) },
	} {
		bad := f
		change(&bad)
		if m, err := vsSystemDecision(plan, bad, "files"); m != "" || err == "" {
			t.Fatalf("permitted insufficient or unsafe destination: %+v", bad)
		}
	}
	f.Free = need
	if m, _ := vsChooseSystemMethod(f); m != "files" {
		t.Fatal("exact fit refused")
	}
	f.Staged = gb(700)
	if n, _ := f.space(); n != vsSystemNeed(f.Used-f.Shadow)-(f.Used-f.Shadow) {
		t.Fatal("stage consumed reserve")
	}
	f.Listed = gb(530)
	if n, _ := f.space(); n != vsSystemNeed(f.Listed)-f.Listed {
		t.Fatal("shadow storage deducted twice")
	}
}

func TestSystemRefreshDoesNotDetachAnExistingStage(t *testing.T) {
	p := vsPair{Letter: "C", System: true, Dest: `C:\Moved server\C\`, Base: 23 * vsGiB, SyncedBytes: 400 * vsGiB}
	plan := &vsPlan{SystemMethod: "files", SystemSet: true, Pairs: []vsPair{p}}
	f := vsSystemFacts{Used: 500 * vsGiB, Staged: 400 * vsGiB, Free: 1, WinRE: true}
	if method, _ := vsSystemDecision(plan, f, ""); method != "files" || !plan.SystemShort || !plan.SystemSet || !reflect.DeepEqual(p, plan.Pairs[0]) {
		t.Fatalf("lost mapping: %+v", plan)
	}
	f.Shadow = 80 * vsGiB
	f.Free = 30 * vsGiB
	if method, _ := vsSystemDecision(plan, f, ""); method != "files" || plan.SystemShort || !plan.SystemSet {
		t.Fatalf("warning not cleared: %+v", plan)
	}
}

func TestSystemSpaceUsesOnlyMatchingVolumeAndKeepsActiveStage(t *testing.T) {
	drive := vsPair{Letter: "C", System: true, UsedBytes: 600 * vsGiB, Dest: vsStagePath("C:", "C"), StageID: "dir", State: "running"}
	live := &vsPlan{SystemMethod: "files", SystemSet: true, Source: "LAB", Job: "j", Agent: "a", Pairs: []vsPair{drive, {Letter: "D"}}}
	next := vsMergeReadPlan(live, "LAB", "", "a", "j", []vsPair{drive}, time.Now())
	vsApplyAgentVolumes(next, []replDiskInfo{{Volumes: []replVolumeInfo{
		{Mounts: []string{`C:\`}, Used: 600 * vsGiB, ShadowStorageBytes: 100 * vsGiB},
		{Mounts: []string{`C:\mount\`, `D:\`}, Used: 1 * vsGiB, ShadowStorageBytes: vsGiB / 2},
	}}})
	if next.Pairs[0].ShadowStorageBytes != 100*vsGiB || next.Pairs[0].UsedBytes != 600*vsGiB {
		t.Fatalf("attributed another volume to C: %+v", next.Pairs)
	}
	next.SystemMethod, next.SystemSet, next.Pairs[0].Dest = "vhdx", false, ""
	final := vsFinalizeReadPlan(live, next, func(string) bool { return true })
	if !vsFilesSystem(final) || !final.SystemSet || final.Pairs[0].StageID != "dir" {
		t.Fatalf("lost active stage %+v", final)
	}
	stamp := vsSystemStamp(live)
	live.Pairs[1].DestUsed = 123
	if vsSystemStamp(live) != stamp {
		t.Fatal("another drive interfered")
	}
	live.Pairs[0].LastPass = time.Now()
	if vsSystemStamp(live) == stamp {
		t.Fatal("missed an intervening pass")
	}
}

func TestFilesOnlySystemDriveCutoverRestartsAndSwaps(t *testing.T) {
	plan := &vsPlan{SystemMethod: "files", Restart: true, Pairs: []vsPair{{Letter: "C", System: true, Dest: `C:\Moved server\C\`}, {Letter: "D", Dest: `E:\`}}}
	if !vsFilesSystem(plan) {
		t.Fatal("files plan not recognized")
	}
	steps := lcSteps(plan)
	var titles []string
	for _, s := range steps {
		titles = append(titles, s.Title+": "+s.About)
	}
	all := strings.Join(titles, " | ")
	if !strings.Contains(all, "end its replication") || !strings.Contains(all, "swap") || !strings.Contains(all, "Restart the target server as the moved server") {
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
	if m, why := vsChooseSystemMethod(f); m != "vhdx" || !strings.Contains(why, `Choose "Its files"`) {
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

func TestNTFSReparseBufferParsesAndBuildsJunctionsAndSymlinks(t *testing.T) {
	jbuf, err := buildNTFSJunctionBuffer(`C:\Users`, `C:\Users`)
	if err != nil {
		t.Fatal(err)
	}
	jlink, keep, err := parseNTFSReparseBuffer(jbuf, true)
	if err != nil || !keep {
		t.Fatalf("junction parse failed: keep=%v err=%v", keep, err)
	}
	if jlink.Kind != "junction" || !jlink.Dir || jlink.Target != `\??\C:\Users` || jlink.Print != `C:\Users` {
		t.Fatalf("unexpected junction parsed: %+v", jlink)
	}

	vbuf, err := buildNTFSJunctionBuffer(`\??\Volume{01234567-89ab-cdef-0123-456789abcdef}\`, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, keep, err := parseNTFSReparseBuffer(vbuf, true); err != nil || keep {
		t.Fatalf("volume mount point must be skipped: keep=%v err=%v", keep, err)
	}

	makeSymlinkBuf := func(sub, prt string, flags uint32) []byte {
		subB := ntfsEncodeUTF16(sub)
		prtB := ntfsEncodeUTF16(prt)
		dataLen := 12 + len(subB) + 2 + len(prtB) + 2
		buf := make([]byte, 8+dataLen)
		binary.LittleEndian.PutUint32(buf[0:4], ntfsReparseTagSymlink)
		binary.LittleEndian.PutUint16(buf[4:6], uint16(dataLen))
		binary.LittleEndian.PutUint16(buf[10:12], uint16(len(subB)))
		binary.LittleEndian.PutUint16(buf[12:14], uint16(len(subB)+2))
		binary.LittleEndian.PutUint16(buf[14:16], uint16(len(prtB)))
		binary.LittleEndian.PutUint32(buf[16:20], flags)
		copy(buf[20:], subB)
		copy(buf[20+len(subB)+2:], prtB)
		return buf
	}

	relLink, keep, err := parseNTFSReparseBuffer(makeSymlinkBuf(`..\WinSxS\x.dll`, `..\WinSxS\x.dll`, ntfsSymlinkFlagRelative), false)
	if err != nil || !keep || relLink.Kind != "symlink" || relLink.Dir || !relLink.Relative || relLink.Target != `..\WinSxS\x.dll` {
		t.Fatalf("relative symlink parse: keep=%v err=%v link=%+v", keep, err, relLink)
	}
	absLink, keep, err := parseNTFSReparseBuffer(makeSymlinkBuf(`\??\C:\Windows\System32\cmd.exe`, `C:\Windows\System32\cmd.exe`, 0), false)
	if err != nil || !keep || absLink.Kind != "symlink" || absLink.Relative || absLink.Target != `C:\Windows\System32\cmd.exe` {
		t.Fatalf("absolute symlink parse: keep=%v err=%v link=%+v", keep, err, absLink)
	}

	wof := make([]byte, 16)
	binary.LittleEndian.PutUint32(wof[0:4], 0x80000017) // IO_REPARSE_TAG_WOF
	binary.LittleEndian.PutUint16(wof[4:6], 8)
	if _, keep, err := parseNTFSReparseBuffer(wof, false); err != nil || keep {
		t.Fatalf("WOF reparse tag must not be treated as link: keep=%v err=%v", keep, err)
	}
}

func TestSystemDriveStageCopiesLinksFromShadowCopyAndSwaps(t *testing.T) {
	source := t.TempDir()
	mustMkdir := func(p string) {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite := func(p, body string) {
		mustMkdir(filepath.Dir(p))
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mustMkdir(filepath.Join(source, "ProgramData"))
	mustMkdir(filepath.Join(source, "Users"))
	mustWrite(filepath.Join(source, "Windows", "WinSxS", "rel.dll"), "real dll")
	mustMkdir(filepath.Join(source, "Windows", "System32", "config"))
	mustWrite(filepath.Join(source, "Windows", "System32", "config", "SYSTEM"), "source-hive")
	mustWrite(filepath.Join(source, "Data", "real.txt"), "real data")
	// System Volume Information and $RECYCLE.BIN links must never be scanned.
	mustMkdir(filepath.Join(source, "System Volume Information"))
	if err := os.Symlink("ignored", filepath.Join(source, "System Volume Information", "skip.lnk")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("creating Windows symbolic links requires administrator rights: %v", err)
		}
		t.Fatal(err)
	}
	// Directory symlink (pointing to a real folder so POSIX stat detects Dir=true),
	// relative file symlink, and absolute file symlink preserving source targets.
	if err := os.Symlink(filepath.FromSlash("../ProgramData"), filepath.Join(source, "Users", "All Users")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.FromSlash("../WinSxS/rel.dll"), filepath.Join(source, "Windows", "System32", "rel.dll")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(`C:\Data\real.txt`, filepath.Join(source, "Data", "abs.txt")); err != nil {
		t.Fatal(err)
	}

	prevOpener := replSnapOpener
	replSnapOpener = func(drive string) (string, func(), error) {
		return source, func() {}, nil
	}
	t.Cleanup(func() { replSnapOpener = prevOpener })

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := strings.TrimPrefix(r.URL.Path, replAgentPath)
		if !replServeSnap(w, r, action) {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	client := &replAgentClient{address: u.Host, key: "test-key", client: srv.Client()}

	ctx := context.Background()
	snapID, err := client.SnapOpen(ctx, "C")
	if err != nil {
		t.Fatal(err)
	}
	links, err := client.SnapLinks(ctx, snapID)
	_ = client.SnapClose(ctx, snapID)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 3 {
		t.Fatalf("got %d links, want 3: %+v", len(links), links)
	}
	// Also stage a top-level Windows junction keeping its original C:\ target.
	links = append(links, replSnapLink{
		Path:   "Documents and Settings",
		Kind:   "junction",
		Target: `\??\C:\Users`,
		Print:  `C:\Users`,
		Dir:    true,
	})

	// Build a swap volume, place a regular placeholder file where rel.dll goes
	// (as robocopy without /SL would), apply links, test pre-robocopy cleanup,
	// verify ancestor traversal safety, then swapSystem into root.
	vol := t.TempDir()
	mustWrite(filepath.Join(vol, "Windows", "System32", "config", "SYSTEM"), "old")
	mustWrite(filepath.Join(vol, "Users", "old.txt"), "old")
	stage := filepath.Join(vol, vsStageFolderName, "C")
	mustWrite(filepath.Join(stage, "Windows", "System32", "config", "SYSTEM"), "moved")
	mustWrite(filepath.Join(stage, "Windows", "WinSxS", "rel.dll"), "real dll")
	mustWrite(filepath.Join(stage, "Windows", "System32", "rel.dll"), "placeholder copied by robocopy")
	cacheFile := filepath.Join(vol, "cache", "links.json")

	applied, err := vsApplySnapLinks(stage, links, cacheFile)
	if err != nil || applied != 4 {
		t.Fatalf("vsApplySnapLinks applied=%d err=%v", applied, err)
	}
	checkLink := func(path, wantTarget string) {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s is not a symlink (info=%v err=%v)", path, info, err)
		}
		got, err := os.Readlink(path)
		if err != nil || got != wantTarget {
			t.Fatalf("%s target = %q, want %q (err=%v)", path, got, wantTarget, err)
		}
	}
	checkLink(filepath.Join(stage, "Documents and Settings"), `C:\Users`)
	checkLink(filepath.Join(stage, "Users", "All Users"), filepath.FromSlash("../ProgramData"))
	checkLink(filepath.Join(stage, "Windows", "System32", "rel.dll"), filepath.FromSlash("../WinSxS/rel.dll"))
	checkLink(filepath.Join(stage, "Data", "abs.txt"), `C:\Data\real.txt`)

	// Pre-robocopy preparation removes file symlinks so robocopy without /SL
	// cannot follow an existing target onto C:\, while keeping dir links.
	vsPrepareStageLinksForRobocopy(stage, cacheFile)
	if _, err := os.Lstat(filepath.Join(stage, "Data", "abs.txt")); !os.IsNotExist(err) {
		t.Fatalf("file symlink should be removed before robocopy without /SL, err=%v", err)
	}
	checkLink(filepath.Join(stage, "Users", "All Users"), filepath.FromSlash("../ProgramData"))
	checkLink(filepath.Join(stage, "Documents and Settings"), `C:\Users`)
	if _, err := vsApplySnapLinks(stage, links, cacheFile); err != nil {
		t.Fatal(err)
	}

	// Refuse any nested link whose ancestor inside the stage is itself a link.
	escapeDir := filepath.Join(t.TempDir(), "outside")
	mustMkdir(escapeDir)
	if err := os.Remove(filepath.Join(stage, "Documents and Settings")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(escapeDir, filepath.Join(stage, "Documents and Settings")); err != nil {
		t.Fatal(err)
	}
	if _, err := vsApplySnapLinks(stage, append(append([]replSnapLink(nil), links...), replSnapLink{
		Path:   `Documents and Settings\evil.txt`,
		Kind:   "symlink",
		Target: "bad",
	}), ""); err == nil {
		t.Fatal("expected traversal through staged link ancestor to be refused")
	}
	// Restore Documents and Settings link before swapSystem.
	if _, err := vsApplySnapLinks(stage, links, cacheFile); err != nil {
		t.Fatal(err)
	}

	if err := swapWriteJSON(filepath.Join(vol, vsStageFolderName, "swap.json"), swapPlan{Marker: sfTestMarker, Stage: "C", Folder: vsStageFolderName}); err != nil {
		t.Fatal(err)
	}
	res := swapSystem(vol, sfTestMarker, time.Date(2026, 12, 9, 12, 0, 0, 0, time.Local), nil)
	if !res.OK || res.Error != "" {
		t.Fatalf("swapSystem with links failed: %+v", res)
	}
	checkLink(filepath.Join(vol, "Documents and Settings"), `C:\Users`)
	checkLink(filepath.Join(vol, "Users", "All Users"), filepath.FromSlash("../ProgramData"))
	checkLink(filepath.Join(vol, "Windows", "System32", "rel.dll"), filepath.FromSlash("../WinSxS/rel.dll"))
	checkLink(filepath.Join(vol, "Data", "abs.txt"), `C:\Data\real.txt`)
}

func TestChoosingFilesMethodNeverTouchesRunningDataDrivePairs(t *testing.T) {
	dOrig := vsPair{
		Letter:     "D",
		Label:      "Data",
		FileSystem: "NTFS",
		UsedBytes:  400 * vsGiB,
		TotalBytes: 1000 * vsGiB,
		Dest:       `E:\`,
		DestUsed:   200 * vsGiB,
		DestTotal:  1200 * vsGiB,
		State:      "running",
		Step:       "copying",
		Copied:     1200,
		Bytes:      200 * vsGiB,
		SnapFiles:  []string{`MSSQL\DATA\P_ROD.mdf`, `MSSQL\LOG\P_ROD_log.ldf`},
		SnapNow:    &vsSnapNow{File: 1, Files: 2, Name: `MSSQL\LOG\P_ROD_log.ldf`, Sent: 4 << 20},
		RootACL:    true,
		StartedAt:  time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC),
		SampledAt:  time.Date(2026, 12, 9, 11, 59, 0, 0, time.UTC),
		Rate:       80 << 20,
	}
	eOrig := vsPair{
		Letter:     "E",
		Label:      "Archive",
		FileSystem: "NTFS",
		UsedBytes:  1500 * vsGiB,
		TotalBytes: 3000 * vsGiB,
		Dest:       `F:\`,
		DestUsed:   900 * vsGiB,
		DestTotal:  4000 * vsGiB,
		State:      "running",
		Step:       "copying",
		Copied:     8500,
		Bytes:      900 * vsGiB,
		RootACL:    true,
	}
	plan := &vsPlan{
		Source: "PCRODBROCNEW.corp.local",
		User:   `CORP\svc`,
		Agent:  "agent-1",
		Job:    "job-1",
		Every:  60,
		Pairs: []vsPair{
			{Letter: "C", System: true, FileSystem: "NTFS", UsedBytes: 396 * vsGiB, TotalBytes: 2200 * vsGiB},
			dOrig,
			eOrig,
		},
	}

	// Simulate choosing vhdx, then files, without depending on Robocopy link support.
	f := vsSystemFacts{Used: 396 * vsGiB, Free: 46 * vsGiB, Reclaim: 414 * vsGiB, WinRE: true}
	copyPlan := *plan
	copyPlan.Pairs = append([]vsPair(nil), plan.Pairs...)
	if m, msg := vsSystemDecision(&copyPlan, f, "vhdx"); m != "vhdx" || msg != "" {
		t.Fatalf("vhdx decision: %q %q", m, msg)
	}
	vsApplySystemChoiceToPlan(plan, &copyPlan)
	if !reflect.DeepEqual(plan.Pairs[1], dOrig) || !reflect.DeepEqual(plan.Pairs[2], eOrig) {
		t.Fatal("choosing vhdx modified running D: or E: pair")
	}

	if m, msg := vsSystemDecision(&copyPlan, f, "files"); m != "files" || msg != "" {
		t.Fatalf("files decision: %q %q", m, msg)
	}
	vsSystemPair(&copyPlan).Dest = `C:\Moved server\C\`
	vsSystemPair(&copyPlan).Base = 30 * vsGiB
	vsApplySystemChoiceToPlan(plan, &copyPlan)
	if !reflect.DeepEqual(plan.Pairs[1], dOrig) || !reflect.DeepEqual(plan.Pairs[2], eOrig) {
		t.Fatal("choosing files modified running D: or E: pair")
	}

	// Simulate reading drives again on the same server while D: and E: stay running.
	fresh := []vsPair{
		{Letter: "C", System: true, FileSystem: "NTFS", UsedBytes: 397 * vsGiB, TotalBytes: 2200 * vsGiB},
		{Letter: "D", FileSystem: "NTFS", UsedBytes: 400 * vsGiB, TotalBytes: 1000 * vsGiB},
		{Letter: "E", FileSystem: "NTFS", UsedBytes: 1500 * vsGiB, TotalBytes: 3000 * vsGiB},
	}
	merged := vsMergeReadPlan(plan, "PCRODBROCNEW", `CORP\svc`, "", "", fresh, time.Now().UTC())
	// Advance live D: while read was unlocked to confirm vsFinalizeReadPlan keeps live updates.
	plan.Pairs[1].Bytes += 10 << 20
	plan.Pairs[1].Copied += 5
	dLatest := plan.Pairs[1]
	finalized := vsFinalizeReadPlan(plan, merged, func(letter string) bool {
		return strings.EqualFold(letter, "D") || strings.EqualFold(letter, "E")
	})
	if !reflect.DeepEqual(finalized.Pairs[1], dLatest) || !reflect.DeepEqual(finalized.Pairs[2], eOrig) {
		t.Fatalf("drive re-read modified running D:/E: pairs: D=%+v E=%+v", finalized.Pairs[1], finalized.Pairs[2])
	}
	if finalized.Pairs[0].UsedBytes != 397*vsGiB || finalized.Job != "job-1" || finalized.Every != 60 {
		t.Fatalf("expected C: size refresh and job preservation, got %+v", finalized)
	}
}

func TestApplySnapLinksContinuesPastBlockedLinkAndReusesMatchingLinks(t *testing.T) {
	stage := t.TempDir()
	cacheFile := filepath.Join(t.TempDir(), "links.json")
	// Pre-populate a non-empty real directory at BlockedDir so replacing it with a link fails,
	// while ValidLink1 and ValidLink2 must still be staged cleanly.
	if err := os.MkdirAll(filepath.Join(stage, "BlockedDir"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "BlockedDir", "keep.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	links := []replSnapLink{
		{Path: "ValidLink1", Kind: "symlink", Target: `C:\Users`, Dir: true},
		{Path: "BlockedDir", Kind: "symlink", Target: `C:\Other`, Dir: true},
		{Path: `Sub\ValidLink2`, Kind: "symlink", Target: `../ProgramData`, Dir: true, Relative: true},
	}
	applied, err := vsApplySnapLinks(stage, links, cacheFile)
	if err == nil || !strings.Contains(err.Error(), "1 of 3") || !strings.Contains(err.Error(), "BlockedDir") {
		t.Fatalf("expected clear partial-failure error naming BlockedDir, got applied=%d err=%v", applied, err)
	}
	if applied != 2 {
		t.Fatalf("expected both accessible links to be staged despite BlockedDir failing, got applied=%d", applied)
	}
	if got, rerr := os.Readlink(filepath.Join(stage, "ValidLink1")); rerr != nil || got != `C:\Users` {
		t.Fatalf("ValidLink1 not staged: got=%q err=%v", got, rerr)
	}
	if got, rerr := os.Readlink(filepath.Join(stage, "Sub", "ValidLink2")); rerr != nil || got != `../ProgramData` {
		t.Fatalf("ValidLink2 not staged: got=%q err=%v", got, rerr)
	}
	// Idempotent second pass with just the valid links keeps existing matching links cleanly.
	applied2, err2 := vsApplySnapLinks(stage, []replSnapLink{links[0], links[2]}, cacheFile)
	if err2 != nil || applied2 != 2 {
		t.Fatalf("idempotent link pass failed: applied=%d err=%v", applied2, err2)
	}
}
