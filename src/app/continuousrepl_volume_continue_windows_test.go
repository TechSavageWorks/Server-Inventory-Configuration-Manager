//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	lab "serverinventory/tests/volumelab"
)

// Only fresh writes on private copies may differ in SQLite's last-writer
// version. Original files, recovered files and journals are always exact.
// https://www.sqlite.org/fileformat.html#write_library_version_number_and_version_valid_for_number
func jointWriterVersion(data []byte) uint32 {
	if len(data) != ledgerBytes || string(data[:16]) != "SQLite format 3\x00" ||
		binary.BigEndian.Uint16(data[16:]) != 4096 || !bytes.Equal(data[24:28], data[92:96]) {
		return 0
	}
	v := binary.BigEndian.Uint32(data[96:100])
	if v < 3000000 || v >= 4000000 {
		return 0
	}
	return v
}

func jointContinuedCommit(data []byte, source, local uint32, digest [32]byte) bool {
	got, ok := jointContinuedDigest(data, source, local)
	return ok && got == digest
}

func jointContinuedDigest(data []byte, source, local uint32) ([32]byte, bool) {
	if source < 3000000 || source >= 4000000 || local == 0 || jointWriterVersion(data) != local {
		return [32]byte{}, false
	}
	if source == local {
		return sha256.Sum256(data), true
	}
	// Only this in-memory comparison uses the independent source value.
	// Never patch a file or use the comparison to authorize publication.
	projected := bytes.Clone(data)
	binary.BigEndian.PutUint32(projected[96:100], source)
	return sha256.Sum256(projected), true
}

// Repeat every post-snapshot transfer on both machines. A different
// SQLite build can continue a restored database without reproducing an
// identical new file. Keep TestVolumePairLedgerRecovery byte-exact.
func TestVolumePairLedgerContinuation(t *testing.T) {
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	if epoch == "" {
		t.Skip("requires a complete private paired trial")
	}
	if *labRole != "" || *labStage != "" || *labEpoch != "" || os.Getenv("SIMM_JOINT_INPUTS") != "" {
		t.Fatal("unexpected continuation scope")
	}
	receiver := os.Getenv("SIMM_VOLUME_LAB") == "SIMM909-DST"
	staged, proof := jointReference(t, epoch, receiver)
	root, reference := staged, staged
	if receiver {
		root = filepath.Join(os.TempDir(), "simm909-"+epoch+"-target")
		reference = filepath.Join(root, "verified")
	}
	log := jointArtifact(t, staged, "commits.bin", lab.JointHistorySize)
	trialOK(t, proof.CheckHistory(log))
	trialOK(t, loadLedgerDLL())
	version := ledgerDLL.NewProc("sqlite3_libversion_number")
	trialOK(t, version.Find())
	v, _, _ := version.Call()
	local := uint32(v)
	seed, final := snapshotJoint(reference, "seed"), snapshotJoint(reference, "final")
	var before, after [2][]byte
	var source uint32
	check := func() {
		t.Helper()
		if receiver {
			trialOK(t, proof.CheckReceipts(root))
			trialOK(t, proof.CheckStage(staged))
			if !bytes.Equal(jointArtifact(t, reference, "joint.proof", lab.JointProofLimit), jointArtifact(t, staged, "joint.proof", lab.JointProofLimit)) {
				t.Fatal("application evidence changed")
			}
		} else {
			trialOK(t, proof.CheckInputs(root, 2))
		}
		if !bytes.Equal(log, jointArtifact(t, staged, "commits.bin", lab.JointHistorySize)) ||
			seed.require(t, epoch, lab.JointSeed) != jointWitness(proof.Initial) ||
			final.require(t, epoch, lab.JointFinal) != (jointWitness{proof.Members[0].File, proof.Members[1].File}) {
			t.Fatal("different source history or database set")
		}
	}
	check()
	for i := range seed {
		var err error
		before[i], err = readLedger(seed[i])
		trialOK(t, err)
		after[i], err = readLedger(final[i])
		trialOK(t, err)
		if i == 0 {
			source = jointWriterVersion(before[0])
		}
		if source == 0 || !receiver && source != local || jointWriterVersion(before[i]) != source ||
			jointWriterVersion(after[i]) != source || sha256.Sum256(before[i]) != proof.Initial[i] || sha256.Sum256(after[i]) != proof.Members[i].File {
			t.Fatal("unverified SQLite writer version or reference bytes")
		}
	}
	t.Logf("source writer %d, local runtime %d, exact seed and final files", source, local)
	observed := 0
	advance := func(copies jointFiles, dir string, first int) {
		t.Helper()
		db := copies.open(t)
		for n := first; n <= lab.JointFinal; n++ {
			// Each iteration includes a debit-only rollback and confirms
			// that neither side changed as a result.
			copies.transfer(t, db, epoch, dir, n, n)
			w := copies.confirm(t, epoch, dir, n)
			for i, path := range copies {
				data, err := readLedger(path)
				trialOK(t, err)
				offset := ((n-1)*2 + i) * sha256.Size
				var expected [32]byte
				copy(expected[:], log[offset:offset+sha256.Size])
				if sha256.Sum256(data) != w[i] || !jointContinuedCommit(data, source, local, expected) || (w[i] == expected) != (local == source) {
					t.Fatalf("unexpected difference after transfer %d on member %d", n, i)
				}
				if n == lab.JointFinal {
					if !bytes.Equal(data[:96], after[i][:96]) || !bytes.Equal(data[100:], after[i][100:]) {
						t.Fatal("resumed final database differs outside the writer version")
					}
					for _, at := range []int{0, 24, 92, 95, 96, 97, 98, 99, 100, len(data) - 1} {
						data[at] ^= 1
						if jointContinuedCommit(data, source, local, expected) {
							t.Fatalf("accepted an edit at %d", at)
						}
						data[at] ^= 1
					}
				}
				observed++
			}
		}
	}
	dir := t.TempDir()
	var copies jointFiles
	for i, name := range [2]string{"debit.db", "credit.db"} {
		copies[i] = writeLedgerFile(t, dir, name, before[i])
	}
	if copies.require(t, epoch, lab.JointSeed) != jointWitness(proof.Initial) {
		t.Fatal("seed copy changed")
	}
	advance(copies, dir, lab.JointSeed+1)
	if proof.Members[0].Crash != nil {
		withRecoveredJoint(t, epoch, root, proof, func(restored jointFiles, folder string) {
			advance(restored, folder, lab.JointLastCommit+1)
		})
		t.Log("both rollback orders reproduced the exact pair at 16 before new writes")
	}
	check()
	if source == local {
		t.Logf("%d byte-exact continued database images", observed)
	} else {
		t.Logf("%d continued database images differ only in the validated SQLite writer version", observed)
	}
}
