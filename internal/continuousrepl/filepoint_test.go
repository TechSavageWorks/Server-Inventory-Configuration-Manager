package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// A tiny independent writer. The first page is a directory. The ledger and
// journal each cross a physical discontinuity and end partway into a page.
// Bytes beyond EOF are intentionally nonzero.
type pointWriter struct {
	image []byte
	tip   Position
}

const markerAt = 6 * fixturePage

func pointPair(t *testing.T, dir string) (*pointWriter, *BufferedSource, *Target) {
	t.Helper()
	image := make([]byte, markerAt+8)
	copy(image, []byte{1, 4, 1, 2, 5})
	image[fixturePage+20] = 0xaa
	image[5*fixturePage+1] = 0xbb
	id := measured(t, 800, image)
	q := newBuffered(t, dir, id, 750, 1100)
	dst, err := CreateTarget(dir, id, 1<<20)
	requireOK(t, err)
	keep(t, dst)
	receipt, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(receipt))
	return &pointWriter{image, id.Boundary()}, q, dst
}

func (w *pointWriter) patch(t *testing.T, q *BufferedSource, dst *Target, at, n int) {
	t.Helper()
	b := binary.BigEndian.AppendUint32(nil, uint32(at))
	w.tip = produce(t, q, w.tip, append(b, w.image[at:at+n]...))
	requireOK(t, q.CatchUp())
	r, err := q.Next()
	requireOK(t, err)
	ack := apply(t, dst, r)
	if r.Sequence%3 == 0 { // successful apply, lost reply
		ack = apply(t, dst, r)
	}
	requireOK(t, q.Acknowledge(ack))
}

func (w *pointWriter) flush(t *testing.T, q *BufferedSource, dst *Target, disputed bool) FilePoint {
	t.Helper()
	marker := w.tip.Cursor - w.tip.Stream.Seed.Cursor + 1
	if disputed {
		marker |= 1 << 63
	}
	binary.BigEndian.PutUint64(w.image[markerAt:], marker)
	w.patch(t, q, dst, markerAt, 8)
	return w.witness()
}

func (w *pointWriter) witness() FilePoint {
	// Independent byte ranges, not the receiver's extent decoder.
	a := append(bytes.Clone(w.image[4*fixturePage:5*fixturePage]), w.image[fixturePage:fixturePage+16]...)
	b := append(bytes.Clone(w.image[2*fixturePage:3*fixturePage]), w.image[5*fixturePage])
	p := FilePoint{Tip: w.tip, NoDiscards: true, ImageDigest: sha256.Sum256(w.image),
		Files:       []FixtureLayout{{1, "ledger.db", len(a), []uint32{4, 1}}, {2, "ledger.db-journal", len(b), []uint32{2, 5}}},
		FileDigests: [][32]byte{sha256.Sum256(a), sha256.Sum256(b)}}
	if w.image[0] == 2 {
		p.Files = p.Files[:1]
		p.Files[0].Name = "returned.db"
		p.FileDigests = p.FileDigests[:1]
	}
	return p
}

func pointDirectory(r io.ReaderAt) ([]FixtureLayout, error) {
	var d [5]byte
	if _, err := r.ReadAt(d[:], 0); err != nil {
		return nil, err
	}
	db := FixtureLayout{1, "ledger.db", 4112, []uint32{uint32(d[1]), uint32(d[2])}}
	switch d[0] {
	case 1:
		return []FixtureLayout{db, {2, "ledger.db-journal", 4097, []uint32{uint32(d[3]), uint32(d[4])}}}, nil
	case 2:
		db.Name = "returned.db"
		return []FixtureLayout{db}, nil
	}
	return nil, ErrFilePoint
}

var errLedger = errors.New("unexpected client transaction")

func pointChecks(committed []byte) FixtureChecks {
	want := bytes.Clone(committed)
	return FixtureChecks{pointDirectory, func(files map[string][]byte) error {
		db, side := files["ledger.db"], files["ledger.db-journal"]
		if len(files) == 1 {
			db = files["returned.db"]
		} else if len(side) != 4097 || side[4096] != byte(len(want)) {
			return errLedger
		}
		if len(db) != 4112 || !bytes.Equal(db[:len(want)], want) || !bytes.Equal(db[len(want):4096], make([]byte, 4096-len(want))) || db[4096] != byte(len(want)) {
			return errLedger
		}
		return nil
	}}
}

