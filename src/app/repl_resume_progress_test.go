package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func transferFixture(t *testing.T, size int64, owed []vmCopyRange) *replPassWriter {
	t.Helper()
	store, err := newReplTrackStore(t.TempDir(), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	p := &replPassRecord{Disk: "0", Started: time.Now().UTC(), Incremental: owed != nil, Owed: owed,
		Volumes: map[string]replVolumeTrack{"abc": {JournalID: 9, Mark: 53, ClusterSize: 4096, Clusters: size / 4096}},
		Layout:  map[string]replPassVolume{"abc": {Length: size, Digest: replVolumeProof([]byte{1}, []uint64{4})}},
	}
	return &replPassWriter{pass: p, identity: "target-alpha", store: store, log: func(s string) { t.Log(s) }}
}

func TestInterruptedIncrementalCopyResumesAfterTwoDisconnects(t *testing.T) {
	const chunk = 1 << 20
	const size = 14 * chunk
	ctx := context.Background()
	data := vmTestDiskBytes(size)
	target := filepath.Join(t.TempDir(), "disks.vhdx")
	source := &vmBytesSource{data: data, name: "source-disk"}
	if _, err := vmCopyDisk(ctx, source, target, vmCopyOptions{ChunkSize: chunk, Verify: true}); err != nil {
		t.Fatal(err)
	}
	owed := []vmCopyRange{{2 * chunk, chunk}, {5 * chunk, chunk}, {9 * chunk, chunk}, {11 * chunk, chunk}}
	w := transferFixture(t, size, owed)
	for _, r := range owed {
		data[r.Start+1024] ^= 1
	}
	original := w.pass.Started
	for i, stop := range []int64{3 * chunk, 6 * chunk} {
		wave, cancel := context.WithCancel(ctx)
		ranges := w.pass.pending()
		if i > 0 {
			ranges = append(ranges, vmCopyRange{chunk, chunk})
		}
		_, err := vmCopyDisk(wave, source, target, vmCopyOptions{ChunkSize: chunk, resume: w, Ranges: ranges, checkpointEachChunk: true, Progress: func(p vmCopyProgress) {
			if p.SavedBytes >= stop {
				cancel()
			}
		}})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("did not interrupt pass %d: %v", i, err)
		}
		pass := w.store.LoadPass("0")
		if !pass.valid(size) || pass.Offset < stop || !pass.Started.Equal(original) {
			t.Fatalf("bad checkpoint %+v", pass)
		}
		w = &replPassWriter{store: w.store, pass: pass, identity: w.identity, log: w.log}
		// Journal entries after the first snapshot are replayed even if they
		// precede a checkpoint. Old changes at chunks 2 and 5 are already safe.
		data[chunk+201] ^= byte(i + 1)
	}
	before := w.pass.Offset
	ranges := append(w.pass.pending(), vmCopyRange{chunk, chunk})
	reader := &vmCountingSource{vmCopySource: source}
	out, err := vmCopyDisk(ctx, reader, target, vmCopyOptions{ChunkSize: chunk, resume: w, Ranges: ranges, Verify: true})
	if err != nil {
		t.Fatal(err)
	}
	if !out.State.Verified || out.Progress.ResumeAt != before || !out.Progress.TrackedResume || out.Progress.ResumeFailed || reader.read != 3*chunk || out.Progress.PlannedRead != reader.read || out.Progress.SavedRead != reader.read {
		t.Fatalf("read %d, progress %+v", reader.read, out.Progress)
	}
	if !bytes.Equal(vmReadVHDX(t, target), data) {
		t.Fatal("missed a changed or pending chunk")
	}
	t.Logf("verified %d bytes after two disconnects, read %d bytes to finish", size, reader.read)
}

