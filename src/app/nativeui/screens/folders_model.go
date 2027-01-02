package screens

import (
	"strings"
)

// Replicate folders (#tabFiles, rule 216): GET /api/filejobs as the page
// reads it (ffJobView and ffItem in filejobs.go).

// FfAccess is one share permission.
type FfAccess struct {
	Account string `json:"account"`
	Type    string `json:"type"`
	Right   string `json:"right"`
}

// FfShareDef is another share of the same folder (ffShareDef).
type FfShareDef struct {
	Name                  string     `json:"name"`
	DestName              string     `json:"destName,omitempty"`
	Description           string     `json:"description,omitempty"`
	FolderEnumerationMode string     `json:"folderEnumerationMode,omitempty"`
	CachingMode           string     `json:"cachingMode,omitempty"`
	EncryptData           bool       `json:"encryptData,omitempty"`
	ConcurrentUserLimit   int        `json:"concurrentUserLimit,omitempty"`
	Access                []FfAccess `json:"access,omitempty"`
}

// FfItem is one folder of a job (ffItem). Fields the native window does
// not show are kept in Extra so a job is saved back as it was read.
type FfItem struct {
	Name                  string         `json:"name"`
	Share                 string         `json:"share,omitempty"`
	Path                  string         `json:"path"`
	DestPath              string         `json:"destPath"`
	DestName              string         `json:"destName,omitempty"`
	Description           string         `json:"description,omitempty"`
	FolderEnumerationMode string         `json:"folderEnumerationMode,omitempty"`
	CachingMode           string         `json:"cachingMode,omitempty"`
	EncryptData           bool           `json:"encryptData,omitempty"`
	ConcurrentUserLimit   int            `json:"concurrentUserLimit,omitempty"`
	Access                []FfAccess     `json:"access,omitempty"`
	AlsoShares            []FfShareDef   `json:"alsoShares,omitempty"`
	Synced                bool           `json:"synced,omitempty"`
	Status                string         `json:"status,omitempty"`
	Message               string         `json:"message,omitempty"`
	Percent               float64        `json:"percent,omitempty"`
	LastSync              string         `json:"lastSync,omitempty"`
	Files                 float64        `json:"files,omitempty"`
	Bytes                 float64        `json:"bytes,omitempty"`
	FailedFiles           float64        `json:"failedFiles,omitempty"`
	NotCopied             []FfNotCopied  `json:"notCopied,omitempty"`
	Extra                 map[string]any `json:"-"`
}

