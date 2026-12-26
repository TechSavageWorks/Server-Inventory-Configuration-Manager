package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// The test transport serializes every record independently, including the
// stream identity. Choose the delivery ring before capture. Once a group
// has been sent, even a lost reply must be retried with the same boundaries.
const streamTestFrameHeader = 4 + sha256.Size

func streamTestJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func streamTestQueueLimit(t *testing.T, id cr.Stream) int {
	t.Helper()
	// Use the actual escaped names and seed, but reserve the widest decimal
	// sequence and digest elements. A non-nil empty payload includes quotes.
	r := cr.Record{Stream: id, Sequence: math.MaxUint64, Payload: []byte{}}
	for i := range r.Digest {
		r.Digest[i], r.Previous[i] = 255, 255
	}
	req := streamTestRequest{Action: "group", Stream: id, Group: []cr.Record{r}}
	per := len(streamTestJSON(t, r)) + 1 // comma between consecutive records
	fixed := len(streamTestJSON(t, req)) - per
	limit := streamTestGroupLimit
	for n := 1; n <= cr.MaxDeliveryGroup; n++ {
		// Base64 needs four characters per three bytes, rounded up for
		// each record. With p total bytes, at most floor((p+2*n)/3)
		// blocks are needed. Solve for p, then include the ring headers.
		blocks := (streamTestGroupLimit - fixed - n*per) / 4
		if blocks < n {
			t.Fatal("test route cannot hold a full group of minimal records")
		}
		capacity := 3*blocks + 2 - 2*n + n*streamTestFrameHeader
		if capacity < limit {
			limit = capacity
		}
	}
	return limit
}

// Construct a serialized upper bound only. The synthetic identifiers and
// digests are deliberately as wide as possible, without allocating a seed.
func TestContinuousReplicationGroupEncoding(t *testing.T) {
	name := strings.Repeat("&", 128)
	id := cr.Stream{Job: name, Volume: name, Epoch: "0123456789abcdef0123456789abcdef",
		Seed: cr.Seed{Cursor: math.MaxUint64 - 1, Bytes: 1 << 40}}
	for i := range id.Seed.Digest {
		id.Seed.Digest[i] = 255
	}
	capacity := streamTestQueueLimit(t, id)
	if capacity != 45354 {
		t.Fatalf("review test envelope budget: got %d stored bytes", capacity)
	}
	var group []cr.Record
	for n := 1; n <= cr.MaxDeliveryGroup; n++ {
		// Lengths congruent to one mod three maximize the independent
		// padding. Leave all the remaining bytes in the final record.
		group = append(group, cr.Record{Stream: id, Sequence: math.MaxUint64, Digest: id.Seed.Digest, Previous: id.Seed.Digest})
		size := capacity - n*streamTestFrameHeader - 7*(n-1)
		group[n-1].Payload = make([]byte, size)
		req := streamTestRequest{Stream: id, Action: "group", Group: group}
		if got := len(streamTestJSON(t, req)); got > streamTestGroupLimit {
			t.Fatalf("%d records use %d bytes", n, got)
		}
		if n == cr.MaxDeliveryGroup {
			group[n-1].Payload = append(group[n-1].Payload, 0)
			if len(streamTestJSON(t, req)) <= streamTestGroupLimit {
				t.Fatal("expected one more stored byte to exceed the test envelope")
			}
		}
		group[n-1].Payload = group[n-1].Payload[:7]
	}
}

