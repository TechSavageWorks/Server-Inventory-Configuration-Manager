package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

const ledgerRate = 16 << 20

// Each writer step commits two transfers and exits during the next one.
// Keep the same four streams. At each stop interrupt a different member,
// reject recovery, reopen every pair, and require exactly one continuation
// on private copies in both database opening orders.
func TestSQLiteRecoveryEndurance(t *testing.T) {
	const rounds = 16
	const chunk = 4096
	root := t.TempDir()
	authority := ledgerAuthority{dir: t.TempDir(), pins: t.TempDir()}
	names := []string{"debit.db", "credit.db", "debit.db-journal", "credit.db-journal"}
	set := make([]member, len(names))
	base := make([][]byte, len(names))
	history := make([]int64, len(names))
	var generation, records, payload, extra uint64
	never := func([][]byte) error { t.Fatal("inspected an incomplete writer group"); return nil }
	for round := 0; round < rounds; round++ {
		if round != 0 {
			generation++
			authority.resume(t, set, generation)
		}
		last := strconv.Itoa(2 * (round + 1))
		expected := sqlite(t, "ledgers.py", root, "advance-"+last)
		if len(expected) != 2*sha256.Size {
			t.Fatal("missing pre-exit proof")
		}
		held := round % len(set)
		traces := make([]cr.FixtureTrace, len(set))
		for i, name := range names {
			image, err := os.ReadFile(filepath.Join(root, "source", name))
			check(t, err)
			if round == 0 {
				set[i], base[i] = seedReplay(t, root, name, len(image), chunk, rounds*128<<10)
				r, err := cr.CreateRetentionLog(set[i].directory, set[i].witness.Tip.Stream, 128<<10)
				check(t, err)
				check(t, r.Close())
			}
			m := &set[i]
			batch := fileChanges(t, m.witness.Tip, base[i], image, chunk)
			if len(batch.records) == 0 {
				t.Fatal("expected a changed member")
			}
			traces[i] = cr.FixtureTrace{From: m.witness.Tip, Image: base[i], Changes: batch.records}
			history[i] += stageLedgerLog(t, m, batch, i == held)
			m.witness.Tip = batch.tip
			m.witness.ImageDigest = sha256.Sum256(image)
			base[i] = image
			payload += batch.payload
			records += uint64(len(batch.records))
			if i != held {
				finishLedger(t, *m, nil)
			}
		}

		generation++
		completeTarget := (round/len(set))%2 == 1
		proof, charge := interruptLedgerGroup(t, set[held], completeTarget, func() { pauseLedgerSet(t, set, generation) })
		extra += 3 * charge
		for i := range set {
			set[i].reopen(t)
		}
		paused, _, targets := freeze(t, set)
		if err := paused.CheckTargets(targets); completeTarget {
			check(t, err)
		} else if !errors.Is(err, cr.ErrSequence) {
			t.Fatalf("expected an incomplete receiver at %s: %v", last, err)
		}
		if err := authority.inspect(t, set, generation, traces, never); !errors.Is(err, cr.ErrSequence) {
			t.Fatalf("incomplete history %s: %v", last, err)
		}
		generation++
		authority.resume(t, set, generation)
		finishLedger(t, set[held], proof)
		generation++
		pauseLedgerSet(t, set, generation)
		for i := range set {
			m := &set[i]
			// A receipt-only retry changes the Pause generation, never the writer data.
			traces[i] = cr.FixtureTrace{From: m.witness.Tip, Image: base[i]}
			m.reopen(t)
			p, err := m.target.Progress()
			check(t, err)
			if p.StoredBytes != history[i] || p.AppliedCursor != m.witness.Tip.Cursor || p.Pending {
				t.Fatal("changed target history", p)
			}
		}
		checked := 0
		check(t, authority.inspect(t, set, generation, traces, func(images [][]byte) error {
			checked++
			got := ledgerDigests(t, names, images, "recover-"+last)
			if !bytes.Equal(got, bytes.Repeat(expected, 2)) {
				return errors.New("wrong recovered ledger contents")
			}
			return nil
		}))
		if checked != 1 {
			t.Fatal("expected one application check at the completed boundary")
		}
	}
	t.Logf("%d transfers, %d exits, %d loopback requests, %d reopened pairs, generation %d, %d records, %d confirmed and %d attempted payload bytes",
		rounds*2, rounds, 3*rounds, rounds*2*len(set), generation, records, payload, payload+extra)
}

