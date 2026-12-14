//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// Exercise the reference and decompression guards independently in
// either guest. Never use the network or an open filter for this check.
func TestVolumePairSeedFiles(t *testing.T) {
	role := os.Getenv("SIMM_VOLUME_LAB")
	if role != "SIMM909-SRC" && role != "SIMM909-DST" {
		t.Skip("requires completed disposable inputs")
	}
	epoch := trial(t, role)
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_JOINT_INPUTS") != "" {
		t.Fatal("expected private trial")
	}
	id, err := hex.DecodeString(epoch)
	fail(t, err)
	transportID := sha256.Sum256(append([]byte("independent file check"), id...))
	tx := hex.EncodeToString(transportID[:16])
	src := role == "SIMM909-SRC"
	dir := transferRoot(epoch, "joint")
	if !src {
		dir += "-seed"
	}
	var parts [len(initialFiles)][]byte
	parts[0] = inputFiles(t, dir)(initialFiles[0], JointProofLimit)
	proof, err := DecodeJointProof(epoch, parts[0])
	fail(t, err)
	if src {
		// Join only the fixed-size hashes. Do not send database bytes or
		// rollback journals from outside the two change streams.
		fail(t, proof.CheckInputs(dir, 0))
		var log []byte
		for n := 1; n <= JointFinal; n++ {
			log = append(log, jointCommit(t, dir, n)...)
		}
		fail(t, proof.CheckHistory(log))
		path := filepath.Join(dir, initialFiles[3])
		if _, err = os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			saveNew(t, path, log)
		} else {
			fail(t, err)
		}
	}
	parts[3] = inputFiles(t, dir)(initialFiles[3], JointHistorySize)
	fail(t, proof.CheckHistory(parts[3]))
	for i, name := range []string{"debit", "credit"} {
		if src {
			parts[i+1] = inputFiles(t, filepath.Join(dir, name))("frozen.gz", rebuildLimit)
		} else {
			parts[i+1] = inputFiles(t, dir)(initialFiles[i+1], rebuildLimit)
		}
	}
	prepare := func(b [len(initialFiles)][]byte) (*JointTransfer, []byte) {
		t.Helper()
		image := bytes.Clone(id)
		for _, data := range b {
			hash := sha256.Sum256(data)
			image = binary.BigEndian.AppendUint32(image, uint32(len(data)))
			image = append(image, hash[:]...)
		}
		p, err := PlanJointTransfer(tx, hex.EncodeToString(image))
		fail(t, err)
		for _, data := range b {
			image = append(image, data...)
		}
		return p, image
	}
	plan, image := prepare(parts)
	if plan.source() != transferRoot(epoch, "joint") || plan.destination() != transferRoot(epoch, "joint-seed") {
		t.Fatal("wrong endpoint")
	}
	got, err := plan.read(dir, src)
	fail(t, err)
	if !bytes.Equal(image, got) {
		t.Fatal("wrong ordered inputs")
	}
	_, err = plan.validate(got)
	fail(t, err)
	// The earlier procedure can be selected explicitly. It must never
	// be inferred from the absence of the fourth input.
	check := t.TempDir()
	for i, name := range initialFiles[:3] {
		saveNew(t, filepath.Join(check, name), parts[i])
	}
	fail(t, proof.checkStage(check, true))
	if !errors.Is(proof.CheckStage(check), cr.ErrReconcile) {
		t.Fatal("accepted a missing writer history")
	}
	saveNew(t, filepath.Join(check, initialFiles[3]), parts[3])
	fail(t, proof.CheckStage(check))
	if !errors.Is(proof.checkStage(check, true), cr.ErrReconcile) {
		t.Fatal("accepted a fourth file during explicit three-file staging")
	}
	saveNew(t, filepath.Join(check, "extra"), []byte("unused"))
	if !errors.Is(proof.CheckStage(check), cr.ErrReconcile) {
		t.Fatal("accepted an extra input")
	}
	tip, err := traceTransfer(plan.Stream(), initialHeader, got, plan.Count(), nil)
	fail(t, err)
	reject := func(p *JointTransfer, b []byte) {
		t.Helper()
		if _, err := p.validate(b); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("invalid input set accepted")
		}
	}
	reject(plan, got[:len(got)-1])
	for _, at := range []int{0, initialHeader, initialHeader + len(parts[0]), len(got) - 1} {
		bad := bytes.Clone(got)
		bad[at] ^= 1
		reject(plan, bad)
	}
	// Recompute all lengths and hashes for the malformed data too.
	// A valid envelope does not prove membership or gzip completion.
	altered := parts
	altered[1], altered[2] = altered[2], altered[1]
	reject(prepare(altered))
	altered = parts
	altered[1] = parts[1][:len(parts[1])-1]
	reject(prepare(altered))
	altered = parts
	altered[2] = append(bytes.Clone(parts[2]), parts[1]...)
	reject(prepare(altered))
	altered = parts
	altered[0] = bytes.Clone(parts[0])
	altered[0][0] ^= 1
	reject(prepare(altered))
	altered = parts
	altered[3] = bytes.Clone(parts[3])
	altered[3][(JointSeed+1)*64] ^= 1
	reject(prepare(altered))
	again, err := plan.read(dir, src)
	fail(t, err)
	if !bytes.Equal(again, image) {
		t.Fatal("inputs changed during inspection")
	}
	t.Logf("four files, %d bytes, %d canonical patches, ten damaged or inconsistent envelopes refused", len(image), tip.Cursor)
}
