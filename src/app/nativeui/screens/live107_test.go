package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

const winrmRefused = "Connecting to remote server app02.example.com failed with the following error message : The WinRM client cannot process the request. If the authentication scheme is different from Kerberos, or if the client computer is not joined to a domain, then HTTPS transport must be used or the destination machine must be added to the TrustedHosts configuration setting."

// Start agent tries the current sign-in first, also outside a domain, and only
// a refusal opens the small window, with the reason and its fix (rule 575).
func TestStartAgentTriesFirstOutsideADomain(t *testing.T) {
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	loadCatalog(t)
	r, api, u, q := newRpTest(t)
	r.sign.ComputerName, r.sign.SignedInAccount = "ADMIN01", `ADMIN01\Administrator`
	if r.sign.LocalNote() == "" {
		t.Fatal("not a local account")
	}
	n := len(api.posted())
	r.repair(RpAgentRow{ID: "a9", Address: "app02.example.com:44390", OS: "Windows"}, "start")
	q.drain(func() bool { return len(api.posted()) > n && strings.Contains(r.note, "takes about a minute") })
	if b := api.posted()[n]; b["user"] != "" || b["start"] != true || len(u.Overlays()) != 0 {
		t.Fatalf("sent %v, %d windows", b, len(u.Overlays()))
	}
	r.state.Serial = r.pairing.serial + 1
	r.state.PushResults = []RpPushResult{{Host: "app02.example.com", Error: winrmRefused}}
	r.pairResult()
	if len(u.Overlays()) != 1 || r.note != "" {
		t.Fatal("no window", r.note)
	}
	u.Layout()
	win := u.Overlays()[0].Widget
	got := hbTexts(win)
	for _, w := range []string{"Start the agent on app02.example.com", "This computer cannot sign in to app02.example.com yet.", "Allow the sign-in to app02.example.com…"} {
		if !strings.Contains(got, w) {
			t.Errorf("without %q: %q", w, got)
		}
	}
	if !strings.Contains(got, "Remember it on this computer, so an update never asks again") {
		t.Error("the released app's words")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "start-agent-refused")
	// A second refusal, from the small window with both boxes empty, says why
	// too (lab, T82).
	n = len(api.posted())
	findButton(win, "Start agent").OnClick()
	q.drain(func() bool { return len(api.posted()) > n && len(u.Overlays()) == 0 })
	if b := api.posted()[n]; b["user"] != "" || b["remember"] != false {
		t.Errorf("sent %v", b)
	}
	q.drain(func() bool { return len(r.state.PushResults) == 0 }) // read again after the press
	r.state.Serial = r.pairing.serial + 1
	r.state.PushResults = []RpPushResult{{Host: "app02.example.com", Error: winrmRefused}}
	r.pairResult()
	if len(u.Overlays()) != 1 || !strings.Contains(hbTexts(u.Overlays()[0].Widget), "Allow the sign-in to") {
		t.Fatal("the second refusal says nothing")
	}
	// Pair again and Update agent say it in the details, with the same fix.
	r.pairing = rpPairing{host: "app02.example.com", mode: "pair", serial: r.state.Serial}
	r.state.Serial++
	r.pairResult()
	line := r.noteLine()
	if got := hbTexts(line[0]); !strings.Contains(got, "Allow the sign-in to app02.example.com…") || strings.Contains(got, "WinRM") {
		t.Errorf("%q", got)
	}
	if r.noteLine()[0] != line[0] {
		t.Error("a poll makes the line anew")
	}
}

// A refused install in New migration says why with its fix, and the servers
// that failed are back in the box (rule 575).
func TestNewMigrationShowsARefusedInstall(t *testing.T) {
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	loadCatalog(t)
	m := NewNewMigration(&nwSrvAPI{nwAPI: nwAPI{pfAPI{fakeAPI{}}}})
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 1400})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead })
	m.source = "servers"
	m.srvLoad()
	q.drain(func() bool { return m.as != nil })
	s := m.srv()
	s.Watch, s.sent = true, true
	m.rp = &RpState{PushLog: []string{"raw"}, PushResults: []RpPushResult{{Host: "app01.example.com", OK: true}, {Host: "app02.example.com", Error: winrmRefused}}}
	m.srvPushEnded()
	m.render()
	u.Layout()
	if s.Hosts != "app02.example.com" || s.w.hosts.Value != s.Hosts || s.sent {
		t.Fatalf("box %q", s.w.hosts.Value)
	}
	got := hbTexts(m)
	for _, w := range []string{"app01.example.com: installed and answering.", "This computer cannot sign in to app02.example.com yet.", "Allow the sign-in to app02.example.com…"} {
		if !strings.Contains(got, w) {
			t.Errorf("without %q", w)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1400}, "newmig-install-refused")
	// Allowed: the answer takes the place of the refusal and its button, also
	// when the results are drawn again (rule 576).
	defer func() { trustAllowed = map[string]string{} }()
	trustAllowed["app02.example.com"] = "This computer may sign in to app02.example.com now. Try again."
	m.render()
	if got := hbTexts(m); !strings.Contains(got, "may sign in to app02.example.com now") || strings.Contains(got, "Allow the sign-in") || strings.Contains(got, "cannot sign in to app02") {
		t.Error("the refusal stays after the sign-in is allowed", got)
	}
	// What was typed since stays.
	s.Hosts, s.sent = "web01", true
	m.srvPushEnded()
	if s.Hosts != "web01" {
		t.Error(s.Hosts)
	}
}
