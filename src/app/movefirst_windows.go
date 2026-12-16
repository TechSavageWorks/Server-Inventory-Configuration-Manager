//go:build windows

package main

import _ "embed"

//go:embed Complete-Move.ps1
var mfScript []byte

// mfFilesFor is Prepare's "moveFirst" input for job: the services the
// cutover stops are started again at the first start if a missing drive
// stopped them.
func (a *application) mfFilesFor(job string) map[string]string {
	var services []string
	if console := a.replConsole(); console != nil {
		if agent, ok := console.AgentOfJob(job); ok {
			for _, j := range console.CachedJobs(agent) {
				if j.Spec.ID == job {
					services = append(services, j.Spec.StopServices...)
				}
			}
		}
	}
	return mfFiles(mfScript, job, services)
}
