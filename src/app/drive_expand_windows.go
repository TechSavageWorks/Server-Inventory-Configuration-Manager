package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Preserve the console shortcut and copies of SIMM renamed by older
// releases. The dedicated Drive Extender has its own entry point.
func growStartup(exe string, args []string) bool {
	return strings.EqualFold(filepath.Base(exe), "Extend-Windows-Drive.exe") ||
		(len(args) > 0 && args[0] == "--extend-drive")
}

// A preview belongs to one open console. Applying consumes a random, expiring
// reference to the stored plan, never a size or disk supplied by the browser.
type growPreview struct {
	id, target string
	plan       growPlan
	until      time.Time
}
type growActivity struct {
	ID      string     `json:"id"`
	Target  string     `json:"target"`
	Job     string     `json:"job,omitempty"`
	Running bool       `json:"running"`
	Success bool       `json:"success"`
	Steps   []string   `json:"steps"`
	Error   string     `json:"error,omitempty"`
	After   *growFacts `json:"after,omitempty"`
	Backup  string     `json:"backup,omitempty"`
	Log     string     `json:"log,omitempty"`
}
type growConsole struct {
	mu       sync.Mutex
	inline   vmTargetConnection
	review   *growPreview
	activity growActivity
	stopping bool
	writes   sync.WaitGroup
}

func (ui *growConsole) stopAndWait() {
	ui.mu.Lock()
	ui.stopping = true
	ui.mu.Unlock()
	ui.writes.Wait()
}

type growInput struct {
	Action     string `json:"action"`
	Target     string `json:"target"`
	Server     string `json:"server"`
	User       string `json:"user"`
	Password   string `json:"password"`
	Thumbprint string `json:"thumbprint"`
	VMID       string `json:"vmId"`
	Job        string `json:"job"`
	Letter     string `json:"letter"`
	Bytes      int64  `json:"bytes"`
	UseFree    bool   `json:"useFree"`
	ID         string `json:"id"`
	Backup     bool   `json:"backup"`
	Confirm    bool   `json:"confirm"`
}
type growCall func(context.Context, growTargetInput) growTargetResult

func growRemote(client replTargetAPI) growCall {
	return func(ctx context.Context, in growTargetInput) growTargetResult {
		raw, err := json.Marshal(in)
		if err != nil {
			return growTargetFail(err)
		}
		status, _, body, err := client.Proxy(ctx, http.MethodPost, "drive-expansion", "", raw)
		if err != nil {
			if in.Action == "apply" {
				return growTargetFail(errors.New("Contact with the target was lost. The Windows operation may still be running. Keep the snapshot and rescan before making another change"))
			}
			return growTargetFail(errors.New("The Windows Target Service did not answer. Check its connection and try again"))
		}
		if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
			return growTargetFail(errors.New("Update the Target Service on this Windows machine to use drive expansion"))
		}
		var out growTargetResult
		if status != http.StatusOK || json.Unmarshal(body, &out) != nil || (!out.OK && out.Error == "") {
			return growTargetFail(errors.New("The Windows Target Service refused the drive request. Check the pairing and service version"))
		}
		return out
	}
}

func (a *application) growEndpoint(target string) (growCall, error) {
	if target == "" || target != strings.TrimSpace(target) || a.serviceMode {
		return nil, errors.New("Choose the Windows target explicitly")
	}
	if driveOnly {
		if target != "_local" {
			return nil, errors.New("Drive Extender only works on this computer")
		}
		return func(_ context.Context, in growTargetInput) growTargetResult {
			return a.runGrowTarget(in, a.growScript)
		}, nil
	}
	if target == "_local" {
		target = ""
	}
	client, remote, err := a.targetClientForRequest(target)
	if err != nil {
		return nil, err
	}
	if remote {
		return growRemote(client), nil
	}
	if target != "" {
		return nil, errors.New("The selected target is unavailable")
	}
	if _, running := vmReceiverServiceStatus(); running {
		return nil, errors.New("The local Target Service could not be reached. Restore the connection before expanding a drive")
	}
	return func(_ context.Context, in growTargetInput) growTargetResult { return a.runGrowTarget(in, a.growScript) }, nil
}

