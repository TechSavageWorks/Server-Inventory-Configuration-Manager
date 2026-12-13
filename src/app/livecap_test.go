package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestLiveCaptureABIMatchesHeader(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "driver", "simmcap", "simmcap_abi.h"))
	if err != nil {
		t.Fatal(err)
	}
	header := string(raw)
	num := func(name string) uint64 {
		m := regexp.MustCompile(`(?m)^#define ` + name + `\s+(0x[0-9A-Fa-f]+|\d+)u?\b`).FindStringSubmatch(header)
		if m == nil {
			t.Fatalf("%s is not a plain number in the header", name)
		}
		v, err := strconv.ParseUint(m[1], 0, 64)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for name, want := range map[string]uint64{
		"SIMMCAP_ABI_VERSION": liveCapABIVersion, "SIMMCAP_DEVICE_TYPE": liveCapDeviceType,
		"SIMMCAP_RECORD_MAGIC": liveCapRecordMagic, "SIMMCAP_RECORD_PAD": liveCapRecordPad,
		"SIMMCAP_RECORD_WRITE": liveCapRecordWrite, "SIMMCAP_RECORD_DIRTY": liveCapRecordDirty,
		"SIMMCAP_RECORD_MARKER": liveCapRecordMarker, "SIMMCAP_RECORD_OVERFLOW": liveCapRecordOverflow,
		"SIMMCAP_RECORD_RESET": liveCapRecordReset, "SIMMCAP_MARKER_CRASH": liveCapMarkerCrash,
		"SIMMCAP_MARKER_APP": liveCapMarkerApp, "SIMMCAP_VOLUME_CAPTURING": liveCapVolumeCapturing,
		"SIMMCAP_VOLUME_LOST": liveCapVolumeLost, "SIMMCAP_VOLUME_FAULTED": liveCapVolumeFaulted,
	} {
		if got := num(name); got != want {
			t.Errorf("%s = %d in the header, %d in Go", name, got, want)
		}
	}
	if !strings.Contains(header, "#define SIMMCAP_MAX_RECORD_DATA (4u * 1024u * 1024u)") ||
		!strings.Contains(header, "#define SIMMCAP_READ_MIN (SIMMCAP_MAX_RECORD_DATA + 64u)") {
		t.Error("record size limits changed in the header; update livecap.go")
	}
	if !strings.Contains(header, `SIMMCAP_CONTROL_LINK L"\\DosDevices\\SimmCapControl"`) {
		t.Error("control device name changed in the header; update liveCapControlPath")
	}
	// Each request: name, function, method, access, exactly as the header spells them.
	method := map[string]uint32{"METHOD_BUFFERED": liveCapMethodBuffered, "METHOD_OUT_DIRECT": liveCapMethodOutDirect}
	access := map[string]uint32{"FILE_READ_ACCESS": liveCapReadAccess, "FILE_WRITE_ACCESS": liveCapWriteAccess,
		"FILE_READ_ACCESS | FILE_WRITE_ACCESS": liveCapReadAccess | liveCapWriteAccess}
	got := map[string]uint32{}
	for _, m := range regexp.MustCompile(`(?m)^#define (IOCTL_SIMMCAP_\w+)\s+SIMMCAP_CTL\((\d+), (\w+), ([A-Z_ |]+)\)`).FindAllStringSubmatch(header, -1) {
		fn, _ := strconv.Atoi(m[2])
		meth, ok1 := method[m[3]]
		acc, ok2 := access[m[4]]
		if !ok1 || !ok2 {
			t.Fatalf("%s uses an unexpected method or access", m[1])
		}
		got[m[1]] = liveCapCtl(uint32(fn), meth, acc)
	}
	want := map[string]uint32{
		"IOCTL_SIMMCAP_VOLUME_START": liveCapIoctlVolumeStart, "IOCTL_SIMMCAP_VOLUME_STOP": liveCapIoctlVolumeStop,
		"IOCTL_SIMMCAP_VOLUME_QUERY": liveCapIoctlVolumeQuery, "IOCTL_SIMMCAP_VOLUME_SWAP_BITMAP": liveCapIoctlSwapBitmap,
		"IOCTL_SIMMCAP_READ": liveCapIoctlRead, "IOCTL_SIMMCAP_ACK": liveCapIoctlAck,
		"IOCTL_SIMMCAP_MARKER": liveCapIoctlMarker, "IOCTL_SIMMCAP_STATS": liveCapIoctlStats,
	}
	if len(got) != len(want) || len(liveCapIoctlsForTestOnly) != len(want) {
		t.Fatalf("header defines %d requests, Go knows %d", len(got), len(want))
	}
	for name, code := range want {
		if got[name] != code {
			t.Errorf("%s = %#x in the header, %#x in Go", name, got[name], code)
		}
	}
	// The record header is 48 bytes: 4+2+2+4+4 then four 8-byte fields.
	if liveCapHeaderBytes != 4+2+2+4+4+4*8 {
		t.Error("record header size")
	}
}

