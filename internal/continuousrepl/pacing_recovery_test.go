package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Three independently paced members hold a debit, a credit and an audit
// entry. The fourth is a read-only opening balance. All three mutable
// files must agree on the transaction and amount, even if the journals,
// receipts and individual image hashes are valid.
func checkPacedTransfer(images [][]byte) error {
	if len(images) != 4 || len(images[0]) != 2 || len(images[1]) != 2 || len(images[2]) != 2 || len(images[3]) != 1 {
		return errUnbalanced
	}
	debit, credit, audit := images[0], images[1], images[2]
	opening, amount := int(images[3][0]), int(audit[1])
	if debit[0] != audit[0] || credit[0] != audit[0] ||
		int(debit[1]) != opening-amount || int(credit[1]) != opening+amount {
		return errUnbalanced
	}
	return nil
}

func TestPacedTransferRecovery(t *testing.T) {
	parallelFileTrial(t)
	// Stop the writer after each nonempty subset of the three updates.
	// For the complete transfer, delay each possible last reply across
	// Pause. The receiver then has a valid image but the source is behind.
	const all = 7
	for mask := 1; mask < all; mask++ {
		t.Run(fmt.Sprintf("partial-%03b", mask), func(t *testing.T) {
			checkPacedRecovery(t, mask, -1)
		})
	}
	for last := 0; last < 3; last++ {
		t.Run(fmt.Sprintf("late-%d", last), func(t *testing.T) {
			checkPacedRecovery(t, all, last)
		})
	}
}

func checkPacedRecovery(t *testing.T, mask, last int) {
	t.Helper()
	const rate = 1 << 20
	ctx := context.Background()
	var f frozenAccounts
	for i, seed := range [][]byte{{1, 100}, {1, 100}, {1, 0}, {100}} {
		dir := filepath.Join(t.TempDir(), "pair")
		id := measured(t, uint64(100*i+1), seed)
		id.Volume = []string{"debit", "credit", "audit", "terms"}[i]
		q, dst := stagedPair(t, dir, id, string(seed))
		f.dirs = append(f.dirs, dir)
		f.sources = append(f.sources, q)
		f.targets = append(f.targets, dst)
		f.refs = append(f.refs, FrozenFixture{Tip: id.Boundary(), ImageDigest: sha256.Sum256(seed)})
	}
	ids := backlogIDs(f)
	pause := func(generation uint64) FrozenGroup {
		t.Helper()
		for i, id := range ids {
			requireOK(t, f.sources[i].SetPaused(id, generation, true))
			f.refs[i].PauseGeneration = generation
		}
		for i, id := range ids {
			requireOK(t, f.targets[i].SetPaused(id, generation, true))
		}
		g, err := NewFrozenGroup(f.refs)
		requireOK(t, err)
		return g
	}
	write := func(i int) {
		t.Helper()
		want := [][]byte{{2, 93}, {2, 107}, {2, 7}}[i]
		m := &f.refs[i]
		for off, value := range want {
			m.Tip = produce(t, f.sources[i], m.Tip, []byte{0, 0, 0, byte(off), value})
		}
		m.ImageDigest = sha256.Sum256(want)
	}
	for i := 0; i < 3; i++ {
		if mask&(1<<i) != 0 {
			write(i)
		}
	}
	var before FrozenGroup
	var proof []byte
	for i, q := range f.sources {
		if i == last {
			continue
		}
		stats, err := q.DrainGroupsPaced(ctx, rate, groupPost(f.targets[i]))
		requireOK(t, err)
		want := f.refs[i].Tip.Cursor - ids[i].Seed.Cursor
		if stats.ConfirmedRecords != want || stats.AttemptedBytes != 5*want || stats.ConfirmedBytes != 5*want || stats.FinalBacklog != 0 {
			t.Fatal(stats)
		}
	}
	if last >= 0 {
		stats, err := f.sources[last].DrainGroupsPaced(ctx, rate, func(ctx context.Context, records []Record) ([]byte, error) {
			raw, err := groupPost(f.targets[last])(ctx, records)
			requireOK(t, err)
			proof = bytes.Clone(raw)
			before = pause(1)
			return raw, nil
		})
		requireError(t, err, ErrPaused)
		if stats.AttemptedBytes != 10 || stats.ConfirmedBytes != 0 || stats.ConfirmedRecords != 0 || stats.FinalBacklog != 2 {
			t.Fatal(stats)
		}
	} else {
		before = pause(1)
	}
	f.reopen(t)
	samples, err := TryBacklogs(ids, f.sources)
	requireOK(t, err)
	if len(samples) != len(ids) {
		t.Fatal("incomplete backlog sample")
	}
	for i, s := range samples {
		var pending uint64
		if i == last {
			pending = 2
		}
		if !s.Paused || s.PauseGeneration != 1 || s.Head != f.refs[i].Tip ||
			s.Capture.Records != 0 || s.Delivery.Records != pending || s.PayloadBytes() != int64(5*pending) {
			t.Fatalf("member %d: %+v", i, s)
		}
	}
	requireOK(t, before.CheckTargets(f.targets))
	if last >= 0 {
		requireOK(t, before.InspectTargets(f.targets, checkPacedTransfer))
		requireError(t, before.Inspect(f.sources, f.targets, func([][]byte) error {
			t.Fatal("unconfirmed transfer reached application inspection")
			return nil
		}), ErrSequence)
	} else {
		requireOK(t, before.CheckSources(f.sources))
		err = before.Inspect(f.sources, f.targets, checkPacedTransfer)
		requireError(t, err, errUnbalanced)
		requireError(t, err, ErrReconcile)
	}

	// Complete only missing writes, or replay the exact unconfirmed
	// group. The target history has room for just one group per member.
	for i, id := range ids {
		requireOK(t, f.targets[i].SetPaused(id, 2, false))
		requireOK(t, f.sources[i].SetPaused(id, 2, false))
		if i == 3 || mask&(1<<i) != 0 && i != last {
			continue
		}
		if i != last {
			write(i)
		}
		stats, err := f.sources[i].DrainGroupsPaced(ctx, rate, func(ctx context.Context, records []Record) ([]byte, error) {
			raw, err := groupPost(f.targets[i])(ctx, records)
			requireOK(t, err)
			if len(records) != 2 || i == last && !bytes.Equal(raw, proof) {
				t.Fatal("changed transfer group or receipt")
			}
			return raw, nil
		})
		requireOK(t, err)
		if stats.InitialBacklog != 2 || stats.FinalBacklog != 0 || stats.ConfirmedRecords != 2 || stats.AttemptedBytes != 10 || stats.ConfirmedBytes != 10 {
			t.Fatal(stats)
		}
	}
	after := pause(3)
	f.reopen(t)
	requireError(t, before.CheckSources(f.sources), ErrPaused)
	requireError(t, before.CheckTargets(f.targets), ErrPaused)
	requireOK(t, after.Inspect(f.sources, f.targets, checkPacedTransfer))
}

