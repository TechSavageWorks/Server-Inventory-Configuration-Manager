//go:build windows

package main

import (
	"context"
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

// vrRemoteFailovers records the test VMs that the paired host reported for
// the jobs whose copies it receives, and ends those it no longer has.
func (a *application) vrRemoteFailovers(targetID, thumb string, body []byte) {
	tests, whole := vrRemoteTests(body)
	c, thumb := a.replConsole(), vmNormalizeThumbprint(thumb)
	if c == nil || thumb == "" || targetID == "" || (len(tests) == 0 && !whole) {
		return
	}
	rows, _ := c.Rows()
	for _, row := range rows {
		for _, j := range row.Live.Jobs {
			if j.Spec.FilesOnly || !strings.EqualFold(vmNormalizeThumbprint(j.Spec.Receiver.Thumbprint), thumb) {
				continue
			}
			record, err := a.readiness().verification(row.ID, j.Spec.ID)
			if err != nil {
				continue
			}
			known := map[string]bool{}
			for _, t := range record.Tests {
				known[t.ID] = true
			}
			for _, f := range tests {
				if known[f.ID] {
					continue
				}
				if t := a.vrHyperV(f, j.Spec.ID, thumb); t != nil && t.Agent == row.ID {
					t.VMID, t.Remote = f.VMID, targetID
					a.vrTrackTest(t, "running")
				}
			}
			if whole {
				for _, t := range vrRemoteEnded(record, targetID, tests) {
					a.vrTrackTest(&t, "removed")
				}
			}
		}
	}
}

type vrRequest struct {
	Category  string  `json:"category"`
	Title     string  `json:"title"`
	Evidence  string  `json:"evidence"`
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
	case "finding", "decision":
		scope := vrScopeFor(in)
		if q.Review != vrHash(scope) {
			err = errors.New("the server role or cutover changed. Reopen Verification")
			break
		}
		computer := ""
		if q.Action == "decision" && q.Status == "accept" {
			if in.TestError || len(in.Tests) > 0 {
				err = errors.New("verify cleanup of the test copies before accepting this move")
				break
			}
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			h, e := client.Hello(ctx)
			if e != nil || vrAppRole(in, h, "moved") != nil {
				err = errors.New("the paired server could not confirm this move. Check its role and retry")
				break
			}
			computer = h.Computer
		}
		event := vrObservation{Status: q.Status, Owner: strings.TrimSpace(q.Owner), Note: strings.TrimSpace(q.Note), At: in.Now.UTC()}
		err = store.vrChange(agent, job, &q.Sequence, func(v *vrRecord) error {
			v.snapshot(in)
			if q.Action == "finding" {
				return v.finding(scope, q.ID, q.Category, q.Title, q.Evidence, event, q.Confirmed)
			}
			return v.decision(scope, event, q.Confirmed, computer)
		})
	case "service-plan", "run-services":
		err = a.vrServiceAction(r.Context(), client, in, q)
	case "plan":
		if q.RTO != in.Verification.RTO && (in.View.Status.State == replStateCutover || in.View.Status.State == replStateCutDone) {
			err = errors.New("the access goal cannot be changed after cutover starts")
			break
		}
		err = store.vrChange(agent, job, &q.Sequence, func(v *vrRecord) error {
			if e := v.saveApps(q.Apps, q.RTO); e != nil {
				return e
			}
			v.snapshot(in)
			return nil
		})
	case "run", "observe":
		err = a.vrRunApps(r.Context(), console, client, in, q)
	case "test":
		err = store.vrChange(agent, job, &q.Sequence, func(v *vrRecord) error {
			v.snapshot(in)
			for _, t := range v.Tests {
				if t.ID == q.ID && !vrSameCopy(t, in, q.Revision) {
					return errors.New("the test belongs to a previous copy or settings. Start a new isolated test")
				}
			}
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
	display, assessment := vrReviewSaved(in.Verification, vrScopeFor(in), now, in.Tests, in.TestError)
	current := map[string]bool{}
	for _, t := range in.Verification.Tests {
		current[t.ID] = vrSameCopy(t, in, res.Revision)
	}
	review, computer, why := vrServiceReview(r.Context(), client, in)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "readiness": res, "serviceReview": review, "computer": computer, "serviceProblem": why, "stops": in.View.Spec.StopServices, "serviceCurrent": in.Verification.ServicePlan != nil && in.Verification.ServicePlan.Scope == vrStartupScope(in.View.Spec), "verification": display, "review": assessment, "links": vrLinks(in.Verification), "currentTests": current, "live": vrLiveJob(in), "phase": vrAppPhase(in), "cutover": in.View.Status.CutoverAt})
}
