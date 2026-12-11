package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Automated Volume Shadow Copy (VSS) and System Volume Information audit model,
// schedule XML reader, bounded-cap advisor, post-cutover planner, and profile
// persistence. Untagged so all logic compiles and tests on Linux and Windows.

const (
	vssMinDiffAreaBytes int64 = 320 << 20 // Windows minimum shadow storage size (320 MB)
	vssDefaultCapMin          = 512 << 20 // Default floor for 10% cap on volumes >= 5 GB
	vssDefaultCapPct          = 10
	vssMaxCapPct              = 80

	vssVolSnapAttrPersistent       int32 = 0x00000001
	vssVolSnapAttrClientAccessible int32 = 0x00000004
	vssVolSnapAttrNoAutoRelease    int32 = 0x00000008
	vssVolSnapAttrRollbackRecovery int32 = 0x00800000
	vssVolSnapAttrFileShare        int32 = 0x04000000

	vssCatPreviousVersions = "previous_versions"
	vssCatPersistentBackup = "persistent_backup"
	vssCatAppRollback      = "app_rollback"
	vssCatFileShareBackup  = "file_share_backup"
	vssCatTransient        = "transient"
)

type vssAuditReport struct {
	Computer    string            `json:"computer,omitempty"`
	CheckedAt   time.Time         `json:"checkedAt,omitempty"`
	Volumes     []vssVolumeAudit  `json:"volumes,omitempty"`
	OrphanTasks []vssScheduleTask `json:"orphanTasks,omitempty"`
	Warnings    []string          `json:"warnings,omitempty"`
	Error       string            `json:"error,omitempty"`
}

type vssVolumeAudit struct {
	Letter      string           `json:"letter,omitempty"`
	VolumeGUID  string           `json:"volumeGuid,omitempty"`
	Label       string           `json:"label,omitempty"`
	FileSystem  string           `json:"fileSystem,omitempty"`
	TotalBytes  int64            `json:"totalBytes,omitempty"`
	FreeBytes   int64            `json:"freeBytes,omitempty"`
	DiffArea    *vssDiffAreaInfo `json:"diffArea,omitempty"`
	Shadows     vssShadowSummary `json:"shadows"`
	Schedule    *vssScheduleTask `json:"schedule,omitempty"`
	SVIFeatures vssSVIFeatures   `json:"sviFeatures"`
}

type vssDiffAreaInfo struct {
	DiffVolume     string `json:"diffVolume,omitempty"`
	UsedBytes      int64  `json:"usedBytes,omitempty"`
	AllocatedBytes int64  `json:"allocatedBytes,omitempty"`
	MaxBytes       int64  `json:"maxBytes,omitempty"` // -1 means unbounded
	Unbounded      bool   `json:"unbounded,omitempty"`
}

type vssShadowSummary struct {
	Total            int                `json:"total,omitempty"`
	PreviousVersions int                `json:"previousVersions,omitempty"`
	PersistentBackup int                `json:"persistentBackup,omitempty"`
	AppRollback      int                `json:"appRollback,omitempty"`
	FileShareBackup  int                `json:"fileShareBackup,omitempty"`
	Transient        int                `json:"transient,omitempty"`
	OldestAt         *time.Time         `json:"oldestAt,omitempty"`
	NewestAt         *time.Time         `json:"newestAt,omitempty"`
	Providers        []vssShadowCreator `json:"providers,omitempty"`
}

type vssShadowCreator struct {
	ProviderID   string `json:"providerId,omitempty"`
	ProviderName string `json:"providerName,omitempty"`
	Category     string `json:"category,omitempty"`
	Count        int    `json:"count,omitempty"`
}

type vssScheduleTask struct {
	TaskName   string               `json:"taskName,omitempty"`
	VolumeGUID string               `json:"volumeGuid,omitempty"`
	Enabled    bool                 `json:"enabled"`
	Triggers   []vssScheduleTrigger `json:"triggers,omitempty"`
	Summary    string               `json:"summary,omitempty"`
	RawXML     string               `json:"rawXml,omitempty"`
}

type vssScheduleTrigger struct {
	Kind     string   `json:"kind,omitempty"`
	Time     string   `json:"time,omitempty"` // 24h machine format "HH:MM"
	Days     []string `json:"days,omitempty"` // "Mon".."Sun"
	Interval int      `json:"interval,omitempty"`
}

type vssSVIFeatures struct {
	Dedup bool `json:"dedup,omitempty"`
	DFSR  bool `json:"dfsr,omitempty"`
	FSRM  bool `json:"fsrm,omitempty"`
}

type vssPostCutoverPlan struct {
	Relevant    bool              `json:"relevant"`
	Summary     string            `json:"summary,omitempty"`
	Volumes     []vssVolumePlan   `json:"volumes,omitempty"`
	OrphanTasks []vssScheduleTask `json:"orphanTasks,omitempty"`
	Reminders   []vssGuidanceItem `json:"reminders,omitempty"`
}

