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

type plansSignInAPI struct{ plansAPI }

func (a *plansSignInAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/plans":
		blocked := strings.Replace(plansJSON, `"cutovers":1,`, `"cutovers":1,"blocked":"Sign in to vcenter.example.com in Discovery (the password is kept in memory only).",`, 1)
		blocked = strings.Replace(blocked, `{"plans":`, `{"hyperVHere":false,"plans":`, 1)
		return json.Unmarshal([]byte(blocked), out)
	case "/api/state":
		return json.Unmarshal([]byte(`{"vmware":{"account":"administrator@vsphere.local"}}`), out)
	case "/api/vmware/remember":
		return json.Unmarshal([]byte(`{"remember":{"enabled":true}}`), out)
	}
	return a.plansAPI.Get(ctx, path, out)
}

// A plan that waits for its vCenter password says so (#mpBlocked) and
// offers the inline sign-in (#mpSignIn), which signs in and syncs the plan.
func TestPlanSignIn(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &plansSignInAPI{plansAPI{fakeAPI{rows: sampleRows()}}}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	s := j.openPlanSettings()
	s.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return s.loaded && s.signIn.user.Value != "" && s.signIn.rem.Checked })
	if s.blocked.Hidden || !strings.HasPrefix(s.blockedTxt.Text, "This computer is not a Hyper-V host.") || !strings.Contains(s.blockedTxt.Text, "Sign in to vcenter.example.com in Discovery") {
		t.Fatal(s.blockedTxt.Text)
	}
	g := s.signIn
	if g.box.Hidden || g.title.Text != "Sign in to vcenter.example.com so this plan can copy" || g.user.Value != "administrator@vsphere.local" {
		t.Fatal(g.title.Text, g.user.Value)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plans-sign-in")
	g.run()
	if g.status.Text != "Type the password." {
		t.Fatal(g.status.Text)
	}
	g.pass.SetValue("example-password")
	g.run()
	q.drain(func() bool { return len(api.posted()) >= 2 })
	p := api.posted()
	if p[0]["_path"] != "/api/vmware/connect" || p[0]["server"] != "vcenter.example.com" || p[0]["remember"] != true || p[1]["action"] != "sync" || p[1]["id"] != "p1" {
		t.Fatal(p)
	}
	q.drain(func() bool { return strings.HasPrefix(g.status.Text, "Signed in.") })
	if g.pass.Value != "" {
		t.Fatal("the password stays in the field")
	}
}
