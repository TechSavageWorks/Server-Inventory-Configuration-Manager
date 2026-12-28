package main

import "time"

// vmServiceKeepsReceiving reports whether a console opening as administrator
// must leave the local Target Service running instead of taking its
// receiver port (rule 316). A service with a drive copy, live cutover,
// boot-here move or saved drive-copy plan already stayed; one that holds an
// agent pairing for background startup and application checks stays too,
// because stopping it ends those checks and every isolation review then
// holds with "check the matching local Target Service".
func vmServiceKeepsReceiving(info replTargetInfo) bool {
	return info.VolSyncRunning || info.LiveCutRunning || info.BootHereRunning || info.VolSyncPlan != nil || info.StartupChecks
}

// serviceHoldsStartupChecks reports whether this Target Service publishes a
// pairing for background startup checks: the same pairs ready.json lists.
func serviceHoldsStartupChecks(c *replConsole) bool {
	return c != nil && len(c.bootPairs()) > 0
}

// vmServiceUpdateWaits reports work on the Target Service that a restart for
// a new version must not interrupt. A service that says what it receives
// also waits for the disks being received.
func vmServiceUpdateWaits(info replTargetInfo) bool {
	return info.VolSyncRunning || info.LiveCutRunning || info.BootHereRunning || info.Receiving > 0
}

// replJobSendsTo reports whether a round or cutover of this job runs now and
// one of its receivers has this certificate.
func replJobSendsTo(job replJobView, thumbprint string) bool {
	if job.Status.State != replStateSyncing && job.Status.State != replStateCutover {
		return false
	}
	thumbprint = vmNormalizeThumbprint(thumbprint)
	if thumbprint == "" {
		return true
	}
	if vmNormalizeThumbprint(job.Spec.Receiver.Thumbprint) == thumbprint {
		return true
	}
	for _, also := range job.Spec.Also {
		if vmNormalizeThumbprint(also.Receiver.Thumbprint) == thumbprint {
			return true
		}
	}
	return false
}

// receiverServiceLate is how long after the start of Windows a Target
// Service that starts by itself may still be on its way. Windows starts it
// after the other services; plain Server 2012 took over 4 minutes.
const receiverServiceLate = 10 * time.Minute

const (
	receiverServiceGo    = "go"    // nothing to wait for
	receiverServiceStart = "start" // start it now
	receiverServiceWait  = "wait"  // Windows starts it soon
)

// receiverServiceFirst says what an application that opens does before it
// receives itself (rule 508). A service that starts with Windows but does
// not run yet comes first: with the port taken it could never start.
func receiverServiceFirst(installed, running, automatic, admin bool, uptime time.Duration) string {
	switch {
	case !installed || running || !automatic:
		return receiverServiceGo
	case admin:
		return receiverServiceStart
	case uptime < receiverServiceLate:
		return receiverServiceWait
	}
	return receiverServiceGo
}
