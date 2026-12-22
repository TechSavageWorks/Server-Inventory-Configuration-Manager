package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// vthAPI answers the open inventory's plan and keeps what is saved.
type vthAPI struct {
	inv   string
	saved map[string]any
}

func (a *vthAPI) Get(_ context.Context, _ string, out any) error {
	return json.Unmarshal([]byte(a.inv), out)
}

func (a *vthAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["_path"] = path
	a.saved = m
	p, _ := json.Marshal(m["plan"])
	return json.Unmarshal([]byte(`{"plan":`+string(p)+`}`), out)
}

// Moving to shows the plan's platform, and a choice is saved into the plan
// as it stands on the server, with everything else in it kept.
func TestVMToolHeadMovingTo(t *testing.T) {
	api := &vthAPI{inv: `{"plan":{"target":"proxmox","waves":[{"name":"Wave 1"}]}}`}
	ran := make(chan func(), 4)
	h := newVMToolHead(api, "guest", func(fn func()) { ran <- fn }, func() {})
	h.sync(json.RawMessage(`{"vmware":{"inventorySerial":4,"message":"Read 16 VM(s)."}}`), false)
	(<-ran)()
	if h.sel.Value != "proxmox" || h.Message.Text != "Read 16 VM(s)." || h.Message.Hidden || !h.Busy.Hidden {
		t.Fatal(h.sel.Value, h.Message.Text, h.Message.Hidden, h.Busy.Hidden)
	}
	// Another tool saved a note meanwhile.
	api.inv = `{"plan":{"target":"proxmox","note":"kept","waves":[{"name":"Wave 1"}]}}`
	h.pick("nutanix")
	(<-ran)()
	plan, _ := api.saved["plan"].(map[string]any)
	if api.saved["_path"] != "/api/vmware/plan" || plan["target"] != "nutanix" || plan["note"] != "kept" || plan["waves"] == nil {
		t.Fatal(api.saved)
	}
	// Its own next read does not read the plan again.
	h.sync(json.RawMessage(`{"vmware":{"inventorySerial":4}}`), false)
	if len(ran) != 0 {
		t.Fatal("the plan was read again")
	}
}

// The notice says what holds the tool up and opens it; the tool's own run,
// a request on its way and Held keep it hidden.
func TestVMToolHeadBusy(t *testing.T) {
	h := newVMToolHead(&vthAPI{inv: `{}`}, "guest", func(func()) {}, func() {})
	h.Target.Hidden = true
	opened := ""
	h.OpenTool = func(tool string) { opened = tool }
	convert := json.RawMessage(`{"convert":{"running":true},"vmware":{}}`)
	h.sync(convert, false)
	if h.Busy.Hidden || !strings.HasPrefix(h.busyText.Text, "A disk conversion is running.") || h.busyOpen.Text != "Open Convert disk images" {
		t.Fatal(h.Busy.Hidden, h.busyText.Text, h.busyOpen.Text)
	}
	h.busyOpen.OnClick()
	if opened != "convert" {
		t.Fatal(opened)
	}
	h.sync(convert, true)
	if !h.Busy.Hidden {
		t.Fatal("shown over the tool's own request")
	}
	h.sync(json.RawMessage(`{"vmware":{"running":true,"action":"guest-status"}}`), false)
	if !h.Busy.Hidden {
		t.Fatal("shown for the tool's own run")
	}
	h.Held = func() bool { return false }
	h.sync(convert, false)
	if !h.Busy.Hidden {
		t.Fatal("shown though nothing is held")
	}
}

// Build Hyper-V hosts shows a section's number only with every step open.
func TestHvBuildSectionNumbers(t *testing.T) {
	b := hbSectionBox("3. Connect the networks", "On each node", "")
	n := hbSecNum(b)
	if n == nil || n.Text != "3." {
		t.Fatal(n)
	}
	if hbSecNum(ui.VBox(0, ui.Text("x", 12, ui.WeightNormal, ui.ToneText))) != nil {
		t.Fatal("a number where there is none")
	}
}
