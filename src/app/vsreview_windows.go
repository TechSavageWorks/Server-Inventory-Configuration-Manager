package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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
)

// Observations are private to this process and never become a final-copy
// checkpoint. No request supplies a path or a security descriptor.
type vsReviewReport struct {
	ID, Mode, Job, Agent, Source, Status                                   string
	Started                                                                time.Time
	Finished                                                               *time.Time
	Running, Partial, Stale                                                bool
	Checked, Differences, Pending, Unreadable, Eligible, Repaired, Omitted int
	Drives                                                                 map[string]int
	Rows                                                                   []vsFinding
}
type vsFinding struct{ Drive, Path, State, Detail string }
type vsFix struct {
	pair     vsPair
	rel      string
	from, to [32]byte
	identity [3]uint32
}
type vsReview struct {
	mu     sync.Mutex
	report vsReviewReport
	cancel context.CancelFunc
	plan   *vsPlan
	fixes  []vsFix
}

func (v *vsReview) snapshot() vsReviewReport {
	v.mu.Lock()
	defer v.mu.Unlock()
	r := v.report
	r.Drives = map[string]int{}
	for k, n := range v.report.Drives {
		r.Drives[k] = n
	}
	if !r.Running {
		r.Rows = append([]vsFinding(nil), r.Rows...)
	} else {
		r.Rows = nil
	}
	return r
}

func (v *vsReview) record(drive, path, state, detail string, fix *vsFix) {
	v.mu.Lock()
	defer v.mu.Unlock()
	r := &v.report
	r.Checked++
	r.Drives[drive]++
	switch state {
	case "Match":
		return
	case "Pending":
		r.Pending++
	case "Not checked":
		r.Unreadable++
	case "Repaired":
		r.Repaired++
	default:
		r.Differences++
	}
	// Bound the report even if millions of files have not arrived yet.
	if len(r.Rows) >= 500 || len(path) > 1024 {
		r.Omitted++
		r.Partial = true
		return
	}
	if fix != nil {
		v.fixes = append(v.fixes, *fix)
		r.Eligible++
	}
	r.Rows = append(r.Rows, vsFinding{drive, path, state, detail})
}

func vsReviewPending(p vsPair) bool {
	return p.State == "running" || p.LastOK.IsZero() || p.SnapMissed || p.WatchStatus != nil && (p.WatchStatus.Pending != 0 || p.WatchStatus.Mode == "copying")
}
func vsReviewCurrent(old, live *vsPlan) bool {
	if !vsSameTargets(old, live) || old.User != live.User {
		return false
	}
	for i, p := range old.Pairs {
		q := live.Pairs[i]
		if p.LastPass != q.LastPass || p.Journal != q.Journal || p.State != q.State || p.LastOK != q.LastOK || vsReviewPending(p) != vsReviewPending(q) {
			return false
		}
	}
	return true
}

