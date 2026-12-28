package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func trialLab(t *testing.T, method string) (*nativeLab, trialReader, *rdyStore, trialRequest) {
	t.Helper()
	x := newNativeLab()
	if method == nativeSQL {
		x.r.Choice = nativeChoice{Method: method, Database: "Sales", Group: "Main", Instance: "MSSQLSERVER", TargetInstance: "Sales"}
	} else if method == nativeExchange {
		x.r.Choice = nativeChoice{Method: method, Database: "Mailboxes 1"}
	}
	if method != trialVSS {
		if method != nativeStorage {
			x.identity = nativeIdentity{SourceID: "primary", TargetID: "secondary", ObjectID: "database-id"}
		}
		x.must(t, "review")
		x.must(t, "apply")
		x.providerState = "healthy"
		x.calls = nil
	}
	c := trialReader{now: x.c.now, read: x.c.read,
		pair: func(context.Context) (trialPair, error) {
			return trialPair{Source: "Oak", Target: "Birch", SourcePin: "source-pin", ConsoleVersion: "test", SourceVersion: "test", TargetVersion: "test"}, nil
		},
		status: func(ctx context.Context, p nativePlan, drives *vsPlan) (nativeObservation, error) {
			e, err := x.c.check(ctx, p, drives, false)
			var zero int64
			e.Remaining, e.Redo, e.Queue, e.Replay = &zero, &zero, &zero, &zero
			return e, err
		}}
	store := &rdyStore{path: filepath.Join(t.TempDir(), "readiness.json")}
	_, v := trialExample(method)
	q := trialRequest{Agent: x.r.Agent, Target: x.r.Target, Job: x.r.Job, Method: method, Action: "begin", Values: v}
	return x, c, store, q
}

func trialDo(t *testing.T, s *rdyStore, c trialReader, q *trialRequest, action string) trialView {
	t.Helper()
	q.Action = action
	v, err := s.trialAction(context.Background(), *q, c)
	if err != nil {
		t.Fatal(action, err)
	}
	q.Sequence = v.History.Sequence
	if v.History.Pending != nil {
		q.ID = v.History.Pending.ID
	}
	if v.Preview != nil {
		q.Digest = v.Preview.Digest
	}
	return v
}

func trialRefuse(t *testing.T, s *rdyStore, c trialReader, q trialRequest, action string) {
	t.Helper()
	q.Action = action
	if _, err := s.trialAction(context.Background(), q, c); err == nil {
		t.Fatal("unexpectedly accepted", action)
	}
}

func TestRecoveryTrialSavedResults(t *testing.T) {
	for _, method := range []string{nativeSQL, nativeExchange, trialVSS} {
		t.Run(method, func(t *testing.T) {
			x, c, s, q := trialLab(t, method)
			initial := trialDo(t, s, c, &q, "begin")
			if q.ID == "" || len(initial.Fields) == 0 {
				t.Fatal("missing form")
			}
			s = &rdyStore{path: s.path} // restart the console
			if trialDo(t, s, trialReader{}, &q, "history").History.Pending.ID != q.ID {
				t.Fatal("pending test lost")
			}
			trialRefuse(t, s, c, q, "finish") // missing comparison
			preview := trialDo(t, s, trialReader{}, &q, "preview")
			if preview.Preview.Outcome != "matched" {
				t.Fatal(preview.Preview)
			}
			q.Values["pair"] = "no"
			trialRefuse(t, s, c, q, "finish") // changed after preview
			q.Values["pair"] = "yes"
			x.now = x.now.Add(time.Minute)
			v := trialDo(t, s, c, &q, "finish")
			if v.History.Pending != nil || len(v.History.Results) != 1 || v.History.Results[0].Outcome != "matched" {
				t.Fatal("missing historical result")
			}
			trialRefuse(t, s, c, q, "finish")
			if method == trialVSS {
				if len(x.calls) > 0 {
					t.Fatal("the restore called a native provider")
				}
			} else if strings.Join(x.calls, ",") != "status,status" || x.detaches != 0 || x.s.Job.Status.Native == nil || x.s.Target.Plan.Native == nil {
				t.Fatal("trial changed the reservation or ran an unauthorized action", x.calls)
			}
			raw, err := os.ReadFile(s.trialPath(q.Agent, q.Job))
			if err != nil || !strings.Contains(string(raw), q.Digest) {
				t.Fatal("history not saved", err)
			}
			for _, secret := range []string{"TX1", "open-transaction", "awayInbound-01", "source-pin"} {
				if strings.Contains(string(raw), secret) {
					t.Fatal("saved raw identifiers or a pin", secret)
				}
			}
			if _, err = os.Stat(s.path); !os.IsNotExist(err) {
				t.Fatal("trial changed readiness")
			}
		})
	}
}

