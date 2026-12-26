//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"

	cr "serverinventory/internal/continuousrepl"
)

// JointProof is supplied only after an independent, local comparison
// against both held SQLite snapshots. Digests are evidence, not peer
// authentication. This lab proof cannot be used as an activation token.
type JointProof struct {
	Members [2]PointSeal
	Initial [2][32]byte
	Images  [2][32]byte
	// Optional seed and final SHA-256 witnesses from the shadow pair.
	Applications string `json:",omitempty"`
}

func (p JointProof) Pair() cr.FrozenPair {
	var pair cr.FrozenPair
	for i, s := range p.Members {
		pair[i] = cr.FrozenFixture{Tip: s.Tip, ImageDigest: p.Images[i], PauseGeneration: 3}
	}
	return pair
}

func DecodeJointProof(epoch string, raw []byte) (JointProof, error) {
	var p JointProof
	if readBoundedBlob(raw, &p, JointProofLimit) != nil || p.Members[0].LedgerLog != p.Members[1].LedgerLog ||
		p.Members[0].Seed.jointCut() != p.Members[1].Seed.jointCut() ||
		p.Members[0].File == p.Members[1].File || p.Initial[0] == p.Initial[1] || p.Images[0] == p.Images[1] {
		return JointProof{}, cr.ErrReconcile
	}
	if p.Applications != "" {
		b, err := hex.DecodeString(p.Applications)
		if err != nil || len(b) != 64 || hex.EncodeToString(b) != p.Applications ||
			bytes.Equal(b[:32], b[32:]) || bytes.Equal(b[:32], make([]byte, 32)) || bytes.Equal(b[32:], make([]byte, 32)) {
			return JointProof{}, cr.ErrReconcile
		}
	}
	for i, s := range p.Members {
		b, err := pointBlob(s)
		if err != nil {
			return JointProof{}, err
		}
		if _, err = decodePointFor(epoch, b, true); err != nil || s.Tip.Stream.Volume != jointVolume(i, s.Seed.jointCut()) ||
			p.Initial[i] == ([32]byte{}) || p.Initial[i] == s.File || p.Images[i] == ([32]byte{}) {
			return JointProof{}, cr.ErrReconcile
		}
	}
	return p, nil
}

func jointVolume(i int, interrupted bool) string {
	prefix := "ntfs-"
	if interrupted {
		prefix += "cut-"
	}
	return prefix + [2]string{"debit", "credit"}[i]
}

func (p JointProof) CheckInputs(root string, leg int) error {
	dirs := [2]string{filepath.Join(root, "debit"), filepath.Join(root, "credit")}
	for i, dir := range dirs {
		want, err := pointBlob(p.Members[i])
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(filepath.Join(dir, "point.seal"))
		if err != nil || !bytes.Equal(raw, want) {
			return cr.ErrReconcile
		}
	}
	return checkPairInputs(p.Pair(), dirs, leg)
}

// These are exact paused receipts. A receiver still needs full journal
// reconstruction and the independent application checks for both files.
func (p JointProof) CheckReceipts(root string) error {
	var pair [2]*cr.Target
	for i, dir := range [2]string{"debit-target", "credit-target"} {
		d, err := cr.OpenTarget(filepath.Join(root, dir), p.Members[i].Tip.Stream)
		if err != nil {
			return err
		}
		defer d.Close()
		pair[i] = d
	}
	return p.Pair().CheckTargets(pair)
}
