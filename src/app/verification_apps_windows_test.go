//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVerificationWindowsReadOnlyProbesUseFixedQueries(t *testing.T) {
	host := "app.example.com"
	sql := vrDatabaseScript(host, vrApp{Kind: "sql", Target: "Owner's reports", Expected: "FIN"})
	for _, part := range []string{`app.example.com\FIN`, "Owner''s reports", "name=@database", "IntegratedSecurity=$true", "NVarChar,128"} {
		if !strings.Contains(sql, part) {
			t.Fatal(part)
		}
	}
	share := vrShareScript(host, vrApp{Kind: "share", Target: `Documents\app.txt`, Expected: "It's ready"})
	if !strings.Contains(share, `\\app.example.com\Documents\app.txt`) || !strings.Contains(share, "It''s ready") || !strings.Contains(share, "'Open','Read'") {
		t.Fatal(share)
	}
	for code, want := range map[string]string{"ONLINE": rdyPass, "OFFLINE": rdyFail, "ABSENT": rdyUnknown, "FOUND": rdyPass, "DIFFERENT": rdyFail, "LIMIT": rdyUnknown, "DENIED": rdyFail, "other": rdyUnknown} {
		if got, _ := vrWindowsResult(code, nil); got != want {
			t.Fatal(code, got)
		}
	}
}

// Drive the public readiness handler using a synthetic paired server. No
// listeners, external connections or Windows service calls are involved.
type vrWorkflowAgent struct {
	asFakeAgent
	view  replJobView
	moved bool
}

func (c *vrWorkflowAgent) Hello(context.Context) (replAgentHello, error) {
	h := replAgentHello{Computer: "MOVED-TEST", OS: "Windows", Capabilities: mcAgentCapabilities()}
	if c.moved {
		h.MovedFor = []string{c.view.Spec.ID}
	}
	return h, nil
}

func (c *vrWorkflowAgent) Jobs(context.Context) (replAgentJobs, error) {
	return replAgentJobs{Jobs: []replJobView{c.view}}, nil
}

