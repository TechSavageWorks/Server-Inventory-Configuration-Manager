package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// A small NBD client (the Network Block Device protocol, as qemu-nbd serves
// it; see the protocol document in the NBD project). KVM-family sources
// (kvmsource.go) export each disk read only with qemu-nbd on the source host
// and the application reads it through an SSH channel, so nothing but the
// disk's bytes crosses the network and nothing is installed on the host.
//
// The client asks for structured replies so qemu-nbd sends holes and zero
// areas as a header without their bytes, and for the base:allocation meta
// context so Allocated lists only areas that hold data. Every request is
// read only: the client never sends a write, trim or flush.

const (
	nbdMagic          = 0x4e42444d41474943 // "NBDMAGIC"
	nbdOptMagic       = 0x49484156454f5054 // "IHAVEOPT"
	nbdOptReplyMagic  = 0x0003e889045565a9
	nbdRequestMagic   = 0x25609513
	nbdSimpleMagic    = 0x67446698
	nbdStructMagic    = 0x668e33ef
	nbdFlagFixed      = 1
	nbdFlagNoZeroes   = 2
	nbdOptGo          = 7
	nbdOptStructured  = 8
	nbdOptSetMeta     = 10
	nbdRepAck         = 1
	nbdRepInfo        = 3
	nbdRepMetaContext = 4
	nbdInfoExport     = 0
	nbdCmdRead        = 0
	nbdCmdDisconnect  = 2
	nbdCmdBlockStatus = 7
	nbdReplyDone      = 1
	nbdChunkNone      = 0
	nbdChunkData      = 1
	nbdChunkHole      = 2
	nbdChunkStatus    = 5
	nbdChunkError     = 32769
	nbdChunkErrorAt   = 32770
	nbdStateHole      = 1
	// nbdMaxRead is the largest read sent at once; qemu-nbd takes 32 MB.
	nbdMaxRead = 32 << 20
	// nbdStatusSpan is how much one block status request asks about.
	nbdStatusSpan = 1 << 30
	nbdMetaName   = "base:allocation"
)

// nbdDisk is one export opened read only. It is safe for one reader at a
// time; ReadAt holds a lock, so the copy engine's read-ahead is serialised.
type nbdDisk struct {
	mu          sync.Mutex
	conn        net.Conn
	size        int64
	structured  bool
	metaContext uint32
	hasMeta     bool
	// export is the export's name ("" is the server's default); contexts
	// are the meta contexts the server agreed to, by name.
	export    string
	wanted    []string
	contexts  map[string]uint32
	handle    uint64
	name      string
	format    string
	allocated []vmCopyRange
	allocRead bool
	closeOnce sync.Once
	onClose   func()
}

// nbdOpen negotiates with a server on conn and opens its default export.
// name describes the disk in copy records; format is the image format it
// was exported from (qcow2, raw), shown only in its information.
func nbdOpen(conn net.Conn, name, format string) (*nbdDisk, error) {
	return nbdOpenExport(conn, "", name, format, nil)
}

// nbdOpenExport opens a named export and asks for more meta contexts
// beside base:allocation, such as a dirty bitmap
// ("qemu:dirty-bitmap:<name>"), read with Status.
func nbdOpenExport(conn net.Conn, export, name, format string, contexts []string) (*nbdDisk, error) {
	disk := &nbdDisk{conn: conn, name: name, format: format, export: export, wanted: contexts, contexts: map[string]uint32{}}
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	if err := disk.handshake(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("the disk export did not answer as expected: %w", err)
	}
	conn.SetDeadline(time.Time{})
	return disk, nil
}

