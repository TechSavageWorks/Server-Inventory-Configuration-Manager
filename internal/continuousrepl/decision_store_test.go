package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type decisionFixture struct {
	dir, roles          string
	signer, client, key ed25519.PrivateKey
	pin                 DecisionPin
	holder              *DecisionHolder
	reg                 *RoleRegister
}

func newDecisionFixture(t *testing.T) *decisionFixture {
	t.Helper()
	d := &decisionFixture{dir: filepath.Join(t.TempDir(), "third"), roles: t.TempDir()}
	var err error
	for _, key := range []*ed25519.PrivateKey{&d.signer, &d.client, &d.key} {
		_, *key, err = ed25519.GenerateKey(nil)
		requireOK(t, err)
	}
	d.pin, err = CreateDecisionHolder(d.dir, d.signer, d.client.Public().(ed25519.PublicKey), d.key.Public().(ed25519.PublicKey))
	requireOK(t, err)
	d.holder, err = OpenDecisionHolder(d.dir, d.pin, d.signer)
	requireOK(t, err)
	reg, err := d.pin.Register(d.roles, d.key, d.client, func(q DecisionRequest) (DecisionReply, error) { return d.holder.Decide(q) })
	requireOK(t, err)
	d.reg = &reg
	t.Cleanup(func() {
		if d.holder != nil {
			requireOK(t, d.holder.Close())
		}
	})
	return d
}

func (d *decisionFixture) restart(t *testing.T) {
	t.Helper()
	requireOK(t, d.holder.Close())
	var err error
	d.holder, err = OpenDecisionHolder(d.dir, d.pin, d.signer)
	requireOK(t, err)
}

func TestDecisionHolder(t *testing.T) {
	d := newDecisionFixture(t)
	var zero GuardPoint
	v, e := d.reg.Current()
	requireOK(t, e)
	if v != zero {
		t.Fatal("not a new enrollment")
	}
	if _, e = OpenDecisionHolder(d.dir, d.pin, d.signer); e == nil {
		t.Fatal("two owners of the same files")
	}
	if _, e = CreateDecisionHolder(d.dir, d.signer, d.pin.Client[:], d.pin.Role[:]); e == nil {
		t.Fatal("recreated enrollment")
	}
	if _, e = d.pin.Register(d.roles, d.key, d.signer, d.holder.Decide); e == nil {
		t.Fatal("substituted client")
	}
	if _, e = d.pin.Register(d.roles, d.signer, d.client, d.holder.Decide); e == nil {
		t.Fatal("substituted role")
	}
	if _, e = d.pin.Register(d.roles, d.key, d.client, nil); e == nil {
		t.Fatal("missing transport")
	}
	if _, e = CreateDecisionHolder(d.dir+".unused", d.signer, d.pin.Role[:], d.pin.Role[:]); e == nil {
		t.Fatal("shared signer")
	}
	var previous DecisionReply
	old, err := d.pin.Register(d.roles, d.key, d.client, func(q DecisionRequest) (DecisionReply, error) {
		if previous.OK == 1 {
			return previous, nil
		}
		var e error
		previous, e = d.holder.Decide(q)
		return previous, e
	})
	requireOK(t, err)
	_, err = old.Current()
	requireOK(t, err)
	_, err = old.Current()
	requireError(t, err, ErrWriterPin)
	v = GuardPoint{1, [32]byte{1}}
	requireOK(t, d.reg.Advance(zero, v))
	d.restart(t)
	requireError(t, d.reg.Advance(zero, v), ErrWriterPin)
	for _, q := range []GuardPoint{v, {}, {3, [32]byte{2}}, {2, v.Digest}, {Index: 2}} {
		requireError(t, d.reg.Advance(v, q), ErrWriterPin)
	}
	if rolePoint(t, d.reg, 1) != v {
		t.Fatal("bad advance")
	}
	requireOK(t, d.holder.Close())
	for _, field := range []string{"nonce", "role", "client", "holder", "marker"} {
		p := d.pin
		switch field {
		case "nonce":
			p.Nonce[0] ^= 1
		case "role":
			p.Role[0] ^= 1
		case "client":
			p.Client[0] ^= 1
		case "holder":
			p.Holder[0] ^= 1
		case "marker":
			p.First[0] ^= 1
		}
		if _, e = OpenDecisionHolder(d.dir, p, d.signer); e == nil {
			t.Fatal("substituted pin", field)
		}
	}
	d.restart(t)
	if rolePoint(t, d.reg, 1) != v {
		t.Fatal("changed by failed open")
	}
}

