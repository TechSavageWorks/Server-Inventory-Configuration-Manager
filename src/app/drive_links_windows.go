//go:build drivetoolkit

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	flReparse  = 0x00000080 // FILE_SUPPORTS_REPARSE_POINTS
	flTwoNames = 0x00400000 // FILE_SUPPORTS_HARD_LINKS
	flMarks    = windows.FILE_ATTRIBUTE_READONLY | windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED
	flMostLnk  = 256 << 10
)

// flAdmin readies the rights to give a file the owner it had.
func flAdmin() bool {
	flAdminOnce.Do(func() {
		if flIsAdmin = windows.GetCurrentProcessToken().IsElevated(); flIsAdmin {
			vsEnableBackupRestorePrivileges()
		}
	})
	return flIsAdmin
}

var (
	flAdminOnce sync.Once
	flIsAdmin   bool
)

func (w flWindows) Carry(ctx context.Context, from, to string, count func(int64)) error {
	was, err := w.copy(ctx, from, to, true, count)
	if err != nil {
		return err
	}
	if err = flSameRights(from, to, false); err == nil {
		err = flStamp(to, &was.CreationTime, &was.LastWriteTime)
	}
	if err != nil {
		_ = w.Delete(to)
	}
	return err
}

func (w flWindows) Mirror(from, to string) error {
	if err := w.MakeDir(to); err != nil {
		return err
	}
	// The outermost folder gets new neighbors, so it keeps its rights by
	// itself; what is in it takes them over from there.
	err := flSameRights(from, to, strings.HasSuffix(to, flStage))
	if err != nil {
		_ = w.RemoveDir(to)
	}
	return err
}

func (flWindows) Dress(from, to string) error {
	a, err := flLong(from)
	if err != nil {
		return err
	}
	b, err := flLong(to)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(a, windows.FILE_READ_ATTRIBUTES, flReadAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	var i windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &i)
	windows.CloseHandle(h)
	if err != nil {
		return err
	}
	if marks := i.FileAttributes & flMarks; marks != 0 {
		if err := windows.SetFileAttributes(b, marks); err != nil {
			return err
		}
	}
	return flStamp(to, &i.CreationTime, &i.LastWriteTime)
}

