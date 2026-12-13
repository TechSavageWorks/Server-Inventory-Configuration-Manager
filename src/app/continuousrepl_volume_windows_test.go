//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

// This is a test-only consumer of a completed, explicitly sealed trial.
// The driver and its control handle never enter the application process.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
	lab "serverinventory/tests/volumelab"
)

func TestContinuousReplicationVolumeLab(t *testing.T) {
	if *labStage != "volume" {
		t.Skip("requires an explicitly staged disposable volume pair")
	}
	guest := "SIMM909-SRC"
	if *labRole == "target" {
		guest = "SIMM909-DST"
	}
	trialOK(t, lab.CheckGuest(guest))
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_VOLUME_TRIAL") != *labEpoch {
		t.Fatal("unexpected volume trial")
	}
	src, dst, code := labGuestSettings(t)
	dir := trialDir(t, *labRole == "target")
	want, image, err := lab.Reference(*labEpoch)
	trialOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if *labRole == "target" {
		ln, identity := labListen(t, dst, code)
		receiveVolumeTrial(t, ctx, dir, want, image, ln, src, identity)
		return
	}
	client, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
	trialOK(t, err)
	defer client.client.CloseIdleConnections()
	deliverVolumeTrial(t, ctx, dir, want, client)
}

func receiveVolumeTrial(t *testing.T, ctx context.Context, dir string, want cr.Position, image []byte, ln net.Listener, src netip.Addr, identity *vmReceiverIdentity) {
	id := want.Stream
	dst, err := cr.CreateTarget(dir, id, 1<<20)
	trialOK(t, err)
	defer dst.Close()
	var firstProof []byte
	repeated := false
	after := func(p cr.Progress, proof []byte) (bool, error) {
		if p.Applied == 1 {
			if len(proof) == 0 {
				return false, errors.New("missing record proof")
			}
			if firstProof == nil {
				firstProof = bytes.Clone(proof)
			} else if !repeated && bytes.Equal(firstProof, proof) {
				repeated = true
			} else {
				return false, errors.New("unexpected first receipt")
			}
		}
		if p.Applied > 1 && !repeated {
			return false, errors.New("missing redelivery")
		}
		return p.Applied == lab.Records && p.Paused && p.PauseGeneration == 3, nil
	}
	trialOK(t, serveTrial(ctx, ln, src, identity, &streamTestHandler{id: id, target: dst}, after))
	trialOK(t, dst.Close())
	reopened, err := cr.OpenTarget(dir, id)
	trialOK(t, err)
	defer reopened.Close()
	got, tip, err := reopened.FixtureImage()
	trialOK(t, err)
	p, err := reopened.Progress()
	trialOK(t, err)
	if !bytes.Equal(got, image) || tip != want || !p.Paused || p.PauseGeneration != 3 || p.AppliedCursor != want.Cursor {
		t.Fatal("target did not reconstruct the independent writer and flush chain")
	}
	t.Logf("receiver reopened paused at %d, exact retry, chain=%x, volume SHA256=%x", tip.Cursor, tip.Digest, sha256.Sum256(got[:lab.WindowSize]))
}

func deliverVolumeTrial(t *testing.T, ctx context.Context, dir string, want cr.Position, client *replTargetClient) {
	id := want.Stream
	// The source publishes this marker only after raw readback and reopen.
	marker, err := os.ReadFile(filepath.Join(dir, "sealed.bin"))
	trialOK(t, err)
	seed, err := os.ReadFile(filepath.Join(dir, "seed.bin"))
	trialOK(t, err)
	if !bytes.Equal(marker, want.Digest[:]) || !bytes.Equal(seed, lab.Baseline()) {
		t.Fatal("missing or stale source evidence")
	}
	q, err := cr.OpenBufferedSource(dir, id)
	trialOK(t, err)
	defer q.Close()
	tip, err := q.InputHead()
	trialOK(t, err)
	p, err := q.Progress()
	trialOK(t, err)
	if tip != want || !p.Paused || p.PauseGeneration != 1 || p.Applied != 0 {
		t.Fatal("expected a fresh paused capture")
	}
	attempted := 0
	send := func(ctx context.Context, r cr.Record) ([]byte, error) {
		attempted++
		return trialPost(ctx, client, streamTestRequest{Stream: id, Action: "deliver", Record: r})
	}
	if _, err = q.Drain(ctx, send); !errors.Is(err, cr.ErrPaused) || attempted != 0 {
		t.Fatal("paused source attempted delivery")
	}
	control := func(action string, generation uint64) {
		_, err := trialPost(ctx, client, streamTestRequest{Stream: id, Action: action, Generation: generation})
		trialOK(t, err)
	}
	control("pause", 1)
	control("resume", 2)
	trialOK(t, q.SetPaused(id, 2, false))
	raw, err := trialPost(ctx, client, streamTestRequest{Stream: id, Action: "seed", Image: seed})
	trialOK(t, err)
	proof, err := id.VerifySeedReply(raw)
	trialOK(t, err)
	trialOK(t, q.ConfirmSeed(proof))

	dropped := errors.New("lab discarded the first peer receipt")
	count, err := q.Drain(ctx, func(ctx context.Context, r cr.Record) ([]byte, error) {
		if _, err := send(ctx, r); err != nil {
			return nil, err
		}
		return nil, dropped
	})
	if count != 0 || !errors.Is(err, dropped) {
		t.Fatalf("first delivery %d: %v", count, err)
	}
	trialOK(t, q.Close())
	reopened, err := cr.OpenBufferedSource(dir, id)
	trialOK(t, err)
	defer reopened.Close()
	before, err := reopened.Progress()
	trialOK(t, err)
	if before.Applied != 0 {
		t.Fatal("receipt lost but sender advanced")
	}
	confirmed, err := reopened.Drain(ctx, send)
	trialOK(t, err)
	if confirmed != lab.Records || attempted != lab.Records+1 {
		t.Fatalf("wrong receipt count %d/%d", confirmed, attempted)
	}
	trialOK(t, reopened.SetPaused(id, 3, true))
	control("pause", 3)
	trialOK(t, reopened.Close())
	final, err := cr.OpenBufferedSource(dir, id)
	trialOK(t, err)
	defer final.Close()
	progress, err := final.Progress()
	trialOK(t, err)
	head, err := final.InputHead()
	trialOK(t, err)
	if head != want || progress.AppliedCursor != want.Cursor || !progress.Paused || progress.PauseGeneration != 3 {
		t.Fatal("wrong final source cursor or pause state")
	}
	t.Logf("source reopened paused at %d, attempts=%d confirmed=%d chain=%x", head.Cursor, attempted, confirmed, head.Digest)
}
