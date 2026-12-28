//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"serverinventory/src/livecap"
)

func init() { replOpenLiveDriver = replOpenSimmcap }

// replSimmcap talks to simmcap.sys through its control device, which
// admits SYSTEM and one handle at a time (the agent service).
type replSimmcap struct {
	mu      sync.Mutex
	ctl     windows.Handle
	buf     []byte
	next    uint64
	started []string // volume device paths with capture on
}

func replOpenSimmcap() (replLiveDriver, error) {
	path, _ := windows.UTF16PtrFromString(livecap.ControlPath)
	ctl, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, fmt.Errorf("the live capture driver is not loaded: %w", err)
	}
	return &replSimmcap{ctl: ctl, buf: make([]byte, livecap.ReadMin)}, nil
}

func replSimmcapIoctl(h windows.Handle, code uint32, in, out []byte) (int, error) {
	n, err := vmDeviceIoControl(h, code, in, out)
	return int(n), err
}

// Start turns capture on for every simple volume on the disks.
func (d *replSimmcap) Start(disks []string) ([]replLiveVolume, error) {
	want := map[int]string{}
	for _, id := range disks {
		n, err := strconv.Atoi(id)
		if err != nil {
			return nil, fmt.Errorf("%q is not a disk number", id)
		}
		want[n] = id
	}
	listed, err := vmListAgentDisks()
	if err != nil {
		return nil, err
	}
	var volumes []replLiveVolume
	for _, disk := range listed {
		id, ok := want[disk.Number]
		if !ok {
			continue
		}
		for _, v := range disk.Volumes {
			device := strings.TrimSuffix(v.Name, `\`)
			if !strings.HasPrefix(device, `\\?\Volume{`) {
				continue
			}
			number, offset, length, err := replVolumeExtent(device)
			if err != nil {
				return nil, fmt.Errorf("volume %s: %w", v.Name, err)
			}
			if number != disk.Number {
				continue
			}
			info, err := d.startVolume(device)
			if err != nil {
				return nil, fmt.Errorf("starting live capture on %s: %w", strings.Join(v.Mounts, ", "), err)
			}
			if int64(info.VolumeBytes) > length {
				return nil, fmt.Errorf("volume %s is larger than its place on the disk", v.Name)
			}
			name := v.Name
			if len(v.Mounts) > 0 {
				name = v.Mounts[0]
			}
			volumes = append(volumes, replLiveVolume{ID: info.VolumeID, Name: name, Disk: id, DiskOffset: offset, Length: int64(info.VolumeBytes)})
		}
	}
	return volumes, nil
}

// replVolumeExtent is the one disk extent of a simple volume.
func replVolumeExtent(device string) (disk int, offset, length int64, err error) {
	p, _ := windows.UTF16PtrFromString(device)
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0, 0, 0, err
	}
	defer windows.CloseHandle(h)
	extents := make([]byte, 8+24*32)
	if _, err := vmDeviceIoControl(h, ioctlVolumeGetVolumeDiskExtents, nil, extents); err != nil {
		return 0, 0, 0, err
	}
	if binary.LittleEndian.Uint32(extents) != 1 {
		return 0, 0, 0, errors.New("the volume spans several disks or parts of them")
	}
	return int(binary.LittleEndian.Uint32(extents[8:])), int64(binary.LittleEndian.Uint64(extents[16:])), int64(binary.LittleEndian.Uint64(extents[24:])), nil
}

func (d *replSimmcap) startVolume(device string) (livecap.VolumeInfo, error) {
	p, _ := windows.UTF16PtrFromString(device)
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return livecap.VolumeInfo{}, err
	}
	defer windows.CloseHandle(h)
	out := make([]byte, livecap.VolumeInfoBytes)
	n, err := replSimmcapIoctl(h, livecap.IoctlVolumeStart, nil, out)
	if err != nil {
		return livecap.VolumeInfo{}, err
	}
	d.mu.Lock()
	d.started = append(d.started, device)
	d.mu.Unlock()
	return livecap.DecodeVolumeInfo(out[:n])
}

func (d *replSimmcap) Marker(tag uint64) (uint64, error) {
	out := make([]byte, 8)
	if _, err := replSimmcapIoctl(d.ctl, livecap.IoctlMarker, livecap.MarkerIn(livecap.MarkerCrash, tag), out); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(out), nil
}

// Read waits up to a second for records: READ blocks while the ring is
// empty, so it runs on its own goroutine and is cancelled when idle.
func (d *replSimmcap) Read(ctx context.Context) ([]livecap.Record, error) {
	type answer struct {
		n   int
		err error
	}
	done := make(chan answer, 1)
	go func() {
		n, err := replSimmcapIoctl(d.ctl, livecap.IoctlRead, nil, d.buf)
		done <- answer{n, err}
	}()
	var got answer
	select {
	case got = <-done:
	case <-ctx.Done():
		windows.CancelIoEx(d.ctl, nil)
		<-done
		return nil, ctx.Err()
	case <-time.After(time.Second):
		windows.CancelIoEx(d.ctl, nil)
		got = <-done
		if got.err != nil {
			return nil, nil // idle
		}
	}
	if got.err != nil {
		return nil, got.err
	}
	records, err := livecap.Parse(d.buf[:got.n], d.next)
	if err != nil {
		return nil, err
	}
	if len(records) > 0 {
		d.next = records[len(records)-1].Sequence + 1
	}
	return records, nil
}

func (d *replSimmcap) Ack(seq uint64) error {
	_, err := replSimmcapIoctl(d.ctl, livecap.IoctlAck, livecap.AckIn(seq), nil)
	return err
}

// Close stops capture on the volumes this handle started and lets go of
// the control device.
func (d *replSimmcap) Close() error {
	d.mu.Lock()
	started := d.started
	d.started = nil
	d.mu.Unlock()
	for _, device := range started {
		p, _ := windows.UTF16PtrFromString(device)
		if h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0); err == nil {
			replSimmcapIoctl(h, livecap.IoctlVolumeStop, nil, nil)
			windows.CloseHandle(h)
		}
	}
	return windows.CloseHandle(d.ctl)
}
