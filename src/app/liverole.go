package main

// Role-aware live cutover (AGENTS.md rule 298, 2026-12-16, James: "in the
// future any kind of server must be able to live replicate and cut over
// correctly, including file servers, DCs, SQL servers, ETC").
//
// The replication agent reads its own server's roles with built-in reads
// only (registry, the service manager, file attributes and permissions,
// the IIS settings file, the certificate store and DNS through Windows'
// own resolver; never PowerShell, WMI command lines or AD tools, rule 35)
// and answers `role-evidence`. Before a cutover the console turns that into
// readiness checks per role (lrReadiness), adds the services a role needs
// stopped for a consistent final copy to the job's stop list (lrStopsFor,
// shown and changeable), checks again at the start of the cutover and right
// before the old server is shut down (lrGate), and after the switch proves
// each role works on the moved server, never the old one (lrAfter, only
// when acIdentity says "moved"). This file is untagged so go test covers
// every rule on any platform.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// lrFreshFor is how old the role facts may be before readiness reads
	// them again in the background.
	lrFreshFor = 15 * time.Minute
	// lrCapability is the agent capability that answers role-evidence and
	// may stop a domain controller's directory services at a cutover.
	lrCapability = "role-evidence"
)

// lrService is one role service as the agent read it.
type lrService struct {
	Name    string `json:"name"`
	State   string `json:"state"` // Running, Stopped, ...
	Start   string `json:"start"` // Automatic, Manual, Disabled, ...
	Account string `json:"account,omitempty"`
}

// lrShare is one shared folder (hidden ones included; Windows' own
// administrative shares are not stored and never listed).
type lrShare struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// ShareACL and RootACL are short fingerprints of the share's
	// permissions and of its top folder's permissions; "" was not read,
	// "default" is a share with Windows' default permissions.
	ShareACL string `json:"shareAcl,omitempty"`
	RootACL  string `json:"rootAcl,omitempty"`
	// Link is true when the top folder is a junction, link or mount point.
	Link bool `json:"link,omitempty"`
}

// lrLink is one folder that must stay a link (SYSVOL's junctions).
type lrLink struct {
	Path string `json:"path"`
	Link bool   `json:"link"`
}

// lrDC is what a domain controller reports about itself.
type lrDC struct {
	Domain         string   `json:"domain,omitempty"`
	SysvolReady    bool     `json:"sysvolReady"`
	NotWritable    bool     `json:"notWritable,omitempty"` // USN rollback quarantine
	Restored       bool     `json:"restored,omitempty"`    // "Database restored from backup" is set
	SafeBoot       bool     `json:"safeBoot,omitempty"`    // started in safe mode or DSRM
	Database       string   `json:"database,omitempty"`
	SysvolRoot     string   `json:"sysvolRoot,omitempty"`
	Junctions      []lrLink `json:"junctions,omitempty"`
	Replication    string   `json:"replication,omitempty"` // DFSR, FRS, unknown
	DCs            []string `json:"dcs,omitempty"`         // DNS names DNS lists for the domain's DCs
	DCsRead        bool     `json:"dcsRead,omitempty"`
	DCsErr         string   `json:"dcsErr,omitempty"`
	TimeType       string   `json:"timeType,omitempty"` // NT5DS, NTP, NoSync, AllSync
	TimeServer     string   `json:"timeServer,omitempty"`
	VMICTime       bool     `json:"vmicTime,omitempty"` // the hypervisor's time provider is on
	SharesSysvol   bool     `json:"sharesSysvol"`
	SharesNetlogon bool     `json:"sharesNetlogon"`
	// Rule 302: the other DCs with their addresses and the PDC emulator
	// from DNS; the A records of this server's own name against its own
	// adapter addresses; SYSVOL and NETLOGON as the Server service shares
	// them now (NetShareGetInfo); and the moved DC's own report.
	DCHosts       []dcmHost  `json:"dcHosts,omitempty"`
	PDC           string     `json:"pdc,omitempty"`
	SelfName      string     `json:"selfName,omitempty"`
	SelfRecords   []string   `json:"selfRecords,omitempty"`
	SelfRead      bool       `json:"selfRead,omitempty"`
	SelfErr       string     `json:"selfErr,omitempty"`
	Local         []string   `json:"localAddrs,omitempty"`
	NetShares     []string   `json:"netShares,omitempty"`
	NetSharesRead bool       `json:"netSharesRead,omitempty"`
	Move          *dcmHealth `json:"move,omitempty"`
	// Rule 359: the other DCs' SYSVOL replication service, read by the
	// console (not the agent) with its own Windows sign-in.
	Partners     []dcPartner `json:"partners,omitempty"`
	PartnersRead bool        `json:"partnersRead,omitempty"`
}

// lrSQL is one SQL Server instance.
type lrSQL struct {
	Name    string   `json:"name"`    // MSSQLSERVER or the instance name
	Service string   `json:"service"` // MSSQLSERVER or MSSQL$NAME
	Agent   string   `json:"agent,omitempty"`
	Account string   `json:"account,omitempty"`
	Paths   []string `json:"paths,omitempty"` // master, default data and log folders
	// TempDB, Files and NotOnline come from this console's own sign-in to
	// the instance (lrSQLRead) and are empty when it could not read them.
	TempDB    []string `json:"tempdb,omitempty"`
	Files     []string `json:"files,omitempty"`
	NotOnline []string `json:"notOnline,omitempty"`
	Databases int      `json:"databases,omitempty"`
	ReadErr   string   `json:"readErr,omitempty"`
}

// lrBinding is one IIS site binding.
type lrBinding struct {
	Site     string `json:"site"`
	Protocol string `json:"protocol"`
	Port     string `json:"port"`
	Host     string `json:"host,omitempty"`
	Cert     string `json:"cert,omitempty"`
	CertKey  bool   `json:"certKey,omitempty"` // the certificate is here with its private key
}

