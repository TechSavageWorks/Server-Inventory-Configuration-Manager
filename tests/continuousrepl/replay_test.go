// These black-box tests use ordinary files in a Go-owned temporary directory.
// Only this fixture requires Python's standard sqlite3 module.
package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func sqlite(t *testing.T, script, dir, action string) []byte {
	t.Helper()
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
	}
	exe, err := exec.LookPath(python)
	if errors.Is(err, exec.ErrNotFound) {
		t.Skip("SQLite fixture requires Python 3")
	}
	check(t, err)
	script, err = filepath.Abs(script)
	check(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-I", script, action)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %s: %v %s", script, action, err, stderr.Bytes())
	}
	return raw
}

type member struct {
	source    *cr.BufferedSource
	target    *cr.Target
	witness   cr.FrozenFixture
	directory string
	lost      []byte
	queued    uint64
	charge    uint64
}

// Model the contents of stopped files only. Extend a short seed with
// zeros to the stopped length. No live capture or filesystem metadata.
func seedReplay(t *testing.T, root, name string, length, chunk int, history int64) (member, []byte) {
	t.Helper()
	base := make([]byte, length)
	initial, e := os.ReadFile(filepath.Join(root, "seed", name))
	check(t, e)
	if copy(base, initial) != len(initial) {
		t.Fatal("seed larger than fixture")
	}
	seed, err := cr.MeasureSeed(8, bytes.NewReader(base))
	check(t, err)
	id := cr.Stream{Job: "sqlite", Volume: name, Epoch: "26fc83c7c608424184ae08cbf2d82791", Seed: seed}
	dir := t.TempDir()
	const frameOverhead = 4 + sha256.Size + 4 // length, digest and synthetic offset
	q, err := cr.CreateBufferedSource(dir, id, 4*int64(chunk+frameOverhead), 1<<20)
	check(t, err)
	t.Cleanup(func() { q.Close() })
	dst, err := cr.CreateTarget(dir, id, history)
	check(t, err)
	t.Cleanup(func() { dst.Close() })
	receipt, err := dst.InstallSeed(id, bytes.NewReader(base))
	check(t, err)
	check(t, q.ConfirmSeed(receipt))
	return member{directory: dir, source: q, target: dst, witness: cr.FrozenFixture{
		Tip: id.Boundary(), ImageDigest: sha256.Sum256(base),
	}}, base
}

type fixtureBatch struct {
	records [][]byte
	sizes   []int
	payload uint64
	tip     cr.Position
}

func fileChanges(t *testing.T, after cr.Position, base, want []byte, chunk int) fixtureBatch {
	t.Helper()
	if len(base) != len(want) {
		t.Fatal("invalid fixture size")
	}
	batch := fixtureBatch{tip: after}
	for off := 0; off < len(want); off += chunk {
		end := off + chunk
		if end > len(want) {
			end = len(want)
		}
		if bytes.Equal(base[off:end], want[off:end]) {
			continue
		}
		data := append(binary.BigEndian.AppendUint32(nil, uint32(off)), want[off:end]...)
		batch.records = append(batch.records, data)
		batch.sizes = append(batch.sizes, len(data))
		batch.payload += uint64(len(data))
		var err error
		batch.tip, err = batch.tip.Advance(data)
		check(t, err)
	}
	return batch
}

func replay(t *testing.T, root, branch, name string, chunk int, loseLast bool) member {
	t.Helper()
	want, err := os.ReadFile(filepath.Join(root, branch, name))
	check(t, err)
	m, base := seedReplay(t, root, name, len(want), chunk, 1<<20)
	q, dst := m.source, m.target
	id := m.witness.Tip.Stream
	batch := fileChanges(t, id.Boundary(), base, want, chunk)
	changes, lengths, payload, tip := batch.records, batch.sizes, batch.payload, batch.tip
	pos := id.Boundary()
	for offset := 0; offset < len(changes); offset += cr.MaxCaptureBatch {
		end := offset + cr.MaxCaptureBatch
		if end > len(changes) {
			end = len(changes)
		}
		pos, err = q.CaptureBatch(pos, lengths[offset:end], func(i int) ([]byte, error) { return changes[offset+i], nil })
		check(t, err)
	}
	if pos != tip {
		t.Fatal("writer and capture heads disagree")
	}
	m.witness = cr.FrozenFixture{Tip: tip, PauseGeneration: 1, ImageDigest: sha256.Sum256(want)}
	stats, err := q.DrainGroupsPaced(context.Background(), 8<<20, func(_ context.Context, g []cr.Record) ([]byte, error) {
		ack, e := dst.ApplyGroup(g)
		if e != nil {
			return nil, e
		}
		raw, e := ack.MarshalBinary()
		if e == nil && loseLast && g[len(g)-1].Sequence == uint64(len(changes)) {
			m.lost = raw
			m.queued = uint64(len(g))
			for _, r := range g {
				m.charge += uint64(len(r.Payload))
			}
			return nil, io.ErrUnexpectedEOF
		}
		return raw, e
	})
	if loseLast {
		if !errors.Is(err, io.ErrUnexpectedEOF) || len(m.lost) == 0 {
			t.Fatalf("missing lost-reply case for %s: %v", name, err)
		}
	} else {
		check(t, err)
	}
	if stats.AttemptedBytes != payload || stats.ConfirmedBytes != payload-m.charge ||
		stats.ConfirmedRecords+m.queued != uint64(len(changes)) || stats.FinalBacklog != m.queued {
		t.Fatal(stats)
	}
	check(t, q.SetPaused(id, 1, true))
	check(t, dst.SetPaused(id, 1, true))
	m.reopen(t)
	return m
}

func (m *member) reopen(t *testing.T) {
	t.Helper()
	check(t, m.source.Close())
	check(t, m.target.Close())
	id := m.witness.Tip.Stream
	source, err := cr.OpenBufferedSource(m.directory, id)
	check(t, err)
	t.Cleanup(func() { source.Close() })
	target, err := cr.OpenTarget(m.directory, id)
	check(t, err)
	t.Cleanup(func() { target.Close() })
	m.source, m.target = source, target
}

func freeze(t *testing.T, set []member) (cr.FrozenGroup, []*cr.BufferedSource, []*cr.Target) {
	t.Helper()
	var refs []cr.FrozenFixture
	var sources []*cr.BufferedSource
	var targets []*cr.Target
	for _, m := range set {
		refs = append(refs, m.witness)
		sources = append(sources, m.source)
		targets = append(targets, m.target)
	}
	g, err := cr.NewFrozenGroup(refs)
	check(t, err)
	return g, sources, targets
}
