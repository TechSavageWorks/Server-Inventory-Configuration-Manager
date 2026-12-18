package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A correct signature on the last entry alone is insufficient. Replay
// must reach the separately pinned first entry through every exact link.
// These copies are private to the test. Keep the valid original intact.
func TestParticipantArchive(t *testing.T) {
	all := participantMatrix(t)
	r := newRegister(t)
	p := newPointPeer(t, r)
	p.start(t, "", 0)
	var v GuardPoint
	for i := uint64(1); i <= 3; i++ {
		next := GuardPoint{i, [32]byte{byte(i)}}
		requireOK(t, p.advance(v, next))
		v = next
	}
	p.stop(t, 0)
	known := p.boot.Keeper
	raw := guardContents(t, known.Dir, 0)
	if len(raw) != 4*guardEntry {
		t.Fatal("wrong independent file length")
	}
	for _, kind := range []string{"empty", "pin", "interior", "signature", "partial", "trailing", "link", "sequence", "zero", "repeat"} {
		t.Run(kind, func(t *testing.T) {
			k := known
			k.Dir = t.TempDir()
			data := bytes.Clone(raw)
			switch kind {
			case "empty":
				data = nil
			case "pin":
				k.First.Digest[0] ^= 1
			case "interior":
				data[guardEntry+41] ^= 1
			case "signature":
				data[len(data)-1] ^= 1
			case "partial":
				data = data[:len(data)-1]
			case "trailing":
				data = append(data, 0)
			default:
				prior := GuardPoint{3, sha256.Sum256(data[2*guardEntry : 3*guardEntry])}
				state := v.Digest
				switch kind {
				case "link":
					prior.Digest[0] ^= 1
				case "sequence":
					prior.Index++
				case "zero":
					state = [32]byte{}
				case "repeat":
					copy(state[:], data[2*guardEntry+40:2*guardEntry+guardBody])
				}
				last := signedGuardEntry(k.Key, prior, state)
				copy(data[3*guardEntry:], last[:])
			}
			requireOK(t, os.WriteFile(guardPath(k.Dir, 0), data, 0600))
			p.boot.Keeper = k
			defer func() { p.boot.Keeper = known }()
			s, err := p.boot.open()
			if s != nil || !errors.Is(err, ErrWriterPin) {
				t.Fatal("accepted damaged file", err)
			}
			if all || kind == "link" {
				p.start(t, "refuse", 0)
			}
			if !bytes.Equal(guardContents(t, k.Dir, 0), data) {
				t.Fatal("rewrote evidence")
			}
		})
	}
	p.start(t, "", 0)
	if rolePoint(t, r, 3) != v {
		t.Fatal("failed to recover the unmodified file")
	}
}

func participantMatrix(t *testing.T) bool {
	t.Helper()
	switch os.Getenv("SIMM_PARTICIPANT_TRIALS") {
	case "":
		return false
	case "all":
		return true
	default:
		t.Fatal("expected SIMM_PARTICIPANT_TRIALS unset or all")
		return false
	}
}

// Exercise two ambiguous outcomes in the ordinary inventory. Select the
// process matrix explicitly to cover each durable decision in both directions.
func TestParticipantInterruption(t *testing.T) {
	full := participantMatrix(t)
	for _, peer := range []bool{false, true} {
		for _, stop := range []string{"before", "partial", "committed", "drop"} {
			for i, action := range []string{"enroll", "release", "accept", "capture", "confirm"} {
				if peer && i == 0 {
					continue
				}
				if !full && !(stop == "committed" && i == 3 && !peer || stop == "drop" && i == 4 && peer) {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s/peer-%t", action, stop, peer), func(t *testing.T) {
					interruptPoint(t, peer, stop, i+1)
				})
			}
		}
	}
}

func interruptPoint(t *testing.T, peer bool, stop string, step int) {
	t.Helper()
	r := newRegister(t)
	interruptParticipant(t, r, newPointPeer(t, r), peer, stop, step)
}

