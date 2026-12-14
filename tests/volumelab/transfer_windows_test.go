//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

func guestTransfer(t *testing.T) (*RebuildTransfer, bool, string) {
	t.Helper()
	role := os.Getenv("SIMM_VOLUME_LAB")
	id := trial(t, role)
	p, err := PlanRebuildTransfer(id, os.Getenv("SIMM_REBUILD_PIN"))
	fail(t, err)
	source := role == "SIMM909-SRC"
	suffix := "-target"
	if source {
		suffix = "-source"
	}
	return p, source, filepath.Join("C:\\SIMM909Driver", "simm909-"+id+suffix)
}

func TestRebuildTransferLimits(t *testing.T) {
	assertGuest(t, os.Getenv("SIMM_VOLUME_LAB"))
	// Only check the preallocation limits here. These lengths and
	// nonzero hash placeholders cannot authorize a reconstruction.
	id := strings.Repeat("ab", 16)
	var header [rebuildHeader]byte
	header[0] = 1
	const fixed = 1024 + 8 + mapBytes + pageBytes
	const maximum = rebuildLimit - rebuildHeader
	for _, size := range []int{rebuildChunk, rebuildChunk + 1, maximum, maximum + 1} {
		for i, n := range []int{1024, 8 + mapBytes, pageBytes, size - fixed} {
			at := 16 + 36*i
			binary.BigEndian.PutUint32(header[at:], uint32(n))
			header[at+4] = 1
		}
		p, err := PlanRebuildTransfer(id, hex.EncodeToString(header[:]))
		if size == rebuildChunk || size > maximum {
			if !errors.Is(err, cr.ErrReconcile) || p != nil {
				t.Fatalf("accepted %d input bytes", size)
			}
			continue
		}
		fail(t, err)
		if p.size != size+rebuildHeader || p.Count() != uint64((size+rebuildChunk-1)/rebuildChunk) ||
			!errors.Is(p.validate(p.Seed()), cr.ErrReconcile) {
			t.Fatal("wrong transfer bound or accepted a missing body")
		}
	}
}

func TestRebuildTransferPin(t *testing.T) {
	p, source, dir := guestTransfer(t)
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("existing transport directory")
	}
	bad := 0
	reject := func(epoch, pin string) {
		t.Helper()
		if plan, err := PlanRebuildTransfer(epoch, pin); !errors.Is(err, cr.ErrReconcile) || plan != nil {
			t.Fatal("unexpected transfer pin acceptance")
		}
		bad++
	}
	id := p.stream.Epoch
	pin := hex.EncodeToString(p.header[:])
	reject(id[:31], pin)
	reject(strings.Repeat("0", 32), pin)
	reject(p.origin, pin)
	reject(id, pin[2:])
	reject(id, pin+"00")
	reject(id, "G"+pin[1:])
	reject(id, "A"+pin[1:])
	reject(id, strings.Repeat("0", 32)+pin[32:])
	for i := range rebuildFiles {
		at := 16 + 36*i
		for _, n := range []uint32{0, 1 << 31, uint32(rebuildLimit)} {
			h := p.header
			binary.BigEndian.PutUint32(h[at:], n)
			reject(id, hex.EncodeToString(h[:]))
		}
		h := p.header
		copy(h[at+4:], make([]byte, 32))
		reject(id, hex.EncodeToString(h[:]))
	}
	for i, n := range []uint32{4097, 7 + mapBytes, pageBytes - 1} {
		h := p.header
		binary.BigEndian.PutUint32(h[16+i*36:], n)
		reject(id, hex.EncodeToString(h[:]))
	}
	if !source {
		if _, err := os.Lstat(p.destination()); !os.IsNotExist(err) {
			t.Fatal("receiver already has staged files")
		}
	} else {
		b, err := p.read(p.source())
		fail(t, err)
		tip, err := p.trace(b, nil)
		fail(t, err)
		t.Logf("expected %d transport records, chain=%x", tip.Cursor, tip.Digest)
	}
	t.Logf("%d invalid pins refused, %d bytes in four files", bad, p.size-rebuildHeader)
}

// Reversing disjoint patches produces exactly the same bytes. A valid
// chain for that other order is not the one admitted by this transfer.
func checkRebuildOrder(t *testing.T, p *RebuildTransfer, image []byte) {
	t.Helper()
	other := p.stream.Boundary()
	got := p.Seed()
	for i := int(p.Count()) - 1; i >= 0; i-- {
		at := rebuildHeader + i*rebuildChunk
		end := at + rebuildChunk
		if end > len(image) {
			end = len(image)
		}
		b := make([]byte, 4+end-at)
		binary.BigEndian.PutUint32(b, uint32(at))
		copy(b[4:], image[at:end])
		copy(got[at:end], b[4:])
		var err error
		other, err = other.Advance(b)
		fail(t, err)
	}
	if p.Count() < 2 || !bytes.Equal(got, image) || !errors.Is(p.match(got, other), cr.ErrReconcile) {
		t.Fatal("reordered stream accepted")
	}
}

