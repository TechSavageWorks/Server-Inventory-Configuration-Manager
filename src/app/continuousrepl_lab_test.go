package main

// The ordinary test runs only on loopback. The separate two-guest entry
// point requires the simm_repl_lab build tag and explicit private addresses.
import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

func labAddresses(sender, destination string) (netip.Addr, netip.Addr, error) {
	src, err1 := netip.ParseAddr(sender)
	dst, err2 := netip.ParseAddr(destination)
	if err1 != nil || err2 != nil || src == dst || !src.Is4() || !dst.Is4() || !src.IsPrivate() || !dst.IsPrivate() {
		return netip.Addr{}, netip.Addr{}, errors.New("expected two distinct private IPv4 addresses")
	}
	return src, dst, nil
}

func labReadCode(in io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(in, 64)).ReadString('\n')
	code := vmNormalizePairingCode(line)
	if err != nil || !regexp.MustCompile("^[A-Z2-7]{20}$").MatchString(code) {
		return "", errors.New("pipe one fresh 20-character base32 lab code on stdin")
	}
	return code, nil
}

func TestContinuousReplicationPairedLabInputs(t *testing.T) {
	const src = "192.168.254.1"
	for _, bad := range []string{"", "0.0.0.0", "localhost", "192.168.254.1:1234", "::1", "127.0.0.1", "203.0.113.1", "169.254.0.2", "fd01::1", src} {
		if _, _, err := labAddresses(src, bad); err == nil {
			t.Errorf("accepted target %q", bad)
		}
		if _, _, err := labAddresses(bad, src); err == nil {
			t.Errorf("accepted sender %q", bad)
		}
	}
	if _, _, err := labAddresses(src, "192.168.254.2"); err != nil {
		t.Fatal(err)
	}
	code, err := vmPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := labReadCode(strings.NewReader(code + "\r\n"))
	if err != nil || got != vmNormalizePairingCode(code) {
		t.Fatal("rejected fresh lab code")
	}
	for _, bad := range []string{"", "\n", code, "bad\n", strings.Repeat("0", 20) + "\n", strings.Repeat("A", 80) + "\n"} {
		if _, err := labReadCode(strings.NewReader(bad)); err == nil {
			t.Error("invalid input accepted")
		}
	}
}

type labPeer struct {
	testPeer
	Host string
}

func labStream(pin string) (cr.Stream, []byte, error) {
	pin = vmNormalizeThumbprint(pin)
	if pin == "" {
		return cr.Stream{}, nil, errors.New("missing receiver fingerprint")
	}
	hash := sha256.Sum256([]byte(pin))
	image := make([]byte, 4096)
	seed, err := cr.MeasureSeed(500, bytes.NewReader(image))
	return cr.Stream{Job: "guest-lab", Volume: "fixture", Epoch: fmt.Sprintf("%x", hash[:16]), Seed: seed}, image, err
}

func labExpected(id cr.Stream, changes int) (cr.Position, []byte, error) {
	tip, image := id.Boundary(), make([]byte, 4096)
	for i := 1; i <= changes; i++ {
		patch := processPatch(i)
		copy(image[binary.BigEndian.Uint32(patch):], patch[4:])
		next, err := tip.Advance(patch)
		if err != nil {
			return cr.Position{}, nil, err
		}
		tip = next
	}
	return tip, image, nil
}

func labChild(ctx context.Context, guest bool) error {
	var p labPeer
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 1024)).Decode(&p); err != nil {
		return err
	}
	addr, err := netip.ParseAddr(p.Host)
	if err != nil || !addr.Is4() || (guest && !addr.IsPrivate()) || (!guest && !addr.IsLoopback()) {
		return errors.New("unexpected lab address")
	}
	id, image, err := labStream(p.Pin)
	if err != nil {
		return err
	}
	return runProcessSource(ctx, p.Host, p.testPeer, id, image)
}

