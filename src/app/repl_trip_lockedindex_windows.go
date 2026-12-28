//go:build windows

package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"path/filepath"
	"time"
)

// A single run can move its full base read ahead of the user outage.
// The base never closes between that read and consuming the return proof.
// Every block of the frozen source is still read and hashed. After the
// archive has closed, decode every stored record and compare its resulting
// block, in order, with that source under the same deny-write handles.
// Neither this index nor a result of this check can be loaded from disk.
var tripZeroFingerprint = sha256.Sum256(make([]byte, tripBlock))

type tripLockedIndex struct {
	base                                     *tripStableDisk
	scope, run, root, original, originalRoot string
	plan                                     tripPlan
	source                                   [][sha256.Size]byte
	verified                                 bool
}

func tripTableRoot(v [][sha256.Size]byte) string {
	h := sha256.New()
	for i := range v {
		h.Write(v[i][:])
	}
	return hex.EncodeToString(h.Sum(nil))
}
func (x *tripDeltaIndex) release() {
	if x != nil && x.pin != nil && x.pin.base != nil {
		x.pin.base.file.Close()
		x.pin.base = nil
	}
}
func (p tripPlan) indexBeforeDrain(ctx context.Context, run, scope string) (*tripDeltaIndex, error) {
	if !p.ClientDrain {
		return p.buildIndex(ctx)
	}
	if !p.delta() || len(run) != 32 || !trialTag.MatchString(run) || !recoveryDigest(scope) {
		return nil, errTripDelta
	}
	base, err := p.openBase()
	if err != nil {
		return nil, err
	}
	if base == nil {
		return nil, errTripDelta
	}
	x := &tripDeltaIndex{blocks: make([][sha256.Size]byte, 0, base.size/tripBlock), pin: &tripLockedIndex{base: base, scope: scope, run: run, plan: p}}
	x.base, err = base.digest(ctx, x)
	if err == nil {
		x.pin.root = tripTableRoot(x.blocks)
		if !x.fresh(p, run, scope) {
			err = errTripDelta
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		x.release()
		return nil, err
	}
	return x, nil
}
func (x *tripDeltaIndex) fresh(plan tripPlan, run, scope string) bool {
	if x == nil || x.pin == nil || x.pin.base == nil || x.pin.verified || !plan.ClientDrain || !plan.delta() {
		return false
	}
	a := x.pin
	b := a.base
	return a.run == run && a.scope == scope && recoveryDigest(scope) && a.plan == plan && x.base == plan.FallbackBaseSHA && b.path == plan.FallbackBase && b.readonly &&
		tripBlockSize(b.size) && int64(len(x.blocks))*tripBlock == b.size && a.root == tripTableRoot(x.blocks) && b.valid() == nil
}

// This decoder has no writer state. It consumes the complete ZIP member,
// including EOF and CRC, and checks each referenced block against the
// unchanged disk index. Literal data are hashed from the reread only.
func (x *tripDeltaIndex) verifyRecords(ctx context.Context, in io.Reader, size uint64) error {
	a := x.pin
	expected, e := a.plan.header(a.base.size, int64(len(a.source))*tripBlock)
	if e != nil {
		return e
	}
	r := bufio.NewReaderSize(in, 4*tripBlock)
	var h tripDeltaHeader
	if binary.Read(r, binary.LittleEndian, &h) != nil || expected != h {
		return errTripDelta
	}
	count := uint64(binary.Size(h)) + uint64(len(a.source))
	if size < count || size > count+uint64(h.Target) || (size-count)%tripBlock != 0 {
		return errTripDelta
	}
	var block [tripBlock]byte
	zero := sha256.Sum256(block[:])
	for i, expected := range a.source {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		flag, err := r.ReadByte()
		if err != nil {
			return err
		}
		var got [sha256.Size]byte
		switch flag {
		case 0:
			if i >= len(x.blocks) {
				return errTripDelta
			}
			got = x.blocks[i]
		case 1:
			if _, err = io.ReadFull(r, block[:]); err != nil {
				return err
			}
			got = sha256.Sum256(block[:])
			count += tripBlock
		case 2:
			got = zero
		default:
			return errTripDelta
		}
		if got != expected {
			return errTripDelta
		}
	}
	if _, err := r.ReadByte(); err != io.EOF || count != size {
		return errTripDelta
	}
	return ctx.Err()
}

func (p *tripBootPin) receiveIndex(ctx context.Context, plan tripPlan, src *tripStableDisk, path, want string, x *tripDeltaIndex) error {
	if p.src != nil || p.locked != nil || src == nil || plan != p.plan || !recoveryDigest(want) || !x.fresh(plan, p.run, p.scope) || filepath.Base(path) != plan.fallbackName() {
		return errTripDelta
	}
	a := x.pin
	if want != a.original || !tripBlockSize(src.size) || src.size != int64(len(a.source))*tripBlock || a.originalRoot != tripTableRoot(a.source) || src.valid() != nil {
		return errTripDelta
	}
	f, e := tripReadDisk(path, true)
	if e != nil {
		return e
	}
	transfer := false
	defer func() {
		if !transfer {
			f.file.Close()
		}
	}()
	if _, e = plan.readMember(ctx, f, a.base, x); e != nil {
		return e
	}
	packed, e := tripReread(ctx, f)
	if e != nil {
		return e
	}
	if !x.fresh(plan, p.run, p.scope) || a.originalRoot != tripTableRoot(a.source) || src.valid() != nil || f.valid() != nil || !recoveryDigest(packed) {
		return errTripDelta
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.src, p.locked, p.sum, p.packed = src, &tripProof{archive: f, base: a.base}, want, packed
	a.base = nil
	a.verified = true
	transfer = true
	return nil
}

// Timing is diagnostic only. Each side owns its two fields until both
// operations finish. No timestamp substitutes for a successful check.
type tripColdTimes struct {
	CopyStarted, CopyFinished             time.Time
	InspectionStarted, InspectionFinished time.Time
}

func (t *tripRun) recordIndexedProof(x *tripDeltaIndex, sum string, times *tripColdTimes) error {
	if !t.plan.ClientDrain {
		return nil
	}
	if x == nil || x.pin == nil || !x.pin.verified || x.pin.original != sum || x.pin.base != nil || t.warm == nil || t.warm.check() != nil || x.pin.scope != nativeHash(t.review) || x.pin.run != t.review.ID {
		return errTripDelta
	}
	a := x.pin
	evidence := map[string]any{"locked": true, "base": x.base, "baseBlocks": len(x.blocks), "sourceBlocks": len(a.source), "source": sum, "zip": t.warm.packed, "frozen": a.originalRoot, "readBack": time.Now().UTC()}
	if times != nil {
		evidence["timing"] = times
	}
	err := t.mark("fallback-readback", evidence)
	a.source = nil
	x.blocks = nil
	return err
}
