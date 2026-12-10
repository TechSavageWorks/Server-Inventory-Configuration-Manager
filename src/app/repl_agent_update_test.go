package main

import (
	"context"
	"errors"
	"path/filepath"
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

func TestAnUpdateAskedForWhileACopyRunsWaitsForTheRound(t *testing.T) {
	copying := replAgentRow{ID: "a1", Name: "PCRODBROCNEW", Address: "pcrodbrocnew.example.com:44390"}
	copying.Live.Reachable, copying.Live.Version = true, "3.5.39"
	copying.Live.Jobs = []replJobView{{}}
	copying.Live.Jobs[0].Status.State = replStateSyncing
	other := replAgentRow{ID: "a2", Address: "192.0.2.10:44390"}
	other.Live.Reachable = true
	rows := []replAgentRow{copying, other}
	for _, host := range []string{"pcrodbrocnew.example.com", "PCRODBROCNEW", "pcrodbrocnew"} {
		if row, ok := replAgentForHost(context.Background(), rows, host, nil); !ok || row.ID != "a1" {
			t.Fatalf("%s did not find its agent", host)
		}
	}
	if row, ok := replAgentForHost(context.Background(), rows, "192.0.2.10", nil); !ok || row.ID != "a2" {
		t.Fatal("an address did not find its agent")
	}
	if _, ok := replAgentForHost(context.Background(), rows, "192.0.2", nil); ok {
		t.Fatal("part of an address matched an agent")
	}
	// Two customers' DC01: a name alone never picks one of them.
	a := replAgentRow{ID: "dcA", Name: "DC01", Address: "10.1.0.4:44390"}
	b := replAgentRow{ID: "dcB", Name: "DC01", Address: "10.2.0.4:44390"}
	two := []replAgentRow{a, b}
	lookup := func(_ context.Context, host string) ([]string, error) {
		if host == "dc01.customer-b.local" {
			return []string{"10.2.0.4"}, nil
		}
		return nil, errors.New("not found")
	}
	if row, ok := replAgentForHost(context.Background(), two, "dc01.customer-b.local", lookup); !ok || row.ID != "dcB" {
		t.Fatal("the typed name did not find the agent at its own address")
	}
	if _, ok := replAgentForHost(context.Background(), two, "DC01", lookup); ok {
		t.Fatal("a short name shared by two agents picked one")
	}
	full := []replAgentRow{{ID: "x", Address: "dc01.customer-a.local:44390"}}
	if _, ok := replAgentForHost(context.Background(), full, "dc01.customer-b.local", nil); ok {
		t.Fatal("a name in another domain matched")
	}
	if !replAgentCopying(copying) || replAgentCopying(other) {
		t.Fatal("copying was judged wrong")
	}
	waiting := map[string]replDeferredUpdate{"a1": {Host: "pcrodbrocnew"}, "gone": {Host: "old"}}
	if _, ok := replDeferredReady(rows, waiting); ok {
		t.Fatal("an update ran while its round copied")
	}
	if _, kept := waiting["gone"]; kept {
		t.Fatal("an update for an agent no longer listed was kept")
	}
	rows[0].Live.Jobs[0].Status.State = replStateIdle
	if id, ok := replDeferredReady(rows, waiting); !ok || id != "a1" {
		t.Fatal("the update did not run once the round ended")
	}
	rows[0].Live.Reachable = false
	if _, ok := replDeferredReady(rows, waiting); ok {
		t.Fatal("an update ran for an agent that does not answer")
	}
}

func TestAgentThatRefusesTheKeyIsPairedAgainByItself(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	refused := replAgentLive{Reachable: false, Error: "the agent key is wrong"}
	rows := []replAgentRow{
		{ID: "lin", OS: "Linux", Live: refused},
		{ID: "idle", Live: refused},
		{ID: "ok", Live: replAgentLive{Reachable: true}},
		{ID: "held", Live: refused},
	}
	state := &replAgentUpdateState{Tried: map[string]time.Time{}}
	got, ok := replAgentRepairNext(rows, "held", state, now)
	if !ok || got.ID != "held" {
		t.Fatalf("want held, got %q %v", got.ID, ok)
	}
	state.Tried["held|repair"] = now
	if _, ok := replAgentRepairNext(rows, "held", state, now.Add(time.Minute)); ok {
		t.Fatal("repaired again within the retry time")
	}
	if got, ok := replAgentRepairNext(rows, "held", state, now.Add(replAgentRepairEvery+time.Second)); !ok || got.ID != "held" {
		t.Fatalf("want held after retry time, got %q %v", got.ID, ok)
	}
}

func TestRememberedPushCredentialsPersistAndMatchWithoutDrivePlan(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	seal := func(b []byte) ([]byte, error) { return append([]byte("S:"), b...), nil }
	unseal := func(b []byte) ([]byte, error) {
		if len(b) < 2 || string(b[:2]) != "S:" {
			return nil, errors.New("bad seal")
		}
		return append([]byte(nil), b[2:]...), nil
	}
	store := newVCRemember(filepath.Join(t.TempDir(), "vcenter-signins.json"), seal, unseal)
	// Off by default: nothing is stored until enabled.
	if replRememberPushAccount(store, "pcrodbrocnew.pcrod.mass", `PCROD\jadmin`, "s3cr3t!", "PCRODBROCNEW-TA", now) {
		t.Fatal("remembered credentials while store was disabled")
	}
	if err := store.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	// Local accounts are never remembered for remote agent pushes.
	for _, local := range []string{`.\Administrator`, `PCRODBROCNEW-TA\Administrator`, `PCRODBROCNEW\Administrator`, `Administrator`} {
		if replRememberPushAccount(store, "pcrodbrocnew.pcrod.mass", local, "s3cr3t!", "PCRODBROCNEW-TA", now) {
			t.Fatalf("remembered local account %q", local)
		}
	}
	// Domain account is sealed and replaces short-name/FQDN duplicates.
	if !replRememberPushAccount(store, "PCRODBROCNEW", `PCROD\old`, "oldpass", "PCRODBROCNEW-TA", now) {
		t.Fatal("failed to remember short-name domain account")
	}
	if !replRememberPushAccount(store, "pcrodbrocnew.pcrod.mass", `PCROD\jadmin`, "s3cr3t!", "PCRODBROCNEW-TA", now.Add(time.Minute)) {
		t.Fatal("failed to remember FQDN domain account")
	}
	listed := replRememberedPushAccounts(store)
	if len(listed) != 1 || listed[0]["source"] != "pcrodbrocnew.pcrod.mass" || listed[0]["user"] != `PCROD\jadmin` {
		t.Fatalf("listed = %+v, want single FQDN entry", listed)
	}
	view := store.View()
	if len(view.Entries) != 1 || view.Entries[0].Kind != "agent" {
		t.Fatalf("view entries = %+v, want kind=agent", view.Entries)
	}
	// Matches by FQDN, short name, and IP with agent computer name.
	for _, tc := range [][2]string{
		{"pcrodbrocnew.pcrod.mass", ""},
		{"PCRODBROCNEW", ""},
		{"10.20.30.40", "PCRODBROCNEW"},
	} {
		u, pw, key, ok := replFindRememberedPushAccount(store, tc[0], tc[1], "PCRODBROCNEW-TA")
		if !ok || u != `PCROD\jadmin` || pw != "s3cr3t!" || key != "repl:pcrodbrocnew.pcrod.mass" {
			t.Fatalf("lookup(%q, %q) = (%q, %q, %q, %v)", tc[0], tc[1], u, pw, key, ok)
		}
	}
	// Unrelated server does not match.
	if _, _, _, ok := replFindRememberedPushAccount(store, "other.pcrod.mass", "OTHER", "PCRODBROCNEW-TA"); ok {
		t.Fatal("matched unrelated server")
	}
	if !replPushAuthRefused(errors.New("WinRM: Access is denied")) || replPushAuthRefused(errors.New("connection timed out")) {
		t.Fatal("replPushAuthRefused classification wrong")
	}
}