func labSource(ctx context.Context, dir, test string, peer labPeer) (string, error) {
	id, _, err := labStream(peer.Pin)
	if err != nil {
		return "", err
	}
	for _, restart := range []bool{false, true} {
		peer.Restart = restart
		if err := processAttempt(ctx, dir, test, peer, restart); err != nil {
			return "", err
		}
	}
	q, err := cr.OpenBufferedSource(dir, id)
	if err != nil {
		return "", err
	}
	defer q.Close()
	tip, image, err := labExpected(id, processChanges)
	if err != nil {
		return "", err
	}
	head, err := q.InputHead()
	if err != nil {
		return "", err
	}
	p, err := q.Progress()
	if err != nil {
		return "", err
	}
	if head != tip || p.AppliedCursor != tip.Cursor || p.StoredBytes != 0 || p.Pending || p.DeferredThrough != 0 || p.Paused || p.PauseGeneration != 2 {
		return "", errors.New("source still owes data after restart")
	}
	return fmt.Sprintf("cursor %d, SHA-256 %x", tip.Cursor, sha256.Sum256(image)), q.Close()
}

// Use the same pin, pairing check and test handler as the process fixture.
// Never dispatch other receiver operations or take a path from the sender.
type labReceiver struct {
	mu       sync.Mutex
	source   netip.Addr
	auth     *vmReceiver
	dir      string
	handler  *streamTestHandler
	reopened bool
	done     chan error
	finished bool
}

func labAuthorized(w http.ResponseWriter, req *http.Request, source netip.Addr, auth *vmReceiver) bool {
	addr, err := netip.ParseAddrPort(req.RemoteAddr)
	if err != nil || addr.Addr() != source || req.Method != http.MethodPost || req.URL.Path != streamTestPath || req.URL.RawQuery != "" || req.URL.ForceQuery {
		http.NotFound(w, req)
		return false
	}
	if !auth.authorized(req) {
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	return true
}

func (r *labReceiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if !labAuthorized(w, req, r.source, r.auth) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		w.WriteHeader(http.StatusGone)
		return
	}
	r.handler.ServeHTTP(w, req)
	// After reopen, the first duplicate aborts inside the stream handler.
	// The deferred unlock above lets the next connection retry.
	p, err := r.handler.target.Progress()
	if err == nil && p.Applied == 2*processBatch && !r.reopened {
		err = r.reopenAndCheck(2 * processBatch)
		if err == nil {
			r.reopened = true
			r.handler.drop.Store(true)
		}
	}
	if err == nil && p.Applied != processChanges {
		return
	}
	if err == nil && (!r.reopened || r.handler.drop.Load()) {
		err = errors.New("missing restart or dropped reply")
	}
	if err == nil {
		err = r.reopenAndCheck(processChanges)
	}
	r.finished = true
	r.done <- err
}

func (r *labReceiver) reopenAndCheck(n int) error {
	h := r.handler
	if err := h.target.Close(); err != nil {
		return err
	}
	target, err := cr.OpenTarget(r.dir, h.id)
	if err != nil {
		return err
	}
	h.target = target
	p, err := target.Progress()
	if err != nil {
		return err
	}
	var generation uint64
	if n == processChanges {
		generation = 2
	}
	if p.Paused || p.PauseGeneration != generation {
		return errors.New("unexpected target Pause generation on reopen")
	}
	image, tip, err := target.FixtureImage()
	if err != nil {
		return err
	}
	expected, want, err := labExpected(h.id, n)
	if err != nil {
		return err
	}
	if tip != expected || !bytes.Equal(want, image) {
		return fmt.Errorf("target readback mismatch after %d records", n)
	}
	return nil
}

