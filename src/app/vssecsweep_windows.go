package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Rule 301: the comparison of every item's security from the old server's
// agent in bulk. The agent reads every item's security on its own drive (a
// local read, no network open per item; no PowerShell, rule 35) and sends
// one line per folder: the folder's hash and one hash over its other items.
// This computer reads its copy the same way and compares line by line; only
// a folder whose items differ is listed item by item, and only an item that
// differs is opened over the network, fixed exactly and checked again.

// vsSecHashRequest asks the agent for a drive's lines ("sechashes"), or with
// Detail for one folder's items.
type vsSecHashRequest struct {
	Drive  string `json:"drive"`
	System bool   `json:"system,omitempty"`
	Folder string `json:"folder,omitempty"`
	Detail bool   `json:"detail,omitempty"`
	// Folders asks for the folders alone, for the check after the last copy.
	Folders bool `json:"foldersOnly,omitempty"`
}

// vsSecLine is one line of the stream: a header (V), a folder, or the end.
type vsSecLine struct {
	vsSecFolder
	Start bool `json:"start,omitempty"`
	End   bool `json:"end,omitempty"`
	V     int  `json:"v,omitempty"`
	// Only says that the folders alone follow; an older agent leaves it out
	// and lists every item.
	Only    bool   `json:"only,omitempty"`
	Folders int64  `json:"folders,omitempty"`
	Files   int64  `json:"files,omitempty"`
	Error   string `json:"error,omitempty"`
}

// vsSecDetail is one folder's items.
type vsSecDetail struct {
	V     int         `json:"v"`
	H     string      `json:"h"`
	Files []vsSecFile `json:"files"`
	Error string      `json:"error,omitempty"`
}

func init() {
	vsSecHashHandler = vsServeSecHashes
}

