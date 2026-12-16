package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
)

// FixtureTrace is the stopped synthetic writer's independent starting image
// and every ordered change since From. The owner must keep them immutable
// and retain them through publication. Do not reconstruct this evidence
// from the proposed recovery set.
type FixtureTrace struct {
	From    Position
	Image   []byte
	Changes [][]byte
}

// WriterPinFromTrace verifies a later frozen group against the last trusted
// writer group before returning a pin for publication. The seed and epoch
// must be unchanged. Replaying the actual offsets checks the image, while
// extending the previous chain distinguishes overwritten and reordered writes.
// This cannot establish the authenticity or completeness of the writer's
// own evidence. Establish the first trusted boundary separately.
func (g FrozenGroup) WriterPinFromTrace(ctx context.Context, previous FrozenGroup, traces []FixtureTrace) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(g.members) != len(previous.members) || len(traces) != len(g.members) {
		return nil, ErrCheckpoint
	}
	if _, err := previous.frozenPin(); err != nil {
		return nil, err
	}
	pin, err := g.frozenPin()
	if err != nil {
		return nil, err
	}
	if err := g.imageBudget(); err != nil {
		return nil, err
	}
	for i, m := range g.members {
		old, trace := previous.members[i], traces[i]
		if err := old.Tip.Stream.check(m.Tip.Stream); err != nil {
			return nil, err
		}
		if trace.From != old.Tip || m.PauseGeneration <= old.PauseGeneration ||
			m.Tip.Cursor < old.Tip.Cursor || m.Tip.Cursor-old.Tip.Cursor != uint64(len(trace.Changes)) {
			return nil, ErrSequence
		}
		if int64(len(trace.Image)) != old.Tip.Stream.Seed.Bytes {
			return nil, ErrSeed
		}
	}
	for i, trace := range traces {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		image := bytes.Clone(trace.Image)
		if sha256.Sum256(image) != previous.members[i].ImageDigest {
			return nil, ErrWriterPin
		}
		tip := trace.From
		for _, data := range trace.Changes {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if len(data) <= 4 || len(data) > maxPayload {
				return nil, ErrPayload
			}
			off := int64(binary.BigEndian.Uint32(data))
			if off+int64(len(data)-4) > int64(len(image)) {
				return nil, ErrPayload
			}
			tip, err = tip.Advance(data)
			if err != nil {
				return nil, err
			}
			copy(image[off:], data[4:])
		}
		if tip != g.members[i].Tip {
			return nil, ErrSequence
		}
		if sha256.Sum256(image) != g.members[i].ImageDigest {
			return nil, ErrWriterPin
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return pin, nil
}
