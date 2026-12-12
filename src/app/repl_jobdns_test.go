package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func jdTestSettings() jdSettings {
	return jdSettings{Enabled: true, Server: "dc01.example.com", Zone: "Example.com.", HostName: "APP01", NewAddress: "10.20.0.15 255.255.255.0", Auto: true}
}

func TestJobDNSSettingsAreCheckedAndTidied(t *testing.T) {
	s := jdTestSettings()
	if err := jdCheck(&s); err != nil {
		t.Fatal(err)
	}
	if s.Zone != "example.com" || s.HostName != "app01" || s.NewAddress != "10.20.0.15/24" {
		t.Fatalf("tidied %+v", s)
	}
	for _, bad := range []func(*jdSettings){
		func(s *jdSettings) { s.Server = "" },
		func(s *jdSettings) { s.HostName = "bad name" },
		func(s *jdSettings) { s.Zone, s.HostName = "", "app01" },
		func(s *jdSettings) { s.NewAddress = "10.20.0.300/24" },
		func(s *jdSettings) { s.OldAddress = "not an address" },
	} {
		s := jdTestSettings()
		bad(&s)
		if jdCheck(&s) == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
	off := jdSettings{}
	if err := jdCheck(&off); err != nil {
		t.Fatalf("settings that are off were refused: %v", err)
	}
}

func TestJobDNSItemFindsNameZoneAndAddresses(t *testing.T) {
	s := jdTestSettings()
	jdCheck(&s)
	e := jdEntry{Agent: "A1", Job: "J1", JobName: "APP01 job", Settings: s}
	item, why := jdItem(e, "192.0.2.15")
	if why != "" || item.Name != "app01" || item.Zone != "example.com" || item.Old != "192.0.2.15" || item.New != "10.20.0.15" || item.Key != "a1|j1" {
		t.Fatalf("item %+v, %q", item, why)
	}
	if _, why := jdItem(e, ""); !strings.Contains(why, "old address") {
		t.Fatalf("no old address gave %q", why)
	}
	if _, why := jdItem(e, "10.20.0.15"); !strings.Contains(why, "does not change") {
		t.Fatalf("same address gave %q", why)
	}
	e.Settings.HostName, e.Settings.Zone = "app01.corp.example.com", ""
	if item, _ := jdItem(e, "192.0.2.15"); item.Name != "app01" || item.Zone != "corp.example.com" {
		t.Fatalf("a full name gave %+v", item)
	}
	if jdFQDN(s) != "app01.example.com" {
		t.Fatalf("fqdn %q", jdFQDN(s))
	}
}

func TestJobDNSAppliesOnlyAnApprovedUnchangedList(t *testing.T) {
	item := cxDNSItem{Key: "a1|j1", Name: "app01", Zone: "example.com", Old: "192.0.2.15", New: "10.20.0.15"}
	p := cxDNSPlan(item, cxDNSRead{ZoneFound: true, A: []string{"192.0.2.15"}})
	if len(p.Changes) != 2 {
		t.Fatalf("changes %+v", p.Changes)
	}
	s := jdTestSettings()
	if apply, state, _ := jdDecide(s, p); apply || state != cxWaiting {
		t.Fatal("an unapproved list was applied")
	}
	s.Approved = p.Hash
	if apply, _, _ := jdDecide(s, p); !apply {
		t.Fatal("the approved list was not applied")
	}
	s.Auto = false
	if apply, _, why := jdDecide(s, p); apply || !strings.Contains(why, "approve") {
		t.Fatal("a list was applied with Automatic off")
	}
	s.Auto = true
	moved := cxDNSPlan(item, cxDNSRead{ZoneFound: true, A: []string{"192.0.2.15", "198.51.100.9"}, NewReverse: "0.20.10.in-addr.arpa", NewPtrName: "15"})
	if apply, _, why := jdDecide(s, moved); apply || !strings.Contains(why, "other than what was approved") {
		t.Fatalf("a changed list was applied (%q)", why)
	}
	done := cxDNSPlan(item, cxDNSRead{ZoneFound: true, A: []string{"10.20.0.15"}})
	if _, state, _ := jdDecide(s, done); state != cxDone {
		t.Fatalf("nothing to change gave %s", state)
	}
	blocked := cxDNSPlan(item, cxDNSRead{Error: "the DNS server did not answer"})
	if apply, state, _ := jdDecide(s, blocked); apply || state != cxWaiting {
		t.Fatal("a blocked list was applied")
	}
}

func TestJobDNSStoreDropsTheApprovalWhenTheRecordsChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "job-dns.json")
	store := newJDStore(path)
	if _, err := store.SetSettings("A1", "J1", "APP01 job", jdTestSettings()); err != nil {
		t.Fatal(err)
	}
	store.Approve("A1", "J1", "abc", time.Now())
	same := jdTestSettings()
	same.Auto = false
	store.SetSettings("a1", "j1", "", same)
	if got := store.Get("A1", "J1"); got.Settings.Approved != "abc" || got.JobName != "APP01 job" {
		t.Fatalf("turning Automatic off dropped the approval: %+v", got)
	}
	moved := jdTestSettings()
	moved.NewAddress = "10.20.0.16/24"
	store.SetSettings("A1", "J1", "", moved)
	if store.Get("A1", "J1").Settings.Approved != "" {
		t.Fatal("a new address kept the old approval")
	}
	store.Change("A1", "J1", func(s *jdStatus) { s.State = cxRunning })
	again := newJDStore(path)
	if got := again.Get("A1", "J1"); got == nil || got.Status.State != cxFailed {
		t.Fatalf("a change interrupted by a restart loaded as %+v", got)
	}
	again.Forget("A1", "J1")
	if newJDStore(path).Get("A1", "J1") != nil {
		t.Fatal("a deleted job's settings were kept")
	}
}

