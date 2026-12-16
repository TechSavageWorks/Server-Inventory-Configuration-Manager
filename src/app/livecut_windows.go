//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The live target cutover (AGENTS.md rules 195 and 197): one Cut over of the
// replication job runs every step on this computer, in order: the job's
// verified final round, the data drives' last copy, the old server's
// shutdown, the switch of this computer to the copy and, when asked, the
// restart. livecut.go holds the order; this file does each step.

const (
	lcCutoverWait = 6 * time.Hour
	lcPrepareWait = 2 * time.Hour
	lcPoll        = 5 * time.Second
	// lcCutoverSettle: how long the agent may show its job idle or syncing
	// after the cutover request, while it ends the running round.
	lcCutoverSettle = 3 * time.Minute
	// lcServicesWait is how long a recovery may take to start the old
	// server's services again before the cutover reports what still stops.
	lcServicesWait = 3 * time.Minute
)

type lcWindowsOps struct {
	a      *application
	client replAgentAPI
	agent  string
	job    string
	plan   *vsPlan
	// Keep the original addresses through a DNS change.
	originalSource func() string
	// Only this attempt may request service recovery. Never reactivate a
	// previously cut-over source when resuming later takeover steps.
	sourceCutover time.Time
	liveAttempt   string
	// progress shows what a running step waits for; notes keep what each
	// finished step found (lcNoter).
	progress func(string)
	notes    map[string]string
	// wasRunning is which services ran on the old server just before this
	// cutover stopped them; a recovery starts only those again.
	wasRunning map[string]bool
}

func (o *lcWindowsOps) SetProgress(fn func(string)) { o.progress = fn }

func (o *lcWindowsOps) Note(step string) string { return o.notes[step] }

func (o *lcWindowsOps) note(step, text string) {
	if o.notes == nil {
		o.notes = map[string]string{}
	}
	o.notes[step] = text
}

// DNS changes the job's DNS records at the cutover (rule 223).
func (o *lcWindowsOps) DNS() (string, string) {
	return o.a.jdAtCutover(o.agent, o.job, "")
}

// RecordLiveCutHistory writes the live cutover or failover phase record to the
// console's migration history store (including synchronously before Restart).
func (o *lcWindowsOps) RecordLiveCutHistory(ev lcHistoryEvent) {
	if o == nil || o.a == nil {
		return
	}
	if ev.Source == "" && o.plan != nil {
		ev.Source = o.plan.Source
	}
	if ev.Target == "" {
		ev.Target = o.a.computerName
	}
	mhRecordLiveCut(mhStoreForDir(o.a.update.appDataRoot), ev)
}

func (o *lcWindowsOps) status(ctx context.Context) (replJobView, error) {
	jobs, err := o.client.Jobs(ctx)
	if err != nil {
		return replJobView{}, err
	}
	for _, j := range jobs.Jobs {
		if j.Spec.ID == o.job {
			return j, nil
		}
	}
	return replJobView{}, errors.New("the replication job no longer exists on the old server")
}

func (o *lcWindowsOps) JobCutDone() (bool, error) {
	if err := o.verifyFiles(false); err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	j, err := o.status(ctx)
	if err != nil {
		return false, err
	}
	return j.Status.State == replStateCutDone, nil
}

func (o *lcWindowsOps) checkNICBinding() error {
	if o.plan == nil {
		return nil // A disk-only failover has no live drive plan.
	}
	current := o.a.vsPlanCopy()
	if len(o.plan.Network) == 0 && (current == nil || len(current.Network) == 0) {
		return nil
	}
	if current == nil || current.Job != o.job || current.Agent != o.agent ||
		current.Source != o.plan.Source || !reflect.DeepEqual(current.Network, o.plan.Network) {
		return errors.New("the adapter plan changed. Review this job before cutover")
	}
	return nil
}