func flStamp(path string, born, written *windows.Filetime) error {
	p, err := flLong(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.FILE_WRITE_ATTRIBUTES, flReadAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetFileTime(h, born, nil, written)
}

var (
	flEntry     = regexp.MustCompile(`\([^()]*(\([^()]*\)[^()]*)*\)`)
	flInherited = regexp.MustCompile(`^(\([^;]*;[A-Z]*?)ID((?:[A-Z]{2})*;)`)
)

// flRights are the entries of the rights and of the integrity level of a file
// in Windows' own text form, without the note that an entry came from the
// folder above.
type flRights struct {
	entries, level string
	closed         bool // takes nothing over from the folder above
	sd             *windows.SECURITY_DESCRIPTOR
}

const flLabel = 0x10 // LABEL_SECURITY_INFORMATION

func flReadRights(path string) (r flRights, err error) {
	r.sd, err = windows.GetNamedSecurityInfo(`\\?\`+path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|flLabel)
	if err != nil {
		return r, err
	}
	text := r.sd.String()
	at := strings.Index(text, "D:")
	if at < 0 {
		return r, errors.New("Windows does not say who may use it")
	}
	text = text[at+2:]
	level := ""
	if strings.HasPrefix(text, "S:") {
		text, level = "", text[2:]
	} else if s := strings.LastIndex(text, ")S:"); s >= 0 {
		text, level = text[:s+1], text[s+3:]
	}
	if !strings.Contains(level, "(ML;") {
		level = ""
	}
	if open := strings.IndexByte(text, '('); open >= 0 {
		r.closed = strings.Contains(text[:open], "P")
	} else {
		r.closed = strings.Contains(text, "P")
	}
	plain := func(t string) string {
		// An entry that comes twice, once from the folder above, says nothing
		// new the second time, and Windows leaves it out when it sets them.
		var out strings.Builder
		seen := map[string]bool{}
		for _, e := range flEntry.FindAllString(t, -1) {
			if e = flInherited.ReplaceAllString(e, "$1$2"); !seen[e] {
				seen[e] = true
				out.WriteString(e)
			}
		}
		return out.String()
	}
	r.entries, r.level = plain(text), plain(level)
	return r, nil
}

// flSameRights gives a new file or folder the rights another one has.
func flSameRights(from, to string, alone bool) error {
	for _, place := range []string{from, to} {
		if _, can := flVolume(place); can&windows.FILE_PERSISTENT_ACLS == 0 {
			return nil // the plan refuses such a drive where it matters
		}
	}
	admin := flAdmin()
	a, err := flReadRights(from)
	if err != nil {
		return err
	}
	b, err := flReadRights(to)
	if err != nil {
		return err
	}
	name := `\\?\` + to
	owner, _, err := a.sd.Owner()
	if err != nil {
		return err
	}
	if now, _, err := b.sd.Owner(); err != nil || !now.Equals(owner) {
		if err := windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, owner, nil, nil, nil); err != nil && admin {
			return fmt.Errorf("Its owner could not be kept: %w", err)
		}
	}
	if alone || a.entries != b.entries {
		set := func(alone bool) error {
			how, text := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION), ""
			var acl *windows.ACL
			if alone {
				how, text = windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, "D:P"+a.entries
				sd, err := windows.SecurityDescriptorFromString(text)
				if err != nil {
					return err
				}
				if acl, _, err = sd.DACL(); err != nil {
					return err
				}
			} else if acl, _, err = a.sd.DACL(); err != nil {
				return err
			}
			if err := windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, how, nil, nil, acl, nil); err != nil {
				return err
			}
			b, err = flReadRights(to)
			return err
		}
		if err := set(alone || a.closed); err != nil {
			return fmt.Errorf("Who may use it could not be kept: %w", err)
		}
		if a.entries != b.entries {
			if err := set(true); err != nil {
				return fmt.Errorf("Who may use it could not be kept: %w", err)
			}
		}
		if a.entries != b.entries {
			return errors.New("Who may use it could not be kept")
		}
	}
	if a.level != b.level && a.level != "" {
		sd, err := windows.SecurityDescriptorFromString("S:" + a.level)
		if err != nil {
			return err
		}
		acl, _, err := sd.SACL()
		if err != nil {
			return err
		}
		if err := windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, flLabel, nil, nil, nil, acl); err != nil {
			return fmt.Errorf("Which programs may write to it could not be kept: %w", err)
		}
	}
	return nil
}

// Delete also takes a file with the read-only mark, and does not take the mark
// from another name of the same file.
func (flWindows) Delete(path string) error {
	p, err := flLong(path)
	if err != nil {
		return err
	}
	at, err := windows.GetFileAttributes(p)
	if err != nil {
		return err
	}
	if at&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return errors.New("It is a folder now")
	}
	if at&windows.FILE_ATTRIBUTE_READONLY == 0 {
		return flUse(windows.DeleteFile(p))
	}
	h, err := windows.CreateFile(p, windows.DELETE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return flUse(err)
	}
	how := uint32(0x1 | 0x10) // FILE_DISPOSITION_INFO_EX: delete, whatever the mark
	ok, _, _ := flSetInfo.Call(uintptr(h), 21, uintptr(unsafe.Pointer(&how)), 4)
	windows.CloseHandle(h)
	if ok != 0 {
		return nil
	}
	if err := windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_NORMAL); err != nil { // before Windows 10 1809
		return err
	}
	return flUse(windows.DeleteFile(p))
}

// flReadPoint reads what Windows keeps for a link at a place, nil for a file
// or folder that is none.
func flReadPoint(path string) (*flLink, error) {
	p, err := flLong(path)
	if err != nil {
		return nil, err
	}
	at, err := windows.GetFileAttributes(p)
	if err != nil {
		return nil, err
	}
	if at&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return nil, nil
	}
	h, err := windows.CreateFile(p, 0, flReadAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	raw, n := make([]byte, ntfsMaxReparseBufferBytes), uint32(0)
	if err := windows.DeviceIoControl(h, windows.FSCTL_GET_REPARSE_POINT, nil, 0, &raw[0], uint32(len(raw)), &n, nil); err != nil {
		return nil, err
	}
	raw = raw[:n]
	if n >= 4 && binary.LittleEndian.Uint32(raw)&spNameSurrogate == 0 {
		return nil, nil // a packed file or one of OneDrive
	}
	dir := at&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	l, ok, err := parseNTFSReparseBuffer(raw, dir)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("Another drive or a special part of Windows is connected here")
	}
	out := &flLink{Kind: flkFolder, To: ntfsCleanWin32Target(l.Target), Dir: dir, Rel: l.Relative, Data: raw}
	if l.Kind == "symlink" {
		out.Kind = flkSymbolic
	}
	return out, nil
}

func (flWindows) ReadLink(path string) (*flLink, error) { return flReadPoint(path) }

// flFromANSI reads text in the language Windows is set to.
func flFromANSI(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	n, err := windows.MultiByteToWideChar(0, 0, &b[0], int32(len(b)), nil, 0)
	if err != nil || n == 0 {
		return ""
	}
	out := make([]uint16, n)
	if _, err := windows.MultiByteToWideChar(0, 0, &b[0], int32(len(b)), &out[0], n); err != nil {
		return ""
	}
	return windows.UTF16ToString(out)
}

func flShortcutAt(path string) (*flLink, error) {
	f, err := os.Open(`\\?\` + path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if i.Size() > flMostLnk || !i.Mode().IsRegular() {
		return nil, nil
	}
	raw := make([]byte, i.Size())
	if _, err := f.ReadAt(raw, 0); err != nil && len(raw) > 0 {
		return nil, err
	}
	to, dir := flReadShortcut(raw, flFromANSI)
	if to == "" {
		return nil, nil
	}
	return &flLink{Kind: flkShortcut, To: to, Dir: dir, Data: raw}, nil
}

// flSameFile says whether two names belong to one file.
func flSameFile(a, b string) bool {
	x, err := os.Stat(`\\?\` + a)
	if err != nil {
		return false
	}
	y, err := os.Stat(`\\?\` + b)
	return err == nil && os.SameFile(x, y)
}

// flHolds says whether a place holds this very link.
func flHolds(at string, l *flLink) (bool, error) {
	var now *flLink
	var err error
	switch l.Kind {
	case flkHard:
		return flSameFile(at, l.To), nil
	case flkShortcut:
		now, err = flShortcutAt(at)
	default:
		now, err = flReadPoint(at)
	}
	return now != nil && now.same(l), err
}

func (w flWindows) Relink(at string, was, now *flLink) error {
	there := w.Exists(at)
	if !there && was != nil && now == nil {
		return nil
	}
	if there && now != nil {
		if same, _ := flHolds(at, now); same {
			return nil // the program was ended before or after it did this
		}
	}
	if was == nil && there {
		return os.ErrExist
	}
	if was != nil {
		if !there {
			return os.ErrNotExist
		}
		if same, err := flHolds(at, was); err != nil {
			return err
		} else if !same {
			return errors.New("It is no longer the link it was")
		}
	}
	if now == nil {
		return flUnlink(at, was)
	}
	switch {
	case now.Kind == flkShortcut:
		return w.makeShortcut(at, was, now)
	case was == nil:
		return w.makeLink(at, now)
	case now.Kind == flkFolder && was.Kind == flkFolder:
		return flSetPoint(at, now) // in one go
	}
	// The new one is made first, so that nothing is lost when that fails.
	next := at + flPartial
	if w.Exists(next) {
		if l, err := flReadPoint(next); err != nil || l == nil {
			return fmt.Errorf("%s is in the way", next)
		} else if err := flUnlink(next, l); err != nil {
			return err
		}
	}
	if err := w.makeLink(next, now); err != nil {
		return err
	}
	if err := flUnlink(at, was); err != nil {
		_ = flUnlink(next, now)
		return err
	}
	return w.Rename(next, at)
}

func (w flWindows) makeLink(at string, l *flLink) error {
	p, err := flLong(at)
	if err != nil {
		return err
	}
	switch l.Kind {
	case flkFolder:
		if err := windows.CreateDirectory(p, nil); err != nil {
			return err
		}
		if err := flSetPoint(at, l); err != nil {
			_ = windows.RemoveDirectory(p)
			return err
		}
		return nil
	case flkHard:
		to, err := flLong(l.To)
		if err != nil {
			return err
		}
		return windows.CreateHardLink(p, to, 0)
	}
	to, err := windows.UTF16PtrFromString(l.To)
	if err != nil {
		return err
	}
	how := uint32(2) // also without administrator rights in developer mode
	if l.Dir {
		how |= windows.SYMBOLIC_LINK_FLAG_DIRECTORY
	}
	err = windows.CreateSymbolicLink(p, to, how)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) { // before Windows 10 1703
		err = windows.CreateSymbolicLink(p, to, how&^2)
	}
	if errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
		return errors.New(flNeedsAdmin)
	}
	return err
}

// flSetPoint lets an empty folder, or a folder link, point to a folder.
func flSetPoint(at string, l *flLink) error {
	data, err := l.Data, error(nil)
	if data == nil {
		if data, err = buildNTFSJunctionBuffer(l.To, l.To); err != nil {
			return err
		}
	}
	p, err := flLong(at)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return flUse(err)
	}
	defer windows.CloseHandle(h)
	n := uint32(0)
	if err := windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &n, nil); err != nil {
		return err
	}
	return windows.FlushFileBuffers(h)
}

// flUnlink removes the link itself, by the handle through which it was seen to
// be one. What it points to is never opened.
func flUnlink(at string, l *flLink) error {
	p, err := flLong(at)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return flUse(err)
	}
	defer windows.CloseHandle(h)
	var i windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &i); err != nil {
		return err
	}
	point := i.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	switch {
	case l.Kind == flkHard && (point || i.NumberOfLinks < 2):
		return errors.New("It is the only name of the file now, so it stays")
	case l.Kind != flkHard && l.Kind != flkShortcut && !point, l.Kind == flkShortcut && (point || i.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0):
		return errors.New("It is no longer the link it was")
	}
	how := uint32(0x1 | 0x10)
	if ok, _, _ := flSetInfo.Call(uintptr(h), 21, uintptr(unsafe.Pointer(&how)), 4); ok != 0 {
		return nil
	}
	gone := byte(1)
	if ok, _, err := flSetInfo.Call(uintptr(h), 4, uintptr(unsafe.Pointer(&gone)), 1); ok == 0 {
		return err
	}
	return nil
}

// makeShortcut writes a shortcut beside its place and then puts it there. One
// that points elsewhere now keeps its icon, its keys and all the rest.
func (w flWindows) makeShortcut(at string, was, now *flLink) error {
	part := at + flPartial + ".lnk"
	raw := now.Data
	if raw == nil && was != nil {
		raw = was.Data
	}
	long := `\\?\` + part
	defer os.Remove(long)
	if raw != nil {
		if err := os.WriteFile(long, raw, 0666); err != nil {
			return err
		}
	}
	if now.Data == nil {
		err := withShellLink(func(link, persist *shellCOM) error {
			file, err := syscall.UTF16PtrFromString(part)
			if err != nil {
				return err
			}
			to, err := syscall.UTF16PtrFromString(now.To)
			if err != nil {
				return err
			}
			if raw != nil {
				if err := persist.call(5, uintptr(unsafe.Pointer(file)), 2); err != nil { // Load
					return err
				}
			}
			if err := link.call(20, uintptr(unsafe.Pointer(to))); err != nil { // SetPath
				return err
			}
			if !now.Dir {
				folder, err := syscall.UTF16PtrFromString(flParent(now.To))
				if err != nil {
					return err
				}
				if err := link.call(9, uintptr(unsafe.Pointer(folder))); err != nil { // SetWorkingDirectory
					return err
				}
			}
			return persist.call(6, uintptr(unsafe.Pointer(file)), 1) // Save
		})
		if err != nil {
			return err
		}
	}
	a, err := flLong(part)
	if err != nil {
		return err
	}
	b, err := flLong(at)
	if err != nil {
		return err
	}
	how := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if was != nil {
		how |= windows.MOVEFILE_REPLACE_EXISTING
	}
	if err := windows.MoveFileEx(a, b, how); err != nil {
		return flUse(err)
	}
	shellNotifyPath(shcneUpdateItem, at)
	return nil
}

// Links looks through a folder, or a whole drive but for Windows' own part.
func (w flWindows) Links(ctx context.Context, root string, count func(int)) ([]flFound, error) {
	if len(root) < 3 || root[1:3] != `:\` {
		return nil, errors.New("Choose a folder on a drive of this computer")
	}
	g := w.Guard()
	buffer := make([]uint64, 64<<10/8)
	var out []flFound
	queue, files := []string{root}, 0
	for len(queue) > 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		folder := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		items, err := flList(folder, buffer)
		if err != nil && folder == root {
			return nil, errors.New("The folder cannot be read. " + flWords(err))
		}
		for _, i := range items {
			at := flJoin(folder, i.Path)
			files++
			var l *flLink
			switch {
			case i.Why == flWhyLink:
				if l, err = flReadPoint(at); err != nil {
					continue
				}
			case i.Dir:
				if name := strings.ToLower(i.Path); !(len(g.Folders) > 0 && flInside(at, g.Folders[0])) && name != "$recycle.bin" && name != "system volume information" && name != "windowsapps" {
					queue = append(queue, at)
				}
				continue
			case i.Why == "" && strings.EqualFold(filepath.Ext(i.Path), ".lnk"):
				if l, err = flShortcutAt(at); err != nil {
					continue
				}
			}
			if l == nil {
				continue
			}
			f := flFound{At: at, Link: *l, State: flStateOf(flResolve(at, l.To), w.Exists)}
			if i.Hidden && l.Kind != flkShortcut {
				f.Why = "Windows made it for old programs"
			} else if why := g.linked(at); why != "" && l.Kind != flkShortcut {
				f.Why = why
			}
			out = append(out, f)
		}
		count(files)
	}
	return out, nil
}

// flUnplugged says whether a drive hangs on a cable people pull out.
func flUnplugged(drive string) bool {
	if len(drive) < 2 {
		return false
	}
	if p, err := windows.UTF16PtrFromString(drive); err == nil && windows.GetDriveType(p) == windows.DRIVE_REMOVABLE {
		return true
	}
	name, err := windows.UTF16PtrFromString(`\\.\` + drive[:2])
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	ask, out, n := make([]byte, 12), make([]byte, 1024), uint32(0)
	const queryProperty = 0x002D1400
	if windows.DeviceIoControl(h, queryProperty, &ask[0], uint32(len(ask)), &out[0], uint32(len(out)), &n, nil) != nil || n < 32 {
		return false
	}
	switch binary.LittleEndian.Uint32(out[28:]) { // STORAGE_DEVICE_DESCRIPTOR.BusType
	case 4, 7, 12: // FireWire, USB, SD
		return true
	}
	return false
}

func flDeveloper() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	on, _, err := k.GetIntegerValue("AllowDevelopmentWithoutDevLicense")
	return err == nil && on == 1
}

// The engine's part.

func (m *mvWindows) LinkSpot(at, to string) flSpot {
	w := flWindows{}
	s := flSpot{Limited: !isAdministrator() && !flDeveloper()}
	_, can := flVolume(flParent(at))
	s.NoLinks, s.NoSecond = can&flReparse == 0, can&flTwoNames == 0
	s.Taken = w.Exists(at)
	if i, err := os.Stat(to); err != nil {
		s.Missing = true
	} else {
		s.Dir = i.IsDir()
	}
	s.Together = !flNetwork(to) && w.Together(flParent(at), flParent(to))
	return s
}

func (m *mvWindows) PickFile(title, at string) (string, error) {
	path, ok, err := chooseFile(title, "All files (*.*)\x00*.*\x00\x00", at)
	if err != nil || !ok {
		return "", err
	}
	return path, nil
}

func (m *mvWindows) PathThere(path string) bool { return flWindows{}.Exists(path) }
