package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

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
	q.drain(func() bool { return !j.hvw.Hidden })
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
	if b := api.posted()[0]; b["_path"] != "/api/hvremote/connect" || b["host"] != "HV02" || b["user"] != "EXAMPLE\\hvadmin" || b["password"] != "example-password" {
		t.Fatal(b)
	}
	q.drain(func() bool { return strings.HasPrefix(p.status.Text, "Connecting. The plans copy") })
}
