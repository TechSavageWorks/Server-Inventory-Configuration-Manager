package main

import (
	"strings"
	"testing"
)

func trialExample(method string) (trialRun, map[string]string) {
	run := trialRun{ID: "fixture-id", Method: method, SourceName: "Oak.corp.example.com", TargetName: "Birch.corp.example.com", Drives: []string{"C", "D"}}
	v := map[string]string{}
	for _, f := range trialFields(method) {
		switch f.Kind {
		case "confirm":
			v[f.Key] = "yes"
		case "count":
			v[f.Key] = "0"
		case "text":
			v[f.Key] = "test-report-41"
		case "digest":
			v[f.Key] = strings.Repeat("ab", 32)
		case "letters":
			v[f.Key] = "D:, C"
		case "host":
			v[f.Key] = run.SourceName
			if f.Key == "awayHost" {
				v[f.Key] = run.TargetName
			}
		case "coordination":
			v[f.Key] = "writer"
		case "state":
			v[f.Key] = "stable"
		case "ids":
			key := strings.TrimSuffix(strings.TrimSuffix(f.Key, "Expected"), "Actual")
			v[f.Key] = key + "-01, " + key + "-02"
		}
	}
	v["owner"] = "Example Owner"
	if method == nativeSQL {
		v["beforeExpected"], v["beforeActual"] = "TX1,TX2", "TX2\nTX1"
		v["awayExpected"], v["awayActual"] = "TX1 TX2 TX3", "TX1,TX2,TX3"
		v["backExpected"], v["backActual"] = "TX1 TX2 TX3 TX4", "TX2 TX3 TX4 TX1"
		v["uncommitted"] = "open-transaction"
	}
	return run, v
}

func TestRecoveryTrialMissingEvidence(t *testing.T) {
	for _, method := range []string{nativeStorage, nativeSQL, nativeExchange, trialVSS} {
		t.Run(method, func(t *testing.T) {
			run, v := trialExample(method)
			ok, err := trialCompare(run, v)
			if err != nil || ok.Outcome != "matched" || ok.Digest == "" {
				t.Fatalf("valid example refused: %v %+v", err, ok)
			}
			for _, f := range trialFields(method) {
				s := v[f.Key]
				delete(v, f.Key)
				if r, err := trialCompare(run, v); err == nil && r.Outcome != "review" {
					t.Errorf("missing %s was counted as complete", f.Key)
				}
				v[f.Key] = s
			}
			v["unexpected"] = "ignored?"
			if _, err := trialCompare(run, v); err == nil {
				t.Fatal("accepted fields for another form")
			}
		})
	}
}

func TestRecoveryTrialComparesIndependentRecords(t *testing.T) {
	for _, tc := range []struct{ method, field, value string }{
		{nativeSQL, "awayActual", "TX1 TX2 TX2 TX3"},
		{nativeSQL, "backActual", "TX1 TX3 TX4 TX5"},
		{nativeSQL, "beforeActual", "tx1 TX2"},
		{nativeSQL, "beforeExpected", "TX1 TX2 TX2"},
		{nativeSQL, "uncommitted", "TX4"},
		{nativeSQL, "backHost", "Birch.corp.example.com"},
		{nativeSQL, "awayHost", "Oak.corp.example.com"},
		{nativeSQL, "redo", "5"},
		{nativeExchange, "queue", "-1"},
		{nativeExchange, "beforeInboundActual", "beforeOutbound-01,beforeOutbound-02"},
		{nativeExchange, "awayOutboundActual", "awayOutbound-01"},
		{nativeExchange, "backInboundActual", "backInbound-01,backInbound-02,extra"},
		{nativeExchange, "backOutboundActual", "backOutbound-02,backOutbound-02"},
		{nativeStorage, "left", "xyz"},
		{nativeStorage, "right", strings.Repeat("ab", 31) + "cc"},
		{trialVSS, "readID", "TX-unrelated"},
		{trialVSS, "restored", "D"},
		{trialVSS, "method", "uncoordinated"},
		{trialVSS, "state", "failed"},
	} {
		run, v := trialExample(tc.method)
		v[tc.field] = tc.value
		r, err := trialCompare(run, v)
		if err == nil && r.Outcome != "review" {
			t.Errorf("%s accepted %s", tc.method, tc.field)
		}
	}
	for _, kind := range []string{nativeSQL, nativeExchange, trialVSS, nativeStorage} {
		run, v := trialExample(kind)
		switch kind {
		case nativeSQL:
			v["awayExpected"], v["awayActual"] = "TX2 TX3", "TX2 TX3"
		case nativeExchange:
			v["backInboundExpected"], v["backInboundActual"] = v["awayOutboundExpected"], v["awayOutboundActual"]
		case trialVSS:
			v["required"], v["restored"] = "D X", "D X"
		case nativeStorage:
			v["left"], v["right"] = strings.Repeat("0", 64), strings.Repeat("0", 64)
		}
		if r, err := trialCompare(run, v); err == nil && r.Outcome != "review" {
			t.Errorf("%s accepted matching but invalid inputs", kind)
		}
	}
	run, v := trialExample(trialVSS)
	v["method"], v["state"] = "stop", "stopped"
	if r, err := trialCompare(run, v); err != nil || r.Outcome != "matched" {
		t.Fatal("documented clean stop refused", err)
	}
	v["owner"] = "Bad\nHeader"
	if _, err := trialCompare(run, v); err == nil {
		t.Fatal("accepted malformed owner")
	}
}
