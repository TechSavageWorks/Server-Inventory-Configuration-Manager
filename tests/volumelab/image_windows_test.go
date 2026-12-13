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

const ntfsCapacity = 5 << 20

// Only this isolated receiver interprets a full partition-sized fixture.
// The ordinary synthetic image limit and all application paths stay intact.
type ntfsSeal struct {
	Mode          string
	Offset        int
	Tip           cr.Position
	Before, After [32]byte
}

func ntfsPatch(r reply, seq, acked, tail uint64) ([]byte, error) {
	if r.mode != sealed || r.loss != 0 || r.seq != seq || r.ack != acked || r.tail != tail || seq <= acked ||
		seq > tail || tail > depth || seq-acked > cr.MaxCaptureBatch {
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

func archiveNTFS(t *testing.T, v *volume, state reply, epoch, mode string, at int, baseline []byte, before [32]byte) ([]reply, func([32]byte)) {
	t.Helper()
	if state.mode != active || state.ack != 0 || state.tail == 0 || state.tail > depth || state.loss != 0 || len(baseline) != scratchBytes || sha256.Sum256(baseline) != before {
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
	defer q.Close()
	fail(t, q.SetPaused(id, 1, true))
	tip := id.Boundary()
	var trace []reply
	for tip.Cursor < state.tail {
		base := tip.Cursor
		var parts [][]byte
		for seq := base + 1; seq <= state.tail && len(parts) < cr.MaxCaptureBatch; seq++ {
			r := v.do(t, peekAt, seq)
			patch, err := ntfsPatch(r, seq, base, state.tail)
			fail(t, err)
			parts = append(parts, patch)
			trace = append(trace, r)
		}
		next, err := q.CaptureBatch(tip, groupSizes(parts), func(i int) ([]byte, error) {
			seq := base + uint64(i) + 1
			again, err := ntfsPatch(v.do(t, peekAt, seq), seq, base, state.tail)
			if err != nil || !bytes.Equal(again, parts[i]) {
				return nil, cr.ErrReconcile
			}
			return again, nil
		})
		fail(t, err)
		if next.Cursor != base+uint64(len(parts)) {
			t.Fatal("partial NTFS journal admission")
		}
		for seq := base + 1; seq <= next.Cursor; seq++ {
			r := v.do(t, ack, seq)
			if r.mode != sealed || r.ack != seq || r.tail != state.tail {
				t.Fatal("wrong NTFS acknowledgment")
			}
		}
		tip = next
	}
	fail(t, q.Close())
	pausedPrefix(t, dir, tip)
	return trace, func(after [32]byte) {
		body, err := json.Marshal(ntfsSeal{mode, at, tip, before, after})
		fail(t, err)
		sum := sha256.Sum256(body)
		saveNew(t, filepath.Join(dir, "image.seal"), append(sum[:], body...))
		t.Logf("NTFS journal sealed at %d, chain=%x", tip.Cursor, tip.Digest)
	}
}

// Decode a sealed NTFS trial onto an ordinary temporary file inside DST.
// This test never opens a disk, attaches a filesystem or starts a listener.
func TestStoredNTFS(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-ntfs-offline")
	read := func(name string, limit int64) []byte {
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
	seal := read("image.seal", 4096)
	if len(seal) <= sha256.Size {
		t.Fatal("short NTFS seal")
	}
	body := seal[sha256.Size:]
	sum := sha256.Sum256(body)
	var s ntfsSeal
	if !bytes.Equal(seal[:sha256.Size], sum[:]) || json.Unmarshal(body, &s) != nil ||
		(s.Mode != "cached" && s.Mode != "mapped" && s.Mode != "overwrite") ||
		s.Offset < 4096 || s.Offset%4096 != 0 || s.Offset > scratchBytes-fileSize ||
		s.Tip.Stream.Job != "volume-lab" || s.Tip.Stream.Epoch != epoch || s.Tip.Stream.Volume != "ntfs-"+s.Mode ||
		s.Tip.Stream.Seed.Cursor != 0 || s.Tip.Stream.Seed.Bytes != scratchBytes+8 || s.Tip.Cursor == 0 || s.Tip.Cursor > depth {
		t.Fatal("invalid NTFS trial identity")
	}
	head, ring := read("capture.head", 32), read("capture.crq", 4096+ntfsCapacity)
	records, err := decodeInput(s.Tip, head, ring, ntfsCapacity)
	fail(t, err)
	// The receiver's negative control must reject a body change before
	// opening any output file, even with an intact page and seal.
	ring[4096+36] ^= 1
	_, err = decodeInput(s.Tip, head, ring, ntfsCapacity)
	ring[4096+36] ^= 1
	if !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted a changed NTFS frame")
	}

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
	fences, _ := witness(initial)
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
	t.Logf("%s, %d verified records, %d flushes, %d/6 writer states, %d bytes reopened, SHA256=%x", s.Mode, len(records), flushes, matched, n, final.Sum(nil))
}
