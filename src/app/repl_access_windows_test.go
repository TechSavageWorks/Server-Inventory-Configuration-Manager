//go:build windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type accessFixture struct {
	rvConsoleFixture
	peer accessPeer
	host string
	// Rule 328: refuse every read (a machine problem) or only the
	// address-profile read.
	refuseAll, refuseProfile bool
	saves                    int
}

// SaveJob keeps the job the agent would now report (rule 329).
func (x *accessFixture) SaveJob(_ context.Context, spec replJobSpec) (replJobView, error) {
	x.saves++
	x.jobs[0].Spec = spec
	return x.jobs[0], nil
}

func (x *accessFixture) Hello(ctx context.Context) (replAgentHello, error) {
	h, _ := x.rvConsoleFixture.Hello(ctx)
	h.Computer = x.host
	return h, nil
}
func (x *accessFixture) accessInfo(ctx context.Context, q accessQuery) (accessPeer, error) {
	if q.Job != "" && (q.Job != x.jobs[0].Spec.ID || q.Revision != rvRevision(x.jobs[0].Spec)) {
		return accessPeer{}, errAccessPeer
	}
	if x.refuseAll || q.Profile && x.refuseProfile {
		return accessPeer{}, errAccessPeer
	}
	return x.peer, nil
}
func (x *accessFixture) returnCutover(_ context.Context, id string, p rvCutoverApproval) error {
	if id != x.jobs[0].Spec.ID || !p.matches(x.jobs[0].Spec, time.Now()) {
		return errAccessPeer
	}
	x.approvals++
	return nil
}

func isolationApp(t *testing.T, p *isolatedPair, x *accessFixture) (*application, *replConsole, *rvStore) {
	a := &application{token: "local"}
	a.update.appDataRoot = t.TempDir()
	a.reverse.access = p.apply
	c := &replConsole{seen: map[string]*replSeenJob{}, agents: []*replAgentRecord{{ID: "agent", Address: "agent:44390", Thumbprint: returnPin("A"), key: "local"}}}
	c.newClient = func(record *replAgentRecord) (replAgentAPI, error) { return x, nil }
	a.repl.console = c
	return a, c, a.rvStoreGet()
}

func accessPost(t *testing.T, a *application, q map[string]any, want int) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/repl/reverse", strings.NewReader(returnJSON(q)))
	req.Header.Set("X-App-Token", "local")
	w := httptest.NewRecorder()
	a.handleReplReverse(w, req)
	if w.Code != want {
		t.Fatalf("%s got %d, expected %d: %.220s", q["action"], w.Code, want, w.Body.String())
	}
	var body map[string]any
	returnOK(t, json.Unmarshal(w.Body.Bytes(), &body))
	if rec, ok := body["record"].(map[string]any); ok {
		if _, ok := rec["sealed"].(bool); !ok {
			t.Fatal("unexpected secret projection")
		}
	}
	return body
}

