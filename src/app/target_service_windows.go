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

	ctx, cancel := context.WithCancel(context.Background())
	go app.volSyncSchedulerCtx(ctx)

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
			caps := []string{"volsync", "boothere", "livecut", "permanent"}
			if isHyperV {
				caps = append(caps, "failover")
			}

			app.volsync.mu.Lock()
			vsRunning := app.volsync.running
			app.volsync.mu.Unlock()

			app.boothere.mu.Lock()
			bhRunning := app.boothere.running != ""
			app.boothere.mu.Unlock()

			lc := app.livecut.View()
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
				VolSyncPlan:     app.vsPlanCopy(),
				LiveCut:         lc,
				BootHereRecord:  app.bhLoadRecord(),
				PermanentRecord: app.bhRefreshPermanentRecord(),
				FailoverCount:   failoverCount,
			}
			writeJSON(w, http.StatusOK, info)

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
			if err := console.UpsertLink(link.ID, link.Name, link.Address, link.Thumbprint, link.Key); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})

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

		case "failover":
			app.handleReplFailover(w, req)
			if req.Method == http.MethodPost && syncHolds != nil {
				syncHolds()
			}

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
			if err := app.startLiveCutover(client, agentID, jobID, plan); err != nil {
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "live": true})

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
	src := filepath.Join(a.update.appDataRoot, "Replication")
	dst := filepath.Join(vmReceiverServiceDataDir(), "Replication")
	a.syncReplicationStateBetween(src, dst)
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
