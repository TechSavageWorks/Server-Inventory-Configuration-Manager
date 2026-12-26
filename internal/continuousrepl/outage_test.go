//go:build simm_repl_lab

package continuousrepl

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"testing"
	"time"
)

// Exercise repeated outages with a bounded queue and a producer that keeps
// writing during recovery. These timings include local journal I/O only.
// Sample age from admission through the end of each replay batch, an upper
// bound on the oldest record's confirmation time, not a production RPO.
func TestLabPacedOutageCycles(t *testing.T) {
	const cycles, initial, offline, during = 12, 16, 32, 8
	const batch = initial + offline + during
	const payload = 4096 + 4
	const frame = payload + frameHeader
	const rate = 256 << 10
	dir := t.TempDir()
	image := make([]byte, 64<<10)
	id := measured(t, 3000, image)
	q := newBuffered(t, dir, id, 8*frame, batch*frame)
	dst, err := CreateTarget(dir, id, cycles*batch*frame)
	requireOK(t, err)
	keep(t, dst)
	proof, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	tip := id.Boundary()
	var ingress, recovery, oldest time.Duration
	var attempted, confirmed uint64
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	appendChanges := func(n int) {
		start := time.Now()
		for j := 0; j < n; j++ {
			i := int(tip.Cursor - id.Seed.Cursor)
			offset := i * 2053 % (len(image) - payload + 5)
			data := binary.BigEndian.AppendUint32(nil, uint32(offset))
			data = append(data, bytes.Repeat([]byte{byte(i + 1)}, payload-4)...)
			tip = produce(t, q, tip, data)
			copy(image[offset:], data[4:])
		}
		ingress += time.Since(start)
	}
	for cycle := 0; cycle < cycles; cycle++ {
		appendChanges(initial/2 - 1)
		pending := time.Now()
		appendChanges(initial/2 + 1)
		sent := 0
		first, err := q.DrainPaced(ctx, rate, func(_ context.Context, r Record) ([]byte, error) {
			ack := apply(t, dst, r)
			sent++
			if sent == initial/2 {
				return nil, io.ErrUnexpectedEOF
			}
			return ack.MarshalBinary()
		})
		requireError(t, err, io.ErrUnexpectedEOF)
		if first.ConfirmedRecords != initial/2-1 || first.FinalBacklog != initial/2+1 {
			t.Fatal(first)
		}
		appendChanges(offline)
		requireOK(t, q.Close())
		requireOK(t, dst.Close())
		q = resumeBuffered(t, dir, id)
		dst, err = OpenTarget(dir, id)
		requireOK(t, err)
		keep(t, dst)
		send := func(_ context.Context, r Record) ([]byte, error) { return apply(t, dst, r).MarshalBinary() }
		start := time.Now()
		added := 0
		second, err := q.DrainPaced(ctx, rate, func(ctx context.Context, r Record) ([]byte, error) {
			if added < during {
				appendChanges(1)
				added++
			}
			return send(ctx, r)
		})
		requireOK(t, err)
		if second.InitialBacklog != first.FinalBacklog+offline || second.FinalBacklog != during || second.ConfirmedRecords != second.InitialBacklog {
			t.Fatal(second)
		}
		if age := time.Since(pending); age > oldest {
			oldest = age
		}
		last, err := q.DrainPaced(ctx, rate, send)
		requireOK(t, err)
		recovery += time.Since(start)
		if last.ConfirmedRecords != during || last.FinalBacklog != 0 {
			t.Fatal(last)
		}
		for _, stats := range []DrainStats{first, second, last} {
			attempted += stats.AttemptedBytes
			confirmed += stats.ConfirmedBytes
		}
		got, position, err := dst.FixtureImage()
		requireOK(t, err)
		if position != tip || !bytes.Equal(image, got) {
			t.Fatalf("cycle %d target mismatch", cycle)
		}
	}
	if confirmed != cycles*batch*payload || attempted != confirmed+cycles*payload {
		t.Fatal(attempted, confirmed)
	}
	t.Logf("cycles=%d cursor=%d attempted=%d confirmed=%d ingress=%s replay=%s oldestThroughBatch=%s", cycles, tip.Cursor, attempted, confirmed, ingress, recovery, oldest)
}
