//go:build windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tripStandardGrant(t *testing.T, back bool) (bootParcel, replJobSpec, *clientAccess, time.Time) {
	t.Helper()
	p, spec, now := bootExample(t)
	spec.Disks[0].Source, spec.Disks[0].Target = "0", "disk-0"
	spec.FullReadAtCutover, spec.ShutdownAfterCutover = true, true
	spec.StopServices = []string{"MSSQLSERVER"}
	if back {
		spec.ReturnID = p.Grant.Operation
	}
	p.Grant.Original, p.Grant.Revision = back, rvRevision(spec)
	a := &clientAccess{State: accessClosed, Choice: accessChoice{Restore: true, Applications: true, Background: true}, Source: p.Grant.Source, Profile: &p.Profile}
	before := p.Grant.receipt()
	raw, err := json.Marshal(p)
	if err != nil || strings.Contains(string(raw), "rehearsal") || strings.Contains(string(raw), "shareSeal") || p.reviewedFinal(spec, now) {
		t.Fatal("an ordinary approval entered the isolated path")
	}
	b := tripDispatch{Review: nativeHash("fixture"), Operation: p.Grant.Operation, Revision: p.Grant.Revision, Back: back, At: now.Add(-2 * time.Minute)}
	if b.bind(&p.Grant, a, now) != nil || !p.reviewedFinal(spec, now) || p.Grant.receipt() == before || b.bind(&p.Grant, a, now) == nil {
		t.Fatal("review and direction must be bound exactly once")
	}
	return p, spec, a, now
}

func TestP7StandardGrantBothDirections(t *testing.T) {
	for _, back := range []bool{false, true} {
		p, spec, a, now := tripStandardGrant(t, back)
		if p.reviewedFinal(spec, now.Add(bootWindow)) || p.reviewedFinal(spec, p.Grant.Issued.Add(-time.Second)) {
			t.Fatal("stale or future grant")
		}
		for i := 0; i < 12; i++ {
			b, s := p, spec
			s.Disks = append([]replDiskMap(nil), spec.Disks...)
			switch i {
			case 0:
				b.Grant.Rehearsal = "other"
			case 1:
				b.Started = now
			case 2:
				b.State = bootApplying
			case 3:
				s.Disks[0].Target = "disk-1"
			case 4:
				s.Disks[0].Source = "1"
			case 5:
				s.Disks[0].TargetDevice = nativeHash("other")
			case 6:
				s.KeepSharesWritable = true
			case 7:
				s.FullReadAtCutover = false
			case 8:
				s.ShutdownAfterCutover = false
			case 9:
				s.FixedDisks = true
			case 10:
				s.StopServices = nil
			case 11:
				s.Disks = append(s.Disks, s.Disks[0])
			}
			b.Grant.Revision = rvRevision(s)
			if b.reviewedFinal(s, now) {
				t.Errorf("accepted changed scope %d", i)
			}
		}
		p.Grant.Rehearsal = ""
		for i := 0; i < 8; i++ {
			g, x := p.Grant, *a
			b := tripDispatch{Review: nativeHash("fixture"), Operation: g.Operation, Revision: g.Revision, Back: back, At: now.Add(-2 * time.Minute)}
			switch i {
			case 0:
				b.Review = ""
			case 1:
				b.At = now.Add(-6 * time.Hour)
			case 2:
				b.Operation = "rv-other"
			case 3:
				b.Revision = nativeHash("other")
			case 4:
				b.Back = !back
			case 5:
				x.State = accessOriginal
			case 6:
				x.Pending = "request"
			case 7:
				x.Choice.Applications = false
			}
			if b.bind(&g, &x, now) == nil || g.Rehearsal != "" {
				t.Errorf("accepted changed dispatch %d", i)
			}
		}
	}
}

