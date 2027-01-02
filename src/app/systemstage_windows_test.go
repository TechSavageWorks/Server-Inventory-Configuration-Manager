//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWindowsStageReattachesDetachedCopyWithoutRewritingIt(t *testing.T) {
	system := t.TempDir()
	stage := vsStagePath(system, "C")
	original := filepath.Join(stage, "Program Files", "Test", "part.bin")
	write := func(path string, length int) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Repeat("a", length)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const copied = 512 * 1024
	write(original, copied)
	write(filepath.Join(system, "other.bin"), copied)
	write(filepath.Join(stage, "Windows", "Temp", "cache.bin"), copied)
	write(filepath.Join(stage, "System Volume Information", "excluded"), copied)
	write(filepath.Join(stage, "PageFile.SYS"), copied)
	write(filepath.Join(stage, "Windows", "MEMORY.DMP"), copied)
	write(filepath.Join(stage, "Data", "$Recycle.Bin", "ignored.bin"), copied)
	if err := os.Link(original, filepath.Join(stage, "other-name.bin")); err != nil {
		t.Fatal(err)
	}
	other := vsPair{Letter: "D", Dest: `D:\`, State: "running", DestUsed: 12 * vsGiB}
	now := time.Now().UTC()
	plan := &vsPlan{Source: "SOURCE", Job: "job1", Agent: "agent", Every: 15, SystemMethod: "vhdx", Pairs: []vsPair{
		{System: true, Letter: "C", LastPass: now, LastOK: now, SyncedBytes: 2 * copied, DestUsed: 3 * copied, Full: true, SnapFiles: []string{"open.dat"}}, other,
	}}
	f := vsSystemFacts{Used: 12 * vsGiB, Shadow: 2 * vsGiB, WinRE: true}
	if err := vsInspectSystemStage(context.Background(), plan, system, &f); err != nil {
		t.Fatal(err)
	}
	if f.Staged != copied {
		t.Fatalf("credited %d, expected one ordinary file of %d bytes", f.Staged, copied)
	}
	f.Total, f.Free = 100*vsGiB, vsSystemNeed(f.Used-f.Shadow)-copied
	if msg := vsSetSystemMethod(plan, "files", system, f); msg != nil {
		t.Fatalf("refused existing copy: %+v", msg)
	}
	p := vsSystemPair(plan)
	if p.Dest != stage || p.StageID == "" || p.Base != f.Total-f.Free-copied || p.DestUsed != copied || p.SyncedBytes != 2*copied ||
		p.State != "waiting" || !p.StagePending || p.Full || p.FinalOK || !p.LastOK.Equal(now) || len(p.SnapFiles) != 1 || !reflect.DeepEqual(other, plan.Pairs[1]) {
		t.Fatalf("incorrect restored plan: %+v", plan)
	}
	// Reload the actual plan from disk as the receiver would after an
	// update. Never trust an old LastOK until a new comparison finishes.
	a := &application{}
	a.update.appDataRoot = t.TempDir()
	a.volsync.loaded, a.volsync.plan = true, plan
	if err := a.vsSavePlanLocked(); err != nil {
		t.Fatal(err)
	}
	restarted := &application{}
	restarted.update.appDataRoot = a.update.appDataRoot
	plan = restarted.vsPlanCopy()
	if plan == nil || plan.Job != "job1" || !plan.SystemSet || !vsFilesSystem(plan) || len(plan.Pairs) != 2 || plan.Pairs[1].Dest != other.Dest {
		t.Fatalf("lost file job on reload: %+v", plan)
	}
	if q := vsSystemPair(plan); !q.StagePending || q.StageID != p.StageID || q.Dest != stage || q.DestUsed != copied || !q.LastOK.Equal(now) || q.FinalOK {
		t.Fatalf("lost restored stage on reload: %+v", q)
	}
	p = vsSystemPair(plan)
	// Refresh a mapped, healthy copy without losing its cursor.
	p.State = "done"
	p.Journal = vsCursor{ID: "abc", Next: 4, Checked: now, Scope: "scope"}
	if p.canUseJournal("scope", now) {
		t.Fatal("reattachment must compare the original files first")
	}
	p.StagePending = false
	if !p.canUseJournal("scope", now) {
		t.Fatal("clean comparison must allow quick changes")
	}
	before := *p
	if msg := vsSetSystemMethod(plan, "", system, f); msg != nil || !reflect.DeepEqual(before, *p) {
		t.Fatalf("refresh changed the copy: %+v %+v", msg, p)
	}
	if got := readText(t, original); got != strings.Repeat("a", copied) {
		t.Fatal("changed staged contents")
	}
	if err := os.Rename(filepath.Clean(stage), filepath.Join(system, "moved")); err != nil {
		t.Fatal(err)
	}
	// Removed: the person's next choice of files starts the copy again (rule 738).
	gone := *p
	if !vsForgetRemovedStage(&gone, system) || gone.StageID != "" || gone.Dest != "" || gone.SyncedBytes != 0 {
		t.Fatalf("a removed stage is still known: %+v", gone)
	}
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if vsForgetRemovedStage(p, system) {
		t.Fatal("forgot the copy although a folder is there")
	}
	if err := vsInspectSystemStage(context.Background(), plan, system, &f); err == nil {
		t.Fatal("credited a replacement directory")
	}
}

func TestWindowsStageOwnershipAndCancellation(t *testing.T) {
	plan := &vsPlan{Agent: "agent", Job: "job"}
	dir := vsStagePath("C:", "C")
	p := vsPair{System: true, Letter: "C", SyncedBytes: 40, DestUsed: 80}
	if vsStageLimit(plan, &p, dir, "id") != 0 {
		t.Fatal("no saved pass")
	}
	p.LastPass = time.Now()
	if vsStageLimit(plan, &p, dir, "id") != 40 || vsStageLimit(&vsPlan{}, &p, dir, "id") != 0 {
		t.Fatal("detached stage attribution")
	}
	p.SyncedBytes = 0
	if vsStageLimit(plan, &p, dir, "id") != 80 {
		t.Fatal("partial first pass")
	}
	p.Journal.Scope = vsJournalScope(plan, `\\SOURCE\C$\`, vsPair{System: true, Dest: dir}, "id", true)
	if vsStageLimit(plan, &p, dir, "id") != 80 || vsStageLimit(plan, &p, dir, "changed") != 0 {
		t.Fatal("legacy identity")
	}
	plan.Job = "other"
	if vsStageLimit(plan, &p, dir, "id") != 0 {
		t.Fatal("another job")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n, err := vsMeasureStage(ctx, t.TempDir(), 999); n != 0 || err != context.Canceled {
		t.Fatal("ignored cancellation")
	}
}

func TestWindowsStageDoesNotFollowRedirects(t *testing.T) {
	system := t.TempDir()
	stage := vsStagePath(system, "C")
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "data.bin"), make([]byte, 65536), 0600); err != nil {
		t.Fatal(err)
	}
	if err := vsCreateStageLink(filepath.Join(stage, "link"), replSnapLink{Kind: "junction", Target: other, Print: other}); err != nil {
		t.Fatal(err)
	}
	if n, err := vsMeasureStage(context.Background(), stage, 65536); err != nil || n != 0 {
		t.Fatalf("walked outside the stage: %d %v", n, err)
	}
	if _, err := vsStageIdentity(filepath.Join(stage, "link")); err == nil {
		t.Fatal("accepted a redirected staging root")
	}
}

func TestWindowsStageCountsMultipleDirectoryBatchesAndCapsAtHistory(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "Changes – 数据")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte(strings.Repeat("test", 2048))
	const count = 560
	for i := 0; i < count; i++ {
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("staged-ordinary-file-%d.dat", i)), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	total := int64(count * len(data))
	for _, limit := range []int64{total - 23, total + 1} {
		want := total
		if limit < want {
			want = limit
		}
		if got, err := vsMeasureStage(context.Background(), root, limit); err != nil || got != want {
			t.Fatalf("limit %d: %d wanted %d, %v", limit, got, want, err)
		}
	}
}

// Seed one file using Windows, then exercise the real /L comparison on
// separate temporary trees. Nothing is written during that comparison.
func TestWindowsStageComparesOnlyChangesAfterReattachment(t *testing.T) {
	source, system := t.TempDir(), t.TempDir()
	stage := vsStagePath(system, "C")
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-time.Hour).Truncate(time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	run := func(args ...string) vsRobocopySummary {
		t.Helper()
		cmd := exec.CommandContext(ctx, robocopyPath(), args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		out, err := cmd.CombinedOutput()
		if err != nil && (cmd.ProcessState == nil || !vsPassOK(cmd.ProcessState.ExitCode())) {
			t.Fatalf("robocopy failed: %v\n%s", err, out)
		}
		return vsParseSummary(string(out))
	}
	write := func(root, name, data string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	match := strings.Repeat("a", 1<<20)
	write(source, "same.bin", match)
	// Two independently written files with equal last-write times may
	// still have different NTFS change times. Seed an actual copy.
	run(source, filepath.Clean(stage), "same.bin", "/COPY:DAT", "/R:0", "/W:0", "/BYTES")
	write(source, "changed.txt", "changed")
	write(stage, "changed.txt", "old")
	write(source, "new.txt", "new")
	write(source, "pagefile.sys", "excluded")
	plan := &vsPlan{Job: "j", Agent: "a", SystemMethod: "vhdx", Pairs: []vsPair{
		{System: true, Letter: "C", LastPass: when, SyncedBytes: int64(len(match))},
	}}
	f := vsSystemFacts{Used: 30 * vsGiB, Shadow: 10 * vsGiB, WinRE: true}
	if err := vsInspectSystemStage(context.Background(), plan, system, &f); err != nil {
		t.Fatal(err)
	}
	f.Total, f.Free = 80*vsGiB, vsSystemNeed(f.Used-f.Shadow)-int64(len(match))
	if msg := vsSetSystemMethod(plan, "files", system, f); msg != nil {
		t.Fatal(msg)
	}
	p := vsSystemPair(plan)
	if !p.StagePending || p.Dest != stage {
		t.Fatalf("unexpected destination %+v", p)
	}
	args := vsRobocopyArgsFor(source, filepath.Clean(p.Dest), false, false, 1, true)
	if !isAdministrator() {
		// A list-only comparison of our own temporary files needs no
		// backup privilege. CI exercises the production /B flag as well.
		for i, arg := range args {
			if arg == "/B" {
				args = append(args[:i], args[i+1:]...)
				break
			}
		}
	}
	result := run(append(args, "/L")...)
	// Windows can include /XF exclusions in the skipped byte total.
	if !result.Found || result.Files[1] != 2 || result.Bytes[1] != 10 || result.Bytes[2] < int64(len(match)) {
		t.Fatalf("comparison would repeat the original transfer or miss a change: %+v", result)
	}
}
