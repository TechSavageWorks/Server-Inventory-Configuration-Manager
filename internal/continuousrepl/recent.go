package continuousrepl

import "errors"

// Cache offsets, never data. Rebuild this bounded index only from a validated
// prefix on reopen. A normal lost reply retries the most recent record.
const recentCount = 64

type recentFrames [recentCount]struct {
	sequence uint64
	offset   int64
	digest   [32]byte
}

func (index *recentFrames) remember(r Record, offset int64) {
	slot := &index[r.Sequence%recentCount]
	slot.sequence, slot.offset, slot.digest = r.Sequence, offset, r.Digest
}

// The caller serialized access, verified stream identity and recomputed the
// incoming record digest. Check the committed digest and reread the actual
// frame before repeating a receipt. Older duplicates retain the full check.
func (t *Target) duplicate(r Record) (Receipt, error) {
	slot := t.recent[r.Sequence%recentCount]
	if slot.sequence != r.Sequence {
		prior, _, err := t.prefix(r.Sequence)
		if err != nil {
			return Receipt{}, err
		}
		if prior.receipt() != r.receipt() {
			return Receipt{}, t.reconcile(ErrPayload)
		}
		return prior.receipt(), nil
	}
	if slot.digest != r.Digest {
		return Receipt{}, t.reconcile(ErrPayload)
	}
	if err := verifyWrite(t.file, r.frame(), slot.offset); err != nil {
		t.failed = errors.Join(ErrReconcile, err)
		return Receipt{}, t.failed
	}
	return r.receipt(), nil
}
