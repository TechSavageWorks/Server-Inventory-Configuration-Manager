package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Files-and-folders replication jobs (AGENTS.md rule 216). A job copies chosen folders of a running
// Windows server to a folder on another server (or this computer) with the
// file share engine (Migrate-FileShares.ps1, Robocopy /MIR in backup mode,
// repeatable and resumable), again every few minutes, until the operator
// fails over: a final copy (or none when the old server is down), the
// folders shared again under their old share names, optionally the old
// server shut down, its address taken by the new server and its name moved
// (an alternate computer name, or the DNS record). Every failover step is
// recorded with what puts it back, so Undo reverses them in order.
//
// This file holds the model, the rules and the runner; the Windows side
// (filejobs_windows.go) runs the engine and Invoke-FileFailover.ps1 and
// serves /api/filejobs. Nothing here holds a password: accounts live in the
// runner's memory (ffCreds) and, only with remembered sign-ins on, sealed
// in the remembered sign-ins store.

const (
	ffMaxJobs       = 64
	ffMaxItems      = 64
	ffMaxAtOnce     = 2
	ffMinMinutes    = 1
	ffMaxMinutes    = 1440
	ffPreviewFor    = 30 * time.Minute
	ffWaitOffFor    = 10 * time.Minute
	ffRetrySteps    = 3
	ffRememberShape = "files:%s:%s"
)

var (
	ffIDPattern   = regexp.MustCompile(`^[a-f0-9]{12}$`)
	ffHostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-]{0,252}$`)
	ffNamePattern = regexp.MustCompile(`^[^\\/:*?"<>|\[\]+=;,\x00-\x1f]{1,80}$`)
	ffUserPattern = regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9.\-]{0,62}\\)?[^\\/"\[\]:;|=,+*?<>@\x00-\x1f]{1,104}(?:@[A-Za-z0-9][A-Za-z0-9.\-]{0,252})?$`)
)

// ffAccess is one share permission of the old share, given to the new one.
type ffAccess struct {
	Account string `json:"account"`
	Type    string `json:"type"`
	Right   string `json:"right"`
}

// ffItem is one folder of a job.
type ffItem struct {
	Name                  string     `json:"name"`
	Share                 string     `json:"share,omitempty"`
	Path                  string     `json:"path"`
	DestPath              string     `json:"destPath"`
	DestName              string     `json:"destName,omitempty"`
	Description           string     `json:"description,omitempty"`
	FolderEnumerationMode string     `json:"folderEnumerationMode,omitempty"`
	CachingMode           string     `json:"cachingMode,omitempty"`
	EncryptData           bool       `json:"encryptData,omitempty"`
	ConcurrentUserLimit   int        `json:"concurrentUserLimit,omitempty"`
	Access                []ffAccess `json:"access,omitempty"`
	AllowOverwrite        bool       `json:"allowOverwrite,omitempty"`
	Synced                bool       `json:"synced,omitempty"`
	// Owned is set once the engine passed its empty-folder check and began
	// writing, so a copy that stopped part way continues next time.
	Owned bool `json:"owned,omitempty"`
	// Unfinished is set (and saved) before a copy pass may write into the
	// folder and cleared only when a pass of that folder succeeds; a check,
	// a stop or a restart never clears it.
	Unfinished   bool `json:"unfinished,omitempty"`
	CreatedShare bool `json:"createdShare,omitempty"`
	// AlsoShares are the other shares of the old server on this same
	// folder: the folder is copied once and each is shared again at failover.
	AlsoShares  []ffShareDef `json:"alsoShares,omitempty"`
	Status      string       `json:"status,omitempty"`
	Message     string       `json:"message,omitempty"`
	Percent     float64      `json:"percent,omitempty"`
	LastSync    time.Time    `json:"lastSync,omitempty"`
	Files       uint64       `json:"files,omitempty"`
	Bytes       uint64       `json:"bytes,omitempty"`
	Copied      uint64       `json:"copied,omitempty"`
	FailedFiles uint64       `json:"failedFiles,omitempty"`
	// NotCopied names the first of those files, each with Windows' reason.
	NotCopied []ffFailedFile `json:"notCopied,omitempty"`
}

// ffShareDef is another share of the old server on an item's folder.
type ffShareDef struct {
	Name                  string     `json:"name"`
	DestName              string     `json:"destName,omitempty"`
	Description           string     `json:"description,omitempty"`
	FolderEnumerationMode string     `json:"folderEnumerationMode,omitempty"`
	CachingMode           string     `json:"cachingMode,omitempty"`
	EncryptData           bool       `json:"encryptData,omitempty"`
	ConcurrentUserLimit   int        `json:"concurrentUserLimit,omitempty"`
	Access                []ffAccess `json:"access,omitempty"`
	CreatedShare          bool       `json:"createdShare,omitempty"`
}

// ffFailover is what a failover does besides the final copy and the shares.
type ffFailover struct {
	Shutdown    bool   `json:"shutdown,omitempty"`
	TakeAddress bool   `json:"takeAddress,omitempty"`
	Address     string `json:"address,omitempty"`
	Adapter     string `json:"adapter,omitempty"`
	Name        string `json:"name,omitempty"` // "", "alias" or "dns"
	DNSServer   string `json:"dnsServer,omitempty"`
	DNSZone     string `json:"dnsZone,omitempty"`
}

