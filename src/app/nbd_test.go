package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	// dirty is reported for a "qemu:dirty-bitmap:" context.
	dirty    []vmCopyRange
	contexts []string
	export   string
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
			at := 0
			n := int(binary.BigEndian.Uint32(body[at:]))
			at += 4
			s.export = string(body[at : at+n])
			at += n
			count := int(binary.BigEndian.Uint32(body[at:]))
			at += 4
			for i := 0; i < count; i++ {
				l := int(binary.BigEndian.Uint32(body[at:]))
				at += 4
				name := string(body[at : at+l])
				at += l
				if name != nbdMetaName && !strings.HasPrefix(name, "qemu:dirty-bitmap:") {
					continue
				}
				s.contexts = append(s.contexts, name)
				var m bytes.Buffer
				binary.Write(&m, binary.BigEndian, uint32(7+len(s.contexts)-1))
				m.WriteString(name)
				reply(option, nbdRepMetaContext, m.Bytes())
			}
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
			if len(s.contexts) > 1 {
				// The dirty bitmap's chunk first: the client keeps only the
				// context it asked for.
				var d bytes.Buffer
				binary.Write(&d, binary.BigEndian, uint32(8))
				at, end := offset, offset+length
				for _, r := range s.dirty {
					if r.Start > at {
						binary.Write(&d, binary.BigEndian, uint32(r.Start-at))
						binary.Write(&d, binary.BigEndian, uint32(0))
					}
					binary.Write(&d, binary.BigEndian, uint32(r.Length))
					binary.Write(&d, binary.BigEndian, uint32(1))
					at = r.Start + r.Length
				}
				if at < end {
					binary.Write(&d, binary.BigEndian, uint32(end-at))
					binary.Write(&d, binary.BigEndian, uint32(0))
				}
				chunk(0, nbdChunkStatus, handle, d.Bytes())
			}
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

// Exercise the actual host script in the Linux disk job. A command that
// merely creates a socket may still fail while opening the image.
func TestNBDReadsARealQEMUNBDExport(t *testing.T) {
	for _, name := range []string{"sh", "qemu-img", "qemu-nbd", "qemu-io"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s unavailable", name)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	run := func(tool string, args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(ctx, tool, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v %s", tool, args, err, out)
		}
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
	image := filepath.Join(dir, "server's disk, 1.qcow2")
	run("qemu-img", "convert", "-O", "qcow2", raw, image)
	spec := kvmReadSpec{Path: image, Format: "qcow2"}
	t.Run("frozen disk", func(t *testing.T) {
		checkQEMUExport(t, ctx, spec, data)
	})

	// Rewrite a single sector range in the zero-filled part. A checkpoint
	// export must identify the written cluster even if the bytes match.
	const checkpoint = "MigrationManager-1765263600"
	run("qemu-img", "bitmap", "--add", "-g", "65536", "-f", "qcow2", image, checkpoint)
	run("qemu-io", "-f", "qcow2", "-c", "write -P 0 6291456 4096", image)
	t.Run("offline checkpoint", func(t *testing.T) {
		tracked := spec
		tracked.Bitmap = checkpoint
		checkQEMUExport(t, ctx, tracked, data)
	})
	run("qemu-img", "bitmap", "--remove", "-f", "qcow2", image, checkpoint)
	run("qemu-img", "snapshot", "-c", kvmSnapshotName, image)
	run("qemu-io", "-f", "qcow2", "-c", "write -P 0x5a 0 4096", image)
	// Keep the changed disk open for writing while reading its frozen
	// snapshot, as happens when the guest is still running on Proxmox.
	socket := filepath.Join(dir, "active.sock")
	holder := exec.CommandContext(ctx, "qemu-nbd", "-f", "qcow2", "-k", socket, image)
	var diagnostic bytes.Buffer
	holder.Stderr = &diagnostic
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		holder.Process.Kill()
		holder.Wait()
		if t.Failed() {
			t.Log(diagnostic.String())
		}
	}()
	var conn net.Conn
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("unix", socket); err == nil {
			conn = c
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if conn == nil {
		t.Fatal("the writable fixture did not start")
	}
	defer conn.Close()
	active, err := nbdOpen(conn, "active", "qcow2")
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	block := make([]byte, 4096)
	if _, err := active.ReadAt(block, 0); err != nil || !bytes.Equal(block, bytes.Repeat([]byte{0x5a}, len(block))) {
		t.Fatalf("could not confirm the active image changed: %v", err)
	}
	t.Run("named snapshot under load", func(t *testing.T) {
		spec.Snapshot = kvmSnapshotName
		checkQEMUExport(t, ctx, spec, data)
	})
}

func checkQEMUExport(t *testing.T, ctx context.Context, spec kvmReadSpec, data []byte) {
	t.Helper()
	script, err := kvmExportScript(spec)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var socket string
	defer func() {
		stdin.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("export script: %v %s", err, diagnostic.String())
		} else if t.Failed() {
			t.Log(diagnostic.String())
		}
		if socket != "" {
			if _, err := os.Stat(filepath.Dir(socket)); !os.IsNotExist(err) {
				t.Errorf("export directory left behind: %s", socket)
			}
		}
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "@@socket ") {
		t.Fatalf("export reported %q: %v", line, err)
	}
	socket = strings.TrimSpace(strings.TrimPrefix(line, "@@socket "))
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var contexts []string
	if spec.Bitmap != "" {
		contexts = append(contexts, "qemu:dirty-bitmap:"+spec.Bitmap)
	}
	disk, err := nbdOpenExport(conn, "", "test", spec.Format, contexts)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	if spec.Bitmap != "" {
		changed, err := disk.Dirty(contexts[0])
		if err != nil || len(changed) != 1 || changed[0].Start != 6<<20 || changed[0].Length != 65536 {
			t.Fatalf("checkpoint reported %+v: %v", changed, err)
		}
	}
	got := make([]byte, len(data))
	if _, err := disk.ReadAt(got, 0); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("exported bytes differ from the frozen image: %v", err)
	}
	total := int64(0)
	for _, r := range disk.Allocated() {
		total += r.Length
	}
	if total == 0 || total >= int64(len(data)) {
		t.Fatalf("allocated %d of %d", total, len(data))
	}
}

func TestNBDReadsADirtyBitmapOfANamedExport(t *testing.T) {
	data := nbdTestData(8 << 20)
	server := &nbdFakeServer{data: data, structured: true, dirty: []vmCopyRange{{Start: 1 << 20, Length: 65536}, {Start: 5 << 20, Length: 1 << 20}}}
	client, host := net.Pipe()
	go server.serve(t, host)
	disk, err := nbdOpenExport(client, "vda", "kvm:test/vda", "qcow2", []string{"qemu:dirty-bitmap:backup-vda"})
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	if server.export != "vda" {
		t.Fatalf("export %q", server.export)
	}
	dirty, err := disk.Dirty("qemu:dirty-bitmap:backup-vda")
	if err != nil || len(dirty) != 2 || dirty[0] != server.dirty[0] || dirty[1] != server.dirty[1] {
		t.Fatalf("dirty %+v %v", dirty, err)
	}
	if _, err := disk.Dirty("qemu:dirty-bitmap:other"); err == nil {
		t.Fatal("a context the server did not agree to must be refused")
	}
	if got := disk.Allocated(); len(got) != 1 || got[0].Length != int64(len(data)) {
		t.Fatalf("allocated %+v", got)
	}
}