func (d *nbdDisk) handshake() error {
	var head [18]byte
	if _, err := io.ReadFull(d.conn, head[:]); err != nil {
		return err
	}
	if binary.BigEndian.Uint64(head[0:]) != nbdMagic || binary.BigEndian.Uint64(head[8:]) != nbdOptMagic {
		return errors.New("not an NBD server using the newstyle handshake")
	}
	flags := binary.BigEndian.Uint16(head[16:])
	if flags&nbdFlagFixed == 0 {
		return errors.New("the server does not take fixed newstyle options")
	}
	client := uint32(nbdFlagFixed)
	if flags&nbdFlagNoZeroes != 0 {
		client |= nbdFlagNoZeroes
	}
	if err := binary.Write(d.conn, binary.BigEndian, client); err != nil {
		return err
	}
	// Structured replies first: without them, holes travel as zeros.
	if err := d.sendOption(nbdOptStructured, nil); err != nil {
		return err
	}
	// The server answers with a bare acknowledgement, or an error when it
	// has no structured replies.
	if _, err := d.optionReplies(nbdOptStructured); err == nil {
		d.structured = true
	}
	if d.structured {
		var data bytes.Buffer
		names := append([]string{nbdMetaName}, d.wanted...)
		binary.Write(&data, binary.BigEndian, uint32(len(d.export)))
		data.WriteString(d.export)
		binary.Write(&data, binary.BigEndian, uint32(len(names)))
		for _, n := range names {
			binary.Write(&data, binary.BigEndian, uint32(len(n)))
			data.WriteString(n)
		}
		if err := d.sendOption(nbdOptSetMeta, data.Bytes()); err != nil {
			return err
		}
		replies, err := d.optionReplies(nbdOptSetMeta)
		if err != nil {
			return err
		}
		for _, r := range replies {
			if r.kind == nbdRepMetaContext && len(r.data) >= 4 {
				id, n := binary.BigEndian.Uint32(r.data), string(r.data[4:])
				d.contexts[n] = id
				if n == nbdMetaName {
					d.metaContext, d.hasMeta = id, true
				}
			}
		}
	}
	var data bytes.Buffer
	binary.Write(&data, binary.BigEndian, uint32(len(d.export)))
	data.WriteString(d.export)
	binary.Write(&data, binary.BigEndian, uint16(0))
	if err := d.sendOption(nbdOptGo, data.Bytes()); err != nil {
		return err
	}
	replies, err := d.optionReplies(nbdOptGo)
	if err != nil {
		return err
	}
	for _, r := range replies {
		if r.kind == nbdRepInfo && len(r.data) >= 12 && binary.BigEndian.Uint16(r.data) == nbdInfoExport {
			d.size = int64(binary.BigEndian.Uint64(r.data[2:]))
		}
	}
	if d.size <= 0 {
		return errors.New("the server did not say how large the disk is")
	}
	return nil
}

func (d *nbdDisk) sendOption(option uint32, data []byte) error {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint64(nbdOptMagic))
	binary.Write(&b, binary.BigEndian, option)
	binary.Write(&b, binary.BigEndian, uint32(len(data)))
	b.Write(data)
	_, err := d.conn.Write(b.Bytes())
	return err
}

type nbdOptionReply struct {
	kind uint32
	data []byte
}

// optionReplies reads replies to option until its ACK. An error reply ends
// with an error carrying the server's message.
func (d *nbdDisk) optionReplies(option uint32) ([]nbdOptionReply, error) {
	replies := []nbdOptionReply{}
	for i := 0; i < 1024; i++ {
		var head [20]byte
		if _, err := io.ReadFull(d.conn, head[:]); err != nil {
			return nil, err
		}
		if binary.BigEndian.Uint64(head[0:]) != nbdOptReplyMagic {
			return nil, errors.New("a reply to an option had the wrong magic number")
		}
		if got := binary.BigEndian.Uint32(head[8:]); got != option {
			return nil, fmt.Errorf("a reply named option %d, not %d", got, option)
		}
		kind, length := binary.BigEndian.Uint32(head[12:]), binary.BigEndian.Uint32(head[16:])
		if length > 1<<20 {
			return nil, errors.New("an option reply was too long")
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(d.conn, data); err != nil {
			return nil, err
		}
		if kind&0x80000000 != 0 {
			message := string(data)
			if message == "" {
				message = fmt.Sprintf("error %#x", kind)
			}
			return nil, errors.New("the server refused: " + message)
		}
		if kind == nbdRepAck {
			return replies, nil
		}
		replies = append(replies, nbdOptionReply{kind: kind, data: data})
	}
	return nil, errors.New("the server sent too many option replies")
}

func (d *nbdDisk) Size() int64      { return d.size }
func (d *nbdDisk) Describe() string { return d.name }

func (d *nbdDisk) Info() vmDiskInfo {
	return vmDiskInfo{Path: d.name, Format: "raw", FormatName: "Disk read over NBD (" + vmNonEmpty(d.format, "raw") + " on the source host)", VirtualSize: d.size}
}

func (d *nbdDisk) request(command uint16, offset int64, length uint32) (uint64, error) {
	d.handle++
	var b [28]byte
	binary.BigEndian.PutUint32(b[0:], nbdRequestMagic)
	binary.BigEndian.PutUint16(b[4:], 0)
	binary.BigEndian.PutUint16(b[6:], command)
	binary.BigEndian.PutUint64(b[8:], d.handle)
	binary.BigEndian.PutUint64(b[16:], uint64(offset))
	binary.BigEndian.PutUint32(b[24:], length)
	_, err := d.conn.Write(b[:])
	return d.handle, err
}

// ReadAt reads len(p) bytes at offset; reads past the end are cut and end
// with io.EOF.
func (d *nbdDisk) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, errors.New("negative offset")
	}
	if offset >= d.size {
		return 0, io.EOF
	}
	want := p
	short := false
	if rest := d.size - offset; int64(len(want)) > rest {
		want, short = want[:rest], true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	done := 0
	for done < len(want) {
		part := len(want) - done
		if part > nbdMaxRead {
			part = nbdMaxRead
		}
		if err := d.readLocked(want[done:done+part], offset+int64(done)); err != nil {
			return done, err
		}
		done += part
	}
	if short {
		return done, io.EOF
	}
	return done, nil
}

