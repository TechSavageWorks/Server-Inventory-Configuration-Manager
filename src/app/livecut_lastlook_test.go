package main

import (
	"reflect"
	"strings"
	"testing"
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
