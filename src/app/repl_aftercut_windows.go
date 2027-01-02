//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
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
		// Action "rename" renames the moved server to the cutover plan's
		// name and restarts it (rule 276); "" only reads.
		Action   string `json:"action"`
		User     string `json:"user"`
		Password string `json:"password"`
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
	leaving, awaited := false, false
	rows, _ := console.Rows()
	for _, row := range rows {
		if row.ID != input.Agent {
			continue
		}
		for _, view := range row.Live.Jobs {
			if view.Spec.ID == input.Job {
				spec, leaving = view.Spec, acLeaving(view.Status, time.Now())
				awaited = acAwaited(view.Status, row.Live.LastContact, time.Now())
			}
		}
	}
	rename := ""
	if e := a.jobDNS().Get(input.Agent, input.Job); e != nil {
		rename = e.Plan.renameTo()
	}
	if input.Action == "rename" {
		a.acRename(response, request, console, record, rename, input.User, input.Password)
		return
	}
	limit := 90 * time.Second
	if input.Action == "dcpartner" {
		limit = 4 * time.Minute // rule 359: remote service managers answer slowly
	}
	if input.Action == "dcsysvol" {
		limit = 20 * time.Minute // the SYSVOL steps wait for DFS Replication
	}
	ctx, cancel := context.WithTimeout(request.Context(), limit)
	defer cancel()
	began := time.Now()
	facts := a.acGather(ctx, console, record, spec, rename)
	var targets []replTargetRow
	if t := a.replTargets(); t != nil {
		targets = t.List()
	}
	cut, starting := acCutover(a.livecut.View(), targets, input.Agent, input.Job, time.Now())
	facts.Starting, facts.Leaving, facts.Awaited = starting, leaving, awaited
	if leaving && facts.Identity == "old" {
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "checks": acEvaluate(facts, nil), "checkedAt": time.Now().UTC()})
		return
	}
	facts.OldOff = lcOldOffNote(cut, input.Agent, input.Job)
	if facts.Identity == "moved" {
		// Rule 294's "after" choice: the moved server's agent reads every
		// copied file once; the checks start it and show how far it got.
		facts.SweepWanted = acSweepWanted(cut, input.Agent, input.Job)
		if drives := acSweepDrives(cut, acDrivePlan(a.vsPlanCopy(), targets, input.Agent, input.Job), input.Agent, input.Job); len(drives) > 0 {
			facts.SweepDrives = drives
			facts.Sweep, facts.SweepErr = acReadSweep(ctx, console, record.ID, drives, input.Action == "readsweep")
		}
	}
	var fixRow []acCheck
	if (input.Action == "dcsysvol" || input.Action == "dcdns" || input.Action == "dcpartner") && facts.Identity == "moved" && facts.Answered {
		// Rule 302's two fixes on a moved DC; the rows below show the result.
		fixRow = append(fixRow, a.dcAfterFix(ctx, console, input.Agent, input.Job, acTarget(facts), input.Action))
	}
	checks := acEvaluate(facts, spec.StopServices)
	checks = append(fixRow, checks...)
	checks = append(checks, a.lrAfterChecks(ctx, console, input.Agent, input.Job, acTarget(facts), facts)...)
	checks = append(checks, acAcceptedRows(cut, input.Agent, input.Job)...)
	late := console.Seen(input.Agent, input.Job).Late
	if !acHas(checks, "left-behind") {
		checks = append(checks, acLateRows(late)...)
	} else {
		for i := range checks {
			if checks[i].ID == "left-behind" && len(checks[i].List) == 0 {
				checks[i].List = replLateList(late)
			}
		}
	}
	appsReady := acAppsReady(facts, spec.StopServices)
	if appsReady {
		// The first time the applications answer after a cutover measures
		// the downtime estimate's application stages (rule 280).
		mhStoreForDir(a.update.appDataRoot).RecordAppReady(input.Agent, input.Job, time.Now(), time.Since(began).Seconds(), len(spec.StopServices))
	}
	checks = append(checks, acDowntimeRows(cut, input.Agent, input.Job, appsReady && facts.Identity == "moved",
		mhStoreForDir(a.update.appDataRoot).AppReadyAt(input.Agent, input.Job, lcDownSeen(cut, input.Agent, input.Job)))...)
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "checks": checks, "checkedAt": time.Now().UTC()})
}

