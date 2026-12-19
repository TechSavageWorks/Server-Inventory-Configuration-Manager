//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// This is the live reseed workload before the final recovery marker.
// The ordinary mixed writer has no marker. Do not accept either file
// as a substitute for the other when inspecting an excluded capture.
func inspectMarkedLoss(t *testing.T, id string, gap *reply) {
	t.Helper()
	checkNTFS(t)
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+id+"-ntfs")
	entries, err := os.ReadDir(dir)
	fail(t, err)
	if len(entries) != 4 {
		t.Fatal("unexpected files in the abandoned source")
	}
	tip, records := readFailedPrefix(t, id, gap)
	if len(records) == 0 || uint64(len(records)) != tip.Cursor || gap != nil && tip.Cursor != gap.ack {
		t.Fatal("expected a committed, unsealed prefix")
	}
	read := inputFiles(t, dir)
	pausedPrefix(t, copyNTFSQueue(t, read("capture.head", 32),
		read("capture.crq", 4096+NTFSHistory), read("source.crq", 4096+64<<10)), tip)

	// Locate the original marked test file in the frozen image without
	// trusting the current NTFS layout or reading the live partition.
	z := bytes.NewReader(read("frozen.gz", 32<<20))
	reader, err := gzip.NewReader(z)
	fail(t, err)
	reader.Multistream(false)
	image := make([]byte, scratchBytes)
	_, err = io.ReadFull(reader, image)
	fail(t, err)
	var extra [1]byte
	if n, err := reader.Read(extra[:]); n != 0 || !errors.Is(err, io.EOF) || z.Len() != 0 {
		t.Fatal("unexpected end of baseline")
	}
	fail(t, reader.Close())
	seed, err := cr.MeasureSeed(0, io.MultiReader(bytes.NewReader(image), bytes.NewReader(make([]byte, 8))))
	fail(t, err)
	initial := pattern(fileSize, 911)
	copy(initial, id)
	at := bytes.Index(image, initial)
	if seed != tip.Stream.Seed || at < pageBytes || at%pageBytes != 0 || bytes.Contains(image[at+1:], initial) {
		t.Fatal("expected one complete fixture in the measured seed")
	}

	for _, r := range records {
		if len(r.Payload) < 4 {
			t.Fatal("short prefix record")
		}
		start := int(binary.BigEndian.Uint32(r.Payload))
		data := r.Payload[4:]
		if start == scratchBytes {
			if len(data) != 8 || binary.BigEndian.Uint64(data) != r.Sequence {
				t.Fatal("bad prefix flush")
			}
			continue
		}
		if len(data) == 0 || len(data) > chunkBytes || start > len(image)-len(data) ||
			start%sector != 0 || len(data)%sector != 0 {
			t.Fatal("invalid prefix write")
		}
		copy(image[start:], data)
	}
	marker := pattern(pageBytes, 271)
	if !bytes.Equal(image[at+pageBytes:at+2*pageBytes], marker) {
		t.Fatal("recovery marker missing from the journal")
	}
	states, _ := witness(initial, "mixed")
	want := states[len(states)-1]
	got := inputFiles(t, "X:\\")("SIMM909-"+id+".bin", fileSize)
	if bytes.Equal(got, want) || bytes.Equal(got, recoveryFile(id)) {
		t.Fatal("ordinary or completed reseed fixture in place of interrupted writer")
	}
	copy(want[pageBytes:], marker)
	if !bytes.Equal(got, want) {
		t.Fatal("unexpected final file after marked live loss")
	}
	t.Logf("verified %d unsealed records and the initial recovery marker, matched %d final bytes", len(records), len(got))
}

// Only after checking the entire file and the still-paused prefix may
// the operator abandon this ownerless failed window. Nothing is sealed.
func TestNTFSMarkedReseedLoss(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	gap := v.require(t, lost)
	if gap.loss != 6 || gap.detail != diskGetAttributes || gap.ack == 0 || gap.ack != gap.tail {
		t.Fatalf("unexpected abandoned reseed %s", gap)
	}
	abandonMarkedReseed(t, id, v, gap)
}

// An opportunistic recovery test can finish the independent workload
// without encountering a gap. Its owner then exits without sealing.
// Verify that outcome separately. It cannot count as a recovery.
func TestNTFSMarkedOwnerExit(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	gap := v.require(t, lost)
	if gap.loss != 7 || gap.detail != 0 || gap.ack <= depth || gap.ack > gap.tail || gap.tail-gap.ack > depth {
		t.Fatalf("expected owner loss after wrap, got %s", gap)
	}
	abandonMarkedReseed(t, id, v, gap)
}

func abandonMarkedReseed(t *testing.T, id string, v *volume, gap reply) {
	t.Helper()
	for _, op := range []uint32{peek, seal, arm, readDirty} {
		v.reject(t, encode(v.key, op, 0), replyBytes+chunkBytes)
	}
	v.reject(t, encode(v.key, ack, gap.ack+1), replyBytes)
	v.reject(t, encode(v.key, rearmDirty, 1), replyBytes)
	inspectMarkedLoss(t, id, &gap)
	end := v.require(t, lost)
	if end.identity != gap.identity || end.ack != gap.ack || end.tail != gap.tail || end.loss != gap.loss || end.detail != gap.detail {
		t.Fatal("abandoned capture changed during inspection")
	}
	t.Logf("verified refusal before reset %s", end)
	v.do(t, reset, 0)
	v.require(t, off)
}

func TestNTFSMarkedReseedReopen(t *testing.T) {
	inspectMarkedLoss(t, trial(t, "SIMM909-SRC"), nil)
}
