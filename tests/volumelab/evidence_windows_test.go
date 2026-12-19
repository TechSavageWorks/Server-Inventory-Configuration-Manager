//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// An independent, read-only decoder for this trial's first, unwrapped
// input ring. No source journal open, network service or host execution.
// This also lets the two isolated VMs alternate when RAM is scarce.
func decodeEvidence(want cr.Position, seed, seal, head, ring []byte) ([]cr.Record, error) {
	if want.Cursor != Records || !bytes.Equal(seed, Baseline()) || !bytes.Equal(seal, want.Digest[:]) {
		return nil, cr.ErrReconcile
	}
	return decodeInput(want, head, ring, 1<<20)
}

func decodeInput(want cr.Position, head, ring []byte, capacity int) ([]cr.Record, error) {
	const page = 4096
	limit := uint64(depth)
	if capacity == NTFSHistory && (want.Stream.Volume == "ntfs-mixed" || want.Stream.Volume == "ntfs-points" || (PointSeed{Stream: want.Stream}).ledger()) {
		limit = maxMixedRecords
	}
	if want.Stream.Seed.Cursor != 0 || want.Cursor == 0 || want.Cursor > limit ||
		(capacity != 1<<20 && capacity != NTFSHistory) || !bytes.Equal(head, want.Digest[:]) || len(ring) != page+capacity {
		return nil, cr.ErrReconcile
	}
	return decodeFrames(want, ring[:page], ring[page:], capacity, false)
}

// Target journals contain a seed before the linear history. Capture
// journals use a fixed ring. Check the role-specific state before
// verifying their common chain of frames.
func decodeFrames(want cr.Position, page, body []byte, capacity int, target bool) ([]cr.Record, error) {
	return decodeFramesAt(want, page, body, capacity, target, FinalGeneration(want.Stream))
}

func decodeFramesAt(want cr.Position, page, body []byte, capacity int, target bool, generation uint64) ([]cr.Record, error) {
	limit := uint64(maxMixedRecords)
	if profile, ok := savedProfile(want.Stream.Volume); ok {
		if !target || capacity != profile.History || generation != 5 || want.Cursor != profile.records() {
			return nil, cr.ErrReconcile
		}
		limit = profile.records()
	}
	if len(page) != 4096 || want.Cursor == 0 || want.Cursor > limit ||
		want.Stream.Seed.Cursor != 0 || len(body) > capacity {
		return nil, cr.ErrReconcile
	}
	var h struct {
		ID                                                cr.Stream
		Epoch, Role, Phase                                string
		Version, Capacity, Start, Used, Captured, Applied int
		Before, Tail                                      [32]byte
		Pending, Deferred                                 *json.RawMessage
		Paused                                            bool
		PauseGeneration                                   uint64
	}
	header := page[32:]
	sum := sha256.Sum256(header)
	genesis, err := json.Marshal(want.Stream)
	if err != nil {
		return nil, err
	}
	chain := sha256.Sum256(genesis)
	if !bytes.Equal(sum[:], page[:32]) || json.Unmarshal(bytes.TrimRight(header, "\x00"), &h) != nil ||
		h.ID != want.Stream || h.Epoch != want.Stream.Epoch || h.Version != 4 || h.Phase != "streaming" ||
		h.Capacity != capacity || h.Start != 0 || h.Used <= 0 || h.Used > len(body) || h.Captured != int(want.Cursor) ||
		h.Before != chain || h.Tail != want.Digest || h.Pending != nil || h.Deferred != nil {
		return nil, cr.ErrReconcile
	}
	if target {
		if (generation != 3 && generation != FinalGeneration(want.Stream)) || h.Role != "target" || !h.Paused || h.PauseGeneration != generation || h.Applied != h.Captured || h.Used != len(body) {
			return nil, cr.ErrReconcile
		}
	} else if h.Role != "capture" || h.Applied != 0 || h.Paused || h.PauseGeneration != 0 || len(body) != capacity {
		return nil, cr.ErrReconcile
	}
	body = body[:h.Used]
	records := make([]cr.Record, 0, want.Cursor)
	for seq := uint64(1); seq <= want.Cursor; seq++ {
		if len(body) < 36 {
			return nil, cr.ErrReconcile
		}
		size := int(binary.BigEndian.Uint32(body))
		if size < 5 || size > len(body)-36 || size > WindowSize+4 {
			return nil, cr.ErrReconcile
		}
		payload := body[36 : 36+size]
		// Authenticate the order ourselves before presenting any frame
		// to the ordinary synthetic target.
		digest := sha256.New()
		digest.Write(chain[:])
		digest.Write(binary.BigEndian.AppendUint64(nil, seq))
		digest.Write(payload)
		r := cr.Record{Stream: want.Stream, Sequence: seq, Previous: chain, Payload: payload}
		digest.Sum(r.Digest[:0])
		if !bytes.Equal(r.Digest[:], body[4:36]) {
			return nil, cr.ErrReconcile
		}
		chain = r.Digest
		records = append(records, r)
		body = body[36+size:]
	}
	if len(body) != 0 || chain != want.Digest {
		return nil, cr.ErrReconcile
	}
	return records, nil
}

func TestStoredWindow(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	want, expected, err := Reference(epoch)
	fail(t, err)
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-offline")
	read := func(name string, size int64) []byte {
		p := filepath.Join(dir, name)
		stat, err := os.Lstat(p)
		fail(t, err)
		if !stat.Mode().IsRegular() || stat.Size() != size {
			t.Fatal("invalid trial artifact")
		}
		b, err := os.ReadFile(p)
		fail(t, err)
		return b
	}
	seed, seal := read("seed.bin", WindowSize+8), read("sealed.bin", 32)
	head, ring := read("capture.head", 32), read("capture.crq", 4096+1<<20)
	decode := func() ([]cr.Record, error) { return decodeEvidence(want, seed, seal, head, ring) }
	for _, part := range [][]byte{seed, seal, head, ring[:4096], ring[4096+36:]} {
		part[0] ^= 1
		_, err := decode()
		part[0] ^= 1
		if err != cr.ErrReconcile {
			t.Fatal("accepted altered artifact")
		}
	}
	records, err := decode()
	fail(t, err)
	target := t.TempDir()
	dst, err := cr.CreateTarget(target, want.Stream, 1<<20)
	fail(t, err)
	defer dst.Close()
	_, err = dst.InstallSeed(want.Stream, bytes.NewReader(seed))
	fail(t, err)
	for _, r := range records {
		ack, err := dst.Apply(r)
		fail(t, err)
		raw, err := ack.MarshalBinary()
		fail(t, err)
		_, err = r.VerifyReply(raw)
		fail(t, err)
	}
	fail(t, dst.SetPaused(want.Stream, 1, true))
	fail(t, dst.Close())
	recovered, err := cr.OpenTarget(target, want.Stream)
	fail(t, err)
	defer recovered.Close()
	got, tip, err := recovered.FixtureImage()
	fail(t, err)
	p, err := recovered.Progress()
	fail(t, err)
	if !bytes.Equal(got, expected) || tip != want || !p.Paused || p.Applied != Records {
		t.Fatal("independent target replay differed")
	}
	t.Logf("decoded %d frames, rejected five alterations, target reopened paused, chain=%x, volume SHA256=%x",
		len(records), tip.Digest, sha256.Sum256(got[:WindowSize]))
}
