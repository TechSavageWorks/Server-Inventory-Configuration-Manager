package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// An agent's version comes from the network when it does not answer this
// console, and an account typed once is offered again, never a local one.
func TestPairingKnowsTheAgent(t *testing.T) {
	was := acctPlaces
	defer func() { acctPlaces = was }()
	acctPlaces = &Places{m: map[string]json.RawMessage{}}
	r := NewReplicate(rpLocalAPI{})
	r.sign.ComputerName = "ADMIN01"
	a := RpAgentRow{ID: "a1", Name: "FS01", Address: "FS01.example.com:44390", Thumbprint: "AB"}
	if v := r.seenVer(a); v != "" {
		t.Fatalf("version %q before anything was found", v)
	}
	r.found = []NwFoundAgent{{Host: "OTHER", Version: "3.6.1"}, {Host: "fs01", Version: "3.6.60"}}
	if v := r.seenVer(a); v != "3.6.60" {
		t.Fatalf("version %q", v)
	}
	acctRemember("rpPush", `ADMIN01\james`)
	if u := r.pairAccount(a); u != "" {
		t.Fatalf("offered the local account %q", u)
	}
	acctRemember("vssource", `EXAMPLE\admin`)
	if u := r.pairAccount(a); u != `EXAMPLE\admin` {
		t.Fatalf("offered %q", u)
	}
	if u := acctDefault("asInstall", `EXAMPLE\me`); u != `EXAMPLE\admin` {
		t.Fatalf("a field never used gets %q", u)
	}
	r.state = &RpFull{}
	r.pushStarted(a, "update", "", pushAnswer{Deferred: []string{"FS01"}})
	if !strings.Contains(r.note, "FS01 is copying now") || r.isErr || r.pairing.host != "" {
		t.Fatalf("note %q", r.note)
	}
	if _, ok := r.state.AgentUpdates.Waiting["a1"]; !ok || r.state.Pushing {
		t.Fatal("the waiting update is not shown")
	}
	r.findAt = time.Now()
	r.findLost()
	if r.finding {
		t.Fatal("looked again within a minute")
	}
}
