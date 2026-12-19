//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Reconstruct one 224 MiB partition at a time, plus its logical trailer.
// The ordinary small fixture reader retains its 8 MiB safety limit.
func replayJoint(t *testing.T, s PointSeal, records []cr.Record, seed io.Reader, volume []byte, diagnostic string, survey *jointSurvey) ([]byte, []byte, [32]byte) {
	t.Helper()
	fail(t, checkPointFrames(s, records))
	start := time.Now()
	if len(volume) != scratchBytes+8 {
		t.Fatal("wrong replay buffer")
	}
	image := volume[:scratchBytes]
	_, err := io.ReadFull(seed, image)
	fail(t, err)
	var extra [1]byte
	if n, err := seed.Read(extra[:]); n != 0 || err != io.EOF {
		t.Fatal("unverified end of seed")
	}
	copy(volume[scratchBytes:], make([]byte, 8))
	if sha256.Sum256(image) != s.Seed.Before || sha256.Sum256(volume) != s.Tip.Stream.Seed.Digest {
		t.Fatal("seed mismatch")
	}
	view, err := s.Seed.view(LedgerSize)
	fail(t, err)
	initial := bytes.Clone(view.image(image))
	tip := s.Seed.Stream.Boundary()
	var payload int
	for _, r := range records {
		tip, err = tip.Advance(r.Payload)
		fail(t, err)
		if tip.Cursor != r.Sequence || tip.Digest != r.Digest {
			t.Fatal("wrong journal chain")
		}
		at := binary.BigEndian.Uint32(r.Payload)
		copy(volume[at:], r.Payload[4:])
		if survey != nil && tip.Cursor <= s.Trim.DriverTail {
			fail(t, survey.observe(r, view.image(image)))
		}
		if at != scratchBytes {
			payload += len(r.Payload) - 4
		}
		if w := s.Crash; w != nil && tip.Cursor == w.Cursor {
			offsets, err := w.Journal.view(w.Journal.Size)
			fail(t, err)
			dirty, rollback := view.image(image), offsets.image(image)
			if !w.Matches(dirty, rollback) {
				t.Fatal("independent interrupted replay disagrees with the observed files")
			}
			if err := os.Mkdir(diagnostic, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				t.Fatal(err)
			}
			info, err := os.Lstat(diagnostic)
			fail(t, err)
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				t.Fatal("unexpected diagnostic path")
			}
			preserveInterrupted(t, diagnostic, dirty, rollback)
		}
	}
	final := view.image(image)
	if tip != s.Tip || binary.BigEndian.Uint64(volume[scratchBytes:]) != tip.Cursor ||
		sha256.Sum256(image) != s.After || sha256.Sum256(final) != s.File {
		t.Fatal("locked image or final ledger differs")
	}
	digest := sha256.Sum256(volume)
	t.Logf("replayed %s seed bytes=%d page bytes=%d elapsed=%s", s.Tip.Stream.Volume, len(image), payload, time.Since(start))
	return initial, bytes.Clone(final), digest
}

func checkJointProof(t *testing.T, epoch string, p JointProof) {
	t.Helper()
	reject := func(v JointProof) {
		t.Helper()
		b, err := pointBlob(v)
		fail(t, err)
		if _, err = DecodeJointProof(epoch, b); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("mixed point accepted")
		}
	}
	bad := p
	for _, invalid := range []string{"00", strings.Repeat("ed", 64), strings.Repeat("0", 64) + strings.Repeat("fe", 32),
		strings.Repeat("FF", 32) + strings.Repeat("12", 32), strings.Repeat("!", 128)} {
		bad.Applications = invalid
		reject(bad)
	}
	bad = p
	bad.Members[1] = bad.Members[0]
	reject(bad)
	bad = p
	bad.Members[0], bad.Members[1] = bad.Members[1], bad.Members[0]
	reject(bad)
	bad = p
	bad.Members[1].LedgerLog = ledgerDigest([]byte("wrong transfer history"))
	reject(bad)
	bad = p
	bad.Members[1].Tip.Stream.Epoch += "0"
	bad.Members[1].Seed.Stream = bad.Members[1].Tip.Stream
	reject(bad)
	bad = p
	bad.Initial[0] = p.Members[0].File
	reject(bad)
	bad = p
	bad.Members[1].Trim = nil
	reject(bad)
	if w := p.Members[1].Crash; w != nil {
		bad = p
		bad.Members[1].Crash = nil
		reject(bad)
		bad.Members[1].Seed.Stream.Volume = jointVolume(1, false)
		bad.Members[1].Tip.Stream = bad.Members[1].Seed.Stream
		reject(bad)
		bad = p
		cut := *w
		cut.Cursor = bad.Members[1].Trim.DriverTail
		bad.Members[1].Crash = &cut
		reject(bad)
	}
}

