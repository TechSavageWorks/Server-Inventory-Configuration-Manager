package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type bkAPI struct{ rbAPI }

const bkStateJSON = `{"settings":{"server":"https://eu2-cloud.example.com","clientId":"c0ffee00-0000-4000-8000-000000000001","kept":true},"signedIn":true,"readAt":"2026-12-21T08:00:00Z",
 "counts":{"vms":3,"resources":42,"plans":5,"rmmDevices":120},"warnings":["One plan could not be read."],
 "coverage":[
  {"vm":{"key":"k1","name":"APP01","newName":"APP01","cutoverAt":"2026-12-20T15:00:00Z","hostname":"app01.example.com","ips":["192.0.2.41/24"],"macs":["00-15-5D-00-00-01"],"biosSerial":"VMware-42 01"},
   "sourceCover":[{"resourceName":"APP01","via":"vCenter","planName":"Daily servers","enabled":true,"lastSuccess":"2026-12-19T23:00:00Z"}],"newCover":[],
   "fixes":[{"planId":"p1","planName":"Daily servers","resourceId":"r9","resourceName":"APP01 (Hyper-V)","text":"APP01 on Hyper-V is not in a plan. Its old VM was in Daily servers."}],
   "problems":["The new VM has no backup plan."],"check":{"id":"bk","title":"Backed up after the cutover","status":"fail","expected":"In a plan","actual":"No plan","evidence":["Acronis resource r9 has no plan."]}},
  {"vm":{"key":"k2","name":"SQL01","cutoverAt":"2026-12-19T15:00:00Z"},"sourceCover":[],"newCover":[{"resourceName":"SQL01","via":"agent","planName":"SQL nightly","enabled":true,"lastSuccess":"2026-12-21T02:00:00Z"}],
   "check":{"id":"bk","title":"Backed up after the cutover","status":"pass","expected":"In a plan","actual":"SQL nightly"}}],
 "identity":[{"vm":{"key":"k2","name":"SQL01"},"entries":[{"source":"Acronis","name":"SQL01","kind":"agent","by":"host name SQL01","role":"new","seen":"2026-12-21T02:00:00Z"},{"source":"RMM","name":"SQL01","kind":"device","by":"BIOS serial","role":"old"}],"notes":["Two RMM devices match: remove the old one by hand."],"check":{"status":"warn"}},
  {"vm":{"key":"k3","name":"WEB01"},"entries":[],"check":{"status":"skip"}}],
 "firstRuns":[{"key":"k2","due":"2026-12-20T06:00:00Z","checkedAt":"2026-12-20T06:05:00Z","result":{"status":"pass","actual":"Backed up at 2:00 AM"}}],
 "rmm":{"file":"devices.csv","importedAt":"2026-12-21T07:00:00Z"}}`

func (a *bkAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/backups" {
		return json.Unmarshal([]byte(bkStateJSON), out)
	}
	return a.rbAPI.Get(ctx, path, out)
}

func (a *bkAPI) Post(ctx context.Context, path string, body, out any) error {
	_ = a.rbAPI.Post(ctx, path, body, out)
	if path == "/api/backups/fix" {
		if m, ok := body.(map[string]any); ok && m["hash"] == nil {
			return json.Unmarshal([]byte(`{"preview":{"title":"Add APP01 to Daily servers","steps":["Apply Daily servers to APP01 (Hyper-V)."],"hash":"h1","expected":"APP01","key":"k1","planId":"p1","resourceId":"r9"}}`), out)
		}
	}
	return nil
}

func TestBackups(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &bkAPI{}
	b := NewBackups(api)
	b.Now = func() time.Time { return time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) }
	q := make(uiThread, 64)
	b.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), b)
	u.Resize(ui.Size{W: 1366, H: 1000})
	go b.load()
	q.drain(func() bool { return b.st != nil })
	u.Layout()
	if strings.Join(b.keys, ",") != "k1,k2,k3" || b.paneKey != "k1" {
		t.Fatal(b.keys, b.paneKey)
	}
	if b.stats.Counts["fail"] != 1 || b.stats.Counts["pass"] != 1 || b.stats.Counts["vms"] != 3 {
		t.Fatal(b.stats.Counts)
	}
	if b.server.Value != "https://eu2-cloud.example.com" || !b.keep.Checked || !strings.HasPrefix(b.status.Text, "Read 2026-12-21") || !strings.HasSuffix(b.status.Text, ": 42 machines, 5 plans.") {
		t.Fatal(b.server.Value, b.status.Text)
	}
	b.rmmErr = "The file has no device column."
	if b.render(); b.rmmStatus.Text != b.rmmErr {
		t.Fatal("why an export could not be read is gone:", b.rmmStatus.Text)
	}
	b.rmmErr = ""
	b.render()
	txt := hbTexts(b)
	for _, want := range []string{"Acronis: One plan could not be read.", "Backed up after the cutover", "No plan", "Before (old VM or agent)", "Daily servers", "Now (Hyper-V VM or agent)",
		"The new VM has no backup plan.", "Add to Daily servers…", "192.0.2.41 / 255.255.255.0", "120 devices from devices.csv"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("backups lack %q:\n%s", want, txt)
		}
	}
	if BkHint(*b.byKey["k1"].cov) != "Not in a plan" || b.lastBackup(b.byKey["k2"].cov) == "Never" {
		t.Fatal("hints")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1000}, "backups")
	if got := menuFor(t, u, b.list, b.list.Selected, ""); !strings.HasPrefix(got, "Add to Daily servers…|-|Show details|Copy name|Copy row") {
		t.Fatalf("menu %s", got)
	}
	renderDocks(t, u, b.pane, b.list, ui.Size{W: 1366, H: 1000}, "backups")
	// SQL01 has its records and the first backup check.
	b.pick("k2", true)
	txt = hbTexts(b.body)
	for _, want := range []string{"Records of this VM", "New (after the cutover)", "Old (before the cutover)", "Two RMM devices match", "First backup after the cutover: ", "Backed up at 2:00 AM"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("SQL01 lacks %q:\n%s", want, txt)
		}
	}
	// The Not protected tile filters the list.
	b.stats.OnPick("fail")
	if strings.Join(b.keys, ",") != "k1" {
		t.Fatal(b.keys)
	}
	b.stats.OnPick("fail")
	if len(b.keys) != 3 {
		t.Fatal(b.keys)
	}
	// Add to plan: the preview, then the confirmation posts the hash.
	b.fix("k1", b.byKey["k1"].cov.Fixes[0])
	q.drain(func() bool { return api.last("/api/backups/fix") != nil })
	q.flush()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1000}, "backups-fix")
	// Connect sends what was typed and clears the secret.
	b.secret.SetValue("s3cret")
	b.connect("")
	q.drain(func() bool { return api.last("/api/backups/connect") != nil })
	if r := api.last("/api/backups/connect"); r["clientId"] != "c0ffee00-0000-4000-8000-000000000001" || r["secret"] != "s3cret" || r["keep"] != true {
		t.Fatal(r)
	}
	q.flush()
	if b.secret.Value != "" {
		t.Fatal("secret kept in the field")
	}
}