func TestRecoveryTrialStorageReturn(t *testing.T) {
	x, c, s, q := trialLab(t, nativeStorage)
	trialDo(t, s, c, &q, "begin")
	trialDo(t, s, c, &q, "preview")
	trialRefuse(t, s, c, q, "finish")
	if x.detaches != 0 || x.s.Target.Plan.Native == nil {
		t.Fatal("trial detached storage")
	}
	// Only the ordinary, independently authorized return path may release it.
	x.must(t, "review-return")
	x.must(t, "return")
	x.calls = nil
	trialRefuse(t, s, c, q, "finish")
	p := x.s.Target.Plan
	d := &p.Pairs[1]
	x.now = x.now.Add(10 * time.Minute)
	d.State, d.PassCount, d.LastPass, d.LastOK = "done", 2, x.now, x.now
	d.Receipt = vsNewPassReceipt(vsPassScope(p, *d), *d, x.now.Add(-11*time.Minute), x.now, false, vsCursor{})
	trialRefuse(t, s, c, q, "finish")
	d.Receipt = vsNewPassReceipt(vsPassScope(p, *d), *d, x.now.Add(-time.Minute), x.now, true, vsCursor{ID: "journal", Next: 20})
	trialRefuse(t, s, c, q, "finish")
	d.Receipt = vsNewPassReceipt(vsPassScope(p, *d), *d, x.now.Add(-time.Minute), x.now, false, vsCursor{})
	x.providerState = "partial"
	trialRefuse(t, s, c, q, "finish")
	x.providerState = "clear"
	x.fail = "wrong partition"
	trialRefuse(t, s, c, q, "finish")
	x.fail = ""
	v := trialDo(t, s, c, &q, "finish")
	if len(v.History.Results) != 1 || v.History.Results[0].Outcome != "matched" || x.detaches != 1 {
		t.Fatal(v)
	}
}

func TestRecoveryTrialHoldAndReconcile(t *testing.T) {
	for _, why := range []string{"lost reply", "unknown queue", "nonzero queue", "stale version", "new pin", "new target", "new job", "new revision", "changed while reading", "reversed", "partial hold", "old browser", "clock"} {
		t.Run(why, func(t *testing.T) {
			x, c, s, q := trialLab(t, nativeSQL)
			trialDo(t, s, c, &q, "begin")
			trialDo(t, s, c, &q, "preview")
			pair, status := c.pair, c.status
			switch why {
			case "lost reply":
				x.fail = "offline"
			case "reversed":
				x.fail = "reversed"
			case "new revision":
				x.s.Target.Plan.Native.Revision++
			case "partial hold":
				x.s.Job.Status.Native = nil
			case "old browser":
				q.Sequence--
			case "clock":
				x.now = x.now.Add(-time.Minute)
			case "new job":
				x.s.Job.Spec.Name = "replacement"
			case "new target":
				x.s.Target.Pin = "other"
			case "stale version", "new pin":
				c.pair = func(ctx context.Context) (trialPair, error) {
					v, err := pair(ctx)
					if why == "new pin" {
						v.SourcePin = "new"
					} else {
						v.TargetVersion = "old"
					}
					return v, err
				}
			case "changed while reading", "unknown queue", "nonzero queue":
				c.status = func(ctx context.Context, p nativePlan, drives *vsPlan) (nativeObservation, error) {
					e, err := status(ctx, p, drives)
					if why == "unknown queue" {
						e.Redo = nil
					} else if why == "nonzero queue" {
						*e.Redo = 2
					} else {
						x.s.Target.Plan.Pairs[1].Dest = "Z:\\"
					}
					return e, err
				}
			}
			trialRefuse(t, s, c, q, "finish")
			h, err := s.trials(q.Agent, q.Job)
			if err != nil || h.Pending == nil || h.Sequence != 1 || len(h.Results) != 0 || x.detaches != 0 || x.s.Target.Plan.Native == nil {
				t.Fatal("failed observation changed history or released a hold", err)
			}
			x.now = h.Pending.Started.Add(time.Minute)
			q.Sequence = h.Sequence
			v := trialDo(t, s, trialReader{now: c.now}, &q, "end")
			if v.History.Results[0].Outcome != "incomplete" || x.s.Target.Plan.Native == nil {
				t.Fatal("offline exit failed")
			}
		})
	}
}

func TestRecoveryTrialCorruptRecordAndSaveConflict(t *testing.T) {
	_, c, s, q := trialLab(t, trialVSS)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.trialAction(context.Background(), q, c); errs <- err }()
	}
	wg.Wait()
	a, b := <-errs, <-errs
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, errTrialChanged) {
		t.Fatal("concurrent starts", a, b)
	}
	trialDo(t, s, c, &q, "history")
	q.Values["state"] = "failed"
	trialDo(t, s, c, &q, "preview")
	path := s.trialPath(q.Agent, q.Job)
	if err := os.Mkdir(path+".new", 0700); err != nil {
		t.Fatal(err)
	}
	trialRefuse(t, s, c, q, "finish")
	if h, err := s.trials(q.Agent, q.Job); err != nil || h.Pending == nil || len(h.Results) != 0 {
		t.Fatal("failed save consumed test", err)
	}
	if err := os.Remove(path + ".new"); err != nil {
		t.Fatal(err)
	}
	if v := trialDo(t, s, c, &q, "finish"); v.History.Results[0].Outcome != "review" {
		t.Fatal("ignored failed writer")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := strings.Replace(string(raw), "review", "matched", 1)
	if string(raw) == corrupt {
		t.Fatal("missing result")
	}
	if err = os.WriteFile(path, []byte(corrupt), 0600); err != nil {
		t.Fatal(err)
	}
	trialRefuse(t, s, c, q, "begin")
	after, err := os.ReadFile(path)
	if err != nil || string(after) != corrupt {
		t.Fatal("overwrote corrupt history")
	}
}
