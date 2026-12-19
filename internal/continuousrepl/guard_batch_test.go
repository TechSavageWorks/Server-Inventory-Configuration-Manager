package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"testing"
)

type countedGuardFile struct {
	journalFile
	count int
	size  int
}

func (f *countedGuardFile) ReadAt(p []byte, off int64) (int, error) {
	f.count++
	if len(p) > f.size {
		f.size = len(p)
	}
	return f.journalFile.ReadAt(p, off)
}

// Check the complete known prefix, the first and last records in each
// worker range and a valid continuation beyond a retained minimum. The
// archive reader still requires an exact point.
func TestGuardReplayBatches(t *testing.T) {
	const n = 2*guardBatchEntries + 7
	pub, key, e := ed25519.GenerateKey(nil)
	requireOK(t, e)
	buf := make([]byte, 0, n*guardEntry)
	points := make([]GuardPoint, n+1)
	for i := 1; i <= n; i++ {
		var state [32]byte
		binary.BigEndian.PutUint64(state[:], uint64(i))
		b := signedGuardEntry(key, points[i-1], state)
		buf = append(buf, b[:]...)
		points[i] = GuardPoint{uint64(i), sha256.Sum256(b[:])}
	}
	for _, length := range []int{1, 31, 32, 33, 255, 256} {
		part := bytes.Clone(buf[:length*guardEntry])
		if !verifyGuardBatch(pub, part) {
			t.Fatal("refused signed group", length)
		}
		for k := 0; k <= 4; k++ {
			for _, pos := range []int{length*k/4 - 1, length * k / 4} {
				if pos < 0 || pos >= length {
					continue
				}
				offset := pos*guardEntry + guardBody
				part[offset] ^= 1
				if verifyGuardBatch(pub, part) {
					t.Fatal("missed signature", length, pos)
				}
				part[offset] ^= 1
			}
		}
	}
	if verifyGuardBatch(pub[:31], buf[:guardEntry]) {
		t.Fatal("accepted invalid key length")
	}
	for _, bad := range [][]byte{nil, buf[:guardEntry-1], buf[:guardEntry+1], buf} {
		if verifyGuardBatch(pub, bad) {
			t.Fatal("invalid length")
		}
	}
	dir := t.TempDir()
	path := guardPath(dir, 0)
	requireOK(t, os.WriteFile(path, buf, 0600))
	f, e := openExclusive(path, false)
	requireOK(t, e)
	counted := &countedGuardFile{journalFile: f}
	g := &GuardLog{store: &journal{file: counted}, key: key, history: sha256.New()}
	requireOK(t, g.replay(points[n]))
	requireOK(t, g.Close())
	if g.point != points[n] || counted.count != 4 || counted.size != guardEntry*guardBatchEntries {
		t.Fatal("unexpected read work", counted.count, counted.size)
	}
	ctx := context.Background()
	verify := func(p GuardPoint) error { return VerifyGuardArchive(ctx, os.DirFS(dir), pub, GuardCursor{Point: p}) }
	requireOK(t, verify(points[n]))
	for _, i := range []int{1, guardBatchEntries - 1, guardBatchEntries, guardBatchEntries + 1, n - 1} {
		g, e := OpenGuardLog(dir, key, points[i])
		requireOK(t, e)
		requireOK(t, g.Close())
		if g.point != points[n] {
			t.Fatal("lost suffix")
		}
		requireError(t, verify(points[i]), ErrWriterPin)
	}
	// Keep a correct chain of hashes through an invalid signature and
	// provide the matching final digest. Neither reader can accept it.
	broken := bytes.Clone(buf)
	broken[(guardBatchEntries-1)*guardEntry+guardBody] ^= 1
	bad := GuardPoint{guardBatchEntries, sha256.Sum256(broken[(guardBatchEntries-1)*guardEntry : guardBatchEntries*guardEntry])}
	for i := guardBatchEntries; i < n; i++ {
		raw := signedGuardEntry(key, bad, [32]byte{1})
		copy(broken[i*guardEntry:], raw[:])
		bad = GuardPoint{bad.Index + 1, sha256.Sum256(raw[:])}
	}
	for _, item := range []struct {
		data []byte
		end  GuardPoint
	}{{broken, bad}, {buf[:len(buf)-1], points[n]}, {append(bytes.Clone(buf), 0), points[n]}} {
		requireOK(t, os.WriteFile(path, item.data, 0600))
		if _, err := OpenGuardLog(dir, key, item.end); err == nil {
			t.Fatal("invalid signed prefix opened")
		}
		requireError(t, verify(item.end), ErrWriterPin)
	}
	requireOK(t, os.WriteFile(path, buf[:guardBatchEntries*guardEntry], 0600))
	_, err := OpenGuardLog(dir, key, points[n])
	requireError(t, err, ErrWriterPin)
}
