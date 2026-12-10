package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

const vsSampleOutput = `
-------------------------------------------------------------------------------
   ROBOCOPY     ::     Robust File Copy for Windows
-------------------------------------------------------------------------------
  Source : \\SRV\D$\
    Dest : X:\
2026/12/08 10:00:01 ERROR 32 (0x00000020) Copying File \\SRV\D$\data\open.mdf
The process cannot access the file because it is being used by another process.
------------------------------------------------------------------------------

               Total    Copied   Skipped  Mismatch    FAILED    Extras
    Dirs :       120        3       117         0         0         1
   Files :      5400       12      5387         0         1         2
   Bytes : 395000000000 2048000 394997952000 0 512000 0
   Times :   0:01:02   0:00:10                       0:00:00   0:00:52
   Ended : Monday, December 8, 2026 10:01:03 AM
`

func TestVolSyncParsesRobocopySummaryByPosition(t *testing.T) {
	s := vsParseSummary(vsSampleOutput)
	if !s.Found {
		t.Fatal("summary not found")
	}
	if s.Files[0] != 5400 || s.Files[1] != 12 || s.Files[4] != 1 || s.Dirs[5] != 1 || s.Bytes[1] != 2048000 {
		t.Fatalf("summary %+v", s)
	}
	if got := vsFailedFiles(vsSampleOutput, 10); len(got) != 1 || !strings.Contains(got[0], `\\SRV\D$\data\open.mdf: in use`) || !strings.Contains(got[0], "(error 32)") {
		t.Fatalf("failed files %v", got)
	}
	if !vsOnlyInUse(vsSampleOutput) || vsOnlyInUse(strings.Replace(vsSampleOutput, "ERROR 32 (0x00000020)", "ERROR 5 (0x00000005)", 1)) {
		t.Fatal("in-use detection")
	}
	if vsParseSummary("nothing here").Found {
		t.Fatal("found a summary in plain text")
	}
	if !vsPassOK(3) || vsPassOK(8) || vsPassOK(-1) {
		t.Fatal("exit codes")
	}
}

