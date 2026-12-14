//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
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

const (
	returnFiles = 2 * (pairAdvance - lab.JointFinal)
	returnSize  = returnFiles * ledgerBytes
	returnLimit = 1 << 20
)

// This separate audit runs after both offline rehearsals have closed.
// Only the former receiver owns the actual new bytes. The former source
// has its independently replayed local files. No volume is a write target.
type jointReturnAudit struct {
	epoch     string
	orders    jointOrders
	writers   jointWriters
	anchor    [32]byte
	content   [32]byte
	reference []byte
	seed      []byte
	id        cr.Stream
}

func readReturnHex(t *testing.T, key string, n int) []byte {
	t.Helper()
	s := os.Getenv(key)
	value, err := hex.DecodeString(s)
	if err != nil || len(value) != n || hex.EncodeToString(value) != s || bytes.Equal(value, make([]byte, n)) {
		t.Fatal("missing return audit evidence")
	}
	return value
}

func newReturnAudit(t *testing.T, sending bool) jointReturnAudit {
	t.Helper()
	var a jointReturnAudit
	a.epoch = os.Getenv("SIMM_VOLUME_TRIAL")
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(*labEpoch) || *labEpoch == a.epoch ||
		os.Getenv("SIMM_JOINT_HANDOFF") != "" || os.Getenv("SIMM_SWITCH_OFF") != "" || os.Getenv("SIMM_JOINT_INPUTS") != "" {
		t.Fatal("return audit requires its own transfer and no active handoff")
	}
	// The sender here is SIMM909-DST. Retain the original guest checks.
	root, proof := jointReference(t, a.epoch, sending)
	copy(a.anchor[:], readReturnHex(t, "SIMM_SWITCH_SEAL", len(a.anchor)))
	copy(a.content[:], readReturnHex(t, "SIMM_RETURN_HASH", len(a.content)))
	copy(a.orders[:], readReturnHex(t, "SIMM_SWITCH_ORDERS", len(a.orders)))
	if !a.orders.valid() || sha256.Sum256(jointArtifact(t, root, "joint.proof", lab.JointProofLimit)) != a.anchor {
		t.Fatal("unexpected operations or original proof")
	}
	trialOK(t, proof.CheckHistory(jointArtifact(t, root, "commits.bin", lab.JointHistorySize)))
	base := filepath.Join(os.TempDir(), "simm909-"+a.epoch)
	dir := base + "-joint-handoff"
	final := pairReturn
	var original jointFiles
	if sending {
		final = pairAdvance
		trialOK(t, proof.CheckReceipts(base+"-target"))
		original = snapshotJoint(filepath.Join(base+"-target", "verified"), "final")
	} else {
		trialOK(t, proof.CheckInputs(root, 2))
		for i := range original {
			original[i] = filepath.Join(volumeMemberRoot(t, a.epoch, i == 1), "live.db")
		}
	}
	trialOK(t, loadLedgerDLL())
	if original.require(t, a.epoch, lab.JointFinal) != (jointWitness{proof.Members[0].File, proof.Members[1].File}) {
		t.Fatal("original not at stopped point")
	}
	for i, path := range original {
		b, err := readLedger(path)
		trialOK(t, err)
		if i == 0 {
			a.writers.source = jointWriterVersion(b)
		}
		if a.writers.source == 0 || jointWriterVersion(b) != a.writers.source {
			t.Fatal("unexpected original writer")
		}
	}
	peer := os.Getenv("SIMM_RETURN_WRITER")
	version, err := strconv.ParseUint(peer, 10, 32)
	trialOK(t, err)
	if version < 3000000 || version >= 4000000 || strconv.FormatUint(version, 10) != peer {
		t.Fatal("bad return writer")
	}
	a.writers.local = uint32(version)
	proc := ledgerDLL.NewProc("sqlite3_libversion_number")
	trialOK(t, proc.Find())
	this, _, _ := proc.Call()
	if sending && uint32(this) != a.writers.local || !sending && uint32(this) != a.writers.source {
		t.Fatal("local writer changed since handoff")
	}
	rows, _ := a.orders.read(t, dir, a.epoch, final)
	a.reference = jointArtifact(t, dir, "comparison.bin", returnFiles*sha256.Size)
	receipt := readReturnHex(t, "SIMM_SWITCH_RECEIPT", sha256.Size)
	a.orders.requireWitness(t, a.anchor, a.reference, hex.EncodeToString(receipt))
	if !sending && !bytes.Equal(rows[:len(a.reference)], a.reference) {
		t.Fatal("expected eight exact commits on the originating system")
	}
	header := []byte("SIMM909 archived database return v1\x00")
	header = append(header, a.anchor[:]...)
	header = append(header, receipt...)
	header = append(header, a.content[:]...)
	header = append(header, a.orders[:]...)
	header = append(header, peer...)
	a.seed = append(header, make([]byte, returnSize)...)
	seed, err := cr.MeasureSeed(0, bytes.NewReader(a.seed))
	trialOK(t, err)
	a.id = cr.Stream{Job: "SIMM909-offline-audit", Volume: "paired-private-files", Epoch: *labEpoch, Seed: seed}
	return a
}

