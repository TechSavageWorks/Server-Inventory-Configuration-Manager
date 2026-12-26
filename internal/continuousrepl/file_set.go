package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
)

// A FileSet is an immutable pair of synthetic seeds. The first describes
// every member, the second concatenates their exact bytes. Even a set with
// no files has both streams. Replace the entire pair in a fresh epoch.
// Existing streams, capture cursors and fixed-size replay never resize.
type FileSet struct {
	anchor FileAnchor
	files  []fileEntry
	images [2][]byte
	group  FrozenGroup
	pin    [sha256.Size]byte
}

// FileAnchor is the small writer record to retain with the exact stopped
// files and a detached signature. It cannot establish freshness by itself.
type FileAnchor struct {
	Job       string
	Operation [16]byte
	Parent    [sha256.Size]byte
	History   [sha256.Size]byte
	Cursor    uint64
	LastID    uint64 // high-water mark, including deleted files
}

// FixtureFile uses a logical label, never a filesystem path. IDs belong to
// the cooperative writer. A new file at an old name needs a fresh ID.
type FixtureFile struct {
	Name string
	ID   uint64
	Data []byte
}

// FileStop is an independent, complete inventory from a stopped writer,
// sorted by strictly increasing name. Presence with zero length is distinct
// from absence. Keep all inputs immutable for the duration of each call.
type FileStop struct {
	Cursor uint64
	Files  []FixtureFile
}

type fileEntry struct {
	Name string
	ID   uint64
	Size int
}

const (
	maxSetFiles   = 64
	maxSetChanges = 4096
)

