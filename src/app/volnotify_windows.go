package main

import (
	"context"
	"encoding/binary"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// The source gives a hint only. A wake cannot acknowledge a write, change
// the saved cursor or select files. The normal reader checks journal and
// volume identities, continuity and scope again before a target can copy.
var vsNotifySlots = make(chan struct{}, 16)

func vsNotifyChanges(parent context.Context, req vsJournalRequest) (vsJournalReply, error) {
	var out vsJournalReply
	if !replSnapDrive.MatchString(req.Drive) || req.Since.Next <= 0 || len(req.Since.ID) != 25 || req.Since.ID[8] != '-' {
		return out, errVSJournal
	}
	id, err := strconv.ParseUint(req.Since.ID[9:], 16, 64)
	if err != nil {
		return out, errVSJournal
	}
	select {
	case vsNotifySlots <- struct{}{}:
		defer func() { <-vsNotifySlots }()
	default:
		return out, nil // fall back to scheduled journal reads under load
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	name, err := windows.UTF16PtrFromString("\\\\.\\" + strings.ToUpper(req.Drive) + ":")
	if err != nil {
		return out, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return out, err
	}
	defer windows.CloseHandle(h)
	out.Wake, err = vsNotifyWait(ctx, h, id, req.Since.Next)
	return out, err
}

// Windows can retain each pointer until an overlapped request completes.
// Keep the complete operation off the movable goroutine stack, including
// the byte count. The pool also bounds allocation churn on busy volumes.
type vsNotifyIO struct {
	op  windows.Overlapped
	in  [40]byte
	buf [64 << 10]byte
	n   uint32
}

var vsNotifyPool = sync.Pool{New: func() any { return new(vsNotifyIO) }}

// Wait for new NTFS records without spinning or opening the files. The
// driver's Timeout is ignored for overlapped handles. Cancel and drain
// the specific operation before freeing any of its buffers or the event.
func vsNotifyWait(ctx context.Context, h windows.Handle, id uint64, start int64) (bool, error) {
	if ctx.Err() != nil {
		return false, nil
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(event)
	io := vsNotifyPool.Get().(*vsNotifyIO)
	defer vsNotifyPool.Put(io)
	io.op = windows.Overlapped{HEvent: event}
	io.in, io.n = [40]byte{}, 0
	op, in, buf := &io.op, io.in[:], io.buf[:]
	binary.LittleEndian.PutUint64(in[:], uint64(start))
	binary.LittleEndian.PutUint32(in[8:], 0xffffffff)
	binary.LittleEndian.PutUint64(in[24:], 1)
	binary.LittleEndian.PutUint64(in[32:], id)
	err = windows.DeviceIoControl(h, replFsctlReadUsnJournal, &in[0], 40, &buf[0], uint32(len(buf)), &io.n, op)
	if err == windows.ERROR_IO_PENDING {
		for {
			state, e := windows.WaitForSingleObject(event, 200)
			if e != nil || ctx.Err() != nil {
				_ = windows.CancelIoEx(h, op)
				_ = windows.GetOverlappedResult(h, op, &io.n, true)
				return false, e
			}
			if state == windows.WAIT_OBJECT_0 {
				break
			}
		}
		err = windows.GetOverlappedResult(h, op, &io.n, true)
	}
	if err != nil {
		return false, err
	}
	return io.n > 8 && io.n <= uint32(len(buf)) && int64(binary.LittleEndian.Uint64(buf)) > start, nil
}

type vsSignalReader interface {
	fileJournal(context.Context, vsJournalRequest) (vsJournalReply, error)
}

// Stop the other long waits on the first signal. Old agents ignore Notify
// and return ordinary journal replies. Never treat those as wake signals.
func vsAwaitSignal(parent context.Context, r vsSignalReader, requests []vsJournalRequest) bool {
	ctx, cancel := context.WithTimeout(parent, 22*time.Second)
	defer cancel()
	signals := make(chan bool, len(requests))
	var wg sync.WaitGroup
	for _, req := range requests {
		wg.Add(1)
		go func(req vsJournalRequest) {
			defer wg.Done()
			reply, err := r.fileJournal(ctx, req)
			signals <- err == nil && reply.Wake
		}(req)
	}
	defer wg.Wait()
	for range requests {
		select {
		case <-ctx.Done():
			return false
		case fired := <-signals:
			if fired {
				cancel()
				return parent.Err() == nil
			}
		}
	}
	return false
}

// At most one window owns a target's watch. Re-check all the eligibility
// rules on each wake. A burst of writes produces one coalesced sweep.
// The ordinary 30 second scheduler continues independently.
func (a *application) vsWatchWindow(ctx context.Context) {
	end := time.Now().Add(27 * time.Second)
	for ctx.Err() == nil {
		if !a.serviceMode {
			if _, running := a.localTargetServiceClient(); running {
				return
			}
		}
		a.vsWatchSweep(ctx)
		if time.Until(end) < 4*time.Second || ctx.Err() != nil {
			return
		}
		plan := a.vsPlanCopy()
		if plan == nil || !plan.Watch || a.vsCuttingOver(plan) {
			return
		}
		var reqs []vsJournalRequest
		for _, p := range plan.Pairs {
			status := p.WatchStatus
			if !vsWatchCandidate(plan, p, time.Now()) || status == nil || !(status.Mode == "idle" || status.Mode == "deferred" && status.Observed > 0) {
				continue
			}
			cursor := vsWatchPosition(p)
			cursor.Scope = ""
			reqs = append(reqs, vsJournalRequest{Drive: p.Letter, Since: cursor, Notify: true})
			if len(reqs) == 8 {
				break
			}
		}
		if len(reqs) == 0 {
			return
		}
		raw, _ := a.vsSnapReader()
		reader, ok := raw.(vsSignalReader)
		if !ok {
			return
		}
		wait, cancel := context.WithDeadline(ctx, end.Add(-3*time.Second))
		fired := vsAwaitSignal(wait, reader, reqs)
		cancel()
		if !fired {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}
