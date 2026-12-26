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
	var files [returnFiles][]byte
	for i := 0; i < returnFiles; i++ {
		files[i] = data[i*ledgerBytes : (i+1)*ledgerBytes]
	}
	return traceReturn(t, a.id, len(a.seed)-returnSize, files[:], q)
}

func traceReturn(t *testing.T, id cr.Stream, offset int, files [][]byte, q *cr.BufferedSource) cr.Position {
	t.Helper()
	pos := id.Boundary()
	for _, file := range files {
		payload := make([]byte, 4+len(file))
		binary.BigEndian.PutUint32(payload, uint32(offset))
		copy(payload[4:], file)
		offset += len(file)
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
	if int64(offset) != id.Seed.Bytes {
		t.Fatal("return records do not cover the expected image")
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

// The two read-only mount orders must produce the same three files.
// The key is the fresh return transfer, never a caller-provided path.
func appReturnDir(t *testing.T, epoch, transfer string) string {
	t.Helper()
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(transfer) || transfer == epoch {
		t.Fatal("invalid application return epoch")
	}
	return filepath.Join(os.TempDir(), "simm909-"+transfer+"-applications")
}

func (a appImage) closedFiles() [][]byte {
	return [][]byte{a.main, a.events, a.report}
}

var appReturnNames = []string{"catalog.db", "events.ndjson", "inventory.zip"}

// Keep each offset and chunk comfortably inside the 32 KiB JSON request
// limit, including base64 expansion and both copies of the stream ID.
// The seed commits to whole files. No record straddles a file boundary.
const appReturnChunk = 16 << 10

func appReturnParts(files [][]byte) [][]byte {
	var parts [][]byte
	for _, data := range files {
		for len(data) > 0 {
			n := len(data)
			if n > appReturnChunk {
				n = appReturnChunk
			}
			parts = append(parts, data[:n:n])
			data = data[n:]
		}
	}
	return parts
}

func readAppReturn(t *testing.T, dir string) appImage {
	t.Helper()
	checkAppFolder(t, dir, appReturnNames)
	return appImage{
		main:   jointArtifact(t, dir, "catalog.db", 1<<20),
		events: jointArtifact(t, dir, "events.ndjson", 1<<16),
		report: jointArtifact(t, dir, "inventory.zip", 2<<20),
	}
}

func keepAppReturn(t *testing.T, epoch, transfer string, a appImage) {
	t.Helper()
	dir := appReturnDir(t, epoch, transfer)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		volumeLedgerDir(t, dir, true)
		for i, file := range a.closedFiles() {
			writeLedgerFile(t, dir, appReturnNames[i], file)
		}
		t.Log("first private workload return saved")
	} else {
		trialOK(t, err)
		t.Log("second private workload return compared")
	}
	if len(a.wal) != 0 || readAppReturn(t, dir).digest() != a.digest() {
		t.Fatal("mount orders disagree on continued applications")
	}
}

// Only the originating guest builds the expected continuation here. The
// sending guest has to use the files it retained from its actual mounts.
// A distinct stream binds both the archived ledgers and all file boundaries.
func (a jointReturnAudit) applicationTrial(t *testing.T, sending bool) returnTrial {
	t.Helper()
	_, proof := jointReference(t, a.epoch, sending)
	if len(proof.Applications) != 128 {
		t.Fatal("expected both application checkpoints")
	}
	var apps appImage
	if sending {
		a.sent(t)
		apps = readAppReturn(t, appReturnDir(t, a.epoch, *labEpoch))
	} else {
		var dirs [2]string
		for i := range dirs {
			dirs[i] = volumeMemberRoot(t, a.epoch, i == 1) + "-apps"
		}
		apps = verifyApps(t, dirs, a.epoch, lab.JointFinal, proof.Applications[64:], true)
	}
	// Bind the sender to the actual retained file. Only the original
	// guest constructs an expectation from its independent continuation.
	from := a.writers.source
	if sending {
		from = a.writers.local
	}
	var err error
	apps.main, err = catalogExpectation(apps.main, from, a.writers.local, pairAdvance)
	trialOK(t, err)
	files := apps.closedFiles()
	meta := append([]byte("SIMM909 private workload return v3\x00"), a.seed[:len(a.seed)-returnSize]...)
	total := 0
	for _, file := range files {
		if len(file) == 0 || len(file) > returnLimit/2-total {
			t.Fatal("unexpected application file set")
		}
		total += len(file)
		sum := sha256.Sum256(file)
		meta = binary.BigEndian.AppendUint32(meta, uint32(len(file)))
		meta = append(meta, sum[:]...)
	}
	image := append(meta, make([]byte, total)...)
	seed, err := cr.MeasureSeed(0, bytes.NewReader(image))
	trialOK(t, err)
	id := cr.Stream{Job: a.id.Job, Volume: "private-applications", Epoch: *labEpoch, Seed: seed}
	parts := appReturnParts(files)
	trace := func(q *cr.BufferedSource) cr.Position { return traceReturn(t, id, len(meta), parts, q) }
	inspect := func(target *cr.Target) {
		data, tip, err := target.FixtureImage()
		trialOK(t, err)
		if tip != trace(nil) || len(data) != len(image) || !bytes.Equal(data[:len(meta)], meta) {
			t.Fatal("wrong application stream or boundary")
		}
		trialOK(t, target.CheckFrozenTarget(tip, 3))
		dir := t.TempDir()
		payload := data[len(meta):]
		var returned [][]byte
		for i, expected := range files {
			if !bytes.Equal(payload[:len(expected)], expected) {
				t.Fatal("application differs from independent continuation")
			}
			returned = append(returned, payload[:len(expected):len(expected)])
			writeLedgerFile(t, dir, appReturnNames[i], payload[:len(expected)])
			payload = payload[len(expected):]
		}
		checkReturnedApps(t, a.epoch, dir, a.writers)
		if *labStage == "joint-return-reopen" {
			if !t.Run("return-backlog", func(t *testing.T) {
				checkReturnBacklog(t, id, image, data, len(meta), returned)
			}) {
				t.FailNow()
			}
		}
		trialOK(t, target.CheckFrozenTarget(tip, 3))
		t.Log("return receiver verified 3 exact application files at 32 and continued private copies to 33")
	}
	t.Logf("application return bytes=%d catalog=%d events=%d report=%d", total, len(apps.main), len(apps.events), len(apps.report))
	t.Logf("application return records=%d max_chunk=%d", len(parts), appReturnChunk)
	start := len(meta) + len(apps.main)
	return returnTrial{id: id, seed: image, count: uint64(len(parts)), trace: trace, inspect: inspect,
		eventStart: start, eventEnd: start + len(apps.events)}
}

func TestVolumePairLedgerReturnAudit(t *testing.T) {
	runReturnTrial(t, false)
}

func TestVolumePairApplicationReturn(t *testing.T) {
	if os.Getenv("SIMM_APPLICATION_RETURN") == "" {
		t.Skip("requires the mounted workload continuation")
	}
	runReturnTrial(t, true)
}

func runReturnTrial(t *testing.T, applications bool) {
	t.Helper()
	reopen := *labStage == "joint-return-reopen"
	if !reopen && *labStage != "joint-return" {
		t.Skip("requires an independent two-guest history audit after the offline rehearsal")
	}
	sending := *labRole == "source"
	if !sending && *labRole != "target" || reopen && (*labPin != "" || *labSender != "" || *labDestination != "") {
		t.Fatal("unexpected return role or address")
	}
	a := newReturnAudit(t, sending)
	var plan returnTrial
	if applications {
		if *labEpoch != os.Getenv("SIMM_APPLICATION_RETURN") {
			t.Fatal("wrong application transfer")
		}
		plan = a.applicationTrial(t, sending)
	} else {
		if os.Getenv("SIMM_APPLICATION_RETURN") != "" {
			t.Fatal("unexpected workload continuation")
		}
		plan = returnTrial{
			id: a.id, seed: a.seed, count: returnFiles,
			trace:   func(q *cr.BufferedSource) cr.Position { return a.trace(t, a.sent(t), q) },
			inspect: func(target *cr.Target) { a.inspect(t, target) },
		}
	}
	plan.transfer(t, sending, reopen)
	again := newReturnAudit(t, sending)
	if again.id != a.id || !bytes.Equal(again.reference, a.reference) {
		t.Fatal("original evidence changed during return audit")
	}
	if applications && again.applicationTrial(t, sending).id != plan.id {
		t.Fatal("application evidence changed during return")
	}
	t.Logf("separate return journal complete, reopened=%t, writer %d, original %d", reopen, a.writers.local, a.writers.source)
}

type returnTrial struct {
	id                   cr.Stream
	seed                 []byte
	count                uint64
	trace                func(*cr.BufferedSource) cr.Position
	inspect              func(*cr.Target)
	eventStart, eventEnd int // Only an application return carries a verified event range.
}

func (a returnTrial) transfer(t *testing.T, sending, reopen bool) {
	t.Helper()
	dir := trialDir(t, !reopen)
	if !reopen {
		src, dst, code := labGuestSettings(t)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		if sending {
			q, err := cr.CreateBufferedSource(dir, a.id, returnLimit, returnLimit)
			trialOK(t, err)
			defer q.Close()
			trialOK(t, q.SetPaused(a.id, 1, true))
			tip := a.trace(q)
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
			history := receiveVolumeHistory(t, ctx, dir, target, a.id, a.count, src, dst, code)
			trialOK(t, history.Close())
		}
	}
	if sending {
		q, err := cr.OpenBufferedSource(dir, a.id)
		trialOK(t, err)
		defer q.Close()
		trialOK(t, q.CheckFrozenSource(a.trace(nil), 3))
		trialOK(t, q.Close())
		t.Logf("return sender verified all %d closed receipts", a.count)
	} else {
		target, err := cr.OpenTarget(dir, a.id)
		trialOK(t, err)
		defer target.Close()
		a.inspect(target)
		trialOK(t, target.Close())
	}
}
