package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func benchPass(t *testing.T, s benchSeries, r benchRun) benchAttempt {
	t.Helper()
	a, err := benchAssess(s, r, r.Finished)
	if err != nil || a.Status != "passed" || len(a.Excluded) > 0 {
		t.Fatalf("unexpected outcome %q, %v, %v, %v", a.Status, a.Reasons, a.Excluded, err)
	}
	return a
}
func TestRecoveryBenchmarkMeasures(t *testing.T) {
	s, doc := benchSample()
	returnOK(t, s.Plan.validate())
	a := benchPass(t, s, doc.Runs[0])
	if a.Out.LiveAge != 500 || a.Out.DataAge != benchNum(100) || a.Out.Interruption != benchNum(1000) || a.Back.Interruption != benchNum(1000) || a.RearmDelay != benchNum(4000) || a.Back.Loss.Contiguous != 3 {
		t.Fatalf("incorrect clock measurements: %+v", a)
	}
	v, err := benchExample()
	returnOK(t, err)
	if !v.Example || v.Summary.Matched != 1 || v.Summary.SIMM.Success != 1 || v.Summary.Peer.Success != 1 || v.Summary.Alternating {
		t.Fatal("example polluted comparison counts")
	}
	// An old commit with all writes present is not lost data.
	idle := doc.Runs[0]
	idle.Out.Acknowledged[1].At = benchNum(2100)
	idle.Back.Acknowledged[1].At = benchNum(2100)
	if benchPass(t, s, idle).Out.DataAge.N != 2900 {
		t.Fatal("substituted latest copy time for commit time")
	}
}

func TestRecoveryBenchmarkIntegrity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		breakRun func(*benchRun)
	}{
		{"internal gap", func(r *benchRun) { r.Out.Recovered = r.Out.Recovered[1:] }},
		{"planned tail", func(r *benchRun) { r.Out.Recovered = r.Out.Recovered[:1] }},
		{"altered", func(r *benchRun) { r.Out.Recovered[0].SHA = nativeHash("wrong") }},
		{"duplicate", func(r *benchRun) { r.Out.Recovered = append(r.Out.Recovered, r.Out.Recovered[0]) }},
		{"unknown", func(r *benchRun) { r.Out.Recovered = append(r.Out.Recovered, returnWrite("unknown")) }},
		{"in flight", func(r *benchRun) {
			r.Out.Pending = []recoveryWrite{returnWrite("waiting")}
			r.Out.Recovered = append(r.Out.Recovered, r.Out.Pending[0])
		}},
		{"wrong endpoint", func(r *benchRun) { r.Out.Endpoint = r.Back.Endpoint }},
		{"two writers", func(r *benchRun) { r.Back.Sole = false }},
		{"permissions", func(r *benchRun) { r.Back.Access = false }},
		{"application integrity", func(r *benchRun) { r.Out.Integrity = false }},
		{"wrong read", func(r *benchRun) { r.Out.Read = r.Out.Recovered[0] }},
		{"replayed client commit", func(r *benchRun) { r.Out.Write, r.Out.ReadBack = r.Out.Read, r.Out.Read }},
		{"changed read-back", func(r *benchRun) { r.Back.ReadBack.SHA = nativeHash("not the write") }},
		{"interruption", func(r *benchRun) { r.Out.Times.Verified = benchNum(7200) }},
		{"return interruption", func(r *benchRun) { r.Back.Times.Verified = benchNum(13000) }},
		{"no protection", func(r *benchRun) { r.Rearmed = benchValue{} }},
		{"old protection", func(r *benchRun) { r.Rearmed = r.Back.Times.Verified }},
		{"return lost client commit", func(r *benchRun) {
			r.Back.Acknowledged = r.Back.Acknowledged[:2]
			r.Back.Recovered = r.Back.Recovered[:2]
			r.Back.Expected, r.Back.Read = r.Out.Read, r.Out.Read
		}},
		{"changed earlier transaction on return", func(r *benchRun) {
			r.Back.Acknowledged[0].SHA = nativeHash("different")
			r.Back.Recovered[0].SHA = r.Back.Acknowledged[0].SHA
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, d := benchSample()
			r := d.Runs[0]
			tc.breakRun(&r)
			a, err := benchAssess(s, r, r.Finished)
			returnOK(t, err)
			if len(a.Reasons) == 0 || a.Status != "failed" || len(a.Excluded) > 0 || a.Out.Interruption.Set || a.Back.Interruption.Set || a.RearmDelay.Set {
				t.Fatal("failed run was dropped or timed as a success")
			}
			if tc.name == "internal gap" && (a.Out.Loss.Gaps != 1 || a.Out.DataAge.Set) {
				t.Fatal("the last ID concealed an internal gap")
			}
		})
	}
}

