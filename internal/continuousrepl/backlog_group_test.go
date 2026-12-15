package continuousrepl

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

func backlogIDs(f frozenAccounts) []Stream {
	ids := make([]Stream, len(f.refs))
	for i, m := range f.refs {
		ids[i] = m.Tip.Stream
	}
	return ids
}

func TestTryBacklogs(t *testing.T) {
	f := makeFrozenAccounts(t, 3, 1)
	ids := backlogIDs(f)
	check := func() {
		t.Helper()
		v, err := TryBacklogs(ids, f.sources)
		requireOK(t, err)
		if len(v) != 3 {
			t.Fatal("incomplete backlog sample")
		}
		for i, b := range f.sources {
			s, err := b.Backlog()
			requireOK(t, err)
			if s != v[i] || s.Head != f.refs[i].Tip || !s.Paused || s.PauseGeneration != 1 || s.Capture.Records != 0 {
				t.Fatalf("unexpected member %d: %+v", i, v[i])
			}
			if (i != 1 && s.Records() != 0) || (i == 1 && (s.Records() != 1 || s.PayloadBytes() != 5)) {
				t.Fatal("missing receipt was hidden")
			}
		}
		v[1] = SourceBacklog{}
		single, err := TryBacklogs(ids[1:2], f.sources[1:2])
		requireOK(t, err)
		if len(single) != 1 || single[0].Records() != 1 {
			t.Fatal("sample aliases a journal")
		}
	}
	check()
	f.reopen(t)
	check()
	// A partially applied resume is a real observation. Preserve each
	// generation. Do not infer that the group is ready to deliver.
	requireOK(t, f.targets[0].SetPaused(ids[0], 2, false))
	requireOK(t, f.sources[0].SetPaused(ids[0], 2, false))
	v, err := TryBacklogs(ids, f.sources)
	requireOK(t, err)
	if v[0].Paused || v[0].PauseGeneration != 2 || !v[1].Paused || v[1].PauseGeneration != 1 || !v[2].Paused {
		t.Fatal("mixed Pause states collapsed")
	}
	refuse := func(want []Stream, src []*BufferedSource, why error) {
		t.Helper()
		got, err := TryBacklogs(want, src)
		if got != nil || !errors.Is(err, why) {
			t.Fatalf("partial or unexpected result %+v: %v, expected %v", got, err, why)
		}
	}
	refuse(nil, nil, ErrCheckpoint)
	refuse(ids, f.sources[:2], ErrCheckpoint)
	refuse(ids, []*BufferedSource{f.sources[0], nil, f.sources[2]}, ErrCheckpoint)
	refuse(ids, []*BufferedSource{f.sources[0], {}, f.sources[2]}, ErrCheckpoint)
	refuse(ids, []*BufferedSource{f.sources[0], f.sources[2], f.sources[1]}, ErrStream)
	refuse(ids, []*BufferedSource{f.sources[0], f.sources[1], f.sources[1]}, ErrStream)
	bad := append([]Stream(nil), ids...)
	bad[2] = bad[1]
	refuse(bad, f.sources, ErrStream)
	bad[2] = ids[2]
	bad[2].Job += "wrong"
	refuse(bad, f.sources, ErrStream)
	bad[2] = ids[2]
	bad[2].Epoch = otherEpoch
	refuse(bad, f.sources, ErrEpoch)
	bad[2] = ids[2]
	bad[2].Seed.Cursor++
	refuse(bad, f.sources, ErrSeed)
	bad[2] = ids[2]
	bad[2].Epoch = ""
	refuse(bad, f.sources, ErrCheckpoint)
	requireOK(t, f.sources[2].Close())
	refuse(ids, f.sources, os.ErrClosed)
}

