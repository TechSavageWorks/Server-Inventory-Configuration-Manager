//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"sync"
	"testing"
	"time"
)

// A synthetic block device. Only the loopback test creates a listener.
// No disk, share, role, service, or Hyper-V operation is performed here.
type tripGuardedBlock struct {
	*vmMemoryDevice
	mu                                   sync.Mutex
	reads                                map[int64]int
	shared, drift, shortWrite, stopFlush bool
	short, fail                          int
}

func (b *tripGuardedBlock) ReadAt(p []byte, off int64) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reads[off]++
	if b.fail == b.reads[off] {
		return 0, errors.New("synthetic read error")
	}
	n, e := b.vmMemoryDevice.ReadAt(p, off)
	if b.short == b.reads[off] {
		return n - 1, io.EOF
	}
	return n, e
}
func (b *tripGuardedBlock) WriteAt(p []byte, off int64) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.shortWrite {
		return b.vmMemoryDevice.WriteAt(p[:len(p)-1], off)
	}
	return b.vmMemoryDevice.WriteAt(p, off)
}
func (b *tripGuardedBlock) guardedRead() bool { return !b.shared }
func (b *tripGuardedBlock) checkReadGuard() error {
	if b.drift || b.closed || b.shared {
		return errors.New("reservation changed")
	}
	return nil
}
func (b *tripGuardedBlock) Flush() error {
	if b.stopFlush {
		return errors.New("flush failed")
	}
	return nil
}

func tripOpenGuarded(t *testing.T, shared bool) (*vmRawSink, *tripGuardedBlock, *vmCopyState) {
	t.Helper()
	ctx := context.Background()
	folder := t.TempDir()
	dev := &tripGuardedBlock{vmMemoryDevice: &vmMemoryDevice{data: make([]byte, 2560), id: "single"}, reads: map[int64]int{}, shared: shared}
	data := bytes.Repeat([]byte{3}, len(dev.data))
	_, err := vmCopyTo(ctx, &vmBytesSource{name: "source", data: data}, newVMRawSink(dev, folder, false), vmCopyOptions{ChunkSize: 1024, Verify: true, Round: "first"})
	if err != nil {
		t.Fatal(err)
	}
	s := newVMRawSink(dev, folder, false)
	state, resumed, err := s.Open("source", dev.Size(), 1024)
	if err != nil || !resumed || !state.Complete {
		t.Fatal("seed failed", err)
	}
	if err = s.Checkpoint(state); err != nil {
		t.Fatal(err)
	}
	dev.reads = map[int64]int{}
	t.Cleanup(func() { s.Close() })
	return s, dev, state
}

func TestP7FinalReadAndFallback(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(strconv.FormatBool(shared), func(t *testing.T) {
			s, d, state := tripOpenGuarded(t, shared)
			ctx := context.Background()
			if err := s.beginFinalRead(ctx, state); err != nil {
				t.Fatal(err)
			}
			if !shared {
				<-s.review.done
			}
			for _, i := range []int{0, 2} {
				part := bytes.Repeat([]byte{byte(i)}, int(vmChunkLength(state, i)))
				state.Hashes[i] = vmOrderedHash(part)
				if _, err := s.Write(i, part, state.Hashes[i]); err != nil {
					t.Fatal(err)
				}
			}
			state.Passes++
			state.Round = "second"
			if err := s.Checkpoint(state); err != nil {
				t.Fatal(err)
			}
			v, e := s.Finish(ctx, state, true)
			if e != nil || v.RawRead == nil || !v.Verified || !v.Complete || v.RawRead.Concurrent == shared || v.RawRead.Checked != 3 {
				t.Fatal("full comparison missing", e)
			}
			count := 2
			if shared {
				count = 1
			}
			if d.reads[1024] != 1 || d.reads[0] != count || d.reads[2048] != count || v.RawRead.Rechecked != 2*(count-1) {
				t.Fatal("unexpected read set", d.reads)
			}
			saved, e := loadVMRawRecord(s.path)
			if e != nil || !saved.Verified || !saved.Complete || saved.RawRead != nil {
				t.Fatal("incorrect saved evidence", e)
			}
		})
	}
}

