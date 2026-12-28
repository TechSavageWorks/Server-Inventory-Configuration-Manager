//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

// Windows Target Service host: runs inside SIMMReceiver as LocalSystem and
// serves authenticated /v1/target/* calls over the pinned TLS receiver port so
// an Admin Console can configure and monitor scheduled drive copies, live-target
// cutover, boot-from-copy preparation, Make it permanent, and Hyper-V failover
// remotely without keeping an interactive GUI open on the target server.

var targetReplicationFiles = []string{
	"volsync.json",
	"boothere.json",
	"systemfiles.json",
	"boothere-permanent.json",
	"failovers.json",
}

var (
	targetOSCaptionOnce sync.Once
	targetOSCaptionVal  string
)

func targetServiceOSCaption() string {
	targetOSCaptionOnce.Do(func() {
		name := "Windows"
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
		if err == nil {
			defer k.Close()
			if pn, _, pErr := k.GetStringValue("ProductName"); pErr == nil && strings.TrimSpace(pn) != "" {
				name = strings.TrimSpace(pn)
			}
			if bn, _, bErr := k.GetStringValue("CurrentBuildNumber"); bErr == nil && strings.TrimSpace(bn) != "" {
				name += " (build " + strings.TrimSpace(bn) + ")"
			}
		}
		targetOSCaptionVal = name
	})
	return targetOSCaptionVal
}

func targetLocalComputerName() string {
	comp := strings.TrimSpace(os.Getenv("COMPUTERNAME"))
	if comp == "" {
		if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
			comp = strings.TrimSpace(h)
		}
	}
	if comp == "" {
		return "This server"
	}
	return comp
}

func (a *application) replConsole() *replConsole {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.replConsoleLocked()
}

type targetServiceHost struct {
	app       *application
	dataDir   string
	cancel    context.CancelFunc
	syncHolds func()
	log       func(string)
}

func newTargetServiceHost(dataDir string, syncHolds func(), log func(string)) *targetServiceHost {
	if log == nil {
		log = func(string) {}
	}
	_ = os.MkdirAll(dataDir, 0700)
	settingsDir := filepath.Join(dataDir, "Settings")
	replDir := filepath.Join(dataDir, "Replication")
	_ = os.MkdirAll(settingsDir, 0700)
	_ = os.MkdirAll(replDir, 0700)

	app := &application{
		serviceMode: true,
		serviceLog:  log,
		update: updateRuntime{
			appDataRoot: dataDir,
			settingsDir: settingsDir,
		},
		computerName:      targetLocalComputerName(),
		signedInAccount:   "SYSTEM",
		admin:             true,
		powerShellPath:    powershellPath(),
		defaultOutputRoot: filepath.Join(dataDir, "Output"),
		shutdown:          make(chan struct{}),
		volsync: vsState{
			active: map[string]context.CancelFunc{},
		},
	}

	app.volsync.mu.Lock()
	_ = app.vsLoadLocked()
	app.volsync.mu.Unlock()
	app.lcAttach()

	ctx, cancel := context.WithCancel(context.Background())
	app.repl.service = newRMWindowsService(ctx, app, replDir)
	go app.volSyncSchedulerCtx(ctx)
	go func(ctx context.Context, app *application) {
		app.sampleLocalNetUse(time.Now().UTC())
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				app.sampleLocalNetUse(time.Now().UTC())
			}
		}
	}(ctx, app)

	return &targetServiceHost{
		app:       app,
		dataDir:   dataDir,
		cancel:    cancel,
		syncHolds: syncHolds,
		log:       log,
	}
}

func (h *targetServiceHost) persistHolds() {
	if h == nil || h.app == nil || h.dataDir == "" {
		return
	}
	holds := []vmReceiverServiceHold{}
	if list, err := h.app.replFailoverStore().Load(); err == nil {
		for _, f := range list {
			holds = append(holds, vmReceiverServiceHold{Names: f.Copies, Reason: replHoldReason(f)})
		}
	}
	if rec := h.app.bhLoadRecord(); rec != nil && !rec.Removed && rec.Copy != "" {
		holds = append(holds, vmReceiverServiceHold{Names: rec.Copies(), Reason: bhHoldReason})
	}
	raw, err := json.MarshalIndent(holds, "", "  ")
	if err != nil {
		return
	}
	_ = vmReplaceRecord(filepath.Join(h.dataDir, "holds.json"), raw)
}