func TestVolSyncRobocopyArgumentsKeepSecurity(t *testing.T) {
	live := strings.Join(vsRobocopyArgs(`\\SRV\D$\`, `X:\`, false, true, 0), " ")
	for _, want := range []string{"/MIR", "/B", "/COPY:DATS", "/DCOPY:DAT", "/SJ", "/SL", "/R:1", "/W:1", "/MT:16", "System Volume Information", "pagefile.sys"} {
		if !strings.Contains(live, want) {
			t.Fatalf("live pass lacks %s: %s", want, live)
		}
	}
	if strings.Contains(live, "/COPYALL") || strings.Contains(live, "COPY:DATSOU") {
		t.Fatalf("the owner and auditing records must not be copied: %s", live)
	}
	final := strings.Join(vsRobocopyArgs(`\\SRV\D$\`, `X:\`, true, false, 8), " ")
	if !strings.Contains(final, "/R:3") || !strings.Contains(final, "/XJ") || strings.Contains(final, "/SJ") || !strings.Contains(final, "/MT:8") {
		t.Fatalf("final pass %s", final)
	}
}

func TestVolSyncSizesAndSuggestsSmallerVolumes(t *testing.T) {
	used := int64(360) * vsGiB
	if vsMinBytes(used) != used+used/20+vsGiB {
		t.Fatal("minimum")
	}
	if got := vsSuggestBytes(10 * vsGiB); got != 30*vsGiB {
		t.Fatalf("small suggest %d", got/vsGiB)
	}
	if got := vsSuggestBytes(3080 * vsGiB); got != 3850*vsGiB {
		t.Fatalf("large suggest %d", got/vsGiB)
	}
	pairs := []vsPair{{Letter: "D", UsedBytes: 360 * vsGiB, TotalBytes: 5580 * vsGiB}, {Letter: "E", UsedBytes: 3080 * vsGiB, TotalBytes: 11160 * vsGiB}}
	dests := []vsDest{
		{Path: `C:\`, FileSystem: "NTFS", TotalBytes: 500 * vsGiB, Why: "holds Windows"},
		{Path: `Y:\`, FileSystem: "NTFS", TotalBytes: 4096 * vsGiB},
		{Path: `X:\`, FileSystem: "NTFS", TotalBytes: 600 * vsGiB},
	}
	out := vsSuggest(pairs, dests)
	if out[0].Dest != `X:\` || out[1].Dest != `Y:\` {
		t.Fatalf("suggested %s and %s", out[0].Dest, out[1].Dest)
	}
	if why := vsDestProblem(pairs[1], dests[2], nil); !strings.Contains(why, "needs at least") {
		t.Fatalf("too small: %q", why)
	}
	if why := vsDestProblem(pairs[0], dests[2], map[string]string{`x:\`: "E"}); !strings.Contains(why, "already takes E:") {
		t.Fatalf("taken: %q", why)
	}
	if why := vsDestProblem(pairs[0], vsDest{Path: `Z:\`, FileSystem: "ReFS", TotalBytes: 900 * vsGiB}, nil); !strings.Contains(why, "NTFS") {
		t.Fatalf("file system: %q", why)
	}
	if vsDestProblem(pairs[0], dests[2], nil) != "" {
		t.Fatal("a fitting volume was refused")
	}
	if vsCheckEvery(0) != nil || vsCheckEvery(15) != nil || vsCheckEvery(5) == nil || vsCheckEvery(2000) == nil {
		t.Fatal("every")
	}
}

func TestVolSyncPrepareWaitsForEveryFinalCopy(t *testing.T) {
	plan := &vsPlan{Source: "SRV", Pairs: []vsPair{{Letter: "D", Dest: `X:\`, FinalOK: true}, {Letter: "E", Dest: `Y:\`, State: "done"}, {Letter: "F"}}}
	if why := vsReadyForPrepare(plan); !strings.Contains(why, "E:") || strings.Contains(why, "F:") {
		t.Fatalf("ready: %q", why)
	}
	plan.Pairs[1].State = "running"
	if why := vsReadyForPrepare(plan); !strings.Contains(why, "being copied") {
		t.Fatalf("running: %q", why)
	}
	plan.Pairs[1].State, plan.Pairs[1].FinalOK = "done", true
	if why := vsReadyForPrepare(plan); why != "" {
		t.Fatalf("all final: %q", why)
	}
	if vsReadyForPrepare(nil) != "" {
		t.Fatal("no plan blocks prepare")
	}
	letters := vsDriveLetters(plan)
	if len(letters) != 2 || letters[0]["letter"] != "D" || letters[1]["path"] != `Y:\` {
		t.Fatalf("letters %v", letters)
	}
}

func TestSwitchToCopyMapsLettersOnlyThroughMountedDevices(t *testing.T) {
	data, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"MountedDevices", "DMIO:ID:", "Get-VolumeId", "Invoke-NewVolume"} {
		if !strings.Contains(text, want) {
			t.Fatalf("Switch-ToCopy.ps1 lacks %s", want)
		}
	}
	lower := strings.ToLower(text)
	for _, bad := range []string{"clear-disk", "remove-partition ", "diskpart"} {
		if strings.Contains(lower, bad) {
			t.Fatalf("Switch-ToCopy.ps1 uses %s", bad)
		}
	}
}

func TestVolSyncTopFolderOwnerRefusalIsNotAFailedCopy(t *testing.T) {
	sum := vsRobocopySummary{Found: true}
	sum.Dirs[4] = 1
	rootOnly := "2026/12/08 15:01:02 ERROR 1307 (0x0000051B) Copying NTFS Security to Destination Directory C:\\Volumes\\D\\\nThis security ID may not be assigned as the owner of this object.\n"
	if !vsOnlyRootFailed(rootOnly, `C:\Volumes\D`, sum) {
		t.Fatal("a refusal on the top folder alone should count as copied")
	}
	inner := rootOnly + "2026/12/08 15:01:03 ERROR 32 (0x00000020) Copying File C:\\Volumes\\D\\data\\a.mdf\n"
	if vsOnlyRootFailed(inner, `C:\Volumes\D`, sum) {
		t.Fatal("a failed file inside must still fail the pass")
	}
	sum.Files[4] = 1
	if vsOnlyRootFailed(rootOnly, `C:\Volumes\D`, sum) {
		t.Fatal("a failed file count must still fail the pass")
	}
	if vsOnlyRootFailed("", `C:\Volumes\D`, vsRobocopySummary{Found: true}) {
		t.Fatal("no errors seen is not this case")
	}
}

func TestVolSyncInterruptedCopyIsDueAtOnce(t *testing.T) {
	now := time.Now()
	p := vsPair{Letter: "E", Dest: `E:\`, LastPass: now, Resume: true}
	if !vsDue(p, 0, now) {
		t.Fatal("an interrupted copy should start again even with no schedule")
	}
	p.Resume = false
	if vsDue(p, 0, now) || vsDue(p, 60, now) {
		t.Fatal("a copy that just ran is not due")
	}
	if !vsDue(p, 60, now.Add(61*time.Minute)) {
		t.Fatal("a scheduled copy is due after its interval")
	}
	p.FinalOK = true
	if vsDue(p, 60, now.Add(2*time.Hour)) {
		t.Fatal("nothing is due after the final copy")
	}
}

func TestDriveRowsFollowTheVolumeAndWaitForACopyStillRunning(t *testing.T) {
	start := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
	p := vsPair{Letter: "E", Dest: `E:\`, UsedBytes: 3 << 40, State: "waiting", Resume: true}
	vsSample(&p, 100<<30, 4<<40, start)
	if p.Rate != 0 || p.DestUsed != 100<<30 {
		t.Fatalf("first sample: rate %d used %d", p.Rate, p.DestUsed)
	}
	vsSample(&p, 100<<30+3000<<20, 4<<40, start.Add(30*time.Second))
	if p.Rate < 90<<20 || p.Rate > 110<<20 {
		t.Fatalf("rate %d, want about 100 MB/s", p.Rate)
	}
	if vsDue(p, 15, start.Add(31*time.Second)) {
		t.Fatal("a drive still filling from an earlier copy must not start a second copy")
	}
	vsSample(&p, 100<<30+3000<<20, 4<<40, start.Add(60*time.Second))
	if p.Rate != 0 {
		t.Fatalf("no growth must reset the rate, got %d", p.Rate)
	}
	if !vsDue(p, 15, start.Add(61*time.Second)) {
		t.Fatal("once the volume stops filling the interrupted copy starts again")
	}
}

func TestTransientCopyErrorsAreRetriedUnbufferedAndNotAFailure(t *testing.T) {
	text := "2026/12/08 19:47:01 ERROR 1450 (0x000005AA) Accessing Source Directory \\\\OLD\\D$\\Big\\\nInsufficient system resources exist to complete the requested service.\n"
	if !vsHasTransient(text) || vsHasTransient(vsSampleOutput) {
		t.Fatal("error 1450 not recognised as transient")
	}
	if !vsOnlyInUse(text) || !vsOnlyInUse(text+"2026/12/08 19:47:02 ERROR 32 (0x00000020) Copying File D:\\a.mdf\n") {
		t.Fatal("a live pass left with only 1450 and in-use files should not fail")
	}
	if vsOnlyInUse(text + "2026/12/08 19:47:02 ERROR 5 (0x00000005) Copying File D:\\a\n") {
		t.Fatal("access denied must still fail the pass")
	}
	args := strings.Join(vsRetryArgs(`\\OLD\D$`, `C:\Volumes\D`, false, true), " ")
	if !strings.Contains(args, "/J") || !strings.Contains(args, "/MT:4") {
		t.Fatalf("retry args %s", args)
	}
	if got := vsFailedFiles(text, 5); len(got) != 1 || !strings.Contains(got[0], "copied again by itself") {
		t.Fatalf("failed files %v", got)
	}
}

func TestOnlyThisDrivesRobocopyCountsAsLeftOver(t *testing.T) {
	src, dst := `\\OLD\E$`, `E:\`
	if !vsIsOurRobocopy([]string{`C:\Windows\System32\Robocopy.exe`, `\\old\e$`, `E:`, "/MIR"}, src, dst) {
		t.Fatal("the same drive pair was not recognised")
	}
	for _, args := range [][]string{
		{`C:\Windows\System32\robocopy.exe`, `\\OLD\D$`, `E:`},
		{`C:\Windows\System32\robocopy.exe`, `\\OLD\E$`, `F:\`},
		{`C:\Tools\xcopy.exe`, `\\OLD\E$`, `E:\`},
		{`robocopy.exe`},
	} {
		if vsIsOurRobocopy(args, src, dst) {
			t.Fatalf("%v counted as this drive's copy", args)
		}
	}
	if args := vsRobocopyArgs(`\\OLD\E$`, `E:`, false, false, vsThreadsFor(vsPair{})); !strings.Contains(strings.Join(args, " "), "/MT:16") {
		t.Fatalf("threads: %v", args)
	}
	if vsThreadsFor(vsPair{Slow: true}) != 8 {
		t.Fatal("a drive whose last pass hit 1450 copies 8 at a time")
	}
}

func TestVolSyncRestartsALeftoverCopyThatCopiesFewerFiles(t *testing.T) {
	old := []string{`C:\Windows\System32\Robocopy.exe`, `\\OLD\E$`, `E:`, "/MIR", "/MT:8"}
	if vsArgsThreads(old) != 8 || vsArgsThreads([]string{"robocopy", "a", "b", "/mt"}) != 8 || vsArgsThreads([]string{"robocopy", "a", "b"}) != 1 {
		t.Fatal("reading /MT")
	}
	p := vsPair{Letter: "E", Dest: `E:\`}
	if !vsUpgradeLeftover(p, 8) {
		t.Fatal("an 8-thread leftover should be copied again at 16")
	}
	if vsUpgradeLeftover(p, 16) || vsUpgradeLeftover(p, 0) {
		t.Fatal("a leftover at 16, or none, is left alone")
	}
	if vsUpgradeLeftover(vsPair{Letter: "E", Dest: `E:\`, Slow: true}, 8) {
		t.Fatal("a drive that hit 1450 keeps 8")
	}
	if vsUpgradeLeftover(vsPair{Letter: "E", Dest: `E:\`, FinalOK: true}, 8) {
		t.Fatal("never after the final copy")
	}
}

func TestVolSyncFailedFileDetailsAndJSONRoundTrip(t *testing.T) {
	multi := vsSampleOutput + "\n2026/12/08 10:00:05 ERROR 5 (0x00000005) Copying File \\\\SRV\\D$\\secret\\lock.dat\nAccess is denied.\n"
	details := vsFailedFileDetails(multi, 10)
	if len(details) != 2 {
		t.Fatalf("expected 2 failed details, got %d: %+v", len(details), details)
	}
	if details[0].Path != `\\SRV\D$\data\open.mdf` || details[0].Code != "32" || !strings.Contains(details[0].Reason, "in use") {
		t.Fatalf("unexpected first detail: %+v", details[0])
	}
	if details[1].Path != `\\SRV\D$\secret\lock.dat` || details[1].Code != "5" || !strings.Contains(details[1].Reason, "access denied") {
		t.Fatalf("unexpected second detail: %+v", details[1])
	}
	limited := vsFailedFileDetails(multi, 1)
	if len(limited) != 1 || limited[0].Path != `\\SRV\D$\data\open.mdf` {
		t.Fatalf("limit failed: %+v", limited)
	}
	details[0].Size = 18 * vsGiB
	pair := vsPair{
		Letter:        "D",
		Label:         "Data",
		Failed:        2,
		FailedFiles:   vsFailedFiles(multi, 20),
		FailedDetails: details,
		SnapError:     `Post "https://srv:44390/agent/vss": dial tcp 172.16.2.20:44390: connectex: connection refused`,
	}
	raw, err := json.Marshal(pair)
	if err != nil {
		t.Fatal(err)
	}
	var decoded vsPair
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.FailedDetails) != 2 || decoded.FailedDetails[0].Size != 18*vsGiB || decoded.SnapError != pair.SnapError {
		t.Fatalf("round-trip mismatch: %+v", decoded)
	}
}

func TestVolSyncSystemDriveExclusionsStayScopedToSystemDrives(t *testing.T) {
	sysArgs := strings.Join(vsRobocopyArgsFor(`\\SRV\C$`, `C:\Moved server\C`, false, true, 16, true), " ")
	for _, want := range []string{
		`\\SRV\C$\Windows\Temp`,
		`\\SRV\C$\Windows\SoftwareDistribution\Download`,
		`\\SRV\C$\ProgramData\Sentinel`,
		`\\SRV\C$\ProgramData\CrowdStrike`,
		`DumpStack.log`,
		`MEMORY.DMP`,
	} {
		if !strings.Contains(sysArgs, want) {
			t.Fatalf("system-drive args missing %s: %s", want, sysArgs)
		}
	}
	dataArgs := strings.Join(vsRobocopyArgsFor(`\\SRV\D$`, `D:\`, false, true, 16, false), " ")
	for _, unwanted := range []string{`ProgramData\Sentinel`, `Windows\Temp`, `MEMORY.DMP`} {
		if strings.Contains(dataArgs, unwanted) {
			t.Fatalf("data-drive args must not include system exclusion %s: %s", unwanted, dataArgs)
		}
	}
	if !replSkipLinkScanDir(`ProgramData\Sentinel`) || !replSkipLinkScanDir(`programdata/crowdstrike`) || !replSkipLinkScanDir(`System Volume Information`) {
		t.Fatal("replSkipLinkScanDir must skip system/EDR excluded paths")
	}
	if replSkipLinkScanDir(`Users\Alice\Sentinel`) || replSkipLinkScanDir(`Data\Temp`) {
		t.Fatal("replSkipLinkScanDir must not skip user folders with similar names")
	}
}

func TestVolSyncVanishedLiveFilesAndResolvedShadowCopies(t *testing.T) {
	liveChurn := vsSampleOutput +
		"\n2026/12/10 10:00:02 ERROR 2 (0x00000002) Copying File \\\\SRV\\C$\\Windows\\Temp\\rot.tmp\nThe system cannot find the file specified.\n" +
		"2026/12/10 10:00:03 ERROR 3 (0x00000003) Scanning Source Directory \\\\SRV\\C$\\Windows\\Temp\\gone\\\nThe system cannot find the path specified.\n"
	if !vsOnlyInUse(liveChurn) {
		t.Fatal("live pass with only in-use and vanished temp files should not fail")
	}
	withDenied := liveChurn + "2026/12/10 10:00:04 ERROR 5 (0x00000005) Copying File \\\\SRV\\C$\\Locked\\secret.bin\nAccess is denied.\n"
	if vsOnlyInUse(withDenied) {
		t.Fatal("access denied must still fail the pass")
	}
	details := vsFailedFileDetails(withDenied, 100)
	blk, ok := vsFirstBlockingFailure(details)
	if !ok || blk.Code != "5" || blk.Path != `\\SRV\C$\Locked\secret.bin` {
		t.Fatalf("expected error 5 blocking failure, got %+v (ok=%v)", blk, ok)
	}

	// Subtract files copied or confirmed gone by the shadow copy.
	cDetails := []vsFailedFile{
		{Path: `\\SRV\C$\Windows\NTDS\ntds.dit`, Code: "32", Reason: "in use"},
		{Path: `\\SRV\C$\Windows\debug\Dfsr00084.log`, Code: "32", Reason: "in use"},
		{Path: `\\SRV\C$\Locked\secret.bin`, Code: "5", Reason: "access denied"},
	}
	snap := vsSnapResult{
		Copied: []string{`Windows\NTDS\ntds.dit`},
		Gone:   []string{`Windows\debug\Dfsr00084.log`},
		Failed: []string{`Locked\secret.bin: Access is denied.`},
	}
	remaining, count := vsFilterResolvedFailures(`\\SRV\C$\`, cDetails, snap, 10)
	if len(remaining) != 1 || remaining[0].Path != `\\SRV\C$\Locked\secret.bin` || count != 8 {
		t.Fatalf("unexpected filtered failures: remaining=%+v count=%d", remaining, count)
	}
}
