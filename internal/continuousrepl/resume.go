package continuousrepl

import (
	"errors"
	"fmt"
	"path/filepath"
)

// resumeBufferedSource opens the source of a producer that can capture again
// every change after its own durable boundary (LiveCapture). OpenBufferedSource
// refuses an epoch whose producer stopped between clearing and republishing
// its head, because a writer that ran ahead could have lost input. A volume
// producer loses nothing in that window: the volume itself still holds the
// changes and its next round lists them again. So instead of a new seed this
// keeps the verified input up to its last complete record, drops an
// unfinished append and republishes the head. A recorded capture loss, a
// missing file or an input log behind the delivery queue still refuses.
func resumeBufferedSource(dir string, id Stream) (*BufferedSource, bool, error) {
	b, err := OpenBufferedSource(dir, id)
	if err == nil {
		return b, false, nil
	}
	if !errors.Is(err, ErrReconcile) {
		return nil, false, err
	}
	q, err := openJournal(dir, id, bufferedRole, 0, false)
	if err != nil {
		return nil, false, err
	}
	in, err := openJournal(dir, id, inputRole, 0, false)
	if err != nil {
		return nil, false, errors.Join(err, q.Close())
	}
	f, err := openExclusive(filepath.Join(dir, "capture.head"), false)
	if err != nil {
		return nil, false, errors.Join(ErrReconcile, err, in.Close(), q.Close())
	}
	b = &BufferedSource{&sourceQueue{q}, in, &journal{file: f}}
	fail := func(err error) (*BufferedSource, bool, error) { return nil, false, errors.Join(err, b.Close()) }
	switch {
	case in.state.Phase == ReconcileRequired || q.state.Phase == ReconcileRequired:
		return fail(fmt.Errorf("%w: a capture loss was recorded", ErrReconcile))
	case in.state.Captured < q.state.Captured:
		return fail(fmt.Errorf("%w: input log is behind the delivery queue", ErrReconcile))
	}
	if in.state.Pending != nil {
		// Space past Used was never part of the committed chain, and the
		// queue only copies committed input, so nothing refers to it.
		s := in.state
		s.Pending = nil
		if err = in.commit(s); err != nil {
			return fail(err)
		}
	}
	tail := in.state.Tail
	if err = f.Truncate(int64(len(tail))); err == nil {
		err = b.fence.writeAndSync(0, tail[:], nil)
	}
	if err == nil {
		err = syncDirectory(dir)
	}
	if err == nil {
		err = b.transfer(false)
	}
	if err != nil {
		return fail(err)
	}
	return b, true, nil
}
