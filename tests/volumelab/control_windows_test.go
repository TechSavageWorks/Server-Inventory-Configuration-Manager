//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Independent wire decoder. Keep this executable out of ordinary test runs
// and check both Hyper-V identity and live partition geometry before use.
const (
	ioctlLab     = 0x9090e424
	extents      = 0x00560000
	lockVolume   = 0x00090018
	unlockVolume = 0x0009001c
	commandBytes = 40
	replyBytes   = 88
	chunkBytes   = 16384
)

const (
	query = iota + 1
	arm
	peek
	ack
	seal
	reset
	peekAt
	unsupported
	readDirty
	armParallelFlushes
	armPoints
	markPoint
	armRawPoints
	dsmSummary
	armTrimPoints
	readTrim
	beginTrim
	rearmDirty
)
const (
	off = iota
	active
	sealed
	lost
)
const (
	dataFlag = 1 << iota
	flushFlag
	firstFlag
	lastFlag
	pagingFlag
	throughFlag
	uncertainFlag
)

var le = binary.LittleEndian

type identity struct {
	instance [16]byte
	epoch    uint64
}
type reply struct {
	identity
	mode                         uint32
	ack, tail, seq, offset       uint64
	flags, loss, pending, detail uint32
	payload                      []byte
}

func (r reply) String() string {
	return fmt.Sprintf("mode=%d epoch=%d ack=%d tail=%d seq=%d offset=%d bytes=%d flags=%#x loss=%d pending=%d detail=%#x",
		r.mode, r.epoch, r.ack, r.tail, r.seq, r.offset, len(r.payload), r.flags, r.loss, r.pending, r.detail)
}

func fail(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertGuest(t *testing.T, guest string) {
	t.Helper()
	if os.Getenv("SIMM_VOLUME_LAB") == "" {
		t.Skip("requires a disposable SIMM909 guest")
	}
	fail(t, CheckGuest(guest))
}

func manageVolume(t *testing.T, enable bool) {
	t.Helper()
	var tok windows.Token
	fail(t, windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok))
	defer tok.Close()
	var p windows.Tokenprivileges
	p.PrivilegeCount = 1
	fail(t, windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr("SeManageVolumePrivilege"), &p.Privileges[0].Luid))
	if enable {
		p.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	}
	fail(t, windows.AdjustTokenPrivileges(tok, false, &p, 0, nil, nil))
}

func ctl(h windows.Handle, code uint32, in, out []byte) (uint32, error) {
	var a, b *byte
	if len(in) > 0 {
		a = &in[0]
	}
	if len(out) > 0 {
		b = &out[0]
	}
	var n uint32
	err := windows.DeviceIoControl(h, code, a, uint32(len(in)), b, uint32(len(out)), &n, nil)
	return n, err
}

func openVolume(t *testing.T, async, rawWriter bool) windows.Handle {
	t.Helper()
	return openScratch(t, async, rawWriter, false)
}

// Both slots are fixed. Neither the volume path nor the control name can
// be supplied by the operator. Opening Y also requires its own fresh GUID.
func openScratch(t *testing.T, async, rawWriter, second bool) windows.Handle {
	t.Helper()
	assertGuest(t, "SIMM909-SRC")
	drive, disk := "X:", uint32(1)
	id := os.Getenv("SIMM_SCRATCH_GUID")
	if second {
		drive, disk = "Y:", 2
		id = os.Getenv("SIMM_SECOND_GUID")
		if strings.EqualFold(id, os.Getenv("SIMM_SCRATCH_GUID")) {
			t.Fatal("second partition must be distinct")
		}
	}
	if len(id) != 38 || id[0] != '{' || id[37] != '}' {
		t.Fatal("expected disposable partition GUID")
	}
	var path [128]uint16
	fail(t, windows.GetVolumeNameForVolumeMountPoint(windows.StringToUTF16Ptr(drive+"\\"), &path[0], uint32(len(path))))
	if !strings.EqualFold(windows.UTF16ToString(path[:]), "\\\\?\\Volume"+id+"\\") {
		t.Fatal("scratch volume changed")
	}
	manageVolume(t, true)
	flags := uint32(windows.FILE_FLAG_NO_BUFFERING | windows.FILE_FLAG_WRITE_THROUGH)
	if async {
		flags |= windows.FILE_FLAG_OVERLAPPED
	}
	access := uint32(windows.GENERIC_READ)
	if rawWriter {
		access |= windows.GENERIC_WRITE
	}
	h, err := windows.CreateFile(windows.StringToUTF16Ptr("\\\\.\\"+drive), access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, flags, 0)
	fail(t, err)
	var x [32]byte
	n, err := volumeCtl(h, extents, x[:], async)
	if err != nil || n != 32 || le.Uint32(x[:]) != 1 || le.Uint32(x[8:]) != disk || le.Uint64(x[16:]) != 24<<20 || le.Uint64(x[24:]) != scratchBytes {
		windows.CloseHandle(h)
		t.Fatalf("unexpected scratch extents %x (%d, %v)", x, n, err)
	}
	return h
}