func TestP7StandardApplicationWindow(t *testing.T) {
	for _, back := range []bool{false, true} {
		p, _, a, now := tripStandardGrant(t, back)
		g := p.Grant
		a.State = "test-" + g.role()
		a.Events = []accessEvent{{State: a.State, At: now}}
		a.Startup = &bootAttempt{State: bootConfirmed, At: now, Grant: g, Evidence: &bootEvidence{Tag: g.Tag, Started: now.Add(-time.Second), Result: bootIntact, Profile: g.Profile}}
		r := rvRecord{Access: a, ID: g.Operation}
		if back {
			r.Return = &rvReturn{}
		}
		if !isolatedApplication(r, now) || isolatedApplication(r, now.Add(applicationWindow+time.Second)) || isolatedApplication(rvRecord{}, now) {
			t.Fatal("wrong application window")
		}
		for i := 0; i < 6; i++ {
			x, b, rr := *a, *a.Startup, r
			x.Startup, rr.Access = &b, &x
			switch i {
			case 0:
				b.Grant.Rehearsal = ""
			case 1:
				b.State = bootWaiting
			case 2:
				b.Permit = "pending"
			case 3:
				x.State = g.role()
			case 4:
				rr.ID = "rv-other"
			case 5:
				x.Choice.Background = false
			}
			if isolatedApplication(rr, now) {
				t.Errorf("changed admission %d", i)
			}
		}
	}
}

func TestP7SavedSetIsGrantBound(t *testing.T) {
	p, _, _, _ := tripStandardGrant(t, false)
	saved := tripSampleShares()
	saved = append(saved, replShareLock{Name: "Reports", Path: "C:\\Reports", SDDL: "D:(A;;FA;;;BA)"})
	p.ShareSeal = p.Grant.shareSeal(saved)
	if !p.matchesShares(saved) || !tripSameShares(saved, []replShareLock{saved[2], saved[0], saved[1]}) ||
		!tripRegistrySet([]string{"Reports", saved[0].Name, saved[1].Name}, saved) || tripRegistrySet([]string{"Reports", "Reports", saved[1].Name}, saved) {
		t.Fatal("original descriptors or registry membership lost")
	}
	for i := 0; i < 9; i++ {
		other := append([]replShareLock(nil), saved...)
		switch i {
		case 0:
			other[1].Name = "C$"
		case 1:
			other[1].Name = strings.ToLower(other[0].Name)
		case 2:
			other[1].Path += "."
		case 3:
			other[1].Path = "relative"
		case 4:
			other[1].SDDL = "D:invalid"
		case 5:
			other[1].Name = "NETLOGON"
		case 6:
			other[1].Name = "IPC$"
		case 7:
			other[1].Path = "\\\\server\\share"
		case 8:
			other[1].SDDL = ""
		}
		if p.matchesShares(other) || tripSameShares(other, other) {
			t.Errorf("accepted altered or unsafe descriptor %d", i)
		}
	}
	other := p
	other.Grant.Tag = nativeHash("next")
	if p.matchesShares(nil) || p.matchesShares(saved[:2]) || other.matchesShares(saved) {
		t.Fatal("share set or operation substituted")
	}
}

func TestP7ReadBoundsHold(t *testing.T) {
	for _, i := range []int{-1, 2} {
		v := &vmRawReview{dirty: make([]bool, 2)}
		if v.touch(i) == nil || v.touch(0) == nil {
			t.Fatal("invalid write left the review open")
		}
	}
	s := &vmRawSink{}
	if s.beginFinalRead(context.Background(), nil) == nil {
		t.Fatal("missing prior copy")
	}
}

