package main

// Rebuild checklist (rule 188): the steps to convert the next ESXi host of a
// rolling plan say what is already done, from live read-only reads made when
// the panel opens or on Read again, instead of asking the operator to tick
// them. Each item is done, to do or not known; an item the operator marked
// as done outside the application keeps the mark (who, when, a note) even
// when a later read disagrees, and the disagreement is shown beside it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Checklist items, in the order the panel shows them.
const (
	hvRebuildMove        = "move"
	hvRebuildLayout      = "layout"
	hvRebuildCheckpoints = "checkpoints"
	hvRebuildVCenter     = "vcenter"
	hvRebuildWindows     = "windows"
	hvRebuildDomain      = "domain"
	hvRebuildRead        = "read"
)

var hvRebuildItems = []string{hvRebuildMove, hvRebuildLayout, hvRebuildCheckpoints, hvRebuildVCenter, hvRebuildWindows, hvRebuildDomain, hvRebuildRead}

// Item states.
const (
	hvRebuildDone    = "done"
	hvRebuildTodo    = "todo"
	hvRebuildUnknown = "unknown"
	hvRebuildMarked  = "marked" // marked done by hand; the read disagrees
)

// hvRebuildVM is one VM that ran on the ESXi host.
type hvRebuildVM struct {
	Name  string `json:"name"`
	Moved bool   `json:"moved"`
	Why   string `json:"why,omitempty"`
}

// hvRebuildFacts is what the live reads found for one node.
type hvRebuildFacts struct {
	ESXi    string `json:"esxi"`
	Name    string `json:"name"`
	Address string `json:"address"`
	// Domain is the domain the plan's nodes join ("" when not known).
	Domain string `json:"domain,omitempty"`
	// Windows is what the address answered as Windows (WS-Management
	// identify), "" when it did not answer.
	Windows    string `json:"windows,omitempty"`
	WindowsErr string `json:"windowsErr,omitempty"`
	// VCenter is the vSphere server the host came from; VCenterUp says
	// whether it answers on 443, VCenterChecked that it was tried.
	VCenter        string    `json:"vcenter,omitempty"`
	VCenterChecked bool      `json:"vcenterChecked,omitempty"`
	VCenterUp      bool      `json:"vcenterUp,omitempty"`
	VCenterLists   bool      `json:"vcenterLists,omitempty"`
	VCenterReadAt  time.Time `json:"vcenterReadAt,omitempty"`
	// VMs ran on the host (from the newest read of it); VMsKnown says a
	// read named them.
	VMs      []hvRebuildVM `json:"vms,omitempty"`
	VMsKnown bool          `json:"vmsKnown,omitempty"`
	// LayoutAt is when the host's network layout was saved in the plan.
	LayoutAt time.Time `json:"layoutAt,omitempty"`
	// Checkpoints left on migrated VMs, from the live scan of every node.
	CheckpointsRead bool     `json:"checkpointsRead,omitempty"`
	CheckpointsLeft []string `json:"checkpointsLeft,omitempty"`
	CheckpointsErr  string   `json:"checkpointsErr,omitempty"`
	// Read is what Read nodes found on the node, nil before.
	Read *hvRebuildReadFacts `json:"read,omitempty"`
}

// hvRebuildReadFacts is the part of a Read nodes answer the checklist uses.
type hvRebuildReadFacts struct {
	Computer     string    `json:"computer"`
	Domain       string    `json:"domain"`
	PartOfDomain bool      `json:"partOfDomain"`
	At           time.Time `json:"at"`
}

// hvRebuildMark is an item the operator marked done outside the app.
type hvRebuildMark struct {
	By   string    `json:"by"`
	At   time.Time `json:"at"`
	Note string    `json:"note,omitempty"`
}

// hvRebuildItem is one line of the checklist.
type hvRebuildItem struct {
	ID       string         `json:"id"`
	State    string         `json:"state"`
	Evidence string         `json:"evidence"`
	Mark     *hvRebuildMark `json:"mark,omitempty"`
	// Conflict is what the latest read found against a mark.
	Conflict string `json:"conflict,omitempty"`
}