// lrFacts is the agent's answer.
type lrFacts struct {
	Checked  time.Time `json:"checked"`
	Computer string    `json:"computer"`
	DomainDC bool      `json:"domainController,omitempty"`
	Domain   string    `json:"domain,omitempty"`
	GenID    bool      `json:"genId,omitempty"` // the hypervisor offers a VM-Generation ID
	// GenIDRunning: the gencounter driver runs, so a DC's directory holds
	// the VM-Generation ID (rule 313); GenIDRead says an agent that knows
	// it read it (older agents leave both false).
	GenIDRunning bool        `json:"genIdRunning,omitempty"`
	GenIDRead    bool        `json:"genIdRead,omitempty"`
	Services     []lrService `json:"services,omitempty"`
	Shares       []lrShare   `json:"shares,omitempty"`
	SharesLeft   []string    `json:"sharesLeft,omitempty"` // shares of drives that stay behind (rule 750)
	DFSRoots     []string    `json:"dfsRoots,omitempty"`
	DFSRGroups   []string    `json:"dfsrGroups,omitempty"`
	Shadow       []string    `json:"shadowSchedules,omitempty"`
	Printers     int         `json:"printers,omitempty"`
	Drivers      []string    `json:"printerDrivers,omitempty"` // name (environment)
	DHCPScopes   int         `json:"dhcpScopes,omitempty"`
	DHCPActive   int         `json:"dhcpActive,omitempty"`
	DNSZones     []string    `json:"dnsZones,omitempty"` // zones kept in files
	CA           string      `json:"ca,omitempty"`
	DC           *lrDC       `json:"dc,omitempty"`
	SQL          []lrSQL     `json:"sql,omitempty"`
	IIS          []lrBinding `json:"iis,omitempty"`
	Errors       []string    `json:"errors,omitempty"`
	// Move is the moved server's own after-move checks (rule 309).
	Move *mfHealth `json:"move,omitempty"`
}

// lrRoleServices maps each role to the services whose presence shows it.
var lrRoleServices = map[string][]string{
	vmRoleDC:       {"NTDS"},
	vmRoleSQL:      {"MSSQLSERVER", "MSSQL$*"},
	vmRoleExchange: {"MSExchangeIS", "MSExchangeTransport"},
	vmRoleDNS:      {"DNS"},
	vmRoleDHCP:     {"DHCPServer"},
	vmRoleCA:       {"CertSvc"},
	vmRoleADFS:     {"adfssrv"},
	vmRoleSync:     {"ADSync"},
	vmRoleWAP:      {"appproxysvc"},
	vmRoleIIS:      {"W3SVC"},
	vmRoleHyperV:   {"vmms"},
	vmRolePrint:    {}, // shared printers
	vmRoleRDS:      {"Tssdis", "TermServLicensing", "TSGateway"},
}

func (f *lrFacts) service(name string) *lrService {
	if f == nil {
		return nil
	}
	for i := range f.Services {
		if strings.EqualFold(f.Services[i].Name, name) {
			return &f.Services[i]
		}
	}
	return nil
}

func (s *lrService) running() bool { return s != nil && strings.EqualFold(s.State, "Running") }
func (s *lrService) disabled() bool {
	return s != nil && strings.EqualFold(s.Start, "Disabled")
}

// lrUserShares are the shares a client uses: not the ones a role makes.
func (f *lrFacts) lrUserShares() []lrShare {
	var out []lrShare
	for _, s := range f.Shares {
		if vmRoleShareSkip[strings.ToLower(s.Name)] {
			continue
		}
		out = append(out, s)
	}
	return out
}

// lrRoles lists the roles the facts show, in vmRoleOrder.
func lrRoles(f *lrFacts) []string {
	if f == nil {
		return nil
	}
	has := map[string]bool{}
	for role, patterns := range lrRoleServices {
		for _, s := range f.Services {
			if s.disabled() {
				continue
			}
			for _, p := range patterns {
				if vmRoleServiceMatches(s.Name, p) {
					has[role] = true
				}
			}
		}
	}
	if f.DomainDC || f.DC != nil {
		has[vmRoleDC] = true
	}
	if len(f.lrUserShares()) > 0 {
		has[vmRoleFile] = true
	}
	if f.Printers > 0 {
		has[vmRolePrint] = true
	}
	var out []string
	for _, r := range vmRoleOrder {
		if has[r] {
			out = append(out, r)
		}
	}
	return out
}

// lrStopsFor lists the running services that must stop before the final
// copy so each role's files are consistent, in the order the agent stops
// them (it also stops each one's dependents first, replServicePlan):
// applications before their databases. A domain controller's directory
// (NTDS) keeps running (rule 358): Windows refuses every shadow copy on a
// DC whose directory is stopped (VSS event 26, NEWDC1 in the 2026-12-21
// lab), and the final copy is a shadow copy taken through the directory's
// own VSS writer, the way Windows Server Backup takes it, so its database
// is consistent. USN rollback is prevented by the old DC's shutdown right
// after the final copy and the moved DC's new invocation ID (rule 302).
// Netlogon stays running (rule 30's protected list): it holds no data that
// the copy needs consistent.
func lrStopsFor(f *lrFacts) []string {
	if f == nil {
		return nil
	}
	var out []string
	add := func(name string) {
		if s := f.service(name); s.running() {
			for _, have := range out {
				if strings.EqualFold(have, s.Name) {
					return
				}
			}
			out = append(out, s.Name)
		}
	}
	for _, s := range f.Services {
		if strings.HasPrefix(strings.ToLower(s.Name), "msexchange") && (strings.EqualFold(s.Name, "MSExchangeTransport") || strings.EqualFold(s.Name, "MSExchangeFrontEndTransport") || strings.EqualFold(s.Name, "MSExchangeIS")) {
			add(s.Name)
		}
	}
	for _, q := range f.SQL {
		if q.Agent != "" {
			add(q.Agent)
		}
		add(q.Service)
	}
	add("DHCPServer")
	add("CertSvc")
	add("ADSync")
	add("adfssrv")
	if f.DC != nil || f.DomainDC {
		add("DFSR")
		add("NtFrs")
		add("IsmServ")
		add("Kdc")
	}
	return out
}

// lrDropDirectoryStop takes NTDS off a domain controller's stop list
// (rule 358): with the directory stopped Windows refuses every shadow copy
// (VSS event 26), so the final copy could not be taken.
func lrDropDirectoryStop(f *lrFacts, stops []string) []string {
	if f == nil || (f.DC == nil && !f.DomainDC) {
		return stops
	}
	out := []string{}
	for _, s := range stops {
		if !strings.EqualFold(strings.TrimSpace(s), "NTDS") {
			out = append(out, s)
		}
	}
	return out
}

// lrContains is a case-insensitive list check.
func lrContains(list []string, name string) bool {
	for _, s := range list {
		if strings.EqualFold(strings.TrimSpace(s), name) {
			return true
		}
	}
	return false
}

// lrStopPlan compares the stops a role needs with the job's list: missing
// ones the cutover adds, declined ones the operator took off after this
// console added them (they are not added again).
func lrStopPlan(needed, stopList, added []string) (missing, declined []string) {
	for _, n := range needed {
		if lrContains(stopList, n) {
			continue
		}
		if lrContains(added, n) {
			declined = append(declined, n)
		} else {
			missing = append(missing, n)
		}
	}
	return missing, declined
}

