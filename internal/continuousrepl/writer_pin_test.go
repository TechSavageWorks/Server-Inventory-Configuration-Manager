package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// All three sets are internally consistent. The old set and its witness
// predate a confirmed write. A fork ends with the current balances, cursors
// and Pause generations but overwrote a different earlier transaction.
func TestWriterPinRollback(t *testing.T) {
	old := makeAccountHistory(t, 3, -1, 4)
	current := makeAccountHistory(t, 3, -1, 4)
	fork := makeAccountHistory(t, 3, -1, 5)
	for _, f := range []frozenAccounts{current, fork} {
		for i, m := range f.refs {
			s, d, id := f.sources[i], f.targets[i], m.Tip.Stream
			requireOK(t, d.SetPaused(id, 2, false))
			requireOK(t, s.SetPaused(id, 2, false))
			if i == 1 {
				// A repeated value advances history without changing the image.
				data := []byte{0, 0, 0, 1, 7}
				want, err := m.Tip.Advance(data)
				requireOK(t, err)
				if produce(t, s, m.Tip, data) != want {
					t.Fatal("wrong writer position")
				}
				requireOK(t, s.CatchUp())
				r, err := s.Next()
				requireOK(t, err)
				requireOK(t, s.Acknowledge(apply(t, d, r)))
				f.refs[i].Tip = want
			}
			requireOK(t, s.SetPaused(id, 3, true))
			requireOK(t, d.SetPaused(id, 3, true))
			f.refs[i].PauseGeneration = 3
		}
	}
	// Model a separately retained pin. Reopen every source and target.
	path := filepath.Join(t.TempDir(), "writer")
	latest := func() ([]byte, error) { return os.ReadFile(path) }
	g, err := NewFrozenGroup(current.refs)
	requireOK(t, err)
	pin, err := g.WriterPin()
	requireOK(t, err)
	requireOK(t, os.WriteFile(path, pin, 0600))
	for i, f := range []frozenAccounts{old, fork, current} {
		f.reopen(t)
		f.checkBacklog(t, -1)
		candidate, err := NewFrozenGroup(f.refs)
		requireOK(t, err)
		requireOK(t, candidate.Inspect(f.sources, f.targets, inspectAccounts))
		calls := 0
		err = candidate.InspectCurrent(f.sources, f.targets, latest, func(images [][]byte) error {
			calls++
			return inspectAccounts(images)
		})
		if i == 2 {
			requireOK(t, err)
			if calls != 1 {
				t.Fatal("skipped application validation")
			}
		} else if !errors.Is(err, ErrWriterPin) || calls != 0 {
			t.Fatalf("stale set %d reached validation or failed for the wrong reason: %v", i, err)
		}
	}
}

func TestWriterPinIdentity(t *testing.T) {
	f := makeFrozenAccounts(t, 3, -1)
	pin := func(m []FrozenFixture) []byte {
		g, err := NewFrozenGroup(m)
		requireOK(t, err)
		p, err := g.WriterPin()
		requireOK(t, err)
		if len(p) != sha256.Size {
			t.Fatal("wrong pin size")
		}
		return p
	}
	want := pin(f.refs)
	for _, tc := range []struct {
		name string
		edit func([]FrozenFixture)
	}{
		{"order", func(m []FrozenFixture) { m[1], m[2] = m[2], m[1] }},
		{"job", func(m []FrozenFixture) {
			for i := range m {
				m[i].Tip.Stream.Job += "x"
			}
		}},
		{"volume", func(m []FrozenFixture) { m[1].Tip.Stream.Volume += "x" }},
		{"epoch", func(m []FrozenFixture) {
			for i := range m {
				m[i].Tip.Stream.Epoch = otherEpoch
			}
		}},
		{"seed cursor", func(m []FrozenFixture) { m[1].Tip.Stream.Seed.Cursor-- }},
		{"seed length", func(m []FrozenFixture) { m[1].Tip.Stream.Seed.Bytes++ }},
		{"seed digest", func(m []FrozenFixture) { m[1].Tip.Stream.Seed.Digest[0] ^= 1 }},
		{"cursor", func(m []FrozenFixture) { m[1].Tip.Cursor++ }},
		{"chain", func(m []FrozenFixture) { m[1].Tip.Digest[0] ^= 1 }},
		{"image", func(m []FrozenFixture) { m[1].ImageDigest[0] ^= 1 }},
		{"generation", func(m []FrozenFixture) {
			for i := range m {
				m[i].PauseGeneration += 2
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs := append([]FrozenFixture(nil), f.refs...)
			tc.edit(refs)
			if bytes.Equal(pin(refs), want) {
				t.Fatal("writer pin did not change")
			}
		})
	}
	if bytes.Equal(pin(f.refs[:2]), want) || !bytes.Equal(pin(f.refs), want) {
		t.Fatal("unstable membership")
	}
}

func TestWriterPinInspection(t *testing.T) {
	f := makeFrozenAccounts(t, 2, -1)
	g, err := NewFrozenGroup(f.refs)
	requireOK(t, err)
	pin, err := g.WriterPin()
	requireOK(t, err)
	latest := func() ([]byte, error) { return pin, nil }
	never := func([][]byte) error { t.Fatal("unexpected inspection"); return nil }
	requireError(t, (FrozenGroup{}).InspectCurrent(nil, nil, latest, never), ErrCheckpoint)
	requireError(t, g.InspectCurrent(f.sources, f.targets, nil, never), ErrCheckpoint)
	requireError(t, g.InspectCurrent(f.sources, f.targets, latest, nil), ErrCheckpoint)
	requireError(t, g.InspectCurrent(f.sources, f.targets, latest, func([][]byte) error {
		return errUnbalanced
	}), errUnbalanced)

	bad := bytes.Clone(pin)
	bad[len(bad)-1] ^= 1
	for _, test := range []struct {
		data []byte
		err  error
	}{
		{nil, nil}, {pin[:len(pin)-1], nil}, {append(bytes.Clone(pin), 0), nil},
		{bad, nil}, {pin, io.ErrUnexpectedEOF},
	} {
		for _, late := range []bool{false, true} {
			inspected := false
			read := func() ([]byte, error) {
				// No journal locks may be held while reading the pin.
				requireOK(t, g.CheckSources(f.sources))
				requireOK(t, g.CheckTargets(f.targets))
				if late && !inspected {
					return pin, nil
				}
				return test.data, test.err
			}
			err := g.InspectCurrent(f.sources, f.targets, read, func(images [][]byte) error {
				inspected = true
				return inspectAccounts(images)
			})
			requireError(t, err, ErrWriterPin)
			if test.err != nil {
				requireError(t, err, test.err)
			}
			if inspected != late {
				t.Fatal("wrong inspection order")
			}
		}
	}
	// The reader cannot substitute handles through the caller's slices.
	read := func() ([]byte, error) {
		f.sources[0], f.targets[1] = nil, nil
		return pin, nil
	}
	requireOK(t, g.InspectCurrent(f.sources, f.targets, read, inspectAccounts))
}
