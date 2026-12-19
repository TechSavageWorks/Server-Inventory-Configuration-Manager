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
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	cr "serverinventory/internal/continuousrepl"
	lab "serverinventory/tests/volumelab"
)

// Separate sessions deliberately leave a durable half-transfer between
// guest processes. Neither the first receipt nor a matching cursor can
// authorize a paired recovery point.
func TestVolumePairTransport(t *testing.T) {
	leg := 0
	switch *labStage {
	case "pair-debit":
	case "pair-credit":
		leg = 1
	default:
		t.Skip("requires the disposable two-volume fixture")
	}
	receiver := *labRole == "target"
	guest := "SIMM909-SRC"
	if receiver {
		guest = "SIMM909-DST"
	}
	trialOK(t, lab.CheckGuest(guest))
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_VOLUME_TRIAL") != *labEpoch {
		t.Fatal("unexpected transfer trial")
	}
	src, dst, code := labGuestSettings(t)
	root := trialDir(t, receiver && leg == 0)
	pair, err := lab.TransferReference(*labEpoch)
	trialOK(t, err)
	tip := pair[leg].Tip
	dir := filepath.Join(root, tip.Stream.Volume)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if !receiver {
		trialOK(t, lab.CheckTransferInput(root, *labEpoch, leg))
		client, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
		trialOK(t, err)
		defer countSoakTraffic(t, client)()
		start := time.Now()
		deliverVolumeTrial(t, ctx, dir, tip, client, false)
		trialOK(t, lab.CheckTransferInput(root, *labEpoch, leg+1))
		if leg == 0 && lab.CheckTransferInput(root, *labEpoch, 2) == nil {
			t.Fatal("partial delivery passed the source gate")
		}
		t.Logf("paired source %s confirmed at %d in %s", tip.Stream.Volume, tip.Cursor, time.Since(start))
		return
	}
	trialOK(t, os.Mkdir(dir, 0700))
	target, err := cr.CreateTarget(dir, tip.Stream, 1<<20)
	trialOK(t, err)
	defer target.Close()
	reopened := receiveVolumeHistory(t, ctx, dir, target, tip.Stream, tip.Cursor, src, dst, code)
	image, got, err := reopened.FixtureImage()
	trialOK(t, err)
	if got != tip || sha256.Sum256(image) != pair[leg].ImageDigest {
		t.Fatal("receiver differs from independent account history")
	}
	trialOK(t, reopened.Close())
	err = lab.InspectTransfer(root, *labEpoch)
	if leg == 0 {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing credit must block pair validation: %v", err)
		}
		t.Log("paired receiver withheld incomplete transfer")
		return
	}
	trialOK(t, err)
	t.Log("paired receiver verified both closed histories and the transaction invariant")
}

func TestContinuousReplicationVolumeLab(t *testing.T) {
	ntfs := *labStage == "ntfs-volume"
	if *labStage != "volume" && *labStage != "rearm-volume" && *labStage != "recovered-volume" && !ntfs {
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
		reference := lab.Reference
		switch *labStage {
		case "rearm-volume":
			reference = lab.RearmReference
		case "recovered-volume":
			reference = lab.RecoveredReference
		}
		var err error
		want, image, err = reference(*labEpoch)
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
		finish := jointReceiverStep(t, "install")
		_, err = dst.InstallSeed(id, io.MultiReader(z, bytes.NewReader(make([]byte, 8))))
		trialOK(t, err)
		if b.Len() != 0 {
			t.Fatal("extraneous compressed seed data")
		}
		trialOK(t, dst.SetPaused(id, 1, true))
		finish()
	}
	reopened := receiveVolumeHistory(t, ctx, dir, dst, id, want.Cursor, src, target, code)
	if ntfs {
		// TestReceivedNTFS replays this closed target journal independently.
		trialOK(t, reopened.Close())
		t.Logf("NTFS receiver reopened paused at %d, exact retry", want.Cursor)
		return
	}
	got, tip, err := reopened.FixtureImage()
	trialOK(t, err)
	if !bytes.Equal(got, image) || tip != want {
		t.Fatal("target did not reconstruct the independent writer and flush chain")
	}
	t.Logf("receiver reopened paused at %d, exact retry, chain=%x, volume SHA256=%x", tip.Cursor, tip.Digest, sha256.Sum256(got[:lab.WindowSize]))
}

func receiveVolumeHistory(t *testing.T, ctx context.Context, dir string, dst *cr.Target, id cr.Stream, count uint64, src, target netip.Addr, code string) *cr.Target {
	t.Helper()
	stall := receiptStall{backlogProfile: jointBacklog(t, id, count)}
	ln, identity := labListen(t, target, code)
	var firstProof []byte
	repeated := false
	after := func(p cr.Progress, proof []byte) (bool, error) {
		if err := stall.observe(ctx, p, proof); err != nil {
			return false, err
		}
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
		return p.Applied == count && p.Paused && p.PauseGeneration == 3, nil
	}
	finish := jointReceiverStep(t, "serve")
	trialOK(t, serveTrial(ctx, ln, src, identity, &streamTestHandler{id: id, target: dst}, after))
	finish()
	if stall.rate != 0 {
		if stall.repeats != 2 || stall.outstanding != nil || stall.last != count || stall.delayed+25*time.Millisecond < stall.hold {
			t.Fatal("incomplete delay or receipt replay")
		}
		t.Logf("application receiver withheld_ns=%d repeated=%d records=%d", stall.delayed.Nanoseconds(), stall.repeats, stall.last)
	}
	trialOK(t, dst.Close())
	finish = jointReceiverStep(t, "reopen")
	reopened, err := cr.OpenTarget(dir, id)
	trialOK(t, err)
	finish()
	t.Cleanup(func() { _ = reopened.Close() })
	p, err := reopened.Progress()
	trialOK(t, err)
	if !repeated || !p.Paused || p.PauseGeneration != 3 || p.AppliedCursor != count ||
		p.CapturedCursor != count || p.Pending || p.Phase != cr.Streaming {
		t.Fatal("receiver pause, retry or boundary mismatch")
	}
	return reopened
}

