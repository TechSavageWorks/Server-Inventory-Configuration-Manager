package main

import (
	"sort"
	"time"
)

type benchPair struct {
	ID       string        `json:"id"`
	First    string        `json:"first"`
	SIMM     *benchAttempt `json:"simm,omitempty"`
	Peer     *benchAttempt `json:"doubletake,omitempty"`
	Problems []string      `json:"problems,omitempty"`
	Matched  bool          `json:"matched"`
}
type benchRange struct {
	Median float64 `json:"median"`
	Worst  int64   `json:"worst"`
}
type benchTotals struct {
	Attempts      int                   `json:"attempts"`
	Failed        int                   `json:"failed"`
	Unsupported   int                   `json:"unsupported"`
	Invalid       int                   `json:"invalid"`
	MatchedFailed int                   `json:"matchedFailed"`
	Success       int                   `json:"success"`
	Sustained     bool                  `json:"sustained"`
	Measures      map[string]benchRange `json:"measures,omitempty"`
}
type benchSummary struct {
	Pairs       []*benchPair `json:"pairs"`
	Matched     int          `json:"matched"`
	Alternating bool         `json:"alternating"`
	SIMM        benchTotals  `json:"simm"`
	Peer        benchTotals  `json:"doubletake"`
}

func benchRanges(v []int64) benchRange {
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	n := len(v)
	return benchRange{(float64(v[(n-1)/2]) + float64(v[n/2])) / 2, v[n-1]}
}
func (t *benchTotals) count(a *benchAttempt) {
	t.Attempts++
	switch a.Status {
	case "unsupported":
		t.Unsupported++
	case "invalid":
		t.Invalid++
	case "failed", "timeout":
		t.Failed++
	}
}
func (t *benchTotals) measure(runs []*benchAttempt, sustained bool) {
	values := map[string][]int64{}
	for _, r := range runs {
		if r.Status != "passed" {
			t.MatchedFailed++
			continue
		}
		t.Success++
		if sustained && r.SustainedSpan >= benchDay {
			t.Sustained = true
		}
		m := r.Metrics
		for k, v := range map[string]benchValue{
			"seedMs": m.Seed, "catchupMs": m.Catchup, "recoveryMs": r.Out.Interruption, "returnMs": r.Back.Interruption, "protectionDelayMs": r.RearmDelay,
			"liveAgeMs": benchNum(r.Out.LiveAge), "dataAgeMs": r.Out.DataAge, "bytesTransferred": m.Bytes, "sourceCPUPercent": m.SourceCPU,
			"targetCPUPercent": m.TargetCPU, "diskIOPS": m.Disk, "backlogGrowthBytes": m.Backlog, "reconnectMs": m.Reconnect, "clientLatencyMs": m.Latency, "operatorActions": m.Actions,
		} {
			if v.Set {
				values[k] = append(values[k], v.N)
			}
		}
	}
	t.Measures = map[string]benchRange{}
	for k, v := range values {
		t.Measures[k] = benchRanges(v)
	}
}
func (p *benchPair) check(overlaps map[string]bool) {
	a, b := p.SIMM, p.Peer
	if a == nil || b == nil {
		p.Problems = append(p.Problems, "Waiting for the other product’s attempt.")
		return
	}
	if a.Order == 2 {
		a, b = b, a
	}
	p.First = a.Build.Product
	if len(a.Excluded)+len(b.Excluded) > 0 {
		p.Problems = append(p.Problems, "An attempt is excluded. Review its evidence.")
	}
	if a.Order != 1 || b.Order != 2 || a.Finished.After(b.Started) || overlaps[a.ID] || overlaps[b.ID] {
		p.Problems = append(p.Problems, "Run the products separately in the recorded order on reset hosts.")
	}
	if a.TraceHash != "" && b.TraceHash != "" && a.TraceHash != b.TraceHash {
		p.Problems = append(p.Problems, "The acknowledged or in-flight transaction trace differs.")
	}
	if a.ReturnTrace != "" && b.ReturnTrace != "" && a.ReturnTrace != b.ReturnTrace {
		p.Problems = append(p.Problems, "The acknowledged writes or in-flight writes after the replacement client check differ. Repeat the same workload before comparing return times.")
	}
	p.Matched = len(p.Problems) == 0
}

func benchSummarize(s benchSeries, history []benchAttempt) benchSummary {
	var result benchSummary
	pairs := map[string]*benchPair{}
	var attempts []*benchAttempt
	for i := range history {
		run := &history[i]
		if run.PlanKey != s.Key {
			continue
		}
		attempts = append(attempts, run)
	}
	sort.SliceStable(attempts, func(i, j int) bool { return attempts[i].Started.Before(attempts[j].Started) })
	overlaps := map[string]bool{}
	var end time.Time
	var previous string
	for _, run := range attempts {
		pair := pairs[run.Pair]
		if pair == nil {
			pair = &benchPair{ID: run.Pair}
			pairs[run.Pair] = pair
			result.Pairs = append(result.Pairs, pair)
		}
		if run.Build.Product == "simm" {
			result.SIMM.count(run)
			pair.SIMM = run
		} else {
			result.Peer.count(run)
			pair.Peer = run
		}
		if run.Status == "unsupported" {
			continue
		}
		if run.Started.Before(end) {
			overlaps[run.ID], overlaps[previous] = true, true
		}
		if run.Finished.After(end) {
			previous, end = run.ID, run.Finished
		}
	}
	var primary, peer []*benchAttempt
	prior := ""
	result.Alternating = true
	for _, pair := range result.Pairs {
		pair.check(overlaps)
		if !pair.Matched {
			continue
		}
		result.Matched++
		if pair.First == prior {
			result.Alternating = false
		}
		prior = pair.First
		primary = append(primary, pair.SIMM)
		peer = append(peer, pair.Peer)
	}
	result.Alternating = result.Alternating && result.Matched >= 2
	result.SIMM.measure(primary, s.Plan.Scenario == "sustained")
	result.Peer.measure(peer, s.Plan.Scenario == "sustained")
	return result
}
