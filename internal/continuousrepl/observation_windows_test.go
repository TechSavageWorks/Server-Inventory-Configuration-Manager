package continuousrepl

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWindowsObservedFixtureReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	exerciseObservation(t, func(b *BufferedSource, dir string, tip Position, w FixtureWrite, write func() error) (Position, error) {
		return b.CaptureFixtureWrite(ctx, dir, tip, w, write)
	})
}

func TestWindowsObservationCancellation(t *testing.T) {
	dir, live := t.TempDir(), t.TempDir()
	data := []byte("0000")
	requireOK(t, os.WriteFile(filepath.Join(live, observedFile), data, 0600))
	id := measured(t, 10, data)
	b := newBuffered(t, dir, id, 256, 256)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	w := FixtureWrite{11, 0, 1, id.Seed.Digest, id.Seed.Digest}
	_, err := b.CaptureFixtureWrite(ctx, live, id.Boundary(), w, func() error {
		cancel()
		return nil
	})
	requireError(t, err, context.Canceled)
	requireOK(t, b.Close())
	_, err = OpenBufferedSource(dir, id)
	requireError(t, err, ErrReconcile)
}