func TestVerificationWorkflowAndDisconnectedCloseout(t *testing.T) {
	const agent = "test"
	const job = "move-1"
	newConsole := func(root string) *application {
		a := &application{token: "fixture", defaultOutputRoot: filepath.Join(root, "output")}
		a.update.appDataRoot = root
		return a
	}
	a := newConsole(t.TempDir())
	other := newConsole(t.TempDir())
	if a.readiness() == other.readiness() || a.jobDNS() == other.jobDNS() {
		t.Fatal("separate consoles shared their migration records")
	}

	client := &vrWorkflowAgent{}
	client.view.Spec.ID = job
	client.view.Spec.FilesOnly = true
	client.view.Status.State = replStatePaused
	client.view.Spec.Receiver.Address = "receiver.example.com:44380"
	client.view.Spec.Receiver.Thumbprint = strings.Repeat("2", 64)
	con := &replConsole{agents: []*replAgentRecord{{ID: agent, Address: "source.example.com:44390", Thumbprint: strings.Repeat("1", 64), key: "fixture"}}}
	con.newClient = func(*replAgentRecord) (replAgentAPI, error) { return client, nil }
	a.repl.console = con

	call := func(action string, q vrRequest, want int) []byte {
		t.Helper()
		data, err := json.Marshal(map[string]any{"agent": agent, "id": job, "action": action, "verification": q})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/repl/readiness", bytes.NewReader(data))
		req.Header.Set("X-App-Token", a.token)
		req.Header.Set("Content-Type", "application/json")
		a.handleReplReadiness(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: wanted %d, got %d: %s", action, q.Action, want, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	type response struct {
		Readiness    rdyResult
		Verification vrRecord
		Review       vrReview
	}
	var last response
	send := func(q vrRequest, want int) {
		t.Helper()
		q.Revision, q.Sequence, q.Review = last.Readiness.Revision, last.Verification.Sequence, last.Review.Token
		raw := call("verification", q, want)
		if want == 200 {
			last = response{}
			if err := json.Unmarshal(raw, &last); err != nil {
				t.Fatal(err)
			}
		}
	}
	get := vrRequest{Action: "get"}
	send(get, 200)
	send(vrRequest{Action: "plan", RTO: 45, Apps: []vrApp{{Kind: "workflow", Target: "Test workflow", Expected: "Example result"}}}, 200)
	observation := vrRequest{Action: "observe", Index: 0, Phase: "source", Status: "pass", Owner: "Example Owner", Note: "Private fixture note", Confirmed: true}
	send(observation, 200)
	if len(last.Verification.AppResults) != 1 {
		t.Fatal("missing baseline")
	}
	if v, err := other.readiness().verification(agent, job); err != nil || v.Sequence != 0 {
		t.Fatal("evidence appeared in a second profile", err)
	}

	// A server role must be confirmed even if a job says it has moved.
	cut := time.Now().UTC()
	client.view.Status.State, client.view.Status.CutoverAt = replStateCutDone, cut
	decision := vrRequest{Action: "decision", Status: "accept", Confirmed: true, Owner: "Example Owner", Note: "Private fixture note"}
	send(decision, 400)
	send(get, 200)
	observation.Phase = "moved"
	send(observation, 400)
	client.moved = true
	send(observation, 200)
	if last.Review.Pending != "" || last.Review.Accepted || len(last.Verification.AppResults) != 2 {
		t.Fatal("owner confirmation acted as acceptance")
	}
	for _, step := range []string{"assign", "correct", "pass", "resolve"} {
		id := "F001"
		if step == "assign" {
			id = ""
		}
		send(vrRequest{Action: "finding", Category: "application", Title: "Private sample", ID: id, Status: step, Confirmed: true, Owner: "Example Owner", Note: "Private fixture note"}, 200)
	}
	if last.Review.Open != 0 || last.Review.Resolved != 1 || last.Review.Accepted {
		t.Fatal("a resolved finding acted as acceptance")
	}
	send(decision, 200)
	if !last.Review.Accepted {
		t.Fatal("missing owner decision")
	}
	// Use a separate writer so the next console must reload the file.
	hist := newMHStore(a.historyDataRoot())
	if err := hist.RecordCutover(mhMigrationMeta{ID: "test-1", Name: "Private client", AgentID: agent, JobID: job, Kind: "replication", State: "completed"}, mhCutoverRun{DedupeKey: "one", StartedAt: cut.Add(-time.Minute), FinishedAt: cut, Status: "done"}); err != nil {
		t.Fatal(err)
	}

	// The active list and journal are independent files. Stop between the
	// two writes, as if the disk filled up after saving an isolated clone.
	clone := replTargetTest{ID: "test-active", Agent: agent, Job: job, Platform: "scale", Server: "private.example.com", Name: "Private clone", Started: cut, SourceVM: "Receiver", SourceID: "original", VMID: "temporary", StartUnconfirmed: true}
	active := a.replTargetTestStore()
	if err := active.Save([]replTargetTest{clone}); err != nil {
		t.Fatal(err)
	}
	send(get, 200)
	if last.Review.Accepted || last.Review.Cleanup != 1 || last.Review.Pending == "" || len(last.Verification.Tests) != 1 {
		t.Error("the console overlooked an active copy missing from verification")
	}
	// Do not convert an advisory display into a permanent test result.
	if v, err := a.readiness().verification(agent, job); err != nil || len(v.Tests) != 0 {
		t.Fatal(v.Tests, err)
	}
	if err := active.Save([]replTargetTest{}); err != nil {
		t.Fatal(err)
	}

	// A new console with no agents must export the same approved result.
	a = newConsole(a.update.appDataRoot)
	var files struct{ Record, Summary string }
	if err := json.Unmarshal(call("closeout", vrRequest{}, 200), &files); err != nil {
		t.Fatal(err)
	}
	if a.repl.console != nil {
		t.Fatal("writing reports opened a console")
	}
	for _, path := range []string{files.Record, files.Summary} {
		b, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(b), "Accepted by the business owner") || strings.Contains(string(b), "Private fixture note") != (path == files.Record) {
			t.Fatal("incorrect decision or a private note in the client report", err, path)
		}
	}
	checkCleanup := func(want string, known bool) {
		t.Helper()
		if err := json.Unmarshal(call("closeout", vrRequest{}, 200), &files); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{files.Record, files.Summary} {
			b, err := os.ReadFile(path)
			if err != nil || strings.Contains(string(b), "Accepted by the business owner") || !strings.Contains(string(b), want) || strings.Contains(string(b), "Private clone") != (known && path == files.Record) {
				t.Error("offline report overlooked active or unreadable test records", want, path, err)
			}
		}
	}
	if err := active.Save([]replTargetTest{clone}); err != nil {
		t.Fatal(err)
	}
	checkCleanup("Test copies awaiting cleanup", true)
	if err := os.WriteFile(active.path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	checkCleanup("Test cleanup could not be verified", false)
	if a.repl.console != nil {
		t.Fatal("offline cleanup checks contacted an agent")
	}
}

func TestVerificationStopOnlyReviewedTestStep(t *testing.T) {
	a := &application{token: "fixture"}
	a.update.appDataRoot = t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.repl.ttOperation = "step-2"
	a.repl.ttJob, a.repl.ttAgent = "job-a", "agent-two"
	a.repl.ttRunning, a.repl.ttCancel = true, cancel
	request := func(method, body string, want int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/repl/targettest", strings.NewReader(body))
		req.Header.Set("X-App-Token", a.token)
		req.Header.Set("Content-Type", "application/json")
		a.handleReplTargetTest(w, req)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	var state struct{ Agent, Job, Operation string }
	if err := json.Unmarshal(request("GET", "", 200), &state); err != nil || state.Agent != "agent-two" || state.Job != "job-a" || state.Operation != "step-2" {
		t.Fatal(state, err)
	}
	request("POST", `{"action":"cancel","operation":"step-1"}`, 409)
	request("POST", `{"action":"cancel"}`, 409)
	if ctx.Err() != nil {
		t.Fatal("a stale cancel stopped another test")
	}
	request("POST", `{"action":"cancel","operation":"step-2"}`, 200)
	if ctx.Err() == nil {
		t.Fatal("the reviewed test step is still running")
	}
}