// vsSecReadFolder reads a folder's own hash and its items' hashes: every
// entry that is not a folder to walk into (files, and links, which are not
// followed), and the names of the folders to walk into.
func vsSecReadFolder(root, rel string, system bool) (own string, files []vsSecFile, dirs []string, err error) {
	path := filepath.Join(root, rel)
	h, _, err := vsOpenItem(root, rel, false, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
	if err != nil {
		return "", nil, nil, err
	}
	own = vsSDHashOfHandle(h)
	windows.CloseHandle(h)
	entries, err := os.ReadDir(path)
	if err != nil {
		return own, nil, nil, err
	}
	const kind = windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT
	for _, e := range entries {
		child := filepath.Join(rel, e.Name())
		if vsSecWalkSkip(e.Name(), child, system) {
			continue
		}
		eh, info, oerr := vsOpenWithSharing(filepath.Join(root, child), false, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
		if oerr != nil {
			if vsGone(oerr) {
				continue
			}
			files = append(files, vsSecFile{N: e.Name(), H: "!" + oerr.Error()})
			continue
		}
		hash := vsSDHashOfHandle(eh)
		windows.CloseHandle(eh)
		if info.FileAttributes&kind == windows.FILE_ATTRIBUTE_DIRECTORY {
			dirs = append(dirs, e.Name())
			continue
		}
		files = append(files, vsSecFile{N: e.Name(), H: hash})
	}
	return own, files, dirs, nil
}

// vsSecReadOwn reads one item's own hash and whether it is a folder or link.
func vsSecReadOwn(root, rel string) (own string, attrs uint32, err error) {
	h, info, err := vsOpenItem(root, rel, false, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
	if err != nil {
		return "", 0, err
	}
	defer windows.CloseHandle(h)
	return vsSDHashOfHandle(h), info.FileAttributes & (windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT), nil
}

// vsSecReadFolderOnly reads a folder's own hash and the names of the folders
// in it, without opening its files. A link has a hash and nothing in it.
func vsSecReadFolderOnly(root, rel string, system bool) (own string, attrs uint32, dirs []string, err error) {
	if own, attrs, err = vsSecReadOwn(root, rel); err != nil || attrs != windows.FILE_ATTRIBUTE_DIRECTORY {
		return own, attrs, nil, err
	}
	entries, err := os.ReadDir(filepath.Join(root, rel))
	for _, e := range entries {
		if child := filepath.Join(rel, e.Name()); e.IsDir() && !vsNTFSOwn(child) && !vsSecWalkSkip(e.Name(), child, system) {
			dirs = append(dirs, e.Name())
		}
	}
	return own, attrs, dirs, err
}

// vsServeSecHashes is the agent's side.
func vsServeSecHashes(w http.ResponseWriter, r *http.Request) {
	var req vsSecHashRequest
	if r.Method != http.MethodPost || json.NewDecoder(io.LimitReader(r.Body, 65536)).Decode(&req) != nil || !replSnapDrive.MatchString(req.Drive) || !vsSecSafeRel(req.Folder) {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return
	}
	root := strings.ToUpper(req.Drive) + `:\`
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	out := bufio.NewWriterSize(w, 64<<10)
	enc := json.NewEncoder(out)
	flush := func() {
		_ = out.Flush()
		if flusher != nil {
			flusher.Flush()
		}
	}
	_ = vsSecuritySession(func() error {
		if req.Detail {
			own, files, _, err := vsSecReadFolder(root, req.Folder, req.System)
			d := vsSecDetail{V: vsSecHashVersion, H: own, Files: files}
			if err != nil {
				d.Error = err.Error()
			}
			_ = enc.Encode(d)
			flush()
			return nil
		}
		_ = enc.Encode(vsSecLine{Start: true, V: vsSecHashVersion, Only: req.Folders})
		flush()
		var folders, items int64
		last := time.Now()
		var walk func(rel string) error
		walk = func(rel string) error {
			if err := r.Context().Err(); err != nil {
				return err
			}
			var own string
			var files []vsSecFile
			var dirs []string
			var err error
			if req.Folders {
				own, _, dirs, err = vsSecReadFolderOnly(root, rel, req.System)
			} else {
				own, files, dirs, err = vsSecReadFolder(root, rel, req.System)
			}
			line := vsSecLine{vsSecFolder: vsSecFolder{P: rel, H: own, F: vsSecFilesAgg(files), N: len(files)}}
			if err != nil {
				if vsGone(err) && rel != "" {
					return nil
				}
				line.vsSecFolder = vsSecFolder{P: rel, E: err.Error()}
			}
			folders++
			items += int64(len(files))
			if err := enc.Encode(line); err != nil {
				return err
			}
			if time.Since(last) >= time.Second {
				last = time.Now()
				flush()
			}
			for _, d := range dirs {
				if err := walk(filepath.Join(rel, d)); err != nil {
					return err
				}
			}
			return nil
		}
		end := vsSecLine{End: true, V: vsSecHashVersion}
		if err := walk(req.Folder); err != nil {
			end.Error = err.Error()
		}
		end.Folders, end.Files = folders, items
		_ = enc.Encode(end)
		flush()
		return nil
	})
}

// vsSecHashClient is the agent client's side.
type vsSecHashClient interface {
	secHashes(ctx context.Context, req vsSecHashRequest, line func(vsSecLine) error) error
	secHashDetail(ctx context.Context, req vsSecHashRequest) (vsSecDetail, error)
}

func (c *replAgentClient) secHashes(ctx context.Context, req vsSecHashRequest, line func(vsSecLine) error) error {
	req.Detail = false
	resp, err := c.snapPost(ctx, "sechashes", req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(bufio.NewReaderSize(resp.Body, 256<<10))
	for {
		var l vsSecLine
		if err := dec.Decode(&l); err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("the old server's list of permissions ended early")
			}
			return err
		}
		if err := line(l); err != nil {
			return err
		}
		if l.End {
			return nil
		}
	}
}

func (c *replAgentClient) secHashDetail(ctx context.Context, req vsSecHashRequest) (vsSecDetail, error) {
	req.Detail = true
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	resp, err := c.snapPost(ctx, "sechashes", req)
	if err != nil {
		return vsSecDetail{}, err
	}
	defer resp.Body.Close()
	var d vsSecDetail
	err = json.NewDecoder(io.LimitReader(resp.Body, 512<<20)).Decode(&d)
	return d, err
}

// vsSecSweepHashes compares one drive in bulk. Every difference is fixed
// over the network (vsCheckItem) and what still differs is returned. It
// must run inside vsSecuritySession with the old server's IPC$ connected.
func vsSecSweepHashes(ctx context.Context, client vsSecHashClient, p vsPair, source string, problems func(vsTreeProblem) bool) (folders, files int64, err error) {
	meter := vsMeterOf(ctx)
	version := 0
	tooMany := false
	check := func(rel string) {
		_, fixed, kind, cerr := vsCheckItem(p, source, rel)
		if fixed {
			meter.Fixed()
		}
		if cerr != nil && kind != "vanished" && kind != "new" && !tooMany {
			if !problems(vsTreeProblem{Rel: rel, Kind: kind, Err: cerr}) {
				tooMany = true
			}
		}
	}
	var endSeen bool
	err = client.secHashes(ctx, vsSecHashRequest{Drive: p.Letter, System: p.System}, func(l vsSecLine) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch {
		case l.Start:
			version = l.V
			if version != vsSecHashVersion {
				return fmt.Errorf("the old server's agent lists permissions differently (version %d, this computer %d); update it", l.V, vsSecHashVersion)
			}
			return nil
		case l.End:
			endSeen = true
			if l.Error != "" {
				return errors.New("the old server stopped listing permissions: " + l.Error)
			}
			return nil
		}
		if version == 0 {
			return errors.New("the old server's agent did not say how it lists permissions")
		}
		if tooMany {
			return errLcTooMany
		}
		rel := l.P
		if l.E != "" {
			check(rel) // the old server could not read it: compare it over the network
			return nil
		}
		own, local, _, lerr := vsSecReadFolder(p.Dest, rel, p.System)
		folders++
		files += int64(l.N)
		meter.Tick(true)
		for i := 0; i < l.N; i++ {
			meter.Tick(false)
		}
		if lerr != nil {
			if vsGone(lerr) {
				return nil // not copied: the copy check's part
			}
			check(rel)
			return nil
		}
		ownDiff, itemsDiff := vsSecFolderVerdict(l.vsSecFolder, vsSecFolder{P: rel, H: own, F: vsSecFilesAgg(local)})
		if ownDiff || strings.HasPrefix(own, "!") { // not read on this side
			check(rel)
		}
		if itemsDiff {
			d, derr := client.secHashDetail(ctx, vsSecHashRequest{Drive: p.Letter, System: p.System, Folder: rel})
			if derr != nil {
				return derr
			}
			if d.Error != "" {
				// Compare every item of this folder over the network.
				for _, f := range local {
					check(filepath.Join(rel, f.N))
				}
				return nil
			}
			differ, _ := vsSecFileDiffs(d.Files, local)
			for _, name := range differ {
				check(filepath.Join(rel, name))
			}
		}
		return nil
	})
	if err == nil && !endSeen {
		err = errors.New("the old server's list of permissions ended early")
	}
	if tooMany && (err == nil || errors.Is(err, errLcTooMany)) {
		return folders, files, errLcTooMany
	}
	return folders, files, err
}

// errVSSecOnly: the agent is older than the list of folders alone.
var errVSSecOnly = errors.New("the old server's agent can't list the folders alone; update it")

// vsSecFolderHashes compares every folder's own security in bulk: the agent
// reads the old server's folders on its own drive, this computer reads its
// copy, and only a folder that differs is opened over the network, fixed and
// read again (rule 722). found gets what vsCheckTreeCollect would give it for
// the same folders. The same session as vsSecSweepHashes is needed.
func vsSecFolderHashes(ctx context.Context, client vsSecHashClient, p vsPair, source string, count *int, found func(vsTreeProblem) bool) error {
	meter := vsMeterOf(ctx)
	started, ended := false, false
	err := client.secHashes(ctx, vsSecHashRequest{Drive: p.Letter, System: p.System, Folders: true}, func(l vsSecLine) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch {
		case l.Start:
			if !l.Only || l.V != vsSecHashVersion {
				return errVSSecOnly
			}
			started = true
			return nil
		case l.End:
			ended = true
			if l.Error != "" {
				return errors.New("the old server stopped listing permissions: " + l.Error)
			}
			return nil
		case !started:
			return errVSSecOnly
		}
		if l.E != "" {
			// Nothing below it was listed either.
			return vsCheckTreeCollect(vsWithFoldersOnly(ctx), p, source, l.P, count, found)
		}
		own, attrs, err := vsSecReadOwn(p.Dest, l.P)
		if err == nil && own == l.H && !strings.HasPrefix(own, "!") && attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
			*count++
			meter.Tick(true)
			return nil
		}
		_, fixed, kind, err := vsCheckItem(p, source, l.P)
		if fixed {
			meter.Fixed()
		}
		if err != nil {
			if !found(vsTreeProblem{Rel: l.P, Kind: kind, Err: err}) {
				return errLcTooMany
			}
			return nil
		}
		*count++
		meter.Tick(true)
		return nil
	})
	if err == nil && !ended {
		err = errors.New("the old server's list of permissions ended early")
	}
	return err
}

// vsSecFolders compares every folder's own security, in bulk when the old
// server's agent can, otherwise over the network.
func (a *application) vsSecFolders(ctx context.Context, p vsPair, source string, count *int, found func(vsTreeProblem) bool) error {
	if raw, _ := a.vsSnapReader(); raw != nil {
		if client, ok := raw.(vsSecHashClient); ok {
			var problems []vsTreeProblem
			n := 0
			err := vsSecFolderHashes(ctx, client, p, source, &n, func(pr vsTreeProblem) bool {
				problems = append(problems, pr)
				return len(problems) <= cfMaxFindings
			})
			if err == nil || errors.Is(err, errLcTooMany) || ctx.Err() != nil {
				*count += n
				for _, pr := range problems {
					if !found(pr) {
						return errLcTooMany
					}
				}
				return err
			}
			a.vsLog("Permissions on %s: the folders are read over the network, because their list failed: %v.", strings.ToUpper(p.Letter)+":", err)
		}
	}
	return vsCheckTreeCollect(vsWithFoldersOnly(ctx), p, source, "", count, found)
}

// secSweep compares every item's security on one drive while the old
// server still runs (rule 301): from the agent's bulk list when it can send
// one, otherwise by reading every item over the network. Differences are
// fixed as they are found; the record (vsPair.SecSweep) keeps the journal
// position read before it began and what still differs, so the cutover
// checks only every folder, what the journal names after it and those.
// It must run inside vsSecuritySession with the old server's IPC$ connected.
func (a *application) secSweep(ctx context.Context, p vsPair, source string) (vsSecSweep, []vsTreeProblem, error) {
	links := a.vsRobocopyLinks()
	rec := vsSecSweep{At: time.Now().UTC(), Through: a.vsJournalMark(ctx, source, p, links)}
	var problems []vsTreeProblem
	found := func(pr vsTreeProblem) bool {
		problems = append(problems, pr)
		return len(problems) <= vsSecSweepLeftMax
	}
	var err error
	used := false
	if raw, _ := a.vsSnapReader(); raw != nil {
		if client, ok := raw.(vsSecHashClient); ok {
			var folders, files int64
			folders, files, err = vsSecSweepHashes(ctx, client, p, source, found)
			rec.Folders, rec.Files, rec.Method = folders, files, "hashes"
			used = err == nil || errors.Is(err, errLcTooMany) || ctx.Err() != nil
			if !used {
				a.vsLog("Permissions on %s: the old server's agent could not list every item's permissions (%v); reading every item over the network instead.", strings.ToUpper(p.Letter)+":", err)
				problems, err = nil, nil
			}
		}
	}
	if !used {
		n := 0
		meter := vsMeterOf(ctx)
		before := meter.Count()
		err = vsCheckTreeCollect(ctx, p, source, "", &n, found)
		rec.Method, rec.Files = "network", meter.Count()-before
		if rec.Files <= 0 {
			rec.Files = int64(n)
		}
	}
	rec.Fixed = vsMeterOf(ctx).FixedCount()
	switch {
	case errors.Is(err, errLcTooMany):
		rec.Error = fmt.Sprintf("more than %d items still differ", vsSecSweepLeftMax)
	case err != nil:
		rec.Error = err.Error()
	default:
		rec.Complete = true
		for _, pr := range problems {
			rec.Left = append(rec.Left, pr.Rel)
		}
	}
	a.vsSetPair(p.Letter, func(q *vsPair) {
		if q.Dest == p.Dest {
			r := rec
			q.SecSweep = &r
		}
	})
	if errors.Is(err, errLcTooMany) {
		return rec, problems, errLcTooMany
	}
	return rec, problems, err
}

// vsSecSweepRunning keeps one background sweep per drive.
var vsSecSweepRunning = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// vsSecSweepKick starts a background comparison of every item's security
// on a drive when one is due, the drive copies are idle between passes and
// no cutover runs (rule 301). It reads and fixes only this computer's copy.
func (a *application) vsSecSweepKick(letter string) {
	go a.vsSecSweepRun(letter, false)
}

// vsSecSweepRun is the background comparison itself; it returns when it is
// done (false when it did not run). force runs it even when the last one
// is not yet a day old (Check before cutover, rule 306); it still needs a
// complete pass and no cutover.
func (a *application) vsSecSweepRun(letter string, force bool) bool {
	L := strings.ToUpper(letter)
	vsSecSweepRunning.Lock()
	if vsSecSweepRunning.m[L] {
		vsSecSweepRunning.Unlock()
		return false
	}
	vsSecSweepRunning.m[L] = true
	vsSecSweepRunning.Unlock()
	ran := false
	func() {
		defer func() {
			vsSecSweepRunning.Lock()
			delete(vsSecSweepRunning.m, L)
			vsSecSweepRunning.Unlock()
		}()
		if running, _ := a.livecut.Running(); running {
			return
		}
		plan := a.vsPlanCopy()
		p, ok := vsPairOf(plan, L)
		if plan == nil || !ok || p.Dest == "" || !strings.EqualFold(p.FileSystem, "NTFS") || p.LastOK.IsZero() || p.StagePending {
			return
		}
		if !force && !vsSecSweepDue(p, time.Now()) {
			return
		}
		ran = true
		a.volsync.mu.Lock()
		password := a.volsync.password
		a.volsync.mu.Unlock()
		closeIPC, err := a.volsync.signIns.Connect(plan.Source, plan.User, password, time.Now(), replConnectIPCShared)
		if err != nil {
			return
		}
		defer closeIPC()
		ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
		defer cancel()
		source := `\\` + plan.Source + `\` + p.Letter + `$\`
		meter := &vsCheckMeter{Letter: L, Log: func(line string) { a.vsLog("%s", line) }}
		meter.Start()
		a.vsLog("Permissions on %s: comparing every item's ownership, access and auditing with the old server in the background.", L+":")
		_ = vsSecuritySession(func() error {
			rec, problems, err := a.secSweep(vsWithMeter(ctx, meter), p, source)
			meter.SetLeft(len(rec.Left))
			for i, pr := range problems {
				if i >= 10 {
					break
				}
				a.vsLog("Permissions on %s: still differs after the automatic fix: %s: %v", L+":", vmNonEmpty(pr.Rel, "the drive's top folder"), pr.Err)
			}
			if err != nil {
				a.vsLog("Permissions on %s: the background comparison did not finish (%v); the cutover compares every item.", L+":", err)
				return nil
			}
			a.vsLog("Permissions on %s: %s (%s).", L+":", meter.Summary(time.Now()), rec.Method)
			return nil
		})
	}()
	return ran
}

// vsSecCutoverSet works out what the cutover's permission check of one
// drive covers (rule 301). With a usable comparison from before and a
// journal that reads from its position: every folder (folders true) plus
// the journal's paths, the remembered differences and rels. Otherwise
// sweep is true: compare every item again (in bulk when the agent can).
func (a *application) vsSecCutoverSet(ctx context.Context, plan *vsPlan, p vsPair, source string, rels []string) (set []string, folders, sweep bool, why string) {
	links := a.vsRobocopyLinks()
	dest, err := vsFileIdentity(p.Dest)
	scope := ""
	if err == nil {
		scope = vsJournalScope(plan, source, p, dest, links)
	}
	if ok, w := vsSecSweepUsable(p, scope); !ok {
		return nil, false, true, w
	}
	raw, w := a.vsSnapReader()
	reader, ok := raw.(vsFinalJournalReader)
	if !ok {
		if w == "" {
			w = "the old server's agent cannot read its change journal"
		}
		return nil, false, true, w
	}
	reply, err := reader.fileJournalFinal(ctx, vsJournalRequest{Drive: p.Letter, Since: p.SecSweep.Through})
	if err != nil {
		return nil, false, true, "the old server's change journal could not be read: " + err.Error()
	}
	if ok, w := vsFinalReplyCheck(p.SecSweep.Through, reply); !ok {
		return nil, false, true, w
	}
	if !reply.Final || !reply.Incremental && reply.Why != "" {
		return nil, false, true, "the old server's change journal could not list every change since every item was compared"
	}
	paths, err := vsSecJournalPaths(reply.Changes, p.System, vsFinalChangeLimit)
	if err != nil {
		return nil, false, true, err.Error()
	}
	a.vsLog("Permissions on %s: %d paths changed since every item was compared at %s (%d of them permission changes).", strings.ToUpper(p.Letter)+":", len(paths), uiClock(p.SecSweep.At), vsSecSecurityOnly(reply.Changes))
	return vsSecCheckSet(paths, p.SecSweep.Left, rels), true, false, ""
}

// vsServiceFolders reads, through Remote Registry, the program folder of
// each named service on the old server ("d:\apps\billing\"), leaving out
// services that run from Windows' own folders (rule 301 classification).
func vsServiceFolders(host string, names []string) map[string]string {
	out := map[string]string{}
	if host == "" || len(names) == 0 {
		return out
	}
	k, err := replOpenRemoteHKLM(host)
	if err != nil {
		return out
	}
	defer k.Close()
	for _, n := range names {
		if image, ok := vsReadServiceImage(k, n); ok {
			if dir := vsServiceFolderOf(image); dir != "" {
				out[dir] = n
			}
		}
	}
	return out
}

func replOpenRemoteHKLM(host string) (registry.Key, error) {
	return registry.OpenRemoteKey(host, registry.LOCAL_MACHINE)
}

func vsReadServiceImage(hklm registry.Key, name string) (string, bool) {
	if strings.ContainsAny(name, `\/`) {
		return "", false
	}
	k, err := registry.OpenKey(hklm, `SYSTEM\CurrentControlSet\Services\`+name, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("ImagePath")
	return v, err == nil && v != ""
}
