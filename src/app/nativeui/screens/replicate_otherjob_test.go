package screens

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// replaceAPI refuses to read a second server's drives until it is told to
// replace the first one's.
type replaceAPI struct {
	rpFilesAPI
	reads []map[string]any
}

func (a *replaceAPI) Post(ctx context.Context, path string, body, out any) error {
	if m, _ := body.(map[string]any); m["action"] == "read" {
		c := map[string]any{}
		for k, v := range m {
			c[k] = v
		}
		a.reads = append(a.reads, c)
		if m["replace"] != true {
			return errors.New("The drives of SQL01 are set up on this target. Reading web03.example.com replaces them.")
		}
		return nil
	}
	return a.rpFilesAPI.Post(ctx, path, body, out)
}

// Rules 486 and 487: a target set up for another job's server shows none of
// that server's drives, and reading another server's drives asks first.
func TestTargetHoldsAnotherJobsDrives(t *testing.T) {
	rpMotionOff(t)
	api := &replaceAPI{}
	r := NewReplicate(api)
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 6, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	r.ctx = &u.Ctx
	e := r.openEditor("a4", nil)
	e.setTarget(true)
	e.localFolder.SetValue(`D:\Replicas`)
	q.drain(func() bool { return e.disks != nil && e.fv.at[""] != nil })

	pl := e.fv.at[""].Plan
	if e.formPlan() != pl {
		t.Fatal("the job's own plan is not on its form")
	}
	pl.Agent, pl.Job, pl.Source, pl.SystemMethod = "a1", "j1", "SQL01", "files"
	e.fv.render()
	if e.formPlan() != nil || e.sysFiles("auto") || e.howMode("auto") != "auto" {
		t.Fatal("another job's plan decides this job's drives")
	}
	if !hasText(e.fv.table, "This target is set up for the drives of SQL01, in another job.") {
		t.Fatal("the form does not say whose drives the target holds")
	}
	if !e.fv.forget.Disabled || !e.fv.stopBtn.Disabled || !e.fv.final.Disabled || !e.fv.keep.Disabled || e.fv.read.Disabled || !e.fv.why.Hidden {
		t.Fatal("another job's drive copy can be changed here")
	}
	e.fv.sysChoose(&rpDiskPick{On: true, How: "auto"}, "sysfiles")
	if !strings.Contains(e.fv.sysErr, "drives of SQL01, in another job") {
		t.Fatalf("system drive: %q", e.fv.sysErr)
	}

	e.fv.source.SetValue("web03.example.com")
	e.fv.readDrives()
	q.drain(func() bool { return findButtonUI(u, "Replace them") != nil })
	if len(api.reads) != 1 {
		t.Fatalf("%d reads before the answer", len(api.reads))
	}
	findButtonUI(u, "Replace them").OnClick()
	q.drain(func() bool { return len(api.reads) == 2 })
	if m := api.reads[1]; m["replace"] != true || m["source"] != "web03.example.com" || m["agent"] != "a4" {
		t.Fatalf("read %v", m)
	}
}

// A live cutover that failed and was then rolled back reads as rolled back.
func TestAFailedCutoverRolledBackSaysSo(t *testing.T) {
	r, _, _, _, _ := newCpTest(t, true)
	cv := &LcView{Agent: "a1", Job: "j1", Error: "The copy stopped.", RolledBack: "2026-12-21T15:30:00Z",
		Steps: []LcStep{{ID: "drives", Title: "Final copy", State: "failed"}}}
	c := r.lcTimeline(cv, lcOpts{Agent: "a1"})
	if hasText(c, "Cut over stopped") || !hasText(c, "the old server runs again") {
		t.Fatal("a rolled-back cutover still reads as stopped")
	}
}