func TestClientIsolationConsoleForward(t *testing.T) {
	ctx := context.Background()
	p, r, info := isolationFixture()
	_, spec, e, _ := returnFixture(t)
	spec.Disks[0].Target = "disk-2"
	spec.Disks[0].TargetDevice = info.Target
	forward := returnView(spec, time.Now().Add(-time.Hour), false)
	x := &accessFixture{host: r.Server, peer: info}
	x.jobs = []replJobView{forward}
	a, c, s := isolationApp(t, p, x)
	choice := r.Access.Choice
	q := map[string]any{"action": "access-preview", "agent": "agent", "job": "job-1", "access": choice}
	a.serviceMode = true
	accessPost(t, a, q, 403)
	a.serviceMode = false
	q["before"] = p.actual
	accessPost(t, a, q, 400)
	delete(q, "before")
	p.actual.Replacement.Rules = []string{"foreign"}
	accessPost(t, a, q, 409)
	p.actual.Replacement.Rules = nil
	x.peer.Adapter = info.Receiver
	accessPost(t, a, q, 409)
	x.peer = info
	preview := accessPost(t, a, q, 200)
	if p.writes != 0 || len(s.List()) != 0 || preview["serving"] != accessOriginal {
		t.Fatal("preview was not read-only")
	}
	q["action"], q["sole"], q["services"], q["confirm"], q["reference"], q["reviewed"] = "access-enable", true, true, "Orders", "case-88", preview["reviewed"]
	choice.UDP = "500"
	q["access"] = choice
	accessPost(t, a, q, 409)
	q["access"] = r.Access.Choice
	accessPost(t, a, q, 200)
	accessPost(t, a, q, 409)
	r, ok := s.accessFor(r.Agent, r.Job)
	if !ok || p.writes != 1 || !r.Access.exact(p.actual, r.ID, accessOriginal) {
		t.Fatal("standby not isolated")
	}
	accessPost(t, a, map[string]any{"action": "cancel", "id": r.ID}, 400)
	returnRefuse(t, a.rdyGateCutover(r.Agent, forward, "bulk-cutover", "", nil))
	returnRefuse(t, a.rdyGateCutover(r.Agent, forward, "schedule", "", nil))
	if _, ok := s.accessFor(r.Agent, ""); !ok {
		t.Fatal("active pairing could be forgotten")
	}
	if index := s.accessIndex(); len(index) != 1 || index[0]["id"] != r.ID || strings.Contains(returnJSON(index), "case-88") || strings.Contains(returnJSON(index), r.Access.Choice.TestIP) {
		t.Fatal("unexpected polling index")
	}
	// Rule 367: the page's Cut over sends the index's "version" as
	// accessVersion, so it must be the client access version the cutover
	// check compares.
	if v, _ := index0Version(s.accessIndex()); v != r.Access.Version || r.accessCurrent(v) != nil || r.accessCurrent(v-1) == nil {
		t.Fatalf("the polling index version %d is not the client access version %d", v, r.Access.Version)
	}
	alias := forward.Spec
	alias.ID = "another"
	returnRefuse(t, s.accessCutover("other agent", alias, "cutover"))
	alias.Disks = []replDiskMap{{TargetDevice: nativeHash("unrelated disk")}}
	returnOK(t, s.accessCutover("other agent", alias, "cutover"))
	q = map[string]any{"id": r.ID, "action": "access-check", "accessVersion": r.Access.Version}
	if result := accessPost(t, a, q, 200); result["originalPower"] != "Running" {
		t.Fatal("power missing")
	}
	edited := forward
	edited.Spec.Name = "new"
	returnRefuse(t, a.accessForward(ctx, c, x, r, edited))
	if x.approvals != 0 || p.writes != 1 {
		t.Fatal("changed job dispatched")
	}
	returnOK(t, a.accessForward(ctx, c, x, r, forward))
	if x.approvals != 1 || !r.Access.exact(p.actual, r.ID, accessClosed) {
		t.Fatal("unsafe cutover")
	}
	accessPost(t, a, q, 409)
	r, _ = s.Get(r.ID)
	q = map[string]any{"id": r.ID, "action": "access-test", "accessVersion": r.Access.Version, "sole": true, "services": true, "confirm": "Orders", "reference": "case-88"}
	accessPost(t, a, q, 409)
	final := returnView(spec, time.Now().Add(-2*time.Second), true)
	replNoteSeenHost(c.seen, r.Agent, r.Server, []replJobView{final})
	if !r.accessReceipt(c.Seen(r.Agent, r.Job)) {
		t.Fatal("verified receipt missing")
	}
	accessPost(t, a, q, 409)
	p.actual.Original.Power = "Off"
	accessPost(t, a, q, 409)
	x.peer = accessPeer{Adapter: info.Receiver, Boot: info.Target}
	accessPost(t, a, q, 200)
	r, _ = s.Get(r.ID)
	if !r.Access.exact(p.actual, r.ID, accessTestReplacement) {
		t.Fatal("incorrect exception")
	}
	q["action"], q["accessVersion"] = "access-open", r.Access.Version
	accessPost(t, a, q, 409)
	q["expected"], q["read"], q["write"], q["readBack"] = "one", "one", "two", "two"
	accessPost(t, a, q, 200)
	r, _ = s.Get(r.ID)
	if !r.Access.exact(p.actual, r.ID, accessReplacement) {
		t.Fatal("incorrect new owner")
	}
	// A separate takeover must preserve the operation ID and its owned rules.
	ask := map[string]any{"action": "plan", "agent": r.Agent, "job": r.Job}
	plan := accessPost(t, a, ask, 200)
	base, _, _, _ := returnFixture(t)
	ask["action"], ask["evidence"], ask["takeover"], ask["confirm"] = "takeover", returnJSON(e.Common), base.Return.Takeover, r.Server
	ask["reviewed"], ask["sole"], ask["protected"] = plan["takeoverKey"], true, true
	accessPost(t, a, ask, 200)
	open, ok := s.Open(r.Agent, r.Job)
	if !ok || open.ID != r.ID || !open.Access.at(accessReplacement) || open.Return == nil || len(s.List()) != 1 {
		t.Fatal("isolation lost at takeover")
	}
	accessPost(t, a, map[string]any{"action": "media", "id": r.ID, "agent": r.Agent, "job": r.Job, "target": "physical", "revision": open.Return.Version}, 409)
	q["action"], q["accessVersion"] = "access-remove", open.Access.Version
	accessPost(t, a, q, 409)
}

