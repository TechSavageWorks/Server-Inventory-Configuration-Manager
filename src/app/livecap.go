package main

// The agent's side of simmcap.sys, the live capture volume filter (AGENTS.md
// rule 270, docs/LIVE_CAPTURE_DRIVER.md). Every value mirrors
// src/driver/simmcap/simmcap_abi.h; TestLiveCaptureABIMatchesHeader keeps the
// two in step. Nothing in a release uses this yet: the driver stays off and
// hidden until it is Microsoft-signed.

import (
	"encoding/binary"
	"fmt"
)

const (
	liveCapABIVersion     = 1
	liveCapDeviceType     = 0xA45D
	liveCapRecordMagic    = 0x50434D53
	liveCapHeaderBytes    = 48
	liveCapMaxRecordData  = 4 * 1024 * 1024
	liveCapReadMin        = liveCapMaxRecordData + 64
	liveCapControlPath    = `\\.\SimmCapControl`
	liveCapRecordPad      = 0
	liveCapRecordWrite    = 1
	liveCapRecordDirty    = 2
	liveCapRecordMarker   = 3
	liveCapRecordOverflow = 4
	liveCapRecordReset    = 5
	liveCapMarkerCrash    = 1
	liveCapMarkerApp      = 2

	liveCapVolumeCapturing = 0x1
	liveCapVolumeLost      = 0x2
	liveCapVolumeFaulted   = 0x4

	liveCapMethodBuffered  = 0
	liveCapMethodOutDirect = 2
	liveCapReadAccess      = 1
	liveCapWriteAccess     = 2
)

// liveCapCtl is CTL_CODE(SIMMCAP_DEVICE_TYPE, 0x900 + fn, method, access).
func liveCapCtl(fn, method, access uint32) uint32 {
	return liveCapDeviceType<<16 | access<<14 | (0x900+fn)<<2 | method
}

var (
	liveCapIoctlVolumeStart  = liveCapCtl(0, liveCapMethodBuffered, liveCapReadAccess|liveCapWriteAccess)
	liveCapIoctlVolumeStop   = liveCapCtl(1, liveCapMethodBuffered, liveCapReadAccess|liveCapWriteAccess)
	liveCapIoctlVolumeQuery  = liveCapCtl(2, liveCapMethodBuffered, liveCapReadAccess)
	liveCapIoctlSwapBitmap   = liveCapCtl(3, liveCapMethodOutDirect, liveCapReadAccess|liveCapWriteAccess)
	liveCapIoctlRead         = liveCapCtl(16, liveCapMethodOutDirect, liveCapReadAccess)
	liveCapIoctlAck          = liveCapCtl(17, liveCapMethodBuffered, liveCapWriteAccess)
	liveCapIoctlMarker       = liveCapCtl(18, liveCapMethodBuffered, liveCapWriteAccess)
	liveCapIoctlStats        = liveCapCtl(19, liveCapMethodBuffered, liveCapReadAccess)
	liveCapIoctlsForTestOnly = []uint32{liveCapIoctlVolumeStart, liveCapIoctlVolumeStop, liveCapIoctlVolumeQuery,
		liveCapIoctlSwapBitmap, liveCapIoctlRead, liveCapIoctlAck, liveCapIoctlMarker, liveCapIoctlStats}
)

// liveCapRecord is one journal record from a READ. Data aliases the read
// buffer and is only set for WRITE records.
type liveCapRecord struct {
	Type     uint16
	VolumeID uint32
	Sequence uint64
	Offset   uint64 // byte offset on the volume, or the marker kind
	Length   uint64
	Tag      uint64
	Data     []byte
}

// parseLiveCapRecords splits a READ result into records. want is the
// sequence the caller expects first (0 accepts any start). A record out of
// order, cut short or malformed is an error: the caller then ends the epoch
// and reconciles, never guesses (rule 270).
func parseLiveCapRecords(buf []byte, want uint64) ([]liveCapRecord, error) {
	var out []liveCapRecord
	for at := 0; at < len(buf); {
		if len(buf)-at < liveCapHeaderBytes {
			return nil, fmt.Errorf("record at %d is cut short", at)
		}
		h := buf[at : at+liveCapHeaderBytes]
		le := binary.LittleEndian
		if le.Uint32(h[0:]) != liveCapRecordMagic || le.Uint16(h[6:]) != liveCapHeaderBytes {
			return nil, fmt.Errorf("record at %d has no valid header", at)
		}
		r := liveCapRecord{
			Type:     le.Uint16(h[4:]),
			VolumeID: le.Uint32(h[8:]),
			Sequence: le.Uint64(h[16:]),
			Offset:   le.Uint64(h[24:]),
			Length:   le.Uint64(h[32:]),
			Tag:      le.Uint64(h[40:]),
		}
		data := int(le.Uint32(h[12:]))
		total := (liveCapHeaderBytes + data + 7) &^ 7
		if data > liveCapMaxRecordData || total > len(buf)-at {
			return nil, fmt.Errorf("record %d runs past the read", r.Sequence)
		}
		switch r.Type {
		case liveCapRecordWrite:
			if uint64(data) != r.Length || data == 0 {
				return nil, fmt.Errorf("write record %d carries %d of %d bytes", r.Sequence, data, r.Length)
			}
			r.Data = buf[at+liveCapHeaderBytes : at+liveCapHeaderBytes+data]
		case liveCapRecordDirty, liveCapRecordMarker, liveCapRecordOverflow, liveCapRecordReset:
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