func (d *nbdDisk) readLocked(p []byte, offset int64) error {
	d.conn.SetDeadline(time.Now().Add(5 * time.Minute))
	defer d.conn.SetDeadline(time.Time{})
	handle, err := d.request(nbdCmdRead, offset, uint32(len(p)))
	if err != nil {
		return err
	}
	if !d.structured {
		if err := d.simpleReply(handle); err != nil {
			return err
		}
		_, err := io.ReadFull(d.conn, p)
		return err
	}
	// Areas no chunk names read as zeros (a hole or zero area may also be
	// sent as a chunk of its own).
	for i := range p {
		p[i] = 0
	}
	for {
		flags, kind, payload, err := d.chunk(handle, p, offset)
		if err != nil {
			return err
		}
		_ = payload
		_ = kind
		if flags&nbdReplyDone != 0 {
			return nil
		}
	}
}

func (d *nbdDisk) simpleReply(handle uint64) error {
	var head [16]byte
	if _, err := io.ReadFull(d.conn, head[:]); err != nil {
		return err
	}
	if binary.BigEndian.Uint32(head[0:]) != nbdSimpleMagic {
		return errors.New("a reply had the wrong magic number")
	}
	if code := binary.BigEndian.Uint32(head[4:]); code != 0 {
		return fmt.Errorf("the source host could not read the disk (error %d)", code)
	}
	if binary.BigEndian.Uint64(head[8:]) != handle {
		return errors.New("a reply answered another request")
	}
	return nil
}

