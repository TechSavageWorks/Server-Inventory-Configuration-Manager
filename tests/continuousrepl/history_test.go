package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Keep the same four histories across writer exits. Rotate the failing
// stream through both databases and both hot rollback journals. At each
// boundary stall one read, withhold a group, then lose its reply after apply.
func TestRetainedSQLiteHistory(t *testing.T) {
	const rounds = 8
	const (
		reading = iota
		missingGroup
		missingReceipt
		complete
	)
	const chunk = 4096
	const pair = 2 * sha256.Size
	root := t.TempDir()
	committed := sqlite(t, "ledgers.py", root, "series-"+strconv.Itoa(8*rounds))
	if len(committed) != rounds*pair {
		t.Fatal("missing independent pre-crash digests")
	}
	names := []string{"debit.db", "credit.db", "debit.db-journal", "credit.db-journal"}
	set := make([]member, len(names))
	base := make([][]byte, len(names))
	pinFile := filepath.Join(t.TempDir(), "writer")
	latest := func() ([]byte, error) { return os.ReadFile(pinFile) }
	never := func([][]byte) error { t.Fatal("unsafe application inspection"); return nil }
	var generation, records, payload, retries uint64
	var previous cr.FrozenGroup
	for round := 0; round < rounds; round++ {
		last := strconv.Itoa(8 * (round + 1))
		held := round % len(set)
		batches := make([]fixtureBatch, len(set))
		writer := make([]cr.FrozenFixture, len(set))
		for i, name := range names {
			stopped, err := os.ReadFile(filepath.Join(root, last, name))
			check(t, err)
			if round == 0 {
				set[i], base[i] = seedReplay(t, root, name, len(stopped), chunk, rounds*128<<10)
			}
			m := &set[i]
			batch := fileChanges(t, m.witness.Tip, base[i], stopped, chunk)
			if len(batch.records) == 0 || len(batch.records) > cr.MaxCaptureBatch {
				t.Fatalf("unexpected changes to %s at %s", name, last)
			}
			// Establish the writer's full boundary before starting any delivery.
			batches[i] = batch
			writer[i] = cr.FrozenFixture{Tip: batch.tip, ImageDigest: sha256.Sum256(stopped)}
			base[i] = stopped
			records += uint64(len(batch.records))
			payload += batch.payload
		}

		cancelRead := stallLedgerRead(t, set, held, batches, last)
		for i := range set {
			if i != held {
				set[i].witness = writer[i]
			}
		}
		for phase := reading; phase <= complete; phase++ {
			generation++
			group := pauseLedgers(t, set, writer, generation, pinFile)
			if phase == reading {
				checkUncaptured(t, set, group, latest)
				cancelRead()
			}
			for i := range set {
				set[i].reopen(t)
			}
			_, sources, targets := freeze(t, set)
			if generation > 1 {
				if err := previous.InspectCurrent(sources, targets, latest, never); !errors.Is(err, cr.ErrWriterPin) {
					t.Fatalf("stale boundary at generation %d: %v", generation, err)
				}
			}
			previous = group
			switch phase {
			case reading:
				checkUncaptured(t, set, group, latest)
			case missingGroup, missingReceipt:
				err := group.CheckTargets(targets)
				if phase == missingGroup {
					if !errors.Is(err, cr.ErrSequence) {
						t.Fatalf("missing final group at %s: %v", last, err)
					}
				} else {
					check(t, err)
				}
				if err := group.InspectCurrent(sources, targets, latest, never); !errors.Is(err, cr.ErrSequence) {
					t.Fatalf("unconfirmed history at %s: %v", last, err)
				}
			case complete:
				check(t, group.CheckTargets(targets))
				check(t, group.InspectCurrent(sources, targets, latest, func(images [][]byte) error {
					got := ledgerDigests(t, names, images, "recover-"+last)
					expected := committed[round*pair : (round+1)*pair]
					if !bytes.Equal(got, bytes.Repeat(expected, 2)) {
						return errors.New("recovered ledgers differ from writer before exit")
					}
					return nil
				}))
			}
			if phase == complete && round+1 == rounds {
				break
			}
			generation++
			for _, m := range set {
				id := m.witness.Tip.Stream
				check(t, m.target.SetPaused(id, generation, false))
				check(t, m.source.SetPaused(id, generation, false))
			}
			switch phase {
			case reading:
				sendLedgerBatch(t, &set[held], batches[held], true)
				set[held].witness = writer[held]
			case missingGroup:
				loseLedgerReply(t, &set[held], (round/len(set))%2 == 0)
			case missingReceipt:
				retryJournal(t, set[held])
				retries += 2 * set[held].charge
			}
		}
	}
	t.Logf("%d writer exits, %d reopened pairs, generation %d, %d records, %d confirmed and %d attempted payload bytes",
		rounds, rounds*4*len(set), generation, records, payload, payload+retries)
}

// The authority is a separate file in this fixture. Publish its ordered
// writer record before looking at any reopened source or target state.
func pauseLedgers(t *testing.T, set []member, writer []cr.FrozenFixture, generation uint64, path string) cr.FrozenGroup {
	t.Helper()
	for i := range set {
		set[i].witness.PauseGeneration = generation
		writer[i].PauseGeneration = generation
	}
	g, err := cr.NewFrozenGroup(writer)
	check(t, err)
	pin, err := g.WriterPin()
	check(t, err)
	check(t, os.WriteFile(path, pin, 0600))
	for i := range set {
		m := &set[i]
		id := m.witness.Tip.Stream
		check(t, m.source.SetPaused(id, generation, true))
		check(t, m.target.SetPaused(id, generation, true))
	}
	return g
}

