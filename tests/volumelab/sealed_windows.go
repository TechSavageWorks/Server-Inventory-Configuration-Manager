//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	cr "serverinventory/internal/continuousrepl"
)

const (
	scratchBytes    = 224 << 20
	fileSize        = 128 << 10
	depth           = 256
	NTFSHistory     = 5 << 20
	maxMixedRecords = 2048
)

// NTFSSeal binds the quiet image, journal tip and verified locked result.
// Only the guest tests use full partition-sized fixtures.
type NTFSSeal struct {
	Mode            string
	Offset          int
	Tip             cr.Position
	Before, After   [32]byte
	ParallelFlushes bool
	Overlaps        uint32
}

// DecodeNTFSSeal verifies the privately staged identity. Its checksum
// detects corruption. The private handoff supplies peer authentication.
func DecodeNTFSSeal(epoch string, seal []byte) (NTFSSeal, error) {
	b, err := hex.DecodeString(epoch)
	if err != nil || len(b) != 16 || hex.EncodeToString(b) != epoch {
		return NTFSSeal{}, cr.ErrReconcile
	}
	if len(seal) <= sha256.Size || len(seal) > 4096 {
		return NTFSSeal{}, cr.ErrReconcile
	}
	body := seal[sha256.Size:]
	sum := sha256.Sum256(body)
	var s NTFSSeal
	if !bytes.Equal(seal[:sha256.Size], sum[:]) || json.Unmarshal(body, &s) != nil ||
		(s.Mode != "cached" && s.Mode != "mapped" && s.Mode != "overwrite" && s.Mode != "mixed") ||
		s.Offset < 4096 || s.Offset%4096 != 0 || s.Offset > scratchBytes-fileSize ||
		s.Tip.Stream.Job != "volume-lab" || s.Tip.Stream.Epoch != epoch || s.Tip.Stream.Volume != "ntfs-"+s.Mode ||
		s.Tip.Stream.Seed.Cursor != 0 || s.Tip.Stream.Seed.Bytes != scratchBytes+8 || s.Tip.Cursor == 0 ||
		(s.Mode == "mixed") != (s.Tip.Cursor > depth) || s.Tip.Cursor > maxMixedRecords ||
		(!s.ParallelFlushes && s.Overlaps != 0) || uint64(s.Overlaps) >= s.Tip.Cursor ||
		(s.ParallelFlushes && s.Mode != "mixed" && s.Overlaps == 0) ||
		s.Before == ([32]byte{}) || s.After == ([32]byte{}) || s.Tip.Digest == ([32]byte{}) {
		return NTFSSeal{}, cr.ErrReconcile
	}
	return s, nil
}
