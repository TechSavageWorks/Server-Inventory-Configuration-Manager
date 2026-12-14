//go:build windows

package main

import (
	"errors"
	"net/http"
	"strings"
	"time"
)

// Missing evidence must never prevent removal of an isolated test VM.
func (a *application) vrTrackTest(t *replTargetTest, cleanup string) {
	if t == nil || t.Agent == "" || t.Job == "" {
		return
	}
	if err := a.readiness().vrTrack(*t, cleanup, time.Now().UTC()); err != nil {
		a.replLog("Could not save test evidence for " + t.Name + ". Check the verification history. " + err.Error())
	}
}

func (a *application) vrHyperV(f replFailover, job, thumb string) *replTargetTest {
	c := a.replConsole()
	if c == nil {
		return nil
	}
	rows, _ := c.Rows()
	now := time.Now().UTC()
	agent, j := vrMatchCopies(job, f.RecoveryPoint, f.Copies, thumb, rows, now)
	if agent == "" {
		return nil
	}
	in := a.rdyInputFor(agent, j, true, now, now)
	return &replTargetTest{ID: f.ID, Agent: agent, Job: job, Platform: "Hyper-V", Server: j.Spec.Receiver.Address, JobName: j.Spec.Name,
		SourceVM: strings.Join(f.Copies, ", "), SourceID: vrHash(f.Copies), Name: f.Name, RecoveryPoint: f.RecoveryPoint,
		Started: f.Started, Seeded: j.Status.InitialCopyAt, Revision: rdyRevision(in)}
}

type vrRequest struct {
	Mode      string  `json:"mode"`
	Timeout   int     `json:"timeout"`
	Computer  string  `json:"computer"`
	Review    string  `json:"review"`
	Apps      []vrApp `json:"apps"`
	Index     int     `json:"index"`
	Phase     string  `json:"phase"`
	RTO       int     `json:"rto"`
	Action    string  `json:"action"`
	Revision  string  `json:"revision"`
	Sequence  uint64  `json:"sequence"`
	ID        string  `json:"id"`
	Owner     string  `json:"owner"`
	Status    string  `json:"status"`
	Note      string  `json:"note"`
	Confirmed bool    `json:"confirmed"`
}

func (a *application) vrHandle(w http.ResponseWriter, r *http.Request, console *replConsole, client replAgentAPI, in rdyInput, q vrRequest) {
	store := a.readiness()
	agent, job := in.Agent, in.View.Spec.ID
	if in.VerificationError {
		a.replFail(w, http.StatusConflict, "The verification record could not be read. Check this console's replication folder.")
		return
	}
	if q.Action != "" && q.Action != "get" && (q.Revision != rdyRevision(in) || q.Sequence != in.Verification.Sequence) {
		a.replFail(w, http.StatusConflict, "The job or its evidence changed. Reopen Verification before continuing.")
		return
	}
	var err error
	switch q.Action {
	case "", "get":
	case "service-plan", "run-services":
		err = a.vrServiceAction(r.Context(), client, in, q)
	case "plan":
		if q.RTO != in.Verification.RTO && (in.View.Status.State == replStateCutover || in.View.Status.State == replStateCutDone) {
			err = errors.New("the access goal cannot be changed after cutover starts")
			break
		}
		err = store.vrChange(agent, job, &q.Sequence, func(v *vrRecord) error { return v.saveApps(q.Apps, q.RTO) })
	case "run", "observe":
		err = a.vrRunApps(r.Context(), console, client, in, q)
	case "test":
		err = store.vrChange(agent, job, &q.Sequence, func(v *vrRecord) error {
			return v.recordTest(q.ID, q.Owner, q.Status, q.Note, q.Confirmed, in.Now)
		})
	default:
		err = errors.New("unknown verification action")
	}
	if err != nil {
		a.replFail(w, http.StatusBadRequest, err.Error())
		return
	}
	now := time.Now().UTC()
	in = a.rdyInputFor(agent, in.View, true, now, now)
	a.vrImportStartup(&in)
	if in.VerificationError {
		a.replFail(w, http.StatusInternalServerError, "Verification could not be read back.")
		return
	}
	res := rdyEvaluate(in)
	current := map[string]bool{}
	for _, t := range in.Verification.Tests {
		current[t.ID] = vrSameCopy(t, in, res.Revision)
	}
	review, computer, why := vrServiceReview(r.Context(), client, in)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "readiness": res, "serviceReview": review, "computer": computer, "serviceProblem": why, "stops": in.View.Spec.StopServices, "serviceCurrent": in.Verification.ServicePlan != nil && in.Verification.ServicePlan.Scope == vrStartupScope(in.View.Spec), "verification": in.Verification, "currentTests": current, "live": vrLiveJob(in), "phase": vrAppPhase(in), "cutover": in.View.Status.CutoverAt})
}
