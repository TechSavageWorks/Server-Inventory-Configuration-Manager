//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// A new version that fails to open is put back within this time, so the
	// service is only brought to a version that stays.
	receiverServiceUpdateDelay = 30 * time.Second
	// Short, so the gap between two rounds of a continuous job is found.
	receiverServiceUpdateRetry = 5 * time.Second
)

// receiverServiceUpdate is held while the service is stopped for its new
// program. The application waits for it as it closes, so it never leaves the
// service stopped.
var receiverServiceUpdate sync.Mutex

// keepReceiverServiceCurrent brings the Target Service on this computer to
// this application's version when the service stays in charge of receiving.
// Its startup and application checks are only accepted from a service of the
// same version (bootServiceReady), so an older one ends them. It waits for a
// running round, drive copy, cutover or move to end; the next round goes to
// the new version.
func (a *application) keepReceiverServiceCurrent() {
	if !isAdministrator() || testBuild() {
		return
	}
	self, err := os.Executable()
	if err != nil || vmSameFileContent(self, vmReceiverServiceBinary()) {
		return
	}
	said := false
	for wait := receiverServiceUpdateDelay; ; wait = receiverServiceUpdateRetry {
		time.Sleep(wait)
		a.mu.Lock()
		closing := a.closing
		a.mu.Unlock()
		if closing {
			return
		}
		client, ok := a.localTargetServiceClient()
		if !ok {
			return // stopped, or the window receives: the hand-over updates it
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		info, err := client.Info(ctx)
		cancel()
		if err != nil {
			continue
		}
		if a.receiverServiceBusy(info) {
			if !said {
				said = true
				a.vmwareLog("The Target Service on this computer updates to %s as soon as the copy running now ends.", appVersion)
			}
			continue
		}
		a.updateReceiverService(self)
		// The restart dropped what the service held in memory only.
		for i := 0; i < 12; i++ {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			info, err = client.Info(ctx)
			cancel()
			if err == nil {
				a.syncLocalServiceLinksAndCreds(client, info.VolSyncPlan)
				return
			}
			time.Sleep(receiverServiceUpdateRetry)
		}
		return
	}
}

// receiverServiceBusy reports whether the service is receiving or has a
// cutover or move under way. A service of an earlier version does not say
// what it receives, so the paired agents are asked for their rounds.
func (a *application) receiverServiceBusy(info replTargetInfo) bool {
	if vmServiceUpdateWaits(info) {
		return true
	}
	console := a.replConsole()
	if console == nil {
		return false
	}
	thumbprint := ""
	if id, err := vmLoadReceiverIdentity(filepath.Join(vmReceiverServiceDataDir(), "identity.json"), replUnseal); err == nil {
		thumbprint = id.Thumbprint
	}
	for _, record := range console.Records() {
		client, err := console.Client(record.ID)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		jobs, err := client.Jobs(ctx)
		cancel()
		views := jobs.Jobs
		if err != nil {
			// What an agent that does not answer said last still counts
			// while this console thinks it can be reached.
			if reachable, _ := console.Live(record.ID); !reachable {
				continue
			}
			views = console.CachedJobs(record.ID)
		}
		for _, job := range views {
			if replJobSendsTo(job, thumbprint) {
				return true
			}
		}
	}
	return false
}

// updateReceiverService gives the running service the program at self and
// restarts it. A new program that does not start is replaced by the old one.
func (a *application) updateReceiverService(self string) {
	receiverServiceUpdate.Lock()
	defer receiverServiceUpdate.Unlock()
	binary := vmReceiverServiceBinary()
	previous := binary + ".previous"
	if err := replCopyFile(binary, previous); err != nil {
		a.vmwareLog("The Target Service keeps its older program: %v", err)
		return
	}
	defer os.Remove(previous)
	defer vmReceiverServiceStatusReset()
	if err := vmControlReceiverService(false); err != nil {
		// Windows may still finish the stop, so ask for a start as well.
		_ = vmControlReceiverService(true)
		a.vmwareLog("The Target Service keeps its older program because it did not stop: %v", err)
		return
	}
	copyErr := replCopyFile(self, binary)
	startErr := vmControlReceiverService(true)
	switch {
	case copyErr != nil:
		a.vmwareLog("The Target Service keeps its older program: %v", copyErr)
	case startErr == nil:
		a.vmwareLog("Updated the Target Service on this computer to %s. Copies carry on from where they were.", appVersion)
		return
	default:
		a.vmwareLog("The Target Service did not start with %s, so its older program was put back: %v", appVersion, startErr)
		_ = vmControlReceiverService(false)
		if err := replCopyFile(previous, binary); err != nil {
			a.vmwareLog("The older Target Service program could not be put back: %v", err)
		}
		startErr = vmControlReceiverService(true)
	}
	if startErr != nil {
		a.vmwareLog("The Target Service could not start again. Start receiving in Replicate servers: %v", startErr)
	}
}
