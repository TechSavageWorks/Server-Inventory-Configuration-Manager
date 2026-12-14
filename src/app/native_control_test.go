package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Exercise the real coordinator and saved target state with two synthetic
// inventories. Provider callbacks cannot reach a network or invoke Windows.
type nativeLab struct {
	c                       nativeControl
	now                     time.Time
	s                       nativeSnapshot
	r                       nativeRequest
	providerState           string
	starts, detaches, reads int
	calls                   []string
	fail                    string
	identity                nativeIdentity
}

func newNativeLab() *nativeLab {
	x := &nativeLab{now: time.Unix(1700000000, 0).UTC(), providerState: "clear", identity: nativeIdentity{SourceID: "src", TargetID: "dst", SourceLogID: "log1", TargetLogID: "log2"}}
	x.s.Source = rtTestFacts("ServerDatacenter", 20348, true)
	x.s.Target.Facts = rtTestFacts("ServerStandard", 20348, true)
	for i, f := range []*rtFacts{&x.s.Source, &x.s.Target.Facts} {
		f.Computer = []string{"Oak", "Birch"}[i]
		f.DNSName = f.Computer + ".corp.example.com"
		f.NativeVersion = 1
		f.SQL = []string{"SQL Server (default instance)", "SQL Server (Sales)"}
		f.Exchange = true
	}
	x.s.Target.Facts.Volumes[1].Letter = "X"
	x.s.Target.Pin = strings.Repeat("A", 64)
	x.s.Job = replJobView{Spec: replJobSpec{ID: "job1", Name: "Sales", FilesOnly: true, Receiver: replReceiverLink{Thumbprint: x.s.Target.Pin}}, Status: replJobStatus{State: replStatePaused}}
	x.s.Target.Pin = vmNormalizeThumbprint(x.s.Target.Pin)
	x.s.Target.Plan = &vsPlan{Agent: "src", Job: "job1", Source: "Oak", Paused: true, Every: 5, Pairs: []vsPair{
		{Letter: "C", Dest: `C:\Stage`, System: true},
		{Letter: "D", Dest: `X:\`, LastOK: x.now, FinalOK: false, WatchStatus: &vsWatchStatus{}},
	}}
	x.r = nativeRequest{Action: "review", Agent: "src", Target: "dest", Job: "job1", Choice: nativeChoice{Method: nativeStorage, Drive: "D", SourceLog: "L", TargetLog: "L"}}
	x.c = nativeControl{reviews: &nativeReviews{}, now: func() time.Time { return x.now }, read: func(ctx context.Context) (nativeSnapshot, error) { return x.s, nil },
		source: func(_ context.Context, c nativeTransition) error {
			x.calls = append(x.calls, "source:"+c.To)
			if x.fail == "source" {
				return errors.New("lost agent")
			}
			if c.To == "held" {
				x.s.Job.Status.Native = &c.Plan
			} else {
				x.s.Job.Status.Native = nil
			}
			return nil
		},
		target: func(_ context.Context, c nativeTransition) error {
			x.calls = append(x.calls, "target:"+c.To)
			return nativePersistTarget(x.s.Target.Plan, c, x.now, func() error {
				if x.fail == "save-"+c.To {
					return errors.New("full disk")
				}
				return nil
			})
		},
		provider: x.provider,
	}
	return x
}

func (x *nativeLab) provider(_ context.Context, op string, p nativePlan) (nativeObservation, error) {
	x.calls = append(x.calls, op)
	e := nativeObservation{nativeIdentity: x.identity, State: x.providerState, SourceDrives: []string{"S"}, TargetDrives: []string{"S"}}
	switch op {
	case "check":
		e.State = "ready"
		if x.fail == "check" {
			return e, errors.New("provider unavailable")
		}
		if x.fail == "database drive" {
			e.TargetDrives = []string{"X"}
		}
		if x.fail == "missing drive" {
			e.SourceDrives = nil
		}
	case "start":
		if x.s.Job.Status.Native == nil || x.s.Target.Plan.Native == nil || *x.s.Job.Status.Native != p || x.s.Target.Plan.Native.Plan != p {
			panic("provider called before both reservations")
		}
		x.starts++
		switch x.fail {
		case "preflight":
			return e, errNativeNotStarted
		case "timeout":
			return e, errors.New("lost reply")
		case "partial":
			x.providerState = "partial"
			return e, errors.New("only the first group exists")
		case "after":
			x.providerState = "copying"
			return e, errors.New("lost reply")
		default:
			x.providerState = "copying"
		}
	case "status":
		x.reads++
		if x.fail == "reversed" {
			return e, errors.New("the destination is now primary")
		}
		if x.fail == "wrong partition" {
			e.TargetID = "reused"
		}
		if x.fail == "unknown" {
			e.State = "unknown"
		}
		if x.fail == "offline" {
			return e, errors.New("unreachable")
		}
	case "detach":
		x.detaches++
		if p.Method != nativeStorage {
			panic("attempted database removal")
		}
		if x.fail == "detach" {
			return e, errors.New("still paired")
		}
		if x.fail != "mount" {
			x.providerState = "clear"
		}
	default:
		panic("unknown invocation " + op)
	}
	return e, nil
}

func (x *nativeLab) act(action string) (nativeResponse, error) {
	r := x.r
	r.Action = action
	return x.c.run(context.Background(), r)
}
func (x *nativeLab) must(t *testing.T, action string) nativeResponse {
	t.Helper()
	v, err := x.act(action)
	if err != nil {
		t.Fatalf("%s: %v, calls %v", action, err, x.calls)
	}
	if v.Token != "" {
		x.r.Token = v.Token
		x.r.Acknowledge = true
		x.r.Confirm = v.Plan.Target
	}
	return v
}

func TestNativeStorageSetupAndVerifiedReturn(t *testing.T) {
	x := newNativeLab()
	m := x.must(t, "options").Menu
	if !m.Paused || len(m.Drives) != 2 || m.Drives[0].Reason == "" || m.Drives[1].Reason != "" || m.Drives[1].Destination != "X" || x.starts != 0 {
		t.Fatalf("%+v", m)
	}
	v := x.must(t, "review")
	if len(v.Token) != 32 || v.Held || x.s.Target.Plan.Native != nil || x.s.Job.Status.Native != nil || x.starts != 0 {
		t.Fatal("review changed state")
	}
	v = x.must(t, "apply")
	if v.State != "copying" || v.CanReturn || !v.Held || x.starts != 1 {
		t.Fatal(v)
	}
	if got := strings.Join(x.calls, ","); got != "check,check,target:setting-up,source:held,start,status,target:active" {
		t.Fatal(got)
	}
	if _, err := x.act("apply"); err == nil || x.starts != 1 {
		t.Fatal("reused approval")
	}
	if _, err := x.act("review-return"); err == nil {
		t.Fatal("released while initial copy running")
	}
	if vsReadyForPrepare(x.s.Target.Plan) != nativeHeld || vsWatchCandidate(x.s.Target.Plan, x.s.Target.Plan.Pairs[1], x.now) {
		t.Fatal("started other work during reservation")
	}
	var runner lcRunner
	if err := runner.Begin("src", "job1", x.s.Target.Plan, x.now); err == nil {
		t.Fatal("started cutover")
	}
	// Restart the console and reload the target from JSON.
	b, _ := json.Marshal(x.s.Target.Plan)
	x.s.Target.Plan = nil
	if err := json.Unmarshal(b, &x.s.Target.Plan); err != nil {
		t.Fatal(err)
	}
	vsNormalizeLoadedPlan(x.s.Target.Plan)
	x.c.reviews = &nativeReviews{}
	x.providerState = "healthy"
	if v = x.must(t, "options"); !v.CanReturn || v.State != "healthy" {
		t.Fatal(v)
	}
	x.must(t, "review-return")
	v = x.must(t, "return")
	d := x.s.Target.Plan.Pairs[1]
	if v.State != "files" || x.detaches != 1 || x.s.Job.Status.Native != nil || x.s.Target.Plan.Native != nil ||
		!x.s.Target.Plan.Paused || !d.LastOK.IsZero() || d.WatchStatus != nil || d.FinalOK || d.Dest != `X:\` || x.s.Target.Plan.Every != 5 {
		t.Fatal("old comparison left trusted, schedule lost or pause released", v, x.s.Target.Plan)
	}
}

func TestNativeRefusesStalePlanAndUnsafeDestinations(t *testing.T) {
	cases := map[string]func(*nativeLab){
		"older agent":     func(x *nativeLab) { x.s.Source.NativeVersion = 0 },
		"wrong member":    func(x *nativeLab) { x.s.Source.DNSName = "uncertain.corp.example.com" },
		"other domain":    func(x *nativeLab) { x.s.Source.Domain = "other" },
		"unknown target":  func(x *nativeLab) { x.s.Target.Pin = "" },
		"different job":   func(x *nativeLab) { x.s.Target.Plan.Job = "j2" },
		"busy":            func(x *nativeLab) { x.s.Target.Busy = true },
		"resumed":         func(x *nativeLab) { x.s.Job.Status.State = replStateIdle },
		"source schedule": func(x *nativeLab) { x.s.Job.Spec.CutoverAt = &x.now },
		"target resumed":  func(x *nativeLab) { x.s.Target.Plan.Paused = false },
		"unknown state":   func(x *nativeLab) { x.s.Target.Plan.JobUnavailable = true },
		"drive in use":    func(x *nativeLab) { x.s.Target.Plan.Pairs[1].State = "running" },
		"other system":    func(x *nativeLab) { x.s.Target.Facts.Volumes[1].System = true },
		"system":          func(x *nativeLab) { x.s.Target.Plan.Pairs[1].System = true },
		"folder":          func(x *nativeLab) { x.s.Target.Plan.Pairs[1].Dest = `X:\Mapped` },
		"rebind":          func(x *nativeLab) { x.s.Target.Plan.Pairs[1].Dest = `L:\` },
		"log used": func(x *nativeLab) {
			x.s.Target.Plan.Pairs = append(x.s.Target.Plan.Pairs, vsPair{Letter: "L", Dest: `L:\`})
		},
		"job changed":      func(x *nativeLab) { x.s.Job.Spec.Name = "changed" },
		"source ID":        func(x *nativeLab) { x.identity.SourceID = "other" },
		"target ID":        func(x *nativeLab) { x.identity.TargetID = "other" },
		"log ID":           func(x *nativeLab) { x.identity.TargetLogID = "other" },
		"failed preflight": func(x *nativeLab) { x.fail = "check" },
		"reserve failed":   func(x *nativeLab) { x.fail = "save-setting-up" },
		"expired":          func(x *nativeLab) { x.now = x.now.Add(6 * time.Minute) },
		"wrong name":       func(x *nativeLab) { x.r.Confirm = x.s.Source.DNSName },
		"no consent":       func(x *nativeLab) { x.r.Acknowledge = false },
		"another console":  func(x *nativeLab) { x.c.reviews = &nativeReviews{} },
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			x := newNativeLab()
			x.must(t, "review")
			f(x)
			if _, err := x.act("apply"); err == nil || x.starts != 0 || x.s.Job.Status.Native != nil || x.s.Target.Plan.Native != nil {
				t.Fatalf("started with %s: %v", name, x.calls)
			}
		})
	}
}

func TestNativeSetupFailureAndFallback(t *testing.T) {
	for _, failure := range []string{"source", "preflight", "partial", "timeout", "after", "offline", "unknown", "wrong partition", "reversed"} {
		t.Run(failure, func(t *testing.T) {
			x := newNativeLab()
			x.must(t, "review")
			x.fail = failure
			got := x.must(t, "apply")
			if failure == "preflight" {
				if got.State != "files" || x.s.Target.Plan.Native != nil || !x.s.Target.Plan.Paused || x.s.Job.Status.Native != nil {
					t.Fatal(got)
				}
				return
			}
			if !got.Held || x.s.Target.Plan.Native == nil || !x.s.Target.Plan.Paused || x.detaches != 0 || x.starts > 1 {
				t.Fatal(got, x.calls)
			}
			if failure == "after" && got.State != "copying" {
				t.Fatal("lost successful reply", got)
			}
			if failure == "source" && x.starts != 0 {
				t.Fatal("unconfirmed pause")
			}
			if failure == "partial" || failure == "source" || failure == "timeout" {
				x.fail = ""
				x.must(t, "review-return")
				got = x.must(t, "return")
				if got.State != "files" || x.s.Target.Plan.Native != nil || x.s.Job.Status.Native != nil {
					t.Fatal(got)
				}
			} else if _, err := x.act("review-return"); err == nil {
				t.Fatal("ambiguous removal", x.calls)
			}
		})
	}
}

func TestNativeReturnRefusesChangedOwnershipOrIncompleteCleanup(t *testing.T) {
	for _, failure := range []string{"wrong partition", "offline", "reversed", "detach", "mount", "unknown", "save-", "source"} {
		t.Run(failure, func(t *testing.T) {
			x := newNativeLab()
			x.must(t, "review")
			x.must(t, "apply")
			x.providerState = "healthy"
			x.must(t, "review-return")
			x.fail = failure
			v, err := x.act("return")
			if err == nil && !v.Held || x.s.Target.Plan.Native == nil || !x.s.Target.Plan.Paused {
				t.Fatal(v, x.calls)
			}
			if (failure == "wrong partition" || failure == "reversed" || failure == "unknown") && x.detaches != 0 {
				t.Fatal("changed provider was touched")
			}
			if failure == "save-" || failure == "source" {
				x.now = x.now.Add(time.Hour)
				x.fail = ""
				x.must(t, "review-return")
				if v = x.must(t, "return"); v.Held || x.detaches != 1 {
					t.Fatal("repeated removal", x.calls)
				}
			}
		})
	}
}

func TestNativeSourcePauseOverPairedChannelSurvivesRestart(t *testing.T) {
	a, p, _, recv, _ := replTestSetup(t)
	spec := replTestSpec(recv)
	spec.Disks = nil
	spec.FilesOnly = true
	j, err := a.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Action(j.Spec.ID, "pause"); err != nil {
		t.Fatal(err)
	}
	key := replNewAgentKey()
	cert, thumb, err := replAgentCertificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server, err := startReplAgentServer("127.0.0.1:0", a, replAgentConfig{KeyHash: replKeyHash(key)}, cert, thumb, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	client, err := newReplAgentClient("127.0.0.1:"+strconv.Itoa(server.Port()), thumb, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	jobs, err := client.Jobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	x := newNativeLab()
	plan := *x.must(t, "review").Plan
	plan.Job = j.Spec.ID
	plan.JobRevision = replRehearsalRequest(jobs.Jobs[0]).Revision
	if err = client.nativePause(ctx, nativeTransition{Plan: plan, To: "held"}); err != nil {
		t.Fatal(err)
	}
	again, err := newReplAgent(a.dir, p)
	if err != nil {
		t.Fatal(err)
	}
	again.Tick()
	for _, action := range []string{"cutover", "resume", "run", "delete", "shutdown", "pause-consistent"} {
		if err = again.Action(plan.Job, action); err == nil {
			t.Fatal(action)
		}
	}
	when := time.Now().Add(time.Hour)
	if err = again.Schedule(plan.Job, &when); err == nil {
		t.Fatal("schedule")
	}
	if _, err = again.SaveJob(j.Spec); err == nil {
		t.Fatal("edit")
	}
	other := plan
	other.TargetID = "new"
	if err = again.nativePause(nativeTransition{Plan: other, From: "held"}); err == nil {
		t.Fatal("wrong hold")
	}
	if err = again.nativePause(nativeTransition{Plan: plan, From: "held"}); err != nil {
		t.Fatal(err)
	}
	if v := again.Jobs()[0]; v.Status.Native != nil || v.Status.State != replStatePaused {
		t.Fatal(fmt.Sprint(v.Status.State))
	}
}

func TestNativeApplicationCopiesDoNotOverwriteMappedDrivesOrRemoveMembership(t *testing.T) {
	for _, choice := range []nativeChoice{
		{Method: nativeSQL, Database: "Sales", Group: "Main", Instance: "MSSQLSERVER", TargetInstance: "Sales"},
		{Method: nativeExchange, Database: "Mailboxes 1"},
	} {
		t.Run(choice.Method, func(t *testing.T) {
			x := newNativeLab()
			x.r.Choice = choice
			x.identity = nativeIdentity{SourceID: "primary", TargetID: "secondary", ObjectID: "group-database-path-hash"}
			for _, f := range []string{"database drive", "missing drive"} {
				x.fail = f
				if _, err := x.act("review"); err == nil || x.starts != 0 {
					t.Fatal(f)
				}
			}
			x.fail = ""
			x.must(t, "review")
			x.identity.ObjectID = "new database"
			if _, err := x.act("apply"); err == nil || x.starts != 0 {
				t.Fatal("database changed")
			}
			x.must(t, "review")
			if v := x.must(t, "apply"); !v.Held || v.State != "copying" {
				t.Fatal(v)
			}
			if _, err := x.act("review-return"); err == nil {
				t.Fatal("handed off without synchronization")
			}
			x.providerState = "healthy"
			x.must(t, "review-return")
			v := x.must(t, "return")
			if x.detaches != 0 || x.starts != 1 || v.State != "files" || !x.s.Target.Plan.Paused || x.s.Target.Plan.Pairs[1].LastOK.IsZero() {
				t.Fatal("unexpected application or file change", v, x.calls)
			}
		})
	}
}

func TestNativeChoiceIsDataOnly(t *testing.T) {
	for _, name := range []string{"", "a; stop", "b'", "*", "db]", "db\nfile", "db/remote", strings.Repeat("a", 129)} {
		for _, kind := range []string{nativeSQL, nativeExchange} {
			p := nativeChoice{Method: kind, Database: name}
			if kind == nativeSQL {
				p.Group = "Group"
				p.Instance = "A"
				p.TargetInstance = "B"
			}
			if p.valid() {
				t.Fatal(name)
			}
		}
	}
	for _, host := range []string{"", "host", "oak;other", "http://box.corp.example", "a\\b.example", "host..example", "my.example:334"} {
		if nativeHost(host) {
			t.Fatal(host)
		}
	}
}

func TestNativeApprovalOnlyOnceAndNoPartialTargetSave(t *testing.T) {
	x := newNativeLab()
	v := x.must(t, "review")
	req := x.r
	req.Action = "apply"
	results := make(chan error, 8)
	for i := 0; i < cap(results); i++ {
		go func() { _, err := x.c.reviews.take(req, x.now); results <- err }()
	}
	count := 0
	for i := 0; i < cap(results); i++ {
		if <-results == nil {
			count++
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
	p := x.s.Target.Plan
	old, _ := json.Marshal(p)
	change := nativeTransition{Plan: *v.Plan, To: "setting-up"}
	if err := nativePersistTarget(p, change, x.now, func() error { return errors.New("full") }); err == nil {
		t.Fatal("failed save accepted")
	}
	after, _ := json.Marshal(p)
	if string(old) != string(after) {
		t.Fatal("changed on refusal")
	}
}

func TestNativeAbandonedReturnHasOneOwner(t *testing.T) {
	x := newNativeLab()
	x.must(t, "review")
	x.must(t, "apply")
	x.providerState = "healthy"
	ctx := context.Background()
	stale, err := x.c.move(ctx, *x.s.Target.Plan.Native, "returning")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = x.c.move(ctx, stale, "returning"); err == nil {
		t.Fatal("claimed an in-progress return")
	}
	if _, err = x.act("review-return"); err == nil {
		t.Fatal("reviewed an in-progress return")
	}
	x.now = x.now.Add(nativeHoldWindow + time.Second)
	x.must(t, "review-return")
	// A second console recovers the same phase while the first review
	// dialog is open. The first console must not be able to complete it.
	current, err := x.c.move(ctx, stale, "returning")
	if err != nil || current.Revision == stale.Revision {
		t.Fatal("missing recovery revision", err)
	}
	if _, err = x.act("return"); err == nil || x.detaches != 0 {
		t.Fatal("stale approval detached the copy")
	}
	if _, err = x.c.move(ctx, stale, "attention"); err == nil {
		t.Fatal("late error changed the new reservation")
	}
	if _, err = x.c.finish(ctx, x.r, stale, "late success"); err == nil || x.s.Job.Status.Native == nil || x.s.Target.Plan.Native == nil {
		t.Fatal("late completion released a newer pause")
	}
	if _, err = x.c.attention(ctx, current, errors.New("provider unavailable")); err != nil {
		t.Fatal(err)
	}
	x.must(t, "review-return")
	if v := x.must(t, "return"); v.Held || v.State != "files" || x.detaches != 1 {
		t.Fatal("failed to recover the current reservation", v)
	}
}
