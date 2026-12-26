package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"io"
	"math"
	"os"
	"testing"
)

// Count actual reads, including the extra byte across the observed end.
// Inject short reads separately from a genuine truncation.
type roleReadTrace struct {
	*bytes.Reader
	calls, trigger int
	end            int64
	limit          int
	fail           error
}

func (r *roleReadTrace) ReadAt(b []byte, off int64) (int, error) {
	r.calls++
	if off != r.end || len(b) > roleReadBlock+1 {
		return 0, io.ErrNoProgress
	}
	if r.calls == r.trigger {
		n, _ := r.Reader.ReadAt(b[:r.limit], off)
		return n, r.fail
	}
	n, err := r.Reader.ReadAt(b, off)
	r.end += int64(n)
	return n, err
}

func TestRoleImageReads(t *testing.T) {
	var m roleImage
	for _, n := range []int{1, guardEntry, roleReadBlock - 1, roleReadBlock, roleReadBlock + 1, 2 * roleReadBlock, roleActiveLimit} {
		want := bytes.Repeat([]byte{0x5d}, n)
		raw := bytes.Clone(want)
		for i := 0; i < 2; i++ {
			r := &roleReadTrace{Reader: bytes.NewReader(raw)}
			requireOK(t, m.match(r, want))
			if r.calls != (n+roleReadBlock-1)/roleReadBlock || r.end != int64(n) || cap(m.work) > roleReadBlock+1 {
				t.Fatal("incomplete reread", n, r)
			}
		}
		for _, pos := range []int{0, n / 2, n - 1} {
			raw[pos] ^= 1
			requireError(t, m.match(bytes.NewReader(raw), want), ErrReconcile)
			raw[pos] ^= 1
		}
		requireError(t, m.match(bytes.NewReader(raw[:n-1]), want), ErrReconcile)
		requireError(t, m.match(bytes.NewReader(append(raw, 0)), want), ErrReconcile)
	}
	want := make([]byte, 2*roleReadBlock+1)
	for _, cut := range []struct {
		call, n int
		err     error
	}{
		{1, 0, io.EOF}, {1, roleReadBlock - 1, nil}, {1, roleReadBlock, io.EOF},
		{2, roleReadBlock, io.ErrUnexpectedEOF}, {3, 1, nil}, {3, 0, io.EOF}, {3, 1, io.ErrClosedPipe},
	} {
		r := &roleReadTrace{Reader: bytes.NewReader(want), trigger: cut.call, limit: cut.n, fail: cut.err}
		requireError(t, m.match(r, want), ErrReconcile)
	}
}

func TestRoleImageBound(t *testing.T) {
	var m roleImage
	for i := 0; i < maxGuardEntries; i++ {
		requireOK(t, m.extend(make([]byte, guardEntry), roleActiveLimit))
		if len(m.active) != (i+1)*guardEntry || cap(m.active) > roleActiveLimit {
			t.Fatal("active size", i)
		}
	}
	requireError(t, m.extend([]byte{1}, roleActiveLimit), ErrBudget)
	if len(m.active) != roleActiveLimit || cap(m.active) > roleActiveLimit {
		t.Fatal("exceeded the active budget")
	}
	for _, w := range []uint64{3, 31, maxGuardEntries - 1} {
		s := roleSegment{width: w}
		first, rest := roleArchiveSize(0, w), roleArchiveSize(1, w)
		fit := 1 + uint64((roleArchiveLimit-first)/rest)
		for _, n := range []uint64{0, 1, fit, fit + 1, math.MaxUint64} {
			s.number = n
			size := s.imageSize()
			if n == 0 || n > fit {
				if size != 0 {
					t.Fatal("oversized archive retained", n)
				}
			} else if int64(size) != first+int64(n-1)*rest || size > roleArchiveLimit {
				t.Fatal("omitted file", n)
			}
		}
	}
}

// Exercise both sides of the actual budget, including a change far
// from either end. The fixture contains only input to the reread check.
// Opening a real owner also requires all the signatures and links.
func TestRoleImageArchiveBudget(t *testing.T) {
	s := roleSegment{dir: t.TempDir(), width: maxGuardEntries - 1}
	for n := uint64(0); n < 3; n++ {
		data := bytes.Repeat([]byte{byte(n + 1)}, int(roleArchiveSize(n, s.width)))
		requireOK(t, os.WriteFile(guardPath(s.dir, n), data, 0600))
	}
	for _, count := range []uint64{2, 3} {
		v := roleSegment{dir: s.dir, width: s.width, number: count}
		requireOK(t, v.archives(true))
		if (v.sealed == nil) != (count == 3) {
			t.Fatal("wrong budget path")
		}
		requireOK(t, v.archives(false))
		for i := uint64(0); i < count; i++ {
			name := guardPath(v.dir, i)
			put := func(value byte) {
				f, err := os.OpenFile(name, os.O_WRONLY, 0)
				requireOK(t, err)
				err = writeAt(f, []byte{value}, roleArchiveSize(i, s.width)/2)
				requireOK(t, f.Close())
				requireOK(t, err)
			}
			put(0)
			requireError(t, v.archives(false), ErrReconcile)
			put(byte(i + 1))
			requireOK(t, v.archives(false))
		}
	}
}

