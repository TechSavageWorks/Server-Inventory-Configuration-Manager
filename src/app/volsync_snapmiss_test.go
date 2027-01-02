package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInUseNoteLeadsWithWhyTheShadowCopyWasNotUsed(t *testing.T) {
	files := []string{`\\OLD\D$\data\a.mdf`, `\\OLD\D$\data\a.ldf`}
	note := vsSnapMissNote(7, files, false, "the old server's agent is older and cannot read files from a shadow copy; install this version's agent there.", vsSnapResult{}, false)
	if !strings.HasPrefix(note, "2 file(s) in use were not copied from a shadow copy on the old server: the old server's agent is older") {
		t.Fatalf("note does not lead with the reason: %q", note)
	}
	note = vsSnapMissNote(7, files, true, "", vsSnapResult{Failed: []string{`data\a.mdf: access denied`}}, false)
	if !strings.HasPrefix(note, "1 of 2 file(s) in use could not be copied from the shadow copy, for example data\\a.mdf: access denied.") {
		t.Fatalf("partial failure not named: %q", note)
	}
	if note := vsSnapMissNote(7, nil, false, "x", vsSnapResult{}, false); note != vsInUseNote(7, false) {
		t.Fatalf("no in-use files should keep the plain note: %q", note)
	}
}

func TestOnlyADomainAccountUpdatesAnAgentForTheDriveCopies(t *testing.T) {
	for _, c := range []struct {
		user string
		want bool
	}{
		{`CORP\admin`, true},
		{`admin@corp.example.com`, true},
		{`admin`, false},
		{`.\admin`, false},
		{`DEPOTMAINNEW\Administrator`, false},
		{`TARGET-VM\Administrator`, false},
		{`192.0.2.10\admin`, false},
		{`admin@corp`, false},
	} {
		if got := vsDomainAccount(c.user, "depotmainnew.corp.example.com", "TARGET-VM"); got != c.want {
			t.Errorf("%s: got %v, want %v", c.user, got, c.want)
		}
	}
}

func TestFilesInUseAreCopiedAgainOnceTheAgentAnswers(t *testing.T) {
	now := time.Now()
	p := vsPair{Letter: "D", Dest: `C:\D`, SnapMissed: true, SnapMissDown: true, LastPass: now.Add(-time.Minute)}
	if vsSnapRetryDue(p, false, now) {
		t.Fatal("retried while the agent does not answer")
	}
	if !vsSnapRetryDue(p, true, now) {
		t.Fatal("not retried once the agent answers again")
	}
	p.SnapMissDown = false
	if vsSnapRetryDue(p, true, now) {
		t.Fatal("a miss while the agent answered retried at once")
	}
	if !vsSnapRetryDue(p, true, now.Add(vsSnapRetryEvery)) {
		t.Fatal("a miss while the agent answered was never retried")
	}
	p.State = "running"
	if vsSnapRetryDue(p, true, now.Add(vsSnapRetryEvery)) {
		t.Fatal("retried a drive that is copying")
	}
}

// Rule 733: an agent update that ended the reading of files in use is over when
// the agent answers with another version; the drive is copied again at once.
func TestAnUpdateDuringAPassIsNotAFailureForLong(t *testing.T) {
	p := vsPair{SnapMissed: true, SnapMissAgent: "3.6.190"}
	for version, want := range map[string]bool{"": false, "3.6.190": false, "3.6.198": true} {
		if vsSnapMissUpdated(p, version) != want {
			t.Errorf("version %q", version)
		}
	}
	p.SnapMissed = false
	if vsSnapMissUpdated(p, "3.6.198") || vsSnapMissUpdated(vsPair{SnapMissed: true}, "3.6.198") {
		t.Error("retried without a miss, or without knowing the version before")
	}
}

