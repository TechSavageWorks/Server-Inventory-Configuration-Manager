package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"strings"
	"testing"
)

func sampleFiles(t *testing.T) (FileSet, []FileChange, FileStop) {
	t.Helper()
	base := []FixtureFile{{"data", 4, []byte("abcdef")}, {"snapshot", 2, []byte("old")}}
	s, err := FreezeFiles("catalog", [16]byte{1}, FileStop{10, base})
	requireOK(t, err)
	base[0].Data[0] = 'X'
	base[1].Name = "renamed"
	changes := []FileChange{
		{11, WriteFile, "data", 4, 2, []byte("temporary")},
		{12, ResizeFile, "data", 4, 2, nil},
		{13, ResizeFile, "data", 4, 4, nil},
		{14, WriteFile, "data", 4, 5, []byte("yz")},
		{15, DeleteFile, "snapshot", 2, 0, nil},
		{16, CreateFile, "snapshot", 5, 0, nil},
		{17, CreateFile, "wal", 6, 0, nil},
		{18, WriteFile, "wal", 6, 0, []byte("0123")},
		{19, WriteFile, "wal", 6, 1, []byte("X")},
	}
	final := FileStop{19, []FixtureFile{
		{"data", 4, []byte("ab\x00\x00\x00yz")}, {"snapshot", 5, nil}, {"wal", 6, []byte("0X23")},
	}}
	return s, changes, final
}

func TestFileSetLifecycle(t *testing.T) {
	s, changes, stop := sampleFiles(t)
	ctx := context.Background()
	next, err := s.Replace(ctx, [16]byte{2}, changes, stop)
	requireOK(t, err)
	ids, seeds := next.Seeds()
	before, old := s.Seeds()
	a := next.Anchor()
	if a.Cursor != 19 || a.LastID != 6 || a.Parent != s.pin || a.History == [32]byte{} ||
		len(ids) != 2 || ids[0].Epoch == before[0].Epoch || ids[0].Epoch != ids[1].Epoch ||
		string(old[1]) != "abcdefold" || string(seeds[1]) != "ab\x00\x00\x00yz0X23" {
		t.Fatal("wrong replacement")
	}
	for i, id := range ids {
		if id.Seed.Cursor != 19 || id.Seed.Bytes != int64(len(seeds[i])) || id.Seed.Digest != sha256.Sum256(seeds[i]) {
			t.Fatal("seed mismatch")
		}
	}
	// Neither returned seed nor caller-owned data may alias the boundary.
	ids[0].Job = "other"
	seeds[0][0]++
	seeds[1][0]++
	stop.Files[0].Data[0]++
	again, images := next.Seeds()
	if again[0].Job != "catalog" || again[0].Seed.Digest != sha256.Sum256(images[0]) ||
		again[1].Seed.Digest != sha256.Sum256(images[1]) {
		t.Fatal("mutable seed")
	}
	stop.Files[0].Data[0]--
	// Both traces end at precisely the same files and absolute cursor.
	changes[0].Data[0]++
	fork, err := s.Replace(ctx, [16]byte{2}, changes, stop)
	requireOK(t, err)
	if fork.pin == next.pin || fork.anchor.History == a.History || !bytes.Equal(fork.images[1], images[1]) {
		t.Fatal("discarded overwritten history")
	}
	remove := []FileChange{
		{20, DeleteFile, "wal", 6, 0, nil},
		{21, DeleteFile, "data", 4, 0, nil},
		{22, DeleteFile, "snapshot", 5, 0, nil},
	}
	empty, err := next.Replace(ctx, [16]byte{3}, remove, FileStop{22, nil})
	requireOK(t, err)
	if empty.anchor.LastID != 6 || len(empty.files) != 0 || len(empty.images[1]) != 0 {
		t.Fatal("forgot deleted IDs or retained bytes")
	}
	create := []FileChange{{23, CreateFile, "wal", 6, 0, nil}}
	_, err = empty.Replace(ctx, [16]byte{4}, create, FileStop{23, []FixtureFile{{"wal", 6, nil}}})
	requireError(t, err, ErrSequence)
	create[0].ID = 7
	reborn, err := empty.Replace(ctx, [16]byte{4}, create, FileStop{23, []FixtureFile{{"wal", 7, nil}}})
	requireOK(t, err)
	if len(reborn.files) != 1 || len(reborn.images[1]) != 0 || bytes.Equal(reborn.images[0], empty.images[0]) {
		t.Fatal("absence confused with empty file")
	}
}

func TestFileSetRejectsBrokenEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func([]FileChange, *FileStop)
		want error
	}{
		{"missing-end", func(_ []FileChange, f *FileStop) { f.Cursor++ }, ErrSequence},
		{"duplicate-cursor", func(c []FileChange, _ *FileStop) { c[8].Cursor-- }, ErrSequence},
		{"absent", func(_ []FileChange, f *FileStop) { f.Files = f.Files[:2] }, ErrReconcile},
		{"duplicate", func(_ []FileChange, f *FileStop) { f.Files[1] = f.Files[2] }, ErrReconcile},
		{"unsorted", func(_ []FileChange, f *FileStop) { f.Files[1], f.Files[2] = f.Files[2], f.Files[1] }, ErrCheckpoint},
		{"cropped", func(_ []FileChange, f *FileStop) { f.Files[2].Data = f.Files[2].Data[:3] }, ErrReconcile},
		{"old-id", func(_ []FileChange, f *FileStop) { f.Files[1].ID = 2 }, ErrReconcile},
		{"stale-byte", func(_ []FileChange, f *FileStop) { f.Files[2].Data[1] = '1' }, ErrReconcile},
		{"new-file-stale-write", func(c []FileChange, _ *FileStop) { c[8].ID = 2 }, ErrSequence},
		{"create-on-existing", func(c []FileChange, _ *FileStop) { c[5].Name = "data" }, ErrSequence},
		{"delete-offset", func(c []FileChange, _ *FileStop) { c[4].Offset = 1 }, ErrPayload},
		{"resize-with-data", func(c []FileChange, _ *FileStop) { c[2].Data = []byte("x") }, ErrPayload},
		{"bad-offset", func(c []FileChange, _ *FileStop) { c[0].Offset = math.MaxInt64 }, ErrPayload},
		{"negative", func(c []FileChange, _ *FileStop) { c[0].Offset = -1 }, ErrPayload},
		{"empty-write", func(c []FileChange, _ *FileStop) { c[0].Data = nil }, ErrPayload},
		{"overflow", func(c []FileChange, _ *FileStop) { c[0].Offset = maxFixtureImage }, ErrBudget},
		{"unknown", func(c []FileChange, _ *FileStop) { c[4].Action = 255 }, ErrPayload},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, changes, stop := sampleFiles(t)
			tc.edit(changes, &stop)
			bad, err := s.Replace(context.Background(), [16]byte{2}, changes, stop)
			requireError(t, err, tc.want)
			if bad.pin != [32]byte{} || string(s.images[1]) != "abcdefold" {
				t.Fatal("partial replacement")
			}
		})
	}
}

func TestFileSetBounds(t *testing.T) {
	op := [16]byte{1}
	for _, name := range []string{"", ".", "..", "../next", "a/b", "a\\b", "A", "file.", "x:y", "a\x00", strings.Repeat("a", 129)} {
		_, err := FreezeFiles("job", op, FileStop{Files: []FixtureFile{{name, 1, nil}}})
		requireError(t, err, ErrCheckpoint)
	}
	for _, f := range [][]FixtureFile{
		{{"a", 0, nil}}, {{"a", 1, nil}, {"b", 1, nil}}, {{"a", 1, nil}, {"a", 2, nil}},
	} {
		_, err := FreezeFiles("job", op, FileStop{Files: f})
		requireError(t, err, ErrCheckpoint)
	}
	_, err := FreezeFiles("job", [16]byte{}, FileStop{})
	requireError(t, err, ErrCheckpoint)
	_, err = FreezeFiles("", op, FileStop{})
	requireError(t, err, ErrStream)
	_, err = FreezeFiles("job", op, FileStop{Cursor: math.MaxUint64})
	requireError(t, err, ErrCheckpoint)
	var full []FixtureFile
	for i := 1; i <= maxSetFiles; i++ {
		full = append(full, FixtureFile{fmt.Sprintf("f%02d", i), uint64(i), nil})
	}
	s, err := FreezeFiles("job", op, FileStop{Files: full})
	requireOK(t, err)
	ctx := context.Background()
	second := [16]byte{2}
	_, err = s.Replace(ctx, second, []FileChange{{1, CreateFile, "new", 65, 0, nil}}, FileStop{Cursor: 1})
	requireError(t, err, ErrBudget)
	_, err = s.Replace(ctx, second, make([]FileChange, maxSetChanges+1), FileStop{})
	requireError(t, err, ErrBudget)
	_, err = s.Replace(ctx, op, nil, FileStop{})
	requireError(t, err, ErrCheckpoint)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = s.Replace(canceled, second, nil, FileStop{})
	requireError(t, err, context.Canceled)

	// Deletion and truncation cannot refund the replay work budget.
	grow := []FileChange{
		{1, ResizeFile, "f01", 1, maxFixtureImage, nil},
		{2, ResizeFile, "f01", 1, 0, nil},
		{3, ResizeFile, "f02", 2, maxFixtureImage, nil},
		{4, DeleteFile, "f02", 2, 0, nil},
		{5, ResizeFile, "f01", 1, 1, nil},
	}
	_, err = s.Replace(ctx, second, grow, FileStop{Cursor: 5})
	requireError(t, err, ErrBudget)
}
