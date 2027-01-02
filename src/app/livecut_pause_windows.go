//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Windows side of rule 299: the drives step's checks collect every
// difference instead of stopping at the first, check each once more after
// lcRecheckDelay (a log that rotated mid-check is often settled by then),
// and pause the cutover with what is left, classified.

// lcRecheckDelay is the wait before a difference is checked once more.
const lcRecheckDelay = 10 * time.Second

// vsTreeProblem is one item the collecting walk found.
type vsTreeProblem struct {
	Rel  string
	Kind string // vanished, new, type, acl, rootacl, read
	Err  error
}

func vsMissing(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) || os.IsNotExist(err)
}

// vsCheckItem checks one item's type and security, without its children.
// It reports whether the item is a folder to walk into.
// fixed says its security was put right (rule 301).
func vsCheckItem(p vsPair, source, rel string) (dir, fixed bool, kind string, err error) {
	from, to := filepath.Join(source, rel), filepath.Join(p.Dest, rel)
	s, si, err := vsOpenItem(source, rel, false, vsShareRW)
	if err != nil {
		if vsMissing(err) {
			return false, false, "vanished", fmt.Errorf("read original %s: %w", from, err)
		}
		return false, false, "read", fmt.Errorf("read original %s: %w", from, err)
	}
	defer windows.CloseHandle(s)
	d, di, err := vsOpenItem(p.Dest, rel, true, vsShareRW)
	if err != nil {
		if vsMissing(err) {
			return false, false, "new", fmt.Errorf("open copy %s: %w", to, err)
		}
		return false, false, "read", fmt.Errorf("open copy %s: %w", to, err)
	}
	defer windows.CloseHandle(d)
	const kindMask = windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT
	if si.FileAttributes&kindMask != di.FileAttributes&kindMask {
		return false, false, "type", fmt.Errorf("different file or link type at %s", to)
	}
	fixed, err = vsCheckObject(s, d, di.NumberOfLinks <= 1 || di.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0)
	if err != nil {
		k := "acl"
		if rel == "" {
			k = "rootacl"
		}
		return false, false, k, fmt.Errorf("%s: %w", to, err)
	}
	return si.FileAttributes&kindMask == windows.FILE_ATTRIBUTE_DIRECTORY, fixed, "", nil
}

// vsCheckTreeCollect is vsCheckTree that goes on past a difference:
// found gets each one and returns false to stop (too many). Only a stop
// (ctx) is an error.
func vsCheckTreeCollect(ctx context.Context, p vsPair, source, rel string, count *int, found func(vsTreeProblem) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if vsNTFSOwn(rel) || p.System && vsIsAlias(source, rel) {
		return nil // no pass copies it (rules 474, 677)
	}
	dir, fixed, kind, err := vsCheckItem(p, source, rel)
	if fixed {
		vsMeterOf(ctx).Fixed()
	}
	if err != nil {
		if !found(vsTreeProblem{Rel: rel, Kind: kind, Err: err}) {
			return errLcTooMany
		}
		return nil
	}
	*count++
	vsMeterOf(ctx).Tick(dir)
	if !dir {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(source, rel))
	if err != nil {
		k := "read"
		if vsMissing(err) {
			k = "vanished"
		}
		if !found(vsTreeProblem{Rel: rel, Kind: k, Err: err}) {
			return errLcTooMany
		}
		return nil
	}
	for _, e := range entries {
		child := filepath.Join(rel, e.Name())
		switch strings.ToLower(e.Name()) {
		case "system volume information", "$recycle.bin", "pagefile.sys", "hiberfil.sys", "swapfile.sys":
			continue
		}
		if p.System && vsIsSystemExcludedPath(child) {
			continue
		}
		if vsFoldersOnlyOf(ctx) && !e.IsDir() {
			continue // rule 301: files are covered by the sweep and the journal
		}
		if err := vsCheckTreeCollect(ctx, p, source, child, count, found); err != nil {
			return err
		}
	}
	return nil
}

var errLcTooMany = errors.New("too many differences")

// vsFacts reads one side of a file finding. Only an item that Windows says is
// missing is "not there"; one that it doesn't let us read is nil, not read.
func vsFacts(path string) *cutFileFacts {
	fi, err := os.Lstat(path)
	if vsMissing(err) {
		return &cutFileFacts{Exists: false}
	}
	if err != nil {
		return nil
	}
	return &cutFileFacts{Exists: true, Size: fi.Size(), Modified: fi.ModTime().UTC()}
}

