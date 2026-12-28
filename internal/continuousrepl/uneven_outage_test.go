//go:build simm_repl_lab

package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

// One synthetic journal carries all the pages, another carries just the
// digest of the completed batch and a third holds a read-only page count.
// The child exits after the target syncs but before the source sees its
// reply. No real volumes, transport or driver participate in this test.
func TestLabUnevenVolumeRecovery(t *testing.T) {
	const cycles, pages, size = 24, 64, 4096
	const payload, delivery = size + 4, 8
	const frame = payload + frameHeader
	const child = "SIMM_TEST_UNEVEN_EXIT"
	image := make([]byte, pages*size)
	if value := os.Getenv(child); value != "" {
		cut, err := strconv.Atoi(value)
		requireOK(t, err)
		if cut != 1 && cut != pages/2 && cut != pages {
			t.Fatal("unexpected interruption position")
		}
		data := measured(t, 701, image)
		data.Volume = "pages"
		q := resumeBuffered(t, ".", data)
		d, err := OpenTarget(".", data)
		requireOK(t, err)
		keep(t, d)
		_, err = q.Drain(context.Background(), func(_ context.Context, r Record) ([]byte, error) {
			raw, err := apply(t, d, r).MarshalBinary()
			requireOK(t, err)
			cut--
			if cut == 0 {
				// Keep an independent witness for the test supervisor.
				// The sender never receives this reply.
				sum := sha256.Sum256(raw)
				_, err = os.Stdout.Write(sum[:])
				requireOK(t, err)
				os.Exit(42)
			}
			return raw, nil
		})
		t.Fatalf("missed interruption: %v", err)
	}

	var f frozenAccounts
	for i, seed := range [][]byte{image, make([]byte, sha256.Size), {pages}} {
		id := measured(t, uint64(701+100*i), seed)
		id.Volume = []string{"pages", "summary", "layout"}[i]
		dir := t.TempDir()
		q := newBuffered(t, dir, id, delivery*frame, (pages-delivery)*frame)
		d, err := CreateTarget(dir, id, []int64{cycles * pages * frame, cycles * (4 + sha256.Size + frameHeader), frame}[i])
		requireOK(t, err)
		keep(t, d)
		proof, err := d.InstallSeed(id, bytes.NewReader(seed))
		requireOK(t, err)
		requireOK(t, q.ConfirmSeed(proof))
		f.dirs = append(f.dirs, dir)
		f.sources = append(f.sources, q)
		f.targets = append(f.targets, d)
		f.refs = append(f.refs, FrozenFixture{Tip: id.Boundary(), ImageDigest: sha256.Sum256(seed)})
	}
	var generation uint64
	setPause := func(paused bool) {
		t.Helper()
		generation++
		for i, m := range f.refs {
			requireOK(t, f.sources[i].SetPaused(m.Tip.Stream, generation, paused))
			requireOK(t, f.targets[i].SetPaused(m.Tip.Stream, generation, paused))
			f.refs[i].PauseGeneration = generation
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	summary := func() {
		t.Helper()
		r, err := f.sources[1].Next()
		requireOK(t, err)
		requireOK(t, f.sources[1].Acknowledge(apply(t, f.targets[1], r)))
	}
	validate := func(v [][]byte) error {
		if len(v) != 3 || !bytes.Equal(v[2], []byte{pages}) || !bytes.Equal(v[0], image) {
			return ErrReconcile
		}
		digest := sha256.Sum256(v[0])
		if !bytes.Equal(v[1], digest[:]) {
			return ErrReconcile
		}
		return nil
	}
	exe, err := os.Executable()
	requireOK(t, err)
	content := rand.New(rand.NewSource(909))
	setPause(true)
	for cycle := 0; cycle < cycles; cycle++ {
		cut := []int{1, pages / 2, pages}[cycle%3]
		first := cycle%2 == 0
		q := f.sources[0]
		for page := 0; page < pages; page++ {
			// Write each page once, varying its location in the stream.
			off := ((17*page + cycle) % pages) * size
			block := image[off : off+size]
			_, err := content.Read(block)
			requireOK(t, err)
			patch := append(binary.BigEndian.AppendUint32(nil, uint32(off)), block...)
			f.refs[0].Tip = produce(t, q, f.refs[0].Tip, patch)
			if page+1 == delivery {
				requireOK(t, q.CatchUp())
			}
		}
		digest := sha256.Sum256(image)
		f.refs[0].ImageDigest = digest
		f.refs[1].ImageDigest = sha256.Sum256(digest[:])
		f.refs[1].Tip = produce(t, f.sources[1], f.refs[1].Tip, append(make([]byte, 4), digest[:]...))
		requireOK(t, f.sources[1].CatchUp())
		full, err := q.Backlog()
		requireOK(t, err)
		if !full.Paused || full.Capture.StoredBytes != (pages-delivery)*frame || full.Delivery.StoredBytes != delivery*frame ||
			full.Records() != pages || full.PayloadBytes() != pages*payload {
			t.Fatal("wrong full batch")
		}
		setPause(false)
		if first {
			summary()
		}
		requireOK(t, q.Close())
		requireOK(t, f.targets[0].Close())
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLabUnevenVolumeRecovery$")
		cmd.Dir = f.dirs[0]
		cmd.Env = append(os.Environ(), child+"="+strconv.Itoa(cut))
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 42 || len(out) != sha256.Size {
			t.Fatalf("unexpected child exit %v with %d witness bytes", err, len(out))
		}

		start := time.Now()
		f.reopen(t)
		setPause(true)
		left := uint64(pages - cut + 1)
		want := []uint64{left, 1, 0}
		if first {
			want[1] = 0
		}
		for i, count := range want {
			s, err := f.sources[i].Backlog()
			requireOK(t, err)
			if s.Head != f.refs[i].Tip || !s.Paused || s.PauseGeneration != generation || s.Records() != count ||
				s.PayloadBytes() != int64(count)*[]int64{payload, 4 + sha256.Size, 0}[i] {
				t.Fatalf("cycle %d member %d backlog %+v", cycle, i, s)
			}
		}
		g, err := NewFrozenGroup(f.refs)
		requireOK(t, err)
		requireError(t, g.Inspect(f.sources, f.targets, func([][]byte) error {
			t.Fatal("recovery before durable source confirmation")
			return nil
		}), ErrSequence)
		if first && cut == pages {
			// Every target byte is present, but the final reply is still missing.
			requireOK(t, g.InspectTargets(f.targets, validate))
		} else {
			requireError(t, g.CheckTargets(f.targets), ErrSequence)
		}
		setPause(false)
		target := f.targets[0]
		before := progress(t, target.journal)
		if before.Applied != uint64(cycle*pages+cut) {
			t.Fatal("wrong durable interruption point")
		}
		retried := false
		stats, err := f.sources[0].DrainPaced(ctx, 256<<10, func(_ context.Context, r Record) ([]byte, error) {
			raw, err := apply(t, target, r).MarshalBinary()
			requireOK(t, err)
			if !retried {
				sum := sha256.Sum256(raw)
				if r.Sequence != before.Applied || !bytes.Equal(out, sum[:]) || progress(t, target.journal) != before {
					t.Fatal("retry changed the receipt or the receiver")
				}
				retried = true
			}
			return raw, nil
		})
		requireOK(t, err)
		if !retried || stats.InitialBacklog != left || stats.ConfirmedRecords != left || stats.ConfirmedBytes != left*payload ||
			stats.AttemptedBytes != stats.ConfirmedBytes || stats.FinalBacklog != 0 {
			t.Fatal("incomplete page recovery")
		}
		if !first {
			summary()
		}
		setPause(true)
		f.reopen(t)
		f.checkBacklog(t, -1)
		requireError(t, g.CheckSources(f.sources), ErrPaused)
		g, err = NewFrozenGroup(f.refs)
		requireOK(t, err)
		requireOK(t, g.Inspect(f.sources, f.targets, validate))
		t.Logf("cycle=%d summary_first=%t lost=%d pending=%d bytes=%d recovery_ns=%d", cycle+1, first, cut, left, stats.ConfirmedBytes, time.Since(start).Nanoseconds())
	}
}
