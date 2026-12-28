package livecap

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
		"SIMMCAP_ABI_VERSION": ABIVersion, "SIMMCAP_DEVICE_TYPE": DeviceType,
		"SIMMCAP_RECORD_MAGIC": RecordMagic, "SIMMCAP_RECORD_PAD": RecordPad,
		"SIMMCAP_RECORD_WRITE": RecordWrite, "SIMMCAP_RECORD_DIRTY": RecordDirty,
		"SIMMCAP_RECORD_MARKER": RecordMarker, "SIMMCAP_RECORD_OVERFLOW": RecordOverflow,
		"SIMMCAP_RECORD_RESET": RecordReset, "SIMMCAP_MARKER_CRASH": MarkerCrash,
		"SIMMCAP_MARKER_APP": MarkerApp, "SIMMCAP_VOLUME_CAPTURING": VolumeCapturing,
		"SIMMCAP_VOLUME_LOST": VolumeLost, "SIMMCAP_VOLUME_FAULTED": VolumeFaulted,
		"SIMMCAP_DIRTY_NO_MDL": DirtyNoMDL, "SIMMCAP_DIRTY_TOO_LARGE": DirtyTooLarge,
		"SIMMCAP_DIRTY_MAP": DirtyMap, "SIMMCAP_DIRTY_SHORT": DirtyShort,
		"SIMMCAP_DIRTY_CHAIN": DirtyChain, "SIMMCAP_DIRTY_FULL": DirtyFull,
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
		t.Error("control device name changed in the header; update ControlPath")
	}
	// Each request: name, function, method, access, exactly as the header spells them.
	method := map[string]uint32{"METHOD_BUFFERED": methodBuffered, "METHOD_OUT_DIRECT": methodOutDirect}
	access := map[string]uint32{"FILE_READ_ACCESS": readAccess, "FILE_WRITE_ACCESS": writeAccess,
		"FILE_READ_ACCESS | FILE_WRITE_ACCESS": readAccess | writeAccess}
	got := map[string]uint32{}
	for _, m := range regexp.MustCompile(`(?m)^#define (IOCTL_SIMMCAP_\w+)\s+SIMMCAP_CTL\((\d+), (\w+), ([A-Z_ |]+)\)`).FindAllStringSubmatch(header, -1) {
		fn, _ := strconv.Atoi(m[2])
		meth, ok1 := method[m[3]]
		acc, ok2 := access[m[4]]
		if !ok1 || !ok2 {
			t.Fatalf("%s uses an unexpected method or access", m[1])
		}
		got[m[1]] = ctl(uint32(fn), meth, acc)
	}
	want := map[string]uint32{
		"IOCTL_SIMMCAP_VOLUME_START": IoctlVolumeStart, "IOCTL_SIMMCAP_VOLUME_STOP": IoctlVolumeStop,
		"IOCTL_SIMMCAP_VOLUME_QUERY": IoctlVolumeQuery, "IOCTL_SIMMCAP_VOLUME_SWAP_BITMAP": IoctlSwapBitmap,
		"IOCTL_SIMMCAP_READ": IoctlRead, "IOCTL_SIMMCAP_ACK": IoctlAck,
		"IOCTL_SIMMCAP_MARKER": IoctlMarker, "IOCTL_SIMMCAP_STATS": IoctlStats,
	}
	if len(got) != len(want) || len(allIoctls) != len(want) {
		t.Fatalf("header defines %d requests, Go knows %d", len(got), len(want))
	}
	for name, code := range want {
		if got[name] != code {
			t.Errorf("%s = %#x in the header, %#x in Go", name, got[name], code)
		}
	}
	// The record header is 48 bytes: 4+2+2+4+4 then four 8-byte fields.
	if HeaderBytes != 4+2+2+4+4+4*8 {
		t.Error("record header size")
	}
}

func testRecord(typ uint16, volume uint32, seq, offset, length, tag uint64, data []byte) []byte {
	total := (HeaderBytes + len(data) + 7) &^ 7
	b := make([]byte, total)
	le := binary.LittleEndian
	le.PutUint32(b[0:], RecordMagic)
	le.PutUint16(b[4:], typ)
	le.PutUint16(b[6:], HeaderBytes)
	le.PutUint32(b[8:], volume)
	le.PutUint32(b[12:], uint32(len(data)))
	le.PutUint64(b[16:], seq)
	le.PutUint64(b[24:], offset)
	le.PutUint64(b[32:], length)
	le.PutUint64(b[40:], tag)
	copy(b[HeaderBytes:], data)
	return b
}

