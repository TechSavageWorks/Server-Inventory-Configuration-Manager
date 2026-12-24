//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Windows side of rule 305 (livecut_offwait.go): the shutdown step's wait,
// what the old server's agent says while it still answers, the ways this
// console can turn it off, and the answers Keep waiting, Force power off and
// I turned it off myself.

// offWait runs one window of the shutdown's wait. beside: this server
// restarts by itself, so the checks after the first quiet one may run beside
// the preparation, which changes nothing on the network. The restart waits
// for them (rules 403 and 439). Without a restart step a person restarts, so
// every check comes first.
func (o *lcWindowsOps) offWait(probe func() string, beside bool) (string, error) {
	o.offMore = nil
	var early func(time.Time)
	if beside && o.plan != nil && o.plan.Restart {
		early = func(first time.Time) { o.offMore = lcOffRest(probe, first, lcOffEvery, time.Sleep, time.Now) }
	}
	var (
		saidAt time.Time
		said   string
	)
	agent := func(answering string) string {
		if !strings.Contains(answering, "the agent on ") {
			return ""
		}
		if !saidAt.IsZero() && time.Since(saidAt) < 30*time.Second {
			return said
		}
		saidAt = time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		j, err := o.status(ctx)
		cancel()
		switch {
		case err != nil:
			said = ""
		case strings.HasPrefix(j.Status.Message, "Shutdown requested"):
			said = "shutting down (its shutdown was requested)"
		default:
			said = "still running; it has not started shutting down"
		}
		return said
	}
	return o.a.livecut.offWait(lcOffWatch{Probe: probe, Agent: agent, Progress: o.progress, Stage: o.stageFn, Name: "wait-off", Early: early, Sleep: time.Sleep, Now: time.Now}, o.offPower)
}

// offPower reads what this console knows to turn the old server off.
func (o *lcWindowsOps) offPower() lcOffPower {
	var p lcOffPower
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	j, err := o.status(ctx)
	cancel()
	if err == nil {
		p.Services = append([]string(nil), j.Spec.StopServices...)
		p.Quiet = len(p.Services) > 0
	} else {
		// The agent no longer answers; the cutover's first step stopped
		// the job's services before the final copy.
		p.Quiet = true
	}
	computer := ""
	if o.plan != nil {
		computer = o.plan.Source
	}
	p.Ways, p.CanTypeBMC, p.Note = o.a.lcPowerWays(o.agent, computer)
	return p
}

// lcPowerWays lists the ways this console can turn the old server off.
func (a *application) lcPowerWays(agent, computer string) ([]lcPowerWay, bool, string) {
	a.mu.Lock()
	inventories := a.vmware.inventories()
	a.mu.Unlock()
	rec := lcLoadBMC(lcBMCPath(a.update.appDataRoot))[agent]
	held := false
	if rec.Address != "" {
		_, _, held = a.lcBMCAccount(rec.Address)
	}
	return lcPowerWaysOf(inventories, computer, rec, held)
}

// lcBMCAccount is the controller account held for address: typed during
// this run, or remembered with Remember sign-ins.
func (a *application) lcBMCAccount(address string) (string, string, bool) {
	if c, ok := lcHeldBMC(address); ok && c.User != "" && c.Password != "" {
		return c.User, c.Password, true
	}
	if store := a.vcRememberStore(); store != nil && store.Enabled() {
		if user, password, _, ok := store.Get(lcBMCRememberKey(address)); ok && user != "" && password != "" {
			return user, password, true
		}
	}
	return "", "", false
}

// lcForceOff turns the old server off the way the person chose (rule 305).
// A controller whose certificate is not trusted yet returns it for the
// person to confirm, like Build Hyper-V hosts.
func (a *application) lcForceOff(req lcActionRequest, computer string) (string, *vmCertificateError, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	switch req.Method {
	case "vm":
		a.mu.Lock()
		inventories := a.vmware.inventories()
		a.mu.Unlock()
		text, err := lcForceOffVM(ctx, inventories, computer, &lcWinVMOff{a: a})
		return text, nil, err
	case "redfish":
		path := lcBMCPath(a.update.appDataRoot)
		rec := lcLoadBMC(path)[req.Agent]
		address := strings.TrimSpace(req.BMC)
		if address == "" {
			address = rec.Address
		}
		user, password := strings.TrimSpace(req.BMCUser), req.BMCPass
		typed := user != "" && password != ""
		if !typed {
			var ok bool
			if user, password, ok = a.lcBMCAccount(address); !ok {
				return "", nil, errors.New("type the controller's user name and password: this console does not hold them")
			}
		}
		thumb := strings.TrimSpace(req.Thumbprint)
		if thumb == "" && lcBMCKey(address) == lcBMCKey(rec.Address) {
			thumb = rec.Thumbprint
		}
		if thumb == "" {
			if c, ok := lcHeldBMC(address); ok {
				thumb = c.Thumbprint
			}
		}
		rf, err := newHVRedfish(address, user, password, thumb)
		if err != nil {
			return "", nil, err
		}
		text, err := lcRedfishForceOff(ctx, rf)
		if err != nil {
			var cert *vmCertificateError
			if errors.As(err, &cert) {
				return "", cert, errors.New("confirm the controller's certificate, then choose Force power off again")
			}
			return "", nil, err
		}
		// It worked: keep the account in memory (and encrypted when
		// Remember sign-ins is on) and the address for this agent.
		lcHoldBMC(address, lcBMCCred{User: user, Password: password, Thumbprint: thumb})
		if store := a.vcRememberStore(); typed && store != nil && store.Enabled() {
			_ = store.Remember(lcBMCRememberKey(address), user, password, thumb, time.Now())
		}
		lcSaveBMC(path, req.Agent, lcBMCRecord{Address: address, Thumbprint: thumb, At: time.Now().UTC()})
		return text, nil, nil
	}
	return "", nil, errors.New("choose how to turn the old server off")
}

