//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// The SQLite child has exited with no COMMIT. Keep it stopped until a
// separate process has verified the interrupted files on the receiver.
// The kernel window stays active and the control owner never changes.
func (in *ntfsInput) holdWriter(t *testing.T, ctx context.Context, v *volume, l *pointLink, w LedgerCrash) {
	t.Helper()
	if !l.grouped || in.Mode != "hold" || in.Tip.Cursor != w.Cursor || in.Tip.Digest != w.Chain || l.last.Cursor > w.Cursor {
		t.Fatal("wrong prefix for the interrupted writer")
	}
	start := time.Now()
	before := l.last.Cursor
	n, err := in.q.DrainGroups(ctx, l.send)
	fail(t, err)
	if n != w.Cursor-before || l.last != in.Tip {
		t.Fatal("receiver did not confirm the interrupted prefix")
	}
	begin := time.Now()
	fail(t, in.q.SetPaused(l.id, 3, true))
	l.control(t, "hold")
	pause := time.Since(begin)
	check := func() {
		t.Helper()
		fail(t, in.q.CheckFrozenSource(in.Tip, 3))
		if count, err := in.q.DrainGroups(ctx, func(context.Context, []cr.Record) ([]byte, error) {
			t.Fatal("delivery while paused")
			return nil, cr.ErrPaused
		}); count != 0 || !errors.Is(err, cr.ErrPaused) {
			t.Fatal("early Pause lost")
		}
		noPoint(t, in.dir)
	}
	check()
	p := LedgerPrefix{Seed: in.pointSeed(), Crash: w}
	raw := writePoint(t, in.dir, "prefix.meta", p)
	again, err := DecodeLedgerPrefix(l.id.Epoch, raw)
	fail(t, err)
	if p != again {
		t.Fatal("early witness changed")
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		r := v.do(t, query, 0)
		if r.mode != active || r.identity != v.key || r.ack != w.Cursor || r.tail > w.Cursor+depth || ctx.Err() != nil || time.Now().After(deadline) {
			t.Fatalf("lost capture or early recovery timed out: %s", r)
		}
		_, err := os.Lstat(filepath.Join(in.dir, "prefix.ok"))
		if !os.IsNotExist(err) {
			fail(t, err)
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	check()
	validatePrefixFiles(t, in.dir, p)
	l.control(t, "continue")
	fail(t, in.q.SetPaused(l.id, 4, false))
	state, err := in.q.Progress()
	fail(t, err)
	if state.AppliedCursor != w.Cursor || state.Paused || state.PauseGeneration != 4 || state.Pending {
		t.Fatal("wrong sender after prefix verification")
	}
	l.confirmed = w.Cursor
	t.Logf("driver stayed armed, Pause 3 at %d took %s, receiver verified before writer restart in %s, Resume 4", w.Cursor, pause, time.Since(start))
}

func validatePrefixFiles(t *testing.T, dir string, p LedgerPrefix) {
	t.Helper()
	read := inputFiles(t, dir)
	raw := read("prefix.meta", 4096)
	seen, err := DecodeLedgerPrefix(p.Seed.Stream.Epoch, raw)
	fail(t, err)
	want, err := p.Confirmation()
	fail(t, err)
	if seen != p || !bytes.Equal(read("prefix.ok", sha256.Size), want[:]) {
		t.Fatal("wrong receiver evidence for interrupted writer")
	}
}

func checkPriorRecovery(t *testing.T, dir string, s PointSeal) {
	t.Helper()
	if s.Crash == nil || s.Seed.Stream.Volume != "ntfs-hold" {
		t.Fatal("missing early recovery evidence")
	}
	validatePrefixFiles(t, dir, LedgerPrefix{Seed: s.Seed, Crash: *s.Crash})
}

// Check an aborted handoff without completing it. A locally complete
// and paused prefix is deliberately insufficient to accept the image.
func TestUnconfirmedPrefix(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch)
	dir := base + "-ntfs-seed"
	noPoint(t, dir)
	for _, name := range []string{filepath.Join(dir, "writer.log"), filepath.Join(dir, "prefix.ok"), filepath.Join(base+"-target", "recovered.db")} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatal("unexpected completed recovery")
		}
	}
	read := inputFiles(t, dir)
	raw := read("prefix.meta", 4096)
	p, err := DecodeLedgerPrefix(epoch, raw)
	fail(t, err)
	seed, err := DecodePointSeed(epoch, read("point.seed", 4096))
	fail(t, err)
	if seed != p.Seed {
		t.Fatal("wrong interrupted stream")
	}
	tip := cr.Position{Stream: seed.Stream, Cursor: p.Crash.Cursor, Digest: p.Crash.Chain}
	receivedFramesAt(t, base, tip, 3)
	if _, err := DecodePointSeal(epoch, raw); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted aborted receiver")
	}
	t.Logf("unconfirmed receiver paused at %d, no restart confirmation or seal, acceptance refused", tip.Cursor)
}

