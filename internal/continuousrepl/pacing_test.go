package continuousrepl

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPacedDeliveryBoundaries(t *testing.T) {
	for _, mode := range []string{"loss", "pause-resume", "cancel", "max-rate", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := selectorIDs(t)
			q, dst := stagedPair(t, filepath.Join(t.TempDir(), "pair"), a, "0000")
			tip := produce(t, q, a.Boundary(), []byte{0, 0, 0, 0, '1'})
			produce(t, q, tip, []byte{0, 0, 0, 1, '2'})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			waits := 0
			rate := int64(3)
			delay := 1666666667 * time.Nanosecond
			if mode == "invalid" {
				rate = 0
			}
			if mode == "max-rate" {
				rate = math.MaxInt64
				delay = time.Nanosecond
			}
			stats, err := q.drainPaced(ctx, rate, func(ctx context.Context, r Record) ([]byte, error) {
				ack := apply(t, dst, r)
				if mode == "loss" && r.Sequence == 2 {
					return nil, io.ErrUnexpectedEOF
				}
				return ack.MarshalBinary()
			}, func(_ context.Context, d time.Duration) error {
				if d != delay {
					t.Fatalf("delay %v, want %v", d, delay)
				}
				waits++
				if waits == 2 {
					switch mode {
					case "pause-resume":
						requireOK(t, q.SetPaused(a, 1, true))
						requireOK(t, q.SetPaused(a, 2, false))
					case "cancel":
						cancel()
					}
				}
				return nil
			})
			var want error
			switch mode {
			case "invalid":
				requireError(t, err, ErrRate)
				if waits != 0 || stats.AttemptedBytes != 0 {
					t.Fatal("invalid rate consumed a record")
				}
				return
			case "max-rate":
				requireOK(t, err)
				if stats.ConfirmedBytes != 10 || stats.FinalBacklog != 0 {
					t.Fatal(stats)
				}
				return
			case "loss":
				want = io.ErrUnexpectedEOF
			case "cancel":
				want = context.Canceled
			case "pause-resume":
				want = ErrPaused
			}
			requireError(t, err, want)
			tried := uint64(5)
			if mode == "loss" {
				tried = 10
			}
			if stats.InitialBacklog != 2 || stats.FinalBacklog != 1 || stats.ConfirmedRecords != 1 || stats.AttemptedBytes != tried || stats.ConfirmedBytes != 5 {
				t.Fatal(stats)
			}
			retry, err := q.DrainPaced(context.Background(), 1<<20, func(_ context.Context, r Record) ([]byte, error) { return apply(t, dst, r).MarshalBinary() })
			requireOK(t, err)
			if retry.AttemptedBytes != 5 || retry.ConfirmedBytes != 5 || retry.FinalBacklog != 0 {
				t.Fatal(retry)
			}
		})
	}
}

func TestPacedBacklogRecovery(t *testing.T) {
	parallelFileTrial(t)
	const count = 128
	const length = 4096
	const frame = length + 4 + frameHeader
	const rate = 2 << 20
	dir := t.TempDir()
	image := make([]byte, 64<<10)
	id := measured(t, 3000, image)
	q := newBuffered(t, dir, id, 8*frame, count*frame)
	dst, err := CreateTarget(dir, id, count*frame)
	requireOK(t, err)
	keep(t, dst)
	proof, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	tip := id.Boundary()
	for i := 0; i < count; i++ {
		offset := (i * 2053) % (len(image) - length + 1)
		data := binary.BigEndian.AppendUint32(nil, uint32(offset))
		data = append(data, bytes.Repeat([]byte{byte(i + 1)}, length)...)
		tip = produce(t, q, tip, data)
		copy(image[offset:], data[4:])
	}
	requireOK(t, q.Close())
	q = resumeBuffered(t, dir, id)
	stats, err := q.DrainPaced(context.Background(), rate, func(_ context.Context, r Record) ([]byte, error) {
		return apply(t, dst, r).MarshalBinary()
	})
	requireOK(t, err)
	if stats.InitialBacklog != count || stats.FinalBacklog != 0 || stats.ConfirmedBytes != count*(length+4) || stats.Waiting < time.Duration(stats.ConfirmedBytes)*time.Second/rate {
		t.Fatalf("incorrect pacing or recovery: %+v", stats)
	}
	actual, position, err := dst.FixtureImage()
	requireOK(t, err)
	if position != tip || !bytes.Equal(actual, image) {
		t.Fatal("paced target differs")
	}
	t.Logf("synthetic backlog %+v", stats)
}