func (h *targetServiceHost) Handler() http.Handler {
	return newTargetServiceHandler(h.app, func() {
		h.persistHolds()
		if h.syncHolds != nil {
			h.syncHolds()
		}
	})
}

func (h *targetServiceHost) AttachReceiver(r *vmReceiver) {
	if h == nil || h.app == nil || r == nil {
		return
	}
	h.app.mu.Lock()
	h.app.vmReceive.receiver = r
	h.app.vmReceive.port = r.Port()
	h.app.mu.Unlock()

	h.app.bhApplyHold(r)
	h.app.replApplyFailoverHolds(r)
	if s := h.app.repl.service; s != nil {
		s.start()
	}
	h.persistHolds()
	if h.syncHolds != nil {
		h.syncHolds()
	}
}

func (h *targetServiceHost) Stop() {
	if h == nil {
		return
	}
	if h.cancel != nil {
		h.cancel()
	}
	if h.app == nil {
		return
	}
	h.app.mu.Lock()
	h.app.closing = true
	h.app.mu.Unlock()
	if s := h.app.repl.service; s != nil {
		s.stop()
	}

	h.app.volsync.mu.Lock()
	for letter, cancelFn := range h.app.volsync.active {
		if cancelFn != nil {
			cancelFn()
		}
		delete(h.app.volsync.active, letter)
	}
	h.app.volsync.mu.Unlock()
}