type vssVolumePlan struct {
	Letter            string          `json:"letter"`
	VolumeGUID        string          `json:"volumeGuid,omitempty"`
	TotalBytes        int64           `json:"totalBytes,omitempty"`
	FreeBytes         int64           `json:"freeBytes,omitempty"`
	Source            *vssVolumeAudit `json:"source,omitempty"`
	Target            *vssVolumeAudit `json:"target,omitempty"`
	Recommended       bool            `json:"recommended"`
	Reason            string          `json:"reason,omitempty"`
	SuggestedCapBytes int64           `json:"suggestedCapBytes,omitempty"`
	SuggestedCapPct   int             `json:"suggestedCapPct,omitempty"`
	EnableSchedule    bool            `json:"enableSchedule,omitempty"`
	ScheduleSummary   string          `json:"scheduleSummary,omitempty"`
	Verified          bool            `json:"verified"`
	VerifyNote        string          `json:"verifyNote,omitempty"`
}

type vssGuidanceItem struct {
	Kind   string   `json:"kind,omitempty"`
	Title  string   `json:"title,omitempty"`
	Detail string   `json:"detail,omitempty"`
	Drives []string `json:"drives,omitempty"`
}

var (
	vssUUIDPattern       = regexp.MustCompile(`(?i)^\{?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\}?$`)
	vssVolGUIDPattern    = regexp.MustCompile(`(?i)^(?:\\\\\?\\volume)?\{([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\}\\?$`)
	vssTaskNamePattern   = regexp.MustCompile(`(?i)ShadowCopyVolume\{([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\}`)
	vssForArgPattern     = regexp.MustCompile(`(?i)/for=(?:"([^"]+)"|([^\s"<]+))`)
	vssXMLDeclEncPattern = regexp.MustCompile(`(?i)<\?xml[^?>]*encoding\s*=\s*["'][^"']+["'][^?>]*\?>`)
	vssBoundaryClockRe   = regexp.MustCompile(`T(\d{2}):(\d{2})`)
)

// vssClassifySnapshotAttrs maps VSS_VOLUME_SNAPSHOT_ATTRIBUTES flags to a
// plain creator category.
func vssClassifySnapshotAttrs(attrs int32) string {
	switch {
	case attrs&vssVolSnapAttrClientAccessible != 0:
		return vssCatPreviousVersions
	case attrs&vssVolSnapAttrRollbackRecovery != 0:
		return vssCatAppRollback
	case attrs&vssVolSnapAttrFileShare != 0:
		return vssCatFileShareBackup
	case attrs&(vssVolSnapAttrPersistent|vssVolSnapAttrNoAutoRelease) != 0:
		return vssCatPersistentBackup
	default:
		return vssCatTransient
	}
}

// vssCategoryLabel returns plain-language wording for a snapshot category.
func vssCategoryLabel(cat string) string {
	switch cat {
	case vssCatPreviousVersions:
		return "Windows Previous Versions"
	case vssCatAppRollback:
		return "Application rollback snapshot"
	case vssCatFileShareBackup:
		return "File share backup snapshot"
	case vssCatPersistentBackup:
		return "Persistent backup snapshot"
	default:
		return "Active temporary snapshot"
	}
}

// vssFiletimeToTime converts a Windows 100-ns FILETIME into UTC time.Time.
func vssFiletimeToTime(ft int64) time.Time {
	if ft <= 0 {
		return time.Time{}
	}
	const windowsEpochDiffSec = 11644473600
	secs := ft/10000000 - windowsEpochDiffSec
	nsec := (ft % 10000000) * 100
	return time.Unix(secs, nsec).UTC()
}

