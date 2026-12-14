//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

// Test-only consumers for the disposable pair. The driver control
// handle stays with the separate capture process, including during live
// delivery. No volume request or path is accepted over the connection.
import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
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

func TestContinuousReplicationLiveVolume(t *testing.T) {
	if *labStage != "live-point" && *labStage != "live-gap" && *labStage != "live-retry" {
		t.Skip("requires a live disposable pair")
	}
	who := "SIMM909-SRC"
	if *labRole == "target" {
		who = "SIMM909-DST"
	}
	trialOK(t, lab.CheckGuest(who))
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_VOLUME_TRIAL") != *labEpoch ||
		!regexp.MustCompile("^[0-9a-f]{32}$").MatchString(*labEpoch) {
		t.Fatal("unexpected live trial")
	}
	src, dst, code := labGuestSettings(t)
	dir := trialDir(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Minute)
	defer cancel()
	if *labRole == "target" {
		liveVolumeTarget(t, ctx, src, dst, dir, code)
		return
	}
	client, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
	trialOK(t, err)
	defer client.client.CloseIdleConnections()
	liveVolumeSource(t, ctx, client, dir)
}

// Management stages only the compressed starting image and its small
// descriptor. There is no final cursor or expected file at this point.
func liveSeed(t *testing.T, ctx context.Context, dir, name string) (lab.PointSeed, []byte) {
	t.Helper()
	path := filepath.Join(dir, name)
	for {
		_, err := os.Lstat(path)
		if !os.IsNotExist(err) {
			trialOK(t, err)
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for seed")
		case <-time.After(200 * time.Millisecond):
		}
	}
	st, err := os.Lstat(dir)
	trialOK(t, err)
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		t.Fatal("unexpected seed directory")
	}
	entry, err := os.Lstat(path)
	trialOK(t, err)
	if !entry.Mode().IsRegular() || entry.Size() <= 0 || entry.Size() > 4096 {
		t.Fatal("bad point descriptor")
	}
	b, err := os.ReadFile(path)
	trialOK(t, err)
	s, err := lab.DecodePointSeed(*labEpoch, b)
	trialOK(t, err)
	if s.Stream.Volume != "ntfs-points" {
		t.Fatal("wrong live stream")
	}
	return s, b
}

func liveVolumeTarget(t *testing.T, ctx context.Context, src, dst netip.Addr, dir, code string) {
	t.Helper()
	ln, identity := labListen(t, dst, code)
	staged := filepath.Join(os.TempDir(), "simm909-"+*labEpoch+"-ntfs-seed")
	seed, marker := liveSeed(t, ctx, staged, "point.seed")
	entries, err := os.ReadDir(staged)
	trialOK(t, err)
	path := filepath.Join(staged, "frozen.gz")
	info, err := os.Lstat(path)
	trialOK(t, err)
	if len(entries) != 2 || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 32<<20 {
		t.Fatal("expected only the compressed seed and descriptor")
	}
	b, err := os.ReadFile(path)
	trialOK(t, err)
	data := bytes.NewReader(b)
	z, err := gzip.NewReader(data)
	trialOK(t, err)
	defer z.Close()
	z.Multistream(false)
	id := seed.Stream
	q, err := cr.CreateTarget(dir, id, lab.NTFSHistory)
	trialOK(t, err)
	defer q.Close()
	h := sha256.New()
	_, err = q.InstallSeed(id, io.MultiReader(io.TeeReader(z, h), bytes.NewReader(make([]byte, 8))))
	trialOK(t, err)
	trialOK(t, z.Close())
	if data.Len() != 0 || !bytes.Equal(h.Sum(nil), seed.Before[:]) {
		t.Fatal("extraneous or incorrect initial image")
	}
	trialOK(t, q.SetPaused(id, 1, true))
	// Write this only after the destination has installed and checked
	// the starting bytes. The operator returns it through PowerShell Direct.
	trialOK(t, os.WriteFile(filepath.Join(dir, "paired.ready"), marker, 0600))

	var last uint64
	var proof []byte
	requests := 0
	repeated := false
	gap := *labStage == "live-gap"
	retry := *labStage == "live-retry"
	var interrupted []byte
	reconnected := false
	after := func(p cr.Progress, receipt []byte) (bool, error) {
		requests++
		switch {
		case requests <= 3:
			generation := uint64(2)
			if requests == 1 {
				generation = 1
			}
			if p.Applied != 0 || p.Paused != (requests == 1) || p.PauseGeneration != generation || (len(receipt) != 0) != (requests == 3) {
				return false, cr.ErrPhase
			}
		case p.Paused:
			if p.PauseGeneration != 3 || p.Applied != last || last == 0 || repeated == gap || len(receipt) != 0 || retry != reconnected {
				return false, cr.ErrSequence
			}
			return true, nil
		case p.PauseGeneration != 2 || repeated || len(receipt) == 0:
			return false, cr.ErrPhase
		case p.Applied == last+1:
			// Apply has already committed. Abort the actual HTTP exchange
			// before any status or proof goes out. The next connection must
			// yield the identical proof before a new sequence is accepted.
			if retry && p.Applied == 6 {
				if interrupted == nil {
					interrupted = bytes.Clone(receipt)
					panic(http.ErrAbortHandler)
				}
				if !bytes.Equal(receipt, interrupted) {
					return false, cr.ErrReconcile
				}
				reconnected = true
			}
			last = p.Applied
			proof = bytes.Clone(receipt)
		case !gap && p.Applied == last && bytes.Equal(receipt, proof):
			// A retry is only valid at the very end. There must be no
			// further data before the final Pause.
			repeated = true
		default:
			return false, cr.ErrSequence
		}
		return false, nil
	}
	trialOK(t, serveTrial(ctx, ln, src, identity, &streamTestHandler{id: id, target: q}, after))
	trialOK(t, q.Close())
	reopened, err := cr.OpenTarget(dir, id)
	trialOK(t, err)
	defer reopened.Close()
	p, err := reopened.Progress()
	trialOK(t, err)
	if !p.Paused || p.PauseGeneration != 3 || p.AppliedCursor != last || p.CapturedCursor != last || p.Pending || p.Phase != cr.Streaming {
		t.Fatal("unexpected live receiver state")
	}
	t.Logf("provisional live receiver paused at %d, repeated final receipt %t, no acceptance marker", last, repeated)
	if retry {
		t.Log("receiver reproduced committed proof 6 after connection loss")
	}
}

