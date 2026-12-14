package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

type benchResult struct {
	Times        benchTimes   `json:"times"`
	Loss         recoveryLoss `json:"loss"`
	Pending      int          `json:"pending"`
	LiveAge      int64        `json:"liveAgeMs"`
	DataAge      benchValue   `json:"dataAgeMs"`
	Tail         bool         `json:"tailWithinAgreement"`
	Interruption benchValue   `json:"interruptionMs"`
}

// Retain the evidence reference, comparison basis and measured outcomes.
// Do not duplicate the observer's raw ledger, paths or transaction payloads.
type benchAttempt struct {
	ID            string        `json:"runID"`
	Pair          string        `json:"pairID"`
	Order         int           `json:"order"`
	PlanKey       string        `json:"planKey"`
	Build         benchBuild    `json:"build"`
	Mode          string        `json:"mode"`
	Bundle        string        `json:"evidence"`
	Digest        string        `json:"digest"`
	SetupHash     string        `json:"setupHash"`
	TraceHash     string        `json:"traceHash,omitempty"`
	ReturnTrace   string        `json:"returnTraceHash,omitempty"`
	SustainedSpan int64         `json:"observedSpanMs"`
	Status        string        `json:"status"`
	Started       time.Time     `json:"started"`
	TraceStart    time.Time     `json:"traceStart"`
	Finished      time.Time     `json:"finished"`
	Checks        benchChecks   `json:"checks"`
	Metrics       *benchMetrics `json:"metrics,omitempty"`
	Out           *benchResult  `json:"recovery,omitempty"`
	Back          *benchResult  `json:"return,omitempty"`
	Protected     benchValue    `json:"protectionVerifiedMs"`
	RearmDelay    benchValue    `json:"protectionDelayMs"`
	Reasons       []string      `json:"reasons,omitempty"`
	Excluded      []string      `json:"excluded,omitempty"`
}

func (a *benchAttempt) fail(reason string) {
	a.Reasons = append(a.Reasons, reason)
	if a.Status == "complete" {
		a.Status = "failed"
	}
}
func (a *benchAttempt) exclude(reason string) { a.Excluded = append(a.Excluded, reason) }
func benchHashWrite(w recoveryWrite) recoveryWrite {
	w.SHA = strings.ToLower(w.SHA)
	return w
}
func (a *benchAttempt) measure(leg *benchLeg, label, endpoint string, until, limit, tail int64) (*benchResult, error) {
	t := leg.Times
	if !t.Trigger.valid(1, until) || !t.Common.valid(0, t.Trigger.N) || !t.Handoff.valid(t.Trigger.N, until) ||
		!t.Detection.valid(t.Trigger.N, t.Handoff.N) || !t.Isolation.valid(t.Trigger.N, t.Handoff.N) || !t.Ready.valid(t.Trigger.N, t.Handoff.N) ||
		!t.Verified.valid(t.Handoff.N, until) {
		return nil, fmt.Errorf("%s needs ordered observer times from trigger through a verified client write", label)
	}
	if len(leg.Acknowledged) == 0 || leg.Pending == nil || leg.Recovered == nil {
		return nil, fmt.Errorf("%s needs acknowledged, in-flight and recovered lists, including an explicit empty list when appropriate", label)
	}
	ack := make([]recoveryWrite, len(leg.Acknowledged))
	known := map[string]string{}
	var last int64
	for i, w := range leg.Acknowledged {
		if !w.At.valid(last, t.Trigger.N) {
			return nil, fmt.Errorf("%s needs ordered commit times at or before the trigger", label)
		}
		last = w.At.N
		ack[i] = benchHashWrite(w.recoveryWrite)
		known[w.ID] = ack[i].SHA
	}
	loss, err := recoveryLedger(ack, leg.Pending, leg.Recovered)
	if err != nil {
		return nil, err
	}
	m := &benchResult{Times: t, Loss: loss, Pending: len(leg.Pending), LiveAge: t.Trigger.N - t.Common.N}
	if loss.Contiguous > 0 {
		m.DataAge = benchNum(t.Trigger.N - leg.Acknowledged[loss.Contiguous-1].At.N)
	}
	// A sparse workload can make age large even when every write survived.
	// Only a confirmed contiguous suffix can use the asynchronous allowance.
	if !loss.clean() {
		m.Tail = tail > 0 && loss.Missing > 0 && loss.Gaps == 0 && loss.Duplicate == 0 && loss.Altered == 0 && loss.Unexpected == 0 && loss.InFlight == 0 &&
			loss.Contiguous+loss.Missing == loss.Expected && m.DataAge.valid(0, tail)
		if !m.Tail {
			a.fail(fmt.Sprintf("%s transactions need review. %d missing, %d internal gaps, %d repeated, %d altered, %d unexpected and %d in-flight commits found.", label, loss.Missing, loss.Gaps, loss.Duplicate, loss.Altered, loss.Unexpected, loss.InFlight))
		}
	}
	for _, w := range []recoveryWrite{leg.Expected, leg.Read, leg.Write, leg.ReadBack} {
		if !trialTag.MatchString(w.ID) || !recoveryDigest(w.SHA) {
			return nil, fmt.Errorf("%s needs client transaction IDs and SHA-256 values", label)
		}
	}
	expected, written := benchHashWrite(leg.Expected), benchHashWrite(leg.Write)
	seen, existing := false, known[written.ID] != ""
	for _, w := range leg.Recovered {
		seen = seen || benchHashWrite(w) == expected
		existing = existing || w.ID == written.ID
	}
	for _, w := range leg.Pending {
		existing = existing || w.ID == written.ID
	}
	if !strings.EqualFold(leg.Endpoint, endpoint) || !leg.Sole {
		a.fail(label + " did not confirm the expected endpoint as the sole writer.")
	}
	if !leg.Integrity || !leg.Access {
		a.fail(label + " did not confirm content and permissions.")
	}
	if !seen || known[expected.ID] != expected.SHA || benchHashWrite(leg.Read) != expected || existing || benchHashWrite(leg.ReadBack) != written {
		a.fail(label + " did not verify an expected committed value and read back a distinct new write.")
	}
	if t.Verified.N-t.Trigger.N > limit {
		a.fail(label + " exceeded the agreed client interruption.")
	}
	return m, nil
}

