package main

import (
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rmReadyJob() replJobView {
	var j replJobView
	j.Spec.ID, j.Spec.Name = "j1", "APP01"
	j.Status.InitialCopyAt = time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	return j
}

func TestFailoverMonitorStepsThroughItsStates(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	s := rmDefaults("a1", "j1")
	s.Missed = 3
	job := rmReadyJob()
	st, act := rmStep(rmStatus{}, s, job, rmBeat{Answered: true}, now)
	if st.State != rmWatching || act != rmDoNothing {
		t.Fatalf("alive: %+v %v", st, act)
	}
	st, _ = rmStep(st, s, job, rmBeat{HostUp: true}, now)
	if st.State != rmAgentOnly || st.Missed != 0 {
		t.Fatalf("agent only: %+v", st)
	}
	st, _ = rmStep(st, s, job, rmBeat{Checked: true}, now)
	if st.State != rmCutOff || st.Missed != 0 {
		t.Fatalf("cut off: %+v", st)
	}
	st, _ = rmStep(st, s, job, rmBeat{Checked: true, Reached: true}, now)
	st, _ = rmStep(st, s, job, rmBeat{Checked: true, Reached: true}, now)
	if st.State != rmMissed || st.Missed != 2 {
		t.Fatalf("missed: %+v", st)
	}
	st, act = rmStep(st, s, job, rmBeat{Checked: true, Reached: true}, now)
	if st.State != rmDown || act != rmDoAlert {
		t.Fatalf("one-click down: %+v %v", st, act)
	}
	// Already down: no second alert.
	if _, act = rmStep(st, s, job, rmBeat{Checked: true, Reached: true}, now); act != rmDoNothing {
		t.Fatalf("second alert: %v", act)
	}

	// Its own cutover shuts the server down: that is neither missed nor down (rule 671).
	cutting := job
	cutting.Status.State = replStateCutover
	missed := rmStatus{Agent: "a1", Job: "j1", State: rmMissed, Missed: 2}
	if own, act := rmStep(missed, s, cutting, rmBeat{Checked: true, Reached: true}, now); own.State != rmWatching || own.Missed != 0 || act != rmDoNothing {
		t.Fatalf("its own cutover: %+v %v", own, act)
	}
	auto := s
	auto.Mode = rmModeAuto
	st = rmStatus{Missed: 2, State: rmMissed}
	if held, act := rmStep(st, auto, job, rmBeat{Checked: true, Reached: true}, now); act != rmDoAlert || !strings.Contains(held.Detail, "cannot accept writes") {
		t.Fatalf("a witness alone cannot prove isolation: %v %v", held, act)
	}
	// Auto never fails over without a second check.
	if _, act = rmStep(st, auto, job, rmBeat{}, now); act != rmDoAlert {
		t.Fatalf("auto without second check: %v", act)
	}
	// Nor before the first copy.
	var fresh replJobView
	if _, act = rmStep(st, auto, fresh, rmBeat{Checked: true, Reached: true}, now); act != rmDoAlert {
		t.Fatalf("auto before first copy: %v", act)
	}

	st, act = rmStep(rmStatus{State: rmFailedOver}, s, job, rmBeat{Answered: true}, now)
	if st.State != rmBack || act != rmDoBack {
		t.Fatalf("back: %+v %v", st, act)
	}
	if _, act = rmStep(st, s, job, rmBeat{Answered: true}, now); act != rmDoNothing {
		t.Fatalf("back twice: %v", act)
	}
	// Rule 710: this computer never started in its place, so nobody is asked
	// to turn off the only server there is, and its job isn't paused.
	st, act = rmStep(rmStatus{State: rmFailedOver}, s, job, rmBeat{Answered: true, NotStarted: true}, now)
	if st.State != rmBack || act != rmDoEarly || strings.Contains(st.Detail, "shut it down") || !strings.Contains(st.Detail, "Start drive copies") {
		t.Fatalf("back early: %+v %v", st, act)
	}

	off := s
	off.Mode = rmModeOff
	if st, _ = rmStep(rmStatus{State: rmDown}, off, job, rmBeat{}, now); st.State != rmNotWatched {
		t.Fatalf("off: %+v", st)
	}
}

func TestFailoverMonitorSettingsAreChecked(t *testing.T) {
	s, err := rmCheckSettings(rmSettings{Agent: " a1 ", Job: "j1"})
	if err != nil || s.Mode != rmModeOneClick || s.Beat != rmDefaultBeat || s.Missed != rmDefaultMissed || s.Agent != "a1" {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	bad := []rmSettings{
		{Agent: "a1"},
		{Agent: "a1", Job: "j1", Mode: "panic"},
		{Agent: "a1", Job: "j1", Beat: 1},
		{Agent: "a1", Job: "j1", Missed: 10000},
		{Agent: "a1", Job: "j1", Witness: "a b"},
		{Agent: "a1", Job: "j1", Witness: "dc01:99999"},
		{Agent: "a1", Job: "j1", VLAN: 5000},
	}
	for _, b := range bad {
		if _, err := rmCheckSettings(b); err == nil {
			t.Errorf("accepted %+v", b)
		}
	}
	if _, err := rmCheckSettings(rmSettings{Agent: "a1", Job: "j1", Witness: "dc01.example.com:53"}); err != nil {
		t.Fatal(err)
	}
	if h, p := rmWitnessTarget("dc01:53"); h != "dc01" || len(p) != 1 || p[0] != 53 {
		t.Fatalf("witness %s %v", h, p)
	}
}

func TestFailoverStartsFromAWholeRecoveryPoint(t *testing.T) {
	at := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	whole := []replCopyInfo{{Name: "c", Complete: true, Round: "r1", RecoveryPoint: at}, {Name: "d", Complete: true, Round: "r1"}}
	got, rev, err := rmPickPoint(whole, nil)
	if err != nil || !got.Equal(at) || len(rev) != 2 || rev[0] != 0 {
		t.Fatalf("whole: %v %v %v", got, rev, err)
	}
	part := []replCopyInfo{{Name: "c", Complete: false, Round: "r2"}, {Name: "d", Complete: true, Round: "r1"}}
	earlier := at.Add(-time.Hour)
	points := []vmVMPoint{{At: at, Pending: true, Seqs: []int{0, 0}}, {At: earlier, Seqs: []int{2, 1}}}
	got, rev, err = rmPickPoint(part, points)
	if err != nil || !got.Equal(earlier) || rev[0] != 2 {
		t.Fatalf("points: %v %v %v", got, rev, err)
	}
	if _, _, err = rmPickPoint(part, points[:1]); err == nil {
		t.Fatal("no whole point accepted")
	}
}

func TestFailoverRequestComesFromTheCopies(t *testing.T) {
	if _, err := rmFailoverRequest(rmDefaults("a", "j"), "APP01", nil); err == nil {
		t.Fatal("no copies accepted")
	}
	copies := []replCopyInfo{{Name: "APP01-disk0.vhdx", Generation: 2, Machine: &vmSourceMachine{Name: "APP01", CPUs: 8, MemoryMB: 16384, Adapters: 2, OS: "Windows Server 2022"}}, {Name: "APP01-disk1.vhdx"}}
	r, err := rmFailoverRequest(rmDefaults("a", "j"), "job", copies)
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "APP01" || r.CPUs != 8 || r.MemoryMB != 16384 || r.Adapters != 2 || r.Generation != 2 || r.SecureBoot != "windows" || !r.Start || r.Mode != "production" || len(r.Copies) != 2 {
		t.Fatalf("request %+v", r)
	}
	s := rmDefaults("a", "j")
	s.VMName, s.NoStart = "APP01-NEW", true
	copies[0].Machine.Firmware, copies[0].Generation = "bios", 0
	r, _ = rmFailoverRequest(s, "job", copies)
	if r.Name != "APP01-NEW" || r.Start || r.Generation != 1 || r.SecureBoot != "off" {
		t.Fatalf("own name %+v", r)
	}
	var spec replJobSpec
	spec.Disks = []replDiskMap{{Target: "APP01-disk1.vhdx"}, {Target: "app01-DISK0.vhdx"}}
	ordered := rmOrderCopies(spec, copies)
	if len(ordered) != 2 || ordered[0].Name != "APP01-disk1.vhdx" {
		t.Fatalf("order %+v", ordered)
	}
}

func TestFailoverMonitorCountsARefusedConnectionAsUp(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	open := ln.Addr().(*net.TCPAddr).Port
	ln2, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := ln2.Addr().(*net.TCPAddr).Port
	ln2.Close()
	defer ln.Close()
	if !rmAnswers("127.0.0.1", []int{open}, time.Second) {
		t.Fatal("open port not counted")
	}
	// Windows tries a refused connection again for about two seconds before
	// it reports it, so give it the beat's own room (rmProbeTimeout, 3 s).
	if !rmAnswers("127.0.0.1", []int{closed}, 5*time.Second) {
		t.Fatal("refused port not counted as up")
	}
	if rmAnswers("", []int{open}, time.Second) {
		t.Fatal("empty host counted")
	}
}

func TestFailoverMonitorStoreSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "failover-monitor.json")
	s := newRMStore(path)
	x := rmDefaults("a1", "j1")
	x.Mode = rmModeAuto
	if err := s.SetSettings(x, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.Update("a1", "j1", func(st *rmStatus) { st.State = rmFailing })
	again := newRMStore(path)
	if again.Settings("a1", "j1").Mode != rmModeAuto {
		t.Fatal("settings lost")
	}
	if st := again.Status("a1", "j1"); st.State != rmFailFailed || st.Error == "" {
		t.Fatalf("failing after restart: %+v", st)
	}
	if again.Settings("a2", "j9").Mode != rmModeOneClick {
		t.Fatal("unset job is not one-click")
	}
	again.Forget(map[string]bool{})
	if !again.Status("a1", "j1").ReviewRoles {
		t.Fatal("an interrupted decision must survive an empty poll")
	}
	again.Clear("a1", "j1")
	if again.Status("a1", "j1").State != "" {
		t.Fatal("explicit review did not clear the interrupted decision")
	}
}

func TestLiveTargetFailoverOnlyPreparesAndRestarts(t *testing.T) {
	var r lcRunner
	if err := r.BeginFailover("a1", "j1", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	v := r.View()
	if len(v.Steps) != 2 || v.Steps[0].ID != "prepare" || v.Steps[1].ID != "restart" {
		t.Fatalf("steps %+v", v.Steps)
	}
	if err := r.BeginFailover("a1", "j1", false, time.Now()); err == nil {
		t.Fatal("second start accepted while running")
	}
}

func TestAllServersRowShowsFailoverMonitoring(t *testing.T) {
	var agent replAgentRow
	agent.ID = "a1"
	job := rmReadyJob()
	v := rmView{Status: rmStatus{State: rmDown}, Short: "Down", Summary: "The server missed 10 checks in a row."}
	row := asJobRow(agent, job, asInput{Monitors: map[string]rmView{rmKey("a1", "j1"): v}})
	if row.Failover != "Down" || !strings.Contains(row.Reason, "missed") {
		t.Fatalf("row %+v", row)
	}
}

// A job that copies every drive as files starts from its drives, never from a
// disk copy it doesn't have (rule 697).
func TestAFilesOnlyJobFailsOverFromItsDrives(t *testing.T) {
	now := time.Date(2027, 1, 1, 18, 0, 0, 0, time.UTC)
	job := replJobView{Spec: replJobSpec{ID: "j1", FilesOnly: true}, Status: replJobStatus{State: replStateIdle}}
	plan := func() *vsPlan {
		return &vsPlan{Job: "j1", SystemMethod: "files", Pairs: []vsPair{
			{Letter: "C", Dest: `C:\Moved server\C`, System: true, LastOK: now.Add(-time.Minute)},
			{Letter: "D", Dest: `D:\`, LastOK: now.Add(-time.Hour)},
			{Letter: "E"},
		}}
	}
	if why := rmJobReady(job); why != "" {
		t.Fatal(why)
	}
	p := plan()
	p.JobUnavailable = true // the old server is gone
	if at, why := rmFilesPoint(job, p); why != "" || !at.Equal(now.Add(-time.Hour)) {
		t.Fatal(at, why)
	}
	for name, c := range map[string]struct {
		change func(*vsPlan) *vsPlan
		say    string
	}{
		"no plan here":     {func(*vsPlan) *vsPlan { return nil }, "no drives of this job"},
		"another job":      {func(p *vsPlan) *vsPlan { p.Job = "j2"; return p }, "no drives of this job"},
		"no Windows drive": {func(p *vsPlan) *vsPlan { p.Pairs[0].Dest = ""; return p }, "Windows drive is not copied"},
		"Windows as disk":  {func(p *vsPlan) *vsPlan { p.SystemMethod = "vhdx"; return p }, "Windows drive is not copied"},
		"never whole":      {func(p *vsPlan) *vsPlan { p.Pairs[1].LastOK = time.Time{}; return p }, "D: never finished"},
	} {
		if at, why := rmFilesPoint(job, c.change(plan())); !strings.Contains(why, c.say) || !at.IsZero() {
			t.Fatalf("%s: %v %q", name, at, why)
		}
	}
	job.Spec.FilesOnly = false
	if rmJobReady(job) == "" {
		t.Fatal("a job with disks needs its first copy")
	}
}
