package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func coVerifiedJob(t *testing.T) coInput {
	t.Helper()
	_, v, s, now := vrCloseFixture(t)
	m := mhMigration{AgentID: v.Agent, JobID: v.Job, Name: "Private server", Source: "Private source", Target: "Private target", Cutovers: []mhCutoverRun{{
		StartedAt: s.Cutover.Add(-15 * time.Minute), FinishedAt: s.Cutover.Add(time.Minute), Status: "done",
		Phases: []mhCutoverPhase{{ID: mhPhaseTurnOffSource, StartedAt: s.Cutover.Add(-time.Minute), Status: "done"}},
	}}}
	return coInput{Verification: v, Migration: m, Now: now, Exceptions: []rdyExcept{{Check: "application", Owner: "Private approver", Reason: "Private detail", Created: s.Cutover.Add(-time.Hour), Expires: now.Add(time.Hour)}}}
}

func TestCloseoutReportsShareOutcomesAndProtectClientCopy(t *testing.T) {
	in := coVerifiedJob(t)
	v := &in.Verification
	s := *v.LastScope
	step := func(id, category, status string) {
		t.Helper()
		obs := vrObservation{Status: status, At: in.Now, Owner: "Private person", Note: "Private observation"}
		if err := v.finding(s, id, category, "Private finding", "", obs, true); err != nil {
			t.Fatal(err)
		}
		v.Sequence++
		in.Now = in.Now.Add(time.Second)
	}
	step("", "application", "assign")
	step("F001", "", "correct")
	step("F001", "", "pass")
	step("F001", "", "resolve")
	step("", "test", "assign")
	step("F002", "", "exception")
	step("", "access", "assign")
	v.Tests = []vrTest{{replTargetTest: replTargetTest{Server: "Private cluster", Name: "Private isolated VM", StartUnconfirmed: true}, Cleanup: "removed"}}
	v.ServiceRuns = []vrStartupRun{{ID: "Private operation", State: rdyFail, Outcomes: []vrServiceOutcome{{Name: "Private service", Status: rdyFail, Detail: "Private error"}}}}
	r := coBuild(in)
	if r.Verification.Review.Accepted || r.Verification.Access.Seconds == nil || *r.Verification.Access.Seconds != 21*60 {
		t.Fatal(r.Verification)
	}
	tech, client := coTechnicalDoc(r), coClientDoc(r)
	clientText := srDocText(client)
	if !r.Outage.UpperBound || !strings.Contains(clientText, "exact interruption was not recorded") || strings.Contains(clientText, "New server in production") || strings.Contains(clientText, "unavailable for") {
		t.Fatal("missing phase times became a measured outage")
	}
	partial, _ := coFixture()
	partial.Cutovers[0].Status = "failed"
	if coMeasureOutage(&partial.Cutovers[0]).Known {
		t.Fatal("partial cutover reported as a measured outage")
	}
	for _, doc := range []srDoc{tech, client} {
		body := srDocText(doc)
		for _, want := range []string{"Resolved: 1", "Accepted exceptions: 1", "Outstanding findings: 1", "Business acceptance: Awaiting a decision", "Time to confirmation: 21 min", "Verify access with the affected users."} {
			if !strings.Contains(body, want) {
				t.Errorf("missing %q in %s", want, doc.Kind)
			}
		}
	}
	for _, want := range []string{"Startup unconfirmed", "Private isolated VM", "Private approver", "Private finding", "Private service", "Private host", "Private observation", "Correction recorded", "Retest passed", "Signed off", "Exception accepted"} {
		if !strings.Contains(srDocText(tech), want) {
			t.Errorf("technical record missing %q", want)
		}
	}
	folder := t.TempDir()
	record, page, err := coWrite(folder, r, "test")
	if err != nil {
		t.Fatal(err)
	}
	for i, html := range []string{record, page} {
		base := strings.TrimSuffix(html, ".html")
		data, err := os.ReadFile(html)
		if err != nil {
			t.Fatal(err)
		}
		pdf, err := os.ReadFile(base + ".pdf")
		if err != nil || !strings.HasPrefix(string(pdf), "%PDF") {
			t.Fatal("missing PDF", err)
		}
		word := docxNavigationParts(t, base+".docx")["word/document.xml"]
		for _, body := range []string{word, string(data)} {
			if !strings.Contains(body, "Outstanding findings") {
				t.Errorf("export missing verification section %s", html)
			}
			if i == 1 && strings.Contains(body, "Private") {
				t.Error("private notes in client export")
			}
		}
	}
	if strings.Contains(filepath.Base(page)+client.Title+srDocText(client), "Private") {
		t.Fatal("internal values in client copy")
	}
}

func TestCloseoutRequiresExplicitCurrentAcceptance(t *testing.T) {
	in := coVerifiedJob(t)
	v := &in.Verification
	s := *v.LastScope
	if coBuild(in).Verification.Review.Accepted {
		t.Fatal("technical completion implied acceptance")
	}
	e := vrObservation{Owner: "Business owner", Note: "Workflows reviewed", Status: "accept", At: in.Now}
	if err := v.decision(s, e, true, "Private host"); err != nil {
		t.Fatal(err)
	}
	v.Sequence++
	r := coBuild(in)
	if !r.Verification.Archived || !r.Verification.Review.Accepted {
		t.Fatal("saved move decision lost")
	}
	in.Migration.State = "rolled-back"
	undone := coBuild(in)
	if undone.Verification.Review.Accepted || undone.Verification.Access.Seconds != nil || !strings.Contains(srDocText(coClientDoc(undone)), "was rolled back") {
		t.Fatal("rollback inherited the prior acceptance")
	}
	in.Migration.State = "completed"
	changed := s
	changed.Revision = "different"
	in.CurrentScope = &changed
	if coBuild(in).Verification.Review.Accepted {
		t.Fatal("old settings accepted")
	}
	in.CurrentScope = nil
	in.Migration.Cutovers = append(in.Migration.Cutovers, mhCutoverRun{StartedAt: in.Now.Add(-time.Minute), FinishedAt: in.Now, Status: "done"})
	if coBuild(in).Verification.Review.Accepted {
		t.Fatal("different move accepted")
	}
	in.Migration.JobID = "unrelated"
	if !coBuild(in).Verification.Unavailable || strings.Contains(srDocText(coTechnicalDoc(coBuild(in))), "Private workspace") {
		t.Fatal("cross-job evidence")
	}
	in.VerificationError = true
	if !strings.Contains(srDocText(coClientDoc(coBuild(in))), "could not be read") {
		t.Fatal("unreadable evidence appeared clean")
	}
}
