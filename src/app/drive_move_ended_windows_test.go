//go:build drivetoolkit

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The other half of the test below: it changes the files it is given until it
// is ended.
func TestMoveFilesEndedChild(t *testing.T) {
	do, root, dest, folder := os.Getenv("DRIVE_TOOLKIT_CHILD"), os.Getenv("DRIVE_TOOLKIT_CHILD_ROOT"), os.Getenv("DRIVE_TOOLKIT_CHILD_DEST"), os.Getenv("DRIVE_TOOLKIT_CHILD_NOTES")
	if do == "" {
		t.Skip("only started by the test below")
	}
	w := flWindows{}
	j := &flJob{}
	ctx, _ := j.begin(flStatus{})
	if do == "undo" {
		journal, _, _ := flLast(folder)
		j.finish(ctx, j.undo(ctx, w, journal))
	} else {
		if do == "leave" {
			j.finish(ctx, j.run(ctx, w, flTestTrip(t, w, root, dest), folder, time.Now()))
			if st := j.status(); !st.Done {
				t.Fatalf("%+v", st)
			}
			return
		}
		l, err := w.Look(ctx, root, func(string) string { return "" }, func(int) {})
		if err != nil {
			t.Fatal(err)
		}
		var p flPlan
		if do == "move" {
			p, err = flPlanMove(l, flGuard{Drive: "C"}, dest, flThere{Together: w.Together(root, dest)}, nil, time.Now())
		} else {
			p, err = flPlanRename(l, flGuard{Drive: "C"}, flRule{Changes: []flChange{{Do: flcName, Text: "Photo"}, {Do: flcNumber, Where: flBehind, Start: 1}}, Deep: true}, nil, time.Now())
		}
		if err != nil {
			t.Fatal(err)
		}
		j.finish(ctx, j.run(ctx, w, p, folder, time.Now()))
	}
	if st := j.status(); !st.Done || len(st.Failed) != 0 {
		t.Fatalf("%+v", st)
	}
}

// TestMoveFilesEndedForReal ends a second program again and again while it
// moves files of the test's own to another drive, gives them new names, or
// undoes that. Whatever the moment, every content must still be there, and
// the undo must bring back each file and folder as it was.
func TestMoveFilesEndedForReal(t *testing.T) {
	letters := strings.Split(os.Getenv("DRIVE_TOOLKIT_OTHER"), ",")
	if len(letters) != 2 {
		t.Skip("needs the test's virtual drives")
	}
	const files = 300
	random := rand.New(rand.NewSource(time.Now().UnixNano()))
	root, dest := letters[0]+`:\Ended\Photos`, letters[1]+`:\Ended here`
	for _, dir := range []string{root + `\2024\May`, root + `\empty\inner`, dest} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < files; i++ {
		raw := make([]byte, 20+random.Intn(900000))
		random.Read(raw)
		dir := []string{root, root + `\2024`, root + `\2024\May`}[i%3]
		// Each new name is one that the file before it still has.
		name := filepath.Join(dir, fmt.Sprintf("Photo %03d.jpg", i+2))
		if err := os.WriteFile(name, raw, 0600); err != nil {
			t.Fatal(err)
		}
		when := time.Now().AddDate(0, 0, -i).Truncate(2 * time.Second)
		_ = os.Chtimes(name, when, when)
	}
	before := flTreeOf(t, root)
	sums := func() map[[32]byte]int {
		t.Helper()
		out := map[[32]byte]int{}
		for _, place := range []string{root, dest} {
			if _, err := os.Stat(place); err != nil {
				continue
			}
			err := filepath.Walk(place, func(path string, i os.FileInfo, err error) error {
				if err != nil || i.IsDir() || strings.HasSuffix(path, flPartial) {
					return err
				}
				raw, err := os.ReadFile(path)
				out[sha256.Sum256(raw)]++
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	want := sums()
	if len(want) != files {
		t.Fatal(len(want))
	}
	whole := func(what string) {
		t.Helper()
		have := sums()
		for sum := range want {
			if have[sum] == 0 {
				t.Fatalf("%s: a file is lost", what)
			}
		}
	}
	for _, do := range []string{"move", "rename"} {
		ended, twice := 0, 0
		for round := 0; round < 8; round++ {
			folder := t.TempDir()
			// lines counts what the program noted; it is ended a random
			// moment after a random line.
			lines := func() int {
				n := 0
				all, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
				for _, a := range all {
					raw, _ := os.ReadFile(a)
					n += bytes.Count(raw, []byte("\n"))
				}
				return n
			}
			end := func(do string) bool {
				t.Helper()
				c := exec.Command(os.Args[0], "-test.run", "^TestMoveFilesEndedChild$")
				c.Env = append(os.Environ(), "DRIVE_TOOLKIT_CHILD="+do, "DRIVE_TOOLKIT_CHILD_ROOT="+root, "DRIVE_TOOLKIT_CHILD_DEST="+dest, "DRIVE_TOOLKIT_CHILD_NOTES="+folder)
				var out bytes.Buffer
				c.Stdout, c.Stderr = &out, &out
				most := files * 4 / 5
				if do == "undo" {
					most = lines()/2 + 1
				}
				at := lines() + 1 + random.Intn(most)
				if err := c.Start(); err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() { done <- c.Wait() }()
				for {
					select {
					case err := <-done:
						if err != nil {
							t.Fatalf("%s: %v %s", do, err, out.String())
						}
						return false
					default:
					}
					if lines() >= at {
						time.Sleep(time.Duration(random.Intn(12000)) * time.Microsecond)
						_ = c.Process.Kill()
						<-done
						return true
					}
				}
			}
			what := do + " " + strconv.Itoa(round)
			if end(do) {
				ended++
			}
			whole(what)
			if round%2 == 1 {
				if end("undo") {
					twice++
				}
				whole(what + ", undo ended")
			}
			if journal, _, _ := flLast(folder); journal != "" {
				j := &flJob{}
				ctx, _ := j.begin(flStatus{Undoing: true})
				j.finish(ctx, j.undo(ctx, flWindows{}, journal))
				if st := j.status(); !st.Done || len(st.Failed) != 0 {
					t.Fatalf("%s: %+v", what, st)
				}
			}
			flEqual(t, what, before, flTreeOf(t, root))
			if left, err := os.ReadDir(dest); err != nil || len(left) != 0 {
				t.Fatalf("%s: left behind: %v %v", what, left, err)
			}
		}
		if ended < 6 || twice < 2 {
			t.Errorf("%s: ended only %d and %d times", do, ended, twice)
		}
		t.Logf("%s of %d files: ended %d times on the way and %d times while undoing; nothing lost, all put back", do, files, ended, twice)
	}
}
