package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The console's side of a replication job's DNS changes (rule 223) and its
// estimate before it starts.

var (
	jdStoreOnce sync.Once
	jdStoreOne  *jdStore
)

func (a *application) jobDNS() *jdStore {
	jdStoreOnce.Do(func() {
		jdStoreOne = newJDStore(filepath.Join(a.update.appDataRoot, "Replication", "job-dns.json"))
	})
	return jdStoreOne
}

// jdLookupOld is the server's address now, from this computer's DNS.
var jdLookupOld = func(name, not string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, name)
	if err != nil {
		return ""
	}
	for _, ip := range ips {
		if v4 := ip.IP.To4(); v4 != nil && v4.String() != not {
			return v4.String()
		}
	}
	return ""
}

// jdPreview reads the DNS server and works out the job's changes.
func (a *application) jdPreview(agent, job string) (*jdEntry, *cxDNSPreview, error) {
	store := a.jobDNS()
	entry := store.Get(agent, job)
	if entry == nil || !entry.Settings.Enabled {
		return entry, nil, errors.New("turn DNS changes on for this job and save them first")
	}
	old := ""
	if entry.Settings.OldAddress == "" {
		if entry.Status.Record != "" && !entry.Status.Undone && entry.Status.OldResolved != "" {
			old = entry.Status.OldResolved
		} else if old = jdLookupOld(jdFQDN(entry.Settings), cxBareIP(entry.Settings.NewAddress)); old != "" {
			found := old
			store.Change(agent, job, func(s *jdStatus) { s.OldResolved = found })
		}
	}
	item, why := jdItem(*entry, old)
	if why != "" {
		return entry, nil, errors.New(why)
	}
	previews, err := a.cxReadDNS(entry.Settings.Server, []cxDNSItem{item})
	if err != nil {
		return entry, nil, errors.New("the DNS server " + entry.Settings.Server + " could not be read: " + err.Error())
	}
	preview := previews[0]
	store.Change(agent, job, func(s *jdStatus) { s.Preview = &preview })
	if entry.Status.Interrupted {
		a.jdResolveInterrupted(agent, job)
		entry = store.Get(agent, job)
	}
	return entry, &preview, nil
}

