package main

import (
	"fmt"
	"strings"
	"time"
)

// Real-time readiness (AGENTS rule 271). A read-only check, per drive of a
// live move, of which real-time copy methods this pair of servers can use.
// Nothing here changes either server. Automatic may only ever pick a method
// whose every check passes; anything else stays on the scheduled copies.

// rtVolume is one lettered volume as Windows reports it.
type rtVolume struct {
	Letter     string `json:"letter"`
	FileSystem string `json:"fileSystem,omitempty"`
	Size       int64  `json:"size,omitempty"`       // partition length in bytes
	Free       int64  `json:"free,omitempty"`       // free bytes
	Style      string `json:"style,omitempty"`      // "gpt", "mbr", "raw" or "" when unknown
	Sector     int64  `json:"sector,omitempty"`     // logical bytes per sector
	System     bool   `json:"system,omitempty"`     // holds Windows
	Replicated bool   `json:"replicated,omitempty"` // already in a Storage Replica group
}

// rtFacts is what one server says about itself. Every value is left empty
// when it cannot be read, never guessed.
type rtFacts struct {
	DNSName       string     `json:"dnsName,omitempty"`
	NativeVersion int        `json:"nativeVersion,omitempty"`
	Computer      string     `json:"computer,omitempty"`
	Domain        string     `json:"domain,omitempty"`
	PartOfDomain  bool       `json:"partOfDomain"`
	Build         int        `json:"build,omitempty"`
	Server        bool       `json:"server"`
	Edition       string     `json:"edition,omitempty"` // EditionID, e.g. ServerDatacenter
	Product       string     `json:"product,omitempty"`
	SRInstalled   bool       `json:"srInstalled"`
	SQL           []string   `json:"sql,omitempty"`      // running SQL Server instances
	Exchange      bool       `json:"exchange,omitempty"` // Exchange information store present
	Volumes       []rtVolume `json:"volumes,omitempty"`
	ReadAt        time.Time  `json:"readAt"`
	Error         string     `json:"error,omitempty"`
}

const (
	rtPass = "pass"
	rtWarn = "warn"
	rtFail = "fail"
	rtNA   = "na"

	rtBuild2016       = 14393
	rtBuild2019       = 17763
	rtStandardLimit   = int64(2) << 40 // Storage Replica on Standard: one volume up to 2 TB
	rtLogMinimumBytes = int64(9) << 30 // 8 GB log plus headroom
)

// rtCheck is one graded check with what was expected and what was found.
type rtCheck struct {
	Title    string `json:"title"`
	Grade    string `json:"grade"`
	Expected string `json:"expected,omitempty"`
	Found    string `json:"found,omitempty"`
	Fix      string `json:"fix,omitempty"`
}

// rtMethod is one real-time method for one drive, with its overall grade:
// pass only when every check passes.
type rtMethod struct {
	ID        string    `json:"id"` // journal, storage-replica, sql, exchange
	Name      string    `json:"name"`
	Grade     string    `json:"grade"`
	Summary   string    `json:"summary"`
	Automatic bool      `json:"automatic"` // the app may use it without asking
	Checks    []rtCheck `json:"checks,omitempty"`
}

type rtDrive struct {
	Letter  string     `json:"letter"`
	Dest    string     `json:"dest,omitempty"`
	Chosen  string     `json:"chosen"` // the method Automatic uses now
	Summary string     `json:"summary"`
	Methods []rtMethod `json:"methods"`
}

type rtReport struct {
	Source  rtFacts    `json:"source"`
	Target  rtFacts    `json:"target"`
	Drives  []rtDrive  `json:"drives"`
	Server  []rtMethod `json:"server,omitempty"` // application methods (SQL, Exchange)
	Checked time.Time  `json:"checked"`
}

func rtWorst(checks []rtCheck) string {
	grade := rtPass
	for _, c := range checks {
		switch c.Grade {
		case rtFail:
			return rtFail
		case rtWarn:
			grade = rtWarn
		}
	}
	return grade
}