func TestRecoveryBenchmarkInvalidMeasurements(t *testing.T) {
	for name, change := range map[string]func(*benchRun){
		"missing seed":        func(r *benchRun) { r.Metrics.Seed = benchValue{} },
		"missing zero":        func(r *benchRun) { r.Metrics.Reconnect = benchValue{} },
		"missing clock event": func(r *benchRun) { r.Out.Times.Isolation = benchValue{} },
		"early client":        func(r *benchRun) { r.Out.Times.Verified = benchNum(5300) },
		"overlapping return":  func(r *benchRun) { r.Back.Times.Trigger = r.Out.Times.Verified },
		"unknown pending":     func(r *benchRun) { r.Back.Pending = nil },
		"clock order":         func(r *benchRun) { r.Out.Acknowledged[0].At = benchNum(5000) },
		"later commit":        func(r *benchRun) { r.Out.Acknowledged[1].At = benchNum(5001) },
		"duplicate reference": func(r *benchRun) { r.Out.Acknowledged[1].ID = r.Out.Acknowledged[0].ID },
		"in-flight conflict":  func(r *benchRun) { r.Out.Pending = append(r.Out.Pending, r.Out.Acknowledged[0].recoveryWrite) },
		"invented checksum":   func(r *benchRun) { r.Out.Acknowledged[1].SHA = strings.Repeat("0", 64) },
		"oversized latency":   func(r *benchRun) { r.Metrics.Latency = benchNum(benchWindow + 1) },
		"status":              func(r *benchRun) { r.Status = "success" },
		"missing explanation": func(r *benchRun) { r.Status = "timeout" },
		"disguised failure":   func(r *benchRun) { r.Status = "failed"; r.Cause = "lost" },
		"wrong trial":         func(r *benchRun) { r.PlanKey = "different" },
	} {
		t.Run(name, func(t *testing.T) {
			s, d := benchSample()
			r := d.Runs[0]
			change(&r)
			_, err := benchAssess(s, r, r.Finished)
			returnRefuse(t, err)
		})
	}
}

