package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// A third participant, only in this test executable. Its directory, first
// signed entry and keys are outside both restore sets. Restart never receives
// the latest value. Use a separate bound so the keeper can span multiple
// writer logs. This fixture assumes one trusted, non-reverting directory.
const pointEntries = 1 << 17

type pointBoot struct {
	Keeper testKeeper
	Client ed25519.PublicKey
	Stop   string
	At     uint64
}

type pointStore struct {
	pointBoot
	mu    sync.Mutex
	disk  *journal
	last  GuardPoint // private journal position including enrollment
	value GuardPoint // latest accepted role point
}

func (b pointBoot) open() (*pointStore, error) {
	k := b.Keeper
	f, err := openExclusive(guardPath(k.Dir, 0), false)
	if err != nil {
		return nil, err
	}
	s := &pointStore{pointBoot: b, disk: &journal{file: f}}
	if err = s.restore(); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return s, nil
}

// Each signed entry after the marker represents exactly one increment.
// Check all links before accepting even a read. A partial write retires
// the directory. A missing file never becomes a new enrollment.
func (s *pointStore) restore() error {
	key := s.Keeper.Key.Public().(ed25519.PublicKey)
	f := s.disk.file
	var raw [guardEntry]byte
	for {
		n, e := f.ReadAt(raw[:], int64(s.last.Index)*guardEntry)
		if n == 0 && e == io.EOF {
			break
		}
		if n != len(raw) || e != nil || s.last.Index >= pointEntries ||
			binary.BigEndian.Uint64(raw[:8]) != s.last.Index+1 ||
			!bytes.Equal(s.last.Digest[:], raw[8:40]) ||
			!ed25519.Verify(key, guardEntryMessage(raw[:guardBody]), raw[guardBody:]) {
			return ErrWriterPin
		}
		s.last = GuardPoint{s.last.Index + 1, sha256.Sum256(raw[:])}
		if s.last.Index == 1 {
			if s.last != s.Keeper.First {
				return ErrWriterPin
			}
		} else {
			var d [32]byte
			copy(d[:], raw[40:guardBody])
			if d == [32]byte{} || d == s.value.Digest {
				return ErrWriterPin
			}
			s.value = GuardPoint{s.last.Index - 1, d}
		}
	}
	if s.last.Index == 0 {
		return ErrWriterPin
	}
	if err := s.readback(); err != nil {
		return err
	}
	return f.Sync()
}

func (s *pointStore) readback() error {
	if s.disk.failed != nil {
		return s.disk.failed
	}
	var raw [guardEntry]byte
	end := int64(s.last.Index) * guardEntry
	if err := chunkRead(s.disk.file, raw[:], end-guardEntry); err != nil || sha256.Sum256(raw[:]) != s.last.Digest {
		return ErrWriterPin
	}
	return checkSeedLength(s.disk.file, end)
}

type pointRequest struct {
	Nonce     [32]byte
	Write     byte
	Old, Next GuardPoint
}

type pointAnswer struct {
	OK      byte
	Current GuardPoint
}

