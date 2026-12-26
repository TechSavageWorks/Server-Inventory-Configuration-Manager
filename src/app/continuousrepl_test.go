package main

// This loopback fixture is compiled only into the test binary. No application
// listener, service, job or production route imports the experimental stream.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

const streamTestPath = "/v1/target/test-stream"
const streamTestGroupLimit = 192 << 10

type streamTestRequest struct {
	Stream     cr.Stream
	Action     string
	Image      []byte
	Record     cr.Record
	Generation uint64
	Group      []cr.Record `json:",omitempty"`
}

// Only the already-paired receiver dispatches here. Its target is fixed before
// startup. Neither a directory nor a target selector comes from the request.
type streamTestHandler struct {
	id      cr.Stream
	target  *cr.Target
	drop    atomic.Bool
	grouped bool
	// Optional single-owner test hook. Only a paired, serialized trial
	// may release its target for independent inspection during Pause.
	reopenPaused func(uint64) (*cr.Target, error)
}

func (h *streamTestHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != streamTestPath {
		http.NotFound(w, r)
		return
	}
	limit := int64(32 << 10)
	if h.grouped {
		limit = streamTestGroupLimit
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var req streamTestRequest
	if err != nil || json.Unmarshal(raw, &req) != nil || req.Stream != h.id ||
		(req.Action == "group") != (req.Group != nil) || (req.Action == "group" && !h.grouped) || (h.grouped && req.Action == "deliver") {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if h.grouped {
		canonical, e := json.Marshal(req)
		if e != nil || !bytes.Equal(canonical, raw) || req.Action == "seed" || req.Image != nil ||
			req.Record.Stream != (cr.Stream{}) || req.Record.Sequence != 0 || req.Record.Previous != ([32]byte{}) ||
			req.Record.Digest != ([32]byte{}) || req.Record.Payload != nil || (req.Action == "group" && req.Generation != 0) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	if h.target == nil {
		if !h.grouped || req.Action != "resume" || h.reopenPaused == nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		target, err := h.reopenPaused(req.Generation)
		if err != nil || target == nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		h.target, h.reopenPaused = target, nil
	}
	var reply []byte
	switch req.Action {
	case "seed", "confirm":
		var proof cr.SeedReceipt
		if req.Action == "seed" {
			proof, err = h.target.InstallSeed(req.Stream, bytes.NewReader(req.Image))
		} else {
			proof, err = h.target.SeedReceipt()
		}
		if err == nil {
			reply, err = proof.MarshalBinary()
		}
	case "deliver":
		var ack cr.Receipt
		ack, err = h.target.Apply(req.Record)
		if err == nil {
			reply, err = ack.MarshalBinary()
		}
	case "group":
		var ack cr.Receipt
		ack, err = h.target.ApplyGroup(req.Group)
		if err == nil {
			reply, err = ack.MarshalBinary()
		}
	case "pause", "resume":
		err = h.target.SetPaused(req.Stream, req.Generation, req.Action == "pause")
	default:
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if h.drop.Swap(false) {
		// Abort after commit, before the client receives a status or receipt.
		panic(http.ErrAbortHandler)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(reply)
}

func TestContinuousReplicationGroupProtocol(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	seed, err := cr.MeasureSeed(17, bytes.NewBufferString("baseline"))
	check(err)
	id := cr.Stream{Job: "test", Volume: "group", Epoch: "1234567890abcdef1234567890abcdef", Seed: seed}
	dir := t.TempDir()
	src, err := cr.CreateBufferedSource(dir, id, int64(streamTestQueueLimit(t, id)), 64<<10)
	check(err)
	defer src.Close()
	dst, err := cr.CreateTarget(dir, id, 64<<10)
	check(err)
	defer dst.Close()
	proof, err := dst.InstallSeed(id, bytes.NewBufferString("baseline"))
	check(err)
	check(src.ConfirmSeed(proof))
	lengths := make([]int, cr.MaxDeliveryGroup)
	for i := range lengths {
		lengths[i] = 950
	}
	tip, err := src.CaptureBatch(id.Boundary(), lengths, func(i int) ([]byte, error) {
		return bytes.Repeat([]byte{byte(i)}, lengths[i]), nil
	})
	check(err)
	h := streamTestHandler{id: id, target: dst}
	request := func(data []byte, status int) []byte {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, streamTestPath, bytes.NewReader(data)))
		if rec.Code != status || (status != http.StatusOK && rec.Body.Len() != 0) {
			t.Fatalf("status %d, want %d, body length %d", rec.Code, status, rec.Body.Len())
		}
		return rec.Body.Bytes()
	}
	encode := func(req streamTestRequest) []byte { raw, err := json.Marshal(req); check(err); return raw }
	n, err := src.DrainGroups(context.Background(), func(_ context.Context, g []cr.Record) ([]byte, error) {
		if len(g) != len(lengths) {
			t.Fatal("expected one full group")
		}
		req := streamTestRequest{Stream: id, Action: "group", Group: g}
		raw := encode(req)
		if len(raw) <= 32<<10 || len(raw) >= streamTestGroupLimit {
			t.Fatalf("unexpected size %d", len(raw))
		}
		request(encode(streamTestRequest{Stream: id, Action: "group", Group: g[:1]}), http.StatusBadRequest)
		request(raw, http.StatusBadRequest)
		h.grouped = true
		request(encode(streamTestRequest{Stream: id, Action: "deliver", Record: g[0]}), http.StatusBadRequest)
		request(encode(streamTestRequest{Stream: id, Action: "group", Record: g[0], Group: g}), http.StatusBadRequest)
		request(encode(streamTestRequest{Stream: id, Action: "pause", Generation: 1, Group: g}), http.StatusBadRequest)
		request(append([]byte(" "), raw...), http.StatusBadRequest)
		request(bytes.Replace(raw, []byte("{"), []byte("{\"Generation\":0,"), 1), http.StatusBadRequest)
		request(bytes.Repeat([]byte{' '}, streamTestGroupLimit+1), http.StatusBadRequest)
		request(encode(streamTestRequest{Stream: id, Action: "group", Group: g[1:]}), http.StatusConflict)
		check(dst.SetPaused(id, 1, true))
		request(raw, http.StatusConflict)
		check(dst.SetPaused(id, 2, false))
		p, err := dst.Progress()
		check(err)
		if p.Applied != 0 || p.Pending {
			t.Fatal("invalid messages advanced receiver")
		}
		want := request(raw, http.StatusOK)
		if !bytes.Equal(want, request(raw, http.StatusOK)) {
			t.Fatal("group proof changed")
		}
		return want, nil
	})
	check(err)
	p, err := src.Progress()
	check(err)
	if n != cr.MaxDeliveryGroup || p.AppliedCursor != tip.Cursor || p.StoredBytes != 0 {
		t.Fatal("cumulative response did not retire the group")
	}
	request(encode(streamTestRequest{Action: "pause", Stream: id, Generation: 3}), http.StatusOK)
	check(dst.Close())
	h.target = nil
	resume := encode(streamTestRequest{Action: "resume", Stream: id, Generation: 4})
	request(resume, http.StatusConflict)
	calls := 0
	h.reopenPaused = func(generation uint64) (*cr.Target, error) {
		calls++
		if generation != 4 {
			return nil, cr.ErrPaused
		}
		return cr.OpenTarget(dir, id)
	}
	request(encode(streamTestRequest{Action: "confirm", Stream: id}), http.StatusConflict)
	request(encode(streamTestRequest{Action: "pause", Stream: id, Generation: 5}), http.StatusConflict)
	request(encode(streamTestRequest{Action: "resume", Stream: id, Generation: 2}), http.StatusConflict)
	if calls != 1 || h.target != nil {
		t.Fatal("changed inspected receiver before valid Resume")
	}
	request(resume, http.StatusOK)
	defer h.target.Close()
	state, err := h.target.Progress()
	check(err)
	if calls != 2 || h.reopenPaused != nil || state.Paused || state.PauseGeneration != 4 || state.AppliedCursor != tip.Cursor {
		t.Fatal("wrong reopened receiver")
	}
}

func TestContinuousReplicationPairedLoopback(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	image := []byte("snapshot at cursor 90")
	seed, err := cr.MeasureSeed(90, bytes.NewReader(image))
	check(err)
	id := cr.Stream{Job: "fixture", Volume: "test-volume", Epoch: "1234567890abcdef1234567890abcdef", Seed: seed}
	srcDir, dstDir, folder := t.TempDir(), t.TempDir(), t.TempDir()
	q, err := cr.CreateBufferedSource(srcDir, id, 256, 128)
	check(err)
	tip := id.Boundary()
	var expected [][]byte
	add := func(value string) {
		t.Helper()
		data := []byte(value)
		next, err := q.Capture(tip, len(data), func() ([]byte, error) { return data, nil })
		check(err)
		expected = append(expected, data)
		tip = next
	}
	t.Cleanup(func() {
		if q != nil {
			check(q.Close())
		}
	})
	dst, err := cr.CreateTarget(dstDir, id, 256)
	check(err)
	t.Cleanup(func() {
		if dst != nil {
			check(dst.Close())
		}
	})
	identity, err := vmNewReceiverIdentity("test-receiver")
	check(err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var receiver *vmReceiver
	var client *replTargetClient
	var handler *streamTestHandler
	start := func() {
		t.Helper()
		handler = &streamTestHandler{id: id, target: dst}
		config := vmReceiverConfig{Folder: folder, Identity: identity, TargetHandler: handler}
		var err error
		receiver, err = startVMReceiverWith("127.0.0.1:0", config, nil)
		check(err)
		address := "127.0.0.1:" + strconv.Itoa(receiver.Port())
		client, err = newReplTargetClient(address, identity.Thumbprint, identity.Code)
		check(err)
	}
	stop := func() {
		t.Helper()
		if client != nil {
			client.client.CloseIdleConnections()
			client = nil
		}
		if receiver != nil {
			check(receiver.Stop())
			receiver = nil
		}
	}
	t.Cleanup(stop)
	restart := func() {
		t.Helper()
		stop()
		check(q.Close())
		check(dst.Close())
		var err error
		q, err = cr.OpenBufferedSource(srcDir, id)
		check(err)
		if head, err := q.InputHead(); err != nil || head != tip {
			t.Fatalf("wrong input commitment at restart: %v", err)
		}
		dst, err = cr.OpenTarget(dstDir, id)
		check(err)
		start()
	}
	post := func(req streamTestRequest, want int) []byte {
		t.Helper()
		raw, err := json.Marshal(req)
		check(err)
		status, _, reply, err := client.do(ctx, http.MethodPost, streamTestPath, "", raw)
		if want == 0 {
			if err == nil || ctx.Err() != nil || handler.drop.Load() {
				t.Fatalf("expected a dropped reply after commit, got %d, %v", status, err)
			}
			return nil
		}
		check(err)
		if status != want {
			t.Fatalf("%s status %d, want %d", req.Action, status, want)
		}
		return reply
	}
	start()
	add("changed during seed")
	check(q.CatchUp())
	foreign := id
	foreign.Volume = "other-volume"
	post(streamTestRequest{Stream: foreign, Action: "seed", Image: image}, http.StatusBadRequest)
	handler.drop.Store(true)
	post(streamTestRequest{Stream: id, Action: "seed", Image: image}, 0)
	restart()
	if _, err = q.Next(); !errors.Is(err, cr.ErrPhase) {
		t.Fatalf("delivery before proof: %v", err)
	}
	proof, err := id.VerifySeedReply(post(streamTestRequest{Stream: id, Action: "confirm"}, http.StatusOK))
	check(err)
	check(q.ConfirmSeed(proof))
	first, err := q.Next()
	check(err)
	deliver := streamTestRequest{Stream: id, Action: "deliver", Record: first}
	stale := deliver
	stale.Record.Stream.Epoch = "abcdef1234567890abcdef1234567890"
	post(stale, http.StatusConflict)
	handler.drop.Store(true)
	post(deliver, 0)
	before, err := dst.Progress()
	check(err)
	if before.Applied != 1 {
		t.Fatal("receiver did not commit before disconnection")
	}
	restart()
	retry, err := q.Next()
	check(err)
	if retry.Digest != first.Digest {
		t.Fatal("lost the original unacknowledged input")
	}
	deliver.Record = retry
	ack, err := retry.VerifyReply(post(deliver, http.StatusOK))
	check(err)
	check(q.Acknowledge(ack))
	after, err := dst.Progress()
	check(err)
	if before != after {
		t.Fatal("redelivery duplicated the committed change")
	}

	add("queued before pause")
	check(q.CatchUp())
	second, err := q.Next()
	check(err)
	deliver.Record = second
	check(q.SetPaused(id, 1, true))
	pause := streamTestRequest{Stream: id, Action: "pause", Generation: 1}
	handler.drop.Store(true)
	post(pause, 0)
	restart()
	post(pause, http.StatusOK)
	post(deliver, http.StatusConflict)
	if _, err = q.Next(); !errors.Is(err, cr.ErrPaused) {
		t.Fatalf("delivery after pause: %v", err)
	}
	add("retained while paused")
	restart() // Only the independent input ring has the change at this point.
	if s, err := q.Progress(); err != nil || !s.Paused || s.CapturedCursor != 92 || s.DeferredThrough != 93 {
		t.Fatalf("lost paused input during restart: %+v %v", s, err)
	}
	check(q.CatchUp())
	post(streamTestRequest{Stream: id, Action: "resume", Generation: 2}, http.StatusOK)
	check(q.SetPaused(id, 2, false))
	post(pause, http.StatusConflict)
	for _, seq := range []uint64{2, 3} {
		r, err := q.Next()
		check(err)
		if r.Sequence != seq || !bytes.Equal(r.Payload, expected[seq-1]) {
			t.Fatalf("bad change %d", seq)
		}
		deliver.Record = r
		ack, err := r.VerifyReply(post(deliver, http.StatusOK))
		check(err)
		check(q.Acknowledge(ack))
	}
	restart()
	source, err := q.Progress()
	check(err)
	target, err := dst.Progress()
	check(err)
	if source.StoredBytes != 0 || source.AppliedCursor != 93 || target.AppliedCursor != 93 || source.Paused || target.Paused {
		t.Fatalf("wrong final positions: %+v %+v", source, target)
	}

	// Lose a subsequent change at the producer. Reopen must refuse the old
	// epoch, even if an operator tries to resume. Reconcile into fresh files
	// using a new snapshot, while preserving the last confirmed target.
	_, err = q.Capture(tip, 1, func() ([]byte, error) { return nil, io.ErrUnexpectedEOF })
	if !errors.Is(err, cr.ErrReconcile) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("capture gap: %v", err)
	}
	stop()
	check(q.Close())
	check(dst.Close())
	if old, err := cr.OpenBufferedSource(srcDir, id); !errors.Is(err, cr.ErrReconcile) || old != nil {
		t.Fatalf("reopened after loss: %v", err)
	}
	oldDir, oldID := dstDir, id
	srcDir, dstDir = t.TempDir(), t.TempDir()
	image = []byte("fresh snapshot includes change 94")
	id.Seed, err = cr.MeasureSeed(94, bytes.NewReader(image))
	check(err)
	id.Epoch = "fedcba9876543210fedcba9876543210"
	tip = id.Boundary()
	expected = nil
	q, err = cr.CreateBufferedSource(srcDir, id, 256, 128)
	check(err)
	dst, err = cr.CreateTarget(dstDir, id, 256)
	check(err)
	start()
	post(deliver, http.StatusBadRequest)
	proof, err = id.VerifySeedReply(post(streamTestRequest{Stream: id, Action: "seed", Image: image}, http.StatusOK))
	check(err)
	check(q.ConfirmSeed(proof))
	deliver.Stream = id // The old inner record still belongs to the previous epoch.
	post(deliver, http.StatusConflict)
	add("first change after reconciliation")
	check(q.CatchUp())
	r, err := q.Next()
	check(err)
	if r.Sequence != 1 {
		t.Fatal("new epoch did not restart at sequence one")
	}
	ack, err = r.VerifyReply(post(streamTestRequest{Stream: id, Action: "deliver", Record: r}, http.StatusOK))
	check(err)
	check(q.Acknowledge(ack))
	restart()
	target, err = dst.Progress()
	check(err)
	if target.AppliedCursor != 95 {
		t.Fatalf("reconciled position: %+v", target)
	}
	oldTarget, err := cr.OpenTarget(oldDir, oldID)
	check(err)
	defer oldTarget.Close()
	previous, err := oldTarget.Progress()
	check(err)
	if previous.AppliedCursor != 93 {
		t.Fatal("reconciliation modified the prior target")
	}

	// Hold a real paired reply across a complete Pause and Resume. Even
	// though the target committed it, the old drain must retain the record.
	add("waiting for a reply")
	var held []byte
	send := func(r cr.Record) []byte {
		return post(streamTestRequest{Stream: id, Action: "deliver", Record: r}, http.StatusOK)
	}
	n, err := q.Drain(ctx, func(_ context.Context, r cr.Record) ([]byte, error) {
		held = send(r)
		check(q.SetPaused(id, 1, true))
		post(streamTestRequest{Stream: id, Action: "pause", Generation: 1}, http.StatusOK)
		add("captured during pause")
		post(streamTestRequest{Stream: id, Action: "resume", Generation: 2}, http.StatusOK)
		check(q.SetPaused(id, 2, false))
		return held, nil
	})
	if !errors.Is(err, cr.ErrPaused) || n != 0 {
		t.Fatalf("accepted a late reply across Resume: %d, %v", n, err)
	}
	restart()
	source, err = q.Progress()
	check(err)
	target, err = dst.Progress()
	check(err)
	if source.AppliedCursor != 95 || target.AppliedCursor != 96 || source.DeferredThrough != 97 ||
		source.PauseGeneration != 2 || target.PauseGeneration != 2 || source.Paused || target.Paused {
		t.Fatalf("wrong positions after Resume: %+v %+v", source, target)
	}
	stats, err := q.DrainPaced(ctx, 1<<20, func(_ context.Context, r cr.Record) ([]byte, error) {
		reply := send(r)
		if r.Sequence == 2 {
			duplicate, err := dst.Progress()
			check(err)
			if !bytes.Equal(reply, held) || duplicate != target {
				t.Fatal("retry changed the committed reply or target")
			}
		}
		return reply, nil
	})
	check(err)
	restart()
	source, err = q.Progress()
	check(err)
	target, err = dst.Progress()
	check(err)
	if stats.ConfirmedRecords != 2 || stats.FinalBacklog != 0 || source.StoredBytes != 0 ||
		source.AppliedCursor != 97 || target.AppliedCursor != 97 {
		t.Fatalf("paired retry did not converge: %+v %+v %+v", stats, source, target)
	}
}
