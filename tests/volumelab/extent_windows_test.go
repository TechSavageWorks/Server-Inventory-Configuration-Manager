//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// Revisit only an unused synthetic seed that stopped before capture.
// This is a read-only check. It cannot make that epoch reusable.
func TestNTFSSplitSeed(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch)
	if _, err := os.Lstat(base + "-ntfs"); !os.IsNotExist(err) {
		t.Fatal("expected a pre-capture trial")
	}
	read := inputFiles(t, base+"-ledger")
	history, err := DecodeLedgerLog(epoch, read("writer.log", 4096), LedgerFirst)
	fail(t, err)
	seed := read("seed.db", LedgerSize)
	dir := filepath.Join("X:\\", "SIMM909-"+epoch)
	path := filepath.Join(dir, "live.db")
	noRollbackJournal(t, path)
	file := inputFiles(t, dir)("live.db", LedgerSize)
	if len(file) != LedgerSize || !bytes.Equal(file, seed) || sha256.Sum256(file) != history[0].Digest {
		t.Fatal("wrong frozen ledger")
	}
	m := fixtureExtent(t, v.h, path, len(file), LedgerSize)
	if m.Continuation == "" {
		t.Fatal("no fragmentation to verify")
	}
	view, err := m.view(len(file))
	fail(t, err)
	image := make([]byte, scratchBytes)
	lockNTFS(t, v.h)
	scanNTFS(t, v.h, image, false)
	unlockNTFS(t, v.h)
	// Reopen the mounted volume before requesting NTFS metadata. The
	// extended read handle belongs only to the locked preflight.
	v.close()
	v = openSource(t)
	waitDisarmed(t, v)
	got, err := view.read(bytes.NewReader(image))
	fail(t, err)
	if !bytes.Equal(view.image(image), seed) || !bytes.Equal(got, seed) || fixtureExtent(t, v.h, path, len(file), LedgerSize) != m ||
		!bytes.Equal(inputFiles(t, dir)("live.db", LedgerSize), file) {
		t.Fatal("locked and reopened split seed mismatch")
	}
	if m.Offset+LedgerSize <= len(image) && bytes.Equal(image[m.Offset:m.Offset+LedgerSize], file) {
		t.Fatal("contiguous read unexpectedly matched")
	}
	v.require(t, off)
	t.Logf("independently recovered file pages %v in order, SHA256=%x, original stream remains unused", view.starts, sha256.Sum256(got))
}

func TestLedgerExtentMap(t *testing.T) {
	assertGuest(t, "SIMM909-DST")
	const page = fixtureCluster
	response := func(start uint64, runs ...uint64) []byte {
		raw := le.AppendUint64(nil, uint64(len(runs)/2))
		raw = le.AppendUint64(raw, start)
		for _, val := range runs {
			raw = le.AppendUint64(raw, val)
		}
		return raw
	}
	max := uint64(scratchBytes / page)
	for _, raw := range [][]byte{
		nil, response(0), response(1, 3, 2), response(0, 0, 1), response(0, 3, 0), response(0, 2, 1),
		response(0, 1, 4, 3, 3), response(0, 2, 1, 1, 9), response(0, 4, 1), response(0, 3, ^uint64(0)),
		response(0, 3, max-2), response(0, 3, max), response(0, 1, 1, 3, 8)[:47],
		append(response(0, 3, 1), 0), response(0, 2, 4, 3, 5), response(0, ^uint64(0), 3),
	} {
		if _, err := decodeExtents(raw, LedgerSize); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("invalid retrieval mapping accepted")
		}
	}
	for _, m := range []extentMap{
		{0, ""}, {1, ""}, {page, "00020003"}, {page, "00030000"}, {page, "00030003"}, {page, "00030001"},
		{page, "000A0002"}, {page, "ffff0002"}, {page, "0003"}, {page, "000z0002"}, {scratchBytes - page, ""},
	} {
		if _, err := m.view(LedgerSize); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("invalid persisted mapping accepted")
		}
	}
	full, err := decodeExtents(response(0, 1, 1, 3, 2), LedgerSize)
	fail(t, err)
	if full != (extentMap{Offset: page}) {
		t.Fatal("contiguous representation changed")
	}
	// Last physical cluster first, then two earlier pages.
	m, err := decodeExtents(response(0, 1, max-1, 3, 1), LedgerSize)
	fail(t, err)
	v, err := m.view(LedgerSize)
	fail(t, err)
	if v.starts[0] != scratchBytes-page || v.starts[1] != page || v.starts[2] != 2*page || v.overlaps(3*page, 1) ||
		!v.overlaps(page-1, 2) || !v.overlaps(scratchBytes-1, 1) {
		t.Fatal("misplaced physical page")
	}
	// A fragmented journal can have a partially filled final page.
	m, err = decodeExtents(response(0, 1, 7, 2, 3, 3, 6), 2*page+17)
	fail(t, err)
	v, err = m.view(2*page + 17)
	fail(t, err)
	image := make([]byte, 8*page)
	for i := range image {
		image[i] = byte(i / page)
	}
	want := bytes.Repeat([]byte{7}, page)
	want = append(want, bytes.Repeat([]byte{3}, page)...)
	want = append(want, bytes.Repeat([]byte{6}, 17)...)
	got, err := v.read(bytes.NewReader(image))
	fail(t, err)
	if !bytes.Equal(want, got) || !bytes.Equal(v.image(image), want) || v.overlaps(6*page+17, 1) {
		t.Fatal("wrong logical file bytes")
	}
	if _, err = v.read(bytes.NewReader(image[:len(image)-1])); !errors.Is(err, io.EOF) {
		t.Fatal("short region accepted")
	}
	j := LedgerSidecar{extentMap: m, Size: len(want), Digest: sha256.Sum256(want)}
	if j.validExtent(full, page) || j.validExtent(extentMap{Offset: 8 * page, Continuation: "00020006"}, page) || !j.validExtent(extentMap{Offset: 8 * page}, page) {
		t.Fatal("overlap check ignored a later cluster")
	}
	raw, err := pointBlob(j)
	fail(t, err)
	var again LedgerSidecar
	fail(t, readPointBlob(raw, &again))
	if again != j {
		t.Fatal("descriptor did not preserve the mapping")
	}
	verifySplitTrim(t)
	t.Log("verified logical page order, partial EOF, physical bounds, no overlap, short reads and canonical evidence")
}

