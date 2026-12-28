//go:build drivetoolkit

package main

// Gets Windows' own reports about its drives (rule 466): the counters of each
// drive, and as administrator the same trace that Resource Monitor uses, in a
// session of its own. Nothing is written, and no drive is read.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

const (
	acSession  = "Drive Toolkit disk activity"
	acNaming   = "Drive Toolkit open files"
	acNoTrace  = ^uint64(0)
	acFlagProc = 0x1
	acFlagThr  = 0x2
	acFlagDisk = 0x100
	acFlagName = 0x200
	acFlagFile = 0x04000000 // each request of a program, also when no drive is needed
)

var (
	acAdvapi       = windows.NewLazySystemDLL("advapi32.dll")
	acStartTrace   = acAdvapi.NewProc("StartTraceW")
	acControlTrace = acAdvapi.NewProc("ControlTraceW")
	acOpenTrace    = acAdvapi.NewProc("OpenTraceW")
	acProcessTrace = acAdvapi.NewProc("ProcessTrace")
	acCloseTrace   = acAdvapi.NewProc("CloseTrace")
)

// acProperties is EVENT_TRACE_PROPERTIES with room for the session's name.
type acProperties struct {
	BufferSize        uint32 // of WNODE_HEADER
	ProviderID        uint32
	HistoricalContext uint64
	TimeStamp         int64
	GUID              windows.GUID
	ClientContext     uint32
	Flags             uint32

	BufferKB, MinBuffers, MaxBuffers, MaxFile, Mode, FlushSeconds, Enable uint32
	AgeLimit                                                              int32
	Buffers, FreeBuffers, EventsLost, BuffersWritten, LogLost, LiveLost   uint32
	Thread                                                                uintptr
	LogFileName, LoggerName                                               uint32
	Name                                                                  [128]uint16
}

func acNewProperties(enable uint32) *acProperties {
	p := &acProperties{Flags: 0x00020000 /* WNODE_FLAG_TRACED_GUID */, ClientContext: 1, /* the fine clock */
		BufferKB: 64, MinBuffers: 64, MaxBuffers: 256, FlushSeconds: 1, Enable: enable,
		Mode: 0x100 /* live */ | 0x02000000 /* a session of its own with Windows' own reports */}
	p.BufferSize = uint32(unsafe.Sizeof(*p))
	p.LoggerName = uint32(unsafe.Offsetof(p.Name))
	p.GUID, _ = windows.GenerateGUID()
	return p
}

// acLogFile is EVENT_TRACE_LOGFILEW on 64-bit Windows.
type acLogFile struct {
	LogFileName *uint16
	LoggerName  *uint16
	CurrentTime int64
	BuffersRead uint32
	Mode        uint32
	_           [368]byte
	Buffer      uintptr
	BufferSize  uint32
	Filled      uint32
	Lost        uint32
	_           uint32
	Record      uintptr
	Kernel      uint32
	_           uint32
	Context     uintptr
}

// acRecord is EVENT_RECORD on 64-bit Windows.
type acRecord struct {
	Size, Type, Flags, Property uint16
	Thread, Process             uint32
	Time                        int64
	Provider                    windows.GUID
	ID                          uint16
	Version, Channel            uint8
	Level, Op                   uint8
	Task                        uint16
	Keyword                     uint64
	_                           [24]byte
	BufferContext               uint32
	Extended, Length            uint16
	ExtendedData                uintptr
	Data                        *byte
	Context                     uintptr
}

var acKinds = map[uint32]int{
	0x3d6fa8d4: acEventDisk, 0x90cbdc39: acEventFile, 0x3d6fa8d1: acEventThread, 0x3d6fa8d0: acEventProcess,
}

func acEnd(name string) (lost uint32) {
	p := acNewProperties(0)
	n, _ := windows.UTF16PtrFromString(name)
	acControlTrace.Call(0, uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(p)), 1)
	runtime.KeepAlive(n)
	return p.EventsLost + p.LiveLost
}

