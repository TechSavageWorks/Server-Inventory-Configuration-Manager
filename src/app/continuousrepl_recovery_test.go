//go:build simm_repl_lab

package main

// Multi-boot trial. Only the operator controls the private adapters and VM
// lifecycle. No request carries a file name, test phase or host operation.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

var (
	labEpoch = flag.String("lab-epoch", "", "Fresh 128-bit lowercase hexadecimal guest trial ID")
	labStage = flag.String("lab-stage", "", "Explicit stage of the disposable guest trial")
)

const (
	trialChunk             = 4096
	trialRate              = 256 << 10
	trialBatches           = 16
	trialBatch             = 64
	trialEnd               = 57 + trialBatches*trialBatch
	trialComparisonBatches = 8
	trialComparisonEnd     = trialComparisonBatches * trialBatch
	trialGroup             = 8
)

func trialComparison() bool {
	return *labStage == "compare-single" || *labStage == "compare-group"
}

// An operator-provided epoch survives a VM reboot. Each TLS connection
// group still requires fresh out-of-band pinning and one-time pairing.
func trialDir(t *testing.T, create bool) string {
	t.Helper()
	if os.Getenv("SIMM_LAB_RECOVERY") != "disposable" {
		t.Fatal("set SIMM_LAB_RECOVERY only inside the disposable lab")
	}
	if _, err := cr.NewCheckpoint(*labEpoch); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(os.TempDir(), "simm909-"+*labEpoch+"-"+*labRole)
	if create {
		trialOK(t, os.Mkdir(dir, 0700))
	}
	info, err := os.Lstat(dir)
	trialOK(t, err)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("expected private guest trial directory")
	}
	return dir
}

func trialOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestContinuousReplicationRecoveryLab(t *testing.T) {
	if *labStage == "" && *labEpoch == "" && *labRole == "" {
		t.Skip("requires a disposable Windows guest pair")
	}
	if *labStage != "interrupt" && *labStage != "recover" && *labStage != "load" && !trialComparison() {
		t.Fatal("expected interrupt, recover, load, compare-single or compare-group")
	}
	src, dst, code := labGuestSettings(t)
	dir := trialDir(t, *labStage == "interrupt" || trialComparison())
	seed, err := cr.MeasureSeed(500, bytes.NewReader(make([]byte, 4*trialChunk)))
	trialOK(t, err)
	id := cr.Stream{Job: "guest-recovery", Volume: "fixture", Epoch: *labEpoch, Seed: seed}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if *labRole == "target" {
		ln, identity := labListen(t, dst, code)
		runTrialTarget(t, ctx, dir, id, ln, src, identity)
	} else {
		c, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
		trialOK(t, err)
		defer c.client.CloseIdleConnections()
		runTrialSource(t, ctx, dir, id, c)
	}
}

// Wait for the local operator to confirm a specific adapter change over
// PowerShell Direct. Never infer a successful interruption from a timer.
func trialGate(ctx context.Context, dir, ready, release string) error {
	return trialGateFor(ctx, dir, ready, release, 90*time.Second)
}

func trialGateFor(ctx context.Context, dir, ready, release string, limit time.Duration) error {
	f, err := os.OpenFile(filepath.Join(dir, ready), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return fmt.Errorf("operator gate %s timed out", release)
		case <-ticker.C:
			info, err := os.Lstat(filepath.Join(dir, release))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
				return errors.New("invalid operator signal")
			}
			return nil
		}
	}
}

