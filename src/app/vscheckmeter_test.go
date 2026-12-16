package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Rule 300: the permission check reports a live count, throttled.
func TestCheckMeterThrottlesAndSaysFolders(t *testing.T) {
	now := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	var reports, logs []string
	m := &vsCheckMeter{Letter: "E", TotalFolders: 10000, TotalItems: 50000, Now: func() time.Time { return now },
		Report: func(d string) { reports = append(reports, d) }, Log: func(l string) { logs = append(logs, l) }}
	m.Start()
	ctx := vsWithMeter(context.Background(), m)
	for i := 0; i < 1000; i++ {
		now = now.Add(time.Millisecond) // 1 s for 1000 folders
		vsMeterOf(ctx).Tick(true)
	}
	if len(reports) != 0 {
		t.Fatalf("reported before two seconds: %q", reports)
	}
	for i := 0; i < 1000; i++ {
		now = now.Add(time.Millisecond)
		vsMeterOf(ctx).Tick(true)
	}
	if len(reports) != 1 {
		t.Fatalf("one report after two seconds: %q", reports)
	}
	want := "2,000 of about 10,000 folders checked, 1,000 a second, 2 seconds so far, about 8 seconds left"
	if reports[0] != want {
		t.Fatalf("detail %q, want %q", reports[0], want)
	}
	if len(logs) != 0 {
		t.Fatalf("logged too soon: %q", logs)
	}
	now = now.Add(time.Minute)
	m.Tick(true)
	if len(logs) != 1 || !strings.HasPrefix(logs[0], "Permissions on E: ") {
		t.Fatalf("log line: %q", logs)
	}
	if s := m.Summary(now); !strings.HasPrefix(s, "2,001 folders checked in 1 minute") {
		t.Fatalf("summary %q", s)
	}
	// A file counted: items, and the items total.
	m.Tick(false)
	if m.Unit() != "items" || !strings.Contains(m.Detail(now), "of about 50,000 items") {
		t.Fatalf("items: %q", m.Detail(now))
	}
	// Past the last pass's total: no estimate.
	m.TotalItems = 10
	if d := m.Detail(now); strings.Contains(d, "left") || strings.Contains(d, "of about") {
		t.Fatalf("no estimate past the total: %q", d)
	}
	// A hidden meter does not count.
	vsMeterOf(vsWithoutMeter(ctx)).Tick(true)
	if m.Count() != 2002 {
		t.Fatalf("count %d", m.Count())
	}
	var nilMeter *vsCheckMeter
	nilMeter.Tick(true)
	if vsMeterOf(context.Background()) != nil || nilMeter.Detail(now) != "" {
		t.Fatal("nil meter")
	}
}

func TestCheckMeterTextAndTotals(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", 42000000: "42,000,000", -1234: "-1,234"} {
		if got := vsGroupDigits(n); got != want {
			t.Fatalf("%d: %q", n, got)
		}
	}
	for d, want := range map[time.Duration]string{time.Second: "1 second", 45 * time.Second: "45 seconds", 12 * time.Minute: "12 minutes", 2*time.Hour + 5*time.Minute: "2 hours 5 minutes", time.Hour: "1 hour", 27 * time.Hour: "1 day 3 hours", 48 * time.Hour: "2 days"} {
		if got := vsSpanText(d); got != want {
			t.Fatalf("%v: %q want %q", d, got, want)
		}
	}
	if f, i := vsMeterTotals(vsPair{Dirs: 10, Files: 90}); f != 10 || i != 100 {
		t.Fatalf("totals %d %d", f, i)
	}
	if f, i := vsMeterTotals(vsPair{Files: 90}); f != 0 || i != 0 {
		t.Fatalf("unknown folders: %d %d", f, i)
	}
	var q vsPair
	var sum vsRobocopySummary
	sum.Found, sum.Dirs[0], sum.Files[0] = true, 7, 70
	vsApplyPassCounts(&q, sum, vsSnapResult{}, vsPassResult{State: "done"})
	if q.Dirs != 7 || q.Files != 70 {
		t.Fatalf("pass counts keep the folder total: %+v", q)
	}
	d := lcDrivesWithChecks([]lcDrive{{Letter: "E"}, {Letter: "D"}}, []lcCheck{{ID: "permissions", Letter: "E", State: "running", Detail: "5 folders checked"}, {ID: "shares", State: "passed"}})
	if d[0].PermissionsState != "running" || d[0].Permissions != "5 folders checked" || d[1].PermissionsState != "" {
		t.Fatalf("drive checks: %+v", d)
	}
}
