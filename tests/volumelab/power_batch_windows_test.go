//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Two distinct interruption points. The live volume contains two groups
// of four writes and a flush. Neither case has a delivery seal.
type batchCut struct {
	dir, cmdPath  string
	prefix, live  cr.Position
	image, latest []byte
	pending       uint64
}

func batchTrial(t *testing.T, stage string) batchCut {
	t.Helper()
	epoch := trial(t, "SIMM909-SRC")
	if os.Getenv("SIMM_POWER_STAGE") != stage {
		t.Skip("requires a supervised guest power trial")
	}
	var pending uint64
	switch os.Getenv("SIMM_POWER_BATCH") {
	case "committed":
		pending = 3
	case "intent":
		pending = 6
	default:
		t.Fatal("missing power boundary")
	}
	name := "locked-power-" + os.Getenv("SIMM_POWER_BATCH")
	prefix, image, err := rawReference(epoch, name, 4)
	fail(t, err)
	live, latest, err := rawReference(epoch, name, 8)
	fail(t, err)
	if prefix.Stream != live.Stream || prefix.Cursor != 5 || live.Cursor != 10 ||
		bytes.Equal(image[:WindowSize], latest[:WindowSize]) {
		t.Fatal("expected two distinct complete writer groups")
	}
	return batchCut{
		dir:     filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-power"),
		cmdPath: filepath.Join("C:\\SIMM909Driver", epoch+".pending"),
		prefix:  prefix, live: live, image: image, latest: latest, pending: pending,
	}
}

func (b batchCut) checkLocal(t *testing.T, v *volume) []byte {
	t.Helper()
	got := aligned(WindowSize)
	fail(t, rawIO(v.h, rawBase, got, false))
	if !bytes.Equal(got, b.latest[:WindowSize]) {
		t.Fatal("expected local changes beyond the saved journal")
	}
	return got
}

// The open journals have exclusive Windows handles until power loss.
// Persist only a comparison record alongside the pending command. Never
// use this record to repair a missing head or resume an interrupted job.
func (b batchCut) witness(cmd []byte) []byte {
	command := sha256.Sum256(cmd)
	local := sha256.Sum256(b.latest[:WindowSize])
	return bytes.Join([][]byte{command[:], b.prefix.Digest[:], b.live.Digest[:], local[:]}, nil)
}

func (b batchCut) hold(t *testing.T, v *volume) {
	t.Helper()
	check := func() {
		r := v.require(t, active)
		if r.ack+1 != b.pending || r.tail != b.live.Cursor || v.do(t, peek, 0).seq != b.pending {
			t.Fatalf("changed outstanding receipt %s", r)
		}
	}
	check()
	b.checkLocal(t, v)
	cmd := encode(v.key, ack, b.pending)
	saveNew(t, filepath.Join(b.dir, "observed.bin"), b.witness(cmd))
	saveNew(t, b.cmdPath, cmd)
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		check()
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("missing supervised interruption")
}

// Read the exact driver slots again in the actual publication callback.
// Stop only inside this invocation. Nothing in the callback reenters q.
func (b batchCut) interruptIntent(t *testing.T, v *volume, q *cr.BufferedSource) {
	t.Helper()
	parts := peekGroup(t, v, v.do(t, peek, 0), b.prefix.Cursor, b.live.Cursor, active)
	if len(parts) != 5 {
		t.Fatal("missing second group")
	}
	var callbacks int
	_, err := q.CaptureBatch(b.prefix, groupSizes(parts), func(i int) ([]byte, error) {
		if i != callbacks || i >= len(parts) {
			t.Fatal("unexpected callback order")
		}
		callbacks++
		seq := b.prefix.Cursor + uint64(i) + 1
		again, err := observedPatch(v.do(t, peekAt, seq), seq, b.prefix.Cursor, b.live.Cursor, active)
		fail(t, err)
		if !bytes.Equal(again, parts[i]) {
			t.Fatal("second group changed")
		}
		if i == 2 {
			b.hold(t, v)
		}
		return again, nil
	})
	t.Fatalf("second capture unexpectedly returned after %d callbacks: %v", callbacks, err)
}