func liveCapTestRecord(typ uint16, volume uint32, seq, offset, length, tag uint64, data []byte) []byte {
	total := (liveCapHeaderBytes + len(data) + 7) &^ 7
	b := make([]byte, total)
	le := binary.LittleEndian
	le.PutUint32(b[0:], liveCapRecordMagic)
	le.PutUint16(b[4:], typ)
	le.PutUint16(b[6:], liveCapHeaderBytes)
	le.PutUint32(b[8:], volume)
	le.PutUint32(b[12:], uint32(len(data)))
	le.PutUint64(b[16:], seq)
	le.PutUint64(b[24:], offset)
	le.PutUint64(b[32:], length)
	le.PutUint64(b[40:], tag)
	copy(b[liveCapHeaderBytes:], data)
	return b
}

func TestLiveCaptureParsesRecordsInOrder(t *testing.T) {
	var buf []byte
	buf = append(buf, liveCapTestRecord(liveCapRecordWrite, 2, 7, 4096, 5, 0, []byte("hello"))...)
	buf = append(buf, liveCapTestRecord(liveCapRecordDirty, 2, 8, 1<<30, 8<<20, 0, nil)...)
	buf = append(buf, liveCapTestRecord(liveCapRecordMarker, 0, 9, liveCapMarkerCrash, 0, 42, nil)...)
	buf = append(buf, liveCapTestRecord(liveCapRecordOverflow, 3, 10, 0, 0, 0, nil)...)
	recs, err := parseLiveCapRecords(buf, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 || string(recs[0].Data) != "hello" || recs[0].Offset != 4096 ||
		recs[1].Length != 8<<20 || recs[2].Tag != 42 || recs[3].VolumeID != 3 {
		t.Fatalf("parsed %+v", recs)
	}
	if recs, err := parseLiveCapRecords(nil, 11); err != nil || len(recs) != 0 {
		t.Fatalf("empty read: %v %v", recs, err)
	}
}

func TestLiveCaptureRefusesBrokenStreams(t *testing.T) {
	good := liveCapTestRecord(liveCapRecordWrite, 1, 5, 0, 3, 0, []byte("abc"))
	bad := map[string][]byte{
		"gap":        liveCapTestRecord(liveCapRecordWrite, 1, 6, 0, 3, 0, []byte("abc")),
		"cut":        good[:len(good)-4],
		"short":      good[:20],
		"magic":      append([]byte{0}, good[1:]...),
		"pad":        liveCapTestRecord(liveCapRecordPad, 1, 5, 0, 0, 0, nil),
		"unknown":    liveCapTestRecord(9, 1, 5, 0, 0, 0, nil),
		"write size": liveCapTestRecord(liveCapRecordWrite, 1, 5, 0, 4, 0, []byte("abc")),
		"empty":      liveCapTestRecord(liveCapRecordWrite, 1, 5, 0, 0, 0, nil),
		"dirty data": liveCapTestRecord(liveCapRecordDirty, 1, 5, 0, 3, 0, []byte("abc")),
	}
	for name, b := range bad {
		if _, err := parseLiveCapRecords(b, 5); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := parseLiveCapRecords(good, 5); err != nil {
		t.Fatalf("good record refused: %v", err)
	}
}