// A valid complete image is required before opening a single file.
// Validate the actual sender bytes as well as the ordered comparison.
func (a jointReturnAudit) matches(data []byte) bool {
	if len(data) != returnSize || len(a.reference) != returnFiles*sha256.Size || sha256.Sum256(data) != a.content {
		return false
	}
	for i := 0; i < returnFiles; i++ {
		var want [32]byte
		copy(want[:], a.reference[i*sha256.Size:])
		if !jointContinuedCommit(data[i*ledgerBytes:(i+1)*ledgerBytes], a.writers.source, a.writers.local, want) {
			return false
		}
	}
	return true
}

func (a jointReturnAudit) sent(t *testing.T) []byte {
	t.Helper()
	root := filepath.Join(os.TempDir(), "simm909-"+a.epoch+"-joint-handoff")
	var data []byte
	for i := 0; i < returnFiles; i++ {
		b, err := readLedger(filepath.Join(root, fmt.Sprintf("copy-%02d-%d.db", lab.JointFinal+1+i/2, i%2)))
		trialOK(t, err)
		data = append(data, b...)
	}
	if !a.matches(data) {
		t.Fatal("unverified return files")
	}
	return data
}

func (a jointReturnAudit) trace(t *testing.T, data []byte, q *cr.BufferedSource) cr.Position {
	t.Helper()
	if !a.matches(data) {
		t.Fatal("incomplete return set")
	}
	pos := a.id.Boundary()
	for i := 0; i < returnFiles; i++ {
		payload := make([]byte, 4+ledgerBytes)
		binary.BigEndian.PutUint32(payload, uint32(len(a.seed)-returnSize+i*ledgerBytes))
		copy(payload[4:], data[i*ledgerBytes:(i+1)*ledgerBytes])
		after, err := pos.Advance(payload)
		trialOK(t, err)
		if q != nil {
			got, err := q.Capture(pos, len(payload), func() ([]byte, error) { return payload, nil })
			trialOK(t, err)
			if got != after {
				t.Fatal("archive record changed")
			}
		}
		pos = after
	}
	return pos
}