// ffStep is one step of a failover or an undo, as it ran.
type ffStep struct {
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	State           string    `json:"state"` // todo, running, done, failed, skipped
	Message         string    `json:"message,omitempty"`
	At              time.Time `json:"at,omitempty"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	DurationSeconds float64   `json:"durationSeconds,omitempty"`
}

// ffUndo records what a failover changed, so Undo can put it back.
type ffUndo struct {
	Shares       []string      `json:"shares,omitempty"`
	SharePaths   []string      `json:"sharePaths,omitempty"`
	Address      string        `json:"address,omitempty"`
	Adapter      string        `json:"adapter,omitempty"`
	Alias        string        `json:"alias,omitempty"`
	AliasOn      string        `json:"aliasOn,omitempty"`
	AliasPending bool          `json:"aliasPending,omitempty"`
	DNSServer    string        `json:"dnsServer,omitempty"`
	DNS          []cxDNSChange `json:"dns,omitempty"`
	DNSPending   bool          `json:"dnsPending,omitempty"`
	// Names are the service names (cifs/<old name>) this failover adds to
	// the new server's account in the domain (rule 496).
	Names    []string `json:"names,omitempty"`
	ShutDown bool     `json:"shutDown,omitempty"`
	// StillOn: it accepted the shutdown and went on answering.
	StillOn bool `json:"stillOn,omitempty"`
	// Copied is set once the final copy and the shares are done: from then
	// on the new server's folders may be in use, so no retry copies over them.
	Copied       bool `json:"copied,omitempty"`
	SourceWasOff bool `json:"sourceWasOff,omitempty"`
}

// ffJob is one files-and-folders replication job.
type ffJob struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Customer      string     `json:"customer,omitempty"`
	Source        string     `json:"source"`
	SourceUser    string     `json:"sourceUser,omitempty"`
	Target        string     `json:"target,omitempty"`
	TargetUser    string     `json:"targetUser,omitempty"`
	Items         []ffItem   `json:"items"`
	Minutes       int        `json:"minutes"`
	BandwidthMbps int        `json:"bandwidthMbps,omitempty"`
	Paused        bool       `json:"paused,omitempty"`
	Failover      ffFailover `json:"failover"`
	CreatedAt     time.Time  `json:"createdAt"`
	LastSync      time.Time  `json:"lastSync,omitempty"`
	LastTry       time.Time  `json:"lastTry,omitempty"`
	NextSync      time.Time  `json:"nextSync,omitempty"`
	LastError     string     `json:"lastError,omitempty"`
	Failures      int        `json:"failures,omitempty"`
	FailedOverAt  time.Time  `json:"failedOverAt,omitempty"`
	FailoverError string     `json:"failoverError,omitempty"`
	Steps         []ffStep   `json:"steps,omitempty"`
	StepsKind     string     `json:"stepsKind,omitempty"` // failover or undo
	Undo          *ffUndo    `json:"undo,omitempty"`
	UndoneAt      time.Time  `json:"undoneAt,omitempty"`
	// CopyBackAt is when a person allowed copying again after that Undo.
	CopyBackAt time.Time `json:"copyBackAt,omitempty"`
	// SourceAddress is the old server's address as DNS gave it at the first
	// DNS preview, kept so a retried failover (whose name already points at
	// the new server) still knows which record to move.
	SourceAddress string `json:"sourceAddress,omitempty"`
}

// ffCreds are a job's accounts, held only in memory. Empty users mean the
// Windows account running this application.
type ffCreds struct {
	SourceUser, SourcePassword string
	TargetUser, TargetPassword string
}

// ffNewID makes a job ID.
func ffNewID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ffCleanHost checks a server name. Addresses are refused: remoting reaches
// servers by DNS name so Windows signs in with Kerberos (rule 185).
func ffCleanHost(name, what string) (string, error) {
	name = strings.Trim(strings.TrimSpace(name), `\`)
	if name == "" {
		return "", nil
	}
	if !ffHostPattern.MatchString(name) {
		return "", fmt.Errorf("Type the %s's name, for example FS01 or fs01.example.com.", what)
	}
	if net.ParseIP(name) != nil {
		return "", fmt.Errorf("Type the %s's DNS name, not its address: Windows signs in to it with Kerberos, which needs the name.", what)
	}
	return name, nil
}

// ffSourceFolderProblem says why a folder of the old server cannot be copied.
func ffSourceFolderProblem(path string) string {
	path = strings.ReplaceAll(strings.TrimSpace(path), "/", `\`)
	if len(path) < 2 || path[1] != ':' || !isDriveLetter(path[0]) {
		return "not a folder on a local drive of the old server"
	}
	trimmed := strings.TrimRight(path, `\`)
	if len(trimmed) <= 2 && strings.EqualFold(trimmed[:1], "C") {
		return "the whole system drive"
	}
	if len(trimmed) > 3 {
		for _, part := range strings.Split(trimmed[3:], `\`) {
			if part == ".." || part == "." {
				return "a path with . or .."
			}
			if why := windowsAliasPart(part); why != "" {
				return why
			}
		}
		lower := strings.ToLower(trimmed[3:]) + `\`
		for _, prefix := range []string{`windows\`, `program files\`, `program files (x86)\`, `programdata\`, `system volume information\`, `$recycle.bin\`} {
			if strings.HasPrefix(lower, prefix) {
				return "a Windows system folder"
			}
		}
	}
	return ""
}

// ffDestProblem says why a folder of the new server cannot receive a copy.
// A folder on this computer is also checked against the application's own
// protected folders by the Windows side.
func ffDestProblem(path string) string {
	return migrateRemoteFolderProblem(path)
}

func ffPathsOverlap(a, b string) bool {
	a = strings.ToLower(strings.TrimRight(a, `\`)) + `\`
	b = strings.ToLower(strings.TrimRight(b, `\`)) + `\`
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// ffLocalAlias is a name that means "the computer this runs on".
func ffLocalAlias(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "localhost", ".", "127.0.0.1", "::1", "[::1]":
		return true
	}
	return false
}

// ffCheckJob checks a job before it is saved. thisComputer is this
// computer's name.
func ffCheckJob(j *ffJob, thisComputer string) error {
	j.Name = strings.TrimSpace(j.Name)
	if j.Name == "" || len(j.Name) > 80 {
		return errors.New("Give the job a name of up to 80 characters.")
	}
	var err error
	if j.Source, err = ffCleanHost(j.Source, "old server"); err != nil {
		return err
	}
	if j.Source == "" {
		return errors.New("Type the old server's name.")
	}
	// localhost means this computer here, but the new server's own inside
	// its remote session, so it is saved under this computer's name.
	if ffLocalAlias(j.Source) {
		if strings.TrimSpace(thisComputer) == "" {
			return errors.New("Type the old server's name instead of " + j.Source + ".")
		}
		j.Source = strings.TrimSpace(thisComputer)
	}
	if j.Target, err = ffCleanHost(j.Target, "new server"); err != nil {
		return err
	}
	if j.Target != "" && (strings.EqualFold(j.Target, "localhost") || ffIsThisComputer(j.Target, thisComputer)) {
		j.Target = ""
	}
	if ffIsThisComputer(j.Source, thisComputer) && j.Target == "" {
		return errors.New("The old server is this computer. Choose another computer as the new server.")
	}
	if j.Failover.Shutdown && ffIsThisComputer(j.Source, thisComputer) {
		return errors.New("This application runs on the old server, so it cannot shut it down and finish the failover. Untick Shut the old server down, or run the failover from the new server or another computer.")
	}
	if j.Target != "" && (strings.EqualFold(j.Target, j.Source) || ffSameServer(j.Target, j.Source) || (!strings.Contains(j.Target, ".") && !strings.Contains(j.Source, ".") && migrateShortHost(j.Target) == migrateShortHost(j.Source))) {
		return errors.New("The new server must be a different server from the old one.")
	}
	for _, u := range []string{j.SourceUser, j.TargetUser} {
		if u != "" && !ffUserPattern.MatchString(u) {
			return errors.New("Type each user name as DOMAIN\\user or user@domain.")
		}
	}
	if j.Minutes == 0 {
		j.Minutes = 15
	}
	if j.Minutes < ffMinMinutes || j.Minutes > ffMaxMinutes {
		return fmt.Errorf("Copy every %d to %d minutes.", ffMinMinutes, ffMaxMinutes)
	}
	if j.BandwidthMbps < 0 || j.BandwidthMbps > 100000 {
		return errors.New("Set the bandwidth limit from 0 (no limit) to 100000 Mbps.")
	}
	if len(j.Items) == 0 {
		return errors.New("Pick at least one folder to copy.")
	}
	if len(j.Items) > ffMaxItems {
		return fmt.Errorf("A job copies at most %d folders.", ffMaxItems)
	}
	names := map[string]bool{}
	shares := map[string]bool{}
	for i := range j.Items {
		it := &j.Items[i]
		it.Path = strings.TrimSpace(it.Path)
		it.DestPath = strings.TrimRight(strings.TrimSpace(it.DestPath), `\`)
		it.DestName = strings.TrimSpace(it.DestName)
		it.Name = strings.TrimSpace(it.Name)
		if it.Name == "" {
			it.Name = it.Share
		}
		if it.Name == "" {
			it.Name = filepath.Base(strings.ReplaceAll(strings.TrimRight(it.Path, `\`), `\`, "/"))
		}
		if it.Name == "" || len(it.Name) > 80 {
			return fmt.Errorf("Give the folder %s a name.", it.Path)
		}
		if names[strings.ToLower(it.Name)] {
			return fmt.Errorf("Two folders are named %s. Give each a different name.", it.Name)
		}
		names[strings.ToLower(it.Name)] = true
		if p := ffSourceFolderProblem(it.Path); p != "" {
			return fmt.Errorf("%s cannot be copied: it is %s.", it.Path, p)
		}
		if p := ffDestProblem(it.DestPath); p != "" {
			return fmt.Errorf("%s cannot receive the copy of %s: it is %s.", it.DestPath, it.Name, p)
		}
		for k := 0; k < i; k++ {
			if ffPathsOverlap(j.Items[k].DestPath, it.DestPath) {
				return fmt.Errorf("%s and %s overlap. Give each folder its own place.", j.Items[k].DestPath, it.DestPath)
			}
		}
		if it.DestName != "" {
			if !ffShareNameOK(it.DestName) {
				return fmt.Errorf("%s is not a share name this job can create.", it.DestName)
			}
			if shares[strings.ToLower(it.DestName)] {
				return fmt.Errorf("Two folders would be shared as %s.", it.DestName)
			}
			shares[strings.ToLower(it.DestName)] = true
		}
		for _, a := range it.Access {
			if a.Account == "" || (a.Type != "Allow" && a.Type != "Deny") {
				return fmt.Errorf("A permission of %s could not be read. Pick the folder again.", it.Name)
			}
		}
		if len(it.AlsoShares) > ffMaxItems {
			return fmt.Errorf("%s has more shares than a job can create.", it.Name)
		}
		for k := range it.AlsoShares {
			sd := &it.AlsoShares[k]
			sd.Name = strings.TrimSpace(sd.Name)
			sd.DestName = strings.TrimSpace(sd.DestName)
			if sd.DestName == "" {
				sd.DestName = sd.Name
			}
			if sd.Name == "" || !ffShareNameOK(sd.DestName) {
				return fmt.Errorf("%s is not a share name this job can create.", sd.DestName)
			}
			if it.DestName == "" {
				// The folder is not shared on the new server, so neither are its other shares.
				continue
			}
			if shares[strings.ToLower(sd.DestName)] {
				return fmt.Errorf("Two folders would be shared as %s.", sd.DestName)
			}
			shares[strings.ToLower(sd.DestName)] = true
			for _, a := range sd.Access {
				if a.Account == "" || (a.Type != "Allow" && a.Type != "Deny") {
					return fmt.Errorf("A permission of the share %s could not be read. Pick the folder again.", sd.Name)
				}
			}
		}
	}
	return ffCheckFailover(&j.Failover)
}

// ffShareNameOK says whether a job may create a share of that name: never an
// administrative share.
func ffShareNameOK(name string) bool {
	return ffNamePattern.MatchString(name) && !(strings.HasSuffix(name, "$") && len(name) <= 2) && !strings.EqualFold(name, "ADMIN$") && !strings.EqualFold(name, "IPC$")
}

// ffCheckFailover checks the failover settings.
func ffCheckFailover(f *ffFailover) error {
	f.Address = strings.TrimSpace(f.Address)
	f.Adapter = strings.TrimSpace(f.Adapter)
	if f.TakeAddress {
		ip, prefix, err := parseIPv4WithMask(f.Address)
		if err != nil {
			return errors.New("Type the old server's address with its subnet mask, such as 10.0.20.11 / 255.255.255.0.")
		}
		f.Address = fmt.Sprintf("%s/%d", ip, prefix)
		if len(f.Adapter) > 128 {
			return errors.New("The adapter name is too long.")
		}
	}
	switch f.Name {
	case "", "alias":
		f.DNSServer, f.DNSZone = "", ""
	case "dns":
		var err error
		if f.DNSServer, err = ffCleanHost(f.DNSServer, "DNS server"); err != nil {
			return err
		}
		if f.DNSServer == "" {
			return errors.New("Type the DNS server that holds the old server's record.")
		}
		f.DNSZone = strings.Trim(strings.TrimSpace(f.DNSZone), ".")
		if f.DNSZone != "" && !ffHostPattern.MatchString(f.DNSZone) {
			return errors.New("Type the DNS zone, such as example.com.")
		}
		if f.TakeAddress {
			return errors.New("When the new server takes the old address, the name already points to it. Choose the alternate name instead of moving the DNS record.")
		}
	default:
		return errors.New("Choose how the old name moves.")
	}
	return nil
}

// ffEnginePlan builds the file share engine's plan for a job. skipCopy is
// for a failover whose old server is down.
func ffEnginePlan(j ffJob, cutover, skipCopy bool) []byte {
	// The final copy at a failover is never paced (rule 67).
	bandwidth := j.BandwidthMbps
	if cutover {
		bandwidth = 0
	}
	type share struct {
		Name                  string     `json:"name"`
		Path                  string     `json:"path"`
		Description           string     `json:"description,omitempty"`
		FolderEnumerationMode string     `json:"folderEnumerationMode,omitempty"`
		CachingMode           string     `json:"cachingMode,omitempty"`
		EncryptData           bool       `json:"encryptData"`
		ConcurrentUserLimit   int        `json:"concurrentUserLimit"`
		Access                []ffAccess `json:"access"`
		DestName              string     `json:"destName"`
		DestPath              string     `json:"destPath"`
		PreviouslySynced      bool       `json:"previouslySynced"`
		CreatedShare          bool       `json:"createdShare"`
		AllowOverwrite        bool       `json:"allowOverwrite"`
		ExpectedFiles         uint64     `json:"expectedFiles"`
		ShareOnly             bool       `json:"shareOnly,omitempty"`
	}
	plan := struct {
		Source            string  `json:"source"`
		Shares            []share `json:"shares"`
		BandwidthMbps     int     `json:"bandwidthMbps"`
		ContinueOnFailure bool    `json:"continueOnFailure"`
		SkipCopy          bool    `json:"skipCopy"`
	}{Source: j.Source, BandwidthMbps: bandwidth, ContinueOnFailure: !cutover, SkipCopy: skipCopy}
	for _, it := range j.Items {
		dest := ""
		if cutover {
			dest = it.DestName
		}
		access := it.Access
		if access == nil {
			access = []ffAccess{}
		}
		plan.Shares = append(plan.Shares, share{Name: it.Name, Path: it.Path, Description: it.Description, FolderEnumerationMode: it.FolderEnumerationMode, CachingMode: it.CachingMode, EncryptData: it.EncryptData, ConcurrentUserLimit: it.ConcurrentUserLimit, Access: access, DestName: dest, DestPath: it.DestPath, PreviouslySynced: it.Synced || it.Owned, CreatedShare: it.CreatedShare, AllowOverwrite: it.AllowOverwrite, ExpectedFiles: it.Files})
	}
	// The folder's other shares are created after it at a failover only;
	// the engine copies nothing for them.
	if cutover {
		for _, it := range j.Items {
			if it.DestName == "" {
				continue
			}
			for _, sd := range it.AlsoShares {
				access := sd.Access
				if access == nil {
					access = []ffAccess{}
				}
				plan.Shares = append(plan.Shares, share{Name: sd.Name, Path: it.Path, Description: sd.Description, FolderEnumerationMode: sd.FolderEnumerationMode, CachingMode: sd.CachingMode, EncryptData: sd.EncryptData, ConcurrentUserLimit: sd.ConcurrentUserLimit, Access: access, DestName: sd.DestName, DestPath: it.DestPath, PreviouslySynced: true, CreatedShare: sd.CreatedShare, AllowOverwrite: it.AllowOverwrite, ShareOnly: true})
			}
		}
	}
	if plan.Shares == nil {
		plan.Shares = []share{}
	}
	data, _ := json.Marshal(plan)
	return data
}

// ffDue says whether a job's next copy is due.
func ffDue(j ffJob, now time.Time) bool {
	if j.Paused || ffFailoverHolds(j) || ffUndoHolds(j) {
		return false
	}
	return j.NextSync.IsZero() || !now.Before(j.NextSync)
}

// ffFailoverHolds says whether a failover started, finished or stopped part
// way holds the job's copies: once the new shares may be in use, a copy
// would mirror the old server over them. Only a successful Undo, which
// clears Undo, lets copies run again.
// ffAnyOwned says whether a copy began writing any folder of the job.
func ffAnyOwned(j ffJob) bool {
	for _, it := range j.Items {
		if it.Owned || it.Synced {
			return true
		}
	}
	return false
}

// ffIncompleteItems lists the folders no copy finished (never) and those
// whose last copy did not finish or skipped files (partial).
func ffIncompleteItems(j ffJob) (never, partial []string) {
	for _, it := range j.Items {
		switch {
		case !it.Synced:
			never = append(never, it.Name)
		case it.Unfinished || it.FailedFiles > 0 || ffInterruptedStatus(it.Status):
			partial = append(partial, it.Name)
		}
	}
	return never, partial
}

// ffFirstIPv4 returns the first IPv4 address of a name lookup that is not
// the new server's, because the DNS change moves only the A record.
func ffFirstIPv4(ips []string, newIP string) string {
	for _, ip := range ips {
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil && ip != newIP {
			return ip
		}
	}
	return ""
}

// ffInterruptedStatus is true for a folder whose last copy failed or did not
// end: stopped, or still waiting or copying when the application closed. Its
// copy may mix the earlier one with part of the next until a copy succeeds.
func ffInterruptedStatus(status string) bool {
	switch status {
	case "failed", "canceled", "waiting", "copying", "verifying", "sharing":
		return true
	}
	return false
}

func ffFailoverHolds(j ffJob) bool {
	return !j.FailedOverAt.IsZero() || j.Undo != nil
}

// ffUndoHolds says whether nothing copied since the last Undo and nobody
// allowed it yet (rule 481). Users saved files on the new server while the
// failover ran, and a copy mirrors the old server over them.
func ffUndoHolds(j ffJob) bool {
	return !j.UndoneAt.IsZero() && !j.LastTry.After(j.UndoneAt) && j.CopyBackAt.Before(j.UndoneAt)
}

// ffCopiedByFailover says whether a failover that stopped part way already
// finished its copy and shares.
func ffCopiedByFailover(j ffJob) bool {
	if j.Undo == nil {
		return false
	}
	if j.Undo.Copied {
		return true
	}
	// Saved by a version that did not note it.
	for _, s := range j.Steps {
		if s.ID == "copy" && s.State == "done" && j.StepsKind == "failover" {
			return true
		}
	}
	return false
}

// ffOldStillInUse says whether a failover stopped after its final copy and
// before anything took users away from the old server: they go on saving
// there, so finishing without another copy would leave those files out
// (rule 496). A name change without its answer counts as not made.
func ffOldStillInUse(j ffJob) bool {
	u := j.Undo
	return u != nil && ffCopiedByFailover(j) && !u.SourceWasOff && (!u.ShutDown || u.StillOn) && u.Address == "" &&
		(u.Alias == "" || u.AliasPending) && (len(u.DNS) == 0 || u.DNSPending)
}

// ffUndoFirst is the way on from there: a copy needs a person's consent,
// because someone may have used the new shares too, and Undo asks for it.
func ffUndoFirst(j ffJob) string {
	who := "Users still have " + j.Source + "."
	if j.Undo != nil && len(j.Undo.Names) > 0 && !j.Undo.ShutDown && ffStepDone(j, "signin") {
		who = "New connections to " + j.Source + " by name fail until you undo, and open ones still save there."
	}
	if j.Undo != nil && j.Undo.StillOn {
		who = "Users with open files may still save them on " + j.Source + ". Once it is off, choose The old server is down to go on without those files. To keep them:"
	}
	return who + " Choose Undo failover, start the copies again and let one finish, then fail over. That way nothing saved on " + j.Source + " since the final copy is left out. If anyone already saved files on " + ffTargetWords(j) + ", save those elsewhere before you start the copies: a copy deletes or replaces them."
}

// ffStepDone says whether that step of the last run finished.
func ffStepDone(j ffJob, id string) bool {
	for _, s := range j.Steps {
		if s.ID == id {
			return s.State == "done"
		}
	}
	return false
}

// ffCopyAgainWarning is what a copy after an Undo does to the new server.
func ffCopyAgainWarning(j ffJob) string {
	return "Files saved on " + ffTargetWords(j) + " since the failover would be deleted or replaced by the versions on " + j.Source + "."
}

// ffTargetWords names the new server in a sentence.
func ffTargetWords(j ffJob) string {
	if j.Target != "" {
		return j.Target
	}
	return "the new server"
}

// ffNextAfter is when the next copy runs after one that ended at end.
// Failures try again after 5, 10 and 20 minutes, never later than the
// job's own interval.
func ffNextAfter(j ffJob, end time.Time, ok bool) time.Time {
	interval := time.Duration(j.Minutes) * time.Minute
	if ok {
		return end.Add(interval)
	}
	wait := 5 * time.Minute
	for i := 1; i < j.Failures && wait < 20*time.Minute; i++ {
		wait *= 2
	}
	if wait > interval {
		wait = interval
	}
	return end.Add(wait)
}

// ffFailoverSteps lists a failover's steps for a job, in the order they run.
func ffFailoverSteps(j ffJob, sourceDown bool) []ffStep {
	steps := []ffStep{}
	shared := 0
	for _, it := range j.Items {
		if it.DestName != "" {
			shared++
		}
	}
	title := "Final copy, then share the folders"
	if shared == 0 {
		title = "Final copy of the folders"
	}
	if sourceDown {
		title = "Share the folders as of the last copy (the old server is down)"
		if shared == 0 {
			title = "Keep the folders as of the last copy (the old server is down)"
		}
	}
	steps = append(steps, ffStep{ID: "copy", Title: title, State: "todo"})
	// Before the old server goes off and its address or name moves: refused
	// here, users still have the old server, and the old name is never
	// without an answer in between (rule 496).
	if len(ffOldNames(j)) > 0 {
		steps = append(steps, ffStep{ID: "signin", Title: "Let the new server answer for " + migrateShortHost(j.Source) + " in the domain", State: "todo"})
	}
	if j.Failover.Shutdown && !sourceDown {
		steps = append(steps, ffStep{ID: "shutdown", Title: "Shut the old server " + j.Source + " down", State: "todo"})
	}
	if j.Failover.TakeAddress {
		steps = append(steps, ffStep{ID: "address", Title: "Give the new server the old address " + ipMaskText(j.Failover.Address), State: "todo"})
	}
	switch j.Failover.Name {
	case "alias":
		steps = append(steps, ffStep{ID: "name", Title: "Answer to the old name " + migrateShortHost(j.Source) + " (alternate computer name)", State: "todo"})
	case "dns":
		steps = append(steps, ffStep{ID: "name", Title: "Point the DNS record of " + migrateShortHost(j.Source) + " at the new server", State: "todo"})
	}
	return steps
}

// ffUndoSteps lists what Undo puts back, newest change first.
func ffUndoSteps(u ffUndo, source string) []ffStep {
	steps := []ffStep{}
	if u.Alias != "" {
		steps = append(steps, ffStep{ID: "alias", Title: "Remove the alternate name " + u.Alias, State: "todo"})
	}
	if len(u.Names) > 0 {
		steps = append(steps, ffStep{ID: "signin", Title: "Stop answering for " + source + " in the domain", State: "todo"})
	}
	if len(u.DNS) > 0 {
		steps = append(steps, ffStep{ID: "dns", Title: "Put the DNS record back", State: "todo"})
	}
	if u.Address != "" {
		steps = append(steps, ffStep{ID: "address", Title: "Remove the old address " + ipMaskText(u.Address) + " from the new server", State: "todo"})
	}
	if len(u.Shares) > 0 {
		steps = append(steps, ffStep{ID: "unshare", Title: "Stop sharing " + strings.Join(u.Shares, ", ") + " on the new server (the files stay)", State: "todo"})
	}
	steps = append(steps, ffStep{ID: "resume", Title: "Hold the copies from " + source + " until you start them again", State: "todo"})
	return steps
}

// ffFailoverHash fingerprints what a failover will do, so the approval
// covers exactly the preview.
func ffFailoverHash(j ffJob, sourceDown bool, dns []cxDNSChange) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%v|%+v\n", j.ID, j.Source, j.Target, sourceDown, j.Failover)
	if ffCopiedByFailover(j) {
		fmt.Fprintln(h, "copied")
	}
	for _, it := range j.Items {
		fmt.Fprintf(h, "%s|%s|%s\n", it.Name, it.DestPath, it.DestName)
		for _, sd := range it.AlsoShares {
			fmt.Fprintf(h, "also|%s|%s\n", sd.Name, sd.DestName)
		}
		if sourceDown {
			// With no final copy the preview names each folder whose last
			// copy was incomplete; approving it approves that list.
			fmt.Fprintf(h, "%v|%s|%v|%v\n", it.Synced, it.Status, it.FailedFiles, it.Unfinished)
		}
	}
	for _, c := range dns {
		fmt.Fprintln(h, c.Text())
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// ffFailedFile is one failed file reported by Migrate-FileShares.ps1 (untagged).
type ffFailedFile struct {
	Path  string `json:"path"`
	Code  int    `json:"code"`
	Error string `json:"error"`
}

// ffShareVerify is one share's Robocopy verification detail from Migrate-FileShares.ps1 (untagged).
type ffShareVerify struct {
	Kind          string         `json:"kind,omitempty"`
	Result        string         `json:"result,omitempty"`
	Expected      uint64         `json:"expected,omitempty"`
	InNew         uint64         `json:"inNew,omitempty"`
	Copied        uint64         `json:"copied,omitempty"`
	Same          uint64         `json:"same,omitempty"`
	Mismatch      uint64         `json:"mismatch,omitempty"`
	Failed        uint64         `json:"failed,omitempty"`
	BytesExpected uint64         `json:"bytesExpected,omitempty"`
	BytesCopied   uint64         `json:"bytesCopied,omitempty"`
	ExitCode      int            `json:"exitCode,omitempty"`
	FailedTotal   int            `json:"failedTotal,omitempty"`
	FailedFiles   []ffFailedFile `json:"failedFiles,omitempty"`
}

// ffEvent is one @@MIGRATE@@ line of the engine.
type ffEvent struct {
	Event     string         `json:"event"`
	Share     string         `json:"share"`
	Status    string         `json:"status"`
	Message   string         `json:"message"`
	Percent   float64        `json:"percent"`
	Processed uint64         `json:"processed"`
	Expected  uint64         `json:"expected"`
	DestName  string         `json:"destName"`
	DestPath  string         `json:"destPath"`
	Files     []uint64       `json:"files,omitempty"`
	Bytes     []uint64       `json:"bytes,omitempty"`
	Verify    *ffShareVerify `json:"verify,omitempty"`
}

// ffShareResult is one share of the engine's Sync or Cutover result.
type ffShareResult struct {
	Name     string         `json:"name"`
	Status   string         `json:"status"`
	ExitCode int            `json:"exitCode"`
	Files    []uint64       `json:"files"`
	Bytes    []uint64       `json:"bytes"`
	Message  string         `json:"message"`
	Verify   *ffShareVerify `json:"verify,omitempty"`
}

type ffEngineResult struct {
	Shares   []ffShareResult `json:"shares"`
	Failed   bool            `json:"failed"`
	Canceled bool            `json:"canceled"`
	Created  []struct {
		Name       string   `json:"name"`
		DestName   string   `json:"destName"`
		DestPath   string   `json:"destPath"`
		NotApplied []string `json:"notApplied"`
	} `json:"created"`
	Verification []struct {
		Name      string `json:"name"`
		Verified  bool   `json:"verified"`
		Files     uint64 `json:"files"`
		Different uint64 `json:"different,omitempty"`
		Extra     uint64 `json:"extra,omitempty"`
		SharePath string `json:"sharePath,omitempty"`
		Reachable bool   `json:"reachable,omitempty"`
	} `json:"verification"`
}

// ffEngine runs the engines for the runner. The Windows side implements it;
// tests use a fake.
type ffEngine interface {
	// Engine runs one Migrate-FileShares.ps1 mode for a job (inside the new
	// server when it is another computer). line receives every output line.
	Engine(ctx context.Context, j ffJob, mode string, plan []byte, c ffCreds, line func(string)) (result []byte, exitCode int, err error)
	// Failover runs one Invoke-FileFailover.ps1 mode and returns its result.
	Failover(ctx context.Context, j ffJob, mode string, request map[string]any, c ffCreds) (map[string]any, error)
	// DNSRead and DNSApply use the cutover actions' DNS script.
	DNSRead(server string, items []cxDNSItem) ([]cxDNSPreview, error)
	DNSApply(server string, changes []cxDNSChange) ([]cxDNSChange, error)
}

// ffActivity is what runs for a job now.
type ffActivity struct {
	Kind     string    `json:"kind"` // sync, check, failover, undo
	Started  time.Time `json:"started"`
	Step     string    `json:"step,omitempty"`
	Percent  float64   `json:"percent,omitempty"`
	Item     string    `json:"item,omitempty"`
	cancel   context.CancelFunc
	stopFile bool
}

// ffPreview is a failover preview kept for its approval.
type ffPreview struct {
	SourceDown bool          `json:"sourceDown"`
	Steps      []ffStep      `json:"steps"`
	DNS        []cxDNSChange `json:"dns,omitempty"`
	DNSNote    string        `json:"dnsNote,omitempty"`
	NameNote   string        `json:"nameNote,omitempty"`
	Hash       string        `json:"hash"`
	Confirm    string        `json:"confirm"`
	Notes      []string      `json:"notes,omitempty"`
	// Alert says which files the final copy would remove; the page shows it
	// in the red box of the other file-loss warnings.
	Alert string `json:"alert,omitempty"`
	at    time.Time
}

// ffRunner holds the jobs.
type ffRunner struct {
	mu        sync.Mutex
	path      string
	jobs      []ffJob
	creds     map[string]ffCreds
	active    map[string]*ffActivity
	previews  map[string]*ffPreview
	checks    map[string]map[string]any
	engine    ffEngine
	global    func() vmThrottleSchedule
	lookup    func(string) ([]string, error)
	now       func() time.Time
	log       func(job, text string)
	remember  func(key, user, password string)
	forget    func(key string)
	loadError string
	readOnly  bool  // the unreadable jobs file could not be set aside
	saveErr   error // the last save that failed, nil once one works
	// onHistory, when set, records completed syncs and failovers after r.mu
	// has been released. It must not lock the runner.
	onHistory func(ffHistoryEvent)
}

// ffShareTiming records per-folder lifecycle timestamps parsed from @@MIGRATE@@
// events emitted by Migrate-FileShares.ps1.
type ffShareTiming struct {
	CopyStart   time.Time
	CopyEnd     time.Time
	ShareStart  time.Time
	ShareEnd    time.Time
	VerifyStart time.Time
	VerifyEnd   time.Time
}

// ffRunTracker captures per-folder timing transitions for one engine run
// without acquiring ffRunner.mu.
type ffRunTracker struct {
	mu      sync.Mutex
	now     func() time.Time
	timings map[string]*ffShareTiming
}

func newFFRunTracker(now func() time.Time) *ffRunTracker {
	if now == nil {
		now = time.Now
	}
	return &ffRunTracker{now: now, timings: map[string]*ffShareTiming{}}
}

func (t *ffRunTracker) Wrap(next func(string)) func(string) {
	return func(line string) {
		if i := strings.Index(line, "@@MIGRATE@@"); i >= 0 {
			var ev ffEvent
			if json.Unmarshal([]byte(line[i+len("@@MIGRATE@@"):]), &ev) == nil && ev.Event == "share" && ev.Share != "" {
				at := t.now().UTC()
				key := strings.ToLower(strings.TrimSpace(ev.Share))
				t.mu.Lock()
				st := t.timings[key]
				if st == nil {
					st = &ffShareTiming{}
					t.timings[key] = st
				}
				switch ev.Status {
				case "copying":
					if st.CopyStart.IsZero() {
						st.CopyStart = at
					}
				case "succeeded":
					st.CopyEnd = at
					if st.CopyStart.IsZero() {
						st.CopyStart = at
					}
				case "failed", "canceled":
					switch {
					case !st.VerifyStart.IsZero():
						st.VerifyEnd = at
					case !st.ShareStart.IsZero():
						st.ShareEnd = at
					default:
						st.CopyEnd = at
						if st.CopyStart.IsZero() {
							st.CopyStart = at
						}
					}
				case "sharing":
					if st.ShareStart.IsZero() {
						st.ShareStart = at
					}
				case "verifying":
					if st.VerifyStart.IsZero() {
						st.VerifyStart = at
					}
					if !st.ShareStart.IsZero() && st.ShareEnd.IsZero() {
						st.ShareEnd = at
					}
				case "done", "attention":
					st.VerifyEnd = at
					if st.VerifyStart.IsZero() {
						st.VerifyStart = at
					}
					if !st.ShareStart.IsZero() && st.ShareEnd.IsZero() {
						st.ShareEnd = at
					}
				}
				t.mu.Unlock()
			}
		}
		if next != nil {
			next(line)
		}
	}
}

func (t *ffRunTracker) Snapshot() map[string]ffShareTiming {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]ffShareTiming, len(t.timings))
	for k, v := range t.timings {
		if v != nil {
			out[k] = *v
		}
	}
	return out
}

// ffHistoryEvent carries one completed or failed file-job sync or failover to
// the history store.
type ffHistoryEvent struct {
	Kind       string // "sync" or "failover"
	Job        ffJob
	Initial    bool
	SourceDown bool
	StartedAt  time.Time
	FinishedAt time.Time
	Status     string // ok, warning, failed, canceled
	Error      string
	Result     ffEngineResult
	HasResult  bool
	Timings    map[string]ffShareTiming
	Steps      []ffStep
}

func newFFRunner(path string, engine ffEngine) *ffRunner {
	r := &ffRunner{path: path, creds: map[string]ffCreds{}, active: map[string]*ffActivity{}, previews: map[string]*ffPreview{}, checks: map[string]map[string]any{}, engine: engine, now: time.Now, lookup: net.LookupHost}
	r.load()
	return r
}

func (r *ffRunner) logf(j ffJob, format string, args ...any) {
	if r.log != nil {
		r.log(j.Name, fmt.Sprintf(format, args...))
	}
}

func (r *ffRunner) load() {
	if r.path == "" {
		return
	}
	data, err := os.ReadFile(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		// A file that exists but cannot be read now (another program holds
		// it, access denied) still holds jobs and their Undo records: never
		// start empty and let the next save write over it.
		r.loadError = "The saved folder replication jobs could not be read, so no job can be saved until the file can be read. Check that no other program holds it, then close and open the application again: " + r.path + " (" + err.Error() + ")"
		r.readOnly = true
		return
	}
	var file struct {
		Jobs []ffJob `json:"jobs"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		// Never let the next save write over the jobs it holds (their
		// ownership and Undo records): set the file aside under a name no
		// save uses, and say where it is.
		aside := strings.TrimSuffix(r.path, ".json") + ".unreadable-" + time.Now().UTC().Format("20060102-150405") + ".json"
		if rerr := os.Rename(r.path, aside); rerr != nil {
			r.loadError = "The saved folder replication jobs could not be read, and the file could not be set aside, so no job can be saved until it is fixed or removed: " + r.path + " (" + err.Error() + ")"
			r.readOnly = true
			return
		}
		r.loadError = "The saved folder replication jobs could not be read, so the list starts empty. The file was kept as " + aside + "; its failover and Undo records are in it."
		return
	}
	r.jobs = file.Jobs
	for i := range r.jobs {
		j := &r.jobs[i]
		// A step left running by a stopped application did not finish.
		for k := range j.Steps {
			if j.Steps[k].State == "running" {
				j.Steps[k].State = "failed"
				j.Steps[k].Message = "Stopped when the application closed. Run it again."
				if j.StepsKind == "failover" && j.FailedOverAt.IsZero() {
					j.FailoverError = "The failover stopped when the application closed."
				}
			}
		}
		// A failover the application stopped between two steps (one saved
		// done, the next not started) left changes Undo must be able to
		// put back.
		if j.StepsKind == "failover" && j.Undo != nil && j.FailedOverAt.IsZero() && j.FailoverError == "" {
			j.FailoverError = "The failover stopped when the application closed."
		}
		// An Undo the application stopped (in a step or between two) may
		// already have removed shares, the name or the address, while
		// FailedOverAt is still set: never show that as a working failover.
		if j.StepsKind == "undo" && !j.FailedOverAt.IsZero() && j.FailoverError == "" {
			j.FailoverError = "Undo stopped when the application closed, so some of the failover may already be put back. Run Undo again."
		}
		if err := ffRecheck(*j); err != nil && !j.Paused {
			j.Paused = true
			j.LastError = err.Error()
		}
		for k := range j.Items {
			if j.Items[k].Status == "copying" || j.Items[k].Status == "verifying" || j.Items[k].Status == "sharing" {
				j.Items[k].Status = "waiting"
				j.Items[k].Message = "The copy stopped when the application closed; it runs again by itself."
			}
		}
	}
}

