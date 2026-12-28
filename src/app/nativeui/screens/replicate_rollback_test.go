package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// rbkRefusal is an engine refusal that carries data.
type rbkRefusal struct{ body string }

func (e rbkRefusal) Error() string   { return "The original server was not started." }
func (e rbkRefusal) ErrBody() []byte { return []byte(e.body) }

// rbkAPI answers for an original server that is off.
type rbkAPI struct {
	*rpAPI
	refusal, state string
	powers         []map[string]any
}

func (a *rbkAPI) Post(ctx context.Context, path string, body, out any) error {
	if path != "/api/repl/livetarget-rollback" {
		return a.rpAPI.Post(ctx, path, body, out)
	}
	m, _ := body.(map[string]any)
	if m["action"] == "power" {
		p, _ := m["power"].(map[string]any)
		a.powers = append(a.powers, p)
		if p["noNetwork"] != true {
			return rbkRefusal{a.refusal}
		}
	}
	return json.Unmarshal([]byte(a.state), out)
}

const rbkOff = `{"state":{"review":"r1","answering":false,"powerReady":true,"jobState":"cut-over"}}`

// openRb opens the drawer over api and presses Turn on original server.
func openRb(t *testing.T, a *rbkAPI) (*lmWin, *ui.UI, uiThread) {
	t.Helper()
	r, api, u, q := newRpTest(t)
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	t.Cleanup(func() { ui.Motion.Setting = was })
	a.rpAPI = api
	r.api, r.ctx = a, &u.Ctx
	w := r.openRollback("a1", "j1")
	t.Cleanup(w.stop)
	q.drain(func() bool { return w.st != nil })
	w.writes.Value, w.isolated.Checked = "none", true
	w.draw()
	return w, u, q
}

func TestRollbackStartWithoutNetwork(t *testing.T) {
	a := &rbkAPI{refusal: `{"error":"x","noNetwork":true}`, state: rbkOff}
	w, u, q := openRb(t, a)
	if !w.powerOffline.Hidden || w.power.Disabled {
		t.Fatal("start without network shows before anything failed, or Turn on is off")
	}
	w.call("power")
	q.drain(func() bool { return !w.busy })
	if w.powerOffline.Hidden || w.powerOffline.Disabled {
		t.Fatalf("not offered after the refusal: hidden %v disabled %v", w.powerOffline.Hidden, w.powerOffline.Disabled)
	}
	if w.st == nil || !w.isolated.Checked || w.writes.Value != "none" {
		t.Fatal("the refusal cleared the checks; nothing changed on the server")
	}
	if !strings.Contains(w.status.Text, "was not started") {
		t.Fatalf("status %q", w.status.Text)
	}
	before := len(u.Overlays())
	w.powerOffline.OnClick()
	if len(a.powers) != 1 || len(u.Overlays()) != before+1 {
		t.Fatal("it started without asking")
	}
	// The confirmation's own button sets this and calls power.
	w.noNetwork = true
	w.call("power")
	q.drain(func() bool { return !w.busy })
	if len(a.powers) != 2 || a.powers[1]["noNetwork"] != true {
		t.Fatalf("powers %v", a.powers)
	}
	if w.offline || w.noNetwork || !w.powerOffline.Hidden || w.sent != "power" {
		t.Fatalf("offline %v noNetwork %v sent %q after it started", w.offline, w.noNetwork, w.sent)
	}
}

func TestRollbackControllerCertificate(t *testing.T) {
	a := &rbkAPI{refusal: `{"error":"x","certificate":{"thumbprint":"AB12"}}`, state: rbkOff}
	w, _, q := openRb(t, a)
	w.call("power")
	q.drain(func() bool { return !w.busy })
	if w.cert != "AB12" || w.certTick.Hidden || !strings.Contains(w.certTick.Text, "AB12") {
		t.Fatalf("cert %q hidden %v", w.cert, w.certTick.Hidden)
	}
	if w.st == nil || !w.isolated.Checked || w.offline {
		t.Fatal("a refused step changes nothing on the server, and it must not offer a start without network")
	}
}

func TestRollbackAgainAfterRollback(t *testing.T) {
	a := &rbkAPI{state: `{"state":{"review":"r1","answering":true,"computer":"SQL01","jobState":"paused","version":"3.6.47","cutoverAt":"2026-12-21T15:00:00Z"}}`}
	w, _, _ := openRb(t, a)
	if w.rollb.Hidden || w.rollb.Disabled {
		t.Fatal("a rolled-back job can't tell the target servers again")
	}
}
