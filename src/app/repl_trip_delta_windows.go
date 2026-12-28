//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// A delta is an explicit two-file recovery set, never an automatic
// replacement for a standalone fallback. Its base is a separate, sealed
// raw disk. No active VM file is needed to reconstruct the original.
const (
	tripBlock = 64 << 10
	tripLimit = 128 << 30
	tripMagic = "SIMMDL01"
)

var errTripDelta = errors.New("check the sealed recovery base, complete block stream and reviewed disk hashes")

func tripBlockSize(size int64) bool {
	return size > 0 && size <= tripLimit && size%tripBlock == 0
}
func (p tripPlan) delta() bool {
	return p.FallbackBase != "" || p.FallbackBaseSHA != ""
}
func (p tripPlan) archiveName() string {
	if p.delta() {
		return tripArchiveMember + ".delta"
	}
	return tripArchiveMember
}
func (p tripPlan) checkBase() error {
	if !p.delta() {
		return nil
	}
	path := p.FallbackBase
	vol := filepath.VolumeName(path)
	if p.FallbackZIPMiB == 0 || !recoveryDigest(p.FallbackBaseSHA) || strings.ToLower(p.FallbackBaseSHA) != p.FallbackBaseSHA ||
		len(vol) != 2 || !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) < 4 ||
		!strings.EqualFold(filepath.Ext(path), ".vhdx") || !tripVolume(vol+"\\", windows.DRIVE_FIXED) {
		return errTripDelta
	}
	for _, part := range strings.Split(path[3:], "\\") {
		if windowsAliasPart(part) != "" {
			return errTripDelta
		}
	}
	return rvSnapshotVolume(filepath.Dir(path))
}
func (p tripPlan) openBase() (*tripStableDisk, error) {
	if err := p.checkBase(); err != nil {
		return nil, err
	}
	if !p.delta() {
		return nil, nil
	}
	d, err := tripReadDisk(p.FallbackBase, true)
	if err != nil {
		return nil, err
	}
	if !tripBlockSize(d.size) {
		d.file.Close()
		return nil, errTripDelta
	}
	return d, nil
}

// Keep only a bounded fingerprint per 64 KiB, not base contents.
// In the private workload the base stays locked from this whole read.
// Ordinary and independent checks always reopen and rehash the full base.
type tripDeltaIndex struct {
	pin    *tripLockedIndex
	base   string
	blocks [][sha256.Size]byte
}

func (x *tripDeltaIndex) Write(buf []byte) (int, error) {
	if len(buf)%tripBlock != 0 {
		return 0, errTripDelta
	}
	for i := 0; i < len(buf); i += tripBlock {
		x.blocks = append(x.blocks, sha256.Sum256(buf[i:i+tripBlock]))
	}
	return len(buf), nil
}
func (p tripPlan) buildIndex(ctx context.Context) (*tripDeltaIndex, error) {
	b, err := p.openBase()
	if err != nil || b == nil {
		return nil, err
	}
	defer b.file.Close()
	x := &tripDeltaIndex{blocks: make([][32]byte, 0, b.size/tripBlock)}
	x.base, err = b.digest(ctx, x)
	if err != nil {
		return nil, err
	}
	if x.base != p.FallbackBaseSHA || int64(len(x.blocks))*tripBlock != b.size {
		return nil, errTripDelta
	}
	return x, ctx.Err()
}

// Little-endian sizes in bytes, then the raw SHA-256 of the base.
// Each target block is one byte (0=same offset, 1=literal, 2=zero).
// Literals are followed immediately by exactly one complete block.
type tripDeltaHeader struct {
	Magic        [8]byte
	Base, Target int64
	Digest       [32]byte
}

func (p tripPlan) header(base, target int64) (tripDeltaHeader, error) {
	h := tripDeltaHeader{Base: base, Target: target}
	if !tripBlockSize(base) || !tripBlockSize(target) || !recoveryDigest(p.FallbackBaseSHA) {
		return h, errTripDelta
	}
	copy(h.Magic[:], tripMagic)
	_, err := hex.Decode(h.Digest[:], []byte(p.FallbackBaseSHA))
	return h, err
}

type tripDeltaWriter struct {
	w     *bufio.Writer
	index *tripDeltaIndex
	pos   int
	zeros [tripBlock]byte
}

