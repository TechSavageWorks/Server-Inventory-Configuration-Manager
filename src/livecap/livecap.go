// Package livecap is the agent's side of simmcap.sys, the live capture volume filter (AGENTS.md
// rule 342, docs/LIVE_CAPTURE_DRIVER.md). Every value mirrors
// src/driver/simmcap/simmcap_abi.h; TestLiveCaptureABIMatchesHeader keeps the
// two in step. Nothing in a release uses this yet: the driver stays off and
// hidden until it is Microsoft-signed.
package livecap

import (
	"encoding/binary"
	"fmt"
)

const (
	ABIVersion     = 1
	DeviceType     = 0xA45D
	RecordMagic    = 0x50434D53
	HeaderBytes    = 48
	MaxRecordData  = 4 * 1024 * 1024
	ReadMin        = MaxRecordData + 64
	ControlPath    = `\\.\SimmCapControl`
	RecordPad      = 0
	RecordWrite    = 1
	RecordDirty    = 2
	RecordMarker   = 3
	RecordOverflow = 4
	RecordReset    = 5
	MarkerCrash    = 1
	MarkerApp      = 2

	// Why a write became DIRTY: the DIRTY record's Tag.
	DirtyNoMDL    = 1
	DirtyTooLarge = 2
	DirtyMap      = 3
	DirtyShort    = 4
	DirtyChain    = 5
	DirtyFull     = 6

	VolumeCapturing = 0x1
	VolumeLost      = 0x2
	VolumeFaulted   = 0x4

	methodBuffered  = 0
	methodOutDirect = 2
	readAccess      = 1
	writeAccess     = 2
)

// ctl is CTL_CODE(SIMMCAP_DEVICE_TYPE, 0x900 + fn, method, access).
func ctl(fn, method, access uint32) uint32 {
	return DeviceType<<16 | access<<14 | (0x900+fn)<<2 | method
}

var (
	IoctlVolumeStart = ctl(0, methodBuffered, readAccess|writeAccess)
	IoctlVolumeStop  = ctl(1, methodBuffered, readAccess|writeAccess)
	IoctlVolumeQuery = ctl(2, methodBuffered, readAccess)
	IoctlSwapBitmap  = ctl(3, methodOutDirect, readAccess|writeAccess)
	IoctlRead        = ctl(16, methodOutDirect, readAccess)
	IoctlAck         = ctl(17, methodBuffered, writeAccess)
	IoctlMarker      = ctl(18, methodBuffered, writeAccess)
	IoctlStats       = ctl(19, methodBuffered, readAccess)
	allIoctls        = []uint32{IoctlVolumeStart, IoctlVolumeStop, IoctlVolumeQuery,
		IoctlSwapBitmap, IoctlRead, IoctlAck, IoctlMarker, IoctlStats}
)

// Record is one journal record from a READ. Data aliases the read
// buffer and is only set for WRITE records.
type Record struct {
	Type     uint16
	VolumeID uint32
	Sequence uint64
	Offset   uint64 // byte offset on the volume, or the marker kind
	Length   uint64
	Tag      uint64
	Data     []byte
}

// Parse splits a READ result into records. want is the
// sequence the caller expects first (0 accepts any start). A record out of
// order, cut short or malformed is an error: the caller then ends the epoch
// and reconciles, never guesses (rule 342).
func Parse(buf []byte, want uint64) ([]Record, error) {
	var out []Record
	for at := 0; at < len(buf); {
		if len(buf)-at < HeaderBytes {
			return nil, fmt.Errorf("record at %d is cut short", at)
		}
		h := buf[at : at+HeaderBytes]
		le := binary.LittleEndian
		if le.Uint32(h[0:]) != RecordMagic || le.Uint16(h[6:]) != HeaderBytes {
			return nil, fmt.Errorf("record at %d has no valid header", at)
		}
		r := Record{
			Type:     le.Uint16(h[4:]),
			VolumeID: le.Uint32(h[8:]),
			Sequence: le.Uint64(h[16:]),
			Offset:   le.Uint64(h[24:]),
			Length:   le.Uint64(h[32:]),
			Tag:      le.Uint64(h[40:]),
		}
		data := int(le.Uint32(h[12:]))
		total := (HeaderBytes + data + 7) &^ 7
		if data > MaxRecordData || total > len(buf)-at {
			return nil, fmt.Errorf("record %d runs past the read", r.Sequence)
		}
		switch r.Type {
		case RecordWrite:
			if uint64(data) != r.Length || data == 0 {
				return nil, fmt.Errorf("write record %d carries %d of %d bytes", r.Sequence, data, r.Length)
			}
			r.Data = buf[at+HeaderBytes : at+HeaderBytes+data]
		case RecordDirty, RecordMarker, RecordOverflow, RecordReset:
			if data != 0 {
				return nil, fmt.Errorf("record %d of type %d carries data", r.Sequence, r.Type)
			}
		default:
			return nil, fmt.Errorf("record %d has unknown type %d", r.Sequence, r.Type)
		}
		if want != 0 && r.Sequence != want {
			return nil, fmt.Errorf("sequence %d arrived where %d was due", r.Sequence, want)
		}
		want = r.Sequence + 1
		out = append(out, r)
		at += total
	}
	return out, nil
}

