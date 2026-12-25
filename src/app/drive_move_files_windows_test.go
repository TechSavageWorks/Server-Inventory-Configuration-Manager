//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// flTreeOf gives each file and folder under a place with its content.
func flTreeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(root, func(path string, i os.FileInfo, err error) error {
		if err != nil || path == root {
			return err
		}
		if out[path[len(root):]] = "/"; !i.IsDir() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[path[len(root):]] = string(raw) + i.ModTime().UTC().Format(time.RFC3339)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func flEqual(t *testing.T, what string, a, b map[string]string) {
	t.Helper()
	var bad []string
	for k, v := range a {
		if w, ok := b[k]; !ok || v != w {
			if bad = append(bad, k); len(w) < 300 {
				t.Logf("%s: %q was %q and is %q", what, k, v, w)
			}
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			bad = append(bad, "new: "+k)
		}
	}
	if sort.Strings(bad); len(bad) > 0 {
		t.Fatalf("%s: %q", what, bad)
	}
}

// TestMoveFilesForReal works on files of its own only: in a new folder,
// and on the test's virtual drives when there are any.
func TestMoveFilesForReal(t *testing.T) {
	w := flWindows{}
	// Not t.TempDir(): that lies in AppData, where no tool goes.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	own, err := os.MkdirTemp(home, "Drive Toolkit test ")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(own)
	places := []string{spLongName(t, own)}
	for _, letter := range strings.Split(os.Getenv("DRIVE_TOOLKIT_OTHER"), ",") {
		if letter != "" {
			places = append(places, letter+`:\`)
		}
	}
	for _, place := range places {
		t.Run(place[:1], func(t *testing.T) {
			from, err := os.MkdirTemp(places[0], "from ")
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(from, "Source")
			noise := make([]byte, 5*growMiB+123)
			rand.New(rand.NewSource(3)).Read(noise)
			write := func(name string, raw []byte, days int) string {
				t.Helper()
				p := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, raw, 0600); err != nil {
					t.Fatal(err)
				}
				when := time.Now().AddDate(0, 0, -days).Truncate(2 * time.Second)
				if err := os.Chtimes(p, when, when); err != nil {
					t.Fatal(err)
				}
				return p
			}
			write(`big.bin`, noise, 10)
			write(`Größe 日本.txt`, []byte("name"), 700)
			write(`sub\deeper\big again.bin`, noise, 3)
			almost := append([]byte{}, noise...)
			almost[len(almost)-1]++
			write(`sub\almost.bin`, almost, 3)
			// Two packed files of one size that differ.
			for i, name := range []string{"packed one.bin", "packed two.bin"} {
				p := write(name, append(bytes.Repeat([]byte{byte('a' + i)}, 3<<20), noise[:growMiB]...), 3)
				if out, err := exec.Command("compact.exe", "/c", "/exe:lzx", p).CombinedOutput(); err != nil {
					t.Fatal(string(out))
				}
				if takes := spPacked(p); takes > 2*growMiB {
					t.Fatalf("%s is not packed: %d", name, takes)
				}
			}
			write(`empty.txt`, nil, 3)
			write(`sub\photo.jpg`, flPhoto("2024:08:15 18:22:01", binary.LittleEndian, false), 3)
			write(`block.bin`, noise[:flBlock], 3)
			write(strings.Repeat("long folder name ", 9)+`x\`+strings.Repeat("and a long file ", 9)+`.txt`, []byte("deep"), 3)
			locked := write(`read only.txt`, []byte("keep the mark"), 3)
			if err := os.Chmod(locked, 0400); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(root, `void\inner`), 0700); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("cmd.exe", "/c", "mklink", "/J", filepath.Join(root, "link"), t.TempDir()).CombinedOutput(); err != nil {
				t.Fatal(string(out))
			}
			defer os.Remove(filepath.Join(root, "link"))
			listed := func() flLook {
				t.Helper()
				l, err := w.Look(context.Background(), root, func(string) string { return "" }, func(int) {})
				if err != nil {
					t.Fatal(err)
				}
				return l
			}
			l := listed()
			links := 0
			for _, i := range l.Items {
				if i.Why != "" {
					links++
				}
			}
			if links != 1 {
				t.Fatalf("%d left alone", links)
			}
			if err := os.Remove(filepath.Join(root, "link")); err != nil {
				t.Fatal(err)
			}
			before := flTreeOf(t, root)
			folder := t.TempDir()
			guard := flGuard{Drive: "C"}
			carry := func(p flPlan, err error) flStatus {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
				j := &flJob{}
				ctx, _ := j.begin(flStatus{Do: p.Do})
				j.finish(ctx, j.run(ctx, w, p, folder, time.Now()))
				st := j.status()
				if !st.Done || len(st.Failed) != 0 || len(p.Steps) == 0 {
					t.Fatalf("%+v", st)
				}
				return st
			}
			back := func(what string) {
				t.Helper()
				journal, _, _ := flLast(folder)
				j := &flJob{}
				ctx, _ := j.begin(flStatus{Undoing: true})
				j.finish(ctx, j.undo(ctx, w, journal))
				if st := j.status(); !st.Done || len(st.Failed) != 0 {
					t.Fatalf("%s: %+v", what, st)
				}
				flEqual(t, "undoing "+what, before, flTreeOf(t, root))
			}

			dest := filepath.Join(place, "Destination")
			if err := os.MkdirAll(dest, 0700); err != nil {
				t.Fatal(err)
			}
			together := w.Together(root, dest)
			if together != strings.EqualFold(place[:1], root[:1]) {
				t.Fatalf("on one drive: %t", together)
			}
			start := time.Now()
			carry(flPlanMove(listed(), guard, dest, flThere{Together: together}, nil, time.Now()))
			t.Logf("moved in %s", time.Since(start))
			if w.Exists(root) {
				t.Error("the old folder is still there")
			}
			flEqual(t, "moving", before, flTreeOf(t, filepath.Join(dest, "Source")))
			if i, err := os.Stat(filepath.Join(dest, "Source", "read only.txt")); err != nil || i.Mode()&0200 != 0 {
				t.Errorf("the read-only mark: %v", err)
			}
			back("moving")

			carry(flPlanSort(listed(), guard, flByMonth))
			back("sorting")
			carry(flPlanRename(listed(), guard, flRule{Changes: []flChange{{Do: flcName, Text: "Ünit"}, {Do: flcNumber, Where: flBehind, Start: 1}}, Deep: true, What: flBoth}, nil, time.Now()))
			back("renaming")
			// Only other letters, folders too, and a photo's own date.
			large := flRule{What: flBoth, Deep: true, Changes: []flChange{{Do: flcCase, Where: flUpper}}}
			carry(flPlanRename(listed(), guard, large, nil, time.Now()))
			if l := listed(); l.Items[0].Path != strings.ToUpper(l.Items[0].Path) && l.Items[0].Dir {
				t.Error(l.Items[0].Path)
			}
			back("other letters")
			dated := flRule{Deep: true, Changes: []flChange{{Do: flcDate, Date: flShot}, {Do: flcDate, Date: flBorn, Form: 3}}}
			look := &flJob{}
			seen, _ := look.begin(flStatus{Looking: true})
			look.finish(seen, look.look(seen, w, flAsk{Root: root, Do: flRename, Taken: dated.wants()}))
			named, err := flPlanRename(*look.status().Look, guard, dated, nil, time.Now())
			if err != nil || len(named.Steps) != 1 || flBase(named.Steps[0].To) != time.Now().Format("2006")+" 2024-08-15 photo.jpg" {
				t.Fatalf("%+v %v", named.Steps, err)
			}
			carry(named, err)
			back("a photo's date")
			carry(flPlanEmpty(listed(), guard))
			if w.Exists(filepath.Join(root, "void")) {
				t.Error("the empty folder is still there")
			}
			back("empty folders")
			j := &flJob{}
			ctx, _ := j.begin(flStatus{Looking: true})
			j.finish(ctx, j.look(ctx, w, flAsk{Root: root, Do: flTwins}))
			if st := j.status(); len(st.Groups) != 1 || len(st.Groups[0].Files) != 2 || st.Bytes != st.OfBytes {
				t.Fatalf("%+v", st)
			} else {
				carry(flPlanTwins(root, st.Groups, flKeepOldest), nil)
			}
			if !w.Exists(filepath.Join(root, flAside, `sub\deeper\big again.bin`)) || !w.Exists(filepath.Join(root, "big.bin")) {
				t.Error("the wrong one was set aside")
			}
			back("duplicates")

			// A file a program holds stays, and nothing is left at the other end.
			if together {
				return
			}
			held, err := os.OpenFile(filepath.Join(root, "big.bin"), os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Across(context.Background(), filepath.Join(root, "big.bin"), filepath.Join(dest, "big.bin"), func(int64) {}); err == nil || !strings.Contains(err.Error(), "using it") {
				t.Errorf("a file in use: %v", err)
			}
			held.Close()
			if err := os.WriteFile(filepath.Join(dest, "taken.bin"), []byte("mine"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := w.Across(context.Background(), filepath.Join(root, "big.bin"), filepath.Join(dest, "taken.bin"), func(int64) {}); err == nil {
				t.Error("a file was replaced")
			}
			// Stopped in the middle of a file.
			ctx2, stop := context.WithCancel(context.Background())
			if err := w.Across(ctx2, filepath.Join(root, "big.bin"), filepath.Join(dest, "big.bin"), func(n int64) {
				if n > 0 {
					stop()
				}
			}); err == nil {
				t.Error("it did not stop")
			}
			stop()
			// Extra data that only NTFS keeps.
			extra := write("extra.txt", []byte("x"), 1)
			if err := os.WriteFile(extra+":more", []byte("second stream"), 0600); err != nil {
				t.Fatal(err)
			}
			_, can := flVolume(dest)
			err = w.Across(context.Background(), extra, filepath.Join(dest, "extra.txt"), func(int64) {})
			if can&flNamedData == 0 {
				if err == nil || !strings.Contains(err.Error(), "extra data") || !w.Exists(extra) {
					t.Errorf("extra data: %v", err)
				}
				_ = os.Remove(extra)
			} else if raw, e := os.ReadFile(filepath.Join(dest, "extra.txt:more")); err != nil || e != nil || !bytes.Equal(raw, []byte("second stream")) {
				t.Errorf("extra data: %v %v", err, e)
			} else {
				_ = os.Remove(filepath.Join(dest, "extra.txt"))
			}
			flEqual(t, "failed moves", before, flTreeOf(t, root))
			left, _ := os.ReadDir(dest)
			for _, e := range left {
				if e.Name() != "taken.bin" {
					t.Errorf("left behind: %s", e.Name())
				}
			}
			var name [windows.MAX_PATH + 1]uint16
			p, _ := windows.UTF16PtrFromString(place)
			_ = windows.GetVolumeInformation(p, nil, 0, nil, nil, nil, &name[0], uint32(len(name)))
			t.Logf("%s passed on %s", place, windows.UTF16ToString(name[:]))
		})
	}
}

// TestMoveFilesSpeedForReal times copying many small files in several ways,
// and reading files whole for the duplicate search.
func TestMoveFilesSpeedForReal(t *testing.T) {
	letters := strings.Split(os.Getenv("DRIVE_TOOLKIT_OTHER"), ",")
	if letters[0] == "" {
		t.Skip("needs the test's virtual drives")
	}
	w, ctx := flWindows{}, context.Background()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	from, err := os.MkdirTemp(home, "Drive Toolkit speed ")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(from)
	const many = 2000
	random, raw := rand.New(rand.NewSource(5)), make([]byte, 40<<10)
	names := make([]string, many)
	for n := range names {
		names[n] = strconv.Itoa(n)
		random.Read(raw)
		if err := os.WriteFile(filepath.Join(from, names[n]), raw[:1+random.Intn(len(raw))], 0600); err != nil {
			t.Fatal(err)
		}
	}
	large := t.TempDir()
	block := make([]byte, 32<<20)
	for n := 0; n < 12; n++ {
		random.Read(block)
		if err := os.WriteFile(filepath.Join(large, strconv.Itoa(n)), block, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, lanes := range []int{1, 4, 1, 4} {
		start := time.Now()
		if err := flAtOnce(ctx, lanes, 12, func(ctx context.Context, n int) error {
			_, err := w.Hash(ctx, filepath.Join(large, strconv.Itoa(n)), 0, func(int64) {})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		t.Logf("TIME 12 files of 32 MB read whole, %d at once: %5d ms", lanes, time.Since(start).Milliseconds())
	}
	want := flTreeOf(t, from)
	for _, way := range []struct {
		lanes int
		more  bool // wait for the drive once, not after each file
	}{{1, false}, {1, true}, {4, true}, {1, false}, {1, true}} {
		to, err := os.MkdirTemp(letters[0]+`:\`, "speed ")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := flAtOnce(ctx, way.lanes, many, func(ctx context.Context, n int) error {
			_, err := w.copy(ctx, filepath.Join(from, names[n]), filepath.Join(to, names[n]), way.more, func(int64) {})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if way.more {
			if !flCanSettle(to) {
				t.Fatal("no journal on an NTFS drive")
			}
			if err := w.Settle(filepath.Join(to, "all")); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("TIME %d small files, %d at once, one wait %-5v: %5d ms (this drive would get %d)", many, way.lanes, way.more, time.Since(start).Milliseconds(), w.Lanes(from, to))
		flEqual(t, "copied", want, flTreeOf(t, to))
		if err := os.RemoveAll(to); err != nil {
			t.Fatal(err)
		}
	}
}
