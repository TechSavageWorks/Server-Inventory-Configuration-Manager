package main

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	nativeDNSLabel     = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	nativeObjectName   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_. -]{0,127}$`)
	nativeInstanceName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,15}$`)
)

func nativeLetter(s string) bool { return len(s) == 1 && s[0] >= 'A' && s[0] <= 'Z' }
func nativeHost(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(s) > 253 {
		return false
	}
	for _, part := range parts {
		if !nativeDNSLabel.MatchString(part) {
			return false
		}
	}
	return true
}
func (c nativeChoice) valid() bool {
	db := nativeObjectName.MatchString(c.Database) && strings.TrimSpace(c.Database) == c.Database
	switch c.Method {
	case nativeStorage:
		return nativeLetter(c.Drive) && nativeLetter(c.SourceLog) && nativeLetter(c.TargetLog) && c.Drive != c.SourceLog &&
			c.Database == "" && c.Group == "" && c.Instance == "" && c.TargetInstance == ""
	case nativeSQL:
		return db && nativeObjectName.MatchString(c.Group) && strings.TrimSpace(c.Group) == c.Group && nativeInstanceName.MatchString(c.Instance) &&
			nativeInstanceName.MatchString(c.TargetInstance) && c.Drive == "" && c.SourceLog == "" && c.TargetLog == ""
	case nativeExchange:
		return db && c.Group == "" && c.Instance == "" && c.TargetInstance == "" && c.Drive == "" && c.SourceLog == "" && c.TargetLog == ""
	}
	return false
}

// A source and destination must be known by their own paired channels.
// Never use a browser-supplied host name, IP address or SQL connection string.
func nativeEndpoints(s, d rtFacts) error {
	for _, f := range []rtFacts{s, d} {
		if f.NativeVersion != 1 || f.Error != "" || !f.Server || !f.PartOfDomain || f.Domain == "" ||
			!nativeHost(f.DNSName) || !strings.EqualFold(strings.SplitN(f.DNSName, ".", 2)[0], f.Computer) {
			return errors.New("confirm two domain-joined Windows servers and update the source agent and Target Service")
		}
	}
	if !strings.EqualFold(s.Domain, d.Domain) || !strings.EqualFold(strings.SplitN(s.DNSName, ".", 2)[1], strings.SplitN(d.DNSName, ".", 2)[1]) ||
		strings.EqualFold(s.Computer, d.Computer) {
		return errors.New("use two different Windows servers in the same domain")
	}
	return nil
}

type nativeDriveOption struct {
	Drive       string   `json:"drive"`
	Destination string   `json:"destination"`
	Size        int64    `json:"size"`
	SourceLogs  []string `json:"sourceLogs,omitempty"`
	TargetLogs  []string `json:"targetLogs,omitempty"`
	Reason      string   `json:"reason,omitempty"`
}
type nativeMenu struct {
	Source    string              `json:"source"`
	Target    string              `json:"target"`
	Drives    []nativeDriveOption `json:"drives"`
	SQL       []string            `json:"sql,omitempty"`
	TargetSQL []string            `json:"targetSQL,omitempty"`
	Exchange  bool                `json:"exchange"`
	Paused    bool                `json:"paused"`
}

func nativeInstances(f rtFacts) []string {
	var out []string
	for _, s := range f.SQL {
		if s == "SQL Server (default instance)" {
			out = append(out, "MSSQLSERVER")
			continue
		}
		if !strings.HasPrefix(s, "SQL Server (") || !strings.HasSuffix(s, ")") {
			continue
		}
		if instance := s[len("SQL Server (") : len(s)-1]; nativeInstanceName.MatchString(instance) {
			out = append(out, instance)
		}
	}
	return out
}

func nativeLetters(plan *vsPlan, target bool) []string {
	var list []string
	for _, d := range plan.Pairs {
		if d.Dest == "" {
			continue
		}
		letter := strings.ToUpper(d.Letter)
		if target {
			if len(d.Dest) < 2 || d.Dest[1] != ':' {
				return nil
			}
			letter = strings.ToUpper(d.Dest[:1])
		}
		if !nativeLetter(letter) {
			return nil
		}
		list = append(list, letter)
	}
	sort.Strings(list)
	return list
}

func nativeLogChoices(f rtFacts, mapped []string) []string {
	if len(mapped) == 0 {
		return nil
	}
	var available []string
	for _, v := range f.Volumes {
		if _, ok := rtLogVolume(rtFacts{Volumes: []rtVolume{v}}, ""); ok && nativeLetter(v.Letter) && !containsFold(mapped, v.Letter) {
			available = append(available, v.Letter)
		}
	}
	sort.Strings(available)
	return available
}

