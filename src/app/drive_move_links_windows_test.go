//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// flWhole tells everything about each file and folder under a place: content,
// marks, dates, who may use it, and where the links in it lead.
func flWhole(t *testing.T, root string, rights bool) map[string]string {
	t.Helper()
	w := flWindows{}
	l, err := w.Look(context.Background(), root, func(string) string { return "" }, func(int) {})
	if err != nil {
		t.Fatal(root, err)
	}
	out := map[string]string{}
	for _, i := range append([]flItem{{Dir: true}}, l.Items...) {
		p := flJoin(root, i.Path)
		if i.Path == "" {
			p = root
		}
		if i.Why == flWhyLink {
			at, err := w.ReadLink(p)
			if err != nil || at == nil {
				t.Fatal(p, at, err)
			}
			out[i.Path] = fmt.Sprint("link ", at.Kind, at.Dir, at.Rel, at.To)
			continue
		}
		text := "folder"
		if !i.Dir {
			raw, err := os.ReadFile(`\\?\` + p)
			if err != nil {
				t.Fatal(err)
			}
			text = fmt.Sprintf("%x", sha256.Sum256(raw))
		}
		name, _ := flLong(p)
		h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, flReadAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			t.Fatal(err)
		}
		var info windows.ByHandleFileInformation
		err = windows.GetFileInformationByHandle(h, &info)
		windows.CloseHandle(h)
		if err != nil {
			t.Fatal(err)
		}
		text += fmt.Sprintf(" marks %x born %d written %d", info.FileAttributes&(windows.FILE_ATTRIBUTE_READONLY|windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM), info.CreationTime.Nanoseconds()/1e9, info.LastWriteTime.Nanoseconds()/1e9)
		if rights {
			r, err := flReadRights(p)
			if err != nil {
				t.Fatal(err)
			}
			owner, _, _ := r.sd.Owner()
			text += " " + r.entries + r.level + owner.String()
			if i.Path != "" {
				text += fmt.Sprint(r.closed)
			}
		}
		out[i.Path] = text
	}
	return out
}

func flTestTrip(t *testing.T, w flWindows, root, dest string) flPlan {
	t.Helper()
	l, err := w.Look(context.Background(), root, func(string) string { return "" }, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	there := (&mvWindows{}).FilesThere(root, dest)
	p, err := flPlanTrip(l, flGuard{Drive: "C"}, flJoin(dest, flBase(root)), there, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// flApart is a drive on which every place counts as another drive, so that
// folders are copied there too.
type flApart struct{ flWindows }

func (flApart) Together(string, string) bool { return false }

func flRunTest(t *testing.T, w flDisk, p flPlan, folder string) flStatus {
	t.Helper()
	j := &flJob{}
	ctx, _ := j.begin(flStatus{})
	j.finish(ctx, j.run(ctx, w, p, folder, time.Now()))
	return j.status()
}

func flUndoTest(t *testing.T, w flDisk, folder string) flStatus {
	t.Helper()
	journal, _, _ := flLast(folder)
	if journal == "" {
		t.Fatal("nothing to undo")
	}
	j := &flJob{}
	ctx, _ := j.begin(flStatus{Undoing: true})
	j.finish(ctx, j.undo(ctx, w, journal))
	return j.status()
}

func flMust(t *testing.T, program string, args ...string) {
	t.Helper()
	if out, err := exec.Command(program, args...).CombinedOutput(); err != nil {
		t.Fatal(program, args, string(out))
	}
}

// flTestHome is a new folder of the test's own in the user's folder: not
// t.TempDir(), which lies in AppData, where few tools go.
func flTestHome(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	own, err := os.MkdirTemp(home, "Drive Toolkit links ")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(own) })
	return spLongName(t, own)
}

// flTestFolder is what a program may have: files of all kinds, with marks,
// rights and links of their own.
func flTestFolder(t *testing.T, root string, rights bool) {
	t.Helper()
	noise := make([]byte, 6*growMiB+77)
	rand.New(rand.NewSource(5)).Read(noise)
	for name, raw := range map[string][]byte{"game.exe": noise, `data\world.pak`: noise[:3*growMiB], `data\deep\empty.txt`: nil, "read only.ini": []byte("a=1"), "hidden.dat": []byte("x"),
		`Größe 日本.txt`: []byte("name"), `closed\secret.txt`: []byte("only some may read this"), strings.Repeat("long folder name ", 9) + `x\` + strings.Repeat("and a long file ", 9) + ".txt": []byte("deep")} {
		p := `\\?\` + filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, `saves\none yet`), 0700); err != nil {
		t.Fatal(err)
	}
	flMust(t, "attrib.exe", "+r", filepath.Join(root, "read only.ini"))
	flMust(t, "attrib.exe", "+h", "+s", filepath.Join(root, "hidden.dat"))
	if rights {
		flMust(t, "icacls.exe", root, "/grant", "*S-1-5-32-545:(OI)(CI)M")
		flMust(t, "icacls.exe", filepath.Join(root, "closed"), "/inheritance:r", "/grant", "*S-1-5-32-544:(OI)(CI)F", "*S-1-5-19:(OI)(CI)RX")
		flMust(t, "icacls.exe", filepath.Join(root, `data\world.pak`), "/deny", "*S-1-5-19:W")
		flMust(t, "icacls.exe", filepath.Join(root, "game.exe"), "/setowner", "*S-1-5-32-544")
		flMust(t, "icacls.exe", filepath.Join(root, "saves"), "/setintegritylevel", "(OI)(CI)L")
	}
	w := flWindows{}
	for at, l := range map[string]*flLink{
		"to data": {Kind: flkFolder, To: filepath.Join(root, "data"), Dir: true},
		"to file": {Kind: flkSymbolic, To: filepath.Join(root, "game.exe")},
		"out":     {Kind: flkSymbolic, To: t.TempDir(), Dir: true},
	} {
		if err := w.Relink(filepath.Join(root, at), nil, l); err != nil {
			t.Fatal(at, err)
		}
	}
	// Odd dates, whole seconds that every drive can keep.
	l, err := w.Look(context.Background(), root, func(string) string { return "" }, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	for i := len(l.Items); i >= 0; i-- {
		p := root
		if i > 0 {
			p = flJoin(root, l.Items[i-1].Path)
			if l.Items[i-1].Why != "" {
				continue
			}
		}
		written := windows.NsecToFiletime(int64(1500000000+2000*i) * 1e9)
		born := windows.NsecToFiletime(int64(1400000000+2000*i) * 1e9)
		if err := flStamp(p, &born, &written); err != nil {
			t.Fatal(p, err)
		}
	}
}

// TestMoveLinksFolderForReal moves a folder of the test's own to another
// place and leaves a link, looks through the link, and moves it back.
func TestMoveLinksFolderForReal(t *testing.T) {
	w := flWindows{}
	own := flTestHome(t)
	places := []string{filepath.Join(own, "New place"), filepath.Join(own, "Copied")}
	for _, letter := range strings.Split(os.Getenv("DRIVE_TOOLKIT_OTHER"), ",") {
		if letter != "" {
			places = append(places, letter+`:\Linked`)
		}
	}
	for n, dest := range places {
		t.Run(dest[:1]+flBase(dest), func(t *testing.T) {
			root := filepath.Join(own, fmt.Sprintf("Program %d", n))
			if err := os.MkdirAll(dest, 0700); err != nil {
				t.Fatal(err)
			}
			there := (&mvWindows{}).FilesThere(root, dest)
			flTestFolder(t, root, true)
			names := []string{"to data", "to file", "out"}
			if there.Plain {
				l, err := w.Look(context.Background(), root, func(string) string { return "" }, func(int) {})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := flPlanTrip(l, flGuard{Drive: "C"}, flJoin(dest, flBase(root)), there, nil); err == nil || !strings.Contains(err.Error(), "cannot keep links") {
					t.Fatal(err)
				}
				for _, name := range names {
					if err := os.Remove(filepath.Join(root, name)); err != nil {
						t.Fatal(err)
					}
				}
				names = nil
				then := windows.NsecToFiletime(1500000000 * 1e9)
				if err := flStamp(root, &then, &then); err != nil {
					t.Fatal(err)
				}
			}
			before := flWhole(t, root, true)
			folder := t.TempDir()
			var disk flDisk = w
			if n == 1 {
				disk = flApart{w}
			}
			test := root + " rights"
			if err := w.MakeDir(test); err != nil {
				t.Fatal(err)
			}
			if err := flSameRights(root, test, true); err != nil {
				a, _ := flReadRights(root)
				b, _ := flReadRights(test)
				t.Fatalf("%v\n%s\n%s\n%s\n%s", err, a.sd, b.sd, a.entries, b.entries)
			}
			_ = os.Remove(test)

			// Nothing moves while a program has a file open.
			held, err := os.Open(filepath.Join(root, "game.exe"))
			if err != nil {
				t.Fatal(err)
			}
			st := flRunTest(t, disk, flTestTrip(t, w, root, dest), folder)
			held.Close()
			if n > 0 && st.Error == "" {
				t.Fatalf("moved under a program that uses it: %+v", st)
			}
			if st.Error == "" { // a rename within a drive may pass
				flUndoTest(t, disk, folder)
			}
			flEqual(t, "with a file open", before, flWhole(t, root, true))

			p := flTestTrip(t, w, root, dest)
			if st := flRunTest(t, disk, p, folder); !st.Done || st.Error != "" {
				t.Fatalf("%+v", st)
			}
			l, err := w.ReadLink(root)
			if err != nil || l == nil || l.Kind != flkFolder || !strings.EqualFold(l.To, p.To) {
				t.Fatalf("no link was left: %+v %v", l, err)
			}
			if raw, err := os.ReadFile(filepath.Join(root, "read only.ini")); err != nil || string(raw) != "a=1" {
				t.Fatal("programs do not find it through the link: ", err)
			}
			after := flWhole(t, p.To, !there.NoRights)
			want := before
			if there.NoRights {
				want = map[string]string{}
				for k, v := range before {
					if want[k] = v; !strings.HasPrefix(v, "link") {
						want[k] = strings.Join(strings.Fields(v)[:7], " ")
					}
				}
			}
			for _, name := range names { // links to within the folder still lead there, through the link
				if after[name] == "" {
					t.Fatal(name + " is missing")
				}
			}
			flEqual(t, "in the new place", want, after)
			for _, left := range []string{root + flAway, p.To + flStage} {
				if w.Exists(left) {
					t.Fatal(left, " is left")
				}
			}

			// The link is found, and leads back.
			found, err := w.Links(context.Background(), own, func(int) {})
			if err != nil || len(found) == 0 {
				t.Fatal(found, err)
			}
			seen := false
			for _, f := range found {
				if f.At == root {
					seen = f.State == flsWorks && f.Why == "" && strings.EqualFold(f.Link.To, p.To)
				}
			}
			if !seen {
				t.Fatalf("%+v", found)
			}
			if st := flUndoTest(t, disk, folder); !st.Done || st.Error != "" {
				t.Fatalf("%+v", st)
			}
			if there.NoRights {
				flEqual(t, "back again", want, func() map[string]string {
					out := flWhole(t, root, false)
					return out
				}())
			} else {
				flEqual(t, "back again", before, flWhole(t, root, true))
			}
			if journal, _, _ := flLast(folder); journal != "" || w.Exists(p.To) {
				t.Fatal("not everything was put back: ", journal)
			}
		})
	}
}

// TestMoveLinksForReal makes, finds, changes and removes links of every kind.
func TestMoveLinksForReal(t *testing.T) {
	w := flWindows{}
	m := &mvWindows{}
	own := flTestHome(t)
	folder := t.TempDir()
	g := flGuard{Drive: "C"}
	for _, dir := range []string{"links", `old\Photos`, `new\Photos`} {
		if err := os.MkdirAll(filepath.Join(own, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range []string{`old\Photos`, `new\Photos`} {
		if err := os.WriteFile(filepath.Join(own, at, "one.txt"), []byte(at), 0600); err != nil {
			t.Fatal(err)
		}
	}
	in := filepath.Join(own, "links")
	photos, one := filepath.Join(own, `old\Photos`), filepath.Join(own, `old\Photos\one.txt`)
	makes := []struct {
		name, to string
		kind     int
	}{{"folder", photos, flkFolder}, {"symbolic", photos, flkSymbolic}, {"file.txt", one, flkSymbolic}, {"second.txt", one, flkHard}, {"shortcut Größe 日本", one, flkShortcut}, {"folder shortcut", photos, flkShortcut}}
	for _, x := range makes {
		at := filepath.Join(in, x.name)
		if x.kind == flkShortcut {
			at += ".lnk"
		}
		p, err := flPlanLink(g, in, x.name, x.to, x.kind, m.LinkSpot(at, x.to))
		if err != nil {
			t.Fatal(x.name, err)
		}
		for round := 0; round < 2; round++ { // made, taken back, made again
			if st := flRunTest(t, w, p, folder); !st.Done || len(st.Failed) != 0 {
				t.Fatalf("%s: %+v", x.name, st)
			}
			if !w.Exists(at) {
				t.Fatal(at, " is not there")
			}
			if round == 0 {
				if st := flUndoTest(t, w, folder); !st.Done || len(st.Failed) != 0 || w.Exists(at) {
					t.Fatalf("%s: %+v", x.name, st)
				}
			}
		}
	}
	read := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(in, name))
		return string(raw)
	}
	for _, name := range []string{`folder\one.txt`, `symbolic\one.txt`, "file.txt", "second.txt"} {
		if read(name) != `old\Photos` {
			t.Fatalf("%s: %q", name, read(name))
		}
	}
	// Windows' own reading of a shortcut.
	target := func(name string) string {
		out, err := exec.Command("powershell.exe", "-NoProfile", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8; $i=(New-Object -ComObject Shell.Application).NameSpace('"+in+"').ParseName('"+name+"'); $i.GetLink.Path").CombinedOutput()
		if err != nil {
			t.Fatal(string(out))
		}
		return strings.TrimSpace(string(out))
	}
	if got := target("shortcut Größe 日本.lnk"); !strings.EqualFold(got, one) {
		t.Fatalf("Windows reads %q", got)
	}
	list := func() map[string]flFound {
		t.Helper()
		found, err := w.Links(context.Background(), own, func(int) {})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]flFound{}
		for _, f := range found {
			out[flBase(f.At)] = f
		}
		return out
	}
	all := list()
	if len(all) != 5 {
		t.Fatalf("%+v", all)
	}
	for name, f := range all {
		if f.State != flsWorks || f.Why != "" || !flInside(f.Link.To, photos) {
			t.Fatalf("%s: %+v", name, f)
		}
	}

	// The folder goes elsewhere: every link is broken and then repaired.
	if err := os.Rename(filepath.Join(own, "old"), filepath.Join(own, "gone")); err != nil {
		t.Fatal(err)
	}
	var found []flFound
	for name, f := range list() {
		if f.State != flsBroken {
			t.Fatalf("%s: %+v", name, f)
		}
		found = append(found, f)
	}
	p, err := flPlanAim(own, found, filepath.Join(own, "old"), filepath.Join(own, "new"), m.PathThere)
	if err != nil || len(p.Steps) != 5 {
		t.Fatalf("%+v %v", p, err)
	}
	if st := flRunTest(t, w, p, folder); !st.Done || len(st.Failed) != 0 {
		t.Fatalf("%+v", st)
	}
	for name, f := range list() {
		if f.State != flsWorks || !flInside(f.Link.To, filepath.Join(own, "new")) {
			t.Fatalf("%s: %+v", name, f)
		}
	}
	for _, name := range []string{`folder\one.txt`, `symbolic\one.txt`, "file.txt"} {
		if read(name) != `new\Photos` {
			t.Fatalf("%s: %q", name, read(name))
		}
	}
	if got := target("shortcut Größe 日本.lnk"); !strings.EqualFold(got, filepath.Join(own, `new\Photos\one.txt`)) {
		t.Fatalf("Windows reads %q", got)
	}
	if st := flUndoTest(t, w, folder); !st.Done || len(st.Failed) != 0 {
		t.Fatalf("%+v", st)
	}
	if err := os.Rename(filepath.Join(own, "gone"), filepath.Join(own, "old")); err != nil {
		t.Fatal(err)
	}

	// Removed: what they point to stays, and so does what is no link anymore.
	found = nil
	for name, f := range list() {
		if f.State != flsWorks || !flInside(f.Link.To, photos) {
			t.Fatalf("%s: %+v", name, f)
		}
		found = append(found, f)
	}
	p = flPlanUnlink(own, found)
	if err := os.Remove(filepath.Join(in, "folder")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(in, "folder", "mine"), 0700); err != nil {
		t.Fatal(err)
	}
	if st := flRunTest(t, w, p, folder); len(st.Failed) != 1 || !strings.Contains(st.Failed[0].Path, "folder") {
		t.Fatalf("%+v", st)
	}
	if left := list(); len(left) != 0 || !w.Exists(filepath.Join(in, `folder\mine`)) {
		t.Fatalf("%+v", left)
	}
	if raw, err := os.ReadFile(one); err != nil || string(raw) != `old\Photos` {
		t.Fatal(string(raw), err)
	}
	if st := flUndoTest(t, w, folder); !st.Done || len(st.Failed) != 0 || len(list()) != 4 {
		t.Fatalf("%+v %+v", st, list())
	}
	// A second name only goes while the file has another one.
	l := &flLink{Kind: flkHard, To: one}
	if err := w.Relink(filepath.Join(in, "second.txt"), l, nil); err != nil || w.Exists(filepath.Join(in, "second.txt")) || !w.Exists(one) {
		t.Fatal(err)
	}
	if err := flUnlink(one, l); err == nil || !w.Exists(one) {
		t.Fatal("the last name was removed")
	}
	// Windows' own links in a user's folder are shown and left alone.
	home, _ := os.UserHomeDir()
	mine, err := w.Links(context.Background(), home, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range mine {
		if strings.EqualFold(flBase(f.At), "Application Data") && f.Why == "" {
			t.Fatalf("%+v", f)
		}
	}
}

// TestMoveLinksEndedForReal ends a second program again and again while it
// moves a folder to another drive or back. The folder must always be whole in
// one of the two places, and Finish must bring order.
func TestMoveLinksEndedForReal(t *testing.T) {
	letters := strings.Split(os.Getenv("DRIVE_TOOLKIT_OTHER"), ",")
	if len(letters) != 2 {
		t.Skip("needs the test's virtual drives")
	}
	w := flWindows{}
	random := rand.New(rand.NewSource(time.Now().UnixNano()))
	own := flTestHome(t)
	root, dest := filepath.Join(own, "Program"), letters[0]+`:\Ended trips`
	flTestFolder(t, root, true)
	for i := 0; i < 120; i++ {
		raw := make([]byte, random.Intn(400000))
		random.Read(raw)
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf(`data\part %03d.bin`, i)), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(dest, 0700); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(dest, "Program")
	before := flWhole(t, root, true)
	folder := t.TempDir()
	child := func(do string, after time.Duration) (ended bool, took time.Duration) {
		t.Helper()
		c := exec.Command(os.Args[0], "-test.run", "^TestMoveFilesEndedChild$")
		c.Env = append(os.Environ(), "DRIVE_TOOLKIT_CHILD="+do, "DRIVE_TOOLKIT_CHILD_ROOT="+root, "DRIVE_TOOLKIT_CHILD_DEST="+dest, "DRIVE_TOOLKIT_CHILD_NOTES="+folder)
		var out bytes.Buffer
		c.Stdout, c.Stderr = &out, &out
		began := time.Now()
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- c.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v %s", do, err, out.String())
			}
			return false, time.Since(began)
		case <-time.After(after):
			_ = c.Process.Kill()
			<-done
			return true, 0
		}
	}
	whole := func(what string) (moved bool) {
		t.Helper()
		l, err := w.ReadLink(root)
		if err != nil {
			t.Fatal(what, err)
		}
		if l != nil {
			flEqual(t, what, before, flWhole(t, to, true))
			return true
		}
		flEqual(t, what, before, flWhole(t, root, true))
		if w.Exists(to) {
			t.Fatal(what, ": it is in both places")
		}
		return false
	}
	order := func(what string) bool {
		t.Helper()
		if journal, head, _ := flLast(folder); journal != "" && head.Phase != flDoneTrip {
			if st := flUndoTest(t, w, folder); !st.Done || st.Error != "" {
				t.Fatalf("%s: %+v", what, st)
			}
		}
		for _, left := range []string{root + flAway, to + flAway, root + flStage, to + flStage} {
			if w.Exists(left) {
				t.Fatal(what, left, " is left")
			}
		}
		return whole(what)
	}
	_, there := child("leave", time.Hour)
	if !order("whole move") {
		t.Fatal("it did not move")
	}
	_, back := child("undo", time.Hour)
	if order("whole undo") {
		t.Fatal("it did not come back")
	}
	phases := map[string]int{}
	note := func() {
		if journal, head, _ := flLast(folder); journal != "" {
			phases[head.Phase]++
		}
	}
	for round := 0; round < 14; round++ {
		what := fmt.Sprint("round ", round)
		child("leave", time.Duration(random.Int63n(int64(there))))
		note()
		if !order(what) {
			child("leave", time.Hour)
			if !order(what + ", moved") {
				t.Fatal("it did not move")
			}
		}
		child("undo", time.Duration(random.Int63n(int64(back))))
		note()
		if order(what + ", undo") {
			if st := flUndoTest(t, w, folder); !st.Done || st.Error != "" || order(what+", back") {
				t.Fatalf("%+v", st)
			}
		}
	}
	t.Logf("the phases it was ended in: %v (a whole move took %v, back %v)", phases, there, back)
}