// FfNotCopied is a file the last copy left out, and why.
type FfNotCopied struct {
	Path  string `json:"path"`
	Code  int    `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

// UnmarshalJSON keeps every field of the item, also those the window does
// not show (owned, unfinished, createdShare...), in Extra, so Change… saves
// the item back with them, as ffWzJob merges the old item.
func (i *FfItem) UnmarshalJSON(b []byte) error {
	type plain FfItem
	var p plain
	if err := readJSON(b, &p); err != nil {
		return err
	}
	*i = FfItem(p)
	i.Extra = map[string]any{}
	return readJSON(b, &i.Extra)
}

// FfFailover is what Fail over does besides sharing the folders.
type FfFailover struct {
	Shutdown    bool   `json:"shutdown,omitempty"`
	TakeAddress bool   `json:"takeAddress,omitempty"`
	Address     string `json:"address,omitempty"`
	Adapter     string `json:"adapter,omitempty"`
	Name        string `json:"name,omitempty"`
	DNSServer   string `json:"dnsServer,omitempty"`
	DNSZone     string `json:"dnsZone,omitempty"`
}

// FfStep is a failover or undo step.
type FfStep struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Message string `json:"message"`
}

// FfActivity is what runs for a job now.
type FfActivity struct {
	Kind    string  `json:"kind"`
	Step    string  `json:"step"`
	Percent float64 `json:"percent"`
	Item    string  `json:"item"`
}

// FfCheck is Check's answer for a job.
type FfCheck struct {
	At     string `json:"at"`
	Error  string `json:"error"`
	Shares []struct {
		Name     string   `json:"name"`
		OK       bool     `json:"ok"`
		Problems []string `json:"problems"`
		Warnings []string `json:"warnings"`
	} `json:"shares"`
	Space []MgSpace `json:"space"`
}

// FfJob is a job as the page shows it (ffJobView).
type FfJob struct {
	// Kept: failing over again leaves the folders as they are.
	Kept bool `json:"kept"`
	// UndoFirst: users still have the old server after a failover that
	// stopped, so only Undo leads on.
	UndoFirst     bool        `json:"undoFirst"`
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Customer      string      `json:"customer"`
	Source        string      `json:"source"`
	SourceUser    string      `json:"sourceUser"`
	Target        string      `json:"target"`
	TargetUser    string      `json:"targetUser"`
	Items         []FfItem    `json:"items"`
	Minutes       int         `json:"minutes"`
	BandwidthMbps int         `json:"bandwidthMbps"`
	Paused        bool        `json:"paused"`
	Failover      FfFailover  `json:"failover"`
	CreatedAt     string      `json:"createdAt"`
	LastSync      string      `json:"lastSync"`
	NextSync      string      `json:"nextSync"`
	LastError     string      `json:"lastError"`
	FailedOverAt  string      `json:"failedOverAt"`
	FailoverError string      `json:"failoverError"`
	Steps         []FfStep    `json:"steps"`
	StepsKind     string      `json:"stepsKind"`
	Undo          Truthy      `json:"undo"`
	State         string      `json:"state"`
	Activity      *FfActivity `json:"activity"`
	SourceHeld    bool        `json:"sourceHeld"`
	TargetHeld    bool        `json:"targetHeld"`
	Check         *FfCheck    `json:"check"`
	// CopyHeld is true from an Undo until a person starts the copies again,
	// and CopyRisk says what a copy would remove (rule 481).
	CopyHeld   bool    `json:"copyHeld"`
	CopyRisk   string  `json:"copyRisk"`
	TotalBytes float64 `json:"totalBytes"`
	TotalFiles float64 `json:"totalFiles"`
}

// FfState is GET /api/filejobs.
type FfState struct {
	Jobs         []FfJob `json:"jobs"`
	ThisComputer string  `json:"thisComputer"`
	LoadError    string  `json:"loadError"`
}

// FfStates are ffStates: each state's chip words and tone.
var FfStates = map[string][2]string{"new": {"New", ""}, "seeding": {"Initial copy", ""}, "syncing": {"Copying", ""}, "checking": {"Checking", ""}, "insync": {"In sync", "good"}, "paused": {"Paused", "warning"}, "needspassword": {"Needs password", "warning"}, "failed": {"Failed", "danger"}, "failingover": {"Failing over", ""}, "failedover": {"Failed over", "good"}, "failoverfailed": {"Failover failed", "danger"}, "undofailed": {"Undo failed", "danger"}, "undoing": {"Undoing", ""}}

// ffFilters are the summary tiles' states.
var ffFilters = map[string][]string{"good": {"insync"}, "busy": {"seeding", "syncing", "checking", "failingover", "undoing"}, "warning": {"new", "paused", "needspassword", "failed", "failoverfailed", "undofailed"}, "done": {"failedover"}}

// FfTiles are the summary tiles: key, label, tone.
var FfTiles = [][3]string{{"all", "Jobs", ""}, {"good", "In sync", "good"}, {"busy", "Copying", ""}, {"warning", "Need attention", "warning"}, {"done", "Failed over", "good"}}

var ffStepState = map[string][2]string{"todo": {"To do", ""}, "running": {"Running", ""}, "done": {"Done", "good"}, "failed": {"Failed", "danger"}, "skipped": {"Skipped", ""}}

func ffShort(n string) string { return strings.Split(n, ".")[0] }

// ffSameServer is Go's ffSameServer: a short name matches a full name whose
// first label it is; two full names match only when equal.
func ffSameServer(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	if strings.Contains(a, ".") == strings.Contains(b, ".") {
		return false
	}
	return ffShort(a) == ffShort(b)
}

func ffBusy(j FfJob) bool { return j.Activity != nil }

func ffSynced(j FfJob) bool {
	if rpTime(j.LastSync) != "" {
		return true
	}
	for _, i := range j.Items {
		if i.Synced {
			return true
		}
	}
	return false
}

// ffWork is ffWork: the running step's short and long words and its
// percentage.
func ffWork(j FfJob) (short, text string, pct int, ok bool) {
	a := j.Activity
	if a == nil {
		return "", "", 0, false
	}
	short = map[string]string{"check": "Checking", "failover": "Failing over", "undo": "Undoing"}[a.Kind]
	if a.Kind == "sync" {
		short = "Copying"
		if j.State == "seeding" {
			short = "Initial copy"
		}
	}
	if short == "" {
		short = "Working"
	}
	text = a.Step
	if text == "" {
		text = short
	}
	if a.Item != "" {
		text += ": " + a.Item
	}
	pct = int(a.Percent)
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return short, text, pct, true
}

// ffHint is the row's few words after its chip.
func ffHint(j FfJob, this string) string {
	switch j.State {
	case "needspassword":
		return "Type the passwords"
	case "failed", "failoverfailed":
		return "Failed"
	case "undofailed":
		return "Undo failed"
	case "seeding":
		if j.Activity == nil {
			return "Goes on by itself in a minute"
		}
	case "new":
		for _, i := range j.Items {
			if cut, _ := i.Extra["unfinished"].(bool); cut {
				return "First copy stopped part way"
			}
		}
		return "Not copied yet"
	case "paused":
		if j.CopyHeld {
			return "Off since the undo"
		}
		return "Paused"
	case "failedover":
		return "Running on " + ffShort(ffTargetName(j, this))
	}
	return ""
}

// ffFixAct is the row's fix: its action and words.
func ffFixAct(j FfJob) (string, string) {
	switch j.State {
	case "needspassword":
		return "passwords", "Type passwords…"
	case "failed":
		return "sync", "Copy again"
	case "failoverfailed", "undofailed":
		return "undo", "Undo failover…"
	case "new":
		return "sync", "Start copying"
	case "paused":
		if j.CopyHeld {
			return "resume", "Start copying…"
		}
	}
	return "", ""
}

func ffTargetName(j FfJob, this string) string {
	if j.Target != "" {
		return j.Target
	}
	return this
}

// ffFoText is what Fail over does besides sharing, in the facts' words.
func ffFoText(f FfFailover) []string {
	var out []string
	if f.Shutdown {
		out = append(out, "shut the old server down")
	}
	if f.TakeAddress {
		t := "take its address " + IPMaskText(f.Address)
		if f.Adapter != "" {
			t += " on " + f.Adapter
		}
		out = append(out, t)
	}
	if f.Name == "alias" {
		out = append(out, "answer to its name")
	}
	if f.Name == "dns" {
		t := "move its DNS record"
		if f.DNSServer != "" {
			t += " on " + f.DNSServer
		}
		out = append(out, t)
	}
	return out
}