func TestP7TerminalFlushAndRecordErrors(t *testing.T) {
	for _, stage := range []string{"checkpoint", "finish", "record"} {
		t.Run(stage, func(t *testing.T) {
			s, disk, state := tripOpenGuarded(t, false)
			ctx := context.Background()
			if err := s.beginFinalRead(ctx, state); err != nil {
				t.Fatal(err)
			}
			<-s.review.done
			path := s.path
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if stage == "record" {
				s.path = filepath.Join(path, "cannot-create.json")
			} else {
				disk.stopFlush = true
			}
			if stage == "checkpoint" {
				err = s.Checkpoint(state)
			} else {
				_, err = s.Finish(ctx, state, true)
			}
			if err == nil || !s.review.stopped || s.record.Verified || s.record.Complete {
				t.Fatal("a failed result remained eligible")
			}
			s.path, disk.stopFlush = path, false
			if _, err = s.Finish(ctx, state, true); err == nil || s.Checkpoint(state) == nil {
				t.Fatal("an uncertain operation was allowed again")
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			if err != nil || string(before) != string(after) {
				t.Fatal("cleanup repeated a write")
			}
		})
	}
}

func TestP7FinalReceiptMatchesEveryChunk(t *testing.T) {
	sent := &vmCopyState{Version: vmCopyStateVersion, Size: 8192, ChunkSize: 4096, Complete: true, Source: "snapshot", Round: "round", Passes: 2, Hashes: []string{nativeHash("first"), nativeHash("last")}}
	got := vmCopyStateClone(sent)
	got.Verified = true
	if !vmFinalReceipt(sent, got, false) || vmFinalReceipt(sent, got, true) {
		t.Fatal("incorrect full-read fallback")
	}
	got.RawRead = &vmFinalMeasure{Checked: 2}
	if !vmFinalReceipt(sent, got, true) {
		t.Fatal("verified receipt refused")
	}
	for i := 0; i < 8; i++ {
		bad := vmCopyStateClone(got)
		switch i {
		case 0:
			bad.Source = "other"
		case 1:
			bad.Passes--
		case 2:
			bad.Hashes[1] = nativeHash("old")
		case 3:
			bad.Hashes = bad.Hashes[:1]
		case 4:
			bad.Verified = false
		case 5:
			bad.Complete = false
		case 6:
			bad.Round = "other"
		case 7:
			bad.RawRead = &vmFinalMeasure{Checked: 1}
		}
		if vmFinalReceipt(sent, bad, true) {
			t.Errorf("accepted unrelated or incomplete receipt %d", i)
		}
	}
}

type tripPermissionFixture struct {
	*bootGuestFixture
	attempts int
	fail     bool
}

func (f *tripPermissionFixture) restoreCopiedShares(ctx context.Context, dir string, p bootParcel, saved []replShareLock) error {
	f.attempts++
	if ctx.Err() != nil || !p.matchesShares(saved) || !tripSameShares(saved, tripSampleShares()) || f.fail {
		return errCopiedLocks
	}
	return nil
}

// Run the copied agent's actual background callback. A repeated service
// start must neither change the adapter again nor retry a permission write.
func TestP7CopiedBootRequiresExactlyOneShareRestore(t *testing.T) {
	for _, back := range []bool{false, true} {
		for _, scenario := range []string{"restore", "intact", "uncertain", "edited", "missing", "expired", "multiple"} {
			t.Run(scenario, func(t *testing.T) {
				p, s, _, now := tripStandardGrant(t, back)
				data := tripSampleShares()
				p.ShareSeal = p.Grant.shareSeal(data)
				j := &replJob{boot: &p, spec: s, status: replJobStatus{State: replStatePaused, Message: replOnDestination, ShareLocks: data}}
				f := &tripPermissionFixture{bootGuestFixture: &bootGuestFixture{
					before: bootReading{Started: now.Add(-10 * time.Second), Guard: "initial"}, after: p.Profile.clone(), tick: now,
				}}
				a := &replAgent{dir: t.TempDir(), jobs: map[string]*replJob{s.ID: j}, platform: f, sourcePin: returnPin("A"), bootDevice: p.Grant.To, now: func() time.Time { return now }}
				wantState, wantNet, wantShare := bootReady, 0, 0
				switch scenario {
				case "restore":
					wantState, wantNet, wantShare = bootApplied, 1, 1
				case "intact":
					f.before.Profile = p.Profile.clone()
					wantState, wantShare = bootIntact, 1
				case "uncertain":
					f.fail = true
					wantState, wantNet, wantShare = bootRefused, 1, 1
				case "edited":
					data[1].SDDL += "(A;;FA;;;WD)"
				case "missing":
					j.status.ShareLocks = nil
				case "expired":
					now = now.Add(bootWindow)
				case "multiple":
					other := *j
					a.jobs["duplicate"] = &other
				}
				ctx := context.Background()
				for i := 0; i < 2; i++ {
					a.watchCopiedBoot(ctx)
					a.wg.Wait()
				}
				if p.State != wantState || f.attempts != wantShare || f.changes != wantNet || f.offers != wantNet {
					t.Fatalf("wrong result %s, restores %d, network changes %d, offers %d", p.State, f.attempts, f.changes, f.offers)
				}
				ok := wantState == bootApplied || wantState == bootIntact
				proof, err := a.bootProof(ctx, p.Grant.Tag, p.Grant.Receiver)
				if ok != (err == nil && proof != nil) || ok && len(j.status.ShareLocks) != 0 || f.fail && len(j.status.ShareLocks) == 0 {
					t.Fatal("incorrect admission evidence after service restart")
				}
			})
		}
	}
}
