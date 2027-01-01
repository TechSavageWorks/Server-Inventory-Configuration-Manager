package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
	for _, want := range []string{"/MIR", "/B", "/COPY:DATSOU", "/DCOPY:DAT", "/SJ", "/SL", "/R:1", "/W:1", "/MT:16", "System Volume Information", "pagefile.sys"} {
		if !strings.Contains(live, want) {
			t.Fatalf("live pass lacks %s: %s", want, live)
		}
	}
	// Rule 301: owner, access and auditing travel with every file; only
	// an account that may not copy auditing (error 1314) drops it.
	if strings.Contains(live, "/COPYALL") {
		t.Fatalf("unexpected /COPYALL: %s", live)
	}
	plain := strings.Join(vsNoAuditArgs(vsRobocopyArgs(`\\SRV\D$\`, `X:\`, false, true, 0)), " ")
	if !strings.Contains(plain, "/COPY:DATSO ") || strings.Contains(plain, "DATSOU") {
		t.Fatalf("without auditing: %s", plain)
	}
	if !vsAuditPrivilegeMissing("2026/12/16 10:00:01 ERROR 1314 (0x00000522) Copying NTFS Security to Destination File X:\\a.txt\r\nA required privilege is not held by the client.") || vsAuditPrivilegeMissing("2026/12/16 10:00:01 ERROR 5 (0x00000005) Copying File X:\\a.txt") {
		t.Fatal("error 1314 detection")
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

func TestVolSyncError5RoutesToShadowCopyAndClearsWhenCopied(t *testing.T) {
	// Error 5 on any drive (data drive D: or system drive C:) routes file copies
	// into the shadow-copy fallback, while directory scan errors stay excluded.
	dataLog := `
2026/12/10 11:00:01 ERROR 5 (0x00000005) Copying File \\SRV\D$\Restricted\system-only.dat
Access is denied.
2026/12/10 11:00:02 ERROR 5 (0x00000005) Copying File \\SRV\D$\Restricted\system-only.dat
Access is denied.
2026/12/10 11:00:03 ERROR 32 (0x00000020) Copying File \\SRV\D$\SQL\app.mdf
The process cannot access the file because it is being used by another process.
2026/12/10 11:00:04 ERROR 2 (0x00000002) Copying File \\SRV\D$\Temp\vanished.tmp
The system cannot find the file specified.
               Total    Copied   Skipped  Mismatch    FAILED    Extras
    Dirs :        10         0        10         0         0         0
   Files :       100        97         0         0         3         0
   Bytes :   1000000    970000         0         0     30000         0
`
	source := `\\SRV\D$\`
	inUse := vsInUsePaths(dataLog, source)
	if len(inUse) != 2 || inUse[0] != `Restricted\system-only.dat` || inUse[1] != `SQL\app.mdf` {
		t.Fatalf("expected error 5 + error 32 in shadow-copy fallback list, got %v", inUse)
	}
	details := vsFailedFileDetails(dataLog, 100)
	if len(details) != 3 {
		t.Fatalf("expected repeated retry line deduplicated to 3 entries, got %d: %+v", len(details), details)
	}
	summary := vsParseSummary(dataLog)
	snap := vsSnapResult{
		Copied: []string{`Restricted\system-only.dat`, `SQL\app.mdf`},
		Bytes:  20000,
	}
	rem, rawFailed := vsFilterResolvedFailures(source, details, snap, summary.Files[4])
	outcome := vsJudgePass(vsPassInput{
		Letter:        "D",
		Source:        source,
		Dest:          `D:\`,
		Code:          8,
		Judged:        dataLog,
		Summary:       summary,
		InUse:         inUse,
		SnapTried:     true,
		Snap:          snap,
		FailedDetails: rem,
		RawFailed:     rawFailed,
	})
	if outcome.State != "done" || outcome.Error != "" || outcome.Failed != 0 || len(outcome.FailedDetails) != 0 || outcome.SnapMissed {
		t.Fatalf("expected clean pass after shadow copy resolved error 5 + error 32, got %+v", outcome)
	}
	if !strings.Contains(outcome.Note, "copied from a shadow copy") {
		t.Fatalf("expected shadow-copy note, got %q", outcome.Note)
	}

	// Pure error 5 on a data drive, all copied from shadow copy.
	pureErr5 := `
2026/12/10 11:05:01 ERROR 5 (0x00000005) Copying File \\SRV\E$\Archive\svc.key
Access is denied.
               Total    Copied   Skipped  Mismatch    FAILED    Extras
    Dirs :         5         0         5         0         0         0
   Files :        50        49         0         0         1         0
   Bytes :    500000    499000         0         0      1000         0
`
	eInUse := vsInUsePaths(pureErr5, `\\SRV\E$\`)
	if len(eInUse) != 1 || eInUse[0] != `Archive\svc.key` {
		t.Fatalf("E: error 5 not routed to shadow copy: %v", eInUse)
	}
	eSummary := vsParseSummary(pureErr5)
	eSnap := vsSnapResult{Copied: []string{`Archive\svc.key`}, Bytes: 1000}
	eRem, eRaw := vsFilterResolvedFailures(`\\SRV\E$\`, vsFailedFileDetails(pureErr5, 100), eSnap, eSummary.Files[4])
	eOut := vsJudgePass(vsPassInput{
		Letter:        "E",
		Source:        `\\SRV\E$\`,
		Dest:          `E:\`,
		Code:          8,
		Judged:        pureErr5,
		Summary:       eSummary,
		InUse:         eInUse,
		SnapTried:     true,
		Snap:          eSnap,
		FailedDetails: eRem,
		RawFailed:     eRaw,
	})
	if eOut.State != "done" || eOut.Failed != 0 || eOut.Error != "" || len(eOut.FailedDetails) != 0 {
		t.Fatalf("expected clean E: pass, got %+v", eOut)
	}

	// Error 5 on a source directory is NOT routed to snapfile and must keep the pass failed.
	withDirErr := pureErr5 + "2026/12/10 11:05:02 ERROR 5 (0x00000005) Scanning Source Directory \\\\SRV\\E$\\LockedDir\\\nAccess is denied.\n"
	dirInUse := vsInUsePaths(withDirErr, `\\SRV\E$\`)
	if len(dirInUse) != 1 || dirInUse[0] != `Archive\svc.key` {
		t.Fatalf("directory scan error must not be queued as a snap file: %v", dirInUse)
	}
	dirRem, dirRaw := vsFilterResolvedFailures(`\\SRV\E$\`, vsFailedFileDetails(withDirErr, 100), eSnap, 1)
	dirOut := vsJudgePass(vsPassInput{
		Letter:        "E",
		Source:        `\\SRV\E$\`,
		Dest:          `E:\`,
		Code:          8,
		Judged:        withDirErr,
		Summary:       eSummary,
		InUse:         dirInUse,
		SnapTried:     true,
		Snap:          eSnap,
		FailedDetails: dirRem,
		RawFailed:     dirRaw,
	})
	if dirOut.State != "failed" || dirOut.Failed != 1 || len(dirOut.FailedDetails) != 1 {
		t.Fatalf("unresolved directory error 5 must fail the pass: %+v", dirOut)
	}
}

func TestVolSyncError5RemainingFailedUsesHonestNonInUseMessage(t *testing.T) {
	cLog := `
2026/12/10 12:00:01 ERROR 5 (0x00000005) Copying File \\SRV\C$\ProgramData\Vendor\Protected\a.bin
Access is denied.
2026/12/10 12:00:02 ERROR 5 (0x00000005) Copying File \\SRV\C$\ProgramData\Vendor\Protected\b.bin
Access is denied.
               Total    Copied   Skipped  Mismatch    FAILED    Extras
    Dirs :       100         0       100         0         0         0
   Files :      1000       998         0         0         2         0
   Bytes :  10000000   9990000         0         0     10000         0
`
	source := `\\SRV\C$\`
	summary := vsParseSummary(cLog)
	details := vsFailedFileDetails(cLog, 100)
	inUse := vsInUsePaths(cLog, source)
	snap := vsSnapResult{
		Failed: []string{
			`ProgramData\Vendor\Protected\a.bin: Access is denied.`,
			`ProgramData\Vendor\Protected\b.bin: Access is denied.`,
		},
	}
	rem, rawFailed := vsFilterResolvedFailures(source, details, snap, summary.Files[4])
	liveOut := vsJudgePass(vsPassInput{
		Letter:        "C",
		Source:        source,
		Dest:          `C:\Moved server\C\`,
		Final:         false,
		Code:          8,
		Judged:        cLog,
		Summary:       summary,
		InUse:         inUse,
		SnapTried:     true,
		Snap:          snap,
		FailedDetails: rem,
		RawFailed:     rawFailed,
	})
	if liveOut.State != "failed" || liveOut.Failed != 2 || len(liveOut.FailedDetails) != 2 {
		t.Fatalf("expected failed pass with 2 error-5 files, got %+v", liveOut)
	}
	if liveOut.SnapMissed {
		t.Fatal("permanent shadow-copy access-denied error-5 failures should not trigger 10-minute SnapMissed retry loop")
	}
	if strings.Contains(liveOut.Error, "Files in use are copied by the final copy") || strings.Contains(liveOut.Error, "applications are stopped") {
		t.Fatalf("error-5 failure must not claim files are in use: %q", liveOut.Error)
	}
	if !strings.Contains(liveOut.Error, "Windows also denied access from the shadow copy") || !strings.Contains(liveOut.Error, "(error 5)") {
		t.Fatalf("expected honest shadow-copy access-denied message, got %q", liveOut.Error)
	}

	// Final copy with error 5 must not say "Stop whatever still uses them".
	finalOut := vsJudgePass(vsPassInput{
		Letter:        "C",
		Source:        source,
		Dest:          `C:\Moved server\C\`,
		Final:         true,
		Code:          8,
		Judged:        cLog,
		Summary:       summary,
		InUse:         inUse,
		SnapTried:     true,
		Snap:          snap,
		FailedDetails: rem,
		RawFailed:     rawFailed,
	})
	if strings.Contains(finalOut.Error, "Stop whatever still uses them") || !strings.Contains(finalOut.Error, "Windows also denied access from the shadow copy") {
		t.Fatalf("unexpected final error-5 message: %q", finalOut.Error)
	}

	// Shadow copy unavailable (e.g. agent down) marks SnapMissed=true and mentions why without in-use wording.
	noSnapOut := vsJudgePass(vsPassInput{
		Letter:        "C",
		Source:        source,
		Dest:          `C:\Moved server\C\`,
		Final:         false,
		Code:          8,
		Judged:        cLog,
		Summary:       summary,
		InUse:         inUse,
		SnapTried:     false,
		SnapWhy:       "the old server's agent did not answer",
		FailedDetails: details,
		RawFailed:     summary.Files[4],
	})
	if !noSnapOut.SnapMissed || strings.Contains(noSnapOut.Error, "Files in use are copied by the final copy") || !strings.Contains(noSnapOut.Error, "shadow copy on the old server could not be used") {
		t.Fatalf("unexpected no-shadow-copy error-5 outcome: %+v", noSnapOut)
	}

	// Mixed error 5 + error 32 keeps the in-use sentence alongside the access-denied explanation.
	mixedDetails := []vsFailedFile{
		{Path: `\\SRV\C$\ProgramData\Vendor\Protected\a.bin`, Code: "5", Reason: vsErrorMeanings["5"]},
		{Path: `\\SRV\C$\SQL\db.mdf`, Code: "32", Reason: vsErrorMeanings["32"]},
	}
	mixedMsg := vsFailureErrorMessage(8, 2, mixedDetails, false, true, "", snap)
	if !strings.Contains(mixedMsg, "Windows also denied access from the shadow copy") || !strings.Contains(mixedMsg, "Files in use are copied by the final copy") {
		t.Fatalf("mixed error 5 + 32 message should explain both: %q", mixedMsg)
	}

	// Pure non-in-use error (e.g. error 64 network drop) must not claim files are in use.
	netDetails := []vsFailedFile{{Path: `\\SRV\D$\big.iso`, Code: "64", Reason: vsErrorMeanings["64"]}}
	netMsg := vsFailureErrorMessage(8, 1, netDetails, false, false, "", vsSnapResult{})
	if strings.Contains(netMsg, "Files in use are copied by the final copy") {
		t.Fatalf("error 64 message must not mention in-use files: %q", netMsg)
	}
}

func TestVolSyncSystemDriveExclusionsCoverDefenderAndAcronisOnlyOnSystemDrives(t *testing.T) {
	sysArgs := strings.Join(vsRobocopyArgsFor(`\\SRV\C$`, `C:\Moved server\C`, false, true, 16, true), " ")
	for _, want := range []string{
		`\\SRV\C$\ProgramData\Microsoft\Windows Defender\Scans`,
		`\\SRV\C$\ProgramData\Microsoft\Windows Defender\Support`,
		`\\SRV\C$\ProgramData\Microsoft\Windows Defender\Quarantine`,
		`\\SRV\C$\ProgramData\Microsoft\Windows Defender\LocalCopy`,
		`\\SRV\C$\ProgramData\Microsoft\Windows Defender Advanced Threat Protection\Cache`,
		`\\SRV\C$\ProgramData\Microsoft\Windows Defender Advanced Threat Protection\DataCollection`,
		`\\SRV\C$\ProgramData\Acronis\ArchivePersistentCache`,
		`\\SRV\C$\ProgramData\Acronis\ActiveProtection`,
		`\\SRV\C$\ProgramData\Bitdefender`,
		`\\SRV\C$\ProgramData\ESET`,
	} {
		if !strings.Contains(sysArgs, want) {
			t.Fatalf("system-drive robocopy args missing %s: %s", want, sysArgs)
		}
	}
	// Never exclude Defender service platform binaries or Acronis BackupAndRecovery metadata.
	for _, mustKeep := range []string{
		`Windows Defender\Platform`,
		`Acronis\BackupAndRecovery`,
	} {
		if strings.Contains(sysArgs, mustKeep) {
			t.Fatalf("system-drive args must not exclude %s: %s", mustKeep, sysArgs)
		}
	}
	// Data drives must NEVER receive any system-drive exclusion.
	dataArgs := strings.Join(vsRobocopyArgsFor(`\\SRV\D$`, `D:\`, false, true, 16, false), " ")
	for _, unwanted := range []string{
		`Windows Defender\Support`,
		`ArchivePersistentCache`,
		`ActiveProtection`,
		`Bitdefender`,
		`ESET`,
	} {
		if strings.Contains(dataArgs, unwanted) {
			t.Fatalf("data-drive args must not contain system exclusion %s: %s", unwanted, dataArgs)
		}
	}
	if !replSkipLinkScanDir(`ProgramData\Microsoft\Windows Defender\Support`) || !replSkipLinkScanDir(`ProgramData\Acronis\ArchivePersistentCache`) {
		t.Fatal("replSkipLinkScanDir must skip Defender Support and Acronis ArchivePersistentCache")
	}
	// Filtering stale SnapFiles on system drives drops excluded paths without touching real files.
	filtered := vsFilterSystemSnapPaths([]string{
		`ProgramData\Microsoft\Windows Defender\Support\MpWppUpdateLogging-20260610-103254.bin`,
		`ProgramData\Acronis\ArchivePersistentCache\2abc.bin`,
		`ProgramData\Acronis\BackupAndRecovery\plan.xml`,
		`ProgramData\Microsoft\Windows Defender\Platform\4.18\MsMpEng.exe`,
		`Windows\NTDS\ntds.dit`,
		`MEMORY.DMP`,
	})
	if len(filtered) != 3 ||
		filtered[0] != `ProgramData\Acronis\BackupAndRecovery\plan.xml` ||
		filtered[1] != `ProgramData\Microsoft\Windows Defender\Platform\4.18\MsMpEng.exe` ||
		filtered[2] != `Windows\NTDS\ntds.dit` {
		t.Fatalf("unexpected filtered system snap paths: %v", filtered)
	}
}

func TestVolSyncNormalizeLoadedPlanLastOKSemantics(t *testing.T) {
	t1 := time.Date(2026, 12, 10, 18, 39, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 10, 19, 0, 0, 0, time.UTC)
	plan := &vsPlan{
		Source: "SRV",
		Pairs: []vsPair{
			// Clean done pair without LastOK (upgraded from older volsync.json) -> backfills LastOK.
			{Letter: "C", Dest: `C:\Moved server\C\`, State: "done", LastPass: t1},
			// Failed pair with non-zero LastPass -> LastOK must stay zero!
			{Letter: "D", Dest: `D:\`, State: "failed", Failed: 4, LastPass: t1},
			// Done pair with Failed > 0 or SnapMissed -> LastOK must stay zero!
			{Letter: "E", Dest: `E:\`, State: "done", Failed: 1, LastPass: t1},
			{Letter: "F", Dest: `F:\`, State: "done", SnapMissed: true, LastPass: t1},
			// Running pair that never succeeded cleanly -> becomes waiting/Resume, LastOK stays zero!
			{Letter: "G", Dest: `G:\`, State: "running", LastPass: t1},
			// FinalOK pair -> backfills LastOK from FinalAt.
			{Letter: "H", Dest: `H:\`, State: "done", FinalOK: true, FinalAt: t2, LastPass: t1},
		},
	}
	vsNormalizeLoadedPlan(plan)
	if !plan.Pairs[0].LastOK.Equal(t1) {
		t.Fatalf("C: clean done pair should backfill LastOK=%v, got %v", t1, plan.Pairs[0].LastOK)
	}
	for _, idx := range []int{1, 2, 3, 4} {
		if !plan.Pairs[idx].LastOK.IsZero() {
			t.Fatalf("%s: uncleaned pair must keep LastOK zero, got %v", plan.Pairs[idx].Letter, plan.Pairs[idx].LastOK)
		}
	}
	if plan.Pairs[4].State != "waiting" || !plan.Pairs[4].Resume {
		t.Fatalf("G: running pair should become waiting+Resume, got %+v", plan.Pairs[4])
	}
	if !plan.Pairs[5].LastOK.Equal(t2) {
		t.Fatalf("H: FinalOK pair should backfill LastOK=%v, got %v", t2, plan.Pairs[5].LastOK)
	}
}

func TestVolSyncLiveListingDoesNotVerifyOldStage(t *testing.T) {
	const gb = 1 << 30
	old := vsPair{System: true, State: "running", StagePending: true, SourceBytes: 477 * gb, SyncedBytes: 477 * gb, Files: 386285, SyncedFiles: 386285}
	s := vsRobocopySummary{Found: true}
	s.Files[0], s.Bytes[0] = 301400, 60*gb
	if vsLiveListing(s, true) != nil || vsLiveListing(vsRobocopySummary{}, false) != nil {
		t.Fatal("missing and journal-only summaries cannot describe the whole drive")
	}
	old.SnapNow = &vsSnapNow{Name: "Windows links", Listing: vsLiveListing(s, false)}
	b, err := json.Marshal(old)
	var live vsPair
	if err != nil || json.Unmarshal(b, &live) != nil || live.SnapNow == nil || live.SnapNow.Listing == nil {
		t.Fatal("missing live file listing")
	}
	if l := live.SnapNow.Listing; l.Files != 301400 || l.Bytes != 60*gb || !live.StagePending || live.SourceBytes != 477*gb || live.SyncedFiles != 386285 {
		t.Fatal("live listing overwrote the previous verification")
	}
	live.SnapNow = nil
	vsApplyPassCounts(&live, s, vsSnapResult{}, vsPassResult{State: "done"})
	if live.SourceBytes != 60*gb || live.SyncedBytes != 60*gb || live.SyncedFiles != 301400 {
		t.Fatal("a clean comparison must replace previous file totals")
	}
}

func TestVolSyncApplyPassCountsAndReset(t *testing.T) {
	const (
		used368 = int64(3687 * (vsGiB / 10))
		src99   = int64(998 * (vsGiB / 10))
		skip08  = int64(8 * (vsGiB / 10))
		snap99  = int64(990 * (vsGiB / 10))
		snap90  = int64(900 * (vsGiB / 10))
	)
	copied20 := make([]string, 20)
	for i := range copied20 {
		copied20[i] = "SQL\\db" + string(rune('a'+i)) + ".mdf"
	}

	// 1. Clean D: field-report pass: 368.7 GiB volume usage, 99.8 GiB copyable,
	// 14,190 files skipped by robocopy, 20 open SQL files copied from shadow copy.
	pair := vsPair{Letter: "D", Label: "Data", UsedBytes: used368, Dest: `D:\`, DestUsed: src99}
	summary := vsRobocopySummary{
		Found: true,
		Files: [6]int64{14210, 0, 14190, 0, 20, 0},
		Bytes: [6]int64{src99, 0, skip08, 0, snap99, 0},
	}
	snap := vsSnapResult{Copied: copied20, Bytes: 2 << 30, TotalBytes: snap99}
	outcome := vsPassResult{State: "done", Failed: 0}
	vsApplyPassCounts(&pair, summary, snap, outcome)
	if pair.Files != 14210 || pair.SourceBytes != src99 || pair.SyncedFiles != 14210 || pair.SyncedBytes != src99 ||
		pair.SkippedFiles != 14190 || pair.SkippedBytes != skip08 || pair.SnapBytes != snap99 {
		t.Fatalf("clean D: counts = %+v", pair)
	}
	if note := vsSnapNote(snap); !strings.Contains(note, "20 locked or restricted file(s)") || !strings.Contains(note, "2.0 GB changed") {
		t.Fatalf("vsSnapNote should keep changed bytes: %q", note)
	}

	// 2. Partial pass: 19 of 20 shadow-copy files succeeded, 1 failed.
	partial := vsPair{Letter: "D", UsedBytes: used368, Dest: `D:\`}
	snap19 := vsSnapResult{Copied: copied20[:19], Failed: []string{"SQL\\dbt.mdf: read error"}, Bytes: 4 << 20, TotalBytes: snap90}
	vsApplyPassCounts(&partial, summary, snap19, vsPassResult{State: "failed", Failed: 1})
	if partial.SourceBytes != src99 || partial.SyncedFiles != 14209 || partial.SyncedBytes != skip08+snap90 || partial.SnapBytes != snap90 {
		t.Fatalf("partial D: counts = %+v", partial)
	}

	// 3. Overlap clamping: prevSnap files re-verified after robocopy already skipped them
	// must never report SyncedFiles > Total - Failed or SyncedBytes > SourceBytes.
	overlap := vsPair{Letter: "D", UsedBytes: used368, Dest: `D:\`}
	overlapSum := vsRobocopySummary{
		Found: true,
		Files: [6]int64{100, 0, 99, 0, 1, 0},
		Bytes: [6]int64{100 << 30, 0, 95 << 30, 0, 5 << 30, 0},
	}
	overlapSnap := vsSnapResult{Copied: copied20[:5], TotalBytes: 50 << 30}
	vsApplyPassCounts(&overlap, overlapSum, overlapSnap, vsPassResult{State: "failed", Failed: 1})
	if overlap.SyncedFiles != 99 || overlap.SyncedBytes != 100<<30 {
		t.Fatalf("overlap clamp failed: syncedFiles=%d syncedBytes=%d", overlap.SyncedFiles, overlap.SyncedBytes)
	}

	// 4. Missing summary (canceled mid-pass) preserves prior verified counts.
	prevPair := pair
	vsApplyPassCounts(&pair, vsRobocopySummary{Found: false}, vsSnapResult{}, vsPassResult{State: "failed"})
	if pair.SourceBytes != prevPair.SourceBytes || pair.SyncedFiles != prevPair.SyncedFiles || pair.SyncedBytes != prevPair.SyncedBytes {
		t.Fatalf("missing summary overwrote prior counts: got %+v want %+v", pair, prevPair)
	}

	// 5. JSON contract + legacy volsync.json backward compatibility.
	pair.SnapNow = &vsSnapNow{File: 19, Files: 20, Name: `SQL\P_ROD.mdf`, Sent: 78 << 30, FileDone: 78 << 30, FileSize: 90 << 30}
	raw, err := json.Marshal(pair)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, key := range []string{`"sourceBytes"`, `"syncedFiles"`, `"syncedBytes"`, `"skippedFiles"`, `"skippedBytes"`, `"snapBytes"`, `"fileDone"`, `"fileSize"`} {
		if !strings.Contains(text, key) {
			t.Fatalf("marshaled JSON missing %s: %s", key, text)
		}
	}
	legacyJSON := `{"letter":"D","label":"Data","usedBytes":395888664576,"dest":"D:\\","destUsed":107159437312,"state":"done","files":14210,"copied":0,"bytes":0}`
	var legacy vsPair
	if err := json.Unmarshal([]byte(legacyJSON), &legacy); err != nil {
		t.Fatalf("legacy unmarshal failed: %v", err)
	}
	if legacy.Letter != "D" || legacy.SourceBytes != 0 || legacy.SyncedFiles != 0 || legacy.SyncedBytes != 0 {
		t.Fatalf("unexpected legacy decode: %+v", legacy)
	}

	// 6. Destination reset clears every verified count and prior pass field cleanly.
	pair.LastOK = time.Date(2026, 12, 10, 18, 0, 0, 0, time.UTC)
	pair.FinalOK = true
	pair.State = "done"
	vsResetPairProgress(&pair, `E:\`)
	if pair.Dest != `E:\` || pair.State != "" || !pair.LastOK.IsZero() || pair.FinalOK ||
		pair.Files != 0 || pair.Copied != 0 || pair.Bytes != 0 ||
		pair.SourceBytes != 0 || pair.SyncedFiles != 0 || pair.SyncedBytes != 0 ||
		pair.SkippedFiles != 0 || pair.SkippedBytes != 0 || pair.SnapBytes != 0 || pair.SnapNow != nil {
		t.Fatalf("vsResetPairProgress left stale fields: %+v", pair)
	}
}

func TestVolSyncSnapMissNoteNeverExceedsTotal(t *testing.T) {
	inUse := make([]string, 117)
	for i := range inUse {
		inUse[i] = `SQL\live` + string(rune('a'+(i%26))) + `.mdf`
	}
	failed := make([]string, 587)
	for i := range failed {
		failed[i] = `SQL\f.mdf: the shadow copy was closed`
	}
	copied := make([]string, 13)
	for i := range copied {
		copied[i] = `SQL\ok.mdf`
	}
	snap := vsSnapResult{Copied: copied, Failed: failed}
	note := vsSnapMissNote(587, inUse, true, "", snap, false)
	if !strings.HasPrefix(note, "587 of 600 file(s) in use could not be copied from the shadow copy") {
		t.Fatalf("unexpected snap miss note: %q", note)
	}
	if strings.Contains(note, "587 of 117") {
		t.Fatalf("snap miss note must never report failed > total: %q", note)
	}

	// Verify vsJudgePass also updates res.Failed to at least len(snap.Failed).
	judged := "2026/12/10 20:00:01 ERROR 32 (0x00000020) Copying File \\\\SRV\\D$\\SQL\\livea.mdf\r\nThe process cannot access the file because it is being used by another process.\r\n"
	out := vsJudgePass(vsPassInput{
		Letter:    "D",
		Source:    `\\SRV\D$\`,
		Dest:      `D:\`,
		Code:      8,
		Judged:    judged,
		InUse:     inUse,
		SnapTried: true,
		Snap:      snap,
		RawFailed: 117,
	})
	if out.State != "failed" || out.Failed != 587 || !strings.HasPrefix(out.Error, "587 of 600 file(s) in use") {
		t.Fatalf("vsJudgePass failed-count/message = %+v", out)
	}
}

func TestReplConsoleRowsExposeDirectUpdate(t *testing.T) {
	c := &replConsole{
		agents: []*replAgentRecord{
			{ID: "a1", Name: "WIN-3555", Address: "win1:44390", OS: "windows"},
			{ID: "a2", Name: "WIN-3554-NOFLAG", Address: "win2:44390", OS: "windows"},
			{ID: "a3", Name: "WIN-OLD", Address: "win3:44390", OS: "windows"},
			{ID: "a4", Name: "LIN-3555", Address: "lin1:44390", OS: "linux"},
			{ID: "a5", Name: "WIN-DOWN", Address: "win4:44390", OS: "windows"},
		},
		live: map[string]*replAgentLive{
			"a1": {Reachable: true, Version: "3.5.55", Platform: "windows", DirectUpdate: true},
			"a2": {Reachable: true, Version: "3.5.54", Platform: "windows", DirectUpdate: false},
			"a3": {Reachable: true, Version: "3.5.53", Platform: "windows", DirectUpdate: false},
			"a4": {Reachable: true, Version: "3.5.55", Platform: "linux", DirectUpdate: true},
			"a5": {Reachable: false, Version: "3.5.55", Platform: "windows", DirectUpdate: true},
		},
	}
	rows, _ := c.Rows()
	byName := map[string]replAgentRow{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	if !byName["WIN-3555"].DirectUpdate || !byName["WIN-3555"].Live.DirectUpdate {
		t.Fatalf("WIN-3555 should expose directUpdate=true: %+v", byName["WIN-3555"])
	}
	if !byName["WIN-3554-NOFLAG"].DirectUpdate || !byName["WIN-3554-NOFLAG"].Live.DirectUpdate {
		t.Fatalf("WIN-3554-NOFLAG (>=3.5.54) should expose directUpdate=true: %+v", byName["WIN-3554-NOFLAG"])
	}
	if byName["WIN-OLD"].DirectUpdate || byName["LIN-3555"].DirectUpdate || byName["WIN-DOWN"].DirectUpdate {
		t.Fatalf("old, linux, or unreachable agents must not expose directUpdate=true: old=%v lin=%v down=%v",
			byName["WIN-OLD"].DirectUpdate, byName["LIN-3555"].DirectUpdate, byName["WIN-DOWN"].DirectUpdate)
	}
	raw, err := json.Marshal(byName["WIN-3555"])
	if err != nil || !strings.Contains(string(raw), `"directUpdate":true`) {
		t.Fatalf("marshaled row missing directUpdate: %s (err=%v)", raw, err)
	}
}

func TestVolSyncApplyAgentVolumesAndShadowStoragePreservation(t *testing.T) {
	plan := &vsPlan{
		Source: "DEPOTMAINNEW",
		Agent:  "agent-1",
		Pairs: []vsPair{
			{Letter: "C", System: true, Dest: `C:\Moved server\C\`, UsedBytes: 420 << 30, TotalBytes: 2000 << 30, SourceBytes: 376 << 30},
			{Letter: "D", Dest: `D:\`, UsedBytes: 369 << 30, TotalBytes: 5580 << 30, SourceBytes: 100 << 30},
			{Letter: "E", Dest: `E:\`, UsedBytes: 3100 << 30, TotalBytes: 11000 << 30, SourceBytes: 2800 << 30},
		},
	}
	disks := []replDiskInfo{
		{ID: "0", Volumes: []replVolumeInfo{{Mounts: []string{`C:\`}, Used: 589 << 30, ShadowStorageBytes: 222 << 30}}},
		{ID: "1", Volumes: []replVolumeInfo{{Mounts: []string{`d:\`}, Used: 396 << 30, ShadowStorageBytes: 296 << 30}}},
		{ID: "2", Volumes: []replVolumeInfo{{Mounts: []string{`E:\`}, Used: 2922 << 30, ShadowStorageBytes: 122 << 30}}},
	}
	if !vsApplyAgentVolumes(plan, disks) {
		t.Fatal("expected vsApplyAgentVolumes to update plan")
	}
	if plan.Pairs[0].ShadowStorageBytes != 222<<30 || plan.Pairs[0].UsedBytes != 589<<30 {
		t.Fatalf("C: unexpected metrics: %+v", plan.Pairs[0])
	}
	if plan.Pairs[1].ShadowStorageBytes != 296<<30 || plan.Pairs[1].UsedBytes != 396<<30 {
		t.Fatalf("D: unexpected metrics: %+v", plan.Pairs[1])
	}
	if plan.Pairs[2].ShadowStorageBytes != 122<<30 || plan.Pairs[2].UsedBytes != 2922<<30 {
		t.Fatalf("E: unexpected metrics: %+v", plan.Pairs[2])
	}
	// Repeating with identical data reports no change.
	if vsApplyAgentVolumes(plan, disks) {
		t.Fatal("expected second identical vsApplyAgentVolumes call to report changed=false")
	}

	// Re-reading via SMB (which reports ShadowStorageBytes=0) preserves the known shadow storage.
	fresh := []vsPair{
		{Letter: "C", System: true, UsedBytes: 590 << 30, TotalBytes: 2000 << 30},
		{Letter: "D", UsedBytes: 397 << 30, TotalBytes: 5580 << 30},
	}
	merged := vsMergeReadPlan(plan, "DEPOTMAINNEW", "", "agent-1", "job-1", fresh, time.Now().UTC())
	if merged.Pairs[0].ShadowStorageBytes != 222<<30 || merged.Pairs[1].ShadowStorageBytes != 296<<30 {
		t.Fatalf("vsMergeReadPlan lost ShadowStorageBytes: %+v", merged.Pairs)
	}
	// Finalizing against a live plan with fresh shadow storage keeps the newer value.
	merged.Pairs[1].ShadowStorageBytes = 300 << 30
	finalized := vsFinalizeReadPlan(plan, merged, nil)
	if finalized.Pairs[1].ShadowStorageBytes != 300<<30 {
		t.Fatalf("vsFinalizeReadPlan did not take fresher ShadowStorageBytes: %+v", finalized.Pairs[1])
	}
}

func TestVolSyncServiceModeRefusesSystemWithoutCredentialsAndFindsRememberedAccount(t *testing.T) {
	emptyUserPlan := &vsPlan{Source: "DEPOTMAINNEW", Agent: "ag1"}
	explicitUserPlan := &vsPlan{Source: "DEPOTMAINNEW", Agent: "ag1", User: `CORP\svc_mig`}

	if vsServiceCanRunPlan(true, nil, "") {
		t.Fatal("nil plan cannot run")
	}
	if vsServiceCanRunPlan(true, emptyUserPlan, "") {
		t.Fatal("serviceMode must refuse running as LocalSystem without credentials")
	}
	if vsServiceCanRunPlan(true, emptyUserPlan, "secret") {
		t.Fatal("serviceMode must refuse plan with empty User")
	}
	if vsServiceCanRunPlan(true, explicitUserPlan, "") {
		t.Fatal("serviceMode must refuse plan with empty password")
	}
	if !vsServiceCanRunPlan(true, explicitUserPlan, "secret") {
		t.Fatal("serviceMode should allow plan with explicit User and password")
	}
	if !vsServiceCanRunPlan(false, emptyUserPlan, "") {
		t.Fatal("interactive GUI mode should allow empty User to use current sign-in")
	}
	if vsServiceCanRunPlan(false, explicitUserPlan, "") {
		t.Fatal("interactive GUI mode must wait for password when explicit User has no password")
	}

	identitySeal := func(b []byte) ([]byte, error) { return append([]byte(nil), b...), nil }
	store := newVCRemember(filepath.Join(t.TempDir(), "vcenter-signins.json"), identitySeal, identitySeal)
	if _, _, ok := vsFindRememberedAccountForSource(store, "DEPOTMAINNEW"); ok {
		t.Fatal("disabled store must not return accounts")
	}
	if err := store.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := store.Remember("repl:depotmainnew.corp.local", `localuser`, "pw-repl-local", "", now); err != nil {
		t.Fatal(err)
	}
	if err := store.Remember("repl:DEPOTMAINNEW", `CORP\agent_push`, "pw-repl-dom", "", now); err != nil {
		t.Fatal(err)
	}
	u, pw, ok := vsFindRememberedAccountForSource(store, "DEPOTMAINNEW")
	if !ok || u != `CORP\agent_push` || pw != "pw-repl-dom" {
		t.Fatalf("expected domain repl account fallback, got (%q, %q, %v)", u, pw, ok)
	}
	if err := store.Remember("volsync:DEPOTMAINNEW", "localadmin", "pw-vs-local", "", now); err != nil {
		t.Fatal(err)
	}
	u, pw, ok = vsFindRememberedAccountForSource(store, "depotmainnew.corp.local")
	if !ok || u != "localadmin" || pw != "pw-vs-local" {
		t.Fatalf("expected volsync entry before repl when present, got (%q, %q, %v)", u, pw, ok)
	}
	if err := store.Remember("volsync:DEPOTMAINNEW.corp.local", "svc@corp.local", "pw-vs-dom", "", now); err != nil {
		t.Fatal(err)
	}
	u, pw, ok = vsFindRememberedAccountForSource(store, "DEPOTMAINNEW")
	if !ok || u != "svc@corp.local" || pw != "pw-vs-dom" {
		t.Fatalf("expected domain-qualified volsync account to win, got (%q, %q, %v)", u, pw, ok)
	}
}

func TestVolSyncRootShareAccessDeniedSkipsShadowFallback(t *testing.T) {
	rootDeniedLog := strings.Join([]string{
		`2026/12/11 13:32:00 ERROR 5 (0x00000005) Accessing Source Directory \\DEPOTMAINNEW\C$\`,
		`Access is denied.`,
		``,
		`               Total    Copied   Skipped  Mismatch    FAILED    Extras`,
		`    Dirs :         1         0         0         0         1         0`,
		`   Files :         0         0         0         0         0         0`,
		`   Bytes :         0         0         0         0         0         0`,
	}, "\r\n")
	sum := vsParseSummary(rootDeniedLog)
	details := vsFailedFileDetails(rootDeniedLog, 100)
	if !vsIsRootShareAccessDenied(details, `\\DEPOTMAINNEW\C$\`, sum) {
		t.Fatalf("expected root share ERROR 5 detection (details=%+v sum=%+v)", details, sum)
	}
	nonZeroSum := sum
	nonZeroSum.Files[0] = 5
	if vsIsRootShareAccessDenied(details, `\\DEPOTMAINNEW\C$\`, nonZeroSum) {
		t.Fatal("must return false once files were scanned")
	}
	subfileDetails := []vsFailedFile{{Path: `\\DEPOTMAINNEW\C$\Windows\System32\secret.dat`, Code: "5"}}
	if vsIsRootShareAccessDenied(subfileDetails, `\\DEPOTMAINNEW\C$\`, sum) {
		t.Fatal("per-file ERROR 5 inside share must not be classified as root share denial")
	}
}

// Robocopy's total can miss a file that it names; the card and the message
// give the same number.
func TestAFailedPassGivesOneNumberOfFiles(t *testing.T) {
	var details []vsFailedFile
	for _, n := range []string{"a", "b", "c", "d"} {
		details = append(details, vsFailedFile{Path: `D:\Data\` + n, Code: "64"})
	}
	got := vsJudgePass(vsPassInput{Letter: "D", Source: `\\OAK\D$`, Dest: `D:\`, Code: 8, FailedDetails: details, RawFailed: 3})
	if got.State != "failed" || got.Failed != 4 || !strings.HasPrefix(got.Error, "4 file(s) not copied") {
		t.Fatalf("%+v", got)
	}
}