// A single-address lab can hand the old receiver address to the original
// VM. Its paused forward job still reserves that name on the replacement.
func TestClientIsolationInheritedReceiver(t *testing.T) {
	ctx := context.Background()
	p, policy, info := isolationFixture()
	r, spec, e, _ := returnFixture(t)
	now := time.Now().UTC()
	r.Server = policy.Server
	r.Access = policy.Access
	r.Access.State = accessReplacement
	r.Access.Dispatched = now.Add(-time.Hour)
	spec.Disks[0].Target, spec.Disks[0].TargetDevice = "disk-0", info.Target
	r.Access.JobRevision = rvRevision(spec)
	r.Receiver = strings.ToUpper(spec.Receiver.Address) + ":44380"
	old := replJobView{Spec: spec, Status: replJobStatus{State: replStatePaused}}
	x := &accessFixture{host: r.Server, peer: accessPeer{Adapter: info.Receiver, Boot: info.Target}}
	x.jobs = []replJobView{old}
	a, c, s := isolationApp(t, p, x)
	final := returnView(spec, now.Add(-time.Minute), true)
	replNoteSeenHost(c.seen, r.Agent, r.Server, []replJobView{final})
	r.Return.Boundary = *c.Seen(r.Agent, r.Job).Boundary
	p.actual = r.Access.desired(p.actual, r.ID, accessReplacement)
	// New connections must refuse the reservation before declaring intent.
	returnRefuse(t, r.rvCheckReceiverJobs(x.jobs, nil))
	// Simulate the saved intent from a previous build.
	q := returnReview(t, r, e)
	returnRefuse(t, s.rvSeed(&r, q, now, func() (replJobView, error) { return replJobView{}, errAccessPeer }))
	q.Revision, q.Reference = r.Return.Version, "checked-previous-job"
	retry := func() error { return a.rvContinue(ctx, s, c, &r, "retry-review", q) }
	returnRefuse(t, retry()) // both VMs on
	p.actual.Original.Power = "Off"
	x.peer.Boot = info.Boot
	returnRefuse(t, retry())
	x.peer.Boot = info.Target
	for _, change := range []func(*replJobView){
		func(v *replJobView) { v.Status.State = replStateIdle },
		func(v *replJobView) { v.Spec.ID = "another-job" },
		func(v *replJobView) { v.Spec.Name = "changed" },
		func(v *replJobView) { v.Spec.Receiver.Thumbprint = r.Thumbprint },
		func(v *replJobView) { v.Spec.ReturnID = r.ID },
	} {
		bad := old
		change(&bad)
		x.jobs = []replJobView{bad}
		returnRefuse(t, retry())
	}
	x.jobs = []replJobView{old, old}
	returnRefuse(t, retry())
	if r.Return.Retried || r.Return.Step != rvSeeding {
		t.Fatal("consumed review while uncertain")
	}
	x.jobs = []replJobView{old}
	returnOK(t, retry())
	if r.Return.Step != rvReview || !r.Return.Retried || r.ReverseJob != "" || p.writes != 0 || !r.Access.exact(p.actual, r.ID, accessReplacement) {
		t.Fatal("review must leave jobs and client access alone")
	}
	returnRefuse(t, retry())
	returnRefuse(t, r.rvCheckReceiverJobs(x.jobs, nil))
	r.Receiver = "unused:44380"
	returnOK(t, r.rvCheckReceiverJobs(x.jobs, nil))
}

