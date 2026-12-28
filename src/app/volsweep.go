package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The read sweep after the restart (rule 294, the cutover's default
// verification "after"): the moved server's agent reads every file of the
// copied drives once, in the background, and reports any it cannot read.
// The old server is off by then, so this is not a comparison: the
// comparison of what changed was made during the downtime, and a full
// comparison is the "before" (or "downtime") choice. The after-cutover
// checks start it ("readsweep" with start) and show vsSweepCheck.
//
// Only a file that came with the copy and cannot be read counts as
// unreadable (rule 432): not one that Windows or a program made on the moved
// server, and not one that a running program holds open.

type vsSweepRequest struct {
	Start  bool     `json:"start,omitempty"`
	Drives []string `json:"drives,omitempty"`
}

type vsSweepStatus struct {
	State      string   `json:"state"` // idle, running, done, failed
	Drives     []string `json:"drives,omitempty"`
	Files      int64    `json:"files"`
	Bytes      int64    `json:"bytes"`
	Unreadable int64    `json:"unreadable"`
	Samples    []string `json:"samples,omitempty"`
	// InUse counts copied files that a program on this server holds open for
	// itself, so they were not read; Open names some of them (rule 432).
	InUse      int64     `json:"inUse,omitempty"`
	Open       []string  `json:"open,omitempty"`
	StartedAt  time.Time `json:"startedAt,omitempty"`
	FinishedAt time.Time `json:"finishedAt,omitempty"`
	Error      string    `json:"error,omitempty"`
}

var vsSweeper = struct {
	sync.Mutex
	status vsSweepStatus
}{status: vsSweepStatus{State: "idle"}}

// vsSweepRoot is where a drive's files are read; tests replace it.
var vsSweepRoot = func(drive string) string { return strings.ToUpper(drive) + `:\` }

// What differs on Windows (volsweep_windows.go).
var (
	vsSweepOpen    = os.Open
	vsSweepInUse   = func(error) bool { return false }
	vsSweepCreated = func(fs.DirEntry) time.Time { return time.Time{} }
)

// vsSweepMovedAt is when the copy this server started from was finished, as
// the target wrote it into the copy; empty on any other server.
var vsSweepMovedAt atomic.Value

// vsSweepNew says that a file was made on this server after the move, so it
// is not one of the copied files. A time in the future proves nothing.
func vsSweepNew(created, moved, now time.Time) bool {
	return !moved.IsZero() && !created.IsZero() && created.After(moved) && !created.After(now)
}

var vsSweepHandler http.HandlerFunc = vsServeSweep

func vsServeSweep(w http.ResponseWriter, r *http.Request) {
	var req vsSweepRequest
	if r.Method != http.MethodPost || json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return
	}
	for _, d := range req.Drives {
		if !replSnapDrive.MatchString(d) {
			vmReceiverError(w, http.StatusBadRequest, "invalid drive")
			return
		}
	}
	st := vsSweepStart(req)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

// vsSweepStart starts a sweep when asked and none runs, and answers the
// current status.
func vsSweepStart(req vsSweepRequest) vsSweepStatus {
	vsSweeper.Lock()
	defer vsSweeper.Unlock()
	if req.Start && vsSweeper.status.State != "running" && len(req.Drives) > 0 {
		vsSweeper.status = vsSweepStatus{State: "running", Drives: req.Drives, StartedAt: time.Now().UTC()}
		go vsSweepRun(context.Background(), req.Drives)
	}
	return vsSweepCopy(vsSweeper.status)
}

func vsSweepCopy(s vsSweepStatus) vsSweepStatus {
	s.Drives = append([]string(nil), s.Drives...)
	s.Samples = append([]string(nil), s.Samples...)
	s.Open = append([]string(nil), s.Open...)
	return s
}

func vsSweepRun(ctx context.Context, drives []string) {
	buf := make([]byte, 1<<20)
	moved, _ := vsSweepMovedAt.Load().(time.Time)
	note := func(rel string, err error) {
		vsSweeper.Lock()
		vsSweeper.status.Unreadable++
		if len(vsSweeper.status.Samples) < 20 {
			vsSweeper.status.Samples = append(vsSweeper.status.Samples, rel+": "+err.Error())
		}
		vsSweeper.Unlock()
	}
	// failed sorts out why a file could not be read.
	failed := func(path string, made bool, err error) {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// Removed on this server since its folder was listed.
		case made && (vsSweepInUse(err) || errors.Is(err, fs.ErrPermission)):
		case vsSweepInUse(err):
			vsSweeper.Lock()
			vsSweeper.status.InUse++
			if len(vsSweeper.status.Open) < 20 {
				vsSweeper.status.Open = append(vsSweeper.status.Open, path)
			}
			vsSweeper.Unlock()
		default:
			note(path, err)
		}
	}
	for _, d := range drives {
		root := vsSweepRoot(d)
		err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				note(path, err)
				if e != nil && e.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			name := strings.ToLower(e.Name())
			if e.IsDir() {
				if name == "system volume information" || name == "$recycle.bin" {
					return fs.SkipDir
				}
				return nil
			}
			if !e.Type().IsRegular() || name == "pagefile.sys" || name == "hiberfil.sys" || name == "swapfile.sys" {
				return nil
			}
			made := vsSweepNew(vsSweepCreated(e), moved, time.Now())
			f, err := vsSweepOpen(path)
			if err != nil {
				failed(path, made, err)
				return nil
			}
			n, err := io.CopyBuffer(io.Discard, f, buf)
			f.Close()
			if err != nil {
				failed(path, made, err)
				return nil
			}
			if made {
				return nil
			}
			vsSweeper.Lock()
			vsSweeper.status.Files++
			vsSweeper.status.Bytes += n
			vsSweeper.Unlock()
			return nil
		})
		if err != nil && ctx.Err() == nil {
			vsSweeper.Lock()
			vsSweeper.status.State, vsSweeper.status.Error, vsSweeper.status.FinishedAt = "failed", err.Error(), time.Now().UTC()
			vsSweeper.Unlock()
			return
		}
	}
	vsSweeper.Lock()
	vsSweeper.status.State, vsSweeper.status.FinishedAt = "done", time.Now().UTC()
	vsSweeper.Unlock()
}

// ReadSweep asks the agent to start, or report, the read sweep.
func (c *replAgentClient) ReadSweep(ctx context.Context, req vsSweepRequest) (vsSweepStatus, error) {
	r, err := c.snapPost(ctx, "readsweep", req)
	if err != nil {
		return vsSweepStatus{}, err
	}
	defer r.Body.Close()
	var out vsSweepStatus
	err = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&out)
	return out, err
}

// vsSweepCheck says in plain words what the read sweep found: state is
// pass, warn, fail or running.
func vsSweepCheck(st vsSweepStatus) (state, text string) {
	switch st.State {
	case "running":
		return "running", fmt.Sprintf("Reading every copied file on %s: %d files (%s) read so far.", strings.Join(lcUpperLetters(st.Drives), ", "), st.Files, vmFormatBytes(st.Bytes))
	case "failed":
		return "fail", "The read of every copied file stopped: " + st.Error + ". Check the drive, then start the check again."
	case "done":
		if st.Unreadable > 0 {
			text := fmt.Sprintf("%d of the copied files could not be read on this server", st.Unreadable)
			if n := len(st.Samples); n > 0 {
				if n > 3 {
					n = 3
				}
				text += " (" + strings.Join(st.Samples[:n], "; ") + ")"
			}
			return "fail", text + ". Copy those files again from a backup or the old server."
		}
		if st.InUse > 0 {
			open := fmt.Sprintf("%d copied files are", st.InUse)
			if st.InUse == 1 {
				open = "1 copied file is"
			}
			if n := len(st.Open); n > 0 {
				if n > 3 {
					n = 3
				}
				open += " in use by a program on this server (" + strings.Join(st.Open[:n], "; ")
				if int64(n) < st.InUse {
					open += "; ..."
				}
				open += ")"
			} else {
				open += " in use by a program on this server"
			}
			drives := strings.Join(lcUpperLetters(st.Drives), ", ")
			if st.Files == 0 {
				return "warn", "No file on " + drives + " was read: " + open + ". Nothing has to be copied again. Close the program and choose Check again to read them."
			}
			return "pass", fmt.Sprintf("Every other copied file on %s was read: %d files, %s. %s and could not be read at the same time; nothing has to be copied again.", drives, st.Files, vmFormatBytes(st.Bytes), open)
		}
		return "pass", fmt.Sprintf("Every copied file on %s was read: %d files, %s.", strings.Join(lcUpperLetters(st.Drives), ", "), st.Files, vmFormatBytes(st.Bytes))
	}
	return "warn", "The copied files have not been read on this server yet."
}

// lcUpperLetters names drives as "D:", "E:".
func lcUpperLetters(letters []string) []string {
	out := make([]string, len(letters))
	for i, l := range letters {
		out[i] = strings.ToUpper(strings.TrimSuffix(l, ":")) + ":"
	}
	return out
}