func interruptParticipant(t *testing.T, r *RoleRegister, p rolePeer, peer bool, stop string, step int) {
	t.Helper()
	at := uint64(step)
	if peer {
		at += 2
	}
	p.start(t, stop, at)
	var tried roleExchange
	r.Advance = func(old, next GuardPoint) error {
		if next.Index == at {
			if tried != (roleExchange{}) {
				t.Fatal("reissued replacement")
			}
			tried = roleExchange{old, next}
		}
		return p.advance(old, next)
	}
	x := newStoppedCopies(t, r)
	first, err := r.InitialGrant(x.config)
	requireOK(t, err)
	a, g, err := CreateRegisteredCopies(x.config, x.sites, *r)
	if a != nil {
		keep(t, a)
	}
	x.control, x.grant = a, g
	want := first
	calls := 0
	w := x.change(t)
	child := x.sites
	if step != 1 {
		requireOK(t, err)
		if g != first {
			t.Fatal("wrong enrollment")
		}
		if peer {
			x.flip(t)
		}
		a, g = x.control, x.grant
		next, e := g.Switched()
		requireOK(t, e)
		want = next
		proposal, e := a.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
		if step == 2 {
			if proposal != (CopyGrant{}) {
				t.Fatal("returned uncertain proposal")
			}
			err = e
		} else {
			requireOK(t, e)
			if proposal != next {
				t.Fatal("wrong proposal")
			}
			err = a.Accept(next, x.sites, ed25519.Sign(x.keys[next.Site], next.AcceptBytes()))
		}
		if step >= 4 {
			requireOK(t, err)
			x.grant = next
			err = captureCopy(x, w, &calls)
		}
		if step == 5 {
			requireOK(t, err)
			child = childCopies(t, w)
			requireOK(t, a.Stage(context.Background(), next, child, w.signature))
			requireOK(t, a.Publish(next, child))
			want, e = next.Updated(w.want)
			requireOK(t, e)
			var out CopyGrant
			out, err = a.Confirm(next, child)
			if out != (CopyGrant{}) {
				t.Fatal("returned uncertain confirmation")
			}
		}
	}
	requireError(t, err, ErrReconcile)
	wantCalls := 0
	if step == 5 {
		wantCalls = 1
	}
	if tried.Next.Index != at || calls != wantCalls || calls != x.grants || step == 1 && (a != nil || g != (CopyGrant{})) {
		t.Fatal("uncertain grant", step, calls, x.grants)
	}
	if stop == "drop" {
		if rolePoint(t, r, at) != tried.Next {
			t.Fatal("lost reply changed decision")
		}
		p.stop(t, 0)
	} else {
		p.stop(t, 43)
	}
	if a != nil {
		requireOK(t, a.Close())
	}
	x.reopenOwner(t)
	x.config.Guard = x.owner
	saved := roleBytes(t, rolePaths(x))
	evidence := p.evidence()
	path := evidence.log
	image, e := os.ReadFile(path)
	requireOK(t, e)
	size := int(at) * guardEntry
	switch stop {
	case "partial":
		size += guardBody
	case "before":
	default:
		size += guardEntry
	}
	if len(image) != size {
		t.Fatal("unexpected durable boundary", len(image), size)
	}
	tip := inspectDecisionTip(t, evidence, image, stop)
	partial := stop == "partial" || stop == "tip-partial"
	if partial {
		p.start(t, "refuse", 0)
	} else {
		p.start(t, "", 0)
	}
	r.Advance = p.advance
	a, e = OpenRegisteredCopies(x.config, *r)
	if partial || stop == "before" {
		requireError(t, e, ErrWriterPin)
		if a != nil {
			t.Fatal("unacknowledged replacement opened")
		}
		if stop == "before" {
			now, e := p.current()
			requireOK(t, e)
			if now != tried.Old {
				t.Fatal("replaced current before commit")
			}
			p.stop(t, 0)
		}
		after, e := os.ReadFile(path)
		requireOK(t, e)
		if !bytes.Equal(image, after) || !bytes.Equal(tip, inspectDecisionTip(t, evidence, after, stop)) {
			t.Fatal("modified independent evidence")
		}
		for i, b := range roleBytes(t, rolePaths(x)) {
			if !bytes.Equal(saved[i], b) {
				t.Fatal("modified local evidence")
			}
		}
		t.Logf("decision=%d loss=%s result=blocked calls=%d", at, stop, calls)
		return
	}
	requireOK(t, e)
	keep(t, a)
	x.control = a
	if rolePoint(t, r, at) != tried.Next {
		t.Fatal("incorrect recovered point")
	}
	requireError(t, p.advance(tried.Old, tried.Next), ErrWriterPin)
	if step > 1 {
		requireError(t, a.Check(g, x.sites), ErrWriterPin)
	}
	if step == 2 {
		requireError(t, a.Check(want, x.sites), ErrWriterPin)
		requireOK(t, a.Accept(want, x.sites, ed25519.Sign(x.keys[want.Site], want.AcceptBytes())))
	}
	if step >= 4 {
		requireError(t, captureCopy(x, w, &calls), ErrWriterPin)
		if step == 4 {
			requireError(t, a.Stage(context.Background(), x.grant, childCopies(t, w), w.signature), ErrWriterPin)
			x.position(t, 0, 2)
		} else {
			_, e = a.Confirm(x.grant, child)
			requireError(t, e, ErrWriterPin)
		}
	}
	if step != 4 {
		requireOK(t, a.Check(want, child))
	}
	if calls != wantCalls || x.grants != calls {
		t.Fatal("duplicate observation")
	}
	p.stop(t, 0)
	if evidence.receipt != "" {
		after, err := os.ReadFile(path)
		requireOK(t, err)
		if !bytes.HasPrefix(after, image) {
			t.Fatal("modified original decisions")
		}
		inspectDecisionTip(t, evidence, after, "recovered")
	}
	t.Logf("decision=%d loss=%s result=retained calls=%d", at, stop, calls)
}

