//go:build drivetoolkit

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Everything that was done is in one readable file, with a file of details for
// each piece of work beside it (rule 470).
func TestMoveLog(t *testing.T) {
	at := time.Date(2026, 12, 26, 13, 5, 9, 0, time.Local)
	root := t.TempDir()
	b := &dlBook{dir: filepath.Join(root, "Logs"), version: "0.8.11", now: func() time.Time { return at }}
	read := func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	has := func(text string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%q is not in:\n%s", w, text)
			}
		}
	}

	// What earlier versions kept elsewhere comes first, in its order.
	put := func(name, text string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("Move-Windows/20261224-132000.txt", "12/24/2026 1:20:00 PM  Drive Toolkit 0.8.0. Catch up the copy on disk 6.\r\n12/24/2026 1:22:00 PM  Compare both drives.\r\n12/24/2026 1:26:24 PM  Finished.\r\n")
	put("Move-Windows/20261224-011400.txt", "12/24/2026 1:14:00 AM  Drive Toolkit 0.6.0. From A to B.\r\n12/24/2026 1:54:00 AM  Stopped. Windows closed the volume")
	put("Move-Windows/keep.json", "{}")
	noon := at.Add(-24 * time.Hour)
	put("Organize/20261225-120000.000.jsonl", `{"do":1,"root":"C:\\Media","at":"`+noon.UTC().Format(time.RFC3339)+`"}`+"\n"+`{"from":"a.jpg","to":"Pictures\\a.jpg"}`+"\n")
	b.bringOver(root)
	first := read(b.path())
	has(first, "1:54:00 AM  Stopped. Windows closed the volume. Details: 2026-12-24 01.14.00 Earlier log.txt", "1:26:24 PM  Finished.", `Sort into folders: C:\Media (1 item)`)
	if strings.Index(first, "1:14:00 AM") > strings.Index(first, "1:20:00 PM") || strings.Index(first, "1:26:24 PM") > strings.Index(first, "Sort into") {
		t.Error("not in order:\n" + first)
	}
	has(read(filepath.Join(b.dir, dlDetails, "2026-12-24 13.20.00 Earlier log.txt")), "Compare both drives.")
	if _, err := os.Stat(filepath.Join(root, "Move-Windows", "keep.json")); err != nil {
		t.Error("something that is not a log was moved")
	}
	b.bringOver(root)
	if read(b.path()) != first {
		t.Error("brought over twice")
	}

	plan := flPlan{Do: flMove, Root: `C:\Games`, Dest: `D:\`, Steps: []flStep{{From: `C:\Games\a`, To: `D:\Games\a`}, {From: `C:\Games\b`}}}
	log, path, end := b.open(dlFiles(plan))
	if filepath.Base(path) != "2026-12-26 13.05.09 Move to another place C Games to D (2 items).txt" {
		t.Error(path)
	}
	log("%s", dlSteps(plan))
	failed, ended := dlEnd(flStatus{Done: true, Steps: 1, Of: 2, Failed: []flSkip{{`C:\Games\b`, "Another program uses it"}}})
	log("Not done:%s", failed)
	log("%s", ended)
	at = at.Add(3 * time.Minute)
	end()
	end() // only once
	has(read(path), "Drive Toolkit 0.8.11", `C:\Games\a  to  D:\Games\a`, `C:\Games\b  removed`, "Another program uses it")
	text := read(b.path())
	has(text, `Move to another place: C:\Games to D:\ (2 items): started.`, `(2 items): Finished, 1 item done, 1 not. Took 3 min. Details: 2026-12-26 13.05.09 Move`)
	if n := strings.Count(text, "Took 3 min"); n != 1 {
		t.Errorf("ended %d times:\n%s", n, text)
	}

	// Two in one second, and a very long record.
	_, one, _ := b.open("Clean up C:")
	_, two, _ := b.open("Clean up C:")
	if one == two || one == "" || two == "" {
		t.Error(one, two)
	}
	b.note("%s", "the newest before")
	raw := []byte(strings.Repeat("an old line\r\n", dlMostBytes/13+10) + read(b.path()))
	if err := os.WriteFile(b.path(), raw, 0600); err != nil {
		t.Fatal(err)
	}
	b.note("one\nmore")
	if text = read(b.path()); len(text) > dlMostBytes*2/3 || !strings.HasPrefix(text, "an old line") || !strings.HasSuffix(text, "one more\r\n") {
		t.Error(len(text), text[:40])
	}
	has(text, "the newest before")
	(&dlBook{}).note("no folder yet")
}
