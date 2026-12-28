//go:build windows

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Rule 514: every function that begins a critical operation has a sentence for
// it, and one whose operation ends in another function says so.
func TestEveryCriticalOperationHasAName(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no source files", err)
	}
	function := regexp.MustCompile(`^func (?:\([^)]*\) )?(\w+)`)
	begins, ends, handsOn := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || file == "critical_operation_windows.go" {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		current := ""
		for _, line := range strings.Split(string(data), "\n") {
			if m := function.FindStringSubmatch(line); m != nil {
				current = m[1]
			}
			if strings.Contains(line, "a.beginCriticalOperation") {
				begins[current] = true
			}
			if strings.Contains(line, "a.endCriticalOperation") {
				ends[current] = true
			}
			if strings.Contains(strings.ReplaceAll(line, "a.endCriticalOperation()", ""), "a.endCriticalOperation") && !strings.Contains(line, "OperationLocked()") {
				handsOn[current] = true
			}
		}
	}
	for name := range begins {
		step, known := criticalSteps[name]
		if !known {
			t.Errorf("%s begins a critical operation: add its sentence to criticalSteps", name)
		} else if (!ends[name] || handsOn[name]) && !step.elsewhere {
			t.Errorf("%s does not end its critical operation itself: mark it elsewhere", name)
		}
	}
	for name, step := range criticalSteps {
		if !begins[name] {
			t.Errorf("criticalSteps names %s, which begins no critical operation", name)
		}
		if step.text == "" || strings.HasSuffix(step.text, ".") {
			t.Errorf("%s: %q must be a sentence without its full stop", name, step.text)
		}
	}
}

func TestInstallNamesTheStepItWaitsFor(t *testing.T) {
	a := &application{}
	a.beginCriticalOperationAs("replRunDirectUpdateAsked")
	if got := a.installBlockReasonLocked(); got != "An agent is being updated on a server; install when it ends." {
		t.Fatal(got)
	}
	a.beginCriticalOperationAs("handleConvertStart")
	a.endCriticalOperationAs("replRunDirectUpdateAsked")
	if got := a.installBlockReasonLocked(); got != "A disk image is being converted; install when it ends." {
		t.Fatal(got)
	}
	a.beginCriticalOperationAs("startVMwareActionWith")
	a.endCriticalOperationAs("finishVMwareAction")
	if len(a.criticalRunning) != 1 || a.criticalRunning[0].starter != "handleConvertStart" {
		t.Fatalf("a step that ends elsewhere removed the wrong one: %+v", a.criticalRunning)
	}
	a.endCriticalOperationAs("handleConvertStart")
	if got := a.installBlockReasonLocked(); got != "" || len(a.criticalRunning) != 0 {
		t.Fatal(got, a.criticalRunning)
	}
	// A step with no sentence still holds the install, in general words.
	if !a.beginCriticalOperation() {
		t.Fatal("refused")
	}
	if a.criticalRunning[0].starter != "TestInstallNamesTheStepItWaitsFor" {
		t.Fatal("the starting function was not found:", a.criticalRunning[0].starter)
	}
	if got := a.installBlockReasonLocked(); got != "A migration, restore or other step is running; install when it ends." {
		t.Fatal(got)
	}
	func() { defer a.endCriticalOperation() }()
	if a.criticalOperations != 0 || a.criticalRunning != nil {
		t.Fatal("not ended")
	}
}

func TestCriticalFunctionName(t *testing.T) {
	for full, want := range map[string]string{
		"main.(*application).handlePick":                   "handlePick",
		"main.(*application).startPlans.func5.2":           "startPlans",
		"example.com/x/src/app.(*application).runFileSync": "runFileSync",
		"main.(*application).endCriticalOperation-fm":      "",
		"runtime.gopanic":                                  "",
		"main.criticalStart":                               "criticalStart",
	} {
		if got := criticalFunctionName(full); got != want {
			t.Errorf("%s: %q, want %q", full, got, want)
		}
	}
}

// Rule 514: a question that is still open in the copy that closes for an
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
