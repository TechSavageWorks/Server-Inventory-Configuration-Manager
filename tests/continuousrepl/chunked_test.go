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

// Python hashes its own stopped files in 1 MiB reads. Rebuild the compact
// index independently of MeasureChunks. These are fixed fixture names,
// never filenames supplied by the protocol.
func readChunkedStock(t *testing.T, root, action string, previous []cr.FixtureFile, lastID uint64) ([]cr.FixtureFile, []cr.ChunkFile) {
	t.Helper()
	raw := sqlite(t, "chunked.py", root, action)
	var index []cr.FixtureFile
	var files []cr.ChunkFile
	left := int64(cr.MaxChunkSetBytes)
	for i, name := range stockNames {
		if len(raw) < 8 {
			t.Fatal("short writer index")
		}
		n := int64(binary.BigEndian.Uint64(raw[:8]))
		f, err := os.Open(filepath.Join(root, name))
		if n == -1 && i == 1 {
			if !os.IsNotExist(err) {
				t.Fatal("expected missing log", err)
			}
			raw = raw[8:]
			continue
		}
		check(t, err)
		t.Cleanup(func() { f.Close() })
		info, err := f.Stat()
		check(t, err)
		if n < 0 || n > left || !info.Mode().IsRegular() || n != info.Size() {
			t.Fatal("writer extent mismatch", name, n, info.Size())
		}
		left -= n
		end := 8 + ((n+cr.ChunkBytes-1)/cr.ChunkBytes)*sha256.Size
		if end > int64(len(raw)) {
			t.Fatal("short hash list")
		}
		meta := append([]byte("continuousrepl/chunks/v1"), raw[:end]...)
		raw = raw[end:]
		var id uint64
		if i < len(previous) {
			id = previous[i].ID
		} else {
			lastID++
			id = lastID
		}
		index = append(index, cr.FixtureFile{Name: name, ID: id, Data: meta})
		files = append(files, cr.ChunkFile{Name: name, ID: id, Size: n, Content: f})
	}
	if len(raw) != 0 {
		t.Fatal("unknown member or trailing data")
	}
	return index, files
}

// A failed materialization must leave publication pending. The next check
// uses a fresh directory and recovers on a copy without shared memory.
func checkChunkedStock(t *testing.T, rows, last, width int, short bool) func([]cr.ChunkFile) error {
	t.Helper()
	return func(files []cr.ChunkFile) error {
		if len(files) < 1 || len(files) > 2 {
			return cr.ErrReconcile
		}
		dir := t.TempDir()
		for i, f := range files {
			if f.Name != stockNames[i] {
				return cr.ErrReconcile
			}
			out, e := os.OpenFile(filepath.Join(dir, stockNames[i]), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			check(t, e)
			length := f.Size
			if short && i == 0 {
				length /= 2
			}
			n, e := io.Copy(out, io.NewSectionReader(f.Content, 0, length))
			check(t, e)
			check(t, out.Sync())
			check(t, out.Close())
			if n != f.Size {
				return io.ErrShortWrite
			}
		}
		want := append(stockDigest(rows, last, width), stockDigest(rows, last+1, width)...)
		if !bytes.Equal(sqlite(t, stockScript, dir, "recover"), want) {
			return cr.ErrReconcile
		}
		return nil
	}
}

// The first stopped WAL still recovers correctly with the second
// database, but omits a whole committed batch. Keep a private copy so
// even the uncommitted tail is independent of the next writer's reuse.
func saveChunkedWAL(t *testing.T, path string, f cr.ChunkFile) {
	t.Helper()
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	check(t, err)
	defer out.Close()
	n, err := io.Copy(out, io.NewSectionReader(f.Content, 0, f.Size))
	check(t, err)
	if n != f.Size || f.Size <= 0 {
		t.Fatal("incomplete first WAL")
	}
	check(t, out.Sync())
}

func rejectStaleWAL(t *testing.T, path string, files []cr.ChunkFile, prior []cr.FixtureFile,
	replica cr.ChunkReplica, guard *cr.GuardedFiles, rows, last, batch, width int) {
	t.Helper()
	ctx := context.Background()
	f, err := os.Open(path)
	check(t, err)
	defer f.Close()
	info, err := f.Stat()
	check(t, err)
	if len(files) != 2 || len(prior) != 2 || files[1].Size <= info.Size() || files[1].ID != prior[1].ID {
		t.Fatal("expected WAL growth with the same identity")
	}
	stale := []cr.ChunkFile{files[0], {Name: files[1].Name, ID: files[1].ID, Size: info.Size(), Content: f}}
	old, err := cr.MeasureChunks(ctx, stale)
	check(t, err)
	if !bytes.Equal(old[0].Data, prior[0].Data) || !bytes.Equal(old[1].Data, prior[1].Data) {
		t.Fatal("stale control did not match the previous stop")
	}
	check(t, checkChunkedStock(t, rows, last-batch, width, false)(stale))
	if err := checkChunkedStock(t, rows, last, width, false)(stale); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("older but consistent copy passed the current application check", err)
	}
	err = replica.Publish(ctx, guard, stale, func([]cr.ChunkFile) error {
		t.Fatal("reached validation with stale writer data")
		return nil
	})
	if !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted an old WAL with a current signed index", err)
	}
}

