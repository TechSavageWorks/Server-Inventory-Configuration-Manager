//go:build windows

package main

import (
	"context"
	"testing"
	"time"
)

// The old server's agent answers again before its file sharing does (lab,
// 2026-12-22): that failed pass must not be the last one.
func TestADriveIsTriedAgainAfterANetworkCut(t *testing.T) {
	was := vsPassGuard
	defer func() { vsPassGuard = was }()
	vsPassGuard = func(vsPair) error { return nil }      // the copy goes to a folder here, not to a mounted drive
	for _, user := range []string{"", `EXAMPLE\admin`} { // the pass itself fails; the connection fails
		a, _ := pauseTestApp(t)
		a.serviceMode = user != "" // the service never copies without an account
		a.volsync.password = "synthetic"
		p := &a.volsync.plan.Pairs[0]
		a.volsync.plan.Source, a.volsync.plan.User, a.volsync.plan.Every = "no-such-server.invalid", user, 1440
		p.Dest = t.TempDir()
		for try, wait := range []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute} {
			check, err := a.vsCheckCopyJob(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			a.vsRunCheckedPasses([]string{"D"}, false, "scheduled", &check)
			plan, now := a.vsPlanCopy(), time.Now()
			q := plan.Pairs[0]
			if q.State != "failed" || q.Reconnects != try+1 {
				t.Fatalf("user %q, try %d: %s, %d in a row, %s", user, try+1, q.State, q.Reconnects, q.Error)
			}
			if vsFailedRetryDue(plan, q, now) || !vsFailedRetryDue(plan, q, now.Add(wait)) {
				t.Fatalf("user %q, try %d: next at %s, now %s", user, try+1, q.RetryAt, now)
			}
		}
	}
}
