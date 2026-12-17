package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

const stockScript = "changing.py"

var stockNames = [2]string{"stock.db", "stock.db-wal"}

// Check the writer's export against an independent reading of the stopped
// files. The two names are fixture constants. Never open a supplied label.
// IDs describe this fixture's operations. They are not OS file IDs.
// Only this writer's prescribed close step may retire a log identity.
func stockImages(t *testing.T, root string, raw []byte, prior []cr.FixtureFile, lastID uint64) (export, observed []cr.FixtureFile) {
	t.Helper()
	if len(raw) < 8 {
		t.Fatal("missing stock export")
	}
	n := int64(binary.BigEndian.Uint32(raw))
	m := int64(int32(binary.BigEndian.Uint32(raw[4:])))
	if n <= 0 || n > 8<<20 || m < -1 || m > (8<<20)-n {
		t.Fatal("invalid image lengths", n, m)
	}
	raw = raw[8:]
	for i, length := range []int64{n, m} {
		data, err := os.ReadFile(filepath.Join(root, stockNames[i]))
		if length == -1 {
			if !os.IsNotExist(err) {
				t.Fatal("unexpected WAL", err)
			}
			continue
		}
		check(t, err)
		if length > int64(len(raw)) || !bytes.Equal(data, raw[:length]) {
			t.Fatal("writer changed during export")
		}
		id := lastID + 1
		if i < len(prior) {
			id = prior[i].ID
		} else {
			lastID++
		}
		export = append(export, cr.FixtureFile{Name: stockNames[i], ID: id, Data: raw[:length:length]})
		observed = append(observed, cr.FixtureFile{Name: stockNames[i], ID: id, Data: data})
		raw = raw[length:]
	}
	if len(raw) != 0 {
		t.Fatal("unexpected export tail")
	}
	return export, observed
}

// Generate an ordered synthetic refresh from two stopped writer images.
// This is not a trace of SQLite's own system calls.
func stockChanges(cursor uint64, prior, files []cr.FixtureFile) []cr.FileChange {
	var changes []cr.FileChange
	add := func(kind cr.FileAction, f cr.FixtureFile, offset int, data []byte) {
		cursor++
		changes = append(changes, cr.FileChange{Cursor: cursor, Action: kind, Name: f.Name, ID: f.ID, Offset: int64(offset), Data: data})
	}
	for i, f := range files {
		var old []byte
		if i < len(prior) {
			old = prior[i].Data
		} else {
			add(cr.CreateFile, f, 0, nil)
		}
		if len(f.Data) < len(old) {
			add(cr.ResizeFile, f, len(f.Data), nil)
		}
		const block = 64 << 10
		for off := 0; off < len(f.Data); off += block {
			end := off + block
			if end > len(f.Data) {
				end = len(f.Data)
			}
			if end > len(old) || !bytes.Equal(f.Data[off:end], old[off:end]) {
				add(cr.WriteFile, f, off, f.Data[off:end])
			}
		}
	}
	if len(prior) > len(files) {
		add(cr.DeleteFile, prior[1], 0, nil)
	}
	return changes
}

// Derive the expected application contents without opening either database.
// Every movement touches two balances. An unchanged total is insufficient.
func stockDigest(size, last, width int) []byte {
	balances := make([]int, size)
	for i := range balances {
		balances[i] = 100000 + i
	}
	var events []byte
	for seq := 1; seq <= last; seq++ {
		src := seq * 197 % size
		dst := (src + size/2) % size
		units := seq%19 + 1
		balances[src] -= units
		balances[dst] += units
		for _, v := range []int{seq, src, dst, units} {
			events = binary.BigEndian.AppendUint32(events, uint32(v))
		}
	}
	h := sha256.New()
	for i, balance := range balances {
		word := binary.BigEndian.AppendUint32(nil, uint32(i))
		h.Write(word)
		h.Write(binary.BigEndian.AppendUint32(nil, uint32(balance)))
		h.Write(binary.BigEndian.AppendUint32(nil, uint32(width)))
		h.Write(bytes.Repeat(word, width/4))
	}
	h.Write(events)
	return h.Sum(nil)
}

