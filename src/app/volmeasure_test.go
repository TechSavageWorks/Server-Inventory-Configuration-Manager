package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Rule 737: what the files take one by one is counted on the old server, and a
// copy that can't fit says so before the drive is full.
func TestMeasureTreeCountsEveryName(t *testing.T) {
	root := t.TempDir()
	write := func(rel string, n int) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Data/a.bin", 1000)
	write("pagefile.sys", 5000)
	write("$Recycle.Bin/x/old.bin", 7000)
	write("System Volume Information/y", 9000)
	if err := os.Link(filepath.Join(root, "Data", "a.bin"), filepath.Join(root, "Data", "b.bin")); err != nil {
		t.Skip(err)
	}
	if got := vsMeasureTree(root, false, func(vsMeasured) bool { return true }); !got.Done || got.Files != 2 || got.Bytes != 2000 {
		t.Fatalf("%+v", got)
	}
	if got := vsMeasureTree(root, false, func(vsMeasured) bool { return false }); got.Done {
		t.Fatal("a stopped count is not a whole one")
	}
	var m vsMeasurer
	for i := 0; ; i++ {
		got := m.Ask(root, false, time.Now())
		if got.Done && got.Bytes == 2000 {
			break
		}
		if i > 1000 {
			t.Fatalf("%+v", got)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestACopyThatCannotFitSaysSo(t *testing.T) {
	gb := int64(vsGiB)
	// Fault 421: 13.9 GB in use, 24.6 GB as single files, 26.7 GB free.
	p := vsPair{Letter: "C", System: true, UsedBytes: 139 * gb / 10, Measured: 246 * gb / 10}
	why := vsTooLarge(p, 0, 267*gb/10, 60*gb)
	for _, want := range []string{"The files of C: take 24.6 GB", "more than the 13.9 GB in use", "need 29.6 GB", "26.7 GB is free", "copy of the disk", "Sync now"} {
		if !strings.Contains(why, want) {
			t.Errorf("%q is missing in %q", want, why)
		}
	}
	if why := vsTooLarge(p, 10*gb, 20*gb, 60*gb); why != "" {
		t.Errorf("10 GB is there already: %s", why)
	}
	d := vsPair{Letter: "D", UsedBytes: 100 * gb, Measured: 101 * gb}
	if why := vsTooLarge(d, 0, 90*gb, 120*gb); !strings.Contains(why, "Free up or add") || strings.Contains(why, "in use there") {
		t.Error(why)
	}
	if vsTooLarge(d, 0, 110*gb, 120*gb) != "" {
		t.Error("it fits")
	}
	d.SourceBytes = 101 * gb
	if vsTooLarge(d, 0, gb, 120*gb) != "" {
		t.Error("a whole pass knows better")
	}
	now := time.Now()
	for name, c := range map[string]struct {
		p     vsPair
		final bool
		want  bool
	}{
		"first copy":     {vsPair{}, false, true},
		"just counted":   {vsPair{MeasuredAt: now.Add(-time.Minute)}, false, false},
		"counted before": {vsPair{MeasuredAt: now.Add(-2 * time.Hour)}, false, true},
		"had a copy":     {vsPair{LastOK: now}, false, false},
		"listed":         {vsPair{SourceBytes: 5}, false, false},
		"last copy":      {vsPair{}, true, false},
	} {
		if got := vsMeasureWanted(c.p, c.final, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Faults 426 and 427: a drive that waits for room goes on by itself once there
// is some, and the amount to extend it by counts the larger reserve.
func TestADriveGoesOnOnceThereIsRoom(t *testing.T) {
	gb, now := int64(vsGiB), time.Now()
	plan := &vsPlan{Job: "j", Every: 1440, Watch: true}
	p := vsPair{Letter: "D", Dest: `S:\`, State: "waiting", Full: true, LastPass: now.Add(-time.Minute), Measured: 52 * gb / 10, UsedBytes: 9 * gb / 10}
	if vsDue(p, 1440, now) || vsFailedRetryDue(plan, p, now) {
		t.Error("nothing else starts it")
	}
	copied := 38 * gb / 10
	if why := vsRoomWait(p, copied, 8*gb); why == "" || vsRoomDue(plan, p, copied, 8*gb, now) {
		t.Errorf("no room yet: %q", why)
	}
	if !vsRoomDue(plan, p, copied, 24*gb, now) {
		t.Error("extended to 24 GB")
	}
	q := p
	q.Measured = 0
	if vsRoomDue(plan, q, 100*gb-gb*41/10, 100*gb, now) {
		t.Error("just above its reserve: not at once")
	}
	q.LastPass = now.Add(-vsRetryEvery)
	if !vsRoomDue(plan, q, 100*gb-gb*41/10, 100*gb, now) {
		t.Error("after a while it tries")
	}
	q.LastPass = now
	if !vsRoomDue(plan, q, 94*gb, 100*gb, now) {
		t.Error("room was freed")
	}
	for name, change := range map[string]func(*vsPlan, *vsPair){
		"paused":      func(pl *vsPlan, _ *vsPair) { pl.Paused = true },
		"no job":      func(pl *vsPlan, _ *vsPair) { pl.Job = "" },
		"had its end": func(_ *vsPlan, d *vsPair) { d.FinalOK = true },
		"last copy":   func(_ *vsPlan, d *vsPair) { d.LastFinal = true },
		"running":     func(_ *vsPlan, d *vsPair) { d.State = "running" },
		"not full":    func(_ *vsPlan, d *vsPair) { d.Full = false },
	} {
		pl, d := *plan, p
		change(&pl, &d)
		if vsRoomDue(&pl, d, copied, 24*gb, now) {
			t.Error(name)
		}
	}
	// Extending by the named amount is enough, and freeing takes less.
	d := vsPair{Letter: "D", Measured: 52 * gb / 10}
	used, total := 9*gb/10, 3*gb
	short := d.Measured + int64(spaceReserve(uint64(total))) - used - (total - used)
	add := vsAddNeed(d, short, total)
	if add <= short || vsTooLarge(d, used, total+add-used, total+add) != "" || vsTooLarge(d, used, total+add-gb/10-used, total+add-gb/10) == "" {
		t.Errorf("short %d add %d", short, add)
	}
	if why := vsTooLarge(d, used, total-used, total); !strings.Contains(why, "Free up 3.7 GB or extend the drive by ") {
		t.Error(why)
	}
}

// Rules 758 and 759 (fault 439, lab): the text named 1.5 GB, and nothing went
// on with more than that free.
func TestADriveThatWaitsNamesWhatIsReallyNeeded(t *testing.T) {
	mb, gb := int64(vsGiB)/1024, int64(vsGiB)
	plan := &vsPlan{Agent: "a", Job: "j"}
	now := time.Now()
	p := vsPair{Letter: "D", Dest: `S:\`, State: "waiting", Full: true, LastPass: now}
	for _, total := range []int64{2 * gb, 4 * gb, 20 * gb, 400 * gb, 9000 * gb} {
		free := int64(spaceReserve(uint64(total))) - 10*mb
		why := vsRoomWait(p, total-free, total)
		var start, up, add float64
		i := strings.Index(why, "once ")
		if i < 0 {
			t.Fatal(why)
		}
		if _, err := fmt.Sscanf(why[i:], "once %f GB is free. Free up %f GB or extend the drive by %f GB.", &start, &up, &add); err != nil {
			t.Fatal(why, err)
		}
		named := func(v float64) int64 { return int64(v*10+0.5) * gb / 10 }
		if !vsRoomDue(plan, p, total-named(start), total, now) || !vsRoomDue(plan, p, total-free-named(up), total, now) || !vsRoomDue(plan, p, total-free, total+named(add), now) {
			t.Errorf("%d GB: the named amount is not enough: %s", total/gb, why)
		}
		if vsRoomDue(plan, p, total-named(start)+gb/5, total, now) {
			t.Errorf("%d GB: much less is enough: %s", total/gb, why)
		}
	}
	p.Measured = 32 * gb / 10
	if why := vsRoomWait(p, 3*gb, 4*gb); !strings.Contains(why, "almost full") || !strings.Contains(why, "The files of D: take 3.2 GB") || strings.Contains(why, "Sync now") || !strings.HasSuffix(why, "The copy goes on by itself then.") {
		t.Error(why)
	}
	if !vsDiskFull("2027/01/02 12:00:00 ERROR 112 (0x00000070) Copying File") || vsDiskFull("ERROR 5 (0x00000005)") {
		t.Error("error 112")
	}
}

// Fault 438: the count of ten minutes ago answered for a drive whose files had
// changed since.
func TestACountIsNotKeptForLaterFiles(t *testing.T) {
	root := t.TempDir()
	var m vsMeasurer
	count := func(now time.Time) int64 {
		for {
			if got := m.Ask(root, false, now); got.Done {
				return got.Files
			}
			time.Sleep(time.Millisecond)
		}
	}
	if count(time.Now()) != 0 {
		t.Fatal("empty")
	}
	if err := os.WriteFile(filepath.Join(root, "a"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if count(time.Now().Add(20*time.Second)) != 0 {
		t.Fatal("the same console asks a few times for one count")
	}
	later := time.Now().Add(time.Minute)
	m.Ask(root, false, later)
	for i := 0; i < 1000; i++ {
		if m.Ask(root, false, time.Now()).Files == 1 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the old count still answers")
}