// hvRebuildStatus is the checklist of one node.
type hvRebuildStatus struct {
	ESXi  string          `json:"esxi"`
	Name  string          `json:"name"`
	At    time.Time       `json:"at"`
	Items []hvRebuildItem `json:"items"`
	// Windows says the host's address answers as Windows: the node is
	// rebuilt, so the page takes it out of Still ESXi by itself.
	Windows bool           `json:"windows"`
	Facts   hvRebuildFacts `json:"facts"`
}

// hvRebuildJudge turns the facts and marks into the checklist.
func hvRebuildJudge(f hvRebuildFacts, marks map[string]hvRebuildMark, now time.Time) hvRebuildStatus {
	st := hvRebuildStatus{ESXi: f.ESXi, Name: f.Name, At: now.UTC(), Windows: f.Windows != "", Facts: f}
	win := f.Windows != ""
	addr := hvRebuildOr(f.Address, "its address")
	for _, id := range hvRebuildItems {
		state, evidence := hvRebuildUnknown, ""
		switch id {
		case hvRebuildMove:
			left := []string{}
			for _, vm := range f.VMs {
				if !vm.Moved {
					left = append(left, vm.Name)
				}
			}
			switch {
			case f.VMsKnown && len(left) == 0 && len(f.VMs) > 0:
				state, evidence = hvRebuildDone, fmt.Sprintf("All %d VMs that ran on it are on Hyper-V or off and labelled MIGRATED.", len(f.VMs))
			case f.VMsKnown && len(f.VMs) == 0:
				state, evidence = hvRebuildDone, "No VMs ran on it in the last read."
			case f.VMsKnown:
				state, evidence = hvRebuildTodo, "Still to move: "+hvRebuildList(left)+"."
			case win:
				state, evidence = hvRebuildDone, addr+" answers as Windows, so nothing runs on ESXi there any more."
			default:
				evidence = "No read of its VMs is kept."
			}
		case hvRebuildLayout:
			if !f.LayoutAt.IsZero() {
				state, evidence = hvRebuildDone, "Saved in this plan "+uiWhen(f.LayoutAt)+"."
			} else {
				state, evidence = hvRebuildTodo, "Not saved in this plan yet."
			}
		case hvRebuildCheckpoints:
			switch {
			case f.CheckpointsRead && len(f.CheckpointsLeft) == 0:
				state, evidence = hvRebuildDone, "The read of every Hyper-V node found no checkpoint of this application left."
			case f.CheckpointsRead:
				state, evidence = hvRebuildTodo, "Still kept on: "+hvRebuildList(f.CheckpointsLeft)+"."
			case f.CheckpointsErr != "":
				evidence = "The Hyper-V nodes could not all be read: " + f.CheckpointsErr
			default:
				evidence = "Not read yet."
			}
		case hvRebuildVCenter:
			server := hvRebuildOr(f.VCenter, "vCenter")
			switch {
			case win:
				state, evidence = hvRebuildDone, addr+" answers as Windows ("+f.Windows+"), so it is no longer an ESXi host in "+server+"."
			case f.VCenterChecked && !f.VCenterUp:
				state, evidence = hvRebuildDone, server+" does not answer: it is retired, so the host is no longer in it."
			case f.VCenterChecked && !f.VCenterLists && !f.VCenterReadAt.IsZero():
				state, evidence = hvRebuildDone, server+" no longer listed it when last read "+uiWhen(f.VCenterReadAt)+"."
			case f.VCenterLists:
				state, evidence = hvRebuildTodo, server+" still listed it when last read "+uiWhen(f.VCenterReadAt)+"."
			default:
				evidence = server + " was not read."
			}
		case hvRebuildWindows:
			if win {
				state, evidence = hvRebuildDone, addr+" answers as Windows: "+f.Windows+"."
			} else {
				state, evidence = hvRebuildTodo, addr+" does not answer as Windows yet"+hvRebuildWhy(f.WindowsErr)+"."
			}
		case hvRebuildDomain:
			switch {
			case f.Read == nil && !win:
				state, evidence = hvRebuildTodo, "Waits for Windows."
			case f.Read == nil:
				evidence = "Read nodes has not read it yet, so its name and domain are not known."
			case !f.Read.PartOfDomain:
				state, evidence = hvRebuildTodo, "It is in a workgroup as "+f.Read.Computer+"."
			case f.Domain != "" && !hvRebuildSameDomain(f.Read.Domain, f.Domain):
				state, evidence = hvRebuildTodo, "It is in "+f.Read.Domain+", not "+f.Domain+"."
			case f.Name != "" && !hvRebuildSameName(f.Read.Computer, f.Name):
				state, evidence = hvRebuildTodo, "It is named "+f.Read.Computer+", not "+f.Name+"."
			default:
				state, evidence = hvRebuildDone, "Joined to "+f.Read.Domain+" as "+f.Read.Computer+"."
			}
		case hvRebuildRead:
			if f.Read != nil {
				state, evidence = hvRebuildDone, "Read "+uiWhen(f.Read.At)+"."
			} else {
				state, evidence = hvRebuildTodo, "Not read yet."
			}
		}
		item := hvRebuildItem{ID: id, State: state, Evidence: evidence}
		if m, ok := marks[id]; ok {
			mark := m
			item.Mark = &mark
			if state != hvRebuildDone {
				// A mark is kept; a read that disagrees is shown, never
				// used to untick it.
				if state == hvRebuildTodo {
					item.Conflict = evidence
				}
				item.State = hvRebuildMarked
				item.Evidence = "Marked done outside the app by " + hvRebuildOr(m.By, "someone") + " " + uiWhen(m.At) + hvRebuildNote(m.Note) + "."
			}
		}
		st.Items = append(st.Items, item)
	}
	return st
}

