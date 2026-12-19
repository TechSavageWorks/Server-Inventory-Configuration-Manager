//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

func checkReturnParts(t *testing.T) {
	for _, n := range []int{1, appReturnChunk - 1, appReturnChunk, appReturnChunk + 1, 2 * appReturnChunk, 2*appReturnChunk + 1} {
		file := make([]byte, n)
		for i := range file {
			file[i] = byte(i ^ (i >> 9))
		}
		files := [][]byte{{1}, file, {2, 3}}
		parts := appReturnParts(files)
		if len(parts) != 2+(n+appReturnChunk-1)/appReturnChunk || !bytes.Equal(parts[0], files[0]) ||
			!bytes.Equal(parts[len(parts)-1], files[2]) || !bytes.Equal(bytes.Join(parts[1:len(parts)-1], nil), file) {
			t.Fatalf("lost return file boundary at length %d", n)
		}
		for _, part := range parts {
			if len(part) == 0 || len(part) > appReturnChunk || cap(part) != len(part) {
				t.Fatal("invalid return chunk")
			}
		}
	}
}

// Offer the old, unsplit report to a private handler with the correct
// stream, next position and digest. A body rejection must leave the
// target untouched. The real network return has separate journals.
func rejectWholeReport(t *testing.T, dst *cr.Target, offset int, report []byte) {
	t.Helper()
	before, tip, err := dst.FixtureImage()
	trialOK(t, err)
	payload := binary.BigEndian.AppendUint32(nil, uint32(offset))
	payload = append(payload, report...)
	next, err := tip.Advance(payload)
	trialOK(t, err)
	record := cr.Record{Stream: tip.Stream, Sequence: next.Cursor - tip.Stream.Seed.Cursor,
		Previous: tip.Digest, Payload: payload, Digest: next.Digest}
	raw, err := json.Marshal(streamTestRequest{Stream: tip.Stream, Action: "deliver", Record: record})
	trialOK(t, err)
	if len(raw) <= 32<<10 {
		t.Fatal("expected oversized unsplit report")
	}
	h := streamTestHandler{id: tip.Stream, target: dst}
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, httptest.NewRequest(http.MethodPost, streamTestPath, bytes.NewReader(raw)))
	after, point, err := dst.FixtureImage()
	trialOK(t, err)
	if resp.Code != http.StatusBadRequest || resp.Body.Len() != 0 || point != tip || !bytes.Equal(after, before) {
		t.Fatal("unbounded report or unexpected receipt")
	}
	t.Logf("unsplit report refused with status 400, target unchanged, request bytes=%d", len(raw))
}

