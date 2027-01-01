package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Rule 339: a moved member server whose new network adapter gets no
// address can never run its first-start fix-up. Group Policy needs a
// domain controller before it runs the startup lines (event 1129), and the
// fix-up started by those lines is what gives the old address back. The
// agent, which starts without Group Policy, breaks the loop: when every
// adapter is still without an address a few minutes after the start, and
// exactly one old adapter had a static address, it writes that address to
// the one new adapter and restarts once, so Group Policy reaches the domain
// controller and the startup lines run.

// replMovedNetFile records that the agent looked at the moved server's
// network, so it acts at most once.
// replMovedNetHas is replMovedNetPlan's reason when nothing has to be done.
const replMovedNetHas = "an adapter already has an address"

// replMovedNetSettleLooks is how often the address is looked for after the
// restart, replMovedNetLook apart.
const replMovedNetSettleLooks = 120

const replMovedNetFile = "moved-network.json"

// replMovedNetWait is how long after the start the agent leaves the
// startup lines to give the address back first.
const replMovedNetWait = 4 * time.Minute

// A member server's startup lines cannot run without a domain controller, so
// waiting for them there only adds to the downtime (rule 422). The agent looks
// from replMovedNetEarly on, and acts once two looks replMovedNetLook apart
// agree, which leaves DHCP and the new adapter's driver their time.
const (
	replMovedNetEarly = 45 * time.Second
	replMovedNetLook  = 15 * time.Second
)

// replStaticIP is one adapter's static IPv4 settings, as Windows keeps them
// under Tcpip\Parameters\Interfaces\{GUID}.
type replStaticIP struct {
	Guid           string   `json:"guid"`
	IPs            []string `json:"ips"`
	Masks          []string `json:"masks"`
	Gateways       []string `json:"gateways,omitempty"`
	GatewayMetrics []string `json:"gatewayMetrics,omitempty"`
	DNS            string   `json:"dns,omitempty"`
	Domain         string   `json:"domain,omitempty"`
}

// replLiveNIC is an adapter present now.
type replLiveNIC struct {
	Guid     string
	Ethernet bool
	Up       bool
	Usable   bool // has an IPv4 address that is not 169.254
}

// replMovedNetPlan decides what to do. It returns the adapter to configure
// and the settings to give it, or a reason to leave the network alone.
func replMovedNetPlan(static []replStaticIP, live []replLiveNIC) (string, replStaticIP, string) {
	present := map[string]bool{}
	for _, nic := range live {
		present[strings.ToUpper(nic.Guid)] = true
		if nic.Usable {
			return "", replStaticIP{}, replMovedNetHas
		}
	}
	var old []replStaticIP
	for _, s := range static {
		if present[strings.ToUpper(s.Guid)] || len(s.IPs) == 0 {
			continue
		}
		old = append(old, s)
	}
	var candidates []string
	for _, nic := range live {
		if nic.Ethernet && nic.Up {
			candidates = append(candidates, nic.Guid)
		}
	}
	switch {
	case len(old) == 0:
		return "", replStaticIP{}, "no adapter of the old server had a static address"
	case len(old) > 1:
		return "", replStaticIP{}, fmt.Sprintf("the old server had %d adapters with static addresses, so the right one for the new adapter is not certain", len(old))
	case len(candidates) == 0:
		return "", replStaticIP{}, "no connected network adapter"
	case len(candidates) > 1:
		return "", replStaticIP{}, fmt.Sprintf("%d connected adapters, so the right one for the old address is not certain", len(candidates))
	}
	return candidates[0], old[0], ""
}

type replMovedNetRecord struct {
	At      time.Time     `json:"at"`
	Result  string        `json:"result"` // not-needed, skipped, restored, failed
	Message string        `json:"message"`
	Adapter string        `json:"adapter,omitempty"`
	Applied *replStaticIP `json:"applied,omitempty"`
}

// replMovedNetFixer is the platform side: Windows only.
type replMovedNetFixer interface {
	Uptime() time.Duration
	// NeedsDomainController says whether this is a domain member that is
	// not a domain controller itself.
	NeedsDomainController() bool
	MovedNetState() ([]replStaticIP, []replLiveNIC, error)
	SetStaticIP(adapter string, settings replStaticIP) error
	Restart(reason string, log func(string)) error
}

// replMovedNetReady waits until the agent may act: replMovedNetWait after the
// start, or on a member server as soon as two looks in a row agree on the same
// adapter and address. It answers false when sleep was ended.
func replMovedNetReady(fixer replMovedNetFixer, sleep func(time.Duration) bool) bool {
	last := ""
	for {
		up := fixer.Uptime()
		if up >= replMovedNetWait {
			return true
		}
		if !fixer.NeedsDomainController() {
			return sleep(replMovedNetWait - up)
		}
		if up < replMovedNetEarly {
			if !sleep(replMovedNetEarly - up) {
				return false
			}
			continue
		}
		now := ""
		if static, live, err := fixer.MovedNetState(); err == nil {
			if adapter, settings, _ := replMovedNetPlan(static, live); adapter != "" {
				now = adapter + "=" + strings.Join(settings.IPs, ",")
			}
		}
		if now != "" && now == last {
			return true
		}
		last = now
		if !sleep(replMovedNetLook) {
			return false
		}
	}
}

