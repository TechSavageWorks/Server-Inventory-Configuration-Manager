package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// After a live target cutover (AGENTS.md rule 258) the console checks the
// moved server by itself, from whatever computer it runs on: the copy starts
// the old server's own agent at the old address, so the agent answers for
// the moved server's name, drives and services, and this computer checks
// what clients use (name resolution, file sharing, its shares, remote
// desktop and the web site when IIS was one of the services). acEvaluate
// turns what was read into Pass/Warn/Fail rows with their evidence; it never
// changes anything.

// acCheck is one row of the after-cutover checks.
type acCheck struct {
	ID       string `json:"id"`
	Area     string `json:"area"` // identity, services, clients
	Name     string `json:"name"`
	Result   string `json:"result"` // pass, warn, fail
	Evidence string `json:"evidence"`
	// List is what Details shows in full, one a line.
	List []string `json:"list,omitempty"`
	// Covers names the post-cutover checklist line a passing row confirms.
	Covers string `json:"covers,omitempty"`
	// Fix names the one-button fix the row offers: "rename" (rule 276).
	Fix string `json:"fix,omitempty"`
}

// acShare is one shared folder of the moved server as this computer sees it.
type acShare struct {
	Name   string `json:"name"`
	Opened bool   `json:"opened"`
	Error  string `json:"error,omitempty"`
}

// acFacts is what the checks read; an empty field was not read.
type acFacts struct {
	Answered  bool
	AnswerErr string
	Starting  bool   // the restart into the moved server was only minutes ago
	Awaited   bool   // the cutover was only minutes ago and nothing has answered since
	Leaving   bool   // the old server finished its cutover and is about to go off
	Address   string // the address the agent answered at
	Computer  string // the computer name the agent reports
	Expected  string // the old server's name
	Rename    string // the name the cutover plan gives the moved server, "" keeps Expected
	OS        string
	Platform  string
	Letters   []string // drive letters mounted on the moved server
	Want      []string // drive letters the old server had, when known
	DisksErr  string

	Services    map[string]string // service name to state, for the services the cutover stopped
	ServicesErr string

	Resolved   []string // addresses the old name resolves to from here
	LookedUp   string   // the name looked up, when not Expected (a renamed server)
	ResolveErr string
	AgentIPs   []string // addresses the agent's own address resolves to
	Ports      map[string]bool
	Shares     []acShare
	SharesErr  string
	Web        string // "" not checked, else the HTTP status line or error
	WebOK      bool

	// SQL is one result per SQL Server instance the cutover stopped,
	// signed in with this computer's Windows sign-in (rule 268).
	SQL    []acSQLResult
	SQLErr string
	// Trust is the moved server's domain secure channel: "" not checked,
	// "workgroup", "ok", "broken" or "unknown"; TrustText the evidence.
	Trust     string
	TrustText string

	// Identity is who answered at the server's address (acIdentity): "moved"
	// (its agent says it is the moved server of this job: Prepare wrote
	// moved-server.json into the copy, rule 258), "old" (an agent new
	// enough to say so does not: the old server still answers), "other"
	// (the moved server of another job) or "unknown" (an agent too old to
	// say). "" was not read and adds no row.
	Identity string
	// OldOff is what the live cutover's shutdown step recorded when it
	// confirmed the old server off (lcWaitOff), "" when it did not run here.
	OldOff string

	// SweepDrives are the drives whose copied files the moved server's
	// agent reads once after the restart (rule 294's "after" choice,
	// rule 296); Sweep is what it reported and SweepErr why it could not.
	SweepDrives []string
	Sweep       *vsSweepStatus
	SweepErr    string
	// SweepWanted says that the cutover's choice included that read, so its
	// row shows even when nothing says which drives to read (rule 429).
	SweepWanted bool
}

// acStartTime is how long after its restart a moved server may take to answer
// before the checks call that a failure (rule 422): Windows sets up the new
// hardware, and may restart once more.
const acStartTime = 15 * time.Minute

// acStarting says whether this console's cutover of the job restarted the
// target into the moved server only minutes ago.
func acStarting(v *lcView, agent, job string, now time.Time) bool {
	if v == nil || v.Job != job || agent != "" && v.Agent != "" && v.Agent != agent || !v.RolledBack.IsZero() {
		return false
	}
	for _, s := range v.Steps {
		if s.ID == "restart" && !s.StartedAt.IsZero() && (s.State == "done" || s.State == "running") {
			age := now.Sub(s.StartedAt)
			return age >= 0 && age < acStartTime
		}
	}
	return false
}

// acAwaited says whether a job was cut over, or its old server last heard, only
// minutes ago. A new machine that is started by itself, from the copies for
// one, has no restart step that says so (rule 724).
func acAwaited(status replJobStatus, heard, now time.Time) bool {
	if status.State != replStateCutDone {
		return false
	}
	last := status.CutoverAt
	if heard.After(last) {
		last = heard
	}
	age := now.Sub(last)
	return !last.IsZero() && age >= 0 && age < acStartTime
}

// acLeaving says whether a job's old server is still within the time its
// planned shutdown may take. After that, its answer is a failure.
func acLeaving(status replJobStatus, now time.Time) bool {
	return replShuttingDown(status) && now.Before(status.Shutdown.Due.Add(replShutdownGrace))
}

