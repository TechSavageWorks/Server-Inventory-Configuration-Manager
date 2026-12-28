package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Share the actual application recovery and contention assertions with
// the earlier test participant. Each peer owns a distinct process and
// enrollment. The test can move only a stopped peer between private
// snapshots for the deliberate all-files rollback control.
type rolePeer interface {
	start(*testing.T, string, uint64)
	stop(*testing.T, int)
	current() (GuardPoint, error)
	advance(GuardPoint, GuardPoint) error
	evidence() peerEvidence
	move(string)
}

type peerEvidence struct {
	log, receipt string
	pub          ed25519.PublicKey
	first        GuardPoint
	marker       [32]byte
}

func (p *pointPeer) move(dir string) { p.boot.Keeper.Dir = dir }
func (p *pointPeer) evidence() peerEvidence {
	k := p.boot.Keeper
	return peerEvidence{log: guardPath(k.Dir, 0), pub: k.Key.Public().(ed25519.PublicKey), first: k.First}
}

const decisionChild = "SIMM_TEST_DECISION_PIPE"

// Test-only bootstrap via an inherited pipe. Only the parent has the
// private client and role keys. The child receives its own fixture key
// and the original enrollment, never a last index or digest to trust.
type decisionBoot struct {
	Dir          string
	Signer       ed25519.PrivateKey
	Client, Role ed25519.PublicKey
	Pin          DecisionPin
	Cut          string
	At           uint64
}

type decisionPeer struct {
	mu     sync.Mutex
	boot   decisionBoot
	r      *RoleRegister
	client ed25519.PrivateKey
	bound  RoleRegister
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    io.Reader
	cancel context.CancelFunc
}

func newDecisionPeer(t *testing.T, r *RoleRegister) *decisionPeer {
	t.Helper()
	pub, client, e := ed25519.GenerateKey(nil)
	requireOK(t, e)
	_, signer, e := ed25519.GenerateKey(nil)
	requireOK(t, e)
	boot := decisionBoot{Dir: filepath.Join(t.TempDir(), "third"), Signer: signer, Client: pub, Role: r.Pinned}
	p := &decisionPeer{r: r, client: client, boot: boot}
	t.Cleanup(func() {
		if p.cmd != nil {
			p.stop(t, 0)
		}
	})
	return p
}

func (p *decisionPeer) move(dir string) { p.boot.Dir = dir }

func (p *decisionPeer) evidence() peerEvidence {
	k := p.boot.Pin
	msg := append([]byte("continuousrepl/decision-holder/v1"), k.Nonce[:]...)
	msg = append(msg, k.Holder[:]...)
	msg = append(msg, k.Client[:]...)
	msg = append(msg, k.Role[:]...)
	return peerEvidence{
		log: filepath.Join(p.boot.Dir, "decisions.log"), receipt: filepath.Join(p.boot.Dir, "decisions.tip"),
		pub: k.Holder[:], first: GuardPoint{1, k.First}, marker: sha256.Sum256(msg),
	}
}

