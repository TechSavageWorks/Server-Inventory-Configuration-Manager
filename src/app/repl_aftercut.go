package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// After a live target cutover (AGENTS.md rule 258) the console checks the
// moved server by itself, from whatever computer it runs on: the copy starts
// the old server's own agent at the old address, so the agent answers for
// the moved server's name, drives and services, and this computer checks
// what clients use (name resolution, file sharing, its shares, remote
// desktop and the web site when IIS was one of the services). acEvaluate
// turns what was read into Pass/Warn/Fail rows with their evidence; it never
// changes anything.

// acCheck is one row of the after-cutover checks.
type acCheck struct {
	ID       string `json:"id"`
	Area     string `json:"area"` // identity, services, clients
	Name     string `json:"name"`
	Result   string `json:"result"` // pass, warn, fail
	Evidence string `json:"evidence"`
	// Covers names the post-cutover checklist line a passing row confirms.
	Covers string `json:"covers,omitempty"`
}

// acShare is one shared folder of the moved server as this computer sees it.
type acShare struct {
	Name   string `json:"name"`
	Opened bool   `json:"opened"`
	Error  string `json:"error,omitempty"`
}

// acFacts is what the checks read; an empty field was not read.
type acFacts struct {
	Answered  bool
	AnswerErr string
	Address   string // the address the agent answered at
	Computer  string // the computer name the agent reports
	Expected  string // the old server's name
	OS        string
	Platform  string
	Letters   []string // drive letters mounted on the moved server
	Want      []string // drive letters the old server had, when known
	DisksErr  string

	Services    map[string]string // service name to state, for the services the cutover stopped
	ServicesErr string

	Resolved   []string // addresses the old name resolves to from here
	ResolveErr string
	AgentIPs   []string // addresses the agent's own address resolves to
	Ports      map[string]bool
	Shares     []acShare
	SharesErr  string
	Web        string // "" not checked, else the HTTP status line or error
	WebOK      bool
}

func acShort(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.IndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	return strings.ToUpper(name)
}

// acEvaluate grades the facts. wantServices are the services the cutover
// stopped, in their saved order.
func acEvaluate(f acFacts, wantServices []string) []acCheck {
	var out []acCheck
	add := func(id, area, name, result, evidence, covers string) {
		out = append(out, acCheck{ID: id, Area: area, Name: name, Result: result, Evidence: evidence, Covers: covers})
	}
	if !f.Answered {
		why := f.AnswerErr
		if why == "" {
			why = "no answer"
		}
		add("answers", "identity", "Moved server answers", "fail", "Its agent does not answer yet ("+why+"). It answers once the moved server has started; check again in a minute.", "network")
		return out
	}
	add("answers", "identity", "Moved server answers", "pass", "Its agent answered at "+f.Address+".", "")
	switch {
	case f.Expected == "" || f.Computer == "":
		add("name", "identity", "Computer name", "warn", "Reported name: "+orText(f.Computer, "none")+".", "")
	case acShort(f.Computer) == acShort(f.Expected):
		add("name", "identity", "Computer name", "pass", f.Computer+", the old server's name.", "")
	default:
		add("name", "identity", "Computer name", "fail", "Reported "+f.Computer+", expected "+f.Expected+".", "")
	}
	if f.OS != "" || f.Platform != "" {
		add("system", "identity", "Windows and platform", "pass", strings.TrimSpace(f.OS+" on "+orText(f.Platform, "this platform")), "")
	}
	switch {
	case f.DisksErr != "":
		add("drives", "identity", "Drive letters", "warn", "Could not read the drives: "+f.DisksErr, "")
	case len(f.Want) > 0:
		have := map[string]bool{}
		for _, l := range f.Letters {
			have[strings.ToUpper(l)] = true
		}
		var missing []string
		for _, l := range f.Want {
			if !have[strings.ToUpper(l)] {
				missing = append(missing, strings.ToUpper(l)+":")
			}
		}
		if len(missing) > 0 {
			add("drives", "identity", "Drive letters", "fail", "Missing "+strings.Join(missing, ", ")+". Mounted: "+acLetters(f.Letters)+".", "")
		} else {
			add("drives", "identity", "Drive letters", "pass", "Every drive of the old server is mounted: "+acLetters(f.Letters)+".", "")
		}
	default:
		add("drives", "identity", "Drive letters", "pass", "Mounted: "+acLetters(f.Letters)+".", "")
	}

	switch {
	case len(wantServices) == 0:
	case f.ServicesErr != "":
		add("services", "services", "Services", "warn", "Could not read services: "+f.ServicesErr, "")
	default:
		allRunning := true
		for _, name := range wantServices {
			state := f.Services[strings.ToLower(name)]
			switch {
			case strings.EqualFold(state, "running"):
				add("svc:"+name, "services", name, "pass", "Running.", "")
			case state == "":
				allRunning = false
				add("svc:"+name, "services", name, "fail", "Not found on the moved server.", "")
			default:
				allRunning = false
				add("svc:"+name, "services", name, "fail", state+". Start it on the moved server.", "")
			}
		}
		if allRunning {
			out[len(out)-1].Covers = "services"
		}
	}

	agent := map[string]bool{}
	for _, ip := range f.AgentIPs {
		agent[ip] = true
	}
	switch {
	case f.ResolveErr != "":
		add("dns", "clients", "Name resolves", "fail", f.Expected+" does not resolve from this computer: "+f.ResolveErr, "")
	case len(f.Resolved) == 0:
	default:
		match := false
		for _, ip := range f.Resolved {
			if agent[ip] {
				match = true
			}
		}
		if match || len(agent) == 0 {
			add("dns", "clients", "Name resolves", "pass", f.Expected+" resolves to "+strings.Join(f.Resolved, ", ")+".", "dns")
		} else {
			add("dns", "clients", "Name resolves", "warn", f.Expected+" resolves to "+strings.Join(f.Resolved, ", ")+", but the moved server answered at "+strings.Join(f.AgentIPs, ", ")+". Clients may reach the wrong computer until DNS is updated.", "")
		}
	}
	portNames := map[string]string{"445": "File sharing", "3389": "Remote desktop"}
	var ports []string
	for p := range f.Ports {
		ports = append(ports, p)
	}
	sort.Strings(ports)
	for _, p := range ports {
		name := portNames[p]
		if name == "" {
			name = "Port " + p
		}
		if f.Ports[p] {
			add("port:"+p, "clients", name, "pass", "Port "+p+" accepts connections.", "")
		} else {
			result := "fail"
			if p == "3389" {
				result = "warn"
			}
			add("port:"+p, "clients", name, result, "Port "+p+" does not accept connections from this computer.", "")
		}
	}
	switch {
	case f.SharesErr != "":
		add("shares", "clients", "Shared folders", "warn", "Could not list the shares: "+f.SharesErr, "")
	case len(f.Shares) > 0:
		var bad []string
		for _, s := range f.Shares {
			if !s.Opened {
				bad = append(bad, s.Name+" ("+orText(s.Error, "did not open")+")")
			}
		}
		if len(bad) > 0 {
			add("shares", "clients", "Shared folders", "fail", fmt.Sprintf("%d of %d did not open: %s.", len(bad), len(f.Shares), strings.Join(bad, ", ")), "")
		} else {
			names := make([]string, 0, len(f.Shares))
			for _, s := range f.Shares {
				names = append(names, s.Name)
			}
			add("shares", "clients", "Shared folders", "pass", fmt.Sprintf("All %d open from this computer: %s.", len(f.Shares), strings.Join(names, ", ")), "apps")
		}
	}
	if f.Web != "" {
		if f.WebOK {
			add("web", "clients", "Web site", "pass", "Answered: "+f.Web+".", "apps")
		} else {
			add("web", "clients", "Web site", "fail", f.Web+".", "")
		}
	}
	// Clients can connect when it answers and nothing about reaching it failed.
	reach := true
	for _, c := range out {
		if c.Area == "clients" && c.Result == "fail" || c.ID == "name" && c.Result == "fail" {
			reach = false
		}
	}
	if reach && len(f.Ports) > 0 {
		out[0].Covers = "network"
	}
	return out
}