func TestPowerBatchArm(t *testing.T) {
	b := batchTrial(t, "batch-arm")
	v := openRaw(t)
	if _, err := os.Lstat(b.cmdPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("reused power trial")
	}
	fail(t, os.Mkdir(b.dir, 0700))
	id := b.prefix.Stream
	saveNew(t, filepath.Join(b.dir, "seed.bin"), lockedSeed(t, v, id))
	q, err := cr.CreateBufferedSource(b.dir, id, 64<<10, 1<<20)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(id, 1, true))
	v.do(t, arm, 0)
	for i := 0; i < 4; i++ {
		fail(t, writeBlock(v.h, i))
	}
	first := v.do(t, peek, 0)
	parts := peekGroup(t, v, first, 0, b.prefix.Cursor, active)
	if len(parts) != 5 {
		t.Fatal("incomplete first group")
	}
	tip, err := persistGroup(t, v, q, id.Boundary(), parts, b.prefix.Cursor, active)
	fail(t, err)
	if tip != b.prefix {
		t.Fatal("unexpected first commit")
	}
	for i := uint64(1); i < b.pending; i++ {
		if r := v.do(t, ack, i); r.ack != i || r.tail != 5 || r.mode != active {
			t.Fatalf("wrong partial receipt %s", r)
		}
	}
	for i := 4; i < 8; i++ {
		fail(t, writeBlock(v.h, i))
	}
	// Recheck every outstanding slot. The second group's bytes must
	// account for the entire difference between journal and volume.
	next := tip
	for i := b.pending; i <= b.live.Cursor; i++ {
		p, err := observedPatch(v.do(t, peekAt, i), i, b.pending-1, b.live.Cursor, active)
		fail(t, err)
		if i <= tip.Cursor {
			if !bytes.Equal(parts[i-1], p) {
				t.Fatal("first group changed")
			}
			continue
		}
		next, err = next.Advance(p)
		fail(t, err)
	}
	head, err := q.InputHead()
	fail(t, err)
	state, err := q.Progress()
	fail(t, err)
	if next != b.live || head != tip || !state.Paused || state.PauseGeneration != 1 ||
		state.Phase != cr.Seeding || state.Applied != 0 || state.Captured != 0 ||
		state.StoredBytes != 0 || state.Pending || state.DeferredThrough != 0 {
		t.Fatal("unexpected boundary before interruption")
	}
	if b.pending == 6 {
		b.interruptIntent(t, v, q)
		return
	}
	b.hold(t, v)
}