func TestInterruptedCopyAtLastWriteDoesNotPublishRecoveryPoint(t *testing.T) {
	const chunk = 1 << 20
	target := filepath.Join(t.TempDir(), "paused.vhdx")
	source := &vmBytesSource{data: vmTestDiskBytes(8 * chunk), name: "original"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := vmCopyDisk(ctx, source, target, vmCopyOptions{ChunkSize: chunk, checkpointEachChunk: true, Progress: func(p vmCopyProgress) {
		if p.SavedBytes == 8*chunk {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation before Finish, got %v", err)
	}
	state, err := loadVMCopyState(target)
	if err != nil || state.Complete || state.Verified {
		t.Fatalf("paused pass was published: state=%+v err=%v", state, err)
	}
	out, err := vmCopyDisk(context.Background(), source, target, vmCopyOptions{ChunkSize: chunk, Verify: true})
	if err != nil || !out.State.Verified || out.Progress.BytesWritten != 0 || !bytes.Equal(vmReadVHDX(t, target), source.data) {
		t.Fatalf("resume after the final write: %+v, %v", out, err)
	}
}

func TestInterruptedCopyRechecksChangedTargetAndOldTrackingBase(t *testing.T) {
	const chunk = 1 << 20
	const size = 8 * chunk
	ctx := context.Background()
	target := filepath.Join(t.TempDir(), "target.vhdx")
	data := vmTestDiskBytes(size)
	source := &vmBytesSource{data: data, name: "source"}
	seed, err := vmCopyDisk(ctx, source, target, vmCopyOptions{ChunkSize: chunk})
	if err != nil {
		t.Fatal(err)
	}
	w := transferFixture(t, size, nil)
	if !w.save(&seed.State, 4*chunk) {
		t.Fatal("save checkpoint")
	}
	hold := *w.pass
	for _, what := range []string{"job", "mapping", "serial", "size", "thumbprint", "address", "tracking", "layout", "work", "receiver", "chunk", "unbound"} {
		t.Run(what, func(t *testing.T) {
			st := vmCopyStateClone(&seed.State)
			p := hold
			spec := replJobSpec{ID: "job"}
			disk := replDiskMap{Source: "0", Target: "map.vhdx", Size: size}
			base := replResumeIdentity(spec, disk)
			p.Proof = p.proof(base, st)
			switch what {
			case "job":
				spec.ID = "another"
			case "mapping":
				disk.Target = "new.vhdx"
			case "serial":
				disk.Serial = "new medium"
			case "size":
				disk.Size++
			case "thumbprint":
				spec.Receiver.Thumbprint = "changed"
			case "address":
				spec.Receiver.Address = "elsewhere"
			case "tracking":
				p.Volumes = map[string]replVolumeTrack{"abc": {Mark: 54}}
			case "layout":
				p.Layout = map[string]replPassVolume{"abc": {Start: 1, Length: size - 1, Digest: p.Layout["abc"].Digest}}
			case "work":
				p.Owed = []vmCopyRange{{1, 1}}
			case "receiver":
				st.Hashes[2] = "changed"
			case "chunk":
				st.ChunkSize *= 2
			case "unbound":
				p.Proof = ""
			}
			if p.valid(size) && p.proof(replResumeIdentity(spec, disk), st) == p.Proof {
				t.Fatalf("trusted obsolete %s", what)
			}
		})
	}
	w.identity = "second target"
	data[1000] ^= 12
	out, err := vmCopyDisk(ctx, source, target, vmCopyOptions{ChunkSize: chunk, resume: w, Ranges: []vmCopyRange{{4 * chunk, 4 * chunk}}, Verify: true})
	if err != nil || !out.State.Verified || out.Progress.ResumeAt != 0 || !out.Progress.ResumeFailed || out.Progress.BytesRead != size || out.Progress.BytesWritten != chunk {
		t.Fatalf("wrong fallback: %v, %+v", err, out)
	}
	if w.store.LoadPass("0") != nil {
		t.Fatal("kept stale checkpoint")
	}
}

func TestIncrementalProgressCountsReceiverCheckpointsAndNeverUsesPrimaryForAnotherTarget(t *testing.T) {
	var meter replTransferMeter
	now := time.Unix(10000, 0)
	p := vmCopyProgress{PlannedRead: 1000}
	if first := meter.sample(p, now, false); first.RateKnown || first.Remaining != 1000 {
		t.Fatal(first)
	}
	p.BytesRead, p.BytesSent, p.SavedRead, p.SavedBytes, p.ResumeSaved = 600, 80, 300, 4096, true
	live := meter.sample(p, now.Add(2*time.Second), false)
	if !live.RateKnown || live.ReadRate != 300 || live.SendRate != 40 || live.Remaining != 400 || live.Confirmed != 300 || live.Checkpoint != 4096 {
		t.Fatal(live)
	}
	p.BytesRead, p.VerifyTotalBytes, p.VerifyBytes = 1000, 2345, 100
	verify := meter.sample(p, now.Add(4*time.Second), false)
	if verify.RateKnown || verify.VerifyTotal != 2345 || verify.VerifyBytes != 100 || verify.Remaining != 0 {
		t.Fatal(verify)
	}
	done := meter.sample(p, now.Add(6*time.Second), true)
	if !done.Complete || done.Checkpoint != 0 || live.ReadRate != 300 {
		t.Fatal(done)
	}
	disks := &replOpenedDisks{Ranges: map[string][]vmCopyRange{"0": {{128, 64}}, "1": {{0, 4096}}}, ResumeDisks: map[string]bool{"0": true}}
	secondary := disks.otherRanges()
	if secondary["0"] != nil || len(secondary["1"]) != 1 || disks.Ranges["0"] == nil {
		t.Fatal(secondary)
	}
}

type repairSink struct {
	vmCopySink
	indexes []int
}

func (s *repairSink) Write(index int, data []byte, hash string) (int64, error) {
	s.indexes = append(s.indexes, index)
	return int64(len(data)), nil
}

func TestReceiverReconnectRepairsOnlyMissingChunksAndRefusesChangedSource(t *testing.T) {
	data := bytes.Repeat([]byte{'x'}, 8*512)
	source := &vmBytesSource{data: data, name: "disk"}
	state := &vmCopyState{Source: "disk", Size: int64(len(data)), ChunkSize: 512}
	for i := 0; i < len(data); i += 512 {
		h := sha256.Sum256(data[i : i+512])
		state.Hashes = append(state.Hashes, hex.EncodeToString(h[:]))
	}
	held := vmCopyStateClone(state)
	held.Hashes[3] = ""
	held.Hashes[7] = "wrong"
	sink := &repairSink{}
	p := vmCopyProgress{}
	if err := vmRepairDropped(context.Background(), source, state, held, sink, &p, vmCopyOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(sink.indexes) != 2 || sink.indexes[0] != 3 || sink.indexes[1] != 7 || p.ExtraRead != 1024 || p.BytesRead != 0 {
		t.Fatal(sink.indexes, p)
	}
	data[3*512] ^= 1
	if err := vmRepairDropped(context.Background(), source, state, held, sink, &p, vmCopyOptions{}); err == nil || len(sink.indexes) != 2 {
		t.Fatal("accepted a different snapshot")
	}
}

func TestIncompleteCheckpointCannotClaimResume(t *testing.T) {
	w := transferFixture(t, 2048, nil)
	if err := os.Mkdir(w.store.dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(w.store.passPath("0"), 0700); err != nil {
		t.Fatal(err)
	}
	st := &vmCopyState{Source: "src", Size: 2048, ChunkSize: 512, Hashes: []string{"1", "2", "3", "4"}}
	if w.save(st, 1024) || w.pass.Offset != 0 || !w.failed {
		t.Fatal("unwritten progress was trusted")
	}
}

// Vary the chunk size, partial tail, writes around the cursor and whether
// this is an initial or incremental pass. Each case uses an isolated VHDX.
// Eight cases cover all combinations and the longer run varies positions.
func TestInterruptedCopyRestartMatrix(t *testing.T) {
	const block int64 = 1 << 20
	ctx := context.Background()
	var total, finalRead int64
	var fallbacks, stops int
	cases := 64
	if testing.Short() {
		cases = 8
	}
	for i := 0; i < cases; i++ {
		i := i
		t.Run(fmt.Sprintf("seed-%d", i+6001), func(t *testing.T) {
			r := rand.New(rand.NewSource(int64(i + 6001)))
			chunk := block >> uint(i%3)
			size := int64(9+r.Intn(12)) * chunk
			if i%4 != 0 {
				size += int64(1+r.Intn(63)) * 512
			}
			data := make([]byte, size)
			r.Read(data[:chunk+80])
			r.Read(data[4*chunk-21 : 6*chunk])
			r.Read(data[size-1536:])
			source := &vmBytesSource{data: data, name: "temp-vhdx-test"}
			target := filepath.Join(t.TempDir(), "sim.vhdx")
			inc := i%2 == 0
			var owed []vmCopyRange
			if inc {
				if _, err := vmCopyDisk(ctx, source, target, vmCopyOptions{ChunkSize: chunk, Verify: true}); err != nil {
					t.Fatal(err)
				}
				// Short unaligned ranges spanning chunk boundaries and the partial tail.
				for _, position := range []int64{30, 2*chunk - 7, chunk*5 - 201, 7*chunk + 20, size - 300} {
					rng := vmCopyRange{Start: position, Length: 300}
					owed = append(owed, rng)
					r.Read(data[position : position+300])
				}
			}
			w := transferFixture(t, size, owed)
			var newer []vmCopyRange
			getRanges := func() []vmCopyRange {
				if inc {
					return replMergeRanges(append(w.pass.pending(), newer...))
				}
				if w.pass.Offset == 0 {
					return nil
				}
				return replResumeRanges(0, size, w.pass.Offset, append([]vmCopyRange{}, newer...))
			}
			for pause := 0; pause < 2; pause++ {
				stop := int64(1+pause*4+r.Intn(2)) * chunk
				wave, cancel := context.WithCancel(ctx)
				_, err := vmCopyDisk(wave, source, target, vmCopyOptions{ChunkSize: chunk, resume: w, Ranges: getRanges(), checkpointEachChunk: true, Progress: func(p vmCopyProgress) {
					if p.SavedBytes >= stop {
						cancel()
					}
				}})
				cancel()
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("interruption %d: %v", pause, err)
				}
				stops++
				rec := w.store.LoadPass("0")
				if !rec.valid(size) || rec.Offset < stop || rec.Incremental != inc {
					t.Fatal("not durable", rec)
				}
				w = &replPassWriter{store: w.store, pass: rec, identity: w.identity, log: w.log}
				// Simultaneous changes behind and in front of the durable cursor.
				behind := r.Int63n(rec.Offset - 4096)
				ahead := size - 4096 - r.Int63n(2*chunk)
				for _, start := range []int64{behind, ahead, rec.Offset - 2048} {
					if start+4096 > size {
						continue
					}
					r.Read(data[start : start+4096])
					newer = append(newer, vmCopyRange{start, 4096})
				}
			}
			// A different verified target record forces a fresh comparison even
			// if the job, receiver, source and saved cursor themselves still match.
			broken := i%8 == 0 || i%8 == 1
			if broken {
				other := append([]byte(nil), data...)
				other[15] ^= 0x77
				other[size-20] ^= 0x39
				if _, err := vmCopyDisk(ctx, &vmBytesSource{data: other, name: source.name}, target, vmCopyOptions{ChunkSize: chunk, Verify: true}); err != nil {
					t.Fatal(err)
				}
				fallbacks++
			}
			out, err := vmCopyDisk(ctx, source, target, vmCopyOptions{ChunkSize: chunk, resume: w, Ranges: getRanges(), Verify: true})
			if err != nil {
				t.Fatal(err)
			}
			if broken != out.Progress.ResumeFailed || broken && out.Progress.BytesRead != size {
				t.Fatal("unexpected reuse", broken, out.Progress)
			}
			if !out.State.Verified || !bytes.Equal(data, vmReadVHDX(t, target)) {
				t.Fatal("finished disk differs from source")
			}
			total += size
			finalRead += out.Progress.BytesRead
		})
	}
	t.Logf("verified disks=%d disconnects=%d target replacements=%d size=%d final read=%d", cases, stops, fallbacks, total, finalRead)
}

// Rule 427: a stop in the middle of a write costs that write, not a whole
// comparison. A chunk that changed on the copy and is not read again still does.
func TestAStopDuringAWriteKeepsThePassesPlace(t *testing.T) {
	const chunk, size = 1 << 20, 12 << 20
	state := &vmCopyState{Source: "source-disk", Size: size, ChunkSize: chunk, Hashes: make([]string, 12)}
	for i := range state.Hashes {
		state.Hashes[i] = fmt.Sprintf("%064x", i)
	}
	w := transferFixture(t, size, []vmCopyRange{{2 * chunk, chunk}, {5*chunk + 4096, 4096}, {9 * chunk, chunk}})
	if !w.save(state, 3*chunk) {
		t.Fatal("not saved")
	}
	change := func(index int) *vmCopyState {
		c := *state
		c.Hashes = append([]string{}, state.Hashes...)
		c.Hashes[index] = fmt.Sprintf("%064x", 999)
		return &c
	}
	for index, want := range map[int]bool{5: true, 9: true, 2: false, 4: false, 7: false, 11: false} {
		if w.pass.proves(w.identity, change(index)) != want {
			t.Fatalf("chunk %d: want %v", index, want)
		}
	}
	// What an earlier version saved still counts, as strictly as it did.
	old := *w.pass
	old.Proof = old.proofAs("pass-v2", w.identity, state)
	if !old.proves(w.identity, state) || old.proves(w.identity, change(5)) {
		t.Fatal("the older form")
	}
}
