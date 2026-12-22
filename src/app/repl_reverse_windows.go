//go:build windows

package main

// /api/repl/reverse: Protect in reverse and fail back (AGENTS.md rule 224).
// Rules live in repl_reverse.go; this file runs them through the console's
// agent client, the receiver media builder and receiver discovery.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// rvRuntime holds the store and the media builds running now.
type rvRuntime struct {
	inventory sync.Mutex
	operation sync.RWMutex // Serialize return decisions, including their slow external calls.
	access    accessProvider
	boot      bootBridge
	watchDir  string // override in synthetic service tests only
	mu        sync.Mutex
	store     *rvStore
	building  map[string]bool
	logs      map[string][]string
}

func (a *application) rvStoreGet() *rvStore {
	a.reverse.mu.Lock()
	defer a.reverse.mu.Unlock()
	if a.reverse.store == nil {
		a.reverse.store = &rvStore{path: filepath.Join(a.update.appDataRoot, "Replication", "reverse.json")}
		a.reverse.building = map[string]bool{}
		a.reverse.logs = map[string][]string{}
	}
	return a.reverse.store
}

func (a *application) rvLog(id, line string) {
	a.reverse.mu.Lock()
	list := append(a.reverse.logs[id], uiLogStamp(time.Now())+"  "+line)
	if len(list) > 200 {
		list = list[len(list)-200:]
	}
	a.reverse.logs[id] = list
	a.reverse.mu.Unlock()
	a.vmwareLog("Protect in reverse: %s", line)
}