// jdApply makes the job's changes when DNS still holds what hash was worked
// out from, saving the record first. hyperVID names the cutover's rollback
// record, so Roll back puts the records back.
func (a *application) jdApply(agent, job, hash, hyperVID string, auto bool) error {
	store := a.jobDNS()
	if !store.Claim(agent, job) {
		return errJDBusy
	}
	defer store.Release(agent, job)
	if err := a.jdResolveInterrupted(agent, job); err != nil {
		return err
	}
	// Settings cannot be saved while the job is claimed, so the server the
	// preview read is the server changed; check it all the same.
	entry, preview, err := a.jdPreview(agent, job)
	if err != nil {
		return err
	}
	if now := store.Get(agent, job); now == nil || !now.Settings.Enabled || jdSettingsKey(now.Settings) != jdSettingsKey(entry.Settings) {
		return errors.New("the DNS settings changed while DNS was read; check the new list and approve it again")
	} else {
		entry = now
	}
	if auto {
		// The cutover's own decision, made again inside the claim.
		if ok, _, why := jdDecide(entry.Settings, *preview); !ok {
			return errors.New(strings.TrimSuffix(why, "."))
		}
	}
	if preview.Block != "" {
		return errors.New(preview.Block)
	}
	if preview.Hash != hash {
		return errors.New("DNS changed since the preview; check the new list and approve it again")
	}
	if len(preview.Changes) == 0 {
		store.Change(agent, job, func(s *jdStatus) {
			s.State, s.Message, s.At = cxDone, strings.Join(preview.Notes, " "), time.Now().UTC()
		})
		return nil
	}
	server := entry.Settings.Server
	folder := filepath.Join(a.update.appDataRoot, "Replication", "DNS")
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	label := vmNonEmpty(entry.JobName, job)
	// Changes an earlier apply made and nobody put back stay in this record,
	// so a retry after a partial apply still undoes every change made.
	earlier, earlierServer, err := jdEarlierChanges(entry.Status)
	if err != nil {
		return err
	}
	if len(earlier) > 0 && !strings.EqualFold(earlierServer, server) {
		return errors.New("changes made earlier on " + earlierServer + " are still in place; put the old records back there before changing records on " + server)
	}
	record := cxDNSRecordFile{Server: server, VM: label, SavedAt: time.Now().UTC(), Changes: append(append([]cxDNSChange{}, earlier...), preview.Changes...)}
	data, _ := json.MarshalIndent(record, "", "  ")
	file, err := jdNewRecordFile(folder, label, agent, job, data)
	if err != nil {
		return err
	}
	// The record is named and Roll back points at it before anything
	// changes, so an apply cut short is still undone once DNS is read again.
	key := jdSettingsKey(entry.Settings)
	used := entry.Settings
	if used.OldAddress == "" {
		used.OldAddress = entry.Status.OldResolved
	}
	store.Change(agent, job, func(s *jdStatus) {
		s.State, s.Message, s.At = cxRunning, "Changing the DNS records on "+server+".", time.Now().UTC()
		s.Record, s.Undone, s.Interrupted, s.ApplyKey = file, false, false, key
		s.ApplySettings = &used
	})
	if hyperVID != "" {
		a.cxAttachRollback(hyperVID, label, file)
	} else {
		a.jdAttachRollback(agent, job, file)
	}
	applied, err := a.cxApplyChanges(server, preview.Changes)
	saveErr := error(nil)
	if len(applied) > 0 {
		record.Changes = jdNetChanges(append(append([]cxDNSChange{}, earlier...), applied...))
		data, _ = json.MarshalIndent(record, "", "  ")
		saveErr = replWriteFileAtomic(file, data)
	}
	lines := []string{}
	for _, c := range applied {
		if c.State == "done" {
			lines = append(lines, c.Text())
		}
	}
	store.Change(agent, job, func(s *jdStatus) {
		p := *preview
		p.Changes = applied
		s.Preview, s.Record, s.Undone, s.At = &p, file, false, time.Now().UTC()
		if saveErr != nil {
			// The record still holds the plan, not what was made: DNS is
			// read again (with these settings) before any undo or apply.
			s.Interrupted = true
			s.State, s.Message = cxFailed, "The DNS changes were made but their record could not be saved: "+saveErr.Error()+". DNS is read again before anything else changes."
		} else if err != nil && len(applied) == 0 {
			// The answer was lost: which changes DNS made is not known
			// until it is read again, before any undo or apply.
			s.Interrupted = true
			s.State, s.Message = cxFailed, "The DNS server did not say which changes it made: "+err.Error()+". DNS is read again before anything else changes."
		} else if err != nil {
			s.State, s.Message = cxFailed, "Not every DNS change was made: "+err.Error()+". Put the old records back undoes the ones made."
		} else {
			s.State, s.Message = cxDone, strings.Join(lines, "; ")+"."
		}
	})
	if err == nil && saveErr != nil {
		err = errors.New("the DNS changes were made but their record could not be saved: " + saveErr.Error())
	}
	if err != nil {
		a.vmwareLog("DNS changes of %s on %s stopped: %v.", label, server, err)
		return err
	}
	a.vmwareLog("DNS of %s on %s: %s.", label, server, strings.Join(lines, "; "))
	return nil
}

// jdNewRecordFile writes a job's DNS record under a name of its own (the
// job's name, a hash of its agent and job, the time and a counter), never
// over an existing record.
func jdNewRecordFile(folder, label, agent, job string, data []byte) (string, error) {
	sum := sha256.Sum256([]byte(jdKey(agent, job)))
	base := safeName(label) + "-" + hex.EncodeToString(sum[:4]) + "-" + time.Now().Format("20060102-150405")
	for n := 0; n < 100; n++ {
		name := base
		if n > 0 {
			name += fmt.Sprintf("-%d", n+1)
		}
		file := filepath.Join(folder, name+"-dns.json")
		f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(file)
			return "", err
		}
		return file, nil
	}
	return "", errors.New("no free name for the DNS record in " + folder)
}

