//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
	lab "serverinventory/tests/volumelab"
)

// Only the paired application histories get an additional stalled receipt,
// a second disconnect and paced catch-up. Both ends choose independently
// from their pinned proof. There are no external rate or delay settings.
type backlogProfile struct {
	rate   int64
	hold   time.Duration
	middle uint64
}

func jointBacklog(t *testing.T, id cr.Stream, count uint64) backlogProfile {
	t.Helper()
	leg := 0
	switch *labStage {
	case "joint-debit":
	case "joint-credit":
		leg = 1
	default:
		return backlogProfile{}
	}
	_, proof := jointReference(t, *labEpoch, *labRole == "target")
	s := proof.Members[leg]
	if s.Tip.Stream != id || s.Tip.Cursor != count || id.Seed.Cursor != 0 {
		t.Fatal("wrong backlog stream")
	}
	if proof.Applications == "" {
		return backlogProfile{}
	}
	if count < 6 {
		t.Fatal("history too short for two retries")
	}
	if s.Crash != nil {
		return backlogProfile{192 << 10, 5 * time.Second, count / 2}
	}
	return backlogProfile{768 << 10, 2 * time.Second, count / 2}
}

type receiptStall struct {
	backlogProfile
	last        uint64
	outstanding []byte
	repeats     int
	delayed     time.Duration
}

func (s *receiptStall) observe(ctx context.Context, p cr.Progress, proof []byte) error {
	if s.rate == 0 || p.Applied == 0 || p.Paused {
		return nil
	}
	if p.PauseGeneration != 2 || p.Pending || len(proof) == 0 {
		return cr.ErrReconcile
	}
	if s.outstanding != nil {
		if p.Applied != s.last || !bytes.Equal(s.outstanding, proof) {
			return cr.ErrReconcile
		}
		s.outstanding = nil
		s.repeats++
		return nil
	}
	if p.Applied != s.last+1 {
		return cr.ErrReconcile
	}
	s.last = p.Applied
	if s.last == 1 || s.last == s.middle {
		s.outstanding = bytes.Clone(proof)
	}
	if s.last == 1 {
		// This runs after Target.Apply has committed and before the
		// supervisor sends the proof to the source.
		start := time.Now()
		timer := time.NewTimer(s.hold)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			s.delayed = time.Since(start)
		}
	}
	return nil
}

func measuredBacklog(t *testing.T, q *cr.BufferedSource, want cr.Position, remaining uint64) cr.SourceBacklog {
	t.Helper()
	s, err := q.Backlog()
	trialOK(t, err)
	if s.Head != want || s.Records() != remaining || s.Capture.CapacityBytes != lab.NTFSHistory ||
		s.Delivery.CapacityBytes != 64<<10 || (s.PayloadBytes() == 0) != (remaining == 0) ||
		s.Delivery.StoredBytes+s.Capture.StoredBytes != s.PayloadBytes()+int64(remaining)*36 {
		t.Fatal("wrong record count, bytes or ring limits")
	}
	return s
}

func (p backlogProfile) catchUp(t *testing.T, ctx context.Context, q *cr.BufferedSource, dir string, want cr.Position,
	client *replTargetClient, send cr.Sender, initial cr.SourceBacklog, first time.Duration) uint64 {
	t.Helper()
	outstanding := measuredBacklog(t, q, want, want.Cursor)
	if first < p.hold-time.Millisecond*25 || initial.PayloadBytes() != outstanding.PayloadBytes() ||
		!initial.Paused || initial.PauseGeneration != 1 || outstanding.Paused || outstanding.PauseGeneration != 2 ||
		outstanding.Delivery.Records == 0 || outstanding.Capture.Records == 0 {
		t.Fatal("first withheld receipt or backlog changed")
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	discard := errors.New("lost middle receipt")
	var checkpoint cr.SourceBacklog
	var retry cr.Record
	firstPart, err := q.DrainPaced(ctx, p.rate, func(ctx context.Context, r cr.Record) ([]byte, error) {
		raw, e := send(ctx, r)
		if e != nil || r.Sequence != p.middle {
			return raw, e
		}
		if _, e = r.VerifyReply(raw); e != nil {
			return nil, e
		}
		retry = r
		checkpoint = measuredBacklog(t, q, want, want.Cursor-p.middle+1)
		client.client.CloseIdleConnections()
		return nil, discard
	})
	if !errors.Is(err, discard) || firstPart.ConfirmedRecords != p.middle-1 || firstPart.InitialBacklog != want.Cursor ||
		firstPart.FinalBacklog != checkpoint.Records() || firstPart.AttemptedBytes != firstPart.ConfirmedBytes+uint64(len(retry.Payload)) ||
		firstPart.ConfirmedBytes+uint64(checkpoint.PayloadBytes()) != uint64(initial.PayloadBytes()) {
		t.Fatalf("wrong accounting before midstream reopen: %v", err)
	}
	trialOK(t, q.Close())
	resumed, err := cr.OpenBufferedSource(dir, want.Stream)
	trialOK(t, err)
	defer resumed.Close()
	if measuredBacklog(t, resumed, want, checkpoint.Records()) != checkpoint {
		t.Fatal("midstream prefix changed on reopen")
	}
	repeated := false
	second, err := resumed.DrainPaced(ctx, p.rate, func(ctx context.Context, r cr.Record) ([]byte, error) {
		if !repeated {
			if r.Sequence != p.middle || r.Digest != retry.Digest || !bytes.Equal(r.Payload, retry.Payload) {
				return nil, cr.ErrReconcile
			}
			repeated = true
		}
		return send(ctx, r)
	})
	trialOK(t, err)
	elapsed := time.Since(start)
	waiting := firstPart.Waiting + second.Waiting
	total := firstPart.AttemptedBytes + second.AttemptedBytes
	if !repeated || second.InitialBacklog != checkpoint.Records() || second.FinalBacklog != 0 ||
		second.ConfirmedRecords != checkpoint.Records() || second.ConfirmedBytes != uint64(checkpoint.PayloadBytes()) ||
		second.AttemptedBytes != second.ConfirmedBytes || firstPart.ConfirmedBytes+second.ConfirmedBytes != uint64(initial.PayloadBytes()) ||
		elapsed < waiting || elapsed+25*time.Millisecond < time.Duration(int64(total)*int64(time.Second)/p.rate) {
		t.Fatal("catch-up duration, retry or byte accounting mismatch")
	}
	measuredBacklog(t, resumed, want, 0)
	trialOK(t, resumed.Close())
	trialOK(t, ctx.Err())
	if elapsed > 90*time.Second {
		t.Fatal("paced catch-up exceeded the 90-second lab budget")
	}
	t.Logf("application backlog records=%d bytes=%d capture=%d delivery=%d stall_ns=%d retry_at=%d remaining_bytes=%d rate=%d paced_attempted=%d waiting_ns=%d catchup_ns=%d",
		want.Cursor, initial.PayloadBytes(), outstanding.Capture.StoredBytes, outstanding.Delivery.StoredBytes, first.Nanoseconds(),
		p.middle, checkpoint.PayloadBytes(), p.rate, total, waiting.Nanoseconds(), elapsed.Nanoseconds())
	return firstPart.ConfirmedRecords + second.ConfirmedRecords
}
