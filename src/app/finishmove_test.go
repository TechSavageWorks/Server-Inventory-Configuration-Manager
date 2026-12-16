package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fmBootFake struct {
	found   []string
	deleted []string
	err     error
}

func (f *fmBootFake) Find(string) ([]string, error) { return f.found, f.err }
func (f *fmBootFake) Delete(e string) error {
	f.deleted = append(f.deleted, e)
	return nil
}

const fmTestBefore = "Before move 2026-12-16 1404"

// fmTestRoot is a moved server's C: after a files swap: its running
// Windows, the computer's own old Windows, the swap's recovery files and
// records.
func fmTestRoot(t *testing.T, phase string) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`Windows/System32/config/SYSTEM`, "moved")
	write(fmTestBefore+`/Windows/System32/config/SYSTEM`, "own")
	write(fmTestBefore+`/Program Files/App/app.exe`, "x")
	write(fmTestBefore+`/Users/a/readonly.txt`, "x")
	_ = os.Chmod(filepath.Join(root, fmTestBefore, "Users", "a", "readonly.txt"), 0o400)
	write(`SIMMSwap/swap.wim`, "wim")
	write(`SIMMSwap/boot.sdi`, "sdi")
	write(vsStageFolderName+`/swap-done.json`, `{}`)
	write(vsStageFolderName+`/swap-result.json`, `{}`)
	write(vsStageFolderName+`/swap.log`, "log")
	if err := os.MkdirAll(filepath.Join(root, vsStageFolderName, "C"), 0o700); err != nil {
		t.Fatal(err)
	}
	j := swapJournal{Marker: "a1b2c3d4e5f60718a1b2c3d4e5f60718", Before: fmTestBefore, Stage: "C", Phase: phase}
	if !sfMarkerPattern.MatchString(j.Marker) {
		t.Fatal("test marker no longer matches sfMarkerPattern")
	}
	if err := swapWriteJSON(filepath.Join(root, vsStageFolderName, "swap-journal.json"), j); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestFinishTheMoveRemovesTheWayBack(t *testing.T) {
	root := fmTestRoot(t, "done")
	boot := &fmBootFake{found: []string{"{11111111-2222-3333-4444-555555555555}"}}
	var log []string
	rows, result := fmFinish(root, boot, func(s string) { log = append(log, s) })
	if result != "pass" {
		t.Fatalf("result %s rows %+v", result, rows)
	}
	for _, gone := range []string{fmTestBefore, "SIMMSwap", vsStageFolderName} {
		if fmExists(filepath.Join(root, gone)) {
			t.Fatalf("%s is still there", gone)
		}
	}
	if !fmExists(filepath.Join(root, "Windows", "System32", "config", "SYSTEM")) {
		t.Fatal("the running Windows must stay")
	}
	if len(boot.deleted) != 1 || boot.deleted[0] != boot.found[0] {
		t.Fatalf("boot entries deleted %v", boot.deleted)
	}
	if len(rows) != 4 || !strings.Contains(strings.Join(log, "\n"), "The move is finished") {
		t.Fatalf("rows %+v log %v", rows, log)
	}
	// Running again finds nothing to finish and changes nothing.
	if _, again := fmFinish(root, boot, nil); again != "fail" {
		t.Fatalf("second run %s", again)
	}
}

func TestFinishTheMoveRefusesWithoutAChange(t *testing.T) {
	for name, setup := range map[string]func(root string){
		"undone": func(root string) {
			_ = swapWriteJSON(filepath.Join(root, vsStageFolderName, "swap-journal.json"), swapJournal{Marker: "a1b2c3d4e5f60718a1b2c3d4e5f60718", Before: fmTestBefore, Phase: "undone"})
		},
		"switch back waiting": func(root string) {
			_ = os.WriteFile(filepath.Join(root, vsStageFolderName, "undo.json"), []byte(`{}`), 0o600)
		},
		"no running Windows": func(root string) {
			_ = os.RemoveAll(filepath.Join(root, "Windows"))
		},
		"odd before folder": func(root string) {
			_ = swapWriteJSON(filepath.Join(root, vsStageFolderName, "swap-journal.json"), swapJournal{Marker: "a1b2c3d4e5f60718a1b2c3d4e5f60718", Before: `..\Windows`, Phase: "done"})
		},
	} {
		root := fmTestRoot(t, "done")
		setup(root)
		boot := &fmBootFake{found: []string{"{11111111-2222-3333-4444-555555555555}"}}
		rows, result := fmFinish(root, boot, nil)
		if result != "fail" || len(rows) != 1 || len(boot.deleted) != 0 {
			t.Fatalf("%s: %s %+v deleted %v", name, result, rows, boot.deleted)
		}
		if !fmExists(filepath.Join(root, "SIMMSwap", "swap.wim")) {
			t.Fatalf("%s: something was removed", name)
		}
	}
	if _, result := fmFinish(t.TempDir(), nil, nil); result != "fail" {
		t.Fatal("a computer that was not swapped has nothing to finish")
	}
}