func TestPacedGroupInterruption(t *testing.T) {
	for _, tc := range []struct {
		mode      string
		want      error
		attempted uint64
	}{
		{"lost", io.ErrUnexpectedEOF, 24},
		{"prefix-proof", ErrPayload, 24},
		{"bad-proof", ErrPayload, 24},
		{"cancel-in-wait", context.Canceled, 11},
		{"pause-in-wait", ErrPaused, 11},
		{"cancel-in-flight", context.Canceled, 24},
		{"pause-in-flight", ErrPaused, 24},
		{"wait-error", io.ErrClosedPipe, 11},
	} {
		mode := tc.mode
		t.Run(mode, func(t *testing.T) {
			// Two complete groups of 11 and 13 bytes, then one 7-byte record.
			// Neither a partial proof nor a second charge may free part of a group.
			dir, id, q, dst := groupPair(t, 2*frameHeader+13, 8192)
			tip := id.Boundary()
			for _, payload := range []string{"\x00\x00\x00\x00a", "\x00\x00\x00\x01bc", "\x00\x00\x00\x03d", "\x00\x00\x00\x00efgh", "\x00\x00\x00\x00xyz"} {
				tip = produce(t, q, tip, []byte(payload))
			}

			checkHeld := func(generation uint64) {
				t.Helper()
				s, e := q.Backlog()
				requireOK(t, e)
				if s.Head != tip || s.Paused || s.PauseGeneration != generation ||
					s.Capture.Records != 1 || s.Capture.PayloadBytes != 7 || s.Capture.StoredBytes != frameHeader+7 ||
					s.Delivery.Records != 2 || s.Delivery.PayloadBytes != 13 || s.Delivery.StoredBytes != 2*frameHeader+13 || s.PayloadBytes() != 20 {
					t.Fatalf("incorrect retained group and tail: %+v", s)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			toggle := func() {
				requireOK(t, q.SetPaused(id, 1, true))
				requireOK(t, q.SetPaused(id, 2, false))
			}
			waits, calls := 0, 0
			var proof []byte
			stats, err := q.drainGroupsPaced(ctx, 3, func(ctx context.Context, group []Record) ([]byte, error) {
				calls++
				if len(group) != 2 || group[0].Sequence != uint64(calls*2-1) {
					t.Fatal("unexpected boundaries")
				}
				raw, e := groupPost(dst)(ctx, group)
				requireOK(t, e)
				if calls == 2 {
					proof = bytes.Clone(raw)
					group[0].Payload = nil
					switch mode {
					case "lost":
						return nil, io.ErrUnexpectedEOF
					case "prefix-proof":
						return group[0].receipt().MarshalBinary()
					case "bad-proof":
						raw[len(raw)-1] ^= 1
					case "pause-in-flight":
						toggle()
					case "cancel-in-flight":
						cancel()
					default:
						t.Fatal("sent after interrupted wait")
					}
				}
				return raw, nil
			}, func(_ context.Context, d time.Duration) error {
				waits++
				if waits > 2 || d != []time.Duration{3666666667, 4333333334}[waits-1] {
					t.Fatalf("charge %d: %v", waits, d)
				}
				if waits == 2 {
					checkHeld(0)
					switch mode {
					case "pause-in-wait":
						toggle()
					case "cancel-in-wait":
						cancel()
					case "wait-error":
						return io.ErrClosedPipe
					}
				}
				return nil
			})
			requireError(t, err, tc.want)
			n := 2
			if tc.attempted == 11 {
				n = 1
			}
			if waits != 2 || calls != n || stats.InitialBacklog != 5 || stats.FinalBacklog != 3 ||
				stats.ConfirmedRecords != 2 || stats.AttemptedBytes != tc.attempted || stats.ConfirmedBytes != 11 {
				t.Fatalf("first drain: %+v", stats)
			}
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			q = resumeBuffered(t, dir, id)
			dst, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
			generation := uint64(0)
			if mode == "pause-in-flight" || mode == "pause-in-wait" {
				generation = 2
			}
			checkHeld(generation)
			calls = 0
			retry, err := q.DrainGroupsPaced(context.Background(), 1<<20, func(ctx context.Context, group []Record) ([]byte, error) {
				calls++
				raw, e := groupPost(dst)(ctx, group)
				requireOK(t, e)
				if calls == 1 && (len(group) != 2 || group[0].Sequence != 3 || proof != nil && !bytes.Equal(proof, raw)) {
					t.Fatal("retry changed")
				}
				if calls == 2 && (len(group) != 1 || group[0].Sequence != 5) {
					t.Fatal("lost tail")
				}
				return raw, nil
			})
			requireOK(t, err)
			if calls != 2 || retry.InitialBacklog != 3 || retry.FinalBacklog != 0 || retry.AttemptedBytes != 20 || retry.ConfirmedBytes != 20 || retry.ConfirmedRecords != 3 {
				t.Fatalf("retry: %+v", retry)
			}
			data, pos, err := dst.FixtureImage()
			requireOK(t, err)
			if pos != tip || string(data) != "xyzh" {
				t.Fatal("incorrect final application image")
			}
		})
	}
}

func TestPacedGroupBoundaries(t *testing.T) {
	_, id, q, dst := groupPair(t, 8192, 8192)
	ctx := context.Background()
	post := groupPost(dst)
	unused := func(context.Context, []Record) ([]byte, error) { t.Fatal("unexpected send"); return nil, nil }
	for _, rate := range []int64{-1, 0} {
		stats, err := q.DrainGroupsPaced(ctx, rate, nil)
		requireError(t, err, ErrRate)
		if stats != (DrainStats{}) {
			t.Fatal(stats)
		}
	}
	_, err := q.DrainGroupsPaced(ctx, 1, nil)
	requireError(t, err, ErrStream)
	empty, err := q.DrainGroupsPaced(ctx, 1, unused)
	requireOK(t, err)
	if empty.ConfirmedRecords != 0 || empty.AttemptedBytes != 0 || empty.Waiting != 0 {
		t.Fatal(empty)
	}
	tip := groupChanges(t, q, id.Boundary(), MaxDeliveryGroup+1)
	requireOK(t, q.SetPaused(id, 1, true))
	paused, err := q.DrainGroupsPaced(ctx, 1, unused)
	requireError(t, err, ErrPaused)
	if paused.Waiting != 0 || paused.AttemptedBytes != 0 || paused.FinalBacklog != MaxDeliveryGroup+1 {
		t.Fatal(paused)
	}
	requireOK(t, q.SetPaused(id, 2, false))
	var next Position
	count := 0
	stats, err := q.drainGroupsPaced(ctx, math.MaxInt64, post, func(_ context.Context, delay time.Duration) error {
		count++
		if delay != time.Nanosecond {
			t.Fatal(delay)
		}
		if count == 1 {
			checkGroupBacklog(t, q, tip, 1, MaxDeliveryGroup, 2)
			next = groupChanges(t, q, tip, 2)
		}
		return nil
	})
	requireOK(t, err)
	if count != 2 || stats.InitialBacklog != MaxDeliveryGroup+1 || stats.FinalBacklog != 2 || stats.AttemptedBytes != 5*(MaxDeliveryGroup+1) || stats.ConfirmedBytes != stats.AttemptedBytes || stats.ConfirmedRecords != MaxDeliveryGroup+1 {
		t.Fatal(stats)
	}
	verifyGroupImage(t, dst, tip)
	retry, err := q.DrainGroupsPaced(ctx, 1<<20, post)
	requireOK(t, err)
	if retry.ConfirmedRecords != 2 || retry.ConfirmedBytes != 10 || retry.FinalBacklog != 0 {
		t.Fatal(retry)
	}
	verifyGroupImage(t, dst, next)
}

func TestPacedGroupFullHistory(t *testing.T) {
	const size = frameHeader + 5
	_, id, q, dst := groupPair(t, 3*size, 5*size)
	tip := groupChanges(t, q, id.Boundary(), 6)
	for i := 0; i < 2; i++ {
		stats, err := q.DrainGroupsPaced(context.Background(), 1<<20, groupPost(dst))
		requireError(t, err, ErrTargetFull)
		confirmed := uint64(3 * (1 - i))
		if stats.InitialBacklog != 3+confirmed || stats.FinalBacklog != 3 || stats.ConfirmedRecords != confirmed || stats.AttemptedBytes != 15+5*confirmed || stats.ConfirmedBytes != 5*confirmed {
			t.Fatal(stats)
		}
		checkGroupBacklog(t, q, tip, 0, 3, 0)
	}
}

// Stop a blocked exchange with both rings full. The wait and the actual
// network callback each run without a journal lock. A late cumulative reply
// cannot turn the Pause into a successful local confirmation.
func TestPacedGroupConcurrentIntake(t *testing.T) {
	for _, inFlight := range []bool{false, true} {
		name := "in-wait"
		if inFlight {
			name = "in-flight"
		}
		t.Run(name, func(t *testing.T) {
			const n = MaxDeliveryGroup
			const capacity = (frameHeader + 5) * n
			dir := t.TempDir()
			id, _ := selectorIDs(t)
			q := newBuffered(t, dir, id, capacity, capacity)
			dst, err := CreateTarget(dir, id, 2*capacity)
			requireOK(t, err)
			keep(t, dst)
			seed, err := dst.InstallSeed(id, bytes.NewBufferString("0000"))
			requireOK(t, err)
			requireOK(t, q.ConfirmSeed(seed))
			first := groupChanges(t, q, id.Boundary(), n)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			held, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			defer func() { cancel(); <-done }()
			wait := func() error {
				close(held)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-release:
					return nil
				}
			}
			var stats DrainStats
			var failure error
			var sent int
			go func() {
				defer close(done)
				stats, failure = q.drainGroupsPaced(ctx, 3200, func(ctx context.Context, g []Record) ([]byte, error) {
					sent++
					reply, e := groupPost(dst)(ctx, g)
					if e == nil && inFlight {
						e = wait()
					}
					return reply, e
				}, func(_ context.Context, d time.Duration) error {
					if d != 100*time.Millisecond {
						return ErrRate
					}
					if !inFlight {
						return wait()
					}
					return nil
				})
			}()
			select {
			case <-held:
			case <-done:
				t.Fatalf("premature stop: %v", failure)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			tip := groupChanges(t, q, first, n)
			_, err = q.Capture(tip, 5, func() ([]byte, error) { t.Fatal("read beyond ring limit"); return nil, nil })
			requireError(t, err, ErrInputFull)
			counts, err := TryBacklogs([]Stream{id}, []*BufferedSource{q})
			requireOK(t, err)
			if len(counts) != 1 || counts[0].Capture.StoredBytes != capacity || counts[0].Delivery.StoredBytes != capacity || counts[0].Records() != 2*n {
				t.Fatal("missing full backlog")
			}
			requireOK(t, q.SetPaused(id, 1, true))
			requireOK(t, dst.SetPaused(id, 1, true))
			checkGroupBacklog(t, q, tip, n, n, 1)
			requireOK(t, dst.SetPaused(id, 2, false))
			requireOK(t, q.SetPaused(id, 2, false))
			close(release)
			<-done
			requireError(t, failure, ErrPaused)
			want := 0
			if inFlight {
				want = 1
			}
			if sent != want || stats.InitialBacklog != n || stats.FinalBacklog != 2*n || stats.AttemptedBytes != uint64(want*5*n) || stats.ConfirmedBytes != 0 || stats.ConfirmedRecords != 0 {
				t.Fatal(stats)
			}
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			q = resumeBuffered(t, dir, id)
			dst, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
			checkGroupBacklog(t, q, tip, n, n, 2)
			stats, err = q.DrainGroupsPaced(ctx, 3200, groupPost(dst))
			requireOK(t, err)
			if stats.InitialBacklog != 2*n || stats.FinalBacklog != 0 || stats.ConfirmedRecords != 2*n || stats.AttemptedBytes != 10*n || stats.ConfirmedBytes != 10*n || stats.Waiting < 200*time.Millisecond || stats.Elapsed < stats.Waiting {
				t.Fatalf("unmetered recovery: %+v", stats)
			}
			verifyGroupImage(t, dst, tip)
			t.Logf("recovered two full rings with held exchange %s: %+v", name, stats)
		})
	}
}

// A full encoded group carries one fewer header's worth of payload than
// a single maximum record. A one-byte rate must be interruptible even
// when the real wait would take weeks.
func TestPacedGroupByteLimit(t *testing.T) {
	const frame = frameHeader + maxPayload
	const payload = maxPayload - frameHeader
	dir := t.TempDir()
	image := bytes.Repeat([]byte{1}, payload-9)
	id := measured(t, 90, image)
	q := newBuffered(t, dir, id, frame, frame)
	dst, err := CreateTarget(dir, id, frame)
	requireOK(t, err)
	keep(t, dst)
	seed, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(seed))
	tip := produce(t, q, id.Boundary(), make([]byte, payload-5))
	tip = groupChanges(t, q, tip, 1)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stats, err := q.drainGroupsPaced(ctx, 1, func(context.Context, []Record) ([]byte, error) {
		t.Fatal("sent a canceled request")
		return nil, nil
	}, func(ctx context.Context, d time.Duration) error {
		if d != payload*time.Second {
			t.Fatalf("charged %v for %d bytes", d, payload)
		}
		cancel()
		return waitPayload(ctx, d)
	})
	requireError(t, err, context.Canceled)
	if stats.InitialBacklog != 2 || stats.FinalBacklog != 2 || stats.AttemptedBytes != 0 || stats.ConfirmedRecords != 0 || stats.ConfirmedBytes != 0 {
		t.Fatal(stats)
	}
	held, err := q.Backlog()
	requireOK(t, err)
	if held.Head != tip || held.Delivery.Records != 2 || held.Delivery.StoredBytes != frame || held.Delivery.PayloadBytes != payload {
		t.Fatal(held)
	}
	retry, err := q.DrainGroupsPaced(context.Background(), math.MaxInt64, groupPost(dst))
	requireOK(t, err)
	if retry.AttemptedBytes != payload || retry.ConfirmedBytes != payload || retry.ConfirmedRecords != 2 || retry.FinalBacklog != 0 {
		t.Fatal(retry)
	}
	got, pos, err := dst.FixtureImage()
	requireOK(t, err)
	want := make([]byte, len(image))
	want[0] = 2
	if pos != tip || !bytes.Equal(got, want) {
		t.Fatal("maximum encoded group replay differs")
	}
}

// The second cumulative proof is valid, but its local checkpoint fails.
// Charge both attempts, count only the first confirmation and let reopen
// determine whether the second group still needs delivery.
func TestPacedGroupReceiptFailure(t *testing.T) {
	for _, mode := range []string{"write", "sync", "torn"} {
		t.Run(mode, func(t *testing.T) {
			dir, id, q, dst := groupPair(t, 2*(frameHeader+5), 4096)
			tip := groupChanges(t, q, id.Boundary(), 5)
			ctx := context.Background()
			stats, err := q.DrainGroupsPaced(ctx, 1<<20, func(ctx context.Context, g []Record) ([]byte, error) {
				raw, err := groupPost(dst)(ctx, g)
				requireOK(t, err)
				if g[0].Sequence == 3 {
					f := &faultFile{journalFile: q.file, err: io.ErrShortWrite}
					switch mode {
					case "write":
						f.failWrite = 1
					case "sync":
						f.failSync = 1
					case "torn":
						f.failWrite, f.partial = 1, 7
					}
					q.file = f
				}
				return raw, nil
			})
			requireError(t, err, io.ErrShortWrite)
			if stats.InitialBacklog != 5 || stats.AttemptedBytes != 20 || stats.ConfirmedRecords != 2 || stats.ConfirmedBytes != 10 {
				t.Fatal(stats)
			}
			_, err = q.Backlog()
			requireError(t, err, io.ErrShortWrite)
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			q, err = OpenBufferedSource(dir, id)
			if mode == "torn" {
				requireError(t, err, ErrReconcile)
				return
			}
			requireOK(t, err)
			keep(t, q)
			dst, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
			queued := uint64(2)
			if mode == "sync" {
				// The injected fault left a complete page in the OS cache.
				queued = 0
			}
			checkGroupBacklog(t, q, tip, 1, queued, 0)
			retry, err := q.DrainGroupsPaced(ctx, 1<<20, groupPost(dst))
			requireOK(t, err)
			if retry.InitialBacklog != queued+1 || retry.FinalBacklog != 0 || retry.ConfirmedRecords != queued+1 || retry.AttemptedBytes != 5*(queued+1) || retry.ConfirmedBytes != retry.AttemptedBytes {
				t.Fatal(retry)
			}
			verifyGroupImage(t, dst, tip)
		})
	}
}

// Capture is allowed before seed confirmation. Neither a canceled drain
// nor a handle closed during the wait may turn it into a send.
func TestPacedGroupSourceLifecycle(t *testing.T) {
	dir := t.TempDir()
	id, _ := selectorIDs(t)
	q := newBuffered(t, dir, id, 4096, 4096)
	tip := groupChanges(t, q, id.Boundary(), 3)
	unused := func(context.Context, []Record) ([]byte, error) {
		t.Fatal("sent from an unavailable source")
		return nil, nil
	}
	ctx := context.Background()
	stats, err := q.DrainGroupsPaced(ctx, 1<<20, unused)
	requireError(t, err, ErrPhase)
	if stats != (DrainStats{}) {
		t.Fatal(stats)
	}
	dst, err := CreateTarget(dir, id, 4096)
	requireOK(t, err)
	keep(t, dst)
	proof, err := dst.InstallSeed(id, bytes.NewBufferString("0000"))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	stats, err = q.DrainGroupsPaced(stopped, 1<<20, unused)
	requireError(t, err, context.Canceled)
	if stats.Waiting != 0 || stats.InitialBacklog != 3 || stats.FinalBacklog != 3 || stats.AttemptedBytes != 0 {
		t.Fatal(stats)
	}
	checkGroupBacklog(t, q, tip, 3, 0, 0)

	stats, err = q.drainGroupsPaced(ctx, 1<<20, unused, func(context.Context, time.Duration) error {
		return q.Close()
	})
	requireError(t, err, os.ErrClosed)
	if stats.InitialBacklog != 3 || stats.AttemptedBytes != 0 || stats.ConfirmedRecords != 0 {
		t.Fatal(stats)
	}
	q = resumeBuffered(t, dir, id)
	checkGroupBacklog(t, q, tip, 0, 3, 0)
	stats, err = q.DrainGroupsPaced(ctx, 1<<20, groupPost(dst))
	requireOK(t, err)
	if stats.AttemptedBytes != 15 || stats.ConfirmedBytes != 15 || stats.ConfirmedRecords != 3 || stats.FinalBacklog != 0 {
		t.Fatal(stats)
	}
	verifyGroupImage(t, dst, tip)
}
