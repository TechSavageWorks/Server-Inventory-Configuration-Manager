package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// The settings revision deliberately excludes findings and sign-offs. An
// assessment cannot change what was tested or clear a readiness check.
type vrScope struct {
	Revision string    `json:"revision"`
	Phase    string    `json:"phase"`
	Cutover  time.Time `json:"cutover"`
	Services string    `json:"services,omitempty"`
}

func vrScopeFor(in rdyInput) vrScope {
	s := vrScope{Revision: rdyRevision(in), Phase: vrAppPhase(in), Services: vrStartupScope(in.View.Spec)}
	if s.Phase == "moved" {
		s.Cutover = in.View.Status.CutoverAt.UTC()
	}
	return s
}

func (s vrScope) same(as vrScope) bool {
	return s.Revision != "" && s.Revision == as.Revision && s.Phase == as.Phase && s.Cutover.Equal(as.Cutover) && s.Services == as.Services
}

type vrLink struct {
	Key      string    `json:"key"`
	Category string    `json:"category"`
	Label    string    `json:"label"`
	At       time.Time `json:"at"`
}
type vrFinding struct {
	ID       string   `json:"id"`
	Category string   `json:"category"`
	Title    string   `json:"title"`
	Evidence *vrLink  `json:"evidence,omitempty"`
	Events   []vrStep `json:"events"`
}

type vrStep struct {
	vrObservation
	Scope    vrScope `json:"scope"`
	Sequence uint64  `json:"sequence"`
}

type vrFindingState struct {
	ID      string   `json:"id"`
	Owner   string   `json:"owner"`
	State   string   `json:"state"`
	Allowed []string `json:"allowed"`
}

type vrReview struct {
	CleanupUnknown bool             `json:"cleanupUnknown,omitempty"`
	Token          string           `json:"token"`
	Findings       []vrFindingState `json:"findings"`
	Open           int              `json:"open"`
	Resolved       int              `json:"resolved"`
	Exceptions     int              `json:"exceptions"`
	Accepted       bool             `json:"accepted"`
	Pending        string           `json:"pending"`
	Applications   int              `json:"applications"`
	Services       int              `json:"services"`
	WantedServices int              `json:"wantedServices"`
	Cleanup        int              `json:"cleanup"`
}

var vrCategories = map[string]string{
	"application": "Applications", "service": "Windows services", "test": "Isolated testing", "access": "File access", "other": "Other follow-up",
}
var vrActions = map[string]string{
	"assign": "Assigned", "correct": "Correction recorded", "pass": "Retest passed", "fail": "Retest failed", "resolve": "Signed off", "exception": "Exception accepted", "reopen": "Reopened", "accept": "Business acceptance recorded", "withdraw": "Business acceptance withdrawn",
}

// Keep the reference to the original result even after cleanup or a retest.
// The browser can select a reference. It cannot supply a result or a label.
func vrLinks(v vrRecord) []vrLink {
	var links []vrLink
	add := func(category, label string, at time.Time, key any) {
		links = append(links, vrLink{Key: vrHash([]any{category, key}), Category: category, Label: label, At: at})
	}
	for _, t := range v.Tests {
		if t.Result != nil && t.Result.Status != rdyPass {
			add("test", "Isolated test · "+t.Name, t.Result.At, []any{t.ID, t.Result})
		}
	}
	for _, r := range v.AppResults {
		if r.Status != rdyPass {
			add("application", vrPhaseName(r.Phase)+" · "+r.Check.Target, r.At, r)
		}
	}
	for _, run := range v.ServiceRuns {
		for _, o := range run.Outcomes {
			if o.Status != rdyPass && o.Status != rdyNA {
				add("service", "Destination · "+o.Name, o.At, []any{run.ID, o})
			}
		}
	}
	return links
}

func vrPhaseName(phase string) string {
	switch phase {
	case "moved":
		return "After the move"
	case "source":
		return "Source"
	case "rehearsal":
		return "Rehearsal"
	}
	return "Unverified"
}

func (f vrFinding) state(scope vrScope) vrFindingState {
	s := vrFindingState{ID: f.ID, State: "review", Allowed: []string{"reopen"}}
	for _, e := range f.Events {
		if e.Status == "assign" || e.Status == "reopen" {
			s.Owner = e.Owner
		}
	}
	if len(f.Events) == 0 {
		return s
	}
	last := f.Events[len(f.Events)-1]
	if !scope.same(last.Scope) {
		return s
	}
	s.State = last.Status
	switch last.Status {
	case "assign", "reopen", "fail":
		s.Allowed = []string{"correct", "assign", "exception"}
	case "correct":
		s.Allowed = []string{"pass", "fail", "correct", "assign", "exception"}
	case "pass":
		s.Allowed = []string{"resolve", "fail", "correct", "assign", "exception"}
	}
	return s
}