func TestVolumePairLedgerReopen(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	root := transferRoot(epoch, "joint")
	read := inputFiles(t, root)
	recorded := read("captured.bin", 64)
	history := jointHistory(t, root)
	var marker []byte
	var proof JointProof
	volume := make([]byte, scratchBytes+8)
	for i := range proof.Members {
		dir := filepath.Join(root, jointName(i))
		local := inputFiles(t, dir)
		raw := local("point.seal", 4096)
		sum := sha256.Sum256(raw)
		marker = append(marker, sum[:]...)
		s, err := decodePointFor(epoch, raw, true)
		fail(t, err)
		if s.LedgerLog != history || s.Tip.Stream.Volume != jointVolume(i, s.Seed.jointCut()) {
			t.Fatal("wrong transfer history")
		}
		head, ring := local("capture.head", 32), local("capture.crq", 4096+NTFSHistory)
		records, err := decodeInput(s.Tip, head, ring, NTFSHistory)
		fail(t, err)
		if s.Crash != nil {
			cut := *s.Crash
			cut.Chain[0] ^= 1
			bad := s
			bad.Crash = &cut
			if !errors.Is(checkPointFrames(bad, records), cr.ErrReconcile) {
				t.Fatal("changed interrupted chain accepted")
			}
		}
		pausedPrefix(t, dir, s.Tip)
		compressed := bytes.NewReader(local("frozen.gz", 32<<20))
		z, err := gzip.NewReader(compressed)
		fail(t, err)
		z.Multistream(false)
		initial, final, digest := replayJoint(t, s, records, z, volume, filepath.Join(root, "cut-"+jointName(i)), nil)
		if s.Crash != nil && !bytes.Equal(s.Crash.Committed[:], jointCommit(t, root, JointLastCommit)[i*32:(i+1)*32]) {
			t.Fatal("dirty prefix has the wrong committed witness")
		}
		fail(t, z.Close())
		if compressed.Len() != 0 || !bytes.Equal(initial, read("seed-"+jointLetter(i)+".db", LedgerSize)) ||
			!bytes.Equal(final, read("final-"+jointLetter(i)+".db", LedgerSize)) {
			t.Fatal("VSS or seed length mismatch")
		}
		jointDatabase(t, root, JointSeed, i, initial)
		jointDatabase(t, root, JointFinal, i, final)
		proof.Initial[i], proof.Images[i], proof.Members[i] = sha256.Sum256(initial), digest, s
		head[0] ^= 1
		if _, err := decodeInput(s.Tip, head, ring, NTFSHistory); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("changed journal accepted")
		}
		if checkPointFrames(s, records[:len(records)-1]) == nil {
			t.Fatal("missing flush accepted")
		}
		t.Logf("%s independent replay of %d frames matched locked partition and both VSS boundaries", jointName(i), s.Tip.Cursor)
	}
	inspected := fmt.Sprintf("%X%X%X%X", proof.Initial[0], proof.Initial[1], proof.Members[0].File, proof.Members[1].File)
	if !bytes.Equal(marker, recorded) || string(read("inspected.bin", 256)) != inspected {
		t.Fatal("paired witnesses changed")
	}
	switch os.Getenv("SIMM_JOINT_WORKLOAD") {
	case "reports":
		for _, name := range []string{"seed.apps", "final.apps"} {
			pin := read(name, 32)
			if len(pin) != 32 {
				t.Fatal("incomplete application digest")
			}
			proof.Applications += hex.EncodeToString(pin)
		}
	case "":
		for _, name := range []string{"seed.apps", "final.apps"} {
			if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unclaimed application digest")
			}
		}
	default:
		t.Fatal("unknown joint workload")
	}
	checkJointProof(t, epoch, proof)
	encoded, err := pointBlob(proof)
	fail(t, err)
	_, err = DecodeJointProof(epoch, encoded)
	fail(t, err)
	if _, err = DecodeJointProof(epoch, encoded[:len(encoded)-1]); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("truncated proof accepted")
	}
	if _, err = os.Lstat(filepath.Join(root, "joint.proof")); errors.Is(err, os.ErrNotExist) {
		writePointLimit(t, root, "joint.proof", proof, JointProofLimit)
	} else {
		fail(t, err)
	}
	if !bytes.Equal(read("joint.proof", JointProofLimit), encoded) {
		t.Fatal("reopen differs from previously published pair")
	}
	fail(t, proof.CheckInputs(root, 0))
	if proof.CheckInputs(root, 2) == nil {
		t.Fatal("offline capture accepted as delivered")
	}
}

