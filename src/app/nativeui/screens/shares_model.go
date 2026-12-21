package screens

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Move file shares (#tabMigrate): what GET /api/state sends under
// "migrate" (migrateStateResponse), read the same way the page reads it.

// MgShare is one share the old server has (migrateSourceShare).
type MgShare struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Description string   `json:"description"`
	System      bool     `json:"system"`
	RemotePath  string   `json:"remotePath"`
	Warnings    []string `json:"warnings"`
}

// MgVolume is a drive of the new server.
type MgVolume struct {
	Drive     string  `json:"drive"`
	FreeBytes float64 `json:"freeBytes"`
	SizeBytes float64 `json:"sizeBytes"`
}

// MgDiscovery is what Connect read (migrateDiscovery).
type MgDiscovery struct {
	Source          string     `json:"source"`
	SourceFqdn      string     `json:"sourceFqdn"`
	CurrentComputer string     `json:"currentComputer"`
	Shares          []MgShare  `json:"shares"`
	Volumes         []MgVolume `json:"volumes"`
	Warnings        []string   `json:"warnings"`
}

// MgPrecheck is a share's Check plan result.
type MgPrecheck struct {
	OK       bool     `json:"ok"`
	Problems []string `json:"problems"`
	Warnings []string `json:"warnings"`
	Files    float64  `json:"files"`
	Bytes    float64  `json:"bytes"`
}

// MgFailedFile is a file a copy could not bring over.
type MgFailedFile struct {
	Path  string `json:"path"`
	Code  int    `json:"code"`
	Error string `json:"error"`
}

// MgCheck is a share's own check of its last copy or cutover (rule 207).
type MgCheck struct {
	Kind          string         `json:"kind"`
	Result        string         `json:"result"`
	Expected      float64        `json:"expected"`
	InNew         float64        `json:"inNew"`
	Copied        float64        `json:"copied"`
	Same          float64        `json:"same"`
	Mismatch      float64        `json:"mismatch"`
	Failed        float64        `json:"failed"`
	Different     float64        `json:"different"`
	Removed       float64        `json:"removed"`
	BytesExpected float64        `json:"bytesExpected"`
	Reachable     *bool          `json:"reachable"`
	SharePath     string         `json:"sharePath"`
	CheckedAt     string         `json:"checkedAt"`
	FailedTotal   int            `json:"failedTotal"`
	FailedFiles   []MgFailedFile `json:"failedFiles"`
}

// MgPlanShare is one share of the plan (migrateShareState).
type MgPlanShare struct {
	Name             string      `json:"name"`
	DestName         string      `json:"destName"`
	DestPath         string      `json:"destPath"`
	Status           string      `json:"status"`
	Message          string      `json:"message"`
	Percent          float64     `json:"percent"`
	Processed        float64     `json:"processed"`
	Expected         float64     `json:"expected"`
	Precheck         *MgPrecheck `json:"precheck"`
	PreviouslySynced bool        `json:"previouslySynced"`
	LastSyncUnixMs   int64       `json:"lastSyncUnixMs"`
	CreatedShare     bool        `json:"createdShare"`
	AllowOverwrite   bool        `json:"allowOverwrite"`
	Verified         bool        `json:"verified"`
	Check            *MgCheck    `json:"check"`
}

// MgSpace is a drive's room for the plan.
type MgSpace struct {
	Drive       string  `json:"drive"`
	NeededBytes float64 `json:"neededBytes"`
	FreeBytes   float64 `json:"freeBytes"`
	OK          bool    `json:"ok"`
}

// MgDfs is Find DFS links' answer.
type MgDfs struct {
	Message string `json:"message"`
	Targets []struct {
		NamespacePath string `json:"namespacePath"`
		Target        string `json:"target"`
		Suggested     string `json:"suggested"`
	} `json:"targets"`
}

// MgAlias is the old name check's answer.
type MgAlias struct {
	Possible bool     `json:"possible"`
	Reasons  []string `json:"reasons"`
	OldName  string   `json:"oldName"`
}