func (w *pointWriter) commit(t *testing.T, q *BufferedSource, dst *Target, ids []byte) FilePoint {
	t.Helper()
	copy(w.image[4*fixturePage:], ids)
	w.patch(t, q, dst, 4*fixturePage, 512)
	w.image[fixturePage] = byte(len(ids))
	w.patch(t, q, dst, fixturePage, 512)
	w.image[5*fixturePage] = byte(len(ids))
	w.patch(t, q, dst, 5*fixturePage, 512)
	return w.flush(t, q, dst, false)
}

func TestFilePointCommittedPrefixes(t *testing.T) {
	root := t.TempDir()
	w, q, dst := pointPair(t, root)
	var ids []byte
	var points []FilePoint
	for i := 1; i <= 32; i++ {
		ids = append(ids, byte(i+20))
		points = append(points, w.commit(t, q, dst, ids))
	}
	// An in-flight transaction changes only one side. The flush and source
	// hashes agree, but the independent ledger must still veto it.
	w.image[4*fixturePage+len(ids)] = 99
	w.patch(t, q, dst, 4*fixturePage, 512)
	unfinished := w.flush(t, q, dst, false)
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	dst, err := OpenTarget(root, w.tip.Stream)
	requireOK(t, err)
	keep(t, dst)
	_, err = dst.StageFilePoint(root, unfinished, pointChecks(ids))
	requireError(t, err, errLedger)
	_, err = CheckFilePoint(root, unfinished, pointChecks(ids).Ledger)
	requireError(t, err, ErrFilePoint)
	for i, p := range points {
		checks := pointChecks(ids[:i+1])
		read := checks.Layout
		checks.Layout = func(r io.ReaderAt) ([]FixtureLayout, error) {
			_, err := dst.Progress() // no engine lock held in callbacks
			requireOK(t, err)
			return read(r)
		}
		dir, err := dst.StageFilePoint(root, p, checks)
		requireOK(t, err)
		retry, err := dst.StageFilePoint(root, p, checks)
		requireOK(t, err)
		if dir != retry {
			t.Fatal("duplicate recovery created a new point")
		}
	}
	requireOK(t, dst.Close())
	for i, p := range points {
		_, err = CheckFilePoint(root, p, pointChecks(ids[:i+1]).Ledger)
		requireOK(t, err)
	}
}

func TestFilePointRejectsUncertainEvidence(t *testing.T) {
	root := t.TempDir()
	w, q, dst := pointPair(t, root)
	checks := pointChecks(nil)
	bad := func(p FilePoint, c FixtureChecks) {
		t.Helper()
		if dir, err := dst.StageFilePoint(root, p, c); err == nil || dir != "" {
			t.Fatalf("accepted uncertain point %s", dir)
		}
	}
	bad(w.flush(t, q, dst, true), checks)
	w.flush(t, q, dst, false)
	for _, edit := range []func(*FilePoint){
		func(p *FilePoint) { p.NoDiscards = false },
		func(p *FilePoint) { p.Tip.Stream.Job = "wrong" },
		func(p *FilePoint) { p.Tip.Cursor++ },
		func(p *FilePoint) { p.Tip.Digest[0] ^= 1 },
		func(p *FilePoint) { p.ImageDigest[0] ^= 1 },
		func(p *FilePoint) { p.FileDigests[1][0] ^= 1 },
		func(p *FilePoint) { p.Files[0].Pages[1] = 5 },
		func(p *FilePoint) { p.Files[0].Pages[0] = 4; p.Files[0].Pages[1] = 4 },
		func(p *FilePoint) { p.Files[0].Pages = []uint32{1, 4} },
		func(p *FilePoint) { p.Files[0].Pages = []uint32{4} },
		func(p *FilePoint) { p.Files[1].Pages[0] = 6 },
		func(p *FilePoint) { p.Files[1].Name = p.Files[0].Name },
		func(p *FilePoint) { p.Files[1].ID = p.Files[0].ID },
		func(p *FilePoint) { p.Files[1].Pages[0] = 0 },
		func(p *FilePoint) { p.Files[0].Name = "../alias.db" },
		func(p *FilePoint) { p.Files[0].Name = "con.db" },
		func(p *FilePoint) { p.Files[0].Name = "file.db:stream" },
		func(p *FilePoint) { p.Files[0].Bytes = 0 },
		func(p *FilePoint) { p.Files = p.Files[:1]; p.FileDigests = p.FileDigests[:1] },
	} {
		p := w.witness()
		edit(&p)
		bad(p, checks)
	}
	bad(w.witness(), FixtureChecks{Layout: pointDirectory})
	bad(w.witness(), FixtureChecks{Ledger: checks.Ledger})
	bad(w.witness(), FixtureChecks{func(io.ReaderAt) ([]FixtureLayout, error) { return nil, io.ErrUnexpectedEOF }, checks.Ledger})
	// Remap to an identical page, including a matching new image digest.
	w.image[1] = 3
	w.patch(t, q, dst, 0, 512)
	bad(w.witness(), checks) // not a flush
	bad(w.flush(t, q, dst, false), checks)
	w.image[1] = 4
	w.patch(t, q, dst, 0, 512)
	bad(w.flush(t, q, dst, false), checks)
	w, q, dst = pointPair(t, t.TempDir())
	p := w.flush(t, q, dst, false)
	raw := dst.file
	dst.file = shortPointSeed{raw}
	bad(p, checks)
	dst.file = raw
	dir, err := dst.StageFilePoint(root, p, checks)
	requireOK(t, err)
	requireOK(t, os.WriteFile(filepath.Join(dir, "ledger.db"), []byte("short"), 0600))
	bad(p, checks) // never repair in place
	_, err = CheckFilePoint(root, p, checks.Ledger)
	requireError(t, err, ErrFilePoint)
}

