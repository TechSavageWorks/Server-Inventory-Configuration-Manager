//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// namedReader answers from a real drive, like the old server's agent.
type namedReader struct{ *snapFake }

func (namedReader) fileJournal(ctx context.Context, req vsJournalRequest) (vsJournalReply, error) {
	return vsReadChanges(ctx, req)
}
func (namedReader) fileJournalFinal(ctx context.Context, req vsJournalRequest) (vsJournalReply, error) {
	return vsReadFinalChanges(ctx, req), nil
}

// Rule 699, lab finding 399: one new or deleted file on the Windows drive made
// the pass compare the whole drive.
func TestABusyWindowsDriveIsCopiedByName(t *testing.T) {
	_, letter, detach := replTestNTFSDisk(t, 256<<20)
	defer detach()
	drive, root := letter[:1], letter[:2]+`\`
	if err := vsTurnOnJournal(drive); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	put := func(dir, rel, text string) {
		t.Helper()
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{`Windows\keep.txt`, `Windows\gone.txt`, `Windows\changed.txt`, `Windows\held.log`, `Windows\old\a\file.txt`, `Windows\linked.dll`, `root.txt`} {
		put(root, rel, "first")
		put(dest, rel, "first")
	}
	put(dest, `Windows\untouched.txt`, "only a comparison of the drive would remove this")
	source := root
	id, err := vsFileIdentity(source)
	if err != nil {
		t.Fatal(err)
	}
	since := vsReadFinalChanges(context.Background(), vsJournalRequest{Drive: drive}).Cursor
	if since.ID == "" {
		t.Fatal("no journal position")
	}
	put(root, `Windows\new.txt`, "new")
	put(root, `Windows\fresh\deep\new.txt`, "new")
	put(root, `Windows\changed.txt`, "second")
	put(root, `Windows\held.log`, "second")
	put(root, `Windows\linked.dll`, "second")
	for _, err := range []error{
		os.Remove(filepath.Join(root, `Windows\gone.txt`)),
		os.RemoveAll(filepath.Join(root, `Windows\old`)),
		os.Rename(filepath.Join(root, `root.txt`), filepath.Join(root, `renamed.txt`)),
		os.Link(filepath.Join(root, `Windows\linked.dll`), filepath.Join(root, `Windows\second name.dll`)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	name, _ := windows.UTF16PtrFromString(filepath.Join(root, `Windows\held.log`))
	held, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(held)

	a, reader := &application{}, namedReader{&snapFake{root: root}}
	p := vsPair{Letter: drive, Dest: dest, System: true, NoAudit: true}
	// Another drive, or none, at that place: nothing may be removed here.
	if _, err := a.vsCopyNamed(context.Background(), reader, source, id[:9]+"0-0", p, false, since, vsSelection{}); err == nil {
		t.Fatal("copied from a drive that is not the old one")
	}
	if _, err := os.Stat(filepath.Join(dest, `Windows\gone.txt`)); err != nil {
		t.Fatal("a file was removed here although the old drive was not there:", err)
	}
	out, err := a.vsCopyNamed(context.Background(), reader, source, id, p, false, since, vsSelection{})
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{`Windows\keep.txt`: "first", `Windows\new.txt`: "new", `Windows\fresh\deep\new.txt`: "new", `Windows\changed.txt`: "second",
		`Windows\linked.dll`: "second", `Windows\second name.dll`: "second", `renamed.txt`: "first", `Windows\untouched.txt`: "only a comparison of the drive would remove this"} {
		if raw, err := os.ReadFile(filepath.Join(dest, rel)); err != nil || string(raw) != want {
			t.Errorf("%s: %q %v", rel, raw, err)
		}
	}
	for _, rel := range []string{`Windows\gone.txt`, `Windows\old`, `root.txt`} {
		if _, err := os.Lstat(filepath.Join(dest, rel)); !os.IsNotExist(err) {
			t.Errorf("%s is still here: %v", rel, err)
		}
	}
	if len(out.Held) != 1 || !strings.EqualFold(out.Held[0], `Windows\held.log`) {
		t.Errorf("held %q", out.Held)
	}
	if out.Mark.ID != since.ID || out.Mark.Next <= since.Next || out.Files == 0 {
		t.Errorf("%+v", out)
	}
	if reader.opens != 0 {
		t.Error("a second shadow copy was taken")
	}
	// Rule 703: what vanished after the plan is left to the next pass.
	ops := vsFinalOps{Mirror: []string{`Windows\no such folder`}, Files: []vsChange{{`Windows\new.txt`, 1, false}, {`Windows\vanished.txt`, 1, false}, {`Windows\gone folder\x.txt`, 1, false}}}
	res, err := a.vsFinalApply(context.Background(), reader, "", "", source, p, ops, false, &vsFinalRun{quiet: true})
	if err != nil || len(res.gone) != 3 || len(res.held) != 0 {
		t.Errorf("gone %q held %q err %v", res.gone, res.held, err)
	}
	if _, err := a.vsFinalApply(context.Background(), reader, "", "", source, p, ops, false, &vsFinalRun{}); err == nil {
		t.Error("the final copy took a file that is not there for copied")
	}
	// Rule 713: with a shadow copy the final copy removes here what vanished
	// there, and takes a newer shadow copy for a file made after the first.
	put(dest, `Windows\vanished.txt`, "stale")
	put(dest, `Windows\no such folder\x.txt`, "stale")
	put(dest, `Windows\gone.etl`, "stale")
	put(root, `Windows\late.etl`, "late")
	shadow := t.TempDir()
	put(shadow, `Windows\held.log`, "from the newer shadow copy")
	ops.Files = append(ops.Files, vsChange{`Windows\held.log`, 1, false})
	missing := &lateSnap{snapFake: snapFake{root: shadow}, without: `windows\held.log`}
	res, err = a.vsFinalApply(context.Background(), missing, "s0", "", source, p, ops, false, &vsFinalRun{})
	if err != nil || len(res.gone) != 3 || res.snapID != "s1" || len(res.snapped) != 1 {
		t.Errorf("final: gone %q snapped %q id %q err %v", res.gone, res.snapped, res.snapID, err)
	}
	for _, rel := range []string{`Windows\vanished.txt`, `Windows\no such folder`} {
		if vsExists(filepath.Join(dest, rel)) {
			t.Errorf("%s is still here", rel)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(dest, `Windows\held.log`)); string(raw) != "from the newer shadow copy" {
		t.Errorf("held.log: %q", raw)
	}
	// Rule 720: a log written again after its copy is taken once more, and a
	// folder is copied once more. Neither is a reason to compare the drive.
	put(root, `Windows\running.etl`, "written again")
	put(dest, `Windows\running.etl`, "copied")
	put(root, `Windows\same.txt`, "same")
	put(dest, `Windows\same.txt`, "same")
	at := time.Now().Add(-time.Hour)
	for _, dir := range []string{root, dest} {
		if err := os.Chtimes(filepath.Join(dir, `Windows\same.txt`), at, at); err != nil {
			t.Fatal(err)
		}
	}
	put(root, `Windows\logs\a.log`, "a longer one")
	put(dest, `Windows\logs\a.log`, "short")
	verified, _, open, changed, problem := vsFinalVerify(context.Background(), source, p, false, []string{`Windows\running.etl`, `Windows\same.txt`}, nil, []string{`Windows\logs`}, nil)
	if problem != "" || len(open) != 0 || len(changed) != 1 || changed[0] != `Windows\running.etl` || verified != 2 {
		t.Errorf("verified %d open %q changed %q problem %q", verified, open, changed, problem)
	}
	if raw, _ := os.ReadFile(filepath.Join(dest, `Windows\logs\a.log`)); string(raw) != "a longer one" {
		t.Errorf("a.log: %q", raw)
	}
	// A drive that is not the old one, or no drive, removes nothing.
	if err := vsFinalDropGone(source, id+"x", dest, []string{`Windows\gone.etl`}); err == nil || !vsExists(filepath.Join(dest, `Windows\gone.etl`)) {
		t.Error("removed a file although the old drive did not answer")
	}
	if err := vsFinalDropGone(source, id, dest, []string{`Windows\late.etl`}); err == nil {
		t.Error("took a file that is there for deleted")
	}
}

// lateSnap is an agent whose first shadow copy is older than one file.
type lateSnap struct {
	snapFake
	without string
}

func (f *lateSnap) SnapFile(ctx context.Context, id, rel string, hashes []byte, apply func(int64, []byte) error) (int64, time.Time, error) {
	if id == "s0" && strings.EqualFold(rel, f.without) {
		return 0, time.Time{}, errReplSnapGone
	}
	return f.snapFake.SnapFile(ctx, id, rel, hashes, apply)
}
