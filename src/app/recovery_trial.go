package main

// A trial records a point-in-time comparison for a disposable pair. It
// cannot change a job, request failover, release a hold or grant readiness.
// The owner performs all role changes and keeps the original report.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const trialVSS = "restore"

type trialPair struct {
	Source, Target                               string
	ConsoleVersion, SourceVersion, TargetVersion string
	SourcePin                                    string
}

// The controller and status operation stay in the signed-in Windows console.
// Keep a deliberately narrow interface here. The evidence workflow never
// needs provider setup/detach or a transition on either server.
type trialReader struct {
	pair   func(context.Context) (trialPair, error)
	read   func(context.Context) (nativeSnapshot, error)
	status func(context.Context, nativePlan, *vsPlan) (nativeObservation, error)
	now    func() time.Time
}

type trialRun struct {
	ID          string             `json:"id"`
	Agent       string             `json:"agent"`
	Job         string             `json:"job"`
	Target      string             `json:"target"`
	Method      string             `json:"method"`
	SourceName  string             `json:"sourceName"`
	TargetName  string             `json:"targetName"`
	Version     string             `json:"version"`
	Mapping     string             `json:"mapping"`
	Drives      []string           `json:"drives"`
	Reservation *nativeReservation `json:"reservation,omitempty"`
	Started     time.Time          `json:"started"`
	Opening     string             `json:"opening"`
}

type trialResult struct {
	Run       trialRun     `json:"run"`
	Finished  time.Time    `json:"finished"`
	Owner     string       `json:"owner"`
	Reference string       `json:"reference"`
	Digest    string       `json:"digest,omitempty"`
	Outcome   string       `json:"outcome"`
	Closing   string       `json:"closing"`
	Checks    []trialCheck `json:"checks,omitempty"`
}

func trialKind(method string) bool {
	return method == nativeStorage || method == nativeSQL || method == nativeExchange || method == trialVSS
}

// Pin configuration, versions and the original endpoints. A fresh comparison
// after Storage Replica changes pass counters, so omit progress from this key.
// For active native copies nativeSnapshot.verify also checks the job revision.
func trialBinding(s nativeSnapshot, pair trialPair) string {
	spec := s.Job.Spec
	replHideCodes(&spec)
	return nativeHash([]any{spec, nativeMapping(s.Target.Plan), s.Source.DNSName, s.Source.Build, s.Target.Facts.DNSName,
		s.Target.Facts.Build, pair.SourcePin, s.Target.Pin, pair.ConsoleVersion})
}

func trialZero(n *int64) bool { return n != nil && *n == 0 }

func trialHealthy(method string, e nativeObservation) string {
	if e.State != "healthy" {
		return ""
	}
	switch method {
	case nativeStorage:
		if trialZero(e.Remaining) {
			return "Windows confirmed the original relationship and zero initial bytes remaining."
		}
	case nativeSQL:
		if trialZero(e.Remaining) && trialZero(e.Redo) {
			return "SQL Server confirmed the original roles, synchronization and empty send and redo queues."
		}
	case nativeExchange:
		if trialZero(e.Queue) && trialZero(e.Replay) {
			return "Exchange confirmed the original active copy, a healthy passive copy and empty copy and replay queues."
		}
	}
	return ""
}

// Only an ordinary full comparison on the restored mapping counts here.
// A journal pass, an old success or a newer failed run cannot replace it.
func trialCompared(p *vsPlan, plan nativePlan, started, now time.Time) bool {
	for _, d := range p.Pairs {
		if d.Letter != plan.Drive {
			continue
		}
		r := d.Receipt
		return d.State == "done" && d.Error == "" && d.Failed == 0 && !d.LastFinal && !d.SnapMissed &&
			!d.Full && !d.StagePending && r != nil && r.matches(p, d) &&
			r.Kind == "comparison" && r.Generation == d.PassCount && r.Started.After(started) &&
			!r.Completed.After(now) && r.Completed.Equal(d.LastPass)
	}
	return false
}

