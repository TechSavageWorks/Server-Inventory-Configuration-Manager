//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// Only a matching complete descriptor and the final transport receipt
// can establish delivery. Neither of these checks authorizes recovery.
func deliveredPoint(q *cr.BufferedSource, seed PointSeed, marker []byte) (PointSeal, error) {
	s, err := DecodePointSeal(seed.Stream.Epoch, marker)
	if err != nil || s.Seed != seed {
		return PointSeal{}, cr.ErrReconcile
	}
	if err := q.CheckFrozenSource(s.Tip, FinalGeneration(seed.Stream)); err != nil {
		return PointSeal{}, err
	}
	return s, nil
}

func requireLocalPause(t *testing.T, q *cr.BufferedSource, generation uint64) {
	t.Helper()
	p, err := q.Progress()
	fail(t, err)
	if !p.Paused || p.PauseGeneration != generation || p.Pending {
		t.Fatal("source was not paused at the required generation")
	}
	n, err := q.DrainGroups(context.Background(), func(context.Context, []cr.Record) ([]byte, error) {
		t.Fatal("paused source attempted to contact a peer")
		return nil, nil
	})
	if n != 0 || !errors.Is(err, cr.ErrPaused) {
		t.Fatal("unexpected paused delivery result")
	}
}

// A sealed offline capture has a verified input history. It was never
// sent through the paired protocol. Its sender is still waiting for
// seed confirmation, with the complete input deferred at the first Pause.
func TestStoredSourcePoint(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-ntfs")
	if _, err := os.Lstat(filepath.Join(dir, "point.seed")); !os.IsNotExist(err) {
		t.Fatal("expected offline capture")
	}
	read := inputFiles(t, dir)
	raw := read("point.seal", 4096)
	s, err := DecodePointSeal(epoch, raw)
	fail(t, err)
	if s.Seed.Stream.Volume != "ntfs-points" {
		t.Fatal("wrong offline fixture")
	}
	head, ring, queue := read("capture.head", 32), read("capture.crq", 4096+NTFSHistory), read("source.crq", 4096+64<<10)
	records, err := decodeInput(s.Tip, head, ring, NTFSHistory)
	fail(t, err)
	fail(t, checkPointFrames(s, records))
	if len(queue) != 4096+64<<10 {
		t.Fatal("wrong offline sender size")
	}
	out := readRetainedHeader(t, queue[:4096], s.Tip.Stream, "buffered", 64<<10, cr.Seeding)
	if out.Captured != 0 || out.Applied != 0 || out.Start != 0 || out.Used != 0 || out.PauseGeneration != 1 ||
		out.Deferred == nil || out.Deferred.Cursor != s.Tip.Cursor || out.Deferred.Digest != s.Tip.Digest {
		t.Fatal("offline sender did not defer the exact sealed input")
	}
	checkRetainedChain(t, out, queue[4096:])
	q, err := cr.OpenBufferedSource(copyNTFSQueue(t, head, ring, queue), s.Tip.Stream)
	fail(t, err)
	defer func() { fail(t, q.Close()) }()
	got, err := q.InputHead()
	fail(t, err)
	before, err := q.Progress()
	fail(t, err)
	if got != s.Tip || before.Checkpoint != out.Checkpoint || before.DeferredThrough != got.Cursor ||
		before.AppliedCursor != 0 || before.CapturedCursor != 0 || before.StoredBytes != 0 {
		t.Fatal("offline capture escaped to delivery")
	}
	requireLocalPause(t, q, 1)
	if _, err := deliveredPoint(q, s.Seed, raw); !errors.Is(err, cr.ErrPhase) {
		t.Fatal("offline point accepted as delivered")
	}
	after, err := q.Progress()
	fail(t, err)
	if after != before {
		t.Fatal("offline progress changed")
	}
	bad := bytes.Clone(head)
	bad[0] ^= 1
	rejectInterruptedGroup(t, got, bad, ring, queue)
	t.Logf("sealed offline input at %d, generation 1, zero delivered, changed head rejected, seed unconfirmed, deferred through %d, chain=%x", got.Cursor, after.DeferredThrough, got.Digest)
}

// Read the retained header without completing an interrupted transition.
// These fields identify the fixture. The actual journals must still be
// checked by the package on a private copy.
type retainedHeader struct {
	ID      cr.Stream
	Role    string
	Version int
	cr.Checkpoint
	Capacity, Start, Used int
	Paused                bool
	PauseGeneration       uint64
	Before, Tail          [32]byte
	Pending               *json.RawMessage
	Deferred              *struct {
		Cursor uint64
		Digest [32]byte
	}
}