func (v *vrRecord) finding(scope vrScope, id, category, title, link string, event vrObservation, confirmed bool) error {
	if scope.Revision == "" || rdyZero(event.At) || !vrValidText(event.Owner, 1, 100) || !vrValidText(event.Note, 4, 500) {
		return errors.New("enter a name and an observation of 4 to 500 characters on one line")
	}
	step := vrStep{vrObservation: event, Scope: scope, Sequence: v.Sequence + 1}
	if id == "" {
		title = strings.TrimSpace(title)
		if !vrValidText(title, 3, 150) || vrCategories[category] == "" || event.Status != "assign" {
			return errors.New("choose a category, give the finding a short title and assign an owner")
		}
		if len(v.Findings) >= 200 {
			return errors.New("this job already has 200 findings")
		}
		f := vrFinding{ID: fmt.Sprintf("F%03d", len(v.Findings)+1), Category: category, Title: title, Events: []vrStep{step}}
		if link != "" {
			for _, e := range vrLinks(*v) {
				if e.Key == link && e.Category == category && !e.At.After(event.At) {
					ref := e
					f.Evidence = &ref
					break
				}
			}
			if f.Evidence == nil {
				return errors.New("choose a recorded result for this job and category")
			}
		}
		v.Findings = append(v.Findings, f)
		return nil
	}
	for i := range v.Findings {
		f := &v.Findings[i]
		if f.ID != id {
			continue
		}
		if len(f.Events) == 0 || f.Events[len(f.Events)-1].At.After(event.At) {
			return errors.New("check the console clock and the last recorded step")
		}
		for _, action := range f.state(scope).Allowed {
			if event.Status != action {
				continue
			}
			if (action == "resolve" || action == "exception" || action == "pass" || action == "fail") && !confirmed {
				return errors.New("confirm the result or decision before saving")
			}
			f.Events = append(f.Events, step)
			return nil
		}
		break
	}
	return errors.New("the finding or its next step has changed. Review the latest history")
}

// A verification display can include an active test saved before its first
// journal entry, or left behind after an interrupted retirement. Reconcile
// on a copy, without writing an observation or changing the saved decision.
func vrReviewSaved(v vrRecord, scope vrScope, now time.Time, active []replTargetTest, unavailable bool) (vrRecord, vrReview) {
	if len(active) > 0 {
		v.Tests = append([]vrTest(nil), v.Tests...)
		index := make(map[string]int, len(v.Tests))
		for i, t := range v.Tests {
			index[t.ID] = i
		}
		for _, t := range active {
			if t.ID == "" || t.VMID == "" || t.Agent != v.Agent || t.Job != v.Job {
				unavailable = true
				continue
			}
			if i, ok := index[t.ID]; ok {
				old := &v.Tests[i]
				if !old.sameClone(t) {
					unavailable = true
					continue
				}
				if old.Cleanup == "removed" || t.StartUnconfirmed {
					old.Cleanup = "incomplete"
					old.StartUnconfirmed = old.StartUnconfirmed || t.StartUnconfirmed
				}
				continue
			}
			index[t.ID] = len(v.Tests)
			v.Tests = append(v.Tests, vrTest{replTargetTest: t, Cleanup: "incomplete"})
		}
	}
	review := vrAssess(v, scope, now)
	if unavailable {
		review.CleanupUnknown, review.Accepted = true, false
		review.Pending = "Test cleanup could not be verified. Check the saved test records before relying on business acceptance."
	}
	return v, review
}