// Stall a retained read halfway through while its three peers finish.
// The parent joins the parallel subtests before it pauses the four streams.
func stallLedgerRead(t *testing.T, set []member, held int, batches []fixtureBatch, last string) func() {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	ready, done := make(chan struct{}), make(chan struct{})
	start, src := set[held].witness.Tip, set[held].source
	batch := batches[held]
	var position cr.Position
	var failure error
	go func() {
		defer close(done)
		position, failure = src.CaptureRetained(ctx, start, batch.tip, batch.sizes, func(ctx context.Context, cursor uint64) ([]byte, error) {
			i := int(cursor - start.Cursor - 1)
			if i == len(batch.records)/2 {
				close(ready)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return batch.records[i], nil
		})
	}()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-ready:
	case <-done:
		t.Fatal("reader exited before the stall", failure)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !t.Run("transfer-"+last, func(t *testing.T) {
		for i := range set {
			if i == held {
				continue
			}
			i := i
			t.Run(set[i].witness.Tip.Stream.Volume, func(t *testing.T) {
				t.Parallel()
				sendLedgerBatch(t, &set[i], batches[i], false)
			})
		}
	}) {
		t.Fatal("peer delivery failed")
	}
	return func() {
		check(t, ctx.Err())
		cancel()
		<-done
		if position != (cr.Position{}) || !errors.Is(failure, context.Canceled) {
			t.Fatal("unexpected stalled read result", position, failure)
		}
	}
}

// The three peers agree with the writer. The stalled member still has
// its prior tip and image. All four local histories agree at zero backlog.
func checkUncaptured(t *testing.T, set []member, writer cr.FrozenGroup, latest func() ([]byte, error)) {
	t.Helper()
	partial, sources, targets := freeze(t, set)
	ids := make([]cr.Stream, len(set))
	for i, m := range set {
		ids[i] = m.witness.Tip.Stream
	}
	counts, err := cr.TryBacklogs(ids, sources)
	check(t, err)
	if len(counts) != len(set) {
		t.Fatal("partial backlog sample")
	}
	for i, v := range counts {
		if !v.Paused || v.PauseGeneration != set[i].witness.PauseGeneration || v.Records() != 0 || v.PayloadBytes() != 0 {
			t.Fatal("unexpected backlog", v)
		}
	}
	check(t, partial.CheckSources(sources))
	check(t, partial.CheckTargets(targets))
	never := func([][]byte) error { t.Fatal("unpublished batch reached application"); return nil }
	if err := partial.InspectCurrent(sources, targets, latest, never); !errors.Is(err, cr.ErrWriterPin) {
		t.Fatal("stale member matched writer record", err)
	}
	if err := writer.InspectCurrent(sources, targets, latest, never); !errors.Is(err, cr.ErrSequence) {
		t.Fatal("missing capture admitted", err)
	}
}

func sendLedgerBatch(t *testing.T, m *member, batch fixtureBatch, interrupt bool) {
	t.Helper()
	start := m.witness.Tip
	ctx := context.Background()
	got, err := m.source.CaptureRetained(ctx, start, batch.tip, batch.sizes, func(_ context.Context, cursor uint64) ([]byte, error) {
		return batch.records[cursor-start.Cursor-1], nil
	})
	check(t, err)
	if got != batch.tip {
		t.Fatal("retained input differs from the independent writer")
	}
	m.queued, m.charge, m.lost = 0, 0, nil
	stats, err := m.source.DrainGroupsPaced(ctx, 8<<20, func(_ context.Context, group []cr.Record) ([]byte, error) {
		if interrupt && group[len(group)-1].Sequence == batch.tip.Cursor-start.Stream.Seed.Cursor {
			m.queued = uint64(len(group))
			for _, r := range group {
				m.charge += uint64(len(r.Payload))
			}
			return nil, io.ErrClosedPipe
		}
		ack, e := m.target.ApplyGroup(group)
		if e != nil {
			return nil, e
		}
		return ack.MarshalBinary()
	})
	if interrupt {
		if !errors.Is(err, io.ErrClosedPipe) || m.queued == 0 {
			t.Fatal("failed to interrupt delivery", err)
		}
	} else {
		check(t, err)
	}
	if stats.InitialBacklog != uint64(len(batch.records)) || stats.FinalBacklog != m.queued ||
		stats.ConfirmedRecords+m.queued != stats.InitialBacklog || stats.AttemptedBytes != batch.payload ||
		stats.ConfirmedBytes+m.charge != batch.payload {
		t.Fatal(stats)
	}
}

func loseLedgerReply(t *testing.T, m *member, disconnect bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stats, err := m.source.DrainGroupsPaced(ctx, 8<<20, func(_ context.Context, group []cr.Record) ([]byte, error) {
		ack, err := m.target.ApplyGroup(group)
		check(t, err)
		raw, err := ack.MarshalBinary()
		check(t, err)
		m.lost = bytes.Clone(raw)
		if disconnect {
			return nil, io.ErrUnexpectedEOF
		}
		cancel()
		return raw, nil
	})
	var want error = context.Canceled
	if disconnect {
		want = io.ErrUnexpectedEOF
	}
	if !errors.Is(err, want) || len(m.lost) == 0 || stats.InitialBacklog != m.queued ||
		stats.FinalBacklog != m.queued || stats.AttemptedBytes != m.charge || stats.ConfirmedBytes != 0 ||
		stats.ConfirmedRecords != 0 {
		t.Fatal("lost reply advanced the source", stats, err)
	}
}
