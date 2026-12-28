//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The local service is paired independently. Only hashes of usable links
// are advertised to the administrator, never keys or service credentials.
type bootServiceStatus struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	Pairs   []string  `json:"pairs"`
}

func (a *application) bootWatchDir() string {
	if a.reverse.watchDir != "" {
		return a.reverse.watchDir
	}
	return filepath.Join(vmReceiverServiceDataDir(), "Replication", "StartupChecks")
}

func bootSupports(h replAgentHello) bool {
	for _, capability := range h.Capabilities {
		if capability == "background-startup" {
			return true
		}
	}
	return false
}

func (a *application) bootServiceReady(pair replAgentRecord) error {
	if a.reverse.watchDir == "" {
		if _, running := vmReceiverServiceStatus(); !running {
			return errBootService
		}
	}
	data, err := os.ReadFile(filepath.Join(a.bootWatchDir(), "ready.json"))
	var status bootServiceStatus
	if err != nil || json.Unmarshal(data, &status) != nil || status.Version != appVersion || time.Since(status.At) < 0 || time.Since(status.At) > 45*time.Second {
		return errBootService
	}
	for _, id := range status.Pairs {
		if id == bootPairID(pair) {
			return nil
		}
	}
	return errBootService
}

func (s *rmWindowsService) publishBootStatus(dir string, c *replConsole) error {
	status := bootServiceStatus{Version: appVersion, At: time.Now().UTC()}
	for _, p := range c.bootPairs() {
		status.Pairs = append(status.Pairs, bootPairID(p))
	}
	return recoverySave(filepath.Join(dir, "ready.json"), status)
}

// A paired startup service can own a boot grant or an application check
// even when the receiver has no drive-copy plan. Keep it independent of
// window lifetime. A live heartbeat alone never authorizes any operation.
func (a *application) pairedStartupService(c *replConsole) bool {
	if c == nil {
		return false
	}
	for _, pair := range c.bootPairs() {
		if a.bootServiceReady(pair) == nil {
			return true
		}
	}
	return false
}

// Do not let a slow Hyper-V inventory delay reading the last receipt on
// another source. A single worker owns each grant until this pass finishes.
// This loop never calls cutover, restart, or an access change.
func (s *rmWindowsService) bootWatchLoop(dir string) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	var active sync.Map
	workers := make(chan struct{}, 8)
	finished := map[string]bool{}
	var published time.Time
	for s.ctx.Err() == nil {
		c := s.app.replConsole()
		if time.Since(published) > 15*time.Second {
			if err := s.publishBootStatus(dir, c); err == nil {
				published = time.Now()
			}
		}
		paths, _ := filepath.Glob(filepath.Join(dir, "*.watch"))
		for _, path := range paths {
			if len(workers) == cap(workers) || s.ctx.Err() != nil {
				break
			}
			if _, ok := active.Load(path); ok || finished[path] {
				continue
			}
			w, err := openBootWatch(path)
			if err != nil {
				continue
			}
			if w.Startup.State == bootConfirmed || w.Startup.State == bootAttention {
				finished[path] = true
				continue
			}
			workers <- struct{}{}
			active.Store(path, true)
			wg.Add(1)
			go func(path string, w bootWatch) {
				defer wg.Done()
				defer func() { <-workers }()
				defer active.Delete(path)
				ctx, cancel := context.WithTimeout(s.ctx, 80*time.Second)
				defer cancel()
				if err := s.checkBootWatch(ctx, c, path, w); err != nil && s.ctx.Err() == nil {
					s.app.serviceLog("Startup checks could not save or verify progress. Keep clients blocked.")
				}
			}(path, w)
		}
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// The approval is checked against the service's pairing, never an endpoint
// or a credential supplied by the handoff file.
func (s *rmWindowsService) checkBootWatch(ctx context.Context, c *replConsole, path string, w bootWatch) error {
	if !s.app.serviceMode || !w.validPlan() || path != bootWatchPath(s.app.bootWatchDir(), w.Startup.Grant) {
		return errBootWatch
	}
	if w.Startup.State != bootWaiting && w.Startup.State != bootChallenge && w.Startup.State != bootVerifying {
		return nil
	}
	if w.checkClaim(path) != nil {
		return w.message(path, bootAttention, errBootWatch.Error())
	}
	g := w.Startup.Grant
	if !g.fresh(time.Now()) && w.Startup.Permit == "" {
		return w.message(path, bootAttention, bootHelp)
	}
	if c == nil {
		return w.message(path, w.Startup.State, errBootService.Error())
	}
	pair, ok := c.bootPairs()[w.Plan.Agent]
	if !ok || bootPairID(pair) != w.Pair || nativeHash(vmNormalizeThumbprint(pair.Thumbprint)) != g.Source {
		return w.message(path, w.Startup.State, errBootService.Error())
	}
	// A scoped view lets the shared boot checks use only this saved receipt.
	// Never feed this service's general polling cache into an approval.
	scoped := &replConsole{agents: []*replAgentRecord{&pair}, newClient: c.newClient}
	if w.Receipt == nil {
		probe, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		client, err := scoped.Client(pair.ID)
		if err != nil {
			return w.message(path, bootWaiting, errBootService.Error())
		}
		h, err := client.Hello(probe)
		if err != nil {
			return w.message(path, bootWaiting, "The paired source has not confirmed the final copy. Keep clients blocked.")
		}
		if !rvAgentMatches(h, w.Plan.Server) || !bootSupports(h) {
			return w.message(path, bootAttention, errAccessPeer.Error())
		}
		jobs, err := client.Jobs(probe)
		if err != nil {
			return w.message(path, bootWaiting, "Waiting for the paired source to report the verified final copy. Keep clients blocked.")
		}
		err = w.observe(h.Computer, jobs.Jobs, time.Now())
		if err == errBootPending {
			return w.message(path, bootWaiting, "Target Service is checking the final copy. Both servers must remain isolated.")
		}
		if err != nil {
			return w.message(path, bootAttention, err.Error())
		}
		if err = recoverySave(path, w.file()); err != nil {
			return err
		}
	}
	if !w.validReceipt(time.Now()) {
		return w.message(path, bootAttention, errBootReceipt.Error())
	}
	scoped.seen = map[string]*replSeenJob{pair.ID + "|" + w.job(): w.Receipt}
	r := rvClone(w.Plan)
	r.Access.Startup = rvCopyReceipt(&w.Startup)
	if g.Original {
		err := w.readReview(path, time.Now())
		if err == errBootPending {
			return w.message(path, bootWaiting, "Final return copy verified. Review the report and approve the original server’s restart in the console.")
		}
		if err != nil {
			// The console may still be syncing the exclusive decision file.
			// Re-read it on a later pass without issuing any command.
			return w.message(path, w.Startup.State, errBootIntent.Error())
		}
		r.Return.Step, r.Return.Reverse = rvStarting, w.Receipt.Boundary
		r.Return.Final = &rvReviewResult{At: w.Review.At}
	}
	save := func(record rvRecord) error { return w.saveStartup(path, record) }
	err := s.app.checkBoot(ctx, save, scoped, &r)
	switch {
	case err == nil, errors.Is(err, errBootPending):
		return nil
	case err == errAccessPower:
		return w.message(path, w.Startup.State, "Final copy verified. Confirm that the previous owner is off and the approved destination is running. Keep clients blocked.")
	case err == errBootExchange || err == errAccessPeer || err == errAccessDrift:
		return w.message(path, w.Startup.State, err.Error())
	}
	return err
}