// acReadSweep reads the moved server's read sweep and starts it when it has
// not run there yet, or when Check again asked (again) and none runs.
func acReadSweep(ctx context.Context, console *replConsole, agent string, drives []string, again bool) (*vsSweepStatus, string) {
	client, err := console.Client(agent)
	if err != nil {
		return nil, err.Error()
	}
	sweeper, ok := client.(interface {
		ReadSweep(context.Context, vsSweepRequest) (vsSweepStatus, error)
	})
	if !ok {
		return nil, "the agent connection cannot read files"
	}
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	st, err := sweeper.ReadSweep(sctx, vsSweepRequest{Drives: drives})
	if err != nil {
		return nil, acShortErr(err)
	}
	if acSweepStart(st, again) {
		if st, err = sweeper.ReadSweep(sctx, vsSweepRequest{Start: true, Drives: drives}); err != nil {
			return nil, acShortErr(err)
		}
	}
	return &st, ""
}

func (a *application) acGather(ctx context.Context, console *replConsole, record replAgentRecord, spec replJobSpec, rename string) acFacts {
	f := acFacts{Expected: record.Name, Address: record.Address, Rename: rename}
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
			f.AnswerErr = alScrubError(err)
		} else {
			f.Answered, f.Computer, f.OS, f.Platform = true, hello.Computer, hello.OS, hello.Platform
			if spec.ID != "" {
				f.Identity = acIdentity(spec.ID, hello.MovedFor, hello.Version)
			}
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
	if f.Rename != "" && acShort(f.Computer) == acShort(f.Rename) {
		name, f.LookedUp = f.Rename, f.Rename
	}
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
	var wg2 sync.WaitGroup
	if inst := acSQLInstances(target, spec.StopServices); len(inst) > 0 {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			f.SQL, f.SQLErr = acSQL(ctx, inst)
		}()
	}
	if strings.Contains(strings.ToLower(f.OS), "windows") || f.OS == "" {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			f.Trust, f.TrustText = acTrust(ctx, target)
		}()
	}
	wg2.Wait()
	return f
}

// acPS runs a short read-only Windows PowerShell script on this computer
// and returns its output.
func acPS(ctx context.Context, script string, limit time.Duration) (string, error) {
	pctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	file, err := os.CreateTemp("", "simm-check-*.ps1")
	if err != nil {
		return "", err
	}
	path := file.Name()
	defer os.Remove(path)
	// A BOM keeps Windows PowerShell reading the script as UTF-8.
	_, werr := file.WriteString("\ufeff" + script)
	if cerr := file.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return "", werr
	}
	cmd := exec.CommandContext(pctx, powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.CombinedOutput()
	if pctx.Err() != nil {
		return string(out), errors.New("the check took too long")
	}
	return string(out), err
}

// acSQL signs in to each SQL Server instance with this computer's Windows
// sign-in (rule 268) and reads how many databases are online. Read only.
func acSQL(ctx context.Context, instances []string) ([]acSQLResult, string) {
	quoted := make([]string, 0, len(instances))
	for _, i := range instances {
		quoted = append(quoted, vmPSQuote(i))
	}
	script := `$ErrorActionPreference = 'Stop'
$out = @()
foreach ($i in @(` + strings.Join(quoted, ",") + `)) {
  $r = @{ instance = $i; ok = $false; login = $false; offline = 0; text = '' }
  try {
    $c = New-Object System.Data.SqlClient.SqlConnection ("Server=$i;Integrated Security=SSPI;Connect Timeout=15;Application Name=Migration Manager check")
    $c.Open()
    $q = $c.CreateCommand()
    $q.CommandText = "SELECT CAST(@@SERVERNAME AS nvarchar(256)), (SELECT COUNT(*) FROM sys.databases), (SELECT COUNT(*) FROM sys.databases WHERE state_desc <> 'ONLINE')"
    $d = $q.ExecuteReader(); [void]$d.Read()
    $r.ok = $true; $r.offline = $d.GetInt32(2)
    $r.text = ('{0}: {1} databases, {2} not online' -f $d.GetString(0), $d.GetInt32(1), $d.GetInt32(2))
    $d.Close(); $c.Close()
  } catch {
    $e = $_.Exception
    while ($e.InnerException -and -not ($e -is [System.Data.SqlClient.SqlException])) { $e = $e.InnerException }
    $r.text = [string]$e.Message
    if ($e -is [System.Data.SqlClient.SqlException] -and ($e.Number -eq 18456 -or $e.Number -eq 18452)) { $r.login = $true }
  }
  $out += New-Object psobject -Property $r
}
ConvertTo-Json -InputObject @($out) -Compress`
	text, err := acPS(ctx, script, time.Duration(30*len(instances)+15)*time.Second)
	start := strings.IndexByte(text, '[')
	if start < 0 {
		if err == nil {
			err = errors.New("no answer")
		}
		return nil, acShortErr(err)
	}
	var out []acSQLResult
	if jerr := json.Unmarshal([]byte(strings.TrimSpace(text[start:])), &out); jerr != nil {
		return nil, "unreadable answer"
	}
	for i := range out {
		out[i].Text = strings.TrimSpace(strings.SplitN(out[i].Text, "\n", 2)[0])
	}
	return out, ""
}