func readRetainedHeader(t *testing.T, raw []byte, id cr.Stream, role string, capacity int, phase cr.Phase) retainedHeader {
	t.Helper()
	if len(raw) != 4096 || id.Seed.Cursor != 0 {
		t.Fatal("unexpected retained page or seed")
	}
	sum := sha256.Sum256(raw[32:4096])
	var h retainedHeader
	if !bytes.Equal(raw[:32], sum[:]) || json.Unmarshal(bytes.TrimRight(raw[32:4096], "\x00"), &h) != nil ||
		h.ID != id || h.Epoch != id.Epoch || h.Role != role || h.Version != 4 || h.Capacity != capacity ||
		h.Phase != phase || h.Applied > h.Captured || h.Captured > maxMixedRecords || h.Tail == ([32]byte{}) ||
		h.Start < 0 || h.Start >= capacity || h.Used < 0 || h.Used > capacity || h.Pending != nil ||
		h.Paused != (h.PauseGeneration%2 == 1) || (h.Deferred != nil && role != "buffered") {
		t.Fatalf("unexpected retained %s header", role)
	}
	return h
}

// Inspect exactly the committed range, even when the source has already
// marked its input lost. Never promote a matching frame to a receipt.
func retainedChain(h retainedHeader, body []byte) ([][32]byte, error) {
	at := h.Applied
	if h.Role == "target" {
		if h.Start != 0 || h.Used != len(body) || h.Captured != h.Applied {
			return nil, cr.ErrReconcile
		}
		at = 0
	} else {
		if len(body) != h.Capacity {
			return nil, cr.ErrReconcile
		}
		end := h.Start + h.Used
		if end <= len(body) {
			body = body[h.Start:end]
		} else {
			body = append(bytes.Clone(body[h.Start:]), body[:end-len(body)]...)
		}
	}
	if at == 0 && h.Before != h.ID.Boundary().Digest {
		return nil, cr.ErrReconcile
	}
	pos := cr.Position{Stream: h.ID, Cursor: at, Digest: h.Before}
	chain := [][32]byte{pos.Digest}
	for pos.Cursor < h.Captured {
		if len(body) < 36 {
			return nil, cr.ErrReconcile
		}
		size := int(binary.BigEndian.Uint32(body))
		if size < 5 || size > WindowSize+4 || size > len(body)-36 {
			return nil, cr.ErrReconcile
		}
		next, err := pos.Advance(body[36 : 36+size])
		if err != nil || !bytes.Equal(next.Digest[:], body[4:36]) {
			return nil, cr.ErrReconcile
		}
		pos = next
		chain = append(chain, pos.Digest)
		body = body[36+size:]
	}
	if len(body) != 0 || pos.Digest != h.Tail {
		return nil, cr.ErrReconcile
	}
	return chain, nil
}

func checkRetainedChain(t *testing.T, h retainedHeader, body []byte) [][32]byte {
	t.Helper()
	chain, err := retainedChain(h, body)
	fail(t, err)
	wrong := h
	wrong.Tail[0] ^= 1
	if _, err := retainedChain(wrong, body); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted changed retained tail")
	}
	if h.Used > 0 {
		corrupt := bytes.Clone(body)
		corrupt[(h.Start+4)%len(corrupt)] ^= 1
		if _, err := retainedChain(h, corrupt); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("accepted corrupt retained frame")
		}
		if h.Role == "buffered" {
			// Exercise a split frame header using only a rotated copy.
			shift := (h.Start + 2) % len(body)
			wrapped := append(bytes.Clone(body[shift:]), body[:shift]...)
			h.Start = len(body) - 2
			again, err := retainedChain(h, wrapped)
			fail(t, err)
			if len(again) != len(chain) {
				t.Fatal("wrap changed retained range")
			}
			for i := range chain {
				if again[i] != chain[i] {
					t.Fatal("wrap changed retained chain")
				}
			}
		}
	}
	return chain
}