// Both members start with the same seed and absolute cursor and receive
// the same two writes. Even the reconstructed images agree. Deliver each
// valid cumulative reply to the other source while both drains are live.
func TestPacedGroupSwappedReplies(t *testing.T) {
	const rate = 1 << 20
	var f frozenAccounts
	for _, name := range []string{"left", "right"} {
		id := measured(t, 90, []byte("0000"))
		id.Volume = name
		dir := filepath.Join(t.TempDir(), name)
		q, dst := stagedPair(t, dir, id, "0000")
		tip := groupChanges(t, q, id.Boundary(), 2)
		f.dirs = append(f.dirs, dir)
		f.sources = append(f.sources, q)
		f.targets = append(f.targets, dst)
		f.refs = append(f.refs, FrozenFixture{Tip: tip})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	replies := [2]chan []byte{make(chan []byte, 1), make(chan []byte, 1)}
	var results [2]struct {
		proof []byte
		stats DrainStats
		err   error
	}
	var wg sync.WaitGroup
	for i := range f.sources {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := &results[i]
			r.stats, r.err = f.sources[i].DrainGroupsPaced(ctx, rate, func(ctx context.Context, group []Record) ([]byte, error) {
				if len(group) != 2 || r.proof != nil {
					return nil, ErrSequence
				}
				raw, err := groupPost(f.targets[i])(ctx, group)
				if err != nil {
					return nil, err
				}
				r.proof = bytes.Clone(raw)
				replies[i] <- raw
				select {
				case other := <-replies[1-i]:
					return other, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			})
		}(i)
	}
	wg.Wait()
	if bytes.Equal(results[0].proof, results[1].proof) {
		t.Fatal("different volumes produced identical receipts")
	}
	f.reopen(t)
	ids := backlogIDs(f)
	for i, r := range results {
		requireError(t, r.err, ErrPayload)
		if r.stats.AttemptedBytes != 10 || r.stats.ConfirmedBytes != 0 || r.stats.ConfirmedRecords != 0 || r.stats.FinalBacklog != 2 {
			t.Fatal(r.stats)
		}
		verifyGroupImage(t, f.targets[i], f.refs[i].Tip)
		checkGroupBacklog(t, f.sources[i], f.refs[i].Tip, 0, 2, 0)
	}
	// The history is exactly full. A correctly routed duplicate must
	// return the original proof without consuming another frame.
	for i, q := range f.sources {
		stats, err := q.DrainGroupsPaced(ctx, rate, func(ctx context.Context, group []Record) ([]byte, error) {
			raw, err := groupPost(f.targets[i])(ctx, group)
			requireOK(t, err)
			if !bytes.Equal(raw, results[i].proof) {
				t.Fatal("changed proof after restart")
			}
			return raw, nil
		})
		requireOK(t, err)
		if stats.AttemptedBytes != 10 || stats.ConfirmedBytes != 10 || stats.ConfirmedRecords != 2 || stats.FinalBacklog != 0 {
			t.Fatal(stats)
		}
		samples, err := TryBacklogs(ids, f.sources)
		requireOK(t, err)
		if len(samples) != 2 || samples[0].Records() != 0 || samples[1].Records() != uint64(2*(1-i)) {
			t.Fatal("receipt released the wrong backlog")
		}
	}
}
