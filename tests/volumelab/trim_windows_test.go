//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// Only the isolated DELETE workload may append these pages. All records
// before this step, even a successful driver flush, remain provisional.
func (in *ntfsInput) finishTrim(t *testing.T, v *volume, end reply, image []byte, s *PointSeal) {
	t.Helper()
	if !s.Seed.deleted() || in.Tip != s.Tip || in.Tip.Cursor != end.tail || s.Seed.Stream.Volume != "ntfs-"+in.Mode {
		t.Fatal("unbound trim window")
	}
	b := lockedTrim(t, v, end)
	m := b[16:]
	proof := TrimProof{DriverTail: end.tail, After: le.Uint64(b), Requests: le.Uint32(b[8:]), Submitted: le.Uint32(b[12:]), Pages: uint32(countTrim(m)), MapHash: sha256.Sum256(b)}
	terminal := end.tail + uint64(proof.Pages) + 1
	if !proof.valid(terminal) {
		t.Fatal("out-of-range trim proof")
	}
	var positions []int
	view, err := s.Seed.view(LedgerSize)
	fail(t, err)
	h := sha256.New()
	for page := 0; page < len(m)*8; page++ {
		if !pageChanged(m, page) {
			continue
		}
		at := page * pageBytes
		if view.overlaps(at, pageBytes) {
			t.Fatal("trim intersects live ledger")
		}
		positions = append(positions, at)
		_, _ = h.Write(image[at : at+pageBytes])
	}
	data := readChanged(t, v.h, m, image)
	if len(data) != pageBytes*len(positions) {
		t.Fatal("incomplete locked reread")
	}
	// A complete comparison is mandatory even if all reread bytes equal
	// their previous contents. Do not infer zeroes or reuse another map.
	s.After = scanNTFS(t, v.h, image, true)
	if !bytes.Equal(lockedTrim(t, v, end), b) {
		t.Fatal("map changed under lock")
	}
	previous := h.Sum(nil)
	current := sha256.Sum256(data)
	t.Logf("%d trimmed pages reread under lock, reread differs from write-only replay: %t", len(positions), !bytes.Equal(previous, current[:]))
	for len(positions) > 0 {
		n := len(positions)
		if n > cr.MaxCaptureBatch {
			n = cr.MaxCaptureBatch
		}
		sizes := make([]int, n)
		for i := range sizes {
			sizes[i] = 4 + pageBytes
		}
		next, err := in.q.CaptureBatch(in.Tip, sizes, func(i int) ([]byte, error) {
			at := positions[i]
			return append(binary.BigEndian.AppendUint32(nil, uint32(at)), image[at:at+pageBytes]...), nil
		})
		fail(t, err)
		in.Tip = next
		in.commits++
		positions = positions[n:]
	}
	marker := binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint32(nil, scratchBytes), terminal)
	tip, err := in.q.Capture(in.Tip, len(marker), func() ([]byte, error) { return marker, nil })
	fail(t, err)
	if tip.Cursor != terminal || tip.Stream != s.Seed.Stream {
		t.Fatal("wrong logical end")
	}
	in.Tip = tip
	in.commits++
	s.Tip, s.Trim = tip, &proof
}

// Reconstruct the driver's bit set from the receiver's committed suffix.
// Require ascending unique pages, no overlap with the ledger, a matching
// count and digest, and a distinct final marker following the rereads.
func checkTrimFrames(s PointSeal, records []cr.Record) error {
	p := s.Trim
	if p == nil || !p.valid(s.Tip.Cursor) || uint64(len(records)) != s.Tip.Cursor || !s.Seed.deleted() {
		return cr.ErrReconcile
	}
	view, err := s.Seed.view(LedgerSize)
	if err != nil {
		return cr.ErrReconcile
	}
	m := make([]byte, 16+mapBytes)
	le.PutUint64(m, p.After)
	le.PutUint32(m[8:], p.Requests)
	le.PutUint32(m[12:], p.Submitted)
	prev := -1
	for i := p.DriverTail; i < s.Tip.Cursor; i++ {
		r := records[i]
		if r.Sequence != i+1 || r.Stream != s.Seed.Stream || len(r.Payload) < 4 {
			return cr.ErrReconcile
		}
		at := int(binary.BigEndian.Uint32(r.Payload))
		if i+1 == s.Tip.Cursor {
			if at != scratchBytes || len(r.Payload) != 12 || binary.BigEndian.Uint64(r.Payload[4:]) != s.Tip.Cursor {
				return cr.ErrReconcile
			}
			break
		}
		if len(r.Payload) != 4+pageBytes || at%pageBytes != 0 || at <= prev || at > scratchBytes-pageBytes ||
			view.overlaps(at, pageBytes) {
			return cr.ErrReconcile
		}
		page := at / pageBytes
		m[16+page/8] |= 1 << (page % 8)
		prev = at
	}
	if sha256.Sum256(m) != p.MapHash {
		return cr.ErrReconcile
	}
	return nil
}

func checkDeleteEvidence(t *testing.T, base string, s PointSeal, reject func(PointSeal)) {
	t.Helper()
	records, _ := receivedFrames(t, base, s.Tip)
	fail(t, checkPointFrames(s, records))
	for _, edit := range []func(*PointSeal){
		func(x *PointSeal) { x.LedgerLog = "" },
		func(x *PointSeal) { x.Trim = nil },
		func(x *PointSeal) { x.Journal = &LedgerSidecar{} },
		func(x *PointSeal) { x.Trim.After = x.Trim.DriverTail },
		func(x *PointSeal) { x.Trim.DriverTail++ },
		func(x *PointSeal) { x.Trim.Pages = 0 },
		func(x *PointSeal) { x.Trim.Requests = 0 },
		func(x *PointSeal) { x.Trim.Submitted = maxTrimPages + 1 },
		func(x *PointSeal) { x.Trim.MapHash = [32]byte{} },
	} {
		tmp, m := s, *s.Trim
		tmp.Trim = &m
		edit(&tmp)
		reject(tmp)
	}
	bad := func(x PointSeal, r []cr.Record) {
		t.Helper()
		if checkPointFrames(x, r) == nil {
			t.Fatal("invalid trim evidence accepted")
		}
	}
	tmp, m := s, *s.Trim
	tmp.Trim = &m
	m.MapHash[31] ^= 1
	bad(tmp, records)
	d := s.Trim.DriverTail
	bad(s, records[:d])
	flush := &records[d-1]
	original := flush.Payload
	flush.Payload = binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint32(nil, scratchBytes), d|untrustedFlush)
	bad(s, records)
	flush.Payload = original
	first := &records[d]
	saved := first.Payload
	for _, at := range []int{1, s.Seed.Offset, scratchBytes, scratchBytes + pageBytes} {
		first.Payload = bytes.Clone(saved)
		binary.BigEndian.PutUint32(first.Payload, uint32(at))
		bad(s, records)
	}
	first.Payload = saved[:len(saved)-1]
	bad(s, records)
	first.Payload = saved
	if s.Trim.Pages > 1 {
		second := &records[d+1]
		other := second.Payload
		second.Payload = saved
		bad(s, records)
		first.Payload = other
		bad(s, records)
		first.Payload, second.Payload = saved, other
	}
	fail(t, checkPointFrames(s, records))
}