func (o *lcWindowsOps) Cutover() error {
	// Re-read both endpoints before asking the source to stop any services.
	if o.plan == nil || lcBinding(o.a.vsPlanCopy()) != lcBinding(o.plan) {
		return errors.New("the live drive plan changed. Check the current drive and network settings before cutting over")
	}
	if err := o.checkNICBinding(); err != nil {
		return err
	}
	if o.plan != nil && len(o.plan.Network) != 0 {
		from, to, err := liveNICRead(context.Background(), o.client, o.plan.Source)
		if err != nil {
			return err
		}
		if err := liveNICCheck(o.plan.Network, from, to); err != nil {
			return err
		}
	}
	// A last copy made before this cutover (a rehearsal while the old
	// server's applications still ran) is not the last copy: the drives are
	// copied again once the old server's final round has finished.
	for _, letter := range o.letters() {
		o.a.vsSetPair(letter, func(q *vsPair) { q.FinalOK = false })
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	j, err := o.status(ctx)
	if err == nil && j.Spec.ShutdownAfterCutover {
		// This cutover shuts the old server down itself, after the data
		// drives' last copy; the agent must not do it before.
		spec := j.Spec
		spec.ShutdownAfterCutover = false
		_, err = o.client.SaveJob(ctx, spec)
	}
	startedHere := err == nil && j.Status.State != replStateCutover
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	o.wasRunning = nil
	if startedHere && len(j.Spec.StopServices) > 0 {
		if lister, ok := o.client.(interface {
			CutoverServices(context.Context) ([]replServiceInfo, error)
		}); ok {
			if rows, lerr := lister.CutoverServices(ctx); lerr == nil {
				o.wasRunning = map[string]bool{}
				for name, state := range acServiceMap(rows) {
					o.wasRunning[name] = strings.EqualFold(state, "running")
				}
			}
		}
	}
	if startedHere {
		if client, ok := o.client.(replLiveServiceClient); ok && len(j.Spec.StopServices) > 0 {
			o.liveAttempt, err = client.beginLiveCutover(ctx, o.job)
		} else {
			err = o.client.Action(ctx, o.job, "cutover")
		}
		if err == nil && j.Status.State == replStatePaused {
			// A paused job never starts its queued cutover (the agent's
			// scheduler skips paused jobs), so the step used to fail at
			// once and a later Resume ran the cutover with no console
			// driving it (2026-12-16). Resume it so the cutover runs now.
			err = o.client.Action(ctx, o.job, "resume")
		}
	}
	cancel()
	if err != nil {
		return err
	}
	settle := time.Now().Add(lcCutoverSettle)
	deadline := time.Now().Add(lcCutoverWait)
	for time.Now().Before(deadline) {
		time.Sleep(lcPoll)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		j, err := o.status(ctx)
		cancel()
		if err != nil {
			continue // the agent is busy with its final round
		}
		switch j.Status.State {
		case replStateCutDone:
			if startedHere && len(j.Spec.StopServices) > 0 {
				o.sourceCutover = j.Status.CutoverAt
			}
			return nil
		case replStateCutover:
			continue
		case replStateIdle, replStateSyncing:
			// The agent ends the running round before it starts the
			// cutover round: give it a moment.
			if startedHere && time.Now().Before(settle) {
				continue
			}
			fallthrough
		default:
			msg := j.Status.LastError
			if msg == "" {
				msg = j.Status.Message
			}
			return errors.New("the old server's cutover stopped. Check the source services. " + msg)
		}
	}
	return errors.New("the old server's final round did not finish within 6 hours")
}

func (o *lcWindowsOps) letters() []string {
	var out []string
	for _, p := range o.plan.Pairs {
		if p.Dest != "" {
			out = append(out, p.Letter)
		}
	}
	return out
}

func (o *lcWindowsOps) DrivesDone() bool {
	if vsFilesSystem(o.plan) {
		return false
	}
	plan := o.a.vsPlanCopy()
	return plan != nil && lcBinding(plan) == lcBinding(o.plan) && vsReadyForPrepare(plan) == ""
}

// FinalPass is the last step before the source may be shut down. A failed
// file copy/verification must not strand the services stopped by this run.
// Never request automatic rollback once shutdown or target preparation starts.
func (o *lcWindowsOps) FinalPass() error {
	if err := o.copyFinalDrives(); err != nil {
		return o.recoverFinalPass(err)
	}
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	return nil
}

func (o *lcWindowsOps) recoverFinalPass(copyErr error) error {
	if o.sourceCutover.IsZero() {
		return copyErr
	}
	at, attempt := o.sourceCutover, o.liveAttempt
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	client, ok := o.client.(replLiveServiceClient)
	if !ok || attempt == "" {
		return fmt.Errorf("%w. Could not confirm support for automatic recovery. Check source services manually before retrying", copyErr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := client.recoverLiveCutover(ctx, o.job, attempt, at); err != nil {
		return fmt.Errorf("%w. Could not confirm source service recovery: %v. Check the source before retrying", copyErr, err)
	}
	if ok, text := o.waitServicesBack(); text != "" {
		if ok {
			return fmt.Errorf("%w. The source job is paused. %s. Resume replication before retrying", copyErr, text)
		}
		return fmt.Errorf("%w. The source job is paused. %s, then resume replication before retrying", copyErr, text)
	}
	return fmt.Errorf("%w. The source job is paused. Service recovery requested. Verify the source services and resume replication before retrying", copyErr)
}

// waitServicesBack reads the old server's services until every service the
// cutover stopped runs again, for up to lcServicesWait, and says what it
// found; "" when the agent cannot list services.
func (o *lcWindowsOps) waitServicesBack() (bool, string) {
	lister, ok := o.client.(interface {
		CutoverServices(context.Context) ([]replServiceInfo, error)
	})
	if !ok {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	j, err := o.status(ctx)
	cancel()
	if err != nil || len(j.Spec.StopServices) == 0 {
		return false, ""
	}
	names := j.Spec.StopServices
	if o.wasRunning != nil {
		// Only what ran before the cutover is started again.
		names = nil
		for _, n := range j.Spec.StopServices {
			if o.wasRunning[strings.ToLower(n)] {
				names = append(names, n)
			}
		}
		if len(names) == 0 {
			return true, "None of the services the cutover stops was running before it"
		}
	}
	deadline := time.Now().Add(lcServicesWait)
	text, done := "", false
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		rows, err := lister.CutoverServices(ctx)
		cancel()
		if err == nil {
			done, text = lcServiceSummary(acServiceMap(rows), names)
			if o.progress != nil {
				o.progress(text)
			}
			if done {
				return true, text
			}
		}
		if time.Now().After(deadline) {
			return done, text
		}
		time.Sleep(lcPoll)
	}
}

// lcReuseFinal: a cutover retried after its share or permission check
// failed reuses a final copy this recent (four hours, so an update installed mid-cutover still finds it) instead of walking every file
// again (PCRODBROCNEW, 2026-12-16: each walk took 45 minutes while
// production was down). Changes on the old server after that copy are not
// brought across, as with any change after the final copy.
const lcReuseFinal = 4 * time.Hour

func (o *lcWindowsOps) reusableFinal() bool { return o.finalWithin(lcReuseFinal) }

// finalWithin reports whether every drive finished its final copy within d.
func (o *lcWindowsOps) finalWithin(d time.Duration) bool {
	plan := o.a.vsPlanCopy()
	if plan == nil || lcBinding(plan) != lcBinding(o.plan) || vsReadyForPrepare(plan) != "" {
		return false
	}
	any := false
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		if !p.FinalOK || p.FinalAt.IsZero() || time.Since(p.FinalAt) > d || time.Since(p.FinalAt) < 0 {
			return false
		}
		any = true
	}
	return any
}

func (o *lcWindowsOps) copyFinalDrives() error {
	if o.reusableFinal() {
		o.a.vmwareLog("Live cutover: every drive finished its final copy within the last %s, so it is checked again without copying it again.", lcReuseFinal)
		return o.verifyFiles(true)
	}
	for attempt := 0; attempt < 120; attempt++ {
		if o.plan == nil || lcBinding(o.a.vsPlanCopy()) != lcBinding(o.plan) {
			return errors.New("the drive plan changed before the final copy. Verify the job and target before continuing")
		}
		o.a.volsync.mu.Lock()
		busy := o.a.volsync.running
		o.a.volsync.mu.Unlock()
		if !busy {
			o.a.vsRunPassesWithTrigger(o.letters(), true, "cutover")
			current := o.a.vsPlanCopy()
			if lcBinding(current) != lcBinding(o.plan) {
				return errors.New("the drive plan changed during the final copy")
			}
			if why := vsReadyForPrepare(current); why == "" {
				return o.verifyFiles(true)
			} else if !strings.Contains(why, "being copied now") {
				o.a.volsync.mu.Lock()
				err := o.a.volsync.lastErr
				o.a.volsync.mu.Unlock()
				if err != "" {
					return errors.New(err)
				}
				return errors.New(vsDriveNames(o.plan) + " did not finish their last copy. See each drive's failed files")
			}
		}
		// A scheduled pass is running; wait for it, then copy once more.
		time.Sleep(30 * time.Second)
	}
	return errors.New("another copy of the drives kept running for an hour")
}

// Shutdown asks the old server to shut down and then waits until it is off:
// nothing of it answers (its agent, file sharing, remote desktop and RPC, on
// every address it had) on several checks in a row. Only then may this
// computer take its name and address. An old server that is still on after
// lcOffWait stops the cutover before anything here changes (lcWaitOff).
func (o *lcWindowsOps) Shutdown() error {
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	if o.plan == nil || lcBinding(o.a.vsPlanCopy()) != lcBinding(o.plan) {
		return errors.New("the drive plan changed before shutdown. Review the live job and the source services")
	}
	probe := o.sourceProbe()
	o.originalSource = probe
	if probe == nil {
		return errors.New("could not find the old server's address to confirm it turns off. Check the replication job's agent address, then choose Cut over again")
	}
	// A missed response alone must never authorize takeover. A retry of
	// the same plan can keep waiting for a previously acknowledged request.
	r := &o.a.livecut
	r.mu.Lock()
	accepted := r.shutdownAccepted
	r.mu.Unlock()
	if !accepted {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		actionErr := o.client.Action(ctx, o.job, "shutdown")
		cancel()
		if actionErr != nil {
			return fmt.Errorf("the source did not acknowledge shutdown. Verify both servers before retrying: %w", actionErr)
		}
		r.mu.Lock()
		r.shutdownAccepted = true
		r.mu.Unlock()
	}
	note, err := lcWaitOff(probe, o.progress, lcOffWait, lcOffEvery, time.Sleep, time.Now)
	if err != nil {
		return err
	}
	o.note("shutdown", note)
	return nil
}

// lcOffPorts are what a running Windows server answers on: file sharing
// (the drive copies used it), RPC and remote desktop. The agent's own port
// is added from its address.
var lcOffPorts = []string{"445", "135", "3389"}

// wsaeConnRefused: a reset means something at that address is up.
const wsaeConnRefused = syscall.Errno(10061)

// sourceProbe returns a check of whether anything of the old server still
// answers, or nil when none of its addresses is known. The addresses are
// read once, before the shutdown, so a DNS change later cannot hide it.
func (o *lcWindowsOps) sourceProbe() func() string {
	hosts := map[string]bool{}
	agentPort := strconv.Itoa(replAgentPort)
	if c := o.a.replConsole(); c != nil {
		if rec, ok := c.Record(o.agent); ok && rec.Address != "" {
			host, port, err := net.SplitHostPort(rec.Address)
			if err != nil {
				host = rec.Address
			} else if port != "" {
				agentPort = port
			}
			hosts[strings.Trim(host, "[]")] = true
		}
	}
	if o.plan != nil && o.plan.Source != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		addrs, err := net.DefaultResolver.LookupHost(ctx, o.plan.Source)
		cancel()
		if err == nil {
			for _, a := range addrs {
				hosts[a] = true
			}
		}
	}
	var ips []string
	for h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			if !ip.IsLoopback() {
				ips = append(ips, h)
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		addrs, err := net.DefaultResolver.LookupHost(ctx, h)
		cancel()
		if err == nil {
			for _, a := range addrs {
				if ip := net.ParseIP(a); ip != nil && !ip.IsLoopback() {
					ips = append(ips, a)
				}
			}
		}
	}
	if len(ips) == 0 {
		return nil
	}
	sort.Strings(ips)
	// The old server still answers: keep its adapters' hardware addresses
	// so a rollback can wake it from this console (rule 259).
	if c := o.a.replConsole(); c != nil {
		if macs := lmArpMACs(ips); len(macs) > 0 {
			lmSavePower(c.path, o.agent, ips, macs, time.Now())
		}
	}
	ports := append([]string{agentPort}, lcOffPorts...)
	return func() string { return lcAnswering(ips, ports, agentPort) }
}

// lcAnswering tries every address and port at once and names what answered:
// a connection or a refusal both mean the computer is up.
func lcAnswering(ips, ports []string, agentPort string) string {
	type hit struct{ ip, port string }
	var (
		mu   sync.Mutex
		hits []hit
		wg   sync.WaitGroup
	)
	for _, ip := range ips {
		for _, port := range ports {
			wg.Add(1)
			go func(ip, port string) {
				defer wg.Done()
				conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, port), 4*time.Second)
				up := err == nil
				if conn != nil {
					conn.Close()
				}
				var errno syscall.Errno
				if err != nil && errors.As(err, &errno) && errno == wsaeConnRefused {
					up = true
				}
				if up {
					mu.Lock()
					hits = append(hits, hit{ip, port})
					mu.Unlock()
				}
			}(ip, port)
		}
	}
	wg.Wait()
	if len(hits) == 0 {
		return ""
	}
	names := map[string]string{agentPort: "the agent", "445": "file sharing", "135": "RPC", "3389": "remote desktop"}
	seen := map[string]bool{}
	var parts []string
	for _, h := range hits {
		text := names[h.port] + " on " + h.ip
		if !seen[text] {
			seen[text] = true
			parts = append(parts, text)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

func (o *lcWindowsOps) BeforeTakeover(step string) error {
	if o.plan == nil || o.job == "" || lcBinding(o.a.vsPlanCopy()) != lcBinding(o.plan) {
		return errors.New("the live drive plan has changed. Check the source, job and destination before retrying")
	}
	if vsFilesSystem(o.plan) {
		if r := o.a.sfLoadRecord(); sfReady(r) && r.Job != o.job {
			return errors.New("a different job has already prepared Windows. Review the existing boot entry first")
		}
	} else if r := o.a.bhLoadRecord(); r != nil && !r.Removed && r.Job != o.job {
		return errors.New("a different job has already prepared a boot disk. Review the existing boot entry first")
	}
	if step == "restart" && !o.Prepared() {
		return errors.New("this job no longer has a prepared boot entry. Check the target before restarting")
	}
	if o.originalSource == nil {
		o.originalSource = o.sourceProbe()
		if o.originalSource == nil {
			return errors.New("could not verify the original server address. Check source isolation before continuing")
		}
		// Manual shutdown or a retry after preparation failed. Only observe
		// the source. Never send a second shutdown from this step.
		if o.progress != nil {
			o.progress("Waiting for the original server to be turned off.")
		}
		_, err := lcWaitOff(o.originalSource, o.progress, lcOffWait, lcOffEvery, time.Sleep, time.Now)
		return err
	}
	if what := o.originalSource(); what != "" {
		return fmt.Errorf("the original address is answering again (%s). Keep the target isolated and verify both servers before continuing", what)
	}
	return nil
}

func (o *lcWindowsOps) Prepared() bool {
	if vsFilesSystem(o.plan) {
		r := o.a.sfLoadRecord()
		return sfReady(r) && r.Job == o.job
	}
	rec := o.a.bhLoadRecord()
	return rec != nil && !rec.Removed && rec.Job == o.job
}

func (o *lcWindowsOps) Prepare() error {
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	if err := o.checkNICBinding(); err != nil {
		return err
	}
	if vsFilesSystem(o.plan) {
		return o.a.sfPrepare(o.job)
	}
	_, copies, _, err := o.a.bhCopies()
	if err != nil {
		return err
	}
	name, m := bhJobCopy(copies, o.job)
	if m != nil {
		return errors.New(m.Text())
	}
	if status, m := o.a.bhStartPrepare(name); m != nil {
		_ = status
		return errors.New(m.Text())
	}
	deadline := time.Now().Add(lcPrepareWait)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		o.a.boothere.mu.Lock()
		running, lastErr := o.a.boothere.running, o.a.boothere.lastErr
		o.a.boothere.mu.Unlock()
		if running == "" {
			if lastErr != "" {
				return errors.New(lastErr)
			}
			if !o.Prepared() {
				return errors.New("the copy was checked but no boot entry was made")
			}
			return nil
		}
	}
	return errors.New("preparing the copy did not finish within 2 hours")
}

func (o *lcWindowsOps) Restart() error {
	if vsFilesSystem(o.plan) {
		if m := o.a.sfRestart(); m != nil {
			return errors.New(m.Text())
		}
		return nil
	}
	if m := o.a.bhRestart(); m != nil {
		return errors.New(m.Text())
	}
	return nil
}

func lcExt(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i:]
	}
	return ""
}