// lrMergeStops appends the missing services to the stop list in the
// needed order. The agent orders the actual stops by dependency.
func lrMergeStops(stopList, missing []string) []string {
	out := append([]string(nil), stopList...)
	for _, m := range missing {
		if !lrContains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// lrInput is what the role checks before a cutover read.
type lrInput struct {
	Facts *lrFacts
	// Err is why the facts could not be read now ("" read; facts may still
	// be an earlier reading).
	Err string
	// Unsupported is true when the source agent cannot read its roles.
	Unsupported bool
	Spec        replJobSpec
	Plan        *vsPlan
	Added       []string // stops this console added to the job before
	Phase       string   // "" readiness and the cutover's start; "shutdown" right before the old server is shut down
	Now         time.Time
	// SysvolAuthOff: the operator turned off "Make SYSVOL authoritative on
	// the moved server (only DC)" (rule 302; on by default).
	SysvolAuthOff bool
}

// lrLetters is the set of drive letters the job copies, or nil when the
// job copies whole disks (every letter comes with them).
func lrLetters(in lrInput) map[string]bool {
	if in.Plan == nil || len(in.Plan.Pairs) == 0 {
		return nil
	}
	out, left := map[string]bool{}, lrLeftOut(in.Plan, in.Spec)
	for _, p := range in.Plan.Pairs {
		if l := strings.ToUpper(strings.TrimSpace(p.Letter)); l != "" && !left[l[:1]] {
			out[l[:1]] = true
		}
	}
	return out
}

// lrLeftOut are the letters of the data drives set to "Not copied" while
// other drives are copied (rule 750). The person chose that and ticks it
// before the cutover, so a share there is named and never stops a move.
func lrLeftOut(plan *vsPlan, spec replJobSpec) map[string]bool {
	names := rdyLeftOut(plan, spec)
	if len(names) == 0 || len(names) == len(plan.Pairs) {
		return nil
	}
	out := map[string]bool{}
	for _, n := range names {
		out[n[:1]] = true
	}
	for _, p := range plan.Pairs {
		if p.System && p.Letter != "" {
			delete(out, strings.ToUpper(p.Letter[:1]))
		}
	}
	return out
}

// lrSharesLeft are the shares a client uses on those drives.
func lrSharesLeft(f *lrFacts, left map[string]bool) []lrShare {
	var out []lrShare
	if f != nil && len(left) > 0 {
		for _, s := range f.lrUserShares() {
			if left[lrLetterOf(s.Path)] {
				out = append(out, s)
			}
		}
	}
	return out
}

func lrShareNames(shares []lrShare) []string {
	var out []string
	for _, s := range shares {
		out = append(out, s.Name)
	}
	return out
}

// lrWithoutLeft is the reading the moved server is compared with: it cannot
// have the shared folders of a drive that stays behind.
func lrWithoutLeft(f *lrFacts, left map[string]bool) *lrFacts {
	gone := lrSharesLeft(f, left)
	if len(gone) == 0 {
		return f
	}
	out := *f
	out.Shares, out.SharesLeft = nil, lrShareNames(gone)
	for _, s := range f.Shares {
		if vmRoleShareSkip[strings.ToLower(s.Name)] || !left[lrLetterOf(s.Path)] {
			out.Shares = append(out.Shares, s)
		}
	}
	return &out
}

func lrLetterOf(path string) string {
	path = strings.TrimSpace(path)
	if len(path) >= 2 && path[1] == ':' {
		return strings.ToUpper(path[:1])
	}
	return ""
}

// lrUncopied lists the paths on drive letters the job does not copy.
func lrUncopied(letters map[string]bool, paths []string) []string {
	if letters == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		l := lrLetterOf(p)
		if l == "" || letters[l] || seen[strings.ToLower(p)] {
			continue
		}
		seen[strings.ToLower(p)] = true
		out = append(out, p)
	}
	return out
}

func lrShutsDown(in lrInput) bool {
	return in.Spec.ShutdownAfterCutover || in.Plan != nil && in.Plan.Shutdown
}

func lrList(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	if len(names) > 8 {
		return strings.Join(names[:8], ", ") + fmt.Sprintf(" and %d more", len(names)-8)
	}
	return strings.Join(names, ", ")
}

// lrReadiness builds the role checks shown in the job's readiness and used
// by the cutover's own gate. Required checks block the cutover; the rest
// are items to review. It reads nothing and changes nothing.
func lrReadiness(in lrInput) []rdyCheck {
	src := "The source agent's role reading"
	f := in.Facts
	head := rdyCheck{ID: "roles", Title: "Server roles", Source: src}
	if f != nil {
		head.ObservedAt = f.Checked
	}
	switch {
	case f == nil && in.Unsupported:
		head.Status, head.Detail, head.Fix = rdyWarn, "The source agent is too old to say which roles this server has, so domain controller, SQL Server and file server checks are not made.", "Update the source agent, then check again."
		head.Action = "rolecheck"
		return []rdyCheck{head}
	case f == nil:
		head.Status, head.Detail, head.Fix, head.Action = rdyUnknown, "The server's roles have not been read yet"+lrWhy(in.Err)+". They are read by themselves in a minute.", "Check again.", "rolecheck"
		return []rdyCheck{head}
	}
	roles := lrRoles(f)
	if len(roles) == 0 {
		head.Status, head.Detail = rdyPass, "No domain controller, SQL Server, Exchange, file, print, web, DHCP, DNS, certificate or Hyper-V role was found."
	} else {
		names := make([]string, 0, len(roles))
		for _, r := range roles {
			names = append(names, vmRoleNames[r])
		}
		head.Status, head.Detail = rdyPass, "Found: "+strings.Join(names, ", ")+". Each is checked below."
	}
	if in.Err != "" {
		head.Detail += " Read " + replAge(in.Now.Sub(f.Checked)) + " ago; reading it now failed" + lrWhy(in.Err) + "."
	}
	out := []rdyCheck{head}
	add := func(c rdyCheck) {
		c.Source = src
		c.ObservedAt = f.Checked
		out = append(out, c)
	}
	has := map[string]bool{}
	for _, r := range roles {
		has[r] = true
	}
	if in.Phase == "shutdown" {
		return append(out, lrBeforeShutdown(in, has)...)
	}

	// Services that stop before the final copy.
	needed := lrStopsFor(f)
	if len(needed) > 0 {
		missing, declined := lrStopPlan(needed, in.Spec.StopServices, in.Added)
		c := rdyCheck{ID: "role-stops", Title: "Role services stop before the final copy"}
		switch {

		case len(declined) > 0:
			c.Status, c.Detail, c.Fix, c.Action = rdyWarn, lrList(declined)+" was taken off the stop list, so its files are copied while it runs and may not open on the moved server.", "Add them back, or record an exception if their data does not matter.", "rolestops"
		case len(missing) > 0:
			c.Status, c.Detail, c.Fix, c.Action = rdyWarn, "The cutover adds "+lrList(missing)+" to the stop list when it starts, so each role's files are closed for the final copy (dependents stop first). You can take any of them off afterwards.", "Add them now to review the list.", "rolestops"
		default:
			c.Status, c.Detail = rdyPass, "Stops "+lrList(needed)+" before the final copy, dependents first, so each role's files are closed."
		}
		add(c)
	}
	letters := lrLetters(in)
	if has[vmRoleDC] {
		out = append(out, lrDCChecks(in, f)...)
		out = append(out, dcSyncChecks(in, f)...)
	}
	if has[vmRoleSQL] {
		for _, q := range f.SQL {
			c := rdyCheck{ID: "role-sql:" + strings.ToLower(q.Name), Title: "SQL Server " + q.Name}
			files := append(append(append([]string(nil), q.Paths...), q.Files...), q.TempDB...)
			s := f.service(q.Service)
			switch {
			case len(lrUncopied(letters, files)) > 0:
				c.Required = true
				c.Status, c.Detail, c.Fix = rdyFail, "Its files are on drives this job does not copy: "+lrList(lrUncopied(letters, files))+". The moved SQL Server would not start.", "Add those drives to the job, or move the files to a copied drive first."
			case !s.running():
				c.Status, c.Detail, c.Fix = rdyWarn, "The instance is not running on the old server ("+orText(stateOf(s), "not found")+"), so it was not read.", "Start it, or record an exception if it is not used."
			case len(q.NotOnline) > 0:
				c.Status, c.Detail, c.Fix = rdyWarn, "Databases not online on the old server: "+lrList(q.NotOnline)+". They move as they are.", "Bring them online or record an exception."
			case q.ReadErr != "":
				c.Status, c.Detail, c.Fix = rdyPass, "Its files are on copied drives. This console could not sign in to read its databases ("+q.ReadErr+"); the stop list closes them for the final copy.", ""
			default:
				c.Status = rdyPass
				c.Detail = fmt.Sprintf("%d databases online; data, log and TempDB folders are on copied drives.", q.Databases)
			}
			if c.Status == rdyPass {
				c.Detail += " " + lrSPNNote(q.Account)
			}
			add(c)
		}
	}
	if has[vmRoleFile] {
		add(lrFileCheck(f, letters, lrLeftOut(in.Plan, in.Spec)))
		if len(f.DFSRoots) > 0 {
			add(rdyCheck{ID: "role-dfsn", Title: "DFS namespaces", Status: rdyWarn, Detail: "This server holds namespace roots " + lrList(f.DFSRoots) + ". They move with it and keep its name.", Fix: "After the move open \\\\" + orText(f.Domain, f.Computer) + "\\<namespace> from a client; record an exception once checked."})
		}
		if len(f.DFSRGroups) > 0 {
			add(rdyCheck{ID: "role-dfsr", Title: "DFS Replication", Status: rdyWarn, Detail: "Member of " + lrList(f.DFSRGroups) + ". The moved server keeps the membership and catches up with its partners. Never run the old server again: both would replicate as the same member.", Fix: "Keep the old server off; after the move check its DFS Replication events (4104 or 2213). Record an exception once reviewed."})
		}
		if srm := f.service("SrmSvc"); srm != nil && !srm.disabled() {
			add(rdyCheck{ID: "role-fsrm", Title: "File Server Resource Manager", Status: rdyWarn, Detail: "Quotas and file screens are kept per drive and their settings move with C:. Their usage is rebuilt by a scan after the move.", Fix: "After the move, check quotas in File Server Resource Manager. Record an exception once reviewed."})
		}
	}
	if has[vmRoleIIS] {
		var bad []string
		for _, b := range f.IIS {
			if strings.EqualFold(b.Protocol, "https") && !b.CertKey {
				bad = append(bad, b.Site+" :"+b.Port)
			}
		}
		c := rdyCheck{ID: "role-iis", Title: "Web server (IIS)"}
		if len(bad) > 0 {
			c.Status, c.Detail, c.Fix = rdyWarn, "HTTPS bindings whose certificate or private key is missing on the old server: "+lrList(bad)+".", "Fix the binding's certificate in IIS Manager, or record an exception."
		} else {
			c.Status, c.Detail = rdyPass, fmt.Sprintf("%d bindings; every HTTPS certificate is here with its private key, which moves with the server. Each binding is checked after the move.", len(f.IIS))
		}
		add(c)
	}
	if has[vmRolePrint] {
		add(rdyCheck{ID: "role-print", Title: "Print server", Status: rdyPass, Detail: fmt.Sprintf("%d shared printers and %d drivers move with C: (same Windows, same processor type). The queues are checked after the move.", f.Printers, len(f.Drivers))})
	}
	if has[vmRoleDHCP] {
		add(rdyCheck{ID: "role-dhcp", Title: "DHCP server", Status: rdyPass, Detail: fmt.Sprintf("%d scopes (%d active). The DHCP service stops before the final copy so its database is closed; the scopes are checked after the move.", f.DHCPScopes, f.DHCPActive)})
	}
	if has[vmRoleDNS] {
		d := "Zones stored in Active Directory move with the directory."
		if len(f.DNSZones) > 0 {
			d = fmt.Sprintf("%d zones kept in files (%s) move with C:. ", len(f.DNSZones), lrList(f.DNSZones)) + d
		}
		add(rdyCheck{ID: "role-dns", Title: "DNS server", Status: rdyPass, Detail: d + " Each zone is asked for after the move."})
	}
	if has[vmRoleCA] {
		add(rdyCheck{ID: "role-ca", Title: "Certificate authority", Status: rdyPass, Detail: "Certificate Services (" + orText(f.CA, "its CA") + ") stops before the final copy so its database is closed. Its key moves with the server; the same computer name is required and kept."})
	}
	if has[vmRoleADFS] {
		add(rdyCheck{ID: "role-adfs", Title: "AD FS server", Status: rdyPass, Detail: "AD FS keeps its farm settings, certificates and service account with the server; its name and address must stay the same so sign-ins and the Web Application Proxy still reach it. The service is checked after the move."})
	}
	if has[vmRoleSync] {
		add(rdyCheck{ID: "role-entrasync", Title: "Entra Connect sync", Status: rdyPass, Detail: "Sync to Microsoft 365 pauses while the server is down and catches up on its own after the move. Its sync service stops before the final copy so its database is closed, and is checked after the move."})
	}
	if has[vmRoleWAP] {
		add(rdyCheck{ID: "role-wap", Title: "Web Application Proxy", Status: rdyPass, Detail: "Web Application Proxy keeps its trust with the AD FS farm as long as the server keeps its name and certificates. The proxy service is checked after the move."})
	}
	if has[vmRoleExchange] {
		add(rdyCheck{ID: "role-exchange", Title: "Exchange Server", Status: rdyWarn, Detail: "Exchange moves with the server; its transport and information store stop before the final copy. This app checks its services after the move, not mail flow.", Fix: "After the move run Test-ServiceHealth and send a test message; record an exception once planned."})
	}
	if has[vmRoleHyperV] {
		add(rdyCheck{ID: "role-hyperv", Title: "Hyper-V host", Status: rdyWarn, Detail: "This server runs Hyper-V. Moving a host with its VMs live is not supported yet: they would need nested virtualization on the target and their files copied while they run.", Fix: "Move its VMs first (Migration plans or Hyper-V's own move), then move the host. Record an exception if it runs no VMs."})
	}
	if has[vmRoleRDS] {
		add(rdyCheck{ID: "role-rds", Title: "Remote Desktop services", Status: rdyPass, Detail: "Remote Desktop roles keep the server's name and move with C:. Licensing and the connection broker are checked as services after the move."})
	}
	return out
}

func stateOf(s *lrService) string {
	if s == nil {
		return ""
	}
	return s.State
}

func lrWhy(err string) string {
	if strings.TrimSpace(err) == "" {
		return ""
	}
	return " (" + strings.TrimSuffix(strings.TrimSpace(err), ".") + ")"
}

// lrSPNNote says where the instance's service principal names live.
func lrSPNNote(account string) string {
	a := strings.ToLower(strings.TrimSpace(account))
	switch {
	case a == "" || a == "localsystem" || strings.HasPrefix(a, "nt service\\") || strings.HasPrefix(a, "nt authority\\"):
		return "Its sign-in names (SPNs) are on the computer account, which moves with the server."
	case strings.HasPrefix(a, ".\\"):
		return "It runs as a local account (" + account + "), which moves with the server."
	default:
		return "Its sign-in names (SPNs) stay on " + account + ", which does not change."
	}
}

// lrDCChecks are the domain controller's checks before the cutover.
func lrDCChecks(in lrInput, f *lrFacts) []rdyCheck {
	dc := f.DC
	src := "The source agent's role reading"
	if dc == nil {
		return []rdyCheck{{ID: "role-dc-health", Title: "Domain controller health", Required: true, Source: src, ObservedAt: f.Checked, Status: rdyUnknown, Detail: "Windows says this server is a domain controller, but its directory settings were not read.", Fix: "Check again.", Action: "rolecheck"}}
	}
	var out []rdyCheck
	add := func(c rdyCheck) {
		c.Source, c.ObservedAt = src, f.Checked
		out = append(out, c)
	}
	// Health: the old DC must not already be in trouble.
	c := rdyCheck{ID: "role-dc-health", Title: "Domain controller health", Required: true}
	switch {
	case dc.NotWritable:
		c.Status, c.Detail, c.Fix = rdyFail, "Its directory is quarantined after a USN rollback (Dsa Not Writable is set). Moving it would carry the damage.", "Fix or rebuild this domain controller first."
	case dc.Restored:
		c.Status, c.Detail, c.Fix = rdyFail, "It is marked as restored from a backup and has not finished starting as one.", "Restart it normally and let replication finish, then check again."
	case dc.SafeBoot:
		c.Status, c.Detail, c.Fix = rdyFail, "It is running in safe mode or Directory Services Restore Mode.", "Restart it normally, then check again."
	case !dc.SharesSysvol || !dc.SharesNetlogon || !dc.SysvolReady:
		c.Status, c.Detail, c.Fix = rdyFail, "SYSVOL or NETLOGON is not shared, so this DC is not serving sign-ins and policies now.", "Fix SYSVOL on the old server first (DFS Replication events), then check again."
	default:
		c.Status, c.Detail = rdyPass, "SYSVOL and NETLOGON are shared, the directory is writable and it started normally. Prepare marks the moved copy (never this server) as restored from a backup, so it starts with a new invocation ID; it is never started in restore mode."
	}
	add(c)
	// SYSVOL replication and its junctions.
	c = rdyCheck{ID: "role-dc-sysvol", Title: "SYSVOL and its junctions"}
	var real []string
	for _, j := range dc.Junctions {
		if !j.Link {
			real = append(real, j.Path)
		}
	}
	switch {
	case len(real) > 0:
		c.Status, c.Detail, c.Fix = rdyWarn, "These SYSVOL folders should be junctions but are real folders on the old server: "+lrList(real)+".", "Check SYSVOL on the old server; record an exception if it works."
	case dc.Replication == "FRS":
		c.Status, c.Detail, c.Fix = rdyWarn, fmt.Sprintf("SYSVOL replicates with FRS. It moves as it is (%d junctions kept as junctions), but FRS is retired.", len(dc.Junctions)), "Plan the move to DFS Replication (dfsrmig) after the cutover; record an exception."
	default:
		c.Status, c.Detail = rdyPass, fmt.Sprintf("SYSVOL replicates with %s. Its %d junctions are copied as junctions, not followed, and checked again after the final copy and after the move.", orText(dc.Replication, "DFS Replication"), len(dc.Junctions))
	}
	add(c)
	// Other DCs.
	c = rdyCheck{ID: "role-dc-partners", Title: "Other domain controllers"}
	others := lrOtherDCs(f)
	switch {
	case !dc.DCsRead:
		c.Status, c.Detail, c.Fix, c.Action = rdyUnknown, "The domain's DNS records of its domain controllers could not be read"+lrWhy(dc.DCsErr)+".", "Check again.", "rolecheck"
	case len(others) == 0:
		c.Status, c.Detail, c.Fix = rdyWarn, "This is the only domain controller of "+orText(dc.Domain, "its domain")+". While it moves nobody can sign in, and DNS on it stops. It holds every FSMO role, which it keeps after the move.", "Plan the outage for everyone in the domain, then record an exception."
	default:
		c.Status, c.Detail = rdyPass, fmt.Sprintf("%d other domain controllers keep the domain running while it moves (%s). They replicate with the moved DC afterwards.", len(others), dcHostText(dcOtherHosts(f)))+dcFSMOText(f)
	}
	add(c)
	// USN rollback safety.
	c = rdyCheck{ID: "role-dc-usn", Title: "Starts as the same domain controller", Required: true}
	// Rule 358: NTDS on the stop list makes Windows refuse the final shadow
	// copy (VSS event 26); the cutover takes it off when it starts.
	ntdsListed := lrContains(in.Spec.StopServices, "NTDS")
	// Rule 313: Prepare uses the VM-Generation ID safeguard when both sides
	// prove to offer one, otherwise the restored flag (one restart).
	gen := " This DC runs without a VM-Generation ID, so Prepare sets \"" + dcRestoredValue + "\" in the copy: Windows restarts once by itself during the first start and then starts it as a restored DC (expected)."
	if f.GenIDRunning {
		gen = " This DC runs with a VM-Generation ID: when the target offers one too, Windows' own safeguard gives the moved DC a new invocation ID and the first start needs no restart; otherwise Prepare sets \"" + dcRestoredValue + "\" and Windows restarts once by itself during the first start (expected)."
	} else if !f.GenIDRead {
		gen = " Prepare sets \"" + dcRestoredValue + "\" in the copy unless this DC's and the target's VM-Generation ID prove Windows' own safeguard renews it; with the flag Windows restarts once by itself during the first start (expected)."
	}
	switch {
	case !lrShutsDown(in):
		c.Status, c.Detail, c.Fix = rdyFail, "The cutover does not shut the old domain controller down. If both run, the domain's directory is damaged (USN rollback).", "Turn on Shut the old server down in the cutover settings."
	case ntdsListed:
		c.Status, c.Detail = rdyWarn, "NTDS (the directory) is on the stop list. Windows refuses every shadow copy on a domain controller whose directory is stopped, so the final copy would fail; the cutover takes NTDS off the list when it starts. The directory keeps running and its own VSS writer makes the copied database consistent."
	default:
		c.Status, c.Detail = rdyPass, "The directory keeps running for the final copy, which is a shadow copy taken through its own VSS writer, as a backup is, so the copied database is consistent. The old DC is shut down right after the final copy, so the moved DC starts with the database the old one had at that copy, and Prepare makes it take a new invocation ID so its partners send it anything it lacks (no USN rollback). Never start the old DC again: keep it off and disconnected, and if it is a VM rename it MIGRATED - DO NOT POWER ON on its host. If you roll back, start only the old one and never the moved one."+gen
	}
	add(c)
	return out
}

// lrOtherDCs lists the domain's other DCs from DNS.
func lrOtherDCs(f *lrFacts) []string {
	if f == nil || f.DC == nil {
		return nil
	}
	var out []string
	for _, n := range f.DC.DCs {
		if acShort(n) != acShort(f.Computer) {
			out = append(out, strings.TrimSuffix(n, "."))
		}
	}
	sort.Strings(out)
	return out
}

// lrFileCheck checks the shares a client uses.
func lrFileCheck(f *lrFacts, letters, left map[string]bool) rdyCheck {
	c := rdyCheck{ID: "role-file", Title: "File shares"}
	shares := f.lrUserShares()
	var off, unread []string
	hidden := 0
	behind := lrShareNames(lrSharesLeft(f, left))
	for _, s := range shares {
		if left[lrLetterOf(s.Path)] {
			continue
		}
		if len(lrUncopied(letters, []string{s.Path})) > 0 {
			off = append(off, s.Name+" ("+s.Path+")")
		}
		if s.ShareACL == "" || s.RootACL == "" {
			unread = append(unread, s.Name)
		}
		if strings.HasSuffix(s.Name, "$") {
			hidden++
		}
	}
	switch {
	case len(off) > 0:
		c.Required = true
		c.Status, c.Detail, c.Fix = rdyFail, "Shares on drives this job does not copy: "+lrList(off)+". They would point at missing folders on the moved server.", "Add those drives to the job, or remove the shares first."
	case len(unread) > 0:
		c.Status, c.Detail, c.Fix = rdyWarn, "The permissions of "+lrList(unread)+" could not be read, so they cannot be compared after the move.", "Check again; record an exception if it stays."
	case len(behind) > 0:
		c.Status, c.Detail, c.Fix = rdyWarn, "The new server will not have "+lrList(behind)+": "+map[bool]string{true: "its folder is", false: "their folders are"}[len(behind) == 1]+" on a drive that is not copied.", "If users still need "+map[bool]string{true: "it", false: "them"}[len(behind) == 1]+", choose where the drive goes under Change."
	default:
		c.Status = rdyPass
		c.Detail = fmt.Sprintf("%d shares (%d hidden) with their share and folder permissions; links inside them are kept as links. Each is opened and its permissions compared after the move.", len(shares), hidden)
		if len(f.Shadow) > 0 {
			c.Detail += fmt.Sprintf(" %d shadow copy schedules move with C:; the existing shadow copies do not.", len(f.Shadow))
		}
	}
	return c
}

// lrBeforeShutdown checks, right before the old server is shut down, that
// every service a role needed stopped is still stopped: otherwise the
// final copy may be older than its data.
func lrBeforeShutdown(in lrInput, has map[string]bool) []rdyCheck {
	f := in.Facts
	var running []string
	for _, n := range lrStopsFor(f) { // only running services
		if lrContains(in.Spec.StopServices, n) {
			running = append(running, n)
		}
	}
	c := rdyCheck{ID: "role-final", Title: "Role services stayed stopped through the final copy", Required: true, Source: "The source agent's role reading", ObservedAt: f.Checked}
	switch {
	case len(running) > 0:
		c.Status, c.Detail, c.Fix = rdyFail, lrList(running)+" runs again on the old server, so the final copy may be older than its data.", "Roll back the cutover, then cut over again so the final copy is made with them stopped."
	default:
		c.Status, c.Detail = rdyPass, "Every role service the cutover stopped is still stopped."
	}
	out := []rdyCheck{c}
	if has[vmRoleDC] && f.DC != nil && f.DC.NotWritable {
		out = append(out, rdyCheck{ID: "role-dc-health", Title: "Domain controller health", Required: true, Status: rdyFail, Detail: "The old DC's directory is quarantined (Dsa Not Writable).", Fix: "Roll back and fix the domain controller first."})
	}
	return out
}

// lrGateError turns the blocking role checks into the cutover's refusal.
func lrGateError(checks []rdyCheck, beforeShutdown bool) error {
	var why []string
	fix := ""
	for _, c := range checks {
		if c.Required && c.Status == rdyFail {
			why = append(why, c.Title+": "+strings.TrimSuffix(c.Detail, "."))
			if fix == "" {
				fix = c.Fix
			}
		}
	}
	if len(why) == 0 {
		return nil
	}
	lead := "Nothing was stopped or changed, because a server role check failed. "
	tail := " Then choose Cut over again."
	if beforeShutdown {
		lead = "The old server was not shut down, because a server role check failed. "
		tail = " Its services are stopped; Roll back starts them again."
	}
	return fmt.Errorf("%s%s. %s%s", lead, strings.Join(why, "; "), strings.TrimSpace(fix), tail)
}

// lrAfter proves each role works on the moved server, comparing what its
// agent reads now with the old server's reading before the cutover. It
// runs only when the moved server answered (acIdentity "moved"). Ports
// holds this console's own connection tries ("80", "443", "53"...).
func lrAfter(before, after *lrFacts, ports map[string]bool) []acCheck {
	if after == nil {
		return nil
	}
	// Rule 309: the moved server's own checks and what it fixed by itself.
	out := mfAfter(after.Move)
	add := func(id, name, result, evidence string) {
		out = append(out, acCheck{ID: "role:" + id, Area: "roles", Name: name, Result: result, Evidence: evidence})
	}
	roles := lrRoles(before)
	if before == nil {
		roles = lrRoles(after)
	}
	has := map[string]bool{}
	for _, r := range roles {
		has[r] = true
	}
	svcCheck := func(id, name string, services ...string) {
		var bad, ok []string
		for _, s := range services {
			// Only what ran on the old server must run on the moved one:
			// SQL Server Express keeps its Agent disabled (rehearsal run 2).
			if before != nil && !before.service(s).running() || before == nil && after.service(s).disabled() {
				continue
			}
			got := after.service(s)
			switch {
			case got.running():
				ok = append(ok, got.Name)
			case got == nil:
				bad = append(bad, s+" missing")
			default:
				bad = append(bad, s+" "+strings.ToLower(got.State))
			}
		}
		switch {
		case len(bad) > 0:
			add(id, name, "fail", "Not running on the moved server: "+strings.Join(bad, ", ")+". Start them there and check its event log.")
		case len(ok) > 0:
			add(id, name, "pass", "Running: "+strings.Join(ok, ", ")+".")
		}
	}
	if has[vmRoleDC] {
		svcCheck("dc-services", "Domain controller services", "NTDS", "DNS", "Netlogon", "Kdc", "DFSR", "NtFrs", "IsmServ")
		dc := after.DC
		switch {
		case dc == nil:
			add("dc", "Domain controller", "fail", "The moved server no longer reports itself as a domain controller.")
		case dc.NotWritable:
			add("dc-usn", "Directory", "fail", "The moved DC quarantined its directory (USN rollback detected, Dsa Not Writable). Keep the old DC off, do not use this one for changes, and follow Microsoft's USN rollback recovery.")
		default:
			if !dc.SharesSysvol || !dc.SharesNetlogon || !dc.SysvolReady {
				add("dc-sysvol", "SYSVOL and NETLOGON", "fail", "SYSVOL or NETLOGON is not shared yet. If DFS Replication logged event 4614, the moved DC waits for a partner; check its DFS Replication events. Never make SYSVOL authoritative without reading Microsoft's steps first.")
			} else {
				add("dc-sysvol", "SYSVOL and NETLOGON", "pass", "Both are shared and SYSVOL says it is ready.")
			}
			var real []string
			for _, j := range dc.Junctions {
				if !j.Link {
					real = append(real, j.Path)
				}
			}
			if len(real) > 0 {
				add("dc-junctions", "SYSVOL junctions", "fail", "These are real folders instead of junctions, so policies may differ: "+lrList(real)+".")
			} else if len(dc.Junctions) > 0 {
				add("dc-junctions", "SYSVOL junctions", "pass", fmt.Sprintf("All %d are junctions.", len(dc.Junctions)))
			}
			switch {
			case !dc.DCsRead:
				add("dc-dns", "Domain controller records in DNS", "warn", "Could not read them"+lrWhy(dc.DCsErr)+".")
			case lrListsMe(dc.DCs, after.Computer):
				add("dc-dns", "Domain controller records in DNS", "pass", "The domain's DNS lists this DC among "+lrList(dc.DCs)+".")
			default:
				add("dc-dns", "Domain controller records in DNS", "fail", "The domain's DNS does not list this DC ("+lrList(dc.DCs)+"). Restart Netlogon on the moved server so it registers again, then check again.")
			}
			if b := before; b != nil && b.DC != nil && b.DC.DCsRead && dc.DCsRead {
				var gone []string
				for _, o := range lrOtherDCs(b) {
					if !lrListsMe(dc.DCs, o) {
						gone = append(gone, o)
					}
				}
				if len(gone) > 0 {
					add("dc-partners", "Replication partners", "warn", "These DCs were listed before and are not now: "+lrList(gone)+".")
				} else if len(lrOtherDCs(b)) > 0 {
					add("dc-partners", "Replication partners", "pass", "Its partners are still listed: "+lrList(lrOtherDCs(b))+".")
				}
			}
			switch {
			case dc.VMICTime && dc.TimeType != "NoSync":
				add("dc-time", "Time source", "warn", "The hypervisor's time provider is on. A domain controller should take time from the domain (or, for the PDC, an outside source): turn off Time synchronization in the VM's integration services.")
			case dc.TimeType != "":
				add("dc-time", "Time source", "pass", dc.TimeType+" "+dc.TimeServer)
			}
		}
	}
	if has[vmRoleFile] && before != nil {
		now := map[string]lrShare{}
		for _, s := range after.Shares {
			now[strings.ToLower(s.Name)] = s
		}
		var missing, moved, perms []string
		n := 0
		for _, s := range before.lrUserShares() {
			n++
			got, ok := now[strings.ToLower(s.Name)]
			switch {
			case !ok:
				missing = append(missing, s.Name)
			case !strings.EqualFold(got.Path, s.Path):
				moved = append(moved, s.Name+" ("+got.Path+")")
			case s.ShareACL != "" && got.ShareACL != s.ShareACL || s.RootACL != "" && got.RootACL != s.RootACL:
				perms = append(perms, s.Name)
			}
		}
		switch {
		case len(missing)+len(moved) > 0:
			add("file", "Shares recreated", "fail", "Missing: "+lrList(missing)+"; pointing elsewhere: "+lrList(moved)+".")
		case len(perms) > 0:
			add("file", "Shares recreated", "fail", "Permissions differ from the old server on "+lrList(perms)+".")
		case n > 0:
			add("file", "Shares recreated", "pass", fmt.Sprintf("All %d shares exist with the same folders and the same share and folder permissions.", n))
		}
		if len(before.SharesLeft) > 0 {
			add("file-left", "Shares that stayed behind", "warn", lrList(before.SharesLeft)+" cannot be opened on the new server, because the drive was not copied, as chosen before the cutover.")
		}
	}
	if has[vmRoleSQL] {
		var names []string
		for _, q := range after.SQL {
			names = append(names, q.Service)
			if q.Agent != "" {
				names = append(names, q.Agent)
			}
		}
		svcCheck("sql", "SQL Server services", names...)
		for _, q := range after.SQL {
			if len(q.NotOnline) > 0 {
				add("sql:"+strings.ToLower(q.Name), "SQL Server "+q.Name+" databases", "fail", "Not online: "+lrList(q.NotOnline)+". Check the SQL Server error log on the moved server.")
			}
		}
	}
	if has[vmRoleIIS] {
		svcCheck("iis", "Web server (IIS)", "W3SVC", "WAS")
		var bad, good []string
		seen := map[string]bool{}
		for _, b := range after.IIS {
			if b.Port == "" || seen[b.Port] || !(strings.EqualFold(b.Protocol, "http") || strings.EqualFold(b.Protocol, "https")) {
				continue
			}
			seen[b.Port] = true
			if ok, tried := ports[b.Port]; tried && !ok {
				bad = append(bad, b.Protocol+" "+b.Port)
			} else if tried {
				good = append(good, b.Protocol+" "+b.Port)
			}
			if strings.EqualFold(b.Protocol, "https") && !b.CertKey {
				bad = append(bad, b.Site+": certificate or private key missing")
			}
		}
		if len(bad) > 0 {
			add("iis-bindings", "Web bindings answer", "fail", "Not answering from this computer: "+strings.Join(bad, ", ")+".")
		} else if len(good) > 0 {
			add("iis-bindings", "Web bindings answer", "pass", "Answering: "+strings.Join(good, ", ")+".")
		}
	}
	if has[vmRolePrint] {
		svcCheck("print-spooler", "Print spooler", "Spooler")
		if before != nil && after.Printers < before.Printers {
			add("print", "Print queues", "fail", fmt.Sprintf("%d shared printers, %d before the move.", after.Printers, before.Printers))
		} else {
			add("print", "Print queues", "pass", fmt.Sprintf("%d shared printers.", after.Printers))
		}
	}
	if has[vmRoleDHCP] {
		svcCheck("dhcp-service", "DHCP server", "DHCPServer")
		if before != nil && after.DHCPActive < before.DHCPActive {
			add("dhcp", "DHCP scopes", "fail", fmt.Sprintf("%d active scopes, %d before the move. Authorize the server in DHCP if Windows asks.", after.DHCPActive, before.DHCPActive))
		} else {
			add("dhcp", "DHCP scopes", "pass", fmt.Sprintf("%d active scopes.", after.DHCPActive))
		}
	}
	if has[vmRoleDNS] {
		svcCheck("dns-service", "DNS server", "DNS")
		if ok, tried := ports["53"]; tried {
			if ok {
				add("dns", "DNS zones load", "pass", "It answers for "+orText(lrZoneList(after), "its zones")+".")
			} else {
				add("dns", "DNS zones load", "fail", "It does not answer DNS questions for "+orText(lrZoneList(after), "its zones")+" from this computer.")
			}
		}
	}
	if has[vmRoleCA] {
		svcCheck("ca", "Certificate authority", "CertSvc")
	}
	if has[vmRoleADFS] {
		svcCheck("adfs", "AD FS", "adfssrv")
	}
	if has[vmRoleSync] {
		svcCheck("entrasync", "Entra Connect sync", "ADSync")
	}
	if has[vmRoleWAP] {
		svcCheck("wap", "Web Application Proxy", "appproxysvc")
	}
	if has[vmRoleExchange] {
		svcCheck("exchange", "Exchange services", "MSExchangeIS", "MSExchangeTransport", "MSExchangeFrontEndTransport")
	}
	if has[vmRoleHyperV] {
		svcCheck("hyperv", "Hyper-V", "vmms")
	}
	if has[vmRoleDC] {
		out = append(out, dcAfter(before, after)...)
	}
	return out
}

func lrZoneList(f *lrFacts) string {
	var z []string
	if f.DC != nil && f.DC.Domain != "" {
		z = append(z, f.DC.Domain)
	}
	z = append(z, f.DNSZones...)
	if len(z) == 0 {
		return ""
	}
	return lrList(z)
}

func lrListsMe(list []string, computer string) bool {
	for _, n := range list {
		if acShort(n) == acShort(computer) {
			return true
		}
	}
	return false
}

// lrDNSNames are the names the console asks the moved DNS server for.
func lrDNSNames(f *lrFacts) []string {
	if f == nil {
		return nil
	}
	var out []string
	if f.DC != nil && f.DC.Domain != "" {
		out = append(out, f.DC.Domain)
	}
	for _, z := range f.DNSZones {
		if !strings.HasSuffix(strings.ToLower(z), ".arpa") && len(out) < 5 {
			out = append(out, z)
		}
	}
	return out
}

// lrStore keeps each job's last role reading and the stops this console
// added, in Replication\role-facts.json: names and fingerprints only.
type lrStore struct {
	mu   sync.Mutex
	path string
}

type lrEntry struct {
	Facts *lrFacts  `json:"facts,omitempty"`
	Err   string    `json:"err,omitempty"`
	Tried time.Time `json:"tried,omitempty"`
	Old   bool      `json:"unsupported,omitempty"`
	Added []string  `json:"added,omitempty"`
	// Before is the old server's reading kept at the cutover's start, for
	// the comparison after the switch.
	Before *lrFacts `json:"before,omitempty"`
	// SysvolAuthOff turns off the only-DC SYSVOL step (rule 302).
	SysvolAuthOff bool `json:"sysvolAuthOff,omitempty"`
}

func lrKey(agent, job string) string { return agent + "|" + job }

func (s *lrStore) load() map[string]lrEntry {
	out := map[string]lrEntry{}
	if s == nil || s.path == "" {
		return out
	}
	if raw, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func (s *lrStore) Get(agent, job string) lrEntry {
	if s == nil {
		return lrEntry{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()[lrKey(agent, job)]
}

func (s *lrStore) Update(agent, job string, fn func(*lrEntry)) {
	if s == nil || s.path == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.load()
	e := all[lrKey(agent, job)]
	fn(&e)
	all[lrKey(agent, job)] = e
	if raw, err := json.MarshalIndent(all, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(s.path), 0o700)
		_ = replWriteFileAtomic(s.path, raw)
	}
}

// lrAgentFactsFn is the agent's own role read (Windows only; nil elsewhere,
// where role-evidence answers not found).
var lrAgentFactsFn func(context.Context) (*lrFacts, error)

// RoleFacts asks an agent for its server's roles (rule 298).
func (c *replAgentClient) RoleFacts(ctx context.Context) (*lrFacts, error) {
	var f lrFacts
	if err := c.callWith(ctx, c.snapClient(), http.MethodGet, "role-evidence", nil, nil, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

// lrUnsupportedErr says an older agent answered that it has no such read.
func lrUnsupportedErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "not found") || strings.Contains(s, "404") || strings.Contains(s, "not implemented")
}
