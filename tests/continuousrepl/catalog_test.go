package continuousrepl_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// A single transaction in the middle differs. All streams finish at the
// same cursors in both histories. Each has its own valid durable receipt.
func TestPacedSQLiteCatalog(t *testing.T) {
	root := t.TempDir()
	t.Log("SQLite", strings.TrimSpace(string(sqlite(t, "catalog.py", root, "prepare"))))
	main := replay(t, root, "a", "inventory.db", 4096, false)
	var versions [2][3]member
	for i, branch := range []string{"a", "b"} {
		versions[i] = [3]member{
			replay(t, root, branch, "inventory.db-wal", 4096, false),
			replay(t, root, branch, "events", 8, false),
			replay(t, root, branch, "seal", sha256.Size, false),
		}
	}
	for i, a := range versions[0] {
		b := versions[1][i].witness
		if a.witness.Tip.Stream != b.Tip.Stream || a.witness.Tip.Cursor != b.Tip.Cursor || a.witness.ImageDigest == b.ImageDigest {
			t.Fatal("expected different data with identical stream identity and cursor")
		}
	}
	var trusted cr.FrozenGroup
	var selected string
	mismatch := errors.New("catalog, events and seal disagree")
	for mask := 0; mask < 8; mask++ {
		set := []member{main}
		for i := 0; i < 3; i++ {
			set = append(set, versions[(mask>>i)&1][i])
		}
		group, sources, targets := freeze(t, set)
		var err error
		if mask == 0 {
			trusted = group // original stopped writer's independent ordered witnesses
		} else {
			err = trusted.Inspect(sources, targets, func([][]byte) error {
				t.Fatal("untrusted history reached application inspection")
				return nil
			})
			if !errors.Is(err, cr.ErrSequence) {
				t.Fatalf("history %03b: %v", mask, err)
			}
		}
		// Even if presented with a fresh witness per member, a mixed
		// group must not pass the application-level consistency check.
		dir := t.TempDir()
		err = group.Inspect(sources, targets, func(images [][]byte) error {
			for i, name := range []string{"inventory.db", "inventory.db-wal"} {
				check(t, os.WriteFile(filepath.Join(dir, name), images[i], 0600))
			}
			rows := sqlite(t, "catalog.py", dir, "read")
			if len(rows) != 24*8 {
				t.Fatal("missing committed rows or an uncommitted row survived")
			}
			seal := sha256.Sum256(images[2])
			if !bytes.Equal(rows, images[2]) || !bytes.Equal(seal[:], images[3]) {
				return mismatch
			}
			return nil
		})
		if mask == 0 || mask == 7 {
			check(t, err)
			if mask == 0 {
				selected = dir
			}
		} else if !errors.Is(err, mismatch) || !errors.Is(err, cr.ErrReconcile) {
			t.Fatalf("mixed history %03b: %v", mask, err)
		}
	}
	t.Log(strings.TrimSpace(string(sqlite(t, "catalog.py", selected, "boundaries"))))
}