func TestRebuildTransferStaged(t *testing.T) { checkRebuildTransfer(t, false) }
func TestRebuildTransferReopen(t *testing.T) { checkRebuildTransfer(t, true) }

func checkRebuildTransfer(t *testing.T, installed bool) {
	t.Helper()
	p, source, dir := guestTransfer(t)
	files := p.destination()
	if source {
		files = p.source()
		if _, err := os.Lstat(filepath.Join(files, "image.seal")); !os.IsNotExist(err) {
			t.Fatal("old stream is publishable")
		}
	} else if !installed {
		entries, err := os.ReadDir(files)
		fail(t, err)
		if len(entries) != len(rebuildFiles) {
			t.Fatal("unexpected output before independent reconstruction")
		}
	}
	b, err := p.read(files)
	fail(t, err)
	want, err := p.trace(b, nil)
	fail(t, err)
	read := inputFiles(t, dir)
	if source {
		tmp := copyNTFSQueue(t, read("capture.head", 32), read("capture.crq", 4096+RebuildQueueBytes), read("source.crq", 4096+64<<10))
		q, err := cr.OpenBufferedSource(tmp, p.stream)
		fail(t, err)
		defer q.Close()
		tip, err := q.InputHead()
		fail(t, err)
		state, err := q.Progress()
		fail(t, err)
		if tip != want || state.AppliedCursor != want.Cursor || state.CapturedCursor != want.Cursor ||
			state.Phase != cr.Streaming || !state.Paused || state.PauseGeneration != 3 || state.Pending || state.StoredBytes != 0 {
			t.Fatal("wrong closed transport source")
		}
		if _, err = q.Drain(context.Background(), func(context.Context, cr.Record) ([]byte, error) {
			t.Fatal("unexpected delivery from paused transport")
			return nil, cr.ErrReconcile
		}); !errors.Is(err, cr.ErrPaused) {
			t.Fatal("paused transport did not refuse delivery")
		}
		fail(t, q.Close())
	} else {
		tmp := t.TempDir()
		saveNew(t, filepath.Join(tmp, "target.crq"), read("target.crq", 4096+RebuildQueueBytes+rebuildLimit))
		target, err := cr.OpenTarget(tmp, p.stream)
		fail(t, err)
		defer target.Close()
		got, tip, err := p.checkTarget(target)
		fail(t, err)
		if !bytes.Equal(got, b) || tip != want {
			t.Fatal("staged files differ from received history")
		}
		if _, err := target.SeedReceipt(); !errors.Is(err, cr.ErrPaused) {
			t.Fatal("paused transport issued a receipt")
		}
		fail(t, target.Close())
	}
	if installed {
		input := inputFiles(t, files)
		m, err := readReplacement(p.origin, input("reseed.seal", 4096), input("dirty.bin", 8+mapBytes), input("pages.bin", maxChanged))
		fail(t, err)
		receipt := input("seed.receipt", 36)
		_, err = m.Next.VerifySeedReply(receipt)
		fail(t, err)
		for _, stream := range []cr.Stream{p.stream, m.Previous.Stream} {
			if _, err = stream.VerifySeedReply(receipt); !errors.Is(err, cr.ErrSeed) {
				t.Fatal("wrong stream accepted the recovery receipt")
			}
		}
	} else if _, err = os.Lstat(filepath.Join(files, "seed.receipt")); !os.IsNotExist(err) {
		t.Fatal("transfer alone produced a replacement receipt")
	}
	checkRebuildOrder(t, p, b)
	for i := 0; i < rebuildHeader; i++ {
		b[i] ^= 1
		if !errors.Is(p.validate(b), cr.ErrReconcile) {
			t.Fatal("altered header accepted")
		}
		b[i] ^= 1
	}
	at := rebuildHeader
	for _, n := range p.lengths {
		b[at+n-1] ^= 1
		if !errors.Is(p.validate(b), cr.ErrReconcile) {
			t.Fatal("altered input accepted")
		}
		b[at+n-1] ^= 1
		at += n
	}
	if !errors.Is(p.validate(b[:len(b)-1]), cr.ErrReconcile) || !errors.Is(p.validate(append(b, 0)), cr.ErrReconcile) {
		t.Fatal("wrong image length accepted")
	}
	t.Logf("installed=%t, reversed order, %d header edits, four changed files and two wrong sizes refused, paused at %d, chain=%x",
		installed, rebuildHeader, want.Cursor, want.Digest)
}