// Reuse Discovery and platform move sign-ins without changing either tool's
// selected VM. A sign-in made inside the wizard is kept only in memory.
func (a *application) growConnections() map[string]vmTargetConnection {
	all := make(map[string]vmTargetConnection)
	if !driveOnly {
		a.growAddConsoleConnections(all)
	}
	a.growUI.mu.Lock()
	inline := a.growUI.inline
	a.growUI.mu.Unlock()
	if inline.Password != "" {
		all[strings.ToLower(inline.Server)] = inline
	}
	return all
}

func (a *application) growAddConsoleConnections(all map[string]vmTargetConnection) {
	a.kvm.mu.Lock()
	for _, session := range a.kvm.list {
		if session.Source == vmSourceHyperCore && session.API.Password != "" {
			all[strings.ToLower(session.Server)] = session.API
		}
	}
	a.kvm.mu.Unlock()
	a.mu.Lock()
	c := a.vmware.target.connection
	a.mu.Unlock()
	if c.Platform == vmTargetScale && c.Password != "" {
		all[strings.ToLower(c.Server)] = c
	}
}

func growCluster(c vmTargetConnection) (*vmHyperCore, error) {
	client, err := newVMHyperCore(c)
	if err != nil {
		return nil, err
	}
	// A disk change must be made on the exact endpoint the operator chose.
	client.http.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client, nil
}
func (a *application) growScale(server string) (*vmHyperCore, error) {
	c, ok := a.growConnections()[strings.ToLower(server)]
	if !ok {
		return nil, errors.New("Connect to Scale again. The cluster session is no longer open")
	}
	return growCluster(c)
}

func (a *application) growOptions() map[string]any {
	list := []string{}
	for _, c := range a.growConnections() {
		list = append(list, c.Server)
	}
	sort.Strings(list)
	type choice struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	targets := []choice{{"_local", a.computerName + " (this computer)"}}
	if !driveOnly {
		if t := a.replTargets(); t != nil {
			for _, row := range t.List() {
				targets = append(targets, choice{row.ID, vmNonEmpty(row.Name, row.Address)})
			}
		}
	}
	a.growUI.mu.Lock()
	defer a.growUI.mu.Unlock()
	return map[string]any{"ok": true, "targets": targets, "servers": list, "inline": a.growUI.inline.Server, "activity": a.growUI.activity}
}