func TestVolSyncMatchesIPAgentsAndResealsHeldPassword(t *testing.T) {
	plan := &vsPlan{
		Source: "OLDSRV",
		Agent:  "ag1",
		User:   `CORP\driveadmin`,
		Pairs:  []vsPair{{Letter: "D", Dest: `X:\`, Resume: true, Note: vsPasswordNote(`CORP\driveadmin`)}},
	}
	// IP-addressed agent matches via agent ID or reported computer name even when ffSameServer(Source, host) is false.
	if !vsPlanMatchesTarget(plan, "10.20.30.40", "ag1", "", ` corp\DriveAdmin `) {
		t.Fatal("IP-addressed agent did not match via agent ID")
	}
	if !vsPlanMatchesTarget(plan, "10.20.30.40", "", "oldsrv.corp.example.com", `CORP\driveadmin`) {
		t.Fatal("IP-addressed agent did not match via computer name")
	}
	if vsPlanMatchesTarget(plan, "10.20.30.40", "", "", `CORP\driveadmin`) {
		t.Fatal("unrelated IP matched without agent ID or computer name")
	}
	if vsPlanMatchesTarget(plan, "oldsrv.corp.example.com", "ag1", "OLDSRV", `CORP\other`) {
		t.Fatal("wrong user matched plan")
	}

	// Unremembered password already in memory is sealed once Remember is turned on after auth succeeds.
	store := newVCRemember(filepath.Join(t.TempDir(), "signins.json"), vcTestSeal, vcTestUnseal)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	held := "Unremembered-1"
	if !vsOfferPlanPassword(plan, &held, store, "10.20.30.40", "ag1", "OLDSRV", `CORP\driveadmin`, "Unremembered-1", now) {
		t.Fatal("offer did not match IP-addressed agent while Remember was off")
	}
	if store.Has(vsRememberKey(plan.Source)) {
		t.Fatal("password was sealed while Remember was disabled")
	}
	if err := store.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if !vsOfferPlanPassword(plan, &held, store, "10.20.30.40", "ag1", "OLDSRV", `CORP\driveadmin`, "Unremembered-1", now) {
		t.Fatal("re-sealing same already-held password was skipped")
	}
	u, pw, _, ok := store.Get(vsRememberKey(plan.Source))
	if !ok || u != `CORP\driveadmin` || pw != "Unremembered-1" {
		t.Fatalf("sealed = %q %q %v", u, pw, ok)
	}
	if plan.Pairs[0].Note != vsInterruptedNote {
		t.Fatalf("waiting password note was not cleared: %q", plan.Pairs[0].Note)
	}
	// Replacing an older password updates both memory and sealed store.
	if !vsOfferPlanPassword(plan, &held, store, "10.20.30.40", "ag1", "OLDSRV", `CORP\driveadmin`, "Updated-2", now) {
		t.Fatal("updating older held password failed")
	}
	_, pw, _, ok = store.Get(vsRememberKey(plan.Source))
	if !ok || held != "Updated-2" || pw != "Updated-2" {
		t.Fatalf("updated held/sealed = %q / %q (%v)", held, pw, ok)
	}
}

func TestVolSyncHeldAccountMatchesByAgentSourceOrComputer(t *testing.T) {
	if !vsHeldMatch("ag1", `CORP\admin`, "OLDSRV", "10.20.30.40", "ag1", "") {
		t.Fatal("bound held account did not match IP target by agent ID")
	}
	// Unbound drive plan (heldAgent == "") still matches by host name or reported computer name.
	if !vsHeldMatch("", `CORP\admin`, "OLDSRV", "oldsrv.corp.example.com", "ag1", "") {
		t.Fatal("unbound held account did not match by server name")
	}
	if !vsHeldMatch("", `CORP\admin`, "OLDSRV", "10.20.30.40", "ag1", "OLDSRV") {
		t.Fatal("unbound held account did not match IP target by computer name")
	}
	if vsHeldMatch("", `CORP\admin`, "OLDSRV", "other.corp.example.com", "ag2", "OTHER") {
		t.Fatal("unrelated server matched held account")
	}
	if vsHeldMatch("ag1", "", "OLDSRV", "oldsrv.corp.example.com", "ag1", "OLDSRV") {
		t.Fatal("empty held user matched")
	}
	if got := replAgentComputer(replAgentRow{Name: "10.20.30.40", Address: "10.20.30.40:44390"}); got != "" {
		t.Fatalf("IP name treated as computer name: %q", got)
	}
	if got := replAgentComputer(replAgentRow{Name: "OLDSRV", Address: "10.20.30.40:44390", Live: replAgentLive{Computer: "OLDSRV"}}); got != "OLDSRV" {
		t.Fatalf("computer name = %q", got)
	}
}
