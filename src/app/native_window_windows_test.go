//go:build windows && !driveextender

package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The native window opens for real and closes again. Building and the
// screens' own tests never run openNativeWindow, so a mistake in how it
// joins the screens (such as using the window before it exists) would
// otherwise show only when somebody starts the app.
func TestNativeWindowOpensAndCloses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"The test has no backend."}`))
	}))
	defer server.Close()

	dir := t.TempDir()
	a := &application{token: "native-window-test"}
	a.update.settingsDir = filepath.Join(dir, "Settings")
	a.update.logsDir = filepath.Join(dir, "Logs")
	a.update.updateLogPath = filepath.Join(dir, "Logs", "update.log")
	// Closing the window stops the application; this test has none to stop.
	stopped := make(chan struct{})
	a.shutdownOnce.Do(func() {})

	opened := make(chan bool, 1)
	go func() { opened <- a.openNativeWindow(server.URL + "/?profile=test") }()
	select {
	case ok := <-opened:
		if !ok {
			t.Fatal("the native window did not open")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the native window did not open within 30 seconds")
	}

	a.mu.Lock()
	hwnd, closeWindow := a.nativeWindowHWND, a.nativeWindowClose
	a.mu.Unlock()
	if hwnd == 0 || closeWindow == nil {
		t.Fatal("the open window was not recorded")
	}
	// Give the first paint and the screens' first (refused) requests a moment.
	time.Sleep(time.Second)
	closeWindow()
	go func() {
		for {
			a.mu.Lock()
			open := a.nativeWindowOpen
			a.mu.Unlock()
			if !open {
				close(stopped)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("the native window did not close within 15 seconds")
	}
}

func TestNativeWindowOpensByDefaultInATestBuild(t *testing.T) {
	for _, c := range []struct {
		env, build string
		want       bool
	}{{"", "", false}, {"1", "", true}, {"", "1", true}, {"0", "1", false}, {" TRUE ", "", true}} {
		if nativeWindowOn(c.env, c.build) != c.want {
			t.Fatalf("%+v", c)
		}
	}
}

// A test build shares the installed version's folder. It must say what it
// is and never offer the public release, which has the browser interface.
func TestATestBuildOffersNoUpdate(t *testing.T) {
	before := nativeWindowDefault
	nativeWindowDefault = "1"
	defer func() { nativeWindowDefault = before }()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := &application{uiReady: true}
	if err := a.initializeUpdater(); err != nil {
		t.Fatal(err)
	}
	if err := a.beginUpdateCheck(true, false); err != nil {
		t.Fatal(err)
	}
	s := a.updateSnapshot()
	if !s.TestBuild || s.Available || s.CanCheck || s.CanDownload || s.CanInstall || s.Checking || s.AutoCheck {
		t.Fatalf("a test build offers updates: %+v", s)
	}
	if err := a.beginUpdateDownload(); err == nil {
		t.Fatal("a test build must refuse a download")
	}
	if got := nativeWindowTitle(testBuild()); !strings.Contains(got, "test build "+appVersion) || !isApplicationTitle(got) {
		t.Fatalf("window title %q", got)
	}
}
