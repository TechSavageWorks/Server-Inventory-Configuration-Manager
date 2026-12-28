//go:build driveextender

package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestDriveExtenderRoutes(t *testing.T) {
	a := &application{token: "session", computerName: "SAMPLE", admin: true}
	handler := a.driveRoutes()
	send := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-App-Token", token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	for _, path := range []string{"/api/state", "/api/update", "/api/repl", "/api/start", "/api/restore", "/api/targets"} {
		if w := send("POST", path, a.token, "{}"); w.Code != 404 {
			t.Errorf("%s returned %d", path, w.Code)
		}
	}
	if send("GET", "/", "", "").Code != 403 || send("POST", "/api/drive-expansion", "", "{}").Code != 403 || send("POST", "/api/shutdown", "", "").Code != 403 {
		t.Fatal("a session token is required")
	}
	if send("GET", "/?token=session", "", "").Code != 403 {
		t.Fatal("a reusable credential in the URL was accepted")
	}
	w := send("GET", "/", a.token, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `id="growDialog"`) || strings.Contains(w.Body.String(), "__TOKEN__") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatal("wrong page or missing page policy")
	}
	api := func(body string) *httptest.ResponseRecorder {
		return send("POST", "/api/drive-expansion", a.token, body)
	}
	var options struct {
		Targets []struct{ ID string }
		Servers []string
	}
	w = api(`{"action":"options"}`)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &options) != nil || len(options.Targets) != 1 || options.Targets[0].ID != "_local" || len(options.Servers) != 0 || a.repl.targets != nil {
		t.Fatal("unexpected targets or sessions", w.Body)
	}
	for _, input := range []string{`{"action":"read"}`, `{"action":"read","target":"other"}`, `{"action":"review","target":"_local","job":"other"}`, `{"action":"match","target":"_local","vmId":"foreign"}`, `{"action":"apply","confirm":true}`} {
		if w := api(input); w.Code != 400 {
			t.Fatalf("%s returned %d", input, w.Code)
		}
	}
	if _, err := a.growEndpoint("previous-target"); err == nil {
		t.Fatal("remote selection reached local disk")
	}
	a.growUI.activity.Running = true
	if send("POST", "/api/shutdown", a.token, "").Code != 409 {
		t.Fatal("closed during a drive write")
	}
	a.growUI.activity.Running = false
	a.growUI.stopAndWait()
	a.growUI.review = &growPreview{id: "review", target: "_local", until: time.Now().Add(time.Minute)}
	if a.startGrowth(growInput{ID: "review", Confirm: true}) == nil || a.criticalOperations != 0 {
		t.Fatal("write accepted after shutdown")
	}
}

func TestDriveExtenderExecutable(t *testing.T) {
	// A normal launch reads the local layout. Use an isolated hosted
	// Windows runner only. This test never posts a review or a write.
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !isAdministrator() {
		t.Skip("requires an elevated disposable Windows runner")
	}
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(self), "Extend-Windows-Drive.exe"))
	if err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(t.TempDir(), "Storage Tool.exe")
	if err := os.WriteFile(renamed, data, 0700); err != nil {
		t.Fatal(err)
	}
	// Even a SIMM argument cannot enter the CLI instead of the wizard.
	cmd := exec.Command(renamed, "--cli")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	view := &application{}
	defer func() {
		_ = cmd.Process.Kill()
		if view.browserProfileDirectory != "" {
			_ = closeScopedBrowser(view.browserProfileDirectory)
		}
	}()
	var hwnd uintptr
	deadline := time.Now().Add(webViewStartTimeout + 10*time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("Drive Extender exited before opening its window: %v", err)
		case <-time.After(250 * time.Millisecond):
		}
		if _, ok := loadWindowGeometry(filepath.Join(base, dataFolder, "Settings", "window.json")); !ok {
			continue
		}
		entries, _ := os.ReadDir(browserRuntimeDir())
		for _, entry := range entries {
			profile := filepath.Join(browserRuntimeDir(), entry.Name())
			if entry.IsDir() && ownedBrowserProfile(profile) {
				view.browserProfileDirectory = profile
				hwnd = view.ownApplicationWindow()
				if hwnd != 0 {
					break
				}
			}
		}
		if hwnd == 0 {
			// The built-in window belongs to the executable itself.
			if candidate := findApplicationWindow(); candidate != 0 {
				var pid uint32
				procGetWindowThreadProcessID.Call(candidate, uintptr(unsafe.Pointer(&pid)))
				if int(pid) == cmd.Process.Pid {
					hwnd = candidate
				}
			}
		}
		if hwnd != 0 {
			break
		}
	}
	if hwnd == 0 || !strings.Contains(windowText(hwnd), windowName) {
		t.Fatal("no owned Drive Extender window")
	}
	procPostMessageWUpdate.Call(hwnd, wmClose, 0, 0)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(40 * time.Second):
		t.Fatal("native close did not exit")
	}
	for _, path := range []string{appName, filepath.Join(dataFolder, "Updates"), filepath.Join(dataFolder, "Replication"), filepath.Join(dataFolder, "Runtime", "application-url.txt")} {
		if _, err := os.Stat(filepath.Join(base, path)); !os.IsNotExist(err) {
			t.Errorf("unexpected application state at %s", path)
		}
	}
	if contents, err := os.ReadDir(filepath.Dir(renamed)); err != nil || len(contents) != 1 {
		t.Fatal("portable directory changed", err)
	}
}
