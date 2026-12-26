package continuousrepl

import (
	"bytes"
	"fmt"
	"os"
	"testing"
)

// Simulate a smaller memory budget using a real, three-file signed
// history. Check a disagreement inside either region independently.
func TestRoleArchivePrefix(t *testing.T) {
	r := newRegister(t)
	h := RoleHistory{Intervals: 1}
	x := rollingPair(t, r, h)
	for i := uint64(1); i <= 3; i++ {
		x.flip(t)
		requireOK(t, x.control.Close())
		requireOK(t, h.Roll(x.config, *r, x.grant, x.sites, rolePoint(t, r, i*3)))
		x.reopen(t)
	}
	requireOK(t, x.control.Close())
	original := os.DirFS(r.LogDir)
	for _, k := range []uint64{1, 2} {
		prefix := roleSegment{width: 3, number: k}
		s := roleSegment{width: 3, number: 3, dir: duplicateRoleFiles(t, r.LogDir), sealed: make([]byte, prefix.imageSize())}
		requireOK(t, s.archives(true))
		_, err := s.replay(original, r.Pinned)
		requireOK(t, err)
		for i := uint64(0); i < s.number; i++ {
			name := guardPath(s.dir, i)
			b := guardContents(t, s.dir, i)
			b[len(b)-1] ^= 1
			requireOK(t, os.WriteFile(name, b, 0600))
			requireError(t, s.archives(false), ErrReconcile)
			requireOK(t, s.archives(true))
			requireOK(t, s.archives(false))
			_, err = s.replay(original, r.Pinned)
			requireError(t, err, ErrReconcile)
			b[len(b)-1] ^= 1
			requireOK(t, os.WriteFile(name, b, 0600))
			requireError(t, s.archives(false), ErrReconcile)
			requireOK(t, s.archives(true))
			_, err = s.replay(original, r.Pinned)
			requireOK(t, err)
		}
	}
}

// Compare only the repeated byte checks. Both modes read every file
// and probe its end. The full handoff test also verifies signatures,
// participant decisions and actual application contents.
func BenchmarkRoleArchiveChecks(b *testing.B) {
	s := roleSegment{dir: b.TempDir(), number: 3, width: maxGuardEntries - 1}
	var total int64
	for i := uint64(0); i < s.number; i++ {
		size := roleArchiveSize(i, s.width)
		total += size
		data := bytes.Repeat([]byte{byte(i + 1)}, int(size))
		if e := os.WriteFile(guardPath(s.dir, i), data, 0600); e != nil {
			b.Fatal(e)
		}
	}
	for i, mode := range []string{"stream", "prefix", "prefix", "stream", "prefix", "stream", "stream", "prefix"} {
		b.Run(fmt.Sprintf("%d/%s", i, mode), func(b *testing.B) {
			v := s
			if mode == "prefix" {
				v.retainPrefix()
			}
			if e := v.archives(true); e != nil {
				b.Fatal(e)
			}
			if e := v.archives(false); e != nil {
				b.Fatal(e)
			}
			if (len(v.sealed) > 0) != (mode == "prefix") || cap(v.sealed) > roleArchiveLimit {
				b.Fatal("wrong budget")
			}
			b.SetBytes(total)
			b.ReportAllocs()
			b.ResetTimer()
			for j := 0; j < b.N; j++ {
				if e := v.archives(false); e != nil {
					b.Fatal(e)
				}
			}
		})
	}
}

// Exercise the automatic split with four full-size files. The budget
// holds two. Both the retained bytes and the streamed suffix must be
// available and unchanged on each use, including the final seal byte.
func TestRoleArchiveSplit(t *testing.T) {
	s := roleSegment{dir: t.TempDir(), number: 4, width: maxGuardEntries - 1}
	s.retainPrefix()
	want := roleArchiveSize(0, s.width) + roleArchiveSize(1, s.width)
	if int64(len(s.sealed)) != want || int64(cap(s.sealed)) != want || want > roleArchiveLimit {
		t.Fatal("archive budget", len(s.sealed), cap(s.sealed))
	}
	for i := uint64(0); i < s.number; i++ {
		data := bytes.Repeat([]byte{byte(i + 1)}, int(roleArchiveSize(i, s.width)))
		requireOK(t, os.WriteFile(guardPath(s.dir, i), data, 0600))
	}
	requireOK(t, s.archives(true))
	requireOK(t, s.archives(false))
	for i := uint64(0); i < s.number; i++ {
		name := guardPath(s.dir, i)
		saved := name + ".saved"
		requireOK(t, os.Rename(name, saved))
		if e := s.archives(false); !os.IsNotExist(e) {
			t.Fatal("missing archived file", i, e)
		}
		requireOK(t, os.Rename(saved, name))
		change := func(v byte) {
			f, e := os.OpenFile(name, os.O_WRONLY, 0)
			requireOK(t, e)
			e = writeAt(f, []byte{v}, roleArchiveSize(i, s.width)-1)
			requireOK(t, f.Close())
			requireOK(t, e)
		}
		change(0)
		requireError(t, s.archives(false), ErrReconcile)
		change(byte(i + 1))
		requireOK(t, s.archives(false))
	}
}
