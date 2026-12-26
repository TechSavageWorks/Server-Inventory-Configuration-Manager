//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// After the writer has exited, observe the two ordinary files without
// opening SQLite. Neither the driver nor the stream is restarted here.
func (in *ntfsInput) interruption(t *testing.T, v *volume, path string, committed [32]byte) *LedgerCrash {
	t.Helper()
	if !in.pointSeed().interrupted() || in.Tip.Stream.Volume != "ntfs-"+in.Mode || filepath.Base(path) != "live.db" {
		t.Fatal("unexpected interrupted workload")
	}
	read := inputFiles(t, filepath.Dir(path))
	database, journal := read("live.db", LedgerSize), read("live.db-journal", 128<<10)
	layout := in.pointSeed().extentMap
	if len(database) != LedgerSize || fixtureExtent(t, v.h, path, len(database), LedgerSize) != layout {
		t.Fatal("database moved during interruption")
	}
	offset := fixtureExtent(t, v.h, path+"-journal", len(journal), 4096)
	w := &LedgerCrash{Database: sha256.Sum256(database), Committed: committed,
		Journal: LedgerSidecar{extentMap: offset, Size: len(journal), Digest: sha256.Sum256(journal)}}
	if w.Database == w.Committed || !w.Journal.validExtent(layout, 4096) || !w.Matches(database, journal) {
		t.Fatalf("missing dirty pages or active journal after exit, journal length %d, database changed %t", len(journal), w.Database != w.Committed)
	}
	// Push out any pending filesystem cache writes. The new handles
	// cannot create or truncate either file. No SQL connection is open.
	for _, file := range []string{path + "-journal", path} {
		f, err := os.OpenFile(file, os.O_RDWR, 0)
		fail(t, err)
		fail(t, errors.Join(f.Sync(), f.Close()))
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		r := v.do(t, peek, 0)
		if r.mode != active || r.identity != v.key || r.ack != in.Tip.Cursor || r.tail > maxMixedRecords || time.Now().After(deadline) {
			t.Fatalf("incomplete interrupted prefix: %s", r)
		}
		if r.seq != 0 {
			fail(t, in.admit(t, v, r, active))
			continue
		}
		if r.pending == 0 && r.tail == in.Tip.Cursor {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !w.Matches(read("live.db", LedgerSize), read("live.db-journal", 128<<10)) ||
		fixtureExtent(t, v.h, path+"-journal", len(journal), 4096) != offset || fixtureExtent(t, v.h, path, len(database), LedgerSize) != layout {
		t.Fatal("interrupted files changed before SQL restart")
	}
	w.Cursor, w.Chain = in.Tip.Cursor, in.Tip.Digest
	t.Logf("writer exited before COMMIT at record %d, changed database SHA256=%x, %d-byte hot journal SHA256=%x", w.Cursor, w.Database, len(journal), w.Journal.Digest)
	return w
}

func preserveInterrupted(t *testing.T, dir string, database, journal []byte) {
	t.Helper()
	for name, data := range map[string][]byte{"hot.db": database, "hot.db-journal": journal} {
		file := filepath.Join(dir, name)
		if _, err := os.Lstat(file); os.IsNotExist(err) {
			saveNew(t, file, data)
		} else {
			fail(t, err)
		}
		if !bytes.Equal(inputFiles(t, dir)(name, int64(len(data))), data) {
			t.Fatal("interrupted replay changed")
		}
	}
}

func checkInterruptedEvidence(t *testing.T, base string, s PointSeal, reject func(PointSeal)) {
	t.Helper()
	for _, edit := range []func(*PointSeal){
		func(p *PointSeal) { p.Crash = nil },
		func(p *PointSeal) { p.Crash.Cursor = 0 },
		func(p *PointSeal) { p.Crash.Cursor = p.Trim.DriverTail },
		func(p *PointSeal) { p.Crash.Chain = [32]byte{} },
		func(p *PointSeal) { p.Crash.Database = p.Crash.Committed },
		func(p *PointSeal) { p.Crash.Committed = p.File },
		func(p *PointSeal) { p.Crash.Journal.Offset = p.Seed.Offset },
		func(p *PointSeal) { p.Crash.Journal.Size = 1 },
		func(p *PointSeal) { p.Crash.Journal.Digest = [32]byte{} },
		func(p *PointSeal) { p.Seed.Stream.Volume = "ntfs-delete"; p.Tip.Stream = p.Seed.Stream },
	} {
		tmp, w := s, *s.Crash
		tmp.Crash = &w
		edit(&tmp)
		reject(tmp)
	}
	records, _ := receivedFrames(t, base, s.Tip)
	tmp, w := s, *s.Crash
	tmp.Crash = &w
	w.Cursor--
	if !errors.Is(checkPointFrames(tmp, records), cr.ErrReconcile) {
		t.Fatal("altered interrupted cursor accepted")
	}
	w = *s.Crash
	w.Chain[0] ^= 1
	if !errors.Is(checkPointFrames(tmp, records), cr.ErrReconcile) {
		t.Fatal("altered interrupted prefix accepted")
	}
	read := inputFiles(t, base+"-target")
	data, journal := read("hot.db", LedgerSize), read("hot.db-journal", 128<<10)
	if !s.Crash.Matches(data, journal) || s.Crash.Matches(data, journal[:len(journal)-1]) {
		t.Fatal("missing or incomplete interrupted image")
	}
	for _, b := range [][]byte{data, journal} {
		for _, i := range []int{0, len(b) / 2, len(b) - 1} {
			b[i] ^= 1
			if s.Crash.Matches(data, journal) {
				t.Fatal("changed interrupted image accepted")
			}
			b[i] ^= 1
		}
	}
	t.Log("rejected missing, misplaced and altered interruption evidence and modified database or journal bytes")
}
