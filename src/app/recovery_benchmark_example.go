package main

import "time"

// The empty sheet contains no claimed measurements, checks or outcomes.
func benchBlank(s benchSeries) benchDocument {
	leg := func() *benchLeg {
		return &benchLeg{Acknowledged: []benchCommit{{}}, Pending: []recoveryWrite{}, Recovered: []recoveryWrite{{}}}
	}
	d := benchDocument{Schema: 1}
	for i, build := range []benchBuild{s.Plan.SIMM, s.Plan.Peer} {
		d.Runs = append(d.Runs, benchRun{Order: i + 1, PlanKey: s.Key, Build: build, Mode: s.Plan.Mode, Setup: s.Plan.Setup, Metrics: &benchMetrics{}, Out: leg(), Back: leg()})
	}
	return d
}

// Fictional, equal inputs for both sides. The example never opens a store,
// uses an invalid plan key for import, and makes no product performance claim.
func benchSample() (benchSeries, benchDocument) {
	base := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	s := benchSeries{Key: "example-only", Registered: base, Plan: benchPlan{
		ID: "example", Owner: "Example operator", Approval: "Practice only", Matrix: "Fictional lab", ClientTest: "Read and commit a test order",
		Workload: "file-churn", Scenario: "planned", Mode: "assisted", Trigger: 5000, RPO: benchNum(0), RTO: 2000, ReturnRTO: 2000,
		SIMM:  benchBuild{Product: "simm", Version: "3.5.97", Method: "Example transfer", SHA: nativeHash("example only")},
		Peer:  benchBuild{Product: "doubletake-migrate", Version: benchDoubleTakeVersion, Method: "Example transfer", SHA: benchDoubleTakeSHA},
		Setup: benchSetup{Source: "OAK", Target: "BIRCH", Client: "OBSERVER", Clock: "Example clock", Topology: "Isolated example", Baseline: nativeHash("example data"), Trace: nativeHash("example trace"), Storage: 1000, Rate: 100, Delay: benchNum(2)},
	}}
	d := benchBlank(s)
	n := benchNum
	write := func(id string) recoveryWrite { return recoveryWrite{ID: id, SHA: nativeHash("example-" + id)} }
	a, b, c, e := write("one"), write("two"), write("three"), write("four")
	leg := func(trigger int64, host string, expected, client recoveryWrite) *benchLeg {
		return &benchLeg{Times: benchTimes{Trigger: n(trigger), Common: n(trigger - 500), Detection: n(trigger + 100), Isolation: n(trigger + 200), Ready: n(trigger + 300), Handoff: n(trigger + 400), Verified: n(trigger + 1000)},
			Endpoint: host, Sole: true, Integrity: true, Access: true, Expected: expected, Read: expected, Write: client, ReadBack: client, Pending: []recoveryWrite{}}
	}
	for i := range d.Runs {
		r := &d.Runs[i]
		r.ID = []string{"example-a", "example-b"}[i]
		r.Pair = "example-pair"
		r.Status = "complete"
		r.Bundle = r.ID + "-fictional"
		r.Checks = benchChecks{Licensed: true, Supported: true, Qualified: true, Reset: true, Clock: true, Independent: true, Isolated: true, Baseline: true}
		r.Started = base.Add(time.Duration(i+1) * time.Hour)
		r.TraceStart = r.Started.Add(time.Minute)
		r.Finished = r.TraceStart.Add(time.Minute)
		r.Metrics = &benchMetrics{Seed: n(40000), Catchup: n(5000), Bytes: n(1048576), SourceCPU: n(10), TargetCPU: n(8), Disk: n(100), Backlog: n(0), Reconnect: n(0), Latency: n(4), Actions: n(1)}
		r.Out = leg(5000, "BIRCH", b, c)
		r.Out.Acknowledged = []benchCommit{{a, n(2000)}, {b, n(4900)}}
		r.Out.Recovered = []recoveryWrite{a, b}
		r.Back = leg(10000, "OAK", c, e)
		r.Back.Acknowledged = []benchCommit{{a, n(2000)}, {b, n(4900)}, {c, n(6000)}}
		r.Back.Recovered = []recoveryWrite{a, b, c}
		r.Rearmed = n(15000)
	}
	return s, d
}
func benchExample() (benchView, error) {
	s, doc := benchSample()
	var attempts []benchAttempt
	for _, r := range doc.Runs {
		a, err := benchAssess(s, r, r.Finished)
		if err != nil {
			return benchView{}, err
		}
		attempts = append(attempts, a)
	}
	summary := benchSummarize(s, attempts)
	return benchView{Active: s.Key, Series: []benchSeries{s}, Summary: &summary, Template: &doc, Example: true}, nil
}