// Keep the complete first image, including both application journals,
// both votes, the supervisor and the signed role log. Advance separate
// copies from it, then restore combinations without touching the keeper.
func TestParticipantRestore(t *testing.T) {
	r := newRegister(t)
	restoreParticipant(t, r, newPointPeer(t, r))
}

func restoreParticipant(t *testing.T, r *RoleRegister, p rolePeer) {
	t.Helper()
	p.start(t, "", 0)
	first := copyPair(t, r)
	original := closeRoleImage(t, first)
	initial := rolePoint(t, r, 1)
	p.stop(t, 0)
	prior := duplicateRoleFiles(t, filepath.Dir(p.evidence().log))
	p.start(t, "", 0)
	v := restoreCompetitor(t, original, *r)
	v.flip(t)
	v.flip(t)
	if v.grant.Site != original.Initial.Site || v.grant.Head != original.Initial.Head {
		t.Fatal("expected same application stop")
	}
	cfg, stale := original.open(t)
	a, err := OpenRegisteredCopies(cfg, *r)
	requireError(t, err, ErrWriterPin)
	if a != nil {
		t.Fatal("older permission at identical application stop")
	}
	v.write(t)
	v.flip(t)
	v.write(t)
	tip := rolePoint(t, r, 11)
	p.stop(t, 0)
	calls := 0
	work := v.change(t)
	requireError(t, v.control.Check(v.grant, v.sites), ErrWriterPin)
	requireError(t, captureCopy(v, work, &calls), ErrWriterPin)
	requireOK(t, v.control.Close())
	p.start(t, "", 0)
	grant := v.grant
	live := v.sites
	a, err = OpenRegisteredCopies(v.config, *v.register)
	requireOK(t, err)
	keep(t, a)
	v.control = a
	requireOK(t, a.Check(grant, live))
	// Keep every vote current, vary only the installed application copies.
	// Then exercise the vote directories separately.
	for _, lost := range []bool{false, true} {
		for mask := 1; mask <= 3; mask++ {
			v.sites = live
			for i := range v.sites {
				if mask&(1<<i) == 0 {
					continue
				}
				v.sites[i] = stale[i]
				if lost {
					v.sites[i] = StoppedFiles{}
				}
			}
			requireError(t, a.Check(grant, v.sites), ErrCheckpoint)
			requireError(t, captureCopy(v, work, &calls), ErrCheckpoint)
		}
	}
	v.sites = live
	requireOK(t, a.Close())
	for _, lost := range []bool{false, true} {
		for mask := 1; mask <= 3; mask++ {
			restored := v.config
			for i := range restored.Dirs {
				if mask&(1<<i) == 0 {
					continue
				}
				restored.Dirs[i] = original.Votes[i]
				if lost {
					restored.Dirs[i] = t.TempDir()
				}
			}
			ctrl, e := OpenRegisteredCopies(restored, *v.register)
			if ctrl != nil || !errors.Is(e, ErrWriterPin) && !errors.Is(e, os.ErrNotExist) {
				t.Fatalf("votes %d loss %t: %v", mask, lost, e)
			}
			if lost {
				for i, path := range restored.Dirs {
					if mask&(1<<i) != 0 {
						entries, e := os.ReadDir(path)
						requireOK(t, e)
						if len(entries) != 0 {
							t.Fatal("invented missing vote")
						}
					}
				}
			}
		}
	}
	a, err = OpenRegisteredCopies(cfg, *r)
	requireError(t, err, ErrWriterPin)
	if a != nil || tip != rolePoint(t, r, 11) || v.grants != 2 || calls != 0 {
		t.Fatal("restored old grant or called another writer")
	}
	a, err = OpenRegisteredCopies(v.config, *v.register)
	requireOK(t, err)
	requireOK(t, a.Check(grant, live))
	requireOK(t, a.Close())
	p.stop(t, 0)

	// Deliberate negative control on private copies. Even a fresh signed
	// read cannot distinguish a complete rollback of the third participant.
	// Check only, do not run a writer from the restored grant.
	current := filepath.Dir(p.evidence().log)
	p.move(t.TempDir())
	p.start(t, "refuse", 0)
	p.move(prior)
	p.start(t, "", 0)
	if initial != rolePoint(t, r, 1) {
		t.Fatal("rollback control did not restore initial value")
	}
	a, err = OpenRegisteredCopies(cfg, *r)
	requireOK(t, err)
	requireOK(t, a.Check(original.Initial, stale))
	requireOK(t, a.Close())
	p.stop(t, 0)
	p.move(current)
	p.start(t, "", 0)
	_, err = OpenRegisteredCopies(cfg, *r)
	requireError(t, err, ErrWriterPin)
	if tip != rolePoint(t, r, 11) {
		t.Fatal("changed live independent journal")
	}
	t.Log("application=6 votes=6 earlier_images=2 blocked_calls=0 actual_calls=2 all_reverted=old_grant")
}

