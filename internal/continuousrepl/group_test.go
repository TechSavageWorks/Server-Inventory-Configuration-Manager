package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

func groupPair(t *testing.T, capacity, history int64) (string, Stream, *BufferedSource, *Target) {
	t.Helper()
	dir := t.TempDir()
	id, _ := selectorIDs(t)
	b := newBuffered(t, dir, id, capacity, 8192)
	dst, err := CreateTarget(dir, id, history)
	requireOK(t, err)
	keep(t, dst)
	seed, err := dst.InstallSeed(id, bytes.NewBufferString("0000"))
	requireOK(t, err)
	requireOK(t, b.ConfirmSeed(seed))
	return dir, id, b, dst
}

func groupChanges(t *testing.T, b *BufferedSource, p Position, count int) Position {
	t.Helper()
	for count > 0 {
		n := count
		if n > MaxCaptureBatch {
			n = MaxCaptureBatch
		}
		sizes := make([]int, n)
		for i := range sizes {
			sizes[i] = 5
		}
		next, err := b.CaptureBatch(p, sizes, func(i int) ([]byte, error) {
			return []byte{0, 0, 0, 0, byte(p.Cursor - p.Stream.Seed.Cursor + uint64(i) + 1)}, nil
		})
		requireOK(t, err)
		p = next
		count -= n
	}
	return p
}

func groupPost(dst *Target) GroupSender {
	return func(_ context.Context, r []Record) ([]byte, error) {
		a, err := dst.ApplyGroup(r)
		if err != nil {
			return nil, err
		}
		return a.MarshalBinary()
	}
}

func verifyGroupImage(t *testing.T, dst *Target, want Position) {
	t.Helper()
	data, p, err := dst.FixtureImage()
	requireOK(t, err)
	if p != want || !bytes.Equal(data, []byte{byte(p.Cursor - p.Stream.Seed.Cursor), '0', '0', '0'}) {
		t.Fatalf("wrong group image %x at %d", data, p.Cursor)
	}
}

// groupChanges produces exactly five payload bytes per record. Check the
// two rings independently, including the header space and durable Pause.
func checkGroupBacklog(t *testing.T, b *BufferedSource, tip Position, captured, queued, generation uint64) {
	t.Helper()
	s, err := b.Backlog()
	requireOK(t, err)
	check := func(r RingBacklog, count uint64) bool {
		return r.Records == count && r.PayloadBytes == 5*int64(count) &&
			r.StoredBytes == (frameHeader+5)*int64(count) && r.StoredBytes <= r.CapacityBytes
	}
	if s.Head != tip || !check(s.Capture, captured) || !check(s.Delivery, queued) ||
		s.PauseGeneration != generation || s.Paused != (generation%2 == 1) {
		t.Fatalf("group backlog capture=%d delivery=%d pause=%d, expected %d/%d/%d", s.Capture.Records, s.Delivery.Records, s.PauseGeneration, captured, queued, generation)
	}
}

