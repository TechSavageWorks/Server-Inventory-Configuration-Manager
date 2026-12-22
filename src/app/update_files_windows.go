//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Every executable transition checks the bytes and publisher on the same
// non-shareable-for-write file handle. Hold the file and its ancestors
// until Start returns or the copy has completed.
type verifiedUpdate struct {
	*heldLocalPath
	hash string
	size int64
}

func updateFileDigest(f *os.File, size int64) (string, error) {
	digest := sha256.New()
	n, err := io.Copy(digest, io.NewSectionReader(f, 0, size))
	if err != nil {
		return "", err
	}
	if n != size {
		return "", io.ErrUnexpectedEOF
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func lockUpdateFile(path, version, expected string, size int64) (*verifiedUpdate, error) {
	held, err := holdLocalPath(path, false, windows.GENERIC_READ, windows.FILE_SHARE_READ)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			held.Close()
		}
	}()
	info, err := held.file.Stat()
	if err != nil {
		return nil, err
	}
	if size != 0 && info.Size() != size {
		return nil, errors.New("update size does not match the manifest")
	}
	if err = validateOpenExecutable(held.file, version); err != nil {
		return nil, err
	}
	hash, err := updateFileDigest(held.file, info.Size())
	if err != nil {
		return nil, err
	}
	if expected != "" && !strings.EqualFold(hash, expected) {
		return nil, errors.New("update SHA-256 does not match the verified download")
	}
	if err = updatePublisherCheck(held.file); err != nil {
		return nil, err
	}
	ok = true
	return &verifiedUpdate{held, hash, info.Size()}, nil
}

func (u *verifiedUpdate) start(dir string, args ...string) (*exec.Cmd, error) {
	path := u.file.Name()
	if !u.followed {
		if err := localFileAt(windows.Handle(u.file.Fd()), path, false); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

func launchInstalledUpdate(path, version, hash string, args ...string) (*exec.Cmd, error) {
	if hash == "" {
		return nil, errors.New("a verified application checksum is required to restart")
	}
	image, err := lockUpdateFile(path, version, hash, 0)
	if err != nil {
		return nil, err
	}
	defer image.Close()
	return image.start(filepath.Dir(path), args...)
}

// reopenPreviousApplication starts the version that was running before the
// update, so a refused update never leaves the person with no application. Its
// bytes must match the checksum taken before the update. The certificate
// check is not repeated: whatever blocked it for the update blocks it here.
// Versions before 3.6.45 pass no checksum. Stricter security asks for both.
func reopenPreviousApplication(path, version, hash string) (*exec.Cmd, error) {
	if strictSecurity.Load() {
		return launchInstalledUpdate(path, version, hash)
	}
	held, err := holdLocalPath(path, false, windows.GENERIC_READ, windows.FILE_SHARE_READ)
	if err != nil {
		return nil, err
	}
	defer held.Close()
	info, err := held.file.Stat()
	if err != nil {
		return nil, err
	}
	if err = validateOpenExecutable(held.file, version); err != nil {
		return nil, err
	}
	sum, err := updateFileDigest(held.file, info.Size())
	if err != nil {
		return nil, err
	}
	if hash != "" && !strings.EqualFold(sum, hash) {
		return nil, errors.New("the previous version changed while the update ran")
	}
	return (&verifiedUpdate{held, sum, info.Size()}).start(filepath.Dir(path))
}

// Ready is the only folder where the elevated app starts a downloaded helper.
// Keep other LocalAppData data, including users' settings, untouched.
//
// Every file in it is created for administrators only, checked and held open
// until it has started, so protecting the folder too is an extra. Where Windows
// refuses that, the update carries on unless Stricter security is on (rule 374).
func (a *application) protectUpdateReady(path string) (*heldLocalPath, error) {
	if !isAdministrator() {
		return nil, errors.New("open the application as an administrator to install the update")
	}
	dir, err := holdLocalPath(path, true, windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL|windows.WRITE_DAC|windows.WRITE_OWNER, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
	if err == nil {
		if err = applyReadyProtection(windows.Handle(dir.file.Fd())); err == nil || dir.followed {
			return dir, nil
		}
	}
	err = fmt.Errorf("secure the update folder before installing: %w", err)
	if strictSecurity.Load() {
		if dir != nil {
			dir.Close()
		}
		return nil, err
	}
	a.logUpdate("The update continues without extra protection on its folder: %v", err)
	if dir != nil {
		return dir, nil
	}
	return holdLocalFolder(path)
}

// applyReadyProtection sets the open folder's own permissions and nothing
// else. SetSecurityInfo would also look the folder up again by its path and
// rewrite what is in it.
func applyReadyProtection(h windows.Handle) error {
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)S:(ML;;NW;;;HI)")
	if err != nil {
		return err
	}
	return windows.SetKernelObjectSecurity(h, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION, sd)
}

// Files in the application's own folders are created with administrator-only
// permissions. The portable application takes the permissions of its folder,
// so it can be moved or deleted as before, and it may sit on a share or a
// drive without Windows file permissions. With Stricter security on, regular
// users can only read and run it, and such places are refused (rule 372).
func createUpdateFile(dir *heldLocalPath, path string, portable bool) (*os.File, error) {
	var attributes *windows.SecurityAttributes
	inherit := !strictSecurity.Load() && (portable || dir.followed)
	if isAdministrator() && !inherit {
		root, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + string(os.PathSeparator))
		if err != nil {
			return nil, err
		}
		var flags uint32
		if err := windows.GetVolumeInformation(root, nil, 0, nil, nil, &flags, nil, 0); err != nil {
			return nil, err
		}
		if flags&windows.FILE_PERSISTENT_ACLS == 0 {
			return nil, errors.New("the update requires a drive with Windows file permissions")
		}
		rights := "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)"
		if portable {
			rights += "(A;;FRFX;;;BU)"
		}
		sd, err := windows.SecurityDescriptorFromString(rights + "S:(ML;;NW;;;HI)")
		if err != nil {
			return nil, err
		}
		attributes = &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	}
	ptr, err := windows.UTF16PtrFromString(winLongPath(path))
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, windows.FILE_SHARE_READ, attributes, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	if !dir.followed {
		if err = localFileAt(handle, path, false); err != nil {
			windows.CloseHandle(handle)
			return nil, err
		}
	}
	return os.NewFile(uintptr(handle), path), nil
}

// Replace the destination with the checked handle itself. A second path
// lookup for the source would allow the temporary file to be substituted.
func renameUpdateFile(f *os.File, target string) error {
	if !filepath.IsAbs(target) || !strings.EqualFold(filepath.Dir(target), filepath.Dir(f.Name())) {
		return errors.New("update staging must stay in the destination folder")
	}
	name, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	// FILE_RENAME_INFO, with an aligned null RootDirectory and an absolute
	// FileName. FileNameLength counts bytes without the terminator.
	const offset = 2 * int(unsafe.Sizeof(uintptr(0)))
	buf := make([]byte, offset+4+len(name)*2+8)
	buf[0] = 1
	*(*uint32)(unsafe.Pointer(&buf[offset])) = uint32((len(name) - 1) * 2)
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[offset+4])), len(name)), name)
	return windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileRenameInfo, &buf[0], uint32(len(buf)))
}

