//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	cr "serverinventory/internal/continuousrepl"
)

// PointSeed is the only descriptor staged before a live trial. No final
// cursor, file bytes, delivery proof or writer output are supplied here.
type PointSeed struct {
	Stream cr.Stream
	Before [32]byte
	extentMap
}

// PointSeal is local evidence for one candidate. It is never passed to
// the ordinary NTFS consumer. A digest does not authenticate a peer.
type PointSeal struct {
	Seed               PointSeed
	Tip                cr.Position
	After, File        [32]byte
	Uncertain, Flushes uint32
	LedgerLog          string         `json:",omitempty"`
	Journal            *LedgerSidecar `json:",omitempty"`
	Trim               *TrimProof     `json:",omitempty"`
	Crash              *LedgerCrash   `json:",omitempty"`
}

const untrustedFlush = uint64(1) << 63

const maxTrimPages = 512

// TrimProof binds the exact pages read under the final lock to the
// original driver tail. The additional records carry observed bytes,
// with a separate logical end marker. They are not driver flushes.
type TrimProof struct {
	DriverTail, After          uint64
	Requests, Submitted, Pages uint32
	MapHash                    [32]byte
}

func (p TrimProof) valid(tip uint64) bool {
	return p.DriverTail > p.After && p.DriverTail < tip && tip <= maxMixedRecords &&
		p.Requests > 0 && p.Requests <= p.Submitted && p.Submitted <= maxTrimPages &&
		p.Pages > 0 && p.Pages <= p.Submitted && tip-p.DriverTail == uint64(p.Pages)+1 &&
		p.MapHash != ([32]byte{})
}

func pointBlob(v any) ([]byte, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	return append(sum[:], body...), nil
}

func readPointBlob(raw []byte, v any) error {
	return readBoundedBlob(raw, v, 4096)
}

func readBoundedBlob(raw []byte, v any, limit int) error {
	if len(raw) <= sha256.Size || len(raw) > limit || json.Unmarshal(raw[sha256.Size:], v) != nil {
		return cr.ErrReconcile
	}
	b, err := pointBlob(v)
	if err != nil || !bytes.Equal(b, raw) {
		return cr.ErrReconcile
	}
	return nil
}

func (p PointSeed) ledger() bool {
	return p.Stream.Volume == "ntfs-ledger" || p.deleted()
}

func (p PointSeed) deleted() bool {
	return p.Stream.Volume == "ntfs-delete" || p.interrupted() || p.joint()
}

func (p PointSeed) joint() bool {
	return p.Stream.Volume == "ntfs-debit" || p.Stream.Volume == "ntfs-credit" || p.jointCut()
}

func (p PointSeed) jointCut() bool {
	return p.Stream.Volume == "ntfs-cut-debit" || p.Stream.Volume == "ntfs-cut-credit"
}

func (p PointSeed) interrupted() bool {
	return p.Stream.Volume == "ntfs-crash" || p.Stream.Volume == "ntfs-hold" || p.jointCut()
}

func (p PointSeed) size() int {
	if p.ledger() {
		return LedgerSize
	}
	return fileSize
}

func (p PointSeed) check(epoch string) error {
	return p.checkScope(epoch, false)
}

func (p PointSeed) checkScope(epoch string, joint bool) error {
	b, err := hex.DecodeString(epoch)
	_, mapErr := p.view(p.size())
	if p.joint() != joint || err != nil || len(b) != 16 || hex.EncodeToString(b) != epoch || p.Stream.Epoch != epoch ||
		p.Stream.Job != "volume-lab" || (p.Stream.Volume != "ntfs-points" && !p.ledger()) ||
		p.Stream.Seed.Cursor != 0 || p.Stream.Seed.Bytes != scratchBytes+8 || p.Stream.Seed.Digest == ([32]byte{}) ||
		p.Before == ([32]byte{}) || mapErr != nil || (!p.ledger() && p.Continuation != "") {
		return cr.ErrReconcile
	}
	return nil
}

func DecodePointSeed(epoch string, raw []byte) (PointSeed, error) {
	var p PointSeed
	if readPointBlob(raw, &p) != nil || p.check(epoch) != nil {
		return PointSeed{}, cr.ErrReconcile
	}
	return p, nil
}

func DecodePointSeal(epoch string, raw []byte) (PointSeal, error) {
	return decodePointFor(epoch, raw, false)
}

func decodePointFor(epoch string, raw []byte, joint bool) (PointSeal, error) {
	var s PointSeal
	if readPointBlob(raw, &s) != nil || s.Seed.checkScope(epoch, joint) != nil || s.Tip.Stream != s.Seed.Stream ||
		s.Tip.Cursor == 0 || s.Tip.Cursor > maxMixedRecords || s.Tip.Digest == ([32]byte{}) ||
		s.File == ([32]byte{}) || s.After == ([32]byte{}) || s.After == s.Seed.Before ||
		s.Uncertain >= s.Flushes || uint64(s.Flushes) >= s.Tip.Cursor {
		return PointSeal{}, cr.ErrReconcile
	}
	if (s.Crash != nil) != s.Seed.interrupted() || (s.Crash != nil && !s.Crash.valid(s)) {
		return PointSeal{}, cr.ErrReconcile
	}
	if s.Seed.ledger() {
		if s.Seed.deleted() {
			if s.Journal != nil || s.Trim == nil || !s.Trim.valid(s.Tip.Cursor) {
				return PointSeal{}, cr.ErrReconcile
			}
		} else if s.Trim != nil || s.Journal == nil || !s.Journal.valid(s.Seed.extentMap) {
			return PointSeal{}, cr.ErrReconcile
		}
		log, err := hex.DecodeString(s.LedgerLog)
		if err != nil || len(log) != sha256.Size || hex.EncodeToString(log) != s.LedgerLog || bytes.Equal(log, make([]byte, sha256.Size)) {
			return PointSeal{}, cr.ErrReconcile
		}
	} else if s.LedgerLog != "" || s.Journal != nil || s.Trim != nil {
		return PointSeal{}, cr.ErrReconcile
	}
	return s, nil
}