func TestDeliveryGroupLimits(t *testing.T) {
	for _, tc := range []struct {
		name          string
		capacity      int64
		count, groups int
	}{
		{"wrap", 2*(frameHeader+5) + 17, 11, 6},
		{"one", frameHeader + 5, 8, 8},
		{"exact", 8192, MaxDeliveryGroup, 1},
		{"extra", 8192, 2*MaxDeliveryGroup + 1, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, id, b, dst := groupPair(t, tc.capacity, 1<<16)
			tip := groupChanges(t, b, id.Boundary(), tc.count)
			checkGroupBacklog(t, b, tip, uint64(tc.count), 0, 0)
			data, source, input := &faultFile{journalFile: dst.file}, &faultFile{journalFile: b.file}, &faultFile{journalFile: b.input.file}
			dst.file, b.file, b.input.file = data, source, input
			calls := 0
			var cursor uint64
			n, err := b.DrainGroups(context.Background(), func(ctx context.Context, g []Record) ([]byte, error) {
				if len(g) == 0 || len(g) > MaxDeliveryGroup || g[0].Sequence != cursor+1 {
					t.Fatal("bad group shape")
				}
				calls++
				cursor += uint64(len(g))
				checkGroupBacklog(t, b, tip, uint64(tc.count)-cursor, uint64(len(g)), 0)
				return groupPost(dst)(ctx, g)
			})
			requireOK(t, err)
			if n != uint64(tc.count) || calls != tc.groups || data.syncs != 3*calls || source.syncs != 1+3*calls || input.syncs != calls {
				t.Fatalf("records=%d groups=%d syncs=%d/%d/%d", n, calls, data.syncs, source.syncs, input.syncs)
			}
			t.Logf("%d records, %d groups, %d journal syncs during delivery", n, calls, data.syncs+source.syncs+input.syncs)
			verifyGroupImage(t, dst, tip)
			requireOK(t, b.Close())
			requireOK(t, dst.Close())
			b = resumeBuffered(t, dir, id)
			dst, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
			n, err = b.DrainGroups(context.Background(), groupPost(dst))
			requireOK(t, err)
			if n != 0 {
				t.Fatal("reopened a delivered prefix")
			}
			checkGroupBacklog(t, b, tip, 0, 0, 0)
			verifyGroupImage(t, dst, tip)
		})
	}
}

func TestDeliveryGroupRetry(t *testing.T) {
	for _, mode := range []string{"lost", "early-proof", "cancel", "pause", "pause-resume", "changed", "advance"} {
		t.Run(mode, func(t *testing.T) {
			dir, id, b, dst := groupPair(t, 4096, 4096)
			tip := groupChanges(t, b, id.Boundary(), 5)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var raw []byte
			want := io.ErrUnexpectedEOF
			n, err := b.DrainGroups(ctx, func(c context.Context, g []Record) ([]byte, error) {
				if len(g) != 5 {
					t.Fatal("wrong first group")
				}
				proof, err := groupPost(dst)(c, g)
				requireOK(t, err)
				raw = bytes.Clone(proof)
				tip = groupChanges(t, b, tip, 2)
				checkGroupBacklog(t, b, tip, 2, 5, 0)
				switch mode {
				case "lost":
					return nil, want
				case "pause", "pause-resume":
					requireOK(t, b.SetPaused(id, 1, true))
					if mode == "pause-resume" {
						requireOK(t, b.SetPaused(id, 2, false))
					}
					want = ErrPaused
				case "early-proof":
					want = ErrPayload
					return g[2].receipt().MarshalBinary()
				case "cancel":
					cancel()
					want = context.Canceled
				case "changed":
					g[4].Payload[4] ^= 1
					g[4].Digest = g[4].checksum()
					want = ErrPayload
					return g[4].receipt().MarshalBinary()
				case "advance":
					want = nil
				}
				return proof, nil
			})
			if !errors.Is(err, want) || (err == nil && n != 5) || (err != nil && n != 0) {
				t.Fatalf("delivery %d: %v", n, err)
			}
			var generation uint64
			switch mode {
			case "pause":
				generation = 1
			case "pause-resume":
				generation = 2
			}
			checkGroupBacklog(t, b, tip, 2, 5-n, generation)
			requireOK(t, b.Close())
			requireOK(t, dst.Close())
			b = resumeBuffered(t, dir, id)
			checkGroupBacklog(t, b, tip, 2, 5-n, generation)
			dst, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
			if mode == "pause" {
				n, err = b.DrainGroups(context.Background(), func(context.Context, []Record) ([]byte, error) { t.Fatal("sent while paused"); return nil, nil })
				requireError(t, err, ErrPaused)
				if n != 0 {
					t.Fatal("paused progress")
				}
				requireOK(t, b.SetPaused(id, 2, false))
				generation = 2
			}
			calls := 0
			n, err = b.DrainGroups(context.Background(), func(c context.Context, g []Record) ([]byte, error) {
				calls++
				data, err := groupPost(dst)(c, g)
				if calls == 1 && mode != "advance" && (len(g) != 5 || !bytes.Equal(data, raw)) {
					t.Fatal("retry changed the original group")
				}
				return data, err
			})
			requireOK(t, err)
			if (mode == "advance" && (calls != 1 || n != 2)) || (mode != "advance" && (calls != 2 || n != 7)) {
				t.Fatal("unexpected retry count")
			}
			checkGroupBacklog(t, b, tip, 0, 0, generation)
			verifyGroupImage(t, dst, tip)
		})
	}
}

