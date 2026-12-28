package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type restFakeCall struct {
	Method string
	Path   string
	Body   map[string]any
}

type restFake struct {
	calls []restFakeCall
	plans []map[string]any
	rows  []map[string]any
	fail  map[string]int
}

func (f *restFake) Call(method, path string, body any) (int, map[string]any) {
	b := map[string]any{}
	if body != nil {
		data, _ := json.Marshal(body)
		_ = json.Unmarshal(data, &b)
	}
	f.calls = append(f.calls, restFakeCall{method, path, b})
	if code := f.fail[method+" "+path]; code != 0 {
		return code, map[string]any{"ok": false, "error": "refused by the application", "do": "do the thing"}
	}
	switch {
	case method == "GET" && path == "/api/plans":
		return 200, map[string]any{"ok": true, "plans": f.plans}
	case method == "GET" && path == "/api/servers":
		return 200, map[string]any{"ok": true, "rows": f.rows, "summary": map[string]any{"total": len(f.rows)}, "bulk": map[string]any{"running": false}}
	case method == "GET" && path == "/api/state":
		return 200, map[string]any{"ok": true, "appVersion": "9.9.9", "computerName": "ADMIN01"}
	}
	return 200, map[string]any{"ok": true}
}

func (f *restFake) last() restFakeCall { return f.calls[len(f.calls)-1] }

func restFakeEstate() *restFake {
	return &restFake{
		plans: []map[string]any{{"id": "p1", "name": "Wave one", "vms": []map[string]any{{"id": "vm-1", "name": "APP01"}, {"id": "vm-2", "name": "SQL01"}}}},
		rows: []map[string]any{
			{"key": "job:a1|j1", "kind": "job", "name": "FS01", "job": "j1", "state": "insync", "stateText": "In sync", "actions": []string{"sync", "pause", "test", "cutover"}},
			{"key": "plan:p1|vm-1", "kind": "plan", "name": "APP01", "plan": "p1", "state": "insync", "actions": []string{"sync"}},
		},
	}
}

func TestRestKeysAreShownOnceAndKeptOnlyAsHashes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Settings", "api.json")
	store := newRestStore(path)
	key, view, err := store.Create("Monitoring", restAccessRead)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(key, restKeyPrefix) || len(key) < 40 || !strings.HasPrefix(key, view.Prefix) {
		t.Fatalf("key %q, view %+v", key, view)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), key) {
		t.Fatal("the key itself was saved")
	}
	if access, name := store.Check(key); access != restAccessRead || name != "Monitoring" {
		t.Fatalf("check gave %q %q", access, name)
	}
	if access, _ := store.Check(key + "x"); access != "" {
		t.Fatal("a wrong key was accepted")
	}
	if access, _ := newRestStore(path).Check(key); access != restAccessRead {
		t.Fatal("the key did not survive a restart")
	}
	if _, _, err := store.Create("monitoring", restAccessManage); err == nil {
		t.Fatal("a second key of the same name was made")
	}
	if _, _, err := store.Create("bad;name", restAccessRead); err == nil {
		t.Fatal("a name with ; was accepted")
	}
	if _, _, err := store.Create("Ops", "admin"); err == nil {
		t.Fatal("an unknown access was accepted")
	}
	if err := store.Remove(view.ID); err != nil {
		t.Fatal(err)
	}
	if access, _ := store.Check(key); access != "" {
		t.Fatal("a removed key still works")
	}
	for _, v := range store.Views() {
		if v.ID == view.ID {
			t.Fatal("removed key still listed")
		}
	}
	if err := store.SetListener(true, 80, true); err == nil {
		t.Fatal("a port under 1024 was accepted")
	}
	if err := store.SetListener(false, 0, true); err != nil || store.Settings().Network || store.Settings().Port != restDefaultPort {
		t.Fatalf("network without listening: %+v %v", store.Settings(), err)
	}
}

func TestRestReadKeysCannotStartActions(t *testing.T) {
	f := restFakeEstate()
	a := restServe(f, "1", restAccessRead, "POST", restPrefix+"/plans/Wave one/sync", []byte(`{"vms":["APP01"]}`))
	if a.Status != 403 || len(f.calls) != 0 {
		t.Fatalf("read key started an action: %d %v", a.Status, f.calls)
	}
	if a := restServe(f, "1", restAccessRead, "GET", restPrefix+"/status", nil); a.Status != 200 {
		t.Fatalf("status: %+v", a)
	}
}

