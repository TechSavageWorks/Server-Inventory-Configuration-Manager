//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

const (
	ntfsCapacity    = 5 << 20
	maxMixedRecords = 2048
)

// Only this isolated receiver interprets a full partition-sized fixture.
// The ordinary synthetic image limit and all application paths stay intact.
type ntfsSeal struct {
	Mode          string
	Offset        int
	Tip           cr.Position
	Before, After [32]byte
}

func ntfsPatch(r reply, seq, acked, tail uint64, state uint32) ([]byte, error) {
	if (state != active && state != sealed) || r.mode != state || r.loss != 0 || r.seq != seq ||
		r.ack != acked || r.tail < tail || r.tail > maxMixedRecords || (state == sealed && r.tail != tail) ||
		seq <= acked || seq > tail || seq-acked > cr.MaxCaptureBatch {
		return nil, cr.ErrReconcile
	}
	if r.flags == flushFlag|firstFlag|lastFlag && len(r.payload) == 0 && r.offset == 0 {
		return binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint32(nil, scratchBytes), seq), nil
	}
	if r.flags&dataFlag == 0 || r.flags & ^uint32(dataFlag|firstFlag|lastFlag|pagingFlag|throughFlag) != 0 ||
		len(r.payload) == 0 || len(r.payload) > chunkBytes || r.offset%sector != 0 || len(r.payload)%sector != 0 ||
		r.offset > uint64(scratchBytes-len(r.payload)) {
		return nil, cr.ErrReconcile
	}
	return append(binary.BigEndian.AppendUint32(nil, uint32(r.offset)), r.payload...), nil
}

type ntfsInput struct {
	dir string
	q   *cr.BufferedSource
	ntfsSeal
	trace                  []reply
	commits, largest, peak uint64
}

