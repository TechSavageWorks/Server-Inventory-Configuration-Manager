//go:build windows

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// Reuse the two real paired loopback services after lost setup acknowledgment
// and restart. Only the Windows inventory and native provider are fixtures.
func testTrialAfterReconnection(t *testing.T, console *application, x *nativeLab, method string) {
	t.Helper()
	_, values := trialExample(method)
	q := trialRequest{Agent: x.r.Agent, Job: x.r.Job, Target: x.r.Target, Method: method, Values: values}
	s := &rdyStore{path: filepath.Join(t.TempDir(), "readiness.json")}
	reader, err := console.trialReaderFor(q)
	if err != nil {
		t.Fatal(err)
	}
	pair := reader.pair
	reader.pair = func(ctx context.Context) (trialPair, error) {
		got, err := pair(ctx)
		if err == nil {
			if got.Source == "" || got.SourceVersion != appVersion || got.TargetVersion != appVersion || got.SourcePin == "" {
				t.Fatal("missing live version or source pairing")
			}
			// Both test services run on the same machine. Match the synthetic
			// source inventory used by the loopback facts endpoint.
			got.Source = x.s.Source.Computer
		}
		return got, err
	}
	reader.status = func(ctx context.Context, p nativePlan, drives *vsPlan) (nativeObservation, error) {
		e, err := x.c.check(ctx, p, drives, false)
		var zero int64
		e.Remaining, e.Redo, e.Queue, e.Replay = &zero, &zero, &zero, &zero
		return e, err
	}
	trialDo(t, s, reader, &q, "begin")
	trialDo(t, s, reader, &q, "preview")
	if method == nativeStorage {
		trialRefuse(t, s, reader, q, "finish")
	} else if v := trialDo(t, s, reader, &q, "finish"); v.History.Results[0].Outcome != "matched" {
		t.Fatal("reconnected application evidence refused")
	}
	if x.starts != 1 || x.detaches != 0 {
		t.Fatal("repeated setup or detached a provider while observing")
	}
}

func TestRecoveryTrialConsoleBoundary(t *testing.T) {
	for _, tc := range []struct {
		mode, method, token, body string
		want                      int
	}{
		{"console", "POST", "", "{}", http.StatusForbidden},
		{"service", "POST", "local", "{}", http.StatusForbidden},
		{"console", "GET", "local", "{}", http.StatusForbidden},
		{"console", "POST", "local", `{"agent":"a","job":"j","action":"begin","plan":{}}`, http.StatusBadRequest},
		{"console", "POST", "local", `{"agent":"a","job":"j"}{}`, http.StatusBadRequest},
		{"console", "POST", "local", `{"agent":"a","job":"j","target":"` + strings.Repeat("x", 512<<10) + `"}`, http.StatusBadRequest},
	} {
		a := &application{token: "local", serviceMode: tc.mode == "service"}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, "/api/repl/recovery-trial", strings.NewReader(tc.body))
		r.Header.Set("X-App-Token", tc.token)
		a.handleRecoveryTrial(w, r)
		if w.Code != tc.want {
			t.Errorf("response %d, expected %d", w.Code, tc.want)
		}
	}
}
