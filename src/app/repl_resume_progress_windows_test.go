//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type interruptedJournalReader struct {
	*snapFake
	offsets []int64
}

func (r *interruptedJournalReader) SnapFileAt(ctx context.Context, id, rel string, offset, size int64, modified time.Time, hashes []byte, header func(replSnapStreamMeta), write func(int64, []byte) error) (replSnapStreamMeta, error) {
	r.offsets = append(r.offsets, offset)
	f, err := os.Open(filepath.Join(r.root, rel))
	if err != nil {
		return replSnapStreamMeta{}, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return replSnapStreamMeta{}, err
	}
	if offset > 0 && (stat.Size() != size || !stat.ModTime().Equal(modified)) {
		return replSnapStreamMeta{}, errors.New("stale file version")
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return replSnapStreamMeta{}, err
	}
	rec := httptest.NewRecorder()
	replSnapStreamAt(rec, f, stat, offset, int(offset/replSnapChunk), hashes, true)
	return replSnapReadStreamAt(rec.Result(), header, func(at int64, chunk []byte) error {
		if err := write(at, chunk); err != nil {
			return err
		}
		if len(r.offsets) == 1 {
			return io.ErrUnexpectedEOF
		}
		return nil
	})
}

func TestIncrementalFileResumesInsideScheduledJournalPass(t *testing.T) {
	src, dst, cache := t.TempDir(), t.TempDir(), t.TempDir()
	for _, root := range []string{src, dst} {
		f, err := os.Create(filepath.Join(root, "ledger.dat"))
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Truncate(64 << 20); err != nil {
			t.Fatal(err)
		}
		if root == src {
			for _, n := range []int64{0, 24 << 20} {
				if _, err = f.WriteAt([]byte("row changed"), n); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var progress []vsSnapProgress
	s := vsSelection{files: []vsChange{{"ledger.dat", 1, false}}, cacheRoot: cache, progress: func(p vsSnapProgress) { progress = append(progress, p) }}
	reader := &interruptedJournalReader{snapFake: &snapFake{root: src}}
	run := func() (vsDeltaCounts, error) {
		return vsApplySelection(context.Background(), reader, src, vsPair{Letter: "D", Dest: dst}, s, false, func(context.Context, []string) (vsRobocopySummary, error) {
			return vsRobocopySummary{}, errors.New("unexpected whole-file copy")
		})
	}
	if _, err := run(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("first transfer %v", err)
	}
	progress = nil
	counts, err := run()
	if err != nil || len(reader.offsets) != 2 || reader.offsets[1] != replSnapChunk || counts.wire != replSnapChunk || counts.bytes != 64<<20 {
		t.Fatalf("resumed at %v, totals %+v, err %v", reader.offsets, counts, err)
	}
	if len(progress) < 2 || progress[0].ResumedAt != replSnapChunk || progress[len(progress)-1].Payload != replSnapChunk || progress[len(progress)-1].Sent != 64<<20-replSnapChunk {
		t.Fatalf("work vs network: %+v", progress)
	}
	hash := func(root string) []byte {
		f, err := os.Open(filepath.Join(root, "ledger.dat"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		h := sha256.New()
		if _, err = io.Copy(h, f); err != nil {
			t.Fatal(err)
		}
		return h.Sum(nil)
	}
	if !bytes.Equal(hash(src), hash(dst)) {
		t.Fatal("different data after a journal interruption")
	}
	if vsCheckpointDir(cache, "source", "destination") == vsCheckpointDir(cache, "source", "new") || vsCheckpointDir(cache, "source", "") != "" {
		t.Fatal("checkpoint scope")
	}
}

func TestIncrementalTrackingBaseSavedOnlyAfterReceiverConfirmation(t *testing.T) {
	store, err := newReplTrackStore(t.TempDir(), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	v := &replTrackedVolume{key: "abc", mark: replMark{ID: 19, Next: 87}, start: 512, length: 1536, bitmap: []byte{3}, locations: []uint64{1, 6}, track: replVolumeTrack{ClusterSize: 512, Clusters: 3}}
	w := replNewPass(store, "0", time.Now(), []*replTrackedVolume{v}, []vmCopyRange{{512, 1536}}, true, 2048, func(s string) { t.Log(s) })
	w.identity = "fixture"
	st := &vmCopyState{Source: "src", Size: 2048, ChunkSize: 512, Hashes: []string{"1", "2", "3", "4"}}
	if store.LoadPass("0") != nil || !w.save(st, 1024) {
		t.Fatal("checkpoint")
	}
	p := store.LoadPass("0")
	if !p.valid(2048) || p.Layout["abc"].Start != 512 || p.Layout["abc"].Digest != replVolumeProof(v.bitmap, v.locations) || p.Volumes["abc"].Mark != 87 || p.proof(w.identity, st) != p.Proof {
		t.Fatal(p)
	}
	if len(p.pending()) != 1 || p.pending()[0].Start != 1024 || p.pending()[0].Length != 1024 {
		t.Fatal(p.pending())
	}
	v.locations[0]++
	if replVolumeProof(v.bitmap, v.locations) == p.Layout["abc"].Digest {
		t.Fatal("missed changed tracking file")
	}
}