// Give each candidate a matching trim-map hash. A later physical page of
// the database must still be protected, and an unused hole between runs
// must not be confused with an allocated page.
func verifySplitTrim(t *testing.T) {
	t.Helper()
	id := cr.Stream{Volume: "ntfs-delete"}
	s := PointSeal{
		Seed: PointSeed{Stream: id, extentMap: extentMap{Offset: 9 * fixtureCluster, Continuation: "00030007"}},
		Tip:  cr.Position{Stream: id, Cursor: 3},
		Trim: &TrimProof{DriverTail: 1, Requests: 1, Submitted: 1, Pages: 1},
	}
	end := binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint32(nil, scratchBytes), 3)
	records := []cr.Record{{}, {Stream: id, Sequence: 2, Payload: make([]byte, 4+fixtureCluster)}, {Stream: id, Sequence: 3, Payload: end}}
	for _, idx := range []int{3, 7, 9, 10, 11} {
		m := make([]byte, 16+mapBytes)
		le.PutUint32(m[8:], 1)
		le.PutUint32(m[12:], 1)
		m[16+idx/8] |= 1 << (idx % 8)
		s.Trim.MapHash = sha256.Sum256(m)
		binary.BigEndian.PutUint32(records[1].Payload, uint32(idx*fixtureCluster))
		err := checkTrimFrames(s, records)
		if idx < 10 {
			if !errors.Is(err, cr.ErrReconcile) {
				t.Fatalf("TRIM accepted on database page %d", idx)
			}
		} else {
			fail(t, err)
		}
	}
}

// Decode FSCTL_GET_RETRIEVAL_POINTERS only after the volume geometry
// and zero retrieval base have been checked. VCN determines file order.
// LCN is allowed to decrease between physically disjoint extents.
func decodeExtents(raw []byte, size int) (extentMap, error) {
	if size < fixtureCluster || size > fileSize || len(raw) < 32 || le.Uint64(raw[8:16]) != 0 {
		return extentMap{}, cr.ErrReconcile
	}
	n := uint64((size + fixtureCluster - 1) / fixtureCluster)
	count := uint64(le.Uint32(raw))
	if count == 0 || count > n || uint64(len(raw)) != 16+16*count {
		return extentMap{}, cr.ErrReconcile
	}
	raw = raw[16:]
	const end = uint64(scratchBytes / fixtureCluster)
	var current, first uint64
	var extra []byte
	split := false
	for len(raw) > 0 {
		next, lcn := le.Uint64(raw), le.Uint64(raw[8:])
		if next <= current || next > n || lcn == 0 || lcn >= end || next-current > end-lcn {
			return extentMap{}, cr.ErrReconcile
		}
		for ; current < next; current++ {
			if current == 0 {
				first = lcn
			} else {
				if lcn != first+current {
					split = true
				}
				extra = binary.BigEndian.AppendUint16(extra, uint16(lcn))
			}
			lcn++
		}
		raw = raw[16:]
	}
	if current != n {
		return extentMap{}, cr.ErrReconcile
	}
	m := extentMap{Offset: int(first) * fixtureCluster}
	if split {
		m.Continuation = hex.EncodeToString(extra)
	}
	if _, err := m.view(size); err != nil {
		return extentMap{}, err
	}
	return m, nil
}