// ffRecheck runs a saved job through the checks Save made, on a copy, so a
// job changed outside the application (a protected folder, a name, a
// limit) never runs.
func ffRecheck(j ffJob) error {
	c := j
	c.Items = append([]ffItem(nil), j.Items...)
	if err := ffCheckJob(&c, ""); err != nil {
		return errors.New("The saved job no longer passes its checks: " + err.Error() + " Open it, fix it and save it again.")
	}
	return nil
}

// LoadError says why the saved jobs could not be read, if they could not.
func (r *ffRunner) LoadError() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loadError
}

// saveLocked writes every job. Its error is kept in saveErr: a failover
// step that cannot save what Undo needs stops before (or right after) its
// change, never carries on with an unrecorded one.
func (r *ffRunner) saveLocked() error {
	r.saveErr = r.writeLocked()
	if r.saveErr != nil && r.log != nil {
		r.log("", r.saveErr.Error())
	}
	return r.saveErr
}

func (r *ffRunner) writeLocked() error {
	if r.path == "" {
		return nil
	}
	if r.readOnly {
		return errors.New(r.loadError)
	}
	data, err := json.MarshalIndent(struct {
		Jobs []ffJob `json:"jobs"`
	}{r.jobs}, "", "  ")
	if err == nil {
		_ = os.MkdirAll(filepath.Dir(r.path), 0700)
		tmp := r.path + ".tmp"
		if err = os.WriteFile(tmp, data, 0600); err == nil {
			err = os.Rename(tmp, r.path)
		}
	}
	if err != nil {
		return errors.New("The folder replication jobs could not be saved to " + r.path + ": " + err.Error() + ". Free space or fix the folder's permissions, then try again.")
	}
	return nil
}

func (r *ffRunner) findLocked(id string) *ffJob {
	for i := range r.jobs {
		if r.jobs[i].ID == id {
			return &r.jobs[i]
		}
	}
	return nil
}

// ffJobView is a job as the page shows it.
type ffJobView struct {
	ffJob
	State      string      `json:"state"`
	Activity   *ffActivity `json:"activity,omitempty"`
	SourceHeld bool        `json:"sourceHeld"`
	TargetHeld bool        `json:"targetHeld"`
	NeedsPass  bool        `json:"needsPassword"`
	Check      any         `json:"check,omitempty"`
	// CopyHeld is true from an Undo until a person starts the copies again.
	CopyHeld bool   `json:"copyHeld,omitempty"`
	CopyRisk string `json:"copyRisk,omitempty"`
	// Kept is true when failing over again leaves the folders as they are.
	Kept bool `json:"kept,omitempty"`
	// UndoFirst is true when users still have the old server after a failover
	// that stopped, so only Undo leads on.
	UndoFirst  bool   `json:"undoFirst,omitempty"`
	TotalBytes uint64 `json:"totalBytes"`
	TotalFiles uint64 `json:"totalFiles"`
}

// ffFirstCopyCut says whether the first copy stopped with the application and
// goes on by itself (rule 601). A copy a person stopped leaves its folders
// canceled, not waiting.
func ffFirstCopyCut(j ffJob) bool {
	if !j.LastSync.IsZero() {
		return false
	}
	for _, it := range j.Items {
		if it.Unfinished && it.Status == "waiting" {
			return true
		}
	}
	return false
}