// vssCanonicalVolumeGUID normalizes a raw volume GUID or device path to
// lowercase \\?\Volume{xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx}\, or "".
func vssCanonicalVolumeGUID(s string) string {
	s = strings.TrimSpace(s)
	if m := vssVolGUIDPattern.FindStringSubmatch(s); m != nil {
		return `\\?\Volume{` + strings.ToLower(m[1]) + `}\`
	}
	return ""
}

// vssVolumeGUIDID returns just the lowercase {xxxxxxxx-...} part of a volume GUID.
func vssVolumeGUIDID(s string) string {
	canon := vssCanonicalVolumeGUID(s)
	if canon == "" {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(canon, `\\?\Volume`), `\`)
}

// vssDriveLetterUpper extracts a single uppercase A-Z drive letter from "D", "D:", "D:\".
func vssDriveLetterUpper(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, `\`)
	s = strings.TrimSuffix(s, `:`)
	if len(s) == 1 && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) {
		return strings.ToUpper(s)
	}
	return ""
}

type vssTaskXMLDoc struct {
	Triggers struct {
		Calendar []vssTaskCalendarXML `xml:"CalendarTrigger"`
		Time     []vssTaskTimeXML     `xml:"TimeTrigger"`
	} `xml:"Triggers"`
	Settings struct {
		Enabled *bool `xml:"Enabled"`
	} `xml:"Settings"`
	Actions struct {
		Exec []struct {
			Command   string `xml:"Command"`
			Arguments string `xml:"Arguments"`
		} `xml:"Exec"`
	} `xml:"Actions"`
}

type vssTaskCalendarXML struct {
	StartBoundary string `xml:"StartBoundary"`
	Enabled       *bool  `xml:"Enabled"`
	ScheduleByDay *struct {
		DaysInterval int `xml:"DaysInterval"`
	} `xml:"ScheduleByDay"`
	ScheduleByWeek *struct {
		WeeksInterval int `xml:"WeeksInterval"`
		DaysOfWeek    struct {
			Nodes []struct {
				XMLName xml.Name
			} `xml:",any"`
		} `xml:"DaysOfWeek"`
	} `xml:"ScheduleByWeek"`
	ScheduleByMonth *struct {
		DaysOfMonth *struct{} `xml:"DaysOfMonth"`
	} `xml:"ScheduleByMonth"`
}

type vssTaskTimeXML struct {
	StartBoundary string `xml:"StartBoundary"`
	Enabled       *bool  `xml:"Enabled"`
}

func vssShortDayName(xmlDay string) string {
	switch strings.ToLower(strings.TrimSpace(xmlDay)) {
	case "monday":
		return "Mon"
	case "tuesday":
		return "Tue"
	case "wednesday":
		return "Wed"
	case "thursday":
		return "Thu"
	case "friday":
		return "Fri"
	case "saturday":
		return "Sat"
	case "sunday":
		return "Sun"
	default:
		return ""
	}
}

func vssParseClockHHMM(boundary string) (int, int, bool) {
	m := vssBoundaryClockRe.FindStringSubmatch(strings.TrimSpace(boundary))
	if m == nil {
		return 0, 0, false
	}
	hh, err1 := strconv.Atoi(m[1])
	mm, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, false
	}
	return hh, mm, true
}

func vssFormatMachineHHMM(hh, mm int) string {
	if hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", hh, mm)
}

func vssFormatUserClock(hhmm string) string {
	parts := strings.Split(hhmm, ":")
	if len(parts) != 2 {
		return hhmm
	}
	hh, err1 := strconv.Atoi(parts[0])
	mm, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return hhmm
	}
	return uiClock(time.Date(2000, 1, 1, hh, mm, 0, 0, time.Local))
}

func vssExtractForVolumeGUID(args string) string {
	m := vssForArgPattern.FindStringSubmatch(args)
	if m == nil {
		return ""
	}
	raw := m[1]
	if raw == "" {
		raw = m[2]
	}
	return vssCanonicalVolumeGUID(raw)
}

func vssPrepareTaskXMLForParse(raw string) string {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "\ufeff")
	if vssXMLDeclEncPattern.MatchString(s) {
		s = vssXMLDeclEncPattern.ReplaceAllString(s, `<?xml version="1.0" encoding="UTF-8"?>`)
	}
	return s
}

// vssParseScheduleTaskXML extracts the volume GUID, enabled flag, triggers,
// and human summary from a Task Scheduler ShadowCopyVolume XML definition.
func vssParseScheduleTaskXML(taskName, xmlText string) (vssScheduleTask, bool) {
	task := vssScheduleTask{
		TaskName: strings.TrimSpace(taskName),
		Enabled:  true,
		RawXML:   strings.TrimSpace(xmlText),
	}
	if m := vssTaskNamePattern.FindStringSubmatch(task.TaskName); m != nil {
		task.VolumeGUID = `\\?\Volume{` + strings.ToLower(m[1]) + `}\`
	}
	if task.RawXML != "" {
		var doc vssTaskXMLDoc
		if err := xml.Unmarshal([]byte(vssPrepareTaskXMLForParse(task.RawXML)), &doc); err != nil {
			if task.VolumeGUID == "" {
				return vssScheduleTask{}, false
			}
			task.Summary = "Scheduled shadow copy task"
			return task, true
		}
		if doc.Settings.Enabled != nil {
			task.Enabled = *doc.Settings.Enabled
		}
		if task.VolumeGUID == "" {
			for _, ex := range doc.Actions.Exec {
				if g := vssExtractForVolumeGUID(ex.Arguments); g != "" {
					task.VolumeGUID = g
					break
				}
			}
		}
		var enabledTriggers []vssScheduleTrigger
		var allTriggers []vssScheduleTrigger
		for _, cal := range doc.Triggers.Calendar {
			hh, mm, hasClock := vssParseClockHHMM(cal.StartBoundary)
			trig := vssScheduleTrigger{Kind: "other"}
			if hasClock {
				trig.Time = vssFormatMachineHHMM(hh, mm)
			}
			switch {
			case cal.ScheduleByWeek != nil:
				trig.Kind = "weekly"
				trig.Interval = cal.ScheduleByWeek.WeeksInterval
				seen := map[string]bool{}
				for _, node := range cal.ScheduleByWeek.DaysOfWeek.Nodes {
					if short := vssShortDayName(node.XMLName.Local); short != "" && !seen[short] {
						seen[short] = true
						trig.Days = append(trig.Days, short)
					}
				}
			case cal.ScheduleByDay != nil:
				trig.Kind = "daily"
				trig.Interval = cal.ScheduleByDay.DaysInterval
			case cal.ScheduleByMonth != nil:
				trig.Kind = "monthly"
			}
			allTriggers = append(allTriggers, trig)
			if cal.Enabled == nil || *cal.Enabled {
				enabledTriggers = append(enabledTriggers, trig)
			}
		}
		for _, tt := range doc.Triggers.Time {
			hh, mm, hasClock := vssParseClockHHMM(tt.StartBoundary)
			trig := vssScheduleTrigger{Kind: "other"}
			if hasClock {
				trig.Time = vssFormatMachineHHMM(hh, mm)
			}
			allTriggers = append(allTriggers, trig)
			if tt.Enabled == nil || *tt.Enabled {
				enabledTriggers = append(enabledTriggers, trig)
			}
		}
		if len(enabledTriggers) > 0 {
			task.Triggers = enabledTriggers
		} else {
			task.Triggers = allTriggers
		}
	}
	if task.VolumeGUID == "" && !strings.HasPrefix(strings.ToLower(task.TaskName), "shadowcopyvolume{") {
		return vssScheduleTask{}, false
	}
	task.Summary = vssFormatScheduleSummary(task.Triggers, task.Enabled)
	return task, true
}

func vssFormatDaysText(days []string) string {
	if len(days) == 0 {
		return "Daily"
	}
	order := map[string]int{"Mon": 0, "Tue": 1, "Wed": 2, "Thu": 3, "Fri": 4, "Sat": 5, "Sun": 6}
	uniq := []string{}
	seen := map[string]bool{}
	for _, d := range days {
		if _, ok := order[d]; ok && !seen[d] {
			seen[d] = true
			uniq = append(uniq, d)
		}
	}
	sort.Slice(uniq, func(i, j int) bool { return order[uniq[i]] < order[uniq[j]] })
	joined := strings.Join(uniq, ",")
	switch joined {
	case "Mon,Tue,Wed,Thu,Fri":
		return "Mon\u2013Fri"
	case "Mon,Tue,Wed,Thu,Fri,Sat,Sun":
		return "Daily"
	default:
		return strings.Join(uniq, ", ")
	}
}

// vssFormatScheduleSummary describes a schedule's triggers in plain words using
// uiClock so 12/24-hour user settings are respected.
func vssFormatScheduleSummary(triggers []vssScheduleTrigger, enabled bool) string {
	if len(triggers) == 0 {
		if !enabled {
			return "Disabled scheduled task"
		}
		return "Scheduled shadow copy task"
	}
	type group struct {
		label string
		times []string
	}
	var groups []*group
	byLabel := map[string]*group{}
	for _, tr := range triggers {
		var lbl string
		switch tr.Kind {
		case "daily":
			if tr.Interval > 1 {
				lbl = fmt.Sprintf("Every %d days", tr.Interval)
			} else {
				lbl = "Daily"
			}
		case "weekly":
			lbl = vssFormatDaysText(tr.Days)
		case "monthly":
			lbl = "Monthly"
		default:
			lbl = "Scheduled"
		}
		g := byLabel[lbl]
		if g == nil {
			g = &group{label: lbl}
			byLabel[lbl] = g
			groups = append(groups, g)
		}
		if tr.Time != "" {
			tStr := vssFormatUserClock(tr.Time)
			dup := false
			for _, existing := range g.times {
				if existing == tStr {
					dup = true
					break
				}
			}
			if !dup {
				g.times = append(g.times, tStr)
			}
		}
	}
	var parts []string
	for _, g := range groups {
		if len(g.times) > 0 {
			parts = append(parts, g.label+" at "+strings.Join(g.times, ", "))
		} else {
			parts = append(parts, g.label)
		}
	}
	text := strings.Join(parts, "; ")
	if !enabled {
		text += " (disabled)"
	}
	return text
}

// vssNormalizeCapBytes validates an explicit shadow storage cap. It strictly
// refuses 0 (which deletes diff areas) and negative values (unbounded).
func vssNormalizeCapBytes(capBytes, volumeTotal int64) (int64, error) {
	if capBytes <= 0 {
		return 0, errors.New("choose a fixed maximum size in megabytes or gigabytes; zero or unlimited shadow storage is not allowed here")
	}
	if capBytes < vssMinDiffAreaBytes {
		return 0, errors.New("Windows requires a shadow copy storage limit of at least 320 MB")
	}
	if volumeTotal > 0 {
		maxAllowed := volumeTotal * vssMaxCapPct / 100
		if maxAllowed < vssMinDiffAreaBytes {
			maxAllowed = volumeTotal
		}
		if capBytes > maxAllowed {
			return 0, fmt.Errorf("the shadow copy storage limit cannot exceed %d%% of the volume (%s)", vssMaxCapPct, vsGB(maxAllowed))
		}
	}
	return capBytes, nil
}

// vssRecommendedCapBytes chooses an explicit, bounded shadow storage cap
// for a target volume. Unbounded source volumes default to 10% (min 512 MB).
func vssRecommendedCapBytes(totalBytes int64, sourceDiff *vssDiffAreaInfo) (capBytes int64, pct int, why string) {
	floor := int64(vssDefaultCapMin)
	if totalBytes > 0 && totalBytes < 5*vsGiB {
		floor = vssMinDiffAreaBytes
	}
	defaultCap := totalBytes * vssDefaultCapPct / 100
	if defaultCap < floor {
		defaultCap = floor
	}
	if totalBytes > 0 && defaultCap > totalBytes*vssMaxCapPct/100 {
		defaultCap = totalBytes * vssMaxCapPct / 100
	}
	if defaultCap < vssMinDiffAreaBytes {
		defaultCap = vssMinDiffAreaBytes
	}
	if sourceDiff != nil && !sourceDiff.Unbounded && sourceDiff.MaxBytes >= vssMinDiffAreaBytes {
		srcMax := sourceDiff.MaxBytes
		if totalBytes <= 0 || srcMax <= totalBytes*50/100 {
			p := 0
			if totalBytes > 0 {
				p = int((srcMax*100 + totalBytes/2) / totalBytes)
				if p < 1 {
					p = 1
				}
			}
			return srcMax, p, fmt.Sprintf("Matches the source volume's %s shadow storage limit.", vsGB(srcMax))
		}
	}
	pct = vssDefaultCapPct
	if totalBytes > 0 {
		pct = int((defaultCap*100 + totalBytes/2) / totalBytes)
		if pct < 1 {
			pct = 1
		}
	}
	if sourceDiff != nil && sourceDiff.Unbounded {
		return defaultCap, pct, fmt.Sprintf("Replaces the source's unbounded storage with a %d%% (%s) limit so shadow copies cannot fill the drive.", pct, vsGB(defaultCap))
	}
	return defaultCap, pct, fmt.Sprintf("Sets a %d%% (%s) maximum shadow copy storage limit.", pct, vsGB(defaultCap))
}

func vssVolumeHasRelevantSourceState(v *vssVolumeAudit) bool {
	if v == nil {
		return false
	}
	if v.Schedule != nil && v.Schedule.Enabled {
		return true
	}
	if v.Shadows.PreviousVersions > 0 || v.Shadows.PersistentBackup > 0 || v.Shadows.AppRollback > 0 || v.Shadows.FileShareBackup > 0 {
		return true
	}
	if v.DiffArea != nil && (v.DiffArea.Unbounded || v.DiffArea.UsedBytes > 0 || v.DiffArea.MaxBytes > 0) {
		return true
	}
	return v.SVIFeatures.Dedup || v.SVIFeatures.DFSR || v.SVIFeatures.FSRM
}

// vssBuildPostCutoverPlan compares a recorded source audit against the target
// server's live audit to compute per-volume actions, orphan tasks, and guidance.
func vssBuildPostCutoverPlan(source, target *vssAuditReport) vssPostCutoverPlan {
	plan := vssPostCutoverPlan{}
	srcByLetter := map[string]*vssVolumeAudit{}
	tgtByLetter := map[string]*vssVolumeAudit{}
	var order []string
	seen := map[string]bool{}
	if source != nil {
		for i := range source.Volumes {
			v := &source.Volumes[i]
			l := vssDriveLetterUpper(v.Letter)
			if l == "" || (v.FileSystem != "" && !strings.EqualFold(v.FileSystem, "NTFS")) {
				continue
			}
			srcByLetter[l] = v
			if !seen[l] {
				seen[l] = true
				order = append(order, l)
			}
		}
	}
	if target != nil {
		for i := range target.Volumes {
			v := &target.Volumes[i]
			l := vssDriveLetterUpper(v.Letter)
			if l == "" || (v.FileSystem != "" && !strings.EqualFold(v.FileSystem, "NTFS")) {
				continue
			}
			tgtByLetter[l] = v
			if !seen[l] {
				seen[l] = true
				order = append(order, l)
			}
		}
		for _, ot := range target.OrphanTasks {
			plan.OrphanTasks = append(plan.OrphanTasks, ot)
		}
	}
	sort.Strings(order)

	var backupDrives, dedupDrives, dfsrDrives, fsrmDrives []string
	backupProviders := map[string]bool{}

	for _, letter := range order {
		sv := srcByLetter[letter]
		tv := tgtByLetter[letter]
		var totalBytes, freeBytes int64
		var volGUID string
		if tv != nil {
			totalBytes, freeBytes, volGUID = tv.TotalBytes, tv.FreeBytes, tv.VolumeGUID
		} else if sv != nil {
			totalBytes, freeBytes = sv.TotalBytes, sv.FreeBytes
		}
		var srcDiff *vssDiffAreaInfo
		if sv != nil {
			srcDiff = sv.DiffArea
		}
		capBytes, capPct, capWhy := vssRecommendedCapBytes(totalBytes, srcDiff)
		needSchedule := sv != nil && ((sv.Schedule != nil && sv.Schedule.Enabled) || sv.Shadows.PreviousVersions > 0)
		schedSummary := ""
		if sv != nil && sv.Schedule != nil && sv.Schedule.Summary != "" {
			schedSummary = sv.Schedule.Summary
		} else if tv != nil && tv.Schedule != nil && tv.Schedule.Summary != "" {
			schedSummary = tv.Schedule.Summary
		} else if needSchedule {
			schedSummary = vssFormatScheduleSummary([]vssScheduleTrigger{
				{Kind: "weekly", Days: []string{"Mon", "Tue", "Wed", "Thu", "Fri"}, Time: "07:00"},
				{Kind: "weekly", Days: []string{"Mon", "Tue", "Wed", "Thu", "Fri"}, Time: "12:00"},
			}, true)
		}

		recommended := false
		var reasons []string
		if sv != nil {
			if sv.DiffArea != nil && sv.DiffArea.Unbounded {
				recommended = true
				reasons = append(reasons, "Source shadow storage was unbounded.")
			} else if sv.DiffArea != nil && sv.DiffArea.UsedBytes > 0 {
				reasons = append(reasons, fmt.Sprintf("Source held %s in shadow storage.", vsGB(sv.DiffArea.UsedBytes)))
			}
			if needSchedule {
				recommended = true
				if sv.Schedule != nil && sv.Schedule.Enabled {
					reasons = append(reasons, "Previous Versions schedule was active on the old drive.")
				} else {
					reasons = append(reasons, "Previous Versions shadow copies were present on the old drive.")
				}
			}
			if sv.Shadows.PersistentBackup+sv.Shadows.AppRollback+sv.Shadows.FileShareBackup > 0 {
				backupDrives = append(backupDrives, letter+":")
				for _, p := range sv.Shadows.Providers {
					if p.Category != vssCatPreviousVersions && p.Category != vssCatTransient && p.ProviderName != "" {
						backupProviders[p.ProviderName] = true
					}
				}
			}
			if sv.SVIFeatures.Dedup {
				dedupDrives = append(dedupDrives, letter+":")
			}
			if sv.SVIFeatures.DFSR {
				dfsrDrives = append(dfsrDrives, letter+":")
			}
			if sv.SVIFeatures.FSRM {
				fsrmDrives = append(fsrmDrives, letter+":")
			}
		}
		if tv != nil && tv.DiffArea != nil && tv.DiffArea.Unbounded {
			recommended = true
			reasons = append(reasons, "This drive currently has an unbounded shadow storage limit.")
		}
		if len(reasons) == 0 {
			reasons = append(reasons, capWhy)
		}

		verified := false
		verifyNote := ""
		if tv != nil {
			hasBoundedCap := tv.DiffArea != nil && !tv.DiffArea.Unbounded && tv.DiffArea.MaxBytes >= vssMinDiffAreaBytes
			hasLiveSched := tv.Schedule != nil && tv.Schedule.Enabled && (tv.VolumeGUID == "" || strings.EqualFold(tv.Schedule.VolumeGUID, tv.VolumeGUID))
			switch {
			case !hasBoundedCap && needSchedule && !hasLiveSched:
				verifyNote = "Needs bounded shadow storage limit and Previous Versions schedule."
			case !hasBoundedCap:
				if tv.DiffArea != nil && tv.DiffArea.Unbounded {
					verifyNote = "Shadow storage is unbounded; set an explicit limit."
				} else if tv.DiffArea == nil {
					verifyNote = "No shadow storage limit set yet."
				} else {
					verifyNote = "Shadow storage limit is below 320 MB."
				}
			case needSchedule && !hasLiveSched:
				verifyNote = fmt.Sprintf("Storage capped at %s, but Previous Versions schedule is not bound to this drive yet.", vsGB(tv.DiffArea.MaxBytes))
			default:
				verified = true
				if hasLiveSched {
					verifyNote = fmt.Sprintf("Capped at %s; Previous Versions active (%s).", vsGB(tv.DiffArea.MaxBytes), tv.Schedule.Summary)
				} else {
					verifyNote = fmt.Sprintf("Capped at %s.", vsGB(tv.DiffArea.MaxBytes))
				}
			}
		} else {
			verifyNote = "Check the target server to verify this drive's live settings."
		}

		vp := vssVolumePlan{
			Letter:            letter,
			VolumeGUID:        volGUID,
			TotalBytes:        totalBytes,
			FreeBytes:         freeBytes,
			Source:            sv,
			Target:            tv,
			Recommended:       recommended,
			Reason:            strings.Join(reasons, " "),
			SuggestedCapBytes: capBytes,
			SuggestedCapPct:   capPct,
			EnableSchedule:    needSchedule,
			ScheduleSummary:   schedSummary,
			Verified:          verified,
			VerifyNote:        verifyNote,
		}
		plan.Volumes = append(plan.Volumes, vp)
	}

	if len(backupDrives) > 0 {
		var provList []string
		for p := range backupProviders {
			provList = append(provList, p)
		}
		sort.Strings(provList)
		provNote := ""
		if len(provList) > 0 {
			provNote = " (" + strings.Join(provList, ", ") + ")"
		}
		plan.Reminders = append(plan.Reminders, vssGuidanceItem{
			Kind:   "backup",
			Title:  "Re-point backup jobs on " + strings.Join(backupDrives, ", "),
			Detail: "Persistent backup snapshots" + provNote + " were found on the old server. Existing off-server backups remain intact; confirm your backup software targets this new server and expect its first job to run a full scan.",
			Drives: backupDrives,
		})
	}
	if len(dedupDrives) > 0 {
		plan.Reminders = append(plan.Reminders, vssGuidanceItem{
			Kind:   "dedup",
			Title:  "Data Deduplication on " + strings.Join(dedupDrives, ", "),
			Detail: "Data Deduplication was active on the old volume. Files copied over expanded and work normally; enable Windows Data Deduplication on the new volume if you still want deduplication savings.",
			Drives: dedupDrives,
		})
	}
	if len(dfsrDrives) > 0 {
		plan.Reminders = append(plan.Reminders, vssGuidanceItem{
			Kind:   "dfsr",
			Title:  "DFS Replication on " + strings.Join(dfsrDrives, ", "),
			Detail: "DFSR state in System Volume Information is excluded from file copies. Confirm the DFS Replication service initializes cleanly on the new volume after cutover.",
			Drives: dfsrDrives,
		})
	}
	if len(fsrmDrives) > 0 {
		plan.Reminders = append(plan.Reminders, vssGuidanceItem{
			Kind:   "fsrm",
			Title:  "File Server Resource Manager on " + strings.Join(fsrmDrives, ", "),
			Detail: "FSRM metadata was present on the old volume. Confirm File Server Resource Manager quotas and file screens are in place on the new volume.",
			Drives: fsrmDrives,
		})
	}

	recCount, needCount := 0, 0
	for _, vp := range plan.Volumes {
		if vp.Recommended {
			recCount++
			if !vp.Verified {
				needCount++
			}
		}
	}
	activeOrphans := 0
	for _, ot := range plan.OrphanTasks {
		if ot.Enabled {
			activeOrphans++
		}
	}
	plan.Relevant = recCount > 0 || len(plan.OrphanTasks) > 0 || len(plan.Reminders) > 0
	switch {
	case !plan.Relevant:
		plan.Summary = "No shadow copy schedules, unbounded storage limits, or excluded volume features were detected on the old server."
	case target == nil && recCount > 0:
		plan.Summary = fmt.Sprintf("%d drive(s) had shadow copies or unbounded shadow storage on the old server. Check the new server to configure bounded limits and re-bind Previous Versions.", recCount)
	case needCount == 0 && activeOrphans == 0 && recCount > 0:
		plan.Summary = fmt.Sprintf("Verified: all %d recommended drive(s) on the new server have bounded shadow copy storage and active schedules.", recCount)
	case needCount > 0 || activeOrphans > 0:
		plan.Summary = fmt.Sprintf("%d drive(s) need bounded shadow storage or schedule binding on the new server%s.", needCount, func() string {
			if activeOrphans > 0 {
				return fmt.Sprintf(", and %d old-volume scheduled task(s) can be disabled", activeOrphans)
			}
			return ""
		}())
	default:
		plan.Summary = "Review the detected backup or storage notes from the old server."
	}
	return plan
}

// vssRunbookNotes turns a source audit into targeted Before/Verify checklist
// steps for the Replication Runbook, returning nothing when none apply.
func vssRunbookNotes(report *vssAuditReport) (before []string, verify []string) {
	if report == nil {
		return nil, nil
	}
	var unboundedDrives, schedDrives, backupDrives, dedupDrives, dfsrDrives, fsrmDrives []string
	backupProviders := map[string]bool{}
	for _, v := range report.Volumes {
		l := vssDriveLetterUpper(v.Letter)
		if l == "" {
			continue
		}
		drive := l + ":"
		if v.DiffArea != nil && v.DiffArea.Unbounded {
			unboundedDrives = append(unboundedDrives, drive)
		}
		if (v.Schedule != nil && v.Schedule.Enabled) || v.Shadows.PreviousVersions > 0 {
			schedDrives = append(schedDrives, drive)
		}
		if v.Shadows.PersistentBackup+v.Shadows.AppRollback+v.Shadows.FileShareBackup > 0 {
			backupDrives = append(backupDrives, drive)
			for _, p := range v.Shadows.Providers {
				if p.Category != vssCatPreviousVersions && p.Category != vssCatTransient && p.ProviderName != "" {
					backupProviders[p.ProviderName] = true
				}
			}
		}
		if v.SVIFeatures.Dedup {
			dedupDrives = append(dedupDrives, drive)
		}
		if v.SVIFeatures.DFSR {
			dfsrDrives = append(dfsrDrives, drive)
		}
		if v.SVIFeatures.FSRM {
			fsrmDrives = append(fsrmDrives, drive)
		}
	}
	if len(unboundedDrives) > 0 {
		before = append(before, "Source drive(s) "+strings.Join(unboundedDrives, ", ")+" use unbounded shadow copy storage; this shadow storage is excluded from file copies.")
		verify = append(verify, "Use Shadow copies… in the application on the new server to set an explicit maximum shadow storage cap (such as 10%) on "+strings.Join(unboundedDrives, ", ")+" instead of unbounded storage.")
	}
	if len(schedDrives) > 0 {
		verify = append(verify, "Use Shadow copies… in the application on the new server to re-bind Previous Versions schedules for "+strings.Join(schedDrives, ", ")+" to the new volume IDs.")
	}
	if len(backupDrives) > 0 {
		var provs []string
		for p := range backupProviders {
			provs = append(provs, p)
		}
		sort.Strings(provs)
		provText := ""
		if len(provs) > 0 {
			provText = " (" + strings.Join(provs, ", ") + ")"
		}
		verify = append(verify, "Confirm your backup agent"+provText+" targets the new server for "+strings.Join(backupDrives, ", ")+"; off-server backups stay intact, and the first post-cutover backup normally runs a full scan.")
	}
	if len(dedupDrives) > 0 {
		verify = append(verify, "Data Deduplication was active on "+strings.Join(dedupDrives, ", ")+"; copied files are expanded and readable, so enable Deduplication on the new volume if storage savings are needed.")
	}
	if len(dfsrDrives) > 0 {
		verify = append(verify, "DFS Replication database in System Volume Information on "+strings.Join(dfsrDrives, ", ")+" was excluded; confirm DFSR initializes on the new volume.")
	}
	if len(fsrmDrives) > 0 {
		verify = append(verify, "File Server Resource Manager settings were present on "+strings.Join(fsrmDrives, ", ")+"; confirm quotas and file screens on the new volume.")
	}
	return before, verify
}

// vssProfileRecord binds one saved source audit to its agent ID and server name.
type vssProfileRecord struct {
	AgentID string          `json:"agentId,omitempty"`
	Server  string          `json:"server"`
	Updated time.Time       `json:"updated"`
	Report  *vssAuditReport `json:"report"`
}

// vssProfileStore saves and reloads inspected source VSS audits safely.
type vssProfileStore struct {
	mu   sync.Mutex
	path string
}

func newVSSProfileStore(path string) *vssProfileStore {
	return &vssProfileStore{path: path}
}

func (s *vssProfileStore) loadMapLocked() (map[string]*vssProfileRecord, error) {
	out := map[string]*vssProfileRecord{}
	raw, err := vmReadRecordFile(s.path)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var file struct {
		Profiles []*vssProfileRecord `json:"profiles"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return out, fmt.Errorf("%s: %w", s.path, err)
	}
	for _, rec := range file.Profiles {
		if rec == nil || rec.Report == nil {
			continue
		}
		key := vssProfileKey(rec.AgentID, rec.Server)
		if key != "" {
			out[key] = rec
		}
	}
	return out, nil
}

