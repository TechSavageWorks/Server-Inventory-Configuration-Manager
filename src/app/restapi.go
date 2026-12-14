package main

// restapi.go is the versioned REST API (rule 227): the routes, the API keys
// and the answers. Every route asks the application's own endpoints
// (/api/plans, /api/servers, /api/state) through restCaller, so every check,
// refusal and confirmation the window has applies unchanged. Nothing here
// changes a VM, a plan or a job by itself.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	restPrefix       = "/api/v1"
	restAPIVersion   = 1
	restAccessRead   = "read"
	restAccessManage = "operate"
	// restDefaultPort is the fixed port of the optional HTTPS listener.
	restDefaultPort = 47443
	restMaxKeys     = 50
	restKeyPrefix   = "mm_"
	// restFirewallRule is the one firewall rule the API adds, for its own
	// port, when it listens on the network; removed when that is turned off.
	restFirewallRule = "Server Inventory and Migration Manager REST API"
)

var restKeyNamePattern = regexp.MustCompile(`^[\p{L}\p{N} ._()@-]{1,64}$`)

// restKey is one API key. Only its SHA-256 is kept; the key itself is shown
// once when it is made.
type restKey struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Access   string    `json:"access"`
	Prefix   string    `json:"prefix"`
	Hash     string    `json:"hash"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"lastUsed,omitempty"`
}

// restSettings are kept in Settings\api.json (a separate file, so rollback
// versions never rewrite settings.json).
type restSettings struct {
	// Listen turns on the fixed-port HTTPS listener; Network lets other
	// computers reach it (else it answers on this computer only).
	Listen  bool      `json:"listen"`
	Port    int       `json:"port"`
	Network bool      `json:"network"`
	Keys    []restKey `json:"keys"`
}

// restKeyView is a key as the page and /api/rest list it: never its hash.
type restKeyView struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Access   string    `json:"access"`
	Prefix   string    `json:"prefix"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"lastUsed,omitempty"`
}

type restStore struct {
	mu       sync.Mutex
	path     string
	settings restSettings
	saved    time.Time
}

func newRestStore(path string) *restStore {
	s := &restStore{path: path, settings: restSettings{Port: restDefaultPort, Keys: []restKey{}}}
	if data, err := os.ReadFile(path); err == nil {
		var loaded restSettings
		if json.Unmarshal(data, &loaded) == nil {
			if loaded.Port < 1 || loaded.Port > 65535 {
				loaded.Port = restDefaultPort
			}
			if loaded.Keys == nil {
				loaded.Keys = []restKey{}
			}
			s.settings = loaded
		}
	}
	return s
}

func (s *restStore) saveLocked() error {
	data, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	temporary := s.path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	s.saved = time.Now()
	return os.Rename(temporary, s.path)
}

func (s *restStore) Settings() restSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.settings
	out.Keys = append([]restKey{}, s.settings.Keys...)
	return out
}

func (s *restStore) Views() []restKeyView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []restKeyView{}
	for _, k := range s.settings.Keys {
		out = append(out, restKeyView{ID: k.ID, Name: k.Name, Access: k.Access, Prefix: k.Prefix, Created: k.Created, LastUsed: k.LastUsed})
	}
	return out
}

// SetListener changes the listener settings only.
func (s *restStore) SetListener(listen bool, port int, network bool) error {
	if port == 0 {
		port = restDefaultPort
	}
	if port < 1024 || port > 65535 {
		return errors.New("choose a port from 1024 to 65535")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.Listen, s.settings.Port, s.settings.Network = listen, port, network && listen
	return s.saveLocked()
}

func restHashKey(key string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(key)))
	return hex.EncodeToString(sum[:])
}