func acLost(name string) uint32 {
	p := acNewProperties(0)
	n, _ := windows.UTF16PtrFromString(name)
	if code, _, _ := acControlTrace.Call(0, uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(p)), 0); code != 0 {
		return 0
	}
	runtime.KeepAlive(n)
	return p.EventsLost + p.LiveLost
}

// acWatch is one session: what Windows is asked to report, and where it goes.
type acWatch struct {
	name  string
	take  func(*acRecord)
	trace uint64
	ended chan struct{}
}

var (
	acWatches  sync.Map // by number, for the one callback
	acNumber   atomic.Uint64
	acCallback uintptr
	acMade     sync.Once // Windows' way back into the app is made only once
)

func acOnRecord() uintptr {
	acMade.Do(func() {
		acCallback = syscall.NewCallback(func(r *acRecord) uintptr {
			if w, ok := acWatches.Load(r.Context); ok {
				w.(*acWatch).take(r)
			}
			return 0
		})
	})
	return acCallback
}

func acBegin(name string, enable uint32, take func(*acRecord)) (*acWatch, error) {
	acEnd(name) // left over from a copy of the app that did not end properly
	p := acNewProperties(enable)
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	var session uint64
	if code, _, _ := acStartTrace.Call(uintptr(unsafe.Pointer(&session)), uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(p))); code != 0 {
		switch syscall.Errno(code) {
		case windows.ERROR_ACCESS_DENIED:
			return nil, errors.New("Windows only tells an administrator.")
		case windows.ERROR_NO_SYSTEM_RESOURCES:
			return nil, errors.New("Too many other programs are watching this computer. Close one of them and try again.")
		}
		return nil, fmt.Errorf("Windows did not start its report: %w", syscall.Errno(code))
	}
	w := &acWatch{name: name, take: take, ended: make(chan struct{})}
	number := uintptr(acNumber.Add(1))
	acWatches.Store(number, w)
	log := &acLogFile{LoggerName: n, Mode: 0x100 | 0x10000000 /* live, as records */, Record: acOnRecord(), Context: number}
	r, _, callErr := acOpenTrace.Call(uintptr(unsafe.Pointer(log)))
	if w.trace = uint64(r); w.trace == acNoTrace {
		acEnd(name)
		acWatches.Delete(number)
		return nil, fmt.Errorf("Windows did not hand over its report: %w", callErr)
	}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		acProcessTrace.Call(uintptr(unsafe.Pointer(&w.trace)), 1, 0, 0)
		acCloseTrace.Call(uintptr(w.trace))
		runtime.KeepAlive(log)
		acWatches.Delete(number)
		close(w.ended)
	}()
	return w, nil
}

// end stops the session and waits for the reports that are still on the way.
func (w *acWatch) end() {
	acEnd(w.name)
	select {
	case <-w.ended:
	case <-time.After(10 * time.Second):
		acCloseTrace.Call(uintptr(w.trace))
	}
}

// acPlaces turns Windows' names of volumes into drive letters.
type acPlaces struct {
	mu    sync.Mutex
	known [][2]string // `\device\harddiskvolume3\` and `C:\`
}

