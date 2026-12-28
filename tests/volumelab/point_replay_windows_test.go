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

// Independently check the meaning of the authenticated patches. A flush
// with the high bit set is a diagnostic. A stream cannot end on one.
func checkPointFrames(s PointSeal, records []cr.Record) error {
	if len(records) == 0 || uint64(len(records)) != s.Tip.Cursor {
		return cr.ErrReconcile
	}
	terminal := s.Tip.Cursor
	if (s.Crash != nil) != s.Seed.interrupted() ||
		(s.Crash != nil && (!s.Crash.valid(s) || s.Crash.Cursor >= s.Tip.Cursor || records[s.Crash.Cursor-1].Digest != s.Crash.Chain)) {
		return cr.ErrReconcile
	}
	if s.Seed.deleted() {
		if err := checkTrimFrames(s, records); err != nil {
			return err
		}
		terminal = s.Trim.DriverTail
		records = records[:terminal]
	} else if s.Trim != nil {
		return cr.ErrReconcile
	}
	var ordinary, uncertain uint32
	for i, r := range records {
		if r.Sequence != uint64(i+1) || r.Stream != s.Seed.Stream || len(r.Payload) <= 4 {
			return cr.ErrReconcile
		}
		at := int(binary.BigEndian.Uint32(r.Payload))
		data := r.Payload[4:]
		if at == scratchBytes {
			if len(data) != 8 {
				return cr.ErrReconcile
			}
			switch binary.BigEndian.Uint64(data) {
			case r.Sequence:
				ordinary++
			case r.Sequence | untrustedFlush:
				if r.Sequence == terminal {
					return cr.ErrReconcile
				}
				uncertain++
			default:
				return cr.ErrReconcile
			}
		} else if r.Sequence == terminal || at%sector != 0 || len(data) > chunkBytes || len(data)%sector != 0 || at > scratchBytes-len(data) {
			return cr.ErrReconcile
		}
	}
	if ordinary == 0 || uncertain != s.Uncertain || ordinary+uncertain != s.Flushes {
		return cr.ErrReconcile
	}
	return nil
}

func validatePoint(t *testing.T, epoch string, raw []byte, records []cr.Record) PointSeal {
	t.Helper()
	s, err := DecodePointSeal(epoch, raw)
	fail(t, err)
	fail(t, checkPointFrames(s, records))
	reject := func(id string, marker []byte) {
		t.Helper()
		if _, err := DecodePointSeal(id, marker); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("accepted wrong point evidence")
		}
	}
	reject(epoch, nil)
	reject(epoch+"0", raw)
	reject(epoch, raw[:len(raw)-1])
	for _, edit := range []func(*PointSeal){
		func(s *PointSeal) { s.Uncertain = s.Flushes },
		func(s *PointSeal) { s.Seed.Offset++ },
		func(s *PointSeal) { s.Tip.Stream.Volume = "ntfs-mixed" },
		func(s *PointSeal) { s.After = s.Seed.Before },
	} {
		bad := s
		edit(&bad)
		b, err := pointBlob(bad)
		fail(t, err)
		reject(epoch, b)
	}

	// Recheck the semantics apart from the journal's own hash checks.
	last := &records[len(records)-1]
	saved := last.Payload
	for _, p := range [][]byte{nil, append([]byte(nil), saved[:len(saved)-1]...), binary.BigEndian.AppendUint64(bytes.Clone(saved[:4]), s.Tip.Cursor|untrustedFlush), binary.BigEndian.AppendUint64(bytes.Clone(saved[:4]), s.Tip.Cursor-1), make([]byte, sector+4)} {
		last.Payload = p
		if checkPointFrames(s, records) == nil {
			t.Fatal("bad terminal flush accepted")
		}
	}
	last.Payload = saved
	bad := s
	bad.Uncertain++
	if checkPointFrames(bad, records) == nil || checkPointFrames(s, records[1:]) == nil {
		t.Fatal("incomplete or miscounted recovery point")
	}
	return s
}

