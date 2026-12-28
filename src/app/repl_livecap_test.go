package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"serverinventory/src/livecap"
)

// replFakeDriver journals writes the test makes to the fake platform's
// disks, like simmcap.sys: one sequence, records kept until acknowledged.
type replFakeDriver struct {
	mu       sync.Mutex
	platform *replFakePlatform
	records  []livecap.Record
	read     int // records handed out on this open
	acked    uint64
	seq      uint64
	started  bool
	closed   int
	volumes  []replLiveVolume
	capacity int // unacknowledged records the ring holds; 0 = no limit
}

func (d *replFakeDriver) Start(disks []string) ([]replLiveVolume, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.started = true
	return d.volumes, nil
}

func (d *replFakeDriver) appendLocked(r livecap.Record) uint64 {
	d.seq++
	r.Sequence = d.seq
	d.records = append(d.records, r)
	return d.seq
}

func (d *replFakeDriver) Marker(tag uint64) (uint64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.capacity > 0 && d.seq-d.acked >= uint64(d.capacity) {
		return 0, errors.New("Insufficient system resources exist to complete the requested service.")
	}
	return d.appendLocked(livecap.Record{Type: livecap.RecordMarker, Offset: livecap.MarkerCrash, Tag: tag}), nil
}

func (d *replFakeDriver) Read(ctx context.Context) ([]livecap.Record, error) {
	d.mu.Lock()
	if d.read < len(d.records) {
		out := append([]livecap.Record(nil), d.records[d.read:]...)
		d.read = len(d.records)
		d.mu.Unlock()
		return out, nil
	}
	d.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(5 * time.Millisecond):
	}
	return nil, nil
}

func (d *replFakeDriver) Ack(seq uint64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.acked = seq
	return nil
}

func (d *replFakeDriver) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed++
	// A new open delivers every unacknowledged record again.
	keep := d.records[:0]
	for _, r := range d.records {
		if r.Sequence > d.acked {
			keep = append(keep, r)
		}
	}
	d.records, d.read = keep, 0
	return nil
}

// write changes the disk and journals it.
func (d *replFakeDriver) write(disk string, offset int64, data []byte) {
	d.platform.mu.Lock()
	copy(d.platform.disks[disk][offset:], data)
	d.platform.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, v := range d.volumes {
		if v.Disk == disk && offset >= v.DiskOffset && offset < v.DiskOffset+v.Length {
			d.appendLocked(livecap.Record{Type: livecap.RecordWrite, VolumeID: v.ID, Offset: uint64(offset - v.DiskOffset), Length: uint64(len(data)), Data: append([]byte(nil), data...)})
			return
		}
	}
	panic("no volume at that offset")
}

func (d *replFakeDriver) add(r livecap.Record) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.appendLocked(r)
}