func TestJobDNSRunsByItselfOnlyForJobsOntoNewMachinesDisks(t *testing.T) {
	cut := time.Now()
	e := jdEntry{Settings: jdTestSettings()}
	v := replJobView{Spec: replJobSpec{Disks: []replDiskMap{{Source: "0", Target: "disk-1"}}}, Status: replJobStatus{State: replStateCutDone, CutoverAt: cut}}
	if !jdDueAtCutover(e, v, false) {
		t.Fatal("a cut-over job onto raw disks did not change DNS")
	}
	if jdDueAtCutover(e, v, true) {
		t.Fatal("a live target move changed DNS outside its cutover")
	}
	e.Status.At = cut.Add(time.Minute)
	if jdDueAtCutover(e, v, false) {
		t.Fatal("DNS changed twice for one cutover")
	}
	e.Status.At = time.Time{}
	v.Spec.Disks[0].Target = "APP01-disk0.vhdx"
	if jdDueAtCutover(e, v, false) {
		t.Fatal("a job to Hyper-V changed DNS before its VM started")
	}
}

func TestLiveCutoverChangesDNSAndCarriesOnWhenItWaits(t *testing.T) {
	plan := lcTestPlan()
	plan.DNS = true
	steps := lcSteps(plan)
	ids := []string{}
	for _, s := range steps {
		ids = append(ids, s.ID)
	}
	if strings.Join(ids, ",") != "cutover,drives,shutdown,prepare,dns,restart" {
		t.Fatalf("steps %v", ids)
	}
	var r lcRunner
	r.Begin("a1", "j1", plan, time.Now())
	f := &lcDNSFake{state: cxWaiting, detail: "Review and approve the DNS changes to make them."}
	r.Run(f, func(string) {}, time.Now)
	v := r.View()
	if !v.Done || strings.Join(f.calls, ",") != "cutover,drives,shutdown,prepare,restart" || !f.asked {
		t.Fatalf("view %+v calls %v", v, f.calls)
	}
	for _, s := range v.Steps {
		if s.ID == "dns" && (s.State != "skipped" || !strings.Contains(s.Detail, "approve")) {
			t.Fatalf("dns step %+v", s)
		}
	}
}

type lcDNSFake struct {
	lcFake
	state, detail string
	asked         bool
}

func (f *lcDNSFake) DNS() (string, string) { f.asked = true; return f.state, f.detail }

