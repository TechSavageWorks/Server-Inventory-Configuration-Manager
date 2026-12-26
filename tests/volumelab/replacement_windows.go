//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math/bits"

	cr "serverinventory/internal/continuousrepl"
)

const (
	pageBytes  = 4096
	mapBytes   = scratchBytes / pageBytes / 8
	maxChanged = 16 << 20
)

// No ordered event after a gap can be inferred from these pages. A
// replacement is a new stream at cursor zero, independently verified
// against a full read under the source lock.
type replacement struct {
	Previous                     cr.Position
	Next                         cr.Stream
	FileOffset                   int
	Original, MapHash, PagesHash [32]byte
	OldJournal                   [32]byte
}

// Verify a replacement separately from any publishable event stream.
func readReplacement(epoch string, marker, changed, pages []byte) (replacement, error) {
	if len(marker) <= sha256.Size || len(marker) > 4096 || len(changed) != 8+mapBytes ||
		binary.LittleEndian.Uint64(changed) == 0 || len(pages) == 0 || len(pages) > maxChanged {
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
