package continuousrepl

// RingBacklog describes the occupied part of a durable source ring. Stored
// bytes include the per-record headers. Capacity excludes the checkpoint.
type RingBacklog struct {
	Records       uint64
	PayloadBytes  int64
	StoredBytes   int64
	CapacityBytes int64
}

// SourceBacklog is one consistent view of outstanding input. A record
// moves from Capture to Delivery and leaves only on a durable receipt.
// The seed is excluded, even before confirmation. No receiver state,
// elapsed lag or recoverability is inferred from this local sample.
type SourceBacklog struct {
	Head              Position
	Capture, Delivery RingBacklog
	Paused            bool
	PauseGeneration   uint64
}

func (s SourceBacklog) Records() uint64     { return s.Capture.Records + s.Delivery.Records }
func (s SourceBacklog) PayloadBytes() int64 { return s.Capture.PayloadBytes + s.Delivery.PayloadBytes }

func ringBacklog(s diskState) (RingBacklog, error) {
	n := s.Captured - s.Applied
	if s.Captured < s.Applied || s.Used < 0 || s.Used > s.Capacity || n > uint64(s.Used/(frameHeader+1)) || (n == 0 && s.Used != 0) {
		return RingBacklog{}, ErrReconcile
	}
	return RingBacklog{Records: n, PayloadBytes: s.Used - int64(n)*frameHeader, StoredBytes: s.Used, CapacityBytes: s.Capacity}, nil
}

// Backlog samples both journals under the same lock. A process exit can
// leave overlapping frames. OpenBufferedSource reconciles those first.
// Never publish a misleading zero or double-count an uncertain transfer.
func (b *BufferedSource) Backlog() (SourceBacklog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.backlogLocked()
}

func (b *BufferedSource) backlogLocked() (SourceBacklog, error) {
	if err := b.check(b.state.ID); err != nil {
		return SourceBacklog{}, err
	}
	if err := b.input.check(b.state.ID); err != nil {
		return SourceBacklog{}, err
	}
	if b.input.state.Applied != b.state.Captured {
		return SourceBacklog{}, ErrReconcile
	}
	capture, err := ringBacklog(b.input.state)
	if err != nil {
		return SourceBacklog{}, err
	}
	delivery, err := ringBacklog(b.state)
	if err != nil {
		return SourceBacklog{}, err
	}
	return SourceBacklog{Head: b.head(), Capture: capture, Delivery: delivery, Paused: b.state.Paused, PauseGeneration: b.state.PauseGeneration}, nil
}