// ffStateOf is a job's one state.
func ffStateOf(j ffJob, a *ffActivity, needsPass bool) string {
	switch {
	case a != nil && a.Kind == "failover":
		return "failingover"
	case a != nil && a.Kind == "undo":
		return "undoing"
	case !j.FailedOverAt.IsZero() && j.FailoverError != "":
		// Undo failed part way: some shares or the address may already be
		// gone, so the new server is not known to be serving users.
		return "undofailed"
	case !j.FailedOverAt.IsZero():
		return "failedover"
	case a != nil && a.Kind == "sync" && j.LastSync.IsZero():
		return "seeding"
	case a != nil && a.Kind == "sync":
		return "syncing"
	case a != nil:
		return "checking"
	case j.FailoverError != "":
		return "failoverfailed"
	case j.Paused:
		return "paused"
	case needsPass:
		return "needspassword"
	case ffUndoHolds(j):
		return "paused"
	case j.LastError != "":
		return "failed"
	case ffFirstCopyCut(j):
		return "seeding"
	case j.LastSync.IsZero():
		return "new"
	}
	return "insync"
}

func (r *ffRunner) needsPassLocked(j ffJob) bool {
	c := r.creds[j.ID]
	return (j.SourceUser != "" && c.SourcePassword == "") || (j.TargetUser != "" && c.TargetPassword == "")
}

// View lists every job.
func (r *ffRunner) View() []ffJobView {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]ffJobView, 0, len(r.jobs))
	for _, j := range r.jobs {
		v := ffJobView{ffJob: j}
		v.Items = append([]ffItem(nil), j.Items...)
		v.Steps = append([]ffStep(nil), j.Steps...)
		if a := r.active[j.ID]; a != nil {
			copy := *a
			v.Activity = &copy
		}
		c := r.creds[j.ID]
		v.SourceHeld = c.SourcePassword != ""
		v.TargetHeld = c.TargetPassword != ""
		v.NeedsPass = r.needsPassLocked(j)
		v.State = ffStateOf(j, v.Activity, v.NeedsPass)
		if ch, ok := r.checks[j.ID]; ok {
			v.Check = ch
		}
		v.Kept = ffCopiedByFailover(j)
		v.UndoFirst = ffOldStillInUse(j)
		if ffUndoHolds(j) && !ffFailoverHolds(j) {
			v.CopyHeld, v.CopyRisk = true, ffCopyAgainWarning(j)
			// A job undone by a version before 3.6.67 was not paused and
			// still has its next copy's time; it is off all the same.
			v.Paused, v.NextSync = true, time.Time{}
		}
		for _, it := range j.Items {
			v.TotalBytes += it.Bytes
			v.TotalFiles += it.Files
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(a, b int) bool { return strings.ToLower(out[a].Name) < strings.ToLower(out[b].Name) })
	return out
}