func (a *application) handleReplReverse(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	store := a.rvStoreGet()
	if err := store.health(); err != nil {
		a.replFail(response, http.StatusConflict, err.Error())
		return
	}
	if request.Method == http.MethodGet {
		a.reverse.mu.Lock()
		building := map[string]bool{}
		logs := map[string][]string{}
		for k, v := range a.reverse.building {
			building[k] = v
		}
		for k, v := range a.reverse.logs {
			logs[k] = append([]string(nil), v...)
		}
		a.reverse.mu.Unlock()
		records, isolations := []rvView{}, []rvView{}
		for _, v := range store.List() {
			if v.Access.active() {
				if v.Access.Choice.Applications && (v.Access.State == accessTestOriginal || v.Access.State == accessTestReplacement) {
					if current, ok := store.Get(v.ID); ok && current.Access != nil && current.Access.Startup != nil && current.Access.Version == v.Access.Version {
						result := applicationResult(current)
						v.Application = &result
					}
				}
				isolations = append(isolations, v)
			}
			if v.Access == nil || v.Return != nil {
				records = append(records, v)
			}
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "records": records, "isolation": isolations, "building": building, "logs": logs})
		return
	}
	var input struct {
		rvConfirmation
		accessInput
		Takeover *rvTakeover `json:"takeover"`
		Guided   bool        `json:"guided"`
		Action   string      `json:"action"` // plan, media, connect, finish, cancel
		Agent    string      `json:"agent"`
		Job      string      `json:"job"`
		ID       string      `json:"id"`
		Address  string      `json:"address"`
		Target   string      `json:"target"`  // what the original server is: physical, hyperv, scale, nutanix, proxmox
		Drivers  []string    `json:"drivers"` // driver folders for its Windows PE
		// StartedOwn is the operator's separate confirmation that the original
		// already started from its own disks (Finish with its receiver gone).
		StartedOwn bool `json:"startedOwn"`
	}
	if request.Method != http.MethodPost || a.serviceMode {
		a.replFail(response, http.StatusForbidden, "Use the Windows console for reverse protection.")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(response, request.Body, 32<<20))
	if err != nil || recoveryDecode(raw, &input) != nil {
		a.replFail(response, http.StatusBadRequest, "Check the return request and the size of the evidence file.")
		return
	}
	if input.Action == "inventory" {
		a.rvInventoryDialog(response, request, input.Evidence)
		return
	}
	if !a.reverse.operation.TryLock() {
		a.replFail(response, http.StatusConflict, "Wait for the current return check to finish.")
		return
	}
	defer a.reverse.operation.Unlock()
	a.reverse.mu.Lock()
	busy := a.reverse.building[input.ID]
	a.reverse.mu.Unlock()
	if busy {
		a.replFail(response, http.StatusConflict, "Wait for the return media to finish.")
		return
	}
	if input.Action == "preview" || input.Action == "template" {
		r, ok := store.Get(input.ID)
		if !ok || r.rvCurrent(input.rvConfirmation) != nil {
			a.replFail(response, http.StatusConflict, "Reopen the latest return record.")
			return
		}
		// Bind the final report to the post-freeze verified receipt, even
		// if the operator opened this dialog before the job shut down.
		if r.Return.Step == rvCopying {
			console := a.replConsoleFor(response)
			if console == nil {
				return
			}
			if r.recoveryReview() {
				ctx, cancel := context.WithTimeout(request.Context(), 45*time.Second)
				defer cancel()
				_, pause, err := a.rvPausedCopy(ctx, console, r)
				var result any
				if err == nil {
					if input.Action == "template" {
						result, err = r.recoveryTemplate(pause)
					} else {
						result, err = r.recoveryPreview(pause, input.Evidence, time.Now().UTC())
					}
				}
				if err != nil {
					a.replFail(response, http.StatusConflict, err.Error())
					return
				}
				writeJSON(response, http.StatusOK, map[string]any{"ok": true, input.Action: result})
				return
			}
			b, err := r.rvReverseProof(console.Seen(r.Agent, r.ReverseJob), time.Now().UTC())
			if err != nil {
				a.replFail(response, http.StatusConflict, err.Error())
				return
			}
			r.Return.Reverse = b
		}
		if input.Action == "template" {
			writeJSON(response, http.StatusOK, map[string]any{"ok": true, "template": rvEvidenceTemplate(r)})
			return
		}
		p, err := rvCompare(r, input.Evidence)
		if err != nil {
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "preview": p})
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if strings.HasPrefix(input.Action, "access-") {
		out, err := a.rvManageAccess(ctx, store, console, input.Agent, input.Job, input.ID, input.Action, input.accessInput, input.rvConfirmation)
		a.rvAccessReply(response, out, err)
		return
	}
	switch input.Action {
	case "hold", "resolve", "resume-return", "client", "reconcile", "freeze", "find-seed", "retry-review", "protect":
		record, ok := store.Get(input.ID)
		if !ok {
			a.replFail(response, http.StatusConflict, "Reopen the latest return record.")
			return
		}
		err := a.rvContinue(ctx, store, console, &record, input.Action, input.rvConfirmation)
		a.rvSaved(response, record, err)
	case "plan", "takeover", "media":
		client, err := console.Client(input.Agent)
		if err != nil {
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		hello, err := client.Hello(ctx)
		if err != nil {
			a.replFail(response, http.StatusConflict, "The new machine's agent does not answer: "+err.Error()+". Start it, or Pair again in its row.")
			return
		}
		jobs, err := client.Jobs(ctx)
		if err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		var view *replJobView
		for i := range jobs.Jobs {
			if jobs.Jobs[i].Spec.ID == input.Job {
				view = &jobs.Jobs[i]
			}
		}
		if view == nil {
			a.replFail(response, http.StatusBadRequest, "That job no longer exists.")
			return
		}
		seen := console.Seen(input.Agent, input.Job)
		if why := rvEligibleWhy(hello.Platform+" "+hello.OS, *view, seen); why != "" {
			a.replFail(response, http.StatusConflict, why)
			return
		}
		now, err := client.Disks(ctx)
		if err != nil {
			a.replFail(response, http.StatusConflict, "The new machine's disks could not be read: "+err.Error())
			return
		}
		copied, err := rvCopiedIdentities(view.Spec, view.Status, seen)
		if err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		disks, err := rvDisksFor(copied, now)
		if err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		open, hasOpen := store.Open(input.Agent, input.Job)
		enrolled, managed := store.accessFor(input.Agent, input.Job)
		if managed && !hasOpen {
			if enrolled.State != rvStateAccess || enrolled.Job != input.Job || input.Action == "media" || !enrolled.accessReceipt(seen) || !enrolled.Access.at(accessReplacement) {
				a.replFail(response, http.StatusConflict, "Check Client isolation. Verify the final cutover, test the replacement and open its ports before a guided takeover.")
				return
			}
			if _, err := enrolled.accessServing(ctx, console, a.accessDriver(), accessReplacement, accessReplacement); err != nil {
				a.replFail(response, http.StatusConflict, err.Error())
				return
			}
		}
		if !hasOpen {
			for _, prev := range store.List() {
				if prev.Agent == input.Agent && prev.Job == input.Job && prev.Return != nil && prev.State == rvStateDone {
					a.replFail(response, http.StatusConflict, "This return is complete. Use the newly protected forward job.")
					return
				}
			}
		}
		if input.Action == "plan" {
			answer := map[string]any{"ok": true, "server": hello.Computer, "job": view.Spec.Name, "disks": disks, "reverseName": rvReverseName(view.Spec.Name)}
			probe := rvRecord{ID: "preview", Agent: input.Agent, Job: input.Job, Server: hello.Computer, Disks: disks}
			if f, why := rvPlanReturn(console, probe, hello, view.Spec); why == nil && (!hasOpen || open.Return != nil) {
				answer["commonPoint"] = f.Boundary.Point
				answer["takeoverKey"] = f.Token
			} else if why != nil && seen.Boundary != nil && (!hasOpen || open.Return != nil) {
				a.replFail(response, http.StatusConflict, "Preserve the verified cutover. "+why.Error()+".")
				return
			} else if why != nil {
				answer["guidedWhy"] = why.Error()
			} else {
				answer["guidedWhy"] = "This return was started with earlier media"
			}
			if hasOpen {
				answer["open"] = open.view()
			}
			writeJSON(response, http.StatusOK, answer)
			return
		}
		if hasOpen && (open.State == rvStateProtecting || open.Return != nil && open.Return.Step != rvReview) {
			a.replFail(response, http.StatusConflict, "This server is already protected in reverse; see its row.")
			return
		}
		target := input.Target
		if managed && input.Action == "media" && target != vmTargetHyperV {
			a.replFail(response, http.StatusConflict, "Keep the original VM on its reviewed Hyper-V host for this return.")
			return
		}
		if target == "" || target == "vmware" {
			target = vmTargetPhysical
		}
		if !vmIsTarget(target) || target == vmTargetAzure || target == vmTargetAWS {
			a.replFail(response, http.StatusBadRequest, "Choose what the original server is.")
			return
		}
		record := open
		if hasOpen && record.PartialMedia {
			a.replFail(response, http.StatusConflict, "Delete the incomplete failback media before writing a replacement.")
			return
		}
		if !hasOpen {
			if managed {
				record = enrolled
			} else {
				record = rvRecord{ID: rvNewID(), Agent: input.Agent, Job: input.Job, CreatedAt: time.Now()}
			}
		}
		record.Name, record.Server, record.Disks, record.State = view.Spec.Name, hello.Computer, disks, rvStateMedia
		plan, guidedErr := rvPlanReturn(console, record, hello, view.Spec)
		if input.Action == "takeover" {
			if hasOpen || input.Takeover == nil || guidedErr != nil || input.Reviewed != nativeHash([]any{"preview", record.Agent, record.Job, record.Server, plan.Boundary}) {
				a.replFail(response, http.StatusConflict, "Reopen the job and confirm its verified shared point before recording a takeover.")
				return
			}
			record.Return = plan
			err := record.rvTake(*input.Takeover, input.rvConfirmation, time.Now().UTC())
			if err == nil {
				err = store.Put(record)
			}
			a.rvSaved(response, record, err)
			return
		}
		if input.Guided || record.Return != nil || !hasOpen && (guidedErr == nil || seen.Boundary != nil) {
			if guidedErr != nil {
				a.replFail(response, http.StatusConflict, guidedErr.Error())
				return
			}
			if !hasOpen || record.Return == nil || record.Return.Takeover == nil || record.Return.Token != plan.Token || record.Media != "" || record.ID != input.ID || record.rvCurrent(input.rvConfirmation) != nil {
				a.replFail(response, http.StatusConflict, "Record the takeover first and keep its original media and approved disk identities.")
				return
			}
		} else if !hasOpen {
			if !input.Sole || !input.Protected || !trialText(input.Reference) || !strings.EqualFold(strings.TrimSpace(input.Confirm), record.Server) || record.Server == "" {
				a.replFail(response, http.StatusConflict, "Enter the reconciliation ticket, verify ownership and confirm the protected fallback for this operator-managed return.")
				return
			}
			record.ManualReview = input.Reference
		}
		a.rvStartMedia(record, target, input.Drivers, response)
	case "connect":
		record, ok := store.Get(input.ID)
		if !ok || record.State != rvStateMedia || record.ReverseJob != "" || record.PartialMedia {
			a.replFail(response, http.StatusBadRequest, "That reverse protection is not open.")
			return
		}
		if record.Return != nil && (record.Return.Step != rvReview || record.Media == "" || record.rvCurrent(input.rvConfirmation) != nil) {
			a.replFail(response, http.StatusConflict, "Review the current step or reconcile the existing job. A second job was not sent.")
			return
		}
		if len(record.Sealed) == 0 {
			a.replFail(response, http.StatusConflict, "Its failback media is not written yet.")
			return
		}
		plain, err := replUnseal(record.Sealed)
		if err != nil {
			a.replFail(response, http.StatusConflict, "Its failback identity could not be opened on this computer. Write the media again.")
			return
		}
		identity, err := vmParseReceiverIdentity(plain, func(b []byte) ([]byte, error) { return b, nil })
		if err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		if identity.Thumbprint != record.Thumbprint {
			a.replFail(response, http.StatusConflict, "Check the original failback media identity.")
			return
		}
		address, err := a.rvFindReceiver(ctx, identity.Thumbprint, input.Address)
		if err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		_, offered, err := vmReceiverDescribe(ctx, address, identity.Thumbprint, identity.Code)
		if err != nil {
			a.replFail(response, http.StatusConflict, "The original server's receiver at "+address+" did not answer: "+err.Error())
			return
		}
		client, err := console.Client(record.Agent)
		if err != nil {
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		jobs, err := client.Jobs(ctx)
		if err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		var forward *replJobSpec
		for i := range jobs.Jobs {
			if jobs.Jobs[i].Spec.ID == record.Job {
				forward = &jobs.Jobs[i].Spec
			}
		}
		if forward == nil {
			a.replFail(response, http.StatusConflict, "The job this protects no longer exists on the new machine.")
			return
		}
		// Disk numbers of the new machine can change after a restart, so the
		// recorded identities are resolved again before the job is saved.
		now, err := client.Disks(ctx)
		if err != nil {
			a.replFail(response, http.StatusConflict, "The new machine's disks could not be read: "+err.Error())
			return
		}
		current, err := rvResolveAgain(record.Disks, now)
		if err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		matched, notes, err := rvMatchReceiver(current, offered, len(forward.Disks))
		if err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		link := replReceiverLink{Address: address, Thumbprint: identity.Thumbprint, Code: identity.Code}
		if record.Return != nil {
			hello, err := client.Hello(ctx)
			if err != nil {
				a.replFail(response, http.StatusConflict, "The replacement could not confirm its identity.")
				return
			}
			record.Disks, record.Receiver = matched, address
			check, err := rvPlanReturn(console, record, hello, *forward)
			if err != nil || check.Token != record.Return.Token {
				a.replFail(response, http.StatusConflict, "The job or the paired disks changed since the last review.")
				return
			}
			spec, err := record.rvGuidedSpec(*forward, link, offered)
			if err == nil && spec.ReviewOnInterrupt && !rvRecoverySupported(hello) {
				err = errors.New("update the paired Windows agent before starting a reverse copy with application checks")
			}
			if err == nil {
				err = record.rvCheckReceiverJobs(jobs.Jobs, nil)
			}
			if err == nil && record.Access != nil {
				err = record.accessSeed(ctx, a.accessDriver(), client, link, spec)
			}
			if err != nil {
				a.replFail(response, http.StatusConflict, err.Error())
				return
			}
			err = store.rvSeed(&record, input.rvConfirmation, time.Now().UTC(), func() (replJobView, error) { return client.SaveJob(ctx, spec) })
			if err == nil {
				console.RefreshOne(ctx, record.Agent)
			}
			a.rvSaved(response, record, err)
			return
		}
		spec := rvReverseSpec(*forward, matched, link)
		saved, err := client.SaveJob(ctx, spec)
		if err != nil {
			a.replFail(response, http.StatusConflict, "The reverse job was not saved: "+err.Error())
			return
		}
		record.Disks, record.Receiver, record.ReverseJob, record.State = matched, address, saved.Spec.ID, rvStateProtecting
		record.Message = strings.Join(notes, " ")
		if err := store.Put(record); err != nil {
			a.rvSaved(response, record, err)
			return
		}
		for _, note := range notes {
			a.rvLog(record.ID, note)
		}
		a.rvLog(record.ID, fmt.Sprintf("%s replicates back to the original at %s, comparing first so only differences travel.", record.Server, address))
		console.RefreshOne(context.Background(), record.Agent)
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "record": record.view(), "notes": notes})
	case "finish", "cancel":
		record, ok := store.Get(input.ID)
		if !ok || record.State == rvStateAccess {
			a.replFail(response, http.StatusBadRequest, "That reverse protection was not found.")
			return
		}
		if record.State == rvStateDone || record.State == rvStateCancelled {
			a.rvSaved(response, record, nil)
			return
		}
		if record.Return != nil {
			if record.rvCurrent(input.rvConfirmation) != nil || input.StartedOwn ||
				(input.Action == "cancel" && (record.Return.Step != rvReview || record.Return.Retried || !trialText(input.Reference))) ||
				(input.Action == "finish" && record.Return.Step != rvCopying) {
				a.replFail(response, http.StatusConflict, "Keep the fallback and reopen the current return step.")
				return
			}
		}
		if input.Action == "finish" {
			if record.State != rvStateProtecting || record.ReverseJob == "" {
				a.replFail(response, http.StatusConflict, "Finish the reverse job first.")
				return
			}
			// The new machine shuts down after the reverse cutover, and the
			// original's copied jobs predate its end, so the console's own
			// record of the cutover counts (rvReverseDone).
			var live replJobView
			answers := false
			client, clientErr := console.Client(record.Agent)
			if clientErr != nil {
				a.replFail(response, http.StatusConflict, "Restore the paired agent before checking shutdown.")
				return
			}
			if record.Return != nil {
				pair, ok := console.Record(record.Agent)
				if !ok || nativeHash(vmNormalizeThumbprint(pair.Thumbprint)) != record.Return.Boundary.Source {
					a.replFail(response, http.StatusConflict, "The source pairing changed. Keep both servers isolated.")
					return
				}
			}
			{
				helloCtx, helloCancel := context.WithTimeout(ctx, 8*time.Second)
				if _, err := client.Hello(helloCtx); err == nil {
					answers = true
					if jobs, err := client.Jobs(helloCtx); err == nil && record.ReverseJob != "" {
						for _, job := range jobs.Jobs {
							if job.Spec.ID == record.ReverseJob {
								live = job
							}
						}
					}
				}
				helloCancel()
			}
			done := rvReverseDone(live, console.Seen(record.Agent, record.ReverseJob))
			if why := rvFinishRefusal(done, answers, input.Confirm, record.Server); why != "" {
				a.replFail(response, http.StatusConflict, why)
				return
			}
			if record.Return != nil {
				restart, err := rvRestartCheck(ctx, record)
				if err == nil && record.Access != nil {
					verify := func() error {
						if e := record.requireAccess(accessClosed); e != nil {
							return e
						}
						p, e := record.Access.inspect(ctx, a.accessDriver(), record.ID)
						if e != nil {
							return e
						}
						if !p.permits(accessOriginal) {
							return errAccessPower
						}
						if record.Access.Choice.Restore && !record.bootBound(p) {
							return errBootChanged
						}
						return nil
					}
					err = verify()
					if err == nil {
						err = a.reviewBackgroundRestart(console, record, false)
					}
					start := restart
					restart = func() error {
						if e := verify(); e != nil {
							if record.Access.Choice.Background {
								return errors.Join(errBootIntent, e)
							}
							return e
						}
						if e := a.reviewBackgroundRestart(console, record, true); e != nil {
							return e
						}
						return start()
					}
				}
				if err == nil {
					err = store.rvSwitch(&record, input.rvConfirmation, console.Seen(record.Agent, record.ReverseJob), time.Now().UTC(), restart)
				}
				a.rvSaved(response, record, err)
				return
			}
			if err := a.rvRestartOriginal(ctx, record, input.StartedOwn); err != nil {
				if errors.Is(err, errRVReceiverGone) {
					record.ReceiverGone = true
					store.Put(record)
					a.replFail(response, http.StatusConflict, rvReceiverGoneText(record.Receiver))
					return
				}
				a.replFail(response, http.StatusConflict, "The original server did not restart into its own disks: "+err.Error()+" Start it from its own disks, then choose Finish again.")
				return
			}
			record.State = rvStateDone
		} else {
			record.State = rvStateCancelled
			if record.Return != nil {
				record.Return.advance(rvStateCancelled, "unconfirmed", input.Reference, time.Now())
				err := a.rvCloseGuided(store, &record)
				a.rvSaved(response, record, err)
				return
			}
		}
		warning := a.rvDeleteMedia(&record)
		record.Sealed = nil
		store.Put(record)
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "record": record.view(), "warning": warning})
	case "deletemedia":
		// An incomplete, unusable file may also need cleanup before retry.
		// A working copy of the pairing media must stay until closeout.
		record, ok := store.Get(input.ID)
		incomplete := record.State == rvStateMedia && record.PartialMedia && record.ReverseJob == "" && len(record.Sealed) == 0 &&
			rvIsOurMedia(record.Media, record.ID) && (record.Return == nil || record.Return.Step == rvReview && !record.Return.Retried && record.rvCurrent(input.rvConfirmation) == nil)
		if !ok || (!incomplete && record.State != rvStateDone && record.State != rvStateCancelled) {
			a.replFail(response, http.StatusBadRequest, "That reverse protection was not found.")
			return
		}
		if why := a.rvDeleteMedia(&record); why != "" {
			store.Put(record)
			a.replFail(response, http.StatusConflict, why)
			return
		}
		record.PartialMedia, record.Message = false, ""
		a.rvSaved(response, record, store.Put(record))
	default:
		a.replFail(response, http.StatusBadRequest, "Unknown action.")
	}
}

