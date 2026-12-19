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

	"golang.org/x/sys/windows"

	cr "serverinventory/internal/continuousrepl"
)

// These files are the only input to the independent reconstruction.
// Neither file names nor destinations come from a network request.
// The host supplies an independently measured length and digest for
// each one. A transport receipt is never a replacement seed receipt.
var rebuildFiles = [...]string{"reseed.seal", "dirty.bin", "pages.bin", "frozen.gz"}

const (
	rebuildHeader     = 16 + len(rebuildFiles)*(4+sha256.Size)
	rebuildChunk      = 16 << 10
	rebuildLimit      = 8 << 20 // FixtureImage bound, including the header
	RebuildQueueBytes = 9 << 20
)

type RebuildTransfer struct {
	header  [rebuildHeader]byte
	origin  string
	stream  cr.Stream
	size    int
	lengths [len(rebuildFiles)]int
	hashes  [len(rebuildFiles)][sha256.Size]byte
}

// The first 16 bytes identify the abandoned capture. Use a separate
// epoch for transport and include the entire pin in the seed identity.
func PlanRebuildTransfer(epoch, pin string) (*RebuildTransfer, error) {
	if len(epoch) != 32 || len(pin) != 2*rebuildHeader {
		return nil, cr.ErrReconcile
	}
	id, err := hex.DecodeString(epoch)
	if err != nil || hex.EncodeToString(id) != epoch || bytes.Equal(id, make([]byte, 16)) {
		return nil, cr.ErrReconcile
	}
	p := &RebuildTransfer{origin: pin[:32], size: rebuildHeader}
	if _, err = hex.Decode(p.header[:], []byte(pin)); err != nil || hex.EncodeToString(p.header[:]) != pin ||
		p.origin == epoch || bytes.Equal(p.header[:16], make([]byte, 16)) {
		return nil, cr.ErrReconcile
	}
	rest := p.header[16:]
	for i := range rebuildFiles {
		n := int(binary.BigEndian.Uint32(rest))
		copy(p.hashes[i][:], rest[4:4+sha256.Size])
		rest = rest[4+sha256.Size:]
		if n <= 0 || n > rebuildLimit-p.size || p.hashes[i] == ([32]byte{}) {
			return nil, cr.ErrReconcile
		}
		p.lengths[i] = n
		p.size += n
	}
	// The reconnect must reissue the first receipt before the final
	// delivery. A single-record transfer cannot exercise that sequence.
	if p.Count() < 2 || p.lengths[0] <= sha256.Size || p.lengths[0] > 4096 || p.lengths[1] != 8+mapBytes || p.lengths[2]%pageBytes != 0 {
		return nil, cr.ErrReconcile
	}
	seed, err := cr.MeasureSeed(0, bytes.NewReader(p.Seed()))
	if err != nil {
		return nil, err
	}
	p.stream = cr.Stream{Job: "volume-lab", Volume: "ntfs-rebuild-files", Epoch: epoch, Seed: seed}
	return p, nil
}

func (p *RebuildTransfer) Seed() []byte {
	image := make([]byte, p.size)
	copy(image, p.header[:])
	return image
}

func (p *RebuildTransfer) Stream() cr.Stream { return p.stream }
func (p *RebuildTransfer) Count() uint64 {
	return uint64((p.size - rebuildHeader + rebuildChunk - 1) / rebuildChunk)
}

func (p *RebuildTransfer) validate(image []byte) error {
	if len(image) != p.size || !bytes.Equal(image[:rebuildHeader], p.header[:]) {
		return cr.ErrReconcile
	}
	var parts [len(rebuildFiles)][]byte
	at := rebuildHeader
	for i, n := range p.lengths {
		parts[i] = image[at : at+n]
		if sha256.Sum256(parts[i]) != p.hashes[i] {
			return cr.ErrReconcile
		}
		at += n
	}
	m, err := readReplacement(p.origin, parts[0], parts[1], parts[2])
	if err != nil || m.Next.Epoch == p.stream.Epoch {
		return cr.ErrReconcile
	}
	return nil
}