func TestVolumePairLedgerSent(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	root := transferRoot(epoch, "joint")
	proof, err := DecodeJointProof(epoch, inputFiles(t, root)("joint.proof", JointProofLimit))
	fail(t, err)
	fail(t, proof.CheckInputs(root, 2))
	for _, stage := range []int{0, 1} {
		if proof.CheckInputs(root, stage) == nil {
			t.Fatal("stale delivery stage accepted")
		}
	}
}

func reconstructJoint(t *testing.T, epoch string) jointOutput {
	t.Helper()
	return reconstructJointImages(t, epoch, nil)
}

func reconstructJointImages(t *testing.T, epoch string, image func(int, PointSeal, []byte)) jointOutput {
	t.Helper()
	assertGuest(t, "SIMM909-DST")
	root := transferRoot(epoch, "target")
	staged := inputFiles(t, transferRoot(epoch, "joint-seed"))
	raw := staged("joint.proof", JointProofLimit)
	proof, err := DecodeJointProof(epoch, raw)
	fail(t, err)
	fail(t, proof.CheckStage(transferRoot(epoch, "joint-seed")))
	fail(t, proof.CheckReceipts(root))
	checkJointProof(t, epoch, proof)
	volume := make([]byte, scratchBytes+8)
	var files [2][2][]byte
	for i, s := range proof.Members {
		records, seed := receivedFramesAt(t, filepath.Join(root, jointName(i)), s.Tip, 3)
		before, after, digest := replayJoint(t, s, records, seed, volume, filepath.Join(root, "cut-"+jointName(i)), nil)
		fail(t, seed.Close())
		if proof.Images[i] != digest || sha256.Sum256(before) != proof.Initial[i] || sha256.Sum256(after) != s.File {
			t.Fatal("receiver image or transaction mismatch")
		}
		files[i] = [2][]byte{before, after}
		if image != nil {
			image(i, s, volume[:scratchBytes])
		}
	}
	fail(t, proof.CheckReceipts(root))
	if !bytes.Equal(raw, staged("joint.proof", JointProofLimit)) {
		t.Fatal("reference changed during replay")
	}
	return jointOutput{root, proof, [5][]byte{files[0][0], files[1][0], files[0][1], files[1][1], raw}}
}

func TestVolumePairLedgerReceived(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	data := reconstructJoint(t, epoch)
	fail(t, data.publish(t, data.root, nil))
}
