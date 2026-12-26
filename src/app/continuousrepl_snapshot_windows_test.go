//go:build windows && amd64 && simm_repl_lab

package main

// Operator-assisted snapshot exercise. The tagged Go tests never create
// a shadow, select a real volume, bind a service or promote a replica.
// A separate local controller supplies frozen copies and the independent
// source witness. Only the fixed disposable ledger can be written.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

var ledgerSeedHash = flag.String("lab-seed", "", "SHA-256 of the frozen disposable ledger seed")

func ledgerGate(t *testing.T, ctx context.Context, dir, name string) {
	t.Helper()
	trialOK(t, trialGateFor(ctx, dir, name+".ready", name+".go", 5*time.Minute))
}

func writeLedgerFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	trialOK(t, err)
	_, err = f.Write(data)
	trialOK(t, errors.Join(err, f.Sync(), f.Close()))
	return path
}

// Wait while the operator creates a VSS shadow of the guest scratch
// volume, checks the writer results and copies live.db from that shadow.
// Neither a matching hash nor the marker alone proves a VSS operation.
func frozenLedger(t *testing.T, ctx context.Context, db trialLedger, dir, name string, n int) []byte {
	t.Helper()
	freezeLedger(t, db, dir)
	trialOK(t, db.check(*labEpoch, n))
	ledgerGate(t, ctx, dir, name)
	snapshot := checkLedgerFile(t, filepath.Join(dir, name+".db"), *labEpoch, n)
	current := checkLedgerFile(t, filepath.Join(dir, "live.db"), *labEpoch, n)
	if !bytes.Equal(current, snapshot) {
		t.Fatal("shadow disagrees with frozen writer")
	}
	t.Logf("writer locked, competing writer refused, snapshot cursor=%d SHA-256=%x", n, sha256.Sum256(snapshot))
	return snapshot
}

