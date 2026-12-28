package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// A private pipe connects the serial SQLite fixture to a separately
// restarted decision owner. No port, endpoint or background job exists.
// Only the test harness provisions the keys, all generated per history.
const stockDecisionChild = "SIMM_TEST_STOCK_HOLDER"

type stockBoot struct {
	Dir          string
	Key          ed25519.PrivateKey
	Client, Role ed25519.PublicKey
	Pin          cr.DecisionPin
}

type stockQuestion struct {
	Lose  byte
	Query cr.DecisionRequest
}

func serveStockHolder(t *testing.T) {
	var b stockBoot
	check(t, json.NewDecoder(os.Stdin).Decode(&b))
	if b.Pin == (cr.DecisionPin{}) {
		var e error
		b.Pin, e = cr.CreateDecisionHolder(b.Dir, b.Key, b.Client, b.Role)
		check(t, e)
	}
	h, e := cr.OpenDecisionHolder(b.Dir, b.Pin, b.Key)
	if errors.Is(e, cr.ErrWriterPin) {
		os.Exit(44)
	}
	check(t, e)
	check(t, binary.Write(os.Stdout, binary.BigEndian, b.Pin))
	for {
		var q stockQuestion
		if e = binary.Read(os.Stdin, binary.BigEndian, &q); e == io.EOF {
			break
		}
		check(t, e)
		reply, e := h.Decide(q.Query)
		check(t, e)
		if q.Lose == 1 && q.Query.Write == 1 && reply.OK == 1 {
			// Both files have passed flush and readback. Exit before answering.
			os.Exit(43)
		}
		check(t, binary.Write(os.Stdout, binary.BigEndian, reply))
	}
	check(t, h.Close())
}

type stockHolder struct {
	boot          stockBoot
	cmd           *exec.Cmd
	cancel        context.CancelFunc
	in            io.WriteCloser
	out           io.Reader
	register      *stockRegister
	observed      []cr.GuardPoint
	starts, exits int
}

