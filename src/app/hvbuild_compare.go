package main

// Compare findings (2026-12-08, owner after MCHC HV-HOST03: Compare listed
// "BIOS differs ... update the firmware before joining" for an existing node
// with an older BIOS and the same processor, and a time zone difference whose
// fix lived in a step that ran after Join). The Compare step's script only
// reads each computer's facts and prints them as one note; Go judges them
// here: it names the computer that differs from the others, says whether the
// difference blocks the join, and gives the step that fixes it, so the page
// can offer Fix on the row and re-check it in place.

import (
	"encoding/json"
	"sort"
	"strings"
)

// hvBuildCompareFactsTag starts the note that carries the facts; Go removes
// it before anyone sees the notes.
const hvBuildCompareFactsTag = "@@COMPARE@@"

type hvBuildCompareFact struct {
	Computer string `json:"computer"`
	OK       bool   `json:"ok"`
	Error    string `json:"error"`
	BIOS     string `json:"bios"`
	Model    string `json:"model"`
	CPU      string `json:"cpu"`
	Sockets  int    `json:"sockets"`
	Cores    int    `json:"cores"`
	SLAT     bool   `json:"slat"`
	VTX      bool   `json:"vtx"`
	Build    string `json:"build"`
	KB       string `json:"kb"`
	Zone     string `json:"zone"`
	ZoneID   string `json:"zoneId"`
	Bias     int    `json:"bias"`
}

// hvBuildCompareFinding is one difference, in plain words, with the step and
// fix that resolve it.
type hvBuildCompareFinding struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	Node string `json:"node,omitempty"`
	// Owner is the step that fixes it, Fix the check fix ID the page runs
	// and Value what that fix sets (a time zone ID).
	Owner  string `json:"owner,omitempty"`
	Fix    string `json:"fix,omitempty"`
	Value  string `json:"value,omitempty"`
	Blocks bool   `json:"blocks"`
}

