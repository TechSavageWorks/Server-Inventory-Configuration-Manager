//go:build windows

package main

// restapi_windows.go serves the REST API (rule 227): /api/v1 on the
// application's own local address (its token, the command line's token or
// an API key) and, when turned on in Help > Settings > Automation, on a
// fixed HTTPS port for scripts and monitoring on this or other computers
// (API keys only). Every route is answered by asking the application's own
// endpoints, so their checks and refusals apply unchanged.

import (
	"bytes"
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed MigrationManager.psm1
var restModulePSM1 string

//go:embed MigrationManager.psd1
var restModulePSD1 string

const restModuleGUID = "6f3c8f1e-2b7a-4d1c-9e55-0c9a7f4b2d61"

const restBodyLimit = 1 << 20

type restRuntime struct {
	mu         sync.Mutex
	store      *restStore
	mux        http.Handler
	server     *http.Server
	listening  string
	err        string
	thumbprint string
	firewall   bool
	firewallOK string
}

func (a *application) restRT() *restRuntime {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.rest == nil {
		a.rest = &restRuntime{}
	}
	if a.rest.store == nil && a.update.settingsDir != "" {
		a.rest.store = newRestStore(filepath.Join(a.update.settingsDir, "api.json"))
	}
	return a.rest
}

// restRecorder keeps one internal answer.
type restRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *restRecorder) Header() http.Header         { return r.header }
func (r *restRecorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *restRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

// restAppCaller asks the application's own endpoints with its own token.
type restAppCaller struct{ a *application }

func (c restAppCaller) Call(method, path string, body any) (int, map[string]any) {
	rt := c.a.restRT()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()}
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequest(method, "http://127.0.0.1"+path, reader)
	if err != nil || rt.mux == nil {
		return http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "the application is still starting"}
	}
	request.Header.Set("X-App-Token", c.a.token)
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = "127.0.0.1:0"
	recorder := &restRecorder{header: http.Header{}}
	// A script's call is not the window being open: keep the idle monitor's
	// view of the interface as it was, so a closed window still closes.
	c.a.mu.Lock()
	before := c.a.lastClientActivity
	c.a.mu.Unlock()
	started := time.Now()
	rt.mux.ServeHTTP(recorder, request)
	c.a.mu.Lock()
	if c.a.lastClientActivity.After(started) && !before.After(started) {
		c.a.lastClientActivity = before
	}
	c.a.mu.Unlock()
	if recorder.status == 0 {
		recorder.status = http.StatusOK
	}
	answer := map[string]any{}
	if err := json.Unmarshal(recorder.body.Bytes(), &answer); err != nil {
		text := strings.TrimSpace(recorder.body.String())
		if len(text) > 300 {
			text = text[:300]
		}
		return recorder.status, map[string]any{"ok": recorder.status < 400, "error": text}
	}
	return recorder.status, answer
}

// restAccessFor says what the caller may do: the app's own token and the
// command line's token count as operate; local reports only API keys when
// apiKeysOnly is set (the network listener).
func (a *application) restAccessFor(request *http.Request, apiKeysOnly bool) (string, string) {
	if !apiKeysOnly {
		token := request.Header.Get("X-App-Token")
		if token == "" {
			token = request.URL.Query().Get("token")
		}
		if token != "" && (strings.EqualFold(token, a.token) || (a.cliToken != "" && strings.EqualFold(token, a.cliToken))) {
			return restAccessManage, "application"
		}
	}
	if key := restKeyFrom(request); key != "" {
		if store := a.restRT().store; store != nil {
			return store.Check(key)
		}
	}
	return "", ""
}

func (a *application) serveRest(response http.ResponseWriter, request *http.Request, apiKeysOnly bool) {
	if request.URL.Path != restPrefix && !strings.HasPrefix(request.URL.Path, restPrefix+"/") {
		writeJSON(response, http.StatusNotFound, map[string]any{"ok": false, "error": "only " + restPrefix + " is served here"})
		return
	}
	access, who := a.restAccessFor(request, apiKeysOnly)
	if access == "" {
		response.Header().Set("WWW-Authenticate", `Bearer realm="Server Inventory and Migration Manager"`)
		writeJSON(response, http.StatusUnauthorized, map[string]any{"ok": false, "error": "send an API key from Help > Settings > Automation as Authorization: Bearer <key>"})
		return
	}
	var body []byte
	if request.Method == http.MethodPost {
		data, err := io.ReadAll(io.LimitReader(request.Body, restBodyLimit+1))
		if err != nil || len(data) > restBodyLimit {
			writeJSON(response, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "the request body is larger than 1 MB"})
			return
		}
		body = data
	}
	answer := restServe(restAppCaller{a}, appVersion, access, request.Method, request.URL.Path, body)
	if request.Method == http.MethodPost && who != "application" {
		// Actions started by a key are logged by the key's name, never the key.
		a.logUpdate("REST API: %s %s by key %q answered %d", request.Method, request.URL.Path, who, answer.Status)
	}
	writeJSON(response, answer.Status, answer.Body)
}