// jdResolveInterrupted reads DNS again for an apply the application stopped
// during, with the settings that apply worked from (whatever the job's
// settings are now), and marks in its record the changes DNS now holds as
// made. Until that works the apply stays unresolved, and apply and undo are
// refused, so no undo reports records put back that were never looked at.
func (a *application) jdResolveInterrupted(agent, job string) error {
	store := a.jobDNS()
	entry := store.Get(agent, job)
	if entry == nil || !entry.Status.Interrupted {
		return nil
	}
	used, err := jdInterruptedSettings(*entry)
	if err != nil {
		return err
	}
	e := *entry
	e.Settings = used
	item, why := jdItem(e, used.OldAddress)
	if why != "" {
		return errors.New("the change the application stopped during cannot be checked: " + why)
	}
	previews, err := a.cxReadDNS(used.Server, []cxDNSItem{item})
	if err != nil {
		return errors.New("the application stopped while DNS changed; the DNS server " + used.Server + " must be read again before anything else changes: " + err.Error())
	}
	if previews[0].Block != "" {
		return errors.New("the application stopped while DNS changed; the DNS server " + used.Server + " must be read again before anything else changes: " + previews[0].Block)
	}
	data, err := os.ReadFile(entry.Status.Record)
	if err != nil {
		return errors.New("the record of the interrupted DNS change could not be read: " + err.Error())
	}
	var record cxDNSRecordFile
	if json.Unmarshal(data, &record) != nil {
		return errors.New("the record of the interrupted DNS change could not be read")
	}
	marked := jdReconcile(&record, previews[0].Changes)
	record.Changes = jdNetChanges(record.Changes)
	data, _ = json.MarshalIndent(record, "", "  ")
	if err := replWriteFileAtomic(entry.Status.Record, data); err != nil {
		return errors.New("the record of the interrupted DNS change could not be saved: " + err.Error())
	}
	store.Change(agent, job, func(s *jdStatus) {
		s.Interrupted = false
		s.Message = fmt.Sprintf("The application stopped while DNS changed; %d of the changes had been made. Make the changes now finishes them, or Put the old records back undoes them.", marked)
	})
	a.vmwareLog("DNS of %s: %d changes were made before the application stopped.", vmNonEmpty(entry.JobName, job), marked)
	return nil
}

// jdAtCutover runs at a job's cutover or failover: the approved changes are
// made by themselves when Automatic is on and DNS still holds what was
// approved; otherwise the job waits with why. It returns the state and its
// words for the cutover's step list.
func (a *application) jdAtCutover(agent, job, hyperVID string) (string, string) {
	store := a.jobDNS()
	entry := store.Get(agent, job)
	if entry == nil || !entry.Settings.Enabled {
		return cxSkipped, "DNS changes are off for this job."
	}
	// DNS changed before this cutover (Make the changes now) is put back by
	// this cutover's Roll back too, even when nothing more changes now.
	if entry.Status.Record != "" && !entry.Status.Undone {
		a.jdAttachRollback(agent, job, entry.Status.Record)
	}
	if !a.beginCriticalOperation() {
		message := "DNS was not changed: an update is being installed. Make the changes now once it has restarted."
		store.Change(agent, job, func(s *jdStatus) { s.State, s.Message, s.At = cxWaiting, message, time.Now().UTC() })
		return cxWaiting, message
	}
	defer a.endCriticalOperation()
	_, preview, err := a.jdPreview(agent, job)
	if err != nil {
		message := "DNS was not changed: " + err.Error() + "."
		store.Change(agent, job, func(s *jdStatus) { s.State, s.Message, s.At = cxWaiting, message, time.Now().UTC() })
		a.vmwareLog("%s: %s", vmNonEmpty(entry.JobName, job), message)
		return cxWaiting, message
	}
	apply, state, why := jdDecide(entry.Settings, *preview)
	if apply {
		if ok, wait := jdIsolated(*preview); !ok {
			apply, state, why = false, cxWaiting, wait
		}
	}
	if !apply {
		store.Change(agent, job, func(s *jdStatus) { s.State, s.Message, s.At = state, why, time.Now().UTC() })
		a.vmwareLog("%s: %s", vmNonEmpty(entry.JobName, job), why)
		return state, why
	}
	if err := a.jdApply(agent, job, preview.Hash, hyperVID, true); err != nil {
		return cxFailed, "DNS changes stopped: " + err.Error() + "."
	}
	if e := store.Get(agent, job); e != nil {
		return e.Status.State, e.Status.Message
	}
	return cxDone, ""
}