func TestContinuousReplicationTrialGate(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := trialGate(ctx, dir, "ready", "go"); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored cancellation: %v", err)
	}
	if err := trialGate(ctx, dir, "ready", "go"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("reused a previous gate: %v", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	trialOK(t, os.WriteFile(filepath.Join(dir, "invalid"), []byte("data"), 0600))
	if err := trialGate(ctx, dir, "next", "invalid"); err == nil || ctx.Err() != nil {
		t.Fatalf("expected refusal of nonempty signal: %v", err)
	}
	trialOK(t, os.WriteFile(filepath.Join(dir, "go"), nil, 0600))
	trialOK(t, trialGate(ctx, dir, "last", "go"))
}

// Buffer exactly the test handler's response so the lab can block the
// return path after Apply is durable and before even the HTTP status is sent.
type trialAfter func(cr.Progress, []byte) (finished bool, err error)

func serveTrial(ctx context.Context, ln net.Listener, src netip.Addr, identity *vmReceiverIdentity, h *streamTestHandler, after trialAfter) error {
	defer ln.Close()
	auth := &vmReceiver{code: identity.Code}
	done := make(chan error, 1)
	var mu sync.Mutex
	closed := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !labAuthorized(w, req, src, auth) {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if closed {
			w.WriteHeader(http.StatusGone)
			return
		}
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			w.WriteHeader(resp.Code)
			return
		}
		p, err := h.target.Progress()
		if err == nil {
			closed, err = after(p, resp.Body.Bytes())
		}
		if err != nil {
			closed = true
			w.WriteHeader(http.StatusInternalServerError)
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(resp.Body.Bytes())
		}
		if closed {
			done <- err
		}
	})
	srv := &http.Server{Handler: handler, ReadTimeout: 15 * time.Second, WriteTimeout: 100 * time.Second,
		IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	config := &tls.Config{Certificates: []tls.Certificate{identity.Certificate}, MinVersion: tls.VersionTLS12}
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Serve(tls.NewListener(ln, config)) }()
	defer srv.Close()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-stopped:
		return err
	case err := <-done:
		if err != nil {
			return err
		}
	}
	return srv.Shutdown(ctx)
}

// Independently replay overlapping 4 KiB writes. Every change carries
// its own sequence in the bytes, including after crossing 255.
func trialPatch(n int) []byte {
	buf := make([]byte, 4+trialChunk)
	binary.BigEndian.PutUint32(buf, uint32((n*619)%(3*trialChunk+1)))
	for i := 4; i < len(buf); i += 8 {
		binary.BigEndian.PutUint64(buf[i:], uint64(n)<<32|uint64(i))
	}
	return buf
}

func trialExpected(t *testing.T, id cr.Stream, n int) (cr.Position, []byte) {
	t.Helper()
	tip, image := id.Boundary(), make([]byte, 4*trialChunk)
	for i := 1; i <= n; i++ {
		patch := trialPatch(i)
		copy(image[binary.BigEndian.Uint32(patch):], patch[4:])
		next, err := tip.Advance(patch)
		trialOK(t, err)
		tip = next
	}
	return tip, image
}

func checkTrialTarget(t *testing.T, target *cr.Target, id cr.Stream, n int, generation uint64) {
	t.Helper()
	want, image := trialExpected(t, id, n)
	got, tip, err := target.FixtureImage()
	trialOK(t, err)
	p, err := target.Progress()
	trialOK(t, err)
	if tip != want || !bytes.Equal(image, got) || p.PauseGeneration != generation || p.Paused != (generation%2 == 1) || p.AppliedCursor != want.Cursor {
		t.Fatal("reopened target image, chain or control state mismatch")
	}
	t.Logf("target cursor=%d generation=%d SHA-256=%x", tip.Cursor, generation, sha256.Sum256(got))
}