func TestDeliveryGroupInvalid(t *testing.T) {
	_, id, b, dst := groupPair(t, 512, 3*(frameHeader+5))
	tip := groupChanges(t, b, id.Boundary(), 4)
	g, err := b.deliveryGroup(tip, id.Seed.Cursor, 0)
	requireOK(t, err)
	refuse := func(records []Record, want error) {
		t.Helper()
		a, err := dst.ApplyGroup(records)
		requireError(t, err, want)
		if a != (Receipt{}) {
			t.Fatal("failed group returned proof")
		}
	}
	refuse(nil, ErrPayload)
	refuse(make([]Record, MaxDeliveryGroup+1), ErrPayload)
	refuse(g[1:], ErrSequence)
	refuse([]Record{g[0], g[2]}, ErrSequence)
	refuse([]Record{g[0], g[0]}, ErrSequence)
	other := g[1]
	other.Stream.Epoch = otherEpoch
	refuse([]Record{g[0], other}, ErrEpoch)
	other = g[1]
	other.Digest[0] ^= 1
	refuse([]Record{g[0], other}, ErrPayload)
	other = g[1]
	other.Sequence = math.MaxUint64
	refuse([]Record{g[0], other}, ErrSequence)
	refuse(g, ErrTargetFull)
	requireOK(t, dst.SetPaused(id, 1, true))
	refuse(g[:2], ErrPaused)
	requireOK(t, dst.SetPaused(id, 2, false))
	p, err := dst.Progress()
	requireOK(t, err)
	if p.Applied != 0 || p.Pending || p.StoredBytes != 0 {
		t.Fatal("invalid group advanced destination")
	}
	a, err := dst.ApplyGroup(g[:2])
	requireOK(t, err)
	if a != g[1].receipt() {
		t.Fatal("wrong proof")
	}
	refuse(g[1:3], ErrSequence)
	dup, err := dst.ApplyGroup(g[:2])
	requireOK(t, err)
	if dup != a {
		t.Fatal("duplicate changed")
	}
	bad := g[2]
	bad.Previous[0] ^= 1
	bad.Digest = bad.checksum()
	refuse([]Record{bad}, ErrReconcile)
	refuse(g[2:3], ErrReconcile)
}

func TestDeliveryGroupInterruption(t *testing.T) {
	for _, role := range []string{"source", "input", "target"} {
		points := 3
		if role == "source" {
			points = 4
		}
		if role == "input" {
			points = 1
		}
		for step := 1; step <= points; step++ {
			for _, op := range []string{"write", "sync", "torn"} {
				t.Run(fmt.Sprintf("%s/%s/%d", role, op, step), func(t *testing.T) {
					dir, id, b, dst := groupPair(t, 1024, 1024)
					tip := groupChanges(t, b, id.Boundary(), 6)
					j := b.journal
					if role == "input" {
						j = b.input
					}
					if role == "target" {
						j = dst.journal
					}
					fault := &faultFile{journalFile: j.file, err: syscall.ENOSPC}
					if op == "sync" {
						fault.failSync = step
					} else {
						fault.failWrite = step
					}
					if op == "torn" {
						fault.partial = 7
					}
					j.file = fault
					n, err := b.DrainGroups(context.Background(), groupPost(dst))
					requireError(t, err, syscall.ENOSPC)
					if n != 0 {
						t.Fatal("acknowledged an uncertain group")
					}
					_, err = j.Progress()
					requireError(t, err, syscall.ENOSPC)
					if role == "target" {
						checkGroupBacklog(t, b, tip, 0, 6, 0)
					} else if view, e := b.Backlog(); !errors.Is(e, syscall.ENOSPC) || view != (SourceBacklog{}) {
						t.Fatal("reported backlog from an uncertain group journal")
					}
					requireOK(t, b.Close())
					requireOK(t, dst.Close())
					b, err = OpenBufferedSource(dir, id)
					if err == nil {
						keep(t, b)
					}
					if op == "torn" && role != "target" && (role == "input" || step != 2) {
						requireError(t, err, ErrReconcile)
						return
					}
					requireOK(t, err)
					dst, err = OpenTarget(dir, id)
					if err == nil {
						keep(t, dst)
					}
					if op == "torn" && role == "target" && step != 2 {
						requireError(t, err, ErrReconcile)
						return
					}
					requireOK(t, err)
					n, err = b.DrainGroups(context.Background(), groupPost(dst))
					requireOK(t, err)
					var want uint64 = 6
					if role == "source" && op == "sync" && step == 4 {
						want = 0
					}
					if n != want {
						t.Fatalf("replayed %d, want %d", n, want)
					}
					checkGroupBacklog(t, b, tip, 0, 0, 0)
					verifyGroupImage(t, dst, tip)
				})
			}
		}
	}
}

