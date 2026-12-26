//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
	lab "serverinventory/tests/volumelab"
)

func jointArtifact(t *testing.T, root, name string, limit int64) []byte {
	t.Helper()
	volumeLedgerDir(t, root, false)
	path := filepath.Join(root, name)
	info, err := os.Lstat(path)
	trialOK(t, err)
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
		t.Fatal("wrong staged input")
	}
	b, err := os.ReadFile(path)
	trialOK(t, err)
	if int64(len(b)) != info.Size() {
		t.Fatal("staged input changed")
	}
	return b
}

func jointReference(t *testing.T, epoch string, receiver bool) (string, lab.JointProof) {
	t.Helper()
	role := "SIMM909-SRC"
	if receiver {
		role = "SIMM909-DST"
	}
	trialOK(t, lab.CheckGuest(role))
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_VOLUME_TRIAL") != epoch ||
		!regexp.MustCompile("^[0-9a-f]{32}$").MatchString(epoch) || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" {
		t.Fatal("unexpected joint reference scope")
	}
	root := filepath.Join(os.TempDir(), "simm909-"+epoch+"-joint")
	if receiver {
		root += "-seed"
	}
	proof, err := lab.DecodeJointProof(epoch, jointArtifact(t, root, "joint.proof", lab.JointProofLimit))
	trialOK(t, err)
	if receiver {
		trialOK(t, proof.CheckStage(root))
	}
	return root, proof
}

// Each leg uses a new connection and new pairing material. No final
// database, journal record or target path is provided out of band.
func TestVolumePairLedgerTransport(t *testing.T) {
	leg := 0
	switch *labStage {
	case "joint-debit":
	case "joint-credit":
		leg = 1
	default:
		t.Skip("requires the joint transport supervisor")
	}
	receiver := *labRole == "target"
	root, proof := jointReference(t, *labEpoch, receiver)
	name := [2]string{"debit", "credit"}[leg]
	s := proof.Members[leg]
	src, dst, code := labGuestSettings(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	if !receiver {
		defer measureJointTransfer(t, filepath.Join(root, name))()
		trialOK(t, proof.CheckInputs(root, leg))
		client, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
		trialOK(t, err)
		defer countSoakTraffic(t, client)()
		start := time.Now()
		deliverVolumeTrial(t, ctx, filepath.Join(root, name), s.Tip, client, true)
		trialOK(t, proof.CheckInputs(root, leg+1))
		if leg == 0 && proof.CheckInputs(root, 2) == nil {
			t.Fatal("joint delivery was only half confirmed")
		}
		t.Logf("joint source %s confirmed at %d in %s", name, s.Tip.Cursor, time.Since(start))
		return
	}
	output := trialDir(t, leg == 0)
	dir := filepath.Join(output, name+"-target")
	trialOK(t, os.Mkdir(dir, 0700))
	defer measureJointTransfer(t, dir)()
	seed := jointArtifact(t, root, name+".gz", 32<<20)
	receiveVolumeTrial(t, ctx, dir, s.Tip, seed, src, dst, code, true)
	info, err := os.Lstat(filepath.Join(dir, "target.crq"))
	trialOK(t, err)
	if !info.Mode().IsRegular() || info.Size() <= int64(s.Tip.Stream.Seed.Bytes) {
		t.Fatal("unexpected receiver journal")
	}
	t.Logf("joint target %s compressed seed=%d journal length=%d", name, len(seed), info.Size())
	finish := jointReceiverStep(t, "pair")
	err = proof.CheckReceipts(output)
	finish()
	if leg == 0 {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected credit data")
		}
		t.Log("joint receiver withheld incomplete transfer")
	} else {
		trialOK(t, err)
		t.Log("joint receiver awaiting independent replay")
	}
}

