//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

const (
	replFsctlQueryUsnJournal      = 0x000900F4
	replFsctlReadUsnJournal       = 0x000900BB
	replFsctlGetVolumeBitmap      = 0x0009006F
	replFsctlGetRetrievalPointers = 0x00090073
	replFsctlGetNtfsVolumeData    = 0x00090064
	replFsctlCreateUsnJournal     = 0x000900E7
	replErrorJournalNotActive     = windows.Errno(1179)
	replErrorJournalEntryDeleted  = windows.Errno(1181)
	// Change journal reasons for named streams (alternate data streams).
	replUsnNamedData = 0x00000010 | 0x00000020 | 0x00000040
)

var (
	replKernel32       = windows.NewLazySystemDLL("kernel32.dll")
	replProcOpenFileID = replKernel32.NewProc("OpenFileById")
	replVolumeGUID     = regexp.MustCompile(`\{([0-9A-Fa-f-]{36})\}`)
)

// replMark is a volume's change journal position at one moment.
type replMark struct {
	ID     uint64
	First  int64 // the oldest record still there
	Lowest int64
	Next   int64
	Size   int64 // the most it may hold
}

// reaches says whether every record from a position on is still there. Lowest
// is only where this journal began; what was cut off since shows in First. A
// read from position 0 would start at First without an error (rule 425).
func (m replMark) reaches(from int64) bool {
	return from >= m.Lowest && from >= m.First
}

func replOpenVolume(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}

func replQueryJournal(volume windows.Handle) (replMark, error) {
	out := make([]byte, 80)
	var returned uint32
	if err := windows.DeviceIoControl(volume, replFsctlQueryUsnJournal, nil, 0, &out[0], uint32(len(out)), &returned, nil); err != nil {
		return replMark{}, err
	}
	return replMark{ID: binary.LittleEndian.Uint64(out), First: int64(binary.LittleEndian.Uint64(out[8:])), Next: int64(binary.LittleEndian.Uint64(out[16:])), Lowest: int64(binary.LittleEndian.Uint64(out[24:])), Size: int64(binary.LittleEndian.Uint64(out[40:]))}, nil
}