func (p *acPlaces) look() {
	var known [][2]string
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		letter := string(rune('A'+i)) + ":"
		name, _ := windows.UTF16PtrFromString(letter)
		var to [512]uint16
		if _, err := windows.QueryDosDevice(name, &to[0], uint32(len(to))); err == nil {
			known = append(known, [2]string{strings.ToLower(windows.UTF16ToString(to[:])) + `\`, letter + `\`})
		}
	}
	p.mu.Lock()
	p.known = known
	p.mu.Unlock()
}

func (p *acPlaces) path(raw string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, k := range p.known {
		if len(raw) >= len(k[0]) && strings.EqualFold(raw[:len(k[0])], k[0]) {
			return k[1] + raw[len(k[0]):]
		}
	}
	const device = `\Device\`
	if !strings.HasPrefix(raw, device) {
		return raw
	}
	at := strings.IndexByte(raw[len(device):], '\\')
	if at < 0 {
		return raw
	}
	volume, rest := raw[len(device):len(device)+at], raw[len(device)+at:]
	if strings.Contains(volume, "ShadowCopy") {
		return "Snapshot" + rest
	}
	return "Volume without a letter" + rest
}

type acHandle struct {
	number int
	handle windows.Handle
}

// acCount asks Windows, not the drive, what was read and written so far.
func acCount(h windows.Handle) (acCounters, error) {
	var b [88]byte
	var n uint32
	err := windows.DeviceIoControl(h, 0x70020 /* IOCTL_DISK_PERFORMANCE */, nil, 0, &b[0], uint32(len(b)), &n, nil)
	if err == nil && n < 72 {
		err = errors.New("the answer is too short")
	}
	le := binary.LittleEndian
	at := func(i int) int64 { return int64(le.Uint64(b[i:])) }
	return acCounters{Read: at(0), Written: at(8), ReadTime: at(16), WriteTime: at(24), Idle: at(32),
		Reads: le.Uint32(b[40:]), Writes: le.Uint32(b[44:]), Queued: le.Uint32(b[48:]), Clock: at(56)}, err
}

func acOpenDevice(name string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	// No access is asked for, so this needs no rights and wakes nothing.
	return windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

// acModel is what the drive calls itself, as Windows remembers it.
func acModel(h windows.Handle) string {
	ask := [12]byte{}
	b := make([]byte, 1024)
	var n uint32
	if windows.DeviceIoControl(h, 0x2D1400 /* IOCTL_STORAGE_QUERY_PROPERTY */, &ask[0], uint32(len(ask)), &b[0], uint32(len(b)), &n, nil) != nil || n < 20 {
		return ""
	}
	text := func(at int) string {
		from := int(binary.LittleEndian.Uint32(b[at:]))
		if from <= 0 || from >= int(n) {
			return ""
		}
		s := string(b[from:n])
		if end := strings.IndexByte(s, 0); end >= 0 {
			s = s[:end]
		}
		return strings.TrimSpace(s)
	}
	name := strings.TrimSpace(text(12) + " " + text(16))
	return strings.Join(strings.Fields(name), " ")
}

// acOnDrives says which drive letters are on each drive.
func acOnDrives() map[int][]string {
	out := map[int][]string{}
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		letter := string(rune('A' + i))
		root, _ := windows.UTF16PtrFromString(letter + `:\`)
		if kind := windows.GetDriveType(root); mask&(1<<i) == 0 || kind != windows.DRIVE_FIXED && kind != windows.DRIVE_REMOVABLE {
			continue
		}
		h, err := acOpenDevice(`\\.\` + letter + `:`)
		if err != nil {
			continue
		}
		b := make([]byte, 8+24*64)
		var n uint32
		if windows.DeviceIoControl(h, 0x560000 /* IOCTL_VOLUME_GET_VOLUME_DISK_EXTENTS */, nil, 0, &b[0], uint32(len(b)), &n, nil) == nil && n >= 8 {
			seen := map[int]bool{}
			for k := 0; k < int(binary.LittleEndian.Uint32(b)) && 8+24*(k+1) <= int(n); k++ {
				if disk := int(binary.LittleEndian.Uint32(b[8+24*k:])); !seen[disk] {
					seen[disk] = true
					out[disk] = append(out[disk], letter)
				}
			}
		}
		windows.CloseHandle(h)
	}
	return out
}

type acLive struct {
	mu      sync.Mutex // starting and stopping
	track   *acTrack
	places  *acPlaces
	main    *acWatch
	quit    chan struct{}
	rested  chan struct{}
	names   bool
	missed  atomic.Bool // not under mu: stop waits for follow while it holds that
	err     string
	running bool
}

var acOnly acLive // there is one window, and one report of Windows for it

func (m *mvWindows) WatchStart() error { return acOnly.start(isAdministrator()) }
func (m *mvWindows) WatchStop()        { acOnly.stop() }

func (m *mvWindows) Watch(ask acAsk) acView {
	l := &acOnly
	l.mu.Lock()
	t, v := l.track, acView{}
	running, names, missed, problem := l.running, l.names, l.missed.Load(), l.err
	l.mu.Unlock()
	if t != nil {
		t.mu.Lock()
		v = t.view(ask)
		t.mu.Unlock()
	}
	v.Running, v.Names, v.Missed, v.Error = running, names, missed, problem
	return v
}

func (l *acLive) start(admin bool) error {
	l.stop()
	l.mu.Lock()
	defer l.mu.Unlock()
	t, places := newACTrack(), &acPlaces{}
	places.look()
	t.place = places.path
	l.track, l.places, l.names, l.err = t, places, false, ""
	l.missed.Store(false)
	if admin {
		if err := l.trace(t); err != nil {
			l.err = err.Error() // the drives can still be watched
		} else {
			l.names = true
		}
	}
	l.quit, l.rested, l.running = make(chan struct{}), make(chan struct{}), true
	go l.follow(t, places, l.quit, l.rested, l.names)
	return nil
}

// trace asks for the reports. Windows names a file when it is opened. For the
// files that are open already, a second short session is started and ended:
// Windows then lists them all.
func (l *acLive) trace(t *acTrack) error {
	var steps int64
	windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&steps)))
	if steps <= 0 {
		steps = 1e7
	}
	tick := 1e9 / float64(steps)
	take := func(older bool) func(*acRecord) {
		return func(r *acRecord) {
			kind, ok := acKinds[r.Provider.Data1]
			if !ok || r.Data == nil || older && kind != acEventFile {
				return
			}
			b := unsafe.Slice(r.Data, int(r.Length))
			t.mu.Lock()
			t.event(kind, r.Op, b, tick, older)
			t.mu.Unlock()
		}
	}
	main, err := acBegin(acSession, acFlagProc|acFlagThr|acFlagDisk|acFlagName|acFlagFile, take(false))
	if err != nil {
		return err
	}
	l.main = main
	go func() {
		if open, err := acBegin(acNaming, acFlagDisk|acFlagName, take(true)); err == nil {
			open.end()
		}
	}()
	return nil
}

func (l *acLive) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.running {
		return
	}
	close(l.quit)
	<-l.rested
	if l.main != nil {
		l.main.end()
		l.main = nil
	}
	l.running = false
}

// follow reads the counters once a second until quit.
func (l *acLive) follow(t *acTrack, places *acPlaces, quit, rested chan struct{}, names bool) {
	defer close(rested)
	var open []acHandle
	defer func() {
		for _, h := range open {
			windows.CloseHandle(h.handle)
		}
	}()
	sample := func(round int) {
		if round%10 == 0 { // drives come and go
			places.look()
			have := map[int]bool{}
			for _, h := range open {
				have[h.number] = true
			}
			for n := 0; n < 64; n++ {
				if have[n] {
					continue
				}
				h, err := acOpenDevice(fmt.Sprintf(`\\.\PhysicalDrive%d`, n))
				if err != nil {
					continue
				}
				if _, err := acCount(h); err != nil {
					windows.CloseHandle(h)
					continue
				}
				open = append(open, acHandle{n, h})
				d := &acDrive{Number: n, Name: acModel(h)}
				t.mu.Lock()
				kept := t.drives[:0]
				for _, old := range t.drives {
					if old.Number != n {
						kept = append(kept, old)
					}
				}
				t.drives = append(kept, d)
				sort.Slice(t.drives, func(a, b int) bool { return t.drives[a].Number < t.drives[b].Number })
				t.mu.Unlock()
			}
			letters := acOnDrives()
			t.mu.Lock()
			for _, d := range t.drives {
				d.Letters = letters[d.Number]
			}
			t.mu.Unlock()
		}
		counts, gone := map[int]acCounters{}, map[int]bool{}
		still := open[:0]
		for _, h := range open {
			c, err := acCount(h.handle)
			if err != nil {
				gone[h.number] = true
				windows.CloseHandle(h.handle)
				continue
			}
			counts[h.number] = c
			still = append(still, h)
		}
		open = still
		t.mu.Lock()
		if round > 0 {
			t.tick()
		}
		for _, d := range t.drives {
			if gone[d.Number] {
				d.Gone = true
			}
			if c, ok := counts[d.Number]; ok {
				d.sample(c)
			}
		}
		ask := t.unknown()
		t.mu.Unlock()
		if len(ask) > 0 {
			acAskPrograms(t, ask)
		}
		if names && round%5 == 4 && acLost(acSession) > 0 {
			l.missed.Store(true)
		}
	}
	sample(0)
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	for round := 1; ; round++ {
		select {
		case <-quit:
			return
		case <-clock.C:
			sample(round)
		}
	}
}

// acAskPrograms finds out what the programs are called.
func acAskPrograms(t *acTrack, list []*acProg) {
	services := acRunning()
	for _, p := range list {
		path, name := acProgramOf(p.pid)
		var names []string
		var shown []string
		for _, s := range services[p.pid] {
			names, shown = append(names, s[0]), append(shown, s[1])
		}
		t.mu.Lock()
		if p.Image == "" {
			p.Image = acFileName(path)
		}
		// The number may belong to another program by now.
		if strings.EqualFold(acFileName(path), p.Image) {
			p.Path, p.Name = path, name
		}
		if strings.EqualFold(p.Image, "svchost.exe") {
			p.Services = shown
		}
		p.Why = acServiceWhy(names)
		t.mu.Unlock()
	}
}

func acProgramOf(pid uint32) (path, name string) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", ""
	}
	defer windows.CloseHandle(h)
	var b [1024]uint16
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(h, 0, &b[0], &n) != nil {
		return "", ""
	}
	path = windows.UTF16ToString(b[:n])
	return path, acDescribed(path)
}

// acDescribed is the name a program's maker gave it.
func acDescribed(path string) string {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return ""
	}
	block := make([]byte, size)
	if windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&block[0])) != nil {
		return ""
	}
	var pair *[2]uint16
	var n uint32
	languages := []string{"040904b0", "040904e4", "000004b0"}
	if windows.VerQueryValue(unsafe.Pointer(&block[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&pair), &n) == nil && n >= 4 && pair != nil {
		languages = append([]string{fmt.Sprintf("%04x%04x", pair[0], pair[1])}, languages...)
	}
	for _, language := range languages {
		var text *uint16
		if windows.VerQueryValue(unsafe.Pointer(&block[0]), `\StringFileInfo\`+language+`\FileDescription`, unsafe.Pointer(&text), &n) == nil && n > 0 && text != nil {
			if s := strings.TrimSpace(windows.UTF16ToString(unsafe.Slice(text, n))); s != "" {
				return s
			}
		}
	}
	return ""
}

// acRunning lists the services by the process they run in: the name Windows
// uses, and the one it shows.
func acRunning() map[uint32][][2]string {
	out := map[uint32][][2]string{}
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return out
	}
	defer windows.CloseServiceHandle(m)
	size := uint32(256 << 10)
	for try := 0; try < 3; try++ {
		b := make([]byte, size)
		var more, count uint32
		err = windows.EnumServicesStatusEx(m, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32, windows.SERVICE_ACTIVE, &b[0], size, &more, &count, nil, nil)
		if err == windows.ERROR_MORE_DATA {
			size += more + 4096
			continue
		}
		if err != nil || count == 0 {
			return out
		}
		for _, s := range unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&b[0])), count) {
			if svc.State(s.ServiceStatusProcess.CurrentState) != svc.Stopped {
				pid := s.ServiceStatusProcess.ProcessId
				out[pid] = append(out[pid], [2]string{windows.UTF16PtrToString(s.ServiceName), windows.UTF16PtrToString(s.DisplayName)})
			}
		}
		runtime.KeepAlive(b)
		return out
	}
	return out
}
