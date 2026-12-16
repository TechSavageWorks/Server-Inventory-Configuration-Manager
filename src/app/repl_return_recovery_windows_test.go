//go:build windows

package main

import (
	"context"
	"testing"
	"time"
)

type pausedReturnAgent struct {
	*accessFixture
	offline bool
	resumes []rvResumeApproval
}

func (x *pausedReturnAgent) Hello(ctx context.Context) (replAgentHello, error) {
	if x.offline {
		return replAgentHello{}, errAccessPeer
	}
	return x.accessFixture.Hello(ctx)
}
func (x *pausedReturnAgent) resumeReturn(_ context.Context, q rvResumeApproval) error {
	x.resumes = append(x.resumes, q)
	return nil
}

// Exercise the Windows console routes. Only the hypervisor and the remote
// responses are fixtures. A preview cannot stand in for a new ownership read.
func TestGuidedReturnRecoveryConsole(t *testing.T) {
	_, r, pair, job, e, _ := returnRecoveryFixture(t)
	peer := accessPeer{Boot: r.Access.ReplacementDisk, Target: r.Access.OriginalDisk,
		Adapter: accessMAC(pair.actual.Replacement.MAC), Receiver: accessMAC(pair.actual.Original.MAC)}
	base := &accessFixture{host: r.Server, peer: peer}
	base.jobs = []replJobView{job}
	x := &pausedReturnAgent{accessFixture: base}
	a, c, s := isolationApp(t, pair, base)
	c.newClient = func(*replAgentRecord) (replAgentAPI, error) { return x, nil }
	returnOK(t, s.Put(r))
	q := map[string]any{"action": "template", "id": r.ID, "revision": r.Return.Version}
	x.offline = true
	accessPost(t, a, q, 409)
	x.offline = false
	tpl := accessPost(t, a, q, 200)["template"].(map[string]any)
	if tpl["boundary"] != e.Boundary {
		t.Fatal("template does not name this pause")
	}
	q["action"], q["evidence"] = "preview", returnJSON(e)
	p := accessPost(t, a, q, 200)["preview"].(map[string]any)
	q["action"], q["reviewed"], q["confirm"], q["sole"], q["services"] = "resume-return", p["digest"], r.Server, true, true
	writes := pair.writes
	good := pair.actual
	for name, edit := range map[string]func(){
		"lost-contact":     func() { x.offline = true },
		"wrong-boot":       func() { x.peer.Boot = x.peer.Target },
		"other-receiver":   func() { x.peer.Receiver = x.peer.Adapter },
		"replacement-off":  func() { pair.actual.Replacement.Power = "Off" },
		"wrong-disk":       func() { pair.actual.Original.Disk = "different" },
		"original-open":    func() { pair.actual.Original.Rules = nil },
		"replacement-open": func() { pair.actual.Replacement.Rules = nil },
		"second-job":       func() { x.jobs = append(x.jobs, job) },
		"agent-restarted":  func() { x.jobs[0].Status.ReturnPause = nativeHash("new pause") },
		"copy-active":      func() { x.jobs[0].Status.State = replStateSyncing },
		"recovery-active":  func() { x.jobs[0].Status.RestoringServices = true },
		"expired":          func() { old := e; old.Observed = time.Now().Add(-time.Hour); q["evidence"] = returnJSON(old) },
	} {
		t.Run(name, func(t *testing.T) {
			edit()
			accessPost(t, a, q, 409)
			x.offline, x.peer, pair.actual, x.jobs = false, peer, good, []replJobView{job}
			q["evidence"] = returnJSON(e)
			if len(x.resumes) != 0 || pair.writes != writes || x.approvals != 0 {
				t.Fatal("unsafe operation after drift")
			}
			if saved, ok := s.Get(r.ID); !ok || !saved.recoveryReview() || !saved.Access.at(accessClosed) {
				t.Fatal("lost hold or isolation")
			}
		})
	}
	q["action"] = "resolve"
	q["reference"] = "typed-ticket"
	accessPost(t, a, q, 409)
	q["action"], q["evidence"] = "preview", returnJSON(e)
	q["reviewed"] = accessPost(t, a, q, 200)["preview"].(map[string]any)["digest"]
	q["action"] = "resume-return"
	accessPost(t, a, q, 200)
	accessPost(t, a, q, 409)
	current, _ := s.Get(r.ID)
	if len(x.resumes) != 1 || x.resumes[0].Pause != job.Status.ReturnPause || x.approvals != 0 || pair.writes != writes ||
		current.Return.Recovered == nil || current.Return.Hold != "" || !current.Access.at(accessClosed) || current.canOpenAccess(accessOriginal) || current.canOpenAccess(accessTestOriginal) {
		t.Fatal("resume changed client access, sent cutover or failed to persist the review")
	}
	// A new copy must acknowledge this exact review before another freeze.
	x.jobs[0].Status = replJobStatus{State: replStateIdle, Consistent: true, RecoveryPoint: time.Now().UTC()}
	q = map[string]any{"action": "freeze", "id": r.ID, "revision": current.Return.Version, "reference": "new freeze", "confirm": r.Server, "sole": true, "services": true}
	accessPost(t, a, q, 409)
	x.jobs[0].Status.ReturnReview = x.resumes[0].Review
	accessPost(t, a, q, 200)
	frozen, _ := s.Get(r.ID)
	if !frozen.rvCanCutover(r.Agent, x.jobs[0], "cutover") {
		t.Fatal("matching recovery blocked")
	}
	x.jobs[0].Status.ReturnReview = nativeHash("earlier review")
	if frozen.rvCanCutover(r.Agent, x.jobs[0], "cutover") {
		t.Fatal("stale review accepted")
	}
}