// acCutover finds the record of a job's cutover for the after-cutover checks
// and says whether the moved server is still starting (rule 423). A console
// on another computer holds no record of its own: the cutover ran on the
// target, so the record is the one its Target Service last reported. That
// answer can be from just before the restart, because the target goes away
// with it, so a cutover that was past the old server's shutdown when the
// target was last heard counts as starting too.
func acCutover(own *lcView, targets []replTargetRow, agent, job string, now time.Time) (*lcView, bool) {
	mine := func(v *lcView) bool {
		return v != nil && v.Job == job && (agent == "" || v.Agent == "" || v.Agent == agent)
	}
	var cut *lcView
	var live replTargetLive
	if mine(own) {
		cut = own
	}
	for _, t := range targets {
		if t.Live.Info == nil || !mine(t.Live.Info.LiveCut) {
			continue
		}
		if v := t.Live.Info.LiveCut; cut == nil || v.Started.After(cut.Started) {
			cut, live = v, t.Live
		}
	}
	if acStarting(cut, agent, job, now) {
		return cut, true
	}
	if cut == nil || !cut.Running || live.Reachable || !cut.RolledBack.IsZero() || now.Sub(live.LastContact) >= acStartTime {
		return cut, false
	}
	for _, s := range cut.Steps {
		if s.ID == "shutdown" && s.State == "done" {
			return cut, true
		}
	}
	return cut, false
}

// acSweepWanted says whether the job's cutover chose the read after the
// restart and copied drives as files, so that its row has to show (rule 429).
func acSweepWanted(v *lcView, agent, job string) bool {
	if v == nil || v.Job != job || (agent != "" && v.Agent != "" && v.Agent != agent) || v.FinalVerify != vsVerifyAfter || !v.RolledBack.IsZero() {
		return false
	}
	for _, s := range v.Steps {
		if s.ID == "drives" {
			return true
		}
	}
	return false
}

// acDrivePlan is the job's drive plan: this console's own, or the one a
// target last reported when the cutover ran there (rule 429).
func acDrivePlan(own *vsPlan, targets []replTargetRow, agent, job string) *vsPlan {
	if own != nil && own.Job == job {
		return own
	}
	for _, t := range targets {
		if t.Live.Info != nil && volSyncPlanMatchesJob(t.Live.Info.VolSyncPlan, agent, job) {
			return t.Live.Info.VolSyncPlan
		}
	}
	return nil
}