func (p *stockHolder) start(t *testing.T, refuse bool) {
	t.Helper()
	if p.cmd != nil {
		t.Fatal("owner still running")
	}
	exe, e := os.Executable()
	check(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSQLiteDecisionHolder$")
	cmd.Env = append(os.Environ(), stockDecisionChild+"=1")
	cmd.Dir = t.TempDir()
	cmd.Stderr = os.Stderr
	in, e := cmd.StdinPipe()
	check(t, e)
	out, e := cmd.StdoutPipe()
	check(t, e)
	if e = cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	p.cmd, p.in, p.out, p.cancel = cmd, in, out, cancel
	timer := time.AfterFunc(time.Minute, cancel)
	defer timer.Stop()
	check(t, json.NewEncoder(in).Encode(p.boot))
	var pin cr.DecisionPin
	e = binary.Read(out, binary.BigEndian, &pin)
	if refuse {
		if e == nil {
			t.Fatal("recreated unavailable enrollment")
		}
		p.stop(t, 44)
		return
	}
	check(t, e)
	if !bytes.Equal(pin.Holder[:], p.boot.Key.Public().(ed25519.PublicKey)) {
		t.Fatal("unexpected holder key")
	}
	if p.boot.Pin != (cr.DecisionPin{}) && pin != p.boot.Pin {
		t.Fatal("changed decision identity")
	}
	p.boot.Pin = pin
	p.starts++
}

func (p *stockHolder) stop(t *testing.T, code int) {
	t.Helper()
	if p.cmd == nil {
		t.Fatal("missing decision process")
	}
	_ = p.in.Close()
	e := p.cmd.Wait()
	p.cancel()
	p.cmd, p.in, p.out = nil, nil, nil
	if code == 0 {
		check(t, e)
		return
	}
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != code {
		t.Fatalf("expected exit %d, got %v", code, e)
	}
	if code == 43 {
		p.exits++
	}
}

func (p *stockHolder) exchange(q cr.DecisionRequest) (cr.DecisionReply, error) {
	var a cr.DecisionReply
	if p.cmd == nil {
		return a, io.ErrClosedPipe
	}
	timer := time.AfterFunc(time.Minute, p.cancel)
	defer timer.Stop()
	m := stockQuestion{Query: q}
	if q.Write == 1 && p.register.drop {
		m.Lose = 1
	}
	if e := binary.Write(p.in, binary.BigEndian, m); e != nil {
		return a, e
	}
	if e := binary.Read(p.out, binary.BigEndian, &a); e != nil {
		return cr.DecisionReply{}, e
	}
	return a, nil
}

func newStockHolder(t *testing.T) *stockHolder {
	t.Helper()
	clientPub, client, e := ed25519.GenerateKey(nil)
	check(t, e)
	rolePub, role, e := ed25519.GenerateKey(nil)
	check(t, e)
	_, key, e := ed25519.GenerateKey(nil)
	check(t, e)
	r := new(stockRegister)
	p := &stockHolder{register: r, boot: stockBoot{Dir: filepath.Join(t.TempDir(), "independent"), Client: clientPub, Role: rolePub, Key: key}}
	t.Cleanup(func() {
		if p.cmd != nil {
			p.stop(t, 0)
		}
	})
	p.start(t, false)
	r.roles, e = p.boot.Pin.Register(t.TempDir(), role, client, p.exchange)
	check(t, e)
	// r.at and observed are assertions only. All authorization reads go
	// through the actual client, including after an ambiguous write.
	advance := r.roles.Advance
	r.roles.Advance = func(old, next cr.GuardPoint) error {
		lose := r.drop
		e := advance(old, next)
		if lose {
			if !errors.Is(e, io.EOF) {
				t.Fatal("expected exit before a reply", e)
			}
			p.stop(t, 43)
			r.drop = false
			p.start(t, false)
		} else if e != nil {
			return e
		}
		at, e := r.roles.Current()
		check(t, e)
		if at != next || old != r.at || next.Index != uint64(len(p.observed))+1 {
			t.Fatal("unexpected durable decision")
		}
		p.observed = append(p.observed, at)
		r.at = at
		if lose {
			r.lost++
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	return p
}

// Replay the closed owner's complete file without using its reader.
// Match each signature, predecessor and decision to the client trace,
// including handoffs, bridges and the last unacknowledged reservation.
func (p *stockHolder) verify(t *testing.T) {
	t.Helper()
	r, k := p.register, p.boot.Pin
	at, e := r.roles.Current()
	check(t, e)
	if at != r.at || len(p.observed) != int(at.Index) || p.exits != r.lost {
		t.Fatal("point or exit count mismatch")
	}
	p.stop(t, 0)
	data, e := os.ReadFile(filepath.Join(p.boot.Dir, "decisions.log"))
	check(t, e)
	receipt, e := os.ReadFile(filepath.Join(p.boot.Dir, "decisions.tip"))
	check(t, e)
	const size = 136
	if len(data) != size*(1+len(p.observed)) || !bytes.Equal(receipt, data[len(data)-size:]) {
		t.Fatal("wrong decision count or receipt")
	}
	msg := append([]byte("continuousrepl/decision-holder/v1"), k.Nonce[:]...)
	msg = append(msg, k.Holder[:]...)
	msg = append(msg, k.Client[:]...)
	want := sha256.Sum256(append(msg, k.Role[:]...))
	var prior [32]byte
	for i := 0; len(data) != 0; i++ {
		b := data[:size]
		if i > 0 {
			want = p.observed[i-1].Digest
		}
		if binary.BigEndian.Uint64(b) != uint64(i+1) || !bytes.Equal(b[8:40], prior[:]) || !bytes.Equal(b[40:72], want[:]) ||
			!ed25519.Verify(k.Holder[:], append([]byte("continuousrepl/guard-entry/v1"), b[:72]...), b[72:]) {
			t.Fatal("invalid decision", i)
		}
		prior = sha256.Sum256(b)
		if i == 0 && prior != k.First {
			t.Fatal("wrong enrollment")
		}
		data = data[size:]
	}
	t.Logf("stock holder starts=%d exits=%d replayed=%d bridges=%d receipt_bytes=%d", p.starts, p.exits, len(p.observed), r.bridges, len(receipt))
}

func TestSQLiteDecisionHolder(t *testing.T) {
	if os.Getenv(stockDecisionChild) == "1" {
		serveStockHolder(t)
		return
	}
	registeredStockTrials(t, "SIMM_DECISION_STOCK", func(t *testing.T, rows, batch int) {
		p := newStockHolder(t)
		exerciseRegisteredStock(t, rows, batch, p.register)
		if p.starts != p.register.lost+1 {
			t.Fatal("missing participant restart")
		}
		p.verify(t)
	})
}