// The return must carry the recovery client's write as well as every
// earlier recovered commit. Two independently clean snapshots alone do
// not prove this. Missing async writes cannot silently reappear either.
func benchReturnWork(out, back *benchLeg) (string, bool) {
	seen := map[string]bool{}
	for _, w := range out.Recovered {
		seen[w.ID] = true
	}
	prior := map[string]bool{}
	index := 0
	for _, w := range out.Acknowledged {
		prior[w.ID] = true
		if !seen[w.ID] {
			continue
		}
		if index >= len(back.Acknowledged) {
			return "", false
		}
		saved := back.Acknowledged[index]
		if saved.At != w.At || benchHashWrite(saved.recoveryWrite) != benchHashWrite(w.recoveryWrite) {
			return "", false
		}
		index++
	}
	for _, w := range out.Pending {
		prior[w.ID] = true
	}
	issued := benchHashWrite(out.Write)
	if index >= len(back.Acknowledged) {
		return "", false
	}
	client := back.Acknowledged[index]
	if !client.At.valid(out.Times.Handoff.N, out.Times.Verified.N) || benchHashWrite(client.recoveryWrite) != issued {
		return "", false
	}
	for _, w := range back.Acknowledged[index+1:] {
		if prior[w.ID] || w.At.N < out.Times.Verified.N {
			return "", false
		}
	}
	for _, w := range back.Pending {
		if prior[w.ID] {
			return "", false
		}
	}
	if prior[back.Write.ID] || back.Write.ID == issued.ID {
		return "", false
	}
	// The recovered prefix is an outcome, and the independent client's
	// probe may have a different ID on each host. Compare all work after
	// that probe, including writes in flight at the return freeze.
	return benchTrace(back.Acknowledged[index+1:], back.Pending), true
}

// Different acknowledgement latencies are measurements, not workload
// differences. Compare the ordered commit IDs and results, and compare
// pending writes as a set. Never substitute these hashes for per-run times.
func benchTrace(commits []benchCommit, inFlight []recoveryWrite) string {
	work := make([]recoveryWrite, len(commits))
	for i, w := range commits {
		work[i] = benchHashWrite(w.recoveryWrite)
	}
	pending := make([]recoveryWrite, len(inFlight))
	for i, w := range inFlight {
		pending[i] = benchHashWrite(w)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].ID < pending[j].ID })
	return nativeHash([]any{work, pending})
}