// chunk reads one structured reply chunk for handle. Data chunks of a read
// are placed in p (which covers offset); a block status chunk's payload is
// returned to the caller.
func (d *nbdDisk) chunk(handle uint64, p []byte, offset int64) (uint16, uint16, []byte, error) {
	var head [20]byte
	if _, err := io.ReadFull(d.conn, head[:]); err != nil {
		return 0, 0, nil, err
	}
	magic := binary.BigEndian.Uint32(head[0:])
	if magic == nbdSimpleMagic {
		// An error to a request may still come as a simple reply.
		code := binary.BigEndian.Uint32(head[4:])
		return nbdReplyDone, 0, nil, fmt.Errorf("the source host could not read the disk (error %d)", code)
	}
	if magic != nbdStructMagic {
		return 0, 0, nil, errors.New("a reply had the wrong magic number")
	}
	flags, kind := binary.BigEndian.Uint16(head[4:]), binary.BigEndian.Uint16(head[6:])
	if binary.BigEndian.Uint64(head[8:]) != handle {
		return 0, 0, nil, errors.New("a reply answered another request")
	}
	length := binary.BigEndian.Uint32(head[16:])
	switch kind {
	case nbdChunkNone:
		if length != 0 {
			return 0, 0, nil, errors.New("an empty reply had a length")
		}
		return flags, kind, nil, nil
	case nbdChunkData:
		if length < 8 {
			return 0, 0, nil, errors.New("a data reply was too short")
		}
		var at [8]byte
		if _, err := io.ReadFull(d.conn, at[:]); err != nil {
			return 0, 0, nil, err
		}
		start := int64(binary.BigEndian.Uint64(at[:])) - offset
		size := int64(length - 8)
		if start < 0 || start+size > int64(len(p)) {
			return 0, 0, nil, errors.New("a data reply fell outside the read")
		}
		if _, err := io.ReadFull(d.conn, p[start:start+size]); err != nil {
			return 0, 0, nil, err
		}
		return flags, kind, nil, nil
	case nbdChunkHole:
		if length != 12 {
			return 0, 0, nil, errors.New("a hole reply had the wrong length")
		}
		var hole [12]byte
		if _, err := io.ReadFull(d.conn, hole[:]); err != nil {
			return 0, 0, nil, err
		}
		start := int64(binary.BigEndian.Uint64(hole[:])) - offset
		size := int64(binary.BigEndian.Uint32(hole[8:]))
		if start < 0 || start+size > int64(len(p)) {
			return 0, 0, nil, errors.New("a hole reply fell outside the read")
		}
		return flags, kind, nil, nil
	case nbdChunkError, nbdChunkErrorAt:
		if length > 1<<16 {
			return 0, 0, nil, errors.New("an error reply was too long")
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(d.conn, data); err != nil {
			return 0, 0, nil, err
		}
		message := ""
		if len(data) >= 6 {
			n := int(binary.BigEndian.Uint16(data[4:]))
			if 6+n <= len(data) {
				message = string(data[6 : 6+n])
			}
		}
		if message == "" && len(data) >= 4 {
			message = fmt.Sprintf("error %d", binary.BigEndian.Uint32(data))
		}
		return flags, kind, nil, errors.New("the source host could not read the disk: " + message)
	default:
		if length > 1<<24 {
			return 0, 0, nil, errors.New("a reply was too long")
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(d.conn, data); err != nil {
			return 0, 0, nil, err
		}
		return flags, kind, data, nil
	}
}

// Allocated lists the areas that hold data, from the server's
// base:allocation context. It is read once; nil means the server could not
// say, so every byte is read.
func (d *nbdDisk) Allocated() []vmCopyRange {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.allocRead {
		return d.allocated
	}
	d.allocRead = true
	if !d.hasMeta {
		return nil
	}
	ranges, err := d.blockStatusLocked(d.metaContext, false)
	if err != nil {
		return nil
	}
	d.allocated = ranges
	return ranges
}

// Dirty lists the areas a dirty bitmap context marks as written. An error
// means the bitmap could not be read, so the caller reads in full.
func (d *nbdDisk) Dirty(context string) ([]vmCopyRange, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	id, ok := d.contexts[context]
	if !ok {
		return nil, errors.New("the server did not offer " + context)
	}
	return d.blockStatusLocked(id, true)
}

// blockStatusLocked reads one meta context over the whole disk. For
// base:allocation the areas without the hole flag are kept; for a dirty
// bitmap (dirty true) the areas with flag 1 (dirty) are kept.
func (d *nbdDisk) blockStatusLocked(context uint32, dirty bool) ([]vmCopyRange, error) {
	d.conn.SetDeadline(time.Now().Add(10 * time.Minute))
	defer d.conn.SetDeadline(time.Time{})
	ranges := []vmCopyRange{}
	offset := int64(0)
	for offset < d.size {
		span := d.size - offset
		if span > nbdStatusSpan {
			span = nbdStatusSpan
		}
		handle, err := d.request(nbdCmdBlockStatus, offset, uint32(span))
		if err != nil {
			return nil, err
		}
		covered := int64(0)
		for {
			flags, kind, payload, err := d.chunk(handle, nil, offset)
			if err != nil {
				return nil, err
			}
			if kind == nbdChunkStatus {
				if len(payload) < 4 || (len(payload)-4)%8 != 0 {
					return nil, errors.New("a block status reply had the wrong length")
				}
				if binary.BigEndian.Uint32(payload) == context {
					at := offset
					for i := 4; i < len(payload); i += 8 {
						length := int64(binary.BigEndian.Uint32(payload[i:]))
						state := binary.BigEndian.Uint32(payload[i+4:])
						if length <= 0 {
							return nil, errors.New("a block status reply named an empty area")
						}
						if at+length > d.size {
							length = d.size - at
						}
						if keep := state&nbdStateHole == 0; dirty && state&1 != 0 || !dirty && keep {
							if n := len(ranges); n > 0 && ranges[n-1].Start+ranges[n-1].Length == at {
								ranges[n-1].Length += length
							} else {
								ranges = append(ranges, vmCopyRange{Start: at, Length: length})
							}
						}
						at += length
						if at >= d.size {
							break
						}
					}
					if c := at - offset; c > covered {
						covered = c
					}
				}
			}
			if flags&nbdReplyDone != 0 {
				break
			}
		}
		if covered <= 0 {
			return nil, errors.New("a block status reply covered nothing")
		}
		offset += covered
	}
	return ranges, nil
}

// Close ends the export. It does not wait for a read in progress: closing
// the connection ends it, so a stopped round never hangs on a slow host.
func (d *nbdDisk) Close() error {
	var err error
	d.closeOnce.Do(func() {
		err = d.conn.Close()
		if d.onClose != nil {
			d.onClose()
		}
	})
	return err
}