func TestDeliveryGroupPending(t *testing.T) {
	for _, mode := range []string{"shorter", "different", "single", "damaged"} {
		t.Run(mode, func(t *testing.T) {
			dir, id, b, dst := groupPair(t, 1024, 1024)
			tip := groupChanges(t, b, id.Boundary(), 5)
			g, err := b.deliveryGroup(tip, id.Seed.Cursor, 0)
			requireOK(t, err)
			if mode == "damaged" {
				_, err = dst.ApplyGroup(g)
				requireOK(t, err)
				// An intact tail receipt cannot hide a bad earlier frame.
				_, err = dst.file.WriteAt([]byte{0xff}, dst.state.dataOffset()+frameHeader)
				requireOK(t, err)
				_, err = dst.ApplyGroup(g)
				requireError(t, err, ErrReconcile)
				return
			}
			dst.file = &faultFile{journalFile: dst.file, err: syscall.ENOSPC, failWrite: 2, partial: 20}
			_, err = dst.ApplyGroup(g)
			requireError(t, err, syscall.ENOSPC)
			requireOK(t, dst.Close())
			dst, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
			p, err := dst.Progress()
			requireOK(t, err)
			if !p.Pending || p.Applied != 0 {
				t.Fatal("intent not retained")
			}
			switch mode {
			case "shorter":
				_, err = dst.ApplyGroup(g[:4])
			case "different":
				g[4].Payload[4] ^= 1
				g[4].Digest = g[4].checksum()
				_, err = dst.ApplyGroup(g)
			case "single":
				_, err = dst.Apply(g[0])
			}
			requireError(t, err, ErrReconcile)
		})
	}
}

