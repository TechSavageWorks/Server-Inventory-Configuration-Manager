//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// Verify a replacement separately from any publishable event stream.
func readReplacement(epoch string, marker, changed, pages []byte) (replacement, error) {
	if len(marker) <= sha256.Size || len(marker) > 4096 || len(changed) != 8+mapBytes ||
		le.Uint64(changed) == 0 || len(pages) == 0 || len(pages) > maxChanged {
		return replacement{}, cr.ErrReconcile
	}
	body := marker[sha256.Size:]
	sum := sha256.Sum256(body)
	var m replacement
	if !bytes.Equal(marker[:sha256.Size], sum[:]) || json.Unmarshal(body, &m) != nil ||
		m.Previous.Stream.Job != "volume-lab" || m.Previous.Stream.Volume != "ntfs-mixed" ||
		m.Previous.Stream.Epoch != epoch || m.Previous.Stream.Seed.Bytes != scratchBytes+8 ||
		m.Previous.Stream.Seed.Cursor != 0 || m.Previous.Cursor == 0 || m.Previous.Cursor > maxMixedRecords ||
		m.Previous.Digest == ([32]byte{}) || m.OldJournal == ([32]byte{}) ||
		m.Next.Job != "volume-lab" || m.Next.Volume != "ntfs-rebuilt" || m.Next.Epoch == epoch ||
		m.Next.Seed.Bytes != scratchBytes || m.Next.Seed.Cursor != 0 || m.Next.Seed.Digest == m.Original ||
		m.FileOffset < pageBytes || m.FileOffset%pageBytes != 0 || m.FileOffset > scratchBytes-fileSize ||
		sha256.Sum256(changed) != m.MapHash || sha256.Sum256(pages) != m.PagesHash {
		return replacement{}, cr.ErrReconcile
	}
	id, err := hex.DecodeString(m.Next.Epoch)
	if err != nil || len(id) != 16 || hex.EncodeToString(id) != m.Next.Epoch {
		return replacement{}, cr.ErrReconcile
	}
	count := 0
	for _, b := range changed[8:] {
		count += bits.OnesCount8(b)
	}
	if count*pageBytes != len(pages) {
		return replacement{}, cr.ErrReconcile
	}
	return m, nil
}

// A matching page count and checksums do not prove that a change map
// was complete. Simulate a missed page by preserving its original bytes.
// Give this copy its own expendable target journal, never the real one.
func rejectMissingPage(t *testing.T, m replacement, fresh *os.File, initial []byte) {
	t.Helper()
	const marker = 112 << 10
	pos := int64(m.FileOffset + marker)
	old := initial[marker : marker+pageBytes]
	if bytes.Equal(old, pattern(pageBytes, 347)) {
		t.Fatal("missing page would not change the image")
	}
	bad := io.MultiReader(io.NewSectionReader(fresh, 0, pos), bytes.NewReader(old),
		io.NewSectionReader(fresh, pos+pageBytes, scratchBytes-pos-pageBytes))
	dir := t.TempDir()
	dst, err := cr.CreateTarget(dir, m.Next, NTFSHistory)
	fail(t, err)
	defer dst.Close()
	if _, err = dst.InstallSeed(m.Next, bad); !errors.Is(err, cr.ErrReconcile) || !errors.Is(err, cr.ErrSeed) {
		t.Fatalf("incomplete map accepted or unexpected failure: %v", err)
	}
	p, err := dst.Progress()
	fail(t, err)
	if p.Phase != cr.ReconcileRequired || p.AppliedCursor != 0 || p.CapturedCursor != 0 || p.Pending {
		t.Fatal("incomplete baseline advanced the target")
	}
	if _, err = dst.SeedReceipt(); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("incomplete baseline could issue a receipt")
	}
	fail(t, dst.Close())
	reopened, err := cr.OpenTarget(dir, m.Next)
	fail(t, err)
	defer reopened.Close()
	p, err = reopened.Progress()
	fail(t, err)
	if p.Phase != cr.ReconcileRequired || p.AppliedCursor != 0 || p.CapturedCursor != 0 || p.Pending {
		t.Fatal("reopening cleared the incomplete baseline")
	}
	if _, err = reopened.SeedReceipt(); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("incomplete baseline could issue a receipt after reopen")
	}
	fail(t, reopened.Close())
	t.Log("omitting the final marker forced reconciliation with no receipt before or after reopen")
}