// lcServiceFacts lists the services the cutover stops and those running on
// the old server now (nil when it cannot tell).
func (o *lcWindowsOps) lcServiceFacts() ([]string, map[string]bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	j, err := o.status(ctx)
	if err != nil {
		return nil, nil
	}
	stopped := append([]string(nil), j.Spec.StopServices...)
	lister, ok := o.client.(interface {
		CutoverServices(context.Context) ([]replServiceInfo, error)
	})
	if !ok {
		return stopped, nil
	}
	rows, err := lister.CutoverServices(ctx)
	if err != nil {
		return stopped, nil
	}
	running := map[string]bool{}
	for name, state := range acServiceMap(rows) {
		running[strings.ToLower(name)] = strings.EqualFold(state, "running")
	}
	return stopped, running
}

// lcPermFindings checks a drive's permissions over rels (nil: the whole
// drive), collecting differences, checks each once more after
// lcRecheckDelay, and returns the classified findings left.
func (o *lcWindowsOps) lcPermFindings(ctx context.Context, plan *vsPlan, p vsPair, source string, rels []string, whole bool, count *int) ([]cutFinding, error) {
	L := strings.ToUpper(p.Letter)
	part := "permissions:" + L
	var problems []vsTreeProblem
	found := func(pr vsTreeProblem) bool {
		problems = append(problems, pr)
		return len(problems) <= cfMaxFindings
	}
	tooMany := false
	walk := func(c context.Context, roots []string) error {
		for _, rel := range roots {
			if err := vsCheckTreeCollect(c, p, source, rel, count, found); err != nil {
				return err
			}
		}
		return nil
	}
	// Rule 301: what this check covers. With a comparison of every item
	// made before (and the journal readable from it): every folder, every
	// path the journal names since, what that comparison left different and
	// the final copy's changed set. Without one (or for the downtime
	// choice, whole): every item again, in bulk from the agent when it can.
	set, usable, why := []string(nil), false, ""
	if !whole {
		set, usable, _, why = o.a.vsSecCutoverSet(ctx, plan, p, source, rels)
	} else if vsVerifyMode(o.verify) != vsVerifyDowntime {
		set, usable, _, why = o.a.vsSecCutoverSet(ctx, plan, p, source, nil)
	} else {
		why = "the cutover compares every item during the downtime"
	}
	if !whole && vsVerifyMode(o.verify) != vsVerifyDowntime {
		// Rule 306: say in the timeline whether the comparison of every
		// item made ahead is reused.
		r := ahSweepReuse(p, "")
		if !usable {
			r.Reused, r.Why = false, strings.TrimSuffix(why, ".")+", so every item is compared"
		} else if !r.Reused {
			r.Reused, r.At = true, p.SecSweep.At
		}
		o.noteReuse(r)
	}
	var err error
	if usable {
		o.a.vsLog("Permissions on %s: checking every folder and the %d items changed or still different since every item was compared.", L+":", len(set))
		if err = o.a.vsSecFolders(ctx, p, source, count, found); err == nil {
			err = walk(ctx, set)
		}
	} else {
		o.a.vsLog("Permissions on %s: comparing every item: %s.", L+":", why)
		var rec vsSecSweep
		var swept []vsTreeProblem
		rec, swept, err = o.a.secSweep(ctx, p, source)
		problems = append(problems, swept...)
		*count += int(rec.Folders + rec.Files)
		if err == nil && !whole {
			// The final copy's changed set: compared again (it changed
			// after the comparison of every item began).
			err = walk(ctx, rels)
		}
	}
	if err != nil {
		if !errors.Is(err, errLcTooMany) {
			return nil, err
		}
		tooMany = true
	}
	if len(problems) == 0 {
		return nil, nil
	}
	if !tooMany {
		// Check each difference once more after a short wait: a log that
		// rotated or a temporary file removed mid-check settles. A
		// permission difference is checked as one item (it was already
		// applied again once).
		if o.progress != nil {
			o.progress(fmt.Sprintf("%d differences on %s:. Checking them once more in %d seconds.", len(problems), L, int(lcRecheckDelay.Seconds())))
		}
		o.stage(lcStage{Name: "permissions", Done: 0, Total: int64(len(problems)), Unit: "items", EtaSec: int64(lcRecheckDelay.Seconds()), Detail: fmt.Sprintf("%d differences on %s:, each fixed once already. Checking them once more in %d seconds (a log that rotated mid-check settles).", len(problems), L, int(lcRecheckDelay.Seconds()))})
		time.Sleep(lcRecheckDelay)
		var left []vsTreeProblem
		for _, pr := range problems {
			if pr.Kind == "acl" || pr.Kind == "rootacl" {
				_, fixed, kind, e := vsCheckItem(p, source, pr.Rel)
				if fixed {
					vsMeterOf(ctx).Fixed()
				}
				if e != nil && kind != "vanished" {
					left = append(left, vsTreeProblem{Rel: pr.Rel, Kind: kind, Err: e})
				}
				continue
			}
			n := 0
			var again []vsTreeProblem
			_ = vsCheckTreeCollect(vsWithoutMeter(ctx), p, source, pr.Rel, &n, func(q vsTreeProblem) bool { again = append(again, q); return len(again) <= cfMaxFindings })
			left = append(left, again...)
		}
		problems = left
	}
	if len(problems) == 0 {
		return nil, nil
	}
	shareRoots := vsShareRootsFor(plan)
	stopped, running := o.lcServiceFacts()
	var svcFolders map[string]string
	if plan != nil {
		svcFolders = vsServiceFolders(plan.Source, stopped)
	}
	var out []cutFinding
	cutoff, settled := vsPassStart(p), 0
	if !cutoff.IsZero() {
		cutoff = cutoff.Add(-vsChangedSlack)
	}
	for _, pr := range problems {
		path := L + `:\` + pr.Rel
		src, dst := vsFacts(filepath.Join(source, pr.Rel)), vsFacts(filepath.Join(p.Dest, pr.Rel))
		if cfGone(pr.Rel, src, dst) {
			o.a.vsLog("%s is on neither server any more, so there is nothing to compare.", path)
			continue
		}
		f := cfFinding(part, pr.Kind, path, pr.Err.Error(), src, dst, stopped, running)
		vsSecClassify(&f, shareRoots, svcFolders)
		// 3.6.4 (rule 299): a minor difference on an item the old server
		// changed after this copy began (a rotating log) is expected while
		// processes outside the stop list run; it is logged, not paused on.
		if f.Severity == cfMinor && !cutoff.IsZero() && pr.Rel != "" && (pr.Kind == "vanished" || (src != nil && src.Exists && src.Modified.After(cutoff))) {
			settled++
			o.warn(path + ": changed on the old server after its last copy started (a log or other file still written there), so it was not compared")
			continue
		}
		out = append(out, f)
	}
	if settled > 0 {
		o.a.vsLog("%s: %d items changed on the old server after its last copy started (logs and other files still being written there), so they were not compared.", L, settled)
	}
	if len(out) == 0 && !tooMany {
		return nil, nil
	}
	vsMeterOf(ctx).SetLeft(len(out))
	if tooMany {
		out = append(out, cfBlockingFinding(part, "many", fmt.Sprintf("More than %d differences on %s:", cfMaxFindings, L), "Too many differences to accept one by one. Find what still writes to the old server, stop it, then retry this part."))
	}
	return cfCap(part, out), nil
}

// vsShareFindings checks the shares like vsVerifyShares, listing each share
// whose folder is missing or resolves differently in the copy instead of
// stopping at the first. A share list that cannot be read is an error.
func vsShareFindings(plan *vsPlan) (int, []cutFinding, error) {
	src, err := vsSourceShares(plan.Source)
	if err != nil {
		return 0, nil, err
	}
	copy, err := vsStagedShares(vsSystemPair(plan).Dest)
	if err != nil {
		return 0, nil, err
	}
	paths, err := vsSharePaths(plan, src, copy)
	if err != nil {
		return 0, nil, err
	}
	var out []cutFinding
	for _, path := range paths {
		real, rerr := vsStagedReal(plan, path)
		if rerr == nil {
			rerr = vsCheckCopiedPath(plan, real)
		}
		if rerr != nil {
			f := cutFinding{Part: "shares", Kind: "share-resolve", Path: path, Severity: cfMinor, Title: "A shared folder resolves differently in the copy: " + path, Detail: rerr.Error(), Why: "The share exists and its folder was copied; only the way its path resolves in the copy before the switch could not be checked. Windows resolves it on the moved server after the restart."}
			f.ID = cfID("shares", f.Kind, path, "")
			out = append(out, f)
			continue
		}
		if fi, e := os.Stat(real); e != nil || !fi.IsDir() {
			f := cutFinding{Part: "shares", Kind: "share-missing", Path: path, Severity: cfBlocking, Title: "A shared folder is missing in the copy: " + path, Why: "Users would find the share empty or missing on the moved server."}
			f.ID = cfID("shares", f.Kind, path, "")
			out = append(out, f)
		}
	}
	return len(paths), out, nil
}

// lcCopyRecheck copies the failed drives once more after lcRecheckDelay
// and returns the findings left (rule 299: re-check before reporting).
func (o *lcWindowsOps) lcCopyRecheck(letters []string, stopped []string, running map[string]bool) []cutFinding {
	if o.progress != nil {
		o.progress(fmt.Sprintf("Some files were not copied. Copying them once more in %d seconds.", int(lcRecheckDelay.Seconds())))
	}
	o.stage(lcStage{Name: "recopy", EtaSec: int64(lcRecheckDelay.Seconds()), Detail: fmt.Sprintf("Some files of %s were not copied. Copying them once more in %d seconds.", strings.Join(lcUpperLetters(letters), ", "), int(lcRecheckDelay.Seconds()))})
	time.Sleep(lcRecheckDelay)
	_ = o.copyFinalDrives(letters)
	return lcCopyFindings(o.a.vsPlanCopy(), letters, stopped, running)
}

// vsAcceptFinal counts a drive's final copy whose only problems were
// accepted with Continue anyway: the record says so.
func (a *application) vsAcceptFinal(letter, note string) {
	a.vsSetPair(letter, func(q *vsPair) {
		if q.State == "running" {
			return
		}
		q.FinalOK = true
		q.Note = strings.TrimSpace(strings.TrimSpace(q.Note) + " " + note)
	})
}

// lcAction answers a paused live cutover (rule 299): Retry this part,
// Continue anyway, Stop the service and retry, or Roll back. It is refused
// while another console holds the cutover lease (rule 289), and validated
// against the pause first, so a blocking finding is never overridden.
func (a *application) lcAction(req lcActionRequest) (map[string]any, *userMsg) {
	req.Agent, req.Job = strings.TrimSpace(req.Agent), strings.TrimSpace(req.Job)
	view := a.livecut.View()
	if view == nil || view.Job != req.Job || (req.Agent != "" && view.Agent != "" && view.Agent != req.Agent) {
		return nil, &userMsg{Say: "There is no cutover of this job on this computer.", Do: "Check again."}
	}
	if req.Agent == "" {
		req.Agent = view.Agent
	}
	if req.Action == lcActStop {
		return a.lcStop(req)
	}
	if req.Action == lcActRestart {
		return a.lcRestartPrepared(req)
	}
	if view.Running {
		return nil, &userMsg{Say: "The cutover is running now.", Do: "Wait until it asks for you."}
	}
	pause := a.livecut.Paused(req.Agent, req.Job)
	if err := lcValidateAction(pause, req); err != nil {
		return nil, &userMsg{Say: err.Error()}
	}
	console := a.replConsole()
	if console == nil {
		return nil, &userMsg{Say: "The agent store on this computer could not be opened."}
	}
	client, err := console.Client(req.Agent)
	if err != nil {
		return nil, &userMsg{Say: "The old server's agent is not paired with this computer.", Details: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	jobs, jerr := client.Jobs(ctx)
	cancel()
	// Rule 305: while the old server turns off its agent may no longer
	// answer; the cutover lease (rule 289) is checked whenever it does.
	if jerr != nil && !lcOffAction(req.Action) {
		return nil, &userMsg{Say: "The old server's agent did not answer, so the cutover was not changed.", Do: "Check that the old server is on and its agent runs, then try again.", Details: jerr.Error()}
	}
	for _, j := range jobs.Jobs {
		if j.Spec.ID == req.Job {
			if why := lcLeaseRefusal(j.CutoverOwner); why != "" {
				return nil, &userMsg{Say: why}
			}
		}
	}
	if req.By == "" {
		req.By = signedInAccountName()
	}
	if req.Console == "" {
		req.Console = a.computerName
	}
	who := vmNonEmpty(req.By, "someone") + " on " + vmNonEmpty(req.Console, "this computer")
	plan := a.lcBoundPlan(req.Agent, req.Job)
	carryOn := func() *userMsg {
		if plan == nil {
			return &userMsg{Say: "The drive plan of this job is not on this computer any more.", Do: "Roll back, or restore the plan."}
		}
		if err := a.startLiveCutover(client, req.Agent, req.Job, plan, false, false, view.FinalVerify); err != nil {
			return &userMsg{Say: err.Error()}
		}
		return nil
	}
	if lcOffAction(req.Action) {
		return a.lcOffAnswer(req, view, who, carryOn)
	}
	switch req.Action {
	case cfActRetry:
		a.jobLog(req.Job, "Live cutover of %s: %s chose Retry this part (%s).", vmNonEmpty(view.Agent, req.Job), who, lcPartTitle(pause.Part))
		if m := carryOn(); m != nil {
			return nil, m
		}
	case cfActContinue:
		o, err := a.livecut.Accept(req.Agent, req.Job, req.Part, req.Accept, req.By, req.Console, time.Now())
		if err != nil {
			return nil, &userMsg{Say: err.Error()}
		}
		a.vsLog("Live cutover: %s", cfOverrideText(o))
		for _, acc := range o.Accepted {
			a.vsLog("Live cutover: accepted: %s", acc.Title)
		}
		if m := carryOn(); m != nil {
			return nil, m
		}
	case cfActStopService:
		a.vsLog("Live cutover: %s chose Stop %s and retry.", who, req.Service)
		actx, acancel := context.WithTimeout(context.Background(), time.Minute)
		err := client.Action(actx, req.Job, replStopServiceAction(req.Service))
		acancel()
		if err != nil {
			return nil, &userMsg{Say: "The old server did not stop " + req.Service + ".", Do: "Stop it there by hand, then choose Retry this part. An agent older than this console cannot stop one service: update it.", Details: err.Error()}
		}
		if lister, ok := client.(interface {
			CutoverServices(context.Context) ([]replServiceInfo, error)
		}); ok {
			deadline := time.Now().Add(2 * time.Minute)
			for {
				sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
				rows, lerr := lister.CutoverServices(sctx)
				scancel()
				if lerr == nil && !strings.EqualFold(acServiceMap(rows)[strings.ToLower(req.Service)], "running") {
					break
				}
				if time.Now().After(deadline) {
					return nil, &userMsg{Say: req.Service + " still runs on the old server two minutes after it was asked to stop.", Do: "Stop it there by hand, then choose Retry this part."}
				}
				time.Sleep(lcPoll)
			}
		}
		if m := carryOn(); m != nil {
			return nil, m
		}
	case cfActRollBack:
		if a.livecut.ShutdownAccepted() || a.livecut.ShutdownTried() {
			return nil, &userMsg{Say: "The old server was already asked to shut down.", Do: "Use Roll back the move, which starts the old server again."}
		}
		a.vsLog("Live cutover: %s chose Roll back.", who)
		actx, acancel := context.WithTimeout(context.Background(), time.Minute)
		err := client.Action(actx, req.Job, "rollback")
		acancel()
		if err != nil {
			return nil, &userMsg{Say: "The old server's agent did not roll back, so its services may still be stopped.", Do: "Check the old server and try again.", Details: err.Error()}
		}
		a.livecut.rolledBack(req.Agent, req.Job, time.Now())
		a.lcTimeForget(req.Agent, req.Job)
		a.vsEndFinal(req.Job)
	}
	return map[string]any{"ok": true, "cutover": a.lcViewNow()}, nil
}

// vsShareRootsFor reads the old server's shared folders ("d:\data\" to the
// share name) for the classification of permission findings (rule 301);
// empty when they cannot be read.
func vsShareRootsFor(plan *vsPlan) map[string]string {
	out := map[string]string{}
	if plan == nil {
		return out
	}
	shares, err := vsSourceShares(plan.Source)
	if err != nil {
		return out
	}
	for name, values := range shares.Definitions {
		for _, v := range values {
			if len(v) > 5 && strings.EqualFold(v[:5], "Path=") {
				out[strings.ToLower(strings.TrimSuffix(v[5:], `\`))+`\`] = name
			}
		}
	}
	return out
}

// lcStop is Stop the cutover (rule 447). It needs nothing of the old server
// and waits for nothing: a yes says that this computer will not restart as
// the moved server.
func (a *application) lcStop(req lcActionRequest) (map[string]any, *userMsg) {
	who := vmNonEmpty(req.By, signedInAccountName()) + " on " + vmNonEmpty(req.Console, a.computerName)
	if !a.livecut.Hold(req.Job, time.Now()) {
		now := a.livecut.View()
		if now != nil && (now.Running || now.Done) {
			a.jobLog(req.Job, "Live cutover: %s chose Stop the cutover, too late: the restart was already given out.", who)
			return nil, &userMsg{Say: "It is too late to stop: " + a.computerName + " is restarting as the moved server, or already did.", Do: "Keep the old server off, then choose Roll back the move."}
		}
		return nil, &userMsg{Say: "The cutover does not run any more.", Do: "Continue the cutover, or choose Roll back the move."}
	}
	a.jobLog(req.Job, "Live cutover: %s chose Stop the cutover. It ends after the part it works on, and this computer does not restart.", who)
	return map[string]any{"ok": true, "cutover": a.lcViewNow()}, nil
}

// lcRestartPrepared restarts a target server that a finished cutover left
// prepared (rule 478): the old server is checked to be off once more first.
func (a *application) lcRestartPrepared(req lcActionRequest) (map[string]any, *userMsg) {
	gone := &userMsg{Say: "This computer is not prepared to start as the moved server any more.", Do: "Check the job, then cut over again."}
	a.volsync.nativeGate.RLock()
	defer a.volsync.nativeGate.RUnlock()
	if a.nativeTargetHeld() {
		return nil, &userMsg{Say: nativeHeld}
	}
	plan, view := a.lcBoundPlan(req.Agent, req.Job), a.livecut.View()
	if view == nil || view.Running {
		return nil, &userMsg{Say: "The cutover is running now.", Do: "Wait until it is done."}
	}
	failover := a.livecut.Failover(req.Job)
	if plan == nil && !failover || !a.lcPreparedFor(req.Job) || !lcWaitsForRestart(view) {
		return nil, gone
	}
	if !isAdministrator() {
		return nil, &userMsg{Say: "Restarting this computer as the moved server needs administrator rights.", Do: "Start the application as an administrator."}
	}
	a.growGate.mu.Lock()
	defer a.growGate.mu.Unlock()
	if a.growGate.hold != nil {
		return nil, &userMsg{Say: "This computer is expanding a drive.", Do: "Restart when that is done."}
	}
	console := a.replConsole()
	if console == nil {
		return nil, &userMsg{Say: "The agent store on this computer could not be opened."}
	}
	client, err := console.Client(req.Agent)
	if err != nil {
		return nil, &userMsg{Say: "The old server's agent is not paired with this computer.", Details: err.Error()}
	}
	source := req.Agent
	if rec, ok := console.Record(req.Agent); ok {
		source = vmNonEmpty(rec.Name, rec.Address)
	}
	if plan != nil {
		source = plan.Source
	}
	ops := &lcWindowsOps{a: a, client: client, agent: req.Agent, job: req.Job, plan: plan, sureOff: true}
	if failover {
		// Rule 702: a failover has no step that waits for the old server to
		// go off, so an old server that came back is looked for here.
		if probe := ops.sourceProbe(); probe != nil {
			if what := probe(); what != "" {
				return nil, &userMsg{Say: "The old server answers again (" + what + "), so this computer was not restarted.", Do: "Turn the old server off and choose Restart again. To go on using the old server, leave this computer as it is."}
			}
		}
	}
	if !a.beginCriticalOperation() {
		return nil, &userMsg{Say: "An update is being installed.", Do: "Try again after it finishes."}
	}
	if err := a.livecut.AddRestart(req.Agent, req.Job); err != nil {
		a.endCriticalOperation()
		return nil, gone
	}
	a.lcReports.Again(view.Started)
	who := vmNonEmpty(req.By, signedInAccountName()) + " on " + vmNonEmpty(req.Console, a.computerName)
	log := func(line string) { a.jobLog(req.Job, "Live cutover of %s: %s", source, line) }
	log(who + " chose Restart.")
	go func() {
		defer a.endCriticalOperation()
		a.livecut.Run(ops, log, time.Now)
		if v := a.livecut.View(); v != nil && !v.Done {
			a.lcDisarmKept(req.Job)
		}
		if a.livecut.RolledBackNow() {
			if note := a.lmCleanTarget(req.Job); note != "" {
				log(note)
			}
		}
		ops.finishRestart(log)
	}()
	return map[string]any{"ok": true, "cutover": a.lcViewNow()}, nil
}
