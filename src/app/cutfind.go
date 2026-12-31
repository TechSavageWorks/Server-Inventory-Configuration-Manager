package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Issues found during a cutover are resolved in real time (rule 299,
// 2026-12-16, DEPOTMAINNEW: the cutover failed verification a second time
// because an Acronis agent log rotated mid-check; James: "I need to be able
// to get past issues like this in real time, and if needed have the option
// to force the cutover to continue when small discrepancies like this
// exist"). A step or part that finds problems pauses the cutover ("needs
// you") instead of failing it, with every finding listed and classified:
// blocking findings can never be overridden; minor findings can be accepted
// with Continue anyway, which is recorded as an accepted discrepancy. This
// file is the one model every cutover uses (the live target move, the
// agent's own final round and the VM plans' verified final round).

// Severities.
const (
	cfBlocking = "blocking"
	cfMinor    = "minor"
)

// Fix and action IDs. The pause-level actions are what the API accepts.
const (
	cfActRetry       = "retry-part"
	cfActContinue    = "continue-anyway"
	cfActStopService = "stop-service-and-retry"
	cfActRollBack    = "roll-back"
)

// cfStateNeedsYou is a step's state while the cutover waits for a person.
const cfStateNeedsYou = "needs-you"

// cfMaxFindings is how many findings one part lists; beyond it the part
// gets one blocking finding (too many differences to accept one by one).
const cfMaxFindings = 200

// cutFileFacts is one side of a file finding.
type cutFileFacts struct {
	Exists   bool      `json:"exists"`
	Size     int64     `json:"size,omitempty"`
	Modified time.Time `json:"modified,omitempty"`
}

// cutFix is a button a finding offers.
type cutFix struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Service string `json:"service,omitempty"`
}

// cutFinding is one problem a cutover step or part found.
type cutFinding struct {
	ID       string `json:"id"`
	Part     string `json:"part"`     // copy:D, permissions:D, shares, round, vm-round, ...
	Severity string `json:"severity"` // blocking or minor
	// Kind: changed, vanished, new, notcopied, acl, rootacl, type, read,
	// share-resolve, share-missing, drive, disk, check, many.
	Kind     string        `json:"kind"`
	Title    string        `json:"title"`
	Detail   string        `json:"detail,omitempty"`
	Path     string        `json:"path,omitempty"`
	Old      *cutFileFacts `json:"old,omitempty"` // the old server's side
	New      *cutFileFacts `json:"new,omitempty"` // the copy
	Owner    string        `json:"owner,omitempty"`
	Why      string        `json:"why,omitempty"` // why this severity
	Evidence string        `json:"evidence,omitempty"`
	Fixes    []cutFix      `json:"fixes,omitempty"`
}

// cutPause is a cutover waiting for a person at one part of one step.
type cutPause struct {
	Step     string       `json:"step"`
	Part     string       `json:"part"`
	Title    string       `json:"title"`
	Summary  string       `json:"summary"`
	At       time.Time    `json:"at"`
	Findings []cutFinding `json:"findings"`
	// CanContinue: every finding is minor, so Continue anyway is offered.
	CanContinue bool `json:"canContinue"`
	// Services lists the running services the findings name, for Stop the
	// service and retry.
	Services []string `json:"services,omitempty"`
	// OffWait is a shutdown that takes long (rule 305): what still
	// answers, since when, and the ways to turn the old server off.
	OffWait *lcOffWaitInfo `json:"offWait,omitempty"`
}