// Use positions from the stopped writer trace even on reopen. On the
// held member lose the response to the last append before replay begins.
func stageLedgerLog(t *testing.T, m *member, batch fixtureBatch, uncertain bool) int64 {
	t.Helper()
	tip := m.witness.Tip
	r, err := cr.OpenRetentionLog(m.directory, tip, nil)
	check(t, err)
	defer func() {
		if r != nil {
			r.Close()
		}
	}()
	for i, record := range batch.records {
		want, err := tip.Advance(record)
		check(t, err)
		got, err := r.Append(tip, record)
		check(t, err)
		if uncertain && i == len(batch.records)-1 {
			check(t, r.Close())
			r, err = cr.OpenRetentionLog(m.directory, tip, record)
			check(t, err)
			got, err = r.Append(tip, record)
			check(t, err)
		}
		if got != want {
			t.Fatal("retained input changed")
		}
		tip = want
	}
	plan, err := r.PlanRecovery(m.source, cr.RecoveryWorkload{Interval: time.Second, Goal: time.Second, Rate: ledgerRate})
	check(t, err)
	stored := int64(batch.payload) + int64(len(batch.records))*(4+sha256.Size)
	if tip != batch.tip || plan.ResumeRecords != int64(len(batch.records)) || plan.ResumeBytes != int64(batch.payload) ||
		plan.RetentionBytes != stored || plan.HistoryBytes != stored || plan.RetentionShortfall != 0 {
		t.Fatal("writer accounting", plan)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for left := uint64(len(batch.records)); left > 0; {
		n, err := r.Replay(ctx, m.source)
		check(t, err)
		if n == 0 || n > left {
			t.Fatal("incorrect log release")
		}
		left -= n
	}
	check(t, r.Close())
	r, err = cr.OpenRetentionLog(m.directory, tip, nil)
	check(t, err)
	status, err := r.Backlog()
	check(t, err)
	if status.Head != tip || status.Released != tip || status.Stored.StoredBytes != 0 {
		t.Fatal("incomplete log handoff")
	}
	return stored
}

func finishLedger(t *testing.T, m member, proof []byte) {
	t.Helper()
	backlog, err := m.source.Backlog()
	check(t, err)
	stats, err := m.source.DrainGroupsPaced(context.Background(), ledgerRate, func(_ context.Context, g []cr.Record) ([]byte, error) {
		ack, e := m.target.ApplyGroup(g)
		if e != nil {
			return nil, e
		}
		raw, e := ack.MarshalBinary()
		if proof != nil {
			if !bytes.Equal(raw, proof) {
				t.Fatal("changed receipt after reopen")
			}
			proof = nil
		}
		return raw, e
	})
	check(t, err)
	if proof != nil || stats.ConfirmedRecords != backlog.Records() || stats.FinalBacklog != 0 ||
		stats.ConfirmedBytes != uint64(backlog.PayloadBytes()) || stats.AttemptedBytes != stats.ConfirmedBytes {
		t.Fatal("incomplete confirmation", stats)
	}
}

func pauseLedgerSet(t *testing.T, set []member, generation uint64) {
	t.Helper()
	for i := range set {
		m := &set[i]
		check(t, m.source.SetPaused(m.witness.Tip.Stream, generation, true))
		m.witness.PauseGeneration = generation
	}
	for _, m := range set {
		check(t, m.target.SetPaused(m.witness.Tip.Stream, generation, true))
	}
}

// The test owns two separate directories. The next Pause generation
// identifies an operation uniquely within this single writer epoch.
type ledgerAuthority struct {
	dir, pins, primary string
	previous           cr.FrozenGroup
}

func operation(generation uint64) (id [16]byte) {
	binary.BigEndian.PutUint64(id[:], generation)
	return id
}

func (a *ledgerAuthority) resume(t *testing.T, set []member, generation uint64) {
	t.Helper()
	w, err := cr.OpenWriterWitness(a.dir)
	check(t, err)
	defer w.Close()
	check(t, w.Reserve(a.previous, operation(generation+1)))
	_, err = w.ReadPin(func() ([]byte, error) { return os.ReadFile(a.primary) })
	if !errors.Is(err, cr.ErrWriterPin) {
		t.Fatal("pending writer still readable", err)
	}
	for _, m := range set {
		check(t, m.target.SetPaused(m.witness.Tip.Stream, generation, false))
	}
	for _, m := range set {
		check(t, m.source.SetPaused(m.witness.Tip.Stream, generation, false))
	}
}

func (a *ledgerAuthority) inspect(t *testing.T, set []member, generation uint64, traces []cr.FixtureTrace, validate func([][]byte) error) error {
	t.Helper()
	g, sources, targets := freeze(t, set)
	var pin []byte
	var err error
	if generation == 1 {
		pin, err = g.WriterPin()
	} else {
		pin, err = g.WriterPinFromTrace(context.Background(), a.previous, traces)
	}
	check(t, err)
	f, err := os.CreateTemp(a.pins, "stopped-")
	check(t, err)
	_, err = f.Write(pin)
	check(t, err)
	check(t, f.Sync())
	check(t, f.Close())
	primary := func() ([]byte, error) { return os.ReadFile(f.Name()) }

	// Bootstrap from the first independently stopped writer. All later
	// updates must complete a reservation, including receipt-only retries.
	var w *cr.WriterWitness
	if generation == 1 {
		w, err = cr.CreateWriterWitness(a.dir, g)
		check(t, err)
	} else {
		w, err = cr.OpenWriterWitness(a.dir)
		check(t, err)
		if _, err = w.ReadPin(primary); !errors.Is(err, cr.ErrWriterPin) {
			t.Fatal("premature publication", err)
		}
		check(t, w.Commit(a.previous, g, operation(generation)))
	}
	check(t, w.Close())
	w, err = cr.OpenWriterWitness(a.dir)
	check(t, err)
	defer w.Close()
	if a.primary != "" {
		_, err = w.ReadPin(func() ([]byte, error) { return os.ReadFile(a.primary) })
		if !errors.Is(err, cr.ErrWriterPin) {
			t.Fatal("accepted previous primary", err)
		}
	}
	a.previous, a.primary = g, f.Name()
	return g.InspectCurrent(sources, targets, func() ([]byte, error) { return w.ReadPin(primary) }, validate)
}