func hvRebuildList(names []string) string {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	if len(sorted) > 6 {
		return strings.Join(sorted[:6], ", ") + fmt.Sprintf(" and %d more", len(sorted)-6)
	}
	return strings.Join(sorted, ", ")
}

func hvRebuildWhy(err string) string {
	if err = strings.TrimSpace(err); err == "" {
		return ""
	}
	return " (" + err + ")"
}

func hvRebuildNote(note string) string {
	if note = strings.TrimSpace(note); note == "" {
		return ""
	}
	return ": " + note
}

// hvRebuildSameDomain compares a domain by its DNS or NetBIOS name.
func hvRebuildSameDomain(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	first := func(s string) string { return strings.SplitN(s, ".", 2)[0] }
	return first(a) == first(b) && (!strings.Contains(a, ".") || !strings.Contains(b, "."))
}

// hvRebuildSameName compares computer names by their short name.
func hvRebuildSameName(a, b string) bool {
	short := func(s string) string { return strings.ToLower(strings.SplitN(strings.TrimSpace(s), ".", 2)[0]) }
	return short(a) != "" && short(a) == short(b)
}

// hvRebuildMoved works out which VMs of the host are moved: cut over by a
// migration plan, or named as moved (MIGRATED - DO NOT POWER ON) while off.
func hvRebuildMoved(names []string, powered map[string]bool, cutOver map[string]bool) []hvRebuildVM {
	out := []hvRebuildVM{}
	for _, name := range names {
		key := strings.ToLower(strings.TrimSpace(name))
		vm := hvRebuildVM{Name: name}
		switch {
		case cutOver[key] || cutOver[strings.ToLower(vmMigratedOriginal(name))]:
			vm.Moved, vm.Why = true, "cut over to Hyper-V"
		case vmAlreadyMovedPattern.MatchString(key) && !powered[key]:
			vm.Moved, vm.Why = true, "off and labelled as moved"
		}
		out = append(out, vm)
	}
	return out
}