// VolumeInfo is SIMMCAP_VOLUME_INFO (56 bytes), the answer to START and QUERY.
type VolumeInfo struct {
	Version, VolumeID, Flags, BitmapGranularity uint32
	VolumeBytes, Generation, WritesSeen         uint64
	BytesSeen, RecordsDropped                   uint64
}

// VolumeInfoBytes is the size of SIMMCAP_VOLUME_INFO.
const VolumeInfoBytes = 4*4 + 5*8

// DecodeVolumeInfo reads SIMMCAP_VOLUME_INFO.
func DecodeVolumeInfo(b []byte) (VolumeInfo, error) {
	if len(b) < VolumeInfoBytes {
		return VolumeInfo{}, fmt.Errorf("volume info is %d bytes, want %d", len(b), VolumeInfoBytes)
	}
	le := binary.LittleEndian
	v := VolumeInfo{Version: le.Uint32(b[0:]), VolumeID: le.Uint32(b[4:]), Flags: le.Uint32(b[8:]),
		BitmapGranularity: le.Uint32(b[12:]), VolumeBytes: le.Uint64(b[16:]), Generation: le.Uint64(b[24:]),
		WritesSeen: le.Uint64(b[32:]), BytesSeen: le.Uint64(b[40:]), RecordsDropped: le.Uint64(b[48:])}
	if v.Version != ABIVersion {
		return v, fmt.Errorf("driver interface %d, this program knows %d", v.Version, ABIVersion)
	}
	return v, nil
}

// BitmapHeaderBytes is the size of SIMMCAP_BITMAP_HEADER, which precedes the
// bitmap in a SWAP_BITMAP answer.
const BitmapHeaderBytes = 4*4 + 8

// Bitmap is a SWAP_BITMAP answer: bit n set means bytes
// [n*Granularity, (n+1)*Granularity) of the volume changed.
type Bitmap struct {
	VolumeID, Granularity uint32
	SequenceAtSwap        uint64
	Bits                  []byte
}

// DecodeBitmap reads a SWAP_BITMAP answer.
func DecodeBitmap(b []byte) (Bitmap, error) {
	if len(b) < BitmapHeaderBytes {
		return Bitmap{}, fmt.Errorf("bitmap answer is %d bytes", len(b))
	}
	le := binary.LittleEndian
	n := int(le.Uint32(b[12:]))
	if le.Uint32(b[0:]) != ABIVersion || len(b) < BitmapHeaderBytes+n {
		return Bitmap{}, fmt.Errorf("bitmap answer is malformed")
	}
	return Bitmap{VolumeID: le.Uint32(b[4:]), Granularity: le.Uint32(b[8:]), SequenceAtSwap: le.Uint64(b[16:]),
		Bits: b[BitmapHeaderBytes : BitmapHeaderBytes+n]}, nil
}

// Covers reports whether every byte of [offset, offset+length) is marked.
func (m Bitmap) Covers(offset, length uint64) bool {
	if m.Granularity == 0 || length == 0 {
		return false
	}
	for bit := offset / uint64(m.Granularity); bit <= (offset+length-1)/uint64(m.Granularity); bit++ {
		if bit/8 >= uint64(len(m.Bits)) || m.Bits[bit/8]&(1<<(bit%8)) == 0 {
			return false
		}
	}
	return true
}

// MarkerIn is SIMMCAP_MARKER_IN.
func MarkerIn(kind uint32, tag uint64) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint32(b, kind)
	binary.LittleEndian.PutUint64(b[8:], tag)
	return b
}

// AckIn is SIMMCAP_ACK_IN.
func AckIn(seq uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, seq)
	return b
}

// DirtyReason says in plain words why a write arrived as a DIRTY range
// (the record's Tag); drivers before the reasons give 0.
func DirtyReason(tag uint64) string {
	switch tag {
	case DirtyNoMDL:
		return "the write carried no data buffer"
	case DirtyTooLarge:
		return "the write was larger than an eighth of the driver's journal"
	case DirtyMap:
		return "the write's data could not be mapped"
	case DirtyShort:
		return "the write's buffer held less than the write"
	case DirtyChain:
		return "the write's buffer came in too many pieces"
	case DirtyFull:
		return "the driver's journal was full"
	}
	return "the write's data was not kept"
}