// Fixed-size signed frames. Bind both directions to the enrollment,
// client challenge, operation and exact predecessor and successor.
func pointFrame(prefix []byte, fields any) []byte {
	var buf bytes.Buffer
	buf.Write(prefix)
	if err := binary.Write(&buf, binary.BigEndian, fields); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func (q pointRequest) message(first GuardPoint) []byte {
	return pointFrame(pointFrame([]byte("continuousrepl/test/keeper-request/v1"), first), q)
}

func (q pointRequest) reply(first GuardPoint, a pointAnswer) []byte {
	return pointFrame(append([]byte("continuousrepl/test/keeper-reply/v1"), q.message(first)...), a)
}

func pointRead(r io.Reader, v any) ([]byte, error) {
	n := binary.Size(v)
	frame, err := io.ReadAll(io.LimitReader(r, int64(n+ed25519.SignatureSize+1)))
	if err != nil || len(frame) != n+ed25519.SignatureSize {
		return nil, errors.Join(io.ErrUnexpectedEOF, err)
	}
	return frame[n:], binary.Read(bytes.NewReader(frame[:n]), binary.BigEndian, v)
}

func (s *pointStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var q pointRequest
	sig, err := pointRead(r.Body, &q)
	if err != nil || r.Method != "POST" || r.URL.Path != "/" || q.Nonce == [32]byte{} ||
		!ed25519.Verify(s.Client, q.message(s.Keeper.First), sig) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	a, err := s.decide(q)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	signature := ed25519.Sign(s.Keeper.Key, q.reply(s.Keeper.First, a))
	_, _ = w.Write(pointFrame(nil, a))
	_, _ = w.Write(signature)
}

func (s *pointStore) decide(q pointRequest) (pointAnswer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var none pointAnswer
	if err := s.readback(); err != nil {
		s.disk.failed = err
		return none, err
	}
	if q.Write == 0 && q.Old == (GuardPoint{}) && q.Next == (GuardPoint{}) {
		return pointAnswer{1, s.value}, nil
	}
	if q.Write != 1 || q.Old != s.value || q.Next.Index != s.value.Index+1 || q.Next.Digest == [32]byte{} ||
		q.Next.Digest == s.value.Digest || s.last.Index >= pointEntries {
		return pointAnswer{0, s.value}, nil
	}
	raw := signedGuardEntry(s.Keeper.Key, s.last, q.Next.Digest)
	off := int64(s.last.Index) * guardEntry
	fail := q.Next.Index == s.At
	if fail {
		switch s.Stop {
		case "before":
			os.Exit(43)
		case "partial":
			if err := s.disk.writeAndSync(off, raw[:guardBody], nil); err != nil {
				return none, err
			}
			os.Exit(43)
		}
	}
	if err := s.disk.writeAndSync(off, raw[:], nil); err != nil {
		return none, err
	}
	s.last = GuardPoint{s.last.Index + 1, sha256.Sum256(raw[:])}
	if err := s.readback(); err != nil {
		s.disk.failed = err
		return none, err
	}
	s.value = q.Next
	if fail {
		switch s.Stop {
		case "committed":
			os.Exit(43)
		case "drop":
			return none, io.ErrClosedPipe
		}
	}
	return pointAnswer{1, s.value}, nil
}

// The parent passes ephemeral test keys through a private pipe and holds
// it open for the child's lifetime. No listener survives a parent exit.
const pointChild = "SIMM_TEST_ROLE_PARTICIPANT"

func servePoint(t *testing.T) {
	var b pointBoot
	requireOK(t, json.NewDecoder(os.Stdin).Decode(&b))
	s, err := b.open()
	if err != nil {
		os.Exit(44)
	}
	defer s.disk.Close()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	requireOK(t, err)
	server := http.Server{Handler: s, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(l) }()
	fmt.Println(l.Addr().String())
	_, _ = io.Copy(io.Discard, os.Stdin)
	requireOK(t, server.Close())
	requireError(t, <-done, http.ErrServerClosed)
}

type pointPeer struct {
	boot   pointBoot
	key    ed25519.PrivateKey
	pub    ed25519.PublicKey
	client *http.Client
	url    string
	cmd    *exec.Cmd
	input  io.WriteCloser
	cancel context.CancelFunc
}

func newPointPeer(t *testing.T, r *RoleRegister) *pointPeer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	p := &pointPeer{
		boot: pointBoot{Keeper: makeKeeper(t, r), Client: pub}, key: priv,
		client: &http.Client{Transport: &http.Transport{}, Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	p.pub = bytes.Clone(p.boot.Keeper.Key.Public().(ed25519.PublicKey))
	t.Cleanup(func() {
		if p.cmd != nil {
			p.stop(t, 0)
		}
	})
	r.Current = p.current
	r.Advance = p.advance
	return p
}

func (p *pointPeer) start(t *testing.T, stop string, at uint64) {
	t.Helper()
	if p.cmd != nil {
		t.Fatal("participant already running")
	}
	p.boot.Stop, p.boot.At = stop, at
	exe, err := os.Executable()
	requireOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestRoleParticipant$")
	cmd.Env = append(os.Environ(), pointChild+"=1")
	cmd.Dir = t.TempDir()
	in, err := cmd.StdinPipe()
	requireOK(t, err)
	out, err := cmd.StdoutPipe()
	requireOK(t, err)
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	p.cmd, p.input, p.cancel = cmd, in, cancel
	timer := time.AfterFunc(time.Minute, cancel)
	defer timer.Stop()
	requireOK(t, json.NewEncoder(in).Encode(p.boot))
	var addr string
	_, err = fmt.Fscanln(out, &addr)
	if stop == "refuse" {
		if err == nil {
			t.Fatal("reopened a damaged keeper")
		}
		p.stop(t, 44)
		return
	}
	requireOK(t, err)
	host, _, err := net.SplitHostPort(addr)
	requireOK(t, err)
	if host != "127.0.0.1" {
		t.Fatal("not loopback")
	}
	p.url = "http://" + addr + "/"
}

func (p *pointPeer) stop(t *testing.T, code int) {
	t.Helper()
	p.client.CloseIdleConnections()
	_ = p.input.Close()
	err := p.cmd.Wait()
	p.cancel()
	p.cmd = nil
	p.url = ""
	if code == 0 {
		requireOK(t, err)
		return
	}
	var e *exec.ExitError
	if !errors.As(err, &e) || e.ExitCode() != code {
		t.Fatalf("expected participant exit %d, got %v", code, err)
	}
}

func (p *pointPeer) send(q pointRequest) (pointAnswer, []byte, error) {
	sig := ed25519.Sign(p.key, q.message(p.boot.Keeper.First))
	b := append(pointFrame(nil, q), sig...)
	var a pointAnswer
	if p.url == "" {
		return a, nil, io.ErrClosedPipe
	}
	res, err := p.client.Post(p.url, "application/octet-stream", bytes.NewReader(b))
	if err != nil {
		return a, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return a, nil, ErrWriterPin
	}
	proof, err := pointRead(res.Body, &a)
	return a, proof, err
}

func (p *pointPeer) verify(q pointRequest, a pointAnswer, sig []byte) error {
	if !ed25519.Verify(p.pub, q.reply(p.boot.Keeper.First, a), sig) || a.OK != 1 ||
		(a.Current.Index == 0) != (a.Current.Digest == [32]byte{}) || q.Write == 1 && q.Next != a.Current {
		return ErrWriterPin
	}
	return nil
}

func (p *pointPeer) ask(q pointRequest) (GuardPoint, error) {
	if _, err := rand.Read(q.Nonce[:]); err != nil {
		return GuardPoint{}, err
	}
	a, sig, err := p.send(q)
	if err == nil {
		err = p.verify(q, a, sig)
	}
	if err != nil {
		return GuardPoint{}, err
	}
	return a.Current, nil
}
func (p *pointPeer) current() (GuardPoint, error) { return p.ask(pointRequest{}) }
func (p *pointPeer) advance(old, next GuardPoint) error {
	_, err := p.ask(pointRequest{Write: 1, Old: old, Next: next})
	return err
}

// Each POST is a single decision. Deliberately submit the very same
// signed request twice, then compare two different proposals in parallel.
// A matching successor is never evidence that this caller won.
func TestRoleParticipant(t *testing.T) {
	if os.Getenv(pointChild) == "1" {
		servePoint(t)
		return
	}
	r := newRegister(t)
	p := newPointPeer(t, r)
	p.start(t, "", 0)
	q := pointRequest{Nonce: [32]byte{1}}
	a, sig, err := p.send(q)
	requireOK(t, err)
	requireOK(t, p.verify(q, a, sig))
	if a.Current != (GuardPoint{}) {
		t.Fatal("not fresh")
	}
	q.Nonce[0]++
	requireError(t, p.verify(q, a, sig), ErrWriterPin)
	q.Nonce[0]--
	a.Current.Digest[0]++
	requireError(t, p.verify(q, a, sig), ErrWriterPin)
	a.Current.Digest[0]--
	bad := *p
	_, bad.key, err = ed25519.GenerateKey(nil)
	requireOK(t, err)
	_, err = bad.current()
	requireError(t, err, ErrWriterPin)
	v := GuardPoint{}
	for i := 1; i <= 3; i++ {
		start := make(chan struct{})
		type result struct {
			ok   byte
			next GuardPoint
			err  error
		}
		results := make(chan result, 8)
		for j := 0; j < cap(results); j++ {
			d := byte(1 + j%2)
			if i == 1 {
				d = 1
			}
			next := GuardPoint{uint64(i), [32]byte{byte(i), d}}
			req := pointRequest{Nonce: [32]byte{byte(i), d}, Write: 1, Old: v, Next: next}
			go func() {
				<-start
				ans, proof, e := p.send(req)
				if e == nil {
					if ans.OK == 0 {
						if !ed25519.Verify(p.pub, req.reply(p.boot.Keeper.First, ans), proof) {
							e = ErrWriterPin
						}
					} else {
						e = p.verify(req, ans, proof)
					}
				}
				results <- result{ans.OK, ans.Current, e}
			}()
		}
		close(start)
		var replies []result
		for j := 0; j < cap(results); j++ {
			replies = append(replies, <-results)
		}
		got := rolePoint(t, r, uint64(i))
		won := 0
		for _, x := range replies {
			requireOK(t, x.err)
			if x.next != got {
				t.Fatal("inconsistent comparison")
			}
			won += int(x.ok)
		}
		if won != 1 {
			t.Fatal("winners", won)
		}
		requireError(t, p.advance(v, got), ErrWriterPin)
		requireError(t, p.advance(got, GuardPoint{got.Index + 2, [32]byte{44}}), ErrWriterPin)
		wrong := got
		wrong.Digest[0] ^= 1
		requireError(t, p.advance(wrong, GuardPoint{got.Index + 1, [32]byte{45}}), ErrWriterPin)
		v = got
	}
	p.stop(t, 0)
	p.start(t, "", 0)
	if rolePoint(t, r, 3) != v {
		t.Fatal("lost replacement")
	}
	fresh := q
	fresh.Nonce[1] = 9
	requireError(t, p.verify(fresh, a, sig), ErrWriterPin)
	t.Log("rounds=3 requests=24 durable=3 repeats=refused old_answer=refused")
}