func (p *decisionPeer) start(t *testing.T, stop string, at uint64) {
	t.Helper()
	if p.cmd != nil {
		t.Fatal("independent owner already running")
	}
	p.boot.Cut, p.boot.At = stop, at
	exe, e := os.Executable()
	requireOK(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDecisionProcess$")
	cmd.Env = append(os.Environ(), decisionChild+"=1")
	cmd.Dir = t.TempDir()
	cmd.Stderr = os.Stderr
	in, e := cmd.StdinPipe()
	requireOK(t, e)
	out, e := cmd.StdoutPipe()
	requireOK(t, e)
	if e = cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	p.cmd, p.in, p.out, p.cancel = cmd, in, out, cancel
	timer := time.AfterFunc(time.Minute, cancel)
	defer timer.Stop()
	requireOK(t, json.NewEncoder(in).Encode(p.boot))
	var pin DecisionPin
	e = binary.Read(out, binary.BigEndian, &pin)
	if _, interrupted := restartCut(stop); interrupted {
		if e == nil {
			t.Fatal("opened before recovery completed")
		}
		p.stop(t, 43)
		return
	}
	if stop == "refuse" {
		if e == nil {
			t.Fatal("opened unavailable or damaged evidence")
		}
		p.stop(t, 44)
		return
	}
	requireOK(t, e)
	if !bytes.Equal(pin.Holder[:], p.boot.Signer.Public().(ed25519.PublicKey)) {
		t.Fatal("unexpected holder key")
	}
	if p.boot.Pin == (DecisionPin{}) {
		p.boot.Pin = pin
		p.bound, e = pin.Register(p.r.LogDir, p.r.Signer, p.client, p.exchange)
		requireOK(t, e)
		*p.r = p.bound
	} else if pin != p.boot.Pin {
		t.Fatal("owner changed enrollment")
	}
}

func (p *decisionPeer) stop(t *testing.T, code int) {
	t.Helper()
	if p.cmd == nil {
		t.Fatal("no live owner")
	}
	_ = p.in.Close()
	err := p.cmd.Wait()
	p.cancel()
	p.cmd, p.in, p.out = nil, nil, nil
	if code == 0 {
		requireOK(t, err)
		return
	}
	var e *exec.ExitError
	if !errors.As(err, &e) || e.ExitCode() != code {
		t.Fatalf("expected decision exit %d, got %v", code, err)
	}
}

// One request at a time on this one pipe. A broken exchange is never
// replayed. The test restarts the child explicitly before the next read.
func (p *decisionPeer) exchange(q DecisionRequest) (DecisionReply, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var a DecisionReply
	if p.cmd == nil {
		return a, io.ErrClosedPipe
	}
	timer := time.AfterFunc(time.Minute, p.cancel)
	defer timer.Stop()
	if e := binary.Write(p.in, binary.BigEndian, q); e != nil {
		return a, e
	}
	if e := binary.Read(p.out, binary.BigEndian, &a); e != nil {
		return DecisionReply{}, e
	}
	if a == (DecisionReply{}) {
		return a, io.ErrUnexpectedEOF
	}
	return a, nil
}

func (p *decisionPeer) current() (GuardPoint, error)       { return p.bound.Current() }
func (p *decisionPeer) advance(old, next GuardPoint) error { return p.bound.Advance(old, next) }

// Interrupt a real call inside the holder's write, flush or readback
// sequence. Pre-flush bytes may survive a process exit in the OS cache.
// This experiment does not simulate device power loss.
type cutDecisionFile struct {
	journalFile
	cut string
}

func (f cutDecisionFile) WriteAt(b []byte, off int64) (int, error) {
	if f.cut == "partial" {
		if err := writeAt(f.journalFile, b[:guardBody], off); err != nil {
			return 0, err
		}
		if err := f.journalFile.Sync(); err != nil {
			return 0, err
		}
		os.Exit(43)
	}
	n, err := f.journalFile.WriteAt(b, off)
	if f.cut == "written" && n == len(b) && err == nil {
		os.Exit(43)
	}
	return n, err
}

func (f cutDecisionFile) Sync() error {
	err := f.journalFile.Sync()
	if f.cut == "synced" && err == nil {
		os.Exit(43)
	}
	return err
}

// Report the child's own reads separately from the parent. Sample
// only when explicitly timing a single capacity exercise. The first
// sample includes initial provisioning or reopen. Neither interval
// includes logical reads made by the other process.
func measureHolder(t *testing.T) func(*DecisionHolder) func() {
	if os.Getenv("SIMM_ROLE_TIMING") != "1" {
		return func(*DecisionHolder) func() { return func() {} }
	}
	before, calls, _ := sampleRoleCost(t)
	start := time.Now()
	return func(h *DecisionHolder) func() {
		opened := time.Since(start)
		first := h.value.Index
		n, c, heap := sampleRoleCost(t)
		return func() {
			end, reads, live := sampleRoleCost(t)
			// stdout carries the binary replies. Emit one line on stderr.
			_, err := fmt.Fprintf(os.Stderr, "holder_io first=%d last=%d open_ns=%d open_bytes=%d open_calls=%d open_heap=%d request_bytes=%d request_calls=%d final_heap=%d retained=%d\n",
				first, h.value.Index, opened.Nanoseconds(), n-before, c-calls, heap, end-n, reads-c, live, cap(h.image.active))
			requireOK(t, err)
		}
	}
}

func serveDecisions(t *testing.T) {
	var b decisionBoot
	requireOK(t, json.NewDecoder(os.Stdin).Decode(&b))
	if mode, ok := restartCut(b.Cut); ok {
		interruptReceiptRestart(t, b, mode)
		return
	}
	measure := measureHolder(t)
	var e error
	if b.Pin == (DecisionPin{}) {
		b.Pin, e = CreateDecisionHolder(b.Dir, b.Signer, b.Client, b.Role)
		requireOK(t, e)
	}
	h, e := OpenDecisionHolder(b.Dir, b.Pin, b.Signer)
	if e != nil && b.Cut == "refuse" && errors.Is(e, ErrWriterPin) {
		os.Exit(44)
	}
	requireOK(t, e)
	report := measure(h)
	requireOK(t, binary.Write(os.Stdout, binary.BigEndian, b.Pin))
	for {
		var q DecisionRequest
		if e = binary.Read(os.Stdin, binary.BigEndian, &q); e == io.EOF {
			break
		}
		requireOK(t, e)
		cut := ""
		if q.Write == 1 && q.Next.Index == b.At {
			cut = b.Cut
			switch cut {
			case "before":
				os.Exit(43)
			case "partial", "written", "synced":
				h.data.file = cutDecisionFile{h.data.file, cut}
			case "tip-partial", "tip-written", "tip-synced":
				h.receipt.file = cutDecisionFile{h.receipt.file, cut[4:]}
			}
		}
		a, err := h.Decide(q)
		requireOK(t, err)
		if a.OK == 1 {
			switch cut {
			case "committed":
				report()
				os.Exit(43)
			case "drop":
				a = DecisionReply{}
			}
		}
		requireOK(t, binary.Write(os.Stdout, binary.BigEndian, a))
	}
	report()
	requireOK(t, h.Close())
}

func TestDecisionProcess(t *testing.T) {
	if os.Getenv(decisionChild) == "1" {
		serveDecisions(t)
		return
	}
	r := newRegister(t)
	p := newDecisionPeer(t, r)
	p.start(t, "", 0)
	if h, err := OpenDecisionHolder(p.boot.Dir, p.boot.Pin, p.boot.Signer); h != nil || err == nil {
		t.Fatal("concurrent file owner")
	}
	initial, e := r.Current()
	requireOK(t, e)
	if initial != (GuardPoint{}) {
		t.Fatal("not a new holder")
	}
	first := GuardPoint{1, [32]byte{1}}
	requireOK(t, p.advance(initial, first))
	p.stop(t, 0)
	_, e = p.current()
	requireError(t, e, io.ErrClosedPipe)
	p.start(t, "", 0)
	if rolePoint(t, r, 1) != first {
		t.Fatal("restart lost decision")
	}
	requireError(t, p.advance(initial, first), ErrWriterPin)
}

var decisionCuts = [...]string{"before", "partial", "written", "synced", "tip-partial", "tip-written", "tip-synced", "committed", "drop"}

func TestDecisionInterruption(t *testing.T) {
	full := decisionMatrix(t)
	for _, peer := range []bool{false, true} {
		for _, cut := range decisionCuts {
			for i, action := range []string{"enroll", "release", "accept", "capture", "confirm"} {
				if peer && i == 0 {
					continue
				}
				if !full && !(cut == "synced" && i == 3 && !peer || cut == "tip-partial" && i == 4 && peer) {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s/peer-%t", action, cut, peer), func(t *testing.T) {
					r := newRegister(t)
					interruptParticipant(t, r, newDecisionPeer(t, r), peer, cut, i+1)
				})
			}
		}
	}
}