func beginNTFS(t *testing.T, epoch, mode string, at int, baseline []byte, before [32]byte) *ntfsInput {
	t.Helper()
	if len(baseline) != scratchBytes || sha256.Sum256(baseline) != before {
		t.Fatal("invalid NTFS capture boundary")
	}
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-ntfs")
	fail(t, os.Mkdir(dir, 0700))
	// The extra eight bytes hold only the logical flush sequence. They
	// are initialized separately by the receiver, never written to X.
	seed, err := cr.MeasureSeed(0, io.MultiReader(bytes.NewReader(baseline), bytes.NewReader(make([]byte, 8))))
	fail(t, err)
	id := cr.Stream{Job: "volume-lab", Volume: "ntfs-" + mode, Epoch: epoch, Seed: seed}
	f, err := os.OpenFile(filepath.Join(dir, "frozen.gz"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	fail(t, err)
	defer f.Close()
	z, err := gzip.NewWriterLevel(f, gzip.BestSpeed)
	fail(t, err)
	_, err = z.Write(baseline)
	fail(t, err)
	fail(t, z.Close())
	fail(t, f.Sync())
	fail(t, f.Close())
	q, err := cr.CreateBufferedSource(dir, id, 64<<10, ntfsCapacity)
	fail(t, err)
	t.Cleanup(func() { q.Close() })
	fail(t, q.SetPaused(id, 1, true))
	return &ntfsInput{dir: dir, q: q, ntfsSeal: ntfsSeal{Mode: mode, Offset: at, Tip: id.Boundary(), Before: before}}
}

func (in *ntfsInput) publish(t *testing.T, after [32]byte) {
	t.Helper()
	in.After = after
	body, err := json.Marshal(in.ntfsSeal)
	fail(t, err)
	sum := sha256.Sum256(body)
	saveNew(t, filepath.Join(in.dir, "image.seal"), append(sum[:], body...))
	t.Logf("NTFS journal sealed at %d, commits=%d largest=%d sampled-backlog=%d chain=%x",
		in.Tip.Cursor, in.commits, in.largest, in.peak, in.Tip.Digest)
}

func inputFiles(t *testing.T, dir string) func(string, int64) []byte {
	t.Helper()
	return func(name string, limit int64) []byte {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		fail(t, err)
		if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
			t.Fatal("invalid NTFS artifact size")
		}
		b, err := os.ReadFile(path)
		fail(t, err)
		return b
	}
}

// A loss may race an in-progress commit. It is possible for the paused
// journal to lead the driver's last receipt by up to one complete group.
// Inspect it read-only. A valid prefix must never become a final image.
func inspectPrefix(t *testing.T, epoch string, gap reply) {
	t.Helper()
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-ntfs")
	if _, err := os.Lstat(filepath.Join(dir, "image.seal")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed experiment has a seal or uncertain seal status")
	}
	read := inputFiles(t, dir)
	head, ring := read("capture.head", 32), read("capture.crq", 4096+ntfsCapacity)
	if len(ring) != 4096+ntfsCapacity {
		t.Fatal("truncated source")
	}
	var h struct {
		ID       cr.Stream
		Captured uint64
		Tail     [32]byte
	}
	fail(t, json.Unmarshal(bytes.TrimRight(ring[32:4096], "\x00"), &h))
	if h.ID.Job != "volume-lab" || h.ID.Epoch != epoch || h.ID.Volume != "ntfs-mixed" ||
		h.Captured < gap.ack || h.Captured > gap.tail || h.Captured-gap.ack > cr.MaxCaptureBatch {
		t.Fatal("unexpected prefix identity or length")
	}
	tip := cr.Position{Stream: h.ID, Cursor: h.Captured, Digest: h.Tail}
	if bytes.Equal(head, make([]byte, sha256.Size)) {
		if _, err := decodeInput(tip, head, ring, ntfsCapacity); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("decoder accepted an interrupted group")
		}
		// Exercise ordinary recovery on a copy, preserving all evidence.
		tmp := t.TempDir()
		saveNew(t, filepath.Join(tmp, "capture.head"), head)
		saveNew(t, filepath.Join(tmp, "capture.crq"), ring)
		saveNew(t, filepath.Join(tmp, "source.crq"), read("source.crq", 4096+64<<10))
		q, err := cr.OpenBufferedSource(tmp, h.ID)
		if err == nil {
			q.Close()
			t.Fatal("journal resumed with an unresolved group")
		}
		if !errors.Is(err, cr.ErrReconcile) {
			t.Fatalf("unexpected recovery failure: %v", err)
		}
		t.Logf("no seal, interrupted group after %d, both decoder and journal refused recovery", h.Captured)
	} else {
		records, err := decodeInput(tip, head, ring, ntfsCapacity)
		fail(t, err)
		t.Logf("no seal, %d verified prefix records, %d committed beyond driver receipt", len(records), h.Captured-gap.ack)
	}
	for _, marker := range [][]byte{nil, head} {
		if _, _, err := sealedImage(epoch, marker, head, ring); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("receiver accepted an unsealed prefix")
		}
	}
	initial := pattern(fileSize, 911)
	copy(initial, epoch)
	states, _ := witness(initial, "mixed")
	data, err := os.ReadFile("X:\\SIMM909-" + epoch + ".bin")
	fail(t, err)
	if !bytes.Equal(data, states[len(states)-1]) {
		t.Fatal("independent writer did not complete after capture failure")
	}
	t.Log("verified final file after lost capture")
}

func sealedImage(epoch string, seal, head, ring []byte) (ntfsSeal, []cr.Record, error) {
	if len(seal) <= sha256.Size || len(seal) > 4096 {
		return ntfsSeal{}, nil, cr.ErrReconcile
	}
	body := seal[sha256.Size:]
	sum := sha256.Sum256(body)
	var s ntfsSeal
	if !bytes.Equal(seal[:sha256.Size], sum[:]) || json.Unmarshal(body, &s) != nil ||
		(s.Mode != "cached" && s.Mode != "mapped" && s.Mode != "overwrite" && s.Mode != "mixed") ||
		s.Offset < 4096 || s.Offset%4096 != 0 || s.Offset > scratchBytes-fileSize ||
		s.Tip.Stream.Job != "volume-lab" || s.Tip.Stream.Epoch != epoch || s.Tip.Stream.Volume != "ntfs-"+s.Mode ||
		s.Tip.Stream.Seed.Cursor != 0 || s.Tip.Stream.Seed.Bytes != scratchBytes+8 || s.Tip.Cursor == 0 ||
		(s.Mode == "mixed") != (s.Tip.Cursor > depth) || s.Tip.Cursor > maxMixedRecords {
		return ntfsSeal{}, nil, cr.ErrReconcile
	}
	records, err := decodeInput(s.Tip, head, ring, ntfsCapacity)
	if err != nil {
		return ntfsSeal{}, nil, err
	}
	return s, records, nil
}