func vssProfileKey(agentID, server string) string {
	if id := strings.ToLower(strings.TrimSpace(agentID)); id != "" {
		return "id:" + id
	}
	if host := strings.ToLower(strings.TrimSpace(asHostOf(server))); host != "" {
		return "host:" + host
	}
	return ""
}

func (s *vssProfileStore) Save(agentID, server string, report *vssAuditReport) error {
	if s == nil || s.path == "" || report == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, _ := s.loadMapLocked()
	host := strings.TrimSpace(asHostOf(server))
	if host == "" {
		host = strings.TrimSpace(report.Computer)
	}
	key := vssProfileKey(agentID, host)
	if key == "" {
		return errors.New("server name is missing")
	}
	// Remove an older host-only entry when the same server gets bound to an agent ID.
	if agentID != "" && host != "" {
		for k, existing := range m {
			if existing != nil && ffSameServer(existing.Server, host) && k != key {
				delete(m, k)
			}
		}
	}
	now := time.Now().UTC()
	if !report.CheckedAt.IsZero() {
		now = report.CheckedAt.UTC()
	}
	m[key] = &vssProfileRecord{
		AgentID: strings.TrimSpace(agentID),
		Server:  host,
		Updated: now,
		Report:  report,
	}
	var list []*vssProfileRecord
	for _, rec := range m {
		list = append(list, rec)
	}
	sort.Slice(list, func(i, j int) bool {
		return strings.ToLower(list[i].Server) < strings.ToLower(list[j].Server)
	})
	raw, err := json.MarshalIndent(struct {
		Profiles []*vssProfileRecord `json:"profiles"`
	}{Profiles: list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*25) * time.Millisecond)
		}
		if err := replWriteFileAtomic(s.path, raw); err == nil {
			return nil
		} else {
			lastErr = err
			if !vmRecordReplaceRetryable(err) {
				return err
			}
		}
	}
	return lastErr
}

