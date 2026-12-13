//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

// This is a test-only consumer of a completed, explicitly sealed trial.
// The driver and its control handle never enter the application process.
import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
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
	ntfs := *labStage == "ntfs-volume"
	if *labStage != "volume" && !ntfs {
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
	dir := trialDir(t, *labRole == "target" || ntfs)
	var want cr.Position
	var image []byte
	if ntfs {
		want, image = stageNTFSTrial(t, dir)
	} else {
		var err error
		want, image, err = lab.Reference(*labEpoch)
		trialOK(t, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if *labRole == "target" {
		receiveVolumeTrial(t, ctx, dir, want, image, src, dst, code, ntfs)
		return
	}
	client, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
	trialOK(t, err)
	defer client.client.CloseIdleConnections()
	deliverVolumeTrial(t, ctx, dir, want, client, ntfs)
}

// Copy only the paused source queues for delivery. The other VM receives
// only a sealed manifest and compressed baseline through PowerShell Direct.
// Neither guest reads an offline replica or takes a path over the network.
func stageNTFSTrial(t *testing.T, dir string) (cr.Position, []byte) {
	t.Helper()
	base := filepath.Join(os.TempDir(), "simm909-"+*labEpoch+"-ntfs")
	if *labRole == "target" {
		base += "-seed"
	}
	info, err := os.Lstat(base)
	trialOK(t, err)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("expected private NTFS input directory")
	}
	read := func(name string, limit int64) []byte {
		path := filepath.Join(base, name)
		f, err := os.Lstat(path)
		trialOK(t, err)
		if !f.Mode().IsRegular() || f.Size() <= 0 || f.Size() > limit {
			t.Fatal("invalid staged NTFS file")
		}
		data, err := os.ReadFile(path)
		trialOK(t, err)
		return data
	}
	s, err := lab.DecodeNTFSSeal(*labEpoch, read("image.seal", 4096))
	trialOK(t, err)
	if *labRole == "target" {
		files, err := os.ReadDir(base)
		trialOK(t, err)
		if len(files) != 2 {
			t.Fatal("destination staging must contain only the seal and baseline")
		}
		return s.Tip, read("frozen.gz", 32<<20)
	}
	for name, size := range map[string]int64{"capture.head": 32, "capture.crq": 4096 + lab.NTFSHistory, "source.crq": 4096 + 64<<10} {
		data := read(name, size)
		if int64(len(data)) != size {
			t.Fatal("truncated NTFS source queue")
		}
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		trialOK(t, err)
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		trialOK(t, err)
		trialOK(t, closeErr)
	}
	return s.Tip, nil
}

func receiveVolumeTrial(t *testing.T, ctx context.Context, dir string, want cr.Position, image []byte, src, target netip.Addr, code string, ntfs bool) {
	id := want.Stream
	capacity := int64(1 << 20)
	if ntfs {
		capacity = lab.NTFSHistory
	}
	dst, err := cr.CreateTarget(dir, id, capacity)
	trialOK(t, err)
	defer dst.Close()
	if ntfs {
		// InstallSeed checks the exact length and independently rereads
		// the digest before the listener can return a seed confirmation.
		b := bytes.NewReader(image)
		z, err := gzip.NewReader(b)
		trialOK(t, err)
		defer z.Close()
		z.Multistream(false)
		_, err = dst.InstallSeed(id, io.MultiReader(z, bytes.NewReader(make([]byte, 8))))
		trialOK(t, err)
		if b.Len() != 0 {
			t.Fatal("extraneous compressed seed data")
		}
		trialOK(t, dst.SetPaused(id, 1, true))
	}
	ln, identity := labListen(t, target, code)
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
		return p.Applied == want.Cursor && p.Paused && p.PauseGeneration == 3, nil
	}
	trialOK(t, serveTrial(ctx, ln, src, identity, &streamTestHandler{id: id, target: dst}, after))
	trialOK(t, dst.Close())
	reopened, err := cr.OpenTarget(dir, id)
	trialOK(t, err)
	defer reopened.Close()
	p, err := reopened.Progress()
	trialOK(t, err)
	if !repeated || !p.Paused || p.PauseGeneration != 3 || p.AppliedCursor != want.Cursor ||
		p.CapturedCursor != want.Cursor || p.Pending || p.Phase != cr.Streaming {
		t.Fatal("receiver pause, retry or boundary mismatch")
	}
	if ntfs {
		// TestReceivedNTFS replays this closed target journal independently.
		t.Logf("NTFS receiver reopened paused at %d, exact retry", p.AppliedCursor)
		return
	}
	got, tip, err := reopened.FixtureImage()
	trialOK(t, err)
	if !bytes.Equal(got, image) || tip != want {
		t.Fatal("target did not reconstruct the independent writer and flush chain")
	}
	t.Logf("receiver reopened paused at %d, exact retry, chain=%x, volume SHA256=%x", tip.Cursor, tip.Digest, sha256.Sum256(got[:lab.WindowSize]))
}

func deliverVolumeTrial(t *testing.T, ctx context.Context, dir string, want cr.Position, client *replTargetClient, ntfs bool) {
	id := want.Stream
	seed := streamTestRequest{Stream: id, Action: "confirm"}
	if !ntfs {
		var err error
		seed.Action = "seed"
		seed.Image, err = lab.SealedSeed(dir, want)
		trialOK(t, err)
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
	raw, err := trialPost(ctx, client, seed)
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
	if confirmed != want.Cursor || uint64(attempted) != want.Cursor+1 {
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