func TestFinishTheMoveKeepsWhatItDidNotMakeAndCarriesOn(t *testing.T) {
	root := fmTestRoot(t, "done")
	keep := filepath.Join(root, vsStageFolderName, "D", "data.mdf")
	_ = os.MkdirAll(filepath.Dir(keep), 0o700)
	_ = os.WriteFile(keep, []byte("x"), 0o600)
	stuck := filepath.Join(root, fmTestBefore, "Program Files", "App", "app.exe")
	old := fmRemove
	fmRemove = func(p string) error {
		if p == stuck {
			return errors.New("in use")
		}
		return old(p)
	}
	rows, result := fmFinish(root, &fmBootFake{}, nil)
	fmRemove = old
	if result != "review" || !fmExists(stuck) {
		t.Fatalf("result %s rows %+v", result, rows)
	}
	if _, why := swapUndoReady(root); !strings.Contains(why, "finished") {
		t.Fatalf("after a part finish the swap must not be undone: %q", why)
	}
	if !fmExists(filepath.Join(root, vsStageFolderName, "swap-journal.json")) {
		t.Fatal("the journal stays so the finish can run again")
	}
	rows, result = fmFinish(root, &fmBootFake{}, nil)
	if result != "review" || fmExists(stuck) || !fmExists(keep) {
		t.Fatalf("second run %s %+v", result, rows)
	}
	last := rows[len(rows)-1]
	if last.Name != "Moved server folder" || !strings.Contains(last.Evidence, "data.mdf") {
		t.Fatalf("the kept file must be named: %+v", last)
	}
}

func TestFinishTheMoveByItself(t *testing.T) {
	cut := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	f := fmSetAfter(nil, 7, cut, cut)
	if !f.DueAt.Equal(cut.Add(7 * 24 * time.Hour)) {
		t.Fatalf("due %v", f.DueAt)
	}
	if due, why := fmDue(f, cut.Add(time.Hour), nil); due || !strings.Contains(why, "Finishes by itself") {
		t.Fatalf("early: %v %q", due, why)
	}
	later := cut.Add(8 * 24 * time.Hour)
	if due, why := fmDue(f, later, nil); due || !strings.Contains(why, "Waiting") {
		t.Fatalf("no checks: %v %q", due, why)
	}
	if due, why := fmDue(f, later, &mfHealth{Result: "warn"}); due || !strings.Contains(why, "warn") {
		t.Fatalf("warn: %v %q", due, why)
	}
	if due, _ := fmDue(f, later, &mfHealth{Result: "pass"}); !due {
		t.Fatal("due once the checks pass")
	}
	ran := *f
	ran.FinishedAt, ran.Result = later, "review"
	if due, why := fmDue(&ran, later.Add(time.Hour), &mfHealth{Result: "pass"}); due || !strings.Contains(why, "does not run again") {
		t.Fatalf("never retried by itself: %v %q", due, why)
	}
	if due, _ := fmDue(fmSetAfter(f, 0, cut, cut), later, &mfHealth{Result: "pass"}); due {
		t.Fatal("off is off")
	}
	if d, ok, err := fmParseAfter("finish-move-after:7"); !ok || err != nil || d != 7 {
		t.Fatal(d, ok, err)
	}
	if _, ok, err := fmParseAfter("finish-move-after:400"); !ok || err == nil {
		t.Fatal("too many days")
	}
	if why := fmConsoleRefusal("finish", false, 0, lmState{Answering: true, Moved: true, JobState: replStateCutDone}); !strings.Contains(why, "Tick") {
		t.Fatal(why)
	}
	if why := fmConsoleRefusal("finish", true, 0, lmState{Answering: true, JobState: replStateCutDone}); !strings.Contains(why, "not the moved server") {
		t.Fatal(why)
	}
	if why := fmConsoleRefusal("finish", true, 0, lmState{Answering: true, Moved: true, JobState: replStateCutDone}); why != "" {
		t.Fatal(why)
	}
}

type fmFinisherFake struct {
	*replFakePlatform
	ran chan struct{}
}

func (f *fmFinisherFake) FinishMove(log func(string)) ([]fmRow, string) {
	log("Removed the way back.")
	defer close(f.ran)
	return []fmRow{{Name: "Old Windows of this computer", Result: "pass", Evidence: "Removed."}}, "pass"
}

func TestOnlyTheMovedServerFinishesTheMove(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	if err := agent.Action(id, fmActFinish); err == nil || !strings.Contains(err.Error(), "not the moved server") {
		t.Fatalf("an unmarked agent must refuse: %v", err)
	}
	agent.mu.Lock()
	agent.jobs[id].status.State = replStateCutDone
	agent.jobs[id].status.CutoverAt = time.Now().Add(-8 * 24 * time.Hour)
	agent.saveLocked()
	agent.mu.Unlock()
	if err := os.WriteFile(filepath.Join(agent.dir, "moved-server.json"), []byte(`{"jobs":["`+id+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &fmFinisherFake{replFakePlatform: platform, ran: make(chan struct{})}
	moved, err := newReplAgent(agent.dir, fake)
	if err != nil {
		t.Fatal(err)
	}
	if moved.jobs[id].status.State != replStateCutDone {
		t.Fatalf("the moved server's agent did not keep the cut-over state: %s", moved.jobs[id].status.State)
	}
	if err := moved.Action(id, "finish-move-after:7"); err != nil {
		t.Fatal(err)
	}
	if f := moved.jobs[id].status.MoveFinish; f == nil || f.AfterDays != 7 || f.DueAt.IsZero() {
		t.Fatalf("setting %+v", f)
	}
	oldHealth := fmMoveHealth
	fmMoveHealth = func() *mfHealth { return &mfHealth{Result: "pass"} }
	defer func() { fmMoveHealth = oldHealth }()
	moved.Tick()
	select {
	case <-fake.ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the due finish did not run")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		moved.mu.Lock()
		f := moved.jobs[id].status.MoveFinish
		msg := moved.jobs[id].status.Message
		moved.mu.Unlock()
		if f != nil && !f.Running && f.Result == "pass" {
			if f.By != "timer" || !strings.Contains(msg, "Move finished") {
				t.Fatalf("finish %+v message %q", f, msg)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("finish status %+v", f)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := moved.Action(id, fmActFinish); err == nil || !strings.Contains(err.Error(), "already finished") {
		t.Fatalf("a finished move must not run again: %v", err)
	}
}
