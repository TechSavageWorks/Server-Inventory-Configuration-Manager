package main

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func loadFixture() loadEvidence {
	start := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	at := func(s int) time.Time { return start.Add(time.Duration(s) * time.Second) }
	size := int64(1024)
	e := loadEvidence{
		loadScope: loadScope{"simulation", "batch", "move", "j1", "a", "b", "fixed", &size},
		Started:   start, Frozen: at(10), EmptyAtStart: true, Complete: true, Unconfirmed: []recoveryWrite{},
	}
	for i, id := range []string{"w1", "w2", "w3", "w4", "w5"} {
		w := returnWrite(id)
		e.Acknowledged = append(e.Acknowledged, loadSuccess{w, "a", at(1 + i*2)})
		e.Recovered = append(e.Recovered, w)
	}
	e.First = &loadSuccess{returnWrite("probe"), "b", at(12)}
	e.Recovered = append(e.Recovered, e.First.recoveryWrite)
	pre := loadPrefixes(e.Recovered)
	x, y := 1, 3
	p, q := int64(100), int64(500)
	e.Rounds = []loadRound{
		{"j1", 8, at(1), at(4), &p, &q, &x, pre[x]},
		{"j1", 9, at(6), at(8), &p, &q, &y, pre[y]},
	}
	return e
}

// No endpoint or token is available to this command.
func loadCommand(t *testing.T, data string, code int, flags ...string) loadReport {
	t.Helper()
	var out bytes.Buffer
	c := cliRun{stdin: strings.NewReader(data), out: &out}
	got := c.Run(append([]string{"recovery-measure"}, flags...))
	var result struct {
		OK      bool       `json:"ok"`
		Command string     `json:"command"`
		Report  loadReport `json:"report"`
	}
	returnOK(t, json.Unmarshal(out.Bytes(), &result))
	if got != code || result.OK != (code == cliExitOK) || result.Command != "recovery-measure" || strings.Contains(out.String(), "secret-value") {
		t.Fatalf("unexpected measurement result or input disclosure, exit %d, wanted %d: %q", got, code, result.Report.Problems)
	}
	return result.Report
}

func TestRecoveryMeasure(t *testing.T) {
	e := loadFixture()
	if e.Rounds[0].Prefix != "5529151adb6d6b30f18738396c32ccccb7eba0e6965ca138b27b5386303929d9" {
		t.Fatal("prefix format changed")
	}
	r := loadCommand(t, returnJSON(e), cliExitOK)
	if r.Kind != "simulation" || *r.Writes != 5 || *r.Seconds != 10 || *r.WriteRate != 0.5 || *r.CopySeconds != 5 || *r.Payload != 200 || *r.Written != 1000 || *r.PayloadRate != 40 || *r.WrittenRate != 200 ||
		*r.Peak != 2 || *r.AtFreeze != 2 || *r.Samples[0].Before != 1 || *r.Samples[1].Before != 2 || *r.Samples[0].Backlog != 1 || *r.Samples[1].Backlog != 1 || *r.Downtime != 3 || len(r.Differences) != 0 || !r.Loss.clean() {
		t.Fatal("incorrect measured values", returnJSON(r))
	}
	// An observed zero and a missing reading must remain distinct.
	for _, round := range e.Rounds {
		*round.Payload = 0
	}
	r = loadCommand(t, returnJSON(e), cliExitOK)
	if r.PayloadRate == nil || *r.PayloadRate != 0 {
		t.Fatal("lost measured zero")
	}
	e.Rounds[1].Payload = nil
	r = loadCommand(t, returnJSON(e), cliExitVerifyFail)
	if r.PayloadRate != nil || *r.WrittenRate != 200 || *r.Downtime != 3 {
		t.Fatal("unrelated measurements were lost")
	}
}

func TestRecoveryMeasureBacklogBetweenRounds(t *testing.T) {
	e := loadFixture()
	// Three acknowledged writes wait at the second round's start. The
	// receiver has all five at completion and nothing waits at freeze.
	x := &e.Rounds[1]
	x.Finished, x.Started = e.Frozen, e.Frozen.Add(-2*time.Second)
	*x.Applied = 5
	x.Prefix = loadPrefixes(e.Recovered)[5]
	r := loadCommand(t, returnJSON(e), cliExitOK)
	if *r.Peak != 3 || *r.Samples[1].Before != 3 || *r.Samples[1].Backlog != 0 || *r.AtFreeze != 0 {
		t.Fatal("missed backlog before replication", returnJSON(r))
	}
}

func TestRecoveryMeasureDifferences(t *testing.T) {
	e := loadFixture()
	e.Unconfirmed = []recoveryWrite{returnWrite("uncertain"), returnWrite("possibly-saved")}
	e.Recovered = []recoveryWrite{e.Recovered[0], e.Recovered[2], {"w3", nativeHash("wrong")}, e.Recovered[3], e.Recovered[4], e.First.recoveryWrite, e.Unconfirmed[1], returnWrite("extra")}
	r := loadCommand(t, returnJSON(e), cliExitVerifyFail)
	want := []loadDifference{{"w3", "duplicate"}, {"w3", "altered"}, {"extra", "unexpected"}, {"w2", "missing"}, {"uncertain", "unconfirmed"}, {"possibly-saved", "unconfirmed"}}
	if returnJSON(r.Differences) != returnJSON(want) || r.Loss.Gaps != 1 || r.Loss.InFlight != 1 || r.Downtime != nil {
		t.Fatal("incorrect receipt reconciliation", returnJSON(r))
	}
	e = loadFixture()
	e.Recovered[0], e.Recovered[1] = e.Recovered[1], e.Recovered[0]
	r = loadCommand(t, returnJSON(e), cliExitVerifyFail)
	if len(r.Differences) != 2 || r.Differences[0].Problem != "reordered" {
		t.Fatal("order was ignored")
	}
}

