package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

// ErrWriterPin means the current independent writer record was missing,
// changed or did not identify this group. Do not fall back to a local copy.
var ErrWriterPin = errors.New("cannot verify current replication writer record")

// WriterPin identifies one ordered, frozen writer boundary. The writer must
// derive the group from its own trace and file contents, then durably publish
// the pin outside the rollback domain of the candidate files. The digest
// alone provides neither authentication nor freshness.
func (g FrozenGroup) WriterPin() ([]byte, error) {
	if len(g.members) < 2 {
		return nil, ErrCheckpoint
	}
	h := sha256.New()
	h.Write([]byte("continuousrepl/frozen-group/v1"))
	var n [8]byte
	put := func(v uint64) {
		binary.BigEndian.PutUint64(n[:], v)
		h.Write(n[:])
	}
	put(uint64(len(g.members)))
	for _, m := range g.members {
		// Fixed-width fields. The chain root binds job, volume, epoch
		// and the entire seed, including its absolute starting cursor.
		root := m.Tip.Stream.genesis()
		h.Write(root[:])
		put(m.Tip.Cursor)
		h.Write(m.Tip.Digest[:])
		put(m.PauseGeneration)
		h.Write(m.ImageDigest[:])
	}
	return h.Sum(nil), nil
}

// InspectCurrent brackets Inspect with fresh reads of the writer's pin.
// latest must read an independent, authenticated, non-reverting authority
// and fail if it cannot establish the latest boundary. An old pin restored
// with the files cannot detect rollback. Keep the writer stopped and the
// application check read-only. Success applies only to this observation.
func (g FrozenGroup) InspectCurrent(sources []*BufferedSource, targets []*Target, latest func() ([]byte, error), validate func([][]byte) error) error {
	if latest == nil || validate == nil || len(sources) != len(g.members) || len(targets) != len(g.members) {
		return ErrCheckpoint
	}
	want, err := g.WriterPin()
	if err != nil {
		return err
	}
	check := func() error {
		got, err := latest()
		if err != nil || !bytes.Equal(got, want) {
			return errors.Join(ErrWriterPin, err)
		}
		return nil
	}
	// Pin the handles before calling either external function.
	sources = append([]*BufferedSource(nil), sources...)
	targets = append([]*Target(nil), targets...)
	if err := check(); err != nil {
		return err
	}
	if err := g.Inspect(sources, targets, validate); err != nil {
		return err
	}
	return check()
}