// MgThrottle is the copies' bandwidth limit (vmThrottleSchedule).
type MgThrottle struct {
	LimitMbps     int `json:"limitMbps"`
	BusinessMbps  int `json:"businessMbps"`
	BusinessStart int `json:"businessStart"`
	BusinessEnd   int `json:"businessEnd"`
}

// MgLog is one line of the migration log.
type MgLog struct {
	Index int    `json:"index"`
	Text  string `json:"text"`
}

// MgState is migrateStateResponse.
type MgState struct {
	Running         bool          `json:"running"`
	Action          string        `json:"action"`
	Status          string        `json:"status"`
	Message         string        `json:"message"`
	Source          string        `json:"source"`
	Discovery       *MgDiscovery  `json:"discovery"`
	Plan            []MgPlanShare `json:"plan"`
	Space           []MgSpace     `json:"space"`
	Prechecked      bool          `json:"prechecked"`
	CanCopy         bool          `json:"canCopy"`
	CanCutover      bool          `json:"canCutover"`
	Dfs             *MgDfs        `json:"dfs"`
	Alias           *MgAlias      `json:"alias"`
	SourceReadOnly  bool          `json:"sourceReadOnly"`
	AliasAdded      string        `json:"aliasAdded"`
	Logs            []MgLog       `json:"logs"`
	WorkPath        string        `json:"workPath"`
	CancelRequested bool          `json:"cancelRequested"`
	EndedAtUnixMs   int64         `json:"endedAtUnixMs"`
	Account         string        `json:"account"`
	AccessDenied    bool          `json:"accessDenied"`
	Target          string        `json:"target"`
	TargetName      string        `json:"targetName"`
	TargetAccount   string        `json:"targetAccount"`
	AutoSyncMinutes int           `json:"autoSyncMinutes"`
	NextAutoSyncMs  int64         `json:"nextAutoSyncUnixMs"`
	AutoSyncWaiting string        `json:"autoSyncWaiting"`
	Throttle        MgThrottle    `json:"throttle"`
	ThrottleNow     int           `json:"throttleNowMbps"`
}

// MgPageState is the part of GET /api/state this screen reads.
type MgPageState struct {
	Migrate         *MgState `json:"migrate"`
	IsAdministrator bool     `json:"isAdministrator"`
	Running         bool     `json:"running"`
	Restore         *struct {
		Status string `json:"status"`
	} `json:"restore"`
	Convert *struct {
		Running bool `json:"running"`
	} `json:"convert"`
	VMware *struct {
		Running  bool            `json:"running"`
		PlanCopy json.RawMessage `json:"planCopy"`
	} `json:"vmware"`
	UI struct {
		ConfirmStyle string `json:"confirmStyle"`
	} `json:"ui"`
	SignInState
}

// otherBusy is the rest of migrateBusyNow: a collection, restore, VMware
// step or conversion running elsewhere in the application.
func (s *MgPageState) otherBusy() bool {
	if s == nil {
		return false
	}
	if s.Running || (s.Restore != nil && s.Restore.Status == "running") || (s.Convert != nil && s.Convert.Running) {
		return true
	}
	if v := s.VMware; v != nil {
		p := strings.TrimSpace(string(v.PlanCopy))
		return v.Running || (p != "" && p != "null" && p != "false" && p != "0" && p != `""`)
	}
	return false
}

var mgStatusLabels = map[string]string{"planned": "Not copied", "checking": "Checking", "ready": "Ready", "blocked": "Needs attention", "copying": "Copying", "succeeded": "Copied", "failed": "Failed", "skipped": "Skipped", "canceled": "Stopped", "sharing": "Creating share", "verifying": "Comparing", "done": "Live", "attention": "Check again", "readonly": "Read-only", "restored": "Restored"}

// mgBadges is renderMigrate's tool badge words.
var mgBadges = map[string]string{"discovering": "Connecting", "checking": "Checking", "copying": "Copying", "cuttingover": "Cutting over", "working": "Working", "failed": "Failed", "discoverfailed": "Failed", "canceled": "Stopped", "copied": "Copied", "cutover": "Done", "checked": "Checked", "discovered": "Connected"}

