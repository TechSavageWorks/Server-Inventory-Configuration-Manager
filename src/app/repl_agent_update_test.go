package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestOlderAgentsAreUpdatedByThemselvesOncePerRetry(t *testing.T) {
	row := func(id, version, platform string, reachable bool) replAgentRow {
		return replAgentRow{ID: id, Address: "pcrodbrocnew.example.com:44390", Live: replAgentLive{Reachable: reachable, Version: version, Platform: platform}}
	}
	rows := []replAgentRow{
		row("current", "3.5.36", "Windows", true),
		row("away", "3.5.30", "Windows", false),
		row("linux", "3.5.30", "Linux", true),
		row("old", "3.5.30", "Windows Server 2019", true),
	}
	state := &replAgentUpdateState{Tried: map[string]time.Time{}}
	now := time.Now()
	got, ok := replAgentUpdateNext(rows, "3.5.36", state, now)
	if !ok || got.ID != "old" {
		t.Fatalf("picked %q %v, want old", got.ID, ok)
	}
	state.Tried["old|3.5.30"] = now
	if _, ok := replAgentUpdateNext(rows, "3.5.36", state, now.Add(time.Minute)); ok {
		t.Fatal("an agent tried a minute ago was picked again")
	}
	if got, ok := replAgentUpdateNext(rows, "3.5.36", state, now.Add(replAgentUpdateRetry+time.Second)); !ok || got.ID != "old" {
		t.Fatal("an agent was not tried again after the retry time")
	}
	cutting := row("cut", "3.5.30", "Windows", true)
	cutting.Live.Jobs = []replJobView{{Status: replJobStatus{State: replStateCutover}}}
	if why := replAgentUpdateWhy(cutting, "3.5.36"); why == "" {
		t.Fatal("an agent cutting over was offered an update")
	}
	if replAgentOlder("3.5.36", "3.5.36") || replAgentOlder("", "3.5.36") || !replAgentOlder("3.5.9", "3.5.36") {
		t.Fatal("version order is wrong")
	}
	if replAgentHost("pc.example.com:44390") != "pc.example.com" || replRegisterPortFrom("pc.example.com:44400") != 44400 || replRegisterPortFrom("pc") != replAgentPort {
		t.Fatal("address parts are wrong")
	}
}

func TestALocalSignInIsNeverUsedToUpdateAnAgent(t *testing.T) {
	if !replSignInIsLocal("PCRODBROCNEW-TA", "pcrodbrocnew-ta") {
		t.Fatal("a sign-in whose domain is this computer is a local account")
	}
	if replSignInIsLocal("PCROD", "PCRODBROCNEW-TA") || replSignInIsLocal("", "X") {
		t.Fatal("a domain sign-in is not local")
	}
}

func TestPairingTheSameComputerAgainKeepsItsRecord(t *testing.T) {
	old := &replAgentRecord{Name: "PCRODBROCNEW", OS: "windows", Address: "172.16.2.20:44390"}
	again := &replAgentRecord{Name: "pcrodbrocnew", OS: "windows", Address: "pcrodbrocnew.pcrod.mass:44390"}
	if !replSameAgentComputer(old, again) {
		t.Fatal("the same computer paired by its DNS name must keep its record")
	}
	other := &replAgentRecord{Name: "PCRODOTHER", OS: "windows", Address: "x:1"}
	if replSameAgentComputer(old, other) {
		t.Fatal("another computer is a new record")
	}
	unnamed := &replAgentRecord{Name: "10.0.0.5:44390", OS: "windows", Address: "10.0.0.5:44390"}
	if replSameAgentComputer(unnamed, &replAgentRecord{Name: "10.0.0.5:44390", OS: "windows", Address: "10.0.0.6:44390"}) {
		t.Fatal("a record named by its address is matched by address only")
	}
}

func TestPairingANamesakeOnAnotherComputerAddsANewRecord(t *testing.T) {
	lookup := func(_ context.Context, host string) ([]string, error) {
		switch strings.ToLower(host) {
		case "pcrodbrocnew.pcrod.mass":
			return []string{"172.16.2.20"}, nil
		case "dc01.customer-b.local":
			return []string{"10.9.0.4"}, nil
		}
		return nil, errors.New("not found")
	}
	ctx := context.Background()
	if !replSameAgentHost(ctx, "172.16.2.20:44390", "pcrodbrocnew.pcrod.mass:44390", lookup) {
		t.Fatal("the same computer by its DNS name must match its address")
	}
	if replSameAgentHost(ctx, "10.1.0.4:44390", "dc01.customer-b.local:44390", lookup) {
		t.Fatal("another customer's DC01 must not replace this one")
	}
	if replSameAgentHost(ctx, "10.1.0.4:44390", "unknown:44390", lookup) {
		t.Fatal("a name that does not resolve proves nothing")
	}
}

func TestAgentIsNotUpdatedWhileAJobCopies(t *testing.T) {
	row := replAgentRow{}
	row.Live.Reachable, row.Live.Version = true, "3.5.30"
	row.Live.Jobs = []replJobView{{}}
	row.Live.Jobs[0].Status.State = replStateSyncing
	if why := replAgentUpdateWhy(row, "3.5.40"); why == "" {
		t.Fatal("an agent whose job is copying was offered for update")
	}
}