func stockRecovery(t *testing.T, files []cr.FixtureFile, size, last, width int) error {
	t.Helper()
	if len(files) < 1 || len(files) > 2 {
		return cr.ErrCheckpoint
	}
	root := t.TempDir()
	for i, f := range files {
		if f.Name != stockNames[i] {
			return cr.ErrCheckpoint
		}
		check(t, os.WriteFile(filepath.Join(root, stockNames[i]), f.Data, 0600))
	}
	want := append(stockDigest(size, last, width), stockDigest(size, last+1, width)...)
	if !bytes.Equal(sqlite(t, stockScript, root, "recover"), want) {
		return cr.ErrReconcile
	}
	return nil
}

func stockPairs(t *testing.T, ids []cr.Stream) []member {
	t.Helper()
	var pairs []member
	for _, id := range ids {
		dir := t.TempDir()
		q, err := cr.CreateBufferedSource(dir, id, 1024, 1024)
		check(t, err)
		t.Cleanup(func() { q.Close() })
		dst, err := cr.CreateTarget(dir, id, 1024)
		check(t, err)
		t.Cleanup(func() { dst.Close() })
		witness := cr.FrozenFixture{Tip: id.Boundary(), PauseGeneration: 1, ImageDigest: id.Seed.Digest}
		pairs = append(pairs, member{source: q, target: dst, witness: witness, directory: dir})
	}
	return pairs
}

// Complete the index but interrupt the contents seed. Alternate a short
// copy with a complete target whose receipt never reached the source.
func interruptStock(t *testing.T, ids []cr.Stream, images [][]byte, set []member, loseReply bool) {
	t.Helper()
	receipt, err := set[0].target.InstallSeed(ids[0], bytes.NewReader(images[0]))
	check(t, err)
	check(t, set[0].source.ConfirmSeed(receipt))
	check(t, set[0].source.SetPaused(ids[0], 1, true))
	check(t, set[0].target.SetPaused(ids[0], 1, true))
	body := images[1]
	if !loseReply {
		body = body[:len(body)/2]
	}
	_, err = set[1].target.InstallSeed(ids[1], bytes.NewReader(body))
	if loseReply {
		check(t, err)
	} else if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("expected interrupted seed", err)
	}
}

