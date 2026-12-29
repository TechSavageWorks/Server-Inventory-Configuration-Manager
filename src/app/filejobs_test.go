package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type ffFake struct {
	names         map[string]any // what ReadNames answers
	spns          []string       // what AddNames and RemoveNames were given
	namesFail     bool
	namesStay     bool
	shutFails     bool
	mu            sync.Mutex
	modes         []string
	plans         []map[string]any
	syncFail      bool
	answers       int
	calls         []string
	dnsApply      [][]cxDNSChange
	aliasFails    int
	up            bool // the old server still answers
	hasAddress    bool
	dieAfterShare bool
	shareTaken    bool
	notApplied    []string
	removeFails   bool
	aliasAbsent   bool
	aliasPresent  bool
	dnsLost       bool
}

func (f *ffFake) Engine(ctx context.Context, j ffJob, mode string, plan []byte, c ffCreds, line func(string)) ([]byte, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.modes = append(f.modes, mode)
	var p map[string]any
	_ = json.Unmarshal(plan, &p)
	f.plans = append(f.plans, p)
	if mode == "Sync" {
		line(`@@MIGRATE@@{"event":"share","share":"` + j.Items[0].Name + `","status":"copying"}`)
	}
	if mode == "Cutover" && f.dieAfterShare {
		// The engine shares the first folder, then dies before its result.
		it := j.Items[0]
		line(`@@MIGRATE@@{"event":"share","share":"` + it.Name + `","status":"sharing"}`)
		if f.shareTaken {
			// The engine found a share of that name it does not own and stops.
			return nil, -1, errors.New("A share named Data already exists")
		}
		line(`@@MIGRATE@@{"event":"claim","share":"` + it.Name + `","destName":"` + it.DestName + `","destPath":"E:\\Data"}`)
		return nil, -1, errors.New("the engine stopped")
	}
	line(`@@MIGRATE@@{"event":"progress","share":"` + j.Items[0].Name + `","percent":50}`)
	res := ffEngineResult{}
	for _, it := range j.Items {
		st := "succeeded"
		if mode == "Cutover" {
			st = "done"
		}
		if f.syncFail && mode == "Sync" {
			st = "failed"
		}
		res.Shares = append(res.Shares, ffShareResult{Name: it.Name, Status: st, Files: []uint64{10, 2, 0, 0, 0, 0}, Bytes: []uint64{1000, 0, 0, 0, 0, 0}, Message: st})
	}
	if mode == "Cutover" {
		for _, it := range j.Items {
			if it.DestName != "" {
				res.Created = append(res.Created, struct {
					Name       string   `json:"name"`
					DestName   string   `json:"destName"`
					DestPath   string   `json:"destPath"`
					NotApplied []string `json:"notApplied"`
				}{it.Name, it.DestName, it.DestPath, f.notApplied})
			}
		}
		if shares, ok := p["shares"].([]any); ok {
			for _, x := range shares {
				if m, ok := x.(map[string]any); ok && m["shareOnly"] == true {
					res.Created = append(res.Created, struct {
						Name       string   `json:"name"`
						DestName   string   `json:"destName"`
						DestPath   string   `json:"destPath"`
						NotApplied []string `json:"notApplied"`
					}{m["name"].(string), m["destName"].(string), m["destPath"].(string), nil})
				}
			}
		}
	}
	data, _ := json.Marshal(res)
	return data, 0, nil
}

func (f *ffFake) Failover(ctx context.Context, j ffJob, mode string, req map[string]any, c ffCreds) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, mode)
	switch mode {
	case "Probe":
		return map[string]any{"answers": f.up}, nil
	case "TakeAddress":
		if f.hasAddress {
			return map[string]any{"added": false, "adapter": "Ethernet"}, nil
		}
		f.hasAddress = true
		return map[string]any{"added": true, "adapter": "Ethernet"}, nil
	case "AddAlias":
		if f.aliasFails > 0 {
			f.aliasFails--
			return nil, errors.New("netdom refused the name")
		}
		return map[string]any{"alias": "FS01", "on": "FS02"}, nil
	case "ReadNames":
		return f.names, nil
	case "Shutdown":
		if f.shutFails {
			return nil, errors.New("Access is denied.(5)")
		}
	case "AddNames", "RemoveNames":
		f.spns = append(f.spns, fmt.Sprint(mode, req["spns"]))
		if f.namesFail && mode == "AddNames" || f.namesStay && mode == "RemoveNames" {
			return nil, errors.New("access is denied")
		}
	case "ReadAlias":
		return map[string]any{"present": f.aliasPresent}, nil
	case "RemoveAlias":
		if f.removeFails {
			return nil, errors.New("netdom could not reach the domain")
		}
		if f.aliasAbsent {
			return map[string]any{"absent": true}, nil
		}
	case "ReadTarget":
		list := []any{map[string]any{"address": "10.0.20.12", "adapter": "Ethernet"}}
		if f.hasAddress {
			list = append(list, map[string]any{"address": "10.0.20.11", "adapter": "Ethernet"})
		}
		return map[string]any{"address": "10.0.20.12", "addresses": list}, nil
	}
	return map[string]any{}, nil
}

func (f *ffFake) DNSRead(server string, items []cxDNSItem) ([]cxDNSPreview, error) {
	return []cxDNSPreview{{Key: items[0].Key, Changes: []cxDNSChange{{Op: "remove", Type: "A", Zone: "example.com", Name: "fs01", Data: "10.0.20.11"}, {Op: "add", Type: "A", Zone: "example.com", Name: "fs01", Data: "10.0.20.12"}}}}, nil
}

func (f *ffFake) DNSApply(server string, changes []cxDNSChange) ([]cxDNSChange, error) {
	f.mu.Lock()
	f.dnsApply = append(f.dnsApply, changes)
	lost := f.dnsLost
	f.dnsLost = false
	f.mu.Unlock()
	if lost {
		return nil, errors.New("the connection to the DNS server was lost")
	}
	out := append([]cxDNSChange(nil), changes...)
	for i := range out {
		out[i].State = "done"
	}
	return out, nil
}

func ffTestJob() ffJob {
	return ffJob{Name: "File server", Source: "fs01.example.com", Target: "fs02.example.com", Minutes: 10,
		Items: []ffItem{{Share: "Data", Path: `D:\Data`, DestPath: `E:\Data`, DestName: "Data", Access: []ffAccess{{Account: "Everyone", Type: "Allow", Right: "Read"}}},
			{Path: `D:\Archive`, DestPath: `E:\Archive`}}}
}

