package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
)

// Only disposable, private, regular-file fixtures. No volume handle, NTFS
// mount, share or application job is involved. The last eight bytes of the
// image are reserved for the lab's sequence-numbered flush markers.
const fixturePage = 4096

var (
	ErrFilePoint = errors.New("file recovery point was not verified")
	fixtureName  = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}[a-z0-9]$`)
	deviceName   = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
)

// FixtureLayout lists physical pages in logical file order. Use canonical
// lower-case, flat names in strictly increasing order for this experiment.
type FixtureLayout struct {
	ID    uint64
	Name  string
	Bytes int
	Pages []uint32
}

// FilePoint is an independent, retained writer witness for one clean flush.
// NoDiscards requires positive evidence. This reader cannot interpret TRIM.
// FileDigests correspond one-for-one to Files and exclude final-page slack.
type FilePoint struct {
	Tip         Position
	NoDiscards  bool
	ImageDigest [32]byte
	Files       []FixtureLayout
	FileDigests [][32]byte
}

// FixtureChecks must derive the actual layout from the first page of the
// synthetic image (the directory) at the seed and every directory update,
// then check the exact staged file contents against a separate client ledger.
// Neither callback runs under the journal lock.
type FixtureChecks struct {
	Layout func(io.ReaderAt) ([]FixtureLayout, error)
	Ledger func(map[string][]byte) error
}

func (p FilePoint) manifest() ([]byte, error) {
	id := p.Tip.Stream
	size := id.Seed.Bytes - 8
	if id.validate() != nil || size < fixturePage || size%fixturePage != 0 || id.Seed.Bytes > maxFixtureImage ||
		p.Tip.Cursor <= id.Seed.Cursor || p.Tip.Digest == ([32]byte{}) || !p.NoDiscards || p.ImageDigest == ([32]byte{}) ||
		len(p.FileDigests) != len(p.Files) || !validLayout(p.Files, size) {
		return nil, ErrFilePoint
	}
	for _, d := range p.FileDigests {
		if d == ([32]byte{}) {
			return nil, ErrFilePoint
		}
	}
	return json.Marshal(p)
}

func validLayout(files []FixtureLayout, size int64) bool {
	if len(files) == 0 || len(files) > 64 {
		return false
	}
	used := make([]bool, size/fixturePage)
	used[0] = true
	ids := make(map[uint64]bool)
	var last string
	for _, file := range files {
		base, _, _ := strings.Cut(file.Name, ".")
		if file.Name <= last || !fixtureName.MatchString(file.Name) || deviceName.MatchString(base) ||
			file.Bytes < 1 || int64(file.Bytes) > size || (file.Bytes+fixturePage-1)/fixturePage != len(file.Pages) ||
			file.ID == 0 || ids[file.ID] {
			return false
		}
		ids[file.ID] = true
		last = file.Name
		for _, page := range file.Pages {
			if uint64(page) >= uint64(len(used)) || used[page] {
				return false
			}
			used[page] = true
		}
	}
	return true
}

// A fixed allocation can be renamed or dropped. Never infer a new mapping
// from matching content or let a transient remap disappear at a later flush.
func (p FilePoint) checkLayout(pages [][]byte, decode func(io.ReaderAt) ([]FixtureLayout, error)) error {
	var previous map[uint64][]uint32
	for i, page := range pages {
		files, err := decode(bytes.NewReader(page))
		if err != nil || !validLayout(files, p.Tip.Stream.Seed.Bytes-8) {
			return errors.Join(ErrFilePoint, err)
		}
		next := make(map[uint64][]uint32)
		for _, f := range files {
			if i != 0 && !reflect.DeepEqual(previous[f.ID], f.Pages) {
				return ErrFilePoint
			}
			next[f.ID] = append([]uint32(nil), f.Pages...)
		}
		if i == len(pages)-1 && !reflect.DeepEqual(files, p.Files) {
			return ErrFilePoint
		}
		previous = next
	}
	return nil
}

// Read only the committed prefix. A missing reply or an undecided later
// intent must never supply a byte to the selected point. A lost epoch still
// requires a fresh seed, even if an older staged point survives separately.
func (t *Target) filePrefix(p FilePoint) ([]byte, [][]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.check(p.Tip.Stream); err != nil {
		return nil, nil, err
	}
	s := t.state
	through := p.Tip.Cursor - s.ID.Seed.Cursor
	if s.Phase != Streaming || through > s.Applied || through >= 1<<63 {
		return nil, nil, ErrSequence
	}
	image := make([]byte, s.ID.Seed.Bytes)
	if n, err := t.file.ReadAt(image, headerSize); err != nil || n != len(image) || sha256.Sum256(image) != s.ID.Seed.Digest {
		return nil, nil, errors.Join(ErrSeed, err)
	}
	end := len(image) - 8
	directories := [][]byte{bytes.Clone(image[:fixturePage])}
	last, _, err := t.scan(through, func(r Record) error {
		if len(r.Payload) <= 4 {
			return ErrPayload
		}
		off := int64(binary.BigEndian.Uint32(r.Payload))
		data := r.Payload[4:]
		if off == int64(end) {
			if len(data) != 8 {
				return ErrPayload
			}
			marker := binary.BigEndian.Uint64(data)
			if marker != r.Sequence && (marker != r.Sequence|(1<<63) || r.Sequence == through) {
				return ErrFilePoint
			}
		} else if r.Sequence == through || off%512 != 0 || len(data)%512 != 0 ||
			len(data) > 16384 || off+int64(len(data)) > int64(end) {
			return ErrPayload
		}
		copy(image[off:], data)
		if off < fixturePage {
			if len(directories) > 64 {
				return ErrFilePoint
			}
			directories = append(directories, bytes.Clone(image[:fixturePage]))
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if last.Digest != p.Tip.Digest || sha256.Sum256(image) != p.ImageDigest {
		return nil, nil, ErrFilePoint
	}
	return image, directories, nil
}

func filePointDir(root string, manifest []byte) string {
	sum := sha256.Sum256(manifest)
	return filepath.Join(root, "point-"+hex.EncodeToString(sum[:]))
}

// StageFilePoint materializes one explicitly selected, historical prefix.
// root must be an existing, private temporary directory. Each point gets
// its own directory. There is no mutable "latest" alias. Retain the witness
// separately, and always use CheckFilePoint after a restart or a lost reply.
func (t *Target) StageFilePoint(root string, p FilePoint, checks FixtureChecks) (string, error) {
	if t == nil || t.journal == nil || checks.Layout == nil || checks.Ledger == nil {
		return "", ErrFilePoint
	}
	manifest, err := p.manifest()
	if err != nil {
		return "", err
	}
	// Do not use caller-owned slices again after invoking outside code.
	var saved FilePoint
	if err = json.Unmarshal(manifest, &saved); err != nil {
		return "", err
	}
	image, directories, err := t.filePrefix(saved)
	if err != nil {
		return "", err
	}
	if err = saved.checkLayout(directories, checks.Layout); err != nil {
		return "", err
	}
	final := filePointDir(root, manifest)
	if _, err = os.Lstat(final); err == nil {
		return CheckFilePoint(root, saved, checks.Ledger)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	tmp, err := os.MkdirTemp(root, ".staging-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	for i, file := range saved.Files {
		data := make([]byte, file.Bytes)
		for n, page := range file.Pages {
			at := int(page) * fixturePage
			copy(data[n*fixturePage:], image[at:at+fixturePage])
		}
		if sha256.Sum256(data) != saved.FileDigests[i] {
			return "", ErrFilePoint
		}
		if err = writePointFile(tmp, file.Name, data); err != nil {
			return "", err
		}
	}
	if err = writePointFile(tmp, ".witness", manifest); err != nil {
		return "", err
	}
	if err = saved.checkFiles(tmp, manifest, checks.Ledger); err != nil {
		return "", err
	}
	if err = syncDirectory(tmp); err != nil {
		return "", err
	}
	if err = os.Rename(tmp, final); err != nil {
		return "", err
	}
	if err = syncDirectory(root); err != nil {
		return "", err
	}
	return final, nil
}

func writePointFile(dir, name string, data []byte) error {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// CheckFilePoint needs neither a running source nor a readable journal.
// Never trust a directory name or its embedded manifest alone.
func CheckFilePoint(root string, want FilePoint, ledger func(map[string][]byte) error) (string, error) {
	manifest, err := want.manifest()
	if err != nil || ledger == nil {
		return "", ErrFilePoint
	}
	dir := filePointDir(root, manifest)
	if err = want.checkFiles(dir, manifest, ledger); err != nil {
		return "", err
	}
	return dir, nil
}

func (p FilePoint) checkFiles(dir string, manifest []byte, ledger func(map[string][]byte) error) error {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.Join(ErrFilePoint, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(p.Files)+1 {
		return errors.Join(ErrFilePoint, err)
	}
	raw, _, err := readFixture(filepath.Join(dir, ".witness"), int64(len(manifest)))
	if err != nil || !bytes.Equal(raw, manifest) {
		return errors.Join(ErrFilePoint, err)
	}
	files := make(map[string][]byte, len(p.Files))
	for i, file := range p.Files {
		data, _, err := readFixture(filepath.Join(dir, file.Name), int64(file.Bytes))
		if err != nil || sha256.Sum256(data) != p.FileDigests[i] {
			return errors.Join(ErrFilePoint, err)
		}
		files[file.Name] = data
	}
	if err = ledger(files); err != nil {
		return errors.Join(ErrFilePoint, err)
	}
	return nil
}
