package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// dkAPI answers GET /api/state with fictional receiver and sender data and
// each POST with the answer set for its path.
type dkAPI struct {
	mu      sync.Mutex
	state   string
	answers map[string]string
	posts   []map[string]any
}

func (a *dkAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return json.Unmarshal([]byte(a.state), out)
}

func (a *dkAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{}
	}
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	ans := a.answers[path]
	a.mu.Unlock()
	if ans == "" {
		ans = `{"ok":true}`
	}
	if out != nil {
		return json.Unmarshal([]byte(ans), out)
	}
	return nil
}

func (a *dkAPI) last(path string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.posts) - 1; i >= 0; i-- {
		if a.posts[i]["_path"] == path {
			return a.posts[i]
		}
	}
	return nil
}

const dkThumb = "3F9A0C11D2E4B5A6978877665544332211AABBCCDDEEFF00112233445566778A"

// dkReceiving is a Hyper-V host receiving two disks from APP01, with a
// second sender asking to pair.
const dkReceiving = `{"computerName":"HV01","isAdministrator":true,
 "vmware":{"receiver":{"running":true,"port":44380,"code":"K7QM-2XRT-9PLD-4WZB-H3NC","thumbprint":"` + dkThumb + `",
  "fingerprint":"blue-river-seven-lamp","folder":"D:\\Received","addresses":["192.0.2.20","192.0.2.21"],"sessions":1,"firewall":true,
  "discoverable":true,"freeBytes":1800000000000,"serviceInstalled":true,"serviceRunning":true,
  "pairRequests":[{"id":"p1","computer":"WEB02","address":"192.0.2.45","check":"4821"}],
  "transfers":[{"id":"t1","kind":"receive","label":"Disk 0","target":"D:\\Received\\APP01-disk0.vhdx","peer":"APP01 (192.0.2.40)","size":128849018880,"chunks":1920,"done":1190,"percent":62,"bytesRead":79886391705,"bytesWritten":79886391705,"bytesPerSecond":118000000,"etaSeconds":415,"state":"running","updated":"2026-12-21T16:39:50Z"},
               {"id":"t2","kind":"receive","label":"Disk 1","target":"D:\\Received\\APP01-disk1.vhdx","peer":"APP01 (192.0.2.40)","size":536870912000,"percent":100,"chunks":8000,"done":8000,"bytesRead":536870912000,"bytesWritten":536870912000,"state":"done","verified":true,"finished":"2026-12-21T16:20:00Z"}]}}}`

// dkSending is APP01 with the agent installed: it opens on Send.
const dkSending = `{"computerName":"APP01","isAdministrator":true,
 "vmware":{"sendSerial":0,"receiver":{"agentInstalled":true,"agentRunning":true,"defaultFolder":"C:\\Received"}}}`

func newDkTest(t *testing.T, state string, size ui.Size) (*DiskCopy, *dkAPI, *ui.UI, uiThread) {
	t.Helper()
	api := &dkAPI{state: state, answers: map[string]string{}}
	d := NewDiskCopy(api)
	q := make(uiThread, 64)
	d.Post = q.post
	d.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 40, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), d)
	u.Resize(size)
	go d.load()
	q.drain(func() bool { return d.st != nil })
	u.Layout()
	return d, api, u, q
}

func TestDiskCopyReceiving(t *testing.T) {
	d, api, u, q := newDkTest(t, dkReceiving, ui.Size{W: 1366, H: 768})
	if d.role != "receive" {
		t.Fatalf("a running receiver opens on Receive, got role %q", d.role)
	}
	if !d.sendCard.Base().Hidden || d.recvCard.Base().Hidden {
		t.Fatal("only the Receive card shows")
	}
	if d.recvRun.Base().Hidden || !d.recvIdle.Base().Hidden {
		t.Fatal("the running view shows")
	}
	if d.code.Text != "K7QM-2XRT-9PLD-4WZB-H3NC" || !strings.Contains(d.address.Text, "192.0.2.20") {
		t.Fatalf("code %q address %q", d.code.Text, d.address.Text)
	}
	det := d.details("all")
	for _, want := range []string{"Receiver: 192.0.2.20:44380", "Thumbprint: " + dkThumb, "Pairing code: K7QM-2XRT-9PLD-4WZB-H3NC"} {
		if !strings.Contains(det, want) {
			t.Fatalf("details miss %q:\n%s", want, det)
		}
	}
	if len(d.recvXfer.Children) == 0 {
		t.Fatal("transfers show")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "diskcopy-receive")
	// Allow the pair request.
	d.ctx = &u.Ctx
	found := false
	ui.Walk(d.pairs, func(w ui.Widget) bool {
		if b, ok := w.(*ui.Button); ok && b.Text == "Allow" {
			found = true
			b.OnClick()
			return false
		}
		return true
	})
	if !found {
		t.Fatal("no Allow button")
	}
	q.drain(func() bool { return api.last("/api/vmware/receiver/pair") != nil && !d.busy })
	if p := api.last("/api/vmware/receiver/pair"); p == nil || p["id"] != "p1" || p["allow"] != true {
		t.Fatalf("pair post %v", p)
	}
	// Picking the chosen role again shows both cards.
	d.SetRole("receive")
	if d.sendCard.Base().Hidden || d.recvCard.Base().Hidden {
		t.Fatal("both cards show")
	}
	u.Resize(ui.Size{W: 1024, H: 768})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 768}, "diskcopy-both-1024")
}