// replWaitLive waits until the stream has acknowledged every record the
// driver holds now and the job shows it.
func replWaitLive(t *testing.T, agent *replAgent, driver *replFakeDriver, id string) replJobView {
	t.Helper()
	driver.mu.Lock()
	want := driver.seq
	driver.mu.Unlock()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		driver.mu.Lock()
		acked := driver.acked
		driver.mu.Unlock()
		if acked >= want {
			for _, view := range agent.Jobs() {
				if view.Spec.ID == id && !view.Status.LiveAt.IsZero() {
					return view
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	logs, _ := agent.Log(id)
	t.Fatalf("the live stream did not send: %s", strings.Join(logs, "\n"))
	return replJobView{}
}

func TestLiveCaptureStreamsWritesBetweenRoundsAndFallsBackToARound(t *testing.T) {
	savedOpen, savedEvery := replOpenLiveDriver, replLiveEvery
	defer func() { replOpenLiveDriver, replLiveEvery = savedOpen, savedEvery }()
	replLiveEvery = 20 * time.Millisecond
	agent, platform, clock, receiver, folder := replTestSetup(t)
	size := int64(len(platform.disks["0"]))
	driver := &replFakeDriver{platform: platform, volumes: []replLiveVolume{
		{ID: 7, Name: "C:", Disk: "0", DiskOffset: 1 << 20, Length: size - 1<<20},
		{ID: 9, Name: "D:", Disk: "1", DiskOffset: 1 << 20, Length: size - 1<<20},
	}}
	replOpenLiveDriver = func() (replLiveDriver, error) { return driver, nil }
	defer replLive.release("")

	spec := replTestSpec(receiver)
	spec.LiveCapture = true
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	defer replLive.release(id)
	// A record from before the round's P0, with bytes the disk never held:
	// it must not reach the copy.
	driver.add(livecap.Record{Type: livecap.RecordWrite, VolumeID: 7, Offset: 0, Length: 512, Data: bytes.Repeat([]byte{0xEE}, 512)})

	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.Rounds != 1 || !driver.started {
		t.Fatalf("first round: rounds %d, capture started %v", view.Status.Rounds, driver.started)
	}
	agent.Tick() // starts the stream
	agent.mu.Lock()
	streaming := agent.jobs[id].liveCancel != nil
	agent.mu.Unlock()
	if !streaming {
		t.Fatal("the stream did not start after the round")
	}

	// Writes after the round: one crosses a 4 MB chunk boundary, one
	// overwrites part of another, one on the second disk.
	driver.write("0", 4<<20-1024, randomBlock(4096))
	driver.write("0", 4<<20, randomBlock(512))
	driver.write("1", 20<<20, randomBlock(64<<10))
	clock.Add(time.Second)
	view = replWaitLive(t, agent, driver, id)
	platform.mu.Lock()
	want0, want1 := append([]byte(nil), platform.disks["0"]...), append([]byte(nil), platform.disks["1"]...)
	platform.mu.Unlock()
	if !bytes.Equal(vmReadVHDXRetry(t, filepath.Join(folder, "APP01-disk0.vhdx")), want0) {
		t.Fatal("disk 0's copy does not hold the live writes")
	}
	if !bytes.Equal(vmReadVHDXRetry(t, filepath.Join(folder, "APP01-disk1.vhdx")), want1) {
		t.Fatal("disk 1's copy does not hold the live writes")
	}
	if !view.Status.Consistent || view.Status.Rounds != 1 || !strings.HasPrefix(view.Status.Message, "Live:") {
		t.Fatalf("status while streaming: %+v", view.Status)
	}
	state0, _ := loadVMCopyState(filepath.Join(folder, "APP01-disk0.vhdx"))
	state1, _ := loadVMCopyState(filepath.Join(folder, "APP01-disk1.vhdx"))
	if !state0.Complete || state0.Round != state1.Round || state0.LiveSince.IsZero() {
		t.Fatalf("copies after live batches: %+v / %+v", state0.Round, state1.Round)
	}

	// A full journal ends the stream; the job runs a round at once.
	driver.add(livecap.Record{Type: livecap.RecordOverflow, VolumeID: 7})
	deadline := time.Now().Add(10 * time.Second)
	for {
		agent.mu.Lock()
		stopped := agent.jobs[id].liveCancel == nil
		agent.mu.Unlock()
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the overflow did not end the stream")
		}
		time.Sleep(10 * time.Millisecond)
	}
	driver.write("0", 30<<20, randomBlock(8192))
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.Rounds != 2 {
		t.Fatalf("no round after the overflow: %+v", view.Status)
	}
	platform.mu.Lock()
	want0 = append([]byte(nil), platform.disks["0"]...)
	platform.mu.Unlock()
	if !bytes.Equal(vmReadVHDXRetry(t, filepath.Join(folder, "APP01-disk0.vhdx")), want0) {
		t.Fatal("the round after the overflow did not bring the copy up to date")
	}
	logs, _ := agent.Log(id)
	if !strings.Contains(strings.Join(logs, "\n"), "Live capture paused for a round: the live capture journal filled up.") {
		t.Fatalf("log: %v", logs)
	}
	// The round began capture again, so streaming resumes.
	agent.Tick()
	view = replWaitLive(t, agent, driver, id)
	agent.mu.Lock()
	done := agent.jobs[id].liveDone
	agent.jobs[id].liveCancel()
	agent.mu.Unlock()
	<-done
	agent.Stop()
}

func randomBlock(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

// vmReadVHDXRetry reads a copy that a live batch may be writing.
func vmReadVHDXRetry(t *testing.T, path string) []byte {
	t.Helper()
	return vmReadVHDX(t, path)
}

func TestLiveStreamRefusesGapsAndLargeWrites(t *testing.T) {
	ctx := context.Background()
	for name, bad := range map[string]livecap.Record{
		"dirty":   {Type: livecap.RecordDirty, VolumeID: 1, Offset: 0, Length: 8 << 20},
		"reset":   {Type: livecap.RecordReset, VolumeID: 1},
		"outside": {Type: livecap.RecordWrite, VolumeID: 1, Offset: 1 << 20, Length: 512, Data: make([]byte, 512)},
	} {
		driver := &replFakeDriver{volumes: []replLiveVolume{{ID: 1, Disk: "0", Length: 1 << 20}}}
		s := &replLiveStream{driver: driver}
		if err := s.begin(ctx, []string{"0"}); err != nil {
			t.Fatal(err)
		}
		driver.add(bad)
		if _, err := s.next(ctx, time.Now()); err == nil {
			t.Fatalf("%s: the stream went on", name)
		} else if _, round := err.(errReplLiveRound); !round {
			t.Fatalf("%s: %v is not a round request", name, err)
		}
	}
	// Records of volumes the job does not copy are skipped.
	driver := &replFakeDriver{volumes: []replLiveVolume{{ID: 1, Disk: "0", Length: 1 << 20}}}
	s := &replLiveStream{driver: driver}
	s.begin(ctx, []string{"0"})
	driver.add(livecap.Record{Type: livecap.RecordWrite, VolumeID: 2, Offset: 0, Length: 512, Data: make([]byte, 512)})
	driver.add(livecap.Record{Type: livecap.RecordWrite, VolumeID: 1, Offset: 512, Length: 512, Data: make([]byte, 512)})
	batch, err := s.next(ctx, time.Now())
	if err != nil || len(batch.Disks["0"]) != 1 || batch.Disks["0"][0].Offset != 512 {
		t.Fatalf("batch = %+v %v", batch, err)
	}
	// A sequence gap ends the stream.
	driver.mu.Lock()
	driver.seq += 3
	driver.mu.Unlock()
	driver.add(livecap.Record{Type: livecap.RecordWrite, VolumeID: 1, Offset: 0, Length: 512, Data: make([]byte, 512)})
	if _, err := s.next(ctx, time.Now()); err == nil || !strings.Contains(err.Error(), "skipped") {
		t.Fatalf("gap: %v", err)
	}
}

// A ring left full by a stream that ended for a round (live2 lab: a 1 GB
// burst) refuses P0; begin frees the stale records and starts anyway.
func TestLiveStreamStartsOnAFullRing(t *testing.T) {
	ctx := context.Background()
	driver := &replFakeDriver{volumes: []replLiveVolume{{ID: 1, Disk: "0", Length: 1 << 20}}, capacity: 4}
	for i := 0; i < 4; i++ {
		driver.add(livecap.Record{Type: livecap.RecordWrite, VolumeID: 1, Offset: 0, Length: 512, Data: make([]byte, 512)})
	}
	s := &replLiveStream{driver: driver}
	if err := s.begin(ctx, []string{"0"}); err != nil {
		t.Fatalf("begin on a full ring: %v", err)
	}
	if driver.acked != 5 || s.from != 5 || len(s.held) != 0 {
		t.Fatalf("acked %d, P0 %d, held %d", driver.acked, s.from, len(s.held))
	}
	driver.add(livecap.Record{Type: livecap.RecordWrite, VolumeID: 1, Offset: 512, Length: 512, Data: make([]byte, 512)})
	batch, err := s.next(ctx, time.Now())
	if err != nil || len(batch.Disks["0"]) != 1 || batch.Disks["0"][0].Offset != 512 {
		t.Fatalf("batch after the drain = %+v %v", batch, err)
	}
}
