package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const observedFile = "live.bin"

// FixtureWrite describes one mutation supplied by an independent, serialized
// synthetic writer. A notification alone cannot prove the cursor, byte range
// or contents of a write. Before and After cover the entire fixed-length file.
type FixtureWrite struct {
	Cursor         uint64
	Offset, Length int
	Before, After  [sha256.Size]byte
}

// observeWrite admits the declared size before the writer can run. The source
// fence remains invalid through the write, notification and independent read.
// Failed observations therefore cannot be retried as if no write happened.
func (b *BufferedSource) observeWrite(dir string, after Position, w FixtureWrite, observe func() error) (Position, error) {
	size := after.Stream.Seed.Bytes
	if size < 1 || size > maxFixtureImage || w.Length <= 0 || w.Length > maxPayload-4 ||
		w.Offset < 0 || int64(w.Offset) > size-int64(w.Length) || observe == nil {
		return Position{}, ErrPayload
	}
	if w.Cursor != after.Cursor+1 {
		return Position{}, ErrSequence
	}
	return b.Capture(after, 4+w.Length, func() ([]byte, error) {
		path := filepath.Join(dir, observedFile)
		before, info, err := readFixture(path, size)
		if err != nil || sha256.Sum256(before) != w.Before || (after == after.Stream.Boundary() && w.Before != after.Stream.Seed.Digest) {
			return nil, errors.Join(ErrReconcile, err)
		}
		if err = observe(); err != nil {
			return nil, errors.Join(ErrReconcile, err)
		}
		current, now, err := readFixture(path, size)
		if err != nil || !os.SameFile(info, now) || sha256.Sum256(current) != w.After {
			return nil, errors.Join(ErrReconcile, err)
		}
		end := w.Offset + w.Length
		if !bytes.Equal(before[:w.Offset], current[:w.Offset]) || !bytes.Equal(before[end:], current[end:]) {
			return nil, ErrReconcile
		}
		patch := binary.BigEndian.AppendUint32(nil, uint32(w.Offset))
		return append(patch, current[w.Offset:end]...), nil
	})
}

func readFixture(path string, size int64) ([]byte, os.FileInfo, error) {
	entry, err := os.Lstat(path)
	if err != nil || !entry.Mode().IsRegular() || entry.Size() != size {
		return nil, nil, errors.Join(ErrReconcile, err)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(entry, info) {
		return nil, nil, errors.Join(ErrReconcile, err)
	}
	data, err := io.ReadAll(io.LimitReader(f, size+1))
	if err != nil || int64(len(data)) != size {
		return nil, nil, errors.Join(ErrReconcile, err)
	}
	return data, info, nil
}

// Inspect every FILE_NOTIFY_INFORMATION entry. The single-file fixture
// permits duplicate modification hints. A zero-byte completion, rename,
// unrelated change or broken record chain cannot establish continuity.
func verifyNotice(data []byte) error {
	const modified = 3
	for {
		if len(data) < 12 {
			return ErrReconcile
		}
		next := int(binary.LittleEndian.Uint32(data))
		action := binary.LittleEndian.Uint32(data[4:])
		n := int(binary.LittleEndian.Uint32(data[8:]))
		if action != modified || n != 2*len(observedFile) || n > len(data)-12 {
			return ErrReconcile
		}
		for i, ch := range observedFile {
			if binary.LittleEndian.Uint16(data[12+2*i:]) != uint16(ch) {
				return ErrReconcile
			}
		}
		if next == 0 {
			if len(data) > 12+n+7 {
				return ErrReconcile
			}
			return nil
		}
		if next < 12+n || next > 12+n+7 || next%4 != 0 || next > len(data)-12 {
			return ErrReconcile
		}
		data = data[next:]
	}
}