func TestRecoveryBenchmarkAsyncBudget(t *testing.T) {
	s, d := benchSample()
	s.Plan.AllowTail, s.Plan.RPO = true, benchNum(3000)
	returnRefuse(t, s.Plan.validate())
	s.Plan.Scenario = "source-loss"
	returnRefuse(t, s.Plan.validate())
	s.Plan.Peer.Product = "doubletake-availability"
	returnOK(t, s.Plan.validate())
	r := d.Runs[0]
	r.Out.Recovered = r.Out.Recovered[:1]
	r.Out.Expected, r.Out.Read = r.Out.Recovered[0], r.Out.Recovered[0]
	r.Back.Recovered = append(r.Back.Recovered[:1], r.Back.Recovered[2])
	r.Back.Acknowledged = append(r.Back.Acknowledged[:1], r.Back.Acknowledged[2])
	a := benchPass(t, s, r)
	if !a.Out.Tail || a.Out.Loss.Missing != 1 || a.Out.Loss.Contiguous != 1 || a.Out.DataAge.N != 3000 {
		t.Fatal("did not record the agreed missing suffix")
	}
	peer := d.Runs[1]
	peer.Build = s.Plan.Peer
	if v := benchSummarize(s, []benchAttempt{a, benchPass(t, s, peer)}); v.Matched != 1 {
		t.Fatal("different recovery outcomes were treated as different return workloads")
	}
	s.Plan.RPO = benchNum(2999)
	a, err := benchAssess(s, r, r.Finished)
	returnOK(t, err)
	if a.Status != "failed" || a.Out.Tail {
		t.Fatal("over budget suffix passed")
	}
	s.Plan.RPO = benchNum(3000)
	r.Back.Recovered = r.Back.Recovered[:1]
	a, err = benchAssess(s, r, r.Finished)
	returnOK(t, err)
	if a.Status != "failed" || a.Back.Tail {
		t.Fatal("returned with missing writes")
	}
}
func TestRecoveryBenchmarkPairing(t *testing.T) {
	for name, change := range map[string]func(*benchRun){
		"order":                func(r *benchRun) { r.Order = 1 },
		"overlap":              func(r *benchRun) { r.Started = r.Started.Add(-time.Hour) },
		"edition":              func(r *benchRun) { r.Build.Product = "doubletake-availability" },
		"installer":            func(r *benchRun) { r.Build.SHA = nativeHash("other") },
		"package version":      func(r *benchRun) { r.Build.Version = "8.5.8.109.0" },
		"method":               func(r *benchRun) { r.Build.Method = "Other" },
		"automation":           func(r *benchRun) { r.Mode = "unattended" },
		"dataset":              func(r *benchRun) { r.Setup.Baseline = nativeHash("other") },
		"storage":              func(r *benchRun) { r.Setup.Storage++ },
		"reset":                func(r *benchRun) { r.Checks.Reset = false },
		"clock":                func(r *benchRun) { r.Checks.Clock = false },
		"qualification":        func(r *benchRun) { r.Checks.Qualified = false },
		"licensing":            func(r *benchRun) { r.Checks.Licensed = false },
		"unsupported platform": func(r *benchRun) { r.Checks.Supported = false },
		"trigger":              func(r *benchRun) { r.Out.Times.Trigger.N++ },
		"different trace":      func(r *benchRun) { r.Out.Pending = []recoveryWrite{returnWrite("pending")} },
		"difference":           func(r *benchRun) { r.Differences = "Other disk" },
		"client":               func(r *benchRun) { r.Setup.Client = "Another observer" },
	} {
		t.Run(name, func(t *testing.T) {
			s, d := benchSample()
			a := benchPass(t, s, d.Runs[0])
			r := d.Runs[1]
			change(&r)
			b, err := benchAssess(s, r, r.Finished)
			returnOK(t, err)
			v := benchSummarize(s, []benchAttempt{b, a})
			if v.Matched != 0 || len(v.Pairs) != 1 || len(v.Pairs[0].Problems) == 0 || len(v.SIMM.Measures) > 0 || v.Peer.Attempts != 1 {
				t.Fatal("mismatched attempt in aggregates")
			}
		})
	}
}
func TestRecoveryBenchmarkDifferentCommitLatencies(t *testing.T) {
	s, doc := benchSample()
	a := benchPass(t, s, doc.Runs[0])
	r := doc.Runs[1]
	r.Out.Acknowledged[1].At = benchNum(4800)
	r.Back.Acknowledged[1].At = benchNum(4800)
	b := benchPass(t, s, r)
	v := benchSummarize(s, []benchAttempt{a, b})
	if v.Matched != 1 || v.SIMM.Measures["dataAgeMs"].Median != 100 || v.Peer.Measures["dataAgeMs"].Median != 200 {
		t.Fatal("observer times excluded the same workload or were pooled")
	}
	r.Back.Acknowledged[1].At = benchNum(4700)
	a, err := benchAssess(s, r, r.Finished)
	returnOK(t, err)
	if a.Status != "failed" {
		t.Fatal("rewritten observer time accepted during return")
	}
}

