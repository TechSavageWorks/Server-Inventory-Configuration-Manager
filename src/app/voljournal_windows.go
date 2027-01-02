package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const vsChangeLimit = 4096

var errVSJournal = errors.New("file journal requires a full comparison")

type vsJournalRequest struct {
	Notify bool
	Drive  string
	Since  vsCursor
	// Final asks for every change since Since for a live cutover's final
	// copy (rule 294, vsReadFinalChanges); older agents ignore it.
	Final bool `json:",omitempty"`
	// TurnOn turns the drive's change journal on first (rule 402). Only a
	// person's press sets it; older agents ignore it.
	TurnOn bool `json:",omitempty"`
	// Grow raises the journal's size limit to this many bytes first (rule
	// 425), also only for a person's press (rule 436 is the agent's own); older agents ignore it.
	Grow int64 `json:",omitempty"`
	// Measure counts what the drive's files take when they are copied one by
	// one (rule 737); System leaves out what a Windows drive's copy does.
	Measure bool `json:",omitempty"`
	System  bool `json:",omitempty"`
}

func init() {
	vsJournalHandler = func(w http.ResponseWriter, r *http.Request) {
		var req vsJournalRequest
		if r.Method != "POST" || json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req) != nil || !replSnapDrive.MatchString(req.Drive) {
			vmReceiverError(w, 400, "invalid drive")
			return
		}
		if req.Measure {
			got := vsMeasures.Ask(`\\?\`+strings.ToUpper(req.Drive)+`:`, req.System, time.Now())
			vmReceiverJSON(w, vsJournalReply{Measured: &got})
			return
		}
		if req.TurnOn {
			err := vsTurnOnJournal(req.Drive)
			replNoteRequest(r.Context(), journalOnText(req.Drive, err))
			if err != nil {
				vmReceiverError(w, 409, "the change journal was not turned on: "+err.Error())
				return
			}
		}
		if req.Grow > 0 {
			before, after, err := vsGrowJournal(req.Drive, req.Grow)
			replNoteRequest(r.Context(), journalGrowText(req.Drive, before, after, err))
			if err != nil {
				vmReceiverError(w, 409, "the change journal was not made larger: "+err.Error())
				return
			}
		}
		if req.Final {
			vsServeFinalChanges(w, r, req)
			return
		}
		reply, err := vsReadChanges(r.Context(), req)
		if errors.Is(err, replErrorJournalNotActive) {
			err = errors.New(vsJournalOff) // Windows says it in its own language
		}
		if err != nil {
			vmReceiverError(w, 409, "change journal unavailable: "+err.Error())
			return
		}
		json.NewEncoder(w).Encode(reply)
	}
}

// vsTurnOnJournal makes a change journal on a drive that has none. It keeps
// up to 64 MB, as backup and search software set it up; one that is on stays
// as it is.
func vsTurnOnJournal(drive string) error {
	volume, err := replOpenVolume(`\\.\` + strings.ToUpper(drive) + ":")
	if err != nil {
		return err
	}
	defer windows.CloseHandle(volume)
	if _, err = replQueryJournal(volume); !errors.Is(err, replErrorJournalNotActive) {
		return err
	}
	in := make([]byte, 16)
	binary.LittleEndian.PutUint64(in, 64<<20)
	binary.LittleEndian.PutUint64(in[8:], 8<<20)
	var returned uint32
	if err = windows.DeviceIoControl(volume, replFsctlCreateUsnJournal, &in[0], 16, nil, 0, &returned, nil); err != nil {
		return err
	}
	_, err = replQueryJournal(volume)
	return err
}

// vsGrowJournal raises the size limit of a drive's change journal. The journal
// stays the same one with all its records, so nothing is compared again; one
// that is large enough stays as it is. It returns the limit before and after.
func vsGrowJournal(drive string, want int64) (was, is int64, err error) {
	root := strings.ToUpper(drive) + ":"
	return vsGrowJournalAt(`\\.\`+root, root+`\`, root, want)
}

// vsGrowJournalAt does it for a volume by its device and its root folder.
func vsGrowJournalAt(device, folder, root string, want int64) (was, is int64, err error) {
	volume, err := replOpenVolume(device)
	if err != nil {
		return 0, 0, err
	}
	defer windows.CloseHandle(volume)
	before, err := replQueryJournal(volume)
	if errors.Is(err, replErrorJournalNotActive) {
		return 0, 0, errors.New(vsJournalOff)
	}
	if err != nil {
		return 0, 0, err
	}
	if want > journalGrowMost {
		want = journalGrowMost
	}
	if before.Size >= want {
		return before.Size, before.Size, nil
	}
	used, total, ok := vsSpace(folder)
	if !ok {
		return before.Size, before.Size, fmt.Errorf("the free space of %s could not be read", root)
	}
	if need := want - before.Size + 1<<30; total-used < need {
		return before.Size, before.Size, fmt.Errorf("%s has %s free and needs %s", root, vmFormatBytes(total-used), vmFormatBytes(need))
	}
	in := make([]byte, 16)
	binary.LittleEndian.PutUint64(in, uint64(want))
	binary.LittleEndian.PutUint64(in[8:], uint64(want/8))
	var returned uint32
	if err = windows.DeviceIoControl(volume, replFsctlCreateUsnJournal, &in[0], 16, nil, 0, &returned, nil); err != nil {
		return before.Size, before.Size, err
	}
	after, err := replQueryJournal(volume)
	if err != nil {
		return before.Size, before.Size, err
	}
	if after.ID != before.ID || after.Size <= before.Size {
		return before.Size, before.Size, errors.New("Windows kept its size")
	}
	return before.Size, after.Size, nil
}

// growJournal asks the old server's agent for that and returns the new size.
func (c *replAgentClient) growJournal(ctx context.Context, drive string, want int64) (int64, error) {
	reply, err := c.fileJournal(ctx, vsJournalRequest{Drive: drive, Grow: want})
	if err != nil {
		return 0, err
	}
	if reply.Size == 0 {
		return 0, errors.New("the old server's agent is an older version that cannot do this; update it first")
	}
	return reply.Size, nil
}

// turnOnJournal asks the old server's agent for that (rule 402).
func (c *replAgentClient) turnOnJournal(ctx context.Context, drive string) error {
	r, err := c.snapPost(ctx, "filejournal", vsJournalRequest{Drive: drive, TurnOn: true})
	if err != nil {
		return err
	}
	return r.Body.Close()
}

func (c *replAgentClient) fileJournal(ctx context.Context, req vsJournalRequest) (vsJournalReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	r, err := c.snapPost(ctx, "filejournal", req)
	if err != nil {
		return vsJournalReply{}, err
	}
	defer r.Body.Close()
	var out vsJournalReply
	err = json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&out)
	return out, err
}

func vsReadChanges(ctx context.Context, req vsJournalRequest) (vsJournalReply, error) {
	var out vsJournalReply
	if req.Notify {
		return vsNotifyChanges(ctx, req)
	}
	root := strings.ToUpper(req.Drive) + ":\\"
	vol, err := replOpenVolume("\\\\.\\" + root[:2])
	if err != nil {
		return out, err
	}
	defer windows.CloseHandle(vol)
	if _, _, err = replNTFSGeometry(vol); err != nil {
		return out, err
	}
	mark, err := replQueryJournal(vol)
	if err != nil {
		return out, err
	}
	h, err := replOpenAttributes(root)
	if err != nil {
		return out, err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return out, err
	}
	out.Cursor = vsCursor{ID: fmt.Sprintf("%08x-%016x", info.VolumeSerialNumber, mark.ID), Next: mark.Next}
	out.Size = mark.Size
	from := req.Since.Next
	if req.Since.ID != out.Cursor.ID || from < 0 || from > mark.Next {
		return out, nil
	}
	if !mark.reaches(from) {
		out.Short = true
		return out, nil
	}
	parents := map[uint64]string{}
	resolve := func(id uint64) (string, error) {
		if dir, ok := parents[id]; ok {
			return dir, nil
		}
		handle, e := replOpenByID(h, id)
		if e != nil {
			return "", e
		}
		defer windows.CloseHandle(handle)
		buf := make([]uint16, 32768)
		n, e := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
		if e != nil || n >= uint32(len(buf)) {
			return "", errVSJournal
		}
		path := windows.UTF16ToString(buf[:n])
		prefix := "\\\\?\\" + root
		if !strings.HasPrefix(path, prefix) {
			return "", errVSJournal
		}
		dir := path[len(prefix):]
		parents[id] = dir
		return dir, nil
	}
	changes := map[string]vsChange{}
	in := make([]byte, 40)
	buf := make([]byte, 256<<10)
	binary.LittleEndian.PutUint32(in[8:], 0xffffffff)
	binary.LittleEndian.PutUint64(in[32:], mark.ID)
	for from < mark.Next {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		binary.LittleEndian.PutUint64(in, uint64(from))
		var n uint32
		if e := windows.DeviceIoControl(vol, replFsctlReadUsnJournal, &in[0], 40, &buf[0], uint32(len(buf)), &n, nil); e != nil || n < 8 {
			return out, nil
		}
		next := int64(binary.LittleEndian.Uint64(buf))
		if next <= from || (n == 8 && next < mark.Next) || vsParseChanges(buf[8:n], mark.Next, resolve, changes) != nil {
			return out, nil
		}
		from = next
	}
	for _, item := range changes {
		out.Changes = append(out.Changes, item)
	}
	out.Incremental = true
	out.Sizes, out.Sized = vsSizeChanges(root, out.Changes, time.Now().Add(vsSizeBudget))
	return out, nil
}

// vsSizeBudget bounds how long a journal answer spends reading file sizes.
const vsSizeBudget = 3 * time.Second

// vsSizeChanges reads each changed file's current size from the live
// volume (rule 278); a file gone since has none. It answers nil and false,
// and the bytes stay unknown, when the budget runs out first.
func vsSizeChanges(root string, changes []vsChange, until time.Time) (map[string]int64, bool) {
	sizes := map[string]int64{}
	for _, c := range changes {
		if c.Directory {
			continue
		}
		if time.Now().After(until) {
			return nil, false
		}
		if st, err := os.Lstat(filepath.Join(root, c.Path)); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
			sizes[c.Path] = st.Size()
		}
	}
	return sizes, true
}

// Resolve the parent and the name recorded at the time of the event, so
// old names and deleted files are included even when their file IDs are gone.
func vsParseChanges(buf []byte, end int64, resolve func(uint64) (string, error), changes map[string]vsChange) error {
	le := binary.LittleEndian
	for len(buf) > 0 {
		if len(buf) < 60 {
			return errVSJournal
		}
		n := int(le.Uint32(buf))
		if n < 60 || n > len(buf) || le.Uint16(buf[4:]) != 2 {
			return errVSJournal
		}
		r := buf[:n]
		buf = buf[n:]
		if int64(le.Uint64(r[24:])) >= end {
			break
		}
		reason := le.Uint32(r[40:])
		if reason&0x10000 != 0 {
			return errVSJournal
		} // hard links can have multiple parents
		start, size := int(le.Uint16(r[58:])), int(le.Uint16(r[56:]))
		if start < 60 || size == 0 || size%2 != 0 || start+size > n {
			return errVSJournal
		}
		raw := make([]uint16, size/2)
		for i := range raw {
			raw[i] = le.Uint16(r[start+i*2:])
			if raw[i] == 0 {
				return errVSJournal
			}
		}
		name := windows.UTF16ToString(raw)
		if strings.ContainsAny(name, "\\/") || name == "." || name == ".." {
			return errVSJournal
		}
		dir, err := resolve(le.Uint64(r[16:]))
		if err != nil {
			return err
		}
		path := name
		if dir != "" {
			path = dir + "\\" + name
		}
		if vsNTFSOwn(path) {
			continue // under its old name it is listed too (rule 677)
		}
		if !vsJournalPath(path) {
			return errVSJournal
		}
		changes[path] = vsChange{path, changes[path].Reason | reason, r[52]&16 != 0}
		if len(changes) > vsChangeLimit {
			return errVSJournal
		}
	}
	return nil
}

func vsJournalPath(path string) bool {
	rel, err := replSnapRelPath(path)
	if err != nil || rel != path || !filepath.IsLocal(path) || strings.ContainsRune(path, '\ufffd') {
		return false
	}
	for _, s := range strings.Split(path, "\\") {
		if strings.TrimRight(s, " .") != s {
			return false
		}
	}
	return true
}

func vsFileIdentity(path string) (string, error) {
	h, err := replOpenAttributes(path)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%08x-%x-%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

func vsPlainPath(root, rel string) bool {
	path := root
	for _, s := range strings.Split(rel, "\\") {
		path = filepath.Join(path, s)
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return true
		}
		if err != nil || st.Mode()&os.ModeSymlink != 0 {
			return false
		}
		ptr, e := windows.UTF16PtrFromString(path)
		if e != nil {
			return false
		}
		attrs, e := windows.GetFileAttributes(ptr)
		if e != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
	}
	return true
}
