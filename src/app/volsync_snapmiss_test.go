package main

import (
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
		{`PCRODBROCNEW\Administrator`, false},
		{`TARGET-VM\Administrator`, false},
		{`192.0.2.10\admin`, false},
		{`admin@corp`, false},
	} {
		if got := vsDomainAccount(c.user, "pcrodbrocnew.corp.example.com", "TARGET-VM"); got != c.want {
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