// rvStartMedia writes the failback media in the background.
func (a *application) rvStartMedia(record rvRecord, target string, drivers []string, response http.ResponseWriter) {
	a.reverse.mu.Lock()
	if a.reverse.building[record.ID] {
		a.reverse.mu.Unlock()
		a.replFail(response, http.StatusConflict, "Its media is being written now.")
		return
	}
	// The build is a critical operation from before the identity file is
	// written until it is removed, so closing and an update install wait
	// for it and never leave the plain identity or a partial ISO behind.
	if !a.beginCriticalOperation() {
		a.reverse.mu.Unlock()
		a.replFail(response, http.StatusConflict, "An update is being installed. Write the failback media after the application starts again.")
		return
	}
	a.reverse.building[record.ID] = true
	a.reverse.logs[record.ID] = nil
	a.reverse.mu.Unlock()
	identity, err := vmNewReceiverIdentity("failback-" + record.Server)
	var plainFile string
	if err == nil {
		plainFile = filepath.Join(a.update.appDataRoot, "Replication", "Failback", record.ID+"-identity.json")
		err = vmSaveReceiverIdentity(plainFile, identity.forDiskTransfer(), func(b []byte) ([]byte, error) { return b, nil })
	}
	var sealed []byte
	if err == nil {
		var plain []byte
		if plain, err = os.ReadFile(plainFile); err == nil {
			sealed, err = replSeal(plain)
		}
	}
	executable, exeErr := os.Executable()
	if err == nil {
		err = exeErr
	}
	if err != nil {
		os.Remove(plainFile)
		a.reverse.mu.Lock()
		delete(a.reverse.building, record.ID)
		a.reverse.mu.Unlock()
		a.endCriticalOperation()
		a.replFail(response, http.StatusInternalServerError, "The failback identity could not be made: "+err.Error())
		return
	}
	output := filepath.Join(a.vmwareOutputRoot(), "Failback", rvMediaName(record.ID))
	record.Thumbprint, record.Sealed, record.Media, record.Message = identity.Thumbprint, sealed, "", ""
	if err := a.rvStoreGet().Put(record); err != nil {
		os.Remove(plainFile)
		a.reverse.mu.Lock()
		delete(a.reverse.building, record.ID)
		a.reverse.mu.Unlock()
		a.endCriticalOperation()
		a.rvSaved(response, record, err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "record": record.view()})
	go func() {
		defer func() {
			os.Remove(plainFile)
			a.reverse.mu.Lock()
			delete(a.reverse.building, record.ID)
			a.reverse.mu.Unlock()
			a.endCriticalOperation()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		work, err := os.MkdirTemp("", "Failback-")
		if err != nil {
			a.rvMediaDone(record, "", err)
			return
		}
		defer os.RemoveAll(work)
		os.MkdirAll(filepath.Dir(output), 0700)
		os.Remove(work) // the builder wants a new or empty folder
		log := func(line string) { a.rvLog(record.ID, line) }
		options := vmReceiverMediaOptions{Output: output, Work: work, Drivers: drivers, Target: target, Disks: rvMatchArgument(record.Disks), IdentityFile: plainFile}
		if vmMediaWantsVirtIO(target, drivers) {
			if iso, err := a.virtioWinISO(ctx, log); err == nil {
				options.DriverIso = iso
			}
		}
		// The file is named for this protection only: a copy left by an
		// earlier build holds an identity this build replaces.
		if _, statErr := os.Stat(output); statErr == nil {
			if rmErr := os.Remove(output); rmErr != nil {
				a.rvMediaDone(record, output, fmt.Errorf("the earlier failback media %s could not be replaced: %v", output, rmErr))
				return
			}
		}
		result, err := vmBuildReceiverMedia(ctx, a.powerShellPath, executable, options, log)
		if err == nil && !result.OK {
			problem := result.Error
			if problem == "" {
				problem = strings.Join(result.Problems, " ")
			}
			err = errors.New(problem)
		}
		a.rvMediaDone(record, output, err)
	}()
}

// rvMediaBusy says whether failback media is being written; closing waits
// for it.
func (a *application) rvMediaBusy() bool {
	a.reverse.mu.Lock()
	defer a.reverse.mu.Unlock()
	return len(a.reverse.building) > 0
}

func (a *application) rvMediaDone(record rvRecord, output string, err error) {
	store := a.rvStoreGet()
	current, ok := store.Get(record.ID)
	if !ok {
		return
	}
	if err != nil {
		rvMediaFailed(&current, output, err, os.Remove)
		a.rvLog(record.ID, current.Message)
	} else {
		current.Media = output
		current.Message = ""
		a.rvLog(record.ID, "Failback media written to "+output+". Boot the original server from it.")
	}
	if err := store.Put(current); err != nil {
		a.rvLog(record.ID, "Return media status could not be saved. Check the media before continuing.")
	}
}

// rvFindReceiver returns the failback receiver's address: the typed one, or
// the one a find request reaches whose certificate is the one this console
// made. A find answer only fills the address; the pin and code still decide.
func (a *application) rvFindReceiver(ctx context.Context, thumbprint, typed string) (string, error) {
	if strings.TrimSpace(typed) != "" {
		address, err := vmReceiverAddress(typed)
		if err != nil {
			return "", err
		}
		return address, nil
	}
	found, err := vmFindReceivers(ctx, vmBroadcastTargets(vmDiscoveryPort), 3*time.Second)
	if err != nil {
		return "", err
	}
	want := vmNormalizeThumbprint(thumbprint)
	for _, answer := range found {
		if vmNormalizeThumbprint(answer.Thumbprint) != want {
			continue
		}
		for _, ip := range answer.Addresses {
			if net.ParseIP(ip) != nil {
				return net.JoinHostPort(ip, strconv.Itoa(answer.Port)), nil
			}
		}
	}
	return "", errors.New("the original server's receiver was not found on this network. Check it booted from the failback media and shows its address, then type that address")
}

// rvRestartOriginal asks the failback media's receiver on the original to
// restart into its own disks. A receiver that does not answer may only have
// lost its network, so Finish stops (rvUnreachedFinish) unless the operator
// confirmed that the original already started from its own disks.
func (a *application) rvRestartOriginal(ctx context.Context, record rvRecord, startedOwn bool) error {
	if record.Receiver == "" || len(record.Sealed) == 0 {
		return nil
	}
	plain, err := replUnseal(record.Sealed)
	if err != nil {
		return errors.New("its failback identity could not be opened on this computer.")
	}
	identity, err := vmParseReceiverIdentity(plain, func(b []byte) ([]byte, error) { return b, nil })
	if err != nil {
		return err
	}
	call, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, _, err := vmReceiverDescribe(call, record.Receiver, identity.Thumbprint, identity.Code); err != nil {
		if why := rvUnreachedFinish(startedOwn); why != nil {
			a.rvLog(record.ID, "The failback media's receiver at "+record.Receiver+" does not answer; Finish waits.")
			return why
		}
		a.rvLog(record.ID, "The failback media's receiver at "+record.Receiver+" does not answer; the operator confirmed the original already started from its own disks.")
		return nil
	}
	if err := vmReceiverRestart(call, record.Receiver, identity.Thumbprint, identity.Code); err != nil {
		return err
	}
	a.rvLog(record.ID, "The original server restarts from its own disks.")
	return nil
}

// rvDeleteMedia deletes the record's own failback media and says why it could
// not, keeping the path so the dialog offers to try again: the ISO holds the
// receiver's private key and pairing code.
func (a *application) rvDeleteMedia(record *rvRecord) string {
	if record.Media == "" || !rvIsOurMedia(record.Media, record.ID) {
		return ""
	}
	err := os.Remove(record.Media)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		a.rvLog(record.ID, "Deleted the failback media "+record.Media+".")
		record.Media = ""
		return ""
	}
	a.rvLog(record.ID, "Could not delete the failback media "+record.Media+": "+err.Error())
	return rvMediaKeptText(record.Media, err)
}