// Create makes a key and returns it; it is never shown again.
func (s *restStore) Create(name, access string) (string, restKeyView, error) {
	name = strings.TrimSpace(name)
	if !restKeyNamePattern.MatchString(name) {
		return "", restKeyView{}, errors.New("name the key with up to 64 letters, digits, spaces, dots, dashes or brackets, for example \"Monitoring\"")
	}
	if access != restAccessRead && access != restAccessManage {
		return "", restKeyView{}, errors.New("choose Read only or Read and run actions")
	}
	random := make([]byte, 24)
	if _, err := rand.Read(random); err != nil {
		return "", restKeyView{}, err
	}
	key := restKeyPrefix + hex.EncodeToString(random)
	id := hex.EncodeToString(random[:6])
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.settings.Keys) >= restMaxKeys {
		return "", restKeyView{}, fmt.Errorf("remove a key first: at most %d keys are kept", restMaxKeys)
	}
	for _, k := range s.settings.Keys {
		if strings.EqualFold(k.Name, name) {
			return "", restKeyView{}, errors.New("a key named " + name + " already exists")
		}
	}
	k := restKey{ID: id, Name: name, Access: access, Prefix: key[:len(restKeyPrefix)+6], Hash: restHashKey(key), Created: time.Now().UTC()}
	s.settings.Keys = append(s.settings.Keys, k)
	if err := s.saveLocked(); err != nil {
		s.settings.Keys = s.settings.Keys[:len(s.settings.Keys)-1]
		return "", restKeyView{}, err
	}
	return key, restKeyView{ID: k.ID, Name: k.Name, Access: k.Access, Prefix: k.Prefix, Created: k.Created}, nil
}

func (s *restStore) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, k := range s.settings.Keys {
		if k.ID == id {
			s.settings.Keys = append(s.settings.Keys[:i], s.settings.Keys[i+1:]...)
			return s.saveLocked()
		}
	}
	return errors.New("that key is not in the list")
}

// Check returns the access of the key presented, "" when it is not a key
// this application made. Last used is written at most once a minute.
func (s *restStore) Check(key string) (string, string) {
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, restKeyPrefix) || len(key) > 200 {
		return "", ""
	}
	hash := restHashKey(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.settings.Keys {
		k := &s.settings.Keys[i]
		if subtle.ConstantTimeCompare([]byte(k.Hash), []byte(hash)) == 1 {
			now := time.Now().UTC()
			if now.Sub(k.LastUsed) > time.Minute {
				k.LastUsed = now
				if now.Sub(s.saved) > time.Minute {
					_ = s.saveLocked()
				}
			}
			return k.Access, k.Name
		}
	}
	return "", ""
}