func TestRebuiltNTFS(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-reseed-offline")
	read := inputFiles(t, dir)
	marker := read("reseed.seal", 4096)
	changed := read("dirty.bin", 8+mapBytes)
	pages := read("pages.bin", maxChanged)
	m, err := readReplacement(epoch, marker, changed, pages)
	fail(t, err)
	for _, data := range [][]byte{marker, changed, changed[8:], pages} {
		data[0] ^= 1
		_, err := readReplacement(epoch, marker, changed, pages)
		data[0] ^= 1
		if !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("accepted changed recovery inputs")
		}
	}
	if _, err := readReplacement(m.Next.Epoch, marker, changed, pages); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("replacement accepted as original identity")
	}
	if _, err := readReplacement(epoch, marker, changed, pages[:len(pages)-1]); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted truncated pages")
	}
	if _, err := DecodeNTFSSeal(epoch, marker); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("a replacement was accepted as ordered history")
	}
	reused := m
	reused.Next.Epoch = epoch
	body, err := json.Marshal(reused)
	fail(t, err)
	sum := sha256.Sum256(body)
	if _, err := readReplacement(epoch, append(sum[:], body...), changed, pages); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("checksummed replacement reused the failed epoch")
	}
	input := bytes.NewReader(read("frozen.gz", 32<<20))
	z, err := gzip.NewReader(input)
	fail(t, err)
	defer z.Close()
	z.Multistream(false)
	f, err := os.CreateTemp(t.TempDir(), "reseed-*.bin")
	fail(t, err)
	defer f.Close()
	original := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, original), io.LimitReader(z, scratchBytes+1))
	fail(t, err)
	fail(t, z.Close())
	if n != scratchBytes || input.Len() != 0 || !bytes.Equal(original.Sum(nil), m.Original[:]) {
		t.Fatal("wrong original frozen partition")
	}
	_, _ = original.Write(make([]byte, 8))
	if !bytes.Equal(original.Sum(nil), m.Previous.Stream.Seed.Digest[:]) {
		t.Fatal("old journal seed disagrees with frozen partition")
	}
	data := make([]byte, fileSize)
	_, err = f.ReadAt(data, int64(m.FileOffset))
	fail(t, err)
	initial := pattern(fileSize, 911)
	copy(initial, epoch)
	if !bytes.Equal(data, initial) {
		t.Fatal("wrong original workload fixture")
	}
	// Independently enumerate set bits instead of reusing the source's
	// block scan. All output stays inside this ordinary temporary file.
	at := 0
	for i, b := range changed[8:] {
		for b != 0 {
			page := i*8 + bits.TrailingZeros8(b)
			_, err = f.WriteAt(pages[at:at+pageBytes], int64(page*pageBytes))
			fail(t, err)
			at += pageBytes
			b &= b - 1
		}
	}
	fail(t, f.Sync())
	fail(t, f.Close())
	fresh, err := os.Open(f.Name())
	fail(t, err)
	defer fresh.Close()
	seed, err := cr.MeasureSeed(0, fresh)
	fail(t, err)
	_, err = fresh.ReadAt(data, int64(m.FileOffset))
	fail(t, err)
	if at != len(pages) || seed != m.Next.Seed || !bytes.Equal(data, recoveryFile(epoch)) {
		t.Fatal("replacement diverged from locked source or independent file")
	}
	rejectMissingPage(t, m, fresh, initial)
	// The seed receipt binds the new epoch at zero. The failed
	// journal's identity cannot use that proof.
	dstDir := filepath.Join(dir, "replacement")
	fail(t, os.Mkdir(dstDir, 0700))
	dst, err := cr.CreateTarget(dstDir, m.Next, NTFSHistory)
	fail(t, err)
	defer dst.Close()
	receipt, err := dst.InstallSeed(m.Next, io.NewSectionReader(fresh, 0, scratchBytes))
	fail(t, err)
	raw, err := receipt.MarshalBinary()
	fail(t, err)
	_, err = m.Next.VerifySeedReply(raw)
	fail(t, err)
	if _, err = m.Previous.Stream.VerifySeedReply(raw); !errors.Is(err, cr.ErrSeed) {
		t.Fatal("replacement receipt accepted for the failed window")
	}
	fail(t, dst.SetPaused(m.Next, 1, true))
	fail(t, dst.Close())
	verifyPausedTarget(t, dstDir, m)
	saveNew(t, filepath.Join(dir, "seed.receipt"), raw)
	t.Logf("eight invalid inputs refused, %d changed pages, paused replacement verified at zero, old proof binding refused, SHA256=%x", at/pageBytes, seed.Digest)
}

