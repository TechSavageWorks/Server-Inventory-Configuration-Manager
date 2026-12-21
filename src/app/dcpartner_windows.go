//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// Rule 359: the console reads, and on request starts, the other DCs'
// SYSVOL replication service through each DC's service manager with this
// console's own Windows sign-in. Nothing runs on the DCs; no PowerShell.

const dcPartnerWait = 45 * time.Second

// dcReadPartners fills f.DC.Partners for every other DC DNS lists.
func dcReadPartners(ctx context.Context, f *lrFacts) {
	if f == nil || f.DC == nil || !f.DC.DCsRead {
		return
	}
	others := lrOtherDCs(f)
	if len(others) == 0 {
		return
	}
	name := dcPartnerService(f.DC)
	out := make([]dcPartner, len(others))
	var wg sync.WaitGroup
	for i, host := range others {
		wg.Add(1)
		go func(i int, host string) {
			defer wg.Done()
			p := dcPartner{Name: host, Service: name}
			state, start, err := dcCallWithin(ctx, func() (string, string, error) { return dcQueryService(host, name) })
			if err != nil {
				p.Err = dcServiceErr(err)
			} else {
				p.State, p.Start = state, start
			}
			out[i] = p
		}(i, host)
	}
	wg.Wait()
	f.DC.Partners, f.DC.PartnersRead = out, true
}

// dcStartPartners starts the service on every partner the reading says is
// stopped (and not disabled). It returns what it started and what failed.
func dcStartPartners(ctx context.Context, f *lrFacts) (started, failed []string) {
	if f == nil || f.DC == nil {
		return nil, nil
	}
	_, _, startable := dcPartnerVerdict(f.DC)
	name := dcPartnerService(f.DC)
	for _, host := range startable {
		host := host
		_, _, err := dcCallWithin(ctx, func() (string, string, error) { return "", "", dcStartService(host, name) })
		if err != nil {
			failed = append(failed, host+" ("+dcServiceErr(err)+")")
			continue
		}
		started = append(started, host)
	}
	return started, failed
}

// dcCallWithin runs a service manager call with a time limit: a DC that
// does not answer RPC would otherwise hold the readiness read.
func dcCallWithin(ctx context.Context, fn func() (string, string, error)) (string, string, error) {
	type result struct {
		a, b string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		a, b, err := fn()
		ch <- result{a, b, err}
	}()
	tctx, cancel := context.WithTimeout(ctx, dcPartnerWait+15*time.Second)
	defer cancel()
	select {
	case r := <-ch:
		return r.a, r.b, r.err
	case <-tctx.Done():
		return "", "", errors.New("it did not answer in time")
	}
}

func dcServiceErr(err error) string {
	switch {
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return "access denied for this console's Windows sign-in"
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		return "the service is not installed there"
	case errors.Is(err, windows.RPC_S_SERVER_UNAVAILABLE):
		return "its service manager did not answer (RPC server unavailable)"
	}
	return strings.TrimSuffix(err.Error(), ".")
}

func dcOpenService(host, name string, access uint32) (windows.Handle, windows.Handle, error) {
	h, err := windows.OpenSCManager(windows.StringToUTF16Ptr(`\\`+strings.TrimSuffix(host, ".")), nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, 0, err
	}
	s, err := windows.OpenService(h, windows.StringToUTF16Ptr(name), access)
	if err != nil {
		windows.CloseServiceHandle(h)
		return 0, 0, err
	}
	return h, s, nil
}

// dcQueryService reads a service's state and start type on another
// computer with the least access that reads them.
func dcQueryService(host, name string) (string, string, error) {
	h, s, err := dcOpenService(host, name, windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return "", "", err
	}
	defer windows.CloseServiceHandle(h)
	defer windows.CloseServiceHandle(s)
	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(s, &st); err != nil {
		return "", "", err
	}
	start := ""
	if cfg, err := (&mgr.Service{Name: name, Handle: s}).Config(); err == nil {
		start = map[uint32]string{mgr.StartAutomatic: "auto", mgr.StartManual: "manual", mgr.StartDisabled: "disabled"}[cfg.StartType]
	}
	return dcStateText(st.CurrentState), start, nil
}

func dcStateText(state uint32) string {
	return map[uint32]string{
		windows.SERVICE_RUNNING:          "running",
		windows.SERVICE_STOPPED:          "stopped",
		windows.SERVICE_START_PENDING:    "starting",
		windows.SERVICE_STOP_PENDING:     "stopping",
		windows.SERVICE_PAUSED:           "paused",
		windows.SERVICE_PAUSE_PENDING:    "pausing",
		windows.SERVICE_CONTINUE_PENDING: "resuming",
	}[state]
}

// dcStartService starts a service on another computer and waits until it
// runs.
func dcStartService(host, name string) error {
	h, s, err := dcOpenService(host, name, windows.SERVICE_START|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(h)
	defer windows.CloseServiceHandle(s)
	if err := windows.StartService(s, 0, nil); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	end := time.Now().Add(dcPartnerWait)
	for {
		var st windows.SERVICE_STATUS
		if err := windows.QueryServiceStatus(s, &st); err != nil {
			return err
		}
		if st.CurrentState == windows.SERVICE_RUNNING {
			return nil
		}
		if time.Now().After(end) {
			if st.CurrentState == windows.SERVICE_START_PENDING {
				return nil // accepted and still starting; the next read shows it
			}
			return errors.New("it was started but is " + orText(dcStateText(st.CurrentState), "not running") + " after 45 seconds")
		}
		time.Sleep(time.Second)
	}
}