// Reopen the two reconstructed files as databases, separately from the
// journal parser. Neither the filter nor a mounted target volume is used.
func TestVolumePairLedgerReceipt(t *testing.T) {
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	if epoch == "" {
		t.Skip("requires the private receiver replay")
	}
	if *labRole != "" || *labStage != "" || *labEpoch != "" {
		t.Fatal("unexpected live role")
	}
	staged, proof := jointReference(t, epoch, true)
	root := filepath.Join(os.TempDir(), "simm909-"+epoch+"-target")
	trialOK(t, proof.CheckReceipts(root))
	dir := filepath.Join(root, "verified")
	if !bytes.Equal(jointArtifact(t, dir, "joint.proof", lab.JointProofLimit), jointArtifact(t, staged, "joint.proof", lab.JointProofLimit)) {
		t.Fatal("receiver has a different transfer witness")
	}
	seed, final := snapshotJoint(dir, "seed"), snapshotJoint(dir, "final")
	if seed.require(t, epoch, lab.JointSeed) != jointWitness(proof.Initial) ||
		final.require(t, epoch, lab.JointFinal) != (jointWitness{proof.Members[0].File, proof.Members[1].File}) {
		t.Fatal("receiver data differs from the paired snapshots")
	}
	for _, bad := range []jointFiles{{seed[0], final[1]}, {final[0], seed[1]}, {final[1], final[0]}} {
		if _, err := bad.check(epoch, lab.JointFinal); !errors.Is(err, errJointMismatch) {
			t.Fatal("unexpected mixed pair result")
		}
	}
	trialOK(t, proof.CheckReceipts(root))
	t.Log("joint receiver verified both balances, commit histories and SQLite integrity")
}

// A cut is diagnostic only. Recover independent copies in both orders.
// Even after one side rolls back successfully, no pair may be accepted
// while the other side still contains an uncommitted transfer.
func TestVolumePairLedgerRecovery(t *testing.T) {
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	if epoch == "" {
		t.Skip("requires both interrupted prefixes")
	}
	if *labRole != "" || *labStage != "" || *labEpoch != "" {
		t.Fatal("unexpected network role")
	}
	receiver := os.Getenv("SIMM_VOLUME_LAB") == "SIMM909-DST"
	root, proof := jointReference(t, epoch, receiver)
	if receiver {
		root = filepath.Join(os.TempDir(), "simm909-"+epoch+"-target")
		trialOK(t, proof.CheckReceipts(root))
	}
	withRecoveredJoint(t, epoch, root, proof, func(copies jointFiles, dir string) {
		copies.transfer(t, copies.open(t), epoch, dir, lab.JointLastCommit+1, lab.JointFinal)
		if copies.require(t, epoch, lab.JointFinal) != (jointWitness{proof.Members[0].File, proof.Members[1].File}) {
			if receiver {
				for leg, path := range snapshotJoint(filepath.Join(root, "verified"), "final") {
					expected, err := readLedger(path)
					trialOK(t, err)
					actual, err := readLedger(copies[leg])
					trialOK(t, err)
					var offsets []int
					count := 0
					for i := range expected {
						if expected[i] != actual[i] {
							count++
							if len(offsets) < 12 {
								offsets = append(offsets, i)
							}
						}
					}
					t.Logf("resumed member %d differs at %d bytes, first offsets %v", leg, count, offsets)
				}
			}
			t.Fatal("resumed pair diverged from the final snapshot")
		}
	})
	if receiver {
		trialOK(t, proof.CheckReceipts(root))
	}
	t.Log("both rollback orders recovered commit 16 and reproduced the final database pair at 24")
}

func withRecoveredJoint(t *testing.T, epoch, root string, proof lab.JointProof, verify func(jointFiles, string)) {
	t.Helper()
	var dirty, journals [2][]byte
	var committed jointWitness
	for i, s := range proof.Members {
		if s.Crash == nil {
			t.Fatal("expected both diagnostic prefixes")
		}
		dir := filepath.Join(root, [2]string{"cut-debit", "cut-credit"}[i])
		dirty[i] = jointArtifact(t, dir, "hot.db", ledgerBytes)
		journals[i] = jointArtifact(t, dir, "hot.db-journal", 128<<10)
		if !s.Crash.Matches(dirty[i], journals[i]) {
			t.Fatal("wrong interrupted inputs")
		}
		committed[i] = s.Crash.Committed
	}
	for _, first := range []int{0, 1} {
		dir := t.TempDir()
		var copies jointFiles
		for i, name := range [2]string{"debit.db", "credit.db"} {
			copies[i] = writeLedgerFile(t, dir, name, dirty[i])
			for _, n := range []int{lab.JointLastCommit, lab.JointLastCommit + 1} {
				if _, err := checkJointMember(copies[i], epoch, i, n); !errors.Is(err, errJointMismatch) {
					t.Fatalf("unexpected dirty database result at %d: %v", n, err)
				}
			}
			writeLedgerFile(t, dir, name+"-journal", journals[i])
		}
		recoverJointMember(t, copies[first], epoch, first, committed[first])
		if _, err := copies.check(epoch, lab.JointLastCommit); err == nil {
			t.Fatal("accepted mixed rollback")
		}
		other := 1 - first
		recoverJointMember(t, copies[other], epoch, other, committed[other])
		if copies.require(t, epoch, lab.JointLastCommit) != committed {
			t.Fatal("wrong recovered pair")
		}
		verify(copies, dir)
	}
	for i, s := range proof.Members {
		dir := filepath.Join(root, [2]string{"cut-debit", "cut-credit"}[i])
		if !s.Crash.Matches(jointArtifact(t, dir, "hot.db", ledgerBytes), jointArtifact(t, dir, "hot.db-journal", 128<<10)) {
			t.Fatal("diagnostic evidence changed")
		}
	}
}