// vmMigratedOriginal is a VM's name before the MIGRATED prefix (rule 62).
func vmMigratedOriginal(name string) string {
	for _, prefix := range []string{vmMigratedPrefix, proxmoxMigratedPrefix} {
		if len(name) > len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			return name[len(prefix):]
		}
	}
	return name
}

// hvRebuildMarks keeps the marks in HyperV-Build\rebuild-marks.json, keyed
// by plan, ESXi host and item. It holds names and notes only.
type hvRebuildMarks struct {
	mu   sync.Mutex
	path string
}

func hvRebuildMarkKey(plan, esxi string) string {
	return strings.ToLower(strings.TrimSpace(plan)) + "|" + strings.ToLower(strings.TrimSpace(esxi))
}

func (m *hvRebuildMarks) loadLocked() map[string]map[string]hvRebuildMark {
	all := map[string]map[string]hvRebuildMark{}
	data, err := os.ReadFile(m.path)
	if err == nil {
		_ = json.Unmarshal(data, &all)
	}
	return all
}

// For returns the marks of one node.
func (m *hvRebuildMarks) For(plan, esxi string) map[string]hvRebuildMark {
	m.mu.Lock()
	defer m.mu.Unlock()
	marks := m.loadLocked()[hvRebuildMarkKey(plan, esxi)]
	if marks == nil {
		marks = map[string]hvRebuildMark{}
	}
	return marks
}

