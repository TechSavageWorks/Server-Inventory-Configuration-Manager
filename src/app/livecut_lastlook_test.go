package main

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTheLastLookSortsWhatChanged(t *testing.T) {
	for path, want := range map[string][2]bool{ // own, quiet
		`Windows\System32\winevt\Logs\System.evtx`:   {true, true},
		`Windows\NTDS\ntds.dit`:                      {false, false},
		`Windows\System32\drivers\etc\hosts`:         {false, false},
		`Users\ann\NTUSER.DAT`:                       {true, true},
		`Users\ann\Documents\plan.docx`:              {false, false},
		`Users\ann\AppData\Roaming\Other\state.json`: {false, true},
		`ProgramData\Shop\orders.db`:                 {false, true},
		`WindowsOld.txt`:                             {false, false},
	} {
		if own, quiet := lcLookOwn(path, true), lcLookQuiet(path, true); own != want[0] || quiet != want[1] {
			t.Errorf("%s: own %v quiet %v", path, own, quiet)
		}
		if lcLookOwn(path, false) || lcLookQuiet(path, false) {
			t.Errorf("%s on a data drive is left out", path)
		}
	}
	perms, copies, names := lcLookSet([]vsChange{
		{Path: "", Reason: vsUsnBasicInfo, Directory: true},
		{Path: `Data`, Reason: vsUsnSecurity | vsUsnClose, Directory: true},
		{Path: `Data\b.txt`, Reason: vsUsnSecurity | vsUsnDataExtend},
		{Path: `Data\a.txt`, Reason: vsUsnFileDelete},
		{Path: `Windows\x.etl`, Reason: vsUsnDataExtend},
		{Path: `pagefile.sys`, Reason: vsUsnDataOverwrite},
	}, true)
	if !reflect.DeepEqual(perms, []string{"", "Data"}) || len(copies) != 3 || !reflect.DeepEqual(names, []string{`Data`, `Data\a.txt`, `Data\b.txt`}) {
		t.Fatalf("perms %q copies %v names %q", perms, copies, names)
	}
	if _, _, names = lcLookSet(nil, true); names == nil {
		t.Fatal("no changes must differ from nothing known")
	}
	if got := lcLookNames("d", []string{"1", "2", "3", "4", "5", "6", "7"}); got != `D:\1, D:\2, D:\3, D:\4, D:\5 and 2 more` {
		t.Fatal(got)
	}
}

func TestTheLastLookStartsWhereTheLastCopyEnded(t *testing.T) {
	from, through := vsCursor{ID: "j", Next: 10, Scope: "s"}, vsCursor{ID: "j", Next: 20, Scope: "s"}
	p := vsPair{Letter: "D", FinalFrom: from, FinalRun: &vsFinalRun{Through: &through}}
	if c, why := lcLookSince(p, "s"); why != "" || c.Next != 20 {
		t.Fatal(c, why)
	}
	p.FinalRun = &vsFinalRun{} // compared whole: from where that began
	if c, why := lcLookSince(p, "s"); why != "" || c.Next != 10 {
		t.Fatal(c, why)
	}
	if _, why := lcLookSince(p, "other"); !strings.Contains(why, "changed") {
		t.Fatal(why)
	}
	if _, why := lcLookSince(vsPair{Letter: "D"}, ""); !strings.Contains(why, "no change journal") {
		t.Fatal(why)
	}
}

// Rule 729, faults 415 and 418: a drive without a journal is compared once more
// when that is short, and what was left behind stays in the checks.
func TestWhatTheLastLookLeftBehindStaysInSight(t *testing.T) {
	short, long := &vsFinalRun{Seconds: 5}, &vsFinalRun{Seconds: 900}
	if !lcLookAgain(vsPair{FinalOK: true, FinalRun: short}) || lcLookAgain(vsPair{FinalOK: true, FinalRun: long}) || lcLookAgain(vsPair{FinalRun: short}) || lcLookAgain(vsPair{FinalOK: true}) {
		t.Fatal("which drives are compared again")
	}
	v := &lcView{Agent: "a1", Job: "j1", Done: true, Steps: []lcStep{{ID: "drives", Warnings: &lcWarnings{Count: 1, Items: []string{"other"}}}, {ID: "shutdown", State: "done", Warnings: &lcWarnings{Count: 1, Items: []string{`Changed on the old server while it shut down, so not copied: D:\a.txt.`}}}}}
	rows := acAcceptedRows(v, "a1", "j1")
	if len(rows) != 1 || rows[0].Result != "warn" || !strings.Contains(rows[0].Evidence, `D:\a.txt`) || strings.Contains(rows[0].Evidence, "other") {
		t.Fatalf("%+v", rows)
	}
	v.Steps[1].Warnings = nil
	if rows = acAcceptedRows(v, "a1", "j1"); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
}

// Robocopy's own words for what it did are not part of a path.
func TestAFailedTimeStampIsNamedByItsFolder(t *testing.T) {
	d := vsFailedFileDetails("2027/01/02 03:04:05 ERROR 64 (0x00000040) Time-Stamping Destination Directory D:\\Data\\Plans\\\r\nThe specified network name is no longer available.\r\n", 0)
	if len(d) != 1 || d[0].Path != `D:\Data\Plans\` || d[0].Code != "64" {
		t.Fatalf("%+v", d)
	}
}

// Rule 732: a file the last look copied has no warning left, and a drive
// without a journal says from when on nothing can be seen.
func TestWarningsOfFilesCopiedSinceGo(t *testing.T) {
	var r lcRunner
	if err := r.Begin("a1", "j1", lcTestPlan(), time.Now()); err != nil {
		t.Fatal(err)
	}
	r.warn("drives", `C:\a.txt`+lcUncompared)
	r.warn("drives", `D:\b.txt`+lcUncompared)
	r.warn("drives", "The shares could not be read.")
	of := func() *lcWarnings {
		for _, s := range r.View().Steps {
			if s.ID == "drives" {
				return s.Warnings
			}
		}
		return nil
	}
	r.dropUncompared("c")
	if w := of(); w == nil || w.Count != 2 || len(w.Items) != 2 || !strings.HasPrefix(w.Items[0], "D:") {
		t.Fatalf("%+v", w)
	}
	r.dropUncompared("D")
	if w := of(); w == nil || w.Count != 1 || w.Items[0] != "The shares could not be read." {
		t.Fatalf("%+v", w)
	}
	r = lcRunner{}
	if err := r.Begin("a1", "j2", lcTestPlan(), time.Now()); err != nil {
		t.Fatal(err)
	}
	r.warn("drives", `C:\a.txt`+lcUncompared)
	r.dropUncompared("C")
	for _, s := range r.view.Steps {
		if s.Warnings != nil {
			t.Fatalf("%+v", s.Warnings)
		}
	}
	if s := lcLookUnseen("d", time.Now(), "its change journal is off on the old server"); !strings.HasPrefix(s, "D: changes after ") || !strings.HasSuffix(s, "is off on the old server.") {
		t.Fatal(s)
	}
}
