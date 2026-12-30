package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type hvWaitAPI struct{ fakeAPI }

func (a *hvWaitAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/state" {
		return json.Unmarshal([]byte(`{"computerName":"ADMIN01","signedInAccount":"EXAMPLE\\admin","vmware":{"hvRemote":{"waiting":[
 {"host":"HV02","user":"EXAMPLE\\hvadmin","text":"2 plans copy to HV02. Its password is asked again after the application restarts."}]}}}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

// Jobs shows a box for each Hyper-V host the plans wait to connect to
// (#asHvConnect); Connect and sync posts /api/hvremote/connect.
func TestHvWaits(t *testing.T) {
	api := &hvWaitAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return !j.hvLine.wrap.Hidden })
	// Jobs shows one line only; the account is asked for in a window.
	u.Layout()
	if got := j.hvLine.text.Text; got != "Not connected to HV02, so the plans that use it can’t copy." || j.hvLine.open.Text != "Connect…" || j.hvLine.Bounds.H > 52 {
		t.Fatal(got, j.hvLine.Bounds)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-hv-line")
	j.hvLine.open.OnClick()
	if j.hvLine.dlg == nil || len(u.Overlays()) != 1 {
		t.Fatal("no window")
	}
	got := hbTexts(j.hvw)
	for _, want := range []string{"Connect to the Hyper-V host HV02 so the plans that use it can copy", "2 plans copy to HV02.", "Connect as", "Connect and sync"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	p := j.hvw.parts["HV02"]
	if p.choice.isCurrent() || !p.choice.oth.On || p.user.Value != "EXAMPLE\\hvadmin" {
		t.Fatalf("held account: current %v user %q", p.choice.isCurrent(), p.user.Value)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-hv-wait")
	p.go_.OnClick()
	if p.status.Text != "Type the password for EXAMPLE\\hvadmin." {
		t.Fatal(p.status.Text)
	}
	p.pass.SetValue("example-password")
	p.go_.OnClick()
	q.drain(func() bool { return len(api.posted()) > 0 })
	if b := api.posted()[0]; b["_path"] != "/api/hvremote/connect" || b["host"] != "HV02" || b["user"] != "EXAMPLE\\hvadmin" || b["password"] != "example-password" || b["plan"] != true {
		t.Fatal(b)
	}
	q.drain(func() bool { return strings.HasPrefix(p.status.Text, "Connecting. The plans copy") })
	// While it connects the line says so, and the window closes once no host waits.
	j.hvw.set([]HvWaitNow{{Host: "HV02", Connecting: true}}, SignInState{})
	if j.hvLine.text.Text != "Connecting to HV02…" || !j.hvLine.open.Hidden || j.hvLine.dlg == nil {
		t.Fatal(j.hvLine.text.Text, j.hvLine.open.Hidden)
	}
	j.hvw.set([]HvWaitNow{{Host: "HV01"}, {Host: "HV02"}, {Host: "HV03"}}, SignInState{})
	if got := j.hvLine.text.Text; got != "Not connected to HV01, HV02 and 1 more, so the plans that use them can’t copy." {
		t.Fatal(got)
	}
	j.hvw.set(nil, SignInState{})
	if !j.hvLine.wrap.Hidden || j.hvLine.dlg != nil {
		t.Fatal("still open")
	}
}

// A try that failed leaves the box with the account and Connect and sync, and
// a local Windows account starts on the current sign-in, as the page (lab of
// native 3.6.130, faults A and B).
func TestHvWaitAfterAFailedTry(t *testing.T) {
	q := make(uiThread, 32)
	w := newHvWaits(&fakeAPI{}, q.post, func() {})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), w)
	u.Resize(ui.Size{W: 900, H: 400})
	var si SignInState
	if err := readJSON([]byte(`{"signedInAccount":"APP01\\admin","signedInLocal":true}`), &si); err != nil {
		t.Fatal(err)
	}
	w.set([]HvWaitNow{{Host: "HV02", Connecting: true, Text: "Connecting to HV02."}}, si)
	if got := hbTexts(w); !strings.Contains(got, "Connecting to the Hyper-V host HV02") || strings.Contains(got, "Connect and sync") {
		t.Fatal(got)
	}
	w.set([]HvWaitNow{{Host: "HV02", Text: "Connecting failed."}}, si)
	if got := hbTexts(w); strings.Contains(got, "Connecting to the Hyper-V host") || !strings.Contains(got, "Connect to the Hyper-V host HV02") || !strings.Contains(got, "Connect and sync") {
		t.Fatal(got)
	}
	p := w.parts["HV02"]
	if !p.choice.isCurrent() {
		t.Error("the current sign-in is not chosen")
	}
	// What is typed stays while nothing changes.
	p.user.SetValue("x")
	w.set([]HvWaitNow{{Host: "HV02", Text: "Waiting."}}, si)
	if w.parts["HV02"] != p || p.user.Value != "x" {
		t.Error("the box was made again")
	}
}

type hvTryAPI struct {
	fakeAPI
	reads int32
}

func (a *hvTryAPI) Get(_ context.Context, path string, out any) error {
	if path != "/api/state" {
		return readJSON([]byte(`{}`), out)
	}
	if atomic.AddInt32(&a.reads, 1) < 3 {
		return readJSON([]byte(`{"vmware":{"status":"hvconnecting","hvRemote":{"waiting":[{"host":"HV02","text":"Not connected."}]}}}`), out)
	}
	return readJSON([]byte(`{"vmware":{"status":"connectfailed","hvRemote":{"waiting":[{"host":"HV02","text":"Connecting failed."}]}}}`), out)
}

func (a *hvTryAPI) Post(context.Context, string, any, any) error { return nil }

// A failed Connect and sync shows within seconds, and the box stops saying
// that it connects (lab of native 3.6.133).
func TestHvWaitFollowsItsTry(t *testing.T) {
	was := hvWaitEvery
	hvWaitEvery = time.Millisecond
	defer func() { hvWaitEvery = was }()
	q := make(uiThread, 64)
	api := &hvTryAPI{}
	w := newHvWaits(api, q.post, func() {})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), w)
	u.Resize(ui.Size{W: 900, H: 400})
	w.set([]HvWaitNow{{Host: "HV02", Text: "Not connected."}}, SignInState{SignedInAccount: `APP01\admin`})
	w.parts["HV02"].go_.OnClick()
	q.drain(func() bool { return strings.Contains(hbTexts(w), "Connecting failed.") && !w.trying })
	if got := hbTexts(w); strings.Contains(got, "answers.") || !strings.Contains(got, "Connecting failed.") || !strings.Contains(got, "Connect and sync") {
		t.Fatal(got)
	}
}

// The app's own try takes neither the fields from under a person who types an
// account nor, once it ends, the account and the choice (tools lab, 3.6.138).
func TestHvWaitKeepsWhatIsTyped(t *testing.T) {
	q := make(uiThread, 32)
	w := newHvWaits(&fakeAPI{}, q.post, func() {})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), w)
	u.Resize(ui.Size{W: 900, H: 400})
	w.ctx = &u.Ctx
	si := SignInState{SignedInAccount: `APP01\admin`}
	idle, busy := []HvWaitNow{{Host: "HV02", Text: "Connecting failed."}}, []HvWaitNow{{Host: "HV02", Connecting: true, Text: "Connecting to HV02."}}
	w.set(idle, si)
	p := w.parts["HV02"]
	p.choice.oth.OnPick()
	p.user.SetValue(`EXAMPLE\admin`)
	u.Layout()
	u.SetFocus(p.pass)
	w.set(busy, si)
	if w.parts["HV02"] != p || p.text.Text != "Connecting to HV02." {
		t.Fatal("the fields went away while typing")
	}
	u.SetFocus(nil)
	w.set(busy, si)
	if strings.Contains(hbTexts(w), "Connect and sync") {
		t.Fatal("not shown as connecting")
	}
	w.set(idle, si)
	if p = w.parts["HV02"]; p.choice.isCurrent() || p.user.Value != `EXAMPLE\admin` {
		t.Fatal("the account or the choice is gone")
	}
}