func labTarget(ctx context.Context, dir string, listener net.Listener, source netip.Addr, identity *vmReceiverIdentity) (string, error) {
	defer listener.Close()
	id, _, err := labStream(identity.Thumbprint)
	if err != nil {
		return "", err
	}
	dst, err := cr.CreateTarget(dir, id, processChanges*512)
	if err != nil {
		return "", err
	}
	r := &labReceiver{source: source, auth: &vmReceiver{code: identity.Code}, dir: dir,
		handler: &streamTestHandler{id: id, target: dst}, done: make(chan error, 1)}
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.finished = true
		_ = r.handler.target.Close()
	}()
	srv := &http.Server{Handler: r, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second,
		IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	defer srv.Close()
	stopped := make(chan error, 1)
	config := &tls.Config{Certificates: []tls.Certificate{identity.Certificate}, MinVersion: tls.VersionTLS12}
	go func() { stopped <- srv.Serve(tls.NewListener(listener, config)) }()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case err := <-stopped:
		return "", err
	case err := <-r.done:
		if err != nil {
			return "", err
		}
	}
	if err := srv.Shutdown(ctx); err != nil {
		return "", err
	}
	image, tip, err := r.handler.target.FixtureImage()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("cursor %d, SHA-256 %x", tip.Cursor, sha256.Sum256(image)), r.handler.target.Close()
}

func TestContinuousReplicationPairedLabScope(t *testing.T) {
	code, err := vmPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	// There is no journal here. An unexpected dispatch fails the test.
	r := labReceiver{source: netip.MustParseAddr("127.0.0.1"), auth: &vmReceiver{code: code}}
	for _, tc := range []struct {
		addr, method, path, auth string
		want                     int
	}{
		{"127.0.0.2:1234", "POST", streamTestPath, code, 404},
		{"127.0.0.1:1234", "GET", streamTestPath, code, 404},
		{"127.0.0.1:1234", "POST", "/v1/pair", code, 404},
		{"127.0.0.1:1234", "POST", "/v1/open", code, 404},
		{"127.0.0.1:1234", "POST", streamTestPath + "?dir=outside", code, 404},
		{"127.0.0.1:1234", "POST", streamTestPath + "?", code, 404},
		{"127.0.0.1:1234", "POST", streamTestPath, "", 401},
		{"127.0.0.1:1234", "POST", streamTestPath, "wrong", 401},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.RemoteAddr = tc.addr
		req.Header.Set("Authorization", "Bearer "+tc.auth)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%s %s got %d, want %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
}

func TestContinuousReplicationPairedLabCancellation(t *testing.T) {
	identity, err := vmNewReceiverIdentity("synthetic-test")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	if _, err := labTarget(ctx, dir, ln, netip.MustParseAddr("127.0.0.1"), identity); !errors.Is(err, context.Canceled) {
		t.Fatalf("target cancellation: %v", err)
	}
	id, _, err := labStream(identity.Thumbprint)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := cr.OpenTarget(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	p, err := dst.Progress()
	if err != nil || p.Phase != cr.Seeding || p.Applied != 0 {
		t.Fatalf("unexpected progress after cancellation: %+v %v", p, err)
	}
}

func TestContinuousReplicationPairedLab(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if os.Getenv(processChild) == "sender" {
		if err := labChild(ctx, false); err != nil {
			t.Fatal(err)
		}
		return
	}
	identity, err := vmNewReceiverIdentity("synthetic-test")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	peer := labPeer{testPeer{ln.Addr().(*net.TCPAddr).Port, identity.Thumbprint, identity.Code, false}, "127.0.0.1"}
	target, source := t.TempDir(), t.TempDir()
	var got string
	var targetErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		got, targetErr = labTarget(ctx, target, ln, netip.MustParseAddr(peer.Host), identity)
	}()
	want, err := labSource(ctx, source, t.Name(), peer)
	if err != nil {
		cancel()
	}
	<-done
	if err != nil || targetErr != nil || got != want || got == "" {
		t.Fatalf("source %q (%v), target %q (%v)", want, err, got, targetErr)
	}
	t.Log(got)
}