// Use a small unambiguous alphabet for synthetic names. Never interpret a
// label supplied by the model as an OS filename, even after verification.
func validFileLabel(name string) bool {
	if len(name) == 0 || len(name) > 128 || name[0] == '.' || name[len(name)-1] == '.' {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// FreezeFiles establishes a new lineage once from the cooperative writer.
// Never use it to restart an existing set or to trust files from a target.
func FreezeFiles(job string, operation [16]byte, initial FileStop) (FileSet, error) {
	if len(initial.Files) > maxSetFiles {
		return FileSet{}, ErrBudget
	}
	a := FileAnchor{Job: job, Operation: operation, Cursor: initial.Cursor}
	for _, f := range initial.Files {
		if f.ID > a.LastID {
			a.LastID = f.ID
		}
	}
	return buildFileSet(a, initial.Files)
}

func buildFileSet(a FileAnchor, files []FixtureFile) (FileSet, error) {
	if a.Operation == [16]byte{} || a.Cursor == math.MaxUint64 ||
		(a.Parent == [32]byte{}) != (a.History == [32]byte{}) {
		return FileSet{}, ErrCheckpoint
	}
	if len(files) > maxSetFiles {
		return FileSet{}, ErrBudget
	}
	if len(a.Job) > 128 {
		return FileSet{}, ErrStream
	}
	s := FileSet{anchor: a, files: make([]fileEntry, len(files))}
	seen := make(map[uint64]bool)
	total := 0
	for i, f := range files {
		if f.ID == 0 || f.ID > a.LastID || seen[f.ID] || !validFileLabel(f.Name) ||
			i > 0 && f.Name <= files[i-1].Name {
			return FileSet{}, ErrCheckpoint
		}
		if len(f.Data) > maxFixtureImage-total {
			return FileSet{}, ErrBudget
		}
		total += len(f.Data)
		seen[f.ID] = true
		s.files[i] = fileEntry{f.Name, f.ID, len(f.Data)}
	}
	body := make([]byte, 0, total)
	for _, f := range files {
		body = append(body, f.Data...)
	}
	// Canonical metadata contains no maps or optional fields. Derive the
	// epoch from the whole replacement, including the previous signed pin,
	// writer operation, ordered trace and exact payload.
	index, err := json.Marshal(struct {
		Format  string
		Anchor  FileAnchor
		Files   []fileEntry
		Payload [sha256.Size]byte
	}{"continuousrepl/file-set/v1", a, s.files, sha256.Sum256(body)})
	if err != nil {
		return FileSet{}, err
	}
	s.images = [2][]byte{index, body}
	root := sha256.Sum256(index)
	epoch := hex.EncodeToString(root[:16])
	var members [2]FrozenFixture
	for i, volume := range []string{"index", "contents"} {
		seed, err := MeasureSeed(a.Cursor, bytes.NewReader(s.images[i]))
		if err != nil {
			return FileSet{}, err
		}
		id := Stream{Job: a.Job, Volume: volume, Epoch: epoch, Seed: seed}
		members[i] = FrozenFixture{Tip: id.Boundary(), ImageDigest: seed.Digest, PauseGeneration: 1}
	}
	s.group, err = NewFrozenGroup(members[:])
	if err != nil {
		return FileSet{}, err
	}
	pin, err := s.group.frozenPin()
	if err != nil {
		return FileSet{}, err
	}
	copy(s.pin[:], pin)
	return s, nil
}

// Anchor returns a value copy. Keep it independently of both seed pairs.
func (s FileSet) Anchor() FileAnchor { return s.anchor }

// Seeds returns copies for staging in new, private journals. Confirm both
// seed receipts and pause both sides at generation one before publication.
func (s FileSet) Seeds() ([]Stream, [][]byte) {
	var streams []Stream
	var images [][]byte
	for i, m := range s.group.members {
		streams = append(streams, m.Tip.Stream)
		images = append(images, bytes.Clone(s.images[i]))
	}
	return streams, images
}

// views slices an already verified contents image. Bound each capacity to
// keep appends to one view from overwriting any subsequent member.
func (s FileSet) views(body []byte) []FixtureFile {
	files := make([]FixtureFile, len(s.files))
	for i, f := range s.files {
		files[i] = FixtureFile{f.Name, f.ID, body[:f.Size:f.Size]}
		body = body[f.Size:]
	}
	return files
}

type FileAction uint8

const (
	CreateFile FileAction = iota + 1
	WriteFile
	ResizeFile
	DeleteFile
)

// FileChange records a single operation in a gap-free writer trace. Create
// starts empty. Write extends with zero-filled gaps. Resize uses Offset as
// the new length and discards truncated bytes. Only Write carries data.
type FileChange struct {
	Cursor uint64
	Action FileAction
	Name   string
	ID     uint64
	Offset int64
	Data   []byte
}

// Replace checks the complete trace against an independently stopped set.
// Reserve the operation before writer activity. Preserve the previous set,
// trace and new stop through publication. This proves agreement with the
// supplied writer evidence, not that a live provider observed every write.
func (s FileSet) Replace(ctx context.Context, operation [16]byte, changes []FileChange, stop FileStop) (FileSet, error) {
	if err := ctx.Err(); err != nil {
		return FileSet{}, err
	}
	if s.pin == [32]byte{} || operation == [16]byte{} || operation == s.anchor.Operation {
		return FileSet{}, ErrCheckpoint
	}
	if len(changes) > maxSetChanges || len(stop.Files) > maxSetFiles {
		return FileSet{}, ErrBudget
	}
	if stop.Cursor <= s.anchor.Cursor || stop.Cursor == math.MaxUint64 ||
		stop.Cursor-s.anchor.Cursor != uint64(len(changes)) {
		return FileSet{}, ErrSequence
	}
	r := fileReplay{live: make(map[string]FixtureFile), last: s.anchor.LastID,
		total: len(s.images[1]), remaining: 2 * maxFixtureImage}
	for _, f := range s.views(s.images[1]) {
		f.Data = bytes.Clone(f.Data)
		r.live[f.Name] = f
	}
	// Include overwritten changes and changes to files later deleted.
	h := sha256.New()
	h.Write([]byte("continuousrepl/file-trace/v1"))
	h.Write(s.pin[:])
	h.Write(operation[:])
	for i, c := range changes {
		if err := ctx.Err(); err != nil {
			return FileSet{}, err
		}
		if c.Cursor != s.anchor.Cursor+uint64(i)+1 {
			return FileSet{}, ErrSequence
		}
		if err := r.apply(c); err != nil {
			return FileSet{}, err
		}
		var fields [34]byte
		binary.BigEndian.PutUint64(fields[:], c.Cursor)
		binary.BigEndian.PutUint64(fields[8:], c.ID)
		binary.BigEndian.PutUint64(fields[16:], uint64(c.Offset))
		binary.BigEndian.PutUint64(fields[24:], uint64(len(c.Data)))
		fields[32], fields[33] = byte(c.Action), byte(len(c.Name))
		h.Write(fields[:])
		h.Write([]byte(c.Name))
		h.Write(c.Data)
	}
	if len(stop.Files) != len(r.live) {
		return FileSet{}, ErrReconcile
	}
	for _, f := range stop.Files {
		if !validFileLabel(f.Name) {
			return FileSet{}, ErrCheckpoint
		}
		actual, ok := r.live[f.Name]
		if !ok || actual.ID != f.ID || !bytes.Equal(actual.Data, f.Data) {
			return FileSet{}, ErrReconcile
		}
		delete(r.live, f.Name)
	}
	a := FileAnchor{Job: s.anchor.Job, Operation: operation, Parent: s.pin, Cursor: stop.Cursor, LastID: r.last}
	h.Sum(a.History[:0])
	next, err := buildFileSet(a, stop.Files)
	if err != nil {
		return FileSet{}, err
	}
	if err := ctx.Err(); err != nil {
		return FileSet{}, err
	}
	return next, nil
}

type fileReplay struct {
	live             map[string]FixtureFile
	last             uint64
	total, remaining int
}

func (r *fileReplay) apply(c FileChange) error {
	if c.ID == 0 || !validFileLabel(c.Name) || c.Offset < 0 || c.Offset > maxFixtureImage ||
		c.Action != WriteFile && len(c.Data) != 0 {
		return ErrPayload
	}
	f, exists := r.live[c.Name]
	if c.Action == CreateFile {
		if exists || c.ID <= r.last || c.Offset != 0 {
			return ErrSequence
		}
		if len(r.live) >= maxSetFiles {
			return ErrBudget
		}
		r.last = c.ID
		r.live[c.Name] = FixtureFile{Name: c.Name, ID: c.ID}
		return nil
	}
	if !exists || f.ID != c.ID {
		return ErrSequence
	}
	offset, old := int(c.Offset), len(f.Data)
	size := offset
	switch c.Action {
	case DeleteFile:
		if offset != 0 {
			return ErrPayload
		}
		delete(r.live, c.Name)
		r.total -= old
		return nil
	case WriteFile:
		if len(c.Data) == 0 || len(c.Data) > maxPayload {
			return ErrPayload
		}
		size += len(c.Data)
		if size < old {
			size = old
		}
	case ResizeFile:
	default:
		return ErrPayload
	}
	// Bound both the live set and cumulative work, including sparse gaps.
	// Shrinking or deleting cannot buy more work within one replacement.
	cost := len(c.Data)
	if size-old > cost {
		cost = size - old
	}
	if size-old > maxFixtureImage-r.total || cost > r.remaining {
		return ErrBudget
	}
	r.remaining -= cost
	r.total += size - old
	if size > old {
		f.Data = append(f.Data, make([]byte, size-old)...)
	} else {
		f.Data = f.Data[:size]
	}
	if c.Action == WriteFile {
		copy(f.Data[offset:], c.Data)
	}
	r.live[c.Name] = f
	return nil
}