func TestLiveCaptureParsesRecordsInOrder(t *testing.T) {
	var buf []byte
	buf = append(buf, testRecord(RecordWrite, 2, 7, 4096, 5, 0, []byte("hello"))...)
	buf = append(buf, testRecord(RecordDirty, 2, 8, 1<<30, 8<<20, 0, nil)...)
	buf = append(buf, testRecord(RecordMarker, 0, 9, MarkerCrash, 0, 42, nil)...)
	buf = append(buf, testRecord(RecordOverflow, 3, 10, 0, 0, 0, nil)...)
	recs, err := Parse(buf, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 || string(recs[0].Data) != "hello" || recs[0].Offset != 4096 ||
		recs[1].Length != 8<<20 || recs[2].Tag != 42 || recs[3].VolumeID != 3 {
		t.Fatalf("parsed %+v", recs)
	}
	if recs, err := Parse(nil, 11); err != nil || len(recs) != 0 {
		t.Fatalf("empty read: %v %v", recs, err)
	}
}

func TestLiveCaptureRefusesBrokenStreams(t *testing.T) {
	good := testRecord(RecordWrite, 1, 5, 0, 3, 0, []byte("abc"))
	bad := map[string][]byte{
		"gap":        testRecord(RecordWrite, 1, 6, 0, 3, 0, []byte("abc")),
		"cut":        good[:len(good)-4],
		"short":      good[:20],
		"magic":      append([]byte{0}, good[1:]...),
		"pad":        testRecord(RecordPad, 1, 5, 0, 0, 0, nil),
		"unknown":    testRecord(9, 1, 5, 0, 0, 0, nil),
		"write size": testRecord(RecordWrite, 1, 5, 0, 4, 0, []byte("abc")),
		"empty":      testRecord(RecordWrite, 1, 5, 0, 0, 0, nil),
		"dirty data": testRecord(RecordDirty, 1, 5, 0, 3, 0, []byte("abc")),
	}
	for name, b := range bad {
		if _, err := Parse(b, 5); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Parse(good, 5); err != nil {
		t.Fatalf("good record refused: %v", err)
	}
}

func TestLiveCaptureDecodesVolumeInfoAndBitmap(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "driver", "simmcap", "simmcap_abi.h"))
	if err != nil {
		t.Fatal(err)
	}
	// Field order in the header, which the decoders read by position.
	for _, want := range []string{
		"ULONG Version;\n    ULONG VolumeId;\n    ULONG Flags;\n    ULONG BitmapGranularity; /* bytes of volume per bitmap bit */\n    ULONGLONG VolumeBytes;\n    ULONGLONG Generation;    /* changes whenever the driver loads */\n    ULONGLONG WritesSeen;\n    ULONGLONG BytesSeen;\n    ULONGLONG RecordsDropped;\n} SIMMCAP_VOLUME_INFO;",
		"ULONG Version;\n    ULONG VolumeId;\n    ULONG BitmapGranularity;\n    ULONG BitmapBytes;       /* bytes that follow this header */\n    ULONGLONG SequenceAtSwap;",
	} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("header layout changed; update the decoders:\n%s", want)
		}
	}
	b := make([]byte, VolumeInfoBytes)
	le := binary.LittleEndian
	le.PutUint32(b[0:], ABIVersion)
	le.PutUint32(b[4:], 3)
	le.PutUint32(b[12:], 65536)
	le.PutUint64(b[16:], 1<<30)
	le.PutUint64(b[48:], 2)
	v, err := DecodeVolumeInfo(b)
	if err != nil || v.VolumeID != 3 || v.BitmapGranularity != 65536 || v.VolumeBytes != 1<<30 || v.RecordsDropped != 2 {
		t.Fatalf("%+v %v", v, err)
	}
	m := make([]byte, BitmapHeaderBytes+2)
	le.PutUint32(m[0:], ABIVersion)
	le.PutUint32(m[8:], 65536)
	le.PutUint32(m[12:], 2)
	m[BitmapHeaderBytes] = 0b0000_0110
	bm, err := DecodeBitmap(m)
	if err != nil || !bm.Covers(65536, 2*65536) || bm.Covers(0, 1) || bm.Covers(3*65536, 1) {
		t.Fatalf("%+v %v", bm, err)
	}
}