func (a *application) vsReviewRequest(w http.ResponseWriter, action, agent, job, id, confirm string) {
	var result any
	code := http.StatusConflict
	defer func() {
		if result != nil {
			writeJSON(w, code, result)
		}
	}()
	fail := func(msg string) { result = map[string]any{"ok": false, "error": msg} }
	plan := a.vsPlanCopy()
	if plan == nil || agent == "" || job == "" || plan.Job != job || plan.Agent != agent || !vsFilesSystem(plan) {
		fail("Select a saved job with its Windows drive staged as files.")
		return
	}
	cutting := a.vsCuttingOver(plan)
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	prior := a.volsync.review
	var last vsReviewReport
	if prior != nil {
		last = prior.snapshot()
		if last.Agent != agent || last.Job != job || !vsSameTargets(prior.plan, plan) {
			if last.Running {
				fail("A check is running for another job.")
				return
			}
			prior = nil
			last = vsReviewReport{}
		}
	}
	send := func(r vsReviewReport) { code = http.StatusOK; result = map[string]any{"ok": true, "review": r} }
	switch action {
	case "reviewStatus", "reviewCancel":
		if id != "" && last.ID != id {
			fail("The check changed. Reopen the job.")
			return
		}
		if action == "reviewCancel" && id != "" && last.Running {
			prior.cancel()
		}
		if prior != nil && !vsReviewCurrent(prior.plan, plan) {
			last.Stale = true
			last.Eligible = 0
		}
		send(last)
		return
	case "reviewQuick", "reviewFull", "reviewRepair":
	default:
		fail("Unknown verification choice.")
		return
	}
	if cutting || a.volsync.verifying || last.Running || !vsReviewCurrent(plan, a.volsync.plan) {
		fail("The job is changing or another check is running.")
		return
	}
	var fixes []vsFix
	mode := "Quick"
	if action == "reviewFull" {
		mode = "Full"
	}
	if action == "reviewRepair" {
		if prior == nil || last.ID != id || id == "" || confirm != "Repair listed permissions" || last.Partial || last.Stale || last.Eligible == 0 || last.Finished == nil || time.Since(*last.Finished) > 30*time.Minute || !vsReviewCurrent(prior.plan, plan) || a.volsync.running {
			fail("Wait for copying to finish and run a fresh check before repair.")
			return
		}
		fixes = prior.fixes
		mode = "Repair"
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		fail("Could not start verification.")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	v := &vsReview{cancel: cancel, plan: plan, report: vsReviewReport{ID: fmt.Sprintf("%x", nonce), Mode: mode, Job: job, Agent: agent, Source: plan.Source, Started: time.Now().UTC(), Running: true, Status: "In progress", Drives: map[string]int{}}}
	a.volsync.review = v
	send(v.snapshot())
	go v.run(ctx, a, a.volsync.password, fixes)
}

func (v *vsReview) run(ctx context.Context, a *application, password string, fixes []vsFix) {
	defer v.cancel()
	err := func() error {
		closeIPC, e := replConnectIPCShared(v.plan.Source, v.plan.User, password)
		if e != nil {
			return errors.New("Cannot read the source using this job's account.")
		}
		defer closeIPC()
		return vsSecuritySession(func() error {
			if len(fixes) > 0 {
				return v.repair(ctx, a, fixes)
			}
			for _, p := range v.plan.Pairs {
				if p.Dest == "" {
					v.record(p.Letter, "", "Not checked", "No file destination is assigned.", nil)
					continue
				}
				if err := vsGuardPair(p, os.Getenv("SystemDrive")); err != nil {
					v.record(p.Letter, "", "Not checked", "Cannot verify the drive mapping safely.", nil)
					continue
				}
				if err := v.walk(ctx, a, p, ""); err != nil {
					return err
				}
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if a.vsCuttingOver(v.plan) || !vsSameTargets(v.plan, a.vsPlanCopy()) {
				return errors.New("The job changed or cutover began.")
			}
			return v.shares(ctx)
		})
	}()
	live := a.vsPlanCopy()
	v.mu.Lock()
	defer v.mu.Unlock()
	r := &v.report
	now := time.Now().UTC()
	r.Finished = &now
	r.Running = false
	r.Stale = !vsReviewCurrent(v.plan, live)
	switch {
	case ctx.Err() != nil:
		r.Status = "Stopped before completion."
		r.Partial = true
	case err != nil:
		r.Status = err.Error()
		r.Partial = true
	case len(fixes) > 0:
		r.Status = "Repair finished. Run a new check to confirm the current state."
	case r.Stale:
		r.Status = "Copy state changed during this check. Recheck after the pass."
	case r.Unreadable+r.Omitted > 0:
		r.Status = "Incomplete. Review the report."
	case r.Differences+r.Pending > 0:
		r.Status = "Review the findings below."
	default:
		r.Status = "No differences found in the checked items."
	}
	if r.Partial || r.Stale || r.Unreadable > 0 {
		r.Eligible = 0
	}
}

func vsReviewRead(path string) (windows.Handle, windows.ByHandleFileInformation, error) {
	return vsOpenWithSharing(path, false, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
}
func vsReviewKey(h windows.Handle) ([4]string, error) {
	sd, e := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, vsSecurityMask)
	if e != nil {
		return [4]string{}, e
	}
	return vsDescriptorKey(sd)
}
func vsReviewHash(k [4]string) [32]byte {
	h := sha256.New()
	for _, s := range k {
		fmt.Fprintf(h, "%d:", len(s))
		h.Write([]byte(s))
	}
	var result [32]byte
	copy(result[:], h.Sum(nil))
	return result
}
func vsReviewIdentity(i windows.ByHandleFileInformation) [3]uint32 {
	return [3]uint32{i.VolumeSerialNumber, i.FileIndexHigh, i.FileIndexLow}
}
func vsReviewSource(plan *vsPlan, p vsPair, rel string) string {
	return filepath.Join(`\\`+plan.Source+`\`+p.Letter+`$\`, rel)
}
func vsReviewDiff(x, y [4]string) string {
	var diffs []string
	for i, label := range []string{"owner", "group", "access and inheritance", "auditing and inheritance"} {
		if x[i] != y[i] {
			diffs = append(diffs, label)
		}
	}
	return strings.Join(diffs, ", ")
}

func (v *vsReview) compare(p vsPair, rel string) bool {
	from, to := vsReviewSource(v.plan, p, rel), filepath.Join(p.Dest, rel)
	state := "Different"
	if vsReviewPending(p) {
		state = "Pending"
	}
	s, si, e := vsReviewRead(from)
	if e != nil {
		v.record(p.Letter, rel, "Not checked", "Cannot read source permissions.", nil)
		return false
	}
	defer windows.CloseHandle(s)
	d, di, e := vsReviewRead(to)
	if e != nil {
		if errors.Is(e, windows.ERROR_FILE_NOT_FOUND) || errors.Is(e, windows.ERROR_PATH_NOT_FOUND) {
			v.record(p.Letter, rel, state, "Missing destination item or tree.", nil)
		} else {
			v.record(p.Letter, rel, "Not checked", "Cannot read destination permissions.", nil)
		}
		return false
	}
	defer windows.CloseHandle(d)
	const kind = windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT
	if si.FileAttributes&kind != di.FileAttributes&kind {
		v.record(p.Letter, rel, state, "File, folder or link type differs.", nil)
		return false
	}
	dir := si.FileAttributes&kind == windows.FILE_ATTRIBUTE_DIRECTORY
	x, e1 := vsReviewKey(s)
	y, e2 := vsReviewKey(d)
	if e1 != nil || e2 != nil {
		v.record(p.Letter, rel, "Not checked", "Cannot read owner, access or auditing.", nil)
		return dir
	}
	if x == y {
		v.record(p.Letter, rel, "Match", "", nil)
		return dir
	}
	detail := vsReviewDiff(x, y)
	var fix *vsFix
	if state == "Different" && di.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 && (dir || di.NumberOfLinks == 1) && p.State == "done" {
		fix = &vsFix{p, rel, vsReviewHash(x), vsReviewHash(y), vsReviewIdentity(di)}
		detail += " (eligible for repair)"
	}
	v.record(p.Letter, rel, state, detail, fix)
	return dir
}

func (v *vsReview) walk(ctx context.Context, a *application, p vsPair, rel string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !v.compare(p, rel) || v.report.Mode == "Quick" {
		return nil
	}
	a.volsync.mu.Lock()
	same := vsSameTargets(v.plan, a.volsync.plan) && !a.volsync.verifying
	a.volsync.mu.Unlock()
	if !same || a.vsCuttingOver(v.plan) {
		return errors.New("The job changed or cutover began.")
	}
	dir, e := os.Open(vsReviewSource(v.plan, p, rel))
	if e != nil {
		v.record(p.Letter, rel, "Not checked", "Cannot list the source folder.", nil)
		return nil
	}
	defer dir.Close()
	for {
		entries, e := dir.ReadDir(128)
		for _, entry := range entries {
			name := entry.Name()
			switch strings.ToLower(name) {
			case "system volume information", "$recycle.bin", "pagefile.sys", "hiberfil.sys", "swapfile.sys":
				continue
			}
			child := filepath.Join(rel, name)
			if p.System && vsIsSystemExcludedPath(child) {
				continue
			}
			if err := v.walk(ctx, a, p, child); err != nil {
				return err
			}
		}
		if e != nil {
			if e != io.EOF {
				v.record(p.Letter, rel, "Not checked", "Folder listing incomplete.", nil)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
}