func deliverVolumeTrial(t *testing.T, ctx context.Context, dir string, want cr.Position, client *replTargetClient, ntfs bool) {
	id := want.Stream
	profile := jointBacklog(t, id, want.Cursor)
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
	var initial cr.SourceBacklog
	if profile.rate != 0 {
		initial = measuredBacklog(t, q, want, want.Cursor)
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
	var first time.Duration
	count, err := q.Drain(ctx, func(ctx context.Context, r cr.Record) ([]byte, error) {
		start := time.Now()
		proof, err := send(ctx, r)
		first = time.Since(start)
		if err != nil {
			return nil, err
		}
		switch *labStage {
		case "rebuild-input", "pair-debit", "pair-credit", "joint-debit", "joint-credit", "joint-seeds", "joint-return":
			if _, err = r.VerifyReply(proof); err != nil {
				return nil, err
			}
			client.client.CloseIdleConnections()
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
	var confirmed uint64
	retries := uint64(1)
	if profile.rate != 0 {
		confirmed = profile.catchUp(t, ctx, reopened, dir, want, client, send, initial, first)
		retries++
		reopened, err = cr.OpenBufferedSource(dir, id)
		trialOK(t, err)
		defer reopened.Close()
	} else {
		confirmed, err = reopened.Drain(ctx, send)
		trialOK(t, err)
	}
	if confirmed != want.Cursor || uint64(attempted) != want.Cursor+retries {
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
	if profile.rate != 0 {
		measuredBacklog(t, final, want, 0)
	}
	t.Logf("source reopened paused at %d, attempts=%d confirmed=%d chain=%x", head.Cursor, attempted, confirmed, head.Digest)
}

// This trial carries only the four inputs to an independent reconstruction.
// The transport uses its own epoch, paused queues and receipt namespace.
// It cannot install a replacement, open a disk or resume an old stream.
func TestVolumeRebuildTransfer(t *testing.T) {
	if *labStage != "rebuild-input" {
		t.Skip("requires an explicitly paired rebuild transfer")
	}
	guest := "SIMM909-SRC"
	if *labRole == "target" {
		guest = "SIMM909-DST"
	}
	trialOK(t, lab.CheckGuest(guest))
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_VOLUME_TRIAL") != *labEpoch {
		t.Fatal("unexpected transfer scope")
	}
	plan, err := lab.PlanRebuildTransfer(*labEpoch, os.Getenv("SIMM_REBUILD_PIN"))
	trialOK(t, err)
	src, dst, code := labGuestSettings(t)
	dir := trialDir(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	id := plan.Stream()
	if *labRole == "target" {
		target, err := cr.CreateTarget(dir, id, lab.RebuildQueueBytes)
		trialOK(t, err)
		defer target.Close()
		_, err = target.InstallSeed(id, bytes.NewReader(plan.Seed()))
		trialOK(t, err)
		trialOK(t, target.SetPaused(id, 1, true))
		history := receiveVolumeHistory(t, ctx, dir, target, id, plan.Count(), src, dst, code)
		tip, err := plan.Extract(history)
		trialOK(t, err)
		trialOK(t, history.Close())
		t.Logf("four inputs staged, paused at %d, exact retry, chain=%x, no replacement receipt", tip.Cursor, tip.Digest)
		return
	}
	q, err := cr.CreateBufferedSource(dir, id, 64<<10, lab.RebuildQueueBytes)
	trialOK(t, err)
	defer q.Close()
	trialOK(t, q.SetPaused(id, 1, true))
	tip, err := plan.Prepare(q)
	trialOK(t, err)
	trialOK(t, q.Close())
	client, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
	trialOK(t, err)
	defer countSoakTraffic(t, client)()
	deliverVolumeTrial(t, ctx, dir, tip, client, true)
}

func TestContinuousReplicationLiveVolume(t *testing.T) {
	profile, soak := lab.RawProfile(*labStage)
	if !soak && *labStage != "live-point" && *labStage != "live-gap" && *labStage != "live-retry" && *labStage != "live-ledger" && !lab.DeleteTrial(*labStage) && !lab.GroupedTrial(*labStage) {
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
	timeout := 14 * time.Minute
	if *labStage == "raw-hour" {
		timeout = 82 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if *labRole == "target" {
		if soak {
			soakTarget(t, ctx, src, dst, dir, code, profile)
			return
		}
		liveVolumeTarget(t, ctx, src, dst, dir, code)
		return
	}
	client, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
	trialOK(t, err)
	defer client.client.CloseIdleConnections()
	if soak {
		defer countSoakTraffic(t, client)()
	}
	liveVolumeSource(t, ctx, client, dir)
}

// Count bytes at the client socket below TLS, including handshakes,
// headers and the duplicate. This excludes TCP/IP framing and PS Direct.
type soakConn struct {
	net.Conn
	read, written *atomic.Uint64
}

func (c *soakConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.read.Add(uint64(n))
	return n, err
}

func (c *soakConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.written.Add(uint64(n))
	return n, err
}

func countSoakTraffic(t *testing.T, client *replTargetClient) func() {
	t.Helper()
	transport := client.client.Transport.(*http.Transport)
	dial := transport.DialContext
	var read, written, connections atomic.Uint64
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		connections.Add(1)
		return &soakConn{c, &read, &written}, nil
	}
	return func() {
		client.client.CloseIdleConnections()
		if read.Load() == 0 || written.Load() == 0 || connections.Load() < 2 {
			t.Error("expected measured TLS traffic and a reconnect")
		}
		t.Logf("source socket written=%d read=%d connections=%d", written.Load(), read.Load(), connections.Load())
	}
}

// No expected capture bytes, cursors or proofs come from the source.
// Both guests derive a bounded workload before opening the stream.
func soakTarget(t *testing.T, ctx context.Context, src, dst netip.Addr, dir, code string, profile lab.RawWorkload) {
	t.Helper()
	want, image, err := profile.Reference(*labEpoch)
	trialOK(t, err)
	id := want.Stream
	q, err := cr.CreateTarget(dir, id, int64(profile.History))
	trialOK(t, err)
	defer q.Close()
	_, err = q.InstallSeed(id, bytes.NewReader(lab.Baseline()))
	trialOK(t, err)
	trialOK(t, q.SetPaused(id, 1, true))
	ln, identity := labListen(t, dst, code)
	h := &streamTestHandler{id: id, target: q, grouped: true}
	var last, held, requests, groups uint64
	var saved []byte
	var replayed bool
	after := func(p cr.Progress, proof []byte) (bool, error) {
		requests++
		if p.Pending || p.Phase != cr.Streaming || p.Applied != p.Captured || p.Applied > want.Cursor {
			return false, cr.ErrPhase
		}
		switch {
		case requests <= 3:
			if p.Applied != 0 || p.Paused != (requests == 1) || (requests == 1 && p.PauseGeneration != 1) || (requests > 1 && p.PauseGeneration != 2) || (requests == 3) != (len(proof) > 0) {
				return false, cr.ErrPhase
			}
		case p.Paused:
			if len(proof) > 0 || p.Applied != last {
				return false, cr.ErrSequence
			}
			if p.PauseGeneration == 3 && last == held && held > 0 && !replayed {
				return false, nil
			}
			if p.PauseGeneration == 5 && last == want.Cursor && replayed {
				return true, nil
			}
			return false, cr.ErrPhase
		case len(proof) == 0:
			if p.PauseGeneration != 4 || held == 0 || held != p.Applied || replayed {
				return false, cr.ErrPhase
			}
		case held != 0 && !replayed:
			if p.PauseGeneration != 4 || p.Applied != held || !bytes.Equal(saved, proof) {
				return false, cr.ErrReconcile
			}
			replayed = true
		default:
			if p.Applied <= last || p.Applied-last > cr.MaxDeliveryGroup || (held == 0 && p.PauseGeneration != 2) || (held > 0 && p.PauseGeneration != 4) {
				return false, cr.ErrSequence
			}
			groups++
			last = p.Applied
			delay := 250 * time.Millisecond
			if held == 0 && last >= lab.SoakHold {
				saved, held = bytes.Clone(proof), last
				delay = 5 * time.Second
			}
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(delay):
			}
		}
		return false, nil
	}
	trialOK(t, serveTrial(ctx, ln, src, identity, h, after))
	trialOK(t, q.Close())
	reopened, err := cr.OpenTarget(dir, id)
	trialOK(t, err)
	defer reopened.Close()
	got, tip, err := reopened.FixtureImage()
	trialOK(t, err)
	p, err := reopened.Progress()
	trialOK(t, err)
	if tip != want || !bytes.Equal(got, image) || !p.Paused || p.PauseGeneration != lab.FinalGeneration(id) || p.AppliedCursor != want.Cursor || p.Pending || !replayed || requests != groups+7 {
		t.Fatal("wrong reopened target, retries or independent image")
	}
	trialOK(t, reopened.Close())
	t.Logf("receiver cursor=%d groups=%d repeated=%d historyBytes=%d sha256=%x chain=%x", tip.Cursor, groups, held, p.StoredBytes, sha256.Sum256(got[:lab.WindowSize]), tip.Digest)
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
	want := "ntfs-points"
	if *labStage == "live-hold" {
		want = "ntfs-hold"
	} else if *labStage == "live-crash" {
		want = "ntfs-crash"
	} else if lab.DeleteTrial(*labStage) {
		want = "ntfs-delete"
	} else if *labStage == "live-ledger" || lab.GroupedTrial(*labStage) {
		want = "ntfs-ledger"
	}
	if s.Stream.Volume != want {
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
	grouped := lab.GroupedTrial(*labStage)
	handler := &streamTestHandler{id: id, target: q, grouped: grouped}
	retry := *labStage == "live-retry" || *labStage == "live-groupretry"
	hold := *labStage == "live-hold"
	var held uint64
	generation := uint64(2)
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
		case hold && p.Paused && p.PauseGeneration == 3:
			if generation != 2 || last == 0 || p.Applied != last || p.Pending || repeated || len(receipt) != 0 {
				return false, cr.ErrSequence
			}
			if err := releasePausedLedger(handler, dir, staged, p, seed); err != nil {
				return false, err
			}
			held, generation = last, 3
		case hold && generation == 3:
			if p.Paused || p.PauseGeneration != 4 || p.Applied != held || p.Pending || len(receipt) != 0 {
				return false, cr.ErrPhase
			}
			generation = 4
		case p.Paused:
			if p.PauseGeneration != lab.FinalGeneration(id) || p.Applied != last || last == 0 || repeated == gap || len(receipt) != 0 || retry != reconnected ||
				(hold && (generation != 4 || held == 0 || held >= last)) {
				return false, cr.ErrSequence
			}
			return true, nil
		case p.PauseGeneration != generation || repeated || len(receipt) == 0:
			return false, cr.ErrPhase
		case p.Applied == last+1 || (grouped && p.Applied > last && p.Applied-last <= cr.MaxDeliveryGroup):
			// Apply has already committed. Abort the actual HTTP exchange
			// before any status or proof goes out. The next connection must
			// yield the identical proof before a new sequence is accepted.
			if retry && !reconnected && ((!grouped && p.Applied == 6) || (grouped && p.Applied > last+1)) {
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
	trialOK(t, serveTrial(ctx, ln, src, identity, handler, after))
	if handler.target == nil || handler.reopenPaused != nil {
		t.Fatal("receiver never reopened")
	}
	trialOK(t, handler.target.Close())
	reopened, err := cr.OpenTarget(dir, id)
	trialOK(t, err)
	defer reopened.Close()
	p, err := reopened.Progress()
	trialOK(t, err)
	if !p.Paused || p.PauseGeneration != lab.FinalGeneration(id) || p.AppliedCursor != last || p.CapturedCursor != last || p.Pending || p.Phase != cr.Streaming {
		t.Fatal("unexpected live receiver state")
	}
	t.Logf("provisional live receiver paused at %d, repeated final receipt %t, no acceptance marker", last, repeated)
	if hold {
		t.Logf("receiver Pause 3 and Resume 4 at %d before final Pause 5 at %d", held, last)
	}
	if retry && grouped {
		t.Log("receiver reproduced the committed group proof after connection loss")
	} else if retry {
		t.Log("receiver reproduced committed proof 6 after connection loss")
	}
}

// serveTrial serializes the pause hook and all subsequent requests. Drop
// the exclusive handle only after its durable Pause, then accept exactly
// the matching Resume against the unchanged original journal.
func releasePausedLedger(h *streamTestHandler, dir, staged string, before cr.Progress, seed lab.PointSeed) error {
	if !h.grouped || h.target == nil || h.reopenPaused != nil || seed.Stream != h.id || h.id.Volume != "ntfs-hold" ||
		!before.Paused || before.PauseGeneration != 3 || before.Pending || before.CapturedCursor != before.AppliedCursor {
		return cr.ErrPhase
	}
	if err := h.target.Close(); err != nil {
		return err
	}
	h.target = nil
	hash := func() ([32]byte, error) {
		var digest [32]byte
		path := filepath.Join(dir, "target.crq")
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != 4096+h.id.Seed.Bytes+before.StoredBytes {
			return digest, cr.ErrReconcile
		}
		f, err := os.Open(path)
		if err != nil {
			return digest, err
		}
		sum := sha256.New()
		n, err := io.Copy(sum, io.LimitReader(f, info.Size()+1))
		if err = errors.Join(err, f.Close()); err != nil || n != info.Size() {
			return digest, cr.ErrReconcile
		}
		copy(digest[:], sum.Sum(nil))
		return digest, nil
	}
	original, err := hash()
	if err != nil {
		return err
	}
	h.reopenPaused = func(generation uint64) (*cr.Target, error) {
		if generation != 4 {
			return nil, cr.ErrPaused
		}
		read := func(name string) ([]byte, error) {
			path := filepath.Join(staged, name)
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 4096 {
				return nil, cr.ErrReconcile
			}
			return os.ReadFile(path)
		}
		meta, err := read("prefix.meta")
		if err != nil {
			return nil, err
		}
		p, err := lab.DecodeLedgerPrefix(h.id.Epoch, meta)
		if err != nil || p.Seed != seed || p.Crash.Cursor != before.AppliedCursor {
			return nil, cr.ErrReconcile
		}
		want, err := p.Confirmation()
		if err != nil {
			return nil, err
		}
		if proof, err := read("prefix.ok"); err != nil || !bytes.Equal(proof, want[:]) {
			return nil, cr.ErrReconcile
		}
		if now, err := hash(); err != nil || now != original {
			return nil, cr.ErrReconcile
		}
		dst, err := cr.OpenTarget(dir, h.id)
		if err != nil {
			return nil, err
		}
		if after, err := dst.Progress(); err != nil || after != before {
			return nil, errors.Join(cr.ErrReconcile, dst.Close())
		}
		tip := cr.Position{Stream: h.id, Cursor: p.Crash.Cursor, Digest: p.Crash.Chain}
		if err := dst.CheckFrozenTarget(tip, before.PauseGeneration); err != nil {
			return nil, errors.Join(cr.ErrReconcile, err, dst.Close())
		}
		return dst, nil
	}
	return nil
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
	profile, soak := lab.RawProfile(*labStage)
	test := "TestLivePointCapture"
	if soak {
		test = "TestSustainedCapture"
	}
	timeout := "-test.timeout=13m"
	if *labStage == "raw-hour" {
		timeout = "-test.timeout=80m"
	}
	child := exec.CommandContext(ctx, exe, "-test.v", timeout, "-test.run=^"+test+"$")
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
	grouped := soak || lab.GroupedTrial(*labStage)
	var groupStart uint64
	dropped := false
	var id cr.Stream
	var last uint64
	finished := false
	hold := soak || *labStage == "live-hold"
	var held uint64
	resumed := false
	records := uint64(2048)
	if soak {
		tip, _, err := profile.Reference(*labEpoch)
		trialOK(t, err)
		id, records = tip.Stream, tip.Cursor
	}
	limit := records + 6
	if hold {
		limit += 2
	}
	for i := uint64(1); ; i++ {
		var req lab.PointRequest
		err := lab.ReadPointPacket(pipe, &req)
		if errors.Is(err, io.EOF) {
			break
		}
		trialOK(t, err)
		if finished || req.Number != i || i > limit {
			t.Fatal("invalid capture request sequence")
		}
		var post streamTestRequest
		if i == 1 && !soak {
			seed, _ := liveSeed(t, ctx, dir, "paired.ready")
			id = seed.Stream
		}
		if req.Stream != id || (req.Action == "deliver") != (req.Record != nil) ||
			(req.Action == "group") != (req.Group != nil) {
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
		case i > 4 && hold && held == 0 && last != 0 && req.Action == "hold":
			held = last
			post.Action, post.Generation = "pause", 3
		case i > 5 && hold && held != 0 && !resumed && last == held && req.Action == "continue":
			resumed = true
			post.Action, post.Generation = "resume", 4
		case i > 3 && grouped && req.Action == "group" && (held == 0 || resumed):
			if len(req.Group) == 0 || len(req.Group) > cr.MaxDeliveryGroup {
				t.Fatal("unexpected group size")
			}
			first := req.Group[0].Sequence
			end := req.Group[len(req.Group)-1].Sequence
			if first == 0 || end > records || end-first+1 != uint64(len(req.Group)) || (first != last+1 && (first != groupStart || end != last)) {
				t.Fatal("unexpected capture group boundary")
			}
			for k, r := range req.Group {
				if r.Stream != id || r.Sequence != first+uint64(k) {
					t.Fatal("wrong group identity or sequence")
				}
			}
			if end == last {
				client.client.CloseIdleConnections()
			}
			groupStart, last = first, end
			post.Action, post.Group = "group", req.Group
		case i > 3 && !grouped && req.Action == "deliver":
			if req.Record.Stream != id || req.Record.Sequence == 0 || (req.Record.Sequence != last+1 && req.Record.Sequence != last) {
				t.Fatal("unexpected capture sequence")
			}
			if req.Record.Sequence == last {
				client.client.CloseIdleConnections()
			}
			last = req.Record.Sequence
			post.Action, post.Record = "deliver", *req.Record
		case i > 4 && req.Action == "finish" && (!hold || (resumed && last > held)):
			post.Action, post.Generation = "pause", lab.FinalGeneration(id)
			finished = true
		default:
			t.Fatal("unexpected capture action")
		}
		proof, err := trialPost(ctx, client, post)
		if !dropped && ((*labStage == "live-retry" && post.Action == "deliver" && post.Record.Sequence == 6) ||
			(*labStage == "live-groupretry" && post.Action == "group" && len(post.Group) > 1)) {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, syscall.WSAECONNRESET) {
				t.Fatalf("expected aborted connection after commit, got %v", err)
			}
			client.client.CloseIdleConnections()
			time.Sleep(2 * time.Second)
			proof, err = trialPost(ctx, client, post)
			trialOK(t, err)
			dropped = true
			if grouped {
				t.Logf("retried group %d through %d over a fresh connection after two seconds", groupStart, last)
			} else {
				t.Log("retried record 6 over a fresh connection after two seconds")
			}
		}
		trialOK(t, err)
		trialOK(t, lab.WritePointPacket(input, lab.PointResponse{Number: i, Proof: proof}))
	}
	input.Close()
	result := child.Wait()
	waited = true
	trialOK(t, result)
	if !finished || !strings.Contains(log.String(), "--- PASS: "+test+" ") || strings.Contains(log.String(), "--- SKIP:") {
		t.Fatal("live capture did not complete")
	}
	t.Logf("source bridge closed at %d", last)
}

// The transaction log lives on the source's disposable OS child. The
// observed volume gets only SQLite's own file and its normal journal
// during capture. An optional allocation fixture is sealed in the seed.
// Starting, writing and freezing are separate processes. No process on
// a receiver can invoke the writer or choose a source disk.
func volumeLedgerRoot(t *testing.T, epoch string) string {
	t.Helper()
	return volumeMemberRoot(t, epoch, false)
}

func volumeMemberRoot(t *testing.T, epoch string, second bool) string {
	t.Helper()
	id := os.Getenv("SIMM_SCRATCH_GUID")
	drive, expected := "X:\\", "SIMM909DRV"
	if second {
		drive, expected = "Y:\\", "SIMM909PAIR"
		id = os.Getenv("SIMM_SECOND_GUID")
		if strings.EqualFold(id, os.Getenv("SIMM_SCRATCH_GUID")) {
			t.Fatal("expected distinct scratch volumes")
		}
	}
	if !regexp.MustCompile("(?i)^[{][0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}[}]$").MatchString(id) {
		t.Fatal("expected scratch GUID")
	}
	var guid, label, fs [128]uint16
	root := windows.StringToUTF16Ptr(drive)
	trialOK(t, windows.GetVolumeNameForVolumeMountPoint(root, &guid[0], 128))
	trialOK(t, windows.GetVolumeInformation(root, &label[0], 128, nil, nil, nil, &fs[0], 128))
	if !strings.EqualFold(windows.UTF16ToString(guid[:]), "\\\\?\\Volume"+id+"\\") || windows.UTF16ToString(label[:]) != expected || windows.UTF16ToString(fs[:]) != "NTFS" {
		t.Fatal("scratch identity mismatch")
	}
	return filepath.Join(drive, "SIMM909-"+epoch)
}

func volumeLedgerDir(t *testing.T, dir string, create bool) {
	t.Helper()
	if create {
		trialOK(t, os.Mkdir(dir, 0700))
	}
	info, err := os.Lstat(dir)
	trialOK(t, err)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("expected private ledger folder")
	}
}

func ledgerAppend(t *testing.T, path, epoch string, n int, data []byte) {
	t.Helper()
	flags := os.O_WRONLY | os.O_APPEND
	var prev []byte
	if n == ledgerSeed {
		flags |= os.O_CREATE | os.O_EXCL
	} else {
		var err error
		prev, err = os.ReadFile(path)
		trialOK(t, err)
	}
	next, err := lab.LedgerSuffix(epoch, prev, n, data, time.Now().UTC())
	trialOK(t, err)
	f, err := os.OpenFile(path, flags, 0600)
	trialOK(t, err)
	_, err = f.Write(next)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	trialOK(t, err)
	trialOK(t, closeErr)
	got, err := os.ReadFile(path)
	trialOK(t, err)
	if !bytes.Equal(got, append(prev, next...)) {
		t.Fatal("writer history changed")
	}
}

// For the persistent-journal workload, require a complete cold sidecar.
// The original DELETE-mode fixture retains its no-sidecar checks.
func checkedVolumeLedger(t *testing.T, path, epoch string, n int, persistent bool) []byte {
	t.Helper()
	if n == ledgerSeed || !persistent {
		image := checkLedgerFile(t, path, epoch, n)
		again, err := readLedger(path)
		trialOK(t, err)
		if !bytes.Equal(again, image) {
			t.Fatal("database changed during read-only verification")
		}
		return image
	}
	for _, ext := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(path + ext); !os.IsNotExist(err) {
			t.Fatal("unexpected SQLite sidecar")
		}
	}
	read := func(p string, max int64) []byte {
		info, err := os.Lstat(p)
		trialOK(t, err)
		if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > max {
			t.Fatal("invalid SQLite file")
		}
		b, err := os.ReadFile(p)
		trialOK(t, err)
		return b
	}
	journal := read(path+"-journal", 128<<10)
	if !lab.ColdLedgerJournal(journal) {
		t.Fatal("active or incomplete SQLite rollback journal")
	}
	image := read(path, ledgerBytes)
	db, err := openTrialLedger(path, 1)
	trialOK(t, err)
	err = db.check(epoch, n)
	trialOK(t, errors.Join(err, db.close()))
	if len(image) != ledgerBytes || !bytes.Equal(journal, read(path+"-journal", 128<<10)) ||
		!bytes.Equal(image, read(path, ledgerBytes)) {
		t.Fatal("database changed under read-only check")
	}
	return image
}

func ledgerFreezePoint(t *testing.T, db trialLedger, epoch, dir, evidence, stage string, n int) {
	t.Helper()
	start := time.Now()
	freezeLedger(t, db, dir)
	file := filepath.Join(dir, "live.db")
	persistent := !lab.DeleteTrial(os.Getenv("SIMM_POINT_WIRE"))
	current := checkedVolumeLedger(t, file, epoch, n, persistent)
	log, err := os.ReadFile(filepath.Join(evidence, "writer.log"))
	trialOK(t, err)
	proof, err := lab.DecodeLedgerLog(epoch, log, n)
	trialOK(t, err)
	sum := sha256.Sum256(current)
	if proof[len(proof)-1].Digest != sum {
		t.Fatal("held database differs from last committed witness")
	}
	base := filepath.Join(evidence, stage)
	trialOK(t, os.WriteFile(base+".ready", sum[:], 0600))
	// The private supervisor returns the snapshot bytes on a different
	// volume. An ordinary writer pause cannot satisfy this check.
	for {
		_, err = os.Lstat(base + ".done")
		if !os.IsNotExist(err) {
			trialOK(t, err)
			break
		}
		if time.Since(start) > 3*time.Minute {
			t.Fatal("snapshot timed out")
		}
		time.Sleep(100 * time.Millisecond)
	}
	token, err := os.ReadFile(base + ".done")
	trialOK(t, err)
	image := checkedVolumeLedger(t, base+".db", epoch, n, persistent)
	if !bytes.Equal(token, sum[:]) || !bytes.Equal(image, current) || !bytes.Equal(checkedVolumeLedger(t, file, epoch, n, persistent), current) {
		t.Fatal("snapshot or frozen transaction changed")
	}
	trialOK(t, db.exec("ROLLBACK"))
	t.Logf("writer reservation at %d held %s, SQLITE_BUSY verified, snapshot SHA256=%x", n, time.Since(start), sum)
}

// Interleave ordinary file allocations before the first snapshot. NTFS
// chooses the location. Never specify a physical address or move a run.
// Only the capture process can verify that this produced a split file.
func splitVolumeLedger(t *testing.T, dir, epoch string) trialLedger {
	t.Helper()
	tmp := t.TempDir()
	newTrialLedger(t, tmp, epoch)
	seed := checkLedgerFile(t, filepath.Join(tmp, "live.db"), epoch, ledgerSeed)
	create := func(name string) *os.File {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		trialOK(t, err)
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	write := func(f *os.File, part []byte) {
		_, err := f.Write(part)
		trialOK(t, err)
		trialOK(t, f.Sync())
	}
	data := create("live.db")
	gap := create("allocation.bin")
	const page = 4096
	for i := 0; i < len(seed); i += page {
		if i > 0 {
			write(gap, bytes.Repeat([]byte{byte(i / page)}, 8*page))
		}
		write(data, seed[i:i+page])
	}
	trialOK(t, data.Close())
	trialOK(t, gap.Close())
	path := filepath.Join(dir, "live.db")
	if !bytes.Equal(checkLedgerFile(t, path, epoch, ledgerSeed), seed) {
		t.Fatal("interleaved seed changed")
	}
	db, err := openTrialLedger(path, 2)
	trialOK(t, err)
	t.Cleanup(func() { trialOK(t, db.close()) })
	trialOK(t, db.exec("PRAGMA journal_mode=DELETE; PRAGMA synchronous=FULL"))
	trialOK(t, db.check(epoch, ledgerSeed))
	return db
}

func TestVolumeLedgerWriter(t *testing.T) {
	step := os.Getenv("SIMM_LEDGER_STEP")
	if step == "" {
		t.Skip("requires the guarded guest ledger")
	}
	trialOK(t, lab.CheckGuest("SIMM909-SRC"))
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	crash := lab.CrashTrial(os.Getenv("SIMM_POINT_WIRE"))
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(epoch) || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || (step != "seed" && step != "update" && step != "final" && !(crash && step == "recover")) ||
		ledgerBytes != lab.LedgerSize || ledgerSeed != lab.LedgerFirst || ledgerFinal != lab.LedgerBoundary {
		t.Fatal("unexpected writer role")
	}
	evidence := filepath.Join(os.TempDir(), "simm909-"+epoch+"-ledger")
	dir := volumeLedgerRoot(t, epoch)
	volumeLedgerDir(t, evidence, step == "seed")
	volumeLedgerDir(t, dir, step == "seed")
	file := filepath.Join(dir, "live.db")
	log := filepath.Join(evidence, "writer.log")
	if step == "seed" {
		create := newTrialLedger
		switch os.Getenv("SIMM_LEDGER_LAYOUT") {
		case "":
		case "split":
			create = splitVolumeLedger
		default:
			t.Fatal("unknown ledger layout")
		}
		db := create(t, dir, epoch)
		ledgerAppend(t, log, epoch, ledgerSeed, checkLedgerFile(t, file, epoch, ledgerSeed))
		ledgerFreezePoint(t, db, epoch, dir, evidence, step, ledgerSeed)
		return
	}
	db, err := openTrialLedger(file, 2)
	trialOK(t, err)
	defer func() { trialOK(t, db.close()) }()
	persistent := !lab.DeleteTrial(os.Getenv("SIMM_POINT_WIRE"))
	first, last := ledgerSeed+1, ledgerFinal
	if step == "recover" {
		raw, err := os.ReadFile(log)
		trialOK(t, err)
		history, err := lab.DecodeLedgerLog(epoch, raw, lab.LedgerInterrupted)
		trialOK(t, err)
		// The first SQL read on the new connection must recover the
		// journal before a single subsequent transfer can run.
		checkVolumeRollback(t, db, file, epoch, history[len(history)-1].Digest)
		first = lab.LedgerInterrupted + 1
	}
	switch os.Getenv("SIMM_POINT_WIRE") {
	case "live-ledger", "live-group", "live-groupretry":
		trialOK(t, db.exec("PRAGMA journal_mode=PERSIST; PRAGMA synchronous=FULL"))
	case "live-delete", "live-groupdelete", "live-crash", "live-hold":
		trialOK(t, db.exec("PRAGMA journal_mode=DELETE; PRAGMA synchronous=FULL"))
	default:
		t.Fatal("unknown journal policy")
	}
	if step == "update" || step == "recover" {
		if step == "update" && !bytes.Equal(checkLedgerFile(t, file, epoch, ledgerSeed), checkLedgerFile(t, filepath.Join(evidence, "seed.db"), epoch, ledgerSeed)) {
			t.Fatal("baseline no longer current")
		}
		if step == "update" && crash {
			last = lab.LedgerInterrupted
		}
		start := time.Now()
		for n := first; n <= last; n++ {
			time.Sleep(200 * time.Millisecond)
			trialOK(t, db.transfer(n))
			trialOK(t, db.check(epoch, n))
			data := checkedVolumeLedger(t, file, epoch, n, persistent)
			ledgerAppend(t, log, epoch, n, data)
		}
		if crash && step == "update" {
			// Exclusive to the disposable child. Flush two dirty pages
			// without crediting account 2, committing or closing SQLite.
			flush := ledgerDLL.NewProc("sqlite3_db_cacheflush")
			trialOK(t, flush.Find())
			trialOK(t, db.exec("BEGIN IMMEDIATE; UPDATE accounts SET balance=balance-4096 WHERE id=1; INSERT INTO transfers VALUES(49,4096);"))
			rc, _, _ := flush.Call(uintptr(db))
			trialOK(t, ledgerResult(rc))
			_, err := os.Stdout.WriteString("interrupted transfer 49 with dirty pages flushed\n")
			trialOK(t, err)
			os.Exit(78)
		}
		t.Logf("independent SQLite transfers %d through %d committed in %s", first, last, time.Since(start))
		return
	}
	ledgerFreezePoint(t, db, epoch, dir, evidence, step, ledgerFinal)
	trialOK(t, db.transfer(lab.LedgerNext))
	next := checkedVolumeLedger(t, file, epoch, lab.LedgerNext, persistent)
	before := checkedVolumeLedger(t, filepath.Join(evidence, "final.db"), epoch, ledgerFinal, persistent)
	if bytes.Equal(before, next) || db.check(epoch, ledgerFinal) == nil {
		t.Fatal("post-thaw transfer missing from live database")
	}
	ledgerAppend(t, log, epoch, lab.LedgerNext, next)
	t.Logf("thawed writer committed transfer %d, shadow retained exactly %d", lab.LedgerNext, ledgerFinal)
}

// This separate receiver process must finish before the supervisor
// returns the prefix confirmation and the source reopens its database.
func TestVolumePrefixRollback(t *testing.T) {
	if os.Getenv("SIMM_LEDGER_STEP") != "prefix" {
		t.Skip("requires an interrupted and paused paired writer")
	}
	trialOK(t, lab.CheckGuest("SIMM909-DST"))
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(epoch) || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" || filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" {
		t.Fatal("unexpected early receiver environment")
	}
	base := filepath.Join(os.TempDir(), "simm909-"+epoch)
	dir := base + "-ntfs-seed"
	volumeLedgerDir(t, dir, false)
	volumeLedgerDir(t, base+"-target", false)
	before := func() {
		t.Helper()
		for _, name := range []string{"writer.log", "point.seal", "point.seal.pending", "prefix.ok"} {
			if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Fatal("unexpected future or repeated proof")
			}
		}
	}
	before()
	read := func(name string) []byte {
		file := filepath.Join(dir, name)
		info, err := os.Lstat(file)
		trialOK(t, err)
		if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 4096 {
			t.Fatal("unexpected prefix file")
		}
		raw, err := os.ReadFile(file)
		trialOK(t, err)
		return raw
	}
	p, err := lab.DecodeLedgerPrefix(epoch, read("prefix.meta"))
	trialOK(t, err)
	seed, err := lab.DecodePointSeed(epoch, read("point.seed"))
	trialOK(t, err)
	if p.Seed != seed {
		t.Fatal("different prefix identity")
	}
	recoverVolumeCopy(t, base+"-target", epoch, p.Crash, p.Crash.Committed)
	again, err := lab.DecodeLedgerPrefix(epoch, read("prefix.meta"))
	trialOK(t, err)
	if again != p {
		t.Fatal("prefix changed during rollback")
	}
	token, err := p.Confirmation()
	trialOK(t, err)
	before()
	f, err := os.OpenFile(filepath.Join(dir, "prefix.ok"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	trialOK(t, err)
	_, err = f.Write(token[:])
	trialOK(t, errors.Join(err, f.Sync(), f.Close()))
	if !bytes.Equal(read("prefix.ok"), token[:]) {
		t.Fatal("wrong prefix confirmation")
	}
	t.Logf("independent SQLite recovery succeeded at %d before receipt of later transactions", p.Crash.Cursor)
}

func advancePrivateLedger(t *testing.T, path, epoch string, next int, persistent bool) []byte {
	t.Helper()
	if next <= ledgerSeed || next > lab.LedgerNext {
		t.Fatal("unexpected continuation step")
	}
	return applyCheckedTransfer(t, path, epoch, next, persistent)
}

func applyCheckedTransfer(t *testing.T, path, epoch string, next int, persistent bool) []byte {
	t.Helper()
	func() {
		db, err := openTrialLedger(path, 2)
		trialOK(t, err)
		defer func() { trialOK(t, db.close()) }()
		mode := "DELETE"
		if persistent {
			mode = "PERSIST"
		}
		trialOK(t, db.exec("PRAGMA journal_mode="+mode+"; PRAGMA synchronous=FULL"))
		trialOK(t, db.check(epoch, next-1))
		trialOK(t, db.transfer(next))
		trialOK(t, db.check(epoch, next))
		// A second insertion of the same transfer must fail. Roll back
		// the tentative balance changes made before SQLite rejected it.
		extended := ledgerDLL.NewProc("sqlite3_extended_errcode")
		trialOK(t, extended.Find())
		duplicate := db.transfer(next)
		code, _, _ := extended.Call(uintptr(db))
		const constraintPrimaryKey = 1555 // SQLITE_CONSTRAINT_PRIMARYKEY
		if duplicate == nil || code != constraintPrimaryKey {
			t.Fatalf("duplicate transfer returned %v, extended status %d, want primary key conflict", duplicate, code)
		}
		trialOK(t, db.exec("ROLLBACK"))
		trialOK(t, db.check(epoch, next))
	}()
	return checkedVolumeLedger(t, path, epoch, next, persistent)
}

// Validate the complete, bounded transcript before opening a single
// database. The next, post-thaw image may never enter the transcript.
func ledgerImagesMatch(images []byte, history []lab.LedgerEvent) bool {
	const steps = ledgerFinal - ledgerSeed + 1
	if len(images) != steps*ledgerBytes || len(history) != steps+1 {
		return false
	}
	for i := 0; i < steps; i++ {
		if history[i].Sequence != ledgerSeed+i || sha256.Sum256(images[i*ledgerBytes:(i+1)*ledgerBytes]) != history[i].Digest {
			return false
		}
	}
	return history[steps].Sequence == lab.LedgerNext
}

// Each candidate comes from a separate observation in the receiver's
// journal. Do not use the prior iteration's output as the next input.
// No filesystem metadata or rollback journal is inferred for these
// standalone committed database files.
func checkVolumeHistory(t *testing.T, epoch string, s lab.PointSeal, history []lab.LedgerEvent) {
	t.Helper()
	const steps = ledgerFinal - ledgerSeed + 1
	if os.Getenv("SIMM_LEDGER_HISTORY") != "verify" || s.File != history[len(history)-2].Digest {
		t.Fatal("missing application history evidence")
	}
	images, err := io.ReadAll(io.LimitReader(os.Stdin, steps*ledgerBytes+1))
	trialOK(t, err)
	if !ledgerImagesMatch(images, history) || ledgerImagesMatch(images[:len(images)-1], history) ||
		ledgerImagesMatch(append(bytes.Clone(images), 0), history) || ledgerImagesMatch(images, history[:len(history)-1]) {
		t.Fatal("unexpected database history length or digest")
	}
	for i := 0; i < steps; i++ {
		at := i*ledgerBytes + i
		images[at] ^= 1
		accepted := ledgerImagesMatch(images, history)
		images[at] ^= 1
		if accepted {
			t.Fatalf("changed database at %d accepted", ledgerSeed+i)
		}
	}
	repeated := bytes.Clone(images)
	copy(repeated[ledgerBytes:2*ledgerBytes], images[:ledgerBytes])
	if ledgerImagesMatch(repeated, history) {
		t.Fatal("duplicate database accepted")
	}
	dir := t.TempDir()
	if filepath.Dir(filepath.Dir(dir)) != filepath.Clean(os.TempDir()) {
		t.Fatal("unexpected history folder")
	}
	volumeLedgerDir(t, filepath.Dir(dir), false)
	volumeLedgerDir(t, dir, false)
	for i := 0; i < steps; i++ {
		n := ledgerSeed + i
		image := images[i*ledgerBytes : (i+1)*ledgerBytes]
		path := writeLedgerFile(t, dir, "step-"+strconv.Itoa(n)+".db", image)
		if !bytes.Equal(checkedVolumeLedger(t, path, epoch, n, false), image) {
			t.Fatalf("changed observation at %d", n)
		}
		next := advancePrivateLedger(t, path, epoch, n+1, s.Journal != nil)
		if sha256.Sum256(next) != history[i+1].Digest || (i+1 < steps && !bytes.Equal(next, images[(i+1)*ledgerBytes:(i+2)*ledgerBytes])) {
			t.Fatalf("private continuation from %d differs from writer", n)
		}
	}
	t.Logf("SQLite opened %d independent images at %d-%d and verified %d next commits through %d, duplicate keys rolled back, altered images rejected", steps, ledgerSeed, ledgerFinal, steps, lab.LedgerNext)
}

// The original restored volume stays read-only. Use only the files
// obtained by their NTFS names to start a private copy, with no source
// database after transfer 64 available to this guest.
func continueMountedLedger(t *testing.T, source, epoch string, image []byte, seal lab.PointSeal, next lab.LedgerEvent) {
	t.Helper()
	dir := t.TempDir()
	if filepath.Dir(filepath.Dir(dir)) != filepath.Clean(os.TempDir()) || next.Sequence != lab.LedgerNext || sha256.Sum256(image) != seal.File {
		t.Fatal("unexpected private continuation")
	}
	for _, folder := range []string{filepath.Dir(dir), dir} {
		volumeLedgerDir(t, folder, false)
	}
	path := filepath.Join(dir, "live.db")
	create := func(suffix string, data []byte) {
		f, err := os.OpenFile(path+suffix, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		trialOK(t, err)
		_, err = f.Write(data)
		trialOK(t, errors.Join(err, f.Sync(), f.Close()))
	}
	create("", image)
	persistent := seal.Journal != nil
	if persistent {
		cold, err := os.ReadFile(source + "-journal")
		trialOK(t, err)
		if len(cold) != seal.Journal.Size || sha256.Sum256(cold) != seal.Journal.Digest || !lab.ColdLedgerJournal(cold) {
			t.Fatal("changed cold journal")
		}
		create("-journal", cold)
	}
	if !bytes.Equal(checkedVolumeLedger(t, path, epoch, ledgerFinal, persistent), image) {
		t.Fatal("initial copy differs from mounted database")
	}
	advanced := advancePrivateLedger(t, path, epoch, lab.LedgerNext, persistent)
	if sha256.Sum256(advanced) != next.Digest || bytes.Equal(advanced, image) ||
		!bytes.Equal(checkedVolumeLedger(t, source, epoch, ledgerFinal, persistent), image) {
		t.Fatal("continued ledger or read-only rollback point changed")
	}
	t.Logf("private continuation %d matched the writer after close and reopen, duplicate primary key rolled back, mount preserved at %d, SHA256=%x", next.Sequence, ledgerFinal, next.Digest)
}

func TestVolumeLedgerReceipt(t *testing.T) {
	step := os.Getenv("SIMM_LEDGER_STEP")
	mounted := step == "mounted"
	if !mounted && step != "check" && step != "history" {
		t.Skip("requires a reconstructed guest ledger")
	}
	trialOK(t, lab.CheckGuest("SIMM909-DST"))
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(epoch) || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" || filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" {
		t.Fatal("unexpected receiver environment")
	}
	base := filepath.Join(os.TempDir(), "simm909-"+epoch)
	volumeLedgerDir(t, base+"-ntfs-seed", false)
	volumeLedgerDir(t, base+"-target", false)
	raw, err := os.ReadFile(filepath.Join(base+"-ntfs-seed", "point.seal"))
	trialOK(t, err)
	s, err := lab.DecodePointSeal(epoch, raw)
	trialOK(t, err)
	log, err := os.ReadFile(filepath.Join(base+"-ntfs-seed", "writer.log"))
	trialOK(t, err)
	digest := sha256.Sum256(log)
	if s.LedgerLog != hex.EncodeToString(digest[:]) || (s.Seed.Stream.Volume != "ntfs-ledger" && s.Seed.Stream.Volume != "ntfs-delete" && s.Crash == nil) {
		t.Fatal("wrong ledger evidence")
	}
	history, err := lab.DecodeLedgerLog(epoch, log, lab.LedgerNext)
	trialOK(t, err)
	if step == "history" {
		checkVolumeHistory(t, epoch, s, history)
		return
	}
	if s.Crash != nil && !mounted {
		recoverVolumeCopy(t, base+"-target", epoch, *s.Crash, history[lab.LedgerInterrupted-lab.LedgerFirst].Digest)
	}
	until := history[len(history)-2]
	next := history[len(history)-1]
	path := filepath.Join(base+"-target", "recovered.db")
	if mounted {
		root := os.Getenv("SIMM_MOUNT_GUID")
		if os.Getenv("SIMM_LEDGER_MOUNT") != "readonly" || !regexp.MustCompile(`(?i)^\\\\\?\\Volume\{[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\}\\$`).MatchString(root) {
			t.Fatal("expected the temporary volume GUID")
		}
		var flags uint32
		var label, fs [128]uint16
		p, err := windows.UTF16PtrFromString(root)
		trialOK(t, err)
		trialOK(t, windows.GetVolumeInformation(p, &label[0], 128, nil, nil, &flags, &fs[0], 128))
		if windows.UTF16ToString(label[:]) != "SIMM909DRV" || windows.UTF16ToString(fs[:]) != "NTFS" || flags&windows.FILE_READ_ONLY_VOLUME == 0 {
			t.Fatal("expected read-only replica NTFS")
		}
		dir := filepath.Join(root, "SIMM909-"+epoch)
		volumeLedgerDir(t, dir, false)
		path = filepath.Join(dir, "live.db")
	}
	image := checkedVolumeLedger(t, path, epoch, ledgerFinal, s.Trim == nil)
	if s.Trim != nil {
		if _, err := os.Lstat(path + "-journal"); !os.IsNotExist(err) {
			t.Fatal("unexpected rollback journal after delete")
		}
	} else {
		cold, err := os.ReadFile(path + "-journal")
		trialOK(t, err)
		if len(cold) != s.Journal.Size || sha256.Sum256(cold) != s.Journal.Digest {
			t.Fatal("wrong recovered rollback journal")
		}
	}
	if sha256.Sum256(image) != s.File || s.File != until.Digest || s.File == next.Digest {
		t.Fatal("wrong frozen database")
	}
	func() {
		db, err := openTrialLedger(path, 1)
		trialOK(t, err)
		defer func() { trialOK(t, db.close()) }()
		if db.check(epoch, ledgerFinal-1) == nil || db.check(epoch, lab.LedgerNext) == nil || db.check("wrong", ledgerFinal) == nil {
			t.Fatal("unexpected transaction history accepted")
		}
		trialOK(t, db.check(epoch, ledgerFinal))
	}()
	if mounted {
		continueMountedLedger(t, path, epoch, image, s, next)
		t.Logf("SQLite verified by NTFS name, integrity, balances and transfers 1-%d, transfer %d excluded, SHA256=%x", ledgerFinal, lab.LedgerNext, s.File)
		return
	}
	t.Logf("SQLite integrity, transfers 1-%d, amounts, balances and epoch verified, transfer %d excluded, witness age %s, database SHA256=%x", ledgerFinal, lab.LedgerNext, time.Since(until.UTC), s.File)
}

// TestVolumeLedgerHandoff is a cold, supervised SQLite rehearsal.
// Power state is enforced by the Hyper-V operator outside both guests.
// Only the two new, private OS copies can be advanced. No service, live
// volume, original database or recovered image is opened for writing.
func TestVolumeLedgerHandoff(t *testing.T) {
	step := os.Getenv("SIMM_SWITCH_STEP")
	if step == "" {
		t.Skip("requires a supervised handoff")
	}
	source := step == "source-stop" || step == "source-return" || step == "source-verify"
	if !source && step != "receiver-continue" && step != "receiver-verify" {
		t.Fatal("invalid handoff step")
	}
	guest, peer := "SIMM909-DST", "SIMM909-SRC"
	if source {
		guest, peer = peer, guest
	}
	trialOK(t, lab.CheckGuest(guest))
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	if os.Getenv("SIMM_LAB_RECOVERY") != "disposable" || filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" ||
		!regexp.MustCompile("^[0-9a-f]{32}$").MatchString(epoch) || os.Getenv("SIMM_SWITCH_OFF") != peer {
		t.Fatal("expected the other test guest to be offline")
	}
	base := filepath.Join(os.TempDir(), "simm909-"+epoch)
	read := func(dir, name string, limit int64) []byte {
		t.Helper()
		volumeLedgerDir(t, dir, false)
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		trialOK(t, err)
		if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
			t.Fatal("unexpected handoff file")
		}
		b, err := os.ReadFile(path)
		trialOK(t, err)
		if int64(len(b)) != info.Size() {
			t.Fatal("short handoff file")
		}
		return b
	}
	sealDir, logDir := base+"-ntfs-seed", base+"-ntfs-seed"
	if source {
		sealDir, logDir = base+"-ntfs", base+"-ledger"
	}
	seal, log := read(sealDir, "point.seal", 4096), read(logDir, "writer.log", 4096)
	pin := os.Getenv("SIMM_SWITCH_SEAL")
	point, err := lab.MatchSwitchPoint(epoch, pin, seal, log)
	trialOK(t, err)
	// Check the actual boundary before creating a directory or writing a
	// ledger. A different pin or a damaged writer log cannot be substituted.
	if _, err = lab.MatchSwitchPoint(epoch, "", seal, log); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted missing seal pin")
	}
	if _, err = lab.MatchSwitchPoint(epoch, strings.Repeat("0", 64), seal, log); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted stale seal pin")
	}
	if _, err = lab.MatchSwitchPoint(epoch, pin, seal, log[:len(log)-1]); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted partial writer history")
	}
	other := bytes.Clone(log)
	other[len(other)-1] ^= 1
	if _, err = lab.MatchSwitchPoint(epoch, pin, seal, other); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted edited writer history")
	}
	original := func() []byte {
		t.Helper()
		dir, name, n, want := base+"-target", "recovered.db", ledgerFinal, point.FrozenDigest()
		if source {
			dir, name, n, want = volumeLedgerRoot(t, epoch), "live.db", lab.LedgerNext, point.StoppedDigest()
		}
		volumeLedgerDir(t, dir, false)
		image := checkedVolumeLedger(t, filepath.Join(dir, name), epoch, n, false)
		if sha256.Sum256(image) != want {
			t.Fatal("unexpected original ledger")
		}
		return image
	}
	before := original()
	defer func() {
		if !bytes.Equal(original(), before) || !bytes.Equal(read(sealDir, "point.seal", 4096), seal) || !bytes.Equal(read(logDir, "writer.log", 4096), log) {
			t.Fatal("original evidence changed")
		}
	}()
	if step == "source-stop" {
		t.Logf("source stopped at %d, frozen %d, seal=%s stopped=%x", lab.LedgerNext, ledgerFinal, pin, point.StoppedDigest())
		return
	}
	dir := base + "-switch"
	saved := os.Getenv("SIMM_SWITCH_RECEIPT")
	if step == "receiver-continue" {
		if saved != "" {
			t.Fatal("unexpected prior return")
		}
		volumeLedgerDir(t, dir, true)
		path := writeLedgerFile(t, dir, "private.db", before)
		// The application deliberately committed one known transfer after
		// the final snapshot. Recreate it first and require the stopped
		// source's exact bytes. This is not part of the replication stream.
		if sha256.Sum256(advancePrivateLedger(t, path, epoch, lab.LedgerNext, false)) != point.StoppedDigest() {
			t.Fatal("post-thaw catch-up failed")
		}
		var out []byte
		for seq := lab.LedgerNext + 1; seq <= lab.SwitchLast; seq++ {
			image := advanceSwitchLedger(t, path, epoch, seq)
			out, err = point.Extend(out, seq, image)
			trialOK(t, err)
		}
		writeLedgerFile(t, dir, "return.bin", out)
		got := read(dir, "return.bin", lab.SwitchBytes)
		if !bytes.Equal(got, out) {
			t.Fatal("wrong return evidence")
		}
		hash := sha256.Sum256(out)
		_, err = point.Verify(got, hex.EncodeToString(hash[:]))
		trialOK(t, err)
		t.Logf("receiver matched %d then committed through %d, receipt=%x", lab.LedgerNext, lab.SwitchLast, hash)
		return
	}
	from := dir
	if source {
		from = base + "-inbox"
	}
	data := read(from, "return.bin", lab.SwitchBytes)
	expected, err := point.Verify(data, saved)
	trialOK(t, err)
	if _, err = point.Verify(data, ""); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("accepted missing return pin")
	}
	// A restart uses yet another expendable copy. Replay every transfer,
	// including the post-thaw catch-up on the receiver, before comparing
	// the persisted ledger. Never open the returned database for repair.
	replay := func(work string) []byte {
		t.Helper()
		path := writeLedgerFile(t, work, "private.db", before)
		if !source && sha256.Sum256(advancePrivateLedger(t, path, epoch, lab.LedgerNext, false)) != point.StoppedDigest() {
			t.Fatal("different catch-up after restart")
		}
		var result []byte
		for i, digest := range expected {
			result = advanceSwitchLedger(t, path, epoch, lab.LedgerNext+1+i)
			if sha256.Sum256(result) != digest {
				t.Fatalf("changed transfer %d", lab.LedgerNext+1+i)
			}
		}
		if source {
			result = advanceSwitchLedger(t, path, epoch, lab.SwitchReturn)
		}
		return result
	}
	var end []byte
	if step == "source-return" {
		volumeLedgerDir(t, dir, true)
		end = replay(dir)
		// The separate marker is created only after all checks succeeded.
		sum := sha256.Sum256(end)
		writeLedgerFile(t, dir, "complete.bin", sum[:])
	} else {
		end = replay(t.TempDir())
	}
	last := lab.SwitchLast
	volumeLedgerDir(t, dir, false)
	if source {
		last = lab.SwitchReturn
		sum := sha256.Sum256(end)
		if !bytes.Equal(read(dir, "complete.bin", 32), sum[:]) {
			t.Fatal("missing source completion")
		}
	}
	onDisk := checkedVolumeLedger(t, filepath.Join(dir, "private.db"), epoch, last, false)
	if !bytes.Equal(onDisk, end) || !bytes.Equal(read(from, "return.bin", lab.SwitchBytes), data) {
		t.Fatal("inconsistent SQLite replay")
	}
	t.Logf("%s verified %d transferred commits, final transfer %d, SHA256=%x", step, len(expected), last, sha256.Sum256(onDisk))
}

func advanceSwitchLedger(t *testing.T, path, epoch string, next int) []byte {
	t.Helper()
	if next <= lab.LedgerNext || next > lab.SwitchReturn || filepath.Base(path) != "private.db" {
		t.Fatal("unexpected synthetic return step")
	}
	return applyCheckedTransfer(t, path, epoch, next, false)
}

func checkVolumeRollback(t *testing.T, db trialLedger, path, epoch string, committed [32]byte) {
	t.Helper()
	trialOK(t, db.check(epoch, lab.LedgerInterrupted))
	if db.check(epoch, lab.LedgerInterrupted+1) == nil || sha256.Sum256(checkedVolumeLedger(t, path, epoch, lab.LedgerInterrupted, false)) != committed {
		t.Fatal("SQLite rollback did not reproduce the last committed bytes")
	}
	t.Logf("SQLite rolled back transfer 49 to exact committed transfer 48, integrity and balances verified, SHA256=%x", committed)
}

func recoverVolumeCopy(t *testing.T, dir, epoch string, w lab.LedgerCrash, committed [32]byte) {
	t.Helper()
	read := func(name string, size int) []byte {
		file := filepath.Join(dir, name)
		info, err := os.Lstat(file)
		trialOK(t, err)
		if !info.Mode().IsRegular() || info.Size() != int64(size) {
			t.Fatal("unexpected interrupted file")
		}
		b, err := os.ReadFile(file)
		trialOK(t, err)
		return b
	}
	data, journal := read("hot.db", lab.LedgerSize), read("hot.db-journal", w.Journal.Size)
	if committed != w.Committed || !w.Matches(data, journal) {
		t.Fatal("interrupted state differs from received records")
	}
	// Never let SQLite modify the independently extracted files. First
	// show that the incomplete database alone is not the committed state.
	path := filepath.Join(t.TempDir(), "copy.db")
	trialOK(t, os.WriteFile(path, data, 0600))
	alone, err := openTrialLedger(path, 1)
	trialOK(t, err)
	ok := alone.check(epoch, lab.LedgerInterrupted) == nil || alone.check(epoch, lab.LedgerInterrupted+1) == nil
	trialOK(t, alone.close())
	if ok {
		t.Fatal("accepted interrupted database without its rollback journal")
	}
	trialOK(t, os.WriteFile(path+"-journal", journal, 0600))
	db, err := openTrialLedger(path, 2)
	trialOK(t, err)
	defer func() { trialOK(t, db.close()) }()
	checkVolumeRollback(t, db, path, epoch, committed)
	if !w.Matches(read("hot.db", lab.LedgerSize), read("hot.db-journal", w.Journal.Size)) {
		t.Fatal("recovery modified preserved evidence")
	}
}