// lcBoundPlan is the data drives' plan when it belongs to this job.
func (a *application) lcBoundPlan(agent, job string) *vsPlan {
	plan := a.vsPlanCopy()
	if plan == nil || job == "" || plan.Job != job {
		return nil
	}
	if plan.Agent != agent && agent != "" {
		// The agent's record changed (updated or paired again): the drives
		// belong to the job, so they follow it to the record that reports it.
		a.volsync.mu.Lock()
		if p := a.vsLoadLocked(); p != nil && p.Job == job {
			p.Agent = agent
			a.vsSaveLocked()
		}
		a.volsync.mu.Unlock()
		plan.Agent = agent
	}
	return plan
}

// startLiveCutover runs the whole cutover in the background. It is a
// critical operation: closing and update install wait for it.
func (a *application) startLiveCutover(client replAgentAPI, agent, job string, plan *vsPlan, rehearse bool) error {
	a.volsync.nativeGate.RLock()
	defer a.volsync.nativeGate.RUnlock()
	if a.nativeTargetHeld() {
		return errors.New(nativeHeld)
	}
	if !isAdministrator() {
		return errors.New("the cutover switches this computer to the copy, which needs administrator rights; start the application as an administrator")
	}
	if rehearse {
		return errors.New("rehearsals run only on the source agent. Update the console and source before rehearsing")
	}
	if entry := a.jobDNS().Get(agent, job); entry != nil && entry.Settings.Enabled {
		copied := *plan
		copied.DNS = true
		plan = &copied
	}
	a.growGate.mu.Lock()
	defer a.growGate.mu.Unlock()
	if a.growGate.hold != nil {
		return errors.New("the target is expanding a drive. Wait for verification before cutting over")
	}
	ops := &lcWindowsOps{a: a, client: client, agent: agent, job: job, plan: plan}
	a.lcResume(ops)
	if err := a.livecut.Begin(agent, job, plan, time.Now()); err != nil {
		return err
	}
	if !a.beginCriticalOperation() {
		a.livecut.mu.Lock()
		a.livecut.view.Running, a.livecut.view.Error = false, "An update is being installed."
		a.livecut.mu.Unlock()
		return errors.New("an update is being installed; try again after it finishes")
	}
	go func() {
		defer a.endCriticalOperation()
		a.livecut.Run(ops, func(line string) { a.vmwareLog("Live cutover of %s: %s", plan.Source, line) }, time.Now)
		a.lcSave()
	}()
	return nil
}

