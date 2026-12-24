//go:build drivetoolkit

package main

// Reads the folders of a volume quickly (rule 443). It only lists: files are
// not opened and files kept online are not downloaded.

import (
	"encoding/binary"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	spRecallOnOpen  = 0x00040000 // FILE_ATTRIBUTE_RECALL_ON_OPEN
	spRecallOnRead  = 0x00400000 // FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
	spNameSurrogate = 0x20000000 // the bit of a link's reparse tag
)

var spCompressedSize = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")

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

func (m *mvWindows) Volumes() ([]spVolume, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	var out []spVolume
	for i := 0; i < 26; i++ {
		letter := string(rune('A' + i))
		root, _ := windows.UTF16PtrFromString(letter + `:\`)
		if mask&(1<<i) == 0 || windows.GetDriveType(root) != windows.DRIVE_FIXED {
			continue
		}
		var free, size uint64
		if windows.GetDiskFreeSpaceEx(root, nil, &size, &free) != nil || size == 0 {
			continue // locked by BitLocker, or offline
		}
		var label [windows.MAX_PATH + 1]uint16
		_ = windows.GetVolumeInformation(root, &label[0], uint32(len(label)), nil, nil, nil, nil, 0)
		out = append(out, spVolume{Letter: letter, Label: windows.UTF16ToString(label[:]), Bytes: int64(size), Free: int64(free)})
	}
	return out, nil
}

func (m *mvWindows) volume(letter string) (spVolume, error) {
	all, err := m.Volumes()
	if err != nil {
		return spVolume{}, err
	}
	for _, v := range all {
		if v.Letter == letter {
			return v, nil
		}
	}
	return spVolume{}, errors.New(letter + ": is no longer connected")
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

// Scan reads one volume in the background. A scan of another one ends.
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
		v, err := m.volume(letter)
		var root *spItem
		if err == nil {
			j.mu.Lock()
			if !quit.Load() {
				j.st.Used = v.used()
			}
			j.mu.Unlock()
			root, err = spRead(letter+`:\`, quit, func(bytes, files int64) {
				if !quit.Load() {
					j.bytes.Add(bytes)
					j.files.Add(files)
				}
			})
		}
		if err == nil {
			spFinish(root, v.used())
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		if quit.Load() {
			return // another scan has taken over
		}
		j.st.Running = false
		if err != nil {
			j.st.Error = err.Error()
			return
		}
		j.st.Root, j.st.Bytes, j.st.Files = root, root.Bytes, root.Files
	}()
	return nil
}

type spFolder struct {
	item *spItem
	path string
}

// spRead lists a folder and everything below it with several workers.
func spRead(root string, quit *atomic.Bool, found func(bytes, files int64)) (*spItem, error) {
	vsEnableBackupRestorePrivileges()
	top := &spItem{Name: root, Dir: true}
	var (
		mu     sync.Mutex
		wake   = sync.NewCond(&mu)
		queue  = []spFolder{{top, `\\?\` + strings.TrimSuffix(root, `\`) + `\`}}
		later  []spFolder // Windows' store of its own files
		active int
		seen   = map[int64]struct{}{} // file IDs, so a file with several names counts once
		first  error
	)
	store := strings.ToLower(`\\?\` + mvSystemDrive() + `Windows\WinSxS\`)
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
				for i := range entries {
					if entries[i].packed && !quit.Load() {
						entries[i].bytes = spPacked(folder.path + entries[i].name)
					}
				}

				var bytes, files int64
				mu.Lock()
				if err != nil {
					folder.item.Shut = true
					if folder.item == top {
						first = err
					}
				}
				var small *spItem
				for _, e := range entries {
					if e.dir {
						kid := &spItem{Name: e.name, Dir: true, Up: folder.item}
						folder.item.Kids = append(folder.item.Kids, kid)
						next := spFolder{kid, folder.path + e.name + `\`}
						if strings.ToLower(next.path) == store {
							later = append(later, next)
						} else {
							queue = append(queue, next)
						}
						continue
					}
					if e.id != 0 && e.bytes > 0 {
						if _, twice := seen[e.id]; twice {
							continue
						}
						seen[e.id] = struct{}{}
					}
					bytes += e.bytes
					files++
					if e.bytes >= spSmall {
						folder.item.Kids = append(folder.item.Kids, &spItem{Name: e.name, Bytes: e.bytes, Files: 1, Up: folder.item})
						continue
					}
					if small == nil {
						small = &spItem{Rest: true, Up: folder.item}
						folder.item.Kids = append(folder.item.Kids, small)
					}
					small.Bytes += e.bytes
					small.Files++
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
		return nil, errors.New("stopped")
	}
	return top, first
}

type spEntry struct {
	name  string
	dir   bool
	bytes int64
	id    int64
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
				bytes: int64(binary.LittleEndian.Uint64(b[48:])), id: int64(binary.LittleEndian.Uint64(b[96:]))}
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
func (m *mvWindows) Show(path string) error {
	windir, err := windows.GetWindowsDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(windir + `\explorer.exe`)
	// Explorer reads its own command line; Go's quoting would break it.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
