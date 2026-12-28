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

// siAPI answers /api/state and /api/plans; reading is true after a read
// was posted, done after the test ends it.
type siAPI struct {
	fakeAPI
	mu      sync.Mutex
	state   string
	reading bool
}

func (a *siAPI) set(state string, reading bool) {
	a.mu.Lock()
	a.state, a.reading = state, reading
	a.mu.Unlock()
}

func (a *siAPI) Get(ctx context.Context, path string, out any) error {
	a.mu.Lock()
	st := a.state
	a.mu.Unlock()
	switch path {
	case "/api/state":
		return json.Unmarshal([]byte(st), out)
	case "/api/plans":
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 2","server":"vc01.example.com"}]}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

const siState = `{"computerName":"ADMIN01","signedInAccount":"EXAMPLE\\jdoe","vmware":{"running":false,"status":"connected",
"connections":[{"server":"vc01.example.com","kind":"vsphere","serverType":"vCenter","account":"administrator@vsphere.local","signedIn":false}],
"remember":{"enabled":true,"entries":[]}}}`

func TestSignInWindow(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	loadCatalog(t)
	if HostKey("https://VC01.example.com:443/sdk") != "vc01" || HostKey("192.0.2.10") != "192.0.2.10" {
		t.Fatal(HostKey("https://VC01.example.com:443/sdk"))
	}
	st := SignInState{ComputerName: "ADMIN01.example.com", SignedInAccount: `ADMIN01\admin`}
	if !strings.Contains(st.LocalNote(), "local account of this computer") {
		t.Fatal(st.LocalNote())
	}
	rows := append(sampleRows(), JobRow{Key: "plan:p1|vm-3", Kind: "plan", Plan: "p1", VM: "vm-3", Method: "Migration plan", Name: "APP03", State: "failed", StateText: "Failed", Percent: -1,
		Reason: "The vCenter session is not authenticated (NotAuthenticated)", Actions: []string{"sync"}})
	api := &siAPI{fakeAPI: fakeAPI{rows: rows}, state: siState}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	r := j.row("plan:p1|vm-3")
	txt, fn := j.rowFix(r)
	if fn == nil || txt != "Sign in again…" {
		t.Fatal(txt)
	}
	fn()
	q.drain(func() bool { return j.signInWin != nil && j.signInWin.read })
	w := j.signInWin
	if w.host != "vc01.example.com" || w.user != "administrator@vsphere.local" {
		t.Fatal(w.host, w.user)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "signin-window")
	// No password: the window says so and sends nothing.
	w.readVCenter("")
	if !strings.Contains(w.msg, "Type the password for administrator@vsphere.local") || len(api.posted()) != 0 {
		t.Fatal(w.msg)
	}
	w.pass = "example-only"
	w.readVCenter("")
	q.drain(func() bool { return len(api.posted()) > 0 })
	p := api.posted()[0]
	if p["_path"] != "/api/vmware/connect" || p["server"] != "vc01.example.com" || p["remember"] != true {
		t.Fatal(p)
	}
	q.drain(func() bool { return w.st.VMware.Running })
	// The read ends: the window closes and the list notes it.
	api.set(strings.Replace(siState, `"status":"connected"`, `"status":"connected","inventorySerial":2`, 1), false)
	w.poll(false)
	q.drain(func() bool { return w.closed })
	if !strings.Contains(j.note, "Read vc01.example.com. The work carries on by itself.") {
		t.Fatal(j.note)
	}

	// Read again with a Hyper-V host signed in as the current account
	// reads at once.
	api.set(`{"signedInAccount":"EXAMPLE\\jdoe","vmware":{"connections":[{"server":"hv01.example.com","kind":"hyperv","account":"EXAMPLE\\jdoe","signedIn":true}]}}`, false)
	w2 := j.openSignIn("hv01.example.com", true)
	q.drain(func() bool { return len(api.posted()) > 1 })
	p = api.posted()[1]
	if p["_path"] != "/api/vmware/hyperv" || p["host"] != "hv01.example.com" || p["onlyThisHost"] != false || w2.kind != "hyperv" {
		t.Fatal(p)
	}
	w2.dlg.Close()
}

// New migration's account box stays empty until the person chooses A different
// account, also when a local account moves the choice there by itself.
func TestLateAccountWaitsForAPick(t *testing.T) {
	was := acctPlaces
	defer func() { acctPlaces = was }()
	acctPlaces = nil
	for _, late := range []bool{true, false} {
		user, pass := ui.NewTextField("", nil), ui.NewTextField("", nil)
		s := &installSignIn{key: "nwSrv", late: late, user: user, pass: pass, userF: user, passF: pass, st: SignInState{ComputerName: "ADMIN01", SignedInAccount: `ADMIN01\admin`}}
		s.build()
		if s.isCurrent() || (user.Value == "") != late {
			t.Errorf("late %v: current %v, account %q", late, s.isCurrent(), user.Value)
		}
		s.cur.OnPick()
		s.oth.OnPick()
		if user.Value != `ADMIN01\admin` {
			t.Errorf("late %v: %q after the choice", late, user.Value)
		}
	}
}