func TestP7StopsBeforeAcceptingTheCopy(t *testing.T) {
	for _, which := range []string{"drift", "unexpected-EOF", "late-short", "early-read-error", "stale", "corruption", "dirty-corruption", "lost-flush", "no-verify", "cancel", "short-write", "duplicate", "close"} {
		t.Run(which, func(t *testing.T) {
			s, d, state := tripOpenGuarded(t, false)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch which {
			case "unexpected-EOF":
				d.short = 1
			case "late-short":
				d.short = 2
			case "early-read-error":
				d.fail = 1
			case "corruption":
				d.data[2300] ^= 42
			case "stale":
				state.Complete = false
			}
			err := s.beginFinalRead(ctx, state)
			if which == "stale" {
				if err == nil {
					t.Fatal("incomplete seed")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if which == "close" {
				if err = s.Close(); err != nil {
					t.Fatal(err)
				}
				select {
				case <-s.review.done:
				default:
					t.Fatal("reader still active")
				}
				return
			}
			<-s.review.done
			switch which {
			case "lost-flush":
				d.stopFlush = true
			case "drift":
				d.drift = true
			case "cancel":
				cancel()
			case "dirty-corruption", "late-short", "short-write", "duplicate":
				d.shortWrite = which == "short-write"
				p := bytes.Repeat([]byte{7}, 1024)
				hash := vmOrderedHash(p)
				_, err = s.Write(0, p, hash)
				if d.shortWrite {
					if !errors.Is(err, io.ErrShortWrite) {
						t.Fatal("ignored short write")
					}
				} else if err != nil {
					t.Fatal(err)
				}
				state.Hashes[0] = hash
				if which == "dirty-corruption" {
					d.data[0] ^= 1
				}
				if which == "duplicate" {
					if _, err = s.Write(0, p, hash); err == nil {
						t.Fatal("replayed write")
					}
				}
			}
			if _, err = s.Finish(ctx, state, which != "no-verify"); err == nil || s.record.Verified {
				t.Fatal("accepted unsafe read")
			}
			saved, e := loadVMRawRecord(s.path)
			if e != nil || saved.Verified || saved.Complete {
				t.Fatal("incorrect durable evidence", e)
			}
		})
	}
}

func TestP7ReceiverVerifiedRound(t *testing.T) {
	t.Run("isolated", func(t *testing.T) { tripReceiverCase(t, true) })
	t.Run("ordinary", func(t *testing.T) { tripReceiverCase(t, false) })
}
func tripReceiverCase(t *testing.T, media bool) {
	ctx := context.Background()
	size := 2*vmCopyChunkSize + 512
	data := bytes.Repeat([]byte{19}, size)
	d := &tripGuardedBlock{vmMemoryDevice: &vmMemoryDevice{data: make([]byte, size), id: "private"}, reads: map[int64]int{}}
	open := func() (vmBlockDevice, error) { d.closed = false; return d, nil }
	disk := vmReceiverDisk{Device: "unit", Name: "disk-0", Label: "test", Size: int64(size), SectorSize: 512, open: open, openForCheck: open}
	cfg := vmReceiverConfig{Records: t.TempDir(), Disks: []vmReceiverDisk{disk}}
	if media {
		cfg.LeavePE = func() error { return errors.New("unexpected power") }
	} else {
		cfg.Disks[0].openForCheck = nil
	}
	r, e := startVMReceiverWith("127.0.0.1:0", cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Stop()
	client := func(id string) *vmRemoteSink {
		s, err := newVMRemoteSink(ctx, "127.0.0.1:"+strconv.Itoa(r.Port()), r.Thumbprint(), r.Code(), "disk-0")
		if err != nil {
			t.Fatal(err)
		}
		s.Owner, s.finalDevice, s.singleAttempt, s.retries = "one", id, true, 1
		return s
	}
	src := &vmBytesSource{name: "test", data: data}
	if _, err := vmCopyTo(ctx, src, client(""), vmCopyOptions{Round: "initial"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"wrong", "rescan", "live", "fixed", "no-owner"} {
		if !media && bad != "wrong" {
			continue
		}
		s := client("unit")
		switch bad {
		case "wrong":
			s.finalDevice = "other"
		case "rescan":
			s.Rescan = true
		case "live":
			s.Live = true
		case "fixed":
			s.Fixed = true
		case "no-owner":
			s.Owner = ""
		}
		if _, _, e = s.Open("test", int64(size), vmCopyChunkSize); e == nil {
			t.Fatal("incompatible session", bad)
		}
	}
	s := client("unit")
	s.openSource = "test"
	if s.reopen() == nil || s.reopens != 0 {
		t.Fatal("session replay")
	}
	data[1]++
	data[size-1]++
	out, err := vmCopyTo(ctx, src, s, vmCopyOptions{Round: "final", Verify: true, VerifyWritten: true})
	if err != nil {
		t.Fatal(err)
	}
	v := out.State
	if !v.Verified || !v.Complete || !bytes.Equal(data, d.data) {
		t.Fatal("copy did not verify")
	}
	if !media {
		if v.RawRead != nil || s.measuredFinal {
			t.Fatal("ordinary receiver opted in")
		}
		return
	}
	if !s.measuredFinal || v.RawRead == nil || !v.RawRead.Concurrent || v.RawRead.Checked != 3 || v.RawRead.Rechecked != 2 || !bytes.Equal(data, d.data) {
		t.Fatal("bad readback", v.RawRead)
	}
}

func TestP7ImmediatePortInspection(t *testing.T) {
	now := time.Now()
	h := tripHost{Observer: tripObserver{ID: "test", State: "Running"}, SourcePath: "left", TargetPath: "right"}
	r := rvRecord{ID: "a", Access: &clientAccess{Version: 8, State: "test-" + accessOriginal}}
	makeView := func() tripPortInspection {
		return tripPortInspection{at: now, run: "a", host: h, seen: nativeHash(h), record: nativeHash(r)}
	}
	v := makeView()
	if _, err := v.take(now, "a", h.key(), "test", r, r); err != nil {
		t.Fatal(err)
	}
	if _, err := v.take(now, "a", h.key(), "test", r, r); err == nil {
		t.Fatal("reuse")
	}
	for _, what := range []string{"old", "future", "changed", "version", "hardware", "different", "window", "pending"} {
		cur := rvRecord{ID: r.ID, Access: &clientAccess{Version: 8, State: r.Access.State}}
		view := makeView()
		run, window, hardware := "a", "test", h.key()
		switch what {
		case "old":
			view.at = now.Add(-6 * time.Second)
		case "future":
			view.at = now.Add(time.Second)
		case "changed":
			view.host.Observer.State = "Off"
		case "version":
			cur.Access.Version++
		case "hardware":
			hardware = "other"
		case "different":
			run = "b"
		case "window":
			window = "closed"
		case "pending":
			cur.Access.Pending = "another"
		}
		if _, err := view.take(now, run, hardware, window, r, cur); err == nil || !view.at.IsZero() {
			t.Fatal("invalid observation", what)
		}
	}
}

func TestP7JoinHoldsForBoth(t *testing.T) {
	a, b := make(chan struct{}), make(chan struct{})
	one, two := errors.New("inventory"), errors.New("observer")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := tripJoinChecks(ctx, true, func() error {
		close(a)
		select {
		case <-b:
			return one
		case <-ctx.Done():
			return ctx.Err()
		}
	}, func() error {
		close(b)
		select {
		case <-a:
			return two
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if !errors.Is(err, one) || !errors.Is(err, two) || ctx.Err() != nil {
		t.Fatal(err)
	}
	cancel()
	deny := func() error { t.Fatal("read on cancellation"); return nil }
	if !errors.Is(tripJoinChecks(ctx, true, deny, deny), context.Canceled) {
		t.Fatal("lost cancellation")
	}
}