// Decode a sealed NTFS trial onto an ordinary temporary file inside DST.
// This test never opens a disk, attaches a filesystem or starts a listener.
func TestStoredNTFS(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-ntfs-offline")
	read := inputFiles(t, dir)
	seal := read("image.seal", 4096)
	head, ring := read("capture.head", 32), read("capture.crq", 4096+ntfsCapacity)
	s, records, err := sealedImage(epoch, seal, head, ring)
	fail(t, err)
	// Disqualify incomplete and altered inputs before opening the output.
	reject := func(id string, marker []byte) {
		t.Helper()
		if _, _, err := sealedImage(id, marker, head, ring); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("accepted the wrong NTFS evidence")
		}
	}
	reject(epoch, nil)
	reject(epoch, head)
	reject(epoch+"0", seal)
	for _, part := range [][]byte{seal, head, ring[:4096], ring[4096+36:]} {
		part[0] ^= 1
		reject(epoch, seal)
		part[0] ^= 1
	}
	t.Log("rejected missing seal, prefix only, wrong trial and four altered inputs")

	archive := bytes.NewReader(read("frozen.gz", 32<<20))
	z, err := gzip.NewReader(archive)
	fail(t, err)
	defer z.Close()
	z.Multistream(false)
	f, err := os.CreateTemp(t.TempDir(), "simm909-*.bin")
	fail(t, err)
	defer f.Close()
	sumSeed := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sumSeed), io.LimitReader(z, scratchBytes+1))
	fail(t, err)
	fail(t, z.Close())
	if n != scratchBytes || archive.Len() != 0 || !bytes.Equal(sumSeed.Sum(nil), s.Before[:]) {
		t.Fatal("frozen NTFS image digest or length mismatch")
	}
	_, _ = sumSeed.Write(make([]byte, 8))
	if !bytes.Equal(sumSeed.Sum(nil), s.Tip.Stream.Seed.Digest[:]) {
		t.Fatal("seed does not match journal")
	}
	fail(t, f.Sync())
	initial := pattern(fileSize, 911)
	copy(initial, epoch)
	got := make([]byte, fileSize)
	_, err = f.ReadAt(got, int64(s.Offset))
	fail(t, err)
	if !bytes.Equal(got, initial) {
		t.Fatal("wrong initial file extent")
	}
	fences, _ := witness(initial, s.Mode)
	matched, flushes := 0, 0
	for _, r := range records {
		at := int64(binary.BigEndian.Uint32(r.Payload))
		b := r.Payload[4:]
		if at == scratchBytes {
			if len(b) != 8 || binary.BigEndian.Uint64(b) != r.Sequence {
				t.Fatal("bad flush sequence")
			}
			fail(t, f.Sync())
			flushes++
			_, err = f.ReadAt(got, int64(s.Offset))
			fail(t, err)
			if matched < len(fences) && bytes.Equal(got, fences[matched]) {
				matched++
			}
			continue
		}
		if at%sector != 0 || len(b) == 0 || len(b)%sector != 0 || at+int64(len(b)) > scratchBytes {
			t.Fatal("invalid NTFS write range")
		}
		_, err = f.WriteAt(b, at)
		fail(t, err)
	}
	fail(t, f.Sync())
	fail(t, f.Close())
	reopened, err := os.Open(f.Name())
	fail(t, err)
	defer reopened.Close()
	final := sha256.New()
	n, err = io.Copy(final, reopened)
	fail(t, err)
	_, err = reopened.ReadAt(got, int64(s.Offset))
	fail(t, err)
	if n != scratchBytes || !bytes.Equal(final.Sum(nil), s.After[:]) || matched != len(fences) || !bytes.Equal(got, fences[len(fences)-1]) {
		t.Fatal("reopened NTFS replica or writer states differed")
	}
	t.Logf("%s, %d verified records, %d flushes, %d/%d writer states, %d bytes reopened, SHA256=%x", s.Mode, len(records), flushes, matched, len(fences), n, final.Sum(nil))
}