func TestContinuousReplicationLedgerSeedLab(t *testing.T) {
	if *labStage == "" {
		t.Skip("requires guest snapshot controller")
	}
	if *labStage != "ledger-seed" || *labRole != "source" || *labPin != "" || *ledgerSeedHash != "" {
		t.Fatal("expected new source ledger seed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	dir := trialDir(t, true)
	db := newTrialLedger(t, dir, *labEpoch)
	frozenLedger(t, ctx, db, dir, "seed", ledgerSeed)
	trialOK(t, db.exec("ROLLBACK"))
}

func TestContinuousReplicationLedgerLab(t *testing.T) {
	if *labStage == "" {
		t.Skip("requires paired guest ledger trial")
	}
	digest, err := hex.DecodeString(*ledgerSeedHash)
	if *labStage != "ledger" || err != nil || len(digest) != sha256.Size {
		t.Fatal("expected ledger stage and independent seed digest")
	}
	src, dst, code := labGuestSettings(t)
	dir := trialDir(t, *labRole == "target")
	id := cr.Stream{Job: "guest-ledger", Volume: "fixture", Epoch: *labEpoch, Seed: cr.Seed{Cursor: ledgerSeed, Bytes: ledgerBytes}}
	copy(id.Seed.Digest[:], digest)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if *labRole == "source" {
		c, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
		trialOK(t, err)
		defer c.client.CloseIdleConnections()
		runLedgerWriter(t, ctx, dir, id, c)
		return
	}
	ln, identity := labListen(t, dst, code)
	target, err := cr.CreateTarget(dir, id, 1<<20)
	trialOK(t, err)
	defer target.Close()
	after := func(p cr.Progress, _ []byte) (bool, error) {
		return p.Paused && p.PauseGeneration == 1 && p.AppliedCursor == ledgerFinal, nil
	}
	trialOK(t, serveTrial(ctx, ln, src, identity, &streamTestHandler{id: id, target: target}, after))
	trialOK(t, target.Close())
	ledgerGate(t, ctx, dir, "proof")
	raw, err := os.ReadFile(filepath.Join(dir, "witness.json"))
	trialOK(t, err)
	var witness cr.FrozenFixture
	trialOK(t, json.Unmarshal(raw, &witness))
	if witness.Tip.Stream != id || witness.Tip.Cursor != ledgerFinal || witness.PauseGeneration != 1 {
		t.Fatal("unexpected source witness")
	}
	target, err = cr.OpenTarget(dir, id)
	trialOK(t, err)
	defer target.Close()
	trialOK(t, target.InspectFrozen(witness, func(image []byte) error {
		path := writeLedgerFile(t, dir, "recovered.db", image)
		checkLedgerFile(t, path, id.Epoch, ledgerFinal)
		return nil
	}))
	ledgerGate(t, ctx, dir, "rehearse")
	rehearseLedger(t, dir, id.Epoch, witness.ImageDigest)
	trialOK(t, target.InspectFrozen(witness, func(image []byte) error {
		got := checkLedgerFile(t, filepath.Join(dir, "recovered.db"), id.Epoch, ledgerFinal)
		if !bytes.Equal(got, image) {
			return cr.ErrReconcile
		}
		return nil
	}))
	t.Logf("target cursor=%d SHA-256=%x recovery and rollback verified", ledgerFinal, witness.ImageDigest)
}

func runLedgerWriter(t *testing.T, ctx context.Context, dir string, id cr.Stream, c *replTargetClient) {
	seed := checkLedgerFile(t, filepath.Join(dir, "seed.db"), id.Epoch, ledgerSeed)
	path := filepath.Join(dir, "live.db")
	db, err := openTrialLedger(path, 2)
	trialOK(t, err)
	defer db.close()
	trialOK(t, db.exec("PRAGMA synchronous=FULL"))
	freezeLedger(t, db, dir)
	if sha256.Sum256(seed) != id.Seed.Digest || !bytes.Equal(checkLedgerFile(t, path, id.Epoch, ledgerSeed), seed) {
		t.Fatal("writer advanced or seed changed before capture")
	}
	q, err := cr.CreateBufferedSource(dir, id, 128<<10, 128<<10)
	trialOK(t, err)
	defer q.Close()
	raw, err := trialPost(ctx, c, streamTestRequest{Stream: id, Action: "seed", Image: seed})
	trialOK(t, err)
	proof, err := id.VerifySeedReply(raw)
	trialOK(t, err)
	trialOK(t, q.ConfirmSeed(proof))
	trialOK(t, db.exec("ROLLBACK"))
	tip := id.Boundary()
	for n := ledgerSeed + 1; n <= ledgerFinal; n++ {
		// One whole fixed-size post-commit image per admitted transaction.
		// This cooperative fixture makes no general write-capture claim.
		next, err := q.Capture(tip, 4+ledgerBytes, func() ([]byte, error) {
			if err := db.transfer(n); err != nil {
				return nil, err
			}
			data, err := readLedger(path)
			return append(make([]byte, 4), data...), err
		})
		trialOK(t, err)
		tip = next
		if n%8 == 0 {
			stats, err := q.DrainPaced(ctx, trialRate, func(ctx context.Context, r cr.Record) ([]byte, error) {
				return trialPost(ctx, c, streamTestRequest{Stream: id, Action: "deliver", Record: r})
			})
			trialOK(t, err)
			if stats.ConfirmedRecords != 8 || stats.FinalBacklog != 0 {
				t.Fatal("incomplete ledger batch", stats)
			}
		}
	}
	image := frozenLedger(t, ctx, db, dir, "final", ledgerFinal)
	if tip.Cursor != ledgerFinal {
		t.Fatal("producer ordinal mismatch")
	}
	trialOK(t, q.SetPaused(id, 1, true))
	_, err = trialPost(ctx, c, streamTestRequest{Stream: id, Action: "pause", Generation: 1})
	trialOK(t, err)
	trialOK(t, q.Close())
	q, err = cr.OpenBufferedSource(dir, id)
	trialOK(t, err)
	defer q.Close()
	trialOK(t, q.CheckFrozenSource(tip, 1))
	witness := cr.FrozenFixture{Tip: tip, PauseGeneration: 1, ImageDigest: sha256.Sum256(image)}
	data, err := json.Marshal(witness)
	trialOK(t, err)
	writeLedgerFile(t, dir, "witness.json", data)
	ledgerGate(t, ctx, dir, "release")
	trialOK(t, q.CheckFrozenSource(tip, 1))
	if !bytes.Equal(checkLedgerFile(t, path, id.Epoch, ledgerFinal), image) {
		t.Fatal("writer changed during rehearsal")
	}
	trialOK(t, db.exec("ROLLBACK"))
	trialOK(t, db.exec("BEGIN IMMEDIATE; UPDATE accounts SET balance=balance-1 WHERE id=1; ROLLBACK;"))
	trialOK(t, db.check(id.Epoch, ledgerFinal))
	t.Logf("source cursor=%d SHA-256=%x released after rehearsal", tip.Cursor, witness.ImageDigest)
}

// Mutate only a third copy. Prove the write survived a reopen, then
// restore this disposable copy from the unchanged validated image.
func rehearseLedger(t *testing.T, dir, epoch string, digest [sha256.Size]byte) {
	t.Helper()
	base := checkLedgerFile(t, filepath.Join(dir, "recovered.db"), epoch, ledgerFinal)
	if sha256.Sum256(base) != digest {
		t.Fatal("candidate changed before rehearsal")
	}
	copyPath := writeLedgerFile(t, dir, "rehearsal.db", base)
	db, err := openTrialLedger(copyPath, 2)
	trialOK(t, err)
	err = db.transfer(ledgerFinal + 1)
	trialOK(t, errors.Join(err, db.close()))
	changed := checkLedgerFile(t, copyPath, epoch, ledgerFinal+1)
	if bytes.Equal(base, changed) {
		t.Fatal("rehearsal did not commit")
	}
	trialOK(t, os.Remove(copyPath))
	writeLedgerFile(t, dir, "rehearsal.db", base)
	if !bytes.Equal(checkLedgerFile(t, copyPath, epoch, ledgerFinal), base) {
		t.Fatal("rehearsal rollback differs")
	}
	t.Logf("rehearsal cursor=%d SHA-256=%x rolled back to %d", ledgerFinal+1, sha256.Sum256(changed), ledgerFinal)
}
