package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func witnessGroup(t *testing.T, refs []FrozenFixture) FrozenGroup {
	t.Helper()
	g, err := NewFrozenGroup(refs)
	requireOK(t, err)
	return g
}

func startWitness(t *testing.T, dir string, g FrozenGroup) *WriterWitness {
	t.Helper()
	w, err := CreateWriterWitness(dir, g)
	requireOK(t, err)
	keep(t, w)
	return w
}

func restartWitness(t *testing.T, dir string) *WriterWitness {
	t.Helper()
	w, err := OpenWriterWitness(dir)
	requireOK(t, err)
	keep(t, w)
	return w
}

// Rewind the sources, the targets and the primary writer record together.
// First demonstrate why checking the local pin alone is insufficient.
func TestWriterWitnessRollback(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(t.TempDir(), "pin")
	read := func() ([]byte, error) { return os.ReadFile(primary) }
	publish := func(g FrozenGroup) {
		pin, err := g.WriterPin()
		requireOK(t, err)
		requireOK(t, os.WriteFile(primary, pin, 0600))
	}
	old := makeFrozenAccounts(t, 3, -1)
	fresh := makeFrozenAccounts(t, 3, -1)
	a := witnessGroup(t, old.refs)
	publish(a)
	w := startWitness(t, dir, a)
	latest := func() ([]byte, error) { return w.ReadPin(read) }
	never := func([][]byte) error { t.Fatal("unverified images"); return nil }
	requireOK(t, a.InspectCurrent(old.sources, old.targets, latest, inspectAccounts))
	op := [16]byte{1}
	requireOK(t, w.Reserve(a, op))
	requireError(t, a.InspectCurrent(old.sources, old.targets, latest, never), ErrWriterPin)
	for i, ref := range fresh.refs {
		id := ref.Tip.Stream
		q, d := fresh.sources[i], fresh.targets[i]
		requireOK(t, d.SetPaused(id, 2, false))
		requireOK(t, q.SetPaused(id, 2, false))
		if i == 1 {
			data := []byte{0, 0, 0, 1, 7}
			want, err := ref.Tip.Advance(data)
			requireOK(t, err)
			if produce(t, q, ref.Tip, data) != want {
				t.Fatal("wrong tip")
			}
			n, err := q.DrainGroups(context.Background(), groupPost(d))
			requireOK(t, err)
			if n != 1 {
				t.Fatal(n)
			}
			fresh.refs[i].Tip = want
		}
		requireOK(t, q.SetPaused(id, 3, true))
		requireOK(t, d.SetPaused(id, 3, true))
		fresh.refs[i].PauseGeneration = 3
	}
	b := witnessGroup(t, fresh.refs)
	publish(b)
	requireOK(t, w.Close())
	w = restartWitness(t, dir)
	requireError(t, b.InspectCurrent(fresh.sources, fresh.targets, latest, never), ErrWriterPin)
	requireOK(t, w.Commit(a, b, op))
	requireOK(t, w.Close())
	old.reopen(t)
	fresh.reopen(t)
	w = restartWitness(t, dir)
	publish(a)
	requireOK(t, a.InspectCurrent(old.sources, old.targets, read, inspectAccounts))
	requireError(t, a.InspectCurrent(old.sources, old.targets, latest, never), ErrWriterPin)
	requireError(t, w.Reserve(a, [16]byte{2}), ErrWriterPin)
	publish(b)
	requireOK(t, b.InspectCurrent(fresh.sources, fresh.targets, latest, inspectAccounts))
	// A new update can invalidate an inspection even after validation.
	err := b.InspectCurrent(fresh.sources, fresh.targets, latest, func(images [][]byte) error {
		requireOK(t, inspectAccounts(images))
		requireOK(t, w.Reserve(b, [16]byte{2}))
		return nil
	})
	requireError(t, err, ErrWriterPin)
}

func witnessSteps(t *testing.T) (FrozenGroup, FrozenGroup) {
	t.Helper()
	a, b := selectorIDs(t)
	b.Job, b.Epoch, b.Volume = a.Job, a.Epoch, a.Volume+"-peer"
	refs := []FrozenFixture{{a.Boundary(), 1, a.Seed.Digest}, {b.Boundary(), 1, b.Seed.Digest}}
	for i := range refs {
		tip, err := refs[i].Tip.Advance([]byte{0, 0, 0, 0, '0' + byte(i)})
		requireOK(t, err)
		refs[i].Tip = tip
	}
	first := witnessGroup(t, refs)
	refs[0].PauseGeneration, refs[1].PauseGeneration = 3, 3
	return first, witnessGroup(t, refs)
}

