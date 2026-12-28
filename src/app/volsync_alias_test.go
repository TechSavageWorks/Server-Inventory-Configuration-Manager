package main

import (
	"strings"
	"testing"
)

const vsAliasSource = `\\SRV-DEMO-01\C$`

func vsAliasReport(errors string, failed string) string {
	return strings.ReplaceAll(errors, "\n", "\r\n") + "\r\n" +
		"               Total    Copied   Skipped  Mismatch    FAILED    Extras\r\n" +
		"    Dirs :        10         1         9         0         0         0\r\n" +
		"   Files :       100        90         6         0         " + failed + "         0\r\n" +
		"   Bytes :      5000      4000      1000         0         0         0\r\n"
}

func vsAliasError(code, path string) string {
	return "2026/12/26 05:20:11 ERROR " + code + " (0x00000780) Copying File " + path + "\nThe file cannot be accessed by the system.\n\nWaiting 1 seconds... Retrying...\n" +
		"2026/12/26 05:20:12 ERROR " + code + " (0x00000780) Copying File " + path + "\nThe file cannot be accessed by the system.\n\nERROR: RETRY LIMIT EXCEEDED.\n"
}

func TestVSAliasPath(t *testing.T) {
	for path, want := range map[string]bool{
		`Users\demo\AppData\Local\Microsoft\WindowsApps\MicrosoftEdge.exe`:                    true,
		`users\Demo\appdata\local\microsoft\windowsapps\Example.App_8wekyb3d8bbwe\tool.EXE`:   true,
		`Windows\System32\config\systemprofile\AppData\Local\Microsoft\WindowsApps\tool.exe`:  true,
		`Windows\ServiceProfiles\NetworkService\AppData\Local\Microsoft\WindowsApps\tool.exe`: true,
		`Users\demo\AppData\Local\Microsoft\WindowsApps`:                                      false,
		`Users\demo\AppData\Local\Microsoft\WindowsApps\notes.txt`:                            false,
		`Users\demo\AppData\Local\Microsoft\Windows\tool.exe`:                                 false,
		`Program Files\WindowsApps\Example\tool.exe`:                                          false,
		`Data\Users\demo\AppData\Local\Microsoft\WindowsApps\tool.exe`:                        false,
		``: false,
	} {
		if got := vsAliasPath(path); got != want {
			t.Errorf("%q: got %v", path, got)
		}
	}
	if !vsAliasEntry(false, true, vsAliasTag, 0) {
		t.Error("an app shortcut is one")
	}
	if vsAliasEntry(false, false, 0, 0) || vsAliasEntry(false, true, ntfsReparseTagSymlink, 0) || vsAliasEntry(false, true, 0, 0) || vsAliasEntry(false, true, vsAliasTag, 10) || vsAliasEntry(true, true, vsAliasTag, 0) {
		t.Error("only an empty file with the app shortcut tag is one")
	}
}

// A pass whose only failures are Windows' app shortcuts is a complete pass;
// any other failure beside them still fails it (rule 474).
func TestVSAliasFailuresLeftOut(t *testing.T) {
	// The lab's own case: the system profile, also one folder deeper.
	apps := `\Windows\System32\config\systemprofile\AppData\Local\Microsoft\WindowsApps\`
	var stubs string
	for _, n := range []string{"a.exe", "b.exe", `Pkg_1\a.exe`, `Pkg_1\b.exe`} {
		stubs += vsAliasError("1920", vsAliasSource+apps+n)
	}
	judge := func(errors, failed string, code int, alias func(string) bool) (vsPassResult, vsRobocopySummary) {
		text := vsAliasReport(errors, failed)
		summary := vsParseSummary(text)
		if rest, n := vsDropAliasFailures(text, vsAliasSource, alias); n > 0 {
			if s, c, ok := vsWithoutAliases(rest, summary, code, n); ok {
				text, summary, code = rest, s, c
			}
		}
		return vsJudgePass(vsPassInput{Letter: "C", Source: vsAliasSource, Dest: `E:\Stage`, Code: code, Judged: text, Summary: summary,
			FailedDetails: vsFailedFileDetails(text, 100), RawFailed: summary.Files[4], InUse: vsInUsePaths(text, vsAliasSource)}), summary
	}
	yes := func(string) bool { return true }
	res, s := judge(stubs, "4", 11, yes)
	if res.State != "done" || res.Failed != 0 || res.Error != "" || len(res.FailedDetails) != 0 {
		t.Fatalf("only app shortcuts failed: %+v", res)
	}
	if s.Files[0] != 96 || s.Files[4] != 0 {
		t.Fatalf("counts: %+v", s.Files)
	}
	// Beside files a program holds open, which the shadow copy brought.
	locked := vsAliasReport(stubs+vsAliasError("32", vsAliasSource+`\Data\open.db`), "5")
	rest, n := vsDropAliasFailures(locked, vsAliasSource, yes)
	sum, code, ok := vsWithoutAliases(rest, vsParseSummary(locked), 11, n)
	snap := vsSnapResult{Copied: []string{`Data\open.db`}}
	details, raw := vsFilterResolvedFailures(vsAliasSource, vsFailedFileDetails(rest, 100), snap, sum.Files[4])
	if got := vsJudgePass(vsPassInput{Letter: "C", Source: vsAliasSource, Code: code, Judged: rest, Summary: sum, InUse: vsInUsePaths(rest, vsAliasSource), SnapTried: true, Snap: snap, FailedDetails: details, RawFailed: raw}); n != 4 || !ok || code != 11 || got.State != "done" || got.Failed != 0 {
		t.Fatalf("app shortcuts beside open files: %d %d %+v", n, code, got)
	}
	// The negative controls: the file is not an app shortcut, another file
	// has the same error, or another error happened.
	if res, _ := judge(stubs, "4", 11, func(string) bool { return false }); res.State != "failed" || res.Failed != 4 {
		t.Fatalf("a real program in that folder must fail: %+v", res)
	}
	other := vsAliasSource + `\Data\ledger.db`
	if res, _ := judge(stubs+vsAliasError("1920", other), "5", 11, yes); res.State != "failed" || res.Failed != 1 || !strings.Contains(res.Error, "ledger.db") {
		t.Fatalf("another unreadable file must fail: %+v", res)
	}
	if res, _ := judge(vsAliasError("5", vsAliasSource+apps+"a.exe"), "1", 9, yes); res.State != "failed" {
		t.Fatalf("access denied is not this error: %+v", res)
	}
	if res, _ := judge(stubs, "4", 16, yes); res.State != "failed" {
		t.Fatalf("a robocopy that stopped must fail: %+v", res)
	}
	if res, _ := judge(stubs, "5", 11, yes); res.State != "failed" {
		t.Fatalf("a failed file without its error line must fail: %+v", res)
	}
}

func TestVSAliasChangesLeftOut(t *testing.T) {
	stub := `Users\demo\AppData\Local\Microsoft\WindowsApps\a.exe`
	in := []vsChange{{Path: `Data\one.txt`, Reason: 1}, {Path: stub, Reason: 0x100}, {Path: `Data\two.txt`, Reason: 1}}
	out := vsDropAliasChanges(in, func(string) bool { return true })
	if len(out) != 2 || out[0].Path != `Data\one.txt` || out[1].Path != `Data\two.txt` || in[1].Path != stub {
		t.Fatalf("%+v / %+v", out, in)
	}
	if got := vsDropAliasChanges(in, func(string) bool { return false }); len(got) != 3 {
		t.Fatalf("a real or deleted file keeps its change: %+v", got)
	}
}