type stagedUpdateFile struct {
	dir   *heldLocalPath
	file  *os.File
	moved bool
	// closed: a followed folder replaces by name, after the file is closed.
	closed bool
}

func (s *stagedUpdateFile) close() {
	if s.closed {
		if !s.moved {
			_ = os.Remove(s.file.Name())
		}
		s.dir.Close()
		return
	}
	if !s.moved {
		// FileDispositionInfo applies to this open file, never to a later
		// file that someone might put at the temporary name.
		disposition := byte(1)
		_ = windows.SetFileInformationByHandle(windows.Handle(s.file.Fd()), windows.FileDispositionInfo, &disposition, 1)
	}
	s.file.Close()
	s.dir.Close()
}

func (s *stagedUpdateFile) replace(target string) error {
	if s.dir.followed {
		// A network share may not rename an open file.
		if !s.closed {
			if err := s.file.Close(); err != nil {
				return err
			}
			s.closed = true
		}
		if err := atomicReplaceFile(s.file.Name(), target); err != nil {
			return err
		}
		s.moved = true
		return nil
	}
	if err := renameUpdateFile(s.file, target); err != nil {
		return err
	}
	s.moved = true
	return nil
}

func stageUpdateCopy(src *verifiedUpdate, temp string, portable bool) (*stagedUpdateFile, error) {
	dir, err := holdLocalFolder(filepath.Dir(temp))
	if err != nil {
		return nil, err
	}
	file, err := createUpdateFile(dir, temp, portable)
	if err != nil {
		dir.Close()
		return nil, err
	}
	dest := &stagedUpdateFile{dir: dir, file: file}
	ok := false
	defer func() {
		if !ok {
			dest.close()
		}
	}()
	n, err := io.Copy(file, io.NewSectionReader(src.file, 0, src.size))
	if err != nil {
		return nil, err
	}
	if n != src.size {
		return nil, io.ErrShortWrite
	}
	if err = file.Sync(); err != nil {
		return nil, err
	}
	sum, err := updateFileDigest(file, n)
	if err != nil {
		return nil, err
	}
	if sum != src.hash {
		return nil, errors.New("the staged copy does not match the signed original")
	}
	ok = true
	return dest, nil
}

func writeUpdateCopy(src *verifiedUpdate, target string, portable bool) error {
	nonce, err := randomToken(16)
	if err != nil {
		return err
	}
	dest, err := stageUpdateCopy(src, target+"."+nonce+".tmp", portable)
	if err != nil {
		return err
	}
	defer dest.close()
	return dest.replace(target)
}

func saveRollbackMetadata(path string, meta rollbackMetadata) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	nonce, err := randomToken(16)
	if err != nil {
		return err
	}
	dir, err := holdLocalFolder(filepath.Dir(path))
	if err != nil {
		return err
	}
	file, err := createUpdateFile(dir, path+"."+nonce+".tmp", false)
	if err != nil {
		dir.Close()
		return err
	}
	stage := &stagedUpdateFile{dir: dir, file: file}
	defer stage.close()
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	return stage.replace(path)
}
