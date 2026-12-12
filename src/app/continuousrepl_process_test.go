package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

const processChild = "SIMM_TEST_PAIRED_SOURCE"
const processChanges = 64
const processBatch = 8
const processPayload = 256
const processFrame = 36 + 4 + processPayload

type testPeer struct {
	Port      int
	Pin, Code string
	Restart   bool
}

func processPatch(sequence int) []byte {
	offset := (sequence * 61) % (4096 - processPayload + 1)
	return append(binary.BigEndian.AppendUint32(nil, uint32(offset)), bytes.Repeat([]byte{byte(sequence)}, processPayload)...)
}

// The parent owns the receiver and target. A child owns the source, receives
// only this run's pairing data via stdin and has no target path. Both run on
// loopback. The child exits after a verified reply but before local commit.
func TestContinuousReplicationPairedProcesses(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	snapshot := make([]byte, 4096)
	seed, err := cr.MeasureSeed(500, bytes.NewReader(snapshot))
	check(err)
	id := cr.Stream{Job: "process-test", Volume: "fixture", Epoch: "0123456789abcdef0123456789abcdef", Seed: seed}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if os.Getenv(processChild) == "sender" {
		var peer testPeer
		check(json.NewDecoder(os.Stdin).Decode(&peer))
		check(runProcessSource(ctx, peer, id, snapshot))
		return
	}
	exe, err := os.Executable()
	check(err)
	source, target, folder := t.TempDir(), t.TempDir(), t.TempDir()
	identity, err := vmNewReceiverIdentity("synthetic-test")
	check(err)
	dst, err := cr.CreateTarget(target, id, processChanges*512)
	check(err)
	defer func() { _ = dst.Close() }()
	expected := bytes.Clone(snapshot)
	tip := id.Boundary()
	for attempt := 0; attempt < 2; attempt++ {
		resume := attempt == 1
		if resume {
			dst, err = cr.OpenTarget(target, id)
			check(err)
		}
		handler := &streamTestHandler{id: id, target: dst}
		// Also drop the first response to the duplicate after restart.
		handler.drop.Store(resume)
		r, err := startVMReceiverWith("127.0.0.1:0", vmReceiverConfig{Folder: folder, Identity: identity, TargetHandler: handler}, nil)
		check(err)
		peer, err := json.Marshal(testPeer{r.Port(), identity.Thumbprint, identity.Code, resume})
		check(err)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestContinuousReplicationPairedProcesses$")
		cmd.Env = append(os.Environ(), processChild+"=sender")
		cmd.Dir = source
		cmd.Stdin = bytes.NewReader(peer)
		out, childErr := cmd.CombinedOutput()
		check(r.Stop())
		check(ctx.Err())
		last := processChanges
		if !resume {
			last = 2 * processBatch
			var exit *exec.ExitError
			if !errors.As(childErr, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("sender did not stop at commit: %v %s", childErr, out)
			}
		} else if childErr != nil || handler.drop.Load() {
			t.Fatalf("sender retry failed: %v %s", childErr, out)
		}
		for i := int(tip.Cursor-id.Seed.Cursor) + 1; i <= last; i++ {
			patch := processPatch(i)
			copy(expected[binary.BigEndian.Uint32(patch):], patch[4:])
			tip, err = tip.Advance(patch)
			check(err)
		}
		image, position, err := dst.FixtureImage()
		check(err)
		if position != tip || !bytes.Equal(expected, image) {
			t.Fatalf("target mismatch at %d", last)
		}
		check(dst.Close())
	}
	q, err := cr.OpenBufferedSource(source, id)
	check(err)
	defer q.Close()
	p, err := q.Progress()
	check(err)
	if p.AppliedCursor != tip.Cursor || p.StoredBytes != 0 || p.Pending || p.DeferredThrough != 0 {
		t.Fatalf("unconfirmed delivery: %+v", p)
	}
}

func runProcessSource(ctx context.Context, peer testPeer, id cr.Stream, snapshot []byte) error {
	client, err := newReplTargetClient("127.0.0.1:"+strconv.Itoa(peer.Port), peer.Pin, peer.Code)
	if err != nil {
		return err
	}
	defer client.client.CloseIdleConnections()
	post := func(ctx context.Context, req streamTestRequest) ([]byte, error) {
		data, err := json.Marshal(req)
		if err != nil {
			return nil, err
		}
		status, _, raw, err := client.do(ctx, http.MethodPost, streamTestPath, "", data)
		if err != nil {
			return nil, err
		}
		if status != http.StatusOK {
			return nil, fmt.Errorf("paired receiver status %d", status)
		}
		return raw, nil
	}
	send := func(ctx context.Context, r cr.Record) ([]byte, error) {
		raw, err := post(ctx, streamTestRequest{Stream: id, Action: "deliver", Record: r})
		if err == nil && !peer.Restart && r.Sequence == 2*processBatch {
			if _, err = r.VerifyReply(raw); err != nil {
				return nil, err
			}
			os.Exit(42)
		}
		return raw, err
	}
	var q *cr.BufferedSource
	if peer.Restart {
		q, err = cr.OpenBufferedSource(".", id)
	} else {
		q, err = cr.CreateBufferedSource(".", id, 2*processFrame, processBatch*processFrame)
	}
	if err != nil {
		return err
	}
	defer q.Close()
	if peer.Restart {
		p, err := q.Progress()
		if err != nil {
			return err
		}
		if p.Applied != 2*processBatch-1 || p.Captured != 2*processBatch {
			return cr.ErrSequence
		}
		if n, err := q.Drain(ctx, send); n != 0 || err == nil || ctx.Err() != nil {
			return errors.New("expected lost duplicate receipt")
		}
		n, err := q.Drain(ctx, send)
		if err != nil {
			return err
		}
		if n != 1 {
			return cr.ErrSequence
		}
	} else {
		raw, err := post(ctx, streamTestRequest{Stream: id, Action: "seed", Image: snapshot})
		if err != nil {
			return err
		}
		proof, err := id.VerifySeedReply(raw)
		if err != nil {
			return err
		}
		if err = q.ConfirmSeed(proof); err != nil {
			return err
		}
	}
	tip, err := q.InputHead()
	if err != nil {
		return err
	}
	for i := int(tip.Cursor-id.Seed.Cursor) + 1; i <= processChanges; i++ {
		data := processPatch(i)
		tip, err = q.Capture(tip, len(data), func() ([]byte, error) { return data, nil })
		if err != nil {
			return err
		}
		if i%processBatch == 0 {
			n, err := q.Drain(ctx, send)
			if err != nil {
				return err
			}
			if n != processBatch {
				return cr.ErrSequence
			}
		}
	}
	return q.Close()
}