func runTrialTarget(t *testing.T, ctx context.Context, dir string, id cr.Stream, ln net.Listener, src netip.Addr, identity *vmReceiverIdentity) {
	var dst *cr.Target
	var err error
	var generation uint64
	end := 17
	if *labStage == "interrupt" || trialComparison() {
		dst, err = cr.CreateTarget(dir, id, 8<<20)
		trialOK(t, err)
		if trialComparison() {
			end, generation = trialComparisonEnd, 1
		}
	} else {
		dst, err = cr.OpenTarget(dir, id)
		trialOK(t, err)
		if *labStage == "recover" {
			checkTrialTarget(t, dst, id, 17, 0)
			end, generation = 57, 1
		} else {
			checkTrialTarget(t, dst, id, 57, 1)
			end, generation = trialEnd, 3
		}
	}
	defer dst.Close()
	changed := false
	after := func(p cr.Progress, reply []byte) (bool, error) {
		if *labStage == "interrupt" {
			if p.Applied == 1 && !changed {
				if len(reply) == 0 {
					return false, errors.New("missing proof")
				}
				reply[len(reply)-1] ^= 1
				changed = true
			}
			if p.Applied == 17 {
				if !changed {
					return false, errors.New("missing proof rejection trial")
				}
				return true, trialGate(ctx, dir, "reply.ready", "reply.go")
			}
		}
		return p.Applied == uint64(end) && p.PauseGeneration == generation, nil
	}
	trialOK(t, serveTrial(ctx, ln, src, identity, &streamTestHandler{id: id, target: dst}, after))
	trialOK(t, dst.Close())
	dst, err = cr.OpenTarget(dir, id)
	trialOK(t, err)
	defer dst.Close()
	checkTrialTarget(t, dst, id, end, generation)
}

func trialPost(ctx context.Context, c *replTargetClient, req streamTestRequest) ([]byte, error) {
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	status, _, raw, err := c.do(ctx, http.MethodPost, streamTestPath, "", data)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("trial %s status %d", req.Action, status)
	}
	return raw, nil
}

// The source file belongs only to this case. Write and flush the proposed
// range under admission, then read it back through a separate buffer.
type trialWriter struct {
	q                             *cr.BufferedSource
	file                          *os.File
	tip                           cr.Position
	oldest                        time.Time
	ingress, replay, wait, worst  time.Duration
	in, attempts, confirmed, peak uint64
	grouped                       bool
	admissions                    int
	longestAdmission              time.Duration
}

// Keep the actual write, flush and independent readback identical for
// single and grouped intake. No application flush is batched away.
func (w *trialWriter) writePatch(index int) ([]byte, error) {
	patch := trialPatch(int(w.tip.Cursor-w.tip.Stream.Seed.Cursor) + 1 + index)
	off := int64(binary.BigEndian.Uint32(patch))
	if _, err := w.file.WriteAt(patch[4:], off); err != nil {
		return nil, err
	}
	if err := w.file.Sync(); err != nil {
		return nil, err
	}
	got := make([]byte, len(patch))
	copy(got, patch[:4])
	if _, err := w.file.ReadAt(got[4:], off); err != nil {
		return nil, err
	}
	if !bytes.Equal(got, patch) {
		return nil, cr.ErrReconcile
	}
	return got, nil
}

func (w *trialWriter) capture(t *testing.T, count int) {
	t.Helper()
	start := time.Now()
	if w.oldest.IsZero() {
		w.oldest = start
	}
	defer func() { w.ingress += time.Since(start) }()
	for count > 0 {
		n := 1
		begin := time.Now()
		var next cr.Position
		var err error
		if w.grouped {
			n = trialGroup
			if n > count {
				n = count
			}
			sizes := make([]int, n)
			for i := range sizes {
				sizes[i] = trialChunk + 4
			}
			next, err = w.q.CaptureBatch(w.tip, sizes, w.writePatch)
		} else {
			next, err = w.q.Capture(w.tip, trialChunk+4, func() ([]byte, error) { return w.writePatch(0) })
		}
		trialOK(t, err)
		w.admissions++
		if elapsed := time.Since(begin); elapsed > w.longestAdmission {
			w.longestAdmission = elapsed
		}
		w.tip = next
		w.in += uint64(n * trialChunk)
		count -= n
	}
	p, err := w.q.Progress()
	trialOK(t, err)
	if pending := w.tip.Cursor - p.AppliedCursor; pending > w.peak {
		w.peak = pending
	}
}