// After restarting the driver-free guest, reopen the same files without
// installing another baseline, issuing a proof or advancing the cursor.
func TestPausedRebuiltTarget(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-reseed-offline")
	read := inputFiles(t, dir)
	m, err := readReplacement(epoch, read("reseed.seal", 4096), read("dirty.bin", 8+mapBytes), read("pages.bin", maxChanged))
	fail(t, err)
	raw := read("seed.receipt", 4096)
	_, err = m.Next.VerifySeedReply(raw)
	fail(t, err)
	if _, err := m.Previous.Stream.VerifySeedReply(raw); !errors.Is(err, cr.ErrSeed) {
		t.Fatal("stored receipt accepted for the failed window")
	}
	verifyPausedTarget(t, filepath.Join(dir, "replacement"), m)
	t.Logf("original target still paused at zero, SHA256=%x", m.Next.Seed.Digest)
}

func verifyPausedTarget(t *testing.T, dstDir string, m replacement) {
	t.Helper()
	reopened, err := cr.OpenTarget(dstDir, m.Next)
	fail(t, err)
	defer reopened.Close()
	p, err := reopened.Progress()
	fail(t, err)
	if !p.Paused || p.PauseGeneration != 1 || p.AppliedCursor != 0 || p.CapturedCursor != 0 || p.Pending || p.Phase != cr.Streaming {
		t.Fatal("wrong reopened replacement boundary")
	}
	if _, err = reopened.SeedReceipt(); !errors.Is(err, cr.ErrPaused) {
		t.Fatal("paused target issued another receipt")
	}
	fail(t, reopened.Close())
}

func TestPausedReseedReceipt(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-ntfs")
	read := inputFiles(t, dir)
	m, err := readReplacement(epoch, read("reseed.seal", 4096), read("dirty.bin", 8+mapBytes), read("pages.bin", maxChanged))
	fail(t, err)
	if _, err = os.Lstat(filepath.Join(dir, "image.seal")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old capture must not have a seal")
	}
	raw := read("seed.receipt", 4096)
	proof, err := m.Next.VerifySeedReply(raw)
	fail(t, err)
	if _, err = m.Previous.Stream.VerifySeedReply(raw); !errors.Is(err, cr.ErrSeed) {
		t.Fatal("new proof accepted by old window")
	}
	qdir := filepath.Join(dir, "replacement")
	q, err := cr.OpenBufferedSource(qdir, m.Next)
	fail(t, err)
	defer q.Close()
	if err = q.ConfirmSeed(proof); !errors.Is(err, cr.ErrPaused) {
		t.Fatal("receipt bypassed Pause")
	}
	p, err := q.Progress()
	fail(t, err)
	if !p.Paused || p.Phase != cr.Seeding || p.PauseGeneration != 1 || p.AppliedCursor != 0 {
		t.Fatal("paused source changed after confirmation attempt")
	}
	fail(t, q.Close())
	pausedPrefix(t, qdir, m.Next.Boundary())
	if abandonedJournal(t, dir, m.Previous) != m.OldJournal {
		t.Fatal("abandoned journal changed while confirming a replacement")
	}
	t.Logf("receipt matches fresh seed, rejected on old epoch and withheld while paused, old journal unchanged at %d", m.Previous.Cursor)
}
