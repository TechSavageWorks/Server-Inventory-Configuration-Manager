//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// Only the diagnostic receiver test retains copies of observed pages.
// Index zero holds the frozen seed. Later indices require a clean flush.
type jointSeries [JointFinal - JointSeed + 1][]byte

// Match the writer's committed hashes without treating per-volume
// flushes as SQLite commit markers or as joint recovery points.
type jointSurvey struct {
	commits map[[32]byte]int
	first   [JointFinal + 1]pointHit
	last    int
	series  *jointSeries
}

func newJointSurvey(history []byte, leg int) *jointSurvey {
	s := &jointSurvey{commits: make(map[[32]byte]int), last: JointSeed}
	for n := 1; n <= JointFinal; n++ {
		s.commits[jointDigest(history, leg, n)] = n
	}
	return s
}

// checkPointFrames has already checked every record including all flush
// sequence numbers. A contested observation can never satisfy a clean one.
func (s *jointSurvey) observe(r cr.Record, image []byte) error {
	n, known := s.commits[sha256.Sum256(image)]
	if !known {
		return nil
	}
	h := &s.first[n]
	if binary.BigEndian.Uint32(r.Payload) != scratchBytes {
		if h.data == 0 {
			h.data = r.Sequence
		}
		return nil
	}
	if binary.BigEndian.Uint64(r.Payload[4:])&untrustedFlush != 0 {
		if h.disputed == 0 {
			h.disputed = r.Sequence
		}
		return nil
	}
	if n < s.last || n > JointSeed && (h.data == 0 || h.data >= r.Sequence) {
		return cr.ErrReconcile
	}
	if h.clean == 0 {
		h.clean = r.Sequence
		if s.series != nil && n > JointSeed {
			s.series[n-JointSeed] = bytes.Clone(image)
		}
	}
	s.last = n
	return nil
}

func (s *jointSurvey) positions() ([]uint64, error) {
	var out []uint64
	var last uint64
	for n := JointSeed + 1; n <= JointFinal; n++ {
		h := s.first[n]
		if h.data == 0 || h.clean <= h.data || h.clean <= last {
			return nil, cr.ErrReconcile
		}
		out = append(out, h.clean)
		last = h.clean
	}
	return out, nil
}

func TestVolumePairLedgerTimeline(t *testing.T) {
	role := os.Getenv("SIMM_VOLUME_LAB")
	if role != "SIMM909-SRC" && role != "SIMM909-DST" {
		t.Skip("requires paired paused journals")
	}
	epoch := trial(t, role)
	checkJointTimeline(t, role, epoch, nil)
}

func checkJointTimeline(t *testing.T, role, epoch string, series *[2]jointSeries) JointProof {
	t.Helper()
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" {
		t.Fatal("wrong timeline scope")
	}
	receiver := role == "SIMM909-DST"
	if series != nil && !receiver {
		t.Fatal("only a closed receiver can inspect intermediate files")
	}
	root := transferRoot(epoch, "joint")
	staged := root
	if receiver {
		root = transferRoot(epoch, "target")
		staged += "-seed"
	}
	read := inputFiles(t, staged)
	blob := read("joint.proof", JointProofLimit)
	proof, err := DecodeJointProof(epoch, blob)
	fail(t, err)
	log := read("commits.bin", JointHistorySize)
	fail(t, proof.CheckHistory(log))
	check := func() {
		if receiver {
			fail(t, proof.CheckReceipts(root))
		} else {
			fail(t, proof.CheckInputs(root, 0))
		}
		if !bytes.Equal(read("joint.proof", JointProofLimit), blob) || !bytes.Equal(read("commits.bin", JointHistorySize), log) {
			t.Fatal("paired timeline changed")
		}
	}
	check()
	volume := make([]byte, scratchBytes+8)
	var marks [2][]uint64
	for leg, m := range proof.Members {
		dir := filepath.Join(root, jointName(leg))
		var records []cr.Record
		var seed io.ReadCloser
		var raw *bytes.Reader
		if receiver {
			records, seed = receivedFramesAt(t, dir, m.Tip, 3)
		} else {
			local := inputFiles(t, dir)
			records, err = decodeInput(m.Tip, local("capture.head", 32), local("capture.crq", 4096+NTFSHistory), NTFSHistory)
			fail(t, err)
			raw = bytes.NewReader(local("frozen.gz", 32<<20))
			z, err := gzip.NewReader(raw)
			fail(t, err)
			z.Multistream(false)
			seed = z
		}
		survey := newJointSurvey(log, leg)
		if series != nil {
			survey.series = &series[leg]
		}
		before, after, digest := replayJoint(t, m, records, seed, volume, filepath.Join(root, "cut-"+jointName(leg)), survey)
		fail(t, seed.Close())
		if raw != nil && raw.Len() != 0 {
			t.Fatal("unused seed data")
		}
		if sha256.Sum256(before) != proof.Initial[leg] || sha256.Sum256(after) != m.File || digest != proof.Images[leg] {
			t.Fatal("timeline endpoint mismatch")
		}
		marks[leg], err = survey.positions()
		if err != nil {
			t.Fatalf("%s incomplete transfer observations %v", jointName(leg), survey.first[JointSeed+1:])
		}
		if series != nil {
			series[leg][0] = before
			for i, image := range series[leg] {
				if len(image) != LedgerSize || sha256.Sum256(image) != jointDigest(log, leg, JointSeed+i) {
					t.Fatal("observed database differs from the independent history")
				}
			}
		}
		// Neither a missing flush nor an out-of-order or contested
		// observation may masquerade as one of the 16 matches.
		for n := JointSeed + 1; n <= JointFinal; n++ {
			bad := *survey
			h := &bad.first[n]
			h.disputed, h.clean = h.clean, 0
			if _, err := bad.positions(); !errors.Is(err, cr.ErrReconcile) {
				t.Fatal("contested transfer accepted")
			}
			h.clean = h.data
			if _, err := bad.positions(); !errors.Is(err, cr.ErrReconcile) {
				t.Fatal("flush without an earlier write accepted")
			}
			if n > JointSeed+1 {
				h.clean = bad.first[n-1].clean
				if _, err := bad.positions(); !errors.Is(err, cr.ErrReconcile) {
					t.Fatal("duplicate flush accepted")
				}
			}
		}
		t.Logf("%s transfers 9 through 24 first matched clean local flushes %v", jointName(leg), marks[leg])
	}
	check()
	t.Log("all 16 transfers observed in order on both volumes, only held endpoints remain recovery candidates")
	return proof
}