func TestDeliveryGroupProcessExit(t *testing.T) {
	// Exit inside the real file's Sync, before its caller can check the
	// data or clean up handles. The parent owns the disposable fixture.
	const key = "SIMM_TEST_GROUP_EXIT"
	stages := []string{"frontier", "queue-data", "queue-checkpoint", "input-release", "target-intent", "target-data", "target-checkpoint", "receipt"}
	if stage := os.Getenv(key); stage != "" {
		id, _ := selectorIDs(t)
		b := resumeBuffered(t, ".", id)
		dst, err := OpenTarget(".", id)
		requireOK(t, err)
		_ = groupChanges(t, b, id.Boundary(), 5)
		switch stage {
		case "frontier":
			b.file = &crashAfterSync{b.file, 1}
		case "queue-data":
			b.file = &crashAfterSync{b.file, 2}
		case "queue-checkpoint":
			b.file = &crashAfterSync{b.file, 3}
		case "input-release":
			b.input.file = &crashAfterSync{b.input.file, 1}
		case "target-intent":
			dst.file = &crashAfterSync{dst.file, 1}
		case "target-data":
			dst.file = &crashAfterSync{dst.file, 2}
		case "target-checkpoint":
			dst.file = &crashAfterSync{dst.file, 3}
		case "receipt":
			b.file = &crashAfterSync{b.file, 4}
		default:
			t.Fatal("unknown crash boundary")
		}
		_, err = b.DrainGroups(context.Background(), groupPost(dst))
		t.Fatalf("missed group crash: %v", err)
	}
	for _, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			dir, id, b, dst := groupPair(t, 4096, 4096)
			requireOK(t, b.Close())
			requireOK(t, dst.Close())
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestDeliveryGroupProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+stage)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child failed: %v %s", err, out)
			}
			b = resumeBuffered(t, dir, id)
			dst, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
			sp, err := b.Progress()
			requireOK(t, err)
			tp, err := dst.Progress()
			requireOK(t, err)
			pending := stage == "target-intent" || stage == "target-data"
			committed := stage == "target-checkpoint" || stage == "receipt"
			if tp.Pending != pending || tp.Applied != tp.Captured || (committed && tp.Applied != 5) || (!committed && tp.Applied != 0) ||
				(stage == "receipt" && sp.Applied != 5) || (stage != "receipt" && sp.Applied != 0) {
				t.Fatalf("unexpected recovery state: %+v %+v", sp, tp)
			}
			at, err := b.InputHead()
			requireOK(t, err)
			if at.Cursor != id.Seed.Cursor+5 {
				t.Fatal("lost input head")
			}
			// A synced data block alone does not release capture space. A
			// durable queue checkpoint transfers ownership even if the child
			// exited before the input ring could release the same five frames.
			var captured, queued uint64
			switch stage {
			case "frontier", "queue-data":
				captured = 5
			case "receipt":
				// All five confirmed.
			default:
				queued = 5
			}
			checkGroupBacklog(t, b, at, captured, queued, 0)
			tip := groupChanges(t, b, at, 2)
			checkGroupBacklog(t, b, tip, captured+2, queued, 0)
			calls := 0
			n, err := b.DrainGroups(context.Background(), func(c context.Context, g []Record) ([]byte, error) {
				calls++
				if calls == 1 && (pending || stage == "target-checkpoint") && len(g) != 5 {
					t.Fatalf("retry changed boundary to %d", len(g))
				}
				return groupPost(dst)(c, g)
			})
			requireOK(t, err)
			if (stage == "receipt" && n != 2) || (stage != "receipt" && n != 7) {
				t.Fatalf("wrong replay length %d", n)
			}
			checkGroupBacklog(t, b, tip, 0, 0, 0)
			verifyGroupImage(t, dst, tip)
		})
	}
}

func TestDeliveryGroupRetainedSuffix(t *testing.T) {
	// A full first group must not hide damage in a later retained frame.
	_, id, b, dst := groupPair(t, 2*(frameHeader+5), 1024)
	_ = groupChanges(t, b, id.Boundary(), 6)
	f := b.input.file
	_, err := f.WriteAt([]byte{0xee}, b.input.state.dataOffset()+b.input.state.Used-1)
	requireOK(t, err)
	requireOK(t, f.Sync())
	n, err := b.DrainGroups(context.Background(), func(context.Context, []Record) ([]byte, error) {
		t.Fatal("damaged history reached network")
		return nil, nil
	})
	requireError(t, err, ErrReconcile)
	p, err := dst.Progress()
	requireOK(t, err)
	if n != 0 || p.Applied != 0 || p.Pending {
		t.Fatal("advanced through a damaged suffix")
	}
	_, err = b.InputHead()
	requireError(t, err, ErrReconcile)
}

func TestDeliveryGroupByteBudget(t *testing.T) {
	// Two valid frames still cannot exceed one maximum encoded frame in
	// an intent. Test the limit before disk capacity and without an append.
	_, id, _, dst := groupPair(t, 4096, 4096)
	p, r, err := id.Boundary().advance(make([]byte, maxPayload))
	requireOK(t, err)
	_, s, err := p.advance([]byte{1})
	requireOK(t, err)
	_, err = dst.ApplyGroup([]Record{r, s})
	requireError(t, err, ErrPayload)
	_, err = dst.ApplyGroup([]Record{r})
	requireError(t, err, ErrTargetFull)
	current, err := dst.Progress()
	requireOK(t, err)
	if current.Applied != 0 || current.Pending {
		t.Fatal("oversized group changed journal")
	}
}
