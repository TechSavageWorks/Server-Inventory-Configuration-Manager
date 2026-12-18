//go:build windows

package main

import (
	_ "embed"
	"net"
	"strings"
)

//go:embed Complete-Move.ps1
var mfScript []byte

// mfFilesFor is Prepare's "moveFirst" input for job: the services the
// cutover stops (started again at the first start if they failed) and the
// old server's name and addresses, which the moved server compares with
// its own.
func (a *application) mfFilesFor(job string) map[string]string {
	var services, ips []string
	name := ""
	if console := a.replConsole(); console != nil {
		if agent, ok := console.AgentOfJob(job); ok {
			for _, j := range console.CachedJobs(agent) {
				if j.Spec.ID == job {
					services = append(services, j.Spec.StopServices...)
				}
			}
			if rec, ok := console.Record(agent); ok {
				name = rec.Name
				host := rec.Address
				if h, _, err := net.SplitHostPort(rec.Address); err == nil {
					host = h
				}
				if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.To4() != nil {
					ips = append(ips, ip.To4().String())
				}
			}
		}
	}
	return mfFiles(mfScript, job, services, name, ips)
}
