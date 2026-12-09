//go:build windows

package main

import (
	"bytes"
	"context"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// vsStartCompare lists, without changing anything, what a copy of one drive
// onto its volume would send and remove (rule 222). It holds the drive like a
// copy does, so no pass runs beside it, and Stop ends it.
func (a *application) vsStartCompare(letter, password string) *userMsg {
	a.volsync.mu.Lock()
	plan := a.vsLoadLocked()
	if plan == nil {
		a.volsync.mu.Unlock()
		return &userMsg{Say: "Read the old server's drives first."}
	}
	if password != "" {
		a.vsKeepPasswordLocked(password)
	}
	var pair *vsPair
	for i := range plan.Pairs {
		if strings.EqualFold(plan.Pairs[i].Letter, letter) {
			c := plan.Pairs[i]
			pair = &c
		}
	}
	switch {
	case pair == nil || pair.Dest == "":
		a.volsync.mu.Unlock()
		return &userMsg{Say: "Pick a volume of this computer for " + strings.ToUpper(letter) + ": first."}
	case a.vsActiveLocked(pair.Letter):
		a.volsync.mu.Unlock()
		return &userMsg{Say: pair.Letter + ": is copying now.", Do: "Wait for it to finish, then compare."}
	case plan.User != "" && a.volsync.password == "":
		a.volsync.mu.Unlock()
		return &userMsg{Say: "Type the password of " + plan.User + " again; it is kept only while the application is open."}
	}
	if a.volsync.active == nil {
		a.volsync.active = map[string]context.CancelFunc{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	key := strings.ToUpper(pair.Letter)
	a.volsync.active[key] = cancel
	a.volsync.running = true
	host, user, pass := plan.Source, plan.User, a.volsync.password
	a.volsync.mu.Unlock()
	a.vsSetPair(pair.Letter, func(q *vsPair) { q.Compare = &vsSeedCompare{Running: true, At: time.Now().UTC()} })
	go func() {
		defer func() {
			cancel()
			a.volsync.mu.Lock()
			delete(a.volsync.active, key)
			a.volsync.running = len(a.volsync.active) > 0
			a.volsync.mu.Unlock()
		}()
		result := a.vsCompare(ctx, host, user, pass, *pair)
		a.vsSetPair(pair.Letter, func(q *vsPair) { q.Compare = result })
		a.vmwareLog("Data drives: %s", vsSeedText(pair.Letter, result))
	}()
	return nil
}

func (a *application) vsCompare(ctx context.Context, host, user, password string, p vsPair) *vsSeedCompare {
	failed := func(text string) *vsSeedCompare {
		return &vsSeedCompare{At: time.Now().UTC(), Error: text}
	}
	closer, err := replConnectIPCShared(host, user, password)
	if err != nil {
		return failed(err.Error())
	}
	defer closer()
	source := `\\` + host + `\` + p.Letter + `$`
	// Passed as robocopy arguments, never through a shell; /L changes nothing.
	command := exec.CommandContext(ctx, robocopyPath(), vsCompareArgs(source, strings.TrimSuffix(p.Dest, `\`), a.vsRobocopyLinks(), vsThreadsFor(p))...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	_ = command.Run()
	if ctx.Err() != nil {
		return failed("stopped")
	}
	code := -1
	if command.ProcessState != nil {
		code = command.ProcessState.ExitCode()
	}
	summary := vsParseSummary(output.String())
	if !summary.Found || code < 0 || code >= 16 {
		return failed("robocopy could not list the drive (code " + strconv.Itoa(code) + ")")
	}
	return vsCompareFrom(summary, time.Now().UTC())
}