func (a *application) handleRestAPI(response http.ResponseWriter, request *http.Request) {
	a.serveRest(response, request, false)
}

// startRestListener starts, restarts or stops the fixed-port HTTPS
// listener to match the saved settings.
func (a *application) startRestListener() {
	rt := a.restRT()
	if rt.store == nil {
		return
	}
	settings := rt.store.Settings()
	rt.mu.Lock()
	old := rt.server
	rt.server, rt.listening, rt.err = nil, "", ""
	rt.mu.Unlock()
	if old != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = old.Shutdown(ctx)
		cancel()
	}
	a.restFirewallFor(settings)
	if !settings.Listen {
		return
	}
	identity, _, saveErr, err := vmReceiverIdentityFor(filepath.Join(a.update.settingsDir, "api-identity.json"), a.computerName, false, replSeal, replUnseal)
	if err != nil {
		rt.mu.Lock()
		rt.err = "The API's certificate could not be made: " + err.Error()
		rt.mu.Unlock()
		return
	}
	if saveErr != nil {
		a.logUpdate("REST API: the certificate was not saved and lasts until the application closes: %v", saveErr)
	}
	host := "127.0.0.1"
	if settings.Network {
		host = "0.0.0.0"
	}
	address := net.JoinHostPort(host, strconv.Itoa(settings.Port))
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		rt.mu.Lock()
		rt.err = fmt.Sprintf("Port %d is in use or not allowed: %v. Choose another port.", settings.Port, err)
		rt.mu.Unlock()
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { a.serveRest(w, r, true) })
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, ErrorLog: nil}
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{identity.Certificate}, MinVersion: tls.VersionTLS12}
	rt.mu.Lock()
	rt.server, rt.listening, rt.thumbprint = server, address, identity.Thumbprint
	rt.mu.Unlock()
	a.logUpdate("REST API: listening on https://%s (certificate %s)", address, identity.Thumbprint)
	go func() {
		err := server.Serve(tls.NewListener(listener, tlsConfig))
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			rt.mu.Lock()
			if rt.server == server {
				rt.err, rt.listening = "The API stopped: "+err.Error(), ""
			}
			rt.mu.Unlock()
		}
	}()
}

// restFirewallFor keeps the API's one firewall rule only while it listens
// on the network; it never touches another rule.
func (a *application) restFirewallFor(settings restSettings) {
	rt := a.restRT()
	want := settings.Listen && settings.Network
	rt.mu.Lock()
	had := rt.firewall
	rt.mu.Unlock()
	if !want && !had {
		return
	}
	_ = vmFirewall("delete", "rule", "name="+restFirewallRule)
	result := ""
	if want {
		if err := vmFirewall("add", "rule", "name="+restFirewallRule, "dir=in", "action=allow", "protocol=TCP", "localport="+strconv.Itoa(settings.Port), "profile=domain,private"); err != nil {
			result = "Other computers may not reach it: the firewall rule could not be added (run as administrator to add it)."
		}
	}
	rt.mu.Lock()
	rt.firewall, rt.firewallOK = want, result
	rt.mu.Unlock()
}

func (a *application) stopRestListener() {
	rt := a.restRT()
	rt.mu.Lock()
	server := rt.server
	rt.server, rt.listening = nil, ""
	firewall := rt.firewall
	rt.firewall = false
	rt.mu.Unlock()
	if server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = server.Shutdown(ctx)
		cancel()
	}
	if firewall {
		_ = vmFirewall("delete", "rule", "name="+restFirewallRule)
	}
}

type restView struct {
	Listen     bool          `json:"listen"`
	Port       int           `json:"port"`
	Network    bool          `json:"network"`
	Listening  string        `json:"listening,omitempty"`
	Error      string        `json:"error,omitempty"`
	Firewall   string        `json:"firewall,omitempty"`
	Thumbprint string        `json:"thumbprint,omitempty"`
	Computer   string        `json:"computer"`
	LocalURL   string        `json:"localUrl,omitempty"`
	Keys       []restKeyView `json:"keys"`
	Module     string        `json:"module,omitempty"`
}

func (a *application) restViewNow() restView {
	rt := a.restRT()
	view := restView{Port: restDefaultPort, Keys: []restKeyView{}, Computer: a.computerName}
	if rt.store != nil {
		s := rt.store.Settings()
		view.Listen, view.Port, view.Network, view.Keys = s.Listen, s.Port, s.Network, rt.store.Views()
	}
	rt.mu.Lock()
	view.Listening, view.Error, view.Firewall, view.Thumbprint = rt.listening, rt.err, rt.firewallOK, rt.thumbprint
	rt.mu.Unlock()
	if view.Listening != "" {
		view.LocalURL = fmt.Sprintf("https://%s:%d%s", map[bool]string{true: a.computerName, false: "localhost"}[view.Network], view.Port, restPrefix)
	}
	if folder, err := restModuleFolder(); err == nil {
		if data, err := os.ReadFile(filepath.Join(folder, "MigrationManager.psd1")); err == nil && strings.Contains(string(data), restModuleGUID) {
			view.Module = folder
		}
	}
	return view
}