// Set marks an item done, or with mark nil takes the mark away.
func (m *hvRebuildMarks) Set(plan, esxi, item string, mark *hvRebuildMark) error {
	known := false
	for _, id := range hvRebuildItems {
		known = known || id == item
	}
	if !known {
		return errors.New("that is not a step of the checklist")
	}
	if mark != nil && len(mark.Note) > 300 {
		return errors.New("keep the note to 300 characters")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	all := m.loadLocked()
	key := hvRebuildMarkKey(plan, esxi)
	if all[key] == nil {
		all[key] = map[string]hvRebuildMark{}
	}
	if mark == nil {
		delete(all[key], item)
	} else {
		all[key][item] = *mark
	}
	if len(all[key]) == 0 {
		delete(all, key)
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

// wsmanIdentifyBody is the anonymous WS-Management Identify request: it
// needs no account, so it sends no password, NTLM or Kerberos.
const wsmanIdentifyBody = `<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:wsmid="http://schemas.dmtf.org/wbem/wsman/identity/1/wsmanidentity.xsd"><s:Header/><s:Body><wsmid:Identify/></s:Body></s:Envelope>`

// wsmanIdentifyPort is WinRM's HTTP port; tests point it at a fake.
var wsmanIdentifyPort = "5985"

var (
	wsmanVendorPattern  = regexp.MustCompile(`(?s)<[^>]*ProductVendor>([^<]*)<`)
	wsmanVersionPattern = regexp.MustCompile(`(?s)<[^>]*ProductVersion>([^<]*)<`)
	wsmanOSPattern      = regexp.MustCompile(`OS:\s*([0-9.]+)`)
)

// wsmanIdentify asks address on WinRM's HTTP port whether it is Windows.
// It answers the Windows version, or an error when it is not Windows or
// does not answer.
func wsmanIdentify(ctx context.Context, client *http.Client, address string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", errors.New("no address")
	}
	url := "http://" + net.JoinHostPort(address, wsmanIdentifyPort) + "/wsman"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBufferString(wsmanIdentifyBody))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/soap+xml;charset=UTF-8")
	request.Header.Set("WSMANIDENTIFY", "unauthenticated")
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	response, err := client.Do(request)
	if err != nil {
		return "", errors.New("WinRM does not answer")
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	vendor := wsmanVendorPattern.FindSubmatch(data)
	if response.StatusCode != http.StatusOK || vendor == nil {
		return "", fmt.Errorf("WinRM answered %d without identifying itself", response.StatusCode)
	}
	if !strings.Contains(strings.ToLower(string(vendor[1])), "microsoft") {
		return "", errors.New("it answers WS-Management but is not Windows")
	}
	version := ""
	if m := wsmanVersionPattern.FindSubmatch(data); m != nil {
		if os := wsmanOSPattern.FindSubmatch(m[1]); os != nil {
			version = string(os[1])
		}
	}
	return hvRebuildWindowsName(version), nil
}

// hvRebuildWindowsName names a Windows build.
func hvRebuildWindowsName(version string) string {
	if version == "" {
		return "Windows"
	}
	parts := strings.Split(version, ".")
	build := ""
	if len(parts) >= 3 {
		build = parts[2]
	}
	names := map[string]string{"9200": "Windows Server 2012", "9600": "Windows Server 2012 R2", "14393": "Windows Server 2016", "17763": "Windows Server 2019", "20348": "Windows Server 2022", "26100": "Windows Server 2025"}
	if name, ok := names[build]; ok {
		return name + " (" + version + ")"
	}
	return "Windows " + version
}

func hvRebuildOr(text, fallback string) string {
	if strings.TrimSpace(text) == "" {
		return fallback
	}
	return text
}

// hvRebuildInput is what the plan, Discovery and the other tools already
// know about one node; hvRebuildReads makes the live reads.
type hvRebuildInput struct {
	Plan      hvBuildPlan
	Node      hvBuildNode
	Inventory *vmInventory
	Archive   []hostArchiveRecord
	// CutOver holds lower-case names of VMs a migration plan cut over (and
	// did not roll back).
	CutOver map[string]bool
	Read    *hvRebuildReadFacts
	// Domain is the domain the node should join when the plan does not
	// name one: the existing cluster's, else this computer's.
	Domain string
}

type hvRebuildReads struct {
	// Identify asks the address whether it is Windows (no account).
	Identify func(ctx context.Context, address string) (string, error)
	// Answers says whether the vSphere server answers on 443.
	Answers func(ctx context.Context, server string) bool
	// Checkpoints lists the migrated VMs that still keep a checkpoint of
	// this application, from a live read of every node.
	Checkpoints func(ctx context.Context) ([]string, error)
}

// hvRebuildAddress is the address the node is reached on: the plan's, else
// the one its saved ESXi layout had.
func hvRebuildAddress(plan hvBuildPlan, node hvBuildNode) string {
	strip := func(s string) string { return strings.TrimSpace(strings.SplitN(s, "/", 2)[0]) }
	if a := strip(node.ManagementIP); a != "" {
		return a
	}
	for _, l := range plan.Layouts {
		if strings.EqualFold(l.Host, node.ESXi) && strip(l.ManagementIP) != "" {
			return strip(l.ManagementIP)
		}
	}
	return ""
}

// hvRebuildGather makes the three live reads at once and returns the facts.
func hvRebuildGather(ctx context.Context, in hvRebuildInput, reads hvRebuildReads) hvRebuildFacts {
	f := hvRebuildFacts{ESXi: in.Node.ESXi, Name: in.Node.Name, Address: hvRebuildAddress(in.Plan, in.Node), Domain: in.Domain, Read: in.Read}
	for _, fb := range in.Plan.FirstBoot {
		if fb.JoinDomain && strings.TrimSpace(fb.Domain) != "" && (strings.EqualFold(fb.Node, in.Node.Name) || strings.EqualFold(fb.Node, in.Node.ESXi)) {
			f.Domain = strings.TrimSpace(fb.Domain)
		}
	}
	for _, l := range in.Plan.Layouts {
		if strings.EqualFold(l.Host, in.Node.ESXi) {
			f.LayoutAt = l.SavedAt
			if f.LayoutAt.IsZero() {
				f.LayoutAt = in.Plan.UpdatedAt
			}
			if f.VCenter == "" {
				f.VCenter = l.Server
			}
		}
	}
	if in.Plan.Source != "" {
		f.VCenter = in.Plan.Source
	}
	// The host's VMs: from the newest read of it.
	names, powered := []string{}, map[string]bool{}
	if inv := in.Inventory; inv != nil && in.Node.ESXi != "" {
		f.VCenterReadAt = inv.CollectedAt
		for _, h := range inv.Hosts {
			if strings.EqualFold(h.Name, in.Node.ESXi) {
				f.VCenterLists = true
			}
		}
		if f.VCenterLists {
			f.VMsKnown = true
			for _, vm := range inv.VMs {
				if strings.EqualFold(vm.Host, in.Node.ESXi) {
					names = append(names, vm.Name)
					powered[strings.ToLower(vm.Name)] = strings.EqualFold(vm.PowerState, "poweredOn")
				}
			}
		}
	}
	if !f.VMsKnown {
		var newest *hostArchiveRecord
		for i := range in.Archive {
			r := &in.Archive[i]
			if r.Kind == hostArchiveHost && strings.EqualFold(r.Name, in.Node.ESXi) && (newest == nil || r.LastSeen.After(newest.LastSeen)) {
				newest = r
			}
		}
		if newest != nil {
			// A host no longer in vCenter keeps its VM names, not their
			// power state: names labelled MIGRATED count as off.
			f.VMsKnown = true
			names = append(names, newest.VMNames...)
		}
	}
	f.VMs = hvRebuildMoved(names, powered, in.CutOver)
	var wg sync.WaitGroup
	if f.Address != "" && reads.Identify != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			win, err := reads.Identify(c, f.Address)
			if err != nil {
				f.WindowsErr = err.Error()
			}
			f.Windows = win
		}()
	}
	if f.VCenter != "" && reads.Answers != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			f.VCenterUp = reads.Answers(c, f.VCenter)
			f.VCenterChecked = true
		}()
	}
	if reads.Checkpoints != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			left, err := reads.Checkpoints(ctx)
			if err != nil {
				f.CheckpointsErr = err.Error()
				return
			}
			f.CheckpointsRead, f.CheckpointsLeft = true, left
		}()
	}
	wg.Wait()
	return f
}

