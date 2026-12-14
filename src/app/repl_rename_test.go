package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCutoverPlanServerName(t *testing.T) {
	for name, tc := range map[string]struct {
		plan cutoverPlan
		ok   bool
		want string
	}{
		"keep by default": {cutoverPlan{Network: "keep", Storage: "skip"}, true, ""},
		"source clears":   {cutoverPlan{Network: "keep", Storage: "skip", Name: "source", NewName: "X"}, true, ""},
		"target":          {cutoverPlan{Network: "keep", Storage: "skip", Name: "target", NewName: " reh-tgt "}, true, "REH-TGT"},
		"new":             {cutoverPlan{Network: "keep", Storage: "skip", Name: "new", NewName: "APP-02"}, true, "APP-02"},
		"too long":        {cutoverPlan{Network: "keep", Storage: "skip", Name: "new", NewName: "ABCDEFGHIJKLMNOP"}, false, ""},
		"digits":          {cutoverPlan{Network: "keep", Storage: "skip", Name: "new", NewName: "12345"}, false, ""},
		"dot":             {cutoverPlan{Network: "keep", Storage: "skip", Name: "new", NewName: "APP.02"}, false, ""},
		"hyphen end":      {cutoverPlan{Network: "keep", Storage: "skip", Name: "new", NewName: "APP-"}, false, ""},
		"empty":           {cutoverPlan{Network: "keep", Storage: "skip", Name: "new"}, false, ""},
		"unknown":         {cutoverPlan{Network: "keep", Storage: "skip", Name: "other", NewName: "A"}, false, ""},
	} {
		p := tc.plan
		err := p.validate(jdSettings{})
		if (err == nil) != tc.ok {
			t.Errorf("%s: err %v", name, err)
			continue
		}
		if tc.ok && p.renameTo() != tc.want {
			t.Errorf("%s: renames to %q, want %q", name, p.renameTo(), tc.want)
		}
	}
	var none *cutoverPlan
	if none.renameTo() != "" {
		t.Fatal("no plan renames")
	}
}

func TestAfterCutoverNameFollowsThePlannedRename(t *testing.T) {
	base := acFacts{Answered: true, Expected: "REH-SRC", Rename: "APP-02"}
	f := base
	f.Computer = "REH-SRC"
	c := acFind(acEvaluate(f, nil), "name")
	if c.Result != "warn" || c.Fix != "rename" || !strings.Contains(c.Evidence, "APP-02") {
		t.Fatalf("not renamed yet: %+v", c)
	}
	f.Computer = "app-02.example.com"
	f.LookedUp = "APP-02"
	f.Resolved, f.AgentIPs = []string{"10.0.0.5"}, []string{"10.0.0.5"}
	checks := acEvaluate(f, nil)
	if c := acFind(checks, "name"); c.Result != "pass" || c.Fix != "" {
		t.Fatalf("renamed: %+v", c)
	}
	if c := acFind(checks, "dns"); c.Result != "pass" || !strings.Contains(c.Evidence, "APP-02 resolves") {
		t.Fatalf("dns looks up the new name: %+v", c)
	}
	f.Computer = "OTHER"
	if c := acFind(acEvaluate(f, nil), "name"); c.Result != "fail" {
		t.Fatalf("another computer: %+v", c)
	}
	plain := acFacts{Answered: true, Expected: "REH-SRC", Computer: "REH-SRC"}
	if c := acFind(acEvaluate(plain, nil), "name"); c.Result != "pass" || c.Fix != "" {
		t.Fatalf("keeping the name: %+v", c)
	}
}

// The agent renames only inside a moved server, so a console mistake can
// never rename the old server.
func TestAgentRenamesOnlyAMovedServer(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	var got []replRenameRequest
	old := replAgentRenameFn
	replAgentRenameFn = func(r replRenameRequest) error { got = append(got, r); return nil }
	defer func() { replAgentRenameFn = old }()
	call := func(a *replAgent, body string) *httptest.ResponseRecorder {
		s := &replAgentServer{agent: a}
		w := httptest.NewRecorder()
		s.serveAgentRename(w, httptest.NewRequest(http.MethodPost, "/rename", strings.NewReader(body)))
		return w
	}
	if w := call(agent, `{"name":"APP-02"}`); w.Code != http.StatusConflict || len(got) != 0 {
		t.Fatalf("old server renamed: %d %s", w.Code, w.Body.String())
	}
	if err := os.WriteFile(filepath.Join(agent.dir, "moved-server.json"), []byte(`{"jobs":["`+view.Spec.ID+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	moved, err := newReplAgent(agent.dir, platform)
	if err != nil {
		t.Fatal(err)
	}
	if w := call(moved, `{"name":"bad.name"}`); w.Code != http.StatusBadRequest || len(got) != 0 {
		t.Fatalf("bad name: %d", w.Code)
	}
	if w := call(moved, `{"name":"app-02","user":"EXAMPLE\\admin","password":"pw"}`); w.Code != http.StatusOK || len(got) != 1 || got[0].Name != "APP-02" || got[0].User != `EXAMPLE\admin` {
		t.Fatalf("moved server: %d %s %+v", w.Code, w.Body.String(), got)
	}
	replAgentRenameFn = nil
	if w := call(moved, `{"name":"APP-02"}`); w.Code != http.StatusNotFound {
		t.Fatalf("an agent that cannot rename answers not found: %d", w.Code)
	}
}