func (a *application) handleGrowth(w http.ResponseWriter, r *http.Request) {
	if !a.requireAuthorization(w, r) {
		return
	}
	var in growInput
	if !decodeVMwareRequest(w, r, &in) {
		return
	}
	if driveOnly && (in.Job != "" || in.VMID != "" || (in.Target != "" && in.Target != "_local")) {
		vmTargetFail(w, http.StatusBadRequest, "Drive Extender only works on this computer.")
		return
	}
	ui := &a.growUI
	fail := func(err error) {
		var cert *vmCertificateError
		if errors.As(err, &cert) {
			writeJSON(w, 409, map[string]any{"ok": false, "certificate": cert, "error": cert.Error()})
			return
		}
		vmTargetFail(w, 400, err.Error())
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	switch in.Action {
	case "options":
		writeJSON(w, 200, a.growOptions())
	case "status":
		ui.mu.Lock()
		out := ui.activity
		if in.ID != "" && in.ID != out.ID {
			ui.mu.Unlock()
			fail(errors.New("Refresh to see the current drive operation"))
			return
		}
		out.Steps = append([]string{}, out.Steps...)
		ui.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "activity": out})
	case "forget", "connect":
		var account vmTargetConnection
		if in.Action == "connect" {
			account = vmTargetConnection{Server: strings.TrimSpace(in.Server), Platform: vmTargetScale, User: strings.TrimSpace(in.User), Password: in.Password, Thumbprint: in.Thumbprint}
			if !vmServerPattern.MatchString(account.Server) {
				fail(errors.New("Enter the cluster host name or IP address"))
				return
			}
			client, err := growCluster(account)
			if err != nil {
				fail(err)
				return
			}
			if _, err = client.clusterVersion(ctx); err != nil {
				fail(growAPIError(err))
				return
			}
		}
		ui.mu.Lock()
		ui.inline, ui.review = account, nil
		ui.mu.Unlock()
		writeJSON(w, 200, a.growOptions())
	case "read", "match", "review":
		if in.Action == "match" && (in.Server == "" || !growLetter(in.Letter)) {
			fail(errors.New("Select a Windows drive and a connected Scale cluster"))
			return
		}
		call, err := a.growEndpoint(in.Target)
		if err != nil {
			fail(err)
			return
		}
		ui.mu.Lock()
		ui.review = nil
		busy := ui.activity.Running
		ui.mu.Unlock()
		if busy {
			fail(errors.New("Wait for the current drive operation to finish"))
			return
		}
		out := call(ctx, growTargetInput{Action: "read", Letter: in.Letter, Rescan: true})
		if !out.OK {
			fail(errors.New(out.Error))
			return
		}
		f := out.Facts
		if in.Action == "read" {
			writeJSON(w, 200, growthReadout(f, nil))
			return
		}
		if f.Block != "" {
			fail(errors.New(f.Block))
			return
		}
		if !growLetter(in.Letter) || in.Letter != f.Letter || (in.Action == "review" && ((in.UseFree && in.Bytes != 0) || (!in.UseFree && in.Bytes <= 0))) {
			fail(errors.New("Choose a final drive size or use the available space"))
			return
		}
		var disk *growScaleDisk
		if in.Server != "" {
			cluster, err := a.growScale(in.Server)
			if err != nil {
				fail(err)
				return
			}
			disk, err = cluster.growMatch(ctx, f, in.VMID)
			if err != nil {
				fail(err)
				return
			}
			if in.Action == "match" {
				writeJSON(w, 200, growthReadout(f, disk))
				return
			}
		} else if in.VMID != "" {
			fail(errors.New("Reconnect to the selected VM's Scale cluster"))
			return
		}
		plan, err := planGrowth(f, in.Bytes, disk)
		if err != nil {
			// A capacity change between Read Scale and Review must replace
			// the old match in the editor, even after a subsequent size edit.
			if disk != nil && compareGrowthCapacity(f, disk).Block != "" {
				details := growthReadout(f, disk)
				details["ok"], details["error"] = false, err.Error()
				writeJSON(w, 409, details)
				return
			}
			fail(err)
			return
		}
		plan.Job, plan.Server = in.Job, in.Server
		id, err := randomHex(24)
		if err != nil {
			fail(err)
			return
		}
		ui.mu.Lock()
		ui.review = &growPreview{id: id, target: in.Target, plan: plan, until: time.Now().Add(5 * time.Minute)}
		ui.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "plan": plan, "id": id})
	case "apply":
		if err := a.startGrowth(in); err != nil {
			fail(err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "id": in.ID})
	default:
		fail(errors.New("Unknown drive operation"))
	}
}

func (a *application) startGrowth(in growInput) error {
	if !a.beginCriticalOperation() {
		return errors.New("Wait for the update to finish")
	}
	ui := &a.growUI
	ui.mu.Lock()
	p := ui.review
	if ui.stopping || !in.Confirm || ui.activity.Running || p == nil || p.id != in.ID || time.Now().After(p.until) || (p.plan.RecoveryBytes > 0 && !in.Backup) {
		ui.mu.Unlock()
		a.endCriticalOperation()
		return errors.New("Review the current disk and confirm the operation and any required backup")
	}
	ui.review = nil
	ui.activity = growActivity{ID: p.id, Running: true, Target: p.target, Job: p.plan.Job}
	ui.writes.Add(1)
	ui.mu.Unlock()
	go func() {
		defer ui.writes.Done()
		defer a.endCriticalOperation()
		a.runGrowth(*p, in.Backup)
	}()
	return nil
}

// growSeen is told how each extension ended, for Drive Toolkit's own log.
var growSeen func(p growPlan, log string, out growTargetResult)