// jdUndo puts back what the job's last DNS changes did.
func (a *application) jdUndo(agent, job string) error {
	store := a.jobDNS()
	if !store.Claim(agent, job) {
		return errJDBusy
	}
	defer store.Release(agent, job)
	entry := store.Get(agent, job)
	if entry == nil || entry.Status.Record == "" {
		return errors.New("this job's DNS records were not changed")
	}
	if entry.Status.Undone {
		return errors.New("the old records were already put back")
	}
	if entry.Status.Interrupted {
		// Read DNS first, so the changes made before the stop are undone.
		if err := a.jdResolveInterrupted(agent, job); err != nil {
			return err
		}
		entry = store.Get(agent, job)
	}
	data, err := os.ReadFile(entry.Status.Record)
	if err != nil {
		return err
	}
	var record cxDNSRecordFile
	if err := json.Unmarshal(data, &record); err != nil {
		return errors.New("the DNS record could not be read")
	}
	undo := cxDNSUndo(record.Changes)
	applied, err := a.cxApplyChanges(record.Server, undo)
	lines := []string{}
	for _, c := range applied {
		if c.State == "done" {
			lines = append(lines, c.Text())
		}
	}
	store.Change(agent, job, func(s *jdStatus) {
		s.At = time.Now().UTC()
		if err != nil {
			s.State, s.Message = cxFailed, "Not every old record was put back: "+err.Error()+"."
			return
		}
		s.Undone, s.State, s.Message = true, cxDone, "Old records put back: "+vmNonEmpty(strings.Join(lines, "; "), "nothing needed changing")+"."
	})
	if err == nil {
		a.vmwareLog("DNS of %s on %s put back: %s.", vmNonEmpty(entry.JobName, job), record.Server, strings.Join(lines, "; "))
	}
	return err
}

// jdJobName is the job's name as its agent shows it.
func (a *application) jdJobName(console *replConsole, agent, job string) string {
	rows, _ := console.Rows()
	for _, row := range rows {
		if !strings.EqualFold(row.ID, agent) {
			continue
		}
		for _, view := range row.Live.Jobs {
			if strings.EqualFold(view.Spec.ID, job) {
				return view.Spec.Name
			}
		}
	}
	return ""
}