func TestRestPlanActionsGoThroughThePlansEndpoint(t *testing.T) {
	f := restFakeEstate()
	a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/plans/wave%20one/sync", []byte(`{"vms":["APP01","SQL01"]}`))
	if a.Status != 200 {
		t.Fatalf("sync: %+v", a.Body)
	}
	c := f.last()
	if c.Path != "/api/plans" || c.Body["action"] != "sync" || c.Body["id"] != "p1" {
		t.Fatalf("sync call %+v", c)
	}
	if ids, _ := c.Body["vmIds"].([]any); len(ids) != 2 || ids[0] != "vm-1" {
		t.Fatalf("ids %v", c.Body["vmIds"])
	}
	n := len(f.calls)
	if a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/plans/p1/cutover", []byte(`{"vms":["SQL01"]}`)); a.Status != 400 || len(f.calls) != n+1 {
		t.Fatalf("cutover without confirm: %d, calls %d", a.Status, len(f.calls)-n)
	}
	a = restServe(f, "1", restAccessManage, "POST", restPrefix+"/plans/p1/cutover", []byte(`{"vms":["SQL01"],"confirm":"Wave one","at":"2026-12-10T02:00:00Z"}`))
	if a.Status != 200 || f.last().Body["confirm"] != "Wave one" || f.last().Body["at"] != "2026-12-10T02:00:00Z" {
		t.Fatalf("cutover: %+v %+v", a.Body, f.last())
	}
	if a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/plans/p1/test", []byte(`{"vms":["APP01","SQL01"],"confirm":"Wave one"}`)); a.Status != 400 {
		t.Fatal("a test of two VMs was accepted")
	}
	if a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/plans/p1/endtest", []byte(`{"vms":["APP01"],"confirm":"Wave one"}`)); a.Status != 200 || f.last().Body["action"] != "endTest" {
		t.Fatalf("end test %+v", f.last())
	}
	if a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/plans/p1/sync", []byte(`{"vms":["NOPE"]}`)); a.Status != 404 {
		t.Fatal("an unknown VM was accepted")
	}
	if a := restServe(f, "1", restAccessManage, "GET", restPrefix+"/plans/nope", nil); a.Status != 404 {
		t.Fatal("an unknown plan answered")
	}
	f.fail = map[string]int{"POST /api/plans": 409}
	a = restServe(f, "1", restAccessManage, "POST", restPrefix+"/plans/p1/sync", []byte(`{"vms":["APP01"]}`))
	body, _ := a.Body.(map[string]any)
	if a.Status != 409 || body["error"] != "refused by the application" || body["do"] != "do the thing" {
		t.Fatalf("a refusal was not passed on: %d %+v", a.Status, body)
	}
}

func TestRestJobActionsUseAllJobsAndServers(t *testing.T) {
	f := restFakeEstate()
	if a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/jobs/FS01/failover", []byte(`{}`)); a.Status != 400 {
		t.Fatal("failover without confirm was accepted")
	}
	a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/jobs/fs01/failover", []byte(`{"confirm":"FS01"}`))
	if a.Status != 202 {
		t.Fatalf("failover: %+v", a.Body)
	}
	c := f.last()
	if c.Path != "/api/servers" || c.Body["action"] != "test" || c.Body["confirm"] != "1" {
		t.Fatalf("failover call %+v", c)
	}
	if a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/jobs/FS01/resume", nil); a.Status != 409 {
		t.Fatalf("an action the job does not offer: %d", a.Status)
	}
	a = restServe(f, "1", restAccessRead, "GET", restPrefix+"/jobs", nil)
	body, _ := a.Body.(map[string]any)
	if jobs, _ := body["jobs"].([]restServerView); len(jobs) != 1 || jobs[0].Name != "FS01" {
		t.Fatalf("jobs %+v", body["jobs"])
	}
}

func TestRestServerActionsAndRoutes(t *testing.T) {
	f := restFakeEstate()
	if a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/servers/actions", []byte(`{"action":"delete","keys":["x"]}`)); a.Status != 400 {
		t.Fatal("an unknown bulk action was accepted")
	}
	a := restServe(f, "1", restAccessManage, "POST", restPrefix+"/servers/actions", []byte(`{"action":"cutover","keys":["job:a1|j1"],"confirm":"1"}`))
	if a.Status != 202 || f.last().Body["confirm"] != "1" {
		t.Fatalf("bulk: %+v", a.Body)
	}
	if a := restServe(f, "1", restAccessRead, "GET", restPrefix+"/nothing", nil); a.Status != 404 {
		t.Fatal("an unknown route answered")
	}
	if a := restServe(f, "1", restAccessRead, "DELETE", restPrefix+"/plans", nil); a.Status != 405 {
		t.Fatal("DELETE answered")
	}
	doc := restOpenAPI("1.2.3")
	data, _ := json.Marshal(doc)
	for _, want := range []string{`"openapi":"3.0.3"`, "/api/v1/plans/{plan}/{action}", "1.2.3"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("OpenAPI lacks %s", want)
		}
	}
	if strings.Contains(string(data), "SIMM") {
		t.Fatal("the OpenAPI document names the acronym")
	}
}

// TestMigrationManagerModuleStartsNothingEndpointProtectionFlags keeps the
// module to Invoke-RestMethod: no compiled code, shells, new processes,
// encoded commands or a weakened execution policy.
func TestMigrationManagerModuleStartsNothingEndpointProtectionFlags(t *testing.T) {
	data, err := os.ReadFile("MigrationManager.psm1")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(string(data))
	for _, bad := range []string{"add-type", "start-process", "cmd.exe", "cscript", "wscript", "-encodedcommand", "bypass", "invoke-expression", "iex ", "new-pssession", "invoke-command", "downloadstring", "credssp"} {
		if strings.Contains(text, bad) {
			t.Errorf("the module uses %q", bad)
		}
	}
	manifest, err := os.ReadFile("MigrationManager.psd1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), "PowerShellVersion = '3.0'") {
		t.Error("the module must load in Windows PowerShell 3.0 (Windows Server 2012)")
	}
}
