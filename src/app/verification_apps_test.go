package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type vrWebFixture struct {
	body  string
	code  int
	calls int
}

func (f *vrWebFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls++
	if r.URL.Host != "app.example.com" || r.URL.Path != "/health" {
		return nil, errors.New("unexpected host or path")
	}
	h := http.Header{}
	if f.code == 302 {
		h.Add("Location", "https://other.example.com")
	}
	return &http.Response{Request: r, StatusCode: f.code, Header: h, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

func TestVerificationApplicationWrongPageRetestAndScope(t *testing.T) {
	store, in, _ := vrFixture(t)
	v := &in.Verification
	checks := []vrApp{{Kind: "service", Target: "w3svc"}, {Kind: "https", Target: "/health", Expected: "Ready for orders"}}
	if err := store.vrChange(in.Agent, in.View.Spec.ID, nil, func(v *vrRecord) error { return v.saveApps(checks, 45) }); err != nil {
		t.Fatal(err)
	}
	*v, _ = store.verification(in.Agent, in.View.Spec.ID)
	rev := rdyRevision(in)
	f := &vrWebFixture{code: 200, body: "Sign in"}
	ctx := context.Background()
	read := func(ctx context.Context, a vrApp) (string, string, string) {
		if a.Kind == "service" {
			state, note := vrAppService(map[string]string{"w3svc": "Running"}, "", a.Target)
			return state, note, "Paired agent"
		}
		state, note := vrWebPage(ctx, &http.Client{Transport: f}, "app.example.com", a)
		return state, note, "Web check"
	}
	run := func(index int) {
		t.Helper()
		rows, err := vrAppRun(ctx, in, "APP", "source", index, nil, read, func() time.Time { return in.Now })
		if err != nil {
			t.Fatal(err)
		}
		v.AppResults = append(v.AppResults, rows...)
	}
	check := func(status string) {
		t.Helper()
		if got := rdyFind(t, rdyEvaluate(in), "application"); got.Status != status {
			t.Fatalf("wanted %s, got %+v", status, got)
		}
	}
	run(-1)
	check(rdyFail)
	if v.AppResults[0].Status != rdyPass || v.AppResults[1].Status != rdyFail || strings.Contains(v.AppResults[1].Note, f.body) {
		t.Fatal(v.AppResults)
	}
	if _, err := vrAppRun(ctx, in, "APP", "source", 1, &vrObservation{Status: rdyPass}, nil, time.Now); err == nil {
		t.Fatal("manual override of real check")
	}
	obs, _ := vrObserved("Avery", rdyPass, "Orders visible", in.Now)
	isolated, err := vrAppRun(ctx, in, "TEST", "rehearsal", 1, obs, nil, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	v.AppResults = append(v.AppResults, isolated...)
	check(rdyFail)
	in.Now = in.Now.Add(time.Minute)
	f.body = "Ready for orders"
	run(1)
	check(rdyPass)
	if len(v.AppResults) != 4 || v.AppResults[3].Origin != "Web check" || !v.AppResults[3].At.Equal(in.Now) {
		t.Fatal(v.AppResults)
	}
	if rdyRevision(in) != rev {
		t.Fatal("a retest changed the settings")
	}
	f.code = 302
	run(1)
	check(rdyFail)
	if f.calls != 3 {
		t.Fatal("followed a redirect")
	}
	f.code = 200
	run(1)
	check(rdyPass)
	in.Now = in.Now.Add(24 * time.Hour)
	check(rdyStale)
	in.View.Status.State = replStateCutDone
	in.View.Status.CutoverAt = in.Now
	check(rdyUnknown)
	after, err := vrAppRun(ctx, in, "APP", "moved", -1, nil, read, func() time.Time { return in.Now })
	if err != nil {
		t.Fatal(err)
	}
	v.AppResults = append(v.AppResults, after...)
	check(rdyPass)
	in.View.Status.CutoverAt = in.Now.Add(time.Hour)
	check(rdyUnknown)
	if err := v.saveApps([]vrApp{{Kind: "workflow", Target: "Payroll", Expected: "Check prints"}}, 45); err != nil {
		t.Fatal(err)
	}
	if err := v.saveApps(checks, 45); err != nil || rdyRevision(in) == rev {
		t.Fatal("restoring the old plan revived previous results", err)
	}
}

func TestVerificationRejectsUnsafeOrAmbiguousChecks(t *testing.T) {
	for _, c := range []vrApp{
		{"run", "cmd", ""}, {"https", "https://elsewhere.example", "abc"}, {"http", "//elsewhere.example", "x"},
		{"https", "/status?key=value", "x"}, {"http", "/x", ""}, {"http", "/../a", "x"}, {"service", "A,B", ""}, {"workflow", "submit", ""},
		{"share", `..\a`, ""}, {"share", `c$\x`, ""}, {"share", `Documents\..\x`, ""}, {"share", `Documents\COM1`, ""},
		{"share", `Documents\file:alternate`, ""}, {"share", `\\elsewhere\doc\file`, ""}, {"sql", "Accounts", "Host;Other"},
	} {
		if err := vrAppsValidate([]vrApp{c}); err == nil {
			t.Fatal(c)
		}
	}
	if vrAppHost("app.example.com:44390") != "app.example.com" || vrAppHost("host\\share") != "" || vrAppHost("host;bad") != "" {
		t.Fatal("bad endpoint")
	}
	_, in, _ := vrFixture(t)
	h := replAgentHello{Computer: "APP"}
	if vrAppRole(in, h, "source") != nil || vrAppRole(in, h, "moved") == nil {
		t.Fatal("source identity")
	}
	in.View.Spec.FilesOnly = true
	in.View.Status.State = replStateCutDone
	in.View.Status.CutoverAt = in.Now
	if vrAppRole(in, h, "moved") == nil || vrAppRole(in, h, "source") == nil {
		t.Fatal("source marked cut over is not a destination")
	}
	h.MovedFor = []string{"other"}
	if vrAppRole(in, h, "moved") == nil {
		t.Fatal("wrong job")
	}
	h.MovedFor = []string{in.View.Spec.ID}
	if vrAppRole(in, h, "moved") != nil {
		t.Fatal("owned cutover")
	}
	in.View.Status.RestoringServices = true
	if vrAppRole(in, h, "moved") == nil {
		t.Fatal("restore in progress")
	}
}

func TestVerificationAppUnknownAndWorkflow(t *testing.T) {
	_, in, _ := vrFixture(t)
	if err := in.Verification.saveApps([]vrApp{{"sql", "Accounts", "FINANCE"}, {"share", "Docs/readme.txt", "Welcome"}, {"workflow", "Print invoice", "PDF opens"}}, 15); err != nil {
		t.Fatal(err)
	}
	if in.Verification.Apps[1].Target != `Docs\readme.txt` {
		t.Fatal("relative file")
	}
	obs, _ := vrObserved("Alex", "pass", "PDF validated", in.Now)
	rows, err := vrAppRun(context.Background(), in, "APP", "source", 2, obs, nil, time.Now)
	if err != nil || len(rows) != 1 || rows[0].Owner != "Alex" || rows[0].Origin != "Application owner" {
		t.Fatal(rows, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rows, err = vrAppRun(ctx, in, "APP", "source", -1, nil, func(context.Context, vrApp) (string, string, string) { return "pass", "ok", "fixture" }, time.Now)
	if err != nil || len(rows) != 2 || rows[0].Status != rdyUnknown || rows[1].Status != rdyUnknown {
		t.Fatal(rows, err)
	}
}
