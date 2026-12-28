package main

// Moving a domain controller (AGENTS.md rule 302). A copy of a DC must start
// as a restored DC, or the domain's other DCs never send it the changes the
// old DC made after the copy was taken and the directory diverges (USN
// rollback). Prepare therefore sets "Database restored from backup" = 1 in
// the copy's own SYSTEM hive, in the control set Select\Current names, and
// reads it back. This file holds the plan (a registry backend tests can
// fake), the parsers for what the moved DC's first-start step
// (Complete-DcMove.ps1) records, and the readiness and after-cutover rows.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// dcRestoredValue is the NTDS parameter a non-authoritative restore sets:
// at its next start the DC takes a new invocation ID (Directory Service
// event 1109), so its partners replicate back every change it lacks.
const dcRestoredValue = "Database restored from backup"

// dcHive is the part of an offline SYSTEM hive the plan uses. Paths are
// relative to the hive's root, with backslashes.
type dcHive interface {
	KeyExists(path string) bool
	GetDWORD(path, name string) (uint32, bool, error)
	GetString(path, name string) (string, bool, error)
	SetDWORD(path, name string, value uint32) error
	DeleteValue(path, name string) error
}

// dcPrepareResult is what Prepare did about the directory of one copy.
type dcPrepareResult struct {
	IsDC       bool   `json:"isDC"`
	ControlSet string `json:"controlSet,omitempty"`
	Database   string `json:"database,omitempty"`
	AlreadySet bool   `json:"alreadySet,omitempty"`
	Set        bool   `json:"set,omitempty"`
	Verified   bool   `json:"verified,omitempty"`
	Note       string `json:"note,omitempty"`
	// Method is how the moved DC takes its new invocation ID (rule 313):
	// "flag" (the restored flag; Windows restarts once by itself at the
	// first start) or "genid" (the VM-Generation ID safeguard, proven to
	// fire on this target, so the flag stays off). Why says which proof
	// was missing for "genid".
	Method  string `json:"method,omitempty"`
	Why     string `json:"why,omitempty"`
	Removed bool   `json:"removed,omitempty"`
}

// dcGenIDHere is a computer's VM-Generation ID device (rule 313): whether
// its gencounter driver runs (the platform offers a VM-Generation ID and
// Windows reads it) and the device instances the driver serves
// (Services\gencounter\Enum), such as ACPI\MSFT1002\0 on Hyper-V.
type dcGenIDHere struct {
	Running bool     `json:"running"`
	Devices []string `json:"devices,omitempty"`
}

// dcSafeguardInput is what proves the VM-Generation ID safeguard renews the
// moved DC's identity at its first start, without the restored flag.
type dcSafeguardInput struct {
	Target dcGenIDHere // this computer, where the copy starts
	// SourceRunning: the old DC's gencounter driver ran when its roles were
	// last read (lrFacts.GenIDRunning), so its directory holds a
	// VM-Generation ID; SourceKnown is false when nothing was read.
	SourceRunning bool
	SourceKnown   bool
}

