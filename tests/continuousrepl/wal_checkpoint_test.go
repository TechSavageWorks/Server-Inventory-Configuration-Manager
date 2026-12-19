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

	cr "serverinventory/internal/continuousrepl"
)

// A stopped database, a padded write-ahead log and a separately witnessed
// nine-byte presence and length record. Padding alone cannot distinguish an
// absent log from an empty one. This only models these three test streams.
func stoppedCatalog(t *testing.T, dir string, capacity int) [][]byte {
	t.Helper()
	main, err := os.ReadFile(filepath.Join(dir, "inventory.db"))
	check(t, err)
	wal, err := os.ReadFile(filepath.Join(dir, "inventory.db-wal"))
	status := make([]byte, 9)
	if err == nil {
		status[0] = 1
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	binary.BigEndian.PutUint64(status[1:], uint64(len(wal)))
	if capacity == 0 {
		capacity = len(wal)
	}
	if len(wal) > capacity {
		t.Fatal("log outgrew the test image")
	}
	padded := make([]byte, capacity)
	copy(padded, wal)
	return [][]byte{main, padded, status}
}

func inspectCatalog(t *testing.T, files [][]byte, last int, oldWAL, events []byte) error {
	t.Helper()
	if len(files) != 3 || len(files[2]) != 9 {
		return cr.ErrCheckpoint
	}
	dir := t.TempDir()
	check(t, os.WriteFile(filepath.Join(dir, "inventory.db"), files[0], 0600))
	wal, status := files[1], files[2]
	path := filepath.Join(dir, "inventory.db-wal")
	if len(oldWAL) > 0 {
		// Negative control on a separate copy. Integrity succeeds with the
		// prior WAL at exactly the same length, but two commits disappear.
		stale := t.TempDir()
		check(t, os.WriteFile(filepath.Join(stale, "inventory.db"), files[0], 0600))
		check(t, os.WriteFile(filepath.Join(stale, "inventory.db-wal"), oldWAL, 0600))
		if got := sqlite(t, "catalog.py", stale, "read"); !bytes.Equal(got, events) {
			t.Fatal("unexpected previous log contents")
		}
	}
	n := binary.BigEndian.Uint64(status[1:])
	if status[0] > 1 || n > uint64(len(wal)) || status[0] == 0 && n != 0 || len(bytes.Trim(wal[n:], "\x00")) != 0 {
		return cr.ErrPayload
	}
	if status[0] != 0 {
		check(t, os.WriteFile(path, wal[:n], 0600))
	}
	// Opening SQLite can create or remove the file. Check its presence and
	// length on the private copy before giving SQLite the first handle.
	info, err := os.Stat(path)
	if status[0] == 0 {
		if !os.IsNotExist(err) {
			return cr.ErrPayload
		}
	} else if err != nil || info.Size() != int64(n) {
		return cr.ErrPayload
	}
	sqlite(t, "catalog.py", dir, "recover-"+strconv.Itoa(last))
	return nil
}

func TestSQLiteWALCheckpoint(t *testing.T) {
	root := t.TempDir()
	sqlite(t, "catalog.py", root, "prepare")
	dir := filepath.Join(root, "a")
	events, err := os.ReadFile(filepath.Join(dir, "events"))
	check(t, err)
	if len(events) != 24*8 {
		t.Fatal("invalid writer events")
	}
	initial := stoppedCatalog(t, dir, 0)
	size := len(initial[1])
	if size <= 4096 {
		t.Fatal("expected uncheckpointed frames")
	}
	// The seed branch contains the original database and a zero-length log.
	seedDir := filepath.Join(root, "seed")
	seedStatus := stoppedCatalog(t, seedDir, size)[2]
	check(t, os.WriteFile(filepath.Join(seedDir, "wal-status"), seedStatus, 0600))
	set := make([]member, 3)
	base := make([][]byte, len(set))
	for i, name := range []string{"inventory.db", "inventory.db-wal", "wal-status"} {
		set[i], base[i] = seedReplay(t, root, name, len(initial[i]), 4096, 1<<20)
		r, err := cr.CreateRetentionLog(set[i].directory, set[i].witness.Tip.Stream, 256<<10)
		check(t, err)
		check(t, r.Close())
	}
	authority := ledgerAuthority{dir: t.TempDir(), pins: t.TempDir()}
	var generation uint64
	for _, step := range []struct {
		phase string
		last  int
	}{
		{"initial", 24}, {"reuse", 26}, {"truncate", 26}, {"absent", 26}, {"recreate", 27},
	} {
		current := initial
		if step.phase != "initial" {
			generation++
			authority.resume(t, set, generation)
			sqlite(t, "catalog.py", dir, "advance-"+step.phase)
			current = stoppedCatalog(t, dir, size)
		}
		var stale []byte
		wal, status := current[1], current[2]
		length := binary.BigEndian.Uint64(status[1:])
		switch step.phase {
		case "reuse":
			stale = base[1]
			// The header salts change on reuse. The new commits replace only
			// the start of the prior physical log.
			if length != uint64(size) || bytes.Equal(stale[16:24], wal[16:24]) ||
				!bytes.Equal(stale[size-4096:], wal[size-4096:]) {
				t.Fatal("expected a new WAL salt and a residual tail at the same length")
			}
		case "truncate":
			if status[0] != 1 || length != 0 {
				t.Fatal("expected an existing empty log")
			}
		case "absent":
			if status[0] != 0 || !bytes.Equal(base[0], current[0]) || !bytes.Equal(base[1], wal) {
				t.Fatal("only log presence should change")
			}
		case "recreate":
			if length == 0 || length >= uint64(size) {
				t.Fatal("expected a shorter new log")
			}
		}
		traces := make([]cr.FixtureTrace, len(set))
		for i := range set {
			m := &set[i]
			batch := fileChanges(t, m.witness.Tip, base[i], current[i], 4096)
			traces[i] = cr.FixtureTrace{From: m.witness.Tip, Image: base[i], Changes: batch.records}
			stageLedgerLog(t, m, batch, false)
			m.witness.Tip = batch.tip
			m.witness.ImageDigest = sha256.Sum256(current[i])
			if step.phase == "absent" && i == 2 {
				if len(batch.records) != 1 || batch.payload != 13 {
					t.Fatal("expected one nine-byte status change plus its offset")
				}
				m.queued, m.charge = 1, batch.payload
				loseLedgerReply(t, m, true)
			} else {
				finishLedger(t, *m, nil)
			}
		}
		generation++
		pauseLedgerSet(t, set, generation)
		for i := range set {
			set[i].reopen(t)
		}
		if stale != nil {
			// A new cursor must not authenticate a stale, same-size log.
			refs := []cr.FrozenFixture{set[0].witness, set[1].witness, set[2].witness}
			refs[1].ImageDigest = sha256.Sum256(stale)
			wrong, err := cr.NewFrozenGroup(refs)
			check(t, err)
			pin, err := wrong.WriterPinFromTrace(context.Background(), authority.previous, traces)
			if pin != nil || !errors.Is(err, cr.ErrWriterPin) {
				t.Fatalf("stale WAL: %v", err)
			}
		}
		if step.phase == "absent" {
			never := func([][]byte) error { t.Fatal("inspected before confirming absence"); return nil }
			if err := authority.inspect(t, set, generation, traces, never); !errors.Is(err, cr.ErrSequence) {
				t.Fatalf("missing presence receipt: %v", err)
			}
			generation++
			authority.resume(t, set, generation)
			retryJournal(t, set[2])
			generation++
			pauseLedgerSet(t, set, generation)
			for i := range set {
				set[i].reopen(t)
				traces[i] = cr.FixtureTrace{From: set[i].witness.Tip, Image: current[i]}
			}
		}
		checked := 0
		check(t, authority.inspect(t, set, generation, traces, func(images [][]byte) error {
			checked++
			return inspectCatalog(t, images, step.last, stale, events)
		}))
		if checked != 1 {
			t.Fatal("expected one catalog inspection")
		}
		base = current
		t.Logf("%s: generation %d, present %d, WAL bytes %d, commits %d", step.phase, generation, status[0], length, step.last)
	}
}