func TestWriterWitnessTransitions(t *testing.T) {
	dir := t.TempDir()
	a, b := witnessSteps(t)
	op := [16]byte{1}
	if _, err := OpenWriterWitness(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	_, err := CreateWriterWitness(dir, FrozenGroup{})
	requireError(t, err, ErrCheckpoint)
	w := startWitness(t, dir, a)
	_, err = OpenWriterWitness(dir)
	requireError(t, err, ErrWriterPin)
	_, err = CreateWriterWitness(dir, b)
	requireError(t, err, ErrWriterPin)
	requireError(t, w.Reserve(a, [16]byte{}), ErrCheckpoint)
	requireError(t, w.Commit(a, b, op), ErrWriterPin)
	requireError(t, w.Reserve(b, op), ErrWriterPin)
	requireError(t, w.Commit(a, b, [16]byte{}), ErrCheckpoint)
	requireError(t, w.Reserve(FrozenGroup{}, op), ErrCheckpoint)
	pin, err := a.WriterPin()
	requireOK(t, err)
	for _, read := range []func() ([]byte, error){nil, func() ([]byte, error) { return pin[:31], nil }, func() ([]byte, error) { return pin, io.ErrUnexpectedEOF }} {
		got, err := w.ReadPin(read)
		requireError(t, err, ErrWriterPin)
		if got != nil {
			t.Fatal("supplied a pin on read failure")
		}
	}
	got, err := w.ReadPin(a.WriterPin)
	requireOK(t, err)
	if !bytes.Equal(got, pin) {
		t.Fatal("wrong witness result")
	}

	// At most one writer can obtain permission, including after restart.
	type attempt struct {
		ticket [16]byte
		err    error
	}
	answers := make(chan attempt, 16)
	for i := 1; i <= cap(answers); i++ {
		go func(ticket [16]byte) { answers <- attempt{ticket, w.Reserve(a, ticket)} }([16]byte{byte(i)})
	}
	var winner [16]byte
	for i := 0; i < cap(answers); i++ {
		r := <-answers
		if r.err != nil {
			requireError(t, r.err, ErrWriterPin)
			continue
		}
		if winner != [16]byte{} {
			t.Fatal("multiple successful reservations")
		}
		winner = r.ticket
	}
	if winner == [16]byte{} {
		t.Fatal("no winner")
	}
	requireOK(t, w.Close())
	_, err = w.ReadPin(a.WriterPin)
	requireError(t, err, os.ErrClosed)
	w = restartWitness(t, dir)
	requireError(t, w.Reserve(a, winner), ErrWriterPin)
	requireError(t, w.Commit(a, b, [16]byte{99}), ErrWriterPin)
	requireError(t, w.Commit(a, a, winner), ErrSequence)
	requireError(t, w.Commit(a, FrozenGroup{}, winner), ErrCheckpoint)
	for _, test := range []struct {
		change func([]FrozenFixture)
		want   error
	}{
		{func(m []FrozenFixture) { m[0].Tip.Digest[0] ^= 1 }, ErrSequence},
		{func(m []FrozenFixture) { m[1].Tip = m[1].Tip.Stream.Boundary() }, ErrSequence},
		{func(m []FrozenFixture) { m[1].Tip.Cursor++ }, ErrSequence},
		{func(m []FrozenFixture) { m[1].Tip.Cursor-- }, ErrCheckpoint},
		{func(m []FrozenFixture) {
			for i := range m {
				m[i].Tip.Stream.Epoch = otherEpoch
			}
		}, ErrEpoch},
		{func(m []FrozenFixture) { m[1].ImageDigest[0] ^= 1 }, ErrSequence},
		{func(m []FrozenFixture) { m[0], m[1] = m[1], m[0] }, ErrStream},
		{func(m []FrozenFixture) { m[0].Tip.Stream.Seed.Bytes++ }, ErrSeed},
		{func(m []FrozenFixture) {
			for i := range m {
				m[i].PauseGeneration = 2
			}
		}, ErrCheckpoint},
	} {
		refs := append([]FrozenFixture(nil), b.members...)
		test.change(refs)
		requireError(t, w.Commit(a, witnessGroup(t, refs), winner), test.want)
	}
	requireError(t, w.Commit(FrozenGroup{}, FrozenGroup{}, winner), ErrCheckpoint)
	requireOK(t, w.Commit(a, b, winner))
	requireError(t, w.Commit(a, b, winner), ErrWriterPin)
	_, err = w.ReadPin(b.WriterPin)
	requireOK(t, err)
}

func TestWriterWitnessInterruption(t *testing.T) {
	a, b := witnessSteps(t)
	op := [16]byte{22}
	for _, phase := range []string{"reserve", "commit"} {
		for _, mode := range []string{"partial", "sync"} {
			t.Run(phase+"/"+mode, func(t *testing.T) {
				dir := t.TempDir()
				w := startWitness(t, dir, a)
				change := func() error { return w.Reserve(a, op) }
				if phase == "commit" {
					requireOK(t, change())
					change = func() error { return w.Commit(a, b, op) }
				}
				f := &faultFile{journalFile: w.store.file, err: io.ErrClosedPipe}
				if mode == "partial" {
					f.failWrite = 1
					f.partial = 32
				} else {
					f.failSync = 1
				}
				w.store.file = f
				requireError(t, change(), io.ErrClosedPipe)
				_, err := w.ReadPin(a.WriterPin)
				requireError(t, err, io.ErrClosedPipe)
				requireOK(t, w.Close())
				if mode == "partial" {
					_, err := OpenWriterWitness(dir)
					requireError(t, err, ErrWriterPin)
					return
				}
				// A complete write with a failed sync is usable only after a
				// fresh successful sync on reopen. A reservation stays pending.
				w = restartWitness(t, dir)
				_, err = w.ReadPin(a.WriterPin)
				requireError(t, err, ErrWriterPin)
				if phase == "reserve" {
					_, err = w.ReadPin(b.WriterPin)
					requireError(t, err, ErrWriterPin)
					requireOK(t, w.Commit(a, b, op))
				}
				_, err = w.ReadPin(b.WriterPin)
				requireOK(t, err)
			})
		}
	}

	dir := t.TempDir()
	w := startWitness(t, dir, a)
	original := w.current
	requireOK(t, w.Reserve(a, op))
	// Even an otherwise valid substitution on the open handle is fatal.
	requireOK(t, writeAt(w.store.file, original[:], 0))
	_, err := w.ReadPin(a.WriterPin)
	requireError(t, err, ErrWriterPin)
	requireOK(t, w.Close())
	for _, data := range [][]byte{original[:63], append(original[:], 0), make([]byte, 64)} {
		requireOK(t, os.WriteFile(filepath.Join(dir, "writer.witness"), data, 0600))
		_, err = OpenWriterWitness(dir)
		requireError(t, err, ErrWriterPin)
	}
}

func TestWriterWitnessExit(t *testing.T) {
	const key = "SIMM_TEST_WITNESS_EXIT"
	a, b := witnessSteps(t)
	op := [16]byte{3}
	if phase := os.Getenv(key); phase != "" {
		w := restartWitness(t, ".")
		w.store.file = &crashAfterSync{w.store.file, 1}
		switch phase {
		case "reserve":
			requireOK(t, w.Reserve(a, op))
		case "commit":
			requireOK(t, w.Commit(a, b, op))
		}
		t.Fatal("writer did not exit")
	}
	dir := t.TempDir()
	requireOK(t, startWitness(t, dir, a).Close())
	for _, phase := range []string{"reserve", "commit"} {
		exe, err := os.Executable()
		requireOK(t, err)
		cmd := exec.Command(exe, "-test.run=^TestWriterWitnessExit$")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), key+"="+phase)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 42 {
			t.Fatalf("child %s %v: %s", phase, err, out)
		}
		w := restartWitness(t, dir)
		_, err = w.ReadPin(a.WriterPin)
		requireError(t, err, ErrWriterPin)
		_, err = w.ReadPin(b.WriterPin)
		if phase == "reserve" {
			requireError(t, err, ErrWriterPin)
		} else {
			requireOK(t, err)
		}
		requireOK(t, w.Close())
	}
}