func nativeDiskOption(src, dst rtFacts, plan *vsPlan, p vsPair) nativeDriveOption {
	x := nativeDriveOption{Drive: p.Letter, Destination: rtDestLetter(p.Dest)}
	sv, sok := rtVolumeOf(src, x.Drive)
	dv, dok := rtVolumeOf(dst, x.Destination)
	x.Size = sv.Size
	m := rtStorageReplica(src, dst, p)
	switch {
	case p.System || sv.System || dv.System:
		x.Reason = "Windows stays on the regular copy."
	case !nativeLetter(x.Drive) || !nativeLetter(x.Destination) || len(p.Dest) != 3 || p.Dest[2] != '\\':
		x.Reason = "Choose a dedicated destination drive."
	case !sok || !dok || sv.Replicated || dv.Replicated || !strings.EqualFold(sv.FileSystem, dv.FileSystem) || !(strings.EqualFold(sv.FileSystem, "NTFS") || strings.EqualFold(sv.FileSystem, "ReFS")):
		x.Reason = "Check the file systems and existing replication on both drives."
	case m.Grade != rtPass && m.Grade != rtWarn:
		x.Reason = m.Summary
		for _, v := range m.Checks {
			if v.Grade == rtFail {
				x.Reason = v.Title + ". " + vmNonEmpty(v.Fix, v.Expected)
				break
			}
		}
	case p.State == "running" || p.FinalOK || p.LastFinal || p.Resume || p.StageID != "" || p.StagePending:
		x.Reason = "Finish or clear the previous drive operation before setup."
	default:
		for _, other := range plan.Pairs {
			if other.Dest == "" {
				continue
			}
			if other.Letter != p.Letter && strings.HasPrefix(strings.ToUpper(other.Dest), x.Destination+":") {
				x.Reason = "Another mapping uses this destination drive."
				return x
			}
		}
		x.SourceLogs = nativeLogChoices(src, nativeLetters(plan, false))
		x.TargetLogs = nativeLogChoices(dst, nativeLetters(plan, true))
		if len(x.SourceLogs) == 0 || len(x.TargetLogs) == 0 {
			x.Reason = "Each server needs a separate log drive outside the file plan."
		}
	}
	return x
}

func nativeOptions(src, dst rtFacts, j replJobView, plan *vsPlan) nativeMenu {
	menu := nativeMenu{Source: src.DNSName, Target: dst.DNSName, Paused: nativeIdle(j), SQL: nativeInstances(src), TargetSQL: nativeInstances(dst), Exchange: src.Exchange && dst.Exchange}
	for _, p := range plan.Pairs {
		if p.Dest != "" {
			menu.Drives = append(menu.Drives, nativeDiskOption(src, dst, plan, p))
		}
	}
	return menu
}

func nativeCandidate(choice nativeChoice, id string, src, dst rtFacts, j replJobView, plan *vsPlan) (nativePlan, error) {
	var zero nativePlan
	if err := nativeEndpoints(src, dst); err != nil {
		return zero, err
	}
	if !nativeIdle(j) || j.Status.Native != nil || plan == nil || plan.Agent == "" || plan.Native != nil || plan.Job != j.Spec.ID || plan.JobUnavailable ||
		!plan.Paused || len(nativeLetters(plan, false)) == 0 || len(nativeLetters(plan, true)) == 0 {
		return zero, errors.New("pause a single live file job on both servers, clear any cutover schedule and check the drive mapping")
	}
	if !choice.valid() {
		return zero, errors.New("choose the data and log drives or enter the database and replication settings")
	}
	p := nativePlan{ID: id, Agent: plan.Agent, Job: plan.Job, JobRevision: replRehearsalRequest(j).Revision, MapRevision: nativeMapping(plan), Source: src.DNSName, Target: dst.DNSName, nativeChoice: choice}
	menu := nativeOptions(src, dst, j, plan)
	switch choice.Method {
	case nativeStorage:
		found := 0
		for _, d := range menu.Drives {
			if d.Drive != choice.Drive {
				continue
			}
			found++
			if d.Reason != "" {
				return zero, errors.New(d.Reason)
			}
			if !containsFold(d.SourceLogs, choice.SourceLog) || !containsFold(d.TargetLogs, choice.TargetLog) {
				return zero, errors.New("use separate log drives outside this job")
			}
			source, _ := rtVolumeOf(src, d.Drive)
			p.Size, p.Sector, p.Destination = d.Size, source.Sector, d.Destination
		}
		if found != 1 {
			return zero, fmt.Errorf("check the mapping for %s:", choice.Drive)
		}
	case nativeSQL:
		if !containsFold(menu.SQL, choice.Instance) || !containsFold(menu.TargetSQL, choice.TargetInstance) {
			return zero, errors.New("select an installed SQL Server instance on each server")
		}
	case nativeExchange:
		if !menu.Exchange {
			return zero, errors.New("both servers need the Exchange information store")
		}
	}
	return p, nil
}
