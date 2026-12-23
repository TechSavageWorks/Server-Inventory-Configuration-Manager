package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAJournalGrowsWithinItsLimits(t *testing.T) {
	for size, want := range map[int64]int64{0: 0, 8 << 20: 128 << 20, 32 << 20: 128 << 20, 64 << 20: 256 << 20, 512 << 20: 1 << 30, 1 << 30: 0, 4 << 30: 0} {
		if got := journalWant(size); got != want {
			t.Fatalf("%d: %d, want %d", size, got, want)
		}
	}
}

// Rule 425: the text says whether a larger journal helps at once, only after
// the next restart, or was made already.
func TestAShortJournalSaysWhatHelps(t *testing.T) {
	const mb = 1 << 20
	now := replShortJournalOf([]string{`C:\Mount\`, `C:\`}, "disk", 32*mb, 32*mb, false)
	if now.Drive != "C" || now.Want != 128*mb || !strings.Contains(now.Text, "for C: on the old server (its change journal, 32 MB)") || strings.Contains(now.Text, "restart") {
		t.Fatalf("%+v", now)
	}
	later := replShortJournalOf([]string{`C:\`}, "disk", 32*mb, 30*mb, true)
	if later.Want != 128*mb || !strings.Contains(later.Text, "next restart on") {
		t.Fatalf("%+v", later)
	}
	grown := replShortJournalOf([]string{`C:\`}, "disk", 128*mb, 34*mb, true)
	if grown.Want != 0 || !strings.Contains(grown.Text, "no restart is needed for the cutover") {
		t.Fatalf("%+v", grown)
	}
	if mounted := replShortJournalOf([]string{`C:\Data\`}, `C:\Data\`, 32*mb, 32*mb, false); mounted.Drive != "" {
		t.Fatalf("no letter, no button: %+v", mounted)
	}
}

func TestAPressAsksForTheSizeTheJobSaw(t *testing.T) {
	status := replJobStatus{ShortJournals: []replShortJournal{{Drive: "C", Size: 32 << 20, Want: 128 << 20}}}
	plan := &vsPlan{Pairs: []vsPair{{Letter: "D", JournalShort: 64 << 20}, {Letter: "E"}}}
	if c, d, e := journalShortWant(status, plan, "C"), journalShortWant(status, plan, "D"), journalShortWant(status, nil, "E"); c != 128<<20 || d != 256<<20 || e != 0 {
		t.Fatal(c, d, e)
	}
}

// The log says why a cutover compares a drive whole first.
func TestTheLogSaysWhyADriveIsComparedFirst(t *testing.T) {
	mark := vsCursor{ID: "00000001-0000000000000002", Next: 9, Scope: "s"}
	p := vsPair{Letter: "D", Dest: `D:\`, FileSystem: "NTFS", State: "done", LastOK: time.Now(), Failed: 2}
	if why := vsCompareFirstWhy(p, mark, true); !vsCompareFirst(p, mark, true) || !strings.Contains(why, "2 files could not be copied") {
		t.Fatal(why)
	}
	p.FinalFrom = vsCursor{ID: "00000001-0000000000000001", Next: 5, Scope: "s"}
	if why := vsCompareFirstWhy(p, mark, true); !vsCompareFirst(p, mark, true) || !strings.Contains(why, "not the one of the last") {
		t.Fatal(why)
	}
	p.FinalFrom = mark
	if vsCompareFirst(p, mark, true) {
		t.Fatal("nothing to compare first")
	}
}

// Rule 425: the old server's log names who pressed, both sizes, or why not.
func TestTheAgentLogsWhoMadeAJournalLarger(t *testing.T) {
	agent, err := newReplAgent(t.TempDir(), &replFakePlatform{})
	if err != nil {
		t.Fatal(err)
	}
	job := &replJob{spec: replJobSpec{ID: "job-one", Name: "one"}}
	agent.jobs[job.spec.ID] = job
	agent.noteConsole("c1", "ADMIN-PC")
	ctx := agent.withRequestNote(context.Background(), "c1")
	replNoteRequest(ctx, journalGrowText("c", 32<<20, 128<<20, nil))
	replNoteRequest(ctx, journalGrowText("C", 128<<20, 128<<20, nil))
	replNoteRequest(ctx, journalGrowText("C", 0, 0, errors.New("C: has 1 GB free.")))
	replNoteRequest(ctx, journalOnText("D", nil))
	replNoteRequest(context.Background(), "nobody")
	want := []string{
		"ADMIN-PC made the change journal of C: larger, from 32 MB to 128 MB.",
		"ADMIN-PC asked to make the change journal of C: larger. It already holds up to 128 MB, so nothing changed.",
		"ADMIN-PC asked to make the change journal of C: larger. It was not: C: has 1 GB free.",
		"ADMIN-PC turned on the change journal of D:.",
	}
	if len(job.logs) != len(want) {
		t.Fatal(job.logs)
	}
	for i := range want {
		if !strings.HasSuffix(job.logs[i], want[i]) {
			t.Fatal(job.logs[i])
		}
	}
}

// Rule 436: the agent makes a small journal larger by itself, never smaller,
// and leaves a drive alone that is short of space.
func TestASmallJournalGrowsByItself(t *testing.T) {
	const mb, gb = int64(1) << 20, int64(1) << 30
	for _, c := range []struct{ size, total, want int64 }{
		{32 * mb, 100 * gb, 512 * mb},
		{32 * mb, 40 * gb, 408 * mb}, // a hundredth of the drive
		{32 * mb, gb / 2, 0},         // a boot partition
		{512 * mb, 100 * gb, 0},
		{2 * gb, 100 * gb, 0},
		{0, 100 * gb, 0}, // no journal
	} {
		if got := journalAutoWant(c.size, c.total); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
	if full := journalAutoRoom("C:", 480*mb, 11*gb, 100*gb); full != "" {
		t.Error(full)
	}
	if full := journalAutoRoom("C:", 480*mb, 10*gb, 100*gb); !strings.Contains(full, "C: has only") {
		t.Error(full)
	}
	if full := journalAutoRoom("D:", 480*mb, 21*gb, 4000*gb); full != "" {
		t.Error(full)
	}
	if text := journalAutoText("C:", 32*mb, 512*mb, nil); !strings.Contains(text, "from 32 MB to 512 MB") {
		t.Error(text)
	}

	ctx := context.Background()
	for _, c := range []struct {
		ctx  context.Context
		want bool
	}{
		{ctx, false},
		{replWithJournal(ctx, false), false},
		{replWithJournal(ctx, true), true},
		{replWithJournal(replWithRead(ctx, false, true), true), true},
		{replWithJournal(replWithRead(ctx, true, false), true), false}, // the services wait
	} {
		if replMayGrowJournals(c.ctx) != c.want {
			t.Errorf("%+v", c)
		}
	}

	short := replShortJournalOf([]string{`C:\`}, "", 32*mb, 32*mb, false)
	if !short.now || replShortJournalOf([]string{`C:\`}, "", 32*mb, 32*mb, true).now {
		t.Error("only a journal that was too short for the round helps at once")
	}
	if short.grown(128 * mb); short.Want != 0 || short.Size != 128*mb || !strings.Contains(short.Text, "made it larger, from 32 MB to 128 MB") {
		t.Errorf("%+v", short)
	}
	if kept := replSettingsNotKept(replJobSpec{KeepJournalSize: true}, replJobSpec{}); len(kept) != 1 {
		t.Error(kept)
	}
}
