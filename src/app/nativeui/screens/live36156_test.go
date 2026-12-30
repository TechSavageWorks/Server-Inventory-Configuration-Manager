package screens

import (
	"context"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type hvAskAPI struct {
	fakeAPI
	waits bool
}

func (a *hvAskAPI) Get(_ context.Context, path string, out any) error {
	if path == "/api/state" && a.waits {
		return readJSON([]byte(`{"vmware":{"hvRemote":{"waiting":[{"host":"hv02","text":"Not connected."}]}}}`), out)
	}
	return readJSON([]byte(`{}`), out)
}

func (a *hvAskAPI) Post(_ context.Context, path string, _, _ any) error {
	return rbkRefusal{`{"error":"x","say":"APP01 runs on HV02, which is not connected","do":"Connect to HV02 with an account that is an administrator there, then try again","fix":{"label":"Connect to HV02","action":"hvask","host":"HV02"}}`}
}

// Roll back says that it checks the hosts, and a host that needs an account
// has a button for its window (fault 300, 3.6.156).
func TestRollBackAsksForTheHost(t *testing.T) {
	was, asked := FixHvAsk, ""
	FixHvAsk = func(h string) { asked = h }
	defer func() { FixHvAsk = was }()
	r := RBRecord{ID: "r1", Name: "APP01", State: "ready"}
	r.Source.Name, r.Source.Kind, r.New.Name, r.New.Kind, r.New.Host = "APP01", "hyperv", "APP01", "hyperv", "HV02"
	q := make(uiThread, 64)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	w := openRBWindow(rbHost{ctx: &u.Ctx, api: &hvAskAPI{}, after: func() *AfterCutover { return nil }, confirmStyle: "none", onUI: q.post, relayout: u.Layout, reload: func() {}, done: func(string) {}}, r)
	w.run()
	if w.go_.Label != "Checking the hosts…" || !w.go_.Disabled {
		t.Error(w.go_.Label, w.go_.Disabled)
	}
	q.drain(func() bool { return !w.busy })
	if got := hbTexts(w.err); w.err.Hidden || !strings.Contains(got, "APP01 runs on HV02") || w.go_.Label != "Roll back" {
		t.Fatal(got, w.go_.Label)
	}
	w.err.Children[0].(*ui.MsgLine).OnFix(func(string) {})
	if asked != "HV02" {
		t.Error("the window was not asked for")
	}
}

// The window of the plans opens for the host as soon as it waits; when it
// never does, a notice says where to connect.
func TestAskHost(t *testing.T) {
	was := hvAskEvery
	hvAskEvery = time.Millisecond
	defer func() { hvAskEvery = was }()
	for _, waits := range []bool{true, false} {
		q := make(uiThread, 256)
		j := NewJobs(&hvAskAPI{waits: waits})
		j.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		said := ""
		u.Notice = func(s string, bad bool) { said = s }
		j.AskHost("HV02")
		q.drain(func() bool { return j.hvLine.dlg != nil || said != "" })
		if waits != (j.hvLine.dlg != nil) || waits == (said == "Connect to HV02 in New migration, under Where.") {
			t.Errorf("%v %v %q", waits, j.hvLine.dlg != nil, said)
		}
	}
}