// restKeyFrom reads the key from Authorization: Bearer or X-Api-Key.
func restKeyFrom(request *http.Request) string {
	if v := strings.TrimSpace(request.Header.Get("X-Api-Key")); v != "" {
		return v
	}
	auth := strings.TrimSpace(request.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

// restCaller asks one of the application's own endpoints.
type restCaller interface {
	Call(method, path string, body any) (int, map[string]any)
}

// restAnswer is what a route returns.
type restAnswer struct {
	Status int
	Body   any
}

func restError(status int, message string) restAnswer {
	return restAnswer{Status: status, Body: map[string]any{"ok": false, "error": message}}
}

// restPass turns an endpoint's own refusal into the API's answer, keeping
// its plain message and what to do.
func restPass(status int, answer map[string]any) (restAnswer, bool) {
	if ok, _ := answer["ok"].(bool); ok && status < 400 {
		return restAnswer{}, false
	}
	if status < 400 {
		status = http.StatusBadRequest
	}
	out := map[string]any{"ok": false}
	for _, k := range []string{"error", "say", "do", "details"} {
		if v, ok := answer[k]; ok {
			out[k] = v
		}
	}
	if out["error"] == nil {
		out["error"] = fmt.Sprintf("the application answered HTTP %d", status)
	}
	return restAnswer{Status: status, Body: out}, true
}

// restServerView is one row of All jobs and servers as the API shows it.
type restServerView struct {
	Key        string    `json:"key"`
	Kind       string    `json:"kind"`
	Method     string    `json:"method"`
	Name       string    `json:"name"`
	State      string    `json:"state"`
	StateText  string    `json:"stateText"`
	Reason     string    `json:"reason,omitempty"`
	Percent    int       `json:"percent"`
	Plan       string    `json:"plan,omitempty"`
	PlanName   string    `json:"planName,omitempty"`
	Agent      string    `json:"agent,omitempty"`
	Job        string    `json:"job,omitempty"`
	Customer   string    `json:"customer,omitempty"`
	Wave       int       `json:"wave"`
	LastSync   time.Time `json:"lastSync,omitempty"`
	NextSync   time.Time `json:"nextSync,omitempty"`
	CutoverAt  time.Time `json:"cutoverAt,omitempty"`
	CutOver    time.Time `json:"cutOver,omitempty"`
	LagSeconds int64     `json:"lagSeconds"`
	Actions    []string  `json:"actions"`
}

func restRows(answer map[string]any) []restServerView {
	data, _ := json.Marshal(answer["rows"])
	rows := []restServerView{}
	_ = json.Unmarshal(data, &rows)
	for i := range rows {
		if rows[i].Actions == nil {
			rows[i].Actions = []string{}
		}
	}
	return rows
}

// restJobActions maps the API's job actions to All jobs and servers' bulk
// actions; failover and endfailover are its test and end test.
var restJobActions = map[string]string{
	"sync": asActSync, "pause": asActPause, "resume": asActResume,
	"failover": asActTest, "endfailover": asActEndTest, "cutover": asActCutover, "cancelcutover": asActCancelCut,
}

// restPlanActions maps the API's plan actions to /api/plans actions.
var restPlanActions = map[string]string{
	"sync": "sync", "test": "test", "endtest": "endTest", "verify": "verify", "cutover": "cutover",
	"pause": "pause", "resume": "resume", "pausevms": "pauseVMs", "resumevms": "resumeVMs",
}

// restConfirmed lists the actions that need confirm, as the window asks.
var restConfirmed = map[string]bool{"test": true, "endtest": true, "cutover": true, "failover": true, "endfailover": true}

type restActionBody struct {
	VMs     []string `json:"vms"`
	Confirm string   `json:"confirm"`
	At      string   `json:"at"`
	Keys    []string `json:"keys"`
	Action  string   `json:"action"`
	Wave    int      `json:"wave"`
	Stagger int      `json:"staggerMinutes"`
}

func restSplit(path string) []string {
	path = strings.TrimPrefix(path, restPrefix)
	parts := []string{}
	for _, p := range strings.Split(path, "/") {
		if p == "" {
			continue
		}
		if u, err := url.PathUnescape(p); err == nil {
			p = u
		}
		parts = append(parts, p)
	}
	return parts
}

// restServe answers one API request. access is the caller's access (read or
// operate); the app's own tokens count as operate.
func restServe(c restCaller, version, access, method, path string, body []byte) restAnswer {
	parts := restSplit(path)
	if method != http.MethodGet && method != http.MethodPost {
		return restError(http.StatusMethodNotAllowed, "use GET or POST")
	}
	if method == http.MethodPost && access != restAccessManage {
		return restError(http.StatusForbidden, "this API key is read only: make a key with Read and run actions to start actions")
	}
	var input restActionBody
	if method == http.MethodPost && len(body) > 0 {
		if err := json.Unmarshal(body, &input); err != nil {
			return restError(http.StatusBadRequest, "the request body is not valid JSON: "+err.Error())
		}
	}
	if len(parts) == 0 {
		if method != http.MethodGet {
			return restError(http.StatusMethodNotAllowed, "use GET")
		}
		return restAnswer{Status: 200, Body: map[string]any{"ok": true, "api": restAPIVersion, "access": access, "routes": restRouteList()}}
	}
	switch parts[0] {
	case "openapi.json":
		return restAnswer{Status: 200, Body: restOpenAPI(version)}
	case "status":
		return restStatus(c, method)
	case "servers":
		return restServers(c, method, parts[1:], input)
	case "plans":
		return restPlans(c, method, parts[1:], input)
	case "jobs":
		return restJobs(c, method, parts[1:], input)
	}
	return restError(http.StatusNotFound, "no such route: see "+restPrefix+" for the list")
}

func restStatus(c restCaller, method string) restAnswer {
	if method != http.MethodGet {
		return restError(http.StatusMethodNotAllowed, "use GET")
	}
	status, servers := c.Call("GET", "/api/servers", nil)
	if fail, bad := restPass(status, servers); bad {
		return fail
	}
	out := map[string]any{"ok": true, "summary": servers["summary"], "bulk": servers["bulk"]}
	if st, state := c.Call("GET", "/api/state", nil); st < 400 {
		out["appVersion"] = state["appVersion"]
		out["computer"] = state["computerName"]
	}
	if st, plans := c.Call("GET", "/api/plans", nil); st < 400 {
		list := []map[string]any{}
		if raw, ok := plans["plans"].([]any); ok {
			for _, p := range raw {
				if m, ok := p.(map[string]any); ok {
					list = append(list, map[string]any{"id": m["id"], "name": m["name"], "paused": m["paused"], "summary": m["summary"]})
				}
			}
		}
		out["plans"] = list
	}
	return restAnswer{Status: 200, Body: out}
}

func restServers(c restCaller, method string, rest []string, input restActionBody) restAnswer {
	if len(rest) == 0 {
		if method != http.MethodGet {
			return restError(http.StatusMethodNotAllowed, "use GET, or POST to "+restPrefix+"/servers/actions")
		}
		status, answer := c.Call("GET", "/api/servers", nil)
		if fail, bad := restPass(status, answer); bad {
			return fail
		}
		return restAnswer{Status: 200, Body: map[string]any{"ok": true, "servers": restRows(answer), "summary": answer["summary"]}}
	}
	if rest[0] != "actions" || len(rest) > 1 {
		return restError(http.StatusNotFound, "no such route under servers")
	}
	if method == http.MethodGet {
		status, answer := c.Call("GET", "/api/servers", nil)
		if fail, bad := restPass(status, answer); bad {
			return fail
		}
		return restAnswer{Status: 200, Body: map[string]any{"ok": true, "bulk": answer["bulk"]}}
	}
	action := strings.ToLower(strings.TrimSpace(input.Action))
	switch action {
	case asActSync, asActPause, asActResume, asActTest, asActEndTest, asActWave, asActCutover, asActCancelCut:
	default:
		return restError(http.StatusBadRequest, "action is one of sync, pause, resume, test, endtest, wave, cutover or cancelcutover")
	}
	if len(input.Keys) == 0 {
		return restError(http.StatusBadRequest, "keys lists the servers to act on (the key of each row of "+restPrefix+"/servers)")
	}
	body := map[string]any{"action": action, "keys": input.Keys, "confirm": input.Confirm, "wave": input.Wave, "staggerMinutes": input.Stagger}
	if at := strings.TrimSpace(input.At); at != "" {
		if _, err := time.Parse(time.RFC3339, at); err != nil {
			return restError(http.StatusBadRequest, "at takes a time such as 2026-12-01T22:00:00Z")
		}
		body["at"] = at
	}
	status, answer := c.Call("POST", "/api/servers", body)
	if fail, bad := restPass(status, answer); bad {
		return fail
	}
	return restAnswer{Status: http.StatusAccepted, Body: map[string]any{"ok": true, "started": action, "keys": input.Keys, "status": restPrefix + "/servers/actions"}}
}

func restPlanList(c restCaller) ([]cliPlanView, *restAnswer) {
	status, answer := c.Call("GET", "/api/plans", nil)
	if fail, bad := restPass(status, answer); bad {
		return nil, &fail
	}
	data, _ := json.Marshal(answer["plans"])
	plans := []cliPlanView{}
	if err := json.Unmarshal(data, &plans); err != nil {
		fail := restError(http.StatusInternalServerError, "the plans could not be read: "+err.Error())
		return nil, &fail
	}
	for i := range plans {
		if plans[i].VMs == nil {
			plans[i].VMs = []cliVMView{}
		}
	}
	sort.SliceStable(plans, func(i, j int) bool { return strings.ToLower(plans[i].Name) < strings.ToLower(plans[j].Name) })
	return plans, nil
}

func restPlans(c restCaller, method string, rest []string, input restActionBody) restAnswer {
	plans, fail := restPlanList(c)
	if fail != nil {
		return *fail
	}
	if len(rest) == 0 {
		if method != http.MethodGet {
			return restError(http.StatusMethodNotAllowed, "use GET")
		}
		return restAnswer{Status: 200, Body: map[string]any{"ok": true, "plans": plans}}
	}
	plan, ok := cliFindPlan(plans, rest[0])
	if !ok {
		return restError(http.StatusNotFound, "no migration plan is named "+rest[0])
	}
	if len(rest) == 1 {
		if method != http.MethodGet {
			return restError(http.StatusMethodNotAllowed, "use GET, or POST to "+restPrefix+"/plans/<plan>/<action>")
		}
		return restAnswer{Status: 200, Body: map[string]any{"ok": true, "plan": plan}}
	}
	if len(rest) > 2 || method != http.MethodPost {
		return restError(http.StatusMethodNotAllowed, "POST to "+restPrefix+"/plans/<plan>/<action>")
	}
	verb := strings.ToLower(rest[1])
	action, known := restPlanActions[verb]
	if !known {
		return restError(http.StatusNotFound, "a plan's actions are sync, test, endtest, verify, cutover, pause, resume, pausevms and resumevms")
	}
	ids, err := cliFindVMs(plan, strings.Join(input.VMs, ","))
	if err != nil {
		return restError(http.StatusNotFound, err.Error())
	}
	switch verb {
	case "test", "endtest", "verify":
		if len(ids) != 1 {
			return restError(http.StatusBadRequest, "vms names one VM for "+verb)
		}
	case "cutover", "pausevms", "resumevms":
		if len(ids) == 0 {
			return restError(http.StatusBadRequest, "vms names the VMs to "+verb)
		}
	}
	if restConfirmed[verb] && !strings.EqualFold(strings.TrimSpace(input.Confirm), plan.Name) {
		return restError(http.StatusBadRequest, "confirm with the plan's name ("+plan.Name+") to "+map[string]string{"test": "start a test cutover", "endtest": "end the test cutover", "cutover": "cut over: each chosen VM's guest is shut down, its last changes are copied and the Hyper-V VM is created"}[verb])
	}
	body := map[string]any{"id": plan.ID, "action": action, "vmIds": ids}
	if verb == "cutover" {
		body["confirm"] = plan.Name
	} else if verb == "pause" && strings.TrimSpace(input.Confirm) != "" {
		// Pausing a plan that holds scheduled cutovers needs its name, as in the window.
		body["confirm"] = strings.TrimSpace(input.Confirm)
	}
	if verb == "cutover" {
		if at := strings.TrimSpace(input.At); at != "" {
			if _, err := time.Parse(time.RFC3339, at); err != nil {
				return restError(http.StatusBadRequest, "at takes a time such as 2026-12-01T22:00:00Z")
			}
			body["at"] = at
		}
	}
	status, answer := c.Call("POST", "/api/plans", body)
	if fail, bad := restPass(status, answer); bad {
		return fail
	}
	out := map[string]any{"ok": true, "plan": plan.Name, "action": verb, "vms": cliNames(plan, ids)}
	for _, k := range []string{"sync", "changed"} {
		if v, ok := answer[k]; ok {
			out[k] = v
		}
	}
	return restAnswer{Status: 200, Body: out}
}

func restJobs(c restCaller, method string, rest []string, input restActionBody) restAnswer {
	status, answer := c.Call("GET", "/api/servers", nil)
	if fail, bad := restPass(status, answer); bad {
		return fail
	}
	jobs := []restServerView{}
	for _, r := range restRows(answer) {
		if r.Kind == asKindJob {
			jobs = append(jobs, r)
		}
	}
	if len(rest) == 0 {
		if method != http.MethodGet {
			return restError(http.StatusMethodNotAllowed, "use GET")
		}
		return restAnswer{Status: 200, Body: map[string]any{"ok": true, "jobs": jobs}}
	}
	var job *restServerView
	for i := range jobs {
		j := &jobs[i]
		if j.Key == rest[0] || strings.EqualFold(j.Name, rest[0]) || strings.EqualFold(j.Job, rest[0]) {
			if job != nil {
				return restError(http.StatusConflict, "more than one job answers to "+rest[0]+": use its key")
			}
			job = j
		}
	}
	if job == nil {
		return restError(http.StatusNotFound, "no replication job is named "+rest[0])
	}
	if len(rest) == 1 {
		if method != http.MethodGet {
			return restError(http.StatusMethodNotAllowed, "use GET, or POST to "+restPrefix+"/jobs/<job>/<action>")
		}
		return restAnswer{Status: 200, Body: map[string]any{"ok": true, "job": job}}
	}
	if len(rest) > 2 || method != http.MethodPost {
		return restError(http.StatusMethodNotAllowed, "POST to "+restPrefix+"/jobs/<job>/<action>")
	}
	verb := strings.ToLower(rest[1])
	action, known := restJobActions[verb]
	if !known {
		return restError(http.StatusNotFound, "a job's actions are sync, pause, resume, failover, endfailover, cutover and cancelcutover")
	}
	if restConfirmed[verb] && !strings.EqualFold(strings.TrimSpace(input.Confirm), job.Name) {
		return restError(http.StatusBadRequest, "confirm with the server's name ("+job.Name+") to "+map[string]string{"failover": "start a test failover", "endfailover": "end the test failover", "cutover": "cut over: the job's last changes are copied and the server is switched over"}[verb])
	}
	allowed := false
	for _, a := range job.Actions {
		if a == action {
			allowed = true
		}
	}
	if !allowed {
		return restError(http.StatusConflict, job.Name+" cannot "+verb+" now: it is "+strings.ToLower(job.StateText))
	}
	body := map[string]any{"action": action, "keys": []string{job.Key}}
	if restConfirmed[verb] {
		body["confirm"] = "1"
	}
	if verb == "cutover" {
		if at := strings.TrimSpace(input.At); at != "" {
			if _, err := time.Parse(time.RFC3339, at); err != nil {
				return restError(http.StatusBadRequest, "at takes a time such as 2026-12-01T22:00:00Z")
			}
			body["at"] = at
		}
	}
	status, answer = c.Call("POST", "/api/servers", body)
	if fail, bad := restPass(status, answer); bad {
		return fail
	}
	return restAnswer{Status: http.StatusAccepted, Body: map[string]any{"ok": true, "job": job.Name, "started": verb, "status": restPrefix + "/servers/actions"}}
}

type restRoute struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Does   string `json:"does"`
}

func restRouteList() []restRoute {
	p := restPrefix
	return []restRoute{
		{"GET", p + "/status", "Counts of every server by state, the migration plans and the running bulk action."},
		{"GET", p + "/servers", "Every row of All jobs and servers: migration plan VMs, replication jobs, agents and tasks."},
		{"POST", p + "/servers/actions", "Start one action on many rows: {action, keys, confirm}; confirm is the number of rows for test, endtest and cutover."},
		{"GET", p + "/servers/actions", "The running or last bulk action with each row's result."},
		{"GET", p + "/plans", "Every migration plan with its VMs."},
		{"GET", p + "/plans/{plan}", "One plan, by name or ID."},
		{"POST", p + "/plans/{plan}/{action}", "sync, test, endtest, verify, cutover, pause, resume, pausevms or resumevms: {vms, confirm, at}; confirm is the plan's name for test, endtest and cutover."},
		{"GET", p + "/jobs", "Every replication job."},
		{"GET", p + "/jobs/{job}", "One job, by its server's name, job name or key."},
		{"POST", p + "/jobs/{job}/{action}", "sync, pause, resume, failover, endfailover, cutover or cancelcutover: {confirm, at}; confirm is the server's name for failover, endfailover and cutover."},
		{"GET", p + "/openapi.json", "This API as an OpenAPI 3 document."},
	}
}

// restOpenAPI describes the API for tools that read OpenAPI.
func restOpenAPI(version string) map[string]any {
	paths := map[string]any{}
	for _, r := range restRouteList() {
		entry, _ := paths[r.Path].(map[string]any)
		if entry == nil {
			entry = map[string]any{}
		}
		op := map[string]any{"summary": r.Does, "responses": map[string]any{"200": map[string]any{"description": "OK"}, "202": map[string]any{"description": "Started"}, "400": map[string]any{"description": "Refused, with error saying why"}, "401": map[string]any{"description": "No valid API key"}, "403": map[string]any{"description": "The key is read only"}}}
		params := []any{}
		for _, name := range []string{"plan", "job", "action"} {
			if strings.Contains(r.Path, "{"+name+"}") {
				params = append(params, map[string]any{"name": name, "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			}
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if r.Method == "POST" {
			op["requestBody"] = map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object"}}}}
		}
		entry[strings.ToLower(r.Method)] = op
		paths[r.Path] = entry
	}
	return map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "Server Inventory and Migration Manager REST API", "version": fmt.Sprintf("%d (application %s)", restAPIVersion, version)},
		"components": map[string]any{"securitySchemes": map[string]any{
			"apiKey": map[string]any{"type": "http", "scheme": "bearer", "description": "An API key from Help > Settings > Automation."},
		}},
		"security": []any{map[string]any{"apiKey": []any{}}},
		"paths":    paths,
	}
}