// Give both recovered controllers separate closed files and the same
// proposed writer interval. A lost success leaves both callers uncertain,
// even when their local reservation bytes agree with the current point.
func TestParticipantCompetingWriters(t *testing.T) {
	competeParticipants(t, participantMatrix(t), func(t *testing.T, r *RoleRegister) rolePeer { return newPointPeer(t, r) })
}

func competeParticipants(t *testing.T, full bool, newPeer func(*testing.T, *RoleRegister) rolePeer) {
	t.Helper()
	for _, peer := range []bool{false, true} {
		for _, fault := range []string{"", "drop", "committed"} {
			if !full && (peer || fault != "") {
				continue
			}
			t.Run(fmt.Sprintf("peer-%t/fault-%s", peer, fault), func(t *testing.T) {
				r := newRegister(t)
				p := newPeer(t, r)
				step := uint64(2)
				if peer {
					step += 2
				}
				p.start(t, fault, step)
				x := copyPair(t, r)
				if peer {
					x.flip(t)
				}
				g := x.grant
				in := closeRoleImage(t, x)
				owners := [2]*copyFixture{restoreCompetitor(t, in, *r), restoreCompetitor(t, in, *r)}
				changes := [2]supervisedChange{owners[0].change(t), owners[1].change(t)}
				var calls [2]int
				var attempts [2]roleExchange
				var outcomes [2]error
				ready, send, done := make(chan struct{}, 2), make(chan struct{}), make(chan struct{}, 2)
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				for i, v := range owners {
					i, v := i, v
					v.control.roles.advance = func(old, next GuardPoint) error {
						attempts[i] = roleExchange{old, next}
						ready <- struct{}{}
						select {
						case <-ctx.Done():
							return ctx.Err()
						case <-send:
							return p.advance(old, next)
						}
					}
					go func() {
						defer func() { done <- struct{}{} }()
						outcomes[i] = captureCopy(v, changes[i], &calls[i])
					}()
				}
				for i := 0; i < 2; i++ {
					select {
					case <-ready:
					case <-done:
						cancel()
						<-done
						t.Fatal("did not make both reservations", outcomes)
					case <-ctx.Done():
						<-done
						<-done
						t.Fatal(ctx.Err())
					}
				}
				close(send)
				<-done
				<-done
				wanted := 0
				if fault == "" {
					wanted = 1
				}
				successes := 0
				for i, v := range owners {
					if outcomes[i] == nil {
						successes++
						if calls[i] != 1 {
							t.Fatal("winning observer not called")
						}
					} else {
						requireError(t, outcomes[i], ErrReconcile)
						if calls[i] != 0 {
							t.Fatal("loser called writer")
						}
					}
					if v.grants != calls[i] {
						t.Fatal("wrong application calls")
					}
					requireOK(t, v.control.Close())
				}
				if successes != wanted || calls[0]+calls[1] != wanted || attempts[0] != attempts[1] || attempts[0].Next.Index != step {
					t.Fatal("wrong decision", outcomes, calls)
				}
				if fault == "committed" {
					p.stop(t, 43)
				} else {
					p.stop(t, 0)
				}
				p.start(t, "", 0)
				if rolePoint(t, r, step) != attempts[0].Next {
					t.Fatal("wrong durable reservation")
				}
				requireError(t, p.advance(attempts[0].Old, attempts[0].Next), ErrWriterPin)
				for i, v := range owners {
					v.reopen(t)
					requireError(t, captureCopy(v, changes[i], &calls[i]), ErrWriterPin)
					if outcomes[i] != nil {
						requireError(t, v.control.Stage(ctx, g, childCopies(t, changes[i]), changes[i].signature), ErrWriterPin)
					}
				}
				for i, v := range owners {
					if outcomes[i] != nil {
						continue
					}
					w := changes[i]
					next, err := g.Updated(w.want)
					requireOK(t, err)
					child := childCopies(t, w)
					requireOK(t, v.control.Stage(ctx, g, child, w.signature))
					requireOK(t, v.control.Publish(g, child))
					got, err := v.control.Confirm(g, child)
					requireOK(t, err)
					if got != next {
						t.Fatal("wrong accepted contents")
					}
					v.reopen(t)
					requireOK(t, v.control.Check(next, child))
				}
				if calls[0]+calls[1] != wanted {
					t.Fatal("reissued observer")
				}
				t.Logf("contenders=2 site=%d durable=1 calls=%d", g.Site, wanted)
			})
		}
	}
}