// dcGenIDSafeguard says whether the moved DC is sure to take a new
// invocation ID from the VM-Generation ID safeguard at its first start
// (DC lab run 2, Hyper-V: event 2170 then 1109 on the first boot, no
// restart, every change made after the copy came back). It is sure only
// when all of these hold, else the restored flag is used:
//   - the old DC's directory holds a VM-Generation ID (its gencounter driver
//     ran), so the target's different ID is a change;
//   - this computer, where the copy starts, offers one (its driver runs);
//   - the copy already knows one of this computer's VM-Generation ID device
//     instances with the gencounter driver, so the device works at the very
//     first start without installing anything (a new device installed at
//     the first start could come up after the directory has started);
//   - the copy's gencounter driver is not turned off.
func dcGenIDSafeguard(h dcHive, cs string, in dcSafeguardInput) (bool, string) {
	switch {
	case !in.SourceKnown:
		return false, "the old DC's VM-Generation ID was not read (an older agent, or no readiness check)"
	case !in.SourceRunning:
		return false, "the old DC ran without a VM-Generation ID (physical, or a platform that offers none), so its directory has none to compare"
	case !in.Target.Running || len(in.Target.Devices) == 0:
		return false, "this computer offers no VM-Generation ID"
	}
	start, ok, err := h.GetDWORD(cs+`\Services\gencounter`, "Start")
	if err != nil || !ok || start == 4 {
		return false, "the copy's VM-Generation ID driver (gencounter) is missing or turned off"
	}
	for _, d := range in.Target.Devices {
		d = strings.Trim(strings.TrimSpace(d), `\`)
		if d == "" || strings.Contains(d, "..") {
			continue
		}
		if svc, ok, err := h.GetString(cs+`\Enum\`+d, "Service"); err == nil && ok && strings.EqualFold(svc, "gencounter") {
			return true, ""
		}
	}
	return false, "the copy has never seen this computer's VM-Generation ID device (" + strings.Join(in.Target.Devices, ", ") + "), so it would install it during the first start"
}

// dcControlSet resolves the control set Windows starts with: Select\Current
// (Default when Current is missing), as ControlSet00N.
func dcControlSet(h dcHive) (string, error) {
	n, ok, err := h.GetDWORD(`Select`, "Current")
	if err != nil {
		return "", err
	}
	if !ok || n == 0 {
		if n, ok, err = h.GetDWORD(`Select`, "Default"); err != nil {
			return "", err
		}
	}
	if !ok || n == 0 || n > 999 {
		return "", errors.New("the copy's registry names no current control set (Select\\Current)")
	}
	name := fmt.Sprintf("ControlSet%03d", n)
	if !h.KeyExists(name) {
		return "", fmt.Errorf("the copy's registry has no %s, which Select\\Current names", name)
	}
	return name, nil
}

// dcPrepareHive sets the restored flag in a copy that is a domain
// controller and reads it back. A copy is a DC when its NTDS service has a
// database (DSA Database file or DSA Working Directory): the AD DS binaries
// alone (a member server with the role installed but not promoted) have
// none. Running it again changes nothing.
func dcPrepareHive(h dcHive) (dcPrepareResult, error) {
	return dcPrepareHiveFor(h, nil)
}

// dcPrepareHiveFor is dcPrepareHive with the VM-Generation ID proof (rule
// 313). The restored flag makes Windows Server stop once at the moved DC's
// first start (bugcheck 0xc00002e2 after Directory Service 1168/1173 and
// 1001 failure 8207, with or without a VM-Generation ID, DC lab runs 1 and
// 2) and the restart then starts it as a restored DC. When the safeguard
// is proven (dcGenIDSafeguard) the flag stays off (and is taken out when an
// earlier Prepare set it), so the first start has no restart; otherwise
// the flag is set, which is safe on every platform. Nothing here can leave
// a copy that starts with its old invocation ID.
func dcPrepareHiveFor(h dcHive, sg *dcSafeguardInput) (dcPrepareResult, error) {
	var r dcPrepareResult
	cs, err := dcControlSet(h)
	if err != nil {
		return r, err
	}
	r.ControlSet = cs
	params := cs + `\Services\NTDS\Parameters`
	if !h.KeyExists(params) {
		r.Note = "Not a domain controller: the copy has no directory service (NTDS)."
		return r, nil
	}
	db, hasDB, err := h.GetString(params, "DSA Database file")
	if err != nil {
		return r, err
	}
	if !hasDB || strings.TrimSpace(db) == "" {
		wd, hasWD, werr := h.GetString(params, "DSA Working Directory")
		if werr != nil {
			return r, werr
		}
		if !hasWD || strings.TrimSpace(wd) == "" {
			r.Note = "Not a domain controller: NTDS is installed in the copy but has no directory database."
			return r, nil
		}
		db = wd
	}
	r.IsDC, r.Database = true, db
	r.Method = "flag"
	if sg != nil {
		if sure, why := dcGenIDSafeguard(h, cs, *sg); sure {
			r.Method = "genid"
			_, had, err := h.GetDWORD(params, dcRestoredValue)
			if err != nil {
				return r, err
			}
			if had {
				if err := h.DeleteValue(params, dcRestoredValue); err != nil {
					return r, fmt.Errorf("the copy's \"%s\" (set by an earlier Prepare) could not be taken out in %s: %v", dcRestoredValue, cs, err)
				}
				if _, still, err := h.GetDWORD(params, dcRestoredValue); err != nil || still {
					return r, fmt.Errorf("the copy's \"%s\" (set by an earlier Prepare) is still there in %s", dcRestoredValue, cs)
				}
				r.Removed = true
			}
			r.Verified = true
			r.Note = "Domain controller: the old DC and this computer both offer a VM-Generation ID and the copy already knows this computer's device, so Windows' own safeguard gives the moved DC a new invocation ID at its first start (event 2170, then 1109) without a restart. \"" + dcRestoredValue + "\" stays off (" + cs + ")."
			if r.Removed {
				r.Note += " It was set by an earlier Prepare and was taken out."
			}
			return r, nil
		} else if why != "" {
			r.Why = why
		}
	}
	v, ok, err := h.GetDWORD(params, dcRestoredValue)
	if err != nil {
		return r, err
	}
	if ok && v == 1 {
		r.AlreadySet, r.Verified = true, true
		r.Note = "Domain controller: \"" + dcRestoredValue + "\" was already 1 in the copy (" + cs + "), so it starts as a restored DC."
		return r, nil
	}
	if err := h.SetDWORD(params, dcRestoredValue, 1); err != nil {
		return r, fmt.Errorf("the copy is a domain controller and \"%s\" could not be set in %s: %v", dcRestoredValue, cs, err)
	}
	r.Set = true
	back, ok, err := h.GetDWORD(params, dcRestoredValue)
	if err != nil || !ok || back != 1 {
		why := "it read back as not set"
		if err != nil {
			why = err.Error()
		} else if ok {
			why = fmt.Sprintf("it read back as %d", back)
		}
		return r, fmt.Errorf("the copy is a domain controller and \"%s\" was written in %s but %s", dcRestoredValue, cs, why)
	}
	r.Verified = true
	r.Note = "Domain controller: set \"" + dcRestoredValue + "\" = 1 in the copy (" + cs + `\Services\NTDS\Parameters) and read it back, so the moved DC takes a new invocation ID and its partners replicate back what it lacks (no USN rollback). Windows restarts once by itself during the first start to do it (expected).`
	if r.Why != "" {
		r.Note += " The VM-Generation ID safeguard was not used: " + r.Why + "."
	}
	return r, nil
}

// dcMoveOptions is DC-Move\dc-move.json in the copy: what the moved DC's
// first-start step may do.
type dcMoveOptions struct {
	Job string `json:"job,omitempty"`
	// Authoritative allows the SYSVOL steps for an only DC (default on).
	Authoritative bool      `json:"authoritative"`
	PreparedAt    time.Time `json:"preparedAt"`
}

// dcEvent is one DFS Replication or Directory Service event the moved DC's
// step read.
type dcEvent struct {
	Log     string `json:"log"`
	ID      int    `json:"id"`
	Time    string `json:"time"`
	Message string `json:"message,omitempty"`
	// Record is the event's record number in its log (rule 313): it orders
	// a log's events at any clock, where Time follows the clock of the
	// moment (a start hours off, then set right).
	Record int64 `json:"record,omitempty"`
}

// dcAuthState is the authoritative SYSVOL step's outcome.
type dcAuthState struct {
	Wanted  bool   `json:"wanted"`
	State   string `json:"state,omitempty"` // not-needed, skipped, running, done, failed
	Message string `json:"message,omitempty"`
	At      string `json:"at,omitempty"`
}

// dcmHealth is DC-Move\dc-health.json, written on the moved DC by
// Complete-DcMove.ps1 and passed on by its agent unchanged.
type dcmHealth struct {
	At           string      `json:"at"`
	BootAt       string      `json:"bootAt,omitempty"`
	OthersRead   bool        `json:"othersRead"`
	Others       dcNames     `json:"others,omitempty"`
	OthersErr    string      `json:"othersErr,omitempty"`
	Events       []dcEvent   `json:"events,omitempty"`
	Auth         dcAuthState `json:"authoritative"`
	ReplSummary  string      `json:"replsummary,omitempty"`
	Dcdiag       string      `json:"dcdiag,omitempty"`
	RestoredFlag bool        `json:"restoredFlag,omitempty"`
	Done         bool        `json:"done,omitempty"`
}

// dcNames is the moved DC's list of the other DCs. Complete-DcMove.ps1
// before rule 358 wrote it as a list inside a list ([["DC2"]]), which made
// the whole report unreadable; the names are read from any depth.
type dcNames []string

func (n *dcNames) UnmarshalJSON(raw []byte) error {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	var out dcNames
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case string:
			if strings.TrimSpace(t) != "" {
				out = append(out, t)
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
	*n = out
	return nil
}

// dcmHost is another DC of the domain with the addresses DNS gives it.
type dcmHost struct {
	Name  string   `json:"name"`
	Addrs []string `json:"addrs,omitempty"`
}

// dcEventTime parses an event's time; zero when it cannot.
func dcEventTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.0000000Z07:00", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return t
		}
	}
	return time.Time{}
}

// dcSysvolState reads the DFS Replication events of the moved DC:
// "ready" when SYSVOL finished initial replication (4604) or was made
// authoritative (4602) after any wait, "waiting" when it logged 4614
// (waiting for initial replication) with neither after it, "unknown"
// otherwise. at is the deciding event's time. "After" goes by record
// number when every DFS Replication event has one (rule 313: the clock was
// set back 5 hours between 4614 and 4604, so by time 4604 came first), by
// time otherwise (a report of an older version).
func dcSysvolState(events []dcEvent) (state string, at time.Time) {
	byRecord := false
	for _, e := range events {
		if strings.Contains(strings.ToLower(e.Log), "dfs") {
			if e.Record <= 0 {
				byRecord = false
				break
			}
			byRecord = true
		}
	}
	later := func(a, b dcEvent) bool { // a after b
		if byRecord {
			return a.Record > b.Record
		}
		return dcEventTime(a.Time).After(dcEventTime(b.Time))
	}
	var wait, ready *dcEvent
	for i := range events {
		e := events[i]
		if !strings.Contains(strings.ToLower(e.Log), "dfs") {
			continue
		}
		switch e.ID {
		case 4614:
			if wait == nil || later(e, *wait) {
				wait = &events[i]
			}
		case 4604, 4602:
			if ready == nil || later(e, *ready) {
				ready = &events[i]
			}
		}
	}
	switch {
	case ready != nil && (wait == nil || later(*ready, *wait) || (!byRecord && dcEventTime(ready.Time).Equal(dcEventTime(wait.Time)))):
		return "ready", dcEventTime(ready.Time)
	case wait != nil:
		return "waiting", dcEventTime(wait.Time)
	}
	return "unknown", time.Time{}
}

var dcGUIDPattern = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// dcInvocationChange finds Directory Service event 1109 (the invocation
// ID changed after a restore) and its old and new IDs.
func dcInvocationChange(events []dcEvent) (ok bool, old, now string, at time.Time) {
	for _, e := range events {
		if e.ID != 1109 || !strings.Contains(strings.ToLower(e.Log), "directory") {
			continue
		}
		ids := dcGUIDPattern.FindAllString(e.Message, -1)
		ok, at = true, dcEventTime(e.Time)
		if len(ids) >= 2 {
			old, now = strings.ToLower(ids[0]), strings.ToLower(ids[1])
			if old == now {
				ok = false
			}
		}
	}
	return
}

// dcReplRow is one DC's line of repadmin /replsummary.
type dcReplRow struct {
	DC    string        `json:"dc"`
	Delta time.Duration `json:"delta"`
	Raw   string        `json:"raw"`
	Over  bool          `json:"over,omitempty"` // ">60 days"
	Fails int           `json:"fails"`
	Total int           `json:"total"`
	Error string        `json:"error,omitempty"`
}

// dcReplSummary is what repadmin /replsummary said.
type dcReplSummary struct {
	Source       []dcReplRow `json:"source,omitempty"`
	Destination  []dcReplRow `json:"destination,omitempty"`
	OpErrors     []string    `json:"opErrors,omitempty"`
	Fails        int         `json:"fails"`
	Total        int         `json:"total"`
	LargestDelta time.Duration
	LargestRaw   string
}

var (
	dcReplRowPattern = regexp.MustCompile(`^\s*(\S+)\s+(\S+(?:\s+days)?)\s+(\d+)\s*/\s*(\d+)\s+(\d+)\s*(.*)$`)
	dcDeltaPart      = regexp.MustCompile(`(\d+)([dhms])`)
	dcOpErrPattern   = regexp.MustCompile(`^\s*(\d+)\s+-\s+(\S+)\s*$`)
)

// dcParseDelta reads a largest delta of repadmin: ":57s", "20m:15s",
// "01h:20m:15s", "5d.01h:20m:15s" or ">60 days".
func dcParseDelta(s string) (time.Duration, bool, bool) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, ">") {
		n, _ := strconv.Atoi(strings.Fields(strings.TrimPrefix(s, ">"))[0])
		return time.Duration(n) * 24 * time.Hour, true, true
	}
	parts := dcDeltaPart.FindAllStringSubmatch(s, -1)
	if len(parts) == 0 {
		return 0, false, false
	}
	var d time.Duration
	for _, p := range parts {
		n, _ := strconv.Atoi(p[1])
		unit := map[string]time.Duration{"d": 24 * time.Hour, "h": time.Hour, "m": time.Minute, "s": time.Second}[p[2]]
		d += time.Duration(n) * unit
	}
	return d, false, true
}

// dcParseReplSummary reads repadmin /replsummary by position, since its
// headings are localized: the first table is by source DC, the second by
// destination DC; each row is name, largest delta, fails / total, percent
// and an optional error.
func dcParseReplSummary(text string) dcReplSummary {
	var s dcReplSummary
	table := 0
	inTable := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if strings.TrimSpace(line) == "" {
			inTable = false
			continue
		}
		m := dcReplRowPattern.FindStringSubmatch(line)
		if m == nil {
			if e := dcOpErrPattern.FindStringSubmatch(line); e != nil {
				s.OpErrors = append(s.OpErrors, e[2]+" (error "+e[1]+")")
				continue
			}
			// A heading line (two or more words, no fails/total) opens the
			// next table.
			if strings.Count(line, "%") > 0 || strings.Contains(strings.ToLower(line), "dsa") {
				table++
				inTable = true
			}
			continue
		}
		d, over, ok := dcParseDelta(m[2])
		if !ok {
			continue
		}
		if !inTable {
			table++
			inTable = true
		}
		fails, _ := strconv.Atoi(m[3])
		total, _ := strconv.Atoi(m[4])
		row := dcReplRow{DC: m[1], Delta: d, Raw: strings.TrimSpace(m[2]), Over: over, Fails: fails, Total: total, Error: strings.TrimSpace(m[6])}
		if table <= 1 {
			s.Source = append(s.Source, row)
		} else {
			s.Destination = append(s.Destination, row)
		}
	}
	for _, r := range append(append([]dcReplRow{}, s.Source...), s.Destination...) {
		s.Fails += r.Fails
		s.Total += r.Total
		if r.Delta > s.LargestDelta {
			s.LargestDelta, s.LargestRaw = r.Delta, r.Raw
		}
	}
	return s
}

// dcDiagTest is one dcdiag test's result.
type dcDiagTest struct {
	Target string `json:"target"`
	Test   string `json:"test"`
	Passed bool   `json:"passed"`
}

var dcDiagPattern = regexp.MustCompile(`\.{3,}\s*(\S+)\s+(passed|failed)\s+test\s+(\S+)`)

// dcParseDcdiag reads dcdiag's "......... NAME passed test X" lines.
func dcParseDcdiag(text string) []dcDiagTest {
	var out []dcDiagTest
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if m := dcDiagPattern.FindStringSubmatch(line); m != nil {
			out = append(out, dcDiagTest{Target: m[1], Test: m[3], Passed: m[2] == "passed"})
		}
	}
	return out
}

// dcDiagKey are the dcdiag tests whose failure means the DC does not
// serve the domain; any other failure is a warning.
var dcDiagKey = map[string]bool{"connectivity": true, "advertising": true, "netlogons": true, "services": true, "sysvolcheck": true, "replications": true, "machineaccount": true}

// dcIsAPIPA: 169.254.0.0/16, an address Windows gives itself without DHCP.
func dcIsAPIPA(ip string) bool {
	p := net.ParseIP(strings.TrimSpace(ip))
	return p != nil && p.To4() != nil && p.To4()[0] == 169 && p.To4()[1] == 254
}

// dcStale is one A record of the server's own name that should go.
type dcStale struct {
	IP  string `json:"ip"`
	Why string `json:"why"`
}

// dcStaleRecords lists the A records of the server's name that are
// automatic (APIPA) addresses or belong to none of its adapters (an old
// NIC). With no local addresses known only APIPA records are listed.
func dcStaleRecords(records, local []string) []dcStale {
	have := map[string]bool{}
	for _, l := range local {
		if p := net.ParseIP(strings.TrimSpace(l)); p != nil {
			have[p.String()] = true
		}
	}
	var out []dcStale
	seen := map[string]bool{}
	for _, r := range records {
		p := net.ParseIP(strings.TrimSpace(r))
		if p == nil || p.To4() == nil || seen[p.String()] {
			continue
		}
		seen[p.String()] = true
		switch {
		case dcIsAPIPA(r):
			out = append(out, dcStale{IP: p.String(), Why: "an automatic (APIPA) address"})
		case len(have) > 0 && !have[p.String()] && !p.IsLoopback():
			out = append(out, dcStale{IP: p.String(), Why: "not an address of any adapter of this server"})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

// dcStaleText names the records and how to remove each by hand.
func dcStaleText(name, zone string, stale []dcStale) string {
	var parts, cmds []string
	short := strings.ToLower(acShort(name))
	for _, s := range stale {
		parts = append(parts, s.IP+" ("+s.Why+")")
		cmds = append(cmds, "dnscmd /recorddelete "+orText(zone, "<zone>")+" "+short+" A "+s.IP+" /f")
	}
	return strings.Join(parts, ", ") + ". To remove by hand on a DNS server of the domain: " + strings.Join(cmds, "; ") + "."
}

// dcHostText is "NAME (addr, addr)".
func dcHostText(hosts []dcmHost) string {
	var out []string
	for _, h := range hosts {
		if len(h.Addrs) > 0 {
			out = append(out, h.Name+" ("+strings.Join(h.Addrs, ", ")+")")
		} else {
			out = append(out, h.Name)
		}
	}
	return strings.Join(out, ", ")
}

// dcOtherHosts are the domain's other DCs with addresses where DNS gave
// them, falling back to the names alone.
func dcOtherHosts(f *lrFacts) []dcmHost {
	if f == nil || f.DC == nil {
		return nil
	}
	var out []dcmHost
	for _, n := range lrOtherDCs(f) {
		h := dcmHost{Name: n}
		for _, x := range f.DC.DCHosts {
			if strings.EqualFold(strings.TrimSuffix(x.Name, "."), n) {
				h.Addrs = x.Addrs
			}
		}
		out = append(out, h)
	}
	return out
}

// dcSyncChecks are the readiness rows rule 302 adds to a DC: how SYSVOL
// comes back on the moved DC and its name's stale DNS records.
func dcSyncChecks(in lrInput, f *lrFacts) []rdyCheck {
	dc := f.DC
	if dc == nil {
		return nil
	}
	var out []rdyCheck
	c := rdyCheck{ID: "role-dc-sysvolsync", Title: "SYSVOL on the moved DC"}
	others := dcOtherHosts(f)
	auth := !in.SysvolAuthOff
	switch {
	case !dc.DCsRead:
		c.Status, c.Detail, c.Fix, c.Action = rdyUnknown, "Whether other domain controllers exist could not be read"+lrWhy(dc.DCsErr)+", so it is not known how SYSVOL comes back on the moved DC.", "Check again.", "rolecheck"
	case len(others) > 0:
		c.Status = rdyPass
		c.Detail = "DFS Replication keeps its own database in System Volume Information, which is not copied, so the moved DC syncs SYSVOL non-authoritatively from a partner (" + dcHostText(others) + ") after it starts: it logs DFS Replication event 4614 (waiting), then 4604 when it is done. The after-cutover checks show when that happened. Nothing is made authoritative."
	case auth:
		c.Status = rdyPass
		c.Title = "Make SYSVOL authoritative on the moved server (only DC): on"
		c.Detail = "This is the domain's only DC, so no partner can give the moved DC its SYSVOL and DFS Replication would wait for one forever (event 4614 without 4604; SYSVOL and NETLOGON stay unshared and policies stop). At its first start the moved server checks again that it is the only DC and, only when DFS Replication is waiting like that, runs Microsoft's authoritative SYSVOL restore for a single DC: msDFSR-Enabled=FALSE and msDFSR-Options=1 on its SYSVOL subscription, a DFS Replication poll, msDFSR-Enabled=TRUE, another poll, then it waits for event 4602. Built-in tools only, logged in DC-Move.log on the moved server. If another DC exists at that time it does nothing."
		c.Fix, c.Action = "Turn it off (then make SYSVOL authoritative yourself after the move).", "dcsysvoloff"
	default:
		c.Status = rdyWarn
		c.Title = "Make SYSVOL authoritative on the moved server (only DC): off"
		c.Detail = "This is the domain's only DC. With the automatic step off, DFS Replication on the moved DC waits for a partner that does not exist (event 4614), so SYSVOL and NETLOGON are not shared and Group Policy stops until you make SYSVOL authoritative by hand."
		c.Fix, c.Action = "Turn it on.", "dcsysvolon"
	}
	out = append(out, c)
	c = rdyCheck{ID: "role-dc-dnsself", Title: "DNS records of this server's name"}
	stale := dcStaleRecords(dc.SelfRecords, dc.Local)
	switch {
	case !dc.SelfRead:
		c.Status, c.Detail, c.Fix, c.Action = rdyUnknown, "The A records of "+orText(dc.SelfName, f.Computer)+" could not be read"+lrWhy(dc.SelfErr)+".", "Check again.", "rolecheck"
	case len(stale) > 0:
		c.Status = rdyWarn
		c.Detail = "DNS gives " + orText(dc.SelfName, f.Computer) + " addresses clients and partner DCs may try instead of the real one: " + dcStaleText(orText(dc.SelfName, f.Computer), dc.Domain, stale) + " The after-cutover checks look again and offer to remove them."
		c.Fix = "Remove them now on a DNS server of the domain, or after the cutover."
	default:
		c.Status, c.Detail = rdyPass, "DNS gives "+orText(dc.SelfName, f.Computer)+" only this server's own addresses ("+orText(strings.Join(dc.SelfRecords, ", "), "none")+"), and no automatic (169.254) address."
	}
	out = append(out, c)
	if p, ok := dcPartnerReady(dc); ok {
		out = append(out, p)
	}
	return out
}

// dcFSMOText says which FSMO roles are known: the PDC emulator from DNS.
func dcFSMOText(f *lrFacts) string {
	if f == nil || f.DC == nil || f.DC.PDC == "" {
		return " The FSMO role holders are not readable without a directory query; netdom query fsmo on any DC lists them."
	}
	if acShort(f.DC.PDC) == acShort(f.Computer) {
		return " This DC holds the PDC emulator role (from DNS); it keeps it after the move, since the moved DC has the same database. netdom query fsmo lists the other four roles."
	}
	return " The PDC emulator is " + strings.TrimSuffix(f.DC.PDC, ".") + " (from DNS); netdom query fsmo lists the other four roles."
}

// dcAfter is the after-cutover rows rule 302 adds for a moved DC.
func dcAfter(before, after *lrFacts) []acCheck {
	var out []acCheck
	add := func(id, name, result, evidence, fix string) {
		out = append(out, acCheck{ID: "role:" + id, Area: "roles", Name: name, Result: result, Evidence: evidence, Fix: fix})
	}
	if after == nil || after.DC == nil {
		return nil
	}
	dc := after.DC
	if dc.NetSharesRead {
		var missing []string
		for _, n := range []string{"SYSVOL", "NETLOGON"} {
			if !lrContains(dc.NetShares, n) {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			add("dc-netshare", "SYSVOL and NETLOGON shared now", "fail", "The Server service does not share "+strings.Join(missing, " or ")+" on the moved DC (NetShareEnum), so computers get no logon scripts or Group Policy. This follows SYSVOL's state below.", "")
		} else {
			add("dc-netshare", "SYSVOL and NETLOGON shared now", "pass", "The Server service shares both (NetShareEnum).", "")
		}
	}
	sole := before != nil && before.DC != nil && before.DC.DCsRead && len(lrOtherDCs(before)) == 0
	h := dc.Move
	if h == nil && !dc.NetSharesRead {
		// An agent older than rule 302 reads none of this.
	} else if h == nil {
		add("dc-move", "Moved DC's own report", "warn", "The moved DC has not written its report yet (DC-Move\\dc-health.json under ProgramData). Its first-start step writes it within about 20 minutes of the start; choose Check again then. A DC copied by an older version has no such step.", "")
	} else {
		if h.OthersRead {
			sole = len(h.Others) == 0
		}
		state, at := dcSysvolState(h.Events)
		when := ""
		if !at.IsZero() {
			when = " at " + uiWhen(at)
		}
		switch {
		case state == "ready":
			ev := "4604 (initial replication from a partner finished)"
			for _, e := range h.Events {
				if e.ID == 4602 && dcEventTime(e.Time).Equal(at) {
					ev = "4602 (SYSVOL made authoritative)"
				}
			}
			add("dc-dfsr", "SYSVOL initialized (DFS Replication)", "pass", "DFS Replication logged "+ev+when+".", "")
		case state == "waiting" && sole:
			msg := "DFS Replication logged 4614" + when + " (waiting for initial replication) and nothing after it. This is the only DC, so no partner will ever answer: SYSVOL must be made authoritative."
			if h.Auth.State != "" {
				msg += " The automatic step: " + h.Auth.State + orText(" ("+strings.TrimSuffix(h.Auth.Message, ".")+")", "") + "."
			}
			add("dc-dfsr", "SYSVOL initialized (DFS Replication)", "fail", msg+" Make SYSVOL authoritative runs the same steps now on the moved DC (through PowerShell remoting with this console's Windows account).", "dcsysvol")
		case state == "waiting":
			add("dc-dfsr", "SYSVOL initialized (DFS Replication)", "warn", "DFS Replication logged 4614"+when+" and waits for initial replication from a partner ("+lrList(h.Others)+"). It logs 4604 when done; check the moved DC can reach its partners (DNS, firewall, time) if it takes more than an hour. Never make SYSVOL authoritative while other DCs exist.", "")
		default:
			add("dc-dfsr", "SYSVOL initialized (DFS Replication)", "warn", "No DFS Replication event 4604, 4602 or 4614 since the moved DC started. SYSVOL may still be starting; choose Check again in a few minutes.", "")
		}
		if ok, old, now, t := dcInvocationChange(h.Events); ok {
			ev := "Directory Service event 1109"
			if !t.IsZero() {
				ev += " at " + uiWhen(t)
			}
			if old != "" {
				ev += ": invocation ID " + old + " became " + now
			}
			add("dc-invocation", "Started as a restored DC (new invocation ID)", "pass", ev+", so its partners replicate back what it lacked (no USN rollback).", "")
		} else if dc.Restored || h.RestoredFlag {
			add("dc-invocation", "Started as a restored DC (new invocation ID)", "warn", "\""+dcRestoredValue+"\" is still set, so the directory has not started as a restored DC yet. Check that NTDS runs on the moved DC.", "")
		} else {
			add("dc-invocation", "Started as a restored DC (new invocation ID)", "warn", "No Directory Service event 1109 since the start, so it is not proven the invocation ID changed. Never start the old DC again; if it is a copy made by an older version, check repadmin /showrepl for USN rollback (event 2095).", "")
		}
		if sole && strings.TrimSpace(h.ReplSummary) == "" {
			add("dc-repl", "Directory replication", "pass", "The only DC of the domain: nothing to replicate with.", "")
		} else if strings.TrimSpace(h.ReplSummary) == "" {
			add("dc-repl", "Directory replication", "warn", "repadmin /replsummary gave nothing on the moved DC (the tool may be missing).", "")
		} else {
			s := dcParseReplSummary(h.ReplSummary)
			switch {
			case len(s.Source)+len(s.Destination) == 0 && len(s.OpErrors) == 0:
				add("dc-repl", "Directory replication", "warn", "repadmin /replsummary's output could not be read: "+dcFirstLines(h.ReplSummary, 3), "")
			case s.Fails > 0 || len(s.OpErrors) > 0:
				var bad []string
				for _, r := range append(append([]dcReplRow{}, s.Source...), s.Destination...) {
					if r.Fails > 0 {
						bad = append(bad, fmt.Sprintf("%s %d of %d failed%s", r.DC, r.Fails, r.Total, orText(" ("+r.Error+")", "")))
					}
				}
				bad = append(bad, s.OpErrors...)
				add("dc-repl", "Directory replication", "fail", "repadmin /replsummary on the moved DC: "+strings.Join(bad, "; ")+". Largest delta "+orText(s.LargestRaw, "unknown")+".", "")
			default:
				add("dc-repl", "Directory replication", "pass", fmt.Sprintf("repadmin /replsummary on the moved DC: 0 of %d failed; largest delta %s.", s.Total, orText(s.LargestRaw, "none")), "")
			}
		}
		if strings.TrimSpace(h.Dcdiag) != "" {
			tests := dcParseDcdiag(h.Dcdiag)
			var failed, keyFailed, passed []string
			for _, t := range tests {
				name := t.Test
				switch {
				case t.Passed:
					passed = append(passed, name)
				case dcDiagKey[strings.ToLower(name)]:
					keyFailed = append(keyFailed, name)
				default:
					failed = append(failed, name)
				}
			}
			switch {
			case len(tests) == 0:
				add("dc-dcdiag", "dcdiag", "warn", "dcdiag's output could not be read: "+dcFirstLines(h.Dcdiag, 3), "")
			case len(keyFailed) > 0:
				add("dc-dcdiag", "dcdiag", "fail", "Failed: "+strings.Join(append(keyFailed, failed...), ", ")+fmt.Sprintf(". Passed %d.", len(passed))+" Run dcdiag /v on the moved DC for the details.", "")
			case len(failed) > 0:
				add("dc-dcdiag", "dcdiag", "warn", "Failed: "+strings.Join(failed, ", ")+fmt.Sprintf(". Passed %d, including every test the DC needs to serve the domain.", len(passed)), "")
			default:
				add("dc-dcdiag", "dcdiag", "pass", fmt.Sprintf("All %d tests passed (%s).", len(passed), strings.Join(passed, ", ")), "")
			}
		}
	}
	if dc.SelfRead {
		stale := dcStaleRecords(dc.SelfRecords, dc.Local)
		name := orText(dc.SelfName, after.Computer)
		if len(stale) > 0 {
			add("dc-dnsself", "No old or automatic addresses in DNS", "fail", "DNS still gives "+name+": "+dcStaleText(name, dc.Domain, stale)+" Remove them removes exactly these A records on the moved DC's DNS server.", "dcdns")
		} else {
			add("dc-dnsself", "No old or automatic addresses in DNS", "pass", "DNS gives "+name+" only its own addresses ("+orText(strings.Join(dc.SelfRecords, ", "), "none")+").", "")
		}
	}
	if p, ok := dcPartnerAfter(dc); ok {
		out = append(out, p)
	}
	return out
}

// dcFirstLines is the first n non-empty lines, for evidence.
func dcFirstLines(text string, n int) string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
		if len(out) == n {
			break
		}
	}
	return strings.Join(out, " / ")
}

// dcDNSRemovals are the Update-CutoverDns changes that remove the stale A
// records of a moved DC's name.
func dcDNSRemovals(f *lrFacts) []cxDNSChange {
	if f == nil || f.DC == nil || !f.DC.SelfRead || f.DC.Domain == "" {
		return nil
	}
	var out []cxDNSChange
	for _, s := range dcStaleRecords(f.DC.SelfRecords, f.DC.Local) {
		out = append(out, cxDNSChange{Op: "remove", Type: "A", Zone: f.DC.Domain, Name: strings.ToLower(acShort(f.Computer)), Data: s.IP})
	}
	return out
}

// dcSoleFor says whether a job's DC is the domain's only one, from the
// last reading (false when not a DC or not known).
func dcSoleFor(f *lrFacts) bool {
	return f != nil && f.DC != nil && f.DC.DCsRead && len(lrOtherDCs(f)) == 0
}