func (s *vssProfileStore) Find(agentID, server string) *vssProfileRecord {
	if s == nil || s.path == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadMapLocked()
	if err != nil {
		return nil
	}
	if agentID != "" {
		if rec := m["id:"+strings.ToLower(strings.TrimSpace(agentID))]; rec != nil {
			return rec
		}
	}
	host := strings.TrimSpace(asHostOf(server))
	if host != "" {
		if rec := m["host:"+strings.ToLower(host)]; rec != nil {
			return rec
		}
		var best *vssProfileRecord
		for _, rec := range m {
			if rec == nil || rec.Report == nil {
				continue
			}
			if ffSameServer(rec.Server, host) || ffSameServer(rec.Report.Computer, host) {
				if best == nil || rec.Updated.After(best.Updated) {
					best = rec
				}
			}
		}
		return best
	}
	return nil
}

func (s *vssProfileStore) AllByServer() map[string]*vssAuditReport {
	out := map[string]*vssAuditReport{}
	if s == nil || s.path == "" {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadMapLocked()
	if err != nil {
		return out
	}
	for _, rec := range m {
		if rec == nil || rec.Report == nil {
			continue
		}
		if rec.Server != "" {
			out[strings.ToLower(rec.Server)] = rec.Report
		}
		if rec.AgentID != "" {
			out[strings.ToLower(rec.AgentID)] = rec.Report
		}
		if rec.Report.Computer != "" {
			out[strings.ToLower(rec.Report.Computer)] = rec.Report
		}
	}
	return out
}

var (
	replAgentVSSAuditFn  = vssInspectLocal
	replAgentVSSSetCapFn = vssSetDiffAreaCapLocal
)

// vssFriendlyFetchError converts low-level HTTP, TLS, timeout, or connection
// errors into plain-English guidance suitable for Drive Inspector and dialogs.
func vssFriendlyFetchError(host string, err error) string {
	if err == nil {
		return ""
	}
	who := strings.TrimSpace(host)
	if who == "" {
		who = "the old server"
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "Reading Shadow Copy settings on " + who + " took longer than expected because the server has many snapshots. Click Check now to try again."
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "deadline exceeded") || strings.Contains(low, "client.timeout") || strings.Contains(low, "timed out") {
		return "Reading Shadow Copy settings on " + who + " took longer than expected because the server has many snapshots. Click Check now to try again."
	}
	if strings.Contains(low, "actively refused") || strings.Contains(low, "connection refused") || strings.Contains(low, "connectex") || strings.Contains(low, "eof") || strings.Contains(low, "forcibly closed") || strings.Contains(low, "connection reset") {
		return "The replication agent on " + who + " is restarting or not reachable right now. Click Check now in a moment."
	}
	return "Shadow Copy settings on " + who + " could not be read right now. Click Check now to try again."
}
