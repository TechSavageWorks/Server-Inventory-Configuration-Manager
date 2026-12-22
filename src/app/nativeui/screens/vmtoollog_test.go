package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// TestVMToolLogAndStop: the Move VMs card's Log fold (a right-side drawer)
// and the Stop bar while a send runs (#vmLogBlock, #vmActionBar).
func TestVMToolLogAndStop(t *testing.T) {
	ui.Motion.Setting = "off"
	sending := strings.Replace(dkSending, `"vmware":{"sendSerial":0,`, `"vmware":{"running":true,"action":"send","sendSerial":0,
	 "logs":[{"index":1,"text":"[INFO] Sending disk 0 of APP01 to 192.0.2.20."},{"index":2,"text":"[WARN] Disk 1 is busy; retrying in 5 seconds."}],`, 1)
	d, api, u, q := newDkTest(t, sending, ui.Size{W: 1366, H: 768})
	var whole []string
	d.OpenLog = func(name string) { whole = append(whole, name) }
	if d.log.Bar.Hidden || d.log.stop.Text != "Stop" || d.log.stop.Disabled {
		t.Fatal("the bar shows Stop while a send runs")
	}
	d.log.open()
	if d.log.text == nil || !strings.Contains(d.log.text.Value, "[WARN] Disk 1 is busy") {
		t.Fatal("log drawer")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "diskcopy-log")
	var open *ui.Button
	for _, o := range u.Overlays() {
		ui.Walk(o.Widget, func(x ui.Widget) bool {
			if b, ok := x.(*ui.Button); ok && b.Text == "Open the whole log…" {
				open = b
			}
			return true
		})
	}
	open.OnClick()
	if len(whole) != 1 || whole[0] != "" {
		t.Fatal(whole)
	}
	d.log.cancel()
	q.drain(func() bool { return api.last("/api/vmware/cancel") != nil && d.log.stop.Text == "Stopping..." })
	// Asked to stop: Stopping... and off; finished: the bar goes.
	d.log.sync(true, "send", true, nil)
	if !d.log.stop.Disabled || d.log.stop.Text != "Stopping..." || d.log.text.Value != "No VMware messages yet." {
		t.Fatal(d.log.stop.Text, d.log.text.Value)
	}
	d.log.sync(false, "", false, nil)
	if !d.log.Bar.Hidden {
		t.Fatal("bar after the run")
	}
	// A run Stop cannot end shows no bar.
	d.log.sync(true, "capture", false, nil)
	if !d.log.Bar.Hidden {
		t.Fatal("bar for capture")
	}
}
