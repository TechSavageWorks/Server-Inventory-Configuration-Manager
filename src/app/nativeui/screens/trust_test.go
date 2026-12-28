package screens

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

const refusedWEB01 = "Connecting to remote server WEB01 failed with the following error message : The WinRM client cannot process the request. If the authentication scheme is different from Kerberos, or if the client computer is not joined to a domain, then HTTPS transport must be used or the destination machine must be added to the TrustedHosts configuration setting."

// A server outside a domain is named and can be allowed, in the words and with
// the questions of the page (rule 547).
func TestTrustHelpNamesOneServer(t *testing.T) {
	e := ErrorExplain(refusedWEB01)
	if e == nil || e.Title != "This computer cannot sign in to WEB01 yet" || e.Fix != "trust:WEB01" || e.FixText != "Allow the sign-in to WEB01…" {
		t.Fatalf("%+v", e)
	}
	if e := trustHelp("[192.0.2.9] Connecting to remote server failed: add it to TrustedHosts"); e == nil || e.Fix != "trust:192.0.2.9" {
		t.Fatalf("%+v", e)
	}
	if trustHelp("Add the server to TrustedHosts first.") != nil || trustHelp("Connecting to remote server WEB01 failed: Access is denied.") != nil {
		t.Fatal("offered without a name, or for another refusal")
	}
	src, err := os.ReadFile("../../index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, words := range []string{"Outside one domain, Windows signs in to a server only after you allow it on this computer. If ",
		" is in a domain, use its full DNS name and a computer of that domain instead.", "title:'Allow the sign-in to '+name",
		" to the trusted computers of Windows Remote Management on this computer. Without a domain, Windows cannot prove that the server is the right one, so allow it only for a server in your own network.",
		"The entry is taken off again when the application closes. Other entries stay.", "button:'Allow'"} {
		if !strings.Contains(string(src), words) {
			t.Errorf("the page no longer says %q", words)
		}
	}
}

// Move a server live explains the refusal, asks before it allows the server,
// whatever the confirmation setting is, and a poll keeps the button.
func TestMoveServerLiveAllowsTheSignIn(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	trustAllowed = map[string]string{}
	defer func() { trustAllowed = map[string]string{} }()
	b, _ := json.Marshal(map[string]any{"status": "failed", "message": refusedWEB01, "old": "WEB01"})
	r, api, u, q := newRsTest(t, `{"status":"idle"}`, string(b))
	ui.ConfirmStyle = "none"
	l := r.liveUI
	if l.status.long == nil || l.status.Hidden {
		t.Fatal("the refusal is not explained")
	}
	line := l.status.long
	r.reload(q)
	if l.status.long != line {
		t.Fatal("a poll made the line anew")
	}
	var fix *ui.Button
	for _, c := range line.Children {
		if b, ok := c.(*ui.Button); ok {
			fix = b
		}
	}
	if fix == nil || fix.Text != "Allow the sign-in to WEB01…" {
		t.Fatalf("fix %+v", fix)
	}
	fix.OnClick()
	if fix.Disabled || api.last("/api/trustserver") != nil || len(u.Overlays()) == 0 {
		t.Fatal("it did not ask first")
	}
	u.Layout()
	d := u.Overlays()[len(u.Overlays())-1]
	widgetActs(d.Widget, func(a rowAct) {
		if a.label == "Allow" {
			a.run()
		}
	})
	q.drain(func() bool { return api.last("/api/trustserver") != nil })
	if p := api.last("/api/trustserver"); p == nil || p["server"] != "WEB01" {
		t.Fatalf("posted %v", p)
	}
	// The answer takes the refusal's place, and a poll keeps it (rule 576).
	q.drain(func() bool { return len(trustAllowed) > 0 })
	for i := 0; i < 2; i++ {
		if got := hbTexts(l.status); !strings.Contains(got, "This computer may sign in to WEB01 now. Try again.") || strings.Contains(got, "cannot sign in") || strings.Contains(got, "Allow the sign-in") {
			t.Fatal(i, got)
		}
		r.reload(q)
	}
}

// A file share row keeps its own record in History, and says what is left to
// check; a one-off task without a record offers no History (rule 548).
func TestShareRowExtras(t *testing.T) {
	r := JobRow{Key: "task:shares", Kind: "task", State: "finished", StateText: "Finished", History: "shares:old_to_new", Check: "Check who has access", Percent: -1}
	if HistoryKeyOf(r) != "shares:old_to_new" {
		t.Fatal(HistoryKeyOf(r))
	}
	if text, tone := RowHint(r); text != "Check who has access" || tone != "warn" {
		t.Fatal(text, tone)
	}
	j := NewJobs(&fakeAPI{})
	j.ctx = &ui.Ctx{}
	if j.historyTask(r) == nil {
		t.Fatal("no History for the share row")
	}
	r.History = ""
	if j.historyTask(r) != nil {
		t.Fatal("History for a task that keeps no record")
	}
}

type nwRoleAPI struct {
	nwAPI
	move func() string
}

func (a *nwRoleAPI) Get(ctx context.Context, path string, out any) error {
	if err := a.nwAPI.Get(ctx, path, out); err != nil || path != "/api/state" {
		return err
	}
	return json.Unmarshal([]byte(`{"serverMove":`+a.move()+`}`), out)
}

// Read old server waits for the result of the read (rule 541).
func TestNewMigrationReadsTheOldServer(t *testing.T) {
	was, every := ui.Motion, nwReadEvery
	ui.Motion, nwReadEvery = &ui.MotionPolicy{Setting: "off"}, 5*time.Millisecond
	defer func() { ui.Motion, nwReadEvery = was, every }()
	for _, c := range []struct {
		end, want string
		bad       bool
	}{
		{`{"status":"ready","old":"WEB01","discovery":{}}`, "Read WEB01.", false},
		{`{"status":"failed","message":"WEB01 did not answer."}`, "WEB01 did not answer.", true},
	} {
		reads := make(chan struct{}, 100)
		api := &nwRoleAPI{nwAPI: nwAPI{pfAPI{fakeAPI{}}}, move: func() string {
			reads <- struct{}{}
			if len(reads) < 5 {
				return `{"status":"discovering"}`
			}
			return c.end
		}}
		m := NewNewMigration(api)
		q := make(uiThread, 64)
		m.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
		u.Resize(ui.Size{W: 1366, H: 768})
		m.Start()
		q.drain(func() bool { return m.stRead && m.plans != nil })
		m.source, m.method = "roles", "servermove"
		m.render()
		o := m.o()
		o.RoleOld = "WEB01"
		m.discoverServerMove()
		q.drain(func() bool { return o.reading["role"] })
		if !o.busy["role"] {
			t.Error("the button is on while the read runs")
		}
		q.drain(func() bool { return o.msg["role"] == c.want })
		if o.msg["role"] != c.want || o.bad["role"] != c.bad || o.busy["role"] {
			t.Errorf("the step says %q (error %v, busy %v)", o.msg["role"], o.bad["role"], o.busy["role"])
		}
		m.Stop()
	}
}