// Inspect the original files without repairing or rewriting them. Only
// expendable copies may be passed to the journal's recovery routines.
func (b batchCut) inspect(t *testing.T) []byte {
	t.Helper()
	info, err := os.Lstat(b.dir)
	fail(t, err)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("invalid power trial directory")
	}
	entries, err := os.ReadDir(b.dir)
	fail(t, err)
	if len(entries) != 5 {
		t.Fatal("unexpected power trial files")
	}
	read := inputFiles(t, b.dir)
	cmd := inputFiles(t, filepath.Dir(b.cmdPath))(filepath.Base(b.cmdPath), commandBytes)
	if len(cmd) != commandBytes || le.Uint32(cmd) != 1 || le.Uint32(cmd[4:]) != ack ||
		bytes.Equal(cmd[8:24], make([]byte, 16)) || le.Uint64(cmd[24:]) == 0 || le.Uint64(cmd[32:]) != b.pending ||
		!bytes.Equal(b.witness(cmd), read("observed.bin", 128)) {
		t.Fatal("invalid saved comparison or command")
	}
	if _, err := SealedSeed(b.dir, b.prefix); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected publication")
	}
	if _, err := SealedSeed(b.dir, b.live); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected live seal")
	}
	seed := read("seed.bin", WindowSize+8)
	if !bytes.Equal(seed, Baseline()) {
		t.Fatal("changed initial image")
	}
	head := read("capture.head", 32)
	ring := read("capture.crq", 4096+1<<20)
	queue := read("source.crq", 4096+64<<10)
	if len(head) != 32 || len(ring) != 4096+1<<20 || len(queue) != 4096+64<<10 {
		t.Fatal("short interrupted journal")
	}
	delivery := readRetainedHeader(t, queue[:4096], b.prefix.Stream, "buffered", 64<<10, cr.Seeding)
	if delivery.PauseGeneration != 1 || !delivery.Paused || delivery.Applied != 0 ||
		delivery.Captured != 0 || delivery.Start != 0 || delivery.Used != 0 || delivery.Deferred != nil {
		t.Fatal("the interrupted delivery queue changed while paused")
	}
	checkRetainedChain(t, delivery, queue[4096:])
	if b.pending == 3 {
		if _, err := decodeInput(b.prefix, head, ring, 1<<20); err != nil {
			t.Fatal(err)
		}
		pausedPrefix(t, copyNTFSQueue(t, head, ring, queue), b.prefix)
	} else {
		if !bytes.Equal(head, make([]byte, 32)) {
			t.Fatal("uncertain batch retained a publication head")
		}
		rejectInterruptedInput(t, b.prefix, head, ring, queue, 1<<20)
	}
	// Inspect the previously written frames independently. In the
	// second case this cannot authorize any new head or receipt.
	frames, err := decodeFrames(b.prefix, ring[:4096], ring[4096:], 1<<20, false)
	fail(t, err)
	if len(frames) != 5 {
		t.Fatal("unexpected saved frame count")
	}
	for i, r := range frames {
		p := r.Payload
		at := int(binary.BigEndian.Uint32(p))
		if i == 4 {
			if at != WindowSize || len(p) != 12 || binary.BigEndian.Uint64(p[4:]) != 5 {
				t.Fatal("invalid saved flush")
			}
		} else {
			want, value := WriterBlock(i)
			if at != want || !bytes.Equal(p[4:], value) {
				t.Fatal("wrong saved writer block")
			}
		}
		copy(seed[at:], p[4:])
	}
	if !bytes.Equal(seed, b.image) || bytes.Equal(seed[:WindowSize], b.latest[:WindowSize]) {
		t.Fatal("journal obscured the missing suffix")
	}
	if _, err = decodeInput(b.live, head, ring, 1<<20); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted unsaved suffix")
	}
	ring[4096+36] ^= 1
	if _, err = decodeFrames(b.prefix, ring[:4096], ring[4096:], 1<<20, false); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted damaged first frame")
	}
	t.Logf("verified five prior records, pending=%d, publication head cleared=%t, unsealed", b.pending, b.pending == 6)
	return cmd
}

func TestPowerBatchRecovery(t *testing.T) {
	b := batchTrial(t, "batch-recover")
	cmd := b.inspect(t)
	v := openRaw(t)
	r := v.require(t, off)
	if bytes.Equal(r.instance[:], cmd[8:24]) || r.epoch != 0 || r.ack != 0 || r.tail != 0 {
		t.Fatal("prior kernel state survived")
	}
	v.reject(t, cmd, replyBytes)
	v.reject(t, encode(v.key, peek, 0), replyBytes+chunkBytes)
	recovered := b.checkLocal(t, v)

	// Restore the deterministic seed only after comparing the entire
	// post-interruption image. This control run publishes nothing. Use
	// the same ten requests so the withheld slot is byte-for-byte valid
	// apart from the old device identity.
	lockedSeed(t, v, b.live.Stream)
	v.do(t, arm, 0)
	for i := 0; i < 8; i++ {
		fail(t, writeBlock(v.h, i))
	}
	v.do(t, seal, 0)
	tip := b.live.Stream.Boundary()
	for i := uint64(1); i <= b.live.Cursor; i++ {
		if i == b.pending {
			first := v.do(t, peek, 0)
			if first.seq != i || first.ack != i-1 || first.tail != b.live.Cursor {
				t.Fatal("missing matching slot")
			}
			le.PutUint64(cmd[24:], v.key.epoch)
			valid := encode(v.key, ack, i)
			if !bytes.Equal(cmd[:8], valid[:8]) || !bytes.Equal(cmd[24:], valid[24:]) || bytes.Equal(cmd[8:24], valid[8:24]) {
				t.Fatal("control must differ only in its instance")
			}
			v.reject(t, cmd, replyBytes)
			if v.require(t, sealed).ack != i-1 {
				t.Fatal("stale receipt moved the new ring")
			}
		}
		p, err := windowPatch(v.receive(t), i, b.live.Cursor, sealed)
		fail(t, err)
		tip, err = tip.Advance(p)
		fail(t, err)
	}
	if tip != b.live {
		t.Fatal("changed replay after the refusal")
	}
	b.checkLocal(t, v)
	v.do(t, reset, 0)
	v.require(t, off)
	t.Logf("flushed local image at 10 survived, stale receipt %d refused at matching epoch and sequence", b.pending)
	if next := os.Getenv("SIMM_VOLUME_REPLACEMENT"); next != "" {
		b.replace(t, v, recovered, next)
	}
}