func (a *application) lcSavedPath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "Live-Cutover.json")
}

// lcSave keeps a stopped cutover on disk, or removes the record once the
// cutover finished, so an update between its steps carries on (lcSaved).
func (a *application) lcSave() {
	path := a.lcSavedPath()
	saved := a.livecut.Saved(time.Now())
	if saved == nil {
		_ = os.Remove(path)
		return
	}
	data, err := json.MarshalIndent(saved, "", "  ")
	if err == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0700)
		err = os.WriteFile(path, data, 0600)
	}
	if err != nil {
		a.vmwareLog("Live cutover: the record of the steps done could not be saved: %v", err)
	}
}

// lcResume gives a cutover started after an update or restart the steps an
// earlier run of the application finished: from the saved record, or, when
// an older version kept none, from what can be seen now (the old server
// answers nothing and every drive's final copy is recent).
func (a *application) lcResume(o *lcWindowsOps) {
	if o.plan == nil || a.livecut.View() != nil {
		return
	}
	now := time.Now()
	if data, err := os.ReadFile(a.lcSavedPath()); err == nil {
		var saved lcSaved
		if json.Unmarshal(data, &saved) == nil && saved.View.Agent == o.agent && saved.View.Job == o.job && a.livecut.Restore(&saved, now) {
			a.vmwareLog("Live cutover: carrying on from the steps an earlier run finished (saved %s).", uiWhen(saved.Saved))
			return
		}
	}
	// The old server is off, so nothing changed there after its final
	// copy: allow the same age as a saved record.
	if !o.plan.Shutdown || !o.finalWithin(lcSavedMaxAge) {
		return
	}
	probe := o.sourceProbe()
	if probe == nil {
		return
	}
	for i := 0; i < lcOffChecks; i++ {
		if i > 0 {
			time.Sleep(lcOffEvery)
		}
		if what := probe(); what != "" {
			return
		}
	}
	if a.livecut.Restore(lcOffAlready(o.agent, o.job, o.plan, lcBinding(o.plan), now), now) {
		a.vmwareLog("Live cutover: the old server answers nothing and every drive finished its final copy within the last %s, so the cutover carries on at Prepare.", lcSavedMaxAge)
	}
}
