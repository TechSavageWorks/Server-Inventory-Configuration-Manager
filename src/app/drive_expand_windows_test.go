package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func growTestTarget(t *testing.T) *application {
	a := &application{admin: true, computerName: "SAMPLE", token: "this-console", update: updateRuntime{appDataRoot: t.TempDir()}}
	a.volsync.loaded = true
	a.volsync.plan = &vsPlan{Source: "OLD", Agent: "source", Job: "active", Paused: true}
	a.vmReceive.receiver = &vmReceiver{folder: t.TempDir(), names: map[string]string{}, sessions: map[string]*vmReceiverSession{}}
	return a
}

func TestDriveGrowthTargetLock(t *testing.T) {
	a := growTestTarget(t)
	f := growExample(false)
	p, _ := planGrowth(f, 250*growGiB, nil)
	p.Job = "active"
	applied := 0
	engine := func(in growTargetInput) growTargetResult {
		if in.Action == "apply" {
			applied++
			if !a.volsync.expanding || a.criticalOperations != 1 || in.Plan.Bytes != p.Bytes {
				t.Fatal("unprotected write or substituted size")
			}
			after := growExample(false)
			after.Bytes = p.Bytes
			after.Parts[1].Bytes = p.Bytes
			return growTargetResult{OK: true, Facts: after}
		}
		return growTargetResult{OK: true, Facts: f}
	}
	reserve := func() growTargetResult { return a.runGrowTarget(growTargetInput{Action: "reserve", Plan: &p}, engine) }
	a.volsync.running = true
	if reserve().OK {
		t.Fatal("overlapped full pass")
	}
	a.volsync.running = false
	a.volsync.active = map[string]context.CancelFunc{"C": func() {}}
	if reserve().OK {
		t.Fatal("overlapped quick copy")
	}
	a.volsync.active = nil
	a.vmReceive.receiver.names["disk.vhdx"] = ""
	if reserve().OK {
		t.Fatal("overlapped receiver")
	}
	delete(a.vmReceive.receiver.names, "disk.vhdx")
	a.volsync.plan.Job = "other"
	if reserve().OK {
		t.Fatal("wrong job")
	}
	a.volsync.plan.Job = "active"
	f.Layout = "changed"
	if reserve().OK {
		t.Fatal("stale review")
	}
	f.Layout = p.Facts.Layout
	h := reserve()
	if !h.OK || h.Ticket == "" || !a.volsync.expanding || !a.vmReceive.receiver.expanding || reserve().OK {
		t.Fatal("missing reservation", h)
	}
	w := httptest.NewRecorder()
	a.vmReceive.receiver.open(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"base.vhdx","chunkSize":4194304,"size":4194304}`)))
	if w.Code != http.StatusLocked {
		t.Errorf("receiver returned %d: %s", w.Code, w.Body.String())
	}
	if got := a.runGrowTarget(growTargetInput{Action: "apply", Ticket: "wrong"}, engine); got.OK || applied != 0 {
		t.Fatal("accepted other ticket")
	}
	bad := p
	bad.Bytes = 5 * growGiB
	in := growTargetInput{Action: "apply", Ticket: h.Ticket, Plan: &bad}
	if got := a.runGrowTarget(in, engine); !got.OK || applied != 1 {
		t.Fatalf("%+v", got)
	}
	if a.runGrowTarget(in, engine).OK || a.volsync.expanding || a.vmReceive.receiver.expanding || a.boothere.running != "" || a.criticalOperations != 0 || !a.volsync.plan.Paused {
		t.Fatal("replay or leaked gate")
	}
	if h = reserve(); !h.OK {
		t.Fatal(h.Error)
	}
	a.growExpire(a.growGate.hold)
	if a.growGate.hold != nil || a.criticalOperations != 0 {
		t.Fatal("orphaned reservation")
	}
}
func TestDriveGrowthTargetRecoveryConsent(t *testing.T) {
	a := growTestTarget(t)
	p, _ := planGrowth(growExample(true), 250*growGiB, nil)
	engine := func(in growTargetInput) growTargetResult { return growTargetResult{OK: true, Facts: growExample(true)} }
	in := growTargetInput{Action: "reserve", Plan: &p}
	if a.runGrowTarget(in, engine).OK || a.growGate.hold != nil {
		t.Fatal("missing backup allowed")
	}
	in.Backup = true
	h := a.runGrowTarget(in, engine)
	if !h.OK {
		t.Fatal(h.Error)
	}
	unchanged := a.runGrowTarget(growTargetInput{Action: "apply", Ticket: h.Ticket}, engine)
	if unchanged.OK || a.growGate.hold != nil || a.criticalOperations != 0 {
		t.Fatal("unchanged drive reported as verified")
	}
}

func TestDriveGrowthConsoleGuards(t *testing.T) {
	a := growTestTarget(t)
	connection := vmTargetConnection{Server: "cluster.example.com", User: "operator", Password: "not-sent-to-any-browser-or-target", Platform: vmTargetScale}
	a.kvm.Set(&kvmSession{Source: vmSourceHyperCore, Server: connection.Server, API: connection})
	request := func(token, input string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/drive-expansion", strings.NewReader(input))
		r.Header.Set("X-App-Token", token)
		w := httptest.NewRecorder()
		a.handleGrowth(w, r)
		return w
	}
	if request("", `{"action":"options"}`).Code != 403 {
		t.Fatal("unauthorized request")
	}
	for _, body := range []string{`{"action":"read"}`, `{"action":"apply","confirm":true}`, `{"action":"review","target":" " }`, `{"action":"resize"}`} {
		if request(a.token, body).Code == 200 {
			t.Error(body)
		}
	}
	opts := request(a.token, `{"action":"options"}`)
	if opts.Code != 200 || !strings.Contains(opts.Body.String(), connection.Server) || strings.Contains(opts.Body.String(), connection.Password) {
		t.Fatal("unsafe connection list")
	}
	p, _ := planGrowth(growExample(true), 250*growGiB, nil)
	a.growUI.review = &growPreview{plan: p, id: "chosen", target: "_local", until: time.Now().Add(time.Minute)}
	for _, in := range []growInput{{ID: "chosen", Confirm: true}, {ID: "chosen", Backup: true}, {ID: "different", Confirm: true, Backup: true}} {
		if a.startGrowth(in) == nil {
			t.Fatal("unauthorized operation")
		}
	}
	a.growUI.review.until = time.Now().Add(-time.Second)
	if a.startGrowth(growInput{ID: "chosen", Confirm: true, Backup: true}) == nil || a.criticalOperations != 0 {
		t.Fatal("stale plan accepted")
	}
	a.serviceMode = true
	raw, _ := json.Marshal(growTargetInput{Action: "read"})
	w := httptest.NewRecorder()
	a.handleGrowthTarget(w, httptest.NewRequest("POST", "/", bytes.NewReader(raw)))
	if w.Code != 403 {
		t.Fatal("target endpoint exposed outside paired receiver")
	}
}

func TestDriveGrowthPairedService(t *testing.T) {
	f := growExample(false)
	p, _ := planGrowth(f, 250*growGiB, nil)
	var actions []string
	call := func(ctx context.Context, in growTargetInput) growTargetResult {
		actions = append(actions, in.Action)
		if in.Action == "reserve" {
			return growTargetResult{OK: true, Ticket: "opaque"}
		}
		if in.Ticket != "opaque" || in.Plan != nil {
			t.Fatal("plan resubmitted on apply")
		}
		after := growExample(false)
		after.Bytes = p.Bytes
		after.Parts[1].Bytes = p.Bytes
		return growTargetResult{OK: true, Facts: after}
	}
	if got := executeGrowth(p, false, call, nil, func(string) {}); !got.OK || strings.Join(actions, ",") != "reserve,apply" {
		t.Fatalf("%v %v", got, actions)
	}
	actions = nil
	c := &vmHyperCore{}
	p.Scale = &growScaleDisk{}
	if got := executeGrowth(p, false, call, c, func(string) {}); got.OK || strings.Join(actions, ",") != "reserve,release" {
		t.Fatal("changed Windows after failed Scale preflight")
	}
	actions = nil
	p.RecoveryBytes = growGiB
	if got := executeGrowth(p, false, call, c, func(string) {}); got.OK || len(actions) != 0 {
		t.Fatal("called target without backup consent")
	}
}

func TestDriveGrowthAlignedTargetReservation(t *testing.T) {
	a := growTestTarget(t)
	f, d := growAlignedMBR()
	p, err := planGrowth(f, 0, d)
	if err != nil {
		t.Fatal(err)
	}
	req := growTargetInput{Action: "reserve", Plan: &p}
	f.FreeBytes = 4 * growGiB
	engine := func(in growTargetInput) growTargetResult {
		if in.Action != "read" || !in.Rescan {
			t.Fatal("reservation should only reread Windows")
		}
		return growTargetResult{OK: true, Facts: f}
	}
	f.DiskBytes--
	if got := a.runGrowTarget(req, engine); got.OK || a.growGate.hold != nil {
		t.Fatal("one byte changed since review")
	}
	f.DiskBytes++
	h := a.runGrowTarget(req, engine)
	if !h.OK || h.Ticket == "" {
		t.Fatal(h.Error)
	}
	a.runGrowTarget(growTargetInput{Action: "release", Ticket: h.Ticket}, engine)
	if a.growGate.hold != nil {
		t.Fatal("drive lock held")
	}
	old := func(_ context.Context, in growTargetInput) growTargetResult {
		if in.Action != "reserve" {
			t.Fatal("legacy refusal should not apply")
		}
		return growTargetResult{Error: "Scale and Windows report different disk sizes. Rescan the guest before continuing"}
	}
	got := executeGrowth(p, false, old, &vmHyperCore{}, func(string) {})
	if got.OK || !strings.Contains(got.Error, "Update") {
		t.Fatal("the old Target Service needs an upgrade, not a rescan", got.Error)
	}
}

func TestDriveGrowthStandalone(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{`C:\Tools\Extend-Windows-Drive.exe`, nil, true},
		{`C:\Tools\EXTEND-WINDOWS-DRIVE.EXE`, nil, true},
		{"Server-Inventory-Configuration-Manager.exe", []string{"--extend-drive"}, true},
		{"Server-Inventory-Configuration-Manager.exe", nil, false},
		{"Other.exe", []string{"--apply"}, false},
	} {
		a := growTestTarget(t)
		a.openDriveWizard = growStartup(tc.name, tc.args)
		w := httptest.NewRecorder()
		a.handleIndex(w, httptest.NewRequest("GET", "/?token=this-console", nil))
		page := w.Body.String()
		if a.openDriveWizard != tc.want || w.Code != http.StatusOK || strings.Contains(page, "__OPEN_DRIVE__") ||
			strings.Contains(page, "if('yes'==='yes'){setTimeout(function(){growOpen();}") != tc.want || a.growUI.review != nil {
			t.Errorf("unexpected startup for %q %v", tc.name, tc.args)
		}
	}
}

// The only real disk fixture is a new blank VHDX on a disposable hosted
// runner. Never attach or change a disk on a developer PC or a shared host.
func TestDriveGrowthDisposableNTFS(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !isAdministrator() {
		t.Skip("requires a disposable hosted Windows runner")
	}
	image := filepath.Join(t.TempDir(), "drive-expansion.vhdx")
	disk, err := createVHDX(image, growGiB)
	if err != nil {
		t.Fatal(err)
	}
	disk.Close()
	quoted := strings.ReplaceAll(image, "'", "''")
	defer vmPowerShell(t, "if ((Get-DiskImage -ImagePath '"+quoted+"').Attached) { Dismount-DiskImage -ImagePath '"+quoted+"' | Out-Null }")
	setup := vmPowerShell(t, `
$img = Mount-DiskImage -ImagePath '`+quoted+`' -PassThru
$d = @($img | Get-Disk)
if ($d.Count -ne 1 -or $d[0].Size -ne 1GB -or $d[0].IsBoot -or $d[0].IsSystem -or
    $d[0].PartitionStyle -ne 'RAW' -or $d[0].BusType -ne 'File Backed Virtual' -or $d[0].Number -lt 1) { throw 'Unexpected fixture disk' }
$d = $d[0]
Initialize-Disk -InputObject $d -PartitionStyle GPT
$p = New-Partition -DiskNumber $d.Number -Size 256MB -AssignDriveLetter
if ($p.DiskNumber -ne $d.Number -or $p.IsSystem -or $p.IsBoot -or $p.DriveLetter -notmatch '^[D-Z]$') { throw 'Unexpected fixture partition' }
Format-Volume -Partition $p -FileSystem NTFS -NewFileSystemLabel SimmFixture -Confirm:$false | Out-Null
[Console]::Out.Write([string]$d.Number + '|' + $p.DriveLetter)`)
	parts := strings.Split(setup, "|")
	if len(parts) != 2 || !growLetter(parts[1]) {
		t.Fatalf("unexpected setup result %q", setup)
	}
	number, err := strconv.Atoi(parts[0])
	if err != nil || number < 1 {
		t.Fatalf("invalid fixture disk %q", setup)
	}
	a := growTestTarget(t)
	a.powerShellPath = powershellPath()
	read := a.growScript(growTargetInput{Action: "read", Letter: parts[1], Rescan: true})
	f := read.Facts
	if !read.OK || f.Block != "" || f.System || f.Disk != number || f.Letter != parts[1] || f.Bytes != 256*growMiB || f.DiskBytes != growGiB {
		t.Fatalf("fixture read failed: %+v", read)
	}
	marker := parts[1] + `:\simm-fixture.txt`
	if err := os.WriteFile(marker, []byte("keep this file"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := planGrowth(f, 512*growMiB, nil)
	if err != nil || plan.RecoveryBytes != 0 || plan.DiskBytes != growGiB {
		t.Fatalf("unexpected plan: %+v, %v", plan, err)
	}
	out := executeGrowth(plan, false, func(_ context.Context, in growTargetInput) growTargetResult {
		return a.runGrowTarget(in, a.growScript)
	}, nil, func(line string) { t.Log(line) })
	if !out.OK || out.Facts.Disk != number || out.Facts.Bytes != 512*growMiB {
		t.Fatalf("fixture extension failed: %+v", out)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "keep this file" {
		t.Fatalf("file after extension: %q, %v", b, err)
	}
}
