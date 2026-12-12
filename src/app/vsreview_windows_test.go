package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func reviewFixture() *vsReview {
	plan := &vsPlan{Source: "example", Job: "job", Agent: "agent", SystemMethod: "files", Pairs: []vsPair{{Letter: "C", System: true, Dest: `C:\Moved server\C\`, State: "done", LastOK: time.Now()}, {Letter: "D", Dest: `X:\`, State: "running"}}}
	return &vsReview{plan: plan, report: vsReviewReport{ID: "check", Agent: plan.Agent, Job: plan.Job, Drives: map[string]int{}, Running: true}}
}

func TestVSReviewStatusAndCancelLeaveCopyAlone(t *testing.T) {
	v := reviewFixture()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v.cancel = cancel
	a := new(application)
	a.volsync.loaded = true
	a.volsync.running = true
	a.volsync.plan = v.plan
	a.volsync.review = v
	request := func(action, job, id, confirm string) int {
		w := httptest.NewRecorder()
		a.vsReviewRequest(w, action, "agent", job, id, confirm)
		return w.Code
	}
	if request("reviewStatus", "job", "check", "") != 200 || request("reviewCancel", "other", "check", "") != 409 || request("reviewCancel", "job", "stale", "") != 409 || ctx.Err() != nil {
		t.Fatal("accepted unrelated check")
	}
	if request("reviewCancel", "job", "check", "") != 200 || ctx.Err() == nil || !a.volsync.running || a.volsync.verifying {
		t.Fatal("cancel changed copy state")
	}
	now := time.Now()
	v.report.Finished = &now
	v.report.Running = false
	v.report.Eligible = 1
	if request("reviewRepair", "job", "check", "Repair listed permissions") != 409 {
		t.Fatal("repair during copying")
	}
	a.volsync.running = false
	if request("reviewRepair", "job", "check", "") != 409 {
		t.Fatal("repair without consent")
	}
	if request("reviewRepair", "job", "other", "Repair listed permissions") != 409 {
		t.Fatal("wrong report")
	}
	old := now.Add(-time.Hour)
	v.report.Finished = &old
	if request("reviewRepair", "job", "check", "Repair listed permissions") != 409 {
		t.Fatal("expired report")
	}
}

func TestVSReviewChangesAndBounds(t *testing.T) {
	v := reviewFixture()
	live := *v.plan
	live.Pairs = append([]vsPair(nil), live.Pairs...)
	if !vsReviewCurrent(v.plan, &live) || vsReviewPending(live.Pairs[0]) || !vsReviewPending(live.Pairs[1]) {
		t.Fatal("wrong initial state")
	}
	live.Pairs[0].WatchStatus = &vsWatchStatus{Pending: 2}
	if vsReviewCurrent(v.plan, &live) {
		t.Fatal("missed pending changes")
	}
	live.Pairs[0].Dest = `Q:\`
	if vsSameTargets(v.plan, &live) {
		t.Fatal("wrong destination")
	}
	src := vsShares{map[string][]string{"Data$": {`Path=D:\Data`}}, map[string]string{"DATA$": "source"}}
	dst := vsShares{src.Definitions, map[string]string{"DATA$": "different"}}
	if err := v.compareShares(src, dst); err != nil {
		t.Fatal(err)
	}
	if v.report.Differences != 1 || v.report.Eligible != 0 || !strings.Contains(v.report.Rows[0].Detail, "permissions") {
		t.Fatal(v.report)
	}
	v.plan.Pairs[0].State = "running"
	v.compareShares(src, dst)
	if v.report.Pending != 1 {
		t.Fatal("in-flight share reported as settled")
	}
	for i := 0; i < 505; i++ {
		v.record("D", "item", "Pending", "missing", nil)
	}
	if !v.report.Partial || v.report.Omitted != 7 || len(v.report.Rows) != 500 || v.report.Checked != 507 {
		t.Fatal("unbounded findings")
	}
}

func TestVSReviewLiveReadDoesNotRepair(t *testing.T) {
	if !isAdministrator() {
		t.Skip("Windows audit privilege required")
	}
	src, dst := t.TempDir(), t.TempDir()
	for _, base := range []string{src, dst} {
		if e := os.WriteFile(filepath.Join(base, "item"), []byte("sample"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	err := vsSecuritySession(func() error {
		path := filepath.Join(src, "item")
		sd, e := windows.SecurityDescriptorFromString("D:P(A;;FA;;;BA)(A;;FA;;;SY)(A;;FR;;;WD)")
		if e != nil {
			return e
		}
		acl, _, e := sd.DACL()
		if e != nil {
			return e
		}
		if e = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); e != nil {
			return e
		}
		s, _, e := vsReviewRead(path)
		if e != nil {
			return e
		}
		defer windows.CloseHandle(s)
		d, _, e := vsReviewRead(filepath.Join(dst, "item"))
		if e != nil {
			return e
		}
		defer windows.CloseHandle(d)
		from, e := vsReviewKey(s)
		if e != nil {
			return e
		}
		to, e := vsReviewKey(d)
		if e != nil {
			return e
		}
		if !strings.Contains(vsReviewDiff(from, to), "access") || vsReviewHash(from) == vsReviewHash(to) {
			t.Error("missed changed access")
		}
		if e = os.Rename(filepath.Join(dst, "item"), filepath.Join(dst, "copy")); e != nil {
			return e
		}
		after, e := vsReviewKey(d)
		if e != nil {
			return e
		}
		if after != to {
			t.Error("verification changed security")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