func TestContinuousReplicationCaptureComparison(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		dir := t.TempDir()
		baseline := make([]byte, 4*trialChunk)
		seed, err := cr.MeasureSeed(500, bytes.NewReader(baseline))
		trialOK(t, err)
		id := cr.Stream{Job: "comparison", Volume: "fixture", Epoch: "0123456789abcdef0123456789abcdef", Seed: seed}
		q, err := cr.CreateBufferedSource(dir, id, 3*(trialChunk+40), 128<<10)
		trialOK(t, err)
		defer q.Close()
		dst, err := cr.CreateTarget(dir, id, 128<<10)
		trialOK(t, err)
		defer dst.Close()
		proof, err := dst.InstallSeed(id, bytes.NewReader(baseline))
		trialOK(t, err)
		trialOK(t, q.ConfirmSeed(proof))
		f, err := os.CreateTemp(dir, "live-")
		trialOK(t, err)
		defer f.Close()
		_, err = f.Write(baseline)
		trialOK(t, err)
		trialOK(t, f.Sync())
		w := trialWriter{q: q, file: f, tip: id.Boundary(), grouped: grouped}
		const count = 2*trialGroup + 3 // exercise a short last group too
		w.capture(t, count)
		if (grouped && w.admissions != 3) || (!grouped && w.admissions != count) {
			t.Fatal("wrong number of producer admissions")
		}
		n, err := q.Drain(context.Background(), func(_ context.Context, r cr.Record) ([]byte, error) {
			receipt, err := dst.Apply(r)
			trialOK(t, err)
			return receipt.MarshalBinary()
		})
		trialOK(t, err)
		if n != count {
			t.Fatal("lost individual record boundaries")
		}
		w.check(t, id, count, count, 0)
		checkTrialTarget(t, dst, id, count, 0)
	}
}

// The age bound ends when the entire batch is confirmed. It includes
// operator delay, disconnected time and any writes made during transfer.
func (w *trialWriter) drain(ctx context.Context, send cr.Sender) (cr.DrainStats, error) {
	s, err := w.q.DrainPaced(ctx, trialRate, send)
	w.replay += s.Elapsed
	w.wait += s.Waiting
	w.attempts += s.AttemptedBytes
	w.confirmed += s.ConfirmedBytes
	if age := time.Since(w.oldest); age > w.worst {
		w.worst = age
	}
	if err == nil && s.FinalBacklog == 0 {
		w.oldest = time.Time{}
	}
	return s, err
}

func (w *trialWriter) outage(t *testing.T, ctx context.Context, send cr.Sender, delay time.Duration, linkDown bool) {
	t.Helper()
	before, err := w.q.Progress()
	trialOK(t, err)
	attempt, cancel := context.WithTimeout(ctx, delay)
	defer cancel()
	stats, err := w.drain(attempt, send)
	var netErr net.Error
	if err == nil || ctx.Err() != nil || (!errors.Is(err, context.DeadlineExceeded) && !(linkDown && errors.As(err, &netErr))) ||
		stats.AttemptedBytes != trialChunk+4 || stats.ConfirmedRecords != 0 || stats.FinalBacklog != stats.InitialBacklog {
		t.Fatalf("expected one interrupted send, got %+v, %v", stats, err)
	}
	p, err := w.q.Progress()
	trialOK(t, err)
	if p.Applied != before.Applied {
		t.Fatal("interruption advanced the source")
	}
	t.Logf("interrupted after cursor=%d outstanding=%d elapsed=%s", p.AppliedCursor, stats.FinalBacklog, stats.Elapsed)
}

