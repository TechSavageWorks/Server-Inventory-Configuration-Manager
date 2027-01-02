//go:build windows

package main

// The console's side of the role-aware cutover (AGENTS.md rule 298): it
// asks the source agent for its server's roles, keeps the reading per job,
// signs in to SQL Server with this computer's Windows sign-in for what only
// SQL Server knows (TempDB, file locations, databases not online), adds the
// services a role needs stopped to the job's stop list, and checks the
// roles at the cutover's start, right before the shutdown and after the
// switch.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	lrStores  sync.Map // path -> *lrStore
	lrReading sync.Map // agent|job -> true while a background read runs
)

func (a *application) lrStore() *lrStore {
	path := filepath.Join(a.update.appDataRoot, "Replication", "role-facts.json")
	s, _ := lrStores.LoadOrStore(path, &lrStore{path: path})
	return s.(*lrStore)
}

type lrReader interface {
	RoleFacts(context.Context) (*lrFacts, error)
}

// lrReadNow reads the agent's roles and, for its SQL Server instances,
// what this computer's Windows sign-in can read; it keeps the result.
func (a *application) lrReadNow(ctx context.Context, client replAgentAPI, agent, job string) (*lrFacts, error) {
	return a.lrReadWith(ctx, client, agent, job, lrSQLRead)
}

func (a *application) lrReadWith(ctx context.Context, client replAgentAPI, agent, job string, sql func(context.Context, *lrFacts)) (*lrFacts, error) {
	reader, ok := client.(lrReader)
	var facts *lrFacts
	err := errors.New("this agent connection cannot read roles")
	if ok {
		facts, err = reader.RoleFacts(ctx)
	}
	if err == nil && facts != nil && len(facts.SQL) > 0 && !a.serviceMode {
		sql(ctx, facts)
	}
	if err == nil && facts != nil && facts.DC != nil {
		dcReadPartners(ctx, facts) // rule 359
	}
	old := !ok || lrUnsupportedErr(err)
	a.lrStore().Update(agent, job, func(e *lrEntry) {
		e.Tried = time.Now().UTC()
		e.Old = old
		if err != nil {
			e.Err = err.Error()
			if old {
				e.Facts = nil
			}
			return
		}
		e.Err, e.Facts = "", facts
	})
	return facts, err
}

// lrKick reads the roles in the background when the reading is missing or
// older than lrFreshFor (a failed read waits two minutes).
func (a *application) lrKick(agent, job string, force bool) {
	e := a.lrStore().Get(agent, job)
	wait := lrFreshFor
	if e.Err != "" {
		wait = 2 * time.Minute
	}
	if !force && !e.Tried.IsZero() && time.Since(e.Tried) < wait {
		return
	}
	key := lrKey(agent, job)
	if _, busy := lrReading.LoadOrStore(key, true); busy {
		return
	}
	go func() {
		defer lrReading.Delete(key)
		console := a.replConsole()
		if console == nil {
			return
		}
		client, err := console.Client(agent)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		_, _ = a.lrReadNow(ctx, client, agent, job)
	}()
}

// lrInputFor is readiness' role input for a job (nil adds no checks).
func (a *application) lrInputFor(agent string, view replJobView) *lrInput {
	a.lrKick(agent, view.Spec.ID, false)
	e := a.lrStore().Get(agent, view.Spec.ID)
	return &lrInput{Facts: e.Facts, Err: e.Err, Unsupported: e.Old, Added: e.Added, SysvolAuthOff: e.SysvolAuthOff}
}

// lrApplyStops adds the services the roles need stopped to the job's stop
// list. withDeclined also adds the ones the operator took off (the
// readiness button); the cutover's own call leaves those off.
func (a *application) lrApplyStops(ctx context.Context, client replAgentAPI, agent, job string, facts *lrFacts, withDeclined bool) ([]string, error) {
	jobs, err := client.Jobs(ctx)
	if err != nil {
		return nil, err
	}
	var spec *replJobSpec
	for i := range jobs.Jobs {
		if jobs.Jobs[i].Spec.ID == job {
			spec = &jobs.Jobs[i].Spec
		}
	}
	if spec == nil {
		return nil, errors.New("the job no longer exists")
	}
	e := a.lrStore().Get(agent, job)
	missing, declined := lrStopPlan(lrStopsFor(facts), spec.StopServices, e.Added)
	if withDeclined {
		missing = append(missing, declined...)
	}
	// Rule 358: a DC's directory keeps running for the final shadow copy;
	// a job saved by an older console may still list it.
	keep := lrDropDirectoryStop(facts, spec.StopServices)
	if len(missing) == 0 && len(keep) == len(spec.StopServices) {
		return nil, nil
	}
	next := *spec
	next.StopServices = lrMergeStops(keep, missing)
	if _, err := client.SaveJob(ctx, next); err != nil {
		return nil, err
	}
	a.lrStore().Update(agent, job, func(e *lrEntry) {
		e.Added = lrMergeStops(e.Added, missing)
	})
	return missing, nil
}

