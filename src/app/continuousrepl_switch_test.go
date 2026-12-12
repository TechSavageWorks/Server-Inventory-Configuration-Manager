package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Test-only endpoint. Both slots and their stream identities are provisioned
// locally. A request cannot supply a path, a new snapshot or a third epoch.
const switchTestPath = "/v1/target/test-switch"

type switchPair struct{ Original, Replacement cr.Stream }
type switchReply struct {
	Pair  switchPair
	Proof []byte
}

func (p switchPair) verify(raw []byte) error {
	var reply switchReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return err
	}
	if reply.Pair != p {
		return cr.ErrStream
	}
	_, err := p.Replacement.VerifySeedReply(reply.Proof)
	return err
}

type switchFixture struct {
	pair     switchPair
	selector *cr.EpochSelector
	drop     atomic.Int32
}

func (h *switchFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != switchTestPath {
		http.NotFound(w, r)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	var p switchPair
	if err != nil || json.Unmarshal(raw, &p) != nil || p != h.pair {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if h.drop.CompareAndSwap(1, 0) {
		panic(http.ErrAbortHandler)
	}
	reply, err := h.selectPair(p)
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if h.drop.CompareAndSwap(2, 0) {
		panic(http.ErrAbortHandler)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(reply)
}

func (h *switchFixture) selectPair(p switchPair) ([]byte, error) {
	if err := h.selector.Switch(p.Replacement); err != nil {
		return nil, err
	}
	active, q, dst, err := h.selector.OpenActive()
	if err != nil {
		return nil, err
	}
	proof, err := dst.SeedReceipt()
	if err = errors.Join(err, q.Close(), dst.Close()); err != nil {
		return nil, err
	}
	if active != p.Replacement {
		return nil, cr.ErrStream
	}
	data, err := proof.MarshalBinary()
	if err != nil {
		return nil, err
	}
	return json.Marshal(switchReply{p, data})
}

func TestContinuousReplicationPairedSwitch(t *testing.T) {
	for _, restart := range []string{"client", "receiver"} {
		for _, point := range []string{"before", "after"} {
			t.Run(restart+"/"+point, func(t *testing.T) {
				exercisePairedSwitch(t, restart, point)
			})
		}
	}
}

func exercisePairedSwitch(t *testing.T, restart, point string) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, folder := t.TempDir(), t.TempDir()
	stream := func(epoch, image string, cursor uint64) cr.Stream {
		t.Helper()
		seed, err := cr.MeasureSeed(cursor, bytes.NewBufferString(image))
		check(err)
		return cr.Stream{Job: "switch", Volume: "synthetic", Epoch: epoch, Seed: seed}
	}
	pair := switchPair{
		stream("0123456789abcdef0123456789abcdef", "abcd", 10),
		stream("abcdef0123456789abcdef0123456789", "aXcd", 11),
	}
	dir := filepath.Join(root, cr.OriginalSlot)
	check(os.Mkdir(dir, 0700))
	q, err := cr.CreateBufferedSource(dir, pair.Original, 256, 256)
	check(err)
	defer q.Close()
	dst, err := cr.CreateTarget(dir, pair.Original, 256)
	check(err)
	defer dst.Close()
	proof, err := dst.InstallSeed(pair.Original, bytes.NewBufferString("abcd"))
	check(err)
	check(q.ConfirmSeed(proof))
	// Only the input ring has the final patch. The switch must include it.
	_, err = q.Capture(pair.Original.Boundary(), 5, func() ([]byte, error) { return []byte{0, 0, 0, 1, 'X'}, nil })
	check(err)
	check(q.Close())
	check(dst.Close())
	sel, err := cr.CreateSelector(root, pair.Original, 40<<10)
	check(err)
	defer func() { check(sel.Close()) }()
	check(sel.Stage(pair.Replacement, cr.SlotLimits{Queue: 256, Input: 256, History: 256}, bytes.NewBufferString("aXcd")))
	identity, err := vmNewReceiverIdentity("switch-test")
	check(err)
	address := "127.0.0.1:0"
	var receiver *vmReceiver
	var handler *switchFixture
	start := func() {
		t.Helper()
		handler = &switchFixture{pair: pair, selector: sel}
		receiver, err = startVMReceiverWith(address, vmReceiverConfig{Folder: folder, Identity: identity, TargetHandler: handler}, nil)
		check(err)
		address = "127.0.0.1:" + strconv.Itoa(receiver.Port())
	}
	start()
	defer func() {
		if receiver != nil {
			check(receiver.Stop())
		}
	}()
	client, err := newReplTargetClient(address, identity.Thumbprint, identity.Code)
	check(err)
	defer func() {
		if client != nil {
			client.client.CloseIdleConnections()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	post := func(p switchPair, want int) []byte {
		t.Helper()
		body, err := json.Marshal(p)
		check(err)
		status, _, reply, err := client.do(ctx, http.MethodPost, switchTestPath, "", body)
		if want == 0 {
			if err == nil || ctx.Err() != nil || handler.drop.Load() != 0 {
				t.Fatalf("missing injected disconnect: %d %v", status, err)
			}
			return nil
		}
		check(err)
		if status != want {
			t.Fatalf("status %d, want %d", status, want)
		}
		return reply
	}
	assertActive := func(want cr.Stream) {
		t.Helper()
		active, q, dst, err := sel.OpenActive()
		check(err)
		head, err := q.InputHead()
		check(err)
		check(q.Close())
		check(dst.Close())
		if active != want || head.Cursor != 11 {
			t.Fatal("wrong selected epoch or lost input")
		}
	}
	staleOld, staleNew := pair, pair
	staleOld.Original.Seed.Cursor--
	staleNew.Replacement.Seed.Cursor++
	reject := func() {
		post(staleOld, http.StatusBadRequest)
		post(staleNew, http.StatusBadRequest)
		post(switchPair{Replacement: pair.Replacement}, http.StatusBadRequest)
		post(switchPair{Original: pair.Original}, http.StatusBadRequest)
	}
	reject()
	assertActive(pair.Original)
	want := pair.Original
	handler.drop.Store(1)
	if point == "after" {
		want = pair.Replacement
		handler.drop.Store(2)
	}
	// Retain only the request across client recreation. No pairing material
	// belongs in this fixture file.
	pending := filepath.Join(t.TempDir(), "pending.json")
	request, err := json.Marshal(pair)
	check(err)
	check(os.WriteFile(pending, request, 0600))
	retry := pair
	post(retry, 0)
	if restart == "receiver" {
		// Keep the client and its pinned identity. Reopen only receiver state.
		check(receiver.Stop())
		receiver = nil
		check(sel.Close())
		reopened, err := cr.OpenSelector(root, pair.Original)
		check(err)
		sel = reopened
		start()
	} else {
		client.client.CloseIdleConnections()
		retry = switchPair{}
		saved, err := os.ReadFile(pending)
		check(err)
		check(json.Unmarshal(saved, &retry))
		client, err = newReplTargetClient(address, identity.Thumbprint, identity.Code)
		check(err)
	}
	assertActive(want)
	reject()
	assertActive(want)
	reply := post(retry, http.StatusOK)
	check(retry.verify(reply))
	if staleOld.verify(reply) == nil || staleNew.verify(reply) == nil {
		t.Fatal("accepted reply for another pair")
	}
	var bad switchReply
	check(json.Unmarshal(reply, &bad))
	bad.Proof[0] ^= 1
	damaged, err := json.Marshal(bad)
	check(err)
	if pair.verify(damaged) == nil {
		t.Fatal("accepted damaged proof")
	}
	assertActive(pair.Replacement)
	// A delayed retry after delivery must not reset the replacement.
	_, q, dst, err = sel.OpenActive()
	check(err)
	defer q.Close()
	defer dst.Close()
	tip, err := q.Capture(pair.Replacement.Boundary(), 5, func() ([]byte, error) { return []byte{0, 0, 0, 2, 'Y'}, nil })
	check(err)
	check(q.CatchUp())
	rec, err := q.Next()
	check(err)
	ack, err := dst.Apply(rec)
	check(err)
	check(q.Acknowledge(ack))
	check(q.Close())
	check(dst.Close())
	check(retry.verify(post(retry, http.StatusOK)))
	active, q, dst, err := sel.OpenActive()
	check(err)
	defer q.Close()
	defer dst.Close()
	head, err := q.InputHead()
	check(err)
	progress, err := dst.Progress()
	check(err)
	if active != pair.Replacement || head != tip || progress.Applied != 1 {
		t.Fatal("retry reset replacement progress")
	}
}