func runTrialSource(t *testing.T, ctx context.Context, dir string, id cr.Stream, c *replTargetClient) {
	start := time.Now()
	path := filepath.Join(dir, "live.bin")
	var err error
	var w trialWriter
	if *labStage == "interrupt" || trialComparison() {
		w.q, err = cr.CreateBufferedSource(dir, id, 32*(trialChunk+40), 128*(trialChunk+40))
		trialOK(t, err)
		defer w.q.Close()
		w.file, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		trialOK(t, err)
		defer w.file.Close()
		seed := make([]byte, id.Seed.Bytes)
		_, err = w.file.Write(seed)
		trialOK(t, err)
		trialOK(t, w.file.Sync())
		raw, err := trialPost(ctx, c, streamTestRequest{Stream: id, Action: "seed", Image: seed})
		trialOK(t, err)
		foreign := id
		foreign.Volume = "wrong-volume"
		if _, err = foreign.VerifySeedReply(raw); !errors.Is(err, cr.ErrSeed) {
			t.Fatal("accepted unrelated seed receipt")
		}
		proof, err := id.VerifySeedReply(raw)
		trialOK(t, err)
		trialOK(t, w.q.ConfirmSeed(proof))
		w.tip = id.Boundary()
	} else {
		w.q, err = cr.OpenBufferedSource(dir, id)
		trialOK(t, err)
		defer w.q.Close()
		w.file, err = os.OpenFile(path, os.O_RDWR, 0)
		trialOK(t, err)
		defer w.file.Close()
		w.tip, err = w.q.InputHead()
		trialOK(t, err)
	}
	send := func(ctx context.Context, r cr.Record) ([]byte, error) {
		return trialPost(ctx, c, streamTestRequest{Stream: id, Action: "deliver", Record: r})
	}
	drain := func(during int) {
		s, err := w.drain(ctx, func(ctx context.Context, r cr.Record) ([]byte, error) {
			if during > 0 {
				w.capture(t, during)
				during = 0
			}
			return send(ctx, r)
		})
		trialOK(t, err)
		if s.ConfirmedRecords != s.InitialBacklog || during != 0 {
			t.Fatal("unexpected drain boundary", s)
		}
		if s.FinalBacklog != 0 {
			last, err := w.drain(ctx, send)
			trialOK(t, err)
			if last.ConfirmedRecords != s.FinalBacklog || last.FinalBacklog != 0 {
				t.Fatal("undrained input", last)
			}
		}
	}
	control := func(gen uint64, paused bool) {
		action := "resume"
		if paused {
			action = "pause"
			trialOK(t, w.q.SetPaused(id, gen, true))
		}
		_, err := trialPost(ctx, c, streamTestRequest{Stream: id, Action: action, Generation: gen})
		trialOK(t, err)
		if !paused {
			trialOK(t, w.q.SetPaused(id, gen, false))
		}
	}
	stamp := filepath.Join(dir, "outstanding.utc")
	var changes, retries uint64
	switch *labStage {
	case "compare-single", "compare-group":
		changes = trialComparisonEnd
		w.grouped = *labStage == "compare-group"
		for i := 0; i < trialComparisonBatches; i++ {
			w.capture(t, trialBatch-16)
			drain(16)
		}
		control(1, true)
		trialOK(t, w.q.Close())
		w.q, err = cr.OpenBufferedSource(dir, id)
		trialOK(t, err)
		defer w.q.Close()
		w.check(t, id, trialComparisonEnd, trialComparisonEnd, 1)
		if w.in != trialComparisonEnd*trialChunk || w.peak != trialBatch ||
			(w.grouped && w.admissions != trialComparisonEnd/trialGroup) ||
			(!w.grouped && w.admissions != trialComparisonEnd) {
			t.Fatal("unexpected comparison workload")
		}
		t.Logf("admissions=%d longestAdmission=%s", w.admissions, w.longestAdmission)
	case "interrupt":
		changes, retries = 16, 3 // altered proof, blocked request, blocked reply
		w.capture(t, 16)
		first, err := w.drain(ctx, send)
		if !errors.Is(err, cr.ErrPayload) || first.ConfirmedRecords != 0 || first.FinalBacklog != 16 {
			t.Fatal("expected mismatched receipt refusal", first, err)
		}
		t.Log("rejected unrelated seed proof and changed receipt")
		drain(0)
		w.capture(t, 1)
		trialOK(t, os.WriteFile(stamp, []byte(w.oldest.UTC().Format(time.RFC3339Nano)), 0600))
		trialOK(t, trialGate(ctx, dir, "request.ready", "request.go"))
		w.outage(t, ctx, send, 6*time.Second, false)
		trialOK(t, trialGate(ctx, dir, "request.lost", "request.restored"))
		w.outage(t, ctx, send, 20*time.Second, false)
		w.capture(t, 32)
		w.check(t, id, 49, 16, 0)
	case "recover":
		changes = 41 // 33 outstanding plus eight during replay
		w.check(t, id, 49, 16, 0)
		raw, err := os.ReadFile(stamp)
		trialOK(t, err)
		w.oldest, err = time.Parse(time.RFC3339Nano, string(raw))
		trialOK(t, err)
		if time.Since(w.oldest) < 0 {
			t.Fatal("guest clock moved backward")
		}
		w.peak = 33
		drain(8)
		control(1, true)
		w.check(t, id, 57, 57, 1)
	case "load":
		changes, retries = trialBatches*trialBatch, 1
		w.check(t, id, 57, 57, 1)
		for batch := 0; batch < trialBatches; batch++ {
			w.capture(t, trialBatch-16)
			if batch == 0 {
				if _, err := w.q.Next(); !errors.Is(err, cr.ErrPaused) {
					t.Fatal("paused source released data")
				}
				control(2, false)
			}
			if batch == trialBatches/2 {
				trialOK(t, trialGate(ctx, dir, "link.ready", "link.down"))
				w.outage(t, ctx, send, 8*time.Second, true)
				trialOK(t, trialGate(ctx, dir, "link.lost", "link.up"))
			}
			drain(16)
			t.Logf("batch=%d cursor=%d maxAge=%s", batch+1, w.tip.Cursor, w.worst)
		}
		control(3, true)
		w.check(t, id, trialEnd, trialEnd, 3)
	}
	if w.confirmed != changes*(trialChunk+4) || w.attempts != (changes+retries)*(trialChunk+4) {
		t.Fatalf("unexpected attempted/confirmed payload: %d/%d", w.attempts, w.confirmed)
	}
	t.Logf("stage=%s inputRead=%d ingest=%s attempted=%d confirmed=%d drain=%s wait=%s peakBacklog=%d oldestThroughBatch=%s elapsed=%s",
		*labStage, w.in, w.ingress, w.attempts, w.confirmed, w.replay, w.wait, w.peak, w.worst, time.Since(start))
}

func (w *trialWriter) check(t *testing.T, id cr.Stream, captured, applied int, generation uint64) {
	t.Helper()
	tip, want := trialExpected(t, id, captured)
	got := make([]byte, len(want))
	_, err := w.file.ReadAt(got, 0)
	trialOK(t, err)
	info, err := w.file.Stat()
	trialOK(t, err)
	head, err := w.q.InputHead()
	trialOK(t, err)
	p, err := w.q.Progress()
	trialOK(t, err)
	if info.Size() != int64(len(want)) || !bytes.Equal(got, want) || head != tip || w.tip != tip || p.Pending ||
		p.AppliedCursor != id.Seed.Cursor+uint64(applied) || p.PauseGeneration != generation || p.Paused != (generation%2 == 1) ||
		(captured == applied && (p.StoredBytes != 0 || p.DeferredThrough != 0)) {
		t.Fatalf("source witness or receipt mismatch at %d: %+v", captured, p)
	}
	t.Logf("source cursor=%d confirmedCursor=%d generation=%d SHA-256=%x", head.Cursor, p.AppliedCursor, generation, sha256.Sum256(got))
}