// acSweepDrives lists the drives the after-cutover checks have the moved
// server read (the read sweep) for this console's live cutover of the job:
// only when its final copy was checked by the changed files with the read
// after the restart (finalVerify "after") and it was not rolled back.
func acSweepDrives(v *lcView, plan *vsPlan, agent, job string) []string {
	if v == nil || v.Job != job || (agent != "" && v.Agent != "" && v.Agent != agent) || v.FinalVerify != vsVerifyAfter || !v.RolledBack.IsZero() {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	addLetter := func(l string) {
		L := strings.ToUpper(strings.TrimSuffix(l, ":"))
		if L != "" && !seen[L] {
			seen[L] = true
			out = append(out, L)
		}
	}
	for _, s := range v.Steps {
		if s.ID != "drives" {
			continue
		}
		for _, m := range s.Marks {
			addLetter(m.Letter)
		}
		for _, d := range s.Drives {
			addLetter(d.Letter)
		}
	}
	if len(out) == 0 && plan != nil && plan.Job == job {
		for _, p := range plan.Pairs {
			if p.Dest != "" {
				addLetter(p.Letter)
			}
		}
	}
	return out
}

// acSweepStart says whether the read sweep should be started now: it has
// not run on the moved server yet, or Check again asked and none runs.
func acSweepStart(st vsSweepStatus, again bool) bool {
	return st.State == "idle" || st.State == "" || again && st.State != "running"
}

// acSweepRow is the read sweep's row of the after-cutover checks, in plain
// words, with Check again (fix "readsweep").
func acSweepRow(f acFacts) (acCheck, bool) {
	if len(f.SweepDrives) == 0 && !f.SweepWanted {
		return acCheck{}, false
	}
	row := acCheck{ID: "readsweep", Area: "identity", Name: "Every copied file reads on the moved server", Fix: "readsweep"}
	if len(f.SweepDrives) == 0 {
		row.Result, row.Fix = "warn", ""
		row.Evidence = "The read of every copied file after the restart was chosen, but it did not run: the cutover's record does not say which drives were copied. The copy was checked before the restart as usual. Open some files on the copied drives to be sure."
		return row, true
	}
	if f.SweepErr != "" || f.Sweep == nil {
		row.Result = "warn"
		row.Evidence = "The moved server's agent could not start reading the copied files of " + strings.Join(lcUpperLetters(f.SweepDrives), ", ") + " (" + strings.TrimSuffix(orText(f.SweepErr, "no answer"), ".") + "). Update its agent if it is older than this console, then choose Check again."
		return row, true
	}
	// Check again while it runs reads how far it got; once it ended it
	// reads every file again.
	row.Result, row.Evidence = vsSweepCheck(*f.Sweep)
	return row, true
}

// acIdentity tells who answered at the server's address from its agent's
// hello: the replacement carries the moved-server marker for the job, the
// old server does not. An agent older than 3.5.84 never reports the marker,
// so its silence proves nothing.
func acIdentity(job string, movedFor []string, version string) string {
	for _, id := range movedFor {
		if id == job {
			return "moved"
		}
	}
	if len(movedFor) > 0 {
		return "other"
	}
	if lmNewAgent(version) {
		return "old"
	}
	return "unknown"
}

// acOldAnswered is the evidence every moved-server check shows when the
// old server, not the replacement, answered (2026-12-16: a job flagged cut
// over by the source agent alone passed every check against the old
// server).
const acOldAnswered = "The old server answered, not the new one."

// acNotMoved turns every row into a failure when the computer that
// answered is not this job's moved server: what it read describes the old
// server (or another job's moved server), so nothing of it confirms the
// move. Fix "cutover" offers the cutover (Continue or Roll back).
func acNotMoved(f acFacts, rows []acCheck) []acCheck {
	lead, why := acOldAnswered, "Its agent at "+orText(f.Address, "the server's address")+" does not say it is the moved server of this job, so the cutover has not switched it. Open the cutover to finish it, or roll it back."
	if f.Identity == "other" {
		lead, why = "Another job's moved server answered, not this one.", "Its agent at "+orText(f.Address, "the server's address")+" is the moved server of a different job. Check the server's address and the cutover."
	}
	out := []acCheck{{ID: "answers", Area: "identity", Name: "Moved server answers", Result: "fail", Evidence: lead + " " + why, Fix: "cutover"},
		{ID: "oldoff", Area: "identity", Name: "Old server is off", Result: "fail", Evidence: lead + " It is still on at " + orText(f.Address, "the server's address") + ".", Fix: "cutover"}}
	for _, c := range rows {
		if c.ID == "answers" {
			continue
		}
		c.Result, c.Covers, c.Fix = "fail", "", "cutover"
		c.Evidence = lead + " (" + strings.TrimSuffix(c.Evidence, ".") + ".)"
		out = append(out, c)
	}
	return out
}

type acSQLResult struct {
	Instance string `json:"instance"`
	OK       bool   `json:"ok"`
	Login    bool   `json:"login"` // the sign-in has no SQL login: SQL answered
	Offline  int    `json:"offline"`
	Text     string `json:"text"`
}

// acSQLInstances maps the SQL Server services the cutover stops to the
// instance names to sign in to on the moved server.
func acSQLInstances(target string, services []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range services {
		up := strings.ToUpper(strings.TrimSpace(s))
		name := ""
		switch {
		case up == "MSSQLSERVER":
			name = target
		case strings.HasPrefix(up, "MSSQL$") && len(up) > 6:
			name = target + `\` + strings.TrimSpace(s)[6:]
		}
		if name != "" && !seen[strings.ToLower(name)] {
			seen[strings.ToLower(name)] = true
			out = append(out, name)
		}
	}
	return out
}

func acShort(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.IndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	return strings.ToUpper(name)
}

// acEvaluate grades the facts. wantServices are the services the cutover
// stopped, in their saved order.
func acEvaluate(f acFacts, wantServices []string) []acCheck {
	var out []acCheck
	add := func(id, area, name, result, evidence, covers string) {
		out = append(out, acCheck{ID: id, Area: area, Name: name, Result: result, Evidence: evidence, Covers: covers})
	}
	if f.Leaving && f.Identity == "old" {
		// Rule 701: what an old server on its way out says is no result.
		add("answers", "identity", "Moved server answers", "running", "The old server still answers at "+orText(f.Address, "the server's address")+". It was told to shut down after the cutover, which can take a few minutes. This is checked again until the new server answers.", "")
		return out
	}
	if !f.Answered {
		why := f.AnswerErr
		if why == "" {
			why = "no answer"
		}
		if f.Starting {
			add("answers", "identity", "Moved server answers", "running", "The moved server is still starting, so its agent does not answer yet ("+why+"). If its new network adapter has no address, it gets the old one back and restarts once more by itself. This is checked again until it answers.", "")
			return out
		}
		if f.Awaited {
			add("answers", "identity", "Moved server answers", "running", "Nothing answers at the server's address yet ("+why+"). That is normal until the new server has started, which can take several minutes. Start it if that is not done yet. This is checked again until it answers.", "")
			return out
		}
		add("answers", "identity", "Moved server answers", "fail", "Its agent does not answer yet ("+why+"). It answers once the moved server has started; check again in a minute.", "network")
		return out
	}
	switch f.Identity {
	case "moved":
		add("answers", "identity", "Moved server answers", "pass", "Its agent answered at "+f.Address+" and says it is the moved server of this job.", "")
		off := "The server's address answers as the moved server, so the old server no longer holds it."
		if f.OldOff != "" {
			off += " The cutover confirmed it off: " + strings.TrimSuffix(f.OldOff, ".") + "."
		}
		add("oldoff", "identity", "Old server is off", "pass", off, "")
	case "unknown":
		add("answers", "identity", "Moved server answers", "warn", "Its agent answered at "+f.Address+", but it is too old to say whether it is the moved server or the old one. Update the agent, or check at the console which computer is on.", "")
	default:
		add("answers", "identity", "Moved server answers", "pass", "Its agent answered at "+f.Address+".", "")
	}
	switch {
	case f.Rename != "" && f.Computer != "" && acShort(f.Computer) == acShort(f.Rename):
		add("name", "identity", "Computer name", "pass", f.Computer+", the name chosen in the cutover settings.", "")
	case f.Rename != "" && f.Computer != "" && f.Expected != "" && acShort(f.Computer) == acShort(f.Expected):
		add("name", "identity", "Computer name", "warn", f.Computer+" still has the old server's name. The cutover settings rename it to "+f.Rename+"; Rename restarts it once.", "")
		out[len(out)-1].Fix = "rename"
	case f.Rename != "" && f.Computer != "":
		add("name", "identity", "Computer name", "fail", "Reported "+f.Computer+", expected "+f.Rename+" (the name chosen in the cutover settings).", "")
	case f.Expected == "" || f.Computer == "":
		add("name", "identity", "Computer name", "warn", "Reported name: "+orText(f.Computer, "none")+".", "")
	case acShort(f.Computer) == acShort(f.Expected):
		add("name", "identity", "Computer name", "pass", f.Computer+", the old server's name.", "")
	default:
		add("name", "identity", "Computer name", "fail", "Reported "+f.Computer+", expected "+f.Expected+".", "")
	}
	if f.OS != "" || f.Platform != "" {
		add("system", "identity", "Windows and platform", "pass", strings.TrimSpace(f.OS+" on "+orText(f.Platform, "this platform")), "")
	}
	switch {
	case f.DisksErr != "":
		add("drives", "identity", "Drive letters", "warn", "Could not read the drives: "+f.DisksErr, "")
	case len(f.Want) > 0:
		have := map[string]bool{}
		for _, l := range f.Letters {
			have[strings.ToUpper(l)] = true
		}
		var missing []string
		for _, l := range f.Want {
			if !have[strings.ToUpper(l)] {
				missing = append(missing, strings.ToUpper(l)+":")
			}
		}
		if len(missing) > 0 {
			// Rule 308: a CD or ISO can take an old letter at the first
			// start; the moved server's first-start step gives it back.
			add("drives", "identity", "Drive letters", "fail", "Missing "+strings.Join(missing, ", ")+". Mounted: "+acLetters(f.Letters)+". A CD or ISO may hold the letter: the moved server's first-start step moves it off and gives the drive its letter back a few minutes after the start, then restarts the Server service and the services that failed. Check again in a few minutes; if it stays missing, see Move\\Move.log in ProgramData on the moved server.", "")
		} else {
			add("drives", "identity", "Drive letters", "pass", "Every drive of the old server is mounted: "+acLetters(f.Letters)+".", "")
		}
	default:
		add("drives", "identity", "Drive letters", "pass", "Mounted: "+acLetters(f.Letters)+".", "")
	}

	if row, ok := acSweepRow(f); ok && f.Identity == "moved" {
		out = append(out, row)
	}

	switch {
	case len(wantServices) == 0:
	case f.ServicesErr != "":
		add("services", "services", "Services", "warn", "Could not read services: "+f.ServicesErr, "")
	default:
		allRunning := true
		for _, name := range wantServices {
			state := f.Services[strings.ToLower(name)]
			switch {
			case strings.EqualFold(state, "running"):
				add("svc:"+name, "services", name, "pass", "Running.", "")
			case state == "":
				allRunning = false
				add("svc:"+name, "services", name, "fail", "Not found on the moved server.", "")
			case f.Starting && f.Identity == "moved":
				// Rule 423: the services start one after another, some
				// only after the first start's own steps.
				allRunning = false
				add("svc:"+name, "services", name, "running", "Not running yet ("+strings.ToLower(state)+"). The moved server is still starting its services. This is checked again by itself.", "")
			default:
				allRunning = false
				add("svc:"+name, "services", name, "fail", state+". Start it on the moved server.", "")
			}
		}
		if allRunning {
			out[len(out)-1].Covers = "services"
		}
	}

	lookName := f.Expected
	if f.LookedUp != "" {
		lookName = f.LookedUp
	}
	agent := map[string]bool{}
	for _, ip := range f.AgentIPs {
		agent[ip] = true
	}
	switch {
	case f.ResolveErr != "":
		add("dns", "clients", "Name resolves", "fail", lookName+" does not resolve from this computer: "+f.ResolveErr, "")
	case len(f.Resolved) == 0:
	default:
		match := false
		for _, ip := range f.Resolved {
			if agent[ip] {
				match = true
			}
		}
		if match || len(agent) == 0 {
			add("dns", "clients", "Name resolves", "pass", lookName+" resolves to "+strings.Join(f.Resolved, ", ")+".", "dns")
		} else {
			add("dns", "clients", "Name resolves", "warn", lookName+" resolves to "+strings.Join(f.Resolved, ", ")+", but the moved server answered at "+strings.Join(f.AgentIPs, ", ")+". Clients may reach the wrong computer until DNS is updated.", "")
		}
	}
	portNames := map[string]string{"445": "File sharing", "3389": "Remote desktop"}
	var ports []string
	for p := range f.Ports {
		ports = append(ports, p)
	}
	sort.Strings(ports)
	for _, p := range ports {
		name := portNames[p]
		if name == "" {
			name = "Port " + p
		}
		if f.Ports[p] {
			add("port:"+p, "clients", name, "pass", "Port "+p+" accepts connections.", "")
		} else {
			result := "fail"
			if p == "3389" {
				result = "warn"
			}
			add("port:"+p, "clients", name, result, "Port "+p+" does not accept connections from this computer.", "")
		}
	}
	switch {
	case f.SharesErr != "":
		add("shares", "clients", "Shared folders", "warn", "Could not list the shares: "+f.SharesErr, "")
	case len(f.Shares) > 0:
		var bad []string
		for _, s := range f.Shares {
			if !s.Opened {
				bad = append(bad, s.Name+" ("+orText(s.Error, "did not open")+")")
			}
		}
		if len(bad) > 0 {
			add("shares", "clients", "Shared folders", "fail", fmt.Sprintf("%d of %d did not open: %s.", len(bad), len(f.Shares), strings.Join(bad, ", ")), "")
		} else {
			names := make([]string, 0, len(f.Shares))
			for _, s := range f.Shares {
				names = append(names, s.Name)
			}
			add("shares", "clients", "Shared folders", "pass", fmt.Sprintf("All %d open from this computer: %s.", len(f.Shares), strings.Join(names, ", ")), "apps")
		}
	}
	if f.Web != "" {
		if f.WebOK {
			add("web", "clients", "Web site", "pass", "Answered: "+f.Web+".", "apps")
		} else {
			add("web", "clients", "Web site", "fail", f.Web+".", "")
		}
	}
	if f.SQLErr != "" {
		add("sql", "apps", "SQL Server", "warn", "Could not run the sign-in check: "+f.SQLErr, "")
	}
	for _, r := range f.SQL {
		id, name := "sql:"+strings.ToLower(r.Instance), "SQL Server "+r.Instance
		switch {
		case r.OK && r.Offline == 0:
			add(id, "apps", name, "pass", "Signed in with this computer's Windows sign-in: "+r.Text+".", "apps")
		case r.OK:
			add(id, "apps", name, "warn", "Signed in, but "+r.Text+".", "")
		case r.Login:
			add(id, "apps", name, "warn", "SQL Server answers, but this Windows sign-in has no SQL login, so its databases were not read: "+r.Text, "")
		case acSQLNameLookup(r, f.Services):
			add(id, "apps", name, "warn", "Its service runs on the moved server, but this computer could not look up the instance by name, so its databases were not read. That lookup needs the SQL Server Browser service and UDP port 1434 open in the server's firewall. If this computer could not reach it by name on the old server either, the move did not cause it. ("+strings.TrimSuffix(r.Text, ".")+".)", "")
		default:
			add(id, "apps", name, "fail", "Could not sign in: "+r.Text, "")
		}
	}
	switch f.Trust {
	case "ok", "pdc":
		add("trust", "identity", "Domain trust", "pass", f.TrustText, "")
	case "broken":
		add("trust", "identity", "Domain trust", "fail", f.TrustText+acTrustFix(f.TrustText), "")
	case "unknown":
		add("trust", "identity", "Domain trust", "warn", "Could not check: "+f.TrustText, "")
	}
	// Clients can connect when it answers and nothing about reaching it failed.
	reach := true
	for _, c := range out {
		if c.Area == "clients" && c.Result == "fail" || c.ID == "name" && c.Result == "fail" {
			reach = false
		}
	}
	if reach && len(f.Ports) > 0 && out[0].Result == "pass" {
		out[0].Covers = "network"
	}
	switch f.Identity {
	case "old", "other":
		return acNotMoved(f, out)
	case "unknown":
		// Nothing proves the replacement answered: no line of the
		// checklist is confirmed by the app.
		for i := range out {
			out[i].Covers = ""
		}
	}
	return out
}

// acSQLNameLookup says that a sign-in ended at looking up a named instance
// (SQL Server's network error 26) while the instance's own service runs: the
// way to the SQL Server Browser is closed, not the database (rule 430).
func acSQLNameLookup(r acSQLResult, services map[string]string) bool {
	_, instance, named := strings.Cut(r.Instance, `\`)
	return named && acSQLError26.MatchString(r.Text) && strings.EqualFold(services["mssql$"+strings.ToLower(instance)], "Running")
}

var acSQLError26 = regexp.MustCompile(`(?i)\berror:? 26\b`)

func acLetters(letters []string) string {
	if len(letters) == 0 {
		return "none"
	}
	out := make([]string, 0, len(letters))
	for _, l := range letters {
		out = append(out, strings.ToUpper(l)+":")
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// acDriveLetters lists the drive letters of a disk list (C, D, ...).
func acDriveLetters(disks []replDiskInfo) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range disks {
		for _, v := range d.Volumes {
			for _, m := range v.Mounts {
				m = strings.TrimSpace(m)
				if len(m) >= 2 && m[1] == ':' && (len(m) == 2 || m[2:] == `\`) {
					l := strings.ToUpper(m[:1])
					if !seen[l] {
						seen[l] = true
						out = append(out, l)
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func orText(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// The drive letters a server had before its cutover, kept per agent beside
// the console's agents.json (no key or code): the after-cutover checks
// compare the moved server's letters with them. They are only written while
// none of the agent's jobs is cut over, so the moved server's own reading
// never replaces them.
var acDrivesMu sync.Mutex

func acDrivesPath(consolePath string) string {
	return strings.TrimSuffix(consolePath, filepath.Ext(consolePath)) + "-drives.json"
}

func acLoadDrives(consolePath string) map[string][]string {
	out := map[string][]string{}
	raw, err := os.ReadFile(acDrivesPath(consolePath))
	if err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func acSaveDrives(consolePath, agent string, letters []string) {
	if consolePath == "" || agent == "" || len(letters) == 0 {
		return
	}
	acDrivesMu.Lock()
	defer acDrivesMu.Unlock()
	all := acLoadDrives(consolePath)
	if strings.Join(all[agent], ",") == strings.Join(letters, ",") {
		return
	}
	all[agent] = letters
	if raw, err := json.MarshalIndent(all, "", "  "); err == nil {
		_ = replWriteFileAtomic(acDrivesPath(consolePath), raw)
	}
}

// acServiceMap keys service states by lower-case name and alias.
func acServiceMap(rows []replServiceInfo) map[string]string {
	out := map[string]string{}
	for _, r := range rows {
		out[strings.ToLower(r.Name)] = r.State
		for _, alias := range r.Aliases {
			out[strings.ToLower(alias)] = r.State
		}
	}
	return out
}

// acAgentCutOver says whether any job of the agent is cut over, as this
// console last saw it.
func acAgentCutOver(console *replConsole, agent string) bool {
	rows, _ := console.Rows()
	for _, row := range rows {
		if row.ID != agent {
			continue
		}
		for _, view := range row.Live.Jobs {
			if view.Status.State == replStateCutDone {
				return true
			}
		}
	}
	return false
}

// lmPickOwnEntry picks the computer's own Windows from the moved server's
// boot entries (rule 259): the moved server starts from its copy (a VHD
// entry, current), and the one other Windows entry that is neither a VHD,
// Windows PE nor one of the "Moved server" entries is the computer's own.
// Anything less certain is refused: a wrong default would start the wrong
// Windows.
func lmPickOwnEntry(entries []permBootEntry, current string) (string, error) {
	var cur *permBootEntry
	for i := range entries {
		if strings.EqualFold(entries[i].ID, current) {
			cur = &entries[i]
		}
	}
	if cur == nil {
		return "", fmt.Errorf("the running Windows was not found among the boot entries")
	}
	if !cur.IsVHD {
		return "", fmt.Errorf("this moved server was swapped in as files, not started from a copy of its disk, so there is no other Windows to switch back to here; follow the steps to roll back by hand")
	}
	var own []string
	for _, e := range entries {
		if strings.EqualFold(e.ID, current) || e.IsVHD || e.IsWinPE || strings.HasPrefix(strings.ToLower(e.Description), "moved server") {
			continue
		}
		own = append(own, e.ID)
	}
	switch len(own) {
	case 1:
		return own[0], nil
	case 0:
		return "", fmt.Errorf("the computer's own Windows has no boot entry any more (was the move made permanent?)")
	}
	return "", fmt.Errorf("there are %d other Windows boot entries (%s), so the computer's own could not be told apart; choose it in the boot menu by hand", len(own), strings.Join(own, ", "))
}

// lmState is what a live move's rollback sees at the server's address.
type lmState struct {
	Review     string    `json:"review,omitempty"`
	CutoverAt  time.Time `json:"cutoverAt,omitempty"`
	Restoring  bool      `json:"restoring,omitempty"`
	PowerReady bool      `json:"powerReady,omitempty"`
	// PowerWay is how this console can turn the old server on now: "vm",
	// "wake" or "none". It is no part of the review.
	PowerWay      string            `json:"powerWay,omitempty"`
	OtherMove     bool              `json:"otherMove,omitempty"`
	Answering     bool              `json:"answering"`
	Error         string            `json:"error,omitempty"`
	Computer      string            `json:"computer,omitempty"`
	Version       string            `json:"version,omitempty"`
	Moved         bool              `json:"moved"` // the moved server answers
	JobState      string            `json:"jobState,omitempty"`
	JobMessage    string            `json:"jobMessage,omitempty"`
	Services      []string          `json:"services,omitempty"`
	ServiceStates map[string]string `json:"serviceStates,omitempty"`
	Note          string            `json:"note,omitempty"`
	// RunsFromCopy: it runs from a virtual disk copy (rule 346).
	RunsFromCopy bool `json:"runsFromCopy,omitempty"`
	// NeverStarted: the target says that it never started as the moved
	// server, so there is no new data on it. Settled: it cannot start as
	// that server by itself either, so nobody has to check that it is off
	// (rule 445).
	NeverStarted bool `json:"neverStarted,omitempty"`
	Settled      bool `json:"settled,omitempty"`
	// Untold: this roll back could not tell the target.
	Untold bool `json:"untold,omitempty"`
	// CutRuns: the cutover still runs on the target and would restart it.
	CutRuns bool `json:"cutRuns,omitempty"`
}

// lmSettle takes over what the target knows of itself, v as read just now.
// A target that still works on the cutover, or would start as the moved
// server next, can be that server a moment later, so it settles nothing (lab,
// 2026-12-24: "never started" was shown while it started).
func (st *lmState) lmSettle(v *lcView, job string) {
	mine := v != nil && v.Job == job && !st.Moved && !st.OtherMove
	st.CutRuns = mine && v.Running
	st.NeverStarted = mine && v.NeverStarted && !v.Running && !v.Armed
	st.Settled = st.NeverStarted
}

// Bind the review to the endpoint, role and cutover observed in this
// dialog. Polling timestamps and transient error text are not identity.
func lmRevision(record replAgentRecord, job string, st lmState) string {
	data, _ := json.Marshal([]any{record.ID, record.Name, record.Address, record.Thumbprint, job, st.Answering,
		st.Computer, st.Version, st.Moved, st.OtherMove, st.JobState, st.CutoverAt, st.Services, st.PowerReady, st.Restoring})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// A failed agent read does not prove that a computer is off. The person
// reverting the move must account for changes on the replacement and check
// isolation at the hypervisor or physical console before starting the source.
func lmReview(action, writes string, isolated bool, st lmState) string {
	if action == "state" {
		return ""
	}
	if st.OtherMove {
		return "The responding computer is the replacement for another job. Verify both servers before continuing."
	}
	if st.Restoring {
		return "Wait for the source services to finish starting."
	}
	if st.Answering && (st.Error != "" || st.Computer == "") {
		return "Check the responding server and its job before continuing."
	}
	if action == "power" && (!st.PowerReady || st.Answering) {
		return "Verify the previous cutover and confirm the old server is still off before starting it."
	}
	if action == "power" && st.CutRuns {
		return "The cutover still runs on the target and restarts it as the moved server. Choose Stop the cutover first."
	}
	if writes != "none" && writes != "saved" && !st.NeverStarted {
		return "Account for writes on the moved server first. A rollback does not copy them back."
	}
	if (action == "power" || action == "rollback") && !isolated && !st.Settled {
		return "Confirm at the console that the moved server is off or isolated. A missing reply is not enough."
	}
	if action == "leave" && st.JobState != replStateCutDone {
		return "The moved server did not confirm this cut-over job. Check both servers."
	}
	return ""
}

// lmLeaveRefusal says why the moved server may not be switched back now.
func lmLeaveRefusal(st lmState) string {
	switch {
	case !st.Answering:
		return "Nothing answers at the server's address. Check the moved server at its console before continuing."
	case !st.Moved:
		return "The computer answering is not the moved server (its agent does not say it was moved), so nothing was switched."
	}
	return ""
}

// lmRollbackRefusal says why the old server's job may not be rolled back
// now. A moved server's agent must never get it: it would start
// replicating the moved server.
func lmRollbackRefusal(st lmState, oldConfirmed bool) string {
	switch {
	case !st.Answering:
		return "The old server does not answer yet. Turn it on, wait for it to start, then choose Check now."
	case st.Moved:
		return "The moved server still answers at this address. Switch it back first and wait until it stops answering."
	case st.JobState != replStateCutDone:
		return "The job on the old server is not cut over, so there is nothing to roll back."
	case !oldConfirmed && !lmNewAgent(st.Version):
		return "Its agent is too old to say whether it is the old server or the moved one. Tick that the old server is the one turned on, then try again."
	}
	return ""
}

// lmRollbackRetry: the old server's job was already rolled back (paused,
// with the cutover it rolled back on record), so Roll back again only tells
// the target servers again, which the first try's note asks for. Rule 358:
// the lab's first try found the target's receiver off, and the repeat was
// refused as "not cut over", so the target never learned of it. A job that
// was resumed meanwhile counts too: its target still holds the copy, so no
// round can finish until it is told (rule 398).
func lmRollbackRetry(st lmState) bool {
	return st.Answering && !st.Moved && !st.OtherMove && (st.JobState == replStatePaused || st.JobState == replStateHeld || lcReplicates(st.JobState)) && !st.CutoverAt.IsZero()
}

// lmTellNow says whether a target that did not answer during a rollback is
// told of it now, and whether to stop trying: only while the old server
// itself still says that the very cutover at was rolled back.
func lmTellNow(st lmState, at time.Time) (tell, stop bool) {
	if !st.Answering || st.Error != "" {
		return false, false
	}
	if lmRollbackRetry(st) && st.CutoverAt.Equal(at) {
		return true, false
	}
	return false, true
}

// lmNewAgent: agents from 3.5.84 report movedFor in hello, so silence means
// the old server.
func lmNewAgent(version string) bool {
	c, err := compareVersions(strings.TrimPrefix(strings.TrimSpace(version), "v"), "3.5.84")
	return err == nil && c >= 0
}

// lmPower is how the console can turn an old server on again during a
// rollback (rule 259): its network adapters' hardware addresses, read
// from this computer's neighbour table while the old server answered
// before its cutover, for Wake-on-LAN.
type lmPower struct {
	MACs []string  `json:"macs,omitempty"`
	IPs  []string  `json:"ips,omitempty"`
	At   time.Time `json:"at"`
}

var lmPowerMu sync.Mutex

func lmPowerPath(consolePath string) string {
	return strings.TrimSuffix(consolePath, filepath.Ext(consolePath)) + "-power.json"
}

func lmLoadPower(consolePath string) map[string]lmPower {
	out := map[string]lmPower{}
	if raw, err := os.ReadFile(lmPowerPath(consolePath)); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// lmSavePower keeps the old server's hardware addresses. Only call it while
// the old server itself answers (never the moved server, which takes over
// its IP address with other hardware).
func lmSavePower(consolePath, agent string, ips, macs []string, now time.Time) {
	if consolePath == "" || agent == "" || len(macs) == 0 {
		return
	}
	sort.Strings(macs)
	lmPowerMu.Lock()
	defer lmPowerMu.Unlock()
	all := lmLoadPower(consolePath)
	if old, ok := all[agent]; ok && strings.Join(old.MACs, ",") == strings.Join(macs, ",") && now.Sub(old.At) < 24*time.Hour {
		return
	}
	all[agent] = lmPower{MACs: macs, IPs: ips, At: now.UTC()}
	if raw, err := json.MarshalIndent(all, "", "  "); err == nil {
		_ = replWriteFileAtomic(lmPowerPath(consolePath), raw)
	}
}

// lmMagicPacket is the Wake-on-LAN frame: six 0xFF bytes and the hardware
// address sixteen times.
func lmMagicPacket(mac string) ([]byte, error) {
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 {
		return nil, fmt.Errorf("%q is not a network adapter address", mac)
	}
	out := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		out = append(out, 0xFF)
	}
	for i := 0; i < 16; i++ {
		out = append(out, hw...)
	}
	return out, nil
}

// lmPickSourceVM finds the old server among the VMs of the hosts and
// platforms open in Discovery, by VM name or the name Windows reports
// inside it. More than one match is refused: starting the wrong VM is worse
// than asking.
func lmPickSourceVM(inventories []*vmInventory, computer string) (*vmMachine, string, error) {
	want := acShort(computer)
	if want == "" {
		return nil, "", nil
	}
	var found []vmMachine
	var servers []string
	for _, inv := range inventories {
		if inv == nil {
			continue
		}
		for _, vm := range inv.VMs {
			if vm.Template {
				continue
			}
			if acShort(vm.Name) == want || (vm.GuestHostName != "" && acShort(vm.GuestHostName) == want) {
				found = append(found, vm)
				servers = append(servers, inv.Server)
			}
		}
	}
	switch len(found) {
	case 0:
		return nil, "", nil
	case 1:
		return &found[0], servers[0], nil
	}
	return nil, "", fmt.Errorf("%d VMs match %s (%s), so none was started; start the right one yourself", len(found), computer, strings.Join(servers, ", "))
}

// lmSourceKind maps a VM's platform to the rollback engine's source kind.
func lmSourceKind(vm *vmMachine) string {
	if vm.Source == "" {
		return "vmware"
	}
	return vm.Source
}

// acTrustFix says what to do about a trust that does not work.
func acTrustFix(text string) string {
	if strings.Contains(strings.ToUpper(text), "NO_LOGON_SERVERS") {
		return " The moved server found no domain controller. Check its network connection and its DNS servers, then check again."
	}
	return " Reset the computer account (Test-ComputerSecureChannel -Repair on the moved server)."
}

// acTrustVerdict reads acTrust's output: the domain line, then nltest's
// answers. The last one counts.
func acTrustVerdict(text string) (string, string) {
	text = strings.ReplaceAll(text, "\r", "")
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return "unknown", "no answer"
	}
	first := strings.TrimSpace(lines[0])
	switch {
	case first == "WORKGROUP":
		return "workgroup", ""
	case strings.HasPrefix(first, "PDC "):
		return "pdc", "It is the PDC emulator of " + strings.TrimSpace(strings.TrimPrefix(first, "PDC ")) + ", which keeps no secure channel to its own domain (nltest answers ERROR_NO_SUCH_DOMAIN on every PDC). The replication rows show whether it works with the other DCs."
	case strings.HasPrefix(first, "UNKNOWN"):
		return "unknown", strings.TrimSpace(strings.TrimPrefix(first, "UNKNOWN"))
	case !strings.HasPrefix(first, "DOMAIN "):
		return "unknown", first
	}
	domain := strings.TrimSpace(strings.TrimPrefix(first, "DOMAIN "))
	var status, dc string
	for _, l := range lines[1:] {
		l = strings.TrimSpace(l)
		low := strings.ToLower(l)
		switch {
		case strings.HasPrefix(low, "trusted dc connection status"):
			status = l
		case strings.HasPrefix(low, "trusted dc name"):
			dc = strings.TrimSpace(l[len("Trusted DC Name"):])
		}
	}
	if status == "" {
		for _, l := range lines[1:] {
			if l = strings.TrimSpace(l); strings.Contains(strings.ToUpper(l), "ERROR_") || strings.Contains(strings.ToLower(l), "failed") {
				if strings.Contains(strings.ToUpper(l), "ACCESS_DENIED") {
					return "unknown", "this sign-in may not query the moved server (" + l + ")"
				}
				return "broken", "The secure channel to " + domain + " does not work: " + l + "."
			}
		}
		return "unknown", "nltest gave no status"
	}
	if strings.Contains(status, "= 0 ") || strings.HasSuffix(status, "NERR_Success") {
		if dc != "" {
			dc = " (domain controller " + dc + ")"
		}
		return "ok", "The secure channel to " + domain + " works" + dc + "."
	}
	return "broken", "The secure channel to " + domain + " does not work: " + status + "."
}

// acAppsReady reports whether the moved server answered and every service
// the cutover stopped is running again.
func acAppsReady(f acFacts, services []string) bool {
	if !f.Answered || f.ServicesErr != "" || f.Identity == "old" || f.Identity == "other" {
		return false
	}
	for _, name := range services {
		if !strings.EqualFold(f.Services[strings.ToLower(name)], "running") {
			return false
		}
	}
	return true
}