// Both reports and the console use this projection. An accepted finding
// remains distinct from a successful retest and from acceptance of the move.
func vrAssess(v vrRecord, s vrScope, now time.Time) vrReview {
	review := vrReview{Token: vrHash(s)}
	for _, f := range v.Findings {
		x := f.state(s)
		review.Findings = append(review.Findings, x)
		switch x.State {
		case "resolve":
			review.Resolved++
		case "exception":
			review.Exceptions++
		default:
			review.Open++
		}
	}
	for _, t := range v.Tests {
		if t.Cleanup != "removed" {
			review.Cleanup++
		}
	}
	latest := vrAppLatest(v, s.Revision, s.Phase, s.Cutover)
	workflows := 0
	for _, app := range v.Apps {
		r, ok := latest[app]
		if !ok || r.Status != rdyPass || rdyZero(r.At) || r.At.After(now) || strings.TrimSpace(r.Endpoint) == "" ||
			s.Phase == "source" && !r.At.Add(24*time.Hour).After(now) {
			continue
		}
		if app.Kind == "workflow" {
			if r.Origin != "Application owner" || !vrValidText(r.Owner, 1, 100) {
				continue
			}
			workflows++
		}
		review.Applications++
	}
	complete := v.ServicePlan == nil
	if p := v.ServicePlan; p != nil {
		review.WantedServices = len(p.Names)
		for i := len(v.ServiceRuns) - 1; i >= 0; i-- {
			run := v.ServiceRuns[i]
			if s.Phase != "moved" || run.Job != v.Job || run.Plan.Scope != s.Services || !run.Cutover.Equal(s.Cutover) || vrHash(run.Plan) != vrHash(*p) {
				continue
			}
			for j, name := range p.Names {
				if j >= len(run.Outcomes) {
					break
				}
				o := run.Outcomes[j]
				if strings.EqualFold(o.Name, name) && o.Status == rdyPass && !o.At.Before(run.Started) && !o.At.After(now) && (rdyZero(run.Ended) || !o.At.After(run.Ended)) {
					review.Services++
				}
			}
			complete = run.State == rdyPass && !run.Started.Before(s.Cutover) && !run.Ended.Before(run.Started) && !run.Ended.After(now) &&
				(len(p.Names) > 0 || len(p.Skipped) > 0 && p.Mode == "verify") && review.Services == len(p.Names) && len(run.Outcomes) == len(p.Names)+len(p.Skipped)
			if complete {
				for j, name := range p.Skipped {
					skipped := run.Outcomes[len(p.Names)+j]
					if skipped.Status != rdyNA || !strings.EqualFold(name, skipped.Name) || skipped.At.Before(run.Started) || skipped.At.After(run.Ended) {
						complete = false
						break
					}
				}
			}
			break
		}
	}
	switch {
	case s.Phase != "moved" || s.Revision == "" || rdyZero(s.Cutover) || s.Cutover.After(now):
		review.Pending = "Business acceptance needs a verified move."
	case review.Open > 0:
		review.Pending = "Review all outstanding findings before recording business acceptance."
	case review.Cleanup > 0:
		review.Pending = "Finish cleaning up the isolated test copies."
	case !complete:
		review.Pending = "Complete the saved destination service checks for this move."
	case workflows == 0:
		review.Pending = "Have the application owner check a saved workflow on the moved server."
	case review.Applications != len(v.Apps):
		review.Pending = "Repeat the outstanding application checks on the moved server."
	case len(v.Acceptance) > 0:
		last := v.Acceptance[len(v.Acceptance)-1]
		review.Accepted = last.Status == "accept" && last.Sequence == v.Sequence && last.Scope.same(s) &&
			!last.At.Before(s.Cutover) && !last.At.After(now) && vrValidText(last.Owner, 1, 100) && vrValidText(last.Note, 4, 500)
	}
	return review
}

func (v *vrRecord) decision(s vrScope, event vrObservation, confirmed bool, computer string) error {
	if !confirmed || !vrValidText(event.Owner, 1, 100) || !vrValidText(event.Note, 4, 500) || rdyZero(event.At) {
		return errors.New("confirm the decision and enter the business owner's name and a short explanation")
	}
	state := vrAssess(*v, s, event.At)
	switch event.Status {
	case "accept":
		if state.Pending != "" {
			return errors.New(state.Pending)
		}
		if state.Accepted {
			return errors.New("business acceptance is already recorded")
		}
		latest := vrAppLatest(*v, s.Revision, s.Phase, s.Cutover)
		for _, app := range v.Apps {
			if computer == "" || !strings.EqualFold(latest[app].Endpoint, computer) {
				return errors.New("repeat the application checks on the current paired server")
			}
		}
	case "withdraw":
		if !state.Accepted {
			return errors.New("there is no current business acceptance to withdraw")
		}
	default:
		return errors.New("choose a business acceptance decision")
	}
	v.Acceptance = append(v.Acceptance, vrStep{vrObservation: event, Scope: s, Sequence: v.Sequence + 1})
	return nil
}

// Save only what a disconnected closeout needs. No credentials, client
// handles, running jobs or target inventories travel with the report.
func (v *vrRecord) snapshot(in rdyInput) {
	in.Verification = *v
	s := vrScopeFor(in)
	v.LastScope = &s
}
