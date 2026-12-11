//go:build windows
// +build windows

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// replAgentVSSAPI is an optional extension on replAgentAPI so existing test
// fakes that implement replAgentAPI continue compiling unchanged.
type replAgentVSSAPI interface {
	VSSAudit(ctx context.Context) (*vssAuditReport, error)
	VSSSetCap(ctx context.Context, volume string, maxBytes int64) (*vssAuditReport, error)
}

var (
	vssStoreMu  sync.Mutex
	vssStoreOne *vssProfileStore

	vssSyncMu       sync.Mutex
	vssSyncInflight = map[string]bool{}
	vssSyncLast     = map[string]time.Time{}
)

const vssAutoRefreshCooldown = 5 * time.Minute

func (a *application) vssProfiles() *vssProfileStore {
	path := filepath.Join(a.update.appDataRoot, "Replication", "vss-profiles.json")
	vssStoreMu.Lock()
	defer vssStoreMu.Unlock()
	if vssStoreOne == nil || vssStoreOne.path != path {
		vssStoreOne = newVSSProfileStore(path)
	}
	return vssStoreOne
}

func (a *application) vssConsoleIfReady() *replConsole {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	c := a.replConsoleLocked()
	a.mu.Unlock()
	return c
}

func (a *application) vssResolveAgentForServer(agentID, server string) (string, string) {
	agentID = strings.TrimSpace(agentID)
	server = strings.TrimSpace(asHostOf(server))
	console := a.vssConsoleIfReady()
	if console == nil {
		return agentID, server
	}
	if agentID != "" {
		if rec, ok := console.Record(agentID); ok {
			if server == "" {
				if rec.Name != "" {
					server = rec.Name
				} else {
					server = asHostOf(rec.Address)
				}
			}
			return agentID, server
		}
	}
	if server != "" {
		rows, _ := console.Rows()
		for _, r := range rows {
			if ffSameServer(r.Live.Computer, server) || ffSameServer(r.Name, server) || ffSameServer(asHostOf(r.Address), server) {
				if agentID == "" {
					agentID = r.ID
				}
				if r.Live.Computer != "" {
					server = r.Live.Computer
				}
				break
			}
		}
	}
	return agentID, server
}

func (a *application) vssFetchSourceProfile(ctx context.Context, agentID, server string, force bool) (*vssProfileRecord, string, error) {
	store := a.vssProfiles()
	resolvedID, resolvedHost := a.vssResolveAgentForServer(agentID, server)
	cached := store.Find(resolvedID, resolvedHost)
	if !force && cached != nil {
		return cached, "", nil
	}
	if resolvedID == "" {
		if cached != nil {
			return cached, "", nil
		}
		if resolvedHost == "" {
			return nil, "", nil
		}
		return nil, "Pair the replication agent on " + resolvedHost + " to inspect its Shadow Copy storage automatically.", nil
	}
	console := a.vssConsoleIfReady()
	if console == nil {
		if cached != nil {
			return cached, "", nil
		}
		return nil, "Replication agent records could not be opened.", nil
	}
	client, err := console.Client(resolvedID)
	if err != nil {
		if cached != nil {
			return cached, "Showing the last recorded Shadow Copy check (" + err.Error() + ").", nil
		}
		return nil, err.Error(), nil
	}
	vssClient, ok := client.(replAgentVSSAPI)
	if !ok {
		if cached != nil {
			return cached, "This paired agent connection does not support Shadow Copy inspection yet.", nil
		}
		return nil, "This paired agent connection does not support Shadow Copy inspection yet.", nil
	}
	report, err := vssClient.VSSAudit(ctx)
	if err != nil {
		if errors.Is(err, errReplAgentNoVSSAudit) {
			note := "The replication agent on " + vmNonEmpty(resolvedHost, "this server") + " is an older version without automatic Shadow Copy inspection. Update the agent to inspect automatically."
			return cached, note, nil
		}
		if cached != nil {
			return cached, "Could not refresh from " + vmNonEmpty(resolvedHost, "the old server") + " just now (" + err.Error() + "). Showing the last saved inspection.", nil
		}
		return nil, "Could not read Shadow Copy settings from " + vmNonEmpty(resolvedHost, "the old server") + ": " + err.Error(), nil
	}
	if report != nil {
		if saveErr := store.Save(resolvedID, vmNonEmpty(resolvedHost, report.Computer), report); saveErr != nil {
			a.vmwareLog("VSS profile save failed for %s: %v", vmNonEmpty(resolvedHost, resolvedID), saveErr)
		}
	}
	return store.Find(resolvedID, resolvedHost), "", nil
}

