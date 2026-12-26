//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"compress/gzip"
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

// The supervisor provides only an independent reference for the paused
// pair. All file contents must arrive in the private journal. No peer
// supplies names, paths, offsets, SQL, or a destination volume.
var initialFiles = [...]string{"joint.proof", "debit.gz", "credit.gz", "commits.bin"}

const initialHeader = 16 + len(initialFiles)*(4+sha256.Size)
const JointHistorySize = JointFinal * 2 * sha256.Size

// Every row contains the writer's two digests at one committed transfer.
// The original seals pin the entire table, including the pre-seed history.
func (p JointProof) CheckHistory(raw []byte) error {
	sum := sha256.Sum256(raw)
	if len(raw) != JointHistorySize {
		return cr.ErrReconcile
	}
	seen := make(map[[sha256.Size]byte]bool)
	for leg, m := range p.Members {
		if m.LedgerLog != hex.EncodeToString(sum[:]) {
			return cr.ErrReconcile
		}
		for n := 1; n <= JointFinal; n++ {
			h := jointDigest(raw, leg, n)
			if h == ([32]byte{}) || seen[h] || n == JointSeed && h != p.Initial[leg] ||
				n == JointFinal && h != m.File || n == JointLastCommit && m.Crash != nil && h != m.Crash.Committed {
				return cr.ErrReconcile
			}
			seen[h] = true
		}
	}
	return nil
}

func jointDigest(raw []byte, leg, n int) [sha256.Size]byte {
	var h [sha256.Size]byte
	copy(h[:], raw[((n-1)*2+leg)*sha256.Size:])
	return h
}

// Direct transfer always requires the hash history. Losing a file cannot
// silently select the earlier three-file PowerShell Direct procedure.
func (p JointProof) CheckStage(dir string) error {
	switch os.Getenv("SIMM_JOINT_INPUTS") {
	case "":
		return p.checkStage(dir, false)
	case "staged":
		return p.checkStage(dir, true)
	default:
		return cr.ErrReconcile
	}
}

func (p JointProof) checkStage(dir string, staged bool) error {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return cr.ErrReconcile
	}
	names := []string{"commits.bin", "credit.gz", "debit.gz", "joint.proof"}
	if staged {
		names = names[1:]
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != len(names) {
		return cr.ErrReconcile
	}
	for i, entry := range files {
		if entry.Name() != names[i] || !entry.Type().IsRegular() {
			return cr.ErrReconcile
		}
		st, err := entry.Info()
		if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 32<<20 {
			return cr.ErrReconcile
		}
	}
	want, err := pointBlob(p)
	if err != nil || len(want) > JointProofLimit {
		return cr.ErrReconcile
	}
	blob := make([]byte, len(want))
	if readFixedFile(dir, "joint.proof", blob) != nil || !bytes.Equal(blob, want) {
		return cr.ErrReconcile
	}
	if staged {
		return nil
	}
	history := make([]byte, JointHistorySize)
	if err := readFixedFile(dir, "commits.bin", history); err != nil {
		return cr.ErrReconcile
	}
	return p.CheckHistory(history)
}

type JointTransfer struct {
	header  [initialHeader]byte
	origin  string
	size    int
	stream  cr.Stream
	lengths [len(initialFiles)]int
	hashes  [len(initialFiles)][sha256.Size]byte
}

