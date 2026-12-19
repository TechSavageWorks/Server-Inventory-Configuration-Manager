package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"
)

const rollChild = "SIMM_TEST_ROLE_ROLL_EXIT"

func rollMatrix(t *testing.T) bool {
	t.Helper()
	switch os.Getenv("SIMM_ROLE_ROLL_TRIALS") {
	case "":
		return false
	case "all":
		return true
	default:
		t.Fatal("expected SIMM_ROLE_ROLL_TRIALS unset or all")
		return false
	}
}

type rollExit struct {
	Image         registeredExitInput
	Prior, Marker GuardPoint
	Port          uint16
	Server        ed25519.PublicKey
	Client        ed25519.PrivateKey
	Cut           string
}

// The final signature starts only after the child and its directory have
// synced and its exact contents have been checked.
type stopBeforeSeal struct {
	journalFile
	offset int64
}

func (f stopBeforeSeal) WriteAt(b []byte, off int64) (int, error) {
	if off == f.offset {
		os.Exit(42)
	}
	return f.journalFile.WriteAt(b, off)
}

func rollWorker(t *testing.T) {
	var v rollExit
	requireOK(t, json.NewDecoder(os.Stdin).Decode(&v))
	p := pointPeer{
		url: fmt.Sprintf("http://127.0.0.1:%d/", v.Port),
		key: v.Client, pub: v.Server,
		client: &http.Client{Transport: &http.Transport{}, Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	p.boot.Keeper.First = v.Marker
	cfg, c := v.Image.open(t)
	key := v.Image.RoleKey
	r := RoleRegister{LogDir: v.Image.RoleDir, Signer: key, Pinned: key.Public().(ed25519.PublicKey), Current: p.current}
	r.Advance = func(old, next GuardPoint) error {
		if v.Cut == "before" {
			os.Exit(42)
		}
		if err := p.advance(old, next); err != nil {
			return err
		}
		if v.Cut == "decided" {
			os.Exit(42)
		}
		return nil
	}
	seal := func(dir string, n uint64, g *GuardLog) (GuardCursor, error) {
		f := g.store.file.(guardPrefix)
		switch v.Cut {
		case "prepared":
			f.journalFile = &crashAfterSync{f.journalFile, 1}
		case "child":
			f.journalFile = stopBeforeSeal{f.journalFile, int64(g.point.Index)*guardEntry + ed25519.SignatureSize}
		case "sealed":
			f.journalFile = &crashAfterSync{f.journalFile, 2}
		}
		g.store.file = f
		return sealGuard(dir, n, g)
	}
	h := RoleHistory{Intervals: 1}
	requireOK(t, h.continueRole(cfg, r, v.Image.Initial, c, v.Prior, false, seal))
	if v.Cut == "verified" {
		os.Exit(42)
	}
	t.Fatal("missed exit")
}

func TestRoleHistoryProcessExit(t *testing.T) {
	if os.Getenv(rollChild) == "1" {
		rollWorker(t)
		return
	}
	full := rollMatrix(t)
	for i := uint64(1); i <= 2; i++ {
		for _, cut := range []string{"before", "decided", "prepared", "child", "sealed", "verified"} {
			if !full && (i != 1 || cut != "child") {
				continue
			}
			t.Run(fmt.Sprintf("%d/%s", i, cut), func(t *testing.T) { rollRestart(t, i, cut) })
		}
	}
}

func rollRestart(t *testing.T, i uint64, cut string) {
	t.Helper()
	r := newRegister(t)
	k := newPointPeer(t, r)
	k.start(t, "", 0)
	h := RoleHistory{Intervals: 1}
	x := rollingPair(t, r, h)
	x.flip(t)
	if i == 2 {
		requireOK(t, x.control.Close())
		requireOK(t, h.Roll(x.config, *r, x.grant, x.sites, rolePoint(t, r, 3)))
		x.reopen(t)
		x.flip(t)
	}
	g := x.grant
	prior := rolePoint(t, r, i*3)
	in := closeRoleImage(t, x)
	v := rollExit{Image: registeredExitInput{roleExitInput: in, RoleDir: r.LogDir, RoleKey: r.Signer}, Prior: prior, Marker: k.boot.Keeper.First,
		Server: k.pub, Client: k.key, Cut: cut}
	_, err := fmt.Sscanf(k.url, "http://127.0.0.1:%d/", &v.Port)
	requireOK(t, err)
	exe, err := os.Executable()
	requireOK(t, err)
	raw, err := json.Marshal(v)
	requireOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestRoleHistoryProcessExit$")
	cmd.Env = append(os.Environ(), rollChild+"=1")
	cmd.Dir = t.TempDir()
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 42 {
		t.Fatalf("exit %v %s", err, out)
	}
	k.stop(t, 0)
	k.start(t, "", 0)
	parent := guardContents(t, r.LogDir, i-1)
	prefix := roleArchiveSize(i-1, 3) - guardSealSize
	want := int64(0)
	child := false
	switch cut {
	case "prepared":
		want = ed25519.SignatureSize
	case "child":
		want, child = ed25519.SignatureSize, true
	case "sealed", "verified":
		want, child = guardSealSize, true
	}
	if int64(len(parent))-prefix != want {
		t.Fatal("wrong seal length")
	}
	if child {
		if len(guardContents(t, r.LogDir, i)) != 2*guardEntry {
			t.Fatal("wrong seed")
		}
	} else {
		requireOK(t, guardAbsent(guardPath(r.LogDir, i)))
	}
	cfg, c := in.open(t)
	a, err := h.Open(cfg, *r)
	if cut == "before" || want == guardSealSize {
		requireOK(t, err)
		requireOK(t, a.Check(g, c))
		requireOK(t, a.Close())
	} else if a != nil || err == nil {
		t.Fatal("accepted unfinished bridge")
	}
	if cut == "before" {
		if prior != rolePoint(t, r, prior.Index) {
			t.Fatal("unexpected decision")
		}
		requireError(t, h.Resume(cfg, *r, g, c, prior), ErrWriterPin)
		requireOK(t, h.Roll(cfg, *r, g, c, prior))
	} else {
		requireError(t, h.Roll(cfg, *r, g, c, prior), ErrWriterPin)
	}
	exact := rolePoint(t, r, prior.Index+1)
	requireOK(t, h.Resume(cfg, *r, g, c, prior))
	requireOK(t, h.Verify(ctx, os.DirFS(r.LogDir), r.Pinned, exact))
	if rolePoint(t, r, exact.Index) != exact {
		t.Fatal("second decision")
	}
	owner, err := h.Open(cfg, *r)
	requireOK(t, err)
	keep(t, owner)
	fixture := &supervisedFixture{guardFixture: &guardFixture{writer: in.Writer}, cfg: cfg.Guard.config, owner: cfg.Guard, current: c[0]}
	restarted := &copyFixture{supervisedFixture: fixture, config: cfg, keys: in.Keys, register: r, history: &h, control: owner, grant: g, sites: c}
	restarted.write(t)
	requireError(t, restarted.control.Check(g, restarted.sites), ErrWriterPin)
	if restarted.grants != 1 || restarted.grant.Site != uint8(i%2) {
		t.Fatal("wrong writer")
	}
	t.Logf("segment=%d cut=%s seal=%d child=%t next=%d writer_calls=1", i, cut, want, child, exact.Index)
}

// Preserve incomplete evidence. These comparisons use controlled byte
// prefixes, separate from the process exits above.
func TestRoleHistoryPartial(t *testing.T) {
	parallelFileTrial(t)
	h := RoleHistory{Intervals: 1}
	r := newRegister(t)
	x := rollingPair(t, r, h)
	x.flip(t)
	prior := rolePoint(t, r, 3)
	seed, seal, child := guardSuccessor(1, x.control.roles.log)
	requireOK(t, x.control.Close())
	body := guardContents(t, r.LogDir, 0)
	exact := GuardPoint{4, child.Point.Digest}
	// An additional, valid but unacknowledged entry is not an empty tail.
	extra := signedGuardEntry(r.Signer, prior, [32]byte{8})
	suffix := *r
	suffix.LogDir = duplicateRoleFiles(t, r.LogDir)
	requireOK(t, os.WriteFile(guardPath(suffix.LogDir, 0), append(bytes.Clone(body), extra[:]...), 0600))
	requireError(t, h.Roll(x.config, suffix, x.grant, x.sites, prior), ErrReconcile)
	if rolePoint(t, r, 3) != prior {
		t.Fatal("consumed over hidden tail")
	}
	requireOK(t, r.Advance(prior, exact))
	for _, c := range [][2]int{{1, -1}, {63, -1}, {64, 0}, {64, 1}, {64, guardEntry}, {64, len(seed) - 1}, {65, len(seed)}, {127, len(seed)}, {128, -1}, {128, 0}, {128, len(seed) - 1}} {
		reg := *r
		reg.LogDir = t.TempDir()
		head := append(bytes.Clone(body), seal[:c[0]]...)
		requireOK(t, os.WriteFile(guardPath(reg.LogDir, 0), head, 0600))
		if c[1] >= 0 {
			requireOK(t, os.WriteFile(guardPath(reg.LogDir, 1), seed[:c[1]], 0600))
		}
		if err := h.Resume(x.config, reg, x.grant, x.sites, prior); err == nil {
			t.Fatal("repaired malformed handoff", c)
		}
		if !bytes.Equal(head, guardContents(t, reg.LogDir, 0)) {
			t.Fatal("rewrote parent", c)
		}
		if c[1] >= 0 {
			if !bytes.Equal(guardContents(t, reg.LogDir, 1), seed[:c[1]]) {
				t.Fatal("rewrote child", c)
			}
		} else {
			requireOK(t, guardAbsent(guardPath(reg.LogDir, 1)))
		}
	}
	if got, err := r.Current(); err != nil || got != exact {
		t.Fatal("moved authority")
	}
	requireOK(t, h.Resume(x.config, *r, x.grant, x.sites, prior))
	x.reopen(t)
	requireOK(t, x.control.Check(x.grant, x.sites))
}

// The old reader has room at this deliberately short test boundary.
// Compete against that writer as well as a second rolling owner. Only a
// successful external replacement can run a writer or prepare a seal.
func TestRoleHistoryContenders(t *testing.T) {
	full := rollMatrix(t)
	for _, mode := range []string{"roll", "roll-first", "write-first"} {
		if mode != "roll" && !full {
			continue
		}
		t.Run(mode, func(t *testing.T) { competeRoll(t, mode) })
	}
}

func competeRoll(t *testing.T, mode string) {
	h := RoleHistory{Intervals: 1}
	r := newRegister(t)
	k := newPointPeer(t, r)
	k.start(t, "", 0)
	x := rollingPair(t, r, h)
	x.flip(t)
	g := x.grant
	prior := rolePoint(t, r, 3)
	in := closeRoleImage(t, x)
	actors := [2]*copyFixture{restoreCompetitor(t, in, *r), restoreCompetitor(t, in, *r)}
	w := actors[1].change(t)
	var result [2]error
	var proposed [2]GuardPoint
	var calls int
	start := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	ready, done := make(chan int, 2), make(chan int, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i, v := range actors {
		i, v := i, v
		advance := func(old, next GuardPoint) error {
			if old != prior || next.Index != prior.Index+1 {
				return ErrSequence
			}
			proposed[i] = next
			ready <- i
			select {
			case <-start[i]:
				return r.Advance(old, next)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		write := i == 1 && mode != "roll"
		if write {
			v.control.roles.advance = advance
		} else {
			requireOK(t, v.control.Close())
			v.register.Advance = advance
		}
		go func() {
			defer func() { done <- i }()
			if write {
				result[i] = captureCopy(v, w, &calls)
				return
			}
			result[i] = h.Roll(v.config, *v.register, g, v.sites, prior)
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-ready:
		case <-done:
			cancel()
			<-done
			t.Fatal("early exit", result)
		case <-ctx.Done():
			<-done
			<-done
			t.Fatal(ctx.Err())
		}
	}
	winner := 0
	if mode == "write-first" {
		winner = 1
	}
	close(start[winner])
	if mode == "roll" {
		close(start[1-winner])
		<-done
	} else {
		<-done
		close(start[1-winner])
	}
	<-done
	if mode == "roll" && result[0] != nil {
		winner = 1
	}
	requireOK(t, result[winner])
	requireError(t, result[1-winner], ErrReconcile)
	requireError(t, result[1-winner], ErrWriterPin)
	if (proposed[0] == proposed[1]) != (mode == "roll") {
		t.Fatal("wrong competing points")
	}
	for _, v := range actors {
		requireOK(t, v.control.Close())
		v.register.Advance = r.Advance
	}
	k.stop(t, 0)
	k.start(t, "", 0)
	if rolePoint(t, r, 4) != proposed[winner] {
		t.Fatal("wrong winner")
	}
	requireOK(t, guardAbsent(guardPath(actors[1-winner].register.LogDir, 1)))
	if mode == "write-first" {
		if calls != 1 {
			t.Fatal("missing writer")
		}
		loser := actors[0]
		requireError(t, h.Resume(loser.config, *loser.register, g, loser.sites, prior), ErrWriterPin)
		v := actors[1]
		v.reopen(t)
		requireError(t, captureCopy(v, w, &calls), ErrWriterPin)
		child := childCopies(t, w)
		requireOK(t, v.control.Stage(ctx, g, child, w.signature))
		requireOK(t, v.control.Publish(g, child))
		next, err := v.control.Confirm(g, child)
		requireOK(t, err)
		requireOK(t, v.control.Check(next, child))
		if calls != 1 || v.grants != 1 {
			t.Fatal("repeated winner")
		}
	} else {
		loser := actors[1-winner]
		if mode == "roll" {
			// Both proposed identical continuations. The loser can complete
			// those bytes, but it cannot obtain another decision.
			requireOK(t, h.Resume(loser.config, *loser.register, g, loser.sites, prior))
			loser.history = &h
			loser.reopen(t)
			requireOK(t, loser.control.Check(g, loser.sites))
		} else {
			requireError(t, h.Resume(loser.config, *loser.register, g, loser.sites, prior), ErrWriterPin)
		}
		v := actors[winner]
		v.history = &h
		v.reopen(t)
		v.write(t)
		if mode == "roll" {
			requireError(t, captureCopy(loser, loser.change(t), &calls), ErrWriterPin)
		}
		if calls != 0 || v.grants != 1 || loser.grants != 0 {
			t.Fatal("duplicate grant")
		}
	}
	t.Logf("contest=%s winners=1 callbacks=1", mode)
}