func (a *application) vssRefreshSourceAsync(agentID, server string) {
	resolvedID, resolvedHost := a.vssResolveAgentForServer(agentID, server)
	if resolvedID == "" && resolvedHost == "" {
		return
	}
	key := strings.ToLower(resolvedID) + "|" + strings.ToLower(resolvedHost)
	now := time.Now()
	vssSyncMu.Lock()
	if vssSyncInflight[key] {
		vssSyncMu.Unlock()
		return
	}
	if last, ok := vssSyncLast[key]; ok && now.Sub(last) < vssAutoRefreshCooldown {
		vssSyncMu.Unlock()
		return
	}
	vssSyncInflight[key] = true
	vssSyncLast[key] = now
	vssSyncMu.Unlock()

	go func() {
		defer func() {
			vssSyncMu.Lock()
			delete(vssSyncInflight, key)
			vssSyncMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _, _ = a.vssFetchSourceProfile(ctx, resolvedID, resolvedHost, true)
	}()
}

func (a *application) vssWriteResponse(response http.ResponseWriter, agentID, server, targetHost, user, password string, forceSource, auditTarget bool, result *vssApplyResult) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	srcRec, sourceNote, _ := a.vssFetchSourceProfile(ctx, agentID, server, forceSource)
	var srcReport *vssAuditReport
	var srcUpdated *time.Time
	if srcRec != nil {
		srcReport = srcRec.Report
		t := srcRec.Updated
		srcUpdated = &t
	}

	var tgtReport *vssAuditReport
	tgtErr := ""
	targetTrimmed := strings.TrimSpace(targetHost)
	if auditTarget || targetTrimmed != "" {
		tHost := targetTrimmed
		if strings.EqualFold(tHost, "local") {
			tHost = ""
		}
		rep, err := vssAuditRemote(tHost, user, password)
		if err != nil {
			tgtErr = err.Error()
		} else {
			tgtReport = rep
		}
	}

	plan := vssBuildPostCutoverPlan(srcReport, tgtReport)
	localHost, _ := os.Hostname()
	out := map[string]any{
		"ok":               true,
		"source":           srcReport,
		"sourceUpdated":    srcUpdated,
		"sourceNote":       sourceNote,
		"target":           tgtReport,
		"targetError":      tgtErr,
		"plan":             plan,
		"computer":         localHost,
		"administrator":    isAdministrator(),
		"canOpenWindowsUI": true,
	}
	if result != nil {
		out["result"] = result
	}
	writeJSON(response, http.StatusOK, out)
}

