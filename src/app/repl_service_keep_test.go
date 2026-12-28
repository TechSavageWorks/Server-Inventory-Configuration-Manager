package main

import (
	"encoding/json"
	"testing"
	"time"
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

// A restart for a new version waits for running work, never for a pairing:
// a paired service of an older version ends its startup checks.
func TestServiceUpdateWaitsForRunningWorkOnly(t *testing.T) {
	for name, info := range map[string]replTargetInfo{
		"volsync":  {VolSyncRunning: true},
		"livecut":  {LiveCutRunning: true, StartupChecks: true},
		"boothere": {BootHereRunning: true},
		"round":    {Receiving: 1, StartupChecks: true},
	} {
		if !vmServiceUpdateWaits(info) {
			t.Fatalf("%s: the update would interrupt running work", name)
		}
	}
	if vmServiceUpdateWaits(replTargetInfo{OK: true, StartupChecks: true, VolSyncPlan: &vsPlan{}}) {
		t.Fatal("a paired service without running work was never updated")
	}
}

// A version that does not say what it receives is asked through its paired
// agents: only a running round to this computer holds the update.
func TestServiceUpdateWaitsForARoundSentHere(t *testing.T) {
	here, other := returnPin("A"), returnPin("B")
	job := func(state, receiver string, also ...string) replJobView {
		j := replJobView{Spec: replJobSpec{Receiver: replReceiverLink{Thumbprint: receiver}}, Status: replJobStatus{State: state}}
		for _, pin := range also {
			j.Spec.Also = append(j.Spec.Also, replExtraTarget{Receiver: replReceiverLink{Thumbprint: pin}})
		}
		return j
	}
	for name, c := range map[string]struct {
		job  replJobView
		want bool
	}{
		"round here":            {job(replStateSyncing, here), true},
		"cutover here":          {job(replStateCutover, here), true},
		"round to a second one": {job(replStateSyncing, other, here), true},
		"round elsewhere":       {job(replStateSyncing, other), false},
		"between rounds":        {job(replStateIdle, here), false},
		"paused":                {job(replStatePaused, here), false},
	} {
		if got := replJobSendsTo(c.job, here); got != c.want {
			t.Errorf("%s: waits %v, want %v", name, got, c.want)
		}
	}
}

// A sender that vanished must not hold an update for good.
func TestReceivingCountsLiveSessionsOnly(t *testing.T) {
	fresh, gone, checking, finishing, busy := &vmReceiverSession{seen: time.Now()}, &vmReceiverSession{seen: time.Now().Add(-time.Hour)},
		&vmReceiverSession{rescanning: true}, &vmReceiverSession{}, &vmReceiverSession{}
	finishing.finishing.Store(true)
	busy.mu.Lock()
	defer busy.mu.Unlock()
	r := &vmReceiver{sessions: map[string]*vmReceiverSession{"gone": gone}}
	if n := r.Receiving(); n != 0 {
		t.Fatalf("an abandoned session counts as receiving: %d", n)
	}
	r.sessions = map[string]*vmReceiverSession{"fresh": fresh, "gone": gone, "checking": checking, "finishing": finishing, "busy": busy}
	if n := r.Receiving(); n != 4 {
		t.Fatalf("%d of 4 live sessions counted", n)
	}
}

// Lab, plain Server 2012: the application opened 4 minutes after Windows
// started, before the delayed Target Service, and took port 44380. The
// service failed four times and stayed stopped.
func TestTheTargetServiceStartsBeforeTheWindowReceives(t *testing.T) {
	for _, c := range []struct {
		name                                 string
		installed, running, automatic, admin bool
		uptime                               time.Duration
		want                                 string
	}{
		{"no service", false, false, false, true, 4 * time.Minute, receiverServiceGo},
		{"runs already", true, true, true, true, 4 * time.Minute, receiverServiceGo},
		{"turned off by a person", true, false, false, true, 4 * time.Minute, receiverServiceGo},
		{"late, administrator", true, false, true, true, 4 * time.Minute, receiverServiceStart},
		{"stopped long ago, administrator", true, false, true, true, 48 * time.Hour, receiverServiceStart},
		{"late, no administrator", true, false, true, false, 4 * time.Minute, receiverServiceWait},
		{"never came, no administrator", true, false, true, false, 10 * time.Minute, receiverServiceGo},
	} {
		if got := receiverServiceFirst(c.installed, c.running, c.automatic, c.admin, c.uptime); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