// acTrust asks the moved server's domain secure channel over the network
// (rule 268): Win32_ComputerSystem for its domain, then nltest /sc_query
// against it, both with this computer's Windows sign-in. That is what Windows
// noted at its last try. A moved server can make that try a second before its
// network is up, and then reports a broken trust for minutes, so any other
// answer than a working one makes it try again now with /sc_verify, which
// changes no password and no account (rule 480). The
// PDC emulator (DomainRole 5) holds no secure channel to its own domain, so
// nltest always answers ERROR_NO_SUCH_DOMAIN there (rule 358).
func acTrust(ctx context.Context, target string) (string, string) {
	q := vmPSQuote(target)
	script := `$ErrorActionPreference = 'Stop'
try { $cs = Get-WmiObject Win32_ComputerSystem -ComputerName ` + q + ` } catch { 'UNKNOWN ' + $_.Exception.Message; return }
if (-not $cs.PartOfDomain) { 'WORKGROUP'; return }
if ([int]$cs.DomainRole -eq 5) { 'PDC ' + $cs.Domain; return }
'DOMAIN ' + $cs.Domain
$ErrorActionPreference = 'Continue'
$noted = & nltest.exe ('/server:' + ` + q + `) ('/sc_query:' + $cs.Domain) 2>&1 | Out-String
$noted
if ($noted -notmatch 'NERR_Success' -and $noted -notmatch 'ACCESS_DENIED') { & nltest.exe ('/server:' + ` + q + `) ('/sc_verify:' + $cs.Domain) 2>&1 | Out-String }`
	text, _ := acPS(ctx, script, 90*time.Second)
	return acTrustVerdict(text)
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
		Agent      string       `json:"agent"`
		Job        string       `json:"job"`
		Action     string       `json:"action"`
		Reviewed   string       `json:"reviewed"`
		OldConfirm bool         `json:"oldConfirmed"`
		Writes     string       `json:"writes"`
		Isolated   bool         `json:"isolated"`
		Computer   string       `json:"computer"`
		Power      lmPowerInput `json:"power"`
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
	// Rule 378: one check of the state runs at a time in the window, and it
	// may be slow. A rollback goes on to its end even when the window is gone.
	parent, limit := request.Context(), 45*time.Second
	if input.Action != "state" {
		if !a.beginCriticalOperation() {
			a.replFail(response, http.StatusConflict, "An update is being installed. Try again after it finishes.")
			return
		}
		defer a.endCriticalOperation()
		parent, limit = context.Background(), 60*time.Second
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	st := lmReadState(ctx, client, input.Job)
	prepare := func(st *lmState) {
		if !st.Answering {
			rows, _ := console.Rows()
			for _, row := range rows {
				if row.ID != record.ID {
					continue
				}
				for _, job := range row.Live.Jobs {
					if job.Spec.ID == input.Job && job.Status.State == replStateCutDone && !job.Status.CutoverAt.IsZero() {
						st.PowerReady, st.CutoverAt = true, job.Status.CutoverAt
						st.PowerWay = a.lmPowerWay(console, record.ID, record.Name)
					}
				}
			}
		}
		if !st.Moved && !st.OtherMove && !st.CutoverAt.IsZero() && !lmRollbackRetry(*st) {
			st.lmSettle(a.lmTargetView(ctx, console, record.ID, input.Agent, input.Job), input.Job)
		}
		st.Review = lmRevision(record, input.Job, *st)
	}
	prepare(&st)
	if input.Action != "state" && (input.Reviewed != st.Review || st.Answering && !st.Moved && !strings.EqualFold(acShort(record.Name), acShort(st.Computer))) {
		a.replFail(response, http.StatusConflict, "The server or its job changed. Check again and confirm which computer is answering.")
		return
	}
	if why := lmReview(input.Action, input.Writes, input.Isolated, st); why != "" {
		a.replFail(response, http.StatusConflict, why)
		return
	}
	if input.Job == "" || input.Action != "state" && (input.Computer == "" || !strings.EqualFold(input.Computer, record.Name)) {
		a.replFail(response, http.StatusConflict, "The source record changed. Reopen this job before rolling back.")
		return
	}
	if input.Action != "state" {
		// The servers restart after each step, so the application stays open.
		a.mu.Lock()
		a.moveHoldUntil = time.Now().Add(20 * time.Minute)
		a.mu.Unlock()
	}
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
		prepare(&st)
		st.Note = "The moved server restarts into the computer's own Windows in about a minute."
	case "power":
		pctx, pcancel := context.WithTimeout(parent, 3*time.Minute)
		did, cert, err := a.lmPowerOn(pctx, console, record.ID, record.Name, input.Power)
		pcancel()
		input.Power.BMCPass = ""
		if err != nil {
			body := map[string]any{"ok": false, "error": err.Error()}
			if cert != nil {
				body["certificate"] = cert
			}
			var offline msOfflineError
			if errors.As(err, &offline) {
				body["noNetwork"] = true
			}
			writeJSON(response, http.StatusBadRequest, body)
			return
		}
		st.Note = did + " The dialog checks every 15 seconds until the old server answers."
	case "rollback":
		retry := lmRollbackRetry(st)
		if !retry {
			if why := lmRollbackRefusal(st, input.OldConfirm); why != "" {
				a.replFail(response, http.StatusConflict, why)
				return
			}
			if err := client.Action(ctx, input.Job, "rollback"); err != nil {
				a.replFail(response, http.StatusBadRequest, err.Error())
				return
			}
		}
		go a.lmReadRolesAgain(client, input.Agent, input.Job)
		console.RefreshOne(context.Background(), record.ID)
		st = lmReadState(ctx, client, input.Job)
		prepare(&st)
		st.Note = "Rollback requested. Check the job and service status before resuming."
		if retry {
			st.Note = "The old server's job was already rolled back, so only the target servers were told again."
		}
		if extra := a.lmCleanTarget(input.Job); extra != "" {
			st.Note += " " + extra
		}
		extra, untold := a.lmCleanRemoteTarget(console, record.ID, input.Agent, input.Job)
		if extra != "" {
			st.Note += " " + extra
		}
		if st.Untold = untold; untold {
			a.lmTellLater(console, record.ID, input.Agent, input.Job, st.CutoverAt)
		}
	default:
		a.replFail(response, http.StatusBadRequest, "Unknown action.")
		return
	}
	if input.Action != "state" {
		a.replLog(fmt.Sprintf("Rollback of %s on %s: %s. Operator reported writes: %s. Replacement isolation confirmed: %t.", input.Job, record.Name, input.Action, input.Writes, input.Isolated))
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "state": st})
}