// A separate epoch carries both partition baselines and the application
// witness before either paused change stream may resume. Only the four
// lengths and digests and the original trial ID come from the supervisor.
func TestVolumePairSeedTransfer(t *testing.T) {
	if *labStage != "joint-seeds" {
		t.Skip("requires a separate baseline transfer")
	}
	dstRole := *labRole == "target"
	name := "SIMM909-SRC"
	if dstRole {
		name = "SIMM909-DST"
	}
	trialOK(t, lab.CheckGuest(name))
	ref := os.Getenv("SIMM_JOINT_REFERENCE")
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_VOLUME_TRIAL") != *labEpoch ||
		os.Getenv("SIMM_LAB_RECOVERY") != "disposable" || os.Getenv("SIMM_REBUILD_PIN") != "" || os.Getenv("SIMM_JOINT_INPUTS") != "" {
		t.Fatal("wrong transfer context")
	}
	plan, err := lab.PlanJointTransfer(*labEpoch, ref)
	trialOK(t, err)
	for _, bad := range []string{ref[:len(ref)-1], ref + "00", *labEpoch + ref[32:], ref[:32] + "ffffffff" + ref[40:]} {
		if _, err = lab.PlanJointTransfer(*labEpoch, bad); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("accepted invalid baseline reference")
		}
	}
	src, dst, code := labGuestSettings(t)
	dir := trialDir(t, true)
	defer measureJointTransfer(t, dir)()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	id := plan.Stream()
	if dstRole {
		target, err := cr.CreateTarget(dir, id, lab.RebuildQueueBytes)
		trialOK(t, err)
		defer target.Close()
		_, err = target.InstallSeed(id, bytes.NewReader(plan.Seed()))
		trialOK(t, err)
		trialOK(t, target.SetPaused(id, 1, true))
		if _, err = plan.Extract(target); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("accepted an empty baseline journal")
		}
		history := receiveVolumeHistory(t, ctx, dir, target, id, plan.Count(), src, dst, code)
		tip, err := plan.Extract(history)
		trialOK(t, err)
		trialOK(t, history.Close())
		reopened, err := cr.OpenTarget(dir, id)
		trialOK(t, err)
		defer reopened.Close()
		trialOK(t, plan.ConfirmDestination(reopened))
		if _, err = plan.Extract(reopened); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("replaced a published baseline")
		}
		trialOK(t, plan.ConfirmDestination(reopened))
		t.Logf("joint receiver staged two verified seeds and proof at %d without an application receipt", tip.Cursor)
		return
	}
	q, err := cr.CreateBufferedSource(dir, id, 64<<10, lab.RebuildQueueBytes)
	trialOK(t, err)
	defer q.Close()
	trialOK(t, q.SetPaused(id, 1, true))
	tip, err := plan.Prepare(q)
	trialOK(t, err)
	trialOK(t, q.Close())
	client, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
	trialOK(t, err)
	defer countSoakTraffic(t, client)()
	start := time.Now()
	deliverVolumeTrial(t, ctx, dir, tip, client, true)
	reopened, err := cr.OpenBufferedSource(dir, id)
	trialOK(t, err)
	defer reopened.Close()
	trialOK(t, plan.ConfirmSource(reopened))
	t.Logf("joint source seeds confirmed at %d, package=%d in %s", tip.Cursor, id.Seed.Bytes, time.Since(start))
}
