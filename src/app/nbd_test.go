package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// nbdFakeServer serves data over the newstyle handshake with structured
// replies; areas listed in holes are sent as hole chunks and reported as
// holes by block status. structured false answers with simple replies.
type nbdFakeServer struct {
	data       []byte
	holes      []vmCopyRange
	structured bool
	reads      int
	sent       int64
}

func (s *nbdFakeServer) inHole(at int64) (vmCopyRange, bool) {
	for _, h := range s.holes {
		if at >= h.Start && at < h.Start+h.Length {
			return h, true
		}
	}
	return vmCopyRange{}, false
}

func (s *nbdFakeServer) serve(t *testing.T, conn net.Conn) {
	defer conn.Close()
	w := func(v any) { binary.Write(conn, binary.BigEndian, v) }
	w(uint64(nbdMagic))
	w(uint64(nbdOptMagic))
	w(uint16(nbdFlagFixed | nbdFlagNoZeroes))
	var client uint32
	binary.Read(conn, binary.BigEndian, &client)
	reply := func(option, kind uint32, data []byte) {
		w(uint64(nbdOptReplyMagic))
		w(option)
		w(kind)
		w(uint32(len(data)))
		if len(data) > 0 {
			conn.Write(data) // net.Pipe blocks on an empty write
		}
	}
	structured := false
	for {
		var head [16]byte
		if _, err := io.ReadFull(conn, head[:]); err != nil {
			return
		}
		option, length := binary.BigEndian.Uint32(head[8:]), binary.BigEndian.Uint32(head[12:])
		body := make([]byte, length)
		io.ReadFull(conn, body)
		switch option {
		case nbdOptStructured:
			if !s.structured {
				reply(option, 0x80000001, []byte("unsupported"))
				continue
			}
			structured = true
			reply(option, nbdRepAck, nil)
		case nbdOptSetMeta:
			var m bytes.Buffer
			binary.Write(&m, binary.BigEndian, uint32(7))
			m.WriteString(nbdMetaName)
			reply(option, nbdRepMetaContext, m.Bytes())
			reply(option, nbdRepAck, nil)
		case nbdOptGo:
			var info bytes.Buffer
			binary.Write(&info, binary.BigEndian, uint16(nbdInfoExport))
			binary.Write(&info, binary.BigEndian, uint64(len(s.data)))
			binary.Write(&info, binary.BigEndian, uint16(1))
			reply(option, nbdRepInfo, info.Bytes())
			reply(option, nbdRepAck, nil)
			s.transmit(t, conn, structured)
			return
		}
	}
}

func (s *nbdFakeServer) transmit(t *testing.T, conn net.Conn, structured bool) {
	w := func(v any) { binary.Write(conn, binary.BigEndian, v) }
	chunk := func(flags, kind uint16, handle uint64, payload []byte) {
		w(uint32(nbdStructMagic))
		w(flags)
		w(kind)
		w(handle)
		w(uint32(len(payload)))
		if len(payload) > 0 {
			conn.Write(payload)
		}
	}
	for {
		var req [28]byte
		if _, err := io.ReadFull(conn, req[:]); err != nil {
			return
		}
		command := binary.BigEndian.Uint16(req[6:])
		handle := binary.BigEndian.Uint64(req[8:])
		offset := int64(binary.BigEndian.Uint64(req[16:]))
		length := int64(binary.BigEndian.Uint32(req[24:]))
		switch command {
		case nbdCmdDisconnect:
			return
		case nbdCmdRead:
			s.reads++
			if !structured {
				w(uint32(nbdSimpleMagic))
				w(uint32(0))
				w(handle)
				conn.Write(s.data[offset : offset+length])
				s.sent += length
				continue
			}
			at, end := offset, offset+length
			for at < end {
				if h, ok := s.inHole(at); ok {
					stop := h.Start + h.Length
					if stop > end {
						stop = end
					}
					var p bytes.Buffer
					binary.Write(&p, binary.BigEndian, uint64(at))
					binary.Write(&p, binary.BigEndian, uint32(stop-at))
					chunk(0, nbdChunkHole, handle, p.Bytes())
					at = stop
					continue
				}
				stop := end
				for _, h := range s.holes {
					if h.Start > at && h.Start < stop {
						stop = h.Start
					}
				}
				var p bytes.Buffer
				binary.Write(&p, binary.BigEndian, uint64(at))
				p.Write(s.data[at:stop])
				chunk(0, nbdChunkData, handle, p.Bytes())
				s.sent += stop - at
				at = stop
			}
			chunk(nbdReplyDone, nbdChunkNone, handle, nil)
		case nbdCmdBlockStatus:
			var p bytes.Buffer
			binary.Write(&p, binary.BigEndian, uint32(7))
			at, end := offset, offset+length
			// Report a little at a time so the client asks again.
			for n := 0; at < end && n < 3; n++ {
				state := uint32(0)
				stop := end
				if h, ok := s.inHole(at); ok {
					state, stop = nbdStateHole, h.Start+h.Length
				} else {
					for _, h := range s.holes {
						if h.Start > at && h.Start < stop {
							stop = h.Start
						}
					}
				}
				if stop > end {
					stop = end
				}
				binary.Write(&p, binary.BigEndian, uint32(stop-at))
				binary.Write(&p, binary.BigEndian, state)
				at = stop
			}
			chunk(nbdReplyDone, nbdChunkStatus, handle, p.Bytes())
		}
	}
}

