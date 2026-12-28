package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func notice(name string) []byte {
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b[4:], 3)
	binary.LittleEndian.PutUint32(b[8:], uint32(2*len(name)))
	for _, c := range name {
		b = binary.LittleEndian.AppendUint16(b, uint16(c))
	}
	return b
}

func TestFixtureNotices(t *testing.T) {
	good := notice(observedFile)
	requireOK(t, verifyNotice(good))
	pair := append(bytes.Clone(good), good...)
	binary.LittleEndian.PutUint32(pair, uint32(len(good)))
	requireOK(t, verifyNotice(pair))
	for _, data := range [][]byte{nil, good[:11], good[:len(good)-1], notice("else.bin"), pair[:len(good)+1], append(bytes.Clone(good), good...)} {
		requireError(t, verifyNotice(data), ErrReconcile)
	}
	for _, bad := range []struct {
		at    int
		value uint32
	}{
		{0, 1}, {0, 12}, {0, 0xffffffff}, {4, 1}, {8, 0xffffffff}, {len(good) + 4, 5},
	} {
		data := bytes.Clone(pair)
		binary.LittleEndian.PutUint32(data[bad.at:], bad.value)
		requireError(t, verifyNotice(data), ErrReconcile)
	}
}

func fixturePatch(path string, off int, p []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(p, int64(off))
	return errors.Join(err, f.Sync(), f.Close())
}

type observer func(*BufferedSource, string, Position, FixtureWrite, func() error) (Position, error)

func exerciseObservation(t *testing.T, capture observer) {
	t.Helper()
	dir, live := t.TempDir(), t.TempDir()
	path := filepath.Join(live, observedFile)
	image := make([]byte, 8192)
	requireOK(t, os.WriteFile(path, image, 0600))
	initial := bytes.Clone(image)
	id := measured(t, 700, image)
	const length = 256
	const frame = frameHeader + 4 + length
	const count = 32
	b := newBuffered(t, dir, id, frame, frame)
	dst, err := CreateTarget(dir, id, count*frame)
	requireOK(t, err)
	keep(t, dst)
	proof, err := dst.InstallSeed(id, bytes.NewReader(initial))
	requireOK(t, err)
	requireOK(t, b.ConfirmSeed(proof))
	tip := id.Boundary()
	for i := 0; i < count; i++ {
		offset := i * 53
		if i == count-1 {
			offset = len(image) - length
		}
		data := bytes.Repeat([]byte{byte(i + 1)}, length)
		w := FixtureWrite{Cursor: tip.Cursor + 1, Offset: offset, Length: length, Before: sha256.Sum256(image)}
		copy(image[offset:], data)
		w.After = sha256.Sum256(image)
		tip, err = capture(b, live, tip, w, func() error { return fixturePatch(path, offset, data) })
		requireOK(t, err)
		if i == 0 {
			w.Cursor++
			_, err = capture(b, live, tip, w, func() error { t.Fatal("unadmitted write"); return nil })
			requireError(t, err, ErrInputFull)
		}
		if i%8 == 7 {
			requireOK(t, b.Close())
			b = resumeBuffered(t, dir, id)
			got, err := b.InputHead()
			requireOK(t, err)
			if got != tip {
				t.Fatal("lost observed cursor")
			}
		}
		requireOK(t, b.CatchUp())
		r, err := b.Next()
		requireOK(t, err)
		if len(r.Payload) != length+4 || int(binary.BigEndian.Uint32(r.Payload)) != offset || !bytes.Equal(r.Payload[4:], data) {
			t.Fatal("observed payload differs from writer")
		}
		requireOK(t, b.Acknowledge(apply(t, dst, r)))
	}
	requireOK(t, dst.Close())
	checkImage(t, dir, initial, image, count)
}

func TestObservedFixtureReplay(t *testing.T) {
	exerciseObservation(t, (*BufferedSource).observeWrite)
}

func TestObservationLoss(t *testing.T) {
	for _, point := range []string{"baseline", "outside", "digest", "length", "replacement", "overflow"} {
		t.Run(point, func(t *testing.T) {
			dir, live := t.TempDir(), t.TempDir()
			path := filepath.Join(live, observedFile)
			image := []byte("0000")
			requireOK(t, os.WriteFile(path, image, 0600))
			id := measured(t, 20, image)
			b := newBuffered(t, dir, id, 256, 256)
			w := FixtureWrite{21, 1, 1, id.Seed.Digest, sha256.Sum256([]byte("0100"))}
			if point == "baseline" {
				w.Before[0] ^= 1
			}
			if point == "outside" {
				w.After = sha256.Sum256([]byte("1100"))
			}
			_, err := b.observeWrite(live, id.Boundary(), w, func() error {
				switch point {
				case "baseline":
					t.Fatal("wrote after an invalid baseline")
				case "overflow":
					return verifyNotice(nil)
				case "outside":
					return fixturePatch(path, 0, []byte("11"))
				case "digest":
					return fixturePatch(path, 1, []byte("2"))
				case "length":
					return os.Truncate(path, 2)
				case "replacement":
					requireOK(t, os.Rename(path, path+".previous"))
					return os.WriteFile(path, []byte("0100"), 0600)
				}
				return nil
			})
			requireError(t, err, ErrReconcile)
			requireOK(t, b.Close())
			_, err = OpenBufferedSource(dir, id)
			requireError(t, err, ErrReconcile)
		})
	}
}