// MgBadge is the left bar's word for the migration (#migrateTabBadge).
func MgBadge(m *MgState) string {
	if m == nil {
		return "Ready"
	}
	if b := mgBadges[m.Status]; b != "" {
		return b
	}
	if m.Running {
		return "Working"
	}
	return "Ready"
}

var mgCancelable = map[string]bool{"discover": true, "precheck": true, "sync": true, "cutover": true, "dfs": true, "aliascheck": true}

// mgDefaultDrive is migrateDefaultDrive: the data drive with the most room,
// C: when there is none.
func mgDefaultDrive(d *MgDiscovery) string {
	best, free := "", -1.0
	for _, v := range d.Volumes {
		drive := strings.ToUpper(v.Drive)
		if len(drive) != 2 || drive[1] != ':' || drive[0] < 'A' || drive[0] > 'Z' || drive == "C:" {
			continue
		}
		if v.FreeBytes > free {
			best, free = drive, v.FreeBytes
		}
	}
	if best == "" {
		return "C:"
	}
	return best
}

// mgFolderName is migrateFolderName: a share name made safe as a folder.
func mgFolderName(name string) string {
	s := strings.TrimSuffix(name, "$")
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, s)
	s = strings.TrimRight(s, ". ")
	if s == "" {
		return "Share"
	}
	return s
}

// mgShort is migrateShortName.
func mgShort(name string) string { return strings.Split(name, ".")[0] }

// mgMsTime is fmtWhen for a Unix millisecond time.
func mgMsTime(ms int64, now time.Time) string {
	if ms <= 0 {
		return ""
	}
	return FmtWhen(time.UnixMilli(ms).UTC().Format(time.RFC3339Nano), now, false, false)
}

// mgClock is fmtClock: the 12-hour time only.
func mgClock(ms int64, now time.Time) string {
	if ms <= 0 {
		return ""
	}
	t := time.UnixMilli(ms).In(now.Location())
	return fmt.Sprintf("%d:%02d %s", (t.Hour()+11)%12+1, t.Minute(), map[bool]string{true: "AM", false: "PM"}[t.Hour() < 12])
}

// mgCheckText is migrateCheckBox's sentence.
func mgCheckText(c *MgCheck, now time.Time) string {
	n := func(v float64) string { return formatCount(int(v)) }
	var text string
	if c.Kind == "cutover" {
		if c.Result == "pass" {
			text = "Checked at cutover: all " + n(c.Expected) + " files match the old share"
			if c.SharePath != "" {
				text += " and " + c.SharePath + " opens"
			}
			text += "."
		} else {
			text = "Checked at cutover: " + n(c.InNew) + " of " + n(c.Expected) + " files match; " + n(c.Different) + " differ and " + n(c.Removed) + " are extra"
			if c.Reachable != nil && !*c.Reachable && c.SharePath != "" {
				text += ", and " + c.SharePath + " did not open"
			}
			text += "."
		}
	} else {
		if c.Result == "fail" {
			text = n(c.InNew) + " of " + n(c.Expected) + " files are in the new folder; " + n(c.Failed) + " could not be copied"
		} else {
			text = "All " + n(c.Expected) + " files of the old share are in the new folder"
		}
		text += " (" + n(c.Copied) + " copied now, " + n(c.Same) + " already the same"
		if c.Removed > 0 {
			text += ", " + n(c.Removed) + " removed that are gone from the old share"
		}
		text += ")"
		if c.Mismatch > 0 {
			text += ". " + n(c.Mismatch) + " names are a file on one side and a folder on the other"
		}
		text += "."
		if c.BytesExpected > 0 {
			text += " " + formatBytesShort(c.BytesExpected) + " in all."
		}
	}
	if w := FmtWhen(c.CheckedAt, now, false, false); w != "" {
		text += " Checked " + w + "."
	}
	return text
}