func rtVolumeOf(f rtFacts, letter string) (rtVolume, bool) {
	letter = strings.ToUpper(strings.TrimSpace(letter))
	for _, v := range f.Volumes {
		if strings.EqualFold(v.Letter, letter) {
			return v, true
		}
	}
	return rtVolume{}, false
}

// rtDestLetter is the drive letter of a destination "X:\". An access path
// folder or a staging folder (the system drive copied as files) has none.
func rtDestLetter(dest string) string {
	dest = strings.TrimSpace(dest)
	if len(dest) >= 2 && len(dest) <= 3 && dest[1] == ':' && (len(dest) == 2 || dest[2] == '\\') {
		c := dest[0] | 0x20
		if c >= 'a' && c <= 'z' {
			return strings.ToUpper(dest[:1])
		}
	}
	return ""
}

func rtWindowsName(f rtFacts) string {
	if f.Product != "" {
		return fmt.Sprintf("%s (build %d)", f.Product, f.Build)
	}
	if f.Build > 0 {
		return fmt.Sprintf("Windows build %d", f.Build)
	}
	return "Not known"
}

func rtDatacenter(f rtFacts) bool {
	return strings.Contains(strings.ToLower(f.Edition), "datacenter")
}

func rtStandard(f rtFacts) bool {
	return strings.Contains(strings.ToLower(f.Edition), "standard")
}

// rtLogVolume finds a volume that Storage Replica could keep its log on:
// NTFS or ReFS, GPT, not Windows' own and not the data volume.
func rtLogVolume(f rtFacts, data string) (rtVolume, bool) {
	for _, v := range f.Volumes {
		fs := strings.ToUpper(v.FileSystem)
		if v.System || strings.EqualFold(v.Letter, data) || v.Replicated || v.Style != "gpt" || (fs != "NTFS" && fs != "REFS") || v.Free < rtLogMinimumBytes {
			continue
		}
		return v, true
	}
	return rtVolume{}, false
}

func rtSRServer(role string, f rtFacts, size int64) []rtCheck {
	var out []rtCheck
	c := rtCheck{Title: "Windows on the " + role, Expected: "Windows Server 2016 or later", Found: rtWindowsName(f), Grade: rtPass}
	if !f.Server || f.Build < rtBuild2016 {
		c.Grade = rtFail
		if f.Build == 0 {
			c.Fix = "Update the " + role + "'s agent or service so it can report its Windows version."
		}
	}
	out = append(out, c)
	e := rtCheck{Title: "Edition on the " + role, Expected: "Datacenter, or Standard on Server 2019 or later for one volume up to 2 TB", Found: vmNonEmpty(f.Edition, "Not known"), Grade: rtPass}
	switch {
	case rtDatacenter(f):
	case rtStandard(f) && f.Build >= rtBuild2019 && size > 0 && size <= rtStandardLimit:
		e.Grade = rtWarn
		e.Found += ", which allows one replicated volume"
	case rtStandard(f) && f.Build >= rtBuild2019:
		e.Grade, e.Found = rtFail, e.Found+fmt.Sprintf(", and the drive is %s (over 2 TB)", formatBytesShort(size))
	default:
		e.Grade = rtFail
	}
	out = append(out, e)
	d := rtCheck{Title: "Domain of the " + role, Expected: "Joined to an Active Directory domain", Found: "Workgroup", Grade: rtFail}
	if f.PartOfDomain {
		d.Found, d.Grade = vmNonEmpty(f.Domain, "A domain"), rtPass
	}
	out = append(out, d)
	i := rtCheck{Title: "Storage Replica on the " + role, Expected: "Installed", Found: "Not installed", Grade: rtFail,
		Fix: "Installing Storage Replica needs a restart of the " + role + ", so the app never installs it by itself."}
	if f.SRInstalled {
		i.Found, i.Grade, i.Fix = "Installed", rtPass, ""
	}
	return append(out, i)
}