// lmTargetView is the cutover's record as the target has it now, nil when it
// does not answer. An earlier reading proves nothing: it may have restarted.
func (a *application) lmTargetView(ctx context.Context, console *replConsole, agentID, agent, job string) *lcView {
	ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if target, targets, found := a.lmTargetOf(console, agentID, agent, job); found {
		client, err := targets.Client(target.ID)
		if err != nil {
			return nil
		}
		info, err := client.Info(ictx)
		if err != nil {
			return nil
		}
		return info.LiveCut
	}
	if client, ok := a.localTargetServiceClient(); ok {
		if info, err := client.Info(ictx); err == nil && info.LiveCut != nil && info.LiveCut.Job == job {
			return info.LiveCut
		}
	}
	return a.lcViewNow()
}

// lmReadRolesAgain reads the old server's roles once its services run again.
// The last reading was made during the cutover, when SQL Server and others
// were stopped, and the Cut over window would go on saying so (rule 672).
func (a *application) lmReadRolesAgain(client replAgentAPI, agent, job string) {
	for i := 0; i < 30; i++ {
		time.Sleep(10 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		st := lmReadState(ctx, client, job)
		cancel()
		if st.Error == "" && !st.Restoring && st.JobState != "cut-over" {
			a.lrKick(agent, job, true)
			return
		}
	}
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
	st.Answering, st.Computer, st.Version, st.RunsFromCopy = true, hello.Computer, hello.Version, hello.RunsFromCopy
	for _, id := range hello.MovedFor {
		if id == job {
			st.Moved = true
		}
	}
	st.OtherMove = len(hello.MovedFor) > 0 && !st.Moved
	jctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	jobs, err := client.Jobs(jctx)
	cancel()
	if err == nil {
		for _, j := range jobs.Jobs {
			if j.Spec.ID == job {
				st.JobState, st.JobMessage, st.Services = j.Status.State, j.Status.Message, j.Spec.StopServices
				st.CutoverAt, st.Restoring = j.Status.CutoverAt, j.Status.RestoringServices
			}
		}
	}
	if err != nil {
		st.Error = "Could not verify the source job: " + err.Error()
	} else if st.JobState == "" {
		st.Error = "The responding agent does not have this job."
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

var lmSendARP = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SendARP")

// lmArpMACs asks this computer's neighbour table (SendARP) for the
// hardware address of each IPv4 address. Only addresses on this computer's
// own network answer, which is also where Wake-on-LAN reaches.
func lmArpMACs(ips []string) []string {
	if lmSendARP.Find() != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, text := range ips {
		ip := net.ParseIP(text).To4()
		if ip == nil {
			continue
		}
		var mac [8]byte
		size := uint32(len(mac))
		dest := *(*uint32)(unsafe.Pointer(&ip[0]))
		if r, _, _ := lmSendARP.Call(uintptr(dest), 0, uintptr(unsafe.Pointer(&mac[0])), uintptr(unsafe.Pointer(&size))); r != 0 || size != 6 {
			continue
		}
		s := net.HardwareAddr(mac[:6]).String()
		if s != "00:00:00:00:00:00" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// lmRecordPower keeps the old server's hardware addresses while it answers
// before its cutover (rule 259).
func lmRecordPower(console *replConsole, agent string) {
	if console == nil || agent == "" || acAgentCutOver(console, agent) {
		return
	}
	rec, ok := console.Record(agent)
	if !ok || rec.Address == "" {
		return
	}
	host, _, err := net.SplitHostPort(rec.Address)
	if err != nil {
		host = rec.Address
	}
	host = strings.Trim(host, "[]")
	ips := []string{host}
	if net.ParseIP(host) == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		ips, _ = net.DefaultResolver.LookupHost(ctx, host)
		cancel()
	}
	if macs := lmArpMACs(ips); len(macs) > 0 {
		lmSavePower(console.path, agent, ips, macs, time.Now())
	}
}

type lmPowerInput struct {
	BMC        string `json:"bmc"`
	BMCUser    string `json:"bmcUser"`
	BMCPass    string `json:"bmcPassword"`
	Thumbprint string `json:"bmcThumbprint"`
	// NoNetwork starts an old VM whose adapters could not be connected
	// again anyway, without its network (rule 371, msRestoreOldVM).
	NoNetwork bool `json:"noNetwork,omitempty"`
}

// lmPowerWay says how lmPowerOn could turn the old server on without an
// iDRAC or iLO, so the window offers the button only when it can do
// something.
func (a *application) lmPowerWay(console *replConsole, agent, computer string) string {
	a.mu.Lock()
	inventories := a.vmware.inventories()
	a.mu.Unlock()
	if vm, _, err := lmPickSourceVM(inventories, computer); err != nil {
		return "none"
	} else if vm != nil {
		return "vm"
	}
	if p, ok := lmLoadPower(console.path)[agent]; ok && len(p.MACs) > 0 {
		return "wake"
	}
	return "none"
}

// lmPowerOn turns the old server on from this console (rule 259), the
// first way that applies: its VM on a host or platform open in Discovery,
// its iDRAC or iLO when the person typed one (the account is used once and
// never kept), then Wake-on-LAN to the addresses recorded before the
// cutover. It returns what it did, or why none applies.
func (a *application) lmPowerOn(ctx context.Context, console *replConsole, agent, computer string, in lmPowerInput) (string, *vmCertificateError, error) {
	var lines []string
	log := func(s string) { lines = append(lines, s) }
	a.mu.Lock()
	inventories := a.vmware.inventories()
	a.mu.Unlock()
	vm, server, err := lmPickSourceVM(inventories, computer)
	if err != nil {
		return "", nil, err
	}
	if vm != nil {
		// Rule 371: a plan that disconnected and renamed it gets that undone
		// first, so the old server comes back on its network.
		warnings, err := a.msRestoreOldVM(ctx, agent, server, vm.ID, in.NoNetwork, log)
		if err != nil {
			return "", nil, err
		}
		rec := &rbRecord{Name: vm.Name, Source: rbSource{Kind: lmSourceKind(vm), Server: server, VMID: vm.ID, Name: vm.Name, Host: vm.Host}}
		if err := (&rbWindowsOps{a: a}).StartSource(ctx, rec, log); err != nil {
			return "", nil, fmt.Errorf("%s could not be started on %s: %v", vm.Name, server, err)
		}
		return strings.TrimSpace("Started the VM " + vm.Name + " on " + server + ". " + strings.Join(warnings, " ")), nil, nil
	}
	if strings.TrimSpace(in.BMC) != "" {
		rf, err := newHVRedfish(in.BMC, in.BMCUser, in.BMCPass, in.Thumbprint)
		if err != nil {
			return "", nil, err
		}
		view, err := rf.Read(ctx)
		if err != nil {
			if cert, ok := err.(*vmCertificateError); ok {
				return "", cert, errors.New("confirm the controller's certificate, then turn it on again")
			}
			return "", nil, err
		}
		if strings.EqualFold(view.Power, "On") {
			return "The controller " + view.Address + " says the server is already on.", nil, nil
		}
		if view.reset == "" || (len(view.ResetTypes) > 0 && !hvBuildContains(view.ResetTypes, "On")) {
			return "", nil, errors.New("the controller offers no way to turn the server on; turn it on there yourself")
		}
		if _, _, err := rf.do(ctx, http.MethodPost, view.reset, map[string]any{"ResetType": "On"}, ""); err != nil {
			return "", nil, err
		}
		return "Asked " + view.Address + " (" + vmNonEmpty(view.Model, vmNonEmpty(view.Vendor, "the controller")) + ") to turn the server on.", nil, nil
	}
	if p, ok := lmLoadPower(console.path)[agent]; ok && len(p.MACs) > 0 {
		sent := 0
		for _, mac := range p.MACs {
			pkt, err := lmMagicPacket(mac)
			if err != nil {
				continue
			}
			for _, dst := range lmWakeTargets(p.IPs) {
				if c, err := net.Dial("udp4", dst); err == nil {
					if _, err := c.Write(pkt); err == nil {
						sent++
					}
					c.Close()
				}
			}
		}
		if sent > 0 {
			return "Sent Wake-on-LAN to " + strings.Join(p.MACs, ", ") + " (recorded " + uiWhen(p.At) + "). It works when the server's adapter and firmware allow waking and this computer is on its network.", nil, nil
		}
	}
	return "", nil, errors.New("the app found no way to turn this server on: no VM of that name on a host open in Discovery, no iDRAC or iLO typed, and no network adapter address recorded for Wake-on-LAN. Turn a VM on where it runs, and a physical server at its power button or with its iDRAC or iLO")
}

// lmWakeTargets: the general broadcast and each recorded address's /24
// broadcast, on ports 9 and 7.
func lmWakeTargets(ips []string) []string {
	out := []string{"255.255.255.255:9", "255.255.255.255:7"}
	for _, text := range ips {
		if ip := net.ParseIP(text).To4(); ip != nil {
			b := net.IPv4(ip[0], ip[1], ip[2], 255).String()
			out = append(out, b+":9")
		}
	}
	return out
}

// acRename asks the moved server's agent to take the name chosen in the
// cutover settings and restart (rule 276). The agent refuses unless it runs
// in a moved server (moved-server.json), so the old server is never renamed.
// The account, when typed, is used once and never saved.
func (a *application) acRename(response http.ResponseWriter, request *http.Request, console *replConsole, record replAgentRecord, name, user, password string) {
	if name == "" {
		a.replFail(response, http.StatusBadRequest, "The cutover settings keep the old server's name. Choose another name there first.")
		return
	}
	client, err := console.Client(record.ID)
	if err != nil {
		a.replFail(response, http.StatusBadGateway, "The moved server does not answer: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 2*time.Minute)
	defer cancel()
	renamer, ok := client.(interface {
		Rename(context.Context, replRenameRequest) error
	})
	if !ok {
		a.replFail(response, http.StatusBadRequest, "This server's connection cannot rename it.")
		return
	}
	if err := renamer.Rename(ctx, replRenameRequest{Name: name, User: strings.TrimSpace(user), Password: password}); err != nil {
		a.replFail(response, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "name": name, "note": "Renamed to " + name + ". The moved server restarts in about a minute; check again once it answers."})
}
