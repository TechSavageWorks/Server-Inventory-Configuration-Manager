package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Rule 306: checks made ahead of the cutover, their reuse, the
// orchestrator's choice and the expected downtime.

func ahBool(b bool) *bool { return &b }

func ahTestPlan(now time.Time) *vsPlan {
	pb := int64(2 << 30)
	return &vsPlan{
		Agent: "agent1", Job: "job1", Source: "SERVER1", Every: 60, SystemMethod: "files",
		Pairs: []vsPair{
			{Letter: "C", Dest: `C:\Moved server\C`, System: true, FileSystem: "NTFS", LastOK: now.Add(-40 * time.Minute), LastPass: now.Add(-40 * time.Minute),
				LastDurationSeconds: 600, PassBytes: &pb, Files: 200000, Dirs: 40000, UsedBytes: 60 << 30,
				FinalFrom: vsCursor{ID: "1-a", Next: 10}, SecSweep: &vsSecSweep{At: now.Add(-3 * time.Hour), Complete: true, Through: vsCursor{ID: "1-a", Next: 5}}},
			{Letter: "E", Dest: `E:\`, FileSystem: "NTFS", LastOK: now.Add(-49 * time.Minute), LastPass: now.Add(-49 * time.Minute),
				LastDurationSeconds: 7200, PassBytes: &pb, Files: 42000000, Dirs: 3000000, UsedBytes: 3 << 40,
				FinalFrom: vsCursor{ID: "2-b", Next: 10}, SecSweep: &vsSecSweep{At: now.Add(-2 * time.Hour), Complete: true, Through: vsCursor{ID: "2-b", Next: 5}}},
		},
	}
}

func TestWinreStorageDriverPresence(t *testing.T) {
	viostor := sfBootStorage{Name: "Red Hat VirtIO SCSI controller", Service: "viostor", File: "viostor.sys", Inf: "oem7.inf", Provider: "Red Hat, Inc.", InStore: true}
	ahci := sfBootStorage{Name: "Standard SATA AHCI Controller", Service: "storahci", File: "storahci.sys", Inf: "mshdc.inf", Inbox: true}
	listed := &sfWinRE{Listed: true, Drivers: []string{"storahci.sys", "stornvme.sys", "vmstorfl.sys"}, Tools: true}

	// The incident: HyperCore's VirtIO controller, a stock Winre.wim.
	v := sfStorageCheck([]sfBootStorage{viostor, ahci}, listed, false)
	if v.Status != rdyFail || len(v.Missing) != 1 || !strings.Contains(v.Detail, "viostor.sys") || !strings.Contains(v.Detail, "could not see the disk") {
		t.Fatalf("missing viostor: %+v", v)
	}
	// Prepare that injects it (the rehearsal hook says so) passes.
	if v := sfStorageCheck([]sfBootStorage{viostor}, listed, true); v.Status != rdyPass || !strings.Contains(v.Detail, "Prepare adds it") {
		t.Fatalf("injected: %+v", v)
	}
	// Injection cannot help a package that is not in the driver store.
	gone := viostor
	gone.InStore = false
	if v := sfStorageCheck([]sfBootStorage{gone}, listed, true); v.Status != rdyFail || !strings.Contains(v.Detail, "not in this computer's driver store") {
		t.Fatalf("not in store: %+v", v)
	}
	// An image that already holds it (in the driver store or drivers folder).
	with := &sfWinRE{Listed: true, Drivers: []string{"VIOSTOR.SYS"}}
	if v := sfStorageCheck([]sfBootStorage{viostor}, with, false); v.Status != rdyPass {
		t.Fatalf("present: %+v", v)
	}
	// The script's own verdict per driver wins over the list.
	explicit := viostor
	explicit.InWinRE = ahBool(true)
	if v := sfStorageCheck([]sfBootStorage{explicit}, listed, false); v.Status != rdyPass {
		t.Fatalf("explicit: %+v", v)
	}
	// Not listed: an inbox driver is assumed present, a third-party one is
	// not confirmed (warn, never pass).
	unlisted := &sfWinRE{Listed: false, Error: "DISM could not list it"}
	if v := sfStorageCheck([]sfBootStorage{ahci}, unlisted, false); v.Status != rdyPass {
		t.Fatalf("inbox unlisted: %+v", v)
	}
	if v := sfStorageCheck([]sfBootStorage{viostor}, unlisted, false); v.Status != rdyWarn || !strings.Contains(v.Detail, "DISM could not list it") {
		t.Fatalf("third-party unlisted: %+v", v)
	}
	if v := sfStorageCheck(nil, nil, false); v.Status != rdyUnknown {
		t.Fatalf("never read: %+v", v)
	}
}

func TestWinreStorageReadinessRow(t *testing.T) {
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	plan := ahTestPlan(now)
	in := rdyInput{Plan: plan, SwapSupported: true, Now: now, SwapCheck: &sfCheck{At: now.Add(-5 * time.Minute), Job: "job1",
		Storage: []sfBootStorage{{Name: "Red Hat VirtIO SCSI controller", Service: "viostor", File: "viostor.sys", Inf: "oem7.inf", InStore: true}},
		WinRE:   &sfWinRE{Listed: true, Drivers: []string{"storahci.sys"}, Winpeshl: true, Tools: true}}}
	c, ok := rdyWinreStorageCheck(in, false)
	if !ok || !c.Required || c.Status != rdyFail || c.Action != "swapcheck" {
		t.Fatalf("row: %+v", c)
	}
	res := rdyEvaluate(in)
	found := false
	for _, ch := range res.Checks {
		if ch.ID == "winre-storage" && ch.Status == rdyFail {
			found = true
		}
	}
	if !found || res.Decision != rdyBlocked {
		t.Fatalf("readiness must block on the missing driver: %s %+v", res.Decision, res.Checks)
	}
	// An older paired target that does not read it: Not needed, not blocked.
	in.SwapRemote = true
	in.SwapCheck = &sfCheck{At: now, Job: "job1"}
	if c, _ := rdyWinreStorageCheck(in, false); c.Status != rdyNA {
		t.Fatalf("old target: %+v", c)
	}
	// Not a files-method plan: no row.
	in.Plan = &vsPlan{Job: "job1"}
	if _, ok := rdyWinreStorageCheck(in, false); ok {
		t.Fatal("a disk-image plan has no WinRE storage row")
	}
}

func TestSwapCheckReuseAtCutover(t *testing.T) {
	now := time.Date(2026, 12, 16, 11, 50, 0, 0, time.Local)
	at := time.Date(2026, 12, 16, 11, 42, 0, 0, time.Local)
	good := &sfCheck{At: at, Job: "job1", Basis: "abc"}
	r := ahSwapReuse(good, "job1", "abc", now)
	if !r.Reused || !r.At.Equal(at) {
		t.Fatalf("valid: %+v", r)
	}
	if got := ahReuseText(r); got != "Windows swap at the restart: checked at 11:42 AM, still valid." {
		t.Fatalf("text: %q", got)
	}
	cases := []struct {
		c     *sfCheck
		basis string
		now   time.Time
		want  string
	}{
		{nil, "abc", now, "never checked"},
		{&sfCheck{At: at, Job: "job2", Basis: "abc"}, "abc", now, "another job"},
		{&sfCheck{At: at, Job: "job1", Basis: "abc", Error: "x"}, "abc", now, "could not run"},
		{&sfCheck{At: at, Job: "job1", Basis: "abc", Blocks: []string{"x"}}, "abc", now, "found a problem"},
		{good, "def", now, "changed since"},
		{good, "", now, "not recorded"},
		{&sfCheck{At: at, Job: "job1"}, "abc", now, "not recorded"},
		{good, "abc", at.Add(13 * time.Hour), "old"},
		{good, "abc", at.Add(-time.Hour), "ahead of this computer's clock"},
	}
	for i, tc := range cases {
		r := ahSwapReuse(tc.c, "job1", tc.basis, tc.now)
		if r.Reused || !strings.Contains(r.Why, tc.want) {
			t.Errorf("case %d: %+v, want %q", i, r, tc.want)
		}
		if txt := ahReuseText(r); !strings.HasPrefix(txt, "Windows swap at the restart: checked again: ") {
			t.Errorf("case %d text: %q", i, txt)
		}
	}
}

func TestPermissionSweepReuseFollowsTheJournalRecord(t *testing.T) {
	now := time.Now()
	p := ahTestPlan(now).Pairs[1]
	if r := ahSweepReuse(p, ""); !r.Reused || r.Label != "Permissions of E:" {
		t.Fatalf("usable: %+v", r)
	}
	q := p
	q.SecSweep = &vsSecSweep{At: now, Complete: false}
	if r := ahSweepReuse(q, ""); r.Reused || !strings.Contains(r.Why, "did not finish") {
		t.Fatalf("incomplete: %+v", r)
	}
	q.SecSweep = &vsSecSweep{At: now, Complete: true, Through: vsCursor{ID: "2-b", Next: 5, Scope: "old"}}
	if r := ahSweepReuse(q, "new"); r.Reused || !strings.Contains(r.Why, "drive mapping changed") {
		t.Fatalf("scope: %+v", r)
	}
}

func TestAheadOrchestratorNeverRunsDuringACutover(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	due := []ahDue{{Kind: ahKindSwap, Due: true}, {Kind: ahKindPerms, Due: true, Letter: []string{"E"}}}
	for name, s := range map[string]ahSched{
		"cutover runs":   {Now: now, CutoverRunning: true},
		"cutting over":   {Now: now, JobState: replStateCutover},
		"cut over":       {Now: now, JobState: replStateCutDone},
		"prepare or chk": {Now: now, Busy: true},
		"another runs":   {Now: now, Job: ahJob{Runs: map[string]ahRun{ahKindRoles: {Started: now.Add(-time.Minute)}}}},
	} {
		for _, pressed := range []bool{false, true} {
			if d, why := ahPick(s, due, pressed); d.Kind != "" || why == "" {
				t.Errorf("%s (pressed %v): picked %q", name, pressed, d.Kind)
			}
		}
	}
}

func TestAheadOrchestratorThrottles(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	due := []ahDue{{Kind: ahKindSwap, Due: true}, {Kind: ahKindRoles, Due: true}, {Kind: ahKindJournal, Due: true, Letter: []string{"E"}}, {Kind: ahKindPerms, Due: true, Letter: []string{"E"}}}
	// Order: swap first.
	if d, _ := ahPick(ahSched{Now: now}, due, false); d.Kind != ahKindSwap {
		t.Fatalf("first: %q", d.Kind)
	}
	// Any check at most every two minutes.
	recent := ahJob{Runs: map[string]ahRun{ahKindSwap: {Started: now.Add(-time.Minute), Finished: now.Add(-30 * time.Second)}}}
	if d, why := ahPick(ahSched{Now: now, Job: recent}, due, false); d.Kind != "" || !strings.Contains(why, "two minutes") {
		t.Fatalf("global gap: %q %q", d.Kind, why)
	}
	// One kind at most every ten minutes: the next kind runs.
	five := ahJob{Runs: map[string]ahRun{ahKindSwap: {Started: now.Add(-5 * time.Minute), Finished: now.Add(-4 * time.Minute)}}}
	if d, _ := ahPick(ahSched{Now: now, Job: five}, due, false); d.Kind != ahKindRoles {
		t.Fatalf("kind gap: %q", d.Kind)
	}
	// Heavy checks wait while a drive copies.
	light := []ahDue{{Kind: ahKindJournal, Due: true}, {Kind: ahKindPerms, Due: true}}
	if d, why := ahPick(ahSched{Now: now, Copying: true}, light, false); d.Kind != "" || why != "a drive copy runs" {
		t.Fatalf("copying: %q %q", d.Kind, why)
	}
	// A press skips the gaps for what has not run since the press...
	pressedJob := ahJob{Pressed: now.Add(-10 * time.Second), Runs: map[string]ahRun{ahKindSwap: {Started: now.Add(-time.Minute), Finished: now.Add(-30 * time.Second)}}}
	if d, _ := ahPick(ahSched{Now: now, Job: pressedJob}, due, true); d.Kind != ahKindSwap {
		t.Fatalf("pressed: %q", d.Kind)
	}
	// ...but never loops on one that already ran since the press.
	after := ahJob{Pressed: now.Add(-time.Minute), Runs: map[string]ahRun{ahKindSwap: {Started: now.Add(-30 * time.Second), Finished: now.Add(-10 * time.Second)}}}
	if d, _ := ahPick(ahSched{Now: now, Job: after}, []ahDue{{Kind: ahKindSwap, Due: true}}, true); d.Kind != "" {
		t.Fatalf("loop: %q", d.Kind)
	}
}

func TestAheadDueDecisions(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	plan := ahTestPlan(now)
	fresh := &sfCheck{At: now.Add(-5 * time.Minute), Job: "job1", Basis: "b"}
	if d := ahDueSwap(plan, fresh, "b", false, now); d.Due {
		t.Fatalf("fresh swap: %+v", d)
	}
	if d := ahDueSwap(plan, fresh, "c", false, now); !d.Due || !strings.Contains(d.Why, "changed") {
		t.Fatalf("basis: %+v", d)
	}
	if d := ahDueSwap(plan, &sfCheck{At: now.Add(-20 * time.Minute), Job: "job1"}, "b", false, now); !d.Due {
		t.Fatalf("old swap: %+v", d)
	}
	if d := ahDueSwap(plan, &sfCheck{At: now.Add(-90 * time.Minute), Job: "job1", Basis: "b"}, "b", true, now); !d.Due {
		t.Fatalf("pressed swap: %+v", d)
	}
	if d := ahDueRoles(now.Add(-time.Minute), false, false, now); d.Due {
		t.Fatalf("fresh roles: %+v", d)
	}
	if d := ahDueRoles(time.Time{}, true, true, now); d.Due {
		t.Fatalf("old agent: %+v", d)
	}
	// Journal: both drives have checkpoints.
	if d := ahDueJournal(plan, ahRun{}, false, now); d.Due {
		t.Fatalf("journal ok: %+v", d)
	}
	plan.Pairs[1].FinalFrom = vsCursor{}
	d := ahDueJournal(plan, ahRun{}, false, now)
	if !d.Due || len(d.Letter) != 1 || d.Letter[0] != "E" {
		t.Fatalf("journal missing: %+v", d)
	}
	if d := ahDueJournal(plan, ahRun{Started: now.Add(-time.Hour)}, false, now); d.Due {
		t.Fatalf("journal retry: %+v", d)
	}
	if d := ahDueJournal(plan, ahRun{Started: now.Add(-time.Hour)}, true, now); !d.Due {
		t.Fatalf("journal pressed: %+v", d)
	}
	// Permissions: the first complete pass (no sweep) and a press after 12 h.
	plan.Pairs[0].SecSweep = nil
	if d := ahDuePerms(plan, false, now); !d.Due || d.Letter[0] != "C" || len(d.Letter) != 1 {
		t.Fatalf("first sweep: %+v", d)
	}
	plan.Pairs[0].SecSweep = &vsSecSweep{At: now.Add(-13 * time.Hour), Complete: true, Through: vsCursor{ID: "1", Next: 1}}
	if d := ahDuePerms(plan, false, now); d.Due {
		t.Fatalf("13 h old, not pressed: %+v", d)
	}
	if d := ahDuePerms(plan, true, now); !d.Due || d.Letter[0] != "C" {
		t.Fatalf("13 h old, pressed: %+v", d)
	}
}

func TestExpectedDowntimeBreakdown(t *testing.T) {
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	plan := ahTestPlan(now)
	d := ahDowntimeOf(ahDowntimeInput{Plan: plan, Now: now, SwapReuse: true, ShutdownSec: 120, PrepareSec: 200, RestartSec: 400, PowerControl: true})
	ids := []string{}
	var sum int64
	for _, s := range d.Steps {
		ids = append(ids, s.ID)
		sum += s.Seconds
	}
	if strings.Join(ids, ",") != "stop,final,verify,shutdown,prepare,restart" {
		t.Fatalf("steps: %v", ids)
	}
	if d.Total != sum || d.Min > d.Total || d.Max <= d.Total {
		t.Fatalf("total %d sum %d range %d-%d", d.Total, sum, d.Min, d.Max)
	}
	// How long the services take to stop is only a guess here (rule 415).
	if d.Confidence != "medium" {
		t.Fatalf("three measured steps: %s", d.Confidence)
	}
	// Journal-based final copy: minutes, not the 2-hour walk of E:.
	final := d.Steps[1]
	if final.Seconds >= 7200 || !strings.Contains(final.Basis, "change journal") {
		t.Fatalf("final: %+v", final)
	}
	// The verify step covers every folder of E: (3 million at 2,000/s).
	if d.Steps[2].Seconds < 1500 || d.Steps[2].Seconds > 3600 || !strings.Contains(d.Steps[2].Basis, "E: permissions of every folder") {
		t.Fatalf("verify: %+v", d.Steps[2])
	}
	if len(d.Flags) != 0 {
		t.Fatalf("no flags expected: %+v", d.Flags)
	}
	if d.Steps[3].Source != "measured" || d.Steps[3].Seconds != 120 {
		t.Fatalf("shutdown: %+v", d.Steps[3])
	}
}

func TestExpectedDowntimeFlagsWhatWouldMakeItLong(t *testing.T) {
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	plan := ahTestPlan(now)
	plan.Pairs[1].FinalFrom = vsCursor{}                       // no checkpoint on E:
	plan.Pairs[0].SecSweep = nil                               // never swept C:
	plan.Pairs[1].SecSweep.At = now.Add(-72 * time.Hour)       // 3 days old on E:
	plan.Pairs[1].SecSweep.Left = []string{`Data\a`, `Data\b`} // differences outstanding
	d := ahDowntimeOf(ahDowntimeInput{Plan: plan, Now: now, DC: true, SwapWhy: "the last check is 2 h old"})
	flags := map[string]ahFlag{}
	for _, f := range d.Flags {
		flags[f.ID] = f
	}
	j, ok := flags["journal-E"]
	if !ok || j.Action != "refreshpass" || j.Label != "Run a refresh pass now" || j.AddsSec <= 0 || !strings.Contains(j.Text, "Journal checkpoint missing on E:") {
		t.Fatalf("journal flag: %+v", j)
	}
	// A journal that is off: a refresh pass would not help, and nothing may
	// promise that the compare runs before the services stop (rule 396).
	plan.Pairs[1].NoJournal = "The volume change journal is not active."
	for _, f := range ahDowntimeOf(ahDowntimeInput{Plan: plan, Now: now}).Flags {
		if f.ID == "journal-E" && (f.Action != "" || f.AddsSec <= 0 || !strings.Contains(f.Text, "while its services are stopped") || !strings.Contains(f.Text, "not active.")) {
			t.Fatalf("no journal: %+v", f)
		}
	}
	// One that is only turned off has its button, also where the plan runs on
	// another computer: the old server's agent does it (rule 402).
	plan.Pairs[1].NoJournal = "change journal unavailable: " + vsJournalOff
	for _, remote := range []bool{false, true} {
		found := false
		for _, f := range ahDowntimeOf(ahDowntimeInput{Plan: plan, Now: now, Remote: remote}).Flags {
			if f.ID == "journal-E" {
				found = f.Action == "journalon" && f.Label == "Turn on the change journal of E:" && strings.Contains(f.Text, "is turned off")
			}
		}
		if !found {
			t.Fatal("no button for a journal that is off, remote:", remote)
		}
	}
	plan.Pairs[1].NoJournal = ""
	// One that is too short has its button too, and does not lengthen the
	// estimate while the last pass left a checkpoint (rule 425).
	was := plan.Pairs[1].FinalFrom
	plan.Pairs[1].FinalFrom, plan.Pairs[1].JournalShort = vsCursor{ID: "00000001-0000000000000002", Next: 5}, 64<<20
	found := false
	for _, f := range ahDowntimeOf(ahDowntimeInput{Plan: plan, Now: now, Remote: true}).Flags {
		if f.ID == "journal-E" {
			found = f.Action == "journalgrow" && f.Severity == "info" && f.AddsSec == 0 && f.Label == "Make the change journal of E: larger" && strings.Contains(f.Text, "change journal, 64 MB)")
		}
	}
	if !found {
		t.Fatal("no button for a journal that is too short")
	}
	plan.Pairs[1].FinalFrom, plan.Pairs[1].JournalShort = was, 0
	if f := flags["perms-C"]; f.Action != "secsweep" || f.AddsSec <= 0 || !strings.Contains(f.Text, "no comparison") {
		t.Fatalf("perms C: %+v", f)
	}
	if f := flags["perms-E"]; f.Action != "secsweep" || !strings.Contains(f.Text, "old") || f.AddsSec <= 0 || !strings.Contains(f.Text, "would be added during the downtime") {
		t.Fatalf("perms E: %+v", f)
	}
	if f := flags["perms-left-E"]; !strings.Contains(f.Text, "2 items") {
		t.Fatalf("left: %+v", f)
	}
	if f := flags["dc-shutdown"]; f.Action != "bmc" || !strings.Contains(f.Text, "iDRAC or iLO") {
		t.Fatalf("dc: %+v", f)
	}
	if f := flags["swap-stale"]; f.Action != "swapcheck" || !strings.Contains(f.Text, "2 h old") {
		t.Fatalf("swap: %+v", f)
	}
	// The DC shutdown default is long, the walk of E: is in the final copy.
	if d.Steps[3].Seconds != ahDCShutdownSec || d.Steps[1].Seconds < 7000 || !d.Steps[1].Long {
		t.Fatalf("steps: %+v", d.Steps)
	}
	// Long flags come before info ones.
	if ahSeverityRank(d.Flags[0].Severity) > ahSeverityRank(d.Flags[len(d.Flags)-1].Severity) {
		t.Fatalf("order: %+v", d.Flags)
	}
	// With a power control recorded, no DC flag; on a paired target the
	// fixes say where to run them.
	d = ahDowntimeOf(ahDowntimeInput{Plan: plan, Now: now, DC: true, PowerControl: true, Remote: true})
	for _, f := range d.Flags {
		if f.ID == "dc-shutdown" {
			t.Fatal("power control known")
		}
		if f.ID == "journal-E" && (f.Action != "" || !strings.Contains(f.Text, "on the target server")) {
			t.Fatalf("remote: %+v", f)
		}
	}
	// A rehearsal measures Prepare.
	d = ahDowntimeOf(ahDowntimeInput{Plan: plan, Now: now, Rehearsal: &lcPrepRehearsal{OK: true, Seconds: 95, At: now}})
	if d.Steps[4].Source != "rehearsal" || d.Steps[4].Seconds != 95 {
		t.Fatalf("rehearsal: %+v", d.Steps[4])
	}
}

func TestReadinessShowsTheAheadViewAndDowntime(t *testing.T) {
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	plan := ahTestPlan(now)
	in := rdyInput{Plan: plan, Now: now, SwapSupported: true,
		SwapCheck: &sfCheck{At: now.Add(-5 * time.Minute), Job: "job1", Basis: "b", Storage: []sfBootStorage{}, WinRE: &sfWinRE{Listed: true, Winpeshl: true, Tools: true}},
		Roles:     &lrInput{Facts: &lrFacts{Checked: now.Add(-time.Hour), DomainDC: true}},
		Ahead:     &ahInput{Basis: "b", Verify: vsVerifyAfter}}
	in.View.Spec.ID = "job1"
	res := rdyEvaluate(in)
	if res.Ahead == nil || len(res.Ahead.Downtime.Steps) != 6 {
		t.Fatalf("ahead: %+v", res.Ahead)
	}
	items := map[string]ahItem{}
	for _, it := range res.Ahead.Items {
		items[it.ID] = it
	}
	if items["swap"].State != "valid" || items["winre-storage"].State != "valid" || items["winpeshl"].State != "valid" || !strings.Contains(items["winpeshl"].Detail, "takes it over") {
		t.Fatalf("swap items: %+v", items)
	}
	if items["rehearsal"].State != "na" || !strings.Contains(items["rehearsal"].Detail, "Not available in this version") {
		t.Fatalf("rehearsal: %+v", items["rehearsal"])
	}
	if items["roles"].State != "valid" || !strings.Contains(items["roles"].Detail, "restored from backup") {
		t.Fatalf("roles: %+v", items["roles"])
	}
	if items["journal-E"].State != "valid" || items["perms-E"].State != "valid" {
		t.Fatalf("drives: %+v", items)
	}
	// The DC with no power control is flagged.
	if len(res.Ahead.Downtime.Flags) == 0 || res.Ahead.Downtime.Flags[0].ID != "dc-shutdown" {
		t.Fatalf("flags: %+v", res.Ahead.Downtime.Flags)
	}
	// A missing WinRE driver is a block flag first.
	in.SwapCheck.Storage = []sfBootStorage{{Name: "Red Hat VirtIO SCSI controller", Service: "viostor", File: "viostor.sys", Inf: "oem7.inf", InStore: true}}
	res = rdyEvaluate(in)
	if res.Ahead.Downtime.Flags[0].ID != "winre-storage" || res.Ahead.Downtime.Flags[0].Severity != "block" {
		t.Fatalf("block flag: %+v", res.Ahead.Downtime.Flags)
	}
	// A cut-over job shows none.
	in.View.Status.State = replStateCutDone
	if rdyEvaluate(in).Ahead != nil {
		t.Fatal("cut over")
	}
	// Without a plan (not a live-target job): none.
	in.View.Status.State = ""
	in.Plan = nil
	if rdyEvaluate(in).Ahead != nil {
		t.Fatal("no plan")
	}
}

func TestPrepareRehearsalHookIsAStub(t *testing.T) {
	if _, err := (lcNoRehearsal{}).prepareRehearsal("job1"); err != errLcNoRehearsal {
		t.Fatalf("stub: %v", err)
	}
}

func TestAheadStoreAndTimelineReuse(t *testing.T) {
	s := &ahStore{path: filepath.Join(t.TempDir(), "Replication", "ahead.json")}
	now := time.Now().UTC()
	s.Update("a", "j", func(j *ahJob) { j.Pressed = now; j.Runs[ahKindSwap] = ahRun{Started: now} })
	got := s.Get("a", "j")
	if !got.Pressed.Equal(now) || !got.Runs[ahKindSwap].Running() {
		t.Fatalf("store: %+v", got)
	}
	s.Update("a", "j", func(j *ahJob) { r := j.Runs[ahKindSwap]; r.Finished = now.Add(time.Second); j.Runs[ahKindSwap] = r })
	if s.Get("a", "j").Runs[ahKindSwap].Running() {
		t.Fatal("finished")
	}
	// The timeline keeps one line per check, the newest decision.
	var st lcStep
	lcAddReuse(&st, ahReuse{Check: "swap", Label: "Windows swap at the restart", Reused: true, At: now})
	lcAddReuse(&st, ahReuse{Check: "permissions:E", Label: "Permissions of E:", Why: "x"})
	lcAddReuse(&st, ahReuse{Check: "swap", Label: "Windows swap at the restart", Why: "changed"})
	if len(st.Reused) != 2 || st.Reused[0].Reused || st.Reused[0].Why != "changed" {
		t.Fatalf("reuse lines: %+v", st.Reused)
	}
}

// Lab, 2026-12-23: 21 minutes were expected where 4.5 were measured twice. The
// job's last cutover ran on its paired target, and nobody asked that target.
func TestTheEstimateUsesWhatTheLastCutoverTook(t *testing.T) {
	now := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
	ended := &lcView{Agent: "agent1", Job: "job1", RolledBack: now.Add(-time.Hour), Steps: []lcStep{
		{ID: "shutdown", State: "done", DurationSeconds: 24.6}, {ID: "prepare", State: "done", DurationSeconds: 41}, {ID: "restart", State: "running", DurationSeconds: 70}}}
	in := &ahInput{}
	ahMeasured(in, ended, "agent1", "other")
	ahMeasured(in, nil, "agent1", "job1")
	if in.ShutdownSec != 0 {
		t.Fatal("another job's times")
	}
	ahMeasured(in, ended, "agent1", "job1")
	if in.ShutdownSec != 25 || in.PrepareSec != 41 || in.RestartSec != 0 {
		t.Fatalf("%+v", in)
	}

	// A quiet drive: 20 MB in 4 seconds is no slower than 5 MB a second, and
	// its own last copy replaces the usual overhead.
	pass := int64(20 << 20)
	p := vsPair{Letter: "D", Dest: `D:\`, FileSystem: "NTFS", State: "done", LastOK: now.Add(-time.Hour), LastPass: now.Add(-time.Hour),
		LastDurationSeconds: 4, PassBytes: &pass, UsedBytes: 8 << 30, FinalFrom: vsCursor{ID: "0a0b0c0d-0000000000000042", Next: 99}}
	est := func() ceFilePass {
		return ceFileDriveFinalPass(mhDriveSummary{}, p, true, mhDriveSync{}, false, 15, p.UsedBytes, 0, 1473, 0, now)
	}
	fp := est()
	if fp.RateBps != float64(5<<20) || fp.CopySec > 20 {
		t.Fatalf("%+v", fp)
	}
	p.FinalRun = &vsFinalRun{Method: "journal", FinishedAt: now, Seconds: 18, BytesDone: 1 << 20}
	if got := est(); got.ScanSec != 18 || got.TotalSec >= fp.TotalSec {
		t.Fatalf("%+v", got)
	}
}

// Lab, 2026-12-23 (rule 415): 3 minutes were expected with high confidence. The
// services were back after 6, and nobody had counted the read of a whole disk.
func TestTheExpectedDowntimeEndsWhenTheServicesAreBack(t *testing.T) {
	now := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
	in := rdyInput{Now: now, Plan: &vsPlan{Source: "OLD01", Every: 15, Job: "job1"}, Ahead: &ahInput{ShutdownSec: 82, PrepareSec: 50, RestartSec: 4}}
	in.View.Spec = replJobSpec{ID: "job1", StopServices: []string{"MSSQLSERVER"}}
	in.View.Status.RecentRounds = []replRoundRecord{
		{Kind: "initial", Status: "ok", DurationSeconds: 900},
		{Kind: "cutover", Status: "ok", DurationSeconds: 200, StopServicesSeconds: 5.1},
		{Kind: "sync", Status: "ok", DurationSeconds: 77.5},
		{Kind: "sync", Status: "failed", DurationSeconds: 3},
	}
	in.View.Status.Notes = []string{"Something else.", replTrackOffNote("C:")}
	start, _, ok := ceAppStages(mhMigration{}, ceContext{AgentJob: &in.View})
	if !ok {
		t.Fatal("no stage for a stopped SQL Server")
	}
	in.Ahead.Apps = &start
	d := ahEvaluate(in, now).Downtime
	got := map[string]ahDowntimeStep{}
	for _, s := range d.Steps {
		got[s.ID] = s
	}
	if got["stop"].Seconds != 6 || got["lastround"].Seconds != 78 || !strings.Contains(got["lastround"].Basis, "tracking cannot be used") {
		t.Fatalf("%+v", d.Steps)
	}
	if got["restart"].Seconds != ceDefaultBootSec || got["restart"].Source != "default" || got["services"].Seconds != ceAppStartHeavySec {
		t.Fatalf("a restart that was only ordered counted as done: %+v", d.Steps)
	}
	if d.Confidence == "high" || d.Total < 330 || d.Max < d.Total {
		t.Fatalf("%+v", d)
	}
	// Rule 433: the window says why, about how long and what helps.
	in.View.Status.Notes = []string{replOpenUnknownNote("C:"), replOpenUnknownNote("System Reserved")}
	in.View.Status.ShortJournals = []replShortJournal{{Drive: "C", Size: 32 << 20, Want: 128 << 20}}
	flags := map[string]ahFlag{}
	for _, f := range ahEvaluate(in, now).Downtime.Flags {
		flags[f.ID] = f
	}
	c, other := flags["whole-C"], flags["whole-"]
	if c.Severity != "long" || c.AddsSec != 78 || c.Action != "journalgrow" || !strings.Contains(c.Text, "which took 78 s") || !strings.Contains(c.Text, "make the change journal of C: larger, restart the old server once and let a round finish.") {
		t.Fatalf("%+v", c)
	}
	if other.Text == "" || other.AddsSec != 0 || other.Action != "" {
		t.Fatalf("%+v", other)
	}
	in.View.Status.ShortJournals[0].Want = 0 // made larger already
	if d := replWholeDrives(in.View.Status, 0)[0]; strings.Contains(d.Text, "larger") || strings.Contains(d.Text, "took") || !strings.Contains(d.Text, "well before the cutover, restart the old server once") {
		t.Fatal(d.Text)
	}
	if w := ceEstimateMigration(mhMigration{}, ceContext{AgentJob: &in.View}, ceOptions{}, now).Warnings; len(w) != 2 || !strings.Contains(w[0], "restart the old server once") {
		t.Fatal(w)
	}
	// An agent from before rule 434 gets the fix with its update.
	in.View.Status.Notes = []string{strings.TrimSuffix(replOpenUnknownNote("C:"), " "+replOpenNoAnswer)}
	if d := replWholeDrives(in.View.Status, 0)[0]; d.Want != 0 || !strings.Contains(d.Text, "update the agent on the old server") || !strings.Contains(d.Text, "does not have to restart") {
		t.Fatalf("%+v", d)
	}
	in.View.Status.Notes = nil
	for _, s := range ahEvaluate(in, now).Downtime.Steps {
		if s.ID == "lastround" && strings.Contains(s.Basis, "tracking") {
			t.Fatal(s.Basis)
		}
	}
}

// Lab, 2026-12-23 (rule 406): 9 minutes of final copy for a job paused hours ago.
func TestALongPauseDoesNotGrowTheExpectedDowntime(t *testing.T) {
	now := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
	pass := int64(200 << 20)
	total := func(ago time.Duration) int64 {
		p := vsPair{Letter: "D", Dest: `D:\`, FileSystem: "NTFS", State: "done", LastOK: now.Add(-ago), LastPass: now.Add(-ago),
			LastDurationSeconds: 40, PassBytes: &pass, UsedBytes: 80 << 30, FinalFrom: vsCursor{ID: "0a0b0c0d-0000000000000042", Next: 99}}
		return ahDowntimeOf(ahDowntimeInput{Plan: &vsPlan{Source: "OLD01", Every: 15, Pairs: []vsPair{p}}, Now: now}).Total
	}
	if a, b := total(lcCatchUpAge), total(30*time.Hour); a != b || a == 0 {
		t.Fatalf("%d s after 15 minutes, %d s after 30 hours", a, b)
	}
}