type volume struct {
	h, ctrl windows.Handle
	key     identity
	second  bool
}

func (v *volume) close() {
	if v.ctrl != windows.InvalidHandle {
		windows.CloseHandle(v.ctrl)
		v.ctrl = windows.InvalidHandle
	}
	if v.h != windows.InvalidHandle {
		windows.CloseHandle(v.h)
		v.h = windows.InvalidHandle
	}
}

func openSource(t *testing.T) *volume {
	t.Helper()
	return openSourceMode(t, false, false)
}

func openSourceMode(t *testing.T, async, rawWriter bool) *volume {
	t.Helper()
	return openMember(t, async, rawWriter, false)
}

func openMember(t *testing.T, async, rawWriter, second bool) *volume {
	t.Helper()
	v := &volume{h: openScratch(t, async, rawWriter, second), ctrl: windows.InvalidHandle, second: second}
	t.Cleanup(v.close)
	v.openReader(t)
	return v
}

func (v *volume) openReader(t *testing.T) {
	t.Helper()
	assertGuest(t, "SIMM909-SRC")
	var err error
	name := "\\\\.\\Simm909VolumeLab"
	if v.second {
		name += "Y"
	}
	v.ctrl, err = windows.CreateFile(windows.StringToUTF16Ptr(name), windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	fail(t, err)
	r := v.do(t, query, 0)
	v.key = r.identity
}

func encode(k identity, op uint32, sequence uint64) []byte {
	b := make([]byte, commandBytes)
	le.PutUint32(b, 1)
	le.PutUint32(b[4:], op)
	copy(b[8:], k.instance[:])
	le.PutUint64(b[24:], k.epoch)
	le.PutUint64(b[32:], sequence)
	return b
}

func (v *volume) do(t *testing.T, op uint32, seq uint64) reply {
	t.Helper()
	result, err := v.request(op, seq)
	if err != nil {
		if op == ack || op == peek || op == peekAt {
			r := v.do(t, query, 0)
			t.Logf("reader stopped at %s", r)
			if r.mode == lost && r.loss == 6 && r.identity == v.key {
				v.logControls(t)
			}
		}
		t.Fatalf("control %d sequence %d: %v", op, seq, err)
	}
	return result
}

// Return errors to a caller doing a durable admission. It must have the
// opportunity to record reconciliation before the test stops.
func (v *volume) request(op uint32, seq uint64) (reply, error) {
	buf := make([]byte, replyBytes+chunkBytes)
	n, err := ctl(v.ctrl, ioctlLab, encode(v.key, op, seq), buf)
	if err != nil {
		return reply{}, err
	}
	if n < replyBytes || n > uint32(len(buf)) || le.Uint32(buf) != 1 || le.Uint32(buf[84:]) != depth || le.Uint32(buf[64:]) != n-replyBytes {
		return reply{}, fmt.Errorf("bad response header size=%d", n)
	}
	r := reply{mode: le.Uint32(buf[4:]), ack: le.Uint64(buf[32:]), tail: le.Uint64(buf[40:]),
		seq: le.Uint64(buf[48:]), offset: le.Uint64(buf[56:]), flags: le.Uint32(buf[68:]),
		loss: le.Uint32(buf[72:]), pending: le.Uint32(buf[76:]), detail: le.Uint32(buf[80:]), payload: buf[replyBytes:n]}
	copy(r.instance[:], buf[8:24])
	r.epoch = le.Uint64(buf[24:])
	want := r.ack + 1
	if op == peekAt {
		want = seq
	}
	if r.instance == ([16]byte{}) || r.mode > lost || (r.mode == lost) != (r.loss != 0) || r.ack > r.tail || r.tail-r.ack > depth ||
		(r.seq != 0 && ((op != peek && op != peekAt) || r.seq != want || r.seq <= r.ack || r.seq-r.ack > 64 || r.seq > r.tail)) ||
		(r.seq == 0 && ((op != unsupported && op != readDirty && op != dsmSummary && op != readTrim && len(r.payload) != 0) || r.flags != 0 || r.offset != 0)) ||
		(op == readTrim && !validTrimMap(r)) ||
		(op == dsmSummary && (r.mode != lost || r.loss != 6 || r.detail != storageDSM || !validDsmInfo(r.payload))) ||
		(op == readDirty && (r.mode != lost || (r.loss != 1 && r.loss != 3) || r.pending != 0 ||
			len(r.payload) != 8+mapBytes || le.Uint64(r.payload) == 0)) ||
		(op == unsupported && (r.mode != lost || r.loss != 6 || len(r.payload) < 4 || len(r.payload) > 16*4 ||
			len(r.payload)%4 != 0 || le.Uint32(r.payload) != r.detail)) {
		return reply{}, fmt.Errorf("inconsistent reply %s", r)
	}
	if op == arm || op == armParallelFlushes || op == armPoints || op == armRawPoints || op == armTrimPoints || op == rearmDirty {
		if r.mode != active || r.instance != v.key.instance || r.epoch != v.key.epoch+1 || r.tail != 0 {
			return reply{}, fmt.Errorf("arm %s", r)
		}
		v.key = r.identity
	} else if op != query && r.identity != v.key {
		return reply{}, fmt.Errorf("session changed")
	}
	return r, nil
}

func (v *volume) reject(t *testing.T, cmd []byte, outSize int) {
	t.Helper()
	if n, err := ctl(v.ctrl, ioctlLab, cmd, make([]byte, outSize)); err == nil || n != 0 {
		t.Fatalf("unexpected control success %d, %v", n, err)
	}
}

func (v *volume) logControls(t *testing.T) {
	t.Helper()
	v.reject(t, encode(v.key, unsupported, 0), replyBytes)
	list := v.do(t, unsupported, 0).payload
	for len(list) > 0 {
		t.Logf("unsupported volume control %#x", le.Uint32(list))
		list = list[4:]
	}
}

func (v *volume) require(t *testing.T, mode uint32) reply {
	t.Helper()
	r := v.do(t, query, 0)
	if r.mode != mode || r.identity != v.key || r.pending != 0 {
		if r.mode == lost && r.loss == 6 && r.identity == v.key && mode == active {
			v.logControls(t)
		}
		t.Fatalf("wanted idle mode %d, got %s", mode, r)
	}
	return r
}

// Inspect a failed experiment after the writer and reader have exited.
// Do not reset the device or make the partial journal publishable.
func TestNTFSLossStatus(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	gap := v.require(t, lost)
	t.Logf("capture failed %s", gap)
	for _, op := range []uint32{peek, seal, arm, armParallelFlushes, armPoints, markPoint, readDirty} {
		v.reject(t, encode(v.key, op, 0), replyBytes+chunkBytes)
	}
	v.reject(t, encode(v.key, ack, gap.ack+1), replyBytes)
	inspectPrefix(t, epoch, gap)
}

func TestVolumeControl(t *testing.T) {
	v := openSource(t)
	initial := v.require(t, off)
	t.Logf("initial %s", initial)
	cmd := encode(v.key, query, 0)
	manageVolume(t, false)
	v.reject(t, cmd, replyBytes)
	manageVolume(t, true)
	v.reject(t, cmd[:commandBytes-1], replyBytes)
	v.reject(t, cmd, replyBytes-1)
	cmd[0]++
	v.reject(t, cmd, replyBytes)
	v.reject(t, encode(v.key, 99, 0), replyBytes)
	v.reject(t, encode(v.key, unsupported, 0), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, armParallelFlushes, 1), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, readDirty, 0), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, peek, 0), replyBytes)
	v.do(t, arm, 0)
	v.reject(t, encode(v.key, armParallelFlushes, 0), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, readDirty, 0), replyBytes+chunkBytes)
	v.reject(t, encode(initial.identity, seal, 0), replyBytes)
	v.reject(t, encode(v.key, reset, 0), replyBytes)
	v.reject(t, encode(v.key, ack, 1), replyBytes)
	if r := v.do(t, peek, 0); r.seq != 0 {
		t.Fatalf("expected empty head %s", r)
	}
	v.do(t, seal, 0)
	v.reject(t, encode(v.key, readDirty, 0), replyBytes+chunkBytes)
	v.require(t, sealed)
	v.do(t, reset, 0)
	t.Logf("final %s", v.require(t, off))
}