func (a *application) handleReplVSS(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	if request.Method == http.MethodGet {
		q := request.URL.Query()
		agent := strings.TrimSpace(q.Get("agent"))
		server := strings.TrimSpace(q.Get("server"))
		target := strings.TrimSpace(q.Get("target"))
		refresh := q.Get("refresh") == "1" || strings.EqualFold(q.Get("refresh"), "true")
		a.vssWriteResponse(response, agent, server, target, "", "", refresh, target != "", nil)
		return
	}
	if request.Method != http.MethodPost {
		writeUserError(response, http.StatusMethodNotAllowed, &userMsg{Say: "Use GET or POST for Shadow Copy checks."})
		return
	}

	var body struct {
		Action         string             `json:"action"`
		Agent          string             `json:"agent"`
		Server         string             `json:"server"`
		Target         string             `json:"target"`
		User           string             `json:"user"`
		Password       string             `json:"password"`
		Refresh        bool               `json:"refresh"`
		SetCaps        []vssApplyCapSpec  `json:"setCaps"`
		CreateTasks    []vssApplyTaskSpec `json:"createTasks"`
		DisableOrphans []string           `json:"disableOrphans"`
		ConfirmText    string             `json:"confirmText"`
		Confirm        bool               `json:"confirm"`
	}
	if !decodeVMwareRequest(response, request, &body) {
		return
	}

	switch strings.ToLower(strings.TrimSpace(body.Action)) {
	case "open-ui":
		if err := vssOpenWindowsShadowCopiesUI(); err != nil {
			writeUserError(response, http.StatusBadRequest, &userMsg{
				Say: err.Error(),
				Do:  "If this Windows edition does not include Shared Folders, apply caps and schedules right here in this window.",
			})
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})

	case "", "inspect":
		target := strings.TrimSpace(body.Target)
		auditTarget := target != "" || (body.Agent == "" && body.Server == "")
		if auditTarget && target == "" {
			target = "local"
		}
		a.vssWriteResponse(response, body.Agent, body.Server, target, strings.TrimSpace(body.User), body.Password, body.Refresh, auditTarget, nil)

	case "apply":
		target := strings.TrimSpace(body.Target)
		isLocal := target == "" || strings.EqualFold(target, "local") || vssIsLocalComputer(target)
		if isLocal && !isAdministrator() {
			writeUserError(response, http.StatusForbidden, &userMsg{
				Say: "Changing Shadow Copy storage caps and schedules on this computer requires administrator rights.",
				Do:  "Close the application and open it again with Run as administrator.",
			})
			return
		}
		if !a.beginCriticalOperation() {
			writeUserError(response, http.StatusConflict, &userMsg{
				Say: "An application update is being installed.",
				Do:  "Try again once the restart finishes.",
			})
			return
		}
		defer a.endCriticalOperation()

		localHost, _ := os.Hostname()
		expected := asHostOf(target)
		reqTarget := target
		if isLocal {
			reqTarget = ""
			expected = localHost
			if expected == "" {
				expected = asHostOf(body.Server)
			}
		}
		req := vssApplyRequest{
			Target:         reqTarget,
			User:           strings.TrimSpace(body.User),
			Password:       body.Password,
			SetCaps:        body.SetCaps,
			CreateTasks:    append([]vssApplyTaskSpec(nil), body.CreateTasks...),
			DisableOrphans: body.DisableOrphans,
			ConfirmText:    strings.TrimSpace(body.ConfirmText),
			Confirm:        body.Confirm,
		}
		if len(req.CreateTasks) > 0 {
			resolvedID, resolvedHost := a.vssResolveAgentForServer(body.Agent, body.Server)
			srcRec := a.vssProfiles().Find(resolvedID, resolvedHost)
			if srcRec == nil && (body.Agent != resolvedID || body.Server != resolvedHost) {
				srcRec = a.vssProfiles().Find(body.Agent, body.Server)
			}
			if srcRec != nil && srcRec.Report != nil {
				for i := range req.CreateTasks {
					if strings.TrimSpace(req.CreateTasks[i].SourceXML) != "" {
						continue
					}
					wantLetter := vssDriveLetterUpper(req.CreateTasks[i].Letter)
					wantGUID := vssCanonicalVolumeGUID(req.CreateTasks[i].VolumeGUID)
					for _, sv := range srcRec.Report.Volumes {
						if sv.Schedule == nil || strings.TrimSpace(sv.Schedule.RawXML) == "" {
							continue
						}
						svLetter := vssDriveLetterUpper(sv.Letter)
						svGUID := vssCanonicalVolumeGUID(sv.VolumeGUID)
						if (wantLetter != "" && svLetter == wantLetter) || (wantGUID != "" && svGUID == wantGUID) {
							req.CreateTasks[i].SourceXML = sv.Schedule.RawXML
							break
						}
					}
				}
			}
		}
		res, err := vssApplyPostCutoverPlan(req, expected)
		if err != nil {
			writeUserError(response, http.StatusBadRequest, &userMsg{
				Say:     err.Error(),
				Do:      "Check the permissions, confirmation text, and selected drives, then try again.",
				Details: err.Error(),
			})
			return
		}
		auditTarget := reqTarget
		if isLocal {
			auditTarget = "local"
		}
		a.vssWriteResponse(response, body.Agent, body.Server, auditTarget, req.User, req.Password, false, true, &res)

	default:
		writeUserError(response, http.StatusBadRequest, &userMsg{Say: "Unknown Shadow Copy action."})
	}
}
