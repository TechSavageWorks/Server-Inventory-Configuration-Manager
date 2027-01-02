package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

const fvStateJSON = `{"folder":"D:\\Replicas","hyperV":true,
 "copies":[
  {"name":"APP01-disk0.vhdx","size":64424509440,"generation":2,"recoveryPoint":"2026-12-21T14:00:00Z","verified":true,"complete":true,"round":"r2","job":"j1",
   "machine":{"name":"APP01","cpus":4,"memoryMB":8192,"firmware":"uefi","adapters":1,"addresses":["192.0.2.20"]}},
  {"name":"APP01-disk1.vhdx","size":107374182400,"generation":2,"recoveryPoint":"2026-12-21T14:00:00Z","verified":true,"complete":true,"round":"r2","job":"j1"},
  {"name":"FILE02-disk0.vhdx","size":42949672960,"generation":1,"recoveryPoint":"2026-12-20T09:00:00Z","complete":true,"round":"r1","job":"j2"},
  {"name":"SQL03-disk0.vhdx","size":42949672960,"generation":2,"recoveryPoint":"2026-12-21T15:00:00Z","busy":true,"round":"r3"}],
 "switches":[{"name":"vSwitch-LAN","type":"External"},{"name":"Isolated","type":"Private"}],
 "failovers":[{"id":"fv1","name":"WEB01-TEST","mode":"test","copies":["WEB01-disk0.vhdx"],"recoveryPoint":"2026-12-21T12:00:00Z","started":"2026-12-21T12:30:00Z","vmId":"5a1c"}]}`

const bhStateJSON = `{"computer":"APP01-NEW","administrator":true,"folder":"D:\\Received",
 "copies":[{"name":"APP01-disk0.vhdx","size":64424509440,"complete":true,"round":"r2"}],
 "permanent":{}}`

type fvAPI struct {
	mu    sync.Mutex
	gets  []string
	posts map[string]map[string]any
}

func (a *fvAPI) Get(ctx context.Context, path string, out any) error {
	a.mu.Lock()
	a.gets = append(a.gets, path)
	a.mu.Unlock()
	switch {
	case strings.HasPrefix(path, "/api/repl/failover"):
		return json.Unmarshal([]byte(fvStateJSON), out)
	case strings.HasPrefix(path, "/api/repl/boothere"):
		return json.Unmarshal([]byte(bhStateJSON), out)
	}
	return json.Unmarshal([]byte(`{}`), out)
}

func (a *fvAPI) Post(ctx context.Context, path string, body, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	raw, _ := json.Marshal(body)
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)
	if a.posts == nil {
		a.posts = map[string]map[string]any{}
	}
	a.posts[path] = m
	return nil
}

func TestFvModel(t *testing.T) {
	if FvBaseName("APP01-disk0.vhdx") != "APP01" || FvBaseName("WEB 01_Disk 2.VHDX") != "WEB 01" {
		t.Fatal(FvBaseName("APP01-disk0.vhdx"))
	}
	if FvCopyWhy(FvCopy{Complete: true}) != "" || !strings.HasPrefix(FvCopyWhy(FvCopy{Busy: true}), "being received") {
		t.Fatal("copy why")
	}
	if FvVlanNumber(12.0) != 12 || FvVlanNumber("40") != 40 || FvVlanNumber("x") != 0 || FvVlanNumber(5000.0) != 0 {
		t.Fatal("vlan")
	}
}

func TestCopiesFailover(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	nativeuitest.LoadIcons(t)
	api := &fvAPI{}
	f := NewCopiesFailover(api)
	q := make(uiThread, 64)
	f.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 1400})
	u.Layout()
	// Before a target answers, and when it never does, the page shows no
	// words of its own and Check stays on.
	f.render()
	f.bh.render()
	if txt := hbTexts(f); strings.Contains(txt, "Reading the copies") || strings.Contains(txt, "Check the copy first") || f.bh.check.Disabled || !f.bh.prepare.Disabled {
		t.Fatal("a target that has not answered:", f.bh.check.Disabled, txt)
	}
	f.load(true, false)
	f.loadExtras()
	f.bh.load()
	q.drain(func() bool { return f.st != nil && f.bh.st != nil })
	q.flush()
	u.Layout()
	// The newest finished round is ticked for you; the busy copy is not.
	if got := strings.Join(f.checked(), ","); got != "APP01-disk0.vhdx,APP01-disk1.vhdx" {
		t.Fatal(got)
	}
	if f.name.Value != "APP01-TEST" || f.gen.Value != "2" || f.cpus.Value != "4" || f.memory.Value != "8" {
		t.Fatal(f.name.Value, f.gen.Value, f.cpus.Value, f.memory.Value)
	}
	txt := hbTexts(f)
	for _, want := range []string{"Start VMs from copies", "APP01-disk0.vhdx", "SQL03-disk0.vhdx", "being received now", "WEB01-TEST", "Make the target server the moved server", "Create the VM"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("failover lacks %q:\n%s", want, txt)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1400}, "failover")
	u.Resize(ui.Size{W: 1024, H: 1500})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 1500}, "failover-1024")
	// The boot entry's buttons wrap under one another; their first line
	// stays beside the list box.
	if at, box := f.bh.check.Bounds, f.bh.copySel.Bounds; at.Y < box.Y-1 || at.Y > box.Y+10 {
		t.Fatalf("Check at %v, the list box at %v", at, box)
	}
	u.Resize(ui.Size{W: 1366, H: 1400})
	u.Layout()
	// A test VM is confirmed for you; the request carries the ticked copies.
	req, bad := f.StartRequest()
	if bad != "" || req["mode"] != "test" || req["name"] != "APP01-TEST" || req["cpus"] != 4.0 || req["memoryMB"] != 8192.0 {
		t.Fatal(bad, req)
	}
	if cp, _ := req["copies"].([]string); len(cp) != 2 {
		t.Fatal(req["copies"])
	}
	// Production drops -TEST and wants a hand confirmation.
	f.pickMode(true)
	if f.name.Value != "APP01" {
		t.Fatal(f.name.Value)
	}
	if req, _ := f.StartRequest(); req["mode"] != "production" {
		t.Fatal(req)
	}
	// Bad input is refused before anything is sent.
	f.cpus.SetValue("0")
	if _, bad := f.StartRequest(); bad != "Type 1 to 240 virtual processors." {
		t.Fatal(bad)
	}
	f.cpus.SetValue("4")
	f.vlan.SetValue("abc")
	if _, bad := f.StartRequest(); !strings.HasPrefix(bad, "Type the VLAN") {
		t.Fatal(bad)
	}
	f.vlan.SetValue("")
	f.adapters.SetValue("9")
	if _, bad := f.StartRequest(); bad != "Type 1 to 8 network adapters." {
		t.Fatal(bad)
	}
	// The target query reaches both reads.
	f.target = "APP01-NEW"
	if f.targetQuery(false) != "?target=APP01-NEW" || f.targetQuery(true) != "&target=APP01-NEW" {
		t.Fatal(f.targetQuery(false))
	}
}
