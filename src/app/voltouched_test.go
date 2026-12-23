package main

import (
	"encoding/binary"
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

func TestTheJournalLookTakesWrittenFilesSinceTheRun(t *testing.T) {
	ran := time.Date(2026, 12, 22, 21, 23, 0, 0, time.UTC)
	record := func(id uint64, at time.Time, reason uint32) []byte {
		b := make([]byte, 64)
		binary.LittleEndian.PutUint32(b, 64)
		binary.LittleEndian.PutUint16(b[4:], 2)
		binary.LittleEndian.PutUint64(b[8:], id)
		binary.LittleEndian.PutUint64(b[32:], uint64(at.UnixNano()/100+116444736000000000))
		binary.LittleEndian.PutUint32(b[40:], reason)
		return b
	}
	look := vsJournalLook{Since: ran}
	buf := append(record(1, ran.Add(-time.Hour), 0x1), record(2, ran.Add(time.Minute), 0x1)...)
	buf = append(buf, record(3, ran.Add(time.Minute), 0x800)...) // permissions only
	buf = append(buf, record(4, ran.Add(-5*time.Minute), 0x80000002)...)
	if !look.Read(buf) || len(look.Files) != 2 || !look.Files[2] || !look.Files[4] || !look.Whole() {
		t.Fatalf("%+v", look)
	}
	late := vsJournalLook{Since: ran}
	if !late.Read(record(2, ran.Add(time.Minute), 0x1)) || late.Whole() {
		t.Fatal("a journal that starts later does not cover the run")
	}
	if late.Read(buf[:70]) || (&vsJournalLook{Since: ran}).Whole() {
		t.Fatal("a cut record or an empty journal proves nothing")
	}
}