func TestClientIsolationGuidedReturn(t *testing.T) {
	ctx := context.Background()
	p, policy, info := isolationFixture()
	r, spec, e, _ := returnFixture(t)
	reverse := rvReverseSpec(spec, r.Disks, replReceiverLink{Address: r.Receiver, Thumbprint: r.Thumbprint})
	reverse.ID, reverse.ReturnID = "reverse", r.ID
	reverse.Disks[0].Size, reverse.Disks[0].TargetDevice, reverse.Disks[0].ReturnIdentity = 4096, r.Disks[0].Device, r.Disks[0].Identity
	x := &accessFixture{host: r.Server, peer: accessPeer{Adapter: info.Receiver, Boot: info.Target, Receiver: info.Adapter, Target: info.Boot}}
	x.jobs = []replJobView{returnView(reverse, time.Now().Add(-time.Minute), false)}
	a, c, s := isolationApp(t, p, x)
	returnOK(t, s.rvSeed(&r, returnReview(t, r, e), time.Now(), func() (replJobView, error) { return x.jobs[0], nil }))
	query := map[string]any{"action": "access-preview", "id": r.ID, "agent": r.Agent, "job": "reverse", "revision": r.Return.Version, "access": policy.Access.Choice}
	preview := accessPost(t, a, query, 200)
	if preview["serving"] != accessReplacement {
		t.Fatal("wrong serving machine")
	}
	query["action"], query["reviewed"], query["confirm"], query["sole"], query["services"], query["reference"] = "access-enable", preview["reviewed"], r.Name, true, true, "return-1"
	accessPost(t, a, query, 200)
	r, _ = s.accessFor("agent", "reverse")
	if len(r.Sealed) == 0 || !r.Access.exact(p.actual, r.ID, accessReplacement) {
		t.Fatal("lost sealed identity or original not isolated")
	}
	approval := rvConfirmation{Sole: true, Confirm: r.Server, Reference: "freeze-1", Revision: r.Return.Version}
	returnRefuse(t, a.rvContinue(ctx, s, c, &r, "freeze", approval))
	if p.writes != 1 {
		t.Fatal("blocked before freeze confirmation")
	}
	approval.Services = true
	returnOK(t, a.rvContinue(ctx, s, c, &r, "freeze", approval))
	if !r.Access.exact(p.actual, r.ID, accessClosed) || r.Return.FrozenAt.IsZero() {
		t.Fatal("both sides must be blocked")
	}
	p.actual.Original.Disk = "changed"
	returnRefuse(t, a.rvReviewedCutover(ctx, x, r.Agent, x.jobs[0]))
	if x.approvals != 0 {
		t.Fatal("changed adapter allowed")
	}
	p.actual.Original.Disk = "first"
	returnOK(t, a.rvReviewedCutover(ctx, x, r.Agent, x.jobs[0]))
	r.Return.Final = &rvReviewResult{LastCommit: nativeHash("order-2")}
	r.Return.Reverse = &rvBoundary{Job: "reverse"}
	r.Return.advance(rvClient, "unconfirmed", "", time.Now())
	returnOK(t, s.Put(r))
	p.actual.Replacement.Power = "Off"
	x.host = r.Return.Boundary.Host
	x.peer = info
	test := rvConfirmation{Confirm: x.host, Sole: true, Services: true, Reference: "probe-1", Revision: r.Return.Version, Expected: "order-2", Read: "order-2", Write: "order-3", ReadBack: "order-3"}
	returnRefuse(t, a.rvContinue(ctx, s, c, &r, "client", test))
	manage := func(action string, want int) {
		t.Helper()
		query["action"], query["revision"], query["accessVersion"] = action, r.Return.Version, r.Access.Version
		accessPost(t, a, query, want)
		r, _ = s.Get(r.ID)
	}
	manage("access-open", 409)
	manage("access-test", 200)
	manage("access-open", 409)
	returnOK(t, a.rvContinue(ctx, s, c, &r, "client", test))
	manage("access-block", 200)
	if r.Return.Step != rvClient || !r.Return.ClientAt.IsZero() {
		t.Fatal("new hold reused old client evidence")
	}
	manage("access-open", 409)
	manage("access-test", 200)
	test.Revision = r.Return.Version
	returnOK(t, a.rvContinue(ctx, s, c, &r, "client", test))
	p.actual.Replacement.Power = "Running"
	manage("access-open", 409)
	p.actual.Replacement.Power = "Off"
	manage("access-open", 200)
	if !r.Access.at(accessOriginal) || !r.Access.exact(p.actual, r.ID, accessOriginal) || r.Return.Step != rvProtect {
		t.Fatal("did not preserve protection")
	}
}