func acLetters(letters []string) string {
	if len(letters) == 0 {
		return "none"
	}
	out := make([]string, 0, len(letters))
	for _, l := range letters {
		out = append(out, strings.ToUpper(l)+":")
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// acDriveLetters lists the drive letters of a disk list (C, D, ...).
func acDriveLetters(disks []replDiskInfo) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range disks {
		for _, v := range d.Volumes {
			for _, m := range v.Mounts {
				m = strings.TrimSpace(m)
				if len(m) >= 2 && m[1] == ':' && (len(m) == 2 || m[2:] == `\`) {
					l := strings.ToUpper(m[:1])
					if !seen[l] {
						seen[l] = true
						out = append(out, l)
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func orText(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// The drive letters a server had before its cutover, kept per agent beside
// the console's agents.json (no key or code): the after-cutover checks
// compare the moved server's letters with them. They are only written while
// none of the agent's jobs is cut over, so the moved server's own reading
// never replaces them.
var acDrivesMu sync.Mutex

func acDrivesPath(consolePath string) string {
	return strings.TrimSuffix(consolePath, filepath.Ext(consolePath)) + "-drives.json"
}

func acLoadDrives(consolePath string) map[string][]string {
	out := map[string][]string{}
	raw, err := os.ReadFile(acDrivesPath(consolePath))
	if err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func acSaveDrives(consolePath, agent string, letters []string) {
	if consolePath == "" || agent == "" || len(letters) == 0 {
		return
	}
	acDrivesMu.Lock()
	defer acDrivesMu.Unlock()
	all := acLoadDrives(consolePath)
	if strings.Join(all[agent], ",") == strings.Join(letters, ",") {
		return
	}
	all[agent] = letters
	if raw, err := json.MarshalIndent(all, "", "  "); err == nil {
		_ = replWriteFileAtomic(acDrivesPath(consolePath), raw)
	}
}

// acServiceMap keys service states by lower-case name and alias.
func acServiceMap(rows []replServiceInfo) map[string]string {
	out := map[string]string{}
	for _, r := range rows {
		out[strings.ToLower(r.Name)] = r.State
		for _, alias := range r.Aliases {
			out[strings.ToLower(alias)] = r.State
		}
	}
	return out
}

// acAgentCutOver says whether any job of the agent is cut over, as this
// console last saw it.
func acAgentCutOver(console *replConsole, agent string) bool {
	rows, _ := console.Rows()
	for _, row := range rows {
		if row.ID != agent {
			continue
		}
		for _, view := range row.Live.Jobs {
			if view.Status.State == replStateCutDone {
				return true
			}
		}
	}
	return false
}