// A transport epoch is never an application epoch. Refuse an incomplete
// set and bound the whole representation by the ordinary fixture limit.
func PlanJointTransfer(epoch, reference string) (*JointTransfer, error) {
	if len(epoch) != 32 || len(reference) != 2*initialHeader {
		return nil, cr.ErrReconcile
	}
	id, err := hex.DecodeString(epoch)
	if err != nil || hex.EncodeToString(id) != epoch || bytes.Equal(id, make([]byte, 16)) {
		return nil, cr.ErrReconcile
	}
	p := &JointTransfer{origin: reference[:32], size: initialHeader}
	if _, err = hex.Decode(p.header[:], []byte(reference)); err != nil || hex.EncodeToString(p.header[:]) != reference ||
		p.origin == epoch || bytes.Equal(p.header[:16], make([]byte, 16)) {
		return nil, cr.ErrReconcile
	}
	fields := p.header[16:]
	for i := range initialFiles {
		n := int(binary.BigEndian.Uint32(fields))
		copy(p.hashes[i][:], fields[4:4+sha256.Size])
		fields = fields[4+sha256.Size:]
		if n <= sha256.Size || n > rebuildLimit-p.size || p.hashes[i] == ([32]byte{}) {
			return nil, cr.ErrReconcile
		}
		p.lengths[i] = n
		p.size += n
	}
	if p.Count() < 2 || p.lengths[0] > JointProofLimit || p.lengths[3] != JointHistorySize || p.hashes[1] == p.hashes[2] {
		return nil, cr.ErrReconcile
	}
	seed, err := cr.MeasureSeed(0, bytes.NewReader(p.Seed()))
	if err != nil {
		return nil, err
	}
	p.stream = cr.Stream{Job: "volume-lab", Volume: "joint-seed-files", Epoch: epoch, Seed: seed}
	return p, nil
}

func (p *JointTransfer) Seed() []byte {
	b := make([]byte, p.size)
	copy(b, p.header[:])
	return b
}
func (p *JointTransfer) Stream() cr.Stream { return p.stream }
func (p *JointTransfer) Count() uint64 {
	return uint64((p.size - initialHeader + rebuildChunk - 1) / rebuildChunk)
}

// A valid compressed file must be exactly one complete member, expand to
// one partition, and reproduce both the physical and logical seed hashes.
func jointBaseline(encoded []byte, seed PointSeed) error {
	src := bytes.NewReader(encoded)
	z, err := gzip.NewReader(src)
	if err != nil {
		return cr.ErrReconcile
	}
	z.Multistream(false)
	disk := sha256.New()
	body := io.TeeReader(io.LimitReader(z, scratchBytes+1), disk)
	got, err := cr.MeasureSeed(0, io.MultiReader(body, bytes.NewReader(make([]byte, 8))))
	closed := z.Close()
	if err != nil || closed != nil || src.Len() != 0 || got != seed.Stream.Seed ||
		got.Bytes != scratchBytes+8 || !bytes.Equal(disk.Sum(nil), seed.Before[:]) {
		return cr.ErrReconcile
	}
	return nil
}

func (p *JointTransfer) source() string {
	return filepath.Join("C:\\SIMM909Driver", "simm909-"+p.origin+"-joint")
}
func (p *JointTransfer) destination() string { return p.source() + "-seed" }

func (p *JointTransfer) validate(image []byte) (JointProof, error) {
	if len(image) != p.size || !bytes.Equal(image[:initialHeader], p.header[:]) {
		return JointProof{}, cr.ErrReconcile
	}
	var parts [len(initialFiles)][]byte
	pos := initialHeader
	for i, n := range p.lengths {
		parts[i] = image[pos : pos+n]
		if sha256.Sum256(parts[i]) != p.hashes[i] {
			return JointProof{}, cr.ErrReconcile
		}
		pos += n
	}
	proof, err := DecodeJointProof(p.origin, parts[0])
	if err != nil || proof.CheckHistory(parts[3]) != nil {
		return JointProof{}, cr.ErrReconcile
	}
	for i, m := range proof.Members {
		if jointBaseline(parts[i+1], m.Seed) != nil {
			return JointProof{}, cr.ErrReconcile
		}
	}
	return proof, nil
}

// Source files and destination names are distinct fixed layouts.
func (p *JointTransfer) read(dir string, source bool) ([]byte, error) {
	if !source {
		names, err := os.ReadDir(dir)
		if err != nil || len(names) != len(initialFiles) {
			return nil, cr.ErrReconcile
		}
	}
	image := p.Seed()
	at := initialHeader
	for i, n := range p.lengths {
		base, name := dir, initialFiles[i]
		if source && (i == 1 || i == 2) {
			base = filepath.Join(dir, [2]string{"debit", "credit"}[i-1])
			name = "frozen.gz"
		}
		if err := readFixedFile(base, name, image[at:at+n]); err != nil {
			return nil, err
		}
		at += n
	}
	return image, nil
}

