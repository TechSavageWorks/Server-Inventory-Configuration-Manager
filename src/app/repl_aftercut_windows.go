//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// handleReplAfterCut runs the after-cutover checks of one job (rule 258)
// and answers with their rows. It only reads.
func (a *application) handleReplAfterCut(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Agent string `json:"agent"`
		Job   string `json:"job"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	record, ok := console.Record(input.Agent)
	if !ok {
		a.replFail(response, http.StatusBadRequest, "That server is not in this console's list.")
		return
	}
	var spec replJobSpec
	rows, _ := console.Rows()
	for _, row := range rows {
		if row.ID != input.Agent {
			continue
		}
		for _, view := range row.Live.Jobs {
			if view.Spec.ID == input.Job {
				spec = view.Spec
			}
		}
	}
	ctx, cancel := context.WithTimeout(request.Context(), 90*time.Second)
	defer cancel()
	facts := a.acGather(ctx, console, record, spec)
	checks := acEvaluate(facts, spec.StopServices)
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "checks": checks, "checkedAt": time.Now().UTC()})
}

func (a *application) acGather(ctx context.Context, console *replConsole, record replAgentRecord, spec replJobSpec) acFacts {
	f := acFacts{Expected: record.Name, Address: record.Address}
	if want := acLoadDrives(console.path)[record.ID]; len(want) > 0 {
		f.Want = want
	}
	host := record.Address
	if h, _, err := net.SplitHostPort(record.Address); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if net.ParseIP(host) == nil && f.Expected == "" {
		f.Expected = host
	}
	if net.ParseIP(host) != nil {
		f.AgentIPs = []string{host}
	} else if addrs, err := net.DefaultResolver.LookupHost(ctx, host); err == nil {
		f.AgentIPs = addrs
	}
	if client, err := console.Client(record.ID); err != nil {
		f.AnswerErr = err.Error()
	} else {
		hctx, hcancel := context.WithTimeout(ctx, 15*time.Second)
		hello, err := client.Hello(hctx)
		hcancel()
		if err != nil {
			f.AnswerErr = err.Error()
		} else {
			f.Answered, f.Computer, f.OS, f.Platform = true, hello.Computer, hello.OS, hello.Platform
			if f.Expected == "" {
				f.Expected = hello.Computer
			}
			dctx, dcancel := context.WithTimeout(ctx, 30*time.Second)
			disks, err := client.Disks(dctx)
			dcancel()
			if err != nil {
				f.DisksErr = err.Error()
			} else {
				f.Letters = acDriveLetters(disks)
			}
			if len(spec.StopServices) > 0 {
				f.Services, f.ServicesErr = acServiceStates(ctx, client)
			}
		}
	}
	if !f.Answered {
		return f
	}
	name := f.Expected
	if name != "" {
		if addrs, err := net.DefaultResolver.LookupHost(ctx, name); err != nil {
			f.ResolveErr = err.Error()
		} else {
			f.Resolved = addrs
		}
	}
	target := host
	if name != "" && f.ResolveErr == "" {
		target = name
	}
	f.Ports = map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range []string{"445", "3389"} {
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(target, p), 5*time.Second)
			if conn != nil {
				conn.Close()
			}
			mu.Lock()
			f.Ports[p] = err == nil
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	if f.Ports["445"] {
		f.Shares, f.SharesErr = acShares(target)
	}
	for _, s := range spec.StopServices {
		if strings.EqualFold(s, "W3SVC") {
			f.Web, f.WebOK = acWeb(ctx, target)
		}
	}
	return f
}

// acServiceStates reads the moved server's services through its agent,
// keyed by lower-case name and alias.
func acServiceStates(ctx context.Context, client replAgentAPI) (map[string]string, string) {
	lister, ok := client.(interface {
		CutoverServices(context.Context) ([]replServiceInfo, error)
	})
	if !ok {
		return nil, "update the agent to list services"
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	rows, err := lister.CutoverServices(sctx)
	cancel()
	if err != nil {
		return nil, err.Error()
	}
	return acServiceMap(rows), ""
}

var (
	acNetapi          = windows.NewLazySystemDLL("netapi32.dll")
	acNetShareEnum    = acNetapi.NewProc("NetShareEnum")
	acNetBufferFree   = acNetapi.NewProc("NetApiBufferFree")
	acMaxShareChecked = 25
)

type acShareInfo1 struct {
	Name   *uint16
	Type   uint32
	Remark *uint16
}

// acShares lists the moved server's disk shares (not the administrative
// ones) and opens each from this computer, as a client would.
func acShares(server string) ([]acShare, string) {
	srv, err := syscall.UTF16PtrFromString(`\\` + server)
	if err != nil {
		return nil, err.Error()
	}
	var buf *byte
	var read, total, resume uint32
	r, _, _ := acNetShareEnum.Call(uintptr(unsafe.Pointer(srv)), 1, uintptr(unsafe.Pointer(&buf)), 0xFFFFFFFF,
		uintptr(unsafe.Pointer(&read)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&resume)))
	if buf != nil {
		defer acNetBufferFree.Call(uintptr(unsafe.Pointer(buf)))
	}
	if r != 0 {
		return nil, syscall.Errno(r).Error()
	}
	var names []string
	size := unsafe.Sizeof(acShareInfo1{})
	for i := uint32(0); i < read; i++ {
		info := (*acShareInfo1)(unsafe.Pointer(uintptr(unsafe.Pointer(buf)) + uintptr(i)*size))
		if info.Type != 0 { // disk shares only; special shares carry 0x80000000
			continue
		}
		names = append(names, windows.UTF16PtrToString(info.Name))
	}
	if len(names) > acMaxShareChecked {
		names = names[:acMaxShareChecked]
	}
	out := make([]acShare, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func(i int, n string) {
			defer wg.Done()
			out[i] = acShare{Name: n}
			done := make(chan error, 1)
			go func() {
				dir, err := os.Open(`\\` + server + `\` + n)
				if err == nil {
					_, err = dir.Readdirnames(1)
					dir.Close()
					if err != nil && err.Error() == "EOF" {
						err = nil
					}
				}
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil {
					out[i].Opened = true
				} else {
					out[i].Error = acShortErr(err)
				}
			case <-time.After(20 * time.Second):
				out[i].Error = "no answer in 20 seconds"
			}
		}(i, n)
	}
	wg.Wait()
	return out, ""
}

func acShortErr(err error) string {
	var errno syscall.Errno
	if pe, ok := err.(*os.PathError); ok {
		if e, ok := pe.Err.(syscall.Errno); ok {
			errno = e
		}
	}
	switch errno {
	case 5:
		return "access denied for this Windows account"
	case 53, 67:
		return "not found"
	}
	return err.Error()
}

// acWeb asks the moved server's web site for its home page; any HTTP answer
// means IIS serves it.
func acWeb(ctx context.Context, server string) (string, bool) {
	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(wctx, http.MethodGet, "http://"+server+"/", nil)
	if err != nil {
		return err.Error(), false
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		return "No answer on http://" + server + "/", false
	}
	resp.Body.Close()
	ok := resp.StatusCode < 500
	return fmt.Sprintf("http://%s/ answered %s", server, resp.Status), ok
}

// handleReplLiveRollback rolls a live target move back from any console
// (rule 259), one step per call so the page shows each one:
//
//	state    who answers at the server's address: the moved server (its
//	         agent lists the job in movedFor) or the old server, the job's
//	         state there and, on the old server, its services;
//	leave    asks the moved server to start the computer's own Windows
//	         again and restart (only the moved server's agent accepts it);
//	rollback once the old server answers again (turned on by the person:
//	         never automatically), starts the services the cutover stopped
//	         and pauses the job, whose next round compares the copies.
func (a *application) handleReplLiveRollback(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Agent      string `json:"agent"`
		Job        string `json:"job"`
		Action     string `json:"action"`
		OldConfirm bool   `json:"oldConfirmed"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	record, ok := console.Record(input.Agent)
	if !ok {
		a.replFail(response, http.StatusBadRequest, "That server is not in this console's list.")
		return
	}
	client, err := console.Client(record.ID)
	if err != nil {
		a.replFail(response, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 60*time.Second)
	defer cancel()
	st := lmReadState(ctx, client, input.Job)
	switch input.Action {
	case "state":
	case "leave":
		if why := lmLeaveRefusal(st); why != "" {
			a.replFail(response, http.StatusConflict, why)
			return
		}
		if err := client.Action(ctx, input.Job, "leave-moved-server"); err != nil {
			if strings.Contains(err.Error(), "unknown action") {
				err = errors.New("the moved server's agent is older than this console and cannot switch back. Restart the moved computer and choose its own Windows in the boot menu")
			}
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		st = lmReadState(ctx, client, input.Job)
		st.Note = "The moved server restarts into the computer's own Windows in about a minute."
	case "rollback":
		if why := lmRollbackRefusal(st, input.OldConfirm); why != "" {
			a.replFail(response, http.StatusConflict, why)
			return
		}
		if err := client.Action(ctx, input.Job, "rollback"); err != nil {
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		console.RefreshOne(context.Background(), record.ID)
		st = lmReadState(ctx, client, input.Job)
		st.Note = "The job is paused. The services start again; Resume compares the copies before replicating."
	default:
		a.replFail(response, http.StatusBadRequest, "Unknown action.")
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "state": st})
}

func lmReadState(ctx context.Context, client replAgentAPI, job string) lmState {
	var st lmState
	hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	hello, err := client.Hello(hctx)
	cancel()
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.Answering, st.Computer, st.Version = true, hello.Computer, hello.Version
	for _, id := range hello.MovedFor {
		if id == job {
			st.Moved = true
		}
	}
	jctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	jobs, err := client.Jobs(jctx)
	cancel()
	if err == nil {
		for _, j := range jobs.Jobs {
			if j.Spec.ID == job {
				st.JobState, st.JobMessage, st.Services = j.Status.State, j.Status.Message, j.Spec.StopServices
			}
		}
	}
	if !st.Moved && len(st.Services) > 0 {
		states, why := acServiceStates(ctx, client)
		if why == "" {
			st.ServiceStates = map[string]string{}
			for _, n := range st.Services {
				st.ServiceStates[n] = states[strings.ToLower(n)]
			}
		}
	}
	return st
}
