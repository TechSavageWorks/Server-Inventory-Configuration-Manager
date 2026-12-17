package main

import (
	"encoding/json"
	"testing"
)

// The Phase 7 lab (rule 316): the Target Service ran as the probe account
// with the agent paired and ready.json current, then the console opened as
// administrator, stopped the service to take port 44380, and Review
// isolation held with "check the matching local Target Service". A service
// holding a startup pairing keeps receiving; the older reasons still keep it.
func TestServiceKeepsReceivingWithStartupPairs(t *testing.T) {
	pair := replAgentRecord{ID: "agent", Address: "10.88.0.10:44390", Thumbprint: returnPin("A"), key: "local"}
	if !serviceHoldsStartupChecks(&replConsole{agents: []*replAgentRecord{&pair}}) {
		t.Fatal("a service with a startup pairing was not reported")
	}
	unpaired := replAgentRecord{ID: "agent", Address: "10.88.0.10:44390", Thumbprint: returnPin("A")}
	for name, c := range map[string]*replConsole{"nil": nil, "empty": {}, "no key": {agents: []*replAgentRecord{&unpaired}}} {
		if serviceHoldsStartupChecks(c) {
			t.Fatalf("%s: a service without a usable pairing was reported", name)
		}
	}
	if vmServiceKeepsReceiving(replTargetInfo{OK: true}) {
		t.Fatal("an idle service was kept; the window must still take receiving over")
	}
	for name, info := range map[string]replTargetInfo{
		"startup":  {StartupChecks: true},
		"volsync":  {VolSyncRunning: true},
		"livecut":  {LiveCutRunning: true},
		"boothere": {BootHereRunning: true},
		"plan":     {VolSyncPlan: &vsPlan{}},
	} {
		if !vmServiceKeepsReceiving(info) {
			t.Fatalf("%s: the console would stop a busy service", name)
		}
	}
	var decoded replTargetInfo
	raw, _ := json.Marshal(replTargetInfo{StartupChecks: true})
	if json.Unmarshal(raw, &decoded) != nil || !decoded.StartupChecks {
		t.Fatalf("the console cannot read the service's startup flag: %s", raw)
	}
}