// rtStorageReplica grades Storage Replica for one data drive. It never
// passes for the system drive, a staging folder, ReFS-less facts or any
// value it could not read.
func rtStorageReplica(src, dst rtFacts, p vsPair) rtMethod {
	m := rtMethod{ID: "storage-replica", Name: "Storage Replica (each write as it happens)"}
	sv, sok := rtVolumeOf(src, p.Letter)
	letter := rtDestLetter(p.Dest)
	dv, dok := rtVolumeOf(dst, letter)
	if p.System || sok && sv.System {
		m.Grade, m.Summary = rtNA, "Not for the system drive. It stays on file copies."
		return m
	}
	if letter == "" {
		m.Grade, m.Summary = rtNA, "Needs a drive of its own on the target, not a folder."
		return m
	}
	size := sv.Size
	m.Checks = append(m.Checks, rtSRServer("source", src, size)...)
	m.Checks = append(m.Checks, rtSRServer("target", dst, dv.Size)...)
	if src.PartOfDomain && dst.PartOfDomain && src.Domain != "" && dst.Domain != "" && !strings.EqualFold(src.Domain, dst.Domain) {
		m.Checks = append(m.Checks, rtCheck{Title: "Same forest", Grade: rtWarn, Expected: "Both servers in one Active Directory forest", Found: src.Domain + " and " + dst.Domain})
	}
	style := rtCheck{Title: "Partition style", Expected: "GPT on both drives", Found: vmNonEmpty(strings.ToUpper(sv.Style), "Not known") + " and " + vmNonEmpty(strings.ToUpper(dv.Style), "Not known"), Grade: rtPass}
	if !sok || !dok || sv.Style != "gpt" || dv.Style != "gpt" {
		style.Grade = rtFail
	}
	m.Checks = append(m.Checks, style)
	same := rtCheck{Title: "Drive size", Expected: "Exactly the same size on both servers", Grade: rtPass}
	if sok && dok && sv.Size > 0 && dv.Size > 0 {
		same.Found = formatBytesShort(sv.Size) + " and " + formatBytesShort(dv.Size)
		if sv.Size != dv.Size {
			same.Grade = rtFail
			same.Found += fmt.Sprintf(" (%s apart)", formatBytesShort(absInt64(sv.Size-dv.Size)))
			same.Fix = "Make the target's " + letter + ": partition exactly " + fmt.Sprint(sv.Size) + " bytes."
		}
	} else {
		same.Found, same.Grade = "Not known", rtFail
	}
	m.Checks = append(m.Checks, same)
	sector := rtCheck{Title: "Sector size", Expected: "The same on both drives", Grade: rtPass, Found: fmt.Sprintf("%d and %d bytes", sv.Sector, dv.Sector)}
	if sv.Sector == 0 || sv.Sector != dv.Sector {
		sector.Grade = rtFail
	}
	m.Checks = append(m.Checks, sector)
	for _, side := range []struct {
		role string
		f    rtFacts
		data string
	}{{"source", src, p.Letter}, {"target", dst, letter}} {
		log := rtCheck{Title: "Log volume on the " + side.role, Expected: "A separate GPT volume with 9 GB free, not Windows' own", Grade: rtFail, Found: "None",
			Fix: "Add a small disk of its own to the " + side.role + " for the replication log."}
		if v, ok := rtLogVolume(side.f, side.data); ok {
			log.Grade, log.Found, log.Fix = rtPass, fmt.Sprintf("%s: with %s free", v.Letter, formatBytesShort(v.Free)), ""
		}
		m.Checks = append(m.Checks, log)
	}
	m.Grade = rtWorst(m.Checks)
	switch m.Grade {
	case rtPass:
		m.Summary, m.Automatic = "Ready. The target drive is hidden until the cutover.", true
	case rtWarn:
		m.Summary, m.Automatic = "Ready with limits. The target drive is hidden until the cutover.", true
	default:
		n := 0
		for _, c := range m.Checks {
			if c.Grade == rtFail {
				n++
			}
		}
		m.Summary = fmt.Sprintf("Not available: %s not met.", vmPluralWord(n, "requirement"))
	}
	return m
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// rtJournal grades the quick journal copies of rule 270 for one drive.
func rtJournal(plan *vsPlan, p vsPair) rtMethod {
	m := rtMethod{ID: "journal", Name: "Quick copies of saved files (within seconds)", Automatic: true}
	add := func(title, expected, found string, ok bool, fix string) {
		c := rtCheck{Title: title, Expected: expected, Found: found, Grade: rtPass}
		if !ok {
			c.Grade, c.Fix = rtFail, fix
		}
		m.Checks = append(m.Checks, c)
	}
	add("File system", "NTFS", vmNonEmpty(p.FileSystem, "Not known"), strings.EqualFold(p.FileSystem, "NTFS"), "")
	add("Full check", "Daily, on a schedule, or only when needed (catch-up passes cover the rest)", map[bool]string{true: fmt.Sprintf("Every %d minutes", plan.Every), false: "Only when needed"}[plan.Every > 0], true, "")
	add("Tied to the job", "The drives belong to the server's replication job", map[bool]string{true: "Yes", false: "No"}[plan.Agent != "" && plan.Job != ""], plan.Agent != "" && plan.Job != "", "Save the job with its drives.")
	setting := rtCheck{Title: "Setting", Expected: "On (automatic)", Found: "On", Grade: rtPass}
	if plan.WatchOff && !plan.Watch {
		setting.Found, setting.Grade, setting.Fix = "Turned off in the job", rtWarn, "Choose a Live option under Keep the copy current in the job."
	}
	m.Checks = append(m.Checks, setting)
	if p.Dest != "" && p.LastOK.IsZero() {
		m.Checks = append(m.Checks, rtCheck{Title: "First copy", Expected: "Finished", Found: "Not yet", Grade: rtWarn})
	}
	m.Grade = rtWorst(m.Checks)
	switch m.Grade {
	case rtPass:
		m.Summary = "On. Saved files are copied within seconds; open files and deletions wait for the next scheduled copy."
	case rtWarn:
		m.Summary = "Available. " + m.Checks[len(m.Checks)-1].Found + "."
	default:
		m.Automatic = false
		m.Summary = "Not available for this drive. It stays on the scheduled copies."
	}
	return m
}

// rtApplications offers the applications' own replication. They change the
// application's configuration, so they are never automatic.
func rtApplications(src rtFacts) []rtMethod {
	var out []rtMethod
	if len(src.SQL) > 0 {
		out = append(out, rtMethod{ID: "sql", Name: "SQL Server Always On", Grade: rtWarn,
			Summary: "Found " + strings.Join(src.SQL, ", ") + ". Use Native replication to check an existing availability group. Keep database and log files out of the file copy.",
			Checks:  []rtCheck{{Title: "SQL Server", Grade: rtWarn, Expected: "Asked first", Found: strings.Join(src.SQL, ", ")}}})
	}
	if src.Exchange {
		out = append(out, rtMethod{ID: "exchange", Name: "Exchange database copies", Grade: rtWarn,
			Summary: "Use Native replication to check a passive copy in an existing database availability group. Keep database and log files out of the file copy.",
			Checks:  []rtCheck{{Title: "Exchange", Grade: rtWarn, Expected: "Asked first", Found: "Information store present"}}})
	}
	return out
}

// rtEvaluate grades every mapped drive of the plan.
func rtEvaluate(plan *vsPlan, src, dst rtFacts, now time.Time) rtReport {
	r := rtReport{Source: src, Target: dst, Checked: now, Server: rtApplications(src)}
	if plan == nil {
		return r
	}
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		d := rtDrive{Letter: p.Letter, Dest: p.Dest}
		journal := rtJournal(plan, p)
		sr := rtStorageReplica(src, dst, p)
		d.Methods = []rtMethod{sr, journal}
		switch {
		case journal.Grade == rtPass:
			d.Chosen, d.Summary = "journal", "Saved files within seconds, scheduled copies for the rest."
		case journal.Grade == rtWarn && journal.Automatic:
			d.Chosen, d.Summary = "schedule", "Scheduled copies. "+journal.Summary
		default:
			d.Chosen, d.Summary = "schedule", "Scheduled copies only."
		}
		if plan.Native != nil {
			d.Chosen, d.Summary = "paused", "File copies are paused. Open Native copy status to review this job."
		} else if sr.Automatic {
			d.Summary += " Check Storage Replica setup before switching methods."
		}
		r.Drives = append(r.Drives, d)
	}
	return r
}
