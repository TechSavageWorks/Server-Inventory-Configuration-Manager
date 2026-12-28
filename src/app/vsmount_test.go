package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const vsTestVolumes = `C:\ProgramData\Example\Volumes`

func vsTestMounts() (vsMountProbe, map[string]string) {
	at := map[string]string{`C:\`: `\\?\Volume{win}\`, vsTestVolumes + `\D\`: `\\?\Volume{data}\`}
	return vsMountProbe{
		volume: func(path string) (string, error) {
			if v := at[path]; v != "" {
				return v, nil
			}
			return "", errors.New("not a mount point")
		},
		fixed: func(v string) bool { return v != `\\?\Volume{usb}\` },
		plain: func(string) error { return nil },
	}, at
}

// The lab's cutover stopped at step 1 because a drive the application had
// formatted and mounted itself was refused (2026-12-26, rule 476).
func TestVSOwnMountIsAReceivingDrive(t *testing.T) {
	ask, at := vsTestMounts()
	check := func(dest string) error { return vsCheckOwnMount(dest, vsTestVolumes, "C:", ask) }
	if err := check(vsTestVolumes + `\D\`); err != nil {
		t.Fatal(err)
	}
	if err := check(strings.ToLower(vsTestVolumes) + `\D`); err == nil {
		t.Fatal("the fixture knows only the exact name; the check asked for another")
	}
	// A folder with nothing mounted in it is on the Windows drive.
	if err := check(vsTestVolumes + `\E\`); err == nil || !strings.Contains(err.Error(), "no drive is mounted") {
		t.Fatal("accepted a folder without a drive", err)
	}
	for _, dest := range []string{`C:\Data\D\`, vsTestVolumes, vsTestVolumes + `\`, vsTestVolumes + `\D\inside\`, vsTestVolumes + `\..\`, vsTestVolumes + `2\D\`, ``, `\\server\share\D\`} {
		at[strings.TrimRight(dest, `\`)+`\`] = `\\?\Volume{data}\`
		if check(dest) == nil {
			t.Fatal("accepted", dest)
		}
	}
	at[vsTestVolumes+`\D\`] = at[`C:\`]
	if check(vsTestVolumes+`\D\`) == nil {
		t.Fatal("accepted the Windows drive")
	}
	at[vsTestVolumes+`\D\`] = `\\?\Volume{usb}\`
	if check(vsTestVolumes+`\D\`) == nil {
		t.Fatal("accepted a drive that is not a local fixed one")
	}
	ask, at = vsTestMounts()
	delete(at, `C:\`)
	if check(vsTestVolumes+`\D\`) == nil {
		t.Fatal("accepted without knowing the Windows drive")
	}
	ask, _ = vsTestMounts()
	ask.plain = func(string) error { return errors.New("redirected") }
	if check(vsTestVolumes+`\D\`) == nil {
		t.Fatal("accepted a redirected Volumes folder")
	}
}

func TestVSInside(t *testing.T) {
	for _, c := range []struct {
		path, dest, rel string
		ok              bool
	}{
		{`C:\V\D\Data\x`, `C:\V\D\`, `Data\x`, true},
		{`C:\V\D`, `C:\V\D\`, ``, true}, // a share of the whole drive
		{`c:\v\d\Data`, `C:\V\D`, `Data`, true},
		{`X:\Data`, `X:\`, `Data`, true},
		{`X:\`, `X:\`, ``, true},
		{`C:\V\D2\Data`, `C:\V\D\`, ``, false},
		{`C:\V`, `C:\V\D\`, ``, false},
		{`C:\V`, ``, ``, false},
	} {
		if rel, ok := vsInside(c.path, c.dest); rel != c.rel || ok != c.ok {
			t.Errorf("%s in %s: %q %t", c.path, c.dest, rel, ok)
		}
	}
}

// Readiness must not say Ready for a cutover whose first step refuses the
// receiving drive.
func TestReadinessBlocksOnAReceivingDriveTheCutoverRefuses(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	in := rdyTestInput(now)
	in.Plan = &vsPlan{Agent: "a1", Job: "j1", SystemMethod: "files", Pairs: []vsPair{
		{Letter: "C", System: true, Dest: `C:\Moved server\C\`, State: "done", LastOK: now},
		{Letter: "D", Dest: vsTestVolumes + `\D\`, State: "done", LastOK: now},
	}}
	refuse := false
	ask := func(p vsPair) error {
		if refuse && p.Letter == "D" {
			return errors.New("no drive is mounted")
		}
		return nil
	}
	vsNoteDestProblems(in.Plan, ask)
	revision := rdyEvaluate(in).Revision
	if c := rdyFind(t, rdyEvaluate(in), "destination"); c.Status != rdyPass {
		t.Fatalf("usable drive: %+v", c)
	}
	refuse = true
	vsNoteDestProblems(in.Plan, ask)
	r := rdyEvaluate(in)
	if c := rdyFind(t, r, "destination"); r.Decision != rdyBlocked || c.Status != rdyFail || !strings.Contains(c.Detail, "D: no drive is mounted") || c.Fix == "" {
		t.Fatalf("%s %+v", r.Decision, c)
	}
	if r.Revision != revision {
		t.Fatal("the reading changed what was approved")
	}
	refuse = false
	vsNoteDestProblems(in.Plan, ask)
	if in.Plan.Pairs[1].DestProblem != "" {
		t.Fatal("an old problem stayed")
	}
	// The Windows folder does not exist before its first pass.
	in.Plan.Pairs[0].LastOK = time.Time{}
	vsNoteDestProblems(in.Plan, func(p vsPair) error { return errors.New(p.Letter) })
	if in.Plan.Pairs[0].DestProblem != "" || in.Plan.Pairs[1].DestProblem != "D" {
		t.Fatalf("%+v", in.Plan.Pairs)
	}
}