// lrGateBefore is the cutover's own role check: at its start (before any
// service stops; it then adds the role stops and keeps the reading for the
// comparison after the switch) and right before the old server is shut
// down. A fresh reading is taken; when it fails the last one is used. No
// reading at all (an older agent) lets the cutover go on: readiness has
// already said so.
func (a *application) lrGateBefore(client replAgentAPI, agent, job string, plan *vsPlan, beforeShutdown bool, progress func(string)) error {
	if progress != nil {
		progress("Checking the old server's roles.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	facts, err := a.lrReadNow(ctx, client, agent, job)
	e := a.lrStore().Get(agent, job)
	if err != nil {
		facts = e.Facts
		if facts == nil || beforeShutdown {
			// Nothing to judge by, or the services' states are unknown
			// now: readiness already showed the roles; go on as before.
			a.replLog("Role check for " + job + " could not read the old server: " + err.Error())
			return nil
		}
	}
	var spec replJobSpec
	if jobs, jerr := client.Jobs(ctx); jerr == nil {
		for _, j := range jobs.Jobs {
			if j.Spec.ID == job {
				spec = j.Spec
			}
		}
	}
	phase := ""
	if beforeShutdown {
		phase = "shutdown"
	}
	checks := lrReadiness(lrInput{Facts: facts, Spec: spec, Plan: plan, Added: e.Added, Phase: phase, Now: time.Now().UTC(), SysvolAuthOff: e.SysvolAuthOff})
	if gerr := lrGateError(checks, beforeShutdown); gerr != nil {
		a.replLog("Cutover of " + job + " stopped by a role check: " + gerr.Error())
		return gerr
	}
	if beforeShutdown {
		return nil
	}
	a.lrStore().Update(agent, job, func(e *lrEntry) { e.Before = lrWithoutLeft(facts, lrLeftOut(plan, spec)) })
	added, aerr := a.lrApplyStops(ctx, client, agent, job, facts, false)
	if aerr != nil {
		return errors.New("Nothing was stopped or changed, because the services the server's roles need stopped could not be added to the job: " + aerr.Error() + ". Check that the source agent answers, then choose Cut over again.")
	}
	if len(added) > 0 {
		a.replLog("Cutover of " + job + ": added " + strings.Join(added, ", ") + " to the stop list for its server roles.")
		if progress != nil {
			progress("Added " + strings.Join(added, ", ") + " to the services that stop before the final copy.")
		}
	}
	return nil
}

// lrAfterChecks proves the roles work on the moved server. Only when the
// moved server answered (acIdentity "moved"): checks against the old
// server would prove nothing.
func (a *application) lrAfterChecks(ctx context.Context, console *replConsole, agent, job, target string, f acFacts) []acCheck {
	if f.Identity != "moved" || !f.Answered {
		return nil
	}
	client, err := console.Client(agent)
	if err != nil {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	after, err := a.lrReadNow(rctx, client, agent, job)
	cancel()
	e := a.lrStore().Get(agent, job)
	before := e.Before
	if err != nil {
		if lrUnsupportedErr(err) || before == nil {
			return nil
		}
		return []acCheck{{ID: "role:read", Area: "roles", Name: "Server roles", Result: "warn", Evidence: "The moved server's roles could not be read: " + err.Error()}}
	}
	ports := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	try := func(port string, fn func() bool) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok := fn()
			mu.Lock()
			ports[port] = ok
			mu.Unlock()
		}()
	}
	seen := map[string]bool{}
	for _, b := range after.IIS {
		if b.Port == "" || seen[b.Port] {
			continue
		}
		seen[b.Port] = true
		port := b.Port
		try(port, func() bool {
			c, err := net.DialTimeout("tcp", net.JoinHostPort(target, port), 5*time.Second)
			if c != nil {
				c.Close()
			}
			return err == nil
		})
	}
	if names := lrDNSNames(after); len(names) > 0 && after.service("DNS") != nil {
		try("53", func() bool { return lrAsksDNS(ctx, target, names) })
	}
	wg.Wait()
	return lrAfter(before, after, ports)
}

// lrAsksDNS asks the moved server's DNS for each zone, as a client would.
func lrAsksDNS(ctx context.Context, server string, names []string) bool {
	r := &net.Resolver{PreferGo: true, Dial: func(c context.Context, network, _ string) (net.Conn, error) {
		d := net.Dialer{Timeout: 5 * time.Second}
		return d.DialContext(c, network, net.JoinHostPort(server, "53"))
	}}
	for _, n := range names {
		qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_, err := r.LookupNS(qctx, n)
		cancel()
		if err != nil {
			var dnsErr *net.DNSError
			if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
				continue // the server answered: the name has no NS record
			}
			return false
		}
	}
	return true
}