// hvBuildCompareParse takes the facts note out of a Compare output's notes.
func hvBuildCompareParse(notes []string) ([]hvBuildCompareFact, []string, bool) {
	rest := []string{}
	var facts []hvBuildCompareFact
	found := false
	for _, note := range notes {
		if !strings.HasPrefix(note, hvBuildCompareFactsTag) {
			rest = append(rest, note)
			continue
		}
		var body struct {
			Facts dxList[hvBuildCompareFact] `json:"facts"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(note, hvBuildCompareFactsTag)), &body) == nil {
			facts = append(facts, body.Facts...)
			found = true
		}
	}
	return facts, rest, found
}

func hvBuildCompareZone(f hvBuildCompareFact) string {
	if f.ZoneID != "" {
		return f.ZoneID
	}
	return f.Zone
}

// hvBuildOddOut groups the computers by a value and returns the value most
// of them share (members first on a tie, then the first computer's) and the
// computers that differ from it. Nothing differs when all share one value.
func hvBuildOddOut(facts []hvBuildCompareFact, members map[string]bool, value func(hvBuildCompareFact) string) (string, []hvBuildCompareFact) {
	count, memberCount, first := map[string]int{}, map[string]int{}, map[string]int{}
	for index, f := range facts {
		v := value(f)
		if v == "" {
			continue
		}
		count[v]++
		if members[hvBuildShort(f.Computer)] {
			memberCount[v]++
		}
		if _, ok := first[v]; !ok {
			first[v] = index
		}
	}
	if len(count) < 2 {
		return "", nil
	}
	values := []string{}
	for v := range count {
		values = append(values, v)
	}
	sort.Slice(values, func(i, j int) bool {
		a, b := values[i], values[j]
		if memberCount[a] != memberCount[b] {
			return memberCount[a] > memberCount[b]
		}
		if count[a] != count[b] {
			return count[a] > count[b]
		}
		return first[a] < first[b]
	})
	want := values[0]
	odd := []hvBuildCompareFact{}
	for _, f := range facts {
		if v := value(f); v != "" && v != want {
			odd = append(odd, f)
		}
	}
	return want, odd
}

// hvBuildCmpName is a computer as the comparison names it: its first DNS
// label in capitals, or the address as typed.
func hvBuildCmpName(name string) string {
	name = strings.TrimSpace(name)
	if short := hvBuildShortName(name); short != "" {
		return strings.ToUpper(short)
	}
	return name
}

// hvBuildCompareJudge turns the facts into warnings (one line each) and
// findings. Existing cluster members set the standard; a new node that
// differs is the one to fix.
func hvBuildCompareJudge(plan hvBuildPlan, facts []hvBuildCompareFact) ([]string, []hvBuildCompareFinding) {
	members := map[string]bool{}
	for _, name := range hvBuildMembers(plan) {
		members[hvBuildShort(name)] = true
	}
	settingsHosts := map[string]bool{}
	for _, name := range hvBuildSettingsComputers(plan) {
		settingsHosts[hvBuildShort(name)] = true
	}
	readable := []hvBuildCompareFact{}
	out := []hvBuildCompareFinding{}
	for _, f := range facts {
		if !f.OK {
			out = append(out, hvBuildCompareFinding{Kind: "unread", Node: f.Computer, Blocks: true,
				Text: hvBuildCmpName(f.Computer) + " could not be read for the comparison: " + strings.TrimSpace(f.Error) + " Check that WinRM answers from this computer, then preview Compare again."})
			continue
		}
		readable = append(readable, f)
	}
	others := func(odd hvBuildCompareFact) string {
		if len(readable) == 2 {
			for _, f := range readable {
				if f.Computer != odd.Computer {
					return hvBuildCmpName(f.Computer) + " is"
				}
			}
		}
		return "the others are"
	}
	isMember := func(f hvBuildCompareFact) bool { return members[hvBuildShort(f.Computer)] }
	if len(readable) >= 2 {
		cpuWant, cpuOdd := hvBuildOddOut(readable, members, func(f hvBuildCompareFact) string { return f.CPU })
		cpuDiffers := map[string]bool{}
		for _, f := range cpuOdd {
			cpuDiffers[f.Computer] = true
			out = append(out, hvBuildCompareFinding{Kind: "cpu", Node: f.Computer, Blocks: false,
				Text: hvBuildCmpName(f.Computer) + " has " + f.CPU + "; " + others(f) + " on " + cpuWant + ". This doesn't block the join, but VMs need processor compatibility mode (set while each VM is off) to live migrate between different processors."})
		}
		// Virtualization is judged against what Hyper-V needs, never the
		// majority: a member with it off must not make a healthy node odd.
		for _, f := range readable {
			if f.SLAT && f.VTX {
				continue
			}
			out = append(out, hvBuildCompareFinding{Kind: "virt", Node: f.Computer, Blocks: true,
				Text: hvBuildCmpName(f.Computer) + " does not report processor virtualization fully on (second level address translation " + hvBoolWord(f.SLAT) + ", virtualization in firmware " + hvBoolWord(f.VTX) + "). This blocks the join: Hyper-V cannot run VMs the same way there. Turn on Virtualization Technology in its BIOS setup (iDRAC or iLO, System BIOS > Processor Settings), restart it, then preview Compare again."})
		}
		biosWant, biosOdd := hvBuildNewest(readable, func(f hvBuildCompareFact) string { return f.BIOS })
		for _, f := range biosOdd {
			when := "Update " + hvBuildCmpName(f.Computer) + " before moving VMs to it."
			if isMember(f) {
				when = "Update " + hvBuildCmpName(f.Computer) + " after draining it."
			}
			same := "same CPU model"
			if cpuDiffers[f.Computer] {
				same = "processors differ, see the processor row"
			}
			out = append(out, hvBuildCompareFinding{Kind: "bios", Node: f.Computer, Blocks: false,
				Text: hvBuildCmpName(f.Computer) + " is on BIOS " + hvBuildBIOSVersion(f.BIOS) + "; " + others(f) + " on " + hvBuildBIOSVersion(biosWant) + ". This doesn't block the join (" + same + "). " + when})
		}
		buildWant, buildOdd := hvBuildNewest(readable, func(f hvBuildCompareFact) string { return f.Build })
		for _, f := range buildOdd {
			finding := hvBuildCompareFinding{Kind: "updates", Node: f.Computer, Blocks: false,
				Text: hvBuildCmpName(f.Computer) + " is on Windows build " + f.Build + hvParen(f.KB) + "; " + others(f) + " on " + buildWant + ". This doesn't block the join, but validation warns about it. "}
			if isMember(f) {
				finding.Text += "Install the same cumulative update on " + hvBuildCmpName(f.Computer) + " after draining it, then restart it."
			} else {
				finding.Text += "Install the same cumulative update on " + hvBuildCmpName(f.Computer) + " and restart it before the join."
				finding.Owner, finding.Fix = "updates:"+f.Computer, hvFixUpdates
			}
			out = append(out, finding)
		}
		// The time zone follows the existing members, else the plan's
		// setting, else most computers.
		zoneWant, zoneOdd := hvBuildOddOut(readable, members, hvBuildCompareZone)
		if len(members) == 0 && plan.Settings.TimeZone != "" {
			zoneWant, zoneOdd = plan.Settings.TimeZone, nil
			for _, f := range readable {
				if z := hvBuildCompareZone(f); z != "" && !strings.EqualFold(z, plan.Settings.TimeZone) {
					zoneOdd = append(zoneOdd, f)
				}
			}
		}
		for _, f := range zoneOdd {
			finding := hvBuildCompareFinding{Kind: "timezone", Node: f.Computer, Blocks: true, Value: zoneWant,
				Text: hvBuildCmpName(f.Computer) + " is set to " + hvBuildCompareZone(f) + "; " + others(f) + " on " + zoneWant + ". Validate warns about different time zones, so this waits for the fix. "}
			if settingsHosts[hvBuildShort(f.Computer)] && hvBuildTimeZonePattern.MatchString(zoneWant) {
				finding.Owner, finding.Fix = "hostsettings", hvFixTimeZone
				finding.Text += "Host settings sets it to " + zoneWant + "."
			} else {
				finding.Text += "Set it on " + hvBuildCmpName(f.Computer) + " with tzutil /s \"" + zoneWant + "\" (no restart needed)."
			}
			out = append(out, finding)
		}
	}
	warnings := []string{}
	for _, f := range out {
		warnings = append(warnings, f.Text)
	}
	return warnings, out
}

// hvBuildCompareNote is the note when nothing differs.
func hvBuildCompareNote(facts []hvBuildCompareFact, findings []hvBuildCompareFinding) string {
	readable := 0
	for _, f := range facts {
		if f.OK {
			readable++
		}
	}
	if readable >= 2 && len(findings) == 0 {
		return "Every node has the same BIOS, processors, update level and time zone."
	}
	return ""
}

// hvBuildCompareBlockers lists the findings that keep Validate waiting.
func hvBuildCompareBlockers(findings []hvBuildCompareFinding) []hvBuildCompareFinding {
	out := []hvBuildCompareFinding{}
	for _, f := range findings {
		if f.Blocks {
			out = append(out, f)
		}
	}
	return out
}

// hvBuildNewest finds the newest value (a BIOS or Windows build, compared
// number by number) and the computers on an older one: firmware and updates
// move forward, so the newest is what the others should reach.
func hvBuildNewest(facts []hvBuildCompareFact, value func(hvBuildCompareFact) string) (string, []hvBuildCompareFact) {
	newest := ""
	for _, f := range facts {
		if v := value(f); v != "" && (newest == "" || hvBuildVersionLess(newest, v)) {
			newest = v
		}
	}
	odd := []hvBuildCompareFact{}
	for _, f := range facts {
		if v := value(f); v != "" && v != newest {
			odd = append(odd, f)
		}
	}
	if len(odd) == 0 {
		return "", nil
	}
	return newest, odd
}

// hvBuildVersionLess compares the numbers in two version texts in order
// ("Dell Inc. 2.21.2" < "Dell Inc. 2.29.3", "26100.2894" < "26100.4061").
func hvBuildVersionLess(a, b string) bool {
	na, nb := hvBuildVersionNumbers(a), hvBuildVersionNumbers(b)
	for i := 0; i < len(na) && i < len(nb); i++ {
		if na[i] != nb[i] {
			return na[i] < nb[i]
		}
	}
	if len(na) != len(nb) {
		return len(na) < len(nb)
	}
	return a < b
}

func hvBuildVersionNumbers(text string) []int {
	out := []int{}
	n, in := 0, false
	for _, r := range text {
		if r >= '0' && r <= '9' {
			n, in = n*10+int(r-'0'), true
			continue
		}
		if in {
			out = append(out, n)
		}
		n, in = 0, false
	}
	if in {
		out = append(out, n)
	}
	return out
}

func hvBuildBIOSVersion(bios string) string {
	fields := strings.Fields(bios)
	if len(fields) == 0 {
		return bios
	}
	return fields[len(fields)-1]
}

func hvBoolWord(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func hvParen(text string) string {
	if text == "" {
		return ""
	}
	return " (" + text + ")"
}
