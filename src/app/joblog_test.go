package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Rule 300: Show log merges the old server's lines with the target side's.
func TestJobLogMergeOrdersLabelsAndBounds(t *testing.T) {
	loc := time.UTC
	agent := []string{
		"2026-12-16 02:00:00 PM  Round 1 finished.",
		"2026-12-16 02:10:00 PM  Services stopped for the cutover.",
		"   a continuation line",
		"2026-12-16 02:30:00 PM  Cutover: services stopped.",
	}
	target := []string{
		"2026-12-16 14:05:00 Live cutover of OLD: Stopping services.",
		"2026-12-16 14:10:00 Data drives: E: final copy started.",
		"2026-12-16 14:20:00 Permissions on E: 1,000 folders checked.",
	}
	stamp := func(t time.Time) string { return t.In(loc).Format("2006-01-02 15:04:05") }
	got := jlMerge([]jlSource{{Label: jlOldServer, Lines: agent}, {Label: jlTargetServer, Lines: target}}, 0, loc, stamp)
	want := []string{
		"2026-12-16 14:00:00 [old server] Round 1 finished.",
		"2026-12-16 14:05:00 [target server] Live cutover of OLD: Stopping services.",
		"2026-12-16 14:10:00 [old server] Services stopped for the cutover.",
		"    [old server] a continuation line",
		"2026-12-16 14:10:00 [target server] Data drives: E: final copy started.",
		"2026-12-16 14:20:00 [target server] Permissions on E: 1,000 folders checked.",
		"2026-12-16 14:30:00 [old server] Cutover: services stopped.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("merge:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Bounded: the newest lines are kept.
	last := jlMerge([]jlSource{{Label: jlOldServer, Lines: agent}, {Label: jlTargetServer, Lines: target}}, 2, loc, stamp)
	if len(last) != 2 || !strings.Contains(last[1], "Cutover: services stopped") || !strings.Contains(last[0], "Permissions on E:") {
		t.Fatalf("bounded merge: %q", last)
	}
	// Without a stamp function the lines keep their own stamps.
	kept := jlMerge([]jlSource{{Label: jlThisComputer, Lines: target[:1]}}, 0, loc, nil)
	if kept[0] != "2026-12-16 14:05:00 [this computer] Live cutover of OLD: Stopping services." {
		t.Fatalf("kept stamp: %q", kept[0])
	}
	// A source's own order survives a clock that went back.
	back := jlMerge([]jlSource{{Label: "a", Lines: []string{"2026-12-16 14:00:00 one", "2026-12-16 13:00:00 two"}}, {Label: "b", Lines: []string{"2026-12-16 13:30:00 three"}}}, 0, loc, nil)
	if len(back) != 3 || !strings.HasSuffix(back[0], "three") || !strings.HasSuffix(back[1], "one") || !strings.HasSuffix(back[2], "two") {
		t.Fatalf("a source's later line came before its earlier one: %q", back)
	}
}

func TestJobLogParseStamp(t *testing.T) {
	for _, c := range []struct {
		line, rest string
		ok         bool
		hour       int
	}{
		{"2026-12-16 02:04:05 PM  text", "text", true, 14},
		{"2026-12-16 12:04:05 AM text", "text", true, 0},
		{"2026-12-16 15:04:05 text", "text", true, 15},
		{"2026-12-16 09:04:05 Data drives: E:", "Data drives: E:", true, 9},
		{"no stamp here", "no stamp here", false, 0},
		{"2026-12-16 15:04:05x", "2026-12-16 15:04:05x", false, 0},
	} {
		at, rest, ok := jlParseStamp(c.line, time.UTC)
		if ok != c.ok || rest != c.rest || (ok && at.Hour() != c.hour) {
			t.Fatalf("%q: %v %q %v", c.line, at, rest, ok)
		}
	}
}

func TestJobLogStoreFiltersByJobAndBounds(t *testing.T) {
	root := t.TempDir()
	s := jobLogFor(root)
	if jobLogFor(root) != s || jobLogFor("") != nil {
		t.Fatal("one store per folder")
	}
	s.SetPlanJob("job1")
	if s.PlanJob() != "job1" {
		t.Fatal("plan job")
	}
	for i := 0; i < 50; i++ {
		s.Append("job1", fmt.Sprintf("2026-12-16 14:%02d:00 line %d", i, i))
	}
	s.Append("job2", "2026-12-16 14:00:00 other job")
	s.Append("", "no job")
	s.Append("../evil", "2026-12-16 14:00:00 odd id")
	got := s.Tail("job1", 10)
	if len(got) != 10 || !strings.HasSuffix(got[9], "line 49") || !strings.HasSuffix(got[0], "line 40") {
		t.Fatalf("tail: %q", got)
	}
	for _, l := range s.Tail("job1", 100) {
		if strings.Contains(l, "other job") {
			t.Fatal("another job's line")
		}
	}
	if got := s.Tail("job2", 10); len(got) != 1 {
		t.Fatalf("job2: %q", got)
	}
	if got := s.Tail("../evil", 10); len(got) != 1 {
		t.Fatalf("odd id: %q", got)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "Replication", "JobLogs"))
	for _, e := range entries {
		if strings.Contains(e.Name(), "..") || strings.Contains(e.Name(), "evil") {
			t.Fatalf("unsafe file name %q", e.Name())
		}
	}
	// A read takes only the file's end and drops the cut first line.
	path := filepath.Join(root, "big.log")
	var b strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&b, "2026-12-16 14:00:00 line %04d\n", i)
	}
	os.WriteFile(path, []byte(b.String()), 0600)
	tail := jlTailFile(path, 5000, 100)
	if len(tail) == 0 || len(tail) > 4 || !strings.HasSuffix(tail[len(tail)-1], "line 0999") || !strings.HasPrefix(tail[0], "2026-12-16") {
		t.Fatalf("byte-bounded tail: %q", tail)
	}
	// Rotation keeps the older part readable.
	s2 := &jobLogStore{dir: filepath.Join(root, "rot")}
	os.MkdirAll(s2.dir, 0700)
	os.WriteFile(filepath.Join(s2.dir, "j.log"), []byte(strings.Repeat("2026-12-16 14:00:00 old\n", jlFileLimit/24+10)), 0600)
	s2.Append("j", "2026-12-16 15:00:00 new")
	got = s2.Tail("j", 3)
	if len(got) != 3 || got[2] != "2026-12-16 15:00:00 new" || got[0] != "2026-12-16 14:00:00 old" {
		t.Fatalf("rotated tail: %q", got)
	}
}
