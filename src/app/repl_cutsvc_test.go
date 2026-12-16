package main

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// A source whose services can be changed by hand between reads, with a
// startup type setter like Windows' (rule 291).
type cutSvcFake struct {
	*replPickerFake
	mu     sync.Mutex
	sets   []string
	setErr error
}

func (p *cutSvcFake) CutoverServices() ([]replServiceInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]replServiceInfo(nil), p.rows...), nil
}

func (p *cutSvcFake) set(name string, fn func(*replServiceInfo)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.rows {
		if strings.EqualFold(p.rows[i].Name, name) {
			fn(&p.rows[i])
		}
	}
}

func (p *cutSvcFake) SetServiceStartType(name, start string) error {
	if p.setErr != nil {
		return p.setErr
	}
	p.set(name, func(r *replServiceInfo) { r.StartType = start })
	p.mu.Lock()
	p.sets = append(p.sets, name+"="+start)
	p.mu.Unlock()
	return nil
}

func cutSvcExample(base *replFakePlatform) *cutSvcFake {
	return &cutSvcFake{replPickerFake: &replPickerFake{replFakePlatform: base, rows: []replServiceInfo{
		{Name: "MSSQLSERVER", State: "Running", StartType: "Automatic"},
		{Name: "SQLSERVERAGENT", State: "Running", StartType: "Automatic (delayed)"},
		{Name: "W3SVC", State: "Running", StartType: "Automatic"},
		{Name: "Spooler", State: "Running", StartType: "Manual"},
	}}}
}

func TestCutSvcUsualAndChanges(t *testing.T) {
	seen := map[string]cutSvcSeen{"w3svc": {Name: "W3SVC", Start: "Automatic (delayed)"}}
	rows := []replServiceInfo{
		{Name: "W3SVC", State: "Stopped", StartType: "Disabled"},
		{Name: "MSSQLSERVER", State: "Stopped", StartType: "Disabled"},
		{Name: "Spooler", State: "Stopped", StartType: "Manual"},
		{Name: "Fax", State: "Running", StartType: "Automatic"},
		{Name: "WinRM", State: "Stopped", StartType: "Disabled"},
	}
	got := cutSvcChanges(seen, rows, []string{"w3svc", "MSSQLSERVER", "Spooler", "Fax", "WinRM", "Missing"}, false)
	want := []cutSvcChange{
		{Name: "W3SVC", State: "Stopped", StartType: "Disabled", Usual: "Automatic (delayed)"},
		// No sighting: a Disabled listed service goes back to Automatic.
		{Name: "MSSQLSERVER", State: "Stopped", StartType: "Disabled", Usual: "Automatic"},
		{Name: "Spooler", State: "Stopped", StartType: "Manual"},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	s := cutSvcStore{Jobs: map[string]map[string]cutSvcSeen{}}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	if !cutSvcObserve(&s, map[string][]string{"j": {"fax", "Spooler"}}, rows, false, now) || s.Jobs["j"]["fax"].Start != "Automatic" {
		t.Fatalf("%+v", s)
	}
	if _, ok := s.Jobs["j"]["spooler"]; ok {
		t.Fatal("a stopped service's type was taken as its usual one")
	}
	if cutSvcObserve(&s, map[string][]string{"j": {"fax"}}, rows, false, now.Add(time.Minute)) {
		t.Fatal("an unchanged sighting rewrote the file")
	}
}

// Incident 5: services the job stops were stopped (and one set to Disabled)
// by hand before Cut over. The cutover puts the startup types back before
// anything stops, records the stopped ones, and a rollback starts them.
func TestCutoverKeepsServicesSomeoneStoppedAndDisabled(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := cutSvcExample(base)
	a.platform = p
	spec := replTestSpec(recv)
	spec.StopServices = []string{"MSSQLSERVER", "W3SVC", "Spooler"}
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	// The job sees them running (the readiness card or the watch).
	rows, _ := p.CutoverServices()
	a.cutSvcRemember(rows)
	// Someone stops SQL and IIS and disables IIS; Spooler is set to Disabled
	// while it still runs (the cutover could not stop it before).
	p.set("MSSQLSERVER", func(r *replServiceInfo) { r.State = "Stopped" })
	p.set("W3SVC", func(r *replServiceInfo) { r.State, r.StartType = "Stopped", "Disabled" })
	p.set("Spooler", func(r *replServiceInfo) { r.StartType = "Disabled" })
	rows, _ = p.CutoverServices()
	a.cutSvcAnnotate(rows)
	for _, r := range rows {
		if r.Name == "W3SVC" && r.Usual != "Automatic" || r.Name == "MSSQLSERVER" && r.Usual != "" {
			t.Fatalf("readiness annotation %+v", r)
		}
	}
	if err := a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	v := replWaitIdle(t, a, id)
	if v.Status.State != replStateCutDone {
		t.Fatal(v.Status.Message)
	}
	if got := strings.Join(p.sets, ","); got != "W3SVC=Automatic,Spooler=Manual" {
		t.Fatalf("startup types set: %s", got)
	}
	if got := strings.Join(base.stopped, ","); got != "Spooler" {
		t.Fatalf("stopped %s", got)
	}
	a.mu.Lock()
	pre := strings.Join(a.jobs[id].recovery.Prestopped, ",")
	a.mu.Unlock()
	if pre != "MSSQLSERVER,W3SVC" {
		t.Fatalf("recorded %s", pre)
	}
	lines, _ := a.Log(id)
	logText := strings.Join(lines, "\n")
	if !strings.Contains(logText, "2 services were already stopped by someone") || !strings.Contains(logText, "Set W3SVC back to Automatic") {
		t.Fatal(logText)
	}
	// Roll back after the cutover: the old server gets all three back.
	if err := a.Action(id, "rollback"); err != nil {
		t.Fatal(err)
	}
	a.wg.Wait()
	if got := strings.Join(base.started, ","); got != "Spooler,W3SVC,MSSQLSERVER" {
		t.Fatalf("rollback started %s", got)
	}
}

// A startup type that cannot be set back stops the cutover before any
// service stops, with what to do.
func TestCutoverStopsWhenAStartupTypeCannotBeSetBack(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := cutSvcExample(base)
	p.setErr = errors.New("access is denied")
	a.platform = p
	spec := replTestSpec(recv)
	spec.StopServices = []string{"MSSQLSERVER", "W3SVC"}
	view, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	replWaitIdle(t, a, id)
	p.set("W3SVC", func(r *replServiceInfo) { r.State, r.StartType = "Stopped", "Disabled" })
	if err := a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	v := replWaitIdle(t, a, id)
	if v.Status.State != replStateError || !strings.Contains(v.Status.Message, "Set it to Automatic in Services on the source") {
		t.Fatal(v.Status.State, v.Status.Message)
	}
	if len(base.stopped)+len(base.started) != 0 {
		t.Fatal("changed services before the check", base.stopped, base.started)
	}
}
