package main

// Symbolic links and junctions on the old server's system drive when the
// drive comes over as files (rule 215, rule 236). Instead of needing robocopy's
// /SJ and /SL switches, the agent scans reparse points inside its existing
// shadow copy (non-recursively, using Win32 APIs and starting no shell or
// PowerShell) and sends them to the console, which creates them on the stage
// keeping their original targets for the cutover swap.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	ntfsReparseTagMountPoint  = uint32(0xA0000003)
	ntfsReparseTagSymlink     = uint32(0xA000000C)
	ntfsSymlinkFlagRelative   = uint32(0x00000001)
	ntfsMaxReparseBufferBytes = 16 * 1024
)

var replSnapLinksKeepalive = 10 * time.Second

// replSnapLink describes one junction or symbolic link on the source drive.
type replSnapLink struct {
	Path     string `json:"path"`
	Kind     string `json:"kind"` // "junction" or "symlink"
	Target   string `json:"target"`
	Print    string `json:"print,omitempty"`
	Dir      bool   `json:"dir,omitempty"`
	Relative bool   `json:"relative,omitempty"`
	Hidden   bool   `json:"hidden,omitempty"`
	System   bool   `json:"system,omitempty"`
}

// replSnapLinker reads symbolic links and junctions from an open shadow copy.
type replSnapLinker interface {
	SnapLinks(ctx context.Context, id string) ([]replSnapLink, error)
}