func nbdTestDisk(t *testing.T, server *nbdFakeServer) *nbdDisk {
	t.Helper()
	client, host := net.Pipe()
	go server.serve(t, host)
	disk, err := nbdOpen(client, "kvm:test/disk0", "qcow2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { disk.Close() })
	return disk
}

func nbdTestData(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*7 + i/4096)
	}
	return data
}

func TestNBDReadsHolesWithoutTheirBytesAndListsAllocatedAreas(t *testing.T) {
	data := nbdTestData(12 << 20)
	holes := []vmCopyRange{{Start: 2 << 20, Length: 3 << 20}, {Start: 9 << 20, Length: 3 << 20}}
	for _, h := range holes {
		for i := h.Start; i < h.Start+h.Length; i++ {
			data[i] = 0
		}
	}
	server := &nbdFakeServer{data: data, holes: holes, structured: true}
	disk := nbdTestDisk(t, server)
	if disk.Size() != int64(len(data)) {
		t.Fatalf("size %d", disk.Size())
	}
	got := make([]byte, len(data))
	if n, err := disk.ReadAt(got, 0); err != nil || n != len(data) || !bytes.Equal(got, data) {
		t.Fatalf("read %d %v equal=%v", n, err, bytes.Equal(got, data))
	}
	if server.sent != int64(len(data))-6<<20 {
		t.Fatalf("holes travelled as bytes: %d sent", server.sent)
	}
	allocated := disk.Allocated()
	want := []vmCopyRange{{Start: 0, Length: 2 << 20}, {Start: 5 << 20, Length: 4 << 20}}
	if len(allocated) != len(want) || allocated[0] != want[0] || allocated[1] != want[1] {
		t.Fatalf("allocated %+v", allocated)
	}
	// A read past the end is cut.
	tail := make([]byte, 8)
	if n, err := disk.ReadAt(tail, int64(len(data))-4); n != 4 || err != io.EOF {
		t.Fatalf("tail %d %v", n, err)
	}
}

func TestNBDWorksWithAServerWithoutStructuredReplies(t *testing.T) {
	data := nbdTestData(1 << 20)
	disk := nbdTestDisk(t, &nbdFakeServer{data: data})
	got := make([]byte, 4096)
	if _, err := disk.ReadAt(got, 4096); err != nil || !bytes.Equal(got, data[4096:8192]) {
		t.Fatalf("read %v", err)
	}
	if disk.Allocated() != nil {
		t.Fatal("a server without block status must read in full")
	}
}

func TestNBDCopyIntoVHDXMatchesTheSource(t *testing.T) {
	data := nbdTestData(9 << 20)
	disk := nbdTestDisk(t, &nbdFakeServer{data: data, holes: []vmCopyRange{{Start: 4 << 20, Length: 4 << 20}}, structured: true})
	for i := 4 << 20; i < 8<<20; i++ {
		data[i] = 0
	}
	target := filepath.Join(t.TempDir(), "copy.vhdx")
	sink := &vmLocalSink{target: target}
	state, resumed, err := sink.Open(disk.Describe(), disk.Size(), vmCopyChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vmCopyTo(context.Background(), disk, &vmOpenedSink{vmCopySink: sink, state: state, resumed: resumed}, vmCopyOptions{ChunkSize: vmCopyChunkSize, Verify: true, Ranges: disk.Allocated(), ZeroOutside: true}); err != nil {
		t.Fatal(err)
	}
	sink.Close()
	image, err := openDiskImage(target)
	if err != nil {
		t.Fatal(err)
	}
	defer image.Close()
	got := make([]byte, len(data))
	if _, err := image.ReadAt(got, 0); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("the copy differs from the source")
	}
}

// TestNBDReadsARealQemuNBDExport runs qemu-nbd where it is installed (the CI
// job disks installs it) on a qcow2 image with a hole.
func TestNBDReadsARealQemuNBDExport(t *testing.T) {
	qemuImg, err1 := exec.LookPath("qemu-img")
	qemuNBD, err2 := exec.LookPath("qemu-nbd")
	if err1 != nil || err2 != nil {
		t.Skip("qemu-img and qemu-nbd are not installed")
	}
	dir := t.TempDir()
	raw := filepath.Join(dir, "src.raw")
	data := nbdTestData(16 << 20)
	for i := 4 << 20; i < 12<<20; i++ {
		data[i] = 0
	}
	if err := os.WriteFile(raw, data, 0600); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "src.qcow2")
	if out, err := exec.Command(qemuImg, "convert", "-O", "qcow2", raw, image).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	socket := filepath.Join(dir, "nbd.sock")
	cmd := exec.Command(qemuNBD, "--read-only", "--force-share", "-f", "qcow2", "-k", socket, image)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	var conn net.Conn
	var err error
	for i := 0; i < 100; i++ {
		if conn, err = net.Dial("unix", socket); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	disk, err := nbdOpen(conn, "test", "qcow2")
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	got := make([]byte, len(data))
	if _, err := disk.ReadAt(got, 0); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read %v", err)
	}
	total := int64(0)
	for _, r := range disk.Allocated() {
		total += r.Length
	}
	if total == 0 || total >= int64(len(data)) {
		t.Fatalf("allocated %d of %d", total, len(data))
	}
}