type stockGuard struct {
	segment       uint64
	local, remote string
	pub, logPub   ed25519.PublicKey
	key, logKey   ed25519.PrivateKey
	a             *cr.FileAuthority
	log           *cr.GuardLog
	g             *cr.GuardedFiles
}

func newStockGuard(t *testing.T) *stockGuard {
	v := &stockGuard{local: t.TempDir(), remote: t.TempDir()}
	var e error
	v.pub, v.key, e = ed25519.GenerateKey(nil)
	check(t, e)
	v.logPub, v.logKey, e = ed25519.GenerateKey(nil)
	check(t, e)
	t.Cleanup(func() {
		if v.a != nil {
			v.a.Close()
		}
		if v.log != nil {
			v.log.Close()
		}
	})
	return v
}

func (v *stockGuard) enroll(t *testing.T, s cr.FileSet, sig []byte) {
	t.Helper()
	var e error
	v.a, e = cr.CreateFileAuthority(v.local, v.pub, s, sig)
	check(t, e)
	v.log, e = cr.CreateGuardLog(v.remote, v.logKey, v.a, s)
	check(t, e)
	_, e = v.log.Point()
	check(t, e)
	v.g, e = cr.GuardFiles(v.a, v.log, v.logPub)
	check(t, e)
}

func (v *stockGuard) reopen(t *testing.T, floor cr.GuardPoint) {
	t.Helper()
	check(t, v.log.Close())
	check(t, v.a.Close())
	var e error
	if v.segment == 0 {
		v.log, e = cr.OpenGuardLog(v.remote, v.logKey, floor)
	} else {
		v.log, e = cr.OpenGuardSegment(v.remote, v.logKey, cr.GuardCursor{Segment: v.segment, Point: floor})
	}
	check(t, e)
	v.a, e = cr.OpenFileAuthority(v.local, v.pub)
	check(t, e)
	v.g, e = cr.GuardFiles(v.a, v.log, v.logPub)
	check(t, e)
}

// Two contending writers, one reader snapshot and an uncommitted final
// transaction. Only the stopped inventory is replicated. The observed
// operations are synthetic index changes, not SQLite system calls.
func TestSQLiteChunkedRecovery(t *testing.T) {
	exerciseChunkedStock(t, 16384, 48, nil)
}