func newTargetServiceHandler(app *application, syncHolds func()) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if app == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "The target service is not ready."})
			return
		}
		req := request.WithContext(context.WithValue(request.Context(), targetServiceAuthKey{}, true))
		subPath := strings.TrimLeft(strings.TrimPrefix(req.URL.Path, vmReceiverAPI+"target/"), "/")

		switch subPath {
		case "monitor":
			if !app.serviceMode || app.repl.service == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "The Target Service is not available for monitoring."})
				return
			}
			app.repl.service.handle(w, req)
		case "info":
			if req.Method != http.MethodGet {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET is required."})
				return
			}
			app.mu.Lock()
			folder := ""
			if app.vmReceive.receiver != nil {
				folder = app.vmReceive.receiver.Folder()
			}
			app.mu.Unlock()

			isHyperV := vmHyperVHere()
			caps := []string{"volsync", "boothere", "livecut", "permanent", "netuse", "drive-expansion", "fixed-disks", "cascade", "disk-identity", "rollback-release", "start-copies", "stop-cutover", "restart-prepared"}
			if isHyperV {
				caps = append(caps, "failover")
			}

			app.volsync.mu.Lock()
			vsRunning := app.volsync.running
			loadedPlan := app.vsLoadLocked()
			hasCreds := vsServiceCanRunPlan(true, loadedPlan, app.volsync.password) && app.volsync.signIns.Usable(loadedPlan, app.volsync.password, time.Now())
			app.volsync.mu.Unlock()

			app.boothere.mu.Lock()
			bhRunning := app.boothere.running != ""
			app.boothere.mu.Unlock()

			lc := app.lcViewNow()
			lcRunning := lc != nil && lc.Running

			failoverCount := 0
			if list, err := app.replFailoverStore().Load(); err == nil {
				failoverCount = len(list)
			}

			info := replTargetInfo{
				OK:              true,
				Computer:        app.computerName,
				OS:              targetServiceOSCaption(),
				Version:         appVersion,
				IsHyperV:        isHyperV,
				RunningFromVHD:  permIsNativeVHDBoot(),
				Folder:          folder,
				Capabilities:    caps,
				VolSyncRunning:  vsRunning,
				LiveCutRunning:  lcRunning,
				BootHereRunning: bhRunning,
				VolSyncHasCreds: hasCreds,
				VolSyncPlan:     app.vsPlanCopy(),
				LiveCut:         lc,
				BootHereRecord:  app.bhLoadRecord(),
				PermanentRecord: app.bhRefreshPermanentRecord(),
				FailoverCount:   failoverCount,
			}
			info.Capabilities = append(info.Capabilities, "swap-precheck", lcTimeCapability)
			info.LiveCutAt = app.lcTimeNow()
			vsNoteDestProblems(info.VolSyncPlan, vsCheckDest)
			if vsFilesSystem(info.VolSyncPlan) {
				app.sfCheckKick()
				info.SwapCheck = app.sfCheckLoad()
			}
			if app.serviceMode {
				info.StartupChecks = serviceHoldsStartupChecks(app.replConsole())
				app.mu.Lock()
				receiver := app.vmReceive.receiver
				app.mu.Unlock()
				if receiver != nil {
					info.Receiving = receiver.Receiving()
				}
			}
			if s := app.repl.service; app.serviceMode && s != nil {
				info.MonitorVersion = rmProtocol
				info.Capabilities = append(info.Capabilities, "background-alerts")
				info.Monitors, info.MonitorProblem = s.journal.snapshot()
			}
			writeJSON(w, http.StatusOK, info)
			if line := app.lcReports.Fetched(req.RemoteAddr, lc); line != "" {
				app.jobLog(lc.Job, "Live cutover: %s", line)
			}

		case "joblog":
			// Rule 300: this target's lines of one job for the console's
			// Show log.
			if req.Method != http.MethodGet {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET is required."})
				return
			}
			job := strings.TrimSpace(req.URL.Query().Get("job"))
			if job == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The job is missing."})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "lines": app.jobLogs().Tail(job, jlMaxLines)})

		case "source-link":
			if req.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST is required."})
				return
			}
			var link targetSourceLink
			dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, 64*1024))
			if err := dec.Decode(&link); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The source link request was invalid."})
				return
			}
			defer func() { link.Key = "" }()
			if strings.TrimSpace(link.Address) == "" || vmNormalizeThumbprint(link.Thumbprint) == "" || strings.TrimSpace(link.Key) == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The source agent address, certificate thumbprint, or key is missing."})
				return
			}
			console := app.replConsole()
			if console == nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "The agent store on this target could not be opened."})
				return
			}
			if err := console.saveSourceLink(link.ID, link.Name, link.Address, link.Thumbprint, link.Key, link.AddOnly); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})

		case "volsync-creds":
			if req.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST is required."})
				return
			}
			var creds struct {
				Source   string `json:"source"`
				User     string `json:"user"`
				Password string `json:"password"`
				Remember bool   `json:"remember"`
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, 64*1024))
			if err := dec.Decode(&creds); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The drive-copy account request was invalid."})
				return
			}
			defer func() { creds.Password = "" }()
			srcHost := strings.TrimSpace(creds.Source)
			srcUser := strings.TrimSpace(creds.User)
			if srcHost == "" || srcUser == "" || creds.Password == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The source server, account, or password is missing."})
				return
			}
			if creds.Remember && app.serviceMode {
				if store := app.vcRememberStore(); store != nil {
					_ = store.SetEnabled(true)
					_ = store.Remember(vsRememberKey(srcHost), srcUser, creds.Password, "", time.Now())
				}
			}
			app.volsync.mu.Lock()
			if plan := app.vsLoadLocked(); plan != nil && ffSameServer(plan.Source, srcHost) {
				if strings.TrimSpace(plan.User) == "" {
					plan.User = srcUser
				}
				if strings.EqualFold(strings.TrimSpace(plan.User), srcUser) {
					app.volsync.password = creds.Password
					for i := range plan.Pairs {
						if plan.Pairs[i].Resume && plan.Pairs[i].Note == vsPasswordNote(plan.User) {
							plan.Pairs[i].Note = vsInterruptedNote
						}
					}
					app.vsSaveLocked()
				}
			}
			app.volsync.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})

		case "native-reservation":
			app.nativeTargetHandler(w, req)
		case "drive-expansion":
			app.handleGrowthTarget(w, req)
		case "volsync":
			if req.Method == http.MethodPost {
				rawBody, err := io.ReadAll(io.LimitReader(req.Body, 2<<20+1))
				if err != nil || len(rawBody) > 2<<20 {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The request could not be read or was too large."})
					return
				}
				var peek struct {
					SourceLink *targetSourceLink `json:"sourceLink"`
					Remember   *bool             `json:"remember"`
				}
				if json.Unmarshal(rawBody, &peek) == nil {
					if peek.SourceLink != nil && strings.TrimSpace(peek.SourceLink.Address) != "" && strings.TrimSpace(peek.SourceLink.Key) != "" {
						console := app.replConsole()
						if console == nil {
							peek.SourceLink.Key = ""
							writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "The agent store on this target could not be opened."})
							return
						}
						err := console.UpsertLink(peek.SourceLink.ID, peek.SourceLink.Name, peek.SourceLink.Address, peek.SourceLink.Thumbprint, peek.SourceLink.Key)
						peek.SourceLink.Key = ""
						if err != nil {
							writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
							return
						}
					}
					if peek.Remember != nil && *peek.Remember && app.serviceMode {
						_ = app.vcRememberStore().SetEnabled(true)
					}
				}
				req.Body = io.NopCloser(bytes.NewReader(rawBody))
				req.ContentLength = int64(len(rawBody))
			}
			app.handleVolSync(w, req)

		case "boothere":
			app.handleBootHere(w, req)
			if req.Method == http.MethodPost && syncHolds != nil {
				syncHolds()
			}

		case "rolled-back":
			// Rule 344: a console's Roll back the move tells this target,
			// so it removes its boot entry or files swap for the job and
			// releases the copy it held, and the next round copies again.
			if req.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST is required."})
				return
			}
			var in struct {
				Job string `json:"job"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4*1024)).Decode(&in); err != nil || strings.TrimSpace(in.Job) == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The job is missing."})
				return
			}
			note := app.lmCleanTarget(strings.TrimSpace(in.Job))
			if syncHolds != nil {
				syncHolds()
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": note})

		case "failover":
			app.handleReplFailover(w, req)
			if req.Method == http.MethodPost && syncHolds != nil {
				syncHolds()
			}

		case "swapcheck":
			// The Windows swap check (rule 292), asked for by a console's
			// readiness: check again, or download the drivers and check.
			if req.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST is required."})
				return
			}
			var in struct {
				Drivers bool `json:"drivers"`
			}
			_ = json.NewDecoder(http.MaxBytesReader(w, req.Body, 4096)).Decode(&in)
			ctx, cancel := context.WithTimeout(req.Context(), 2*time.Hour)
			c, err := app.sfCheckNow(ctx, in.Drivers)
			cancel()
			if err != nil && c == nil {
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "swapCheck": c})

		case "livecut":
			if req.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST is required."})
				return
			}
			var liveReq targetLiveCutRequest
			dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, 64*1024))
			if err := dec.Decode(&liveReq); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The live cutover request was invalid."})
				return
			}
			if liveReq.Rehearse {
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "Update the console and source agent. A rehearsal cannot start a live cutover."})
				return
			}
			if liveReq.Action == lcActUnschedule {
				if err := app.lcTimeCancel(strings.TrimSpace(liveReq.Agent), strings.TrimSpace(liveReq.Job)); err != nil {
					writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error()})
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true})
				return
			}
			if liveReq.Action != "" && liveReq.Action != lcActSchedule {
				if !lcActionKnown(liveReq.Action) {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Unknown action."})
					return
				}
				answer, msg := app.lcAction(lcActionRequest{Action: liveReq.Action, Agent: liveReq.Agent, Job: liveReq.Job, Part: liveReq.Part, Accept: liveReq.Accept, Service: liveReq.Service, By: liveReq.By, Console: liveReq.Console,
					Method: liveReq.Method, Confirmed: liveReq.Confirmed, BMC: liveReq.BMC, BMCUser: liveReq.BMCUser, BMCPass: liveReq.BMCPass, Thumbprint: liveReq.Thumbprint})
				liveReq.BMCPass = ""
				if msg != nil {
					writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": msg.Say + " " + msg.Do})
					return
				}
				writeJSON(w, http.StatusOK, answer)
				return
			}
			if liveReq.SourceLink != nil {
				defer func() {
					if liveReq.SourceLink != nil {
						liveReq.SourceLink.Key = ""
					}
				}()
			}
			if liveReq.SourceLink != nil && strings.TrimSpace(liveReq.SourceLink.Address) != "" && strings.TrimSpace(liveReq.SourceLink.Key) != "" {
				console := app.replConsole()
				if console == nil {
					writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "The agent store on this target could not be opened."})
					return
				}
				if err := console.UpsertLink(liveReq.SourceLink.ID, liveReq.SourceLink.Name, liveReq.SourceLink.Address, liveReq.SourceLink.Thumbprint, liveReq.SourceLink.Key); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
					return
				}
			}
			agentID := strings.TrimSpace(liveReq.Agent)
			jobID := strings.TrimSpace(liveReq.Job)
			if agentID == "" || jobID == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The job or agent ID is missing."})
				return
			}
			console := app.replConsole()
			if console == nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "The agent store on this target could not be opened."})
				return
			}
			client, err := console.Client(agentID)
			if err != nil {
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "The source agent link on this target is missing: " + err.Error()})
				return
			}
			plan := app.lcBoundPlan(agentID, jobID)
			if plan == nil {
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "No live drive copy plan on this target is linked to that job."})
				return
			}
			if liveReq.Action == lcActSchedule {
				if liveReq.At == nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "The time is missing."})
					return
				}
				if err := app.lcTimeSet(agentID, jobID, plan, *liveReq.At, liveReq.FinalVerify); err != nil {
					writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error()})
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "live": true})
				return
			}
			if err := app.startLiveCutover(client, agentID, jobID, plan, liveReq.Rehearse, liveReq.OffStayed, liveReq.FinalVerify); err != nil {
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "live": true})

		case "netuse":
			if req.Method != http.MethodGet {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET is required."})
				return
			}
			app.handleNetUse(w, req)

		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		}
	})
}

func (a *application) syncReplicationStateBetween(srcDir, dstDir string) {
	if srcDir == "" || dstDir == "" || strings.EqualFold(filepath.Clean(srcDir), filepath.Clean(dstDir)) {
		return
	}
	for _, name := range targetReplicationFiles {
		_ = targetSyncFileIfNewer(filepath.Join(srcDir, name), filepath.Join(dstDir, name))
	}
}

func (a *application) syncReplicationStateToService() {
	if a == nil || a.update.appDataRoot == "" || a.serviceMode {
		return
	}
	serviceDir := vmReceiverServiceDataDir()
	src := filepath.Join(a.update.appDataRoot, "Replication")
	dst := filepath.Join(serviceDir, "Replication")
	a.syncReplicationStateBetween(src, dst)
	a.syncAgentsToServiceDir(serviceDir)
	a.syncVolSyncCredsToServiceDir(serviceDir)
}

func (a *application) syncAgentsToServiceDir(serviceDir string) {
	if a == nil || serviceDir == "" {
		return
	}
	console := a.replConsole()
	if console == nil {
		return
	}
	records := console.Records()
	var withKeys []replAgentRecord
	for _, rec := range records {
		if rec.key != "" && strings.TrimSpace(rec.Address) != "" && vmNormalizeThumbprint(rec.Thumbprint) != "" {
			withKeys = append(withKeys, rec)
		}
	}
	if len(withKeys) == 0 {
		return
	}
	svcConsole, err := newReplConsole(filepath.Join(serviceDir, "Replication", "agents.json"), vmSealMachine, replUnseal)
	if err != nil {
		return
	}
	for i := range withKeys {
		rec := withKeys[i]
		_ = svcConsole.UpsertLink(rec.ID, rec.Name, rec.Address, rec.Thumbprint, rec.key)
		withKeys[i].key = ""
	}
}

func (a *application) syncVolSyncCredsToServiceDir(serviceDir string) {
	if a == nil || serviceDir == "" {
		return
	}
	type credEntry struct {
		server string
		user   string
		pw     string
	}
	var entries []credEntry
	if store := a.vcRememberStore(); store != nil && store.Enabled() {
		for _, srv := range store.Servers() {
			low := strings.ToLower(strings.TrimSpace(srv))
			if !strings.HasPrefix(low, "volsync:") && !strings.HasPrefix(low, replPushRememberPrefix) {
				continue
			}
			u, pw, _, ok := store.Get(srv)
			u = strings.TrimSpace(u)
			if ok && u != "" && pw != "" {
				entries = append(entries, credEntry{server: srv, user: u, pw: pw})
			}
		}
	}
	a.volsync.mu.Lock()
	plan := a.vsLoadLocked()
	memPW := a.volsync.password
	a.volsync.mu.Unlock()
	if plan != nil && strings.TrimSpace(plan.Source) != "" && strings.TrimSpace(plan.User) != "" && memPW != "" {
		entries = append(entries, credEntry{
			server: vsRememberKey(plan.Source),
			user:   strings.TrimSpace(plan.User),
			pw:     memPW,
		})
	}
	if len(entries) == 0 {
		return
	}
	svcStore := newVCRemember(filepath.Join(serviceDir, "Settings", "vcenter-signins.json"), vmSealMachine, replUnseal)
	if svcStore == nil {
		for i := range entries {
			entries[i].pw = ""
		}
		return
	}
	_ = svcStore.SetEnabled(true)
	now := time.Now()
	for i := range entries {
		_ = svcStore.Remember(entries[i].server, entries[i].user, entries[i].pw, "", now)
		entries[i].pw = ""
	}
}

func (a *application) syncLocalServiceLinksAndCreds(client replTargetAPI, remotePlan *vsPlan) {
	if a == nil || client == nil || a.serviceMode {
		return
	}
	if console := a.replConsole(); console != nil {
		for _, rec := range console.Records() {
			if rec.key == "" || strings.TrimSpace(rec.Address) == "" || vmNormalizeThumbprint(rec.Thumbprint) == "" {
				continue
			}
			link := targetSourceLink{
				ID:         rec.ID,
				Name:       rec.Name,
				Address:    rec.Address,
				Thumbprint: rec.Thumbprint,
				Key:        rec.key,
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = client.UpsertSourceLink(ctx, link)
			cancel()
			link.Key = ""
		}
	}
	plan := remotePlan
	if plan == nil {
		plan = a.vsPlanCopy()
	}
	if plan == nil || strings.TrimSpace(plan.Source) == "" {
		return
	}
	var user, pw string
	a.volsync.mu.Lock()
	guiPlan := a.vsLoadLocked()
	if strings.TrimSpace(plan.User) != "" && guiPlan != nil && ffSameServer(guiPlan.Source, plan.Source) && strings.EqualFold(strings.TrimSpace(guiPlan.User), strings.TrimSpace(plan.User)) && a.volsync.password != "" {
		user, pw = strings.TrimSpace(plan.User), a.volsync.password
	}
	a.volsync.mu.Unlock()
	if pw == "" {
		store := a.vcRememberStore()
		if strings.TrimSpace(plan.User) != "" {
			if foundPW, ok := vsFindRememberedPassword(store, plan.Source, plan.User); ok {
				user, pw = strings.TrimSpace(plan.User), foundPW
			}
		} else if foundUser, foundPW, ok := vsFindRememberedAccountForSource(store, plan.Source); ok {
			user, pw = foundUser, foundPW
		}
	}
	if user == "" || pw == "" {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"source":   plan.Source,
		"user":     user,
		"password": pw,
		"remember": true,
	})
	pw = ""
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_, _, _, _ = client.Proxy(ctx, http.MethodPost, "volsync-creds", "", payload)
	cancel()
	for i := range payload {
		payload[i] = 0
	}
}

func (a *application) syncReplicationStateFromService() {
	if a == nil || a.update.appDataRoot == "" || a.serviceMode {
		return
	}
	src := filepath.Join(vmReceiverServiceDataDir(), "Replication")
	dst := filepath.Join(a.update.appDataRoot, "Replication")
	a.syncReplicationStateBetween(src, dst)
	a.volsync.mu.Lock()
	a.volsync.loaded = false
	a.volsync.plan = nil
	_ = a.vsLoadLocked()
	a.volsync.mu.Unlock()
}