// A late byte change after a successful transition retires the handle.
// Restoring the old bytes is insufficient until the signed files have
// been opened again against a fresh external decision.
func TestRoleImageReopen(t *testing.T) {
	r := newRegister(t)
	x := rollingPair(t, r, RoleHistory{Intervals: 1})
	x.flip(t)
	prior := rolePoint(t, r, 3)
	requireOK(t, x.control.Close())
	requireOK(t, x.history.Roll(x.config, *r, x.grant, x.sites, prior))
	x.reopen(t)
	v := x.control.roles
	requireOK(t, x.control.Check(x.grant, x.sites))
	if len(v.segment.sealed) == 0 || len(v.log.role.active) != 2*guardEntry {
		t.Fatal("missing role data")
	}
	name := guardPath(r.LogDir, 0)
	saved := guardContents(t, r.LogDir, 0)
	changed := bytes.Clone(saved)
	changed[guardEntry+40] ^= 1
	requireOK(t, os.WriteFile(name, changed, 0600))
	calls := 0
	requireError(t, captureCopy(x, x.change(t), &calls), ErrWriterPin)
	requireOK(t, os.WriteFile(name, saved, 0600))
	requireError(t, x.control.Check(x.grant, x.sites), ErrReconcile)
	if calls != 0 || x.grants != 0 {
		t.Fatal("released writer during uncertainty")
	}
	x.reopen(t)
	if v.log.role != nil || v.segment.sealed != nil || v.segment.image.work != nil || v.segment.image.active != nil {
		t.Fatal("retained closed image")
	}
	requireOK(t, x.control.Check(x.grant, x.sites))
	x.write(t)
	if x.grants != 1 {
		t.Fatal("expected one verified writer")
	}
}

// Simulate an inconsistent read of an interior record through the
// locked handle. No file or remote decision is changed by this reader.
type roleImageRead struct {
	journalFile
	off int64
}

func (f roleImageRead) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.journalFile.ReadAt(p, off)
	if pos := f.off - off; pos >= 0 && pos < int64(n) {
		p[pos] ^= 1
	}
	return n, err
}

func TestRoleImageActivePrefix(t *testing.T) {
	r := newRegister(t)
	x := rollingPair(t, r, RoleHistory{})
	x.flip(t)
	previous := rolePoint(t, r, 3)
	g := x.control.roles.log
	if len(g.role.active) != 3*guardEntry {
		t.Fatal("missing signed append")
	}
	raw := g.store.file
	g.store.file = roleImageRead{raw, guardEntry + 50}
	calls := 0
	requireError(t, captureCopy(x, x.change(t), &calls), ErrReconcile)
	g.store.file = raw
	requireError(t, x.control.Check(x.grant, x.sites), ErrWriterPin)
	if calls != 0 || x.grants != 0 || rolePoint(t, r, 3) != previous {
		t.Fatal("advanced without a verified prefix")
	}
	x.reopen(t)
	requireOK(t, x.control.Check(x.grant, x.sites))
}

// A first and last read can agree with each other while a middle
// read sees a different, valid signed history. The signature
// reader must also agree with the retained image in both budget paths.
func TestRoleImageReplay(t *testing.T) {
	r := newRegister(t)
	x := rollingPair(t, r, RoleHistory{Intervals: 1})
	x.flip(t)
	requireOK(t, x.control.Close())
	requireOK(t, x.history.Roll(x.config, *r, x.grant, x.sites, rolePoint(t, r, 3)))
	files := os.DirFS(r.LogDir)
	s := roleSegment{dir: r.LogDir, number: 1, width: 3}
	requireOK(t, s.archives(true))
	_, err := s.replay(files, r.Pinned)
	requireOK(t, err)
	s.dir = duplicateRoleFiles(t, r.LogDir)
	data := guardContents(t, s.dir, 0)
	data[guardEntry+40] ^= 1
	requireOK(t, os.WriteFile(guardPath(s.dir, 0), data, 0600))
	requireOK(t, s.archives(true))
	for _, stream := range []bool{false, true} {
		if stream {
			s.sealed = nil
			s.archived = sha256.Sum256(data)
		}
		requireOK(t, s.archives(false))
		_, err = s.replay(files, r.Pinned)
		requireError(t, err, ErrReconcile)
		requireOK(t, s.archives(false))
	}
}