func (a *application) runGrowth(p growPreview, backup bool) {
	ui := &a.growUI
	var out growTargetResult
	var file *os.File
	path := ""
	log := func(message string) {
		line := uiLogStamp(time.Now()) + "  " + message
		ui.mu.Lock()
		ui.activity.Steps = append(ui.activity.Steps, line)
		ui.mu.Unlock()
		if !driveOnly {
			a.replLog("Drive expansion: " + message)
		}
		if file != nil {
			fmt.Fprintln(file, line)
			file.Sync()
		}
	}
	defer func() {
		if !out.OK {
			log("Stopped. " + out.Error)
		}
		if file != nil {
			file.Close()
		}
		ui.mu.Lock()
		ui.activity.Running = false
		ui.activity.Success, ui.activity.Error, ui.activity.Backup = out.OK, out.Error, out.Backup
		if out.OK {
			ui.activity.After = &out.Facts
		}
		ui.mu.Unlock()
	}()
	if growSeen != nil {
		defer func() { growSeen(p.plan, path, out) }()
	}
	root := filepath.Join(a.update.appDataRoot, "Drive-Expansion")
	if os.MkdirAll(root, 0700) != nil || vsCheckPlainPath(root) != nil {
		out.Error = "Could not create the operation log. Nothing was changed."
		return
	}
	path = filepath.Join(root, time.Now().UTC().Format("20060102-150405")+"-"+p.id[:10]+".txt")
	var err error
	file, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		out.Error = "Could not open the operation log. Nothing was changed."
		return
	}
	ui.mu.Lock()
	ui.activity.Log = path
	ui.mu.Unlock()
	call, err := a.growEndpoint(p.target)
	if err != nil {
		out.Error = err.Error()
		return
	}
	var cluster *vmHyperCore
	if p.plan.Scale != nil {
		cluster, err = a.growScale(p.plan.Server)
		if err != nil {
			out.Error = err.Error()
			return
		}
	}
	out = executeGrowth(p.plan, backup, call, cluster, log)
}

func executeGrowth(p growPlan, backup bool, call growCall, cluster *vmHyperCore, log func(string)) growTargetResult {
	if (p.Scale != nil) != (cluster != nil) || (p.RecoveryBytes != 0 && !backup) {
		return growTargetFail(errors.New("The reviewed connection and backup confirmation are required"))
	}
	f := p.Facts
	log(fmt.Sprintf("Rechecking %s, disk %d, %s: from %d to %d bytes.", f.Computer, f.Disk, f.Letter, f.Bytes, p.Bytes))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	held := call(ctx, growTargetInput{Action: "reserve", Plan: &p, Backup: backup})
	cancel()
	if !held.OK {
		if p.Scale != nil && compareGrowthCapacity(f, p.Scale).State == "aligned" &&
			strings.Contains(held.Error, "Scale and Windows report different disk sizes") {
			return growTargetFail(errors.New("The paired Windows Target Service rejected the small alignment difference. Update it to match this console before trying again"))
		}
		return held
	}
	if held.Ticket == "" {
		return growTargetFail(errors.New("The Windows target did not reserve this operation"))
	}
	if cluster != nil {
		log("Rechecking " + p.Server + " and VM " + p.Scale.VM + " (" + p.Scale.VMID + ").")
		ctx, cancel = context.WithTimeout(context.Background(), 4*time.Minute)
		err := cluster.growDisk(ctx, p, log)
		cancel()
		if err != nil {
			ctx, cancel = context.WithTimeout(context.Background(), 20*time.Second)
			call(ctx, growTargetInput{Action: "release", Ticket: held.Ticket})
			cancel()
			return growTargetFail(err)
		}
	}
	if p.RecoveryBytes > 0 {
		log("Protecting Windows Recovery, checking the replacement, then extending the Windows partition.")
	} else {
		log("Extending the Windows partition and verifying NTFS.")
	}
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	out := call(ctx, growTargetInput{Action: "apply", Ticket: held.Ticket})
	for _, s := range out.Steps {
		log(growStepText(s))
	}
	if out.OK {
		if err := growVerify(p, out.Facts); err != nil {
			out.OK = false
			out.Error = err.Error()
		} else {
			log(fmt.Sprintf("Verified %s %s: at %d bytes.", out.Facts.Computer, out.Facts.Letter, out.Facts.Bytes))
		}
	}
	return out
}
