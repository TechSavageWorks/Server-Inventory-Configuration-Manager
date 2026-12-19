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

func prepareLedgers(t *testing.T) (string, []string, []byte) {
	t.Helper()
	root := t.TempDir()
	sqlite(t, "ledgers.py", root, "prepare")
	names := []string{"debit.db", "credit.db", "debit.db-journal", "credit.db-journal"}
	var committed []byte
	for _, name := range names[:2] {
		data, err := os.ReadFile(filepath.Join(root, "committed", name))
		check(t, err)
		digest := sha256.Sum256(data)
		committed = append(committed, digest[:]...)
	}
	return root, names, committed
}

// SQLite may remove the journals on close. Inspect only a private copy.
func ledgerDigests(t *testing.T, names []string, images [][]byte, action string) []byte {
	t.Helper()
	dir := t.TempDir()
	for i, image := range images {
		if len(image) != 0 {
			check(t, os.WriteFile(filepath.Join(dir, names[i]), image, 0600))
		}
	}
	return sqlite(t, "ledgers.py", dir, action)
}

// Recover the two attached databases in both opening orders. A target
// may have every byte while the sources still lack the journal receipts.
func TestPacedSQLiteLedgers(t *testing.T) {
	root, names, committed := prepareLedgers(t)
	var set []member
	for i, name := range names {
		set = append(set, replay(t, root, "source", name, 4096, i >= 2))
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
		hashes := ledgerDigests(t, names, images, "recover")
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

// All available bytes can be durably confirmed even if the stopped source
// lost a journal or damaged its header before capture. Check both the original
// writer boundary and the recovered databases on separate private copies.
func TestPacedSQLiteIncompleteRollback(t *testing.T) {
	root, names, committed := prepareLedgers(t)
	check(t, os.Mkdir(filepath.Join(root, "damaged"), 0700))
	var set []member
	for _, name := range names {
		set = append(set, replay(t, root, "source", name, 4096, false))
	}
	original, _, _ := freeze(t, set)
	type variant struct {
		name string
		file member
	}
	var journals [2][]variant
	for i, name := range names[2:] {
		raw, err := os.ReadFile(filepath.Join(root, "source", name))
		check(t, err)
		raw[0] ^= 1 // Damage only the hot journal signature.
		check(t, os.WriteFile(filepath.Join(root, "damaged", name), raw, 0600))
		// Even a missing journal gets an empty stream so every source
		// can report zero backlog. The seed has no journal contents.
		damaged := replay(t, root, "damaged", name, 4096, false)
		a, b := set[i+2].witness.Tip, damaged.witness.Tip
		if a.Cursor != b.Cursor || a.Stream != b.Stream || a.Digest == b.Digest {
			t.Fatal("damaged journal must have a different chain at the same position")
		}
		journals[i] = []variant{
			{"intact", set[i+2]},
			{"missing", replay(t, root, "seed", name, 4096, false)},
			{"damaged", damaged},
		}
	}
	for _, left := range journals[0] {
		for _, right := range journals[1] {
			t.Run(left.name+"-"+right.name, func(t *testing.T) {
				files := []member{set[0], set[1], left.file, right.file}
				group, sources, targets := freeze(t, files)
				mismatch := errors.New("ledger rollback differs from commit 4")
				validate := func(images [][]byte) error {
					// Each case must pass SQLite integrity before both
					// digests are checked against the pre-crash files.
					hashes := ledgerDigests(t, names, images, "probe")
					if len(hashes) != 2*sha256.Size {
						t.Fatal("missing recovered ledger digests")
					}
					if !bytes.Equal(hashes, committed) {
						return mismatch
					}
					return nil
				}
				if left.name == "intact" && right.name == "intact" {
					check(t, original.Inspect(sources, targets, validate))
					return
				}
				err := original.Inspect(sources, targets, func([][]byte) error {
					t.Fatal("untrusted journal reached application recovery")
					return nil
				})
				if !errors.Is(err, cr.ErrSeed) && !errors.Is(err, cr.ErrSequence) {
					t.Fatalf("original boundary: %v", err)
				}
				// With a fresh witness derived from each captured file, the
				// independent pre-crash database digests still block the set.
				err = group.Inspect(sources, targets, validate)
				if !errors.Is(err, cr.ErrReconcile) || !errors.Is(err, mismatch) {
					t.Fatalf("application check: %v", err)
				}
			})
		}
	}
}