// This guest process runs before the sender is allowed to restart its
// writer. It has neither the eventual seal nor the writer's commit log.
// The interrupted prefix cannot establish consistency of the partition.
func TestInterruptedPrefix(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" {
		t.Fatal("unexpected prefix receiver environment")
	}
	base := filepath.Join(os.TempDir(), "simm909-"+epoch)
	dir := base + "-ntfs-seed"
	noPoint(t, dir)
	read := inputFiles(t, dir)
	for _, path := range []string{filepath.Join(dir, "writer.log"), filepath.Join(dir, "prefix.ok"), filepath.Join(base+"-target", "recovered.db"), filepath.Join(base+"-target", "hot.db"), filepath.Join(base+"-target", "hot.db-journal")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("early receiver already has later evidence or extracted files")
		}
	}
	raw := read("prefix.meta", 4096)
	p, err := DecodeLedgerPrefix(epoch, raw)
	fail(t, err)
	seed, err := DecodePointSeed(epoch, read("point.seed", 4096))
	fail(t, err)
	if seed != p.Seed {
		t.Fatal("wrong early seed")
	}
	if _, err := DecodePointSeal(epoch, raw); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("uncommitted prefix usable as final marker")
	}
	if _, err := DecodeLedgerPrefix(epoch+"0", raw); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("incorrect epoch accepted")
	}
	for _, edit := range []func(*LedgerPrefix){
		func(p *LedgerPrefix) { p.Crash.Cursor = 0 },
		func(p *LedgerPrefix) { p.Crash.Journal.Offset = p.Seed.Offset },
		func(p *LedgerPrefix) { p.Crash.Database = p.Crash.Committed },
		func(p *LedgerPrefix) { p.Seed.Stream.Volume = "ntfs-crash" },
	} {
		q := p
		edit(&q)
		if _, err := q.Confirmation(); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("invalid recovery request accepted")
		}
	}
	token, err := p.Confirmation()
	fail(t, err)
	for _, edit := range []func(*LedgerPrefix){
		func(p *LedgerPrefix) { p.Crash.Cursor++ },
		func(p *LedgerPrefix) { p.Crash.Chain[0] ^= 1 },
		func(p *LedgerPrefix) { p.Crash.Committed[0] ^= 1 },
		func(p *LedgerPrefix) { p.Crash.Database[0] ^= 1 },
		func(p *LedgerPrefix) { p.Crash.Journal.Digest[0] ^= 1 },
	} {
		q := p
		edit(&q)
		if got, err := q.Confirmation(); err == nil && got == token {
			t.Fatal("confirmation reused for a different prefix")
		}
	}
	w := p.Crash
	tip := cr.Position{Stream: seed.Stream, Cursor: w.Cursor, Digest: w.Chain}
	switch os.Getenv("SIMM_LEDGER_REOPEN") {
	case "":
	case "exit":
		interruptOwner(t, "target", tip.Digest)
		noPoint(t, dir)
	default:
		t.Fatal("unknown target interruption mode")
	}
	records, initial := receivedFramesAt(t, base, tip, 3)
	image := make([]byte, scratchBytes)
	_, err = io.ReadFull(initial, image)
	fail(t, err)
	h := sha256.New()
	_, _ = h.Write(image)
	_, _ = h.Write(make([]byte, 8))
	if sha256.Sum256(image) != seed.Before || !bytes.Equal(h.Sum(nil), seed.Stream.Seed.Digest[:]) {
		t.Fatal("wrong early baseline")
	}
	for _, r := range records {
		at := int(binary.BigEndian.Uint32(r.Payload))
		data := r.Payload[4:]
		if at == scratchBytes {
			if len(data) != 8 || binary.BigEndian.Uint64(data)&^untrustedFlush != r.Sequence {
				t.Fatal("invalid early barrier")
			}
			continue
		}
		if at%sector != 0 || len(data) > chunkBytes || len(data)%sector != 0 || at > scratchBytes-len(data) {
			t.Fatal("invalid early patch")
		}
		copy(image[at:], data)
	}
	j := w.Journal
	dv, err := seed.view(LedgerSize)
	fail(t, err)
	jv, err := j.view(j.Size)
	fail(t, err)
	db, journal := dv.image(image), jv.image(image)
	t.Logf("interrupted ledger pages %v, rollback pages %v", dv.starts, jv.starts)
	if !w.Matches(db, journal) {
		t.Fatal("early receiver lacks the interrupted database or its hot journal")
	}
	preserveInterrupted(t, base+"-target", db, journal)
	noPoint(t, dir)
	t.Logf("reconstructed interrupted files from exactly %d records while paused, no future data or seal", tip.Cursor)
}