// restModuleFolder is this Windows user's own module folder, which Windows
// PowerShell 3.0 to 5.1 searches.
func restModuleFolder() (string, error) {
	documents := documentsFolder()
	if documents == "" {
		return "", errors.New("the Documents folder could not be found")
	}
	return filepath.Join(documents, "WindowsPowerShell", "Modules", "MigrationManager"), nil
}

// restWriteModule writes the signed module into folder, replacing only an
// earlier copy of this module (recognised by its GUID).
func restWriteModule(folder string) error {
	manifest := filepath.Join(folder, "MigrationManager.psd1")
	if data, err := os.ReadFile(manifest); err == nil && !strings.Contains(string(data), restModuleGUID) {
		return errors.New(folder + " holds another module named MigrationManager; choose another folder")
	} else if err == nil {
		// ours: replaced below
	} else if entries, err := os.ReadDir(folder); err == nil && len(entries) > 0 {
		return errors.New(folder + " is not empty; choose another folder")
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	for name, text := range map[string]string{"MigrationManager.psm1": restModulePSM1, "MigrationManager.psd1": restModulePSD1} {
		path := filepath.Join(folder, name)
		temporary := path + ".tmp"
		if err := os.WriteFile(temporary, []byte(text), 0o644); err != nil {
			return err
		}
		if err := os.Rename(temporary, path); err != nil {
			_ = os.Remove(temporary)
			return err
		}
	}
	return nil
}

// handleAutomation is Help > Settings > Automation: the listener, the API
// keys and the PowerShell module.
func (a *application) handleAutomation(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	rt := a.restRT()
	if rt.store == nil {
		writeJSON(response, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "The settings folder is not ready yet. Try again in a moment."})
		return
	}
	if request.Method == http.MethodGet {
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "automation": a.restViewNow()})
		return
	}
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "Use GET or POST."})
		return
	}
	var input struct {
		Action  string `json:"action"`
		Name    string `json:"name"`
		Access  string `json:"access"`
		ID      string `json:"id"`
		Listen  bool   `json:"listen"`
		Port    int    `json:"port"`
		Network bool   `json:"network"`
	}
	if err := json.NewDecoder(io.LimitReader(request.Body, 64<<10)).Decode(&input); err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "The request could not be read."})
		return
	}
	fail := func(status int, say, do string, err error) {
		m := &userMsg{Say: say, Do: do}
		if err != nil {
			m.Details = err.Error()
		}
		writeUserError(response, status, m)
	}
	out := map[string]any{"ok": true}
	switch input.Action {
	case "createKey":
		key, view, err := rt.store.Create(input.Name, input.Access)
		if err != nil {
			fail(http.StatusBadRequest, "The key was not made: "+err.Error()+".", "Change the name or access and try again.", nil)
			return
		}
		a.logUpdate("REST API: made the key %q (%s)", view.Name, view.Access)
		out["key"], out["made"] = key, view
	case "removeKey":
		if err := rt.store.Remove(input.ID); err != nil {
			fail(http.StatusNotFound, "That key was already removed.", "Refresh the list.", nil)
			return
		}
		a.logUpdate("REST API: removed a key")
	case "listener":
		if err := rt.store.SetListener(input.Listen, input.Port, input.Network); err != nil {
			fail(http.StatusBadRequest, "The listener was not changed: "+err.Error()+".", "Choose another port.", nil)
			return
		}
		a.startRestListener()
	case "installModule", "saveModule":
		folder, err := restModuleFolder()
		if input.Action == "saveModule" {
			if !a.beginCriticalOperation() {
				fail(http.StatusConflict, "An update is being installed.", "Try again after it finishes.", nil)
				return
			}
			selected, ok, pickErr := chooseFolder("Choose a folder for the MigrationManager PowerShell module")
			a.endCriticalOperation()
			if pickErr != nil {
				fail(http.StatusInternalServerError, "The folder box could not open.", "Try again in a moment.", pickErr)
				return
			}
			if !ok {
				out["cancelled"] = true
				break
			}
			folder, err = filepath.Join(selected, "MigrationManager"), nil
		}
		if err != nil {
			fail(http.StatusInternalServerError, "The module folder could not be found.", "Use Save to a folder instead.", err)
			return
		}
		if err := restWriteModule(folder); err != nil {
			fail(http.StatusConflict, "The module was not written.", "Choose another folder, or remove the files there first.", err)
			return
		}
		a.logUpdate("REST API: wrote the PowerShell module to %s", folder)
		out["folder"] = folder
	default:
		fail(http.StatusBadRequest, "That action is not known.", "Refresh the page.", nil)
		return
	}
	out["automation"] = a.restViewNow()
	writeJSON(response, http.StatusOK, out)
}