type shortPointSeed struct{ journalFile }

func (f shortPointSeed) ReadAt(b []byte, off int64) (int, error) {
	return f.journalFile.ReadAt(b[:len(b)-1], off)
}

func TestFilePointInterruptedTailAndRename(t *testing.T) {
	root := t.TempDir()
	w, q, dst := pointPair(t, root)
	ids := []byte{8, 4, 7}
	first := w.commit(t, q, dst, ids)
	checks := pointChecks(ids)
	// Fault after writing the intent. Reopening can read the old prefix
	// without treating the interrupted record as applied.
	w.image[0] = 2
	w.tip = produce(t, q, w.tip, append([]byte{0, 0, 0, 0}, w.image[:512]...))
	requireOK(t, q.CatchUp())
	r, err := q.Next()
	requireOK(t, err)
	dst.file = &faultFile{journalFile: dst.file, failWrite: 2, partial: 3, err: syscall.ENOSPC}
	_, err = dst.Apply(r)
	requireError(t, err, syscall.ENOSPC)
	requireOK(t, dst.Close())
	dst, err = OpenTarget(root, w.tip.Stream)
	requireOK(t, err)
	keep(t, dst)
	_, err = dst.StageFilePoint(root, w.witness(), checks)
	requireError(t, err, ErrSequence)
	firstDir, err := dst.StageFilePoint(root, first, checks)
	requireOK(t, err)
	requireOK(t, q.Acknowledge(apply(t, dst, r)))
	second := w.flush(t, q, dst, false)
	secondDir, err := dst.StageFilePoint(root, second, checks)
	requireOK(t, err)
	if firstDir == secondDir {
		t.Fatal("replaced earlier point")
	}
	for _, name := range []string{"ledger.db", "ledger.db-journal"} {
		if _, err = os.Lstat(filepath.Join(secondDir, name)); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
	// Conflicting history retires the epoch. Both independent copies stand.
	r.Payload[4] = 9
	r.Digest = r.checksum()
	_, err = dst.Apply(r)
	requireError(t, err, ErrReconcile)
	_, err = dst.StageFilePoint(root, second, checks)
	requireError(t, err, ErrReconcile)
	for _, p := range []FilePoint{first, second} {
		_, err = CheckFilePoint(root, p, checks.Ledger)
		requireOK(t, err)
	}
}

func TestFilePointCrashAcrossPublication(t *testing.T) {
	const key = "SIMM_TEST_FILE_POINT_CRASH"
	if when := os.Getenv(key); when != "" {
		w, q, dst := pointPair(t, ".")
		p := w.flush(t, q, dst, false)
		checks := pointChecks(nil)
		if when == "before" {
			checks.Ledger = func(map[string][]byte) error { os.Exit(42); return nil }
		}
		_, err := dst.StageFilePoint(".", p, checks)
		requireOK(t, err)
		os.Exit(42)
	}
	w, q, dst := pointPair(t, t.TempDir())
	want := w.flush(t, q, dst, false)
	for _, when := range []string{"before", "after"} {
		root := t.TempDir()
		exe, err := os.Executable()
		requireOK(t, err)
		cmd := exec.Command(exe, "-test.run=^TestFilePointCrashAcrossPublication$")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), key+"="+when)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 42 {
			t.Fatalf("child: %v %s", err, out)
		}
		checks := pointChecks(nil)
		_, err = CheckFilePoint(root, want, checks.Ledger)
		if when == "before" {
			requireError(t, err, ErrFilePoint)
		} else {
			requireOK(t, err)
		}
		restarted, err := OpenTarget(root, want.Tip.Stream)
		requireOK(t, err)
		keep(t, restarted)
		_, err = restarted.StageFilePoint(root, want, checks)
		requireOK(t, err)
	}
}
