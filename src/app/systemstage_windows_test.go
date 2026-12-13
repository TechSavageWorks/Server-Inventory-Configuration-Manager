//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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
	// Reload and refresh a mapped, healthy copy without losing its cursor.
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
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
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