// cutAccepted is one accepted finding as the record keeps it.
type cutAccepted struct {
	ID     string `json:"id"`
	Part   string `json:"part"`
	Title  string `json:"title"`
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// cutOverride is one Continue anyway: who, from which console, when, and
// exactly what was accepted.
type cutOverride struct {
	At       time.Time     `json:"at"`
	By       string        `json:"by"`
	Console  string        `json:"console,omitempty"`
	Step     string        `json:"step"`
	Part     string        `json:"part"`
	Accepted []cutAccepted `json:"accepted"`
}

// cutNeedsYou is the error a step returns to pause the cutover.
type cutNeedsYou struct {
	Part     string
	Summary  string
	Findings []cutFinding
	// OffWait: the shutdown wait of rule 305 (its summary is kept).
	OffWait *lcOffWaitInfo
}

func (e *cutNeedsYou) Error() string { return e.Summary }

// cfAsNeedsYou unwraps a pause.
func cfAsNeedsYou(err error) (*cutNeedsYou, bool) {
	var n *cutNeedsYou
	if errors.As(err, &n) && n != nil && len(n.Findings) > 0 {
		return n, true
	}
	return nil, false
}

// cfID gives a finding a stable ID from what it is about, so the same
// difference found again after a retry keeps its ID.
func cfID(part, kind, path, title string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(part + "\x00" + kind + "\x00" + path + "\x00" + title)))
	return hex.EncodeToString(sum[:8])
}

// cfOwner is a program known to write files on a running server.
type cfOwner struct {
	match   func(p string) bool
	service string
	label   string
	// noise: logs, temp files and agents' own files; critical: a
	// database whose files must be copied consistent.
	noise, critical bool
}

func cfHas(sub string) func(string) bool {
	return func(p string) bool { return strings.Contains(p, sub) }
}

func cfExt(exts ...string) func(string) bool {
	return func(p string) bool {
		for _, e := range exts {
			if strings.HasSuffix(p, e) {
				return true
			}
		}
		return false
	}
}