// This audit reopens only copies. There is no driver, network, repair,
// resume or peer. Do not infer a final receipt from a valid early one.
func TestUnsealedSourcePoint(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-ntfs")
	noPoint(t, dir)
	if _, err := os.Lstat(filepath.Join(dir, "prefix.ok")); !os.IsNotExist(err) {
		t.Fatal("unexpected restart confirmation")
	}
	read := inputFiles(t, dir)
	raw := read("point.seed", 4096)
	seed, err := DecodePointSeed(epoch, raw)
	fail(t, err)
	id := seed.Stream
	head, ring, queue := read("capture.head", 32), read("capture.crq", 4096+NTFSHistory), read("source.crq", 4096+64<<10)
	if len(head) != sha256.Size || len(ring) != 4096+NTFSHistory || len(queue) != 4096+64<<10 {
		t.Fatal("unexpected retained file size")
	}
	phase := cr.Streaming
	if bytes.Equal(head, make([]byte, sha256.Size)) {
		phase = cr.ReconcileRequired
	}
	in := readRetainedHeader(t, ring[:4096], id, "capture", NTFSHistory, phase)
	out := readRetainedHeader(t, queue[:4096], id, "buffered", 64<<10, cr.Streaming)
	tip := cr.Position{Stream: id, Cursor: in.Captured, Digest: in.Tail}
	if in.PauseGeneration != 0 || in.Applied != out.Captured || in.Before != out.Tail ||
		(phase == cr.Streaming && !bytes.Equal(head, in.Tail[:])) {
		t.Fatal("impossible delivery history")
	}
	input := checkRetainedChain(t, in, ring[4096:])
	queued := checkRetainedChain(t, out, queue[4096:])
	if d := out.Deferred; d != nil && (d.Cursor <= out.Captured || d.Cursor > in.Captured || input[d.Cursor-in.Applied] != d.Digest) {
		t.Fatal("deferred capture absent from retained input")
	}
	label := "provisional"
	markers := [][]byte{nil, raw, head, out.Before[:]}
	switch id.Volume {
	case "ntfs-points":
		label = "reader loss"
		data := read("interrupted.bin", 4096)
		var g pointGap
		fail(t, readPointBlob(data, &g))
		if g.Seed != seed || g.Reason != 7 || g.Captured != tip || g.Tail < tip.Cursor ||
			g.Received.Stream != id || g.Received.Cursor == 0 || g.Received.Cursor >= tip.Cursor ||
			out.PauseGeneration != 3 || out.Applied != g.Received.Cursor || out.Before != g.Received.Digest {
			t.Fatal("interruption evidence and retained receipt disagree")
		}
		markers = append(markers, data)
	case "ntfs-hold":
		label = "missing confirmation"
		data := read("prefix.meta", 4096)
		p, err := DecodeLedgerPrefix(epoch, data)
		fail(t, err)
		if p.Seed != seed || p.Crash.Cursor != tip.Cursor || p.Crash.Chain != tip.Digest ||
			out.PauseGeneration != 3 || out.Applied != tip.Cursor || out.Before != tip.Digest {
			t.Fatal("held prefix and retained receipt disagree")
		}
		markers = append(markers, data)
	case "ntfs-ledger", "ntfs-delete":
		if out.PauseGeneration != 2 {
			t.Fatal("expected provisional delivery")
		}
		// Compare the independent target report with the exact position
		// in this range. A reply may never have reached the source.
		for i, digest := range queued {
			t.Logf("provisional sender position %d chain=%x", out.Applied+uint64(i), digest)
		}
	default:
		t.Fatal("wrong incomplete fixture")
	}
	if phase == cr.ReconcileRequired {
		if out.Paused {
			t.Fatal("invalidated capture at a verified Pause")
		}
		rejectInterruptedGroup(t, tip, head, ring, queue)
		t.Logf("invalidated input head at %d, buffered through %d, retained sender at %d, journal and decoder require reconciliation", in.Captured, out.Captured, out.Applied)
		return
	}
	q, err := cr.OpenBufferedSource(copyNTFSQueue(t, head, ring, queue), id)
	fail(t, err)
	defer func() { fail(t, q.Close()) }()
	got, err := q.InputHead()
	fail(t, err)
	before, err := q.Progress()
	fail(t, err)
	if got != tip || before.Checkpoint != out.Checkpoint || before.PauseGeneration != out.PauseGeneration || before.Paused != out.Paused || before.Pending {
		t.Fatal("unexpected source movement on reopen")
	}
	if out.Paused {
		requireLocalPause(t, q, 3)
	}
	if id.Volume == "ntfs-hold" {
		fail(t, q.CheckFrozenSource(tip, 3))
	}
	if q.CheckFrozenSource(tip, FinalGeneration(id)) == nil {
		t.Fatal("incomplete source passed final transport checks")
	}
	for _, marker := range markers {
		if _, err := deliveredPoint(q, seed, marker); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("source accepted incomplete evidence")
		}
	}
	after, err := q.Progress()
	fail(t, err)
	again, err := q.InputHead()
	fail(t, err)
	if before != after || again != tip {
		t.Fatal("receipt checks changed retained progress")
	}
	t.Logf("refused %s at generation %d, input %d, retained sender at %d, no final proof, chain=%x", label, before.PauseGeneration, tip.Cursor, before.AppliedCursor, out.Before)
}
