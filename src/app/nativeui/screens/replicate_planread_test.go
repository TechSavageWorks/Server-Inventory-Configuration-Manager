package screens

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type planReadAPI struct {
	rpAPI
	err error
}

func (a *planReadAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/repl/volsync?target=") {
		if a.err != nil {
			return a.err
		}
	}
	return a.rpAPI.Get(ctx, path, out)
}

// The details of a job whose target cannot be read say why, and stop saying it
// once the target answers (#rpPlanReadStatus).
func TestJobDetailsSayWhyThePlanCannotBeRead(t *testing.T) {
	r, _, _, q := newRpTest(t)
	why := "the target pairing code could not be read; add or install the target service again"
	api := &planReadAPI{err: errors.New(why)}
	r.api = api
	r.list.Selected = "j|a1|j1"
	r.showPane()
	r.readPlan("t1")
	q.drain(func() bool { return strings.Contains(hbTexts(r.body), why) })
	if !r.planReadW.bad {
		t.Error("not in red")
	}
	r.readPlan("t1")
	if r.planReads["t1"].asking {
		t.Error("read again at once")
	}
	api.err = nil
	r.planReads["t1"].at = r.planReads["t1"].at.Add(-rpPlanEvery)
	r.readPlan("t1")
	q.drain(func() bool { return !strings.Contains(hbTexts(r.body), why) })
}

// A files-only job's menu stands in the page's order.
func TestReplicateMenuOrderOfAFileJob(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	var acts []rowAct
	for _, l := range []string{"Failover monitoring…", "Application recovery tests…", "Extend target drive…", "Native replication…", "Show log", "Cut over…", "Recovery trends…", "Sync now"} {
		acts = append(acts, rowAct{label: l})
	}
	var got []string
	for _, a := range r.menuOrder("j|a1|j1", acts) {
		got = append(got, a.label)
	}
	if s := strings.Join(got, " | "); s != "Sync now | Recovery trends… | Native replication… | Extend target drive… | Show log | Application recovery tests… | Failover monitoring… | Cut over…" {
		t.Error(s)
	}
}