// Two writers contend while a reader retains its snapshot. Each write
// step exits inside the following transaction. Repeat creation, growth,
// truncation and deletion of the log, then shrink the main database.
func TestSQLiteChangingSet(t *testing.T) {
	const size = 2048
	const cycles = 2
	const batch = 16
	ctx := context.Background()
	writer, authority := t.TempDir(), t.TempDir()
	pub, key, err := ed25519.GenerateKey(nil)
	check(t, err)
	var a *cr.FileAuthority
	var current cr.FileSet
	var prev []cr.FixtureFile
	var old []member
	never := func([]cr.FixtureFile) error { t.Fatal("exposed an incomplete set"); return nil }
	reopen := func(set []member) {
		check(t, a.Close())
		a, err = cr.OpenFileAuthority(authority, pub)
		check(t, err)
		for i := range set {
			set[i].reopen(t)
		}
	}
	defer func() {
		if a != nil {
			check(t, a.Close())
		}
	}()
	last, width := 0, 512
	for step := 0; step <= 4*cycles+1; step++ {
		op := operation(uint64(step + 1))
		var action string
		if step > 0 {
			check(t, a.Reserve(current, op))
			_, q, d := freeze(t, old)
			if e := a.Inspect(current, q, d, never); !errors.Is(e, cr.ErrWriterPin) {
				t.Fatal("old set still current", e)
			}
			for _, m := range old {
				check(t, m.source.Close())
				check(t, m.target.Close())
			}
		}
		switch {
		case step == 0:
			action = fmt.Sprintf("init-%d", size)
		case step > 4*cycles:
			action = "compact"
			width = 128
		case step%4 == 3:
			action = "truncate"
		case step%4 == 0:
			action = "close"
		default:
			action = fmt.Sprintf("write-%d-%d", last, last+batch)
			last += batch
		}
		raw := sqlite(t, stockScript, writer, action)
		base := current.Anchor()
		export, files := stockImages(t, writer, raw, prev, base.LastID)
		changes := stockChanges(base.Cursor, prev, export)
		stop := cr.FileStop{Cursor: base.Cursor + uint64(len(changes)), Files: files}
		var next cr.FileSet
		if step == 0 {
			next, err = cr.FreezeFiles("stock", op, stop)
		} else {
			next, err = current.Replace(ctx, op, changes, stop)
		}
		check(t, err)
		sig := ed25519.Sign(key, next.SigningBytes())
		if step == 0 {
			a, err = cr.CreateFileAuthority(authority, pub, next, sig)
			check(t, err)
		} else {
			check(t, a.Prepare(next, sig))
		}
		wal := -1
		if len(files) == 2 {
			wal = len(files[1].Data)
		}
		switch {
		case action == "compact":
			if wal != -1 || len(files[0].Data) >= len(prev[0].Data) {
				t.Fatal("expected compaction")
			}
		case action == "truncate":
			if wal != 0 {
				t.Fatal("expected an empty log")
			}
		case action == "close":
			if wal != -1 || len(changes) != 1 || changes[0].Action != cr.DeleteFile {
				t.Fatal("expected deletion only")
			}
		case step == 0:
			if wal != -1 {
				t.Fatal("expected no log")
			}
		case step%4 == 1:
			if wal <= 0 || files[1].ID <= base.LastID {
				t.Fatal("expected a new log identity")
			}
		case step%4 == 2:
			if wal <= len(prev[1].Data) || !bytes.Equal(files[0].Data, prev[0].Data) {
				t.Fatal("expected WAL growth on the same database")
			}
			// The prior log and current database are internally sound,
			// yet lack one whole batch. Check on an isolated copy only.
			stale := []cr.FixtureFile{files[0], prev[1]}
			check(t, stockRecovery(t, stale, size, last-batch, width))
			if _, e := cr.RestoreFiles(pub, next.Anchor(), stale, sig); !errors.Is(e, cr.ErrWriterPin) {
				t.Fatal("accepted stale WAL", e)
			}
			if _, e := current.Replace(ctx, op, changes, cr.FileStop{Cursor: stop.Cursor, Files: stale}); !errors.Is(e, cr.ErrReconcile) {
				t.Fatal("missed growth", e)
			}
		}

		ids, images := next.Seeds()
		set := stockPairs(t, ids)
		interruptStock(t, ids, images, set, step%2 == 1)
		_, q, d := freeze(t, set)
		if e := a.Publish(next, q, d, never); !errors.Is(e, cr.ErrPhase) {
			t.Fatal("published without both receipts", e)
		}
		reopen(set)
		restored, e := cr.RestoreFiles(pub, next.Anchor(), files, sig)
		check(t, e)
		_, q, d = freeze(t, set)
		check(t, a.Stage(ctx, restored, q, d))
		if e := a.Inspect(restored, q, d, never); !errors.Is(e, cr.ErrWriterPin) {
			t.Fatal("visible before publication", e)
		}
		validate := func(got []cr.FixtureFile) error {
			if len(got) != len(files) {
				return cr.ErrReconcile
			}
			for i, f := range got {
				if f.Name != files[i].Name || f.ID != files[i].ID || !bytes.Equal(f.Data, files[i].Data) {
					return cr.ErrReconcile
				}
			}
			return stockRecovery(t, got, size, last, width)
		}
		check(t, a.Publish(restored, q, d, validate))
		reopen(set)
		_, q, d = freeze(t, set)
		check(t, a.Inspect(restored, q, d, validate))
		t.Logf("step=%d action=%s db=%d wal=%d id=%d changes=%d committed=%d", step, action, len(files[0].Data), wal, restored.Anchor().LastID, len(changes), last)
		old, current, prev = set, restored, files
	}
}