// restoreMovedNetwork runs once on a moved server (rule 339).
func (a *replAgent) restoreMovedNetwork(stop <-chan struct{}) {
	fixer, ok := a.platform.(replMovedNetFixer)
	if !ok || !a.isMovedServer() || replMovedByStart(a.dir) {
		return
	}
	path := filepath.Join(a.dir, replMovedNetFile)
	if raw, err := os.ReadFile(path); err == nil {
		a.settleMovedNetwork(fixer, raw, path, stop)
		return
	}
	if !replMovedNetReady(fixer, func(d time.Duration) bool {
		select {
		case <-stop:
			return false
		case <-time.After(d):
			return true
		}
	}) {
		return
	}
	static, live, err := fixer.MovedNetState()
	rec := replMovedNetRecord{At: a.now().UTC()}
	var target string
	var settings replStaticIP
	reason := ""
	if err != nil {
		reason = "the network settings could not be read: " + err.Error()
	} else {
		target, settings, reason = replMovedNetPlan(static, live)
	}
	log := a.movedLog()
	switch {
	case target != "":
		rec.Adapter, rec.Applied = target, &settings
		if err := fixer.SetStaticIP(target, settings); err != nil {
			rec.Result, rec.Message = "failed", "The moved server has no network address and the old address "+strings.Join(settings.IPs, ", ")+" could not be given to its adapter: "+err.Error()+". Set the address by hand on the moved server."
		} else {
			rec.Result, rec.Message = "restored", "The moved server had no network address. It got the old server's address "+strings.Join(settings.IPs, ", ")+" back and restarts once to finish its setup."
		}
	case reason == replMovedNetHas:
		rec.Result, rec.Message = "not-needed", "The moved server has a network address."
	default:
		rec.Result, rec.Message = "skipped", "The moved server has no network address and the agent left it alone: "+reason+". Set the address by hand on the moved server."
	}
	raw, _ := json.MarshalIndent(rec, "", "  ")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		log("Could not record the network check (" + err.Error() + "); not restarting.")
		return
	}
	switch rec.Result {
	case "not-needed":
		log(rec.Message)
	case "restored":
		a.alertMoved("warning", "moved-network", rec.Message) // the alert is logged too
	default:
		a.alertMoved("error", "moved-network", rec.Message)
	}
	if rec.Result == "restored" {
		if err := fixer.Restart("The moved server got its old address back; restarting so its first-start fix-up runs.", log); err != nil {
			log("Could not restart: " + err.Error() + ". Restart the moved server so its first-start fix-up runs.")
		}
	}
}

// settleMovedNetwork clears the "got its address back" alert after the restart
// it announced, once the moved server has a network address: then there is
// nothing left for a person to do (rule 437).
func (a *replAgent) settleMovedNetwork(fixer replMovedNetFixer, raw []byte, path string, stop <-chan struct{}) {
	var rec replMovedNetRecord
	if json.Unmarshal(raw, &rec) != nil || rec.Result != "restored" {
		return
	}
	for look := 0; look < replMovedNetSettleLooks; look++ {
		if static, live, err := fixer.MovedNetState(); err == nil {
			if _, _, reason := replMovedNetPlan(static, live); reason == replMovedNetHas {
				rec.Result = "settled"
				if out, err := json.MarshalIndent(rec, "", "  "); err != nil || os.WriteFile(path, out, 0o600) != nil {
					return
				}
				a.mu.Lock()
				for _, job := range a.sortedMovedJobsLocked() {
					a.clearAlertsLocked(job, "moved-network")
				}
				a.saveLocked()
				a.mu.Unlock()
				return
			}
		}
		select {
		case <-stop:
			return
		case <-time.After(replMovedNetLook):
		}
	}
}

// movedLog writes to the log of every job cut over to this server.
func (a *replAgent) movedLog() func(string) {
	a.mu.Lock()
	var logs []func(string)
	for _, job := range a.sortedMovedJobsLocked() {
		logs = append(logs, a.jobLog(job))
	}
	a.mu.Unlock()
	return func(msg string) {
		for _, l := range logs {
			l(msg)
		}
	}
}

func (a *replAgent) alertMoved(level, kind, msg string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	jobs := a.sortedMovedJobsLocked()
	if len(jobs) == 0 {
		return
	}
	a.alertLocked(jobs[0], level, kind, msg)
	a.saveLocked()
}

func (a *replAgent) sortedMovedJobsLocked() []*replJob {
	var out []*replJob
	for id, job := range a.jobs {
		if a.moved[id] {
			out = append(out, job)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].spec.ID < out[j].spec.ID })
	return out
}