func (c *replAgentClient) SnapLinks(ctx context.Context, id string) ([]replSnapLink, error) {
	response, err := c.snapPost(ctx, "snaplinks", replSnapRequest{ID: id})
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var answer struct {
		Links []replSnapLink `json:"links"`
		Error string         `json:"error,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 32<<20)).Decode(&answer); err != nil {
		if errors.Is(err, errReplSnapIdleTimeout) {
			return nil, err
		}
		return nil, errors.New("the agent's list of links could not be read")
	}
	if answer.Error != "" {
		return nil, errors.New(answer.Error)
	}
	return answer.Links, nil
}

func replServeSnapLinks(w http.ResponseWriter, request *http.Request) bool {
	var body replSnapRequest
	if request.Method != http.MethodPost || json.NewDecoder(io.LimitReader(request.Body, replSnapBodyLimit)).Decode(&body) != nil {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return true
	}
	session, done := replSnaps.take(body.ID)
	if session == nil {
		vmReceiverError(w, http.StatusGone, "the shadow copy was closed; open it again")
		return true
	}
	defer done()

	// Send 200 OK and open the JSON array immediately so firewalls, NAT
	// gateways, and the console's idle timer see live traffic (valid RFC 8259
	// whitespace flushes) while scanning large system drives.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if _, err := w.Write([]byte(`{"links":[`)); err != nil {
		return true
	}
	if flusher != nil {
		flusher.Flush()
	}

	type scanResult struct {
		links []replSnapLink
		err   error
	}
	scanCtx, cancel := context.WithCancel(request.Context())
	defer cancel()
	ch := make(chan scanResult, 1)
	go func() {
		links, err := replScanSnapLinks(scanCtx, session.root)
		ch <- scanResult{links: links, err: err}
	}()

	interval := replSnapLinksKeepalive
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var res scanResult
	for {
		select {
		case res = <-ch:
			goto writeResult
		case <-ticker.C:
			if _, err := w.Write([]byte("\n")); err != nil {
				cancel()
				<-ch
				return true
			}
			if flusher != nil {
				flusher.Flush()
			}
		case <-request.Context().Done():
			cancel()
			<-ch
			return true
		}
	}

writeResult:
	if res.err != nil {
		errJSON, _ := json.Marshal(res.err.Error())
		_, _ = w.Write([]byte(`],"error":`))
		_, _ = w.Write(errJSON)
		_, _ = w.Write([]byte(`}`))
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	for i, link := range res.links {
		if i > 0 {
			_, _ = w.Write([]byte(","))
		}
		raw, err := json.Marshal(link)
		if err != nil {
			continue
		}
		if _, err := w.Write(raw); err != nil {
			return true
		}
	}
	_, _ = w.Write([]byte(`]}`))
	if flusher != nil {
		flusher.Flush()
	}
	return true
}

func replSkipLinkScanDir(rel string) bool {
	clean := strings.Trim(strings.ReplaceAll(rel, "/", `\`), `\`)
	if clean == "" {
		return false
	}
	if strings.EqualFold(clean, "System Volume Information") || strings.EqualFold(clean, "$RECYCLE.BIN") {
		return true
	}
	for _, excluded := range vsSystemExcludeDirs {
		if strings.EqualFold(clean, excluded) {
			return true
		}
	}
	return false
}

// parseNTFSReparseBuffer decodes an MS-FSCC REPARSE_DATA_BUFFER returned by
// FSCTL_GET_REPARSE_POINT. Only directory junctions (excluding Volume{GUID}
// volume mount points) and symbolic links are kept; WOF, Dedup and other
// filter tags return keep=false so their targets stay ordinary files.
func parseNTFSReparseBuffer(buf []byte, isDir bool) (link replSnapLink, keep bool, err error) {
	if len(buf) < 8 {
		return replSnapLink{}, false, errors.New("reparse buffer is too short")
	}
	tag := binary.LittleEndian.Uint32(buf[0:4])
	dataLen := int(binary.LittleEndian.Uint16(buf[4:6]))
	if 8+dataLen > len(buf) {
		return replSnapLink{}, false, errors.New("reparse buffer length exceeds read bytes")
	}
	readUTF16 := func(base, off, length int) (string, error) {
		if off < 0 || length < 0 || base+off+length > len(buf) || length%2 != 0 {
			return "", errors.New("bad UTF-16 string bounds in reparse buffer")
		}
		if length == 0 {
			return "", nil
		}
		units := make([]uint16, length/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(buf[base+off+i*2:])
		}
		return string(utf16.Decode(units)), nil
	}
	switch tag {
	case ntfsReparseTagMountPoint:
		if len(buf) < 16 {
			return replSnapLink{}, false, errors.New("mount point reparse buffer is too short")
		}
		subOff := int(binary.LittleEndian.Uint16(buf[8:10]))
		subLen := int(binary.LittleEndian.Uint16(buf[10:12]))
		prtOff := int(binary.LittleEndian.Uint16(buf[12:14]))
		prtLen := int(binary.LittleEndian.Uint16(buf[14:16]))
		sub, err := readUTF16(16, subOff, subLen)
		if err != nil {
			return replSnapLink{}, false, err
		}
		prt, err := readUTF16(16, prtOff, prtLen)
		if err != nil {
			return replSnapLink{}, false, err
		}
		low := strings.ToLower(sub)
		if strings.HasPrefix(low, `\??\volume{`) || strings.HasPrefix(low, `\\?\volume{`) {
			return replSnapLink{}, false, nil
		}
		if sub == "" && prt == "" {
			return replSnapLink{}, false, nil
		}
		return replSnapLink{Kind: "junction", Target: sub, Print: prt, Dir: true}, true, nil
	case ntfsReparseTagSymlink:
		if len(buf) < 20 {
			return replSnapLink{}, false, errors.New("symbolic link reparse buffer is too short")
		}
		subOff := int(binary.LittleEndian.Uint16(buf[8:10]))
		subLen := int(binary.LittleEndian.Uint16(buf[10:12]))
		prtOff := int(binary.LittleEndian.Uint16(buf[12:14]))
		prtLen := int(binary.LittleEndian.Uint16(buf[14:16]))
		flags := binary.LittleEndian.Uint32(buf[16:20])
		sub, err := readUTF16(20, subOff, subLen)
		if err != nil {
			return replSnapLink{}, false, err
		}
		prt, err := readUTF16(20, prtOff, prtLen)
		if err != nil {
			return replSnapLink{}, false, err
		}
		relative := (flags & ntfsSymlinkFlagRelative) != 0
		target := sub
		if relative {
			if target == "" {
				target = prt
			}
		} else {
			if prt != "" {
				target = prt
			} else {
				target = ntfsCleanWin32Target(sub)
			}
		}
		if target == "" {
			return replSnapLink{}, false, nil
		}
		return replSnapLink{Kind: "symlink", Target: target, Print: prt, Dir: isDir, Relative: relative}, true, nil
	default:
		return replSnapLink{}, false, nil
	}
}

func ntfsCleanWin32Target(target string) string {
	switch {
	case strings.HasPrefix(strings.ToUpper(target), `\??\UNC\`):
		return `\\` + target[8:]
	case strings.HasPrefix(target, `\??\`):
		return target[4:]
	case strings.HasPrefix(target, `\\?\UNC\`):
		return `\\` + target[8:]
	case strings.HasPrefix(target, `\\?\`):
		return target[4:]
	default:
		return target
	}
}

func ntfsEncodeUTF16(text string) []byte {
	units := utf16.Encode([]rune(text))
	out := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(out[i*2:], u)
	}
	return out
}

// buildNTFSJunctionBuffer builds an MS-FSCC REPARSE_DATA_BUFFER for
// IO_REPARSE_TAG_MOUNT_POINT accepted by FSCTL_SET_REPARSE_POINT.
func buildNTFSJunctionBuffer(substituteName, printName string) ([]byte, error) {
	sub := strings.TrimSpace(substituteName)
	prt := strings.TrimSpace(printName)
	if sub == "" {
		sub = prt
	}
	if sub == "" {
		return nil, errors.New("junction target is empty")
	}
	switch {
	case strings.HasPrefix(sub, `\??\`):
	case strings.HasPrefix(strings.ToUpper(sub), `\\?\UNC\`):
		sub = `\??\UNC\` + sub[8:]
	case strings.HasPrefix(sub, `\\?\`):
		sub = `\??\` + sub[4:]
	case strings.HasPrefix(sub, `\\`):
		sub = `\??\UNC\` + sub[2:]
	default:
		sub = `\??\` + sub
	}
	if prt == "" {
		prt = ntfsCleanWin32Target(sub)
	}
	subBytes := ntfsEncodeUTF16(sub)
	prtBytes := ntfsEncodeUTF16(prt)
	pathBytes := len(subBytes) + 2 + len(prtBytes) + 2
	reparseDataLen := 8 + pathBytes
	total := 8 + reparseDataLen
	if total > ntfsMaxReparseBufferBytes {
		return nil, errors.New("junction target is too long")
	}
	buf := make([]byte, total)
	binary.LittleEndian.PutUint32(buf[0:4], ntfsReparseTagMountPoint)
	binary.LittleEndian.PutUint16(buf[4:6], uint16(reparseDataLen))
	// SubstituteNameOffset = 0
	binary.LittleEndian.PutUint16(buf[10:12], uint16(len(subBytes)))
	binary.LittleEndian.PutUint16(buf[12:14], uint16(len(subBytes)+2))
	binary.LittleEndian.PutUint16(buf[14:16], uint16(len(prtBytes)))
	copy(buf[16:], subBytes)
	copy(buf[16+len(subBytes)+2:], prtBytes)
	return buf, nil
}

// vsEnsureRealStageAncestors verifies every folder on the way from stageRoot
// to filepath.Dir(rel) is a real directory inside stageRoot, never a staged
// junction or symlink that could carry writes onto the host's live system drive.
func vsEnsureRealStageAncestors(stageRoot, rel string) (string, error) {
	clean, err := replSnapRelPath(rel)
	if err != nil {
		return "", err
	}
	parts := strings.Split(clean, `\`)
	cur := strings.TrimRight(stageRoot, `\/`)
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		reparse, isDir, exists, err := vsStageEntryInfo(cur)
		if err != nil {
			return "", err
		}
		if !exists {
			if err := os.Mkdir(cur, 0700); err != nil {
				return "", err
			}
			continue
		}
		if reparse || !isDir {
			return "", fmt.Errorf("cannot place link %s inside %s because an ancestor is a link or file", clean, cur)
		}
	}
	return filepath.Join(cur, parts[len(parts)-1]), nil
}

// vsPrepareStageLinksForRobocopy removes previously staged file symlinks before
// robocopy runs without /SL, so robocopy cannot follow an existing symlink's
// target onto the host's live system volume. Directory junctions and directory
// symlinks are skipped by robocopy /XJ.
func vsPrepareStageLinksForRobocopy(stageRoot, cacheFile string) {
	if stageRoot == "" || cacheFile == "" {
		return
	}
	raw, err := os.ReadFile(cacheFile)
	if err != nil {
		return
	}
	var links []replSnapLink
	if json.Unmarshal(raw, &links) != nil {
		return
	}
	for _, link := range links {
		if link.Kind != "symlink" || link.Dir {
			continue
		}
		dst, err := vsEnsureRealStageAncestors(stageRoot, link.Path)
		if err != nil {
			continue
		}
		reparse, _, exists, err := vsStageEntryInfo(dst)
		if err == nil && exists && reparse {
			_ = vsRemoveStageLinkTarget(dst)
		}
	}
}

// vsApplySnapLinks writes the source's junctions and symbolic links into
// stageRoot, keeping original source target strings so swapSystem moves each
// link cleanly into place on cutover restart.
func vsApplySnapLinks(stageRoot string, links []replSnapLink, cacheFile string) (int, error) {
	if stageRoot == "" {
		return 0, errors.New("stage path is empty")
	}
	vsEnableBackupRestorePrivileges()
	sorted := make([]replSnapLink, 0, len(links))
	wanted := map[string]bool{}
	for _, link := range links {
		clean, err := replSnapRelPath(link.Path)
		if err != nil {
			return 0, err
		}
		link.Path = clean
		key := strings.ToLower(clean)
		if wanted[key] {
			continue
		}
		wanted[key] = true
		sorted = append(sorted, link)
	}
	sort.Slice(sorted, func(i, j int) bool {
		di := strings.Count(sorted[i].Path, `\`)
		dj := strings.Count(sorted[j].Path, `\`)
		if di != dj {
			return di < dj
		}
		return strings.ToLower(sorted[i].Path) < strings.ToLower(sorted[j].Path)
	})
	if cacheFile != "" {
		if raw, err := os.ReadFile(cacheFile); err == nil {
			var previous []replSnapLink
			if json.Unmarshal(raw, &previous) == nil {
				for _, old := range previous {
					if wanted[strings.ToLower(old.Path)] {
						continue
					}
					if dst, err := vsEnsureRealStageAncestors(stageRoot, old.Path); err == nil {
						if reparse, _, exists, err := vsStageEntryInfo(dst); err == nil && exists && reparse {
							_ = vsRemoveStageLinkTarget(dst)
						}
					}
				}
			}
		}
	}
	applied := 0
	var errs []string
	staged := make([]replSnapLink, 0, len(sorted))
	for _, link := range sorted {
		dst, err := vsEnsureRealStageAncestors(stageRoot, link.Path)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		if vsStageLinkMatches(dst, link) {
			applied++
			staged = append(staged, link)
			continue
		}
		if err := vsRemoveStageLinkTarget(dst); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		if err := vsCreateStageLink(dst, link); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		applied++
		staged = append(staged, link)
	}
	if cacheFile != "" {
		_ = os.MkdirAll(filepath.Dir(cacheFile), 0700)
		if raw, err := json.Marshal(staged); err == nil {
			tmp := cacheFile + ".tmp"
			if os.WriteFile(tmp, raw, 0600) == nil {
				_ = os.Rename(tmp, cacheFile)
			}
		}
	}
	if len(errs) > 0 {
		return applied, fmt.Errorf("%d of %d Windows link(s) could not be staged (first: %s)", len(errs), len(sorted), errs[0])
	}
	return applied, nil
}
