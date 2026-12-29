package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Rule 626: a question that is still open in the copy that closes for an
// update is answered with Cancel, so the update goes on by itself.
func TestTheUpdateClosesAnOpenQuestion(t *testing.T) {
	answer := make(chan int, 1)
	go func() {
		answer <- messageBox(webViewSetupPrompt("the Microsoft Edge WebView2 Runtime is not installed", ""), windowName, mbYesNoCancel|mbIconQuestion)
	}()
	if closed := closeQuestionsOf(0); closed != 0 {
		t.Fatal("closed a question of another process")
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		closeQuestionsOf(os.Getpid())
		select {
		case got := <-answer:
			if got != idCancel {
				t.Fatalf("answered %d, want Cancel", got)
			}
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	t.Fatal("the question stayed open")
}

// Rule 626: a script asking for a newer PowerShell is recognized whatever the
// exit code; PowerShell 4 refuses it and still ends with code 0.
func TestAnOlderPowerShellIsRecognizedWithoutAnExitCode(t *testing.T) {
	a := &application{powerShellPath: filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")}
	script := filepath.Join(t.TempDir(), "newer.ps1")
	if err := os.WriteFile(script, []byte("#Requires -Version 99.0\r\n'ran'\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(a.powerShellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script)
	var said strings.Builder
	cmd.Stderr = &said
	out, err := cmd.Output()
	if strings.Contains(string(out), "ran") {
		t.Fatal("the script ran")
	}
	if !nativePowerShellTooOld(said.String()) {
		t.Fatalf("not recognized (exit %v): %s", err, said.String())
	}
	if nativePowerShellTooOld("Access is denied.") {
		t.Fatal("another error was taken for an old PowerShell")
	}
}

// Rule 631: a new version that asks for WebView2 has started; one without a
// window and without that question has not.
func TestAnUpdateThatAsksForWebViewHasStarted(t *testing.T) {
	a := &application{}
	a.update.healthMarkerPath = filepath.Join(t.TempDir(), "health.json")
	read := func() healthMarker {
		a.writeHealthMarker("token", false)
		data, err := os.ReadFile(a.update.healthMarkerPath)
		var marker healthMarker
		if err != nil || json.Unmarshal(data, &marker) != nil {
			t.Fatal("no marker", err)
		}
		return marker
	}
	if read().started() {
		t.Error("started without a window or the question")
	}
	a.setWebViewSetupRunning(true)
	if marker := read(); !marker.started() || marker.HealthToken != "token" {
		t.Errorf("asks for WebView2: %+v", marker)
	}
	if !(healthMarker{VisibleWindowConfirmed: true, UIReady: true}).started() || (healthMarker{VisibleWindowConfirmed: true}).started() {
		t.Error("the window")
	}
}