// Use only a private copy of the verified application return, in the
// original source guest with its peer off. Reopen after applying each
// record but before acknowledging it. Do not alter the network journals.
func checkReturnBacklog(t *testing.T, original cr.Stream, seed, received []byte, offset int, files [][]byte) {
	t.Helper()
	if len(files) != 3 || len(received) != len(seed) || offset <= 0 || offset >= len(seed) ||
		!bytes.Equal(received[:offset], seed[:offset]) {
		t.Fatal("unexpected closed return")
	}
	id := original
	var nonce [16]byte
	_, err := rand.Read(nonce[:])
	trialOK(t, err)
	id.Epoch, id.Volume = hex.EncodeToString(nonce[:]), "private-reopen"
	if id.Epoch == original.Epoch {
		t.Fatal("return epoch reused")
	}

	dir := t.TempDir()
	q, err := cr.CreateBufferedSource(dir, id, returnLimit, returnLimit)
	trialOK(t, err)
	defer func() {
		if err := q.Close(); err != nil {
			t.Error(err)
		}
	}()
	dst, err := cr.CreateTarget(dir, id, returnLimit)
	trialOK(t, err)
	defer func() {
		if err := dst.Close(); err != nil {
			t.Error(err)
		}
	}()
	receipt, err := dst.InstallSeed(id, bytes.NewReader(seed))
	trialOK(t, err)
	trialOK(t, q.ConfirmSeed(receipt))
	checkReturnParts(t)
	parts := appReturnParts(files)
	reportOffset := offset + len(files[0]) + len(files[1])
	var largest int
	tip := traceReturn(t, id, offset, parts, q)
	left := int64(len(received) - offset + 4*len(parts))
	check := func(n int, paused bool, generation uint64) {
		t.Helper()
		view, err := q.Backlog()
		trialOK(t, err)
		if view.Head != tip || view.Records() != uint64(n) || view.PayloadBytes() != left ||
			view.Paused != paused || view.PauseGeneration != generation {
			t.Fatal("unexpected return backlog")
		}
	}
	check(len(parts), false, 0)
	trialOK(t, q.CatchUp())
	hash := sha256.Sum256(received)
	witness := cr.FrozenFixture{Tip: tip, ImageDigest: hash}
	reopen := func() {
		t.Helper()
		trialOK(t, q.Close())
		trialOK(t, dst.Close())
		next, err := cr.OpenBufferedSource(dir, id)
		trialOK(t, err)
		q = next
		nextTarget, err := cr.OpenTarget(dir, id)
		trialOK(t, err)
		dst = nextTarget
	}

	for i, part := range parts {
		gen := uint64(2*i + 1)
		check(len(parts)-i, false, gen-1)
		record, err := q.Next()
		trialOK(t, err)
		if record.Sequence != uint64(i+1) || len(record.Payload) != len(part)+4 || binary.BigEndian.Uint32(record.Payload[:4]) != uint32(offset) || !bytes.Equal(record.Payload[4:], part) {
			t.Fatal("unexpected archived record")
		}
		raw, err := json.Marshal(streamTestRequest{Stream: id, Action: "deliver", Record: record})
		trialOK(t, err)
		if len(raw) > 32<<10 {
			t.Fatal("encoded application request exceeds the test receiver limit")
		}
		if len(raw) > largest {
			largest = len(raw)
		}
		if offset == reportOffset {
			rejectWholeReport(t, dst, offset, files[2])
		}
		ack, err := dst.Apply(record)
		trialOK(t, err)
		trialOK(t, q.SetPaused(id, gen, true))
		trialOK(t, dst.SetPaused(id, gen, true))
		reopen()
		check(len(parts)-i, true, gen)
		if !errors.Is(q.Acknowledge(ack), cr.ErrPaused) {
			t.Fatal("advanced a paused receipt")
		}
		if _, err := dst.Apply(record); !errors.Is(err, cr.ErrPaused) {
			t.Fatal("reapplied a paused record")
		}
		offset += len(part)
		got, point, err := dst.FixtureImage()
		trialOK(t, err)
		if point.Cursor != record.Sequence || point.Digest != record.Digest || point.Stream != id || len(got) != len(received) ||
			!bytes.Equal(got[:offset], received[:offset]) || !bytes.Equal(got[offset:], seed[offset:]) {
			t.Fatal("wrong application prefix after reopen")
		}
		local := dst.CheckFrozenTarget(tip, gen)
		if (i+1 == len(parts) && local != nil) || (i+1 < len(parts) && !errors.Is(local, cr.ErrSequence)) {
			t.Fatal("wrong local return boundary")
		}
		witness.PauseGeneration = gen
		err = q.InspectFrozen(dst, witness, func([]byte) error {
			t.Fatal("unconfirmed return reached application verification")
			return nil
		})
		if !errors.Is(err, cr.ErrSequence) {
			t.Fatal("accepted unconfirmed application return")
		}
		trialOK(t, dst.SetPaused(id, gen+1, false))
		trialOK(t, q.SetPaused(id, gen+1, false))
		retry, err := q.Next()
		trialOK(t, err)
		if retry.Stream != id || retry.Sequence != record.Sequence || retry.Previous != record.Previous || retry.Digest != record.Digest || !bytes.Equal(retry.Payload, record.Payload) {
			t.Fatal("restart changed the pending record")
		}
		duplicate, err := dst.Apply(retry)
		trialOK(t, err)
		if duplicate != ack {
			t.Fatal("duplicate changed the receipt")
		}
		trialOK(t, q.Acknowledge(duplicate))
		left -= int64(len(record.Payload))
		check(len(parts)-i-1, false, gen+1)
	}
	if left != 0 || offset != len(received) {
		t.Fatal("unaccounted return bytes")
	}
	witness.PauseGeneration = uint64(2*len(parts) + 1)
	trialOK(t, q.SetPaused(id, witness.PauseGeneration, true))
	trialOK(t, dst.SetPaused(id, witness.PauseGeneration, true))
	reopen()
	check(0, true, witness.PauseGeneration)
	checked := 0
	trialOK(t, q.InspectFrozen(dst, witness, func(view []byte) error {
		checked++
		if !bytes.Equal(view, received) {
			return cr.ErrReconcile
		}
		return nil
	}))
	if checked != 1 {
		t.Fatal("missing confirmed inspection")
	}
	t.Logf("private return records=%d lost=%d reopens=%d largest_request=%d partial or unconfirmed releases refused", len(parts), len(parts), len(parts)+1, largest)
}
