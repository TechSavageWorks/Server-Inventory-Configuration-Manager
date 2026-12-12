package main

import (
	"fmt"
	"strings"
	"testing"
)

// A run that ends without its result file says the exit code, the engine's
// last lines and what to do, never the bare "wrote no result" (2026-12-08).
func TestHVBuildEngineWithoutAnAnswerSaysWhatItWrote(t *testing.T) {
	tail := &hvBuildEngineTail{}
	tail.Add("SIMM-STEP {\"i\":1}")
	tail.Add("   ")
	for i := 0; i < 20; i++ {
		tail.Add(fmt.Sprintf("line %d", i))
	}
	tail.Add("2026-12-08 05:40:01 A parameter cannot be found that matches parameter name 'StepPath'.")
	lines := tail.Lines()
	if len(lines) != hvBuildEngineTailLines || strings.Contains(strings.Join(lines, " "), "SIMM-STEP") || lines[0] != "line 9" {
		t.Fatalf("tail %q", lines)
	}
	err := hvBuildNoResultError("Run", 1, lines)
	text := err.Error()
	for _, want := range []string{"(Run)", "exit code 1", "A parameter cannot be found that matches parameter name 'StepPath'.", "Press Preview again", "Messages"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "wrote no result") || strings.Contains(text, "2026-12-08 05:40:01") {
		t.Errorf("%q", text)
	}
	if text := hvBuildNoResultError("Run", -1, nil).Error(); strings.Contains(text, "exit code") || !strings.Contains(text, "wrote nothing") {
		t.Errorf("no output: %q", text)
	}
}

func TestHVBuildEngineCommandLeavesOutAnEmptyComputerList(t *testing.T) {
	if got := hvBuildNonEmpty([]string{"", " ", "HV-HOST01 "}); len(got) != 1 || got[0] != "HV-HOST01" {
		t.Fatalf("%q", got)
	}
	text := hvBuildCommandText(`C:\Windows\System32\powershell.exe`, []string{"-File", `C:\Users\a b\x.ps1`, "-Mode", "Run", "-Computers", ""})
	if text != `C:\Windows\System32\powershell.exe -File "C:\Users\a b\x.ps1" -Mode Run -Computers ""` {
		t.Fatalf("%s", text)
	}
}