func TestRecoveryBenchmarkReturnWorkload(t *testing.T) {
	// Both legs can be individually clean and still have done different
	// amounts of work after takeover. Compare the workload, not the time
	// it took to acknowledge it or the unique ID of a client probe.
	extra := func(r *benchRun, id string, at int64) {
		w := returnWrite(id)
		r.Back.Acknowledged = append(r.Back.Acknowledged, benchCommit{w, benchNum(at)})
		r.Back.Recovered = append(r.Back.Recovered, w)
	}
	for _, name := range []string{"one extra commit", "changed result", "different order", "different pending", "same work"} {
		t.Run(name, func(t *testing.T) {
			s, doc := benchSample()
			a, b := &doc.Runs[0], &doc.Runs[1]
			extra(a, "order-a", 7000)
			extra(a, "order-b", 8000)
			extra(b, "order-a", 7100)
			if name != "one extra commit" {
				extra(b, "order-b", 8200)
			}
			a.Back.Pending = []recoveryWrite{returnWrite("in-1"), returnWrite("in-2")}
			b.Back.Pending = []recoveryWrite{returnWrite("in-2"), returnWrite("in-1")}
			switch name {
			case "changed result":
				b.Back.Acknowledged[3].SHA, b.Back.Recovered[3].SHA = nativeHash("other"), nativeHash("other")
			case "different order":
				rows := b.Back.Acknowledged
				rows[3].recoveryWrite, rows[4].recoveryWrite = rows[4].recoveryWrite, rows[3].recoveryWrite
			case "different pending":
				b.Back.Pending = b.Back.Pending[:1]
			case "same work":
				probe := returnWrite("unique-probe")
				b.Out.Write, b.Out.ReadBack = probe, probe
				b.Back.Acknowledged[2].recoveryWrite, b.Back.Recovered[2] = probe, probe
				b.Back.Expected, b.Back.Read = probe, probe
			}
			left, right := benchPass(t, s, *a), benchPass(t, s, *b)
			v := benchSummarize(s, []benchAttempt{left, right})
			if name == "same work" {
				if v.Matched != 1 || v.SIMM.Success != 1 || v.Peer.Success != 1 {
					t.Fatal("equivalent work excluded")
				}
			} else if v.Matched != 0 || len(v.Pairs[0].Problems) == 0 || len(v.SIMM.Measures)+len(v.Peer.Measures) != 0 ||
				v.SIMM.Attempts != 1 || v.Peer.Attempts != 1 {
				t.Fatal("different return workloads entered paired timings or lost their attempt records")
			}
		})
	}
}

func TestRecoveryBenchmarkSummary(t *testing.T) {
	s, d := benchSample()
	var all []benchAttempt
	for i := 0; i < 5; i++ {
		for j, r := range d.Runs {
			r.Pair = "pair-" + string(rune('A'+i))
			r.ID = r.Pair + r.ID
			r.Order = 1 + (i+j)%2
			r.Started = s.Registered.Add(time.Duration(2*i+r.Order) * time.Hour)
			r.TraceStart = r.Started.Add(time.Minute)
			r.Finished = r.TraceStart.Add(time.Minute)
			r.Out.Times.Verified.N = 6000 + int64(i*10)
			if i == 4 && j == 1 {
				r.Status, r.Cause = "timeout", "failed restart"
				r.Out, r.Back, r.Rearmed = nil, nil, benchValue{}
			}
			a, err := benchAssess(s, r, r.Finished)
			returnOK(t, err)
			all = append(all, a)
		}
	}
	v := benchSummarize(s, all)
	if v.Matched != 5 || !v.Alternating || v.SIMM.Success != 5 || v.Peer.Success != 4 || v.Peer.MatchedFailed != 1 || v.Peer.Failed != 1 || v.Peer.Measures["recoveryMs"] != (benchRange{1015, 1030}) || v.SIMM.Measures["recoveryMs"] != (benchRange{1020, 1040}) {
		t.Fatalf("summary %+v", v)
	}
	s.Plan.Scenario = "sustained"
	for i := range all {
		if all[i].Build.Product == "simm" {
			all[i].SustainedSpan = benchDay
		}
	}
	v = benchSummarize(s, all)
	if !v.SIMM.Sustained || v.Peer.Sustained {
		t.Fatal("inferred a 24 hour trace from the other product")
	}
}

func TestRecoveryBenchmarkStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready.json")
	store := &rdyStore{path: path}
	s, d := benchSample()
	now := s.Registered
	q := benchRequest{Agent: "A", Job: "J", Action: "example"}
	do := func(q benchRequest) benchView { v, err := store.benchAction(q, now); returnOK(t, err); return v }
	reject := func(q benchRequest) { _, err := store.benchAction(q, now); returnRefuse(t, err) }
	if !do(q).Example {
		t.Fatal("missing example")
	}
	q.Action = "history"
	if do(q).Revision != 0 {
		t.Fatal("example saved")
	}
	q.Action, q.Plan = "register", &s.Plan
	v := do(q)
	q.Key, q.Revision = v.Active, v.Revision
	reject(q)
	q.Action, q.Plan = "template", nil
	if got := do(q); got.Template == nil || got.Template.Runs[0].PlanKey != q.Key || got.Template.Runs[0].Checks.Clock {
		t.Fatal("blank sheet claims observations")
	}
	now = d.Runs[1].Finished
	q.Action, q.Evidence = "preview", returnJSON(d)
	reject(q) // example is never valid evidence
	for i := range d.Runs {
		d.Runs[i].PlanKey = q.Key
	}
	q.Evidence = returnJSON(d)
	v = do(q)
	if v.Summary.Matched != 1 || v.Digest == "" || len(v.Proposed) != 2 {
		t.Fatal("preview missing")
	}
	q.Action, q.Reviewed = "save", v.Digest
	altered := q
	altered.Evidence += " "
	reject(altered)
	altered.Evidence = strings.Replace(q.Evidence, "{", "{\"Schema\":1,", 1)
	reject(altered)
	altered.Evidence = q.Evidence + "{}"
	reject(altered)
	altered.Evidence = strings.Replace(q.Evidence, "{", "{\"command\":\"ignored\",", 1)
	reject(altered)
	if do(benchRequest{Agent: "A", Job: "J", Action: "history"}).Revision != 1 {
		t.Fatal("preview or rejected changes wrote to history")
	}
	var wg sync.WaitGroup
	result := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := store.benchAction(q, now); result <- err == nil }()
	}
	wg.Wait()
	if (<-result) == (<-result) {
		t.Fatal("concurrent save was accepted twice or lost")
	}
	store = &rdyStore{path: path}
	q.Action = "history"
	v = do(q)
	if v.Summary.Matched != 1 || v.Revision != 3 || v.Summary.Peer.Success != 1 {
		t.Fatal("lost a pair on restart")
	}
	q.Revision, q.Action = 3, "preview"
	reject(q) // duplicate run
	if do(benchRequest{Agent: "A", Job: "Other", Action: "history"}).Revision != 0 {
		t.Fatal("other job inherited attempts")
	}
	// A new plan has independent limits, build, methods and history.
	next := s.Plan
	next.ID = "agent-2"
	next.SIMM.Version = "3.5.101"
	next.SIMM.SHA = nativeHash("new")
	q.Action, q.Plan = "register", &next
	if got := do(q); got.Active == v.Active || len(got.Series) != 2 || got.Summary.Matched != 0 {
		t.Fatal("versions pooled")
	}
	_, file, err := store.benchRead("A", "J")
	returnOK(t, err)
	raw, err := os.ReadFile(file)
	returnOK(t, err)
	for _, secret := range []string{"\"acknowledged\":", "\"recovered\":", "\"readBack\":", d.Runs[0].Out.Write.SHA} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("saved raw client ledger")
		}
	}
	bad := strings.Replace(string(raw), "example-a", "changed", 1)
	returnOK(t, os.WriteFile(file, []byte(bad), 0600))
	q.Action = "history"
	reject(q)
	q.Action = "register"
	reject(q)
}

func TestRecoveryBenchmarkKeepsUnfinishedAttempts(t *testing.T) {
	s, d := benchSample()
	for _, status := range []string{"timeout", "failed", "invalid", "unsupported"} {
		r := d.Runs[0]
		r.Status = status
		r.Cause = "reason"
		r.Out, r.Back, r.Rearmed, r.Metrics = nil, nil, benchValue{}, nil
		a, err := benchAssess(s, r, r.Finished)
		returnOK(t, err)
		if a.Out != nil || a.Protected.Set || a.Status != status || a.Reasons[0] != "reason" {
			t.Fatal("lost failure")
		}
		b := benchPass(t, s, d.Runs[1])
		v := benchSummarize(s, []benchAttempt{a, b})
		if v.Pairs[0].Matched != (status == "timeout" || status == "failed") || v.SIMM.Success != 0 || len(v.SIMM.Measures) > 0 {
			t.Fatal("failure made a timing claim")
		}
	}
}