// Rule 328: a second disk or adapter on a machine is refused by the agent
// before any address is read. The review must not send the administrator to
// the adapter's IP settings for it; only a refused address profile may.
func TestClientIsolationNamesMachineProblemBeforeAddresses(t *testing.T) {
	p, r, info := isolationFixture()
	_, spec, _, _ := returnFixture(t)
	spec.Disks[0].Target = "disk-2"
	spec.Disks[0].TargetDevice = info.Target
	x := &accessFixture{host: r.Server, peer: info}
	x.jobs = []replJobView{returnView(spec, time.Now().Add(-time.Hour), false)}
	a, _, _ := isolationApp(t, p, x)
	choice := r.Access.Choice
	choice.Restore = true
	q := map[string]any{"action": "access-preview", "agent": "agent", "job": "job-1", "access": choice}
	x.refuseAll = true
	got, _ := accessPost(t, a, q, 409)["error"].(string)
	if got != errAccessPeer.Error() || strings.Contains(got, "IP addresses") || strings.Contains(got, "SIMM") {
		t.Fatalf("machine problem reported as %q", got)
	}
	x.refuseAll, x.refuseProfile = false, true
	got, _ = accessPost(t, a, q, 409)["error"].(string)
	if got != errBootNetwork.Error() {
		t.Fatalf("address problem reported as %q", got)
	}
}

// Rule 329: reviewing isolation with the application check sets the job to
// stop the database before the final copy, then binds that job, so the
// isolation and the agent agree on the revision.
func TestClientIsolationReviewStopsTheDatabaseBeforeTheFinalCopy(t *testing.T) {
	p, r, info := isolationFixture()
	_, spec, _, _ := returnFixture(t)
	spec.Disks[0].Target = "disk-2"
	spec.Disks[0].TargetDevice = info.Target
	spec.StopServices, spec.NoStopFor = nil, "agent"
	x := &accessFixture{host: r.Server, peer: info}
	x.jobs = []replJobView{returnView(spec, time.Now().Add(-time.Hour), false)}
	a, _, _ := isolationApp(t, p, x)
	choice := r.Access.Choice
	choice.TCP, choice.Applications, choice.Restore = "445,1433", true, true
	accessPost(t, a, map[string]any{"action": "access-preview", "agent": "agent", "job": "job-1", "access": choice}, 409)
	got := x.jobs[0].Spec
	if x.saves != 1 || !lrContains(got.StopServices, "MSSQLSERVER") || got.NoStopFor != "" {
		t.Fatalf("the review did not set the cutover to stop the database: saves=%d %v %q", x.saves, got.StopServices, got.NoStopFor)
	}
	accessPost(t, a, map[string]any{"action": "access-preview", "agent": "agent", "job": "job-1", "access": choice}, 409)
	if x.saves != 1 {
		t.Fatal("a second review saved the job again")
	}
	choice.TCP, choice.Applications, choice.Restore = r.Access.Choice.TCP, false, false
	x.jobs[0].Spec.StopServices, x.jobs[0].Spec.NoStopFor = nil, "agent"
	preview := accessPost(t, a, map[string]any{"action": "access-preview", "agent": "agent", "job": "job-1", "access": choice}, 200)
	if preview["warning"] != accessWritersWarning || x.saves != 1 {
		t.Fatalf("no warning when the cutover stops nothing: %v", preview["warning"])
	}
}

func index0Version(index []map[string]any) (int, bool) {
	if len(index) == 0 {
		return 0, false
	}
	v, ok := index[0]["version"].(int)
	return v, ok
}