func TestJobEstimateUsesUsedDataCompressionAndLimits(t *testing.T) {
	disks := []replDiskInfo{
		{ID: "0", Size: 200 << 30, System: true, Volumes: []replVolumeInfo{{Mounts: []string{`C:\`}, Length: 199 << 30, Used: 60 << 30}, {Length: 500 << 20}}},
		{ID: "1", Size: 1000 << 30, Volumes: []replVolumeInfo{{Mounts: []string{`D:\`}, Length: 1000 << 30}}},
		{ID: "2", Size: 50 << 30},
	}
	got := rdDisksFrom(disks, []string{"0", "1"})
	if len(got) != 2 || got[0].Used != 60<<30+500<<20 || got[1].Used != 0 {
		t.Fatalf("disks %+v", got)
	}
	in := rdInput{Disks: got, Compress: true, IntervalMinutes: 15, Throttle: vmThrottleSchedule{LimitMbps: 100}}
	r, err := rdEstimate(in, rdHistory{}, 500<<30, vmThrottleSchedule{})
	if err != nil {
		t.Fatal(err)
	}
	if r.SeedBytes != 60<<30+500<<20+1000<<30 {
		t.Fatalf("seed bytes %d", r.SeedBytes)
	}
	// 100 Mbps after compression at 70%: about 17.9 MB of data a second.
	lane := 100.0 * 1000 * 1000 / 8 / 0.7
	if want := drSeconds(r.SeedBytes, lane); r.SeedSeconds < want-2 || r.SeedSeconds > want+2 {
		t.Fatalf("seed seconds %d, want about %d", r.SeedSeconds, want)
	}
	if r.CopyOK || len(r.Warnings) == 0 || !strings.Contains(strings.Join(r.Warnings, " "), "receiver has") {
		t.Fatalf("1 TB onto 500 GB was not warned: %+v", r.Warnings)
	}
	if !strings.Contains(strings.Join(r.Assumptions, " "), "update the agent") {
		t.Fatal("a disk without used data was not said")
	}
	if r.LongestCutover <= int64(drShutdown/time.Second) {
		t.Fatalf("cutover %d", r.LongestCutover)
	}
	// Measured history wins over assumptions.
	h := rdHistoryFrom([]replJobView{{Spec: replJobSpec{Compress: true, IntervalMinutes: 60}, Status: replJobStatus{Rounds: 5, InitialCopyAt: time.Now(), LastDuration: 600, LastRead: 6 << 30, LastSent: 3 << 30, Disks: []replDiskStatus{{Size: 600 << 30, Changed: 1024, Sent: 3 << 30}}}}})
	if len(h.rates) != 1 || len(h.ratios) != 1 || len(h.change) != 1 {
		t.Fatalf("history %+v", h)
	}
	if h.ratios[0] != 0.75 {
		t.Fatalf("ratio %v, want sent against changed chunks", h.ratios[0])
	}
	// A rescan reads everything but sends little: that is not compression.
	rescan := rdHistoryFrom([]replJobView{{Spec: replJobSpec{Compress: true}, Status: replJobStatus{LastRead: 600 << 30, LastSent: 1 << 20, Disks: []replDiskStatus{{Size: 600 << 30, Changed: 2, Sent: 1 << 20}}}}})
	if len(rescan.ratios) != 0 {
		t.Fatalf("a rescan was taken as compression: %+v", rescan.ratios)
	}
	if ratio, ok := rdCompressRatio([]replDiskStatus{{Changed: 1000, Sent: 1 << 20}}); !ok || ratio != rdMinRatio {
		t.Fatalf("zero chunks pushed the ratio to %v", ratio)
	}
	r2, _ := rdEstimate(rdInput{Disks: []rdDisk{{ID: "0", Size: 100 << 30, Used: 40 << 30}}, Compress: true, RawTarget: true}, h, -1, vmThrottleSchedule{})
	if !r2.RateMeasured || r2.CopyNeed != 100<<30 || !r2.CopyOK || !r2.VMs[0].ChangeMeasured {
		t.Fatalf("measured estimate %+v", r2)
	}
	if _, err := rdEstimate(rdInput{}, rdHistory{}, -1, vmThrottleSchedule{}); err == nil {
		t.Fatal("an estimate with no disks was made")
	}
}

func TestAgentReportsTheDataItsVolumesUse(t *testing.T) {
	disks := []replDiskInfo{{ID: "0", Volumes: []replVolumeInfo{{Mounts: []string{`C:\`}}, {Name: "recovery"}}}}
	replNoteUsed(disks, func(mount string) (uint64, uint64, bool) { return 30 << 30, 100 << 30, true })
	if disks[0].Volumes[0].Used != 70<<30 || disks[0].Volumes[1].Used != 0 {
		t.Fatalf("used %+v", disks[0].Volumes)
	}
}

func TestAgentReportsVolumeShadowStorageBytes(t *testing.T) {
	disks := []replDiskInfo{
		{ID: "0", Volumes: []replVolumeInfo{{Mounts: []string{`C:\`}}, {Mounts: []string{`D:\`}}, {Name: "recovery"}}},
	}
	replNoteShadowStorage(disks, func(vols []string) map[string]int64 {
		return map[string]int64{
			`C:\`: 222 << 30,
			`D:\`: 296 << 30,
		}
	})
	if disks[0].Volumes[0].ShadowStorageBytes != 222<<30 ||
		disks[0].Volumes[1].ShadowStorageBytes != 296<<30 ||
		disks[0].Volumes[2].ShadowStorageBytes != 0 {
		t.Fatalf("shadowStorageBytes %+v", disks[0].Volumes)
	}
}

func TestARetryAfterAPartialDNSApplyKeepsTheEarlierChanges(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dns.json")
	record := cxDNSRecordFile{Server: "dns1", Changes: []cxDNSChange{
		{Op: "add", Type: "A", Zone: "example.com", Name: "app01", Data: "10.0.0.5", State: "done"},
		{Op: "add", Type: "PTR", Zone: "0.0.10.in-addr.arpa", Name: "5", Data: "app01.example.com.", State: "failed"},
	}}
	data, _ := json.Marshal(record)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, server, err := jdEarlierChanges(jdStatus{State: cxFailed, Record: file})
	if err != nil || len(got) != 1 || got[0].Type != "A" || server != "dns1" {
		t.Fatalf("earlier changes %+v", got)
	}
	if undone, _, _ := jdEarlierChanges(jdStatus{Record: file, Undone: true}); len(undone) != 0 {
		t.Fatal("changes already put back were carried")
	}
	if _, _, err := jdEarlierChanges(jdStatus{Record: file + ".gone"}); err == nil {
		t.Fatal("an unreadable record was taken as no earlier changes")
	}
}

func TestAnApplyCutShortIsReconciledFromWhatDNSHoldsNow(t *testing.T) {
	a := cxDNSChange{Op: "add", Type: "A", Zone: "example.com", Name: "app01", Data: "10.0.2.5"}
	b := cxDNSChange{Op: "remove", Type: "A", Zone: "example.com", Name: "app01", Data: "10.0.1.5"}
	earlier := cxDNSChange{Op: "add", Type: "PTR", Zone: "2.0.10.in-addr.arpa", Name: "5", Data: "app01.example.com.", State: "done"}
	record := cxDNSRecordFile{Server: "dns1", Changes: []cxDNSChange{earlier, a, b}}
	// DNS now still needs b: a was made before the stop.
	if marked := jdReconcile(&record, []cxDNSChange{b}); marked != 1 {
		t.Fatalf("marked %d, want 1", marked)
	}
	if record.Changes[1].State != "done" || record.Changes[2].State != "skipped" || record.Changes[0].State != "done" {
		t.Fatalf("states: %+v", record.Changes)
	}
	if undo := cxDNSUndo(record.Changes); len(undo) != 2 {
		t.Fatalf("undo should cover the earlier and the reconciled change: %+v", undo)
	}

	// A restart marks a running apply that named its record as interrupted.
	path := filepath.Join(t.TempDir(), "job-dns.json")
	data, _ := json.Marshal([]jdEntry{{Agent: "ag", Job: "j1", Status: jdStatus{State: cxRunning, Record: "x.json"}}, {Agent: "ag", Job: "j2", Status: jdStatus{State: cxRunning}}})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	store := newJDStore(path)
	if e := store.Get("ag", "j1"); e == nil || !e.Status.Interrupted || e.Status.State != cxFailed {
		t.Fatalf("j1 not interrupted: %+v", e)
	}
	if e := store.Get("ag", "j2"); e == nil || e.Status.Interrupted {
		t.Fatalf("j2 had no record and must not be interrupted: %+v", e)
	}
	if jdSettingsKey(jdSettings{Server: "DNS1", Zone: "example.com"}) != jdSettingsKey(jdSettings{Server: "dns1", Zone: "Example.com"}) {
		t.Fatal("settings key should ignore case")
	}
}

func TestOneJobsDNSIsChangedByOneRequestAtATime(t *testing.T) {
	store := newJDStore(filepath.Join(t.TempDir(), "job-dns.json"))
	if !store.Claim("ag", "j1") {
		t.Fatal("first claim refused")
	}
	if store.Claim("AG", "J1") {
		t.Fatal("a second request on the same job must wait")
	}
	if !store.Claim("ag", "j2") {
		t.Fatal("another job is not held up")
	}
	store.Release("ag", "j1")
	if !store.Claim("ag", "j1") {
		t.Fatal("claim after release refused")
	}
}

// An apply cut short is checked against the settings it worked from, even
// after the job's settings changed or DNS changes were turned off; an older
// record that kept only the key stays unresolved when the settings changed.
func TestAnInterruptedApplyIsCheckedAgainstTheSettingsItUsed(t *testing.T) {
	used := jdSettings{Enabled: true, Server: "dns1.example.com", Zone: "example.com", HostName: "app01", NewAddress: "10.0.0.20/24"}
	e := jdEntry{Agent: "ag", Job: "j1", Settings: jdSettings{Enabled: false, Server: "dns2.example.com", Zone: "example.com", HostName: "app02", NewAddress: "10.0.0.30/24"}}
	e.Status.Interrupted = true
	e.Status.ApplyKey = jdSettingsKey(used)
	withOld := used
	withOld.OldAddress = "10.0.0.10"
	e.Status.ApplySettings = &withOld
	got, err := jdInterruptedSettings(e)
	if err != nil || got.Server != "dns1.example.com" || got.HostName != "app01" || got.OldAddress != "10.0.0.10" || !got.Enabled {
		t.Fatalf("settings = %+v, %v", got, err)
	}
	e.Status.ApplySettings = nil
	if _, err := jdInterruptedSettings(e); err == nil {
		t.Fatal("an older record with changed settings must stay unresolved")
	}
	e.Settings = used
	e.Status.OldResolved = "10.0.0.10"
	got, err = jdInterruptedSettings(e)
	if err != nil || got.OldAddress != "10.0.0.10" {
		t.Fatalf("unchanged settings = %+v, %v", got, err)
	}
}

func TestJobDNSChangesThatReverseEachOtherCancel(t *testing.T) {
	a := cxDNSChange{Op: "add", Type: "A", Zone: "example.com", Name: "app01", Data: "10.0.0.2", State: "done"}
	ra := cxDNSChange{Op: "remove", Type: "A", Zone: "example.com", Name: "app01", Data: "10.0.0.1", State: "done"}
	back := cxDNSChange{Op: "remove", Type: "A", Zone: "example.com", Name: "app01", Data: "10.0.0.2", State: "done"}
	readd := cxDNSChange{Op: "add", Type: "A", Zone: "example.com", Name: "app01", Data: "10.0.0.1", State: "done"}
	got := jdNetChanges([]cxDNSChange{ra, a, back, readd})
	if len(got) != 0 {
		t.Fatalf("A to B and back should leave nothing to undo, got %+v", got)
	}
	failed := back
	failed.State = "failed"
	if got := jdNetChanges([]cxDNSChange{a, failed}); len(got) != 2 {
		t.Fatalf("a failed change must not cancel a done one: %+v", got)
	}
}

func TestJobDNSSettingsCannotChangeWhileDNSChanges(t *testing.T) {
	store := newJDStore(filepath.Join(t.TempDir(), "job-dns.json"))
	if !store.Claim("A1", "J1") {
		t.Fatal("claim refused")
	}
	if _, err := store.SetSettings("A1", "J1", "JOB", jdTestSettings()); err == nil {
		t.Fatal("settings saved while the job's DNS was changing")
	}
	store.Release("A1", "J1")
}
