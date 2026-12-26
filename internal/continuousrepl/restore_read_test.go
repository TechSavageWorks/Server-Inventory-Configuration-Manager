package continuousrepl

import (
	"bytes"
	"io"
	"testing"
)

// Observe the actual reads on a full restore. A fault affects only the
// returned bytes, leaving the interrupted append intact for the final retry.
type restoreReads struct {
	journalFile
	next, fault int64
	short       bool
	calls       int
}

func (m *restoreReads) ReadAt(p []byte, off int64) (int, error) {
	if off != m.next {
		return 0, io.ErrUnexpectedEOF
	}
	m.calls++
	n, err := m.journalFile.ReadAt(p, off)
	m.next += int64(n)
	if m.fault > 0 && off <= m.fault && m.fault < m.next {
		i := m.fault - off
		if m.short {
			return int(i), io.ErrUnexpectedEOF
		}
		p[i] ^= 0xff
	}
	return n, err
}

func TestTargetRestoreReadBoundaries(t *testing.T) {
	const block = 32 << 10
	dir, id, _, dst := groupPair(t, 4096, 3*block)
	tip := id.Boundary()
	var records []Record
	for i := 0; i < 131; i++ {
		// A header straddles the first block boundary and a payload
		// straddles the second. Leave the final frame uncommitted.
		size := 512
		switch i {
		case 0:
			size -= 17
		case 65:
			size -= 128
		}
		next, r, err := tip.advance(bytes.Repeat([]byte{byte(i)}, size-frameHeader))
		requireOK(t, err)
		records = append(records, r)
		tip = next
	}
	for _, group := range [][]Record{records[:64], records[64:128], records[128:130]} {
		_, err := dst.ApplyGroup(group)
		requireOK(t, err)
	}
	start := dst.state.dataOffset()
	end := start + dst.state.Used
	pending := records[130]
	size := end + int64(len(pending.frame()))
	dst.file = &faultFile{journalFile: dst.file, failWrite: 3, err: io.ErrShortWrite}
	refused(t, dst, pending, io.ErrShortWrite)

	reads := &restoreReads{journalFile: dst.file}
	j := &journal{file: reads, recent: new(recentFrames)}
	requireOK(t, j.restore(id, targetRole, size))
	if reads.next != end || reads.calls > 5 || j.state.Applied != 130 || j.state.Pending == nil || j.state.Tail != records[129].Digest {
		t.Fatalf("restore read through %d (want %d) in %d calls, applied %d", reads.next, end, reads.calls, j.state.Applied)
	}
	// An old duplicate still stops exactly at the requested prefix.
	reads.next = start
	first, _, err := j.prefix(1)
	requireOK(t, err)
	if reads.next != start+int64(len(records[0].frame())) || first.receipt() != records[0].receipt() {
		t.Fatal("read beyond the requested prefix")
	}
	for _, offset := range []int64{start, start + block - 1, start + block, start + 2*block - 1, start + 2*block, end - 1} {
		for _, short := range []bool{false, true} {
			damaged := &restoreReads{journalFile: dst.file, fault: offset, short: short}
			bad := &journal{file: damaged, recent: new(recentFrames)}
			err := bad.restore(id, targetRole, size)
			if err == nil {
				t.Fatalf("accepted damage at %d (short %v)", offset, short)
			}
			requireError(t, err, ErrReconcile)
		}
	}
	requireOK(t, dst.Close())
	dst, err = OpenTarget(dir, id)
	requireOK(t, err)
	keep(t, dst)
	apply(t, dst, pending)
	if p := progress(t, dst.journal); p.Applied != 131 || p.Pending || p.StoredBytes != size-start {
		t.Fatal(p)
	}
}
