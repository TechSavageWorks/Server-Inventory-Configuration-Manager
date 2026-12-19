//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// x/sys may mark the Windows entry points noescape. A goroutine stack can
// move between submission and completion. On the pinned Go 1.20 toolchain,
// construct the packet out of line so it stays on the nonmoving heap.
// Keep it alive, along with the separate heap buffer, through completion.
type asyncPacket struct {
	windows.Overlapped
	ignored uint32
}

//go:noinline
func newPacket() (*asyncPacket, error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	return &asyncPacket{Overlapped: windows.Overlapped{HEvent: event}}, nil
}

// Each request owns a distinct manual-reset event. For pending I/O, wait
// for the event before reading the completion packet. Ignore the byte count
// passed to the initiating API. The Go race-enabled wrappers require a
// non-nil pointer there even on an asynchronous handle.
func completedBytes(h windows.Handle, op *windows.Overlapped, submitted error) (uint32, error) {
	if submitted == windows.ERROR_IO_PENDING {
		status, err := windows.WaitForSingleObject(op.HEvent, windows.INFINITE)
		if err != nil || status != windows.WAIT_OBJECT_0 {
			// Reap the request before releasing the buffer on a wait error.
			var ignored uint32
			_ = windows.GetOverlappedResult(h, op, &ignored, true)
			return 0, fmt.Errorf("overlapped wait %#x: %v", status, err)
		}
	} else if submitted != nil {
		return 0, submitted
	}
	var done uint32
	err := windows.GetOverlappedResult(h, op, &done, false)
	return done, err
}

func volumeCtl(h windows.Handle, code uint32, out []byte, async bool) (uint32, error) {
	if !async {
		return ctl(h, code, nil, out)
	}
	packet, err := newPacket()
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(packet.HEvent)
	// The caller may have its extent array on its own stack.
	result := make([]byte, len(out))
	var data *byte
	if len(result) > 0 {
		data = &result[0]
	}
	err = windows.DeviceIoControl(h, code, nil, 0, data, uint32(len(result)), &packet.ignored, &packet.Overlapped)
	n, err := completedBytes(h, &packet.Overlapped, err)
	copy(out, result)
	runtime.KeepAlive(packet)
	return n, err
}

type pendingIO struct {
	block []byte
	op    *asyncPacket
	err   error
}

func (p *pendingIO) begin(h windows.Handle, offset int, write bool) {
	if offset < rawBase || offset >= rawLimit || len(p.block) == 0 || len(p.block) > rawLimit-offset || len(p.block)%sector != 0 || offset%sector != 0 {
		p.err = errors.New("outside asynchronous fixture")
		return
	}
	p.op, p.err = newPacket()
	if p.err != nil {
		return
	}
	p.op.Offset = uint32(offset)
	if write {
		p.err = windows.WriteFile(h, p.block, &p.op.ignored, &p.op.Overlapped)
	} else {
		p.err = windows.ReadFile(h, p.block, &p.op.ignored, &p.op.Overlapped)
	}
}

func (p *pendingIO) finish(h windows.Handle) error {
	defer runtime.KeepAlive(p)
	if p.op == nil {
		return p.err
	}
	defer windows.CloseHandle(p.op.HEvent)
	done, err := completedBytes(h, &p.op.Overlapped, p.err)
	if err != nil || done != uint32(len(p.block)) {
		return fmt.Errorf("asynchronous transfer %d/%d: %v (submitted %v, status %#x, information %d)",
			done, len(p.block), err, p.err, p.op.Internal, p.op.InternalHigh)
	}
	return nil
}

// Issue from one locked handle without waiting for the first request.
// The disk can complete the two writes serially even on an overlapped file.
func TestRawConcurrency(t *testing.T) {
	rawConcurrency(t, arm)
}

func TestRawPointConcurrency(t *testing.T) {
	rawConcurrency(t, armRawPoints)
}

func rawConcurrency(t *testing.T, action uint32) {
	v := openRawMode(t, true)
	const block = 128 << 10
	var conflicts, serialized int
	for i := 0; i < 32; i++ {
		overlap := i%2 == 1
		second := block
		if overlap {
			second = 0
		}
		v.do(t, action, 0)
		a, b := &pendingIO{block: pattern(block, i*2+1)}, &pendingIO{block: pattern(block, i*2+2)}
		a.begin(v.h, rawBase, true)
		b.begin(v.h, rawBase+second, true)
		// Always reap both IRPs before closing the handle or a test failure.
		errA, errB := a.finish(v.h), b.finish(v.h)
		fail(t, errors.Join(errA, errB))
		state := v.do(t, query, 0)
		if state.mode == lost {
			if !overlap || state.loss != 3 || state.pending != 0 {
				t.Fatalf("unexpected gap %s", state)
			}
			conflicts++
			v.reject(t, encode(v.key, peek, 0), replyBytes+chunkBytes)
			v.reject(t, encode(v.key, markPoint, state.tail), replyBytes)
			v.reject(t, encode(v.key, seal, 0), replyBytes)
			v.do(t, reset, 0)
			continue
		}
		if overlap {
			serialized++
		}
		if action == arm {
			v.do(t, seal, 0)
		}
		replay := make([]byte, block+second)
		for n := uint64(1); n <= state.tail; n++ {
			r := v.receive(t)
			if r.flags&dataFlag == 0 || r.offset < rawBase || r.offset > uint64(rawBase+len(replay)-len(r.payload)) {
				t.Fatalf("unexpected asynchronous fragment %s", r)
			}
			copy(replay[r.offset-rawBase:], r.payload)
		}
		if action == armRawPoints {
			v.reject(t, encode(v.key, markPoint, state.tail), replyBytes)
			v.reject(t, encode(v.key, seal, 0), replyBytes)
			flushPoint(t, v, state.tail, 0)
			v.do(t, seal, 0)
		}
		disk := &pendingIO{block: aligned(len(replay))}
		disk.begin(v.h, rawBase, false)
		fail(t, disk.finish(v.h))
		if !bytes.Equal(disk.block, replay) {
			t.Fatal("accepted ambiguous order")
		}
		if overlap {
			if !bytes.Equal(replay, a.block) && !bytes.Equal(replay, b.block) {
				t.Fatal("unreported torn write")
			}
		} else if !bytes.Equal(replay[:block], a.block) || !bytes.Equal(replay[block:], b.block) {
			t.Fatal("lost disjoint write")
		}
		v.do(t, reset, 0)
	}
	t.Logf("16 disjoint pairs, overlapping pairs serialized=%d explicitly lost=%d", serialized, conflicts)
}

// The child exits without running any Go cleanups. A new reader must see
// a failed epoch and cannot resume or acknowledge its contents.
func TestReaderProcessExit(t *testing.T) {
	assertGuest(t, "SIMM909-SRC")
	if os.Getenv("SIMM_EXIT_READER") == "child" {
		v := openSource(t)
		v.require(t, off)
		v.do(t, arm, 0)
		os.Exit(37)
	}
	exe, err := os.Executable()
	fail(t, err)
	cmd := exec.Command(exe, "-test.run=^TestReaderProcessExit$")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "SIMM_EXIT_READER=child")
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 37 {
		t.Fatalf("child: %v %s", err, out)
	}
	v := openSource(t)
	r := v.require(t, lost)
	if r.loss != 7 {
		t.Fatalf("unexpected exit status %s", r)
	}
	v.reject(t, encode(v.key, peek, 0), replyBytes+chunkBytes)
	v.do(t, reset, 0)
	v.require(t, off)
}