func (c trialReader) snapshot(ctx context.Context, r nativeRequest) (nativeSnapshot, trialPair, error) {
	var s nativeSnapshot
	pair, err := c.pair(ctx)
	if err != nil {
		return s, pair, err
	}
	if pair.ConsoleVersion == "" || pair.SourceVersion != pair.ConsoleVersion || pair.TargetVersion != pair.ConsoleVersion || pair.SourcePin == "" {
		return s, pair, errors.New("match the console, source agent and Target Service versions and verify their pairing")
	}
	s, err = c.read(ctx)
	if err != nil {
		return s, pair, err
	}
	if err = s.verify(r); err != nil {
		return s, pair, err
	}
	p := s.Target.Plan
	if !strings.EqualFold(pair.Source, s.Source.Computer) || !strings.EqualFold(pair.Target, s.Target.Facts.Computer) ||
		!nativeIdle(s.Job) || !p.Paused || p.JobUnavailable || len(nativeLetters(p, false)) == 0 || len(nativeLetters(p, true)) == 0 {
		return s, pair, errors.New("use the same paired Windows file job and pause it on both servers before recording this check")
	}
	return s, pair, nil
}

// Observe twice around the potentially slow provider read. One-sided saves,
// a different reservation or a map change must leave the pending test intact.
func (c trialReader) observe(ctx context.Context, r nativeRequest, method string, start *trialRun) (trialRun, string, error) {
	var run trialRun
	if !trialKind(method) {
		return run, "", errors.New("choose a recovery test")
	}
	s, pair, err := c.snapshot(ctx, r)
	if err != nil {
		return run, "", err
	}
	p := s.Target.Plan
	run = trialRun{Agent: r.Agent, Job: r.Job, Target: r.Target, Method: method, SourceName: s.Source.DNSName,
		TargetName: s.Target.Facts.DNSName, Version: pair.ConsoleVersion, Mapping: trialBinding(s, pair), Drives: nativeLetters(p, false)}
	if start != nil && (start.Agent != r.Agent || start.Job != r.Job || start.Target != r.Target ||
		start.Method != method || run.Mapping != start.Mapping || start.Version != pair.ConsoleVersion || start.Started.After(c.now())) {
		return run, "", errors.New("the saved job, time, versions or server identities changed since the test began")
	}
	h := p.Native
	if method == trialVSS {
		if h != nil || s.Job.Status.Native != nil {
			return run, "", errors.New("use a paused ordinary file job for an isolated restore test")
		}
		return run, "The paired servers and selected drives match. The application owner supplies the restore evidence.", nil
	}
	finishStorage := start != nil && method == nativeStorage
	var plan nativePlan
	if finishStorage {
		if h != nil || s.Job.Status.Native != nil || start.Reservation == nil {
			return run, "", errors.New("the storage owner must first complete the authorized return to file copies")
		}
		plan = start.Reservation.Plan
		if !trialCompared(p, plan, start.Started, c.now()) {
			return run, "", errors.New("complete a fresh full comparison of the original data drive after return, then pause the job again")
		}
	} else {
		if h == nil || h.Phase != "active" || h.Plan.Method != method || s.Job.Status.Native == nil ||
			*s.Job.Status.Native != h.Plan || h.Revision == 0 || (start != nil && (start.Reservation == nil || *start.Reservation != *h)) {
			return run, "", errors.New("both servers must hold the same active native copy. Reconcile any interrupted setup first")
		}
		saved := *h
		run.Reservation = &saved
		plan = h.Plan
	}
	if !plan.valid() || plan.Method != method || plan.Agent != r.Agent || plan.Job != r.Job ||
		plan.MapRevision != nativeMapping(p) || plan.Source != run.SourceName || plan.Target != run.TargetName {
		return run, "", errors.New("the original provider identity does not match this job")
	}
	e, err := c.status(ctx, plan, p)
	if err != nil {
		return run, "", err
	}
	if e.nativeIdentity != plan.nativeIdentity {
		return run, "", errors.New("the provider reports different disks or database identities")
	}
	message := trialHealthy(method, e)
	if finishStorage {
		if e.State != "clear" {
			return run, "", errors.New("confirm the original volumes are remounted and both replication groups are gone")
		}
		message = fmt.Sprintf("Both original volumes are mounted and clear. Drive %s passed a new full comparison.", plan.Drive)
	}
	if message == "" {
		return run, "", errors.New("wait for healthy replication and reported zero queues on the original roles")
	}
	after, links, err := c.snapshot(ctx, r)
	if err != nil {
		return run, "", err
	}
	last := after.Target.Plan.Native
	if run.Mapping != trialBinding(after, links) || (finishStorage && (last != nil || !trialCompared(after.Target.Plan, plan, start.Started, c.now()))) ||
		(!finishStorage && (last == nil || *last != *run.Reservation || after.Job.Status.Native == nil)) {
		return run, "", errors.New("the paired job changed during the provider check. Review both servers and try again")
	}
	return run, message, nil
}