// cfOwners is checked in order; paths are lower case with backslashes.
var cfOwners = []cfOwner{
	{match: cfHas(`\windows\ntds\`), service: "NTDS", label: "the Active Directory database", critical: true},
	{match: cfHas(`\windows\sysvol\`), service: "DFSR", label: "SYSVOL", critical: true},
	{match: cfHas(`\windows\sysvol_dfsr\`), service: "DFSR", label: "SYSVOL", critical: true},
	{match: cfExt(".mdf", ".ndf", ".ldf"), service: "MSSQLSERVER", label: "a SQL Server database", critical: true},
	{match: func(p string) bool { return strings.HasSuffix(p, ".edb") && strings.Contains(p, `exchange`) }, service: "MSExchangeIS", label: "an Exchange database", critical: true},
	{match: cfHas(`\system32\dhcp\`), service: "DHCPServer", label: "the DHCP database", critical: true},
	{match: cfHas(`\system32\certlog\`), service: "CertSvc", label: "the certificate authority database", critical: true},
	{match: cfHas(`\acronis\`), service: "MMS", label: "the Acronis backup agent", noise: true},
	{match: cfHas(`\veeam\`), service: "VeeamEndpointBackupSvc", label: "the Veeam backup agent", noise: true},
	{match: cfHas(`\windows defender\`), service: "WinDefend", label: "Microsoft Defender", noise: true},
	{match: cfHas(`\sophos\`), label: "Sophos antivirus", noise: true},
	{match: cfHas(`\symantec`), label: "Symantec antivirus", noise: true},
	{match: cfHas(`\mcafee\`), label: "McAfee antivirus", noise: true},
	{match: cfHas(`\trend micro\`), label: "Trend Micro antivirus", noise: true},
	{match: cfHas(`\crowdstrike\`), label: "CrowdStrike", noise: true},
	{match: cfHas(`\sentinelone\`), label: "SentinelOne", noise: true},
	{match: cfHas(`\system32\winevt\logs\`), service: "EventLog", label: "the Windows event log", noise: true},
	{match: cfHas(`\microsoft\search\`), service: "WSearch", label: "Windows Search", noise: true},
	{match: cfHas(`\softwaredistribution\`), service: "wuauserv", label: "Windows Update", noise: true},
	{match: cfHas(`\inetpub\logs\`), service: "W3SVC", label: "the IIS logs", noise: true},
	{match: cfHas(`\system32\logfiles\`), label: "Windows log files", noise: true},
	{match: cfHas(`\windows\prefetch\`), label: "Windows prefetch", noise: true},
	{match: cfHas(`\windows\temp\`), label: "Windows temporary files", noise: true},
	{match: cfHas(`\windows\logs\`), label: "Windows logs", noise: true},
}

// cfNoiseNames are folders and extensions of logs and temporary files.
func cfNoise(p string) bool {
	for _, part := range []string{`\temp\`, `\tmp\`, `\logs\`, `\log\`, `\cache\`, `\$recycle.bin\`} {
		if strings.Contains(p, part) {
			return true
		}
	}
	for _, ext := range []string{".log", ".tmp", ".temp", ".etl", ".bak~", ".lock", ".lck"} {
		if strings.HasSuffix(p, ext) {
			return true
		}
	}
	return false
}

// cfNorm makes a path comparable: lower case, backslashes, leading slash.
func cfNorm(path string) string {
	p := strings.ToLower(strings.ReplaceAll(path, "/", `\`))
	if len(p) >= 2 && p[1] == ':' {
		p = p[2:]
	}
	if !strings.HasPrefix(p, `\`) {
		p = `\` + p
	}
	return p
}

// cfInList says whether a service is in a list, ignoring case.
func cfInList(name string, list []string) bool {
	for _, n := range list {
		if strings.EqualFold(strings.TrimSpace(n), name) {
			return true
		}
	}
	return false
}

// cfClassify sets a file finding's severity, owner, why and fixes from what
// it is about, the services the cutover stopped (stopped) and the services
// that run on the old server now (running, lower-case names; nil unknown).
// Blocking: a database that must be consistent, a file of a stopped
// service, a file that was not copied at all or a different type, and
// permissions on a drive or share root. Minor: a file that changed, vanished
// or appeared during the check written by a program that is not stopped
// (logs, temporary files, backup and antivirus agents), and permissions on
// an item below the root.
func cfClassify(f *cutFinding, stopped []string, running map[string]bool) {
	p := cfNorm(f.Path)
	var owner *cfOwner
	for i := range cfOwners {
		if cfOwners[i].match(p) {
			owner = &cfOwners[i]
			break
		}
	}
	if owner != nil && owner.service != "" {
		f.Owner = owner.service
	}
	label := ""
	if owner != nil {
		label = owner.label
	}
	switch {
	case owner != nil && owner.critical:
		f.Severity, f.Why = cfBlocking, "It belongs to "+label+", which must be copied complete and consistent."
	case owner != nil && owner.service != "" && cfInList(owner.service, stopped):
		f.Severity, f.Why = cfBlocking, "It belongs to "+owner.service+", a service the cutover stopped: its files must be copied complete."
	case f.Kind == "notcopied" && owner == nil && !cfNoise(p):
		f.Severity, f.Why = cfBlocking, "The file was not copied, and nothing shows it is only a log or temporary file."
	case f.Kind == "type":
		f.Severity, f.Why = cfBlocking, "The copy holds a different kind of item (file, folder or link) than the old server."
	case f.Kind == "rootacl":
		f.Severity, f.Why = cfBlocking, "The permissions of a drive or share's top folder decide who can reach everything under it."
	case f.Kind == "read":
		f.Severity, f.Why = cfBlocking, "The item could not be read, so it is not known whether the copy matches."
	case owner != nil && owner.noise:
		f.Severity, f.Why = cfMinor, "It belongs to "+label+", which keeps running during the cutover; its own files change all the time."
	case cfNoise(p):
		f.Severity, f.Why = cfMinor, "It is a log or temporary file, written by a program that is not in the stop list."
	case f.Kind == "acl":
		f.Severity, f.Why = cfMinor, "Only this item's permissions differ, below the drive's top folder."
	case f.Kind == "changed" || f.Kind == "vanished" || f.Kind == "new":
		f.Severity, f.Why = cfMinor, "It changed during the check while every stopped service stayed stopped, so a program that is not in the stop list wrote it."
	default:
		f.Severity, f.Why = cfBlocking, "It could not be shown to be harmless."
	}
	f.Fixes = nil
	if owner != nil && owner.service != "" && !owner.critical && !cfInList(owner.service, stopped) && (running == nil || running[strings.ToLower(owner.service)]) {
		f.Fixes = append(f.Fixes, cutFix{ID: cfActStopService, Label: "Stop " + owner.service + " and retry", Service: owner.service})
	}
}

// cfGone says whether an item is on neither server any more: then nothing is
// missing from the copy, and nobody could fix it (rule 677). A side that could
// not be read (nil) may still hold it.
func cfGone(rel string, old, copy *cutFileFacts) bool {
	return rel != "" && old != nil && !old.Exists && copy != nil && !copy.Exists
}

// cfFinding builds a classified file finding.
func cfFinding(part, kind, path, detail string, old, copy *cutFileFacts, stopped []string, running map[string]bool) cutFinding {
	f := cutFinding{Part: part, Kind: kind, Path: path, Detail: detail, Old: old, New: copy}
	f.Title = cfKindTitle(kind, path)
	cfClassify(&f, stopped, running)
	f.ID = cfID(part, kind, path, "")
	return f
}

// cfKindTitle says in plain words what a finding is about.
func cfKindTitle(kind, path string) string {
	switch kind {
	case "changed":
		return "Changed on the old server during the check: " + path
	case "vanished":
		return "Removed on the old server during the check: " + path
	case "new":
		return "Created on the old server after the copy: " + path
	case "notcopied":
		return "Not copied: " + path
	case "acl", "rootacl":
		return "Permissions differ: " + path
	case "type":
		return "Different kind of item: " + path
	case "read":
		return "Could not be read: " + path
	}
	return path
}

// cfBlockingFinding is a finding that is never overridable, for a part
// that failed as a whole (a drive that did not copy, a swap check, a disk
// that did not verify).
func cfBlockingFinding(part, kind, title, detail string) cutFinding {
	return cutFinding{ID: cfID(part, kind, "", title), Part: part, Kind: kind, Severity: cfBlocking, Title: title, Detail: detail, Why: "This cannot be accepted: the cutover would go on with an incomplete or unverified copy."}
}

// cfCap keeps a part's list to cfMaxFindings: beyond it one blocking
// finding says how many there were.
func cfCap(part string, list []cutFinding) []cutFinding {
	if len(list) <= cfMaxFindings {
		return list
	}
	n := len(list)
	out := append([]cutFinding(nil), list[:cfMaxFindings]...)
	return append(out, cfBlockingFinding(part, "many", fmt.Sprintf("%d differences in this part", n), "Too many differences to accept one by one. Find what still writes to the old server (a service that is not in the stop list), stop it, then retry this part."))
}

// cfNewPause builds the pause of a part from its findings.
func cfNewPause(step, part, title string, findings []cutFinding, at time.Time) *cutPause {
	p := &cutPause{Step: step, Part: part, Title: title, At: at.UTC(), Findings: append([]cutFinding(nil), findings...), CanContinue: len(findings) > 0}
	blocking, minor := 0, 0
	seen := map[string]bool{}
	for _, f := range findings {
		if f.Severity == cfBlocking {
			blocking++
			p.CanContinue = false
		} else {
			minor++
		}
		for _, fx := range f.Fixes {
			if fx.ID == cfActStopService && fx.Service != "" && !seen[strings.ToLower(fx.Service)] {
				seen[strings.ToLower(fx.Service)] = true
				p.Services = append(p.Services, fx.Service)
			}
		}
	}
	sort.Strings(p.Services)
	p.Summary = cfSummary(title, blocking, minor)
	return p
}

// cfSummary says what the pause needs, in plain words.
func cfSummary(title string, blocking, minor int) string {
	plural := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	lead := "The cutover is waiting for you at \"" + title + "\": "
	switch {
	case blocking > 0 && minor > 0:
		return lead + plural(blocking, "problem must be fixed", "problems must be fixed") + " and " + plural(minor, "small difference", "small differences") + " can be accepted. The old server's services stay stopped. Fix it and choose Retry this part, or Roll back."
	case blocking > 0:
		return lead + plural(blocking, "problem must be fixed", "problems must be fixed") + ". The old server's services stay stopped. Fix it and choose Retry this part, or Roll back."
	default:
		return lead + plural(minor, "small difference was found", "small differences were found") + ". The old server's services stay stopped. Retry this part, stop what writes the files and retry, or Continue anyway to accept them."
	}
}

// cfValidateAccept checks a Continue anyway request against the pause:
// the cutover must be paused at that part, every finding of the pause must
// be minor (a blocking finding is never overridden, whatever the request
// says), and the IDs must be exactly the pause's findings, so the person
// accepted what the list shows now. It returns what is accepted.
func cfValidateAccept(p *cutPause, part string, ids []string) ([]cutAccepted, error) {
	if p == nil {
		return nil, errors.New("The cutover is not waiting for you, so there is nothing to accept.")
	}
	if part != "" && !strings.EqualFold(part, p.Part) {
		return nil, errors.New("The cutover is waiting at another part now. Look at the list again.")
	}
	for _, f := range p.Findings {
		if f.Severity != cfMinor {
			return nil, errors.New("A problem that must be fixed is in the list: it cannot be accepted. Fix it and choose Retry this part, or Roll back.")
		}
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	if len(want) != len(p.Findings) {
		return nil, errors.New("The list of differences changed. Look at the list again before you accept it.")
	}
	var out []cutAccepted
	for _, f := range p.Findings {
		if !want[f.ID] {
			return nil, errors.New("The list of differences changed. Look at the list again before you accept it.")
		}
		out = append(out, cutAccepted{ID: f.ID, Part: f.Part, Title: f.Title, Path: f.Path, Detail: f.Detail})
	}
	if len(out) == 0 {
		return nil, errors.New("There is nothing to accept.")
	}
	return out, nil
}

// cfValidateStopService checks a Stop the service and retry request: the
// service must be one the pause names, and never one the app protects.
func cfValidateStopService(p *cutPause, service string) error {
	if p == nil {
		return errors.New("The cutover is not waiting for you.")
	}
	if replServiceBlock(service) != "" {
		return errors.New("That service cannot be stopped by the cutover.")
	}
	for _, s := range p.Services {
		if strings.EqualFold(s, service) {
			return nil
		}
	}
	return errors.New("That service is not one the findings name. Look at the list again.")
}

// cfAcceptedIDs lists every finding ID the overrides accepted, per part.
func cfAcceptedIDs(overrides []cutOverride) map[string]bool {
	out := map[string]bool{}
	for _, o := range overrides {
		for _, a := range o.Accepted {
			out[a.ID] = true
		}
	}
	return out
}

// cfAllAccepted says whether every finding of a list was accepted before,
// so a retry that finds exactly the accepted differences goes on.
func cfAllAccepted(findings []cutFinding, accepted map[string]bool) bool {
	if len(findings) == 0 {
		return true
	}
	for _, f := range findings {
		if f.Severity != cfMinor || !accepted[f.ID] {
			return false
		}
	}
	return true
}

// cfOverrideText is the record's one-line account of an override, for the
// job log, history and the after-cutover report.
func cfOverrideText(o cutOverride) string {
	who := vmNonEmpty(o.By, "someone")
	if o.Console != "" && !strings.EqualFold(o.Console, o.By) {
		who += " on " + o.Console
	}
	var items []string
	for i, a := range o.Accepted {
		if i == 5 {
			items = append(items, fmt.Sprintf("and %d more", len(o.Accepted)-5))
			break
		}
		items = append(items, vmNonEmpty(a.Path, a.Title))
	}
	return fmt.Sprintf("Accepted discrepancy at %s by %s (%s): %d difference(s) accepted with Continue anyway: %s.", o.At.UTC().Format(time.RFC3339), who, o.Part, len(o.Accepted), strings.Join(items, "; "))
}