// Keep the exclusive lock from the very first read after power loss.
// The stale-command control reproduced the original ten records. Compare
// every byte again before arming an unrelated, strictly ordered window.
func (b batchCut) replace(t *testing.T, v *volume, recovered []byte, epoch string) {
	t.Helper()
	raw, err := hex.DecodeString(epoch)
	if err != nil || len(raw) != 16 || hex.EncodeToString(raw) != epoch || epoch == b.live.Stream.Epoch {
		t.Fatal("expected a separate replacement trial")
	}
	want, image, err := RecoveredReference(epoch)
	fail(t, err)
	if !bytes.Equal(b.checkLocal(t, v), recovered) {
		t.Fatal("control changed the recovered bytes")
	}
	seed := append(bytes.Clone(recovered), make([]byte, 8)...)
	measured, err := cr.MeasureSeed(0, bytes.NewReader(seed))
	fail(t, err)
	if measured == b.live.Stream.Seed || measured != want.Stream.Seed || !bytes.Equal(seed, rawSeed(recoveredVolume)) {
		t.Fatal("wrong replacement seed")
	}
	// Prove these particular writes cannot mask the missing second
	// group. In either stale image some old bytes would be visible.
	for _, old := range [][]byte{Baseline(), bytes.Clone(b.image)} {
		for i := 0; i < recoveredWrites; i++ {
			at, block := WriterBlock(i)
			copy(old[at:], block)
		}
		if bytes.Equal(old[:WindowSize], image[:WindowSize]) {
			t.Fatal("new writes concealed the lost group")
		}
	}
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-source")
	fail(t, os.Mkdir(dir, 0700))
	saveNew(t, filepath.Join(dir, "seed.bin"), seed)
	q, err := cr.CreateBufferedSource(dir, want.Stream, 64<<10, 1<<20)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(want.Stream, 1, true))
	if _, err = SealedSeed(dir, want); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("premature replacement publication")
	}
	v.do(t, arm, 0)
	completePaused(t, true, dir, v, q, want, image)
	checked, err := SealedSeed(dir, want)
	fail(t, err)
	if !bytes.Equal(checked, seed) {
		t.Fatal("replacement readback mismatch")
	}
	if _, err = SealedSeed(dir, b.prefix); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("stale journal accepted as replacement")
	}
	b.inspect(t)
	t.Log("replacement sealed from recovered bytes at 10, old stream remains unsealed")
}

func TestPowerReplacementReopen(t *testing.T) {
	role := os.Getenv("SIMM_VOLUME_LAB")
	epoch := trial(t, role)
	want, image, err := RecoveredReference(epoch)
	fail(t, err)
	if role == "SIMM909-SRC" {
		dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-source")
		_, err = SealedSeed(dir, want)
		fail(t, err)
	}
	reopenRawWindow(t, role, epoch, want, image, 1<<20)
}

func TestPowerBatchReopen(t *testing.T) {
	batchTrial(t, "batch-reopen").inspect(t)
}