func (d *tripDeltaWriter) Write(buf []byte) (int, error) {
	if len(buf)%tripBlock != 0 {
		return 0, errTripDelta
	}
	for i := 0; i < len(buf); i += tripBlock {
		block := buf[i : i+tripBlock]
		tag := byte(1)
		var fp [sha256.Size]byte
		if bytes.Equal(block, d.zeros[:]) {
			tag = 2
			if d.index.pin != nil {
				fp = tripZeroFingerprint
			}
		} else {
			fp = sha256.Sum256(block)
			if d.pos < len(d.index.blocks) && fp == d.index.blocks[d.pos] {
				tag = 0
			}
		}
		if a := d.index.pin; a != nil {
			if len(a.source) != d.pos || a.original != "" || a.verified {
				return i, errTripDelta
			}
			a.source = append(a.source, fp)
		}
		if err := d.w.WriteByte(tag); err != nil {
			return i, err
		}
		if tag == 1 {
			if _, err := d.w.Write(block); err != nil {
				return i, err
			}
		}
		d.pos++
	}
	return len(buf), nil
}
func (p tripPlan) encode(ctx context.Context, f *tripStableDisk, w io.Writer, x *tripDeltaIndex) (string, error) {
	if x == nil || x.base != p.FallbackBaseSHA {
		return "", errTripDelta
	}
	head, err := p.header(int64(len(x.blocks))*tripBlock, f.size)
	if err != nil {
		return "", err
	}
	if a := x.pin; a != nil {
		if a.plan != p || a.base == nil || a.verified || a.source != nil || a.original != "" {
			return "", errTripDelta
		}
		a.source = make([][sha256.Size]byte, 0, f.size/tripBlock)
	}
	writer := &tripDeltaWriter{w: bufio.NewWriterSize(w, 2*tripBlock), index: x}
	if err = binary.Write(writer.w, binary.LittleEndian, head); err != nil {
		return "", err
	}
	sum, err := f.digest(ctx, writer)
	if err != nil {
		return "", err
	}
	if int64(writer.pos)*tripBlock != f.size {
		return "", errTripDelta
	}
	if err = writer.w.Flush(); err != nil {
		return "", err
	}
	if a := x.pin; a != nil {
		if ctx.Err() != nil || len(a.source) != writer.pos {
			return "", errTripDelta
		}
		a.original = sum
		a.originalRoot = tripTableRoot(a.source)
	}
	return sum, ctx.Err()
}

type tripDeltaReader struct {
	r              *bufio.Reader
	h              hash.Hash
	left           int64
	literal, zeros [tripBlock]byte
}

func (d *tripDeltaReader) block(base []byte) error {
	tag, err := d.r.ReadByte()
	if err != nil {
		return err
	}
	switch tag {
	case 0:
		if len(base) != tripBlock {
			return errTripDelta
		}
		d.h.Write(base)
	case 1:
		if _, err = io.ReadFull(d.r, d.literal[:]); err != nil {
			return err
		}
		d.h.Write(d.literal[:])
	case 2:
		d.h.Write(d.zeros[:])
	default:
		return errTripDelta
	}
	d.left -= tripBlock
	return nil
}

// Never modify buf. The full base digest is computed concurrently from it.
func (d *tripDeltaReader) Write(buf []byte) (int, error) {
	if len(buf)%tripBlock != 0 {
		return 0, errTripDelta
	}
	for i := 0; i < len(buf) && d.left > 0; i += tripBlock {
		if err := d.block(buf[i : i+tripBlock]); err != nil {
			return i, err
		}
	}
	return len(buf), nil
}
func (p tripPlan) decode(ctx context.Context, b *tripStableDisk, entry io.Reader, size uint64) (string, error) {
	if b == nil || b.path != p.FallbackBase || !b.readonly {
		return "", errTripDelta
	}
	var h tripDeltaHeader
	reader := bufio.NewReaderSize(entry, 2*tripBlock)
	if err := binary.Read(reader, binary.LittleEndian, &h); err != nil {
		return "", err
	}
	want, err := p.header(b.size, h.Target)
	if err != nil || want != h {
		return "", errTripDelta
	}
	minimum := uint64(binary.Size(h)) + uint64(h.Target/tripBlock)
	if size < minimum || size > minimum+uint64(h.Target) || (size-minimum)%tripBlock != 0 {
		return "", errTripDelta
	}
	d := &tripDeltaReader{r: reader, h: sha256.New(), left: h.Target}
	sum, err := b.digest(ctx, d)
	if err != nil {
		return "", err
	}
	if sum != p.FallbackBaseSHA {
		return "", errTripDelta
	}
	for d.left > 0 {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if err = d.block(nil); err != nil {
			return "", err
		}
	}
	// Force the ZIP reader through its final CRC and length checks.
	if _, e := reader.ReadByte(); e != io.EOF || d.left != 0 {
		return "", errTripDelta
	}
	if err = b.valid(); err != nil {
		return "", err
	}
	return hex.EncodeToString(d.h.Sum(nil)), ctx.Err()
}
