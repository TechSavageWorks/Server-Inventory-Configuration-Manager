package main

import (
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

// The end of a live cutover on a target that a console on another computer
// follows (rule 439). That console changes the DNS records once it hears that
// the cutover is done, and the target goes away with its restart. So the
// restart waits until every computer that followed this cutover fetched the
// report that says so, lcReportWait at most, and then lets lcRestartDelay
// seconds pass for the answer to arrive. With a slow or lost connection that
// is the 30 seconds it always was.
const (
	lcReportWait   = 20 * time.Second
	lcRestartDelay = 10
)

// lcReports knows which computers fetched the running cutover's reports.
type lcReports struct {
	mu    sync.Mutex
	run   time.Time       // when the cutover that hosts belongs to started
	hosts map[string]bool // true: it has the report of the finished cutover
}

// Fetched notes that the computer at remote was given v. It returns the line
// for the log when that is its first report of this cutover or its last.
func (t *lcReports) Fetched(remote string, v *lcView) string {
	if v == nil || !v.Running && !v.Done {
		return ""
	}
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hosts == nil || !t.run.Equal(v.Started) {
		t.run, t.hosts = v.Started, map[string]bool{}
	}
	had, known := t.hosts[host]
	t.hosts[host] = had || v.Done
	switch {
	case v.Done && !had:
		return "The application on " + host + " has the last report of this cutover."
	case !known:
		return "The application on " + host + " follows this cutover."
	}
	return ""
}

// Told says whether every computer that followed the cutover started at run
// has its last report. Nobody followed it: false, one may only be cut off.
func (t *lcReports) Told(run time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.hosts) == 0 || !t.run.Equal(run) {
		return false
	}
	for _, done := range t.hosts {
		if !done {
			return false
		}
	}
	return true
}

// Missing names the computers without the last report, for the log.
func (t *lcReports) Missing() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var hosts []string
	for host, done := range t.hosts {
		if !done {
			hosts = append(hosts, host)
		}
	}
	if len(hosts) == 0 {
		return " (none followed it)"
	}
	sort.Strings(hosts)
	return " (missing: " + strings.Join(hosts, ", ") + ")"
}

// A console reads its targets one round after another, and a round takes half
// a minute while the old server is off and does not answer. A target that cuts
// over is therefore read by itself, every lcFollowEvery, until the cutover
// ended or the target has been away for lcFollowAway.
const (
	lcFollowEvery = 2 * time.Second
	lcFollowAway  = 2 * time.Minute
)

func (l replTargetLive) cutting() bool {
	return l.Info != nil && l.Info.LiveCut != nil && l.Info.LiveCut.Running
}

// lcFollow calls read until the cutover it shows ended.
func lcFollow(read func() replTargetLive, sleep func(time.Duration), now func() time.Time) {
	for {
		sleep(lcFollowEvery)
		l := read()
		if l.Reachable && !l.cutting() || !l.Reachable && now().Sub(l.LastContact) >= lcFollowAway {
			return
		}
	}
}

// lcWaitTold waits up to max for told.
func lcWaitTold(told func() bool, max time.Duration, sleep func(time.Duration), now func() time.Time) bool {
	for end := now().Add(max); ; sleep(250 * time.Millisecond) {
		if told() {
			return true
		}
		if !now().Before(end) {
			return false
		}
	}
}

// RestartFailed takes the finished cutover back to a failed restart: Windows
// refused it after the last report.
func (r *lcRunner) RestartFailed(why string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return
	}
	r.view.Done, r.view.Error = false, why
	for i := range r.view.Steps {
		if s := &r.view.Steps[i]; s.ID == "restart" {
			s.State, s.Detail = "failed", why
		}
	}
	r.saveLocked()
}