func liveVolumeSource(t *testing.T, ctx context.Context, client *replTargetClient, dir string) {
	t.Helper()
	name := os.Getenv("SIMM_VOLUME_READER")
	if !regexp.MustCompile("^volume[0-9]{3,5}[.]test[.]exe$").MatchString(name) {
		t.Fatal("unexpected capture executable")
	}
	exe := filepath.Join(os.TempDir(), name)
	info, err := os.Lstat(exe)
	trialOK(t, err)
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 32<<20 {
		t.Fatal("invalid reader file")
	}
	b, err := os.ReadFile(exe)
	trialOK(t, err)
	sum := sha256.Sum256(b)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), os.Getenv("SIMM_VOLUME_READER_HASH")) {
		t.Fatal("reader hash mismatch")
	}
	// No pairing input is inherited. The helper's standard error is
	// reserved for framed requests. Its verbose test log goes to stdout.
	child := exec.CommandContext(ctx, exe, "-test.v", "-test.timeout=13m", "-test.run=^TestLivePointCapture$")
	child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	child.Dir = os.TempDir()
	child.Env = append(os.Environ(), "SIMM_POINT_WIRE="+*labStage)
	input, err := child.StdinPipe()
	trialOK(t, err)
	output, err := child.StderrPipe()
	trialOK(t, err)
	var log bytes.Buffer
	child.Stdout = &log
	trialOK(t, child.Start())
	waited := false
	defer func() {
		input.Close()
		if !waited {
			output.Close()
			_ = child.Wait()
		}
		t.Log(log.String())
	}()
	pipe := bufio.NewReaderSize(output, lab.PointPacketLimit)
	var id cr.Stream
	var last uint64
	finished := false
	for i := uint64(1); ; i++ {
		var req lab.PointRequest
		err := lab.ReadPointPacket(pipe, &req)
		if errors.Is(err, io.EOF) {
			break
		}
		trialOK(t, err)
		if finished || req.Number != i || i > 2054 {
			t.Fatal("invalid capture request sequence")
		}
		var post streamTestRequest
		if i == 1 {
			seed, _ := liveSeed(t, ctx, dir, "paired.ready")
			id = seed.Stream
		}
		if req.Stream != id || (req.Action == "deliver") != (req.Record != nil) {
			t.Fatal("wrong live identity or message shape")
		}
		post.Stream = id
		switch {
		case i == 1 && req.Action == "start":
			post.Action, post.Generation = "pause", 1
		case i == 2 && req.Action == "resume":
			post.Action, post.Generation = "resume", 2
		case i == 3 && req.Action == "confirm":
			post.Action = "confirm"
		case i > 3 && req.Action == "deliver":
			if req.Record.Stream != id || req.Record.Sequence == 0 || (req.Record.Sequence != last+1 && req.Record.Sequence != last) {
				t.Fatal("unexpected capture sequence")
			}
			if req.Record.Sequence == last {
				client.client.CloseIdleConnections()
			}
			last = req.Record.Sequence
			post.Action, post.Record = "deliver", *req.Record
		case i > 4 && req.Action == "finish":
			post.Action, post.Generation = "pause", 3
			finished = true
		default:
			t.Fatal("unexpected capture action")
		}
		proof, err := trialPost(ctx, client, post)
		if *labStage == "live-retry" && post.Action == "deliver" && post.Record.Sequence == 6 {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, syscall.WSAECONNRESET) {
				t.Fatalf("expected aborted connection after commit, got %v", err)
			}
			client.client.CloseIdleConnections()
			time.Sleep(2 * time.Second)
			proof, err = trialPost(ctx, client, post)
			trialOK(t, err)
			t.Log("retried record 6 over a fresh connection after two seconds")
		}
		trialOK(t, err)
		trialOK(t, lab.WritePointPacket(input, lab.PointResponse{Number: i, Proof: proof}))
	}
	input.Close()
	result := child.Wait()
	waited = true
	trialOK(t, result)
	if !finished || !strings.Contains(log.String(), "--- PASS: TestLivePointCapture ") || strings.Contains(log.String(), "--- SKIP:") {
		t.Fatal("live capture did not complete")
	}
	t.Logf("source bridge closed at %d", last)
}
