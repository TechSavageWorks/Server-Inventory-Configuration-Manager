package main

import (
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