func TestStoredPoint(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-ntfs-offline")
	read := inputFiles(t, dir)
	raw := read("point.seal", 4096)
	s, err := DecodePointSeal(epoch, raw)
	fail(t, err)
	head, ring := read("capture.head", 32), read("capture.crq", 4096+NTFSHistory)
	records, err := decodeInput(s.Tip, head, ring, NTFSHistory)
	fail(t, err)
	for _, part := range [][]byte{head, ring, ring[4096+36:]} {
		part[0] ^= 1
		_, err = decodeInput(s.Tip, head, ring, NTFSHistory)
		part[0] ^= 1
		if !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("changed input accepted")
		}
	}
	validatePoint(t, epoch, raw, records)
	archive := bytes.NewReader(read("frozen.gz", 32<<20))
	z, err := gzip.NewReader(archive)
	fail(t, err)
	defer z.Close()
	z.Multistream(false)
	replayPoint(t, s, records, z)
	fail(t, z.Close())
	if archive.Len() != 0 {
		t.Fatal("extra compressed image data")
	}
}

// Mixed file replay uses an ordinary temporary file on the driver-free
// guest. Only the separate ledger trial supports read-only inspection.
func replayPoint(t *testing.T, s PointSeal, records []cr.Record, seed io.Reader) {
	t.Helper()
	if s.Seed.ledger() {
		replayLedger(t, s, records, seed)
		return
	}
	if s.Tip.Stream.Volume != "ntfs-points" {
		t.Fatal("unexpected fixture")
	}
	f, err := os.CreateTemp(t.TempDir(), "simm909-point-*.bin")
	fail(t, err)
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(seed, scratchBytes+1))
	fail(t, err)
	if size != scratchBytes || !bytes.Equal(h.Sum(nil), s.Seed.Before[:]) {
		t.Fatal("bad point image seed")
	}
	_, _ = h.Write(make([]byte, 8))
	if !bytes.Equal(h.Sum(nil), s.Seed.Stream.Seed.Digest[:]) {
		t.Fatal("wrong seed chain")
	}
	initial := pattern(fileSize, 911)
	copy(initial, s.Seed.Stream.Epoch)
	file := make([]byte, fileSize)
	_, err = f.ReadAt(file, int64(s.Seed.Offset))
	fail(t, err)
	if !bytes.Equal(file, initial) {
		t.Fatal("wrong initial file")
	}
	want, _ := witness(initial, "mixed")
	survey := newPointSurvey(t, int64(s.Seed.Offset), initial, want)
	seen := 0
	last := -1
	for _, r := range records {
		at := int64(binary.BigEndian.Uint32(r.Payload))
		data := r.Payload[4:]
		if at != scratchBytes {
			_, err = f.WriteAt(data, at)
			fail(t, err)
			survey.write(r.Sequence, at, data)
			continue
		}
		if binary.BigEndian.Uint64(data)&untrustedFlush != 0 {
			survey.dispute(r.Sequence)
			continue
		}
		fail(t, f.Sync())
		_, err = f.ReadAt(file, int64(s.Seed.Offset))
		fail(t, err)
		fail(t, survey.observe(r.Sequence, file))
		for i, w := range want {
			if bytes.Equal(file, w) {
				if i < last {
					t.Fatal("observed writer states regressed")
				}
				if i > last {
					last = i
					seen++
				}
				break
			}
		}
	}
	fail(t, f.Close())
	reader, err := os.Open(f.Name())
	fail(t, err)
	defer reader.Close()
	h.Reset()
	size, err = io.Copy(h, reader)
	fail(t, err)
	_, err = reader.ReadAt(file, int64(s.Seed.Offset))
	fail(t, err)
	if size != scratchBytes || !bytes.Equal(h.Sum(nil), s.After[:]) || last != len(want)-1 || !bytes.Equal(file, want[last]) || sha256.Sum256(file) != s.File {
		t.Fatal("point reconstruction, reopened file or independent writer differed")
	}
	disputed, dataOnly, missing := survey.gaps()
	if survey.clean != seen || survey.last != last+1 || seen+len(disputed)+len(dataOnly)+len(missing) != len(want) {
		t.Fatal("file observation counts disagree")
	}
	t.Logf("outside clean flushes (step@record): disputed %v, data only %v, absent %v", disputed, dataOnly, missing)
	t.Logf("cursor %d, %d/%d ordered file states, %d uncertain of %d flushes, partition SHA256=%x", s.Tip.Cursor, seen, len(want), s.Uncertain, s.Flushes, s.After)
}
