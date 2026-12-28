//go:build drivetoolkit

package main

// Reads the folders of a volume quickly (rule 443). It only lists: files are
// not opened and files kept online are not downloaded.

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	spRecallOnOpen  = 0x00040000 // FILE_ATTRIBUTE_RECALL_ON_OPEN
	spRecallOnRead  = 0x00400000 // FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
	spNameSurrogate = 0x20000000 // the bit of a link's reparse tag
)

var spCompressedSize = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")

var spDiskSpace = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetDiskFreeSpaceW")

// spCluster is the size of the pieces files are kept in, 0 when unknown.
func spCluster(place string) int64 {
	on := place + ":"
	if spIsFolder(place) {
		on = filepath.VolumeName(place)
	}
	root, err := windows.UTF16PtrFromString(on + `\`)
	if err != nil {
		return 0
	}
	var sectors, bytes, free, all uint32
	if ok, _, _ := spDiskSpace.Call(uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&sectors)), uintptr(unsafe.Pointer(&bytes)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&all))); ok == 0 {
		return 0
	}
	return int64(sectors) * int64(bytes)
}

type spJob struct {
	mu    sync.Mutex
	st    spScan
	bytes atomic.Int64
	files atomic.Int64
	quit  *atomic.Bool

	work      sync.Mutex // one round of handlers at a time
	clean     spCleanStatus
	cleanStop *atomic.Bool
}

func (m *mvWindows) Letters() ([]spVolume, error) { return spVolumes(false, m.volume) }
func (m *mvWindows) Volumes() ([]spVolume, error) { return spVolumes(true, m.volume) }

var spQuiet sync.Once

func spVolumes(read bool, ask func(string) (spVolume, error)) ([]spVolume, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	var out []spVolume
	answers := []chan *spVolume{}
	for i := 0; i < 26; i++ {
		letter := string(rune('A' + i))
		root, _ := windows.UTF16PtrFromString(letter + `:\`)
		kind := windows.GetDriveType(root)
		if mask&(1<<i) == 0 || kind != windows.DRIVE_FIXED && kind != windows.DRIVE_REMOVABLE {
			continue
		}
		if !read {
			out = append(out, spVolume{Letter: letter})
			continue
		}
		// All at the same time: one that sleeps takes seconds to answer.
		c := make(chan *spVolume, 1)
		answers = append(answers, c)
		go func() {
			if v, err := ask(letter); err == nil {
				c <- &v
			} else {
				c <- nil // locked by BitLocker, offline, or an empty card reader
			}
		}()
	}
	for _, c := range answers {
		if v := <-c; v != nil {
			out = append(out, *v)
		}
	}
	return out, nil
}

func (m *mvWindows) volume(letter string) (spVolume, error) {
	// An empty card reader must not make Windows ask for a card.
	spQuiet.Do(func() { windows.SetErrorMode(windows.SEM_FAILCRITICALERRORS) })
	root, err := windows.UTF16PtrFromString(letter + `:\`)
	if err != nil {
		return spVolume{}, err
	}
	var free, size uint64
	if windows.GetDiskFreeSpaceEx(root, nil, &size, &free) != nil || size == 0 {
		return spVolume{}, errors.New("It is empty, locked or no longer connected.")
	}
	var label [windows.MAX_PATH + 1]uint16
	_ = windows.GetVolumeInformation(root, &label[0], uint32(len(label)), nil, nil, nil, nil, 0)
	return spVolume{Letter: letter, Label: windows.UTF16ToString(label[:]), Bytes: int64(size), Free: int64(free)}, nil
}

func (m *mvWindows) StopScan() {
	m.space.mu.Lock()
	defer m.space.mu.Unlock()
	if m.space.quit != nil {
		m.space.quit.Store(true)
	}
	m.space.st.Running = false
}

func (m *mvWindows) ScanStatus() spScan {
	j := &m.space
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.st
	if st.Running {
		st.Bytes, st.Files = j.bytes.Load(), j.files.Load()
	}
	return st
}

// Scan reads one volume, or one folder given by its path, in the background.
// A scan of another one ends.
func (m *mvWindows) Scan(letter string) error {
	m.StopScan()
	j := &m.space
	quit := &atomic.Bool{}
	j.mu.Lock()
	j.quit, j.st = quit, spScan{Running: true, Letter: letter}
	j.bytes.Store(0)
	j.files.Store(0)
	j.mu.Unlock()
	go func() {
		began := time.Now()
		found := func(bytes, files int64) {
			if !quit.Load() {
				j.bytes.Add(bytes)
				j.files.Add(files)
			}
		}
		var v spVolume
		var err error
		var x *spIndex
		table := false
		if spIsFolder(letter) {
			x, err = spWalk(letter, quit, found)
		} else if v, err = m.volume(letter); err == nil {
			j.mu.Lock()
			if !quit.Load() {
				j.st.Used, j.st.Volume = v.used(), v
			}
			j.mu.Unlock()
			if x, err = spTable(letter, quit, found); err == nil {
				table = true
			} else if !quit.Load() {
				// Not NTFS, or Windows keeps the table shut: ask folder by folder.
				if !errors.Is(err, windows.ERROR_INVALID_FUNCTION) && !errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
					m.record().note("%s: is read folder by folder: %v", letter, err)
				}
				j.bytes.Store(0)
				j.files.Store(0)
				x, err = spWalk(letter+`:\`, quit, found)
			}
		}
		var past []spPast
		if err == nil && !quit.Load() {
			x.finish(v.used())
			past = m.keepPast(letter, x.past(time.Now()), x.unseen > 0)
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		if quit.Load() {
			return // another scan has taken over
		}
		j.st.Running = false
		if err != nil {
			j.st.Error = err.Error()
			_ = m.noted("Look at what uses the space of "+spPlace(letter), err)
			return
		}
		j.st.Cluster = spCluster(letter)
		j.st.Index, j.st.Table, j.st.Past, j.st.Took, j.st.When = x, table, past, time.Since(began), time.Now()
		j.st.Bytes, j.st.Files = x.nodes[x.root].Bytes, int64(x.nodes[x.root].Files)
		m.record().note("Look at what uses the space of %s: %s, %s. Took %s.", spPlace(letter), dlCount(int(j.st.Files), "file"), spSize(j.st.Bytes), dlTook(j.st.Took))
	}()
	return nil
}

// spTable reads an NTFS volume's own table of all files. The volume is
// opened for reading only.
func spTable(letter string, quit *atomic.Bool, found func(bytes, files int64)) (*spIndex, error) {
	p, err := windows.UTF16PtrFromString(`\\.\` + letter + `:`)
	if err != nil {
		return nil, err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// Windows writes changes of the last seconds down first. Without that the
	// scan works too, only those files can be missing or have an old size.
	if h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, share, nil, windows.OPEN_EXISTING, 0, 0); err == nil {
		_ = windows.FlushFileBuffers(h)
		windows.CloseHandle(h)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	volume := os.NewFile(uintptr(h), letter+":")
	defer volume.Close()
	var raw [96]byte // NTFS_VOLUME_DATA_BUFFER
	var got uint32
	if err := windows.DeviceIoControl(h, replFsctlGetNtfsVolumeData, nil, 0, &raw[0], uint32(len(raw)), &got, nil); err != nil {
		return nil, err
	}
	v := ntVolume{
		Cluster: int64(binary.LittleEndian.Uint32(raw[44:])),
		Record:  int64(binary.LittleEndian.Uint32(raw[48:])),
		Length:  int64(binary.LittleEndian.Uint64(raw[56:])),
	}
	v.Table = int64(binary.LittleEndian.Uint64(raw[64:])) * v.Cluster
	return ntScan(volume, v, letter+`:\`, quit, found)
}

// keepPast adds a scan to a drive's earlier ones and returns those. One that
// could not open every folder is only compared with others like it: what it
// did not see would look like something that grew.
func (m *mvWindows) keepPast(letter string, now spPast, partly bool) []spPast {
	on, folderID := letter+":", ""
	if spIsFolder(letter) {
		sum := sha256.Sum256([]byte(strings.ToLower(letter)))
		on, folderID = filepath.VolumeName(letter), fmt.Sprintf("-%x", sum[:6])
	} else if partly {
		folderID = "-partly"
	}
	root, err := windows.UTF16PtrFromString(on + `\`)
	if err != nil {
		return nil
	}
	var serial uint32
	if err := windows.GetVolumeInformation(root, nil, 0, &serial, nil, nil, nil, 0); err != nil {
		return nil
	}
	folder := filepath.Join(m.app.update.appDataRoot, "Space")
	path := filepath.Join(folder, fmt.Sprintf("%08x%s.json", serial, folderID))
	var all []spPast
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &all) != nil {
		all = nil
	}
	if !spIsFolder(letter) && !partly {
		whole := all[:0]
		for _, p := range all {
			if !p.partly() {
				whole = append(whole, p)
			}
		}
		all = whole
	}
	next, changed := spRemember(all, now)
	if !changed {
		return all
	}
	data, err := json.Marshal(next)
	if err == nil {
		err = os.MkdirAll(folder, 0700)
	}
	if err == nil {
		err = os.WriteFile(path+".new", data, 0600)
	}
	if err == nil {
		err = os.Rename(path+".new", path)
	}
	if err != nil {
		m.app.logUpdate("This look at %s was not kept to compare with later: %v", spPlace(letter), err)
	}
	return all
}

type spFolder struct {
	id   int32
	path string
}

// spLongPath is a folder's path without a limit on its length.
func spLongPath(path string) string {
	path = strings.TrimRight(path, `\`) + `\`
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}

// spWalk lists a folder and everything below it with several workers.
func spWalk(root string, quit *atomic.Bool, found func(bytes, files int64)) (*spIndex, error) {
	vsEnableBackupRestorePrivileges()
	x := newSpIndex(root)
	long := spLongPath(root)
	var (
		mu     sync.Mutex
		wake   = sync.NewCond(&mu)
		queue  = []spFolder{{x.root, long}}
		later  []spFolder // Windows' store of its own files
		active int
		seen   = map[int64]int32{} // file IDs, so a file with several names counts once
		first  error
	)
	system := strings.ToLower(`\\?\` + mvSystemDrive() + `Windows\`)
	store := system + `winsxs\`
	var workers sync.WaitGroup
	// The workers mostly wait for the drive, which answers several at once.
	count := 2 * runtime.NumCPU()
	if count > 16 {
		count = 16
	} else if count < 8 {
		count = 8
	}
	for i := 0; i < count; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			buffer := make([]uint64, 64<<10/8)
			for {
				mu.Lock()
				for len(queue) == 0 && active > 0 {
					wake.Wait()
				}
				if len(queue) == 0 && len(later) > 0 {
					// Most files in the store are the same files as in the
					// Windows folder, so it is read last and shows only
					// what it needs on top of them.
					queue, later = later, nil
				}
				if len(queue) == 0 || quit.Load() {
					queue = nil
					wake.Broadcast()
					mu.Unlock()
					return
				}
				folder := queue[len(queue)-1]
				queue = queue[:len(queue)-1]
				active++
				mu.Unlock()

				entries, err := spList(folder.path, buffer)
				// A folder's note of a size is brought up to date only for the
				// name a file was opened by. Most of Windows' own files have
				// several names and many were packed later, so they are asked.
				stale := strings.HasPrefix(strings.ToLower(folder.path), system)
				for i := range entries {
					e := &entries[i]
					if quit.Load() {
						break
					}
					if e.packed {
						e.bytes = spPacked(folder.path + e.name)
					} else if stale && !e.dir && e.bytes >= 32<<10 {
						if n := spPacked(folder.path + e.name); n > 0 {
							e.bytes = n
						}
					}
				}

				var bytes, files int64
				mu.Lock()
				if err != nil {
					x.nodes[folder.id].Flags |= spShut
					if folder.id == x.root {
						first = err
					}
				}
				for _, e := range entries {
					if e.dir {
						next := spFolder{x.add(folder.id, e.name, spDir, 0, 0), folder.path + e.name + `\`}
						if strings.ToLower(next.path) == store {
							later = append(later, next)
						} else {
							queue = append(queue, next)
						}
						continue
					}
					if e.id != 0 && e.bytes > 0 {
						if first, twice := seen[e.id]; twice {
							x.link(first, folder.id, uint32(len(x.names)), uint16(len(e.name)))
							x.names = append(x.names, e.name...)
							continue
						}
						seen[e.id] = int32(len(x.nodes)) // the entry added below
					}
					bytes += e.bytes
					files++
					x.sizes[x.add(folder.id, e.name, 0, e.bytes, e.when)] = e.long
				}
				active--
				wake.Broadcast()
				mu.Unlock()
				found(bytes, files)
			}
		}()
	}
	workers.Wait()
	if quit.Load() {
		return nil, errSpaceStopped
	}
	return x, first
}

type spEntry struct {
	name  string
	dir   bool
	bytes int64
	long  int64 // the file's length
	id    int64
	when  uint32
	// The folder says that a file with content takes no room. Windows packs
	// its own and some programs' files that way and keeps the data elsewhere
	// in the file, so the file itself has to be asked.
	packed bool
}

// spPacked is the room a packed file takes. It reads no content.
func spPacked(path string) int64 {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var high uint32
	low, _, err := spCompressedSize.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&high)))
	if uint32(low) == 0xFFFFFFFF && !errors.Is(err, windows.ERROR_SUCCESS) {
		return 0
	}
	return int64(high)<<32 | int64(uint32(low))
}

// spList lists one folder with the sizes and IDs its directory keeps.
func spList(path string, buffer []uint64) ([]spEntry, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	var out []spEntry
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&buffer[0])), len(buffer)*8)
	for {
		err := windows.GetFileInformationByHandleEx(h, windows.FileIdBothDirectoryInfo, &raw[0], uint32(len(raw)))
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		for at := 0; ; {
			b := raw[at:] // FILE_ID_BOTH_DIR_INFO
			attributes, tag := binary.LittleEndian.Uint32(b[56:]), binary.LittleEndian.Uint32(b[64:])
			chars := unsafe.Slice((*uint16)(unsafe.Pointer(&b[104])), binary.LittleEndian.Uint32(b[60:])/2)
			e := spEntry{name: windows.UTF16ToString(chars), dir: attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0,
				bytes: int64(binary.LittleEndian.Uint64(b[48:])), long: int64(binary.LittleEndian.Uint64(b[40:])), id: int64(binary.LittleEndian.Uint64(b[96:])),
				when: ntTime(binary.LittleEndian.Uint64(b[24:]))}
			// Content this small is kept in the file table itself.
			e.packed = !e.dir && e.bytes == 0 && binary.LittleEndian.Uint64(b[40:]) > 1024 &&
				attributes&(spRecallOnOpen|spRecallOnRead|windows.FILE_ATTRIBUTE_OFFLINE) == 0
			link := attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && tag&spNameSurrogate != 0
			switch {
			case e.name == "." || e.name == "..":
			case e.dir && (link || attributes&spRecallOnOpen != 0): // another place, or only online
			default:
				out = append(out, e)
			}
			next := binary.LittleEndian.Uint32(b)
			if next == 0 {
				break
			}
			at += int(next)
		}
	}
}

// Show opens Explorer with the file or folder selected.
func (m *mvWindows) Show(path string) error { return mvExplorer(`/select,"` + path + `"`) }

// showLog opens the folder with the logs, the readable one selected.
func (m *mvWindows) showLog() error {
	return m.Show(m.record().path())
}

// mvExplorer starts Explorer itself. On a computer where another program
// changed what opens a folder, Windows may refuse to pick one.
func mvExplorer(what string) error {
	windir, err := windows.GetWindowsDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(windir + `\explorer.exe`)
	// Explorer reads its own command line; Go's quoting would break it.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: "explorer.exe " + what}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// SaveTable asks where to and writes a table there. It returns "" when
// nothing was chosen.
func (m *mvWindows) SaveTable(name string, write func(io.Writer) error) (string, error) {
	path, ok, err := chooseSaveFile("Save the list", "Table for Excel (*.csv)\x00*.csv\x00\x00", "", name, "csv")
	if err != nil || !ok {
		return "", err
	}
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	err = write(f)
	if closing := f.Close(); err == nil {
		err = closing
	}
	return path, err
}
