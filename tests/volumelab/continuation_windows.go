//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"

	cr "serverinventory/internal/continuousrepl"
)

// A fixed SQLite rehearsal. The only new transfers are 66 through 96.
// The restored source performs one additional transfer on its own copy.
// This evidence contains no SQL, database pages or instructions.
const (
	SwitchLast   = 96
	SwitchReturn = SwitchLast + 1
	switchRecord = 4 + 2*sha256.Size
	SwitchBytes  = (SwitchLast - LedgerNext) * switchRecord
)

type SwitchPoint struct {
	frozen, stopped [32]byte
	binding         [32]byte
}

// The bound SQLite digests are immutable outside this package.
func (p SwitchPoint) FrozenDigest() [32]byte  { return p.frozen }
func (p SwitchPoint) StoppedDigest() [32]byte { return p.stopped }

// A digest here is a local comparison with the operator's independently
// recorded bytes. The operator must fence the other VM separately.
func MatchSwitchPoint(epoch, pin string, raw, log []byte) (SwitchPoint, error) {
	id := sha256.Sum256(raw)
	if hex.EncodeToString(id[:]) != pin {
		return SwitchPoint{}, cr.ErrReconcile
	}
	s, err := DecodePointSeal(epoch, raw)
	if err != nil || s.Seed.Stream.Volume != "ntfs-hold" || s.Crash == nil || s.Trim == nil {
		return SwitchPoint{}, cr.ErrReconcile
	}
	sum := sha256.Sum256(log)
	if s.LedgerLog != hex.EncodeToString(sum[:]) {
		return SwitchPoint{}, cr.ErrReconcile
	}
	h, err := DecodeLedgerLog(epoch, log, LedgerNext)
	if err != nil || h[len(h)-2].Digest != s.File || h[len(h)-1].Digest == s.File {
		return SwitchPoint{}, cr.ErrReconcile
	}
	head := append([]byte("SIMM909/sqlite/return/1/"), id[:]...)
	return SwitchPoint{frozen: s.File, stopped: h[len(h)-1].Digest, binding: sha256.Sum256(head)}, nil
}

func switchChain(previous [32]byte, record []byte) [32]byte {
	var b [32 + 4 + 32]byte
	copy(b[:], previous[:])
	copy(b[32:], record)
	return sha256.Sum256(b[:])
}

// Require a complete prefix of this one fixed sequence. No partial
// prefix may authorize another writable database.
func (p SwitchPoint) read(data []byte, through int) ([][32]byte, [32]byte, error) {
	var zero [32]byte
	if p.binding == zero || p.frozen == zero || p.stopped == zero || p.frozen == p.stopped ||
		through < LedgerNext || through > SwitchLast || len(data) != (through-LedgerNext)*switchRecord {
		return nil, zero, cr.ErrReconcile
	}
	last := p.binding
	seen := map[[32]byte]bool{p.frozen: true, p.stopped: true, zero: true}
	var digests [][32]byte
	for seq := LedgerNext + 1; seq <= through; seq++ {
		row := data[:switchRecord]
		var digest [32]byte
		copy(digest[:], row[4:36])
		last = switchChain(last, row[:36])
		if binary.BigEndian.Uint32(row) != uint32(seq) || seen[digest] || !bytes.Equal(last[:], row[36:]) {
			return nil, zero, cr.ErrReconcile
		}
		seen[digest] = true
		digests = append(digests, digest)
		data = data[switchRecord:]
	}
	return digests, last, nil
}

func (p SwitchPoint) Extend(prefix []byte, seq int, image []byte) ([]byte, error) {
	if seq <= LedgerNext || seq > SwitchLast || len(image) != LedgerSize {
		return nil, cr.ErrReconcile
	}
	_, prev, err := p.read(prefix, seq-1)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(image)
	row := binary.BigEndian.AppendUint32(nil, uint32(seq))
	row = append(row, sum[:]...)
	next := switchChain(prev, row)
	all := append(bytes.Clone(prefix), row...)
	all = append(all, next[:]...)
	if _, _, err = p.read(all, seq); err != nil {
		return nil, err
	}
	return all, nil
}

func (p SwitchPoint) Verify(data []byte, pin string) ([][32]byte, error) {
	if len(data) != SwitchBytes {
		return nil, cr.ErrReconcile
	}
	hash := sha256.Sum256(data)
	if hex.EncodeToString(hash[:]) != pin {
		return nil, cr.ErrReconcile
	}
	out, _, err := p.read(data, SwitchLast)
	return out, err
}