// replJournalMarks reads the journal position of every simple NTFS volume
// on the disks. Volumes without a journal are left out (read in full).
func replJournalMarks(numbers []int) map[string]replMark {
	marks := map[string]replMark{}
	for _, number := range numbers {
		volumes, err := vmDiskVolumes(number)
		if err != nil {
			continue
		}
		for _, volume := range volumes {
			if volume.FileSystem != "NTFS" || volume.Layout != nil {
				continue
			}
			handle, err := replOpenVolume(strings.TrimSuffix(volume.Name, `\`))
			if err != nil {
				continue
			}
			mark, err := replQueryJournal(handle)
			if errors.Is(err, replErrorJournalNotActive) {
				// A volume without a change journal gets a small one (32 MB),
				// as backup and search software do; tracking needs it.
				in := make([]byte, 16)
				binary.LittleEndian.PutUint64(in, 32<<20)
				binary.LittleEndian.PutUint64(in[8:], 8<<20)
				var returned uint32
				if windows.DeviceIoControl(handle, replFsctlCreateUsnJournal, &in[0], 16, nil, 0, &returned, nil) == nil {
					mark, err = replQueryJournal(handle)
				}
			}
			if err == nil {
				marks[volume.Name] = mark
			}
			windows.CloseHandle(handle)
		}
	}
	return marks
}

// replReadJournal lists the files changed between two journal positions:
// each file reference with the reasons seen, and each parent folder. open
// follows the records before mark (rule 416).
func replReadJournal(ctx context.Context, volume windows.Handle, id uint64, from, to int64, limit int, open replOpenFiles, mark int64) (files map[uint64]uint32, folders map[uint64]bool, err error) {
	files, folders = map[uint64]uint32{}, map[uint64]bool{}
	err = replWalkJournal(ctx, volume, id, from, to, func(r replUsnRecord) error {
		files[r.File] |= r.Reasons
		folders[r.Parent] = true
		if r.USN < mark {
			open.note(r.File, r.Parent, r.Reasons)
		}
		if len(files)+len(folders) > limit {
			return fmt.Errorf("more than %d files changed", limit)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return files, folders, nil
}

// replOpenAt finds every changed file still open at a journal position, from
// everything the journal still holds, and where that began. With
// errReplOpenUnknown it returns those it found, which may not be all.
func replOpenAt(ctx context.Context, volume windows.Handle, mark replMark, started time.Time) (replOpenFiles, int64, error) {
	open, oldest := replOpenFiles{}, time.Time{}
	first, err := replReadCutJournal(mark.First, func(first int64) error {
		open, oldest = replOpenFiles{}, time.Time{}
		return replWalkJournal(ctx, volume, mark.ID, first, mark.Next, func(r replUsnRecord) error {
			if oldest.IsZero() {
				oldest = r.At
			}
			open.note(r.File, r.Parent, r.Reasons)
			if len(open) > replTrackMaxFiles {
				return fmt.Errorf("more than %d files are open", replTrackMaxFiles)
			}
			return nil
		})
	}, func() (int64, error) {
		now, err := replQueryJournal(volume)
		if err == nil && now.ID != mark.ID {
			err = errors.New("the change journal was made again")
		}
		return now.First, err
	})
	if err != nil {
		return nil, first, err
	}
	if !replJournalReachesStart(first, oldest, started) {
		return open, first, errReplOpenUnknown
	}
	return open, first, nil
}

// replUsnRecord is what a round needs of one change journal record.
type replUsnRecord struct {
	USN          int64
	File, Parent uint64
	Reasons      uint32
	At           time.Time
}

// replWalkJournal calls each for the records from one journal position up to
// another.
func replWalkJournal(ctx context.Context, volume windows.Handle, id uint64, from, to int64, each func(replUsnRecord) error) error {
	in := make([]byte, 40)
	out := make([]byte, 256<<10)
	start := from
	for start < to {
		if err := ctx.Err(); err != nil {
			return err
		}
		binary.LittleEndian.PutUint64(in[0:], uint64(start))
		binary.LittleEndian.PutUint32(in[8:], 0xFFFFFFFF)
		binary.LittleEndian.PutUint32(in[12:], 0)
		binary.LittleEndian.PutUint64(in[16:], 0)
		binary.LittleEndian.PutUint64(in[24:], 0)
		binary.LittleEndian.PutUint64(in[32:], id)
		var returned uint32
		if err := windows.DeviceIoControl(volume, replFsctlReadUsnJournal, &in[0], uint32(len(in)), &out[0], uint32(len(out)), &returned, nil); errors.Is(err, replErrorJournalEntryDeleted) {
			return errReplJournalCut
		} else if err != nil {
			return fmt.Errorf("reading the change journal: %w", err)
		}
		if returned < 8 {
			break
		}
		next := int64(binary.LittleEndian.Uint64(out))
		done := false
		for at := uint32(8); at+60 <= returned; {
			length := binary.LittleEndian.Uint32(out[at:])
			if length < 60 || at+length > returned {
				return errors.New("the change journal returned a malformed record")
			}
			record := out[at : at+length]
			if major := binary.LittleEndian.Uint16(record[4:]); major != 2 {
				return fmt.Errorf("the change journal uses version %d records", major)
			}
			usn := int64(binary.LittleEndian.Uint64(record[24:]))
			if usn >= to {
				done = true
				break
			}
			written := windows.Filetime{LowDateTime: binary.LittleEndian.Uint32(record[32:]), HighDateTime: binary.LittleEndian.Uint32(record[36:])}
			if err := each(replUsnRecord{USN: usn, File: binary.LittleEndian.Uint64(record[8:]), Parent: binary.LittleEndian.Uint64(record[16:]), Reasons: binary.LittleEndian.Uint32(record[40:]), At: time.Unix(0, written.Nanoseconds())}); err != nil {
				return err
			}
			at += length
		}
		if done || next <= start {
			break
		}
		start = next
	}
	return nil
}

func replNTFSGeometry(volume windows.Handle) (clusterSize, clusters int64, err error) {
	out := make([]byte, 128)
	var returned uint32
	if err := windows.DeviceIoControl(volume, replFsctlGetNtfsVolumeData, nil, 0, &out[0], uint32(len(out)), &returned, nil); err != nil {
		return 0, 0, err
	}
	clusters = int64(binary.LittleEndian.Uint64(out[16:]))
	clusterSize = int64(binary.LittleEndian.Uint32(out[44:]))
	if clusterSize <= 0 || clusters <= 0 {
		return 0, 0, errors.New("the volume reported no clusters")
	}
	return clusterSize, clusters, nil
}

func replVolumeBitmap(volume windows.Handle, clusters int64) ([]byte, error) {
	in := make([]byte, 8)
	out := make([]byte, 16+(clusters+7)/8+8)
	var returned uint32
	if err := windows.DeviceIoControl(volume, replFsctlGetVolumeBitmap, &in[0], 8, &out[0], uint32(len(out)), &returned, nil); err != nil {
		return nil, fmt.Errorf("reading the volume bitmap: %w", err)
	}
	if size := int64(binary.LittleEndian.Uint64(out[8:])); size != clusters {
		return nil, fmt.Errorf("the volume bitmap covers %d clusters, not %d", size, clusters)
	}
	return append([]byte(nil), out[16:16+(clusters+7)/8]...), nil
}

// replRetrievalRuns lists where a file stream lies on its volume.
func replRetrievalRuns(file windows.Handle) ([]replRun, error) {
	runs, err := replRetrievalLayout(file)
	return replWithoutHoles(runs), err
}

// replRetrievalLayout is replRetrievalRuns with the parts that hold no
// clusters (replHole), so that a place in the stream can be found in it.
func replRetrievalLayout(file windows.Handle) ([]replRun, error) {
	runs := []replRun{}
	in := make([]byte, 8)
	out := make([]byte, 64<<10)
	vcn := int64(0)
	for {
		binary.LittleEndian.PutUint64(in, uint64(vcn))
		var returned uint32
		err := windows.DeviceIoControl(file, replFsctlGetRetrievalPointers, &in[0], 8, &out[0], uint32(len(out)), &returned, nil)
		if errors.Is(err, windows.ERROR_HANDLE_EOF) {
			return runs, nil // resident or empty: kept in the MFT record
		}
		more := errors.Is(err, windows.ERROR_MORE_DATA)
		if err != nil && !more {
			return nil, err
		}
		count := int(binary.LittleEndian.Uint32(out))
		previous := int64(binary.LittleEndian.Uint64(out[8:]))
		for i := 0; i < count && 16+i*16+16 <= int(returned); i++ {
			next := int64(binary.LittleEndian.Uint64(out[16+i*16:]))
			lcn := int64(binary.LittleEndian.Uint64(out[24+i*16:]))
			if lcn < 0 {
				lcn = replHole
			}
			if next > previous {
				runs = append(runs, replRun{Start: lcn, Count: next - previous})
			}
			previous = next
		}
		if !more || count == 0 {
			return runs, nil
		}
		vcn = previous
	}
}

func replOpenByID(hint windows.Handle, id uint64) (windows.Handle, error) {
	return replOpenByIDWith(hint, id, windows.FILE_FLAG_BACKUP_SEMANTICS)
}

func replOpenAttributes(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, 0x80, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
}

// replPathLayout is replPathRuns with the stream's holes.
func replPathLayout(path string) ([]replRun, error) {
	handle, err := replOpenAttributes(path)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(handle)
	return replRetrievalLayout(handle)
}

// replPathRuns opens a path on the shadow copy and lists its runs.
func replPathRuns(path string) ([]replRun, error) {
	handle, err := replOpenAttributes(path)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(handle)
	return replRetrievalRuns(handle)
}

func replFinalPath(handle windows.Handle) (string, error) {
	buffer := make([]uint16, 1024)
	n, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0x2 /* VOLUME_NAME_NT */)
	if err != nil {
		return "", err
	}
	if int(n) >= len(buffer) {
		buffer = make([]uint16, n+1)
		if n, err = windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0x2); err != nil {
			return "", err
		}
	}
	return `\\?\GLOBALROOT` + windows.UTF16ToString(buffer[:n]), nil
}

// replStreamNames lists a file's named streams (":name:$DATA").
func replStreamNames(handle windows.Handle) ([]string, error) {
	buffer := make([]byte, 64<<10)
	if err := windows.GetFileInformationByHandleEx(handle, windows.FileStreamInfo, &buffer[0], uint32(len(buffer))); err != nil {
		if errors.Is(err, windows.ERROR_HANDLE_EOF) {
			return nil, nil
		}
		return nil, err
	}
	names := []string{}
	for at := 0; at+24 <= len(buffer); {
		next := int(binary.LittleEndian.Uint32(buffer[at:]))
		length := int(binary.LittleEndian.Uint32(buffer[at+4:]))
		if at+24+length > len(buffer) {
			break
		}
		raw := buffer[at+24 : at+24+length]
		name := make([]uint16, length/2)
		for i := range name {
			name[i] = binary.LittleEndian.Uint16(raw[i*2:])
		}
		if text := windows.UTF16ToString(name); text != "::$DATA" {
			names = append(names, text)
		}
		if next == 0 {
			break
		}
		at += next
	}
	return names, nil
}

// The NTFS metadata files read in full on every tracked round. The first
// four must answer or the volume is read in full.
var replMetaRequired = []string{`$MFT`, `$MFTMirr`, `$LogFile`, `$Bitmap`}

// replMetaRecords are the MFT record numbers of replMetaRequired.
var replMetaRecords = []int64{0, 1, 2, 6}

// replMFTReader reads MFT records straight from a shadowed volume, for
// files Windows will not open even on a shadow copy ($LogFile on Windows
// Server 2025, some files under System Volume Information).
type replMFTReader struct {
	volume      windows.Handle
	clusterSize int64
	recordSize  int64
	validLength int64 // bytes of the MFT in use
	mftRuns     []replRun
}

func newReplMFTReader(device string) (*replMFTReader, error) {
	volume, err := replOpenVolume(device)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 128)
	var returned uint32
	if err := windows.DeviceIoControl(volume, replFsctlGetNtfsVolumeData, nil, 0, &out[0], uint32(len(out)), &returned, nil); err != nil {
		windows.CloseHandle(volume)
		return nil, err
	}
	r := &replMFTReader{volume: volume, clusterSize: int64(binary.LittleEndian.Uint32(out[44:])), recordSize: int64(binary.LittleEndian.Uint32(out[48:])), validLength: int64(binary.LittleEndian.Uint64(out[56:]))}
	mftStart := int64(binary.LittleEndian.Uint64(out[64:]))
	if r.clusterSize <= 0 || r.recordSize < 1024 || r.recordSize > 65536 || mftStart <= 0 {
		r.Close()
		return nil, errors.New("the volume reported an unexpected MFT layout")
	}
	// Record 0 is $MFT itself, at the MFT's first cluster.
	r.mftRuns = []replRun{{Start: mftStart, Count: (r.recordSize + r.clusterSize - 1) / r.clusterSize}}
	runs, _, err := r.Runs(0)
	if err != nil || len(runs) == 0 || runs[0].Start != mftStart {
		r.Close()
		if err == nil {
			err = errors.New("the MFT does not start where the volume says")
		}
		return nil, fmt.Errorf("reading the MFT's own record: %w", err)
	}
	r.mftRuns = runs
	return r, nil
}

func (r *replMFTReader) Close() {
	if r.volume != 0 {
		windows.CloseHandle(r.volume)
		r.volume = 0
	}
}

// Runs returns the runs of every non-resident attribute of one record and
// its sequence number.
func (r *replMFTReader) Runs(record int64) ([]replRun, uint16, error) {
	offset, err := replMFTOffset(r.mftRuns, r.clusterSize, record*r.recordSize)
	if err != nil {
		return nil, 0, err
	}
	const align = 4096
	start := offset / align * align
	buffer := make([]byte, (offset+r.recordSize-start+align-1)/align*align)
	var read uint32
	overlapped := windows.Overlapped{Offset: uint32(start), OffsetHigh: uint32(start >> 32)}
	if err := windows.ReadFile(r.volume, buffer, &read, &overlapped); err != nil {
		return nil, 0, err
	}
	if int64(read) < offset-start+r.recordSize {
		return nil, 0, errors.New("the MFT record could not be read in full")
	}
	return replMFTRuns(buffer[offset-start : offset-start+r.recordSize])
}

// Scan reads the MFT in order and calls each for every record. The MFT's
// data runs come first in its record, so the runs up to the MFT's valid
// length are its data.
func (r *replMFTReader) Scan(ctx context.Context, each func(index int64, record []byte) error) error {
	const piece = 4 << 20
	buffer := make([]byte, piece)
	pending := []byte{}
	index, done := int64(0), int64(0)
	for _, run := range r.mftRuns {
		for cluster := int64(0); cluster < run.Count && done < r.validLength; {
			if err := ctx.Err(); err != nil {
				return err
			}
			count := run.Count - cluster
			if count > piece/r.clusterSize {
				count = piece / r.clusterSize
			}
			size := count * r.clusterSize
			at := (run.Start + cluster) * r.clusterSize
			var read uint32
			overlapped := windows.Overlapped{Offset: uint32(at), OffsetHigh: uint32(at >> 32)}
			if err := windows.ReadFile(r.volume, buffer[:size], &read, &overlapped); err != nil {
				return fmt.Errorf("reading the MFT: %w", err)
			}
			if int64(read) != size {
				return errors.New("the MFT could not be read in full")
			}
			if remaining := r.validLength - done; size > remaining {
				size = remaining
			}
			pending = append(pending, buffer[:size]...)
			done += size
			cluster += count
			used := 0
			for ; int64(len(pending)-used) >= r.recordSize; used += int(r.recordSize) {
				if err := each(index, pending[used:used+int(r.recordSize)]); err != nil {
					return err
				}
				index++
			}
			pending = append(pending[:0], pending[used:]...)
		}
	}
	if done < r.validLength {
		return errors.New("the MFT's runs end before its valid length")
	}
	return nil
}

// replScanLocations reads a shadow copy's MFT and compares where each file
// lies with previous (see replMovedRuns).
func replScanLocations(ctx context.Context, device string, previous []uint64) ([]uint64, replMFTScan, error) {
	reader, err := newReplMFTReader(device)
	if err != nil {
		return nil, replMFTScan{}, err
	}
	defer reader.Close()
	return replMovedRuns(previous, func(each func(int64, []byte) error) error { return reader.Scan(ctx, each) })
}

var replMetaOptional = []string{`$MFT::$BITMAP`, `$Volume`, `$AttrDef`, `$Boot`, `$UpCase`, `$Secure:$SDS`, `$Secure:$SDH:$INDEX_ALLOCATION`, `$Secure:$SII:$INDEX_ALLOCATION`,
	`:$I30:$INDEX_ALLOCATION`, `$Extend:$I30:$INDEX_ALLOCATION`, `$Extend\$UsnJrnl:$J`, `$Extend\$UsnJrnl:$Max`, `$Extend\$Reparse:$R:$INDEX_ALLOCATION`, `$Extend\$ObjId:$O:$INDEX_ALLOCATION`,
	`$Extend\$Quota:$O:$INDEX_ALLOCATION`, `$Extend\$Quota:$Q:$INDEX_ALLOCATION`}

// replTrackedRuns lists what changed on a shadowed volume since the last
// round: clusters allocated or freed, metadata files and the files the
// journal names. open, the files open at the last round's mark, is read too
// and becomes those open at mark.
func replTrackedRuns(ctx context.Context, shadowRoot string, shadow windows.Handle, live windows.Handle, previous replVolumeTrack, prevBitmap, bitmap []byte, clusters int64, metadata []replRun, open replOpenFiles, mark int64, large *replLargeReads) ([]replRun, int, error) {
	runs := replToggled(prevBitmap, bitmap, clusters)
	// Every system file, from the MFT scan: the paths below miss those
	// Windows will not open (Access is denied for $Boot and $Bitmap on
	// Windows Server 2025).
	runs = append(runs, metadata...)
	var mft *replMFTReader
	defer func() {
		if mft != nil {
			mft.Close()
		}
	}()
	// fromRecord finds where a file lies from its MFT record, for files
	// Windows will not open even on a shadow copy.
	fromRecord := func(record int64) ([]replRun, uint16, error) {
		if mft == nil {
			reader, err := newReplMFTReader(strings.TrimSuffix(shadowRoot, `\`))
			if err != nil {
				return nil, 0, err
			}
			mft = reader
		}
		return mft.Runs(record)
	}
	for index, name := range replMetaRequired {
		found, err := replPathRuns(shadowRoot + name)
		if err != nil {
			var recordErr error
			found, _, recordErr = fromRecord(replMetaRecords[index])
			if recordErr != nil {
				return nil, 0, fmt.Errorf("%s: %v; from its MFT record: %w", name, err, recordErr)
			}
		}
		runs = append(runs, found...)
	}
	for _, name := range replMetaOptional {
		if found, err := replPathRuns(shadowRoot + name); err == nil {
			runs = append(runs, found...)
		}
	}
	now, err := replQueryJournal(live)
	if err != nil {
		return nil, 0, err
	}
	if now.ID != previous.JournalID {
		return nil, 0, errors.New("the change journal was reset since the last round")
	}
	if !now.reaches(previous.Mark) {
		return nil, 0, errReplJournalShort
	}
	before := open.list()
	files, folders, err := replReadJournal(ctx, live, now.ID, previous.Mark, now.Next, replTrackMaxFiles, open, mark)
	if err != nil {
		return nil, 0, err
	}
	for _, f := range before {
		files[f[0]] |= replUsnNamedData // whichever stream was written
		folders[f[1]] = true
	}
	hint, err := replOpenAttributes(shadowRoot)
	if err != nil {
		return nil, 0, err
	}
	defer windows.CloseHandle(hint)
	folders[5|5<<48] = true // the root folder
	add := func(id uint64, reasons uint32, folder bool) error {
		handle, err := replOpenByID(hint, id)
		if err != nil {
			if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
				return nil // deleted before the shadow copy, or reused
			}
			if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
				return err
			}
			// Every non-resident attribute of its record: data, named
			// streams and, for a folder, its index.
			found, sequence, recordErr := fromRecord(int64(id & 0xFFFFFFFFFFFF))
			if errors.Is(recordErr, errReplMFTUnused) || (recordErr == nil && sequence != uint16(id>>48)) {
				return nil // deleted before the shadow copy, or reused
			}
			if recordErr != nil {
				return fmt.Errorf("%v; from its MFT record: %w", err, recordErr)
			}
			runs = append(runs, found...)
			return nil
		}
		defer windows.CloseHandle(handle)
		found, err := replRetrievalRuns(handle)
		if err != nil {
			return err
		}
		runs = append(runs, found...)
		if !folder {
			before := len(runs) - len(found)
			defer func() {
				if size := replRunsClusters(runs[before:]) * previous.ClusterSize; size >= replLargeRead {
					if path, err := replFinalPath(handle); err == nil {
						_, held := open[id]
						large.add(strings.TrimPrefix(path, shadowRoot), size, held)
					}
				}
			}()
		}
		if !folder && reasons&replUsnNamedData == 0 {
			return nil
		}
		path, err := replFinalPath(handle)
		if err != nil {
			return err
		}
		if folder {
			if found, err := replPathRuns(path + `:$I30:$INDEX_ALLOCATION`); err == nil {
				runs = append(runs, found...)
			}
			return nil
		}
		streams, err := replStreamNames(handle)
		if err != nil {
			return err
		}
		for _, stream := range streams {
			found, err := replPathRuns(path + stream)
			if err != nil {
				return fmt.Errorf("%s%s: %w", path, stream, err)
			}
			runs = append(runs, found...)
		}
		return nil
	}
	for id, reasons := range files {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if err := add(id, reasons, false); err != nil {
			return nil, 0, fmt.Errorf("changed file %d: %w", id&0xFFFFFFFFFFFF, err)
		}
	}
	for id := range folders {
		if err := add(id, 0, true); err != nil {
			return nil, 0, fmt.Errorf("changed folder %d: %w", id&0xFFFFFFFFFFFF, err)
		}
	}
	return runs, len(files), nil
}

// replVolumeKey names a volume's tracking files by its GUID.
func replVolumeKey(name string) string {
	if match := replVolumeGUID.FindStringSubmatch(name); match != nil {
		return strings.ToLower(match[1])
	}
	return ""
}

type replTrackedVolume struct {
	key       string
	name      string
	label     string
	disk      int
	start     int64
	length    int64
	mark      replMark
	track     replVolumeTrack
	bitmap    []byte
	locations []uint64 // where each MFT record's data lies (replMFTLocation)
	hashes    []uint64 // each MFT record's hash (lighter rounds, rule 267)
	raw       []byte   // the bitmap as the volume holds it, shadow storage included
	folders   []replFolderSum
	sums      *replClusterSums
	tracked   []vmCopyRange // disk ranges tracking chose, for a check round
	check     bool
	disabled  string
	device    string // the round's shadow copy
}

// Coalesce adjacent diagnostic bytes during online copies, including the
// first pass. This does not opt the job into the reviewed final disk sweep.
func replBatchDiagnostics(ctx context.Context) bool {
	return ctx.Value(replReadKey{}) != replReadFinal || ctx.Value(replReviewedReadKey{}) == true
}

// replPlanTrackedRound shows free clusters of each simple NTFS volume as
// zeros and sets the round's changed ranges.
func replPlanTrackedRound(ctx context.Context, trackDir, job string, numbers []int, set *vmAgentDiskSet, marks map[string]replMark, idle map[string][]uint64, opened *replOpenedDisks, log func(string)) error {
	batch := replBatchDiagnostics(ctx)
	var store *replTrackStore
	state := replTrackState{Volumes: map[string]replVolumeTrack{}}
	if trackDir != "" {
		var err error
		if store, err = newReplTrackStore(trackDir, job); err != nil {
			return err
		}
		state = store.Load()
	}
	opened.Ranges, opened.Used = map[string][]vmCopyRange{}, nil
	volumes := []*replTrackedVolume{}
	now := time.Now()
	// The first durable checkpoint keeps a new tracking base. Short
	// incremental rounds that finish normally need no extra location files.
	opened.Passes = make(map[string]*replPassWriter)
	var carried = map[string]bool{}
	for _, number := range numbers {
		id := strconv.Itoa(number)
		source, _ := set.Sources[number].(*vmCompositeSource)
		if source == nil {
			continue
		}
		handled, changed := []vmCopyRange{}, []vmCopyRange{}
		full := false // read the whole disk: a check or a volume without tracking
		var pass *replPassRecord
		if store != nil {
			pass = store.LoadPass(id)
		}
		resume := pass.valid(source.Size())
		if pass != nil && !resume {
			full = true
			log(fmt.Sprintf("Disk %s: the old checkpoint cannot be verified. Comparing the whole disk.", id))
		}
		resumeWhy := ""  // why a resume could not follow the pass's base
		passable := true // every volume can be a pass's base
		diskVolumes := []*replTrackedVolume{}
		for _, info := range set.Volumes[number] {
			device := set.Shadows[info.Name]
			key := replVolumeKey(info.Name)
			if info.FileSystem != "NTFS" || info.Kind != "simple" || device == "" || key == "" || info.Length <= replTrackTail {
				continue
			}
			volume := &replTrackedVolume{key: key, name: info.Name, label: strings.Join(info.Mounts, ", "), disk: number, start: info.Start, length: info.Length}
			if volume.label == "" {
				volume.label = info.Name
			}
			shadow, err := replOpenVolume(device)
			if err != nil {
				log(fmt.Sprintf("%s: reading it in full (%v).", volume.label, err))
				full, passable = true, false
				resumeWhy = err.Error()
				continue
			}
			clusterSize, clusters, err := replNTFSGeometry(shadow)
			var bitmap []byte
			if err == nil {
				bitmap, err = replVolumeBitmap(shadow, clusters)
			}
			windows.CloseHandle(shadow)
			if err == nil && clusterSize*clusters > info.Length {
				err = errors.New("the file system is larger than its partition")
			}
			if err != nil {
				log(fmt.Sprintf("%s: reading it in full (%v).", volume.label, err))
				full, passable = true, false
				resumeWhy = err.Error()
				continue
			}
			// While tracking is off, a round reads everything and is a check
			// that may bring it back (rule 411); it is no base to resume from.
			volume.track = replVolumeTrack{ClusterSize: clusterSize, Clusters: clusters, replTrackRetry: state.Volumes[key].replTrackRetry}
			volume.disabled = state.Volumes[key].Disabled
			if volume.disabled != "" {
				passable = false
				opened.Notes = append(opened.Notes, replTrackOffNote(volume.label))
			}
			mark, haveMark := marks[info.Name]
			volume.mark, volume.device = mark, device
			if !haveMark {
				passable = false
			}
			previous, known := state.Volumes[key]
			// A resumed pass reads what changed since the pass began, so
			// it compares with the base the pass kept, not the last round.
			trackKey := key
			if resume {
				previous, known = pass.Volumes[key]
				trackKey = replPassKey(key)
			}
			reason, short, untilStart := "", false, false
			switch {
			case store == nil:
				reason = "no tracking folder"
			case !haveMark:
				reason = "the volume has no change journal"
			case !known:
				reason = "first round"
			case resume && (pass.Layout[key].Start != info.Start || pass.Layout[key].Length != info.Length):
				reason = "a partition moved or changed size"
			case resume && replFinalWhole(ctx, state.Volumes[key], now):
				reason = replFinalWholeText
			case volume.disabled != "" && resume:
				reason = "tracking was turned off: " + volume.disabled
			case previous.JournalID != mark.ID || previous.ClusterSize != clusterSize || previous.Clusters != clusters:
				reason = "the volume changed size or its journal was recreated"
			case !previous.OpenKnown:
				reason = "which files programs held open is not known from the last round"
			}
			// Where every file lies, to catch data that moved without
			// changing (the journal and bitmap miss such moves).
			var prevLocations []uint64
			if reason == "" {
				if prevLocations, err = store.LoadLocations(trackKey); err != nil {
					reason, prevLocations = "no record yet of where each file lies", nil
				}
			}
			var locations, hashes []uint64
			var scan replMFTScan
			var mftRuns []replRun
			var recordSize int64
			err = nil
			if store != nil {
				locations, scan, hashes, mftRuns, recordSize, err = replScanRecords(ctx, device, prevLocations)
				if err == nil {
					// Folders change without a journal record (rule 419).
					began := time.Now()
					if volume.folders, err = replReadFolders(ctx, device, clusterSize, scan.Folders); err == nil {
						log(fmt.Sprintf("%s: compared the lists of its folders, %s in %.1f s.", volume.label, vmFormatBytes(replRunsClusters(scan.Folders)*clusterSize), time.Since(began).Seconds()))
					}
				}
			}
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if reason == "" {
					reason = "reading where files lie: " + err.Error()
				}
				passable = false
			} else {
				volume.locations, volume.hashes, volume.raw = locations, hashes, bitmap
				// Shadow copy storage reads as free space: each round's
				// reuses the last one's clusters unseen, and it means
				// nothing on the copy.
				bitmap = replClearRuns(bitmap, clusters, scan.DiffArea)
			}
			if !source.WrapOverlay(info.Start, func(r io.ReaderAt) io.ReaderAt {
				return &vmFreeZeroReader{Reader: r, Bitmap: bitmap, ClusterSize: clusterSize, Clusters: clusters}
			}) {
				log(fmt.Sprintf("%s: reading it in full (its shadow copy is not laid over the disk).", volume.label))
				full, passable = true, false
				resumeWhy = "its shadow copy is not laid over the disk"
				continue
			}
			inUse := replRangeBytes(replVolumeToDisk(info.Start, clusterSize, replAllocatedRuns(bitmap, clusters)))
			volume.bitmap = bitmap
			if store != nil && clusters <= replSumsMaxClusters {
				source.WrapOverlay(info.Start, func(r io.ReaderAt) io.ReaderAt {
					volume.sums = &replClusterSums{batch: batch, Reader: r, Path: store.sumsPath(key), ClusterSize: clusterSize, Clusters: clusters}
					return volume.sums
				})
			}
			handled = append(handled, vmCopyRange{Start: info.Start, Length: info.Length})
			var tracked []vmCopyRange
			if reason == "" {
				prevBitmap, err := store.LoadBitmap(trackKey, len(bitmap))
				if err != nil {
					reason = err.Error()
				} else if resume && pass.Layout[key].Digest != replVolumeProof(prevBitmap, prevLocations) {
					reason = "the saved tracking files changed"
				} else if live, err := replOpenVolume(strings.TrimSuffix(info.Name, `\`)); err != nil {
					reason = err.Error()
				} else {
					open := replOpenFrom(previous.Open)
					var large replLargeReads
					runs, files, err := replTrackedRuns(ctx, device+`\`, 0, live, previous, prevBitmap, bitmap, clusters, scan.Metadata, open, mark.Next, &large)
					windows.CloseHandle(live)
					if err != nil {
						reason, short = err.Error(), errors.Is(err, errReplJournalShort)
					} else {
						for _, file := range idle[info.Name] {
							delete(open, file) // read once more by this round
						}
						volume.track.Open, volume.track.OpenKnown = open.list(), true
						runs = append(runs, scan.Moved...)
						// A page file stays open from the start of Windows, so
						// the journal names it every round (rule 426).
						runs = append(replSubtractRuns(runs, scan.DiffArea), replToggled(prevBitmap, bitmap, clusters)...)
						prevFolders, foldersErr := store.LoadFolders(trackKey)
						if foldersErr != nil {
							log(fmt.Sprintf("%s: reading the lists of all folders (no record yet of the last ones).", volume.label))
						}
						runs = append(runs, replChangedFolders(prevFolders, volume.folders)...)
						if !resume && volume.hashes != nil {
							// Lighter rounds (rule 267): only what changed in
							// $MFT, $Bitmap and the journal; without the last
							// round's record they are read whole, as before.
							if prevHashes, prevRaw, loadErr := store.LoadRecords(key, len(volume.raw)); loadErr == nil {
								if light, saved, lightErr := replLightenRuns(device+`\`, clusterSize, runs, mftRuns, recordSize, prevHashes, volume.hashes, prevRaw, volume.raw, previous.Mark); lightErr == nil {
									runs = light
									if saved > 0 {
										log(fmt.Sprintf("%s: %s of NTFS system files not read again (unchanged).", volume.label, vmFormatBytes(saved)))
									}
								} else {
									log(fmt.Sprintf("%s: reading the NTFS system files whole (%v).", volume.label, lightErr))
								}
							}
						}
						tracked = append(replVolumeToDisk(info.Start, clusterSize, runs), vmCopyRange{Start: info.Start + info.Length - replTrackTail, Length: replTrackTail})
						volume.track.LastCheck, volume.track.Whole = state.Volumes[key].LastCheck, state.Volumes[key].Whole
						if whole := volume.track.Whole; whole > 0 {
							opened.Notes = append(opened.Notes, fmt.Sprintf("%s was last compared whole %s before this round.", volume.label, replAge(now.Sub(time.Unix(whole, 0)))))
						}
						if resume {
							// A partial pass cannot discharge a periodic full check.
							// Keep LastCheck until the next full comparison.
							if pass.Incremental {
								changed = append(changed, tracked...)
							} else {
								changed = append(changed, replResumeRanges(info.Start, info.Length, pass.Offset, tracked)...)
							}
						} else if volume.disabled != "" {
							volume.check, volume.tracked = true, tracked
							full = true
							log(fmt.Sprintf("%s: reading all %s in use (tracking was turned off: %s). This round checks whether it can be used again.", volume.label, vmFormatBytes(inUse), volume.disabled))
						} else if why := replWholeNow(ctx, previous, now); why != "" {
							volume.check, volume.tracked = true, tracked
							full = true
							log(fmt.Sprintf("%s: reading all %s in use %s.", volume.label, vmFormatBytes(inUse), why))
						} else {
							changed = append(changed, tracked...)
							log(fmt.Sprintf("%s: %d changed files, %s to read of %s in use.", volume.label, files, vmFormatBytes(replRangeBytes(tracked)), vmFormatBytes(inUse)))
							if text := large.text(); text != "" {
								log(volume.label + ": " + text)
							}
						}
					}
				}
			}
			if reason != "" {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if volume.disabled != "" && !strings.HasPrefix(reason, "tracking was turned off") {
					reason = "tracking was turned off: " + volume.disabled
				}
				volume.check, full = true, true // a full pass: a fresh starting point
				if store != nil && haveMark {
					open, first, openErr := replOpenFiles(nil), mark.First, error(nil)
					if live, err := replOpenVolume(strings.TrimSuffix(info.Name, `\`)); err != nil {
						openErr = err
					} else {
						open, first, openErr = replOpenAt(ctx, live, mark, permOSStartedAt())
						windows.CloseHandle(live)
						// After the last round of a cutover nothing asks for
						// the list, and the services wait.
						if kind, _ := ctx.Value(replReadKey{}).(string); errors.Is(openErr, errReplOpenUnknown) && volume.locations != nil && kind != replReadFinal {
							began, asked := time.Now(), replAskFiles(scan.Files, first, mark.Next)
							log(fmt.Sprintf("%s: asking Windows which of its files are in use, because %s.", volume.label, replOpenUnknownText))
							used, unanswered, err := replFilesInUse(ctx, strings.TrimSuffix(info.Name, `\`)+`\`, asked)
							if err == nil {
								for _, f := range used {
									open[f.File] = f.Parent
								}
								openErr = nil
								log(fmt.Sprintf("%s: %d of %d files are in use (%d gave no answer and count as in use), found in %.1f s. The next rounds read them and what changed.", volume.label, len(used), len(asked), unanswered, time.Since(began).Seconds()))
							} else if ctx.Err() == nil {
								log(fmt.Sprintf("%s: asking which files are in use did not work: %v.", volume.label, err))
							}
						}
					}
					if openErr != nil {
						open = nil
					}
					volume.track.Open, volume.track.OpenKnown = open.list(), openErr == nil
					if openErr != nil {
						if ctx.Err() != nil {
							return ctx.Err()
						}
						log(fmt.Sprintf("%s: the next round reads all of it too: %v.", volume.label, openErr))
						if errors.Is(openErr, errReplOpenUnknown) {
							opened.Notes = append(opened.Notes, replOpenUnknownNote(volume.label))
							untilStart = true
						}
					}
				}
				if short || untilStart {
					opened.Short = append(opened.Short, replShortJournalOf(info.Mounts, volume.label, mark.Size, mark.Next-mark.First, untilStart))
				}
				if resume && resumeWhy == "" {
					resumeWhy = reason
				}
				if !resume {
					log(fmt.Sprintf("%s: reading all %s in use (%s).", volume.label, vmFormatBytes(inUse), reason))
				}
			}
			volumes = append(volumes, volume)
			diskVolumes = append(diskVolumes, volume)
		}
		if resume && !full {
			if pass.Volumes != nil {
				for key := range pass.Volumes {
					found := false
					for _, volume := range diskVolumes {
						found = found || volume.key == key
					}
					if !found {
						full, resumeWhy = true, "a volume of the pass is gone"
					}
				}
			}
		}
		if resume && !full {
			if pass.Incremental {
				changed = append(changed, pass.pending()...)
			}
			opened.Ranges[id] = replMergeRanges(append(changed, replOutside(source.Size(), handled)...))
			pass.Rounds++
			carried[id] = true
			opened.Passes[id] = &replPassWriter{pass: pass, store: store, log: log}
			continue
		}
		if full {
			opened.Ranges[id] = nil
			if resume {
				log(fmt.Sprintf("Disk %s: cannot resume at %s (%s). Comparing the whole disk.", id, vmFormatBytes(pass.Offset), resumeWhy))
			}
		} else {
			opened.Ranges[id] = replMergeRanges(append(changed, replOutside(source.Size(), handled)...))
		}
		if store != nil {
			if pass != nil {
				store.RemovePass(id)
			}
			if passable && len(diskVolumes) > 0 {
				w := replNewPass(store, id, now, diskVolumes, opened.Ranges[id], !full, source.Size(), log)
				if w != nil {
					opened.Passes[id] = w
				}
			}
		}
	}
	opened.ResumeDisks = carried
	// Persist the tail before comparing or publishing tracking state.
	// Close also runs on cancellation. No diagnostic I/O is used as evidence.
	flushSums := func() {
		for _, v := range volumes {
			v.sums.flush()
		}
	}
	if batch && opened.Close != nil {
		closeDisk := opened.Close
		opened.Close = func() { defer closeDisk(); flushSums() }
	}
	opened.Commit = func(results map[string]*vmCopyResult) error {
		if batch {
			flushSums()
		}
		if store == nil {
			return nil
		}
		for _, volume := range volumes {
			track := volume.track
			track.Disabled = volume.disabled
			if volume.check {
				track.LastCheck, track.Whole = now, time.Now().Unix()
			}
			if volume.check && volume.tracked != nil {
				result := results[strconv.Itoa(volume.disk)]
				if result == nil {
					continue
				}
				if opened.Rescanned || result.Unfamiliar {
					log(fmt.Sprintf(replTrackRescanText, volume.label))
				} else {
					// A chunk of this volume that changed although tracking
					// would not have read it is a miss.
					inVolume := []int{}
					for _, index := range result.ChangedChunks {
						start := int64(index) * result.State.ChunkSize
						if start+result.State.ChunkSize > volume.start && start < volume.start+volume.length {
							inVolume = append(inVolume, index)
						}
					}
					missed := replMissedChunks(volume.tracked, inVolume, result.State.ChunkSize)
					if len(missed) > 0 {
						track.Whole = 0
						for _, line := range replMissLines(volume.label, missed, result.State.ChunkSize, volume.start, track.ClusterSize, replClusterOwners(volume.device), volume.sums.changedIn) {
							log(line)
						}
					}
					track.Disabled, track.LastCheck = replJudgeTracking(volume.label, volume.disabled, &track.replTrackRetry, len(inVolume), missed, result.State.ChunkSize, now, log)
				}
			}
			if _, ok := marks[volume.name]; !ok {
				delete(state.Volumes, volume.key)
				continue
			}
			track.JournalID, track.Mark = volume.mark.ID, volume.mark.Next
			if err := store.SaveBitmap(volume.key, volume.bitmap); err != nil {
				return err
			}
			// Without this round's locations the next round must not
			// compare with older ones.
			if volume.locations == nil {
				if err := store.RemoveLocations(volume.key); err != nil {
					return err
				}
				if err := store.RemoveRecords(volume.key); err != nil {
					return err
				}
				if err := store.RemoveFolders(volume.key); err != nil {
					return err
				}
			} else if err := store.SaveFolders(volume.key, volume.folders); err != nil {
				return err
			} else if err := store.SaveLocations(volume.key, volume.locations); err != nil {
				return err
			} else if err := store.SaveRecords(volume.key, volume.hashes, volume.raw); err != nil {
				return err
			}
			state.Volumes[volume.key] = track
		}
		if err := store.Save(state); err != nil {
			return err
		}
		for disk := range opened.Passes {
			store.RemovePass(disk)
		}
		return nil
	}
	return nil
}

// Keep the same source snapshot and outstanding work until all receivers
// have committed. No extra disk I/O is needed for a short successful round.
func replNewPass(store *replTrackStore, disk string, now time.Time, volumes []*replTrackedVolume, owed []vmCopyRange, incremental bool, size int64, log func(string)) *replPassWriter {
	record := &replPassRecord{Disk: disk, Started: now.UTC(), Volumes: map[string]replVolumeTrack{}, Layout: map[string]replPassVolume{}, Incremental: incremental}
	for _, r := range owed {
		if r.Start < 0 || r.Start >= size || r.Length <= 0 {
			continue
		}
		if r.Length > size-r.Start {
			r.Length = size - r.Start
		}
		record.Owed = append(record.Owed, r)
	}
	for _, v := range volumes {
		if v.bitmap == nil || v.locations == nil || !replPassVolumeKey.MatchString(v.key) {
			return nil
		}
		record.Volumes[v.key] = replVolumeTrack{JournalID: v.mark.ID, Mark: v.mark.Next, ClusterSize: v.track.ClusterSize, Clusters: v.track.Clusters, Open: v.track.Open, OpenKnown: v.track.OpenKnown}
		record.Layout[v.key] = replPassVolume{Start: v.start, Length: v.length}
	}
	return &replPassWriter{pass: record, store: store, log: log, prepare: func() error {
		for _, v := range volumes {
			key := replPassKey(v.key)
			if err := store.SaveBitmap(key, v.bitmap); err != nil {
				return err
			}
			if err := store.SaveLocations(key, v.locations); err != nil {
				return err
			}
			if err := store.SaveFolders(key, v.folders); err != nil {
				return err
			}
			layout := record.Layout[v.key]
			layout.Digest = replVolumeProof(v.bitmap, v.locations)
			record.Layout[v.key] = layout
		}
		return nil
	}}
}

// vmSkipFreeSpace shows the free clusters of each simple NTFS volume of the
// opened disks as zeros without reading them, as replication rounds do
// (vmFreeZeroReader), and leaves out the shadow copy storage files. It
// returns, per disk, the byte ranges that hold data: the clusters in use and
// everything outside those volumes. A volume whose bitmap cannot be read is
// read in full. Free space then costs no disk reads, travels as a hash only
// and stays unallocated in the copy, so a one-off send or a P2V conversion
// moves only the data in use.
func vmSkipFreeSpace(ctx context.Context, set *vmAgentDiskSet, numbers []int, log func(string)) map[int][]vmCopyRange {
	if log == nil {
		log = func(string) {}
	}
	used := map[int][]vmCopyRange{}
	for _, number := range numbers {
		source, _ := set.Sources[number].(*vmCompositeSource)
		if source == nil {
			continue
		}
		handled, inUse := []vmCopyRange{}, []vmCopyRange{}
		for _, info := range set.Volumes[number] {
			device := set.Shadows[info.Name]
			if info.FileSystem != "NTFS" || info.Kind != "simple" || device == "" {
				continue
			}
			label := strings.Join(info.Mounts, ", ")
			if label == "" {
				label = info.Name
			}
			shadow, err := replOpenVolume(device)
			if err != nil {
				log(fmt.Sprintf("%s: reading every cluster (%v).", label, err))
				continue
			}
			clusterSize, clusters, err := replNTFSGeometry(shadow)
			var bitmap []byte
			if err == nil {
				bitmap, err = replVolumeBitmap(shadow, clusters)
			}
			windows.CloseHandle(shadow)
			if err == nil && clusterSize*clusters > info.Length {
				err = errors.New("the file system is larger than its partition")
			}
			if err != nil {
				log(fmt.Sprintf("%s: reading every cluster (%v).", label, err))
				continue
			}
			if _, scan, err := replScanLocations(ctx, device, nil); err == nil {
				bitmap = replClearRuns(bitmap, clusters, scan.DiffArea)
			}
			if !source.WrapOverlay(info.Start, func(r io.ReaderAt) io.ReaderAt {
				return &vmFreeZeroReader{Reader: r, Bitmap: bitmap, ClusterSize: clusterSize, Clusters: clusters}
			}) {
				continue
			}
			runs := replVolumeToDisk(info.Start, clusterSize, replAllocatedRuns(bitmap, clusters))
			handled = append(handled, vmCopyRange{Start: info.Start, Length: info.Length})
			inUse = append(inUse, runs...)
			log(fmt.Sprintf("%s: %s in use of %s; free space is skipped.", label, vmFormatBytes(replRangeBytes(runs)), vmFormatBytes(info.Length)))
		}
		used[number] = replMergeRanges(append(inUse, replOutside(source.Size(), handled)...))
	}
	return used
}

// replClusterOwners answers which files have clusters in a range of a shadow
// copy's volume, for the log of a missed chunk. It reads the MFT once.
func replClusterOwners(device string) func(from, to int64) []string {
	type part struct {
		from, to, record int64
		kind             uint32
	}
	parts, names := []part{}, map[int64]replMFTName{}
	read := false
	path := func(record int64) string {
		text := names[record].Name
		for at, depth := names[record].Parent, 0; at != 5 && depth < 64; depth++ {
			parent, ok := names[at]
			if !ok {
				break
			}
			text, at = parent.Name+`\`+text, parent.Parent
		}
		return text
	}
	return func(from, to int64) []string {
		if !read {
			read = true
			reader, err := newReplMFTReader(device)
			if err != nil {
				return []string{"unknown (" + err.Error() + ")"}
			}
			defer reader.Close()
			reader.Scan(context.Background(), func(index int64, record []byte) error {
				found, base, err := replMFTNames(record)
				if err != nil {
					return nil
				}
				if base == 0 {
					base = index
				}
				own := []part{}
				if _, err := replMFTEachRun(record, true, func(kind uint32, run replRun) {
					own = append(own, part{run.Start, run.Start + run.Count, base, kind})
				}); err != nil {
					return nil
				}
				parts = append(parts, own...)
				for _, name := range found {
					if len(name.Name) > len(names[base].Name) {
						names[base] = name
					}
				}
				return nil
			})
		}
		type owner struct {
			record int64
			kind   uint32
		}
		out, seen := []string{}, map[owner]bool{}
		for _, p := range parts {
			if p.from < to && p.to > from && !seen[owner{p.record, p.kind}] {
				seen[owner{p.record, p.kind}] = true
				what := ""
				switch p.kind {
				case replAttrData:
				case replAttrIndex:
					what = "the folder list of "
				default:
					what = fmt.Sprintf("attribute 0x%X of ", p.kind)
				}
				out = append(out, fmt.Sprintf("%s%s (record %d)", what, path(p.record), p.record))
			}
		}
		return out
	}
}