func (a jointReturnAudit) inspect(t *testing.T, target *cr.Target) {
	t.Helper()
	image, tip, err := target.FixtureImage()
	trialOK(t, err)
	offset := len(a.seed) - returnSize
	if len(image) != len(a.seed) || !bytes.Equal(image[:offset], a.seed[:offset]) || !a.matches(image[offset:]) {
		t.Fatal("wrong returned bytes or writer")
	}
	data := image[offset:]
	if tip != a.trace(t, data, nil) {
		t.Fatal("unexpected sequence or record boundary")
	}
	trialOK(t, target.CheckFrozenTarget(tip, 3))
	if a.matches(data[:len(data)-ledgerBytes]) {
		t.Fatal("accepted a missing last member")
	}
	for i := 0; i < returnFiles; i++ {
		// Replace one member with the other side or the same side of
		// the next pair. Recompute the outer hash. The independent
		// application evidence must still reject each substitution.
		for _, j := range []int{i ^ 1, (i + 2) % returnFiles} {
			altered := bytes.Clone(data)
			copy(altered[i*ledgerBytes:(i+1)*ledgerBytes], data[j*ledgerBytes:(j+1)*ledgerBytes])
			bad := a
			bad.content = sha256.Sum256(altered)
			if bad.matches(altered) {
				t.Fatal("accepted a substituted database")
			}
		}
	}
	for i := 0; i < returnFiles; i += 2 {
		var copies jointFiles
		dir := t.TempDir()
		for leg, name := range []string{"debit.db", "credit.db"} {
			at := (i + leg) * ledgerBytes
			copies[leg] = writeLedgerFile(t, dir, name, data[at:at+ledgerBytes])
		}
		w := a.orders.inspect(t, copies, a.epoch, lab.JointFinal+1+i/2)
		for leg, path := range copies {
			at := (i + leg) * ledgerBytes
			b, err := readLedger(path)
			trialOK(t, err)
			if !bytes.Equal(b, data[at:at+ledgerBytes]) || w[leg] != sha256.Sum256(b) {
				t.Fatal("SQL inspection changed an archived member")
			}
		}
	}
	trialOK(t, target.CheckFrozenTarget(tip, 3))
	t.Log("return receiver verified 16 exact files and eight joined histories, refused 32 substitutions and an incomplete pair")
}

func TestVolumePairLedgerReturnAudit(t *testing.T) {
	reopen := *labStage == "joint-return-reopen"
	if !reopen && *labStage != "joint-return" {
		t.Skip("requires an independent two-guest history audit after the offline rehearsal")
	}
	sending := *labRole == "source"
	if !sending && *labRole != "target" || reopen && (*labPin != "" || *labSender != "" || *labDestination != "") {
		t.Fatal("unexpected return role or address")
	}
	a := newReturnAudit(t, sending)
	dir := trialDir(t, !reopen)
	if !reopen {
		src, dst, code := labGuestSettings(t)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		if sending {
			// First confirm the original sealed files are still intact.
			data := a.sent(t)
			q, err := cr.CreateBufferedSource(dir, a.id, returnLimit, returnLimit)
			trialOK(t, err)
			defer q.Close()
			trialOK(t, q.SetPaused(a.id, 1, true))
			tip := a.trace(t, data, q)
			trialOK(t, q.Close())
			client, err := newReplTargetClient(net.JoinHostPort(dst.String(), strconv.Itoa(labPort)), *labPin, code)
			trialOK(t, err)
			defer countSoakTraffic(t, client)()
			deliverVolumeTrial(t, ctx, dir, tip, client, true)
		} else {
			target, err := cr.CreateTarget(dir, a.id, returnLimit)
			trialOK(t, err)
			defer target.Close()
			_, err = target.InstallSeed(a.id, bytes.NewReader(a.seed))
			trialOK(t, err)
			trialOK(t, target.SetPaused(a.id, 1, true))
			history := receiveVolumeHistory(t, ctx, dir, target, a.id, returnFiles, src, dst, code)
			trialOK(t, history.Close())
		}
	}
	if sending {
		q, err := cr.OpenBufferedSource(dir, a.id)
		trialOK(t, err)
		defer q.Close()
		trialOK(t, q.CheckFrozenSource(a.trace(t, a.sent(t), nil), 3))
		trialOK(t, q.Close())
		t.Log("return sender verified all 16 closed receipts")
	} else {
		target, err := cr.OpenTarget(dir, a.id)
		trialOK(t, err)
		defer target.Close()
		a.inspect(t, target)
		trialOK(t, target.Close())
	}
	again := newReturnAudit(t, sending)
	if again.id != a.id || !bytes.Equal(again.reference, a.reference) {
		t.Fatal("original evidence changed during return audit")
	}
	t.Logf("separate return journal complete, reopened=%t, writer %d, original %d", reopen, a.writers.local, a.writers.source)
}