func TestDecisionHolderContention(t *testing.T) {
	d := newDecisionFixture(t)
	var prior GuardPoint
	for round := 1; round <= 3; round++ {
		type outcome struct {
			v   GuardPoint
			err error
		}
		start := make(chan struct{})
		results := make(chan outcome, 8)
		var wg sync.WaitGroup
		for i := 0; i < cap(results); i++ {
			next := GuardPoint{uint64(round), [32]byte{byte(round)}}
			if round != 1 {
				next.Digest[1] = byte(i)
			}
			wg.Add(1)
			go func(v GuardPoint) {
				defer wg.Done()
				<-start
				results <- outcome{v, d.reg.Advance(prior, v)}
			}(next)
		}
		close(start)
		wg.Wait()
		close(results)
		d.restart(t)
		got := rolePoint(t, d.reg, uint64(round))
		winners := 0
		for out := range results {
			if out.err != nil {
				requireError(t, out.err, ErrWriterPin)
				continue
			}
			if out.v != got {
				t.Fatal("winner lost on restart")
			}
			winners++
		}
		if winners != 1 {
			t.Fatal("wrong number of durable decisions", winners)
		}
		requireError(t, d.reg.Advance(prior, got), ErrWriterPin)
		prior = got
	}
}

func TestDecisionWriteFailures(t *testing.T) {
	for _, file := range []string{"history", "receipt"} {
		for _, operation := range []string{"write", "partial", "sync"} {
			t.Run(file+"/"+operation, func(t *testing.T) {
				d := newDecisionFixture(t)
				j := d.holder.data
				if file == "receipt" {
					j = d.holder.receipt
				}
				f := &faultFile{journalFile: j.file, err: io.ErrClosedPipe}
				switch operation {
				case "write":
					f.failWrite = 1
				case "partial":
					f.failWrite = 1
					f.partial = 51
				case "sync":
					f.failSync = 1
				}
				j.file = f
				next := GuardPoint{1, [32]byte{9}}
				requireError(t, d.reg.Advance(GuardPoint{}, next), io.ErrClosedPipe)
				_, e := d.reg.Current()
				requireError(t, e, ErrReconcile)
				requireOK(t, d.holder.Close())
				h, e := OpenDecisionHolder(d.dir, d.pin, d.signer)
				if operation == "partial" {
					requireError(t, e, ErrReconcile)
					if h != nil {
						t.Fatal("partial record opened")
					}
					return
				}
				requireOK(t, e)
				d.holder = h
				want := next
				if file == "history" && operation == "write" {
					want = GuardPoint{}
				}
				for i := 0; i < 2; i++ {
					got, e := d.reg.Current()
					requireOK(t, e)
					if got != want {
						t.Fatal("wrong recovery", got, want)
					}
					d.restart(t)
				}
			})
		}
	}
}