func TestDecisionSiteRestore(t *testing.T) {
	r := newRegister(t)
	restoreParticipant(t, r, newDecisionPeer(t, r))
}

func TestDecisionCompetingWriters(t *testing.T) {
	competeParticipants(t, decisionMatrix(t), func(t *testing.T, r *RoleRegister) rolePeer { return newDecisionPeer(t, r) })
}

func TestDecisionCapacity(t *testing.T) {
	r := newRegister(t)
	exerciseRoleCapacity(t, r, newDecisionPeer(t, r))
}

// On restart a one-entry lag may be completed. Never repair a torn
// receipt from the role log or from an earlier site image.
func inspectDecisionTip(t *testing.T, v peerEvidence, b []byte, stop string) []byte {
	t.Helper()
	if v.receipt == "" {
		return nil
	}
	tip, e := os.ReadFile(v.receipt)
	requireOK(t, e)
	n := len(b) / guardEntry
	current := b[(n-1)*guardEntry : n*guardEntry]
	want := current
	switch stop {
	case "written", "synced":
		want = b[(n-2)*guardEntry : (n-1)*guardEntry]
	case "tip-partial":
		want = bytes.Clone(b[(n-2)*guardEntry : (n-1)*guardEntry])
		copy(want, current[:guardBody])
	}
	if !bytes.Equal(want, tip) {
		t.Fatal("unexpected receipt boundary", stop)
	}
	return tip
}
