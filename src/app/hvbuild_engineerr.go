package main

// What the Hyper-V build engine said when it gave no answer. A run that
// ends without its result file used to say only "wrote no result" (field,
// 2026-12-08: every live migration test preview on MCHC-HVCL01); now the
// error names the exit code and the engine's last lines, and says what to do.
// Untagged so the wording is tested everywhere.

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

// hvBuildEngineTailLines is how many of the engine's last output lines an
// error keeps.
const hvBuildEngineTailLines = 12

// hvBuildEngineTail keeps the last lines the engine wrote (standard output
// and standard error together), leaving out progress lines.
type hvBuildEngineTail struct {
	mu    sync.Mutex
	lines []string
}

func (t *hvBuildEngineTail) Add(line string) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, hvBuildLivePrefix) {
		return
	}
	if len(line) > 600 {
		line = line[:600] + " ..."
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, line)
	if len(t.lines) > hvBuildEngineTailLines {
		t.lines = append([]string(nil), t.lines[len(t.lines)-hvBuildEngineTailLines:]...)
	}
}

func (t *hvBuildEngineTail) Lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.lines...)
}

// hvBuildNoResultError is the error of a run that wrote no result file:
// the exit code (-1 when the process could not report one), what it wrote
// last and what to do next. Never the bare "wrote no result".
func hvBuildNoResultError(mode string, exitCode int, tail []string) error {
	what := "The Hyper-V build engine (" + hvCheckEmpty(mode, "step") + ") ended without an answer"
	if exitCode >= 0 {
		what += fmt.Sprintf(" (exit code %d)", exitCode)
	}
	said := []string{}
	for _, line := range tail {
		// The engine stamps its own log lines with a time; keep the words.
		if len(line) > 20 && line[4] == '-' && line[7] == '-' && line[10] == ' ' && line[13] == ':' {
			line = strings.TrimSpace(line[19:])
		}
		if line != "" {
			said = append(said, line)
		}
	}
	text := what + "."
	if len(said) > 0 {
		text += " It wrote: " + strings.Join(said, " | ")
	} else {
		text += " It wrote nothing on its output."
	}
	text += " Press Preview again to re-run it; the Messages log has the full command."
	return errors.New(text)
}

// hvBuildNonEmpty drops empty names.
func hvBuildNonEmpty(names []string) []string {
	out := []string{}
	for _, name := range names {
		if strings.TrimSpace(name) != "" {
			out = append(out, strings.TrimSpace(name))
		}
	}
	return out
}

// hvBuildCommandText is the engine's command line for the log. Accounts and
// keys reach the engine only on standard input, so nothing here is secret.
func hvBuildCommandText(program string, arguments []string) string {
	parts := []string{hvBuildQuoteArg(program)}
	for _, argument := range arguments {
		parts = append(parts, hvBuildQuoteArg(argument))
	}
	return strings.Join(parts, " ")
}

func hvBuildQuoteArg(text string) string {
	if text != "" && !strings.ContainsAny(text, " \t\"") {
		return text
	}
	return `"` + strings.ReplaceAll(text, `"`, `\"`) + `"`
}