// handleReplJobDNS serves /api/repl/jobdns.
func (a *application) handleReplJobDNS(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	store := a.jobDNS()
	if request.Method == http.MethodGet {
		agent, job := request.URL.Query().Get("agent"), request.URL.Query().Get("job")
		entry := store.Get(agent, job)
		if entry == nil {
			entry = &jdEntry{Agent: agent, Job: job, Settings: jdSettings{Auto: true}}
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "entry": entry})
		return
	}
	var input struct {
		Plan     *cutoverPlan `json:"plan"`
		Action   string       `json:"action"` // save, preview, approve, apply, undo
		Agent    string       `json:"agent"`
		Job      string       `json:"job"`
		Settings jdSettings   `json:"settings"`
		Hash     string       `json:"hash"`
		Confirm  string       `json:"confirm"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	if _, ok := console.Record(input.Agent); !ok {
		a.replFail(response, http.StatusBadRequest, "That server is not in this console's list.")
		return
	}
	name := a.jdJobName(console, input.Agent, input.Job)
	if name == "" && store.Get(input.Agent, input.Job) == nil {
		a.replFail(response, http.StatusBadRequest, "That job was not found on the server's agent.")
		return
	}
	confirmed := func() bool {
		entry := store.Get(input.Agent, input.Job)
		want := name
		if want == "" && entry != nil {
			want = entry.JobName
		}
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), strings.TrimSpace(want)) {
			a.replFail(response, http.StatusBadRequest, "Confirm with the job's name, "+want+".")
			return false
		}
		return true
	}
	answer := func() {
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "entry": store.Get(input.Agent, input.Job)})
	}
	switch input.Action {
	case "save":
		if _, err := store.saveCutover(input.Agent, input.Job, name, input.Settings, input.Plan); err != nil {
			a.replFail(response, http.StatusBadRequest, "The cutover settings were not saved: "+err.Error()+".")
			return
		}
		answer()
	case "localServices":
		services := map[string]bool{}
		rows, _ := console.Rows()
		for _, row := range rows {
			if !strings.EqualFold(row.ID, input.Agent) {
				continue
			}
			for _, view := range row.Live.Jobs {
				if !strings.EqualFold(view.Spec.ID, input.Job) || view.Status.State != "cut-over" {
					continue
				}
				for _, name := range view.Spec.StopServices {
					_, running := vmServiceStatus(name)
					services[name] = running
				}
				if installed, running := vmServiceStatus("DFSR"); installed {
					services["DFSR"] = running
				}
			}
		}
		writeJSON(response, 200, map[string]any{"services": services})
	case "verify":
		entry := store.Get(input.Agent, input.Job)
		if entry == nil || !entry.Settings.Enabled {
			a.replFail(response, 400, "DNS updates are off.")
			return
		}
		ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
		defer cancel()
		addresses, err := net.DefaultResolver.LookupHost(ctx, jdFQDN(entry.Settings))
		if err != nil {
			a.replFail(response, 400, "The new name could not be resolved.")
			return
		}
		match := false
		for _, address := range addresses {
			if address == cxBareIP(entry.Settings.NewAddress) {
				match = true
			}
		}
		writeJSON(response, 200, map[string]any{"match": match, "addresses": addresses})
	case "preview":
		if _, _, err := a.jdPreview(input.Agent, input.Job); err != nil {
			a.replFail(response, http.StatusBadRequest, "The DNS changes could not be worked out: "+err.Error()+".")
			return
		}
		answer()
	case "approve":
		entry := store.Get(input.Agent, input.Job)
		if entry == nil || entry.Status.Preview == nil || entry.Status.Preview.Hash != input.Hash || input.Hash == "" {
			a.replFail(response, http.StatusConflict, "Read the DNS changes again; the list changed since it was shown.")
			return
		}
		if !confirmed() {
			return
		}
		if err := store.Approve(input.Agent, input.Job, input.Hash, time.Now().UTC()); err != nil {
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		a.vmwareLog("DNS changes of %s approved.", vmNonEmpty(entry.JobName, input.Job))
		answer()
	case "apply":
		if !confirmed() {
			return
		}
		if !a.beginCriticalOperation() {
			a.replFail(response, http.StatusConflict, "An update is being installed; try again after it finishes.")
			return
		}
		err := a.jdApply(input.Agent, input.Job, input.Hash, "", false)
		a.endCriticalOperation()
		if err != nil {
			a.replFail(response, http.StatusBadRequest, "The DNS records were not changed: "+err.Error()+".")
			return
		}
		answer()
	case "undo":
		if !confirmed() {
			return
		}
		if !a.beginCriticalOperation() {
			a.replFail(response, http.StatusConflict, "An update is being installed; try again after it finishes.")
			return
		}
		err := a.jdUndo(input.Agent, input.Job)
		a.endCriticalOperation()
		if err != nil {
			a.replFail(response, http.StatusBadRequest, "The old records were not put back: "+err.Error()+".")
			return
		}
		answer()
	default:
		a.replFail(response, http.StatusBadRequest, "Unknown action.")
	}
}

// handleReplDryRun serves /api/repl/dryrun: the estimate before a job
// starts. It asks the server's agent for its disks and reads only.
func (a *application) handleReplDryRun(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Agent  string   `json:"agent"`
		Disks  []string `json:"disks"`
		Local  bool     `json:"local"`
		Folder string   `json:"folder"`
		// TargetFree is the receiver's free space when the page knows it.
		TargetFree int64 `json:"targetFree"`
		rdInput
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	client, err := console.Client(input.Agent)
	if err != nil {
		a.replFail(response, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := client.Disks(ctx)
	if err != nil {
		a.replFail(response, http.StatusBadGateway, "The server's agent did not list its disks: "+err.Error()+".")
		return
	}
	input.rdInput.Disks = rdDisksFrom(list, input.Disks)
	views := []replJobView{}
	rows, _ := console.Rows()
	for _, row := range rows {
		views = append(views, row.Live.Jobs...)
	}
	free := int64(-1)
	if input.TargetFree > 0 {
		free = input.TargetFree
	}
	if input.Local && strings.TrimSpace(input.Folder) != "" {
		for dir := filepath.Clean(input.Folder); dir != ""; dir = filepath.Dir(dir) {
			if left, _, ok := vmFreeSpace(dir); ok {
				free = int64(left)
				break
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	result, err := rdEstimate(input.rdInput, rdHistoryFrom(views), free, a.prodGuard.Settings().Bandwidth)
	if err != nil {
		a.replFail(response, http.StatusBadRequest, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "dryRun": result})
}

// jdAttachRollback puts a DNS record file on the newest rollback record of
// the job's production VM, so Roll back puts the old records back also when
// the changes were made by hand after the cutover.
func (a *application) jdAttachRollback(agent, job, file string) {
	a.mu.Lock()
	store := a.rbStoreLocked()
	a.mu.Unlock()
	list, err := store.List()
	if err != nil {
		return
	}
	var newest *rbRecord
	for index := range list {
		r := &list[index]
		if r.Method == rbMethodCopies && strings.EqualFold(r.Source.Agent, agent) && strings.EqualFold(r.Source.Job, job) {
			if newest == nil || r.CutoverAt.After(newest.CutoverAt) {
				newest = r
			}
		}
	}
	if newest == nil {
		return
	}
	if _, err := store.Update(newest.ID, func(r *rbRecord) error { r.DNSRecord = file; return nil }); err == nil {
		a.rbRefresh()
	}
}

// startJobDNSWatch changes the DNS of jobs that cut over onto a new
// machine's own disks, once each, while the application is open.
func (a *application) startJobDNSWatch() {
	for {
		time.Sleep(time.Minute)
		entries := a.jobDNS().List()
		for _, e := range entries {
			if e.Status.Interrupted && e.Status.Record != "" && a.jobDNS().Claim(e.Agent, e.Job) {
				a.jdResolveInterrupted(e.Agent, e.Job) // read only on DNS; finds what was made before a stop
				a.jobDNS().Release(e.Agent, e.Job)
			}
		}
		if len(entries) == 0 {
			continue
		}
		a.mu.Lock()
		console := a.replConsoleLocked()
		a.mu.Unlock()
		if console == nil {
			continue
		}
		rows, _ := console.Rows()
		for _, e := range entries {
			for _, row := range rows {
				if !strings.EqualFold(row.ID, e.Agent) {
					continue
				}
				for _, view := range row.Live.Jobs {
					if strings.EqualFold(view.Spec.ID, e.Job) && jdDueAtCutover(e, view, a.lcBoundPlan(e.Agent, e.Job) != nil) {
						a.jdAtCutover(e.Agent, e.Job, "")
					}
				}
			}
		}
	}
}

// jdSettleRecord finds the replication job whose DNS record a rollback is
// about to put back and, when that job's last change was interrupted, reads
// the DNS server and writes what really changed into the record first. It
// holds the job's claim until release is called, so no apply or undo of that
// job runs while the rollback puts records back; afterwards the job's change
// is marked undone when the rollback put everything back. A record of no job releases nothing.
func (a *application) jdSettleRecord(file string) (release func(undone bool), err error) {
	release = func(bool) {}
	if file == "" {
		return release, nil
	}
	store := a.jobDNS()
	var found *jdEntry
	for _, e := range store.List() {
		if e.Status.Record != "" && strings.EqualFold(filepath.Clean(e.Status.Record), filepath.Clean(file)) {
			entry := e
			found = &entry
			break
		}
	}
	if found == nil {
		return release, nil
	}
	agent, job := found.Agent, found.Job
	if !store.Claim(agent, job) {
		return release, errors.New("this job's DNS is being changed right now; roll back again when that ends")
	}
	if store.Get(agent, job).Status.Interrupted {
		if err := a.jdResolveInterrupted(agent, job); err != nil {
			store.Release(agent, job)
			return func(bool) {}, err
		}
	}
	return func(undone bool) {
		store.Change(agent, job, func(st *jdStatus) {
			if undone && strings.EqualFold(filepath.Clean(st.Record), filepath.Clean(file)) {
				st.Undone = true
			}
		})
		store.Release(agent, job)
	}, nil
}
