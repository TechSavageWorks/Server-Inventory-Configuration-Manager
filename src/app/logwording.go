package main

// Log lines say what actually happens (AGENTS rule 187). On 2026-12-07 the
// Messages pane of an admin computer said "Creating the VM on HV-HOST02
// through PowerShell remoting" three times while the application only looked
// for a checkpoint on a production cluster, and mixed 24-hour engine stamps
// with the 12-hour stamps of its own lines. Every script sent to a remote
// Hyper-V host through Connect-HyperVTarget.ps1 is now named by what it does,
// "Creating the VM" only when the script creates one, background work says
// so, and every line of the pane is stamped in the operator's time format.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

type hvRemotePurposeKey struct{}

// hvRemoteWithPurpose names the log line the next remote run writes, such as
// "Background: looking for the checkpoint of APP01 on {host}". {host} becomes
// the computer the run reaches, which for a clustered VM is found only when
// the run starts (rule 160).
func hvRemoteWithPurpose(ctx context.Context, purpose string) context.Context {
	return context.WithValue(ctx, hvRemotePurposeKey{}, strings.TrimSpace(purpose))
}

// hvRemotePurpose is the line Connect-HyperVTarget.ps1 logs before it runs a
// script: the caller's purpose, else "Creating the VM on <host>" only when
// the script itself creates a VM (Hyper-V\New-VM), else a plain "Running a
// step". Creating the VM must never be said of a read or a clean-up.
func hvRemotePurpose(ctx context.Context, host, script string) string {
	where := strings.TrimSpace(host)
	if where == "" {
		where = "the Hyper-V host"
	}
	if ctx != nil {
		if purpose, _ := ctx.Value(hvRemotePurposeKey{}).(string); purpose != "" {
			return strings.ReplaceAll(purpose, "{host}", where)
		}
	}
	if hvScriptCreatesVM(script) {
		return "Creating the VM on " + where + " through PowerShell remoting."
	}
	return "Running a step on " + where + " through PowerShell remoting."
}

// hvScriptCreatesVM says whether a script runs New-VM.
func hvScriptCreatesVM(script string) bool {
	lower := strings.ToLower(script)
	return strings.Contains(lower, `hyper-v\new-vm `) || strings.Contains(lower, "\nnew-vm ")
}

// vmLogLocalStamp turns the "yyyy-MM-dd HH:mm:ss " stamp an engine script
// writes into this computer's chosen time format, so one pane uses one
// format. A line already in that format, or with no stamp, is unchanged.
func vmLogLocalStamp(text string) string {
	if len(text) < 20 || text[4] != '-' || text[7] != '-' || text[10] != ' ' || text[13] != ':' || text[16] != ':' || text[19] != ' ' {
		return text
	}
	rest := text[20:]
	if strings.HasPrefix(rest, "AM ") || strings.HasPrefix(rest, "PM ") {
		return text
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", text[:19], time.Local)
	if err != nil {
		return text
	}
	return uiLogStamp(t) + " " + rest
}

// vmLogBare is a line without the stamp an engine script put in front, for a
// log that adds its own: else the line shows two times, one of them in
// 24-hour format. Hyper-V puts empty lines between its sentences; a log has
// none.
func vmLogBare(text string) string {
	if strings.Contains(text, "\n") {
		var lines []string
		for _, line := range strings.Split(text, "\n") {
			if line = strings.TrimRight(line, " \t\r"); strings.TrimSpace(line) != "" {
				lines = append(lines, line)
			}
		}
		text = strings.Join(lines, "\n")
	}
	if _, rest, ok := jlParseStamp(text, time.Local); ok && rest != "" {
		return rest
	}
	return text
}

// vmBackgroundLine starts a log line of work the operator did not start on
// the screen, and names what started it.
func vmBackgroundLine(what, text string) string {
	if what == "" {
		return "Background: " + text
	}
	return "Background (" + what + "): " + text
}

// hvRemoteLookupPurpose names the owner lookup that runs before a step
// (rule 160): it only reads, so it never borrows the step's own words, and
// it stays a background line when the step is one.
func hvRemoteLookupPurpose(ctx context.Context, vm string) context.Context {
	what := "Looking for " + vmNonEmptyText(vm, "the VM") + " on {host} to find which node runs it now."
	if outer, _ := ctx.Value(hvRemotePurposeKey{}).(string); strings.HasPrefix(outer, "Background") {
		what = vmBackgroundLine("", "l"+what[1:])
	}
	return hvRemoteWithPurpose(ctx, what)
}

func vmNonEmptyText(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// vmOnceLog keeps the last message logged for each key, so a background
// loop that fails the same way every few minutes says so once, and again
// only when the reason changes or it worked in between (rule 187).
type vmOnceLog struct {
	mu   sync.Mutex
	last map[string]string
}

// Say reports whether text is new for key and records it.
func (o *vmOnceLog) Say(key, text string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.last == nil {
		o.last = map[string]string{}
	}
	key = strings.ToLower(strings.TrimSpace(key))
	if o.last[key] == text {
		return false
	}
	o.last[key] = text
	return true
}

// Clear forgets key after it worked, so a later failure is said again.
func (o *vmOnceLog) Clear(key string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.last, strings.ToLower(strings.TrimSpace(key)))
}

// oldVMReadFailureText is the one line logged when a plan's old VMs cannot
// be read again: a server with no sign-in is most often retired, and its
// last read is kept.
func oldVMReadFailureText(server string, noSignIn bool, err error) string {
	if noSignIn {
		return vmBackgroundLine("old VM check", server+" is not connected in Discovery, or is retired; the old VMs' last read is kept and this is not tried again until it is connected.")
	}
	return vmBackgroundLine("old VM check", fmt.Sprintf("the old VMs on %s could not be read again: %v. Their last read is kept.", server, err))
}