func TestContinuousReplicationGroupAdmission(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	seed := make([]byte, 128<<10)
	measured, err := cr.MeasureSeed(math.MaxUint64-1024, bytes.NewReader(seed))
	check(err)
	name := strings.Repeat("&", 128)
	id := cr.Stream{Job: name, Volume: name, Epoch: "0123456789abcdef0123456789abcdef", Seed: measured}
	capacity := streamTestQueueLimit(t, id)
	maxPayload := capacity - streamTestFrameHeader
	dir := t.TempDir()
	q, err := cr.CreateBufferedSource(dir, id, int64(capacity), int64(2*capacity))
	check(err)
	t.Cleanup(func() {
		if q != nil {
			q.Close()
		}
	})
	dst, err := cr.CreateTarget(dir, id, int64(3*capacity))
	check(err)
	t.Cleanup(func() {
		if dst != nil {
			dst.Close()
		}
	})
	proof, err := dst.InstallSeed(id, bytes.NewReader(seed))
	check(err)
	check(q.ConfirmSeed(proof))
	reopen := func() {
		check(q.Close())
		check(dst.Close())
		q, err = cr.OpenBufferedSource(dir, id)
		check(err)
		dst, err = cr.OpenTarget(dir, id)
		check(err)
	}
	tip := id.Boundary()
	unread := func() ([]byte, error) { t.Fatal("read input before admission"); return nil, nil }
	reject := func() {
		t.Helper()
		before, e := q.Backlog()
		check(e)
		if _, e = q.Capture(tip, maxPayload+1, unread); !errors.Is(e, cr.ErrPayload) {
			t.Fatalf("oversize record: %v", e)
		}
		for _, lengths := range [][]int{{maxPayload + 1, 5}, {5, maxPayload + 1}, {5, maxPayload + 1, 5}} {
			_, e = q.CaptureBatch(tip, lengths, func(int) ([]byte, error) { return unread() })
			if !errors.Is(e, cr.ErrPayload) {
				t.Fatalf("oversize batch %v: %v", lengths, e)
			}
		}
		after, e := q.Backlog()
		check(e)
		if before != after || after.Head != tip {
			t.Fatal("refusal changed the durable backlog")
		}
	}
	want := bytes.Clone(seed)
	patch := func(off, size int, value byte) []byte {
		data := bytes.Repeat([]byte{value}, size-4)
		copy(want[off:], data)
		return append(binary.BigEndian.AppendUint32(nil, uint32(off)), data...)
	}
	reject()
	tip, err = q.Capture(tip, maxPayload, func() ([]byte, error) { return patch(0, maxPayload, 1), nil })
	check(err)
	reject()
	reopen()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const rate = 1 << 20
	const count = cr.MaxDeliveryGroup
	var first, receipt []byte
	calls := 0
	send := func(_ context.Context, g []cr.Record) ([]byte, error) {
		calls++
		if calls > 4 || len(g) != []int{1, 1, count, 1}[calls-1] {
			t.Fatal("group boundary changed")
		}
		body := streamTestJSON(t, streamTestRequest{Stream: id, Action: "group", Group: g})
		if len(body) > streamTestGroupLimit {
			t.Fatalf("attempt %d exceeded the JSON budget: %d", calls, len(body))
		}
		w := httptest.NewRecorder()
		h := streamTestHandler{id: id, target: dst, grouped: true}
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, streamTestPath, bytes.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("attempt %d returned %d", calls, w.Code)
		}
		if calls == 1 {
			first, receipt = bytes.Clone(body), bytes.Clone(w.Body.Bytes())
			return nil, io.ErrUnexpectedEOF
		}
		if calls == 2 && (!bytes.Equal(first, body) || !bytes.Equal(receipt, w.Body.Bytes())) {
			t.Fatal("retry changed the request or reply")
		}
		return w.Body.Bytes(), nil
	}
	s, err := q.DrainGroupsPaced(ctx, rate, send)
	if !errors.Is(err, io.ErrUnexpectedEOF) || s.AttemptedBytes != uint64(maxPayload) || s.ConfirmedBytes != 0 || s.FinalBacklog != 1 {
		t.Fatalf("lost reply: %+v %v", s, err)
	}
	check(q.SetPaused(id, 1, true))
	check(dst.SetPaused(id, 1, true))
	reject()
	// Fill two more ring lengths during Pause. The first tail group uses
	// all 64 slots and maximizes padding. Its successor fits exactly alone.
	sizes := make([]int, count)
	for i := range sizes {
		sizes[i] = 7
	}
	sizes[count-1] = capacity - count*streamTestFrameHeader - 7*(count-1)
	tip, err = q.CaptureBatch(tip, sizes, func(i int) ([]byte, error) {
		return patch(3*i, sizes[i], byte(i+2)), nil
	})
	check(err)
	tip, err = q.Capture(tip, maxPayload, func() ([]byte, error) { return patch(len(seed)-(maxPayload-4), maxPayload, 99), nil })
	check(err)
	if _, err = q.Capture(tip, 5, unread); !errors.Is(err, cr.ErrInputFull) {
		t.Fatal(err)
	}
	reopen()
	reject()
	state, err := q.Backlog()
	check(err)
	if !state.Paused || state.Capture.StoredBytes != int64(2*capacity) || state.Delivery.StoredBytes != int64(capacity) || state.Records() != count+2 {
		t.Fatal(state)
	}
	s, err = q.DrainGroupsPaced(ctx, rate, send)
	if !errors.Is(err, cr.ErrPaused) || s.AttemptedBytes != 0 || s.FinalBacklog != count+2 || calls != 1 {
		t.Fatalf("paused: %+v %v", s, err)
	}
	check(dst.SetPaused(id, 2, false))
	check(q.SetPaused(id, 2, false))
	s, err = q.DrainGroupsPaced(ctx, rate, send)
	check(err)
	total := uint64(3*capacity - (count+2)*streamTestFrameHeader)
	if calls != 4 || s.InitialBacklog != count+2 || s.AttemptedBytes != total || s.ConfirmedBytes != total || s.ConfirmedRecords != count+2 || s.FinalBacklog != 0 || s.Waiting < time.Duration(total)*time.Second/rate {
		t.Fatal(s)
	}
	reopen()
	got, pos, err := dst.FixtureImage()
	check(err)
	if !bytes.Equal(got, want) || pos != tip {
		t.Fatal("incorrect final image")
	}
	reject()
	t.Logf("stored limit %d bytes, largest payload %d, recovered %+v", capacity, maxPayload, s)
}
