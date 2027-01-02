package main

import (
	"context"
	"strings"
)

// Rule 739: until the last round has begun, a server being moved still takes
// what clients send it. Its shares were made read-only only when the job also
// stopped a service, and its websites kept answering to the end, so an order
// or an upload could be accepted and never reach the new server.

// replTaker says whether a service takes data from clients over the network
// by itself: a web, FTP or SMTP server. Databases stay the person's choice.
func replTaker(name string) bool {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".service")
	switch n {
	case "w3svc", "ftpsvc", "msftpsvc", "smtpsvc", "nginx", "httpd", "caddy":
		return true
	}
	return strings.HasPrefix(n, "apache2") || strings.HasPrefix(n, "tomcat")
}

// holdsClients says whether a cutover closes the server to clients before its
// last round also when the job names no service. A reviewed startup and a move
// back have their own checked list.
func (a *replAgent) holdsClients(job *replJob, spec replJobSpec) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return job.boot == nil && job.recovery != nil && !job.status.Rehearsing && !spec.ReviewOnInterrupt && spec.ReturnID == ""
}

// holdsSource says whether an interrupted cutover left something to give back
// on the source. Caller holds a.mu.
func (j *replJob) holdsSource() bool {
	return len(j.status.ShareLocks) > 0 || j.recovery != nil && len(j.recovery.Names) > 0
}

// replTakers are the services stopTakers stops, with what depends on them.
// One that cannot be stopped is left running and named in refused.
func replTakers(rows []replServiceInfo, linux bool) (plan, refused []string) {
	have := map[string]bool{}
	for _, r := range rows {
		if r.State != "Running" || !replTaker(r.Name) {
			continue
		}
		list, err := replServicePlan(rows, []string{r.Name}, linux)
		if err != nil {
			refused = append(refused, vmNonEmpty(r.Display, r.Name)+" ("+err.Error()+")")
			continue
		}
		for _, n := range list {
			if !have[n] {
				have[n] = true
				plan = append(plan, n)
			}
		}
	}
	return plan, refused
}

// stopTakers stops the web, FTP and mail servers that still run when the
// source goes off after this cutover. One that doesn't stop is told and never
// ends the cutover: nobody chose it.
func (a *replAgent) stopTakers(ctx context.Context, job *replJob, log func(string)) error {
	a.mu.Lock()
	goesOff := job.spec.ShutdownAfterCutover || job.liveAttempt != ""
	a.mu.Unlock()
	source, ok := a.platform.(replServiceSource)
	if !ok || !goesOff {
		return nil
	}
	rows, err := source.CutoverServices()
	if err != nil {
		log("The running services could not be read, so websites on this server stay open until it goes off: " + err.Error())
		return nil
	}
	plan, refused := replTakers(rows, a.platform.Name() == "Linux")
	for _, text := range refused {
		log("Not stopped before the last copy: " + text + ". What clients send it from now on can be missing on the new server.")
	}
	if len(plan) == 0 {
		return nil
	}
	display := map[string]string{}
	for _, r := range rows {
		display[strings.ToLower(r.Name)] = r.Display
	}
	a.mu.Lock()
	job.status.ServiceStop = replSvcProgressAdd(job.status.ServiceStop, plan, display, a.now().UTC())
	a.mu.Unlock()
	log("Stopping " + strings.Join(plan, ", ") + " too, so that nothing clients send is lost before the server goes off. Cancel and rollback start them again.")
	for _, name := range plan {
		if err := a.stopRecorded(ctx, job, name, log); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log(name + " did not stop: " + err.Error() + ". What clients send it from now on can be missing on the new server.")
			a.noteSvcStop(job, name, "skipped")
		}
	}
	return nil
}