// hvRebuildCheckpointsLeft lists the VMs whose checkpoint of this
// application the live scan still found.
func hvRebuildCheckpointsLeft(view *tcScanView) ([]string, error) {
	if view == nil {
		return nil, errors.New("the Hyper-V nodes were not read")
	}
	seen, left := map[string]bool{}, []string{}
	for _, f := range view.Findings {
		if f.Owned && f.CheckpointID != "" && !seen[strings.ToLower(f.VMID)] {
			seen[strings.ToLower(f.VMID)] = true
			left = append(left, f.VM)
		}
	}
	if len(left) > 0 {
		// A checkpoint found is enough to say the step is not done.
		return left, nil
	}
	if len(view.Errors) > 0 {
		// A host that did not answer may still hold a checkpoint, so an
		// incomplete scan never counts as none left.
		computers := make([]string, 0, len(view.Errors))
		for computer := range view.Errors {
			computers = append(computers, computer)
		}
		sort.Strings(computers)
		parts := make([]string, 0, len(computers))
		for _, computer := range computers {
			parts = append(parts, computer+": "+view.Errors[computer])
		}
		return nil, fmt.Errorf("not every Hyper-V host answered (%s)", strings.Join(parts, "; "))
	}
	return left, nil
}

// hvRebuildCutOverFrom lists the lower-case names of VMs that migration
// plans of the given source server cut over and did not roll back. A plan
// of another vCenter or host never counts, because names repeat across
// customers. An empty source keeps every plan.
func hvRebuildCutOverFrom(views []mbPlanView, source string) map[string]bool {
	out := map[string]bool{}
	source = strings.TrimSpace(source)
	for _, p := range views {
		if source != "" && !strings.EqualFold(strings.TrimSpace(p.Server), source) {
			continue
		}
		for _, vm := range p.VMs {
			if !vm.CutOver.IsZero() && vm.RolledBack == nil {
				out[strings.ToLower(vm.Name)] = true
			}
		}
	}
	return out
}

// hvRebuildDial says whether a vSphere server answers on 443.
func hvRebuildDial(ctx context.Context, server string) bool {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(strings.TrimSpace(server), "443"))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