func (p *JointTransfer) Prepare(q *cr.BufferedSource) (cr.Position, error) {
	if err := CheckGuest("SIMM909-SRC"); err != nil {
		return cr.Position{}, err
	}
	if q == nil {
		return cr.Position{}, cr.ErrReconcile
	}
	root := p.source()
	image, err := p.read(root, true)
	if err != nil {
		return cr.Position{}, err
	}
	proof, err := p.validate(image)
	if err != nil || proof.CheckInputs(root, 0) != nil {
		return cr.Position{}, cr.ErrReconcile
	}
	return traceTransfer(p.stream, initialHeader, image, p.Count(), q)
}

func (p *JointTransfer) ConfirmSource(q *cr.BufferedSource) error {
	if err := CheckGuest("SIMM909-SRC"); err != nil {
		return err
	}
	root := p.source()
	image, err := p.read(root, true)
	if err != nil {
		return err
	}
	proof, err := p.validate(image)
	if err != nil || proof.CheckInputs(root, 0) != nil {
		return cr.ErrReconcile
	}
	tip, err := traceTransfer(p.stream, initialHeader, image, p.Count(), nil)
	if err != nil || q == nil {
		return cr.ErrReconcile
	}
	return q.CheckFrozenSource(tip, 3)
}

func (p *JointTransfer) checkTarget(t *cr.Target) ([]byte, cr.Position, error) {
	if t == nil {
		return nil, cr.Position{}, cr.ErrReconcile
	}
	image, tip, err := t.FixtureImage()
	if err != nil || t.CheckFrozenTarget(tip, 3) != nil {
		return nil, cr.Position{}, cr.ErrReconcile
	}
	if _, err = p.validate(image); err != nil {
		return nil, cr.Position{}, err
	}
	want, err := traceTransfer(p.stream, initialHeader, image, p.Count(), nil)
	if err != nil || want != tip {
		return nil, cr.Position{}, cr.ErrReconcile
	}
	return image, tip, nil
}

// Publish a single directory on the receiver. Never replace a directory,
// import partially copied files, or write an application receipt.
func (p *JointTransfer) Extract(t *cr.Target) (cr.Position, error) {
	if err := CheckGuest("SIMM909-DST"); err != nil {
		return cr.Position{}, err
	}
	image, tip, err := p.checkTarget(t)
	if err != nil {
		return cr.Position{}, err
	}
	final := p.destination()
	if _, err = os.Lstat(final); !errors.Is(err, os.ErrNotExist) {
		return cr.Position{}, cr.ErrReconcile
	}
	dir, err := os.MkdirTemp(filepath.Dir(final), ".joint-seed-")
	if err != nil {
		return cr.Position{}, err
	}
	if err = writeFixedFiles(dir, initialFiles[:], p.lengths[:], image[initialHeader:], nil); err != nil {
		return cr.Position{}, err
	}
	match := func(folder string) error {
		seen, err := p.read(folder, false)
		if err != nil || !bytes.Equal(seen, image) {
			return cr.ErrReconcile
		}
		return t.CheckFrozenTarget(tip, 3)
	}
	if err = match(dir); err != nil {
		return cr.Position{}, err
	}
	from, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return cr.Position{}, err
	}
	to, err := windows.UTF16PtrFromString(final)
	if err != nil {
		return cr.Position{}, err
	}
	if err = windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return cr.Position{}, err
	}
	return tip, match(final)
}

func (p *JointTransfer) ConfirmDestination(t *cr.Target) error {
	if err := CheckGuest("SIMM909-DST"); err != nil {
		return err
	}
	image, tip, err := p.checkTarget(t)
	if err != nil {
		return err
	}
	saved, err := p.read(p.destination(), false)
	if err != nil || !bytes.Equal(saved, image) {
		return cr.ErrReconcile
	}
	return t.CheckFrozenTarget(tip, 3)
}