func TestDecisionHolderRestore(t *testing.T) {
	d := newDecisionFixture(t)
	var snapshots [4][2][]byte
	var points [4]GuardPoint
	files := [...]string{"decisions.log", "decisions.tip"}
	for i := range snapshots {
		if i != 0 {
			points[i] = GuardPoint{uint64(i), [32]byte{byte(i)}}
			requireOK(t, d.reg.Advance(points[i-1], points[i]))
		}
		requireOK(t, d.holder.Close())
		for j, file := range files {
			raw, e := os.ReadFile(filepath.Join(d.dir, file))
			requireOK(t, e)
			snapshots[i][j] = raw
		}
		d.restart(t)
	}
	for _, mode := range []string{"no-history", "no-receipt", "old-log", "old-tip", "short", "extra", "middle", "same-index", "one-behind", "both-old"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			data := [2][]byte{bytes.Clone(snapshots[3][0]), bytes.Clone(snapshots[3][1])}
			switch mode {
			case "no-history":
				data[0] = nil
			case "no-receipt":
				data[1] = nil
			case "old-log":
				data[0] = snapshots[2][0]
			case "old-tip":
				data[1] = snapshots[1][1]
			case "short":
				data[0] = data[0][:len(data[0])-1]
			case "extra":
				data[1] = append(data[1], 0)
			case "middle":
				data[0][guardEntry+42] ^= 1
			case "same-index":
				data[1][52] ^= 1
			case "one-behind":
				data[1] = snapshots[2][1]
			case "both-old":
				data = snapshots[1]
			}
			for j, f := range files {
				if data[j] != nil {
					requireOK(t, os.WriteFile(filepath.Join(dir, f), data[j], 0600))
				}
			}
			h, e := OpenDecisionHolder(dir, d.pin, d.signer)
			if mode == "both-old" || mode == "one-behind" {
				requireOK(t, e)
				reg, e := d.pin.Register(d.roles, d.key, d.client, h.Decide)
				requireOK(t, e)
				got, e := reg.Current()
				requireOK(t, e)
				requireOK(t, h.Close())
				want := points[3]
				if mode == "both-old" {
					// This control has reverted the independent evidence itself.
					// Check the stale result only. It must never invoke a writer.
					want = points[1]
				} else {
					data[1] = snapshots[3][1]
				}
				if got != want {
					t.Fatal("unexpected surviving point")
				}
			} else if !errors.Is(e, ErrWriterPin) || h != nil {
				t.Fatal("unverifiable holder opened", e)
			}
			for j, f := range files {
				got, e := os.ReadFile(filepath.Join(dir, f))
				if data[j] == nil {
					if !errors.Is(e, os.ErrNotExist) {
						t.Fatal("recreated missing file")
					}
				} else if e != nil || !bytes.Equal(got, data[j]) {
					t.Fatal("changed independent record", e)
				}
			}
		})
	}
}

func TestDecisionWriterRecovery(t *testing.T) {
	d := newDecisionFixture(t)
	r := d.reg
	x := rollingPair(t, r, RoleHistory{Intervals: 1})
	first := x.grant
	requireOK(t, d.holder.Close())
	calls := 0
	requireError(t, captureCopy(x, x.change(t), &calls), ErrWriterPin)
	if x.grants != 0 || calls != 0 {
		t.Fatal("writer ran while holder unavailable")
	}
	d.restart(t)
	x.flip(t)
	prior := rolePoint(t, r, 3)
	requireOK(t, x.control.Close())
	saved := d.holder
	wrapper, err := d.pin.Register(d.roles, d.key, d.client, func(q DecisionRequest) (DecisionReply, error) {
		a, err := saved.Decide(q)
		if err == nil && q.Write == 1 && a.OK == 1 {
			return DecisionReply{}, io.ErrUnexpectedEOF
		}
		return a, err
	})
	requireOK(t, err)
	requireError(t, x.history.Roll(x.config, wrapper, x.grant, x.sites, prior), io.ErrUnexpectedEOF)
	d.restart(t)
	requireOK(t, x.history.Resume(x.config, *r, x.grant, x.sites, prior))
	x.reopen(t)
	requireError(t, x.control.Check(first, x.sites), ErrWriterPin)
	x.write(t)
	d.restart(t)
	x.reopen(t)
	requireOK(t, x.control.Check(x.grant, x.sites))
	rolePoint(t, r, 6)
	if x.grants != 1 {
		t.Fatal("writer repeated")
	}
}

func TestDecisionHolderRoom(t *testing.T) {
	d := newDecisionFixture(t)
	r := d.reg
	if r.limit != decisionEntries-1 {
		t.Fatal("lost decision bound")
	}
	r.limit = 2
	x := rollingPair(t, r, RoleHistory{Intervals: 1})
	g := x.grant
	_, err := x.control.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
	requireError(t, err, ErrBudget)
	calls := 0
	requireError(t, captureCopy(x, x.change(t), &calls), ErrBudget)
	if x.grants != 0 || calls != 0 {
		t.Fatal("single free slot admitted a writer")
	}
	d.restart(t)
	x.reopen(t)
	requireOK(t, x.control.Check(g, x.sites))
	rolePoint(t, r, 1)
}