// Save creates or changes a job. A job that is copying, failing over or
// failed over cannot change; its folders cannot change once copied.
func (r *ffRunner) Save(in ffJob, c *ffCreds, thisComputer string) (ffJob, error) {
	if err := ffCheckJob(&in, thisComputer); err != nil {
		return ffJob{}, err
	}
	if in.Failover.Name == "dns" {
		if _, err := ffDNSRecordName(in); err != nil {
			return ffJob{}, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.readOnly {
		return ffJob{}, errors.New(r.loadError)
	}
	for _, other := range r.jobs {
		if other.ID != in.ID && strings.EqualFold(other.Name, in.Name) {
			return ffJob{}, fmt.Errorf("A job named %s already exists.", in.Name)
		}
		// A failed-over job keeps its folders reserved: Undo resumes its
		// /MIR copies, which would delete another job's folder inside them.
		if other.ID == in.ID || !ffSameServer(ffTargetHost(other.Target, thisComputer), ffTargetHost(in.Target, thisComputer)) {
			continue
		}
		for _, a := range other.Items {
			for _, b := range in.Items {
				if ffPathsOverlap(a.DestPath, b.DestPath) {
					return ffJob{}, fmt.Errorf("%s is already the copy of the job %s.", a.DestPath, other.Name)
				}
			}
		}
	}
	if in.ID == "" {
		if len(r.jobs) >= ffMaxJobs {
			return ffJob{}, fmt.Errorf("At most %d file replication jobs.", ffMaxJobs)
		}
		in.ID = ffNewID()
		in.CreatedAt = r.now()
		for i := range in.Items {
			in.Items[i].Synced, in.Items[i].Owned, in.Items[i].CreatedShare, in.Items[i].Unfinished = false, false, false, false
			for m := range in.Items[i].AlsoShares {
				in.Items[i].AlsoShares[m].CreatedShare = false
			}
			in.Items[i].Status, in.Items[i].Message = "", ""
		}
		in.LastSync, in.NextSync, in.LastError, in.FailedOverAt, in.Steps, in.Undo = time.Time{}, time.Time{}, "", time.Time{}, nil, nil
		in.LastTry, in.UndoneAt, in.CopyBackAt = time.Time{}, time.Time{}, time.Time{}
		r.jobs = append(r.jobs, in)
	} else {
		old := r.findLocked(in.ID)
		if old == nil {
			return ffJob{}, errors.New("That job no longer exists.")
		}
		if r.active[in.ID] != nil {
			return ffJob{}, errors.New("The job is busy. Change it when this step ends.")
		}
		if !old.FailedOverAt.IsZero() {
			return ffJob{}, errors.New("The job has failed over. Undo the failover before changing it.")
		}
		// A failover that stopped part way keeps what it changed in Undo;
		// changing its settings now could leave a change Undo cannot reverse.
		if ffFailoverHolds(*old) {
			return ffJob{}, errors.New("A failover of this job stopped part way. Fail over again or undo it before changing the job.")
		}
		if !strings.EqualFold(old.Source, in.Source) || !strings.EqualFold(old.Target, in.Target) {
			if !old.LastSync.IsZero() || ffAnyOwned(*old) {
				return ffJob{}, errors.New("The old and new servers cannot change once the job has copied. Make a new job instead.")
			}
		}
		// Keep what the job knows about each folder it copied.
		known := map[string]ffItem{}
		for _, it := range old.Items {
			known[strings.ToLower(it.Name)] = it
		}
		for i := range in.Items {
			// Ownership comes only from the saved job, never the request:
			// clear it first and restore it only for an unchanged folder pair.
			in.Items[i].Synced, in.Items[i].Owned, in.Items[i].CreatedShare, in.Items[i].Unfinished = false, false, false, false
			for m := range in.Items[i].AlsoShares {
				in.Items[i].AlsoShares[m].CreatedShare = false
			}
			in.Items[i].Status, in.Items[i].Message = "", ""
			if k, ok := known[strings.ToLower(in.Items[i].Name)]; ok {
				if !strings.EqualFold(k.DestPath, in.Items[i].DestPath) || !strings.EqualFold(k.Path, in.Items[i].Path) {
					if k.Synced || k.Owned {
						return ffJob{}, fmt.Errorf("%s was already copied; its folders cannot change. Remove it and add it again under another name.", k.Name)
					}
					continue
				}
				in.Items[i].Synced, in.Items[i].Owned, in.Items[i].CreatedShare, in.Items[i].Unfinished = k.Synced, k.Owned, k.CreatedShare, k.Unfinished
				for m := range in.Items[i].AlsoShares {
					in.Items[i].AlsoShares[m].CreatedShare = false
					for _, ks := range k.AlsoShares {
						if strings.EqualFold(ks.DestName, in.Items[i].AlsoShares[m].DestName) {
							in.Items[i].AlsoShares[m].CreatedShare = ks.CreatedShare
						}
					}
				}
				in.Items[i].Status, in.Items[i].Message, in.Items[i].LastSync = k.Status, k.Message, k.LastSync
				in.Items[i].Files, in.Items[i].Bytes, in.Items[i].Copied, in.Items[i].FailedFiles = k.Files, k.Bytes, k.Copied, k.FailedFiles
				in.Items[i].NotCopied = k.NotCopied
			}
		}
		in.CreatedAt, in.LastSync, in.LastTry, in.Failures = old.CreatedAt, old.LastSync, old.LastTry, old.Failures
		in.NextSync, in.LastError, in.Paused = time.Time{}, old.LastError, old.Paused
		in.FailoverError, in.Steps, in.StepsKind, in.Undo, in.UndoneAt, in.SourceAddress = old.FailoverError, old.Steps, old.StepsKind, old.Undo, old.UndoneAt, old.SourceAddress
		in.CopyBackAt = old.CopyBackAt
		*old = in
	}
	if c != nil {
		r.setCredsLocked(in, *c)
	}
	delete(r.previews, in.ID)
	if err := r.saveLocked(); err != nil {
		return ffJob{}, err
	}
	return in, nil
}

// HeldSourcePassword is the old server's password held for a job, only
// while the job still names the same old server and user.
func (r *ffRunner) HeldSourcePassword(id, source, user string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.findLocked(id)
	c := r.creds[id]
	if j == nil || !strings.EqualFold(j.Source, strings.TrimSpace(source)) || !strings.EqualFold(c.SourceUser, strings.TrimSpace(user)) {
		return ""
	}
	return c.SourcePassword
}

// setCredsLocked keeps the accounts in memory (and, through remember, in
// the remembered sign-ins when those are on). An empty password keeps the
// one held for the same user.
func (r *ffRunner) setCredsLocked(j ffJob, c ffCreds) {
	held := r.creds[j.ID]
	if j.SourceUser == "" {
		c.SourcePassword = ""
	} else if c.SourcePassword == "" && strings.EqualFold(held.SourceUser, j.SourceUser) {
		c.SourcePassword = held.SourcePassword
	}
	if j.TargetUser == "" {
		c.TargetPassword = ""
	} else if c.TargetPassword == "" && strings.EqualFold(held.TargetUser, j.TargetUser) {
		c.TargetPassword = held.TargetPassword
	}
	c.SourceUser, c.TargetUser = j.SourceUser, j.TargetUser
	r.creds[j.ID] = c
	if r.remember != nil {
		if c.SourcePassword != "" {
			r.remember(fmt.Sprintf(ffRememberShape, j.ID, "source"), c.SourceUser, c.SourcePassword)
		}
		if c.TargetPassword != "" {
			r.remember(fmt.Sprintf(ffRememberShape, j.ID, "target"), c.TargetUser, c.TargetPassword)
		}
	}
}

// SetPasswords takes the passwords for a job's typed accounts.
func (r *ffRunner) SetPasswords(id, source, target string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.findLocked(id)
	if j == nil {
		return errors.New("That job no longer exists.")
	}
	held := r.creds[id]
	if source != "" {
		held.SourcePassword = source
	}
	if target != "" {
		held.TargetPassword = target
	}
	r.setCredsLocked(*j, held)
	if j.NextSync.After(r.now()) && !r.needsPassLocked(*j) && j.LastError != "" {
		j.NextSync = r.now()
	}
	return nil
}

// Restore puts back remembered passwords after a restart.
func (r *ffRunner) Restore(get func(key string) (user, password string, ok bool)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		c := r.creds[j.ID]
		if u, p, ok := get(fmt.Sprintf(ffRememberShape, j.ID, "source")); ok && strings.EqualFold(u, j.SourceUser) {
			c.SourceUser, c.SourcePassword = u, p
		}
		if u, p, ok := get(fmt.Sprintf(ffRememberShape, j.ID, "target")); ok && strings.EqualFold(u, j.TargetUser) {
			c.TargetUser, c.TargetPassword = u, p
		}
		r.creds[j.ID] = c
	}
}

// Pause and Resume stop and start a job's scheduled copies. Pausing stops a
// running copy (Robocopy resumes from where it stopped next time).
// After an Undo, starting them needs confirm, the old server's name.
func (r *ffRunner) SetPaused(id string, on bool, confirm string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.findLocked(id)
	if j == nil {
		return errors.New("That job no longer exists.")
	}
	if ffFailoverHolds(*j) {
		return errors.New("The job has failed over, or a failover stopped part way; nothing copies until it is undone.")
	}
	if !on {
		if err := r.allowCopyLocked(j, confirm); err != nil {
			return err
		}
	}
	j.Paused = on
	if on {
		if a := r.active[id]; a != nil && a.Kind == "sync" && a.cancel != nil {
			a.cancel()
		}
	} else {
		j.NextSync = r.now()
	}
	r.saveLocked()
	return nil
}

// allowCopyLocked lets a job copy again after an Undo, only when a person
// confirmed it with the old server's name.
func (r *ffRunner) allowCopyLocked(j *ffJob, confirm string) error {
	if !ffUndoHolds(*j) {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(confirm), migrateShortHost(j.Source)) {
		return errors.New("The failover was undone, so nothing copies by itself. " + ffCopyAgainWarning(*j) + " Save those files elsewhere, then start the copies again from Replicate folders.")
	}
	before := j.CopyBackAt
	j.CopyBackAt = r.now()
	if err := r.saveLocked(); err != nil {
		j.CopyBackAt = before
		return err
	}
	return nil
}

// SyncNow asks for a copy at once. After an Undo it needs confirm, the old
// server's name.
func (r *ffRunner) SyncNow(id, confirm string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.findLocked(id)
	if j == nil {
		return errors.New("That job no longer exists.")
	}
	if ffFailoverHolds(*j) {
		return errors.New("The job has failed over, or a failover stopped part way. Undo it to copy again.")
	}
	if r.active[id] != nil {
		return errors.New("The job is already busy.")
	}
	if r.needsPassLocked(*j) {
		return errors.New("Type the job's passwords first.")
	}
	if err := r.allowCopyLocked(j, confirm); err != nil {
		return err
	}
	j.Paused = false
	j.NextSync = r.now()
	r.saveLocked()
	return nil
}

// Stop stops what runs for a job now. A failover or undo stops after the
// step that runs.
func (r *ffRunner) Stop(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.active[id]
	if a == nil {
		return errors.New("Nothing runs for this job now.")
	}
	if a.Kind == "failover" || a.Kind == "undo" {
		a.stopFile = true
		return nil
	}
	if a.cancel != nil {
		a.cancel()
	}
	return nil
}

// Delete removes a job. The copies stay where they are.
func (r *ffRunner) Delete(id, confirm string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.jobs {
		if r.jobs[i].ID != id {
			continue
		}
		if r.active[id] != nil {
			return errors.New("The job is busy. Stop it first.")
		}
		if strings.TrimSpace(confirm) != r.jobs[i].Name {
			return fmt.Errorf("Confirm with the job's name, %s, to delete it.", r.jobs[i].Name)
		}
		if ffFailoverHolds(r.jobs[i]) {
			if r.jobs[i].FailedOverAt.IsZero() {
				return errors.New("A failover of this job stopped part way and changed things that Undo puts back. Undo it, or fail over again to finish, before you delete the job.")
			}
			return errors.New("The job has failed over. Undo the failover first; deleting the job would lose what Undo puts back.")
		}
		r.jobs = append(r.jobs[:i], r.jobs[i+1:]...)
		delete(r.creds, id)
		delete(r.previews, id)
		delete(r.checks, id)
		if r.forget != nil {
			r.forget(fmt.Sprintf(ffRememberShape, id, "source"))
			r.forget(fmt.Sprintf(ffRememberShape, id, "target"))
		}
		r.saveLocked()
		return nil
	}
	return errors.New("That job no longer exists.")
}

// Forget clears the passwords held for a job, in memory and remembered,
// and keeps the job, its schedule and its recorded failover steps.
func (r *ffRunner) Forget(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.jobs {
		if r.jobs[i].ID == id {
			delete(r.creds, id)
			if r.forget != nil {
				r.forget(fmt.Sprintf(ffRememberShape, id, "source"))
				r.forget(fmt.Sprintf(ffRememberShape, id, "target"))
			}
			return nil
		}
	}
	return errors.New("That job no longer exists.")
}

// begin marks a job busy; it returns the job and its accounts.
func (r *ffRunner) begin(id, kind string) (ffJob, ffCreds, context.Context, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.findLocked(id)
	if j == nil {
		return ffJob{}, ffCreds{}, nil, errors.New("That job no longer exists.")
	}
	if r.active[id] != nil {
		return ffJob{}, ffCreds{}, nil, errors.New("The job is already busy.")
	}
	if r.needsPassLocked(*j) {
		return ffJob{}, ffCreds{}, nil, errors.New("Type the job's passwords first.")
	}
	// The saved file can be changed outside the application, so every
	// copy, check, failover and undo checks the job again first.
	if err := ffRecheck(*j); err != nil {
		return ffJob{}, ffCreds{}, nil, err
	}
	if kind == "sync" {
		running := 0
		for _, a := range r.active {
			if a.Kind == "sync" {
				running++
			}
		}
		if running >= ffMaxAtOnce {
			// The job stays due: the scheduler starts it when a copy ends.
			return ffJob{}, ffCreds{}, nil, fmt.Errorf("%d copies run now. This one starts when one of them ends.", running)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.active[id] = &ffActivity{Kind: kind, Started: r.now(), cancel: cancel}
	return *j, r.creds[id], ctx, nil
}

func (r *ffRunner) end(id string) {
	r.mu.Lock()
	if a := r.active[id]; a != nil && a.cancel != nil {
		a.cancel()
	}
	delete(r.active, id)
	r.mu.Unlock()
}

// lineFor applies the engine's output lines to a job.
func (r *ffRunner) lineFor(j ffJob) func(string) {
	return func(line string) {
		if i := strings.Index(line, "@@MIGRATE@@"); i >= 0 {
			var ev ffEvent
			if json.Unmarshal([]byte(line[i+len("@@MIGRATE@@"):]), &ev) != nil {
				return
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			job := r.findLocked(j.ID)
			if job == nil {
				return
			}
			if job.noteShareOwnership(ev) {
				// Kept at once, so a stop before the engine's result still
				// leaves Undo and a new failover knowing the share is ours.
				r.saveLocked()
			}
			for k := range job.Items {
				it := &job.Items[k]
				if !strings.EqualFold(it.Name, ev.Share) {
					continue
				}
				switch ev.Event {
				case "share":
					it.Status, it.Message = ev.Status, ev.Message
					if ev.Status == "copying" {
						// The engine checked the folder was empty (or ours)
						// before it starts writing: keep that, and that this
						// pass is unfinished, before any file lands, so a stop
						// part way is never read back as a whole copy.
						it.Owned = true
						r.saveLocked()
					}
					if a := r.active[j.ID]; a != nil {
						a.Item = it.Name
					}
				case "progress":
					it.Percent = ev.Percent
					if a := r.active[j.ID]; a != nil {
						a.Item, a.Percent = it.Name, ffJobPercent(job.Items, k, ev.Percent)
					}
				}
			}
			if ev.Event == "error" && ev.Message != "" {
				job.LastError = ev.Message
			}
			return
		}
		r.logf(j, "%s", line)
	}
}

// ffJobPercent spreads one folder's percent over the job.
func ffJobPercent(items []ffItem, index int, percent float64) float64 {
	if len(items) == 0 {
		return 0
	}
	return (float64(index) + percent/100) / float64(len(items)) * 100
}

// applyResultLocked records a Sync or Cutover result on the job's folders.
func (j *ffJob) applyResult(res ffEngineResult, now time.Time) (failed []string) {
	for _, s := range res.Shares {
		for k := range j.Items {
			it := &j.Items[k]
			if !strings.EqualFold(it.Name, s.Name) {
				continue
			}
			it.Status, it.Message, it.Percent = s.Status, s.Message, 0
			if len(s.Files) == 6 {
				it.Files, it.Copied, it.FailedFiles = s.Files[0], s.Files[1], s.Files[4]
			}
			it.NotCopied = nil
			if s.Verify != nil {
				it.NotCopied = append([]ffFailedFile(nil), s.Verify.FailedFiles...)
			}
			if len(s.Bytes) == 6 {
				it.Bytes = s.Bytes[0]
			}
			if s.Status == "succeeded" || s.Status == "done" || s.Status == "copied" || s.Status == "attention" {
				it.Synced = true
				it.Unfinished = false
				it.LastSync = now
			}
			if s.Status == "failed" {
				failed = append(failed, it.Name+": "+s.Message)
			}
		}
	}
	return failed
}

// bandwidthFor is the lower of the job's own limit and the global
// production limit in force now (Help > Settings).
func (r *ffRunner) bandwidthFor(j ffJob) int {
	var global vmThrottleSchedule
	if r.global != nil {
		global = r.global()
	}
	return migrateBandwidthMbps(r.now(), vmThrottleSchedule{LimitMbps: j.BandwidthMbps}, global)
}

// RunSync copies a job once.
func (r *ffRunner) RunSync(id string) error {
	j, c, ctx, err := r.begin(id, "sync")
	if err != nil {
		return err
	}
	defer r.end(id)
	if ffFailoverHolds(j) {
		return errors.New("The job has failed over, or a failover stopped part way. Undo it to copy again.")
	}
	if ffUndoHolds(j) {
		return errors.New("The failover was undone, so nothing copies until you start the copies again.")
	}
	started := r.now().UTC()
	wasInitial := j.LastSync.IsZero()
	tracker := newFFRunTracker(r.now)
	r.mu.Lock()
	if job := r.findLocked(id); job != nil {
		job.LastTry = started
		for k := range job.Items {
			job.Items[k].Status, job.Items[k].Message = "waiting", "Waiting for its turn in this copy."
			job.Items[k].Unfinished = true
		}
		// Saved before the engine starts, so a restart part way through
		// shows these folders as unfinished.
		r.saveLocked()
	}
	r.mu.Unlock()
	r.logf(j, "Copying %d folder(s) from %s.", len(j.Items), j.Source)
	paced := j
	paced.BandwidthMbps = r.bandwidthFor(j)
	raw, code, runErr := r.engine.Engine(ctx, j, "Sync", ffEnginePlan(paced, false, false), c, tracker.Wrap(r.lineFor(j)))
	var res ffEngineResult
	hasRes := false
	if runErr == nil && json.Unmarshal(raw, &res) == nil {
		hasRes = true
	}
	r.mu.Lock()
	job := r.findLocked(id)
	if job == nil {
		r.mu.Unlock()
		return nil
	}
	now := r.now()
	failed := job.applyResult(res, now)
	ok := runErr == nil && !res.Failed && !res.Canceled && code == 0 && len(failed) == 0 && len(res.Shares) > 0
	histStatus, histErr := "ok", ""
	switch {
	case ctx.Err() != nil || res.Canceled:
		histStatus = "canceled"
		job.LastError = ""
		job.NextSync = now.Add(time.Duration(job.Minutes) * time.Minute)
		for k := range job.Items {
			if job.Items[k].Status == "waiting" || job.Items[k].Status == "copying" {
				job.Items[k].Status, job.Items[k].Message = "canceled", "Stopped. The next copy continues where this one stopped."
			}
		}
		r.logf(*job, "The copy was stopped.")
	case ok:
		for _, it := range job.Items {
			if it.FailedFiles > 0 {
				histStatus = "warning"
				break
			}
		}
		job.LastSync, job.LastError, job.Failures = now, "", 0
		job.NextSync = ffNextAfter(*job, now, true)
		r.logf(*job, "Copied every folder.")
	default:
		histStatus = "failed"
		job.Failures++
		switch {
		case runErr != nil:
			job.LastError = runErr.Error()
		case len(failed) > 0:
			job.LastError = strings.Join(failed, " ")
		case job.LastError == "":
			job.LastError = fmt.Sprintf("The copy ended with code %d. Open the log for why.", code)
		}
		histErr = job.LastError
		// Folders that did copy still count as a recent copy.
		if len(failed) < len(job.Items) && len(res.Shares) > 0 {
			job.LastSync = now
		}
		job.NextSync = ffNextAfter(*job, now, false)
		r.logf(*job, "The copy failed: %s", job.LastError)
	}
	r.saveLocked()
	jobCopy := *job
	jobCopy.Items = append([]ffItem(nil), job.Items...)
	onHistory := r.onHistory
	r.mu.Unlock()
	if onHistory != nil {
		onHistory(ffHistoryEvent{
			Kind:       "sync",
			Job:        jobCopy,
			Initial:    wasInitial,
			StartedAt:  started,
			FinishedAt: now.UTC(),
			Status:     histStatus,
			Error:      histErr,
			Result:     res,
			HasResult:  hasRes,
			Timings:    tracker.Snapshot(),
		})
	}
	return nil
}

// RunCheck checks a job without copying (the engine's Precheck): paths,
// space, permissions and folders that hold files that did not come from
// this job.
func (r *ffRunner) RunCheck(id string) error {
	j, c, ctx, err := r.begin(id, "check")
	if err != nil {
		return err
	}
	defer r.end(id)
	raw, _, runErr := r.engine.Engine(ctx, j, "Precheck", ffEnginePlan(j, false, false), c, r.lineFor(j))
	r.mu.Lock()
	defer r.mu.Unlock()
	if runErr != nil {
		r.checks[id] = map[string]any{"error": runErr.Error(), "at": r.now()}
		return nil
	}
	var answer map[string]any
	if json.Unmarshal(raw, &answer) != nil {
		answer = map[string]any{"error": "The check gave no answer. Open the log for why."}
	}
	answer["at"] = r.now()
	r.checks[id] = answer
	return nil
}

// Preview works out a failover and keeps it for its approval.
func (r *ffRunner) Preview(id string, sourceDown bool) (*ffPreview, error) {
	r.mu.Lock()
	j := r.findLocked(id)
	if j == nil {
		r.mu.Unlock()
		return nil, errors.New("That job no longer exists.")
	}
	job := *j
	busy := r.active[id] != nil
	r.mu.Unlock()
	if busy {
		return nil, errors.New("The job is busy. Fail over when this step ends, or stop it.")
	}
	if !job.FailedOverAt.IsZero() {
		return nil, errors.New("The job has already failed over.")
	}
	if job.LastSync.IsZero() {
		return nil, errors.New("Nothing has been copied yet. Fail over after the first copy finishes.")
	}
	if job.Undo != nil && job.StepsKind == "undo" {
		return nil, errors.New("An Undo of this job stopped part way. Run Undo again before failing over.")
	}
	copied := ffCopiedByFailover(job)
	if !sourceDown && !copied && ffUndoHolds(job) {
		return nil, errors.New("A final copy would delete or replace files saved on " + ffTargetWords(job) + " since the failover that was undone. Save those files elsewhere and start the copies again first. If " + job.Source + " is down, tick that, and the folders are shared as they are.")
	}
	if ffOldStillInUse(job) {
		if !sourceDown {
			return nil, errors.New("Choose Undo failover first: the last one stopped after its final copy, and nothing is copied when it goes on. " + ffUndoFirst(job) + " If " + job.Source + " is broken and off, tick that it is down.")
		}
		r.mu.Lock()
		c := r.creds[id]
		r.mu.Unlock()
		if answer, err := r.engine.Failover(context.Background(), job, "Probe", map[string]any{}, c); err == nil {
			if up, _ := answer["answers"].(bool); up {
				return nil, errors.New("Choose Undo failover instead: " + job.Source + " still answers. " + ffUndoFirst(job))
			}
		}
	}
	p := &ffPreview{SourceDown: sourceDown, Steps: ffFailoverSteps(job, sourceDown), Confirm: migrateShortHost(job.Source), at: r.now()}
	if copied {
		p.Steps[0].Title = "Keep the folders the last try copied and shared"
		p.Notes = append(p.Notes, "The last try already copied and shared the folders, so they are not copied again: a copy would remove what users saved on the new server since.")
		if !job.Undo.SourceWasOff {
			p.Alert = "Files saved on " + job.Source + " after the last try's final copy will be missing on the new server. They stay on " + job.Source + "."
		}
	} else if sourceDown {
		never, partial := ffIncompleteItems(job)
		if len(never) > 0 {
			return nil, fmt.Errorf("No copy of %s has finished yet, so failing over without a final copy would share an incomplete folder. Copy again, or take it out of the job with Change.", strings.Join(never, ", "))
		}
		if len(partial) > 0 {
			p.Notes = append(p.Notes, "The last copy of "+strings.Join(partial, ", ")+" did not finish: those folders hold the files of their last complete copy and whatever that copy reached. Failing over shares them as they are.")
		}
		p.Notes = append(p.Notes, "No final copy: changes made on the old server since "+uiWhen(job.LastSync)+" are not on the new server.")
	} else {
		if job.Undo != nil && len(job.Undo.Shares) > 0 {
			// The last try made shares but its copy did not match, so only
			// another copy can finish it. Say what that costs first.
			p.Alert = "The last try already shared " + strings.Join(job.Undo.Shares, ", ") + " on the new server. This final copy deletes or replaces files saved there since. Save the ones you still need to another folder first."
		}
		p.Notes = append(p.Notes, "Ask users to save and close their files first: changes made after the final copy stay on the old server.")
	}
	if job.Failover.Name == "dns" {
		r.mu.Lock()
		c := r.creds[id]
		r.mu.Unlock()
		target, err := r.engine.Failover(context.Background(), job, "ReadTarget", map[string]any{}, c)
		newIP := ""
		if err == nil {
			newIP, _ = target["address"].(string)
		}
		if newIP == "" {
			p.DNSNote = "The new server's address could not be read, so the DNS change cannot be shown yet."
		} else {
			recordName, nerr := ffDNSRecordName(job)
			if nerr != nil {
				return nil, nerr
			}
			item := cxDNSItem{Key: job.ID, VM: job.Source, Name: recordName, Zone: ffDNSZone(job), New: newIP}
			// The address kept from the first try is used only while that
			// failover attempt still holds changes or stopped part way: the
			// A record may already point at the new server then. A new
			// attempt reads the old server's address again.
			held := ffFailoverHolds(job) || job.FailoverError != ""
			if held {
				item.Old = job.SourceAddress
			}
			if item.Old == "" {
				if ips, lerr := r.lookup(job.Source); lerr == nil {
					item.Old = ffFirstIPv4(ips, newIP)
				}
				r.mu.Lock()
				if jj := r.findLocked(id); jj != nil && jj.SourceAddress != item.Old && (item.Old != "" || !held) {
					jj.SourceAddress = item.Old
					r.saveLocked()
				}
				r.mu.Unlock()
			}
			var previews []cxDNSPreview
			var derr error
			switch {
			case item.Zone == "":
				p.DNSNote = "No DNS zone is known for " + job.Source + ". Type the zone in the job's failover settings, or use the old server's full name."
			case item.Old == "":
				p.DNSNote = "The old server's IPv4 address could not be found, so the DNS change cannot be shown. Check that its name still resolves to an IPv4 address."
			case item.Old == item.New:
				p.DNSNote = "The old server's name already points at the new server's address."
			default:
				previews, derr = r.engine.DNSRead(job.Failover.DNSServer, []cxDNSItem{item})
			}
			if p.DNSNote != "" {
			} else if derr != nil {
				p.DNSNote = "The DNS server could not be read: " + derr.Error()
			} else if len(previews) > 0 {
				p.DNS = previews[0].Changes
				if previews[0].Block != "" {
					p.DNSNote = previews[0].Block
				}
			}
		}
	}
	if names := ffOldNames(job); len(names) > 0 {
		r.mu.Lock()
		c := r.creds[id]
		r.mu.Unlock()
		answer, err := r.engine.Failover(context.Background(), job, "ReadNames", map[string]any{"names": names}, c)
		p.NameNote = ffNameNote(job, answer, err)
	}
	p.Hash = ffFailoverHash(job, sourceDown, p.DNS)
	r.mu.Lock()
	r.previews[id] = p
	r.mu.Unlock()
	return p, nil
}

// StartFailover checks the approval and runs the failover in the
// background.
func (r *ffRunner) StartFailover(id, hash, confirm string, onDone func()) error {
	r.mu.Lock()
	p := r.previews[id]
	r.mu.Unlock()
	if p == nil || r.now().Sub(p.at) > ffPreviewFor {
		return errors.New("Show the failover steps again: the preview is missing or over 30 minutes old.")
	}
	if p.Hash != hash {
		return errors.New("The job changed since the preview. Show the failover steps again.")
	}
	if !strings.EqualFold(strings.TrimSpace(confirm), p.Confirm) {
		return fmt.Errorf("Confirm with the old server's name, %s.", p.Confirm)
	}
	if p.DNSNote != "" && len(p.DNS) == 0 {
		return errors.New(p.DNSNote)
	}
	j, c, ctx, err := r.begin(id, "failover")
	if err != nil {
		return err
	}
	// A copy that ran since the preview can change what the job holds (a
	// folder left part copied): the approval covers only the job as it was.
	if ffFailoverHash(j, p.SourceDown, p.DNS) != hash {
		r.end(id)
		r.mu.Lock()
		delete(r.previews, id)
		r.mu.Unlock()
		return errors.New("The job changed since the preview. Show the failover steps again.")
	}
	r.mu.Lock()
	job := r.findLocked(id)
	before := *job
	copied := ffCopiedByFailover(*job)
	job.Steps, job.StepsKind, job.FailoverError = append([]ffStep(nil), p.Steps...), "failover", ""
	// A failover that stopped part way keeps what it already changed, so a
	// retry (which finds those changes in place and records nothing new)
	// never loses them from Undo.
	if job.Undo == nil {
		job.Undo = &ffUndo{SourceWasOff: p.SourceDown}
	} else if copied && !job.Undo.Copied {
		undo := *job.Undo
		undo.Copied = true
		job.Undo = &undo
	}
	delete(r.previews, id)
	if err := r.saveLocked(); err != nil {
		*job = before
		r.mu.Unlock()
		r.end(id)
		return err
	}
	r.mu.Unlock()
	go func() {
		defer func() {
			r.end(id)
			if onDone != nil {
				onDone()
			}
		}()
		r.runFailover(ctx, j, c, *p)
	}()
	return nil
}

// stepLocked changes one step of a job.
func (r *ffRunner) setStep(id, step, state, message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.findLocked(id)
	if j == nil {
		return
	}
	now := r.now()
	for k := range j.Steps {
		if j.Steps[k].ID == step {
			j.Steps[k].State, j.Steps[k].Message, j.Steps[k].At = state, message, now
			if state == "running" {
				j.Steps[k].StartedAt = now.UTC()
				j.Steps[k].DurationSeconds = 0
			} else if !j.Steps[k].StartedAt.IsZero() && now.UTC().After(j.Steps[k].StartedAt) {
				j.Steps[k].DurationSeconds = now.UTC().Sub(j.Steps[k].StartedAt).Seconds()
			}
		}
	}
	if a := r.active[id]; a != nil && state == "running" {
		a.Step = step
	}
	r.saveLocked()
}

func (r *ffRunner) stopAsked(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.active[id]
	return a != nil && a.stopFile
}

func (r *ffRunner) undoChange(id string, fn func(u *ffUndo)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j := r.findLocked(id); j != nil {
		if j.Undo == nil {
			j.Undo = &ffUndo{}
		}
		fn(j.Undo)
		return r.saveLocked()
	}
	return nil
}

// ffUnrecorded says a change was made but Undo's record of it could not
// be saved.
func ffUnrecorded(what string, err error) error {
	return errors.New(what + " was made, but its Undo record could not be saved, so the failover stops here. " + err.Error())
}

// runFailover runs the failover's steps in order and stops at the first
// failure; every change is recorded for Undo before the next step.
func (r *ffRunner) runFailover(ctx context.Context, j ffJob, c ffCreds, p ffPreview) {
	failoverStart := r.now().UTC()
	var copyRes ffEngineResult
	hasCopyRes := false
	var copyTimings map[string]ffShareTiming

	emitFailover := func(status, errMsg string) {
		r.mu.Lock()
		onHistory := r.onHistory
		job := r.findLocked(j.ID)
		var jobCopy ffJob
		var stepsCopy []ffStep
		if job != nil {
			jobCopy = *job
			jobCopy.Items = append([]ffItem(nil), job.Items...)
			stepsCopy = append([]ffStep(nil), job.Steps...)
		} else {
			jobCopy = j
		}
		r.mu.Unlock()
		if onHistory != nil {
			onHistory(ffHistoryEvent{
				Kind:       "failover",
				Job:        jobCopy,
				SourceDown: p.SourceDown,
				StartedAt:  failoverStart,
				FinishedAt: r.now().UTC(),
				Status:     status,
				Error:      errMsg,
				Result:     copyRes,
				HasResult:  hasCopyRes,
				Timings:    copyTimings,
				Steps:      stepsCopy,
			})
		}
	}

	fail := func(step, message string, status string) {
		r.mu.Lock()
		if job := r.findLocked(j.ID); job != nil && ffOldStillInUse(*job) {
			message = strings.TrimSpace(message) + " " + ffUndoFirst(*job)
		}
		r.mu.Unlock()
		r.setStep(j.ID, step, "failed", message)
		r.mu.Lock()
		if job := r.findLocked(j.ID); job != nil {
			job.FailoverError = message
			for k := range job.Steps {
				if job.Steps[k].State == "todo" {
					job.Steps[k].State, job.Steps[k].Message = "skipped", "Not run because an earlier step failed."
				}
			}
		}
		r.saveLocked()
		r.mu.Unlock()
		r.logf(j, "Failover stopped: %s", message)
		emitFailover(status, message)
	}
	r.logf(j, "Failover started.")
	copied := ffCopiedByFailover(j)
	for _, s := range p.Steps {
		if r.stopAsked(j.ID) {
			fail(s.ID, "Stopped before this step. Undo puts back what ran.", "canceled")
			return
		}
		r.setStep(j.ID, s.ID, "running", "")
		var msg string
		var err error
		switch s.ID {
		case "copy":
			if copied {
				msg = "Copied and shared by the last try. Nothing was copied again."
				break
			}
			var res ffEngineResult
			var gotRes bool
			var timings map[string]ffShareTiming
			msg, res, gotRes, timings, err = r.failoverCopy(ctx, j, c, p.SourceDown)
			copyRes, hasCopyRes, copyTimings = res, gotRes, timings
			if err == nil {
				if serr := r.undoChange(j.ID, func(u *ffUndo) { u.Copied = true }); serr != nil {
					err = ffUnrecorded("The final copy", serr)
				}
			}
		case "shutdown":
			msg, err = r.failoverShutdown(ctx, j, c)
		case "address":
			msg, err = r.failoverAddress(ctx, j, c)
		case "name":
			msg, err = r.failoverName(ctx, j, c, p)
		case "signin":
			msg, err = r.failoverSignIn(ctx, j, c)
		}
		if err == nil {
			// Shares the engine claimed while copying are saved as they
			// come; a save that failed then leaves them out of Undo.
			r.mu.Lock()
			if r.saveErr != nil {
				err = ffUnrecorded("This step's change", r.saveErr)
			}
			r.mu.Unlock()
		}
		if err != nil {
			if s.ID == "shutdown" {
				r.giveNamesBack(j, c)
			}
			fail(s.ID, err.Error(), "failed")
			return
		}
		r.setStep(j.ID, s.ID, "done", msg)
	}
	r.mu.Lock()
	if job := r.findLocked(j.ID); job != nil {
		job.FailedOverAt, job.FailoverError, job.Paused = r.now(), "", false
		job.LastError, job.Failures = "", 0
		job.NextSync = time.Time{}
	}
	r.saveLocked()
	r.mu.Unlock()
	r.logf(j, "Failover finished.")
	emitFailover("ok", "")
}

// giveNamesBack lets the old server answer for its own name again when it
// refused the shutdown: DNS still points at it, so new connections by that
// name would open nowhere until somebody undoes the failover (rule 496).
func (r *ffRunner) giveNamesBack(j ffJob, c ffCreds) {
	r.mu.Lock()
	job := r.findLocked(j.ID)
	if job == nil || job.Undo == nil || job.Undo.ShutDown || len(job.Undo.Names) == 0 {
		r.mu.Unlock()
		return
	}
	names := append([]string(nil), job.Undo.Names...)
	r.mu.Unlock()
	// Not the failover's own context: Stop may have ended that.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, err := r.engine.Failover(ctx, j, "RemoveNames", map[string]any{"spns": names}, c)
	if err == nil {
		err = r.undoChange(j.ID, func(u *ffUndo) { u.Names = nil })
	}
	if err != nil {
		r.logf(j, "The old name could not be given back to %s: %v", j.Source, err)
		return
	}
	r.setStep(j.ID, "signin", "failed", "Given back to "+j.Source+", because it did not shut down.")
}

// recordCreatedShare keeps a share of the new server as this job's own: a
// new failover may use it again and Undo removes it (only while it still
// points at the copied folder).
func (j *ffJob) recordCreatedShare(name, destName, destPath string) {
	if destName == "" {
		return
	}
	for k := range j.Items {
		it := &j.Items[k]
		if strings.EqualFold(it.DestName, destName) {
			it.CreatedShare = true
		}
		for m := range it.AlsoShares {
			if strings.EqualFold(it.AlsoShares[m].DestName, destName) {
				it.AlsoShares[m].CreatedShare = true
			}
		}
	}
	if j.Undo == nil {
		j.Undo = &ffUndo{}
	}
	for _, n := range j.Undo.Shares {
		if strings.EqualFold(n, destName) {
			return
		}
	}
	j.Undo.Shares = append(j.Undo.Shares, destName)
	j.Undo.SharePaths = append(j.Undo.SharePaths, destPath)
}

// noteShareOwnership records a share as the engine makes it, before its
// result: at "claim", which the engine sends only once it found no share of
// that name and just before it creates one (so any share of that name from
// then on is this job's, even when the engine stops mid-creation), and at
// "created" once the share exists.
func (j *ffJob) noteShareOwnership(ev ffEvent) bool {
	if ev.Event != "claim" && ev.Event != "created" {
		return false
	}
	j.recordCreatedShare(ev.Share, ev.DestName, ev.DestPath)
	return true
}

func (r *ffRunner) failoverCopy(ctx context.Context, j ffJob, c ffCreds, sourceDown bool) (string, ffEngineResult, bool, map[string]ffShareTiming, error) {
	tracker := newFFRunTracker(r.now)
	if !sourceDown {
		// The final pass writes into the folders too: mark them first.
		r.mu.Lock()
		if job := r.findLocked(j.ID); job != nil {
			for k := range job.Items {
				job.Items[k].Unfinished = true
			}
			r.saveLocked()
		}
		r.mu.Unlock()
	}
	raw, code, err := r.engine.Engine(ctx, j, "Cutover", ffEnginePlan(j, true, sourceDown), c, tracker.Wrap(r.lineFor(j)))
	timings := tracker.Snapshot()
	if err != nil {
		return "", ffEngineResult{}, false, timings, err
	}
	var res ffEngineResult
	hasRes := json.Unmarshal(raw, &res) == nil
	r.mu.Lock()
	job := r.findLocked(j.ID)
	var failed []string
	if job != nil {
		failed = job.applyResult(res, r.now())
		for _, cr := range res.Created {
			job.recordCreatedShare(cr.Name, cr.DestName, cr.DestPath)
		}
		r.saveLocked()
	}
	r.mu.Unlock()
	if res.Canceled {
		return "", res, hasRes, timings, errors.New("The final copy was stopped. Fail over again.")
	}
	if res.Failed || code != 0 || len(failed) > 0 {
		if len(failed) > 0 {
			return "", res, hasRes, timings, errors.New(strings.Join(failed, " "))
		}
		return "", res, hasRes, timings, fmt.Errorf("The final copy or the shares failed (code %d). Open the log for why, then fail over again.", code)
	}
	notApplied := []string{}
	for _, cr := range res.Created {
		if len(cr.NotApplied) > 0 {
			notApplied = append(notApplied, cr.DestName+" ("+strings.Join(cr.NotApplied, ", ")+")")
		}
	}
	if len(notApplied) > 0 {
		return "", res, hasRes, timings, errors.New("These shares were made but some of their old permissions could not be applied, so users would be refused: " + strings.Join(notApplied, "; ") + ". Undo, or fix the accounts on the new server and fail over again.")
	}
	unverified := []string{}
	for _, v := range res.Verification {
		if !v.Verified {
			unverified = append(unverified, v.Name)
		}
	}
	if len(unverified) > 0 {
		return "", res, hasRes, timings, errors.New("These folders still differ from the old server, usually because users changed files during the final copy: " + strings.Join(unverified, ", ") + ". Fail over again.")
	}
	if sourceDown {
		return fmt.Sprintf("%d folder(s) kept as of the last copy; %d shared.", len(j.Items), len(res.Created)), res, hasRes, timings, nil
	}
	return fmt.Sprintf("Every folder matches the old server; %d shared.", len(res.Created)), res, hasRes, timings, nil
}

func (r *ffRunner) failoverShutdown(ctx context.Context, j ffJob, c ffCreds) (string, error) {
	if _, err := r.engine.Failover(ctx, j, "Shutdown", map[string]any{}, c); err != nil {
		return "", err
	}
	if err := r.undoChange(j.ID, func(u *ffUndo) { u.ShutDown, u.StillOn = true, false }); err != nil {
		return "", ffUnrecorded("The shutdown", err)
	}
	deadline := r.now().Add(ffWaitOffFor)
	for {
		answer, err := r.engine.Failover(ctx, j, "Probe", map[string]any{}, c)
		if err == nil {
			if up, _ := answer["answers"].(bool); !up {
				return j.Source + " is off.", nil
			}
		}
		if r.now().After(deadline) {
			// Whoever has a file open there can still save it (rule 496).
			if err := r.undoChange(j.ID, func(u *ffUndo) { u.StillOn = true }); err != nil {
				return "", ffUnrecorded("The shutdown", err)
			}
			return "", fmt.Errorf("%s still answers 10 minutes after it was asked to shut down.", j.Source)
		}
		select {
		case <-ctx.Done():
			return "", errors.New("Stopped while waiting for the old server to shut down.")
		case <-time.After(10 * time.Second):
		}
	}
}

func (r *ffRunner) failoverAddress(ctx context.Context, j ffJob, c ffCreds) (string, error) {
	addr := j.Failover.Address
	claimed := false
	r.mu.Lock()
	if jj := r.findLocked(j.ID); jj != nil && jj.Undo != nil && jj.Undo.Address == addr {
		claimed = true
	}
	r.mu.Unlock()
	if !claimed {
		// The claim is saved before the address is added, so an application
		// or PowerShell that stops part way still leaves Undo a record of
		// it. An address the new server had before is never claimed.
		cur, err := r.engine.Failover(ctx, j, "ReadTarget", map[string]any{}, c)
		if err != nil {
			return "", fmt.Errorf("The new server's addresses could not be read: %v", err)
		}
		if ffHasAddress(cur, ffAddressHost(addr)) {
			return "The new server already had it.", nil
		}
		if err := r.undoChange(j.ID, func(u *ffUndo) { u.Address, u.Adapter = addr, j.Failover.Adapter }); err != nil {
			return "", errors.New("Nothing was changed: the address's Undo record could not be saved. " + err.Error())
		}
	}
	answer, err := r.engine.Failover(ctx, j, "TakeAddress", map[string]any{"address": addr, "adapter": j.Failover.Adapter}, c)
	if err != nil {
		return "", err
	}
	adapter, _ := answer["adapter"].(string)
	if adapter != "" {
		if err := r.undoChange(j.ID, func(u *ffUndo) { u.Adapter = adapter }); err != nil {
			return "", ffUnrecorded("The address", err)
		}
	}
	return "Added to " + adapter + ".", nil
}

// ffAddressHost is the address part of address/prefix.
func ffAddressHost(addr string) string {
	if i := strings.IndexByte(addr, '/'); i >= 0 {
		return addr[:i]
	}
	return addr
}

// ffHasAddress reports whether a ReadTarget answer lists the address.
func ffHasAddress(answer map[string]any, host string) bool {
	list, _ := answer["addresses"].([]any)
	for _, x := range list {
		if m, ok := x.(map[string]any); ok {
			if a, _ := m["address"].(string); a == host {
				return true
			}
		}
	}
	return false
}

func (r *ffRunner) failoverName(ctx context.Context, j ffJob, c ffCreds, p ffPreview) (string, error) {
	switch j.Failover.Name {
	case "alias":
		// Saved before netdom runs: an answer lost after the name was
		// added must still be undone.
		host, _ := os.Hostname()
		on := ffTargetHost(j.Target, host)
		// A name the new server already answers to (another job's
		// failover, or one added by hand) is never claimed, so this
		// job's Undo can never remove it. A claim an earlier try of this
		// job saved stays: that try may have added the name.
		r.mu.Lock()
		claimed := false
		if cur := r.findLocked(j.ID); cur != nil && cur.Undo != nil && cur.Undo.Alias != "" {
			claimed = true
		}
		r.mu.Unlock()
		if !claimed {
			answer, err := r.engine.Failover(ctx, j, "ReadAlias", map[string]any{"alias": j.Source, "on": on}, c)
			if err != nil {
				return "", fmt.Errorf("The new server's alternate names could not be read, so nothing was changed: %v", err)
			}
			if present, _ := answer["present"].(bool); present {
				return "The new server already answers to " + j.Source + ". It was left as it is, and Undo will not remove it.", nil
			}
		}
		if err := r.undoChange(j.ID, func(u *ffUndo) {
			if u.Alias == "" {
				u.Alias, u.AliasOn, u.AliasPending = j.Source, on, true
			}
		}); err != nil {
			return "", errors.New("Nothing was changed: the name's Undo record could not be saved. " + err.Error())
		}
		answer, err := r.engine.Failover(ctx, j, "AddAlias", map[string]any{}, c)
		if err != nil {
			return "", err
		}
		alias, _ := answer["alias"].(string)
		if addedOn, _ := answer["on"].(string); addedOn != "" {
			on = addedOn
		}
		if alias != "" {
			if err := r.undoChange(j.ID, func(u *ffUndo) { u.Alias, u.AliasOn, u.AliasPending = alias, on, false }); err != nil {
				return "", ffUnrecorded("The old name", err)
			}
		}
		return "The new server answers to " + alias + ". Restart it once users are off so the name is used everywhere.", nil
	case "dns":
		// Saved before the DNS server is asked: an answer lost after it
		// changed records must still be undone. The inverse of a change
		// never made is already met, which the DNS script skips.
		planned := make([]cxDNSChange, 0, len(p.DNS))
		for _, ch := range p.DNS {
			if ch.State != "met" {
				ch.State = "done"
				planned = append(planned, ch)
			}
		}
		var earlier []cxDNSChange
		if err := r.undoChange(j.ID, func(u *ffUndo) {
			earlier = append([]cxDNSChange(nil), u.DNS...)
			u.DNSServer, u.DNS, u.DNSPending = j.Failover.DNSServer, append(cxDNSUndo(planned), earlier...), true
		}); err != nil {
			return "", errors.New("Nothing was changed: the DNS changes' Undo record could not be saved. " + err.Error())
		}
		applied, err := r.engine.DNSApply(j.Failover.DNSServer, ffShortDNS(p.DNS))
		if err == nil || len(applied) > 0 {
			// A retry adds to what an earlier try changed: the newer
			// changes are put back first.
			undo := cxDNSUndo(applied)
			if serr := r.undoChange(j.ID, func(u *ffUndo) { u.DNS, u.DNSPending = append(undo, earlier...), false }); serr != nil && err == nil {
				err = ffUnrecorded("The DNS change", serr)
			}
		}
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d DNS change(s) made.", len(applied)), nil
	}
	return "", nil
}

// StartUndo puts back a failover.
func (r *ffRunner) StartUndo(id, confirm string, onDone func()) error {
	r.mu.Lock()
	j := r.findLocked(id)
	if j == nil {
		r.mu.Unlock()
		return errors.New("That job no longer exists.")
	}
	if j.Undo == nil || (j.FailedOverAt.IsZero() && j.FailoverError == "") {
		r.mu.Unlock()
		return errors.New("There is no failover to undo.")
	}
	want := migrateShortHost(j.Source)
	r.mu.Unlock()
	if !strings.EqualFold(strings.TrimSpace(confirm), want) {
		return fmt.Errorf("Confirm with the old server's name, %s.", want)
	}
	job, c, ctx, err := r.begin(id, "undo")
	if err != nil {
		return err
	}
	r.mu.Lock()
	cur := r.findLocked(id)
	undo := *cur.Undo
	oldSteps, oldKind := cur.Steps, cur.StepsKind
	cur.Steps, cur.StepsKind = ffUndoSteps(undo, job.Source), "undo"
	steps := append([]ffStep(nil), cur.Steps...)
	if err := r.saveLocked(); err != nil {
		cur.Steps, cur.StepsKind = oldSteps, oldKind
		r.mu.Unlock()
		r.end(id)
		return err
	}
	r.mu.Unlock()
	go func() {
		defer func() {
			r.end(id)
			if onDone != nil {
				onDone()
			}
		}()
		r.runUndo(ctx, job, c, undo, steps)
	}()
	return nil
}

func (r *ffRunner) runUndo(ctx context.Context, j ffJob, c ffCreds, u ffUndo, steps []ffStep) {
	failedAny := false
	for _, s := range steps {
		r.setStep(j.ID, s.ID, "running", "")
		var err error
		msg := ""
		switch s.ID {
		case "alias":
			var answer map[string]any
			answer, err = r.engine.Failover(ctx, j, "RemoveAlias", map[string]any{"alias": u.Alias, "on": u.AliasOn}, c)
			if err == nil {
				msg = "Removed."
				if absent, _ := answer["absent"].(bool); absent {
					msg = "Not there: the new server does not answer to " + u.Alias + "."
				}
			}
			if err == nil {
				r.undoChange(j.ID, func(x *ffUndo) { x.Alias, x.AliasOn, x.AliasPending = "", "", false })
			}
		case "signin":
			_, err = r.engine.Failover(ctx, j, "RemoveNames", map[string]any{"spns": u.Names}, c)
			if err == nil {
				r.undoChange(j.ID, func(x *ffUndo) { x.Names = nil })
				msg = "Removed."
			}
		case "dns":
			_, err = r.engine.DNSApply(u.DNSServer, u.DNS)
			if err == nil {
				r.undoChange(j.ID, func(x *ffUndo) { x.DNS, x.DNSPending = nil, false })
				msg = "The record points at the old server again."
			}
		case "address":
			_, err = r.engine.Failover(ctx, j, "ReleaseAddress", map[string]any{"address": u.Address, "adapter": u.Adapter}, c)
			if err == nil {
				r.undoChange(j.ID, func(x *ffUndo) { x.Address = "" })
				msg = "Removed."
			}
		case "unshare":
			_, err = r.engine.Failover(ctx, j, "Unshare", map[string]any{"names": u.Shares, "paths": u.SharePaths}, c)
			if err == nil {
				r.undoChange(j.ID, func(x *ffUndo) { x.Shares, x.SharePaths = nil, nil })
				msg = "The shares are gone; the copied files stay."
			}
		case "resume":
			msg = "Start the old server if it is off."
			if u.ShutDown {
				msg = "Start " + j.Source + " again (this application shut it down)."
			}
			msg += " Nothing copies until you start the copies again. " + ffCopyAgainWarning(j)
		}
		if err != nil {
			failedAny = true
			r.setStep(j.ID, s.ID, "failed", err.Error())
			continue
		}
		r.setStep(j.ID, s.ID, "done", msg)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	job := r.findLocked(j.ID)
	if job == nil {
		return
	}
	if failedAny {
		job.FailoverError = "Undo could not put everything back. Check the failed steps and run Undo again."
		r.saveLocked()
		return
	}
	job.FailedOverAt, job.FailoverError, job.Undo, job.UndoneAt, job.SourceAddress = time.Time{}, "", nil, r.now(), ""
	for k := range job.Items {
		job.Items[k].CreatedShare = false
		for m := range job.Items[k].AlsoShares {
			job.Items[k].AlsoShares[m].CreatedShare = false
		}
	}
	// A copy now would mirror the old server over what users saved on the new
	// one, so none starts until a person allows it. Paused as well, so that an
	// earlier version of the application holds it too.
	job.NextSync, job.Paused, job.CopyBackAt = time.Time{}, true, time.Time{}
	r.saveLocked()
	r.logf(j, "Failover undone. The copies stay off until they are started again.")
}

// Due lists jobs whose copy is due now, at most what may start.
func (r *ffRunner) Due() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	running := 0
	for _, a := range r.active {
		if a.Kind == "sync" {
			running++
		}
	}
	now := r.now()
	out := []string{}
	for _, j := range r.jobs {
		if running+len(out) >= ffMaxAtOnce {
			break
		}
		if r.active[j.ID] != nil || r.needsPassLocked(j) || !ffDue(j, now) {
			continue
		}
		out = append(out, j.ID)
	}
	return out
}

// Busy says whether any job runs a step now.
func (r *ffRunner) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.active {
		if a.Kind == "failover" || a.Kind == "undo" {
			return true
		}
	}
	return false
}

// ffOldNames lists the names of the old server under which users open the
// shares after a failover: the DNS record or the old address leads them to
// the new server. The alternate computer name brings its own.
func ffOldNames(j ffJob) []string {
	if j.Failover.Name != "dns" && !(j.Failover.TakeAddress && j.Failover.Name == "") {
		return nil
	}
	source := strings.Trim(strings.ToLower(strings.TrimSpace(j.Source)), ".")
	if source == "" || net.ParseIP(source) != nil {
		return nil
	}
	short := strings.SplitN(source, ".", 2)[0]
	names := []string{short}
	if source != short {
		names = append(names, source)
	} else if zone := ffDNSZone(j); zone != "" {
		names = append(names, short+"."+zone)
	}
	return names
}

func ffStrings(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, x := range list {
		if s, _ := x.(string); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ffNameNote says before the failover why users could not open the shares
// under the old name in the domain, or nothing when they can.
func ffNameNote(j ffJob, answer map[string]any, err error) string {
	old, target := migrateShortHost(j.Source), ffTargetWords(j)
	lost := " After the failover, users could open the shares under the name of the new server only."
	if err != nil {
		return "It could not be checked whether " + target + " may answer for " + old + " in the domain: " + strings.TrimRight(err.Error(), ". ") + "." + lost
	}
	if joined, _ := answer["joined"].(bool); !joined || len(ffStrings(answer["missing"])) == 0 {
		return ""
	}
	if others := ffStrings(answer["others"]); len(others) > 0 {
		return "Another account of the domain answers for " + old + ": " + strings.Join(others, ", ") + "." + lost + " Remove that name from the account first."
	}
	if may, _ := answer["writable"].(bool); !may {
		return "No account of this job may let " + target + " answer for " + old + " in the domain." + lost + " Start this application as a domain administrator, or give one as the account of the new server in the job."
	}
	return ""
}

// failoverSignIn lets the new server's account in the domain answer for the
// old name. Windows signs users in with a ticket for the name they typed;
// without this it was for the old server, and the new one had to refuse it
// (rule 496).
func (r *ffRunner) failoverSignIn(ctx context.Context, j ffJob, c ffCreds) (string, error) {
	old := migrateShortHost(j.Source)
	answer, err := r.engine.Failover(ctx, j, "ReadNames", map[string]any{"names": ffOldNames(j)}, c)
	if err == nil {
		if joined, _ := answer["joined"].(bool); !joined {
			return "The new server is not in a domain, so nothing was needed.", nil
		}
	}
	if note := ffNameNote(j, answer, err); note != "" {
		return "", errors.New(note)
	}
	missing := ffStrings(answer["missing"])
	r.mu.Lock()
	var claimed []string
	if cur := r.findLocked(j.ID); cur != nil && cur.Undo != nil {
		claimed = append(claimed, cur.Undo.Names...)
	}
	r.mu.Unlock()
	if len(missing) == 0 {
		if len(claimed) > 0 {
			return "The new server answers for " + old + ".", nil
		}
		return "The new server already answered for " + old + ". Undo leaves that as it is.", nil
	}
	// Saved first: an answer lost after the change must still be undone.
	// Names the account had before are never claimed.
	all := append(claimed, missing...)
	if err := r.undoChange(j.ID, func(u *ffUndo) { u.Names = ffUnique(all) }); err != nil {
		return "", errors.New("Nothing was changed in the domain: the Undo record could not be saved. " + err.Error())
	}
	if _, err := r.engine.Failover(ctx, j, "AddNames", map[string]any{"spns": missing}, c); err != nil {
		return "", errors.New("The domain did not let the new server answer for " + old + ": " + err.Error())
	}
	return "Users can open the shares under " + old + ". Other domain controllers follow within minutes.", nil
}

func ffUnique(list []string) []string {
	seen, out := map[string]bool{}, []string{}
	for _, s := range list {
		if k := strings.ToLower(s); !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}

// ffDNSTTL is the lifetime of a record a failover adds, in seconds. With the
// zone's own hour, clients would keep going to the new server long after Undo.
const ffDNSTTL = 300

// ffShortDNS gives the records a failover adds the short lifetime (rule 489).
func ffShortDNS(changes []cxDNSChange) []cxDNSChange {
	out := append([]cxDNSChange(nil), changes...)
	for i := range out {
		if out[i].Op == "add" {
			out[i].TTL = ffDNSTTL
		}
	}
	return out
}

// ffDNSRecordName is the old server's record name inside its DNS zone:
// its full name less the zone, so fs01.branch.example.com in example.com
// is fs01.branch. A full name outside the zone is refused, because the
// change would land on another record.
func ffDNSRecordName(j ffJob) (string, error) {
	name := strings.Trim(strings.ToLower(strings.TrimSpace(j.Source)), ".")
	if !strings.Contains(name, ".") {
		return name, nil
	}
	zone := ffDNSZone(j)
	if zone == "" || !strings.HasSuffix(name, "."+zone) {
		return "", fmt.Errorf("The old server %s is not in the DNS zone %s. Type the zone that holds its record.", j.Source, zone)
	}
	return strings.TrimSuffix(name, "."+zone), nil
}

// ffTargetHost is a job's new server, with this computer's name for a
// job whose copies land here, so jobs reserve the same disks whichever
// way they name this computer.
func ffTargetHost(target, thisComputer string) string {
	if strings.TrimSpace(target) == "" {
		return thisComputer
	}
	return target
}

// ffDNSZone is the zone typed for the job, else the old server's DNS suffix.
func ffDNSZone(j ffJob) string {
	if z := strings.Trim(strings.ToLower(strings.TrimSpace(j.Failover.DNSZone)), "."); z != "" {
		return z
	}
	name := strings.Trim(strings.ToLower(strings.TrimSpace(j.Source)), ".")
	if net.ParseIP(name) != nil {
		return ""
	}
	if dot := strings.Index(name, "."); dot > 0 {
		return name[dot+1:]
	}
	return ""
}

// ffOverviewRows are the folder jobs as All jobs and servers rows, so the
// shared console shows their copies, failures and failovers. Each opens
// Replicate folders, where its own actions live.
func ffOverviewRows(views []ffJobView) []asRow {
	out := []asRow{}
	for _, v := range views {
		to := v.Target
		if to == "" {
			to = "this computer"
		}
		row := asRow{Key: asKey(asKindTask, "files", v.ID), Kind: asKindTask, Method: "Replicate folders", Name: v.Source,
			Detail: "Job " + v.Name + ": folders to " + to, Percent: -1, LagSeconds: -1, Actions: []string{},
			LastSync: v.LastSync, NextSync: v.NextSync, Reason: v.LastError}
		switch v.State {
		case "seeding":
			row.State = asSeeding
		case "syncing", "checking":
			row.State = asSyncing
		case "failingover", "undoing":
			row.State = asCuttingOver
		case "failedover":
			row.State, row.CutOver = asCutOver, v.FailedOverAt
		case "failoverfailed", "undofailed":
			row.State, row.Reason = asFailed, v.FailoverError
		case "failed", "needspassword":
			row.State = asFailed
			if v.State == "needspassword" && row.Reason == "" {
				row.Reason = "Type the password again in Replicate folders."
			}
		case "paused":
			row.State = asPaused
		case "new":
			row.State = asSeeding
		default:
			row.State = asInSync
		}
		if v.Activity != nil {
			row.Percent = int(v.Activity.Percent)
			if v.Activity.Step != "" {
				row.Reason = v.Activity.Step
			}
		}
		row.StateText = asStateText[row.State]
		out = append(out, row)
	}
	return out
}

// ffSameServer says whether two target names are the same computer: the
// same name, or a short name and a full name whose first label it is. Two
// full names in different domains are different computers. "" is this
// computer.
// ffIsThisComputer says whether name is this computer. A short name
// matches this computer's short name; a full name matches only a full
// name of this computer, never by its first label alone, because a
// server of the same short name in another domain is another server.
func ffIsThisComputer(name, thisComputer string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	this := strings.ToLower(strings.TrimSpace(thisComputer))
	if name == "" || this == "" {
		return false
	}
	if name == this {
		return true
	}
	if strings.Contains(name, ".") {
		return false
	}
	return name == asShortName(this)
}

func ffSameServer(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	ad, bd := strings.Contains(a, "."), strings.Contains(b, ".")
	if ad == bd {
		return false
	}
	return asShortName(a) == asShortName(b)
}

// mhRecordFileJob writes a Replicate folders sync or failover outcome to store.
// Safe to call with store == nil.
func mhRecordFileJob(store *mhStore, ev ffHistoryEvent, defaultTarget string) {
	if store == nil || ev.Job.ID == "" {
		return
	}
	target := ffTargetHost(ev.Job.Target, defaultTarget)
	state := "active"
	switch {
	case ev.Kind == "failover" && ev.Status == "ok":
		state = "completed"
	case ev.Status == "failed":
		state = "failed"
	case ev.Job.Paused:
		state = "paused"
	}
	meta := mhMigrationMeta{
		ID:        "files:" + ev.Job.ID,
		Kind:      "files",
		Name:      mhFirstNonEmpty(ev.Job.Name, ev.Job.Source, ev.Job.ID),
		Source:    ev.Job.Source,
		Target:    target,
		Method:    "files",
		State:     state,
		CreatedAt: ev.Job.CreatedAt,
	}
	if state == "completed" {
		meta.CompletedAt = ev.FinishedAt.UTC()
	}

	itemMeta := map[string]ffItem{}
	for _, it := range ev.Job.Items {
		itemMeta[strings.ToLower(strings.TrimSpace(it.Name))] = it
	}
	var drives []mhDriveSync
	var errs []mhError
	var bytesTx, filesTotal, filesCopied, filesFailed int64
	var sumCopySec, sumShareVerifySec float64
	destStarted := false
	for _, t := range ev.Timings {
		if !t.ShareStart.IsZero() || !t.VerifyStart.IsZero() {
			destStarted = true
		}
	}
	if ev.HasResult {
		for _, sh := range ev.Result.Shares {
			lk := strings.ToLower(strings.TrimSpace(sh.Name))
			it := itemMeta[lk]
			t := ev.Timings[lk]
			var copySec, verifySec, shareSec float64
			if !t.CopyStart.IsZero() && !t.CopyEnd.IsZero() && t.CopyEnd.After(t.CopyStart) {
				copySec = t.CopyEnd.Sub(t.CopyStart).Seconds()
			}
			if !t.VerifyStart.IsZero() && !t.VerifyEnd.IsZero() && t.VerifyEnd.After(t.VerifyStart) {
				verifySec = t.VerifyEnd.Sub(t.VerifyStart).Seconds()
			}
			if !t.ShareStart.IsZero() {
				destStarted = true
				shareEnd := t.ShareEnd
				if shareEnd.IsZero() {
					shareEnd = t.VerifyStart
				}
				if shareEnd.IsZero() {
					shareEnd = t.VerifyEnd
				}
				if !shareEnd.IsZero() && shareEnd.After(t.ShareStart) {
					shareSec = shareEnd.Sub(t.ShareStart).Seconds()
				}
			}
			if !t.VerifyStart.IsZero() {
				destStarted = true
			}
			sumCopySec += copySec
			sumShareVerifySec += shareSec + verifySec
			dur := copySec + verifySec
			shStart := t.CopyStart
			shEnd := t.VerifyEnd
			if shEnd.IsZero() {
				shEnd = t.ShareEnd
			}
			if shEnd.IsZero() {
				shEnd = t.CopyEnd
			}
			if shStart.IsZero() {
				shStart = ev.StartedAt.UTC()
			}
			if shEnd.IsZero() {
				shEnd = ev.FinishedAt.UTC()
			}
			var bTotal, bCopied, fTotal, fCopied, fSkipped, fFailed int64
			if len(sh.Bytes) == 6 {
				bTotal = int64(sh.Bytes[0])
				bCopied = int64(sh.Bytes[1])
			}
			if len(sh.Files) == 6 {
				fTotal = int64(sh.Files[0])
				fCopied = int64(sh.Files[1])
				fSkipped = int64(sh.Files[2])
				fFailed = int64(sh.Files[4])
			}
			dStatus := mhNormStatus(sh.Status)
			if sh.Verify != nil && sh.Verify.Result == "fail" {
				dStatus = "failed"
			} else if dStatus == "ok" && (fFailed > 0 || (sh.Verify != nil && sh.Verify.Result == "warn")) {
				dStatus = "warning"
			}
			dErr := ""
			if sh.Verify != nil && len(sh.Verify.FailedFiles) > 0 {
				samples := make([]string, 0, mhMaxFailedSamples)
				for _, ff := range sh.Verify.FailedFiles {
					if len(samples) >= mhMaxFailedSamples {
						break
					}
					samples = append(samples, ff.Path)
				}
				first := sh.Verify.FailedFiles[0]
				dErr = vmNonEmpty(first.Error, sh.Message)
				errs = append(errs, mhError{
					At:          shEnd,
					Scope:       "folder",
					Drive:       sh.Name,
					Code:        fmt.Sprintf("%d", first.Code),
					Message:     mhFirstNonEmpty(first.Error, sh.Message, "Files could not be copied"),
					FilesCount:  int64(sh.Verify.FailedTotal),
					SampleFiles: samples,
				})
			} else if dStatus == "failed" && sh.Message != "" {
				dErr = sh.Message
				errs = append(errs, mhError{At: shEnd, Scope: "folder", Drive: sh.Name, Message: sh.Message, FilesCount: fFailed})
			}
			bytesTx += bCopied
			filesTotal += fTotal
			filesCopied += fCopied
			filesFailed += fFailed
			drives = append(drives, mhDriveSync{
				Key:              sh.Name,
				Label:            vmNonEmpty(it.Share, sh.Name),
				Kind:             "folder",
				Method:           "files",
				Dest:             it.DestPath,
				StartedAt:        shStart,
				FinishedAt:       shEnd,
				DurationSeconds:  dur,
				CopySeconds:      copySec,
				VerifySeconds:    verifySec,
				BytesTotal:       bTotal,
				BytesRead:        bCopied,
				BytesTransferred: bCopied,
				FilesTotal:       fTotal,
				FilesCopied:      fCopied,
				FilesSkipped:     fSkipped,
				FilesFailed:      fFailed,
				Status:           dStatus,
				Error:            dErr,
			})
		}
	}
	if ev.Error != "" {
		errs = append(errs, mhError{At: ev.FinishedAt.UTC(), Scope: ev.Kind, Message: ev.Error})
	}

	if ev.Kind == "sync" {
		runKind := "sync"
		if ev.Initial {
			runKind = "initial"
		}
		dur := ev.FinishedAt.Sub(ev.StartedAt).Seconds()
		if dur < 0 {
			dur = 0
		}
		_ = store.RecordSync(meta, mhSyncRun{
			DedupeKey:        fmt.Sprintf("files:%s|sync|%s", ev.Job.ID, ev.StartedAt.UTC().Format(time.RFC3339Nano)),
			Kind:             runKind,
			Trigger:          "scheduled",
			StartedAt:        ev.StartedAt.UTC(),
			FinishedAt:       ev.FinishedAt.UTC(),
			DurationSeconds:  dur,
			Status:           ev.Status,
			BytesRead:        bytesTx,
			BytesTransferred: bytesTx,
			FilesTotal:       filesTotal,
			FilesCopied:      filesCopied,
			FilesFailed:      filesFailed,
			Drives:           drives,
			Errors:           errs,
		})
		return
	}

	// Failover: emit cutover sync run when final copy ran (!SourceDown).
	if !ev.SourceDown && (ev.HasResult || ev.Error != "") {
		copyDur := sumCopySec
		if copyDur == 0 {
			for _, s := range ev.Steps {
				if s.ID == "copy" {
					copyDur = s.DurationSeconds
				}
			}
		}
		_ = store.RecordSync(meta, mhSyncRun{
			DedupeKey:        fmt.Sprintf("files:%s|cutover|%s", ev.Job.ID, ev.StartedAt.UTC().Format(time.RFC3339Nano)),
			Kind:             "cutover",
			Trigger:          "cutover",
			StartedAt:        ev.StartedAt.UTC(),
			FinishedAt:       ev.FinishedAt.UTC(),
			DurationSeconds:  copyDur,
			Status:           ev.Status,
			BytesRead:        bytesTx,
			BytesTransferred: bytesTx,
			FilesTotal:       filesTotal,
			FilesCopied:      filesCopied,
			FilesFailed:      filesFailed,
			Drives:           drives,
			Errors:           errs,
		})
	}

	// Map failover steps + tracker timings to canonical 4 cutover phases.
	byStep := map[string]ffStep{}
	for _, s := range ev.Steps {
		byStep[s.ID] = s
	}
	copyStep, hasCopy := byStep["copy"]
	shutStep, hasShut := byStep["shutdown"]
	addrStep, hasAddr := byStep["address"]
	nameStep, hasName := byStep["name"]

	if !ev.HasResult || len(ev.Result.Shares) == 0 {
		for _, t := range ev.Timings {
			if !t.CopyStart.IsZero() && !t.CopyEnd.IsZero() && t.CopyEnd.After(t.CopyStart) {
				sumCopySec += t.CopyEnd.Sub(t.CopyStart).Seconds()
			}
			if !t.VerifyStart.IsZero() && !t.VerifyEnd.IsZero() && t.VerifyEnd.After(t.VerifyStart) {
				sumShareVerifySec += t.VerifyEnd.Sub(t.VerifyStart).Seconds()
			}
			if !t.ShareStart.IsZero() {
				shareEnd := t.ShareEnd
				if shareEnd.IsZero() {
					shareEnd = t.VerifyStart
				}
				if shareEnd.IsZero() {
					shareEnd = t.VerifyEnd
				}
				if !shareEnd.IsZero() && shareEnd.After(t.ShareStart) {
					sumShareVerifySec += shareEnd.Sub(t.ShareStart).Seconds()
				}
			}
		}
	}

	copyFailedInDest := hasCopy && copyStep.State == "failed" && !ev.SourceDown && (destStarted || sumShareVerifySec > 0)
	p1 := mhCutoverPhase{ID: mhPhaseFinalCopySource, EngineStep: "copy", Status: "skipped"}
	if hasCopy && !ev.SourceDown {
		p1.StartedAt = copyStep.StartedAt
		p1.FinishedAt = copyStep.At
		if sumCopySec > 0 {
			p1.DurationSeconds = sumCopySec
		} else {
			p1.DurationSeconds = copyStep.DurationSeconds
		}
		if copyFailedInDest {
			p1.Status = "done"
		} else {
			p1.Status = mhStepToPhaseStatus(copyStep.State)
			p1.Detail = copyStep.Message
		}
	}
	p2 := mhCutoverPhase{ID: mhPhaseTurnOffSource, EngineStep: "shutdown", Status: "skipped"}
	if hasShut && !ev.SourceDown {
		p2.StartedAt = shutStep.StartedAt
		p2.FinishedAt = shutStep.At
		p2.DurationSeconds = shutStep.DurationSeconds
		p2.Status = mhStepToPhaseStatus(shutStep.State)
		p2.Detail = shutStep.Message
	}
	destShareDur := sumShareVerifySec
	if destShareDur == 0 && hasCopy {
		if ev.SourceDown {
			destShareDur = copyStep.DurationSeconds
		} else if (copyStep.State == "done" || destStarted) && copyStep.DurationSeconds > p1.DurationSeconds {
			destShareDur = copyStep.DurationSeconds - p1.DurationSeconds
		}
	}
	destDur := destShareDur + addrStep.DurationSeconds + nameStep.DurationSeconds
	destStatus := "skipped"
	if hasCopy || hasAddr || hasName {
		switch {
		case addrStep.State == "failed" || nameStep.State == "failed" || copyFailedInDest || (ev.SourceDown && copyStep.State == "failed"):
			destStatus = "failed"
		case addrStep.State == "done" || nameStep.State == "done" || copyStep.State == "done":
			destStatus = "done"
		}
	}
	p3Detail := ""
	switch {
	case addrStep.State == "failed" && addrStep.Message != "":
		p3Detail = addrStep.Message
	case nameStep.State == "failed" && nameStep.Message != "":
		p3Detail = nameStep.Message
	case (copyFailedInDest || (ev.SourceDown && copyStep.State == "failed")) && copyStep.Message != "":
		p3Detail = copyStep.Message
	}
	p3 := mhCutoverPhase{ID: mhPhaseFinalCopyDest, EngineStep: "shares+address+name", DurationSeconds: destDur, Status: destStatus, Detail: p3Detail}
	p4 := mhCutoverPhase{ID: mhPhaseRebootDest, Status: "skipped"}

	cutStatus := "done"
	switch ev.Status {
	case "failed":
		cutStatus = "failed"
	case "canceled":
		cutStatus = "canceled"
	}
	totalDur := p1.DurationSeconds + p2.DurationSeconds + p3.DurationSeconds + p4.DurationSeconds
	_ = store.RecordCutover(meta, mhCutoverRun{
		DedupeKey:       fmt.Sprintf("files-cut:%s|%s", ev.Job.ID, ev.StartedAt.UTC().Format(time.RFC3339Nano)),
		StartedAt:       ev.StartedAt.UTC(),
		FinishedAt:      ev.FinishedAt.UTC(),
		DurationSeconds: totalDur,
		Status:          cutStatus,
		Mode:            "files",
		Phases:          mhEnsureCanonicalPhases([]mhCutoverPhase{p1, p2, p3, p4}),
		Errors:          errs,
	})
}
