//go:build windows

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRecoveryBenchmarkConsole(t *testing.T) {
	a := &application{token: "local"}
	a.update.appDataRoot = t.TempDir()
	send := func(token, method, body string, want int) benchView {
		t.Helper()
		r := httptest.NewRequest(method, "/api/repl/recovery-benchmark", strings.NewReader(body))
		r.Header.Set("X-App-Token", token)
		w := httptest.NewRecorder()
		a.handleRecoveryBenchmark(w, r)
		if w.Code != want {
			t.Fatalf("received %d instead of %d: %.220s", w.Code, want, w.Body.String())
		}
		var v benchView
		if want == http.StatusOK {
			returnOK(t, json.Unmarshal(w.Body.Bytes(), &v))
		}
		return v
	}
	post := func(q benchRequest) benchView { return send("local", "POST", returnJSON(q), http.StatusOK) }
	q := benchRequest{Action: "history", Agent: "ag1", Job: "j1"}
	send("", "POST", returnJSON(q), http.StatusForbidden)
	send("local", "GET", "{}", http.StatusForbidden)
	a.serviceMode = true
	send("local", "POST", returnJSON(q), http.StatusForbidden)
	a.serviceMode = false
	send("local", "POST", `{"agent":"ag1","job":"j1","action":"history","Action":"save"}`, http.StatusBadRequest)
	send("local", "POST", `{"agent":"ag1","job":"j1","action":"save","command":"ignored"}`, http.StatusBadRequest)
	if post(q).Revision != 0 {
		t.Fatal("unexpected previous result")
	}
	q.Action = "example"
	if !post(q).Example {
		t.Fatal("unmarked example")
	}
	// Fix only the agreement clock so the historical lab observations can be
	// replayed through the real console handler without changing a system clock.
	s, doc := benchSample()
	q.Action, q.Plan = "register", &s.Plan
	v, err := a.readiness().benchAction(q, s.Registered)
	returnOK(t, err)
	q.Plan, q.Key, q.Revision, q.Action = nil, v.Active, v.Revision, "template"
	v = post(q)
	if v.Template == nil || len(v.Template.Runs) != 2 || v.Template.Runs[1].PlanKey != q.Key {
		t.Fatal("run sheet missing")
	}
	for i := range doc.Runs {
		doc.Runs[i].PlanKey = q.Key
	}
	q.Action, q.Evidence = "preview", returnJSON(doc)
	preview := post(q)
	if preview.Digest == "" || preview.Summary.Matched != 1 {
		t.Fatal("bad preview")
	}
	q.Action = "save"
	send("local", "POST", returnJSON(q), http.StatusConflict)
	q.Reviewed = preview.Digest
	saved := post(q)
	if saved.Summary.SIMM.Success != 1 || saved.Summary.Peer.Success != 1 || saved.Revision != 3 {
		t.Fatal("bad save")
	}
	send("local", "POST", returnJSON(q), http.StatusConflict)
	q.Action, q.Evidence, q.Reviewed = "history", "", ""
	if post(q).Summary.Pairs[0].SIMM.Out.Loss.Contiguous != 2 {
		t.Fatal("lost the gap-free count")
	}
}