// lcOffAnswer handles Keep waiting, Force power off and I turned it off
// myself; carryOn continues the cutover at the shutdown step (rule 293
// keeps the steps before it and the accepted shutdown, which is never sent
// again).
func (a *application) lcOffAnswer(req lcActionRequest, view *lcView, who string, carryOn func() *userMsg) (map[string]any, *userMsg) {
	next := lcOffNext{At: time.Now().UTC(), By: req.By, Console: req.Console}
	switch req.Action {
	case cfActKeepWaiting:
		a.jobLog(req.Job, "Live cutover of %s: %s chose Keep waiting for the old server to turn off.", vmNonEmpty(view.Agent, req.Job), who)
		next.Mode = "wait"
	case cfActTurnedOff:
		a.jobLog(req.Job, "Live cutover of %s: %s said the old server is turned off; checking that nothing of it answers.", vmNonEmpty(view.Agent, req.Job), who)
		next.Mode = "turned-off"
	case cfActForceOff:
		computer := ""
		if plan := a.lcBoundPlan(req.Agent, req.Job); plan != nil {
			computer = plan.Source
		}
		text, cert, err := a.lcForceOff(req, computer)
		req.BMCPass = ""
		if cert != nil {
			return map[string]any{"ok": false, "certificate": cert, "error": err.Error()}, nil
		}
		if err != nil {
			a.jobLog(req.Job, "Live cutover of %s: %s chose Force power off; it did not work: %v", vmNonEmpty(view.Agent, req.Job), who, err)
			return nil, &userMsg{Say: "The old server was not turned off: " + err.Error() + ".", Do: "Turn it off yourself, then choose I turned it off myself."}
		}
		a.jobLog(req.Job, "Live cutover of %s: %s chose Force power off. %s", vmNonEmpty(view.Agent, req.Job), who, text)
		next.Mode, next.How = "forced", text
	}
	a.livecut.SetOffNext(next)
	if m := carryOn(); m != nil {
		return nil, m
	}
	return map[string]any{"ok": true, "cutover": a.livecut.View()}, nil
}

// lcWinVMOff turns a VM off on vSphere, Hyper-V or a KVM platform.
type lcWinVMOff struct{ a *application }

func (v *lcWinVMOff) TurnOff(ctx context.Context, vm vmMachine, server string) error {
	a := v.a
	log := func(line string) { a.vsLog("Live cutover: %s", line) }
	rec := &rbRecord{Name: vm.Name, Source: rbSource{Kind: lmSourceKind(&vm), Server: server, VMID: vm.ID, Name: vm.Name, Host: vm.Host}}
	switch rec.Source.Kind {
	case "vmware":
		options, err := (&rbWindowsOps{a: a}).vsphere(rec)
		if err != nil {
			return err
		}
		defer func() { options.Password = "" }()
		return vmPowerOffSource(ctx, options, vm.ID, vm.Name, log)
	case "hyperv":
		return a.hypervSourceHostNow(ctx, rec, log).run(ctx, "TurnOff", vm.ID, []string{"-VMName", vm.Name}, nil)
	case vmSourceProxmox, vmSourceKVM, vmSourceNutanix, vmSourceHyperCore:
		session := a.kvm.Get(server)
		if session == nil {
			return errors.New("read " + server + " in Discovery again first: its account is kept only while the application runs")
		}
		host, closeHost, err := a.kvmHostFor(session, "")
		if err != nil {
			return err
		}
		defer closeHost()
		ssh, ok := host.(*kvmSSHHost)
		if !ok {
			return errors.New("this platform's connection cannot turn a VM off; turn it off there yourself")
		}
		log("Turning " + vm.Name + " off on " + server + ".")
		return ssh.PowerOff(ctx, vm)
	}
	return errors.New("this console cannot turn off a VM of this kind; turn it off on its platform yourself")
}
