package main

import (
	"strings"
	"testing"
	"time"
)

func TestWhichFilesAreCopiedAgainAfterARollback(t *testing.T) {
	ran := time.Date(2026, 12, 22, 21, 23, 0, 0, time.UTC)
	long := ran.Add(-24 * time.Hour)
	for _, c := range []struct {
		name    string
		changed time.Time
		want    bool
	}{
		{"report.docx", long, false},
		{"report.docx", ran.Add(time.Minute), true},
		{"report.docx", ran.Add(-5 * time.Minute), true}, // its clock may run behind
		{"Sales_2.NDF", long, true},
		{"disk.vhdx", long, true},
		{"2619", long, true}, // PostgreSQL
		{".gitignore", long, true},
		{"v1.2.txt", long, false},
	} {
		if got := vsFileTouched(c.name, c.changed, ran); got != c.want {
			t.Errorf("%s changed %s: %v", c.name, c.changed, got)
		}
	}
	for rel, want := range map[string]bool{"pagefile.sys": true, `a\$Recycle.Bin`: true, "System Volume Information": true, `a\b.txt`: false} {
		if vsNeverCopied(rel, false) != want {
			t.Errorf("%s: left out %v", rel, !want)
		}
	}
	p := vsPair{Letter: "D", Dest: `X:\`, Recompare: true}
	if !vsNeedsTouchedLook(p, ran) || vsNeedsTouchedLook(p, time.Time{}) {
		t.Fatal("due once this computer ran as the moved server")
	}
	p.TouchedFor = ran
	if vsNeedsTouchedLook(p, ran) || !vsNeedsTouchedLook(p, ran.Add(time.Hour)) {
		t.Fatal("once for each run of the moved server")
	}
	if n := vsTouchedNote(3<<30, 2<<30); !strings.Contains(n, "in place") || vsTouchedNote(1, 0) != "" {
		t.Fatal(n)
	}
}