func readFixedFile(dir, name string, b []byte) error {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || name != filepath.Base(name) || len(b) == 0 {
		return cr.ErrReconcile
	}
	path := filepath.Join(dir, name)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != int64(len(b)) {
		return cr.ErrReconcile
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	current, statErr := f.Stat()
	_, readErr := io.ReadFull(f, b)
	var more [1]byte
	count, endErr := f.Read(more[:])
	closeErr := f.Close()
	if statErr != nil || !os.SameFile(st, current) || readErr != nil || count != 0 || endErr != io.EOF || closeErr != nil {
		return cr.ErrReconcile
	}
	return nil
}

func (p *RebuildTransfer) read(dir string) ([]byte, error) {
	image := p.Seed()
	at := rebuildHeader
	for i, name := range rebuildFiles {
		n := p.lengths[i]
		if err := readFixedFile(dir, name, image[at:at+n]); err != nil {
			return nil, err
		}
		at += n
	}
	if err := p.validate(image); err != nil {
		return nil, err
	}
	return image, nil
}

// These two laboratory transports both write their fixed reference last.
// The caller validates content and publishes by a no-replacement rename.
func writeFixedFiles(dir string, names []string, lengths []int, data []byte, afterFile func(int)) error {
	if len(names) == 0 || len(names) != len(lengths) {
		return cr.ErrReconcile
	}
	at := len(data)
	for i := len(names) - 1; i >= 0; i-- {
		n := lengths[i]
		if n <= 0 || n > at || names[i] != filepath.Base(names[i]) {
			return cr.ErrReconcile
		}
		f, err := os.OpenFile(filepath.Join(dir, names[i]), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(data[at-n : at])
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		at -= n
		if afterFile != nil {
			afterFile(len(names) - i)
		}
	}
	if at != 0 {
		return cr.ErrReconcile
	}
	return nil
}

func (p *RebuildTransfer) source() string {
	return filepath.Join("C:\\SIMM909Driver", "simm909-"+p.origin+"-ntfs")
}
func (p *RebuildTransfer) destination() string {
	return filepath.Join("C:\\SIMM909Driver", "simm909-"+p.origin+"-reseed-offline")
}

// Recompute the canonical chain on both guests. The receiver must
// reject a different sequence even when its final bytes happen to match.
func (p *RebuildTransfer) trace(image []byte, q *cr.BufferedSource) (cr.Position, error) {
	if err := p.validate(image); err != nil {
		return cr.Position{}, err
	}
	return traceTransfer(p.stream, rebuildHeader, image, p.Count(), q)
}

// Both endpoints recompute the same stream of bounded offset patches.
func traceTransfer(stream cr.Stream, header int, image []byte, count uint64, q *cr.BufferedSource) (cr.Position, error) {
	if header <= 0 || header >= len(image) || len(image) > rebuildLimit {
		return cr.Position{}, cr.ErrReconcile
	}
	pos := stream.Boundary()
	for at := header; at < len(image); {
		var patches [][]byte
		var sizes []int
		after := pos
		for at < len(image) && len(patches) < cr.MaxCaptureBatch {
			end := at + rebuildChunk
			if end > len(image) {
				end = len(image)
			}
			patch := make([]byte, 4+end-at)
			binary.BigEndian.PutUint32(patch, uint32(at))
			copy(patch[4:], image[at:end])
			var err error
			after, err = after.Advance(patch)
			if err != nil {
				return cr.Position{}, err
			}
			patches = append(patches, patch)
			sizes = append(sizes, len(patch))
			at = end
		}
		if q != nil {
			actual, err := q.CaptureBatch(pos, sizes, func(i int) ([]byte, error) { return patches[i], nil })
			if err != nil {
				return cr.Position{}, err
			}
			if actual != after {
				return cr.Position{}, cr.ErrReconcile
			}
		}
		pos = after
	}
	if pos.Cursor != count {
		return cr.Position{}, cr.ErrReconcile
	}
	return pos, nil
}

// Stage only on the disposable source. The old capture stays unsealed
// and the replacement's paused journals remain separate from delivery.
func (p *RebuildTransfer) Prepare(q *cr.BufferedSource) (cr.Position, error) {
	if err := CheckGuest("SIMM909-SRC"); err != nil {
		return cr.Position{}, err
	}
	if q == nil {
		return cr.Position{}, cr.ErrReconcile
	}
	for _, name := range []string{"image.seal", "seed.receipt"} {
		if _, err := os.Lstat(filepath.Join(p.source(), name)); !errors.Is(err, os.ErrNotExist) {
			return cr.Position{}, cr.ErrReconcile
		}
	}
	image, err := p.read(p.source())
	if err != nil {
		return cr.Position{}, err
	}
	return p.trace(image, q)
}

func (p *RebuildTransfer) checkTarget(t *cr.Target) ([]byte, cr.Position, error) {
	state, err := t.Progress()
	if err != nil || !state.Paused || state.PauseGeneration != 3 || state.Pending || state.Phase != cr.Streaming ||
		state.CapturedCursor != p.Count() || state.AppliedCursor != p.Count() {
		return nil, cr.Position{}, cr.ErrReconcile
	}
	image, tip, err := t.FixtureImage()
	if err != nil {
		return nil, cr.Position{}, err
	}
	if err = p.match(image, tip); err != nil {
		return nil, cr.Position{}, cr.ErrReconcile
	}
	return image, tip, nil
}

func (p *RebuildTransfer) match(image []byte, tip cr.Position) error {
	want, err := p.trace(image, nil)
	if err != nil || want != tip {
		return cr.ErrReconcile
	}
	return nil
}

// The public name is never a work directory. A process exit can leave
// an unreferenced sibling on the disposable disk. Retry from the paused
// journal in a new directory without trusting or deleting the sibling.
func (p *RebuildTransfer) Extract(t *cr.Target) (cr.Position, error) {
	return p.extract(t, p.destination(), nil)
}

func (p *RebuildTransfer) extract(t *cr.Target, final string, afterFile func(int)) (cr.Position, error) {
	if err := CheckGuest("SIMM909-DST"); err != nil {
		return cr.Position{}, err
	}
	if _, err := os.Lstat(final); !errors.Is(err, os.ErrNotExist) {
		return cr.Position{}, cr.ErrReconcile
	}
	image, tip, err := p.checkTarget(t)
	if err != nil {
		return cr.Position{}, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(final), ".rebuild-")
	if err != nil {
		return cr.Position{}, err
	}
	if err = writeFixedFiles(dir, rebuildFiles[:], p.lengths[:], image[rebuildHeader:], afterFile); err != nil {
		return cr.Position{}, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(rebuildFiles) {
		return cr.Position{}, cr.ErrReconcile
	}
	saved, err := p.read(dir)
	if err != nil || !bytes.Equal(saved, image) {
		return cr.Position{}, cr.ErrReconcile
	}
	from, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return cr.Position{}, err
	}
	to, err := windows.UTF16PtrFromString(final)
	if err != nil {
		return cr.Position{}, err
	}
	// Same parent, no copy fallback or replacement of a competing
	// result. Independent reconstruction must still verify every input.
	if err = windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return cr.Position{}, err
	}
	return tip, nil
}