func TestBacklogObservationDuringCapture(t *testing.T) {
	f := makeFrozenAccounts(t, 3, -1)
	ids := backlogIDs(f)
	q := f.sources[1]
	read, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := q.Capture(f.refs[1].Tip, 1, func() ([]byte, error) {
			close(read)
			<-release
			return []byte{42}, nil
		})
		done <- err
	}()
	select {
	case <-read:
	case e := <-done:
		t.Fatalf("never held input: %v", e)
	}
	// Do not leave the writer waiting if an assertion fails.
	joined := false
	defer func() {
		if !joined {
			close(release)
			<-done
		}
	}()
	result := make(chan error, 1)
	go func() {
		for i := 0; i < 3; i++ {
			v, err := TryBacklogs(ids, f.sources)
			if v != nil || !errors.Is(err, ErrBacklogBusy) {
				result <- errors.New("published stalled group")
				return
			}
			open, err := TryBacklogs(ids[:1], f.sources[:1])
			if err != nil || len(open) != 1 {
				result <- errors.New("another source remained locked")
				return
			}
		}
		result <- nil
	}()
	select {
	case err := <-result:
		requireOK(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("observation waited for a producer callback")
	}
	close(release)
	captureErr := <-done
	joined = true
	requireOK(t, captureErr)
	s, err := TryBacklogs(ids, f.sources)
	requireOK(t, err)
	if s[1].Capture.Records != 1 || s[1].PayloadBytes() != 1 || !s[1].Paused {
		t.Fatal("lost completed capture")
	}
	q.input.file = &faultFile{journalFile: q.input.file, err: syscall.ENOSPC, failWrite: 1}
	requireError(t, q.CatchUp(), syscall.ENOSPC)
	s, err = TryBacklogs(ids, f.sources)
	if s != nil || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("hid storage failure: %+v, %v", s, err)
	}
	f.reopen(t)
	s, err = TryBacklogs(ids, f.sources)
	requireOK(t, err)
	if s[1].Delivery.Records != 1 || s[1].Capture.Records != 0 || s[1].PayloadBytes() != 1 {
		t.Fatal("counted overlap after recovery")
	}
}

func TestBacklogObservationBracket(t *testing.T) {
	for _, step := range []string{"capture", "transfer", "confirm", "pause-cycle", "closed", "busy", "complete"} {
		t.Run(step, func(t *testing.T) {
			f := makeFrozenAccounts(t, 3, 1)
			ids := backlogIDs(f)
			b := f.sources[1]
			id := ids[1]
			requireOK(t, f.targets[1].SetPaused(id, 2, false))
			requireOK(t, b.SetPaused(id, 2, false))
			head := f.refs[1].Tip
			if step == "transfer" {
				head = produce(t, b, head, []byte("x"))
			}
			order := ""
			want := ErrBacklogBusy
			got, err := sampleBacklogs(ids, func(i int) (SourceBacklog, error) {
				order += string(rune('0' + i))
				if i == 2 {
					switch step {
					case "capture":
						produce(t, b, head, []byte("x"))
					case "transfer":
						requireOK(t, b.CatchUp())
					case "confirm":
						r, err := b.Next()
						requireOK(t, err)
						requireOK(t, b.Acknowledge(apply(t, f.targets[1], r)))
					case "pause-cycle":
						requireOK(t, b.SetPaused(id, 3, true))
						requireOK(t, f.targets[1].SetPaused(id, 3, true))
						requireOK(t, f.targets[1].SetPaused(id, 4, false))
						requireOK(t, b.SetPaused(id, 4, false))
					case "closed":
						requireOK(t, b.Close())
						want = os.ErrClosed
					}
				}
				if order == "01210" && step == "busy" {
					return SourceBacklog{}, ErrBacklogBusy
				}
				return f.sources[i].Backlog()
			})
			if step == "complete" {
				requireOK(t, err)
				if order != "01210" || len(got) != 3 {
					t.Fatal(order, got)
				}
				return
			}
			end := "0121"
			if step == "busy" {
				end = "01210"
			}
			if order != end || !errors.Is(err, want) || got != nil {
				t.Fatalf("observation %s: %+v, %v", order, got, err)
			}
		})
	}
}