func exerciseChunkedStock(t *testing.T, rows, batch int, handoffs *stockHandoffs) {
	ctx := context.Background()
	root := t.TempDir()
	saved := t.TempDir()
	authority := newStockGuard(t)
	var current cr.FileSet
	var previous []cr.FixtureFile
	last, width := 0, 512
	var previousSize int64
	actions := []string{fmt.Sprintf("init-%d", rows), "write", "write", "truncate", "close"}
	var changes *stockDelta
	if handoffs != nil {
		changes = handoffs.changes
		actions = append(actions, "write", "write", "truncate", "close")
	}
	actions = append(actions, "write", "compact")
	lastRoll := 0
	next := 0
	advance := func(t *testing.T) {
		step := next
		action := actions[step]
		if action == "write" {
			action = fmt.Sprintf("write-%d-%d", last, last+batch)
			last += batch
		} else if action == "compact" {
			width = 128
		}
		op := operation(uint64(step + 1))
		var writerIndex, observed []cr.FixtureFile
		var files []cr.ChunkFile
		var independent cr.FileSet
		var signature []byte
		var err error
		if step == 0 {
			writerIndex, files = readChunkedStock(t, root, action, nil, 0)
			independent, err = cr.FreezeFiles("chunked-stock", op, cr.FileStop{Files: writerIndex})
			check(t, err)
			signature = ed25519.Sign(authority.key, independent.SigningBytes())
			observed, err = cr.MeasureChunks(ctx, files)
			check(t, err)
			current, err = cr.RestoreFiles(authority.pub, independent.Anchor(), observed, signature)
			check(t, err)
			authority.enroll(t, current, signature)
		} else {
			base := current
			current, err = authority.g.CaptureFiles(ctx, base, op, func(ctx context.Context, record func(cr.FileChange) error) (cr.FileStop, []byte, error) {
				anchor := base.Anchor()
				writerIndex, files = readChunkedStock(t, root, action, previous, anchor.LastID)
				trace := stockChanges(anchor.Cursor, previous, writerIndex)
				stop := cr.FileStop{Cursor: anchor.Cursor + uint64(len(trace)), Files: writerIndex}
				candidate, e := base.Replace(ctx, op, trace, stop)
				check(t, e)
				independent = candidate
				signature = ed25519.Sign(authority.key, candidate.SigningBytes())
				observed, e = cr.MeasureChunks(ctx, files)
				check(t, e)
				changes := stockChanges(anchor.Cursor, previous, observed)
				for _, c := range changes {
					check(t, record(c))
				}
				return cr.FileStop{Cursor: anchor.Cursor + uint64(len(changes)), Files: observed}, signature, nil
			})
			check(t, err)
		}
		if current.Anchor() != independent.Anchor() {
			t.Fatal("capture did not reach writer boundary")
		}
		writerPlan, err := independent.Chunks()
		check(t, err)
		chunkSig := ed25519.Sign(authority.key, writerPlan.SigningBytes())
		plan, err := current.Chunks()
		check(t, err)
		if step == 0 && plan.Bytes() <= 8<<20 {
			t.Fatal("initial database did not exceed old fixture limit")
		}
		switch action {
		case "truncate":
			if len(files) != 2 || len(previous) != 2 || files[1].Size != 0 || files[1].ID != previous[1].ID {
				t.Fatal("expected the same empty WAL")
			}
		case "close", "compact":
			if len(files) != 1 {
				t.Fatal("expected a database without its WAL")
			}
			if action == "compact" && files[0].Size >= previousSize {
				t.Fatal("database did not shrink")
			}
		default:
			if step == 0 {
				if len(files) != 1 {
					t.Fatal("unexpected initial WAL")
				}
			} else if len(files) != 2 || files[1].Size == 0 {
				t.Fatal("missing WAL")
			}
		}
		if step+1 < len(actions) && actions[step] == "write" && actions[step+1] == "write" {
			saveChunkedWAL(t, filepath.Join(saved, fmt.Sprintf("%d.wal", step)), files[1])
		}
		ids, _ := current.Seeds()
		pairs := stockPairs(t, ids)
		_, q, d := freeze(t, pairs)
		check(t, authority.g.Stage(ctx, current, q, d))
		dir := changes.directory(t, step)
		replica := cr.ChunkReplica{Index: current, Signature: chunkSig, Sources: q, Targets: d}
		minimum, err := authority.log.Point()
		check(t, err)
		reopen := func(floor cr.GuardPoint) {
			if replica.Store != nil {
				check(t, replica.Store.Close())
			}
			authority.reopen(t, floor)
			restored, e := cr.RestoreFiles(authority.pub, independent.Anchor(), writerIndex, signature)
			check(t, e)
			p, e := restored.Chunks()
			check(t, e)
			for i := range pairs {
				pairs[i].reopen(t)
			}
			_, replica.Sources, replica.Targets = freeze(t, pairs)
			replica.Index = restored
			replica.Store = resumeChunks(t, dir, p)
		}

		var attempted int64
		if changes != nil && step > 0 {
			x := stockTransfer{guard: authority, receiver: &replica, floor: minimum, reopen: reopen, plan: plan, writer: files}
			attempted = changes.copy(t, step, dir, x, previous, writerIndex)
		} else {
			var onDisconnect func(int)
			if handoffs != nil {
				onDisconnect = func(nextBlock int) {
					handoffs.interrupt(t, step, nextBlock, minimum, authority, &replica, files, reopen)
				}
			}
			replica.Store, attempted = transferChunks(t, dir, plan, files, onDisconnect)
		}
		if step > 1 && actions[step] == "write" && actions[step-1] == "write" {
			rejectStaleWAL(t, filepath.Join(saved, fmt.Sprintf("%d.wal", step-1)), files, previous, replica, authority.g, rows, last, batch, width)
		}
		err = replica.Publish(ctx, authority.g, files, checkChunkedStock(t, rows, last, width, true))
		if !errors.Is(err, io.ErrShortWrite) {
			t.Fatal("expected short recovery", err)
		}
		never := func([]cr.ChunkFile) error { t.Fatal("inspected a failed recovery"); return nil }
		if err = replica.Inspect(ctx, authority.g, never); !errors.Is(err, cr.ErrWriterPin) {
			t.Fatal("published a failed recovery", err)
		}
		reopen(minimum)
		recoverStock := checkChunkedStock(t, rows, last, width, false)
		byteChecks := 0
		validate := func(received []cr.ChunkFile) error {
			if changes != nil {
				if err := sameStockFiles(files, received); err != nil {
					return err
				}
				byteChecks++
			}
			return recoverStock(received)
		}
		check(t, replica.Publish(ctx, authority.g, files, validate))
		// Simulate losing the publication reply. Only the independently
		// retained pre-publication minimum is available after restart.
		reopen(minimum)
		check(t, replica.Inspect(ctx, authority.g, validate))
		point, err := authority.log.Point()
		check(t, err)
		if point.Index != uint64(2+3*(step-lastRoll)) {
			t.Fatalf("unexpected log index %d", point.Index)
		}
		t.Logf("action=%s rows=%d width=%d movements=%d bytes=%d chunks=%d attempted=%d files=%d log=%d",
			action, rows, width, last, plan.Bytes(), plan.Count(), attempted, len(files), point.Index)
		if handoffs != nil && step%2 == 1 {
			authority.roll(t, point, &replica, reopen, validate)
			lastRoll = step
		}
		if changes != nil {
			if byteChecks != 2+step%2 {
				t.Fatal("missing whole-file checks", byteChecks)
			}
			t.Logf("verified stock step=%d bytes=%d checks=%d", step, plan.Bytes(), byteChecks)
			changes.dir, changes.anchor = dir, replica.Index.Anchor()
			changes.indexSig, changes.dataSig = signature, chunkSig
			if step == len(actions)-1 {
				at := cr.GuardCursor{Segment: authority.segment, Point: point}
				check(t, authority.log.Close())
				check(t, cr.VerifyGuardArchive(ctx, os.DirFS(authority.remote), authority.logPub, at))
				t.Logf("verified incremental archive segment=%d entries=%d digest=%x", at.Segment, point.Index, point.Digest)
			}
		}
		previous = writerIndex
		previousSize = files[0].Size
		next++
	}
	for step, action := range actions {
		t.Run(fmt.Sprintf("%d-%s", step, action), func(t *testing.T) {
			// When -run selects one stop, rebuild its prior history.
			// Each setup subtest closes its handles before the next writer.
			for i := next; i < step; i++ {
				if !t.Run(fmt.Sprintf("setup-%d", i), advance) {
					return
				}
				if next == i {
					t.Skip("SQLite setup unavailable")
				}
			}
			advance(t)
		})
		if t.Failed() {
			return
		}
	}
}