// Inject a read error only after the selected file has actually been
// written and synced. The stored data remain intact. A successful
// restart must find exactly the spent reservation and no writer call.
type decisionReadback struct {
	journalFile
	armed, failed bool
}

func (f *decisionReadback) Sync() error {
	err := f.journalFile.Sync()
	f.armed = err == nil
	return err
}
func (f *decisionReadback) ReadAt(b []byte, off int64) (int, error) {
	if f.armed {
		f.failed = true
		return 0, io.ErrUnexpectedEOF
	}
	return f.journalFile.ReadAt(b, off)
}

func TestDecisionReadback(t *testing.T) {
	for _, name := range []string{"history", "receipt"} {
		t.Run(name, func(t *testing.T) {
			d := newDecisionFixture(t)
			x := copyPair(t, d.reg)
			before := rolePoint(t, d.reg, 1)
			var attempted GuardPoint
			x.control.roles.advance = func(old, next GuardPoint) error {
				if old != before || attempted != (GuardPoint{}) {
					t.Fatal("repeated decision")
				}
				attempted = next
				return d.reg.Advance(old, next)
			}
			j := d.holder.data
			if name == "receipt" {
				j = d.holder.receipt
			}
			broken := &decisionReadback{journalFile: j.file}
			j.file = broken
			w, calls := x.change(t), 0
			err := captureCopy(x, w, &calls)
			requireError(t, err, io.ErrUnexpectedEOF)
			requireError(t, err, ErrReconcile)
			_, err = d.reg.Current()
			requireError(t, err, ErrWriterPin)
			if !broken.failed || attempted.Index != 2 || calls != 0 || x.grants != 0 {
				t.Fatal("unexpected reservation result")
			}
			for i := 0; i < 2; i++ {
				d.restart(t)
				x.reopen(t)
				if rolePoint(t, d.reg, 2) != attempted {
					t.Fatal("lost the exact reservation")
				}
				requireError(t, captureCopy(x, w, &calls), ErrWriterPin)
				if calls != 0 || x.grants != 0 {
					t.Fatal("repeated a spent reservation")
				}
			}
		})
	}
}

// An entry can be correctly signed while being wrong for the history.
// A matching receipt cannot make a missing link or invalid point valid.
func TestDecisionSignedHistory(t *testing.T) {
	d := newDecisionFixture(t)
	at := GuardPoint{1, [32]byte{8}}
	requireOK(t, d.reg.Advance(GuardPoint{}, at))
	prior := GuardPoint{2, sha256.Sum256(d.holder.image.active[guardEntry:])}
	prefix := bytes.Clone(d.holder.image.active)
	requireOK(t, d.holder.Close())
	for _, mode := range []string{"index", "parent", "repeated", "zero", "other-receipt"} {
		t.Run(mode, func(t *testing.T) {
			origin, state := prior, [32]byte{9}
			switch mode {
			case "index":
				origin.Index++
			case "parent":
				origin.Digest[7] ^= 1
			case "repeated":
				state = at.Digest
			case "zero":
				state = [32]byte{}
			}
			raw := signedGuardEntry(d.signer, origin, state)
			tip := raw
			if mode == "other-receipt" {
				tip = signedGuardEntry(d.signer, origin, [32]byte{10})
			}
			dir := t.TempDir()
			files := map[string][]byte{"decisions.log": append(bytes.Clone(prefix), raw[:]...), "decisions.tip": tip[:]}
			for name, b := range files {
				requireOK(t, os.WriteFile(filepath.Join(dir, name), b, 0600))
			}
			h, err := OpenDecisionHolder(dir, d.pin, d.signer)
			requireError(t, err, ErrReconcile)
			if h != nil {
				t.Fatal("opened inconsistent signed history")
			}
			for name, b := range files {
				got, err := os.ReadFile(filepath.Join(dir, name))
				requireOK(t, err)
				if !bytes.Equal(got, b) {
					t.Fatal("changed inconsistent evidence")
				}
			}
		})
	}
}