func TestRecoveryMeasureUnknown(t *testing.T) {
	for name, edit := range map[string]func(*loadEvidence){
		"missing-owner-success":  func(e *loadEvidence) { e.First = nil; e.Recovered = e.Recovered[:5] },
		"missing-probe":          func(e *loadEvidence) { e.Recovered = e.Recovered[:5] },
		"duplicate-probe":        func(e *loadEvidence) { e.Recovered = append(e.Recovered, e.First.recoveryWrite) },
		"altered-probe":          func(e *loadEvidence) { e.Recovered[5].SHA = nativeHash("other") },
		"early-probe":            func(e *loadEvidence) { e.First.At = e.Frozen.Add(-time.Millisecond) },
		"absent-start":           func(e *loadEvidence) { e.Started = time.Time{} },
		"invalid-duration":       func(e *loadEvidence) { e.Started = e.Started.AddDate(-500, 0, 0) },
		"wrong-time":             func(e *loadEvidence) { e.First.At = e.Started },
		"wrong-order":            func(e *loadEvidence) { e.Acknowledged[2].At = e.Started },
		"history-incomplete":     func(e *loadEvidence) { e.Complete = false },
		"no-replica-reading":     func(e *loadEvidence) { e.Recovered = nil },
		"no-client-log":          func(e *loadEvidence) { e.Acknowledged = nil },
		"pending-unknown":        func(e *loadEvidence) { e.Unconfirmed = nil },
		"old-owner-clock-absent": func(e *loadEvidence) { e.Acknowledged[4].At = time.Time{} },
	} {
		t.Run(name, func(t *testing.T) {
			e := loadFixture()
			edit(&e)
			r := loadCommand(t, returnJSON(e), cliExitVerifyFail)
			if r.Downtime != nil || len(r.Problems) == 0 {
				t.Fatal("invented downtime")
			}
			if (!e.Complete || e.Acknowledged == nil || e.Recovered == nil || e.Unconfirmed == nil) && (r.Loss != nil || r.Differences != nil) {
				t.Fatal("invented zero loss")
			}
		})
	}
	for name, edit := range map[string]func(*loadEvidence){
		"no-rounds":        func(e *loadEvidence) { e.Rounds = nil },
		"unverified-start": func(e *loadEvidence) { e.EmptyAtStart = false },
		"idle-round":       func(e *loadEvidence) { e.Rounds[1].Started = e.Rounds[1].Finished.Add(-time.Millisecond) },
		"other-job":        func(e *loadEvidence) { e.Rounds[0].Job = "j2" },
		"round-gap":        func(e *loadEvidence) { e.Rounds[1].Sequence++ },
		"overlap":          func(e *loadEvidence) { e.Rounds[1].Started = e.Started },
		"missing-prefix":   func(e *loadEvidence) { e.Rounds[1].Applied = nil },
		"wrong-digest":     func(e *loadEvidence) { e.Rounds[1].Prefix = nativeHash("other") },
		"negative":         func(e *loadEvidence) { *e.Rounds[1].Applied = -1 },
		"future":           func(e *loadEvidence) { *e.Rounds[0].Applied = 5 },
		"regressed":        func(e *loadEvidence) { *e.Rounds[1].Applied = 0; e.Rounds[1].Prefix = loadPrefixes(nil)[0] },
	} {
		t.Run(name, func(t *testing.T) {
			e := loadFixture()
			edit(&e)
			r := loadCommand(t, returnJSON(e), cliExitVerifyFail)
			if r.Peak != nil || r.AtFreeze != nil {
				t.Fatal("invented backlog")
			}
		})
	}
	e := loadFixture()
	*e.Rounds[0].Written = math.MaxInt64
	r := loadCommand(t, returnJSON(e), cliExitVerifyFail)
	if r.WrittenRate != nil {
		t.Fatal("wrapped byte total")
	}
}

func TestRecoveryMeasureInvalid(t *testing.T) {
	data := returnJSON(loadFixture())
	for _, raw := range []string{`{"TRIAL":"secret-value",` + data[1:], data + ` {}`, `{"unknown":"secret-value",` + data[1:], strings.Replace(data, "simulation", "production", 1), data + strings.Repeat(" ", 16<<20)} {
		loadCommand(t, raw, cliExitFailed)
	}
	loadCommand(t, data, cliExitUsage, "--confirm", "secret-value")
	loadCommand(t, data, cliExitUsage, "secret-value")
	for _, edit := range []func(*loadEvidence){
		func(e *loadEvidence) { e.First.Owner = e.From },
		func(e *loadEvidence) { e.To = "A" },
		func(e *loadEvidence) { e.First.ID = e.Acknowledged[0].ID },
		func(e *loadEvidence) { e.Acknowledged[2].Owner = e.To },
		func(e *loadEvidence) { e.Direction = "unknown" },
		func(e *loadEvidence) { e.Recovered[0].SHA = "invalid" },
	} {
		e := loadFixture()
		edit(&e)
		loadCommand(t, returnJSON(e), cliExitFailed)
	}
}
