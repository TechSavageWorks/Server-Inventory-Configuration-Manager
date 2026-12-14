//go:build windows

package main

// Read a user-selected local snapshot without mounting anything, starting a
// service, using a path from JSON or changing the source. File IDs are stable
// across NTFS disk snapshots. An ordinary folder copy is not equivalent.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

const rvSkippedAttributes = windows.FILE_ATTRIBUTE_REPARSE_POINT | windows.FILE_ATTRIBUTE_OFFLINE | windows.FILE_ATTRIBUTE_RECALL_ON_OPEN | windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS

// DiskShadow's EXPOSE can report DRIVE_RAMDISK on Server 2025. Require
// both the read-only volume flag and the exact local shadow device name.
func rvShadowCopy(kind, flags uint32, target string) bool {
	const prefix = `\Device\HarddiskVolumeShadowCopy`
	if kind != windows.DRIVE_RAMDISK || flags&windows.FILE_READ_ONLY_VOLUME == 0 || !strings.HasPrefix(target, prefix) {
		return false
	}
	id := target[len(prefix):]
	return id != "" && id[0] != '0' && strings.Trim(id, "0123456789") == ""
}

func rvSnapshotVolume(path string) error {
	drive := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || len(drive) != 2 || len(path) <= 3 || strings.Contains(path[2:], ":") {
		return errors.New("select a folder inside a local snapshot, not a drive root or network path")
	}
	root, err := windows.UTF16PtrFromString(drive + `\`)
	if err != nil {
		return err
	}
	kind := windows.GetDriveType(root)
	if kind != windows.DRIVE_FIXED && kind != windows.DRIVE_RAMDISK {
		return errors.New("choose a local fixed drive or a read-only Windows shadow copy")
	}
	var fs [64]uint16
	var flags uint32
	if err = windows.GetVolumeInformation(root, nil, 0, nil, nil, &flags, &fs[0], uint32(len(fs))); err != nil || !strings.EqualFold(windows.UTF16ToString(fs[:]), "NTFS") {
		return errors.New("use snapshots of the same NTFS volume for stable file identities")
	}
	if kind == windows.DRIVE_RAMDISK {
		name, err := windows.UTF16PtrFromString(drive)
		if err != nil {
			return err
		}
		var device [512]uint16
		// The first NUL-terminated name is the current drive mapping.
		n, err := windows.QueryDosDevice(name, &device[0], uint32(len(device)))
		if err != nil || !rvShadowCopy(kind, flags, windows.UTF16ToString(device[:n])) {
			return errors.New("select a read-only Windows shadow copy, not a RAM drive")
		}
	}
	for p := path; len(p) > 3; p = filepath.Dir(p) {
		ptr, err := windows.UTF16PtrFromString(p)
		if err != nil {
			return err
		}
		flags, err := windows.GetFileAttributes(ptr)
		if err != nil || flags&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || flags&rvSkippedAttributes != 0 {
			return errors.New("choose an available local snapshot folder without links or mounted subfolders")
		}
	}
	return nil
}

func rvReadInventory(ctx context.Context, path string, extra rvInventory) (rvInventory, error) {
	path = filepath.Clean(path)
	var empty rvInventory
	if err := rvSnapshotVolume(path); err != nil {
		return empty, err
	}
	for _, share := range extra.Objects {
		if share.Kind != "share" {
			return empty, errors.New("only share definitions and transaction results may supplement a folder inventory")
		}
	}
	if _, err := recoveryLedger(extra.Writes, nil, extra.Writes); err != nil {
		return empty, err
	}
	result := rvInventory{Objects: append([]rvObject(nil), extra.Objects...), Writes: extra.Writes}
	buffer := make([]byte, 256<<10)
	var visit func(string, int) error
	visit = func(name string, depth int) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(result.Objects) >= 20000 || depth > 128 {
			return errors.New("this snapshot exceeds the inventory limits. Use an owner-managed reconciliation")
		}
		ptr, err := windows.UTF16PtrFromString(name)
		if err != nil {
			return err
		}
		handle, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
		if err != nil {
			return fmt.Errorf("a selected object is unavailable or in use. Check read access and the snapshot. %w", err)
		}
		file := os.NewFile(uintptr(handle), name)
		defer file.Close()
		var before, after windows.ByHandleFileInformation
		if err = windows.GetFileInformationByHandle(handle, &before); err != nil {
			return err
		}
		dir := before.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
		if before.FileAttributes&rvSkippedAttributes != 0 || !dir && before.NumberOfLinks != 1 ||
			before.FileIndexLow == 0 && before.FileIndexHigh == 0 || depth == 0 && !dir {
			return errors.New("the selection contains a link, offline item or unconfirmed identity. No partial inventory was accepted")
		}
		if names, err := replStreamNames(handle); err != nil || len(names) != 0 {
			return errors.New("the folder includes additional data streams or stream information is unavailable. Use an owner-provided inventory")
		}
		sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil || sd == nil || sd.String() == "" {
			return errors.New("could not read the owner, group and access rules of every object")
		}
		rel, err := filepath.Rel(path, name)
		if err != nil {
			return err
		}
		item := rvObject{Kind: "file", Name: filepath.ToSlash(rel), ID: fmt.Sprintf("ntfs-%08x-%08x%08x", before.VolumeSerialNumber, before.FileIndexHigh, before.FileIndexLow), Access: nativeHash(sd.String())}
		if dir {
			item.Kind = "folder"
			item.Content = nativeHash("folder")
			result.Objects = append(result.Objects, item)
			// Read in bounded batches while this handle keeps the directory in place.
			for {
				entries, readErr := file.ReadDir(128)
				for _, entry := range entries {
					if entry.Type()&os.ModeSymlink != 0 {
						return errors.New("do not include links in a snapshot inventory")
					}
					if err = visit(filepath.Join(name, entry.Name()), depth+1); err != nil {
						return err
					}
				}
				if readErr == io.EOF {
					break
				}
				if readErr != nil {
					return readErr
				}
			}
		} else {
			sum := sha256.New()
			for {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				n, readErr := file.Read(buffer)
				if n > 0 {
					sum.Write(buffer[:n])
				}
				if readErr == io.EOF {
					break
				}
				if readErr != nil {
					return readErr
				}
			}
			item.Content = hex.EncodeToString(sum.Sum(nil))
			result.Objects = append(result.Objects, item)
		}
		if err = windows.GetFileInformationByHandle(handle, &after); err != nil || before.LastWriteTime != after.LastWriteTime || before.FileSizeHigh != after.FileSizeHigh || before.FileSizeLow != after.FileSizeLow {
			return errors.New("an object changed during the read. Select a stable snapshot")
		}
		return nil
	}
	if err := visit(path, 0); err != nil {
		return empty, err
	}
	if err := result.normalize(); err != nil {
		return empty, err
	}
	return result, nil
}

func (a *application) rvInventoryDialog(w http.ResponseWriter, r *http.Request, evidence string) {
	if !a.reverse.inventory.TryLock() {
		a.replFail(w, http.StatusConflict, "Finish the current folder inventory first.")
		return
	}
	defer a.reverse.inventory.Unlock()
	var extra rvInventory
	if err := recoveryDecode([]byte(evidence), &extra); err != nil || extra.Objects == nil || extra.Writes == nil {
		a.replFail(w, http.StatusBadRequest, "Supply both the share and transaction lists, including an empty list where appropriate.")
		return
	}
	if !a.beginCriticalOperation() {
		a.replFail(w, http.StatusConflict, "Wait for the console update to finish.")
		return
	}
	defer a.endCriticalOperation()
	path, selected, err := chooseFolder("Choose a stable local NTFS snapshot folder to read. No files are changed.")
	if err != nil {
		a.replFail(w, http.StatusConflict, "Choose the read-only copy in the signed-in console.")
		return
	}
	if !selected {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	inv, err := rvReadInventory(ctx, path, extra)
	if err != nil {
		a.replFail(w, http.StatusConflict, "The inventory could not be completed. "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "inventory": inv})
}
