package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// Recover the two attached databases in both opening orders. A target
// may have every byte while the sources still lack the journal receipts.
func TestPacedSQLiteLedgers(t *testing.T) {
	root := t.TempDir()
	sqlite(t, "ledgers.py", root, "prepare")
	names := []string{"debit.db", "credit.db", "debit.db-journal", "credit.db-journal"}
	var set []member
	var committed []byte
	for i, name := range names {
		set = append(set, replay(t, root, "source", name, 4096, i >= 2))
		if i < 2 {
			data, err := os.ReadFile(filepath.Join(root, "committed", name))
			check(t, err)
			digest := sha256.Sum256(data)
			committed = append(committed, digest[:]...)
		}
	}
	group, src, dst := freeze(t, set)
	check(t, group.CheckTargets(dst))
	if err := group.CheckTargets(dst[:3]); !errors.Is(err, cr.ErrCheckpoint) {
		t.Fatal("accepted missing journal")
	}
	swapped := []*cr.Target{dst[0], dst[1], dst[3], dst[2]}
	if err := group.CheckTargets(swapped); !errors.Is(err, cr.ErrStream) {
		t.Fatal("accepted exchanged journals")
	}
	// Reopen a common paused boundary after each confirmed journal.
	// Application recovery must still be blocked with just one receipt missing.
	for next := 2; next < len(set); next++ {
		err := group.Inspect(src, dst, func([][]byte) error {
			t.Fatal("unconfirmed journal reached application recovery")
			return nil
		})
		if !errors.Is(err, cr.ErrSequence) {
			t.Fatal(err)
		}
		for i, m := range set {
			id := m.witness.Tip.Stream
			generation := m.witness.PauseGeneration
			e := src[i].CheckFrozenSource(m.witness.Tip, generation)
			if i < next {
				check(t, e)
			} else if !errors.Is(e, cr.ErrSequence) {
				t.Fatal("missing journal proof was accepted")
			}
			check(t, dst[i].SetPaused(id, generation+1, false))
			check(t, src[i].SetPaused(id, generation+1, false))
		}
		retryJournal(t, set[next])
		for i := range set {
			m := &set[i]
			id := m.witness.Tip.Stream
			m.witness.PauseGeneration += 2
			check(t, m.source.SetPaused(id, m.witness.PauseGeneration, true))
			check(t, m.target.SetPaused(id, m.witness.PauseGeneration, true))
			m.reopen(t)
		}
		old := group
		group, src, dst = freeze(t, set)
		if e := old.CheckSources(src); !errors.Is(e, cr.ErrPaused) {
			t.Fatal("old Pause generation accepted")
		}
		check(t, group.CheckTargets(dst))
	}
	check(t, group.Inspect(src, dst, func(images [][]byte) error {
		dir := t.TempDir()
		for i, data := range images {
			check(t, os.WriteFile(filepath.Join(dir, names[i]), data, 0600))
		}
		hashes := sqlite(t, "ledgers.py", dir, "recover")
		if !bytes.Equal(hashes, bytes.Repeat(committed, 2)) {
			return errors.New("rollback differs from commit 4")
		}
		return nil
	}))
}

func retryJournal(t *testing.T, m member) {
	t.Helper()
	start, err := m.target.Progress()
	check(t, err)
	stats, e := m.source.DrainGroupsPaced(context.Background(), 8<<20, func(_ context.Context, g []cr.Record) ([]byte, error) {
		ack, err := m.target.ApplyGroup(g)
		check(t, err)
		raw, err := ack.MarshalBinary()
		check(t, err)
		if uint64(len(g)) != m.queued || !bytes.Equal(raw, m.lost) {
			t.Fatal("journal replay changed")
		}
		return raw, nil
	})
	check(t, e)
	if stats.InitialBacklog != m.queued || stats.FinalBacklog != 0 || stats.ConfirmedRecords != m.queued ||
		stats.AttemptedBytes != m.charge || stats.ConfirmedBytes != m.charge {
		t.Fatal(stats)
	}
	t.Logf("%s replayed %d records, %d bytes", m.witness.Tip.Stream.Volume, m.queued, m.charge)

	end, err := m.target.Progress()
	check(t, err)
	if end.StoredBytes != start.StoredBytes || end.AppliedCursor != start.AppliedCursor {
		t.Fatal("journal duplicate grew target history")
	}
}