func benchAssess(series benchSeries, r benchRun, now time.Time) (benchAttempt, error) {
	p := series.Plan
	var a benchAttempt
	if r.PlanKey != series.Key || r.PlanKey == "" || !trialTag.MatchString(r.ID) || !trialTag.MatchString(r.Pair) || (r.Order != 1 && r.Order != 2) || !benchStrings(r.Bundle) {
		return a, errors.New("use the saved plan’s run sheet, a unique run ID, shared pair ID, order 1 or 2 and evidence reference")
	}
	if err := r.Build.validate(); err != nil {
		return a, err
	}
	if err := r.Setup.validate(); err != nil {
		return a, err
	}
	if r.Mode != "assisted" && r.Mode != "unattended" {
		return a, errors.New("report operator-assisted or unattended operation")
	}
	if r.Differences != "" && !benchStrings(r.Differences) || r.Cause != "" && !benchStrings(r.Cause) {
		return a, errors.New("use short, plain report references and reasons")
	}
	switch r.Status {
	case "complete":
		if r.Cause != "" {
			return a, errors.New("choose failed, timeout, invalid or unsupported to record a failure cause")
		}
	case "failed", "timeout", "invalid", "unsupported":
		if r.Cause == "" {
			return a, errors.New("record what failed or why this attempt was not supported or valid")
		}
	default:
		return a, errors.New("set the status to complete, failed, timeout, invalid or unsupported")
	}
	if r.Started.IsZero() || r.Finished.Before(r.Started) || r.Finished.After(now) || r.Finished.Sub(r.Started) > time.Duration(benchWindow)*time.Millisecond ||
		r.Status != "unsupported" && !r.Finished.After(r.Started) {
		return a, errors.New("include valid observer start and finish times for this attempt, up to 31 days apart")
	}
	a = benchAttempt{ID: r.ID, Pair: r.Pair, Order: r.Order, PlanKey: r.PlanKey, Build: r.Build, Mode: r.Mode, Bundle: r.Bundle, Digest: nativeHash(r), SetupHash: nativeHash(r.Setup), Status: r.Status, Started: r.Started.UTC(), TraceStart: r.TraceStart.UTC(), Finished: r.Finished.UTC(), Checks: r.Checks, Metrics: r.Metrics}
	if r.Cause != "" {
		a.fail(r.Cause)
	}
	if r.Status == "unsupported" || r.Status == "invalid" {
		a.exclude("This attempt was recorded as " + r.Status + ".")
	}
	if r.Started.Before(series.Registered) {
		a.exclude("The attempt predates this saved agreement.")
	}
	if r.Build != p.SIMM && r.Build != p.Peer {
		a.exclude("Product, package, version or method differs from the approved plan.")
	}
	if r.Mode != p.Mode {
		a.exclude("Operator involvement differs from the approved plan.")
	}
	if r.Setup != p.Setup {
		a.exclude("The hosts, baseline, trace, clock, network or storage differ from the approved setup.")
	}
	if r.Differences != "" {
		a.exclude("Reported difference · " + r.Differences)
	}
	c := r.Checks
	if !c.Licensed || !c.Supported || !c.Qualified {
		a.exclude("Licensing, shared support or build qualification is unconfirmed.")
	}
	if !c.Reset || !c.Clock || !c.Independent || !c.Isolated || !c.Baseline {
		a.exclude("Verify reset, clock agreement, isolated hosts, an independent observer and a baseline read.")
	}
	if r.Metrics != nil {
		if !r.Metrics.valid() {
			return a, errors.New("complete all measured copy, CPU, disk, backlog, reconnection, latency and intervention values")
		}
		if r.Mode == "unattended" && r.Metrics.Actions.N != 0 {
			a.exclude("An unattended run recorded manual interventions.")
		}
	}
	if r.Status != "complete" {
		if r.Out != nil || r.Back != nil || r.Rearmed.Set {
			return a, errors.New("remove completion fields from an unfinished attempt. Keep partial logs in its evidence bundle")
		}
		return a, nil
	}
	if r.Metrics == nil || r.Out == nil || r.Back == nil || r.TraceStart.Before(r.Started) || !r.TraceStart.Before(r.Finished) {
		return a, errors.New("include the workload clock, measured activity and both the recovery and return observations")
	}
	if r.Metrics.Seed.N+r.Metrics.Catchup.N > r.Finished.Sub(r.Started).Milliseconds() {
		return a, errors.New("initial copy and catch-up cannot exceed the whole attempt")
	}
	elapsed := r.Finished.Sub(r.TraceStart).Milliseconds()
	var err error
	if a.Out, err = a.measure(r.Out, "Recovery", p.Setup.Target, elapsed, p.RTO, p.RPO.N); err != nil {
		return a, err
	}
	if a.Back, err = a.measure(r.Back, "Return", p.Setup.Source, elapsed, p.ReturnRTO, 0); err != nil {
		return a, err
	}
	if a.Back.Times.Trigger.N <= a.Out.Times.Verified.N {
		return a, errors.New("start the return after the first independent client check")
	}
	if a.Out.Times.Trigger.N != p.Trigger {
		a.exclude("Trigger timing differs from the agreement.")
	}
	a.TraceHash = benchTrace(r.Out.Acknowledged, r.Out.Pending)
	ack := r.Out.Acknowledged
	a.SustainedSpan = ack[len(ack)-1].At.N - ack[0].At.N
	if hash, ok := benchReturnWork(r.Out, r.Back); ok {
		a.ReturnTrace = hash
	} else {
		a.fail("The return ledger does not preserve the recovered data and the replacement client’s write.")
	}
	if !r.Rearmed.valid(a.Back.Times.Verified.N+1, elapsed) {
		a.fail("No fresh verified protection point followed the client return.")
	}
	if a.Status == "complete" {
		a.Status = "passed"
		for _, m := range []*benchResult{a.Out, a.Back} {
			m.Interruption = benchNum(m.Times.Verified.N - m.Times.Trigger.N)
		}
		a.Protected = r.Rearmed
		a.RearmDelay = benchNum(r.Rearmed.N - a.Back.Times.Verified.N)
	}
	return a, nil
}