func TestDiskCopySend(t *testing.T) {
	d, api, u, q := newDkTest(t, dkSending, ui.Size{W: 1366, H: 768})
	if d.role != "send" {
		t.Fatalf("an agent computer opens on Send, got %q", d.role)
	}
	api.answers["/api/vmware/agent/disks"] = `{"computer":"APP01","disks":[
	 {"number":0,"size":128849018880,"system":true,"volumes":[{"mounts":["C:"],"fileSystem":"NTFS","length":127775277056}]},
	 {"number":1,"size":536870912000,"volumes":[{"mounts":["D:"],"fileSystem":"NTFS","length":536852037632}]}]}`
	api.answers["/api/vmware/agent/receiverdisks"] = `{"folder":true,"disks":[{"name":"sdb","label":"QEMU HARDDISK","size":137438953472}]}`
	d.findDisks()
	q.drain(func() bool { return len(d.diskTicks) == 2 && !d.busy })
	if len(d.chosen()) != 2 {
		t.Fatalf("every disk starts ticked, got %v", d.chosen())
	}
	a, th, c := "192.0.2.20", dkThumb, "K7QM-2XRT-9PLD-4WZB-H3NC"
	d.fields.Fill(&a, &th, &c)
	d.checkReceiver()
	q.drain(func() bool { return d.receiver != nil && !d.busy })
	if len(d.targetSel) != 2 || d.targetSel[0].Value != "vhdx" {
		t.Fatalf("targets %v", d.targetSel)
	}
	d.targetSel[0].Value = "sdb"
	d.limit.SetValue("200")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "diskcopy-send")
	d.send()
	q.drain(func() bool { return api.last("/api/vmware/agent/send") != nil && !d.busy })
	p := api.last("/api/vmware/agent/send")
	if p == nil {
		t.Fatal("no send")
	}
	tg, _ := p["targets"].(map[string]any)
	if p["address"] != "192.0.2.20" || p["limitMbps"] != float64(200) || tg["0"] != "sdb" || tg["1"] != "vhdx" {
		t.Fatalf("send body %v", p)
	}
	if ds, _ := p["disks"].([]any); len(ds) != 2 {
		t.Fatalf("disks %v", p["disks"])
	}
	// A short pairing code is refused before anything is sent.
	n := len(api.posts)
	bad := "ABC"
	d.fields.Fill(nil, nil, &bad)
	d.send()
	if len(api.posts) != n || !strings.Contains(d.sendStatus.Text, "20-character") {
		t.Fatalf("short code: %q", d.sendStatus.Text)
	}
}

func TestDiskCopyMedia(t *testing.T) {
	d, api, _, q := newDkTest(t, dkSending, ui.Size{W: 1366, H: 768})
	d.mediaTarget.Value = "proxmox"
	d.drivers.SetValue("C:\\Drivers\\virtio; C:\\Drivers\\net")
	d.buildISO()
	q.drain(func() bool { return api.last("/api/vmware/target/media") != nil && !d.busy })
	p := api.last("/api/vmware/target/media")
	if p == nil || p["target"] != "proxmox" {
		t.Fatalf("media %v", p)
	}
	if dr, _ := p["drivers"].([]any); len(dr) != 2 {
		t.Fatalf("drivers %v", p["drivers"])
	}
}