func TestFileJobChecksRefuseUnsafeJobs(t *testing.T) {
	cases := map[string]func(j *ffJob){
		"address":     func(j *ffJob) { j.Source = "10.0.0.5" },
		"same":        func(j *ffJob) { j.Target = "FS01" },
		"system":      func(j *ffJob) { j.Items[0].Path = `C:\Windows\Temp` },
		"overlap":     func(j *ffJob) { j.Items[1].DestPath = `E:\Data\Old` },
		"dest root":   func(j *ffJob) { j.Items[0].DestPath = `E:\` },
		"admin share": func(j *ffJob) { j.Items[0].DestName = "ADMIN$" },
		"no folders":  func(j *ffJob) { j.Items = nil },
		"minutes":     func(j *ffJob) { j.Minutes = 5000 },
		"dns + address": func(j *ffJob) {
			j.Failover = ffFailover{TakeAddress: true, Address: "10.0.20.11/24", Name: "dns", DNSServer: "dc01"}
		},
		"bad mask": func(j *ffJob) { j.Failover = ffFailover{TakeAddress: true, Address: "10.0.20.11/255.0.255.0"} },
	}
	for name, change := range cases {
		j := ffTestJob()
		change(&j)
		if err := ffCheckJob(&j, "ADMIN01"); err == nil {
			t.Errorf("%s: expected a refusal", name)
		}
	}
	j := ffTestJob()
	j.Failover = ffFailover{TakeAddress: true, Address: "10.0.20.11 255.255.255.0", Name: "alias"}
	if err := ffCheckJob(&j, "ADMIN01"); err != nil {
		t.Fatal(err)
	}
	if j.Failover.Address != "10.0.20.11/24" || j.Items[1].Name != "Archive" {
		t.Fatalf("address %q name %q", j.Failover.Address, j.Items[1].Name)
	}
	j = ffTestJob()
	j.Target = "admin01"
	if err := ffCheckJob(&j, "ADMIN01"); err != nil || j.Target != "" {
		t.Fatalf("this computer as target: %v %q", err, j.Target)
	}
}

func TestFileJobPlanSharesOnlyAtFailover(t *testing.T) {
	j := ffTestJob()
	_ = ffCheckJob(&j, "ADMIN01")
	var p struct {
		Shares []struct {
			DestName string `json:"destName"`
		} `json:"shares"`
		ContinueOnFailure bool `json:"continueOnFailure"`
		SkipCopy          bool `json:"skipCopy"`
	}
	_ = json.Unmarshal(ffEnginePlan(j, false, false), &p)
	if p.Shares[0].DestName != "" || !p.ContinueOnFailure {
		t.Fatalf("a sync must not share and must keep going: %+v", p)
	}
	_ = json.Unmarshal(ffEnginePlan(j, true, true), &p)
	if p.Shares[0].DestName != "Data" || p.Shares[1].DestName != "" || p.ContinueOnFailure || !p.SkipCopy {
		t.Fatalf("failover plan: %+v", p)
	}
}

func TestFileJobSchedulesAndBacksOff(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	j := ffJob{Minutes: 15}
	if !ffDue(j, now) {
		t.Fatal("a new job is due")
	}
	if got := ffNextAfter(j, now, true); got.Sub(now) != 15*time.Minute {
		t.Fatal(got)
	}
	j.Failures = 1
	if got := ffNextAfter(j, now, false); got.Sub(now) != 5*time.Minute {
		t.Fatal(got)
	}
	j.Failures = 3
	if got := ffNextAfter(j, now, false); got.Sub(now) != 15*time.Minute {
		t.Fatalf("never later than the interval: %v", got.Sub(now))
	}
	j.Paused = true
	if ffDue(j, now) {
		t.Fatal("paused")
	}
}

func TestFileJobCopiesFailsOverAndUndoes(t *testing.T) {
	dir := t.TempDir()
	fake := &ffFake{}
	r := newFFRunner(filepath.Join(dir, "file-jobs.json"), fake)
	job := ffTestJob()
	job.SourceUser = `EXAMPLE\admin`
	job.Failover = ffFailover{Shutdown: true, TakeAddress: true, Address: "10.0.20.11/24", Name: "alias"}
	saved, err := r.Save(job, &ffCreds{SourcePassword: "secret-pass"}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Preview(saved.ID, false); err == nil {
		t.Fatal("no failover before the first copy")
	}
	if due := r.Due(); len(due) != 1 {
		t.Fatalf("due %v", due)
	}
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	v := r.View()[0]
	if v.State != "insync" || !v.Items[0].Synced || v.TotalFiles != 20 {
		t.Fatalf("after sync: %+v", v)
	}
	// A repeat copy tells the engine the folder is its own.
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	if last := fake.plans[len(fake.plans)-1]; last["shares"].([]any)[0].(map[string]any)["previouslySynced"] != true {
		t.Fatalf("repeat copy plan %v", last)
	}
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps) != 4 || p.Confirm != "FS01" {
		t.Fatalf("steps %+v", p.Steps)
	}
	if err := r.StartFailover(saved.ID, "wrong", "FS01", nil); err == nil {
		t.Fatal("a changed hash must be refused")
	}
	if err := r.StartFailover(saved.ID, p.Hash, "FS09", nil); err == nil {
		t.Fatal("a wrong confirmation must be refused")
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "fs01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	if err := r.Forget(saved.ID); err != nil || len(r.View()) != 1 || r.View()[0].Undo == nil || !r.View()[0].NeedsPass {
		t.Fatalf("forget must clear passwords and keep the job: %v", err)
	}
	r.mu.Lock()
	r.creds[saved.ID] = ffCreds{SourcePassword: "secret-pass"}
	r.mu.Unlock()
	v = r.View()[0]
	if v.State != "failedover" || v.Undo == nil || v.Undo.Address != "10.0.20.11/24" || v.Undo.Alias != "FS01" || len(v.Undo.Shares) != 1 {
		t.Fatalf("after failover: %+v undo %+v", v.State, v.Undo)
	}
	if r.Due() != nil && len(r.Due()) != 0 {
		t.Fatal("a failed-over job never copies")
	}
	if err := r.Delete(saved.ID, saved.Name); err == nil {
		t.Fatal("delete must refuse a failed-over job")
	}
	done = make(chan struct{})
	if err := r.StartUndo(saved.ID, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	v = r.View()[0]
	if v.State == "failedover" || v.Undo != nil || v.UndoneAt.IsZero() {
		t.Fatalf("after undo: %+v", v)
	}
	want := []string{"Shutdown", "Probe", "ReadTarget", "TakeAddress", "ReadAlias", "AddAlias", "RemoveAlias", "ReleaseAddress", "Unshare"}
	if strings.Join(fake.calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls %v", fake.calls)
	}
	// No password on disk.
	r2 := newFFRunner(filepath.Join(dir, "file-jobs.json"), fake)
	if len(r2.jobs) != 1 || !r2.View()[0].NeedsPass {
		t.Fatal("a reloaded job needs its password again")
	}
	data, _ := json.Marshal(r2.jobs)
	if strings.Contains(string(data), "secret-pass") {
		t.Fatal("password saved")
	}
}

func TestFileJobFailoverWithTheOldServerDownAndDNS(t *testing.T) {
	fake := &ffFake{}
	r := newFFRunner("", fake)
	job := ffTestJob()
	job.Failover = ffFailover{Shutdown: true, Name: "dns", DNSServer: "dc01.example.com"}
	lookups := 0
	r.lookup = func(string) ([]string, error) { lookups++; return []string{"10.0.20.11"}, nil }
	if ffDNSZone(job) != "example.com" {
		t.Fatalf("zone from the old server's name: %q", ffDNSZone(job))
	}
	saved, err := r.Save(job, nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	_ = r.RunSync(saved.ID)
	p, err := r.Preview(saved.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Steps {
		if s.ID == "shutdown" {
			t.Fatal("no shutdown when the old server is down")
		}
	}
	if len(p.DNS) != 2 {
		t.Fatalf("dns %+v", p.DNS)
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	if fake.plans[len(fake.plans)-1]["skipCopy"] != true {
		t.Fatal("the old server is down: no final copy")
	}
	v := r.View()[0]
	if v.State != "failedover" || len(v.Undo.DNS) != 2 || v.Undo.DNS[1].Op != "remove" || v.Undo.DNS[1].Data != "10.0.20.12" {
		t.Fatalf("undo %+v", v.Undo)
	}
}

func TestFileJobFailedSyncKeepsCopiedFolders(t *testing.T) {
	fake := &ffFake{syncFail: true}
	r := newFFRunner("", fake)
	saved, _ := r.Save(ffTestJob(), nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	v := r.View()[0]
	if v.State != "failed" || v.Failures != 1 || v.NextSync.Sub(v.LastTry) > 6*time.Minute {
		t.Fatalf("after failed sync: %+v", v)
	}
	// The folder the stopped copy began writing is the job's own: the next
	// copy continues it instead of refusing a folder that is not empty.
	_ = r.RunSync(saved.ID)
	if last := fake.plans[len(fake.plans)-1]; last["shares"].([]any)[0].(map[string]any)["previouslySynced"] != true {
		t.Fatalf("a part-copied folder was not kept as the job's own: %v", last)
	}
}

// TestFileFailoverScriptUsesOnlyRemoting keeps Invoke-FileFailover.ps1 to
// PowerShell remoting and built-in tools: no shells, encoded commands,
// delegation, services, tasks, WMI process starts or TrustedHosts changes,
// and it never removes files.
func TestFileFailoverScriptUsesOnlyRemoting(t *testing.T) {
	body, err := os.ReadFile("Invoke-FileFailover.ps1")
	if err != nil {
		t.Fatal(err)
	}
	code := []string{}
	for _, line := range strings.Split(string(body), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			code = append(code, strings.ToLower(line))
		}
	}
	text := strings.Join(code, "\n")
	for _, bad := range []string{"cmd.exe", "cscript", "wscript", "-encodedcommand", "credssp", "new-service", "sc.exe", "register-scheduledtask", "schtasks", "win32_process", "invoke-wmimethod", "trustedhosts", "remove-item", "copy-item", "add-type", "-executionpolicy bypass"} {
		if strings.Contains(text, bad) {
			t.Errorf("Invoke-FileFailover.ps1 contains %q", bad)
		}
	}
	for _, need := range []string{"invoke-command", "get-kerberosremoting", "skipassource", "remove-smbshare"} {
		if !strings.Contains(text, need) {
			t.Errorf("Invoke-FileFailover.ps1 lacks %q", need)
		}
	}
}

func TestFileJobPartFailoverHoldsCopies(t *testing.T) {
	now := time.Now()
	j := ffTestJob()
	if !ffDue(j, now) {
		t.Fatal("a new job is due")
	}
	j.Undo = &ffUndo{Shares: []string{"Data"}}
	j.FailoverError = "The address step failed."
	if ffDue(j, now) {
		t.Fatal("a failover stopped part way must hold copies until Undo")
	}
}

func TestFileJobLimitsCopiesBandwidthAndServerChanges(t *testing.T) {
	fake := &ffFake{syncFail: true}
	r := newFFRunner("", fake)
	r.global = func() vmThrottleSchedule { return vmThrottleSchedule{LimitMbps: 40} }
	saved, _ := r.Save(ffTestJob(), nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	if got := fake.plans[len(fake.plans)-1]["bandwidthMbps"]; got != float64(40) {
		t.Fatalf("the global limit was not applied: %v", got)
	}
	// A folder a failed copy began writing keeps the servers fixed.
	j := r.View()[0].ffJob
	j.Target = "fs03.example.com"
	if _, err := r.Save(j, nil, "ADMIN01"); err == nil {
		t.Fatal("the new server changed after a copy began writing")
	}
	// Copies started by hand keep to the limit of copies at once.
	r.mu.Lock()
	for i := 0; i < ffMaxAtOnce; i++ {
		r.active[fmt.Sprintf("busy%d", i)] = &ffActivity{Kind: "sync"}
	}
	r.mu.Unlock()
	if err := r.RunSync(saved.ID); err == nil {
		t.Fatal("a copy started past the limit of copies at once")
	}
}

func TestFileJobRetriedFailoverKeepsEarlierChanges(t *testing.T) {
	fake := &ffFake{aliasFails: 1}
	r := newFFRunner(filepath.Join(t.TempDir(), "file-jobs.json"), fake)
	job := ffTestJob()
	job.Failover = ffFailover{TakeAddress: true, Address: "10.0.20.11/24", Name: "alias"}
	saved, err := r.Save(job, &ffCreds{}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	for try := 0; try < 2; try++ {
		p, err := r.Preview(saved.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
			t.Fatal(err)
		}
		<-done
		if try == 0 {
			if err := r.Delete(saved.ID, saved.Name); err == nil || !strings.Contains(err.Error(), "part way") {
				t.Fatalf("delete must refuse a job whose failover stopped part way: %v", err)
			}
		}
	}
	v := r.View()[0]
	if v.State != "failedover" || v.Undo == nil || v.Undo.Address != "10.0.20.11/24" || v.Undo.Alias != "FS01" {
		t.Fatalf("a retry must keep the address the first try took: %+v %+v", v.State, v.Undo)
	}
}

func TestFileJobDNSRetryKeepsTheOldAddress(t *testing.T) {
	fake := &ffFake{}
	r := newFFRunner("", fake)
	job := ffTestJob()
	job.Failover = ffFailover{Name: "dns", DNSServer: "dc01.example.com"}
	answer := "10.0.20.11"
	r.lookup = func(string) ([]string, error) { return []string{answer}, nil }
	saved, _ := r.Save(job, nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	if p, err := r.Preview(saved.ID, true); err != nil || len(p.DNS) != 2 {
		t.Fatalf("first preview %v %+v", err, p)
	}
	// The A record already moved: the name now gives the new address.
	answer = "10.0.20.12"
	r.mu.Lock()
	r.findLocked(saved.ID).FailoverError = "A PTR change failed."
	r.mu.Unlock()
	if got := r.View()[0].SourceAddress; got != "10.0.20.11" {
		t.Fatalf("kept address %q", got)
	}
	p, err := r.Preview(saved.ID, true)
	if err != nil || p.DNSNote != "" || len(p.DNS) != 2 {
		t.Fatalf("retry preview %v %+v", err, p)
	}
	r.mu.Lock()
	r.findLocked(saved.ID).Undo = &ffUndo{DNS: []cxDNSChange{{Op: "add", Type: "A", Zone: "example.com", Name: "fs01", Data: "10.0.20.11"}}}
	r.mu.Unlock()
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	if u := r.View()[0].Undo; u == nil || len(u.DNS) != 3 || u.DNS[2].Data != "10.0.20.11" || u.DNS[2].Op != "add" {
		t.Fatalf("a retry must keep the first try's DNS undo: %+v", u)
	}
	fresh := ffTestJob()
	fresh.Source = "fs01"
	fresh.Failover = ffFailover{Name: "dns", DNSServer: "dc01"}
	r2 := newFFRunner("", &ffFake{})
	r2.lookup = r.lookup
	saved2, err := r2.Save(fresh, nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	_ = r2.RunSync(saved2.ID)
	if p, err := r2.Preview(saved2.ID, true); p == nil || !strings.Contains(p.DNSNote, "zone") {
		t.Fatalf("a short name with no zone must say so: %v %+v", err, p)
	}
}

func TestFileJobDeleteNeedsTheJobsName(t *testing.T) {
	r := newFFRunner("", &ffFake{})
	saved, err := r.Save(ffTestJob(), nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"", "wrong", strings.ToUpper(saved.Name) + "x"} {
		if err := r.Delete(saved.ID, c); err == nil {
			t.Fatalf("delete accepted confirmation %q", c)
		}
	}
	if err := r.Delete(saved.ID, saved.Name); err != nil || len(r.View()) != 0 {
		t.Fatalf("delete with the name: %v", err)
	}
}

func TestFileJobOfflineFailoverNamesIncompleteFolders(t *testing.T) {
	r := newFFRunner("", &ffFake{})
	saved, _ := r.Save(ffTestJob(), nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	r.mu.Lock()
	j := r.findLocked(saved.ID)
	j.Items[0].Synced = false
	r.mu.Unlock()
	if _, err := r.Preview(saved.ID, true); err == nil || !strings.Contains(err.Error(), j.Items[0].Name) {
		t.Fatalf("offline failover must refuse a folder never copied: %v", err)
	}
	if _, err := r.Preview(saved.ID, false); err != nil {
		t.Fatalf("a failover with a final copy copies it then: %v", err)
	}
	r.mu.Lock()
	j.Items[0].Synced, j.Items[0].Status = true, "failed"
	r.mu.Unlock()
	p, err := r.Preview(saved.ID, true)
	if err != nil || !strings.Contains(strings.Join(p.Notes, " "), "did not finish") {
		t.Fatalf("partial folder note %v %+v", err, p)
	}
	for _, st := range []string{"canceled", "waiting"} {
		r.mu.Lock()
		j.Items[0].Status, j.Items[0].FailedFiles = st, 0
		r.mu.Unlock()
		if c, err := r.Preview(saved.ID, true); err != nil || !strings.Contains(strings.Join(c.Notes, " "), "did not finish") {
			t.Fatalf("a %s copy must be named as not finished: %v %+v", st, err, c)
		}
	}
	r.mu.Lock()
	j.Items[0].Status = "succeeded"
	r.mu.Unlock()
	if q, _ := r.Preview(saved.ID, true); q.Hash == p.Hash {
		t.Fatal("approving a list of incomplete folders must not approve another")
	}
	// A copy that runs after the preview and leaves a folder part copied
	// voids the approval, even though the cached preview is unchanged.
	q, _ := r.Preview(saved.ID, true)
	r.mu.Lock()
	j.Items[0].Status = "failed"
	r.mu.Unlock()
	if err := r.StartFailover(saved.ID, q.Hash, "FS01", nil); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("failover must recheck the job against the approved list: %v", err)
	}
	r.mu.Lock()
	busy := r.active[saved.ID] != nil
	r.mu.Unlock()
	if busy {
		t.Fatal("a refused failover must leave the job idle")
	}
}

func TestFileJobHeldSourcePasswordOnlyForTheSameServerAndUser(t *testing.T) {
	r := newFFRunner("", &ffFake{})
	job := ffTestJob()
	job.SourceUser = `EXAMPLE\copy`
	saved, err := r.Save(job, &ffCreds{SourcePassword: "pw"}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.HeldSourcePassword(saved.ID, saved.Source, `example\COPY`); got != "pw" {
		t.Fatalf("held %q", got)
	}
	if r.HeldSourcePassword(saved.ID, "other.example.com", saved.SourceUser) != "" || r.HeldSourcePassword(saved.ID, saved.Source, `EXAMPLE\other`) != "" {
		t.Fatal("a held password must never go to another server or user")
	}
}

func TestFileJobDNSFailoverUsesTheOldServersIPv4Address(t *testing.T) {
	if got := ffFirstIPv4([]string{"fe80::1", "2001:db8::5", "10.0.20.12", "10.0.20.11"}, "10.0.20.12"); got != "10.0.20.11" {
		t.Fatalf("first IPv4 not the new server's: %q", got)
	}
	if got := ffFirstIPv4([]string{"2001:db8::5"}, "10.0.20.12"); got != "" {
		t.Fatalf("no IPv4: %q", got)
	}
	fake := &ffFake{}
	r := newFFRunner("", fake)
	job := ffTestJob()
	job.Failover = ffFailover{Shutdown: true, Name: "dns", DNSServer: "dc01.example.com"}
	r.lookup = func(string) ([]string, error) { return []string{"2001:db8::5"}, nil }
	saved, err := r.Save(job, nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	_ = r.RunSync(saved.ID)
	p, err := r.Preview(saved.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.DNS) != 0 || !strings.Contains(p.DNSNote, "IPv4") {
		t.Fatalf("an IPv6-only answer must not become the A record's old address: %+v %q", p.DNS, p.DNSNote)
	}
	if r.View()[0].SourceAddress != "" {
		t.Fatal("no address saved")
	}
	r.lookup = func(string) ([]string, error) { return []string{"2001:db8::5", "10.0.20.11"}, nil }
	p, err = r.Preview(saved.ID, true)
	if err != nil || len(p.DNS) != 2 {
		t.Fatalf("dns %+v %v", p.DNS, err)
	}
}

func TestFileJobFolderWithSeveralSharesIsCopiedOnceAndSharedUnderEveryName(t *testing.T) {
	j := ffTestJob()
	j.Items[0].AlsoShares = []ffShareDef{{Name: "Data2", Access: []ffAccess{{Account: "Everyone", Type: "Allow", Right: "Read"}}}}
	if err := ffCheckJob(&j, "ADMIN01"); err != nil {
		t.Fatal(err)
	}
	if j.Items[0].AlsoShares[0].DestName != "Data2" {
		t.Fatal("the other share keeps its own name")
	}
	clash := ffTestJob()
	clash.Items[0].AlsoShares = []ffShareDef{{Name: "Data"}}
	if ffCheckJob(&clash, "ADMIN01") == nil {
		t.Fatal("two shares with one name")
	}
	admin := ffTestJob()
	admin.Items[0].AlsoShares = []ffShareDef{{Name: "D$"}}
	if ffCheckJob(&admin, "ADMIN01") == nil {
		t.Fatal("an administrative share is never created")
	}
	count := func(plan []byte) (all, only int) {
		var p struct {
			Shares []struct {
				Name      string `json:"name"`
				ShareOnly bool   `json:"shareOnly"`
				DestPath  string `json:"destPath"`
			} `json:"shares"`
		}
		_ = json.Unmarshal(plan, &p)
		for _, s := range p.Shares {
			all++
			if s.ShareOnly {
				only++
				if s.DestPath != `E:\Data` {
					t.Fatalf("shared on the folder's copy: %+v", s)
				}
			}
		}
		return
	}
	if all, only := count(ffEnginePlan(j, false, false)); all != 2 || only != 0 {
		t.Fatalf("copies copy each folder once: %d %d", all, only)
	}
	if all, only := count(ffEnginePlan(j, true, false)); all != 3 || only != 1 {
		t.Fatalf("failover shares the folder under both names: %d %d", all, only)
	}
	folder := j
	folder.Items = append([]ffItem(nil), j.Items...)
	folder.Items[0].DestName = ""
	if _, only := count(ffEnginePlan(folder, true, false)); only != 0 {
		t.Fatal("a folder not shared on the new server is not shared under its other names either")
	}
	plain := ffTestJob()
	if ffFailoverHash(plain, false, nil) == ffFailoverHash(j, false, nil) {
		t.Fatal("the approval covers the other shares")
	}

	fake := &ffFake{}
	r := newFFRunner("", fake)
	saved, err := r.Save(j, nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	_ = r.RunSync(saved.ID)
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	v := r.View()[0]
	if v.State != "failedover" || !v.Items[0].AlsoShares[0].CreatedShare || len(v.Undo.Shares) != 2 {
		t.Fatalf("both shares made and undone together: %s %+v %+v", v.State, v.Items[0].AlsoShares, v.Undo)
	}
}

// ffPeekEngine reads the saved jobs file while the copy runs, as a restart
// part way through would find it.
type ffPeekEngine struct {
	ffFake
	path   string
	during []string
}

func (f *ffPeekEngine) Engine(ctx context.Context, j ffJob, mode string, plan []byte, c ffCreds, line func(string)) ([]byte, int, error) {
	if mode == "Sync" {
		line(`@@MIGRATE@@{"event":"share","share":"` + j.Items[0].Name + `","status":"copying"}`)
		data, _ := os.ReadFile(f.path)
		f.during = append(f.during, string(data))
	}
	return f.ffFake.Engine(ctx, j, mode, plan, c, line)
}

func TestFileJobRepeatCopySavesItsUnfinishedStateFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file-jobs.json")
	fake := &ffPeekEngine{path: path}
	r := newFFRunner(path, fake)
	saved, err := r.Save(ffTestJob(), &ffCreds{}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := r.RunSync(saved.ID); err != nil {
			t.Fatal(err)
		}
	}
	if len(fake.during) != 2 {
		t.Fatalf("peeks %d", len(fake.during))
	}
	// The second pass: the folder was copied before, yet the file on disk
	// must say this pass is unfinished while it runs.
	r2 := newFFRunner("", &ffFake{})
	if err := os.WriteFile(path+".peek", []byte(fake.during[1]), 0600); err != nil {
		t.Fatal(err)
	}
	r2.path = path + ".peek"
	r2.load()
	if len(r2.jobs) != 1 || !ffInterruptedStatus(r2.jobs[0].Items[0].Status) {
		t.Fatalf("saved during the repeat copy: %s", fake.during[1])
	}
}

func TestFileJobCheckNeverClearsAnUnfinishedCopy(t *testing.T) {
	r := newFFRunner("", &ffFake{})
	saved, err := r.Save(ffTestJob(), &ffCreds{}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	job := r.findLocked(saved.ID)
	if job.Items[0].Unfinished {
		t.Fatal("a copy that succeeded is finished")
	}
	// A repeat copy stopped part way, then a check reports "ready".
	job.Items[0].Unfinished = true
	job.Items[0].Status = "ready"
	_, partial := ffIncompleteItems(*job)
	r.mu.Unlock()
	if len(partial) != 1 {
		t.Fatalf("partial %v", partial)
	}
}

func TestFileJobFailoverKeepsAShareItMadeBeforeTheEngineStops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file-jobs.json")
	fake := &ffFake{dieAfterShare: true}
	r := newFFRunner(path, fake)
	saved, err := r.Save(ffTestJob(), &ffCreds{}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	// What a restart reads back from disk.
	again := newFFRunner(path, &ffFake{})
	v := again.View()[0]
	if v.Undo == nil || len(v.Undo.Shares) != 1 || v.Undo.Shares[0] != "Data" || v.Undo.SharePaths[0] != `E:\Data` {
		t.Fatalf("the share made before the engine stopped must be kept for Undo: %+v", v.Undo)
	}
	if !v.Items[0].CreatedShare {
		t.Fatal("a new failover must know the share is this job's")
	}
	again.mu.Lock()
	job := *again.findLocked(saved.ID)
	again.mu.Unlock()
	var plan map[string]any
	_ = json.Unmarshal(ffEnginePlan(job, true, false), &plan)
	if sh := plan["shares"].([]any)[0].(map[string]any); sh["createdShare"] != true {
		t.Fatalf("the retry's plan must pass the share as ours: %+v", sh)
	}
}

func TestFileJobFailoverNeverClaimsAShareItDidNotMake(t *testing.T) {
	fake := &ffFake{dieAfterShare: true, shareTaken: true}
	r := newFFRunner(filepath.Join(t.TempDir(), "file-jobs.json"), fake)
	saved, _ := r.Save(ffTestJob(), &ffCreds{}, "ADMIN01")
	_ = r.RunSync(saved.ID)
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	v := r.View()[0]
	if v.Items[0].CreatedShare || (v.Undo != nil && len(v.Undo.Shares) > 0) {
		t.Fatalf("a share that was already there must never be taken as this job's: %+v %+v", v.Items[0], v.Undo)
	}
}

func TestFileJobFailedOverFoldersStayReservedAndUnfinishedChangesTheApproval(t *testing.T) {
	r := newFFRunner("", &ffFake{})
	saved, err := r.Save(ffTestJob(), nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	j := r.findLocked(saved.ID)
	j.FailedOverAt = r.now()
	r.mu.Unlock()
	other := ffTestJob()
	other.Name = "Second"
	other.Items = other.Items[:1]
	other.Items[0].DestPath = saved.Items[0].DestPath + `\New`
	if _, err := r.Save(other, nil, "ADMIN01"); err == nil {
		t.Fatal("a failed-over job's folders must stay reserved while Undo can resume its copies")
	}
	r.mu.Lock()
	j.FailedOverAt = time.Time{}
	for i := range j.Items {
		j.Items[i].Synced, j.Items[i].Status = true, "succeeded"
	}
	before := ffFailoverHash(*j, true, nil)
	j.Items[0].Unfinished = true
	after := ffFailoverHash(*j, true, nil)
	r.mu.Unlock()
	if before == after {
		t.Fatal("an unfinished copy must change the offline failover approval")
	}
}

func TestFileJobTargetNamesMatchByComputerNotSpelling(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{{"FS02", "fs02.example.com", true}, {"fs02.example.com", "FS02.EXAMPLE.COM", true},
		{"fs02.example.com", "fs02.other.com", false}, {"FS02", "FS03", false}, {"", "FS02", false}, {"", "", true}} {
		if ffSameServer(c.a, c.b) != c.same {
			t.Errorf("%q %q: want %v", c.a, c.b, c.same)
		}
	}
	r := newFFRunner("", &ffFake{})
	first := ffTestJob()
	if _, err := r.Save(first, nil, "ADMIN01"); err != nil {
		t.Fatal(err)
	}
	other := ffTestJob()
	other.Name, other.Items = "Second", other.Items[:1]
	other.Target = "FS02"
	other.Items[0].DestPath = first.Items[0].DestPath + `\New`
	if _, err := r.Save(other, nil, "ADMIN01"); err == nil {
		t.Fatal("the same server by its full name must still reserve the first job's folders")
	}
}

func TestFileJobsShowInAllJobsAndServers(t *testing.T) {
	j := ffTestJob()
	j.ID, j.LastError = "abc", "The copy failed."
	rows := ffOverviewRows([]ffJobView{{ffJob: j, State: "failed"}, {ffJob: ffJob{ID: "d", Name: "D", Source: "FS09", FailedOverAt: time.Now()}, State: "failedover"}})
	if len(rows) != 2 || rows[0].Key != "task:files|abc" || rows[0].State != asFailed || rows[0].Reason == "" || rows[1].State != asCutOver {
		t.Fatalf("rows %+v", rows)
	}
}

func TestFileJobEditIsRefusedWhileAPartialFailoverHoldsChanges(t *testing.T) {
	r := newFFRunner("", &ffFake{})
	saved, err := r.Save(ffTestJob(), nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.findLocked(saved.ID).Undo = &ffUndo{Address: "192.0.2.10"}
	r.mu.Unlock()
	edit := saved
	edit.Name = "Renamed"
	if _, err := r.Save(edit, nil, "ADMIN01"); err == nil || !strings.Contains(err.Error(), "stopped part way") {
		t.Fatalf("an edit while a partial failover holds changes must be refused, got %v", err)
	}
	r.mu.Lock()
	r.findLocked(saved.ID).Undo = nil
	r.mu.Unlock()
	if _, err := r.Save(edit, nil, "ADMIN01"); err != nil {
		t.Fatalf("after Undo the job can change again: %v", err)
	}
}

func TestFileJobEditNeverTakesOwnershipFromTheRequest(t *testing.T) {
	r := newFFRunner("", &ffFake{})
	saved, err := r.Save(ffTestJob(), nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	j := r.findLocked(saved.ID)
	j.Items[0].Synced, j.Items[0].Owned = true, true
	r.mu.Unlock()
	edit := saved
	edit.Items = append([]ffItem(nil), saved.Items...)
	// The share was renamed on the old server and the operator moved its copy:
	// nothing matches, so the request's ownership flags must not survive.
	edit.Items[0].Name = "Renamed"
	edit.Items[0].DestPath = `E:\Elsewhere`
	edit.Items[0].Synced, edit.Items[0].Owned = true, true
	got, err := r.Save(edit, nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range got.Items {
		if strings.EqualFold(it.Name, "Renamed") && (it.Synced || it.Owned) {
			t.Fatalf("ownership came from the request: %+v", it)
		}
	}
}

func TestFileJobTargetOfAnotherDomainIsNotThisComputer(t *testing.T) {
	j := ffTestJob()
	j.Target = "fs02.beta.example"
	if err := ffCheckJob(&j, "FS02"); err != nil || j.Target != "fs02.beta.example" {
		t.Fatalf("a full name must not turn into this computer: %v %q", err, j.Target)
	}
	j = ffTestJob()
	j.Target = "fs02.beta.example"
	if err := ffCheckJob(&j, "fs02.alpha.example"); err != nil || j.Target == "" {
		t.Fatalf("another domain's server: %v %q", err, j.Target)
	}
	j = ffTestJob()
	j.Target = "FS02"
	if err := ffCheckJob(&j, "fs02"); err != nil || j.Target != "" {
		t.Fatalf("short name of this computer: %v %q", err, j.Target)
	}
}

func TestFileJobDNSRecordNameIsRelativeToItsZone(t *testing.T) {
	j := ffTestJob()
	j.Source = "fs01.branch.example.com"
	j.Failover = ffFailover{Name: "dns", DNSServer: "dc01", DNSZone: "example.com"}
	if n, err := ffDNSRecordName(j); err != nil || n != "fs01.branch" {
		t.Fatalf("got %q %v", n, err)
	}
	j.Failover.DNSZone = "other.example"
	if _, err := ffDNSRecordName(j); err == nil {
		t.Fatal("a zone that does not hold the old server must be refused")
	}
	j.Failover.DNSZone = ""
	if n, err := ffDNSRecordName(j); err != nil || n != "fs01" {
		t.Fatalf("own suffix: %q %v", n, err)
	}
}

func TestFileJobThisComputerByFullNameReservesTheSameDisks(t *testing.T) {
	r := newFFRunner("", &ffFake{})
	first := ffTestJob()
	first.Target = ""
	if _, err := r.Save(first, nil, "FS02"); err != nil {
		t.Fatal(err)
	}
	second := ffTestJob()
	second.Name = "Second"
	second.Source = "fs03.example.com"
	second.Target = "fs02.example.com"
	second.Items = []ffItem{{Path: `D:\New`, DestPath: `E:\Data\New`}}
	if _, err := r.Save(second, nil, "FS02"); err == nil {
		t.Fatal("this computer named by its full name must reserve the same destination folders")
	}
}

// ffLostTake adds the address but loses TakeAddress's answer, as when the
// application or PowerShell stops part way.
type ffLostTake struct{ *ffFake }

func (f ffLostTake) Failover(ctx context.Context, j ffJob, mode string, req map[string]any, c ffCreds) (map[string]any, error) {
	if mode == "TakeAddress" {
		f.mu.Lock()
		f.calls = append(f.calls, mode)
		f.hasAddress = true
		f.mu.Unlock()
		return nil, errors.New("the connection to the new server was lost")
	}
	return f.ffFake.Failover(ctx, j, mode, req, c)
}

func TestFileJobAddressClaimIsSavedBeforeItIsAdded(t *testing.T) {
	fake := &ffFake{}
	r := newFFRunner("", ffLostTake{fake})
	job := ffTestJob()
	job.Failover = ffFailover{TakeAddress: true, Address: "10.0.20.11/24", Name: "alias"}
	saved, _ := r.Save(job, nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	if u := r.View()[0].Undo; u == nil || u.Address != "10.0.20.11/24" {
		t.Fatalf("the claim must survive a lost answer: %+v", u)
	}
	// An address the new server had before is never claimed.
	fake2 := &ffFake{hasAddress: true}
	r2 := newFFRunner("", fake2)
	saved2, _ := r2.Save(job, nil, "ADMIN01")
	_ = r2.RunSync(saved2.ID)
	p2, _ := r2.Preview(saved2.ID, false)
	done = make(chan struct{})
	if err := r2.StartFailover(saved2.ID, p2.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	if u := r2.View()[0].Undo; u != nil && u.Address != "" {
		t.Fatalf("an address the new server already had must not be claimed: %+v", u)
	}
}

func TestFileJobDNSReadsTheOldAddressAgainForANewAttempt(t *testing.T) {
	fake := &ffFake{}
	r := newFFRunner("", fake)
	job := ffTestJob()
	job.Failover = ffFailover{Name: "dns", DNSServer: "dc01.example.com"}
	answer := "10.0.20.11"
	r.lookup = func(string) ([]string, error) { return []string{answer}, nil }
	saved, _ := r.Save(job, nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	if _, err := r.Preview(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	// Cancelled; the old server changed its address before the next try.
	answer = "10.0.20.21"
	if _, err := r.Preview(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := r.View()[0].SourceAddress; got != "10.0.20.21" {
		t.Fatalf("a new attempt must read the address again: %q", got)
	}
}

func TestFileJobStopsWhenSharePermissionsWereNotApplied(t *testing.T) {
	fake := &ffFake{notApplied: []string{`OLDSRV\\Clerks`}}
	r := newFFRunner("", fake)
	job := ffTestJob()
	job.Failover = ffFailover{Shutdown: true, TakeAddress: true, Address: "10.0.20.11/24", Name: "alias"}
	saved, _ := r.Save(job, nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	v := r.View()[0]
	if !strings.Contains(v.FailoverError, "permissions could not be applied") {
		t.Fatalf("the failover must stop on unapplied permissions: %q", v.FailoverError)
	}
	for _, m := range fake.calls {
		if m == "Shutdown" || m == "TakeAddress" || m == "AddAlias" {
			t.Fatalf("nothing after the shares may run: %v", fake.calls)
		}
	}
	if v.Undo == nil || len(v.Undo.Shares) == 0 {
		t.Fatalf("the shares made must stay recorded for Undo: %+v", v.Undo)
	}
}

type ffLostAlias struct{ *ffFake }

func (f ffLostAlias) Failover(ctx context.Context, j ffJob, mode string, req map[string]any, c ffCreds) (map[string]any, error) {
	if mode == "AddAlias" {
		f.mu.Lock()
		f.calls = append(f.calls, mode)
		f.mu.Unlock()
		return nil, errors.New("the connection was lost")
	}
	return f.ffFake.Failover(ctx, j, mode, req, c)
}

func TestFileJobAliasClaimIsSavedBeforeItIsAdded(t *testing.T) {
	fake := &ffFake{removeFails: true}
	r := newFFRunner("", ffLostAlias{fake})
	job := ffTestJob()
	job.Failover = ffFailover{Name: "alias"}
	saved, _ := r.Save(job, nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	u := r.View()[0].Undo
	if u == nil || u.Alias == "" || !u.AliasPending {
		t.Fatalf("the alias claim must survive a lost answer: %+v", u)
	}
	// A removal that fails keeps the claim.
	done = make(chan struct{})
	if err := r.StartUndo(saved.ID, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	if u := r.View()[0].Undo; u == nil || u.Alias == "" || !u.AliasPending {
		t.Fatalf("a failed removal must keep the claim: %+v", u)
	}
	// Once netdom shows the name is not there, Undo clears it.
	fake.mu.Lock()
	fake.removeFails, fake.aliasAbsent = false, true
	fake.mu.Unlock()
	done = make(chan struct{})
	if err := r.StartUndo(saved.ID, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	v := r.View()[0]
	if v.Undo != nil && v.Undo.Alias != "" {
		t.Fatalf("a pending alias must be cleared by Undo: %+v", v.Undo)
	}
	found := false
	for _, m := range fake.calls {
		found = found || m == "RemoveAlias"
	}
	if !found {
		t.Fatalf("Undo must try to remove the alias: %v", fake.calls)
	}
}

func TestFileJobNeverClaimsAnAliasTheNewServerAlreadyHas(t *testing.T) {
	// Another job's failover gave the new server the old name first.
	fake := &ffFake{aliasPresent: true}
	r := newFFRunner("", fake)
	job := ffTestJob()
	job.Failover = ffFailover{Name: "alias"}
	saved, _ := r.Save(job, nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	if u := r.View()[0].Undo; u != nil && u.Alias != "" {
		t.Fatalf("a name already there must not be claimed: %+v", u)
	}
	for _, m := range fake.calls {
		if m == "AddAlias" {
			t.Fatalf("netdom must not run for a name already there: %v", fake.calls)
		}
	}
	done = make(chan struct{})
	if err := r.StartUndo(saved.ID, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	for _, m := range fake.calls {
		if m == "RemoveAlias" {
			t.Fatalf("Undo must never remove a name this job did not add: %v", fake.calls)
		}
	}
}

func TestFileJobDNSUndoIsSavedBeforeTheServerIsAsked(t *testing.T) {
	fake := &ffFake{dnsLost: true}
	r := newFFRunner("", fake)
	job := ffTestJob()
	job.Failover = ffFailover{Name: "dns", DNSServer: "dc01.example.com"}
	r.lookup = func(string) ([]string, error) { return []string{"10.0.20.11"}, nil }
	saved, _ := r.Save(job, nil, "ADMIN01")
	_ = r.RunSync(saved.ID)
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	u := r.View()[0].Undo
	if u == nil || len(u.DNS) != 2 || !u.DNSPending {
		t.Fatalf("the DNS undo must be saved before the change: %+v", u)
	}
	if u.DNS[0].Op != "add" || u.DNS[0].Data != "10.0.20.11" {
		t.Fatalf("the old record is put back first: %+v", u.DNS)
	}
}

// A failover stopped between two steps (one done, the next not started)
// keeps its Undo after a restart.
func TestFileJobFailoverStoppedBetweenStepsCanBeUndone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file-jobs.json")
	r := newFFRunner(path, &ffFake{})
	r.jobs = []ffJob{{ID: "j1", Name: "Files", Source: "FS01", Target: "FS02",
		StepsKind: "failover", Steps: []ffStep{{ID: "share", State: "done"}, {ID: "address", State: "pending"}},
		Undo: &ffUndo{Shares: []string{"Data"}}}}
	r.mu.Lock()
	r.saveLocked()
	r.mu.Unlock()
	r2 := newFFRunner(path, &ffFake{})
	if r2.jobs[0].FailoverError == "" {
		t.Fatal("a failover stopped between steps must be marked stopped so Undo is offered")
	}
}

// Shutting the old server down is refused when this application runs on it.
func TestFileJobRefusesShuttingDownTheComputerItRunsOn(t *testing.T) {
	j := ffJob{Name: "Files", Source: "FS01", Target: "FS02"}
	j.Failover.Shutdown = true
	if err := ffCheckJob(&j, "FS01"); err == nil || !strings.Contains(err.Error(), "runs on the old server") {
		t.Fatalf("want a refusal, got %v", err)
	}
}

func TestFileJobChangedOutsideTheApplicationNeverRuns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file-jobs.json")
	r := newFFRunner(path, &ffFake{})
	saved, err := r.Save(ffTestJob(), &ffCreds{}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	// Point the copy at a Windows folder in the saved file, as code running
	// as the same user could, and mark it copied before.
	r.mu.Lock()
	j := r.findLocked(saved.ID)
	j.Items[0].DestPath = `C:\Windows\System32`
	j.Items[0].Synced, j.Items[0].Owned = true, true
	r.saveLocked()
	r.mu.Unlock()
	r2 := newFFRunner(path, &ffFake{})
	v := r2.View()[0]
	if !v.Paused || !strings.Contains(v.LastError, "no longer passes its checks") {
		t.Fatalf("a changed job must load paused with why: %+v", v)
	}
	if due := r2.Due(); len(due) != 0 {
		t.Fatalf("a changed job must not be due: %v", due)
	}
	if err := r2.SetPaused(saved.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if err := r2.RunSync(saved.ID); err == nil || !strings.Contains(err.Error(), "no longer passes its checks") {
		t.Fatalf("a changed job must not copy: %v", err)
	}
}

func TestUnreadableFileJobsAreKeptAsideNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file-jobs.json")
	bad := []byte(`{"jobs":[{"id":"x","undo":{` /* cut off */)
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	r := newFFRunner(path, &ffFake{})
	if e := r.LoadError(); !strings.Contains(e, "unreadable-") {
		t.Fatalf("the load error must name the file kept aside: %q", e)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "file-jobs.unreadable-*.json"))
	if len(matches) != 1 {
		t.Fatalf("the unreadable file must be kept aside: %v", matches)
	}
	if kept, _ := os.ReadFile(matches[0]); string(kept) != string(bad) {
		t.Fatal("the kept file must hold the original bytes")
	}
	if _, err := r.Save(ffTestJob(), &ffCreds{}, "ADMIN01"); err != nil {
		t.Fatal(err)
	}
	if kept, _ := os.ReadFile(matches[0]); string(kept) != string(bad) {
		t.Fatal("a new save must not touch the kept file")
	}
}

// A jobs file that exists but cannot be read now never starts an empty
// list that the next save would write over.
func TestFileJobsThatCannotBeReadNowAreNeverOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file-jobs.json")
	// A folder at the file's path reads with an error that is not "not found".
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	r := newFFRunner(path, &ffFake{})
	if e := r.LoadError(); e == "" {
		t.Fatal("a read error must be reported")
	}
	if _, err := r.Save(ffTestJob(), &ffCreds{}, "ADMIN01"); err == nil {
		t.Fatal("no job may be saved while the jobs file cannot be read")
	}
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		t.Fatal("the unreadable path must be left as it is")
	}
}

// A failover never starts, and never takes the old server's address, when
// the record Undo needs cannot be saved.
func TestFileJobFailoverStopsWhenItsUndoRecordCannotBeSaved(t *testing.T) {
	fake := &ffFake{}
	path := filepath.Join(t.TempDir(), "file-jobs.json")
	r := newFFRunner(path, fake)
	job := ffTestJob()
	job.Failover = ffFailover{TakeAddress: true, Address: "10.0.20.11/24", Name: "alias"}
	saved, err := r.Save(job, &ffCreds{}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	p, err := r.Preview(saved.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	// The jobs file becomes a folder: every save now fails.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := r.StartFailover(saved.ID, p.Hash, "FS01", nil); err == nil || !strings.Contains(err.Error(), "could not be saved") {
		t.Fatalf("a failover whose record cannot be saved must not start: %v", err)
	}
	for _, c := range fake.calls {
		if c == "TakeAddress" || c == "AddAlias" || c == "Shutdown" {
			t.Fatalf("nothing may change without its Undo record: %v", fake.calls)
		}
	}
	if _, err := r.Save(r.View()[0].ffJob, &ffCreds{}, "ADMIN01"); err == nil {
		t.Fatal("Save must report a failed write")
	}
}

// localhost as the old server is this computer, never the new server's own
// files read inside its remote session.
func TestFileJobLocalhostSourceIsSavedAsThisComputer(t *testing.T) {
	j := ffTestJob()
	j.Source, j.Target = "localhost", "FS02"
	if err := ffCheckJob(&j, "ADMIN01"); err != nil || j.Source != "ADMIN01" {
		t.Fatalf("localhost must be saved as this computer: %q %v", j.Source, err)
	}
	j = ffTestJob()
	j.Source = "LOCALHOST"
	if err := ffCheckJob(&j, ""); err == nil {
		t.Fatal("localhost with no known computer name must be refused")
	}
}

func TestFileFailoverRefusesADHCPAdapterBeforeAnyChange(t *testing.T) {
	data, err := os.ReadFile("Invoke-FileFailover.ps1")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	dhcp, add := strings.Index(s, "[string]$if.Dhcp -eq 'Enabled'"), strings.Index(s, "New-NetIPAddress -InterfaceAlias")
	if dhcp < 0 || add < 0 || dhcp > add {
		t.Fatal("TakeAddress must refuse a DHCP adapter before New-NetIPAddress")
	}
}

// A failover whose Undo failed part way is not shown as running on the new
// server, because Undo may already have removed shares or the address.
func TestFileJobUndoFailureIsNotShownAsFailedOver(t *testing.T) {
	j := ffJob{FailedOverAt: time.Now()}
	if got := ffStateOf(j, nil, false); got != "failedover" {
		t.Fatalf("state %q, want failedover", got)
	}
	j.FailoverError = "Undo could not put everything back."
	if got := ffStateOf(j, nil, false); got != "undofailed" {
		t.Fatalf("state %q, want undofailed", got)
	}
	if got := ffStateOf(j, &ffActivity{Kind: "undo"}, false); got != "undoing" {
		t.Fatalf("state %q while Undo runs again, want undoing", got)
	}
}

func TestFileJobFoldersRefuseWindowsAliasSpellings(t *testing.T) {
	for _, bad := range []string{`C:\Windows.\System32`, `C:\PROGRA~1\App`, `D:\Data \x`, `D:\Data\a:stream`} {
		if ffSourceFolderProblem(bad) == "" {
			t.Fatalf("source %s was accepted", bad)
		}
		if ffDestProblem(bad) == "" {
			t.Fatalf("destination %s was accepted", bad)
		}
	}
	if why := ffSourceFolderProblem(`D:\Data\Finance`); why != "" {
		t.Fatalf("a plain folder was refused: %s", why)
	}
}

// An Undo the application stopped, in a step or between two, is shown as
// Undo failed after a restart, never as a working failover.
func TestFileJobUndoInterruptedByARestartIsUndoFailed(t *testing.T) {
	for name, steps := range map[string]string{
		"in a step":     `[{"id":"alias","state":"done"},{"id":"address","state":"running"}]`,
		"between steps": `[{"id":"alias","state":"done"},{"id":"address","state":"waiting"}]`,
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "file-jobs.json")
		data := `{"jobs":[{"id":"x","failedOverAt":"2026-12-09T10:00:00Z","stepsKind":"undo","steps":` + steps + `}]}`
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		r := newFFRunner(path, &ffFake{})
		j := r.findLocked("x")
		if j == nil {
			t.Fatalf("%s: job not loaded", name)
		}
		if got := ffStateOf(*j, nil, false); got != "undofailed" {
			t.Fatalf("%s: state %q, want undofailed", name, got)
		}
	}
}

// A folder keeps the names of the files its last copy left out, since the
// message says they are listed; the next complete copy clears them.
func TestFileJobKeepsTheNamesOfFilesNotCopied(t *testing.T) {
	job := ffTestJob()
	name := job.Items[0].Name
	locked := ffFailedFile{Path: `\\FS01\Data\open.xlsx`, Code: 32, Error: "in use"}
	job.applyResult(ffEngineResult{Shares: []ffShareResult{{Name: name, Status: "failed", Message: "1 file(s) could not be copied.",
		Files: []uint64{9, 1, 7, 0, 1, 0}, Verify: &ffShareVerify{FailedFiles: []ffFailedFile{locked}}}}}, time.Now())
	if it := job.Items[0]; it.FailedFiles != 1 || len(it.NotCopied) != 1 || it.NotCopied[0] != locked {
		t.Fatalf("the file's name was not kept: %+v", it)
	}
	job.applyResult(ffEngineResult{Shares: []ffShareResult{{Name: name, Status: "succeeded",
		Files: []uint64{9, 1, 8, 0, 0, 0}, Verify: &ffShareVerify{}}}}, time.Now())
	if it := job.Items[0]; it.FailedFiles != 0 || len(it.NotCopied) != 0 {
		t.Fatalf("a complete copy still lists files: %+v", it)
	}
}

// ffFailOver runs a job's failover to its end.
func ffFailOver(t *testing.T, r *ffRunner, id string, down bool) {
	t.Helper()
	p, err := r.Preview(id, down)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	if err := r.StartFailover(id, p.Hash, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
}

// Rule 481: a copy after an Undo mirrors the old server over the files users
// saved on the new one (lab, 2026-12-26). None starts by itself, also after a
// restart, and every way to start one needs a person's confirmation.
func TestFileJobNothingCopiesAfterAnUndoUntilAllowed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file-jobs.json")
	fake := &ffFake{}
	r := newFFRunner(path, fake)
	saved, err := r.Save(ffTestJob(), nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	ffFailOver(t, r, saved.ID, false)
	done := make(chan struct{})
	if err := r.StartUndo(saved.ID, "FS01", func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	<-done
	copies := len(fake.plans)
	held := func(r *ffRunner, when string) {
		t.Helper()
		v := r.View()[0]
		if v.State != "paused" || !v.CopyHeld || v.CopyRisk == "" || !v.Paused || !v.NextSync.IsZero() || len(r.Due()) != 0 {
			t.Fatalf("%s: state %s held %v due %v", when, v.State, v.CopyHeld, r.Due())
		}
		for _, name := range []string{"", "FS09"} {
			if r.SetPaused(saved.ID, false, name) == nil || r.SyncNow(saved.ID, name) == nil {
				t.Fatalf("%s: copying started with confirmation %q", when, name)
			}
		}
		if r.RunSync(saved.ID) == nil {
			t.Fatalf("%s: a copy ran", when)
		}
		if _, err := r.Preview(saved.ID, false); err == nil || !strings.HasPrefix(err.Error(), "A final copy would delete or replace files saved on ") {
			t.Fatalf("%s: a new failover's final copy must be refused: %v", when, err)
		}
		if _, err := r.Preview(saved.ID, true); err != nil {
			t.Fatalf("%s: sharing the folders as they are copies nothing: %v", when, err)
		}
		if len(fake.plans) != copies {
			t.Fatalf("%s: the engine ran", when)
		}
	}
	held(r, "after the undo")
	r = newFFRunner(path, fake)
	held(r, "after a restart")
	// A change of the job keeps the hold and cannot lift it.
	edit := r.View()[0].ffJob
	edit.Minutes, edit.Paused, edit.UndoneAt, edit.CopyBackAt = 30, false, time.Time{}, time.Now().Add(time.Hour)
	if _, err := r.Save(edit, nil, "ADMIN01"); err != nil {
		t.Fatal(err)
	}
	held(r, "after a change")
	// An Undo by an earlier version left the job due at once.
	r.mu.Lock()
	r.jobs[0].Paused, r.jobs[0].NextSync = false, time.Now()
	r.mu.Unlock()
	held(r, "undone by an earlier version")
	if err := r.SetPaused(saved.ID, false, "fs01"); err != nil {
		t.Fatal(err)
	}
	if len(r.Due()) != 1 || r.View()[0].CopyHeld {
		t.Fatal("a confirmed start must copy")
	}
	if err := r.RunSync(saved.ID); err != nil || len(fake.plans) != copies+1 {
		t.Fatalf("the allowed copy did not run: %v", err)
	}
	if v := r.View()[0]; v.State != "insync" || v.CopyHeld {
		t.Fatalf("after the allowed copy: %+v", v.State)
	}
}

// Rule 481: once a try has copied and shared the folders, failing over again
// must not copy over what users saved since.
func TestFileJobRetriedFailoverNeverCopiesAgain(t *testing.T) {
	fake := &ffFake{aliasFails: 1}
	r := newFFRunner(filepath.Join(t.TempDir(), "file-jobs.json"), fake)
	job := ffTestJob()
	job.Failover = ffFailover{Name: "alias"}
	saved, err := r.Save(job, &ffCreds{}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	ffFailOver(t, r, saved.ID, false)
	copies := len(fake.plans)
	if v := r.View()[0]; v.State != "failoverfailed" || v.Undo == nil || !v.Undo.Copied {
		t.Fatalf("the first try should stop at the name: %s %+v", v.State, v.Undo)
	}
	// Saved by a version that did not note it.
	r.mu.Lock()
	r.jobs[0].Undo.Copied = false
	r.mu.Unlock()
	if !r.View()[0].Kept {
		t.Fatal("the page must know that the folders stay as they are")
	}
	// Nobody left the old server, so files saved there since would be missing.
	if _, err := r.Preview(saved.ID, false); err == nil || !strings.Contains(err.Error(), "Undo failover") {
		t.Fatalf("failing over again while users still have the old server: %v", err)
	}
	if v := r.View()[0]; !v.UndoFirst || !strings.Contains(v.FailoverError, "Undo failover") {
		t.Fatalf("the job must say what to do: %q", v.FailoverError)
	}
	fake.up = true
	if _, err := r.Preview(saved.ID, true); err == nil || !strings.Contains(err.Error(), "still answers") {
		t.Fatalf("an old server that answers is not down: %v", err)
	}
	fake.up = false
	if p, err := r.Preview(saved.ID, true); err != nil || !strings.Contains(p.Alert, "will be missing") {
		t.Fatalf("the preview must name the loss: %v", err)
	}
	ffFailOver(t, r, saved.ID, true)
	if v := r.View()[0]; v.State != "failedover" || len(v.Undo.Shares) == 0 {
		t.Fatalf("the second try: %s %+v", v.State, v.Undo)
	}
	if len(fake.plans) != copies {
		t.Fatal("the second try copied over the shared folders")
	}
}

// An old server that accepts the shutdown and stays on can still take files
// from users who have them open, so going on needs it off (rule 496).
func TestFileJobShutdownThatNeverEndsAsksForUndo(t *testing.T) {
	fake := &ffFake{up: true}
	r := newFFRunner(filepath.Join(t.TempDir(), "file-jobs.json"), fake)
	job := ffTestJob()
	job.Failover = ffFailover{Name: "alias", Shutdown: true}
	saved, err := r.Save(job, &ffCreds{}, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	clock := time.Now()
	r.now = func() time.Time { mu.Lock(); defer mu.Unlock(); clock = clock.Add(time.Minute * 11); return clock }
	ffFailOver(t, r, saved.ID, false)
	v := r.View()[0]
	if v.State != "failoverfailed" || !v.UndoFirst || !v.Undo.ShutDown || !strings.Contains(v.FailoverError, "may still save") {
		t.Fatalf("%s %+v %q", v.State, v.Undo, v.FailoverError)
	}
	if _, err := r.Preview(saved.ID, true); err == nil || !strings.Contains(err.Error(), "still answers") {
		t.Fatalf("it is still on: %v", err)
	}
	fake.up = false
	if p, err := r.Preview(saved.ID, true); err != nil || !strings.Contains(p.Alert, "will be missing") {
		t.Fatalf("once it is off: %v", err)
	}
}

// Rule 481: a try that made shares but whose copy did not match needs another
// copy, and the preview says what that removes before anyone confirms.
func TestFileJobRetryAfterADifferenceWarnsAboutSharedFolders(t *testing.T) {
	r := newFFRunner(filepath.Join(t.TempDir(), "file-jobs.json"), &ffFake{})
	saved, err := r.Save(ffTestJob(), nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RunSync(saved.ID); err != nil {
		t.Fatal(err)
	}
	warned := func() bool {
		p, err := r.Preview(saved.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(p.Alert, "deletes or replaces files saved there")
	}
	if warned() {
		t.Fatal("a first failover has nothing to lose there")
	}
	r.mu.Lock()
	r.jobs[0].Undo = &ffUndo{Shares: []string{"Data"}}
	r.jobs[0].FailoverError, r.jobs[0].StepsKind = "These folders still differ", "failover"
	r.jobs[0].Steps = []ffStep{{ID: "copy", State: "failed"}}
	r.mu.Unlock()
	if !warned() {
		t.Fatal("the preview must say what the second copy removes")
	}
}

// A failover's DNS record lives 5 minutes, and Undo gives the old record its
// own lifetime back (rule 489).
func TestAFailoverDNSRecordIsShortLived(t *testing.T) {
	plan := []cxDNSChange{{Op: "add", Type: "A", Name: "fs01", Data: "10.0.20.12"}, {Op: "remove", Type: "A", Name: "fs01", Data: "10.0.20.11"}}
	sent := ffShortDNS(plan)
	if sent[0].TTL != ffDNSTTL || sent[1].TTL != 0 || plan[0].TTL != 0 {
		t.Fatalf("sent %+v, plan %+v", sent, plan)
	}
	sent[0].State, sent[1].State, sent[1].TTL = "done", "done", 1200
	undo := cxDNSUndo(sent)
	if len(undo) != 2 || undo[0].Op != "add" || undo[0].TTL != 1200 || undo[1].Op != "remove" || undo[1].TTL != 0 {
		t.Fatalf("undo %+v", undo)
	}
}

// In a domain the new server's account gets the service names of the old
// name, and Undo takes away exactly those it added (rule 496).
func TestFailoverLetsTheNewServerAnswerForTheOldName(t *testing.T) {
	fake := &ffFake{names: map[string]any{"joined": true, "writable": true, "missing": []any{"cifs/fs01.example.com"}}}
	r, id := ffDNSJob(t, fake)
	p, err := r.Preview(id, true)
	if err != nil || p.NameNote != "" || p.Steps[1].ID != "signin" || p.Steps[2].ID != "name" {
		t.Fatalf("%+v %v", p, err)
	}
	run := func(start func(func()) error) {
		t.Helper()
		done := make(chan struct{})
		if err := start(func() { close(done) }); err != nil {
			t.Fatal(err)
		}
		<-done
	}
	fake.namesFail = true
	run(func(f func()) error { return r.StartFailover(id, p.Hash, p.Confirm, f) })
	v := r.View()[0]
	if v.State == "failedover" || !strings.Contains(v.FailoverError, "access is denied") || v.Undo == nil || len(v.Undo.Names) != 1 {
		t.Fatalf("a refused name stops the failover and keeps its Undo: %+v", v)
	}
	fake.namesFail = false
	if p, err = r.Preview(id, true); err != nil {
		t.Fatal(err)
	}
	run(func(f func()) error { return r.StartFailover(id, p.Hash, p.Confirm, f) })
	if v = r.View()[0]; v.State != "failedover" {
		t.Fatalf("%+v", v)
	}
	run(func(f func()) error { return r.StartUndo(id, p.Confirm, f) })
	if v = r.View()[0]; v.Undo != nil || fake.spns[len(fake.spns)-1] != "RemoveNames[cifs/fs01.example.com]" {
		t.Fatalf("undo %+v %v", v.Undo, fake.spns)
	}
}

// An old server that refuses the shutdown keeps its DNS record, so its name
// goes back to it by itself; otherwise nobody new opens the shares (lab,
// 2026-12-27, rule 496).
func TestARefusedShutdownGivesTheOldNameBack(t *testing.T) {
	for _, stays := range []bool{false, true} {
		fake := &ffFake{up: true, shutFails: true, namesStay: stays, names: map[string]any{"joined": true, "writable": true, "missing": []any{"cifs/fs01.example.com"}}}
		r, id := ffDNSJob(t, fake)
		r.mu.Lock()
		r.jobs[0].Failover.Shutdown = true
		r.mu.Unlock()
		ffFailOver(t, r, id, false)
		v := r.View()[0]
		if len(fake.spns) != 2 || fake.spns[1] != "RemoveNames[cifs/fs01.example.com]" || !v.UndoFirst || !strings.Contains(v.FailoverError, "Access is denied") {
			t.Fatalf("%v %q", fake.spns, v.FailoverError)
		}
		say := "Users still have"
		if stays {
			say = "by name fail until you undo"
		}
		if (len(v.Undo.Names) > 0) != stays || !strings.Contains(v.FailoverError, say) {
			t.Fatalf("names %v, %q", v.Undo.Names, v.FailoverError)
		}
	}
}

func TestTheOldNameNoteSaysWhyUsersCouldNotOpenShares(t *testing.T) {
	j := ffJob{Source: "FS01.example.com", Target: "FS02", Failover: ffFailover{Name: "dns"}}
	missing := []any{"cifs/fs01"}
	for want, answer := range map[string]map[string]any{
		"":                     {"joined": false},
		"FS09 (cifs/fs01)":     {"joined": true, "writable": true, "missing": missing, "others": []any{"FS09 (cifs/fs01)"}},
		"domain administrator": {"joined": true, "writable": false, "missing": missing},
	} {
		got := ffNameNote(j, answer, nil)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("want %q, got %q", want, got)
		}
	}
	if got := ffNameNote(j, nil, errors.New("no answer")); !strings.Contains(got, "no answer") {
		t.Error(got)
	}
	for _, c := range []struct {
		job  ffJob
		want string
	}{
		{j, "fs01,fs01.example.com"},
		{ffJob{Source: "FS01", Failover: ffFailover{Name: "dns", DNSZone: "example.com"}}, "fs01,fs01.example.com"},
		{ffJob{Source: "FS01", Failover: ffFailover{TakeAddress: true}}, "fs01"},
		{ffJob{Source: "FS01", Failover: ffFailover{TakeAddress: true, Name: "alias"}}, ""},
		{ffJob{Source: "10.0.20.11", Failover: ffFailover{Name: "dns"}}, ""},
		{ffJob{Source: "FS01"}, ""},
	} {
		if got := strings.Join(ffOldNames(c.job), ","); got != c.want {
			t.Errorf("%+v: %q, want %q", c.job.Failover, got, c.want)
		}
	}
}

func ffDNSJob(t *testing.T, fake *ffFake) (*ffRunner, string) {
	t.Helper()
	r := newFFRunner("", fake)
	job := ffTestJob()
	job.Failover = ffFailover{Name: "dns", DNSServer: "dc01.example.com"}
	r.lookup = func(string) ([]string, error) { return []string{"10.0.20.11"}, nil }
	saved, err := r.Save(job, nil, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	_ = r.RunSync(saved.ID)
	return r, saved.ID
}

// Rule 601: a first copy cut off by closing the application goes on by itself,
// so it is no new job; one a person stopped waits for them.
func TestFolderJobFirstCopyCutOffIsNotNew(t *testing.T) {
	job := func(status string, unfinished bool) ffJob {
		return ffJob{Items: []ffItem{{Status: "done"}, {Status: status, Unfinished: unfinished}}}
	}
	for _, c := range []struct {
		j    ffJob
		want string
	}{{job("waiting", true), "seeding"}, {job("canceled", true), "new"}, {job("", false), "new"}} {
		if got := ffStateOf(c.j, nil, false); got != c.want {
			t.Errorf("%+v: %s, want %s", c.j.Items[1], got, c.want)
		}
	}
	paused := job("waiting", true)
	paused.Paused = true
	if got := ffStateOf(paused, nil, false); got != "paused" {
		t.Errorf("a paused job: %s", got)
	}
	done := job("waiting", true)
	done.LastSync = time.Now()
	if got := ffStateOf(done, nil, false); got != "insync" {
		t.Errorf("a later copy: %s", got)
	}
}
