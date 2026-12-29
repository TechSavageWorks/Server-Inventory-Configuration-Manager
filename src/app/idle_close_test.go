//go:build windows

package main

import (
	"context"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Rule 335: lab run 3 lost two consoles with their windows still open. One
// failed state answer made the page stop polling for good, and the application
// then closed itself as if the window were gone. The page must retry first,
// and the retries must end before the idle limit closes the application.
func TestInterfaceRetriesAFailedStatePollBeforeTheIdleClose(t *testing.T) {
	raw, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	start := strings.Index(page, "  function poll(){")
	if start < 0 {
		t.Fatal("poll() not found")
	}
	end := strings.Index(page[start:], "\n  }\n")
	if end < 0 {
		t.Fatal("end of poll() not found")
	}
	poll := page[start : start+end]
	delays := regexp.MustCompile(`var pollRetryDelays = \[([0-9, ]+)\];`).FindStringSubmatch(page)
	if delays == nil {
		t.Fatal("the page stops polling after one failed state answer: no pollRetryDelays")
	}
	total := time.Duration(0)
	count := 0
	for _, item := range strings.Split(delays[1], ",") {
		ms, err := strconv.Atoi(strings.TrimSpace(item))
		if err != nil {
			t.Fatal(err)
		}
		total += time.Duration(ms) * time.Millisecond
		count++
	}
	if count < 3 || total >= idleShutdownAfter {
		t.Fatalf("%d retries over %s; want at least 3, ending before the %s idle close", count, total, idleShutdownAfter)
	}
	retry := strings.Index(poll, "pollRetryDelays[pollFailures]")
	closed := strings.Index(poll, "showConnectionClosed()")
	if retry < 0 || closed < 0 || closed < retry || !strings.Contains(poll, "pollFailures=0;") {
		t.Fatalf("poll() must retry with pollRetryDelays before showConnectionClosed and reset after a good answer:\n%s", poll)
	}
}

func TestIdleCloseSaysWhatHappenedAndWhatToDo(t *testing.T) {
	note := idleCloseNote(31600 * time.Millisecond)
	for _, want := range []string{"32 seconds", "disconnected", "start the application again"} {
		if !strings.Contains(note, want) {
			t.Fatalf("%q lacks %q", note, want)
		}
	}
	if strings.Contains(note, "SIMM") {
		t.Fatal(note)
	}
}

// Rule 363: the idle close waits for running work. In the 2026-12-21 VMware
// lab rehearsal the console closed itself while its page had gone quiet; the
// close did not spare a plan's copy round, a cutover, a fix-up or a rollback,
// which hold a critical operation, so it would have stopped one part way.
func TestIdleCloseWaitsForCriticalOperations(t *testing.T) {
	a := &application{}
	if a.idleWorkRunningLocked() {
		t.Fatal("nothing runs: the idle close may go ahead")
	}
	if !a.beginCriticalOperation() {
		t.Fatal("begin refused")
	}
	if !a.idleWorkRunningLocked() {
		t.Fatal("a copy round, cutover, fix-up or rollback is running: the idle close must wait")
	}
	a.endCriticalOperation()
	if a.idleWorkRunningLocked() {
		t.Fatal("the work ended: the idle close goes ahead")
	}
	a.restore.status = "running"
	if !a.idleWorkRunningLocked() {
		t.Fatal("a restore is running: the idle close must wait")
	}
}

// The X of the application's own window ends the application only after the
// work that must not stop part way (rule 363). Lab, 2026-12-29: a copy round
// was left with its checkpoint on the old VM.
func TestClosingTheWindowWaitsForWork(t *testing.T) {
	a := &application{}
	a.waitForWorkAfterClose(time.Millisecond) // nothing runs
	wait := func() chan struct{} {
		done := make(chan struct{})
		go func() { a.waitForWorkAfterClose(time.Millisecond); close(done) }()
		select {
		case <-done:
			t.Fatal("closed while a round runs")
		case <-time.After(50 * time.Millisecond):
		}
		return done
	}
	ended := func(done chan struct{}) {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the application stayed")
		}
	}
	a.beginCriticalOperation()
	done := wait()
	a.endCriticalOperation()
	ended(done)
	a.beginCriticalOperation()
	done = wait()
	a.mu.Lock()
	a.closing = true
	a.mu.Unlock()
	ended(done)
}

// Rule 378: a page that waits for an answer is open, whatever it could not
// ask meanwhile; one whose window went away is not.
func TestIdleCloseWaitsWhileThePageWaits(t *testing.T) {
	a := &application{}
	ctx, gone := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/api/netuse", nil).WithContext(ctx)
	done := a.pageRequest(request)
	if !a.pageWaitingLocked() {
		t.Fatal("the page waits for an answer")
	}
	gone()
	if a.pageWaitingLocked() {
		t.Fatal("the window went away")
	}
	done()
	if len(a.pageReads) != 0 {
		t.Fatal("an answered request is still kept")
	}
}

func TestIdleCloseWaitsForACutoverOnATarget(t *testing.T) {
	now := time.Now()
	row := func(running bool, heard time.Duration) []replTargetRow {
		return []replTargetRow{{ID: "t1", Live: replTargetLive{LastContact: now.Add(-heard), Info: &replTargetInfo{LiveCut: &lcView{Running: running}}}}}
	}
	if !lcTargetsCutting(row(true, 5*time.Minute), now) {
		t.Fatal("the target restarts at the end of its cutover: the window stays")
	}
	if lcTargetsCutting(row(false, 0), now) || lcTargetsCutting(row(true, 2*time.Hour), now) || lcTargetsCutting(nil, now) {
		t.Fatal("no cutover runs, or it was last heard long ago")
	}
	done := func(ago time.Duration) []replTargetRow {
		rows := row(false, ago)
		rows[0].Live.Info.LiveCut.Done, rows[0].Live.Info.LiveCut.Finished = true, now.Add(-ago)
		return rows
	}
	if !lcTargetsCutting(done(4*time.Minute), now) || lcTargetsCutting(done(time.Hour), now) {
		t.Fatal("the target restarts a second time after its cutover: the window stays for a while, not for good")
	}
}

// Lab, 2026-12-22: after a rollback the application stayed running for 20
// minutes although its window was closed.
func TestIdleCloseFollowsAClosedWindow(t *testing.T) {
	limit := time.Minute
	for _, c := range []struct {
		name             string
		idle             time.Duration
		held, seen, open bool
		want             bool
	}{
		{"asked a moment ago", 30 * time.Second, false, true, false, false},
		{"closed", 2 * time.Minute, false, true, false, true},
		{"closed after a rollback step", 2 * time.Minute, true, true, false, true},
		{"open but silent", 2 * time.Minute, false, true, true, false},
		{"open during a cutover", 2 * time.Minute, true, true, true, false},
		{"window never found, a cutover runs", 2 * time.Minute, true, false, false, false},
		{"window never found, nothing runs", 2 * time.Minute, false, false, false, true},
	} {
		if got := idleCloseNow(c.idle, limit, c.held, c.seen, func() bool { return c.open }); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
