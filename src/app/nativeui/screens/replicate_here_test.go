package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestReplicateHere(t *testing.T) {
	r, api, u, q := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.state.Computer = "HV01"
	r.OpenHere()
	w := r.here
	if w == nil || !w.goB.Disabled || w.goB.Text != "Install the agent" {
		t.Fatalf("window %+v", w)
	}
	if !strings.HasPrefix(w.statusText.Text, "This server, HV01: no agent installed") {
		t.Fatalf("status %q", w.statusText.Text)
	}
	w.port.SetValue("80")
	w.tick.Checked = true
	w.sync()
	if !w.goB.Disabled || !strings.HasPrefix(w.why.Text, "Type a port from 1024") {
		t.Fatalf("port 80 allowed: %q", w.why.Text)
	}
	w.port.SetValue("44391")
	w.sync()
	if w.goB.Disabled {
		t.Fatal("Install stays off")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-this-computer")
	w.goB.OnClick()
	u.Layout()
	o := u.Overlays()[len(u.Overlays())-1]
	findButton(o.Widget, "Install the agent").OnClick()
	q.drain(func() bool { return w.result != nil })
	p := api.posted()
	var got map[string]any
	for _, x := range p {
		if x["action"] == "install-here" {
			got = x
		}
	}
	if got == nil || got["port"] != 44391.0 {
		t.Fatalf("install %v", got)
	}
	if !w.result.OK || w.goB.Base().Hidden == false || w.copyAll.Base().Hidden || w.cancel.Text != "Close" {
		t.Fatalf("result %+v", w.result)
	}
	w.doCopyAll()
	if host := u.Ctx.Host.(*nativeuitest.Host); !strings.Contains(host.Clip, "Agent key: k-example-0001") {
		t.Fatalf("clip %q", host.Clip)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-this-computer-done")
	w.closeFn()
}
