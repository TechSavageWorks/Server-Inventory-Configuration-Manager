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

func volumeCtl(h windows.Handle, code uint32, out []byte, async bool) (uint32, error) {
	if !async {
		return ctl(h, code, nil, out)
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)
	op := &windows.Overlapped{HEvent: event}
	var data *byte
	if len(out) > 0 {
		data = &out[0]
	}
	var n uint32
	err = windows.DeviceIoControl(h, code, nil, 0, data, uint32(len(out)), &n, op)
	if err == windows.ERROR_IO_PENDING {
		err = windows.GetOverlappedResult(h, op, &n, true)
	}
	runtime.KeepAlive(out)
	return n, err
}

type pendingIO struct {
	block []byte
	op    windows.Overlapped
	done  uint32
	err   error
}

func (p *pendingIO) begin(h windows.Handle, offset int, write bool) {
	if offset < rawBase || offset >= rawLimit || len(p.block) == 0 || len(p.block) > rawLimit-offset || len(p.block)%sector != 0 || offset%sector != 0 {
		p.err = errors.New("outside asynchronous fixture")
		return
	}
	p.op.Offset = uint32(offset)
	p.op.HEvent, p.err = windows.CreateEvent(nil, 1, 0, nil)
	if p.err != nil {
		return
	}
	if write {
		p.err = windows.WriteFile(h, p.block, &p.done, &p.op)
	} else {
		p.err = windows.ReadFile(h, p.block, &p.done, &p.op)
	}
}

func (p *pendingIO) finish(h windows.Handle) error {
	defer runtime.KeepAlive(p)
	if p.op.HEvent != 0 {
		defer windows.CloseHandle(p.op.HEvent)
	}
	if p.err == windows.ERROR_IO_PENDING || p.err == nil {
		p.err = windows.GetOverlappedResult(h, &p.op, &p.done, true)
	}
	if p.err != nil || p.done != uint32(len(p.block)) {
		return fmt.Errorf("asynchronous transfer %d/%d: %v", p.done, len(p.block), p.err)
	}
	return nil
}

// Issue from one locked handle without waiting for the first request.
// The disk can complete the two writes serially even on an overlapped file.
func TestRawConcurrency(t *testing.T) {
	v := openRawMode(t, true)
	const block = 128 << 10
	var conflicts, serialized int
	for i := 0; i < 32; i++ {
		overlap := i%2 == 1
		second := block
		if overlap {
			second = 0
		}
		v.do(t, arm, 0)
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
			v.do(t, reset, 0)
			continue
		}
		if overlap {
			serialized++
		}
		sealedState := v.do(t, seal, 0)
		replay := make([]byte, block+second)
		for n := uint64(1); n <= sealedState.tail; n++ {
			r := v.receive(t)
			if r.flags&dataFlag == 0 || r.offset < rawBase || r.offset > uint64(rawBase+len(replay)-len(r.payload)) {
				t.Fatalf("unexpected asynchronous fragment %s", r)
			}
			copy(replay[r.offset-rawBase:], r.payload)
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