// lrSQLRead signs in to each running instance with this computer's
// Windows sign-in and reads TempDB's files, every database file's path and
// the databases that are not online. Read only (SELECT); a refused sign-in
// is kept as the reason.
func lrSQLRead(ctx context.Context, f *lrFacts) {
	lrSQLReadWith(ctx, f, acPS)
}

func lrSQLReadWith(ctx context.Context, f *lrFacts, run func(context.Context, string, time.Duration) (string, error)) {
	var quoted []string
	idx := map[string]int{}
	for i, q := range f.SQL {
		if !f.service(q.Service).running() {
			continue
		}
		name := f.Computer
		if !strings.EqualFold(q.Name, "MSSQLSERVER") {
			name += `\` + q.Name
		}
		idx[strings.ToLower(name)] = i
		quoted = append(quoted, vmPSQuote(name))
	}
	if len(quoted) == 0 {
		return
	}
	script := `$ErrorActionPreference = 'Stop'
$out = @()
foreach ($i in @(` + strings.Join(quoted, ",") + `)) {
  $r = @{ instance = $i; tempdb = @(); files = @(); notOnline = @(); databases = 0; error = '' }
  try {
    $c = New-Object System.Data.SqlClient.SqlConnection ("Server=$i;Integrated Security=SSPI;Connect Timeout=15;Application Name=Migration Manager role check")
    $c.Open()
    $q = $c.CreateCommand()
    $q.CommandText = "SELECT name, state_desc FROM sys.databases"
    $d = $q.ExecuteReader(); while ($d.Read()) { $r.databases++; if ($d.GetString(1) -ne 'ONLINE') { $r.notOnline += ($d.GetString(0) + ' (' + $d.GetString(1) + ')') } }; $d.Close()
    $q.CommandText = "SELECT physical_name FROM tempdb.sys.database_files"
    $d = $q.ExecuteReader(); while ($d.Read()) { $r.tempdb += $d.GetString(0) }; $d.Close()
    try { $q.CommandText = "SELECT DISTINCT physical_name FROM sys.master_files"; $d = $q.ExecuteReader(); while ($d.Read()) { $r.files += $d.GetString(0) }; $d.Close() } catch { }
    $c.Close()
  } catch { $r.error = [string]$_.Exception.Message }
  $out += New-Object psobject -Property $r
}
ConvertTo-Json -InputObject @($out) -Compress -Depth 4`
	text, err := run(ctx, script, time.Duration(30*len(quoted)+15)*time.Second)
	start := strings.IndexByte(text, '[')
	var rows []struct {
		Instance  string   `json:"instance"`
		TempDB    []string `json:"tempdb"`
		Files     []string `json:"files"`
		NotOnline []string `json:"notOnline"`
		Databases int      `json:"databases"`
		Error     string   `json:"error"`
	}
	if start < 0 || json.Unmarshal([]byte(strings.TrimSpace(text[start:])), &rows) != nil {
		why := "no answer"
		if err != nil {
			why = acShortErr(err)
		}
		for i := range f.SQL {
			f.SQL[i].ReadErr = why
		}
		return
	}
	for _, r := range rows {
		i, ok := idx[strings.ToLower(r.Instance)]
		if !ok {
			continue
		}
		q := &f.SQL[i]
		q.TempDB, q.Files, q.NotOnline, q.Databases = r.TempDB, r.Files, r.NotOnline, r.Databases
		q.ReadErr = strings.TrimSpace(strings.SplitN(r.Error, "\n", 2)[0])
	}
}

// acTarget is the name (or address) the after-cutover checks reach the
// moved server by, as acGather chose it.
func acTarget(f acFacts) string {
	if f.LookedUp != "" && f.ResolveErr == "" {
		return f.LookedUp
	}
	if f.Expected != "" && f.ResolveErr == "" {
		return f.Expected
	}
	host := f.Address
	if h, _, err := net.SplitHostPort(f.Address); err == nil {
		host = h
	}
	return strings.Trim(host, "[]")
}
