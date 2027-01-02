package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// replSvcProgress is a cutover's stop of the job's services as the agent
// does it (rule 303): each service with its state (waiting, stopping,
// stopped, failed), how many stopped and the one it stops now.
type replSvcProgress struct {
	Total     int              `json:"total"`
	Done      int              `json:"done"`
	Current   string           `json:"current,omitempty"`
	Failed    string           `json:"failed,omitempty"`
	Items     []replSvcStopRow `json:"items,omitempty"`
	StartedAt time.Time        `json:"startedAt,omitempty"`
	UpdatedAt time.Time        `json:"updatedAt,omitempty"`
}

type replSvcStopRow struct {
	Name    string `json:"name"`
	Display string `json:"display,omitempty"`
	State   string `json:"state"`
}

// replSvcProgressStart lists the services in the order they stop.
func replSvcProgressStart(names []string, display map[string]string, now time.Time) *replSvcProgress {
	p := &replSvcProgress{Total: len(names), StartedAt: now, UpdatedAt: now}
	for _, n := range names {
		p.Items = append(p.Items, replSvcStopRow{Name: n, Display: display[strings.ToLower(n)], State: "waiting"})
	}
	return p
}

// replSvcProgressAdd returns a copy with more services to stop.
func replSvcProgressAdd(p *replSvcProgress, names []string, display map[string]string, now time.Time) *replSvcProgress {
	more := replSvcProgressStart(names, display, now)
	if p == nil {
		return more
	}
	q := *p
	q.Items = append(append([]replSvcStopRow(nil), p.Items...), more.Items...)
	q.Total, q.UpdatedAt = len(q.Items), now
	return &q
}

// replSvcProgressStep returns a copy with name in state; the views copied
// under the agent's lock keep the old one.
func replSvcProgressStep(p *replSvcProgress, name, state string, now time.Time) *replSvcProgress {
	if p == nil {
		return nil
	}
	q := *p
	q.Items = append([]replSvcStopRow(nil), p.Items...)
	q.UpdatedAt = now
	q.Done, q.Current = 0, ""
	for i := range q.Items {
		if strings.EqualFold(q.Items[i].Name, name) {
			q.Items[i].State = state
		}
		switch q.Items[i].State {
		case "stopped", "skipped":
			q.Done++
		case "stopping":
			q.Current = vmNonEmpty(q.Items[i].Display, q.Items[i].Name)
		case "failed":
			q.Failed = vmNonEmpty(q.Items[i].Display, q.Items[i].Name)
		}
	}
	return &q
}

// noteSvcStop records a service's stop state on the job's status.
func (a *replAgent) noteSvcStop(job *replJob, name, state string) {
	a.mu.Lock()
	job.status.ServiceStop = replSvcProgressStep(job.status.ServiceStop, name, state, a.now().UTC())
	a.mu.Unlock()
}

// The picker reads only the paired source. Never include service accounts,
// arguments, binary paths or other configuration in the response.
type replServiceInfo struct {
	Name       string   `json:"name"`
	Display    string   `json:"display,omitempty"`
	About      string   `json:"about,omitempty"`
	StartType  string   `json:"startType,omitempty"`
	State      string   `json:"state"`
	Dependents []string `json:"dependents,omitempty"`
	Blocked    string   `json:"blocked,omitempty"`
	// Usual is the startup type a service the job stops had when last seen
	// running, set only when someone changed it since (rule 291).
	Usual   string   `json:"usual,omitempty"`
	Aliases []string `json:"-"`
}

type replServiceSource interface {
	CutoverServices() ([]replServiceInfo, error)
}

func replServiceBlock(name string) string {
	switch strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".service") {
	case "simmreplicationagent", "simmreceiver", "simm-replication-agent", "simm-receiver":
		return "Required by SIMM."
	case "rpcss", "rpceptmapper", "dcomlaunch", "samss", "lsm", "eventlog", "winmgmt",
		"profsvc", "gpsvc", "schedule", "lanmanworkstation", "lanmanserver", "winrm",
		"dhcp", "dnscache", "nsi", "netlogon", "ntds", "kdc", "dfsr", "ntfrs",
		"bfe", "mpssvc", "windefend", "sense", "cryptsvc", "plugplay", "power",
		"keyiso", "brokerinfrastructure", "systemeventsbroker", "coremessagingregistrar",
		"usermanager", "w32time", "nlasvc", "netprofm", "netman", "vds", "vmms",
		"vmcompute", "vmicheartbeat", "vmicshutdown", "vmicvss", "vmtools",
		"systemd", "dbus", "sshd", "ssh", "network", "networking", "networkmanager",
		"systemd-networkd", "systemd-resolved", "systemd-journald", "systemd-logind",
		"systemd-udevd", "polkit", "lvm2-monitor", "multipathd", "iscsid":
		return "Protected system or connectivity service."
	case "vss", "swprv", "sqlwriter", "volsnap", "msiscsi":
		return "Required for storage or shadow copies."
	}
	return ""
}

// replRoleStops are a domain controller's directory services. They stay
// out of every other service list (replServiceBlock), but a cutover may
// stop them before its final copy so the moved DC starts from the old
// DC's last state, never an older copy of it (rule 298).
var replRoleStops = map[string]bool{"ntds": true, "kdc": true, "dfsr": true, "ntfrs": true, "ismserv": true}

// replCutoverBlock is replServiceBlock for a cutover's stop list.
func replCutoverBlock(name string) string {
	if replRoleStops[strings.ToLower(strings.TrimSpace(name))] {
		return ""
	}
	return replServiceBlock(name)
}

func (c *replAgentClient) CutoverServices(ctx context.Context) ([]replServiceInfo, error) {
	rows, _, err := c.CutoverServicesFull(ctx)
	return rows, err
}

// CutoverServicesFull also says whether the agent starts the services
// someone stopped before a cutover on every recovery (rule 291).
func (c *replAgentClient) CutoverServicesFull(ctx context.Context) ([]replServiceInfo, bool, error) {
	var reply struct {
		Services        []replServiceInfo `json:"services"`
		RestoresStopped bool              `json:"restoresStopped"`
	}
	err := c.call(ctx, http.MethodGet, "services", nil, nil, &reply)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "not found") {
		return nil, false, errors.New("update the source agent to list services")
	}
	return reply.Services, reply.RestoresStopped, err
}

// replServicesFull reads an agent's services and whether it restores the
// ones someone stopped; false for agents and fakes without the method.
func replServicesFull(ctx context.Context, client interface{}) ([]replServiceInfo, bool, error) {
	if full, ok := client.(interface {
		CutoverServicesFull(context.Context) ([]replServiceInfo, bool, error)
	}); ok {
		return full.CutoverServicesFull(ctx)
	}
	if lister, ok := client.(interface {
		CutoverServices(context.Context) ([]replServiceInfo, error)
	}); ok {
		rows, err := lister.CutoverServices(ctx)
		return rows, false, err
	}
	return nil, false, errors.New("update the source agent to list services")
}

// Resolve the entire active dependency tree before issuing the first stop.
// Saved selections use internal service names. A stopped service is never
// added to the restart list, even when selected while previously running.
func replServicePlan(rows []replServiceInfo, names []string, linux bool) ([]string, error) {
	key := func(n string) string {
		if linux {
			return strings.TrimSuffix(n, ".service")
		}
		return strings.ToLower(n)
	}
	all := make(map[string]*replServiceInfo)
	for i := range rows {
		row := &rows[i]
		all[key(row.Name)] = row
		for _, alias := range row.Aliases {
			all[key(alias)] = row
		}
	}
	var list []string
	mark := map[string]int{}
	var visit func(string) error
	visit = func(name string) error {
		row := all[key(name)]
		if row == nil {
			return fmt.Errorf("service %q is missing on the source. Refresh the list", name)
		}
		if row.State == "Stopped" {
			return nil
		}
		if linux && (strings.HasPrefix(row.Name, "-") || strings.ContainsAny(row.Name, " *?[]$")) {
			return fmt.Errorf("unsupported service unit %s", row.Name)
		}
		if msg := replCutoverBlock(row.Name); msg != "" {
			return fmt.Errorf("%s: %s", row.Name, msg)
		}
		if row.Blocked != "" {
			return fmt.Errorf("%s: %s", row.Name, row.Blocked)
		}
		if row.State != "Running" {
			return fmt.Errorf("check the state of %s before cutover", row.Name)
		}
		switch mark[row.Name] {
		case 1:
			return fmt.Errorf("circular service dependency at %s", row.Name)
		case 2:
			return nil
		}
		mark[row.Name] = 1
		for _, child := range row.Dependents {
			if err := visit(child); err != nil {
				return fmt.Errorf("cannot stop %s: %w", row.Name, err)
			}
		}
		mark[row.Name] = 2
		list = append(list, row.Name)
		return nil
	}
	for _, name := range names {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func replServiceChoices(src replServiceSource) ([]replServiceInfo, error) {
	rows, err := src.CutoverServices()
	if err != nil {
		return nil, err
	}
	for i := range rows {
		row := &rows[i]
		if reason := replCutoverBlock(row.Name); reason != "" {
			row.Blocked = reason
		}
		if row.Blocked == "" && !replServiceNamePattern.MatchString(row.Name) {
			row.Blocked = "This name is not supported by the job editor."
		}
		sort.Strings(row.Dependents)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows, nil
}

// A non-nil recovery record also distinguishes an empty stop list from
// jobs created by older agents that only persisted the requested names.
type replServiceRecovery struct {
	Names          []string `json:"names"`
	RestartPending bool     `json:"restartPending,omitempty"`
	// Prestopped are services the job stops that someone had already
	// stopped when the cutover started (rule 291): every recovery starts
	// them again too, after the services the cutover stopped.
	Prestopped []string `json:"prestopped,omitempty"`
}

// Platforms without source inventory retain their existing rollback contract.
// On an inventory-capable source, only a recorded stop can authorize a restart.
func (a *replAgent) newServiceRecovery() *replServiceRecovery {
	if _, ok := a.platform.(replServiceSource); ok {
		return &replServiceRecovery{}
	}
	return nil
}

func (j *replJob) restoreNames() []string {
	if j.recovery != nil {
		// Services are started in reverse order, so the ones someone had
		// stopped go first in the list and start last.
		var out []string
		have := map[string]bool{}
		for _, n := range j.recovery.Names {
			have[strings.ToLower(n)] = true
		}
		for _, n := range j.recovery.Prestopped {
			if !have[strings.ToLower(n)] {
				have[strings.ToLower(n)] = true
				out = append(out, n)
			}
		}
		// A repeated last round can have stopped one a second time.
		seen := map[string]bool{}
		for _, n := range j.recovery.Names {
			if k := strings.ToLower(n); !seen[k] {
				seen[k] = true
				out = append(out, n)
			}
		}
		return out
	}
	return append([]string(nil), j.spec.StopServices...)
}

// Return true once the OS accepts the stop, even if waiting then fails.
type replTrackedServiceStopper interface {
	stopTrackedService(name string, record func() error, log func(string)) (bool, error)
}

func (a *replAgent) stopForCutover(ctx context.Context, job *replJob, names []string, log func(string)) error {
	source, ok := a.platform.(replServiceSource)
	if !ok {
		a.mu.Lock()
		job.status.ServiceStop = replSvcProgressStart(names, nil, a.now().UTC())
		a.mu.Unlock()
		for _, n := range names {
			a.noteSvcStop(job, n, "stopping")
		}
		err := a.platform.StopServices(names, log)
		state := "stopped"
		if err != nil {
			state = "failed"
		}
		for _, n := range names {
			a.noteSvcStop(job, n, state)
		}
		return err
	}
	rows, err := source.CutoverServices()
	if err != nil && len(names) > 0 {
		return err
	}
	listed := err == nil // the shares close without the list too
	a.mu.Lock()
	rehearsal := job.status.Rehearsing
	a.mu.Unlock()
	// A rehearsal leaves services someone stopped, and their startup
	// types, as they are (rule 291 covers real cutovers only).
	if !rehearsal && listed {
		if rows, err = a.cutSvcBeforeStop(job, source, rows, names, log); err != nil {
			return err
		}
	}
	linux := a.platform.Name() == "Linux"
	plan, err := replServicePlan(rows, names, linux)
	if err != nil {
		return err
	}
	display := map[string]string{}
	for _, r := range rows {
		display[strings.ToLower(r.Name)] = r.Display
	}
	_, canLock := a.platform.(replShareLocker)
	lockShares := canLock && !rehearsal && !job.spec.KeepSharesWritable
	a.mu.Lock()
	job.status.ServiceStop = replSvcProgressStart(plan, display, a.now().UTC())
	if lockShares {
		// Rule 338: the share lock shows in the cutover's step list as the
		// last part of stopping the services.
		job.status.ServiceStop.Items = append(job.status.ServiceStop.Items, replSvcStopRow{Name: replShareRow, Display: "Make file shares read-only for clients", State: "waiting"})
		job.status.ServiceStop.Total++
	}
	a.mu.Unlock()
	for _, name := range plan {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := a.stopRecorded(ctx, job, name, log); err != nil {
			a.noteSvcStop(job, name, "failed")
			return err
		}
	}
	if lockShares {
		a.noteSvcStop(job, replShareRow, "stopping")
		if err := a.lockSharesForCutover(job, log); err != nil {
			a.noteSvcStop(job, replShareRow, "failed")
			return err
		}
		a.noteSvcStop(job, replShareRow, "stopped")
	}
	return nil
}

// stopRecorded stops one service and keeps it for the recovery before the
// stop, so a cancel, a rollback or a restarted agent starts it again.
func (a *replAgent) stopRecorded(ctx context.Context, job *replJob, name string, log func(string)) error {
	a.noteSvcStop(job, name, "stopping")
	recorded := false
	record := func() error {
		a.mu.Lock()
		defer a.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		previous := job.recovery.Names
		job.recovery.Names = append(previous, name)
		if err := a.saveLocked(); err != nil {
			job.recovery.Names = previous
			return fmt.Errorf("could not save the service recovery list: %w", err)
		}
		recorded = true
		return nil
	}
	var accepted bool
	var err error
	if tracked, ok := a.platform.(replTrackedServiceStopper); ok {
		accepted, err = tracked.stopTrackedService(name, record, log)
	} else if err = record(); err == nil {
		err = a.platform.StopServices([]string{name}, log)
		accepted = err == nil
	}
	if recorded && !accepted {
		a.mu.Lock()
		job.recovery.Names = job.recovery.Names[:len(job.recovery.Names)-1]
		saveErr := a.saveLocked()
		a.mu.Unlock()
		if saveErr != nil {
			return fmt.Errorf("could not update the service recovery list for %s: %w", name, saveErr)
		}
	}
	if err != nil {
		return err
	}
	a.noteSvcStop(job, name, "stopped")
	return nil
}

// Recovery initiated by the operator or after an agent interruption also
// needs a visible warning if Windows or systemd refuses to start a service.
func (a *replAgent) recoverJobServices(job *replJob, names []string, log func(string)) {
	// On a server that has just started the shares can take minutes to
	// appear; its services don't wait for them.
	late := a.justStarted()
	if !late {
		a.unlockShares(job, log)
	}
	var err error
	if len(names) > 0 {
		err = a.platform.StartServices(names, log)
	}
	if late {
		a.unlockShares(job, log)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	job.recovering = false
	if job.recovery != nil {
		job.recovery.RestartPending = false
	}
	if err != nil {
		msg := "Service recovery is incomplete. Check the source: " + err.Error()
		a.logLocked(job, "%s", msg)
		job.status.State, job.status.Message = replStatePaused, msg
		a.alertLocked(job, "error", "service-recovery", msg)
	}
	a.saveLocked()
}

// Parse systemd properties separately so platform-independent tests exercise the same selection rules.
func replSystemdServices(text string) []replServiceInfo {
	var rows []replServiceInfo
	active := map[string]bool{}
	for _, block := range strings.Split(text, "\n\n") {
		props := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				props[k] = v
			}
		}
		if !strings.HasSuffix(props["Id"], ".service") {
			continue
		}
		row := replServiceInfo{Name: props["Id"], Display: props["Description"], Aliases: strings.Fields(props["Names"]), State: "Stopped", StartType: replSystemdStartType(props["UnitFileState"])}
		switch props["ActiveState"] {
		case "active":
			row.State = "Running"
		case "inactive", "failed":
		default:
			row.State = "Pending"
			row.Blocked = "Wait for a stable service state."
		}
		if props["CanStop"] == "no" || props["RefuseManualStop"] == "yes" {
			row.Blocked = "This unit cannot be stopped manually."
		}
		if row.State != "Stopped" {
			active[row.Name] = true
			for _, alias := range row.Aliases {
				active[alias] = true
			}
		}
		for _, p := range []string{"RequiredBy", "BoundBy", "ConsistsOf", "PropagatesStopTo"} {
			row.Dependents = append(row.Dependents, strings.Fields(props[p])...)
		}
		rows = append(rows, row)
	}
	for i, row := range rows {
		var deps []string
		for _, dep := range row.Dependents {
			if active[dep] {
				deps = append(deps, dep)
			}
		}
		rows[i].Dependents = deps
	}
	return rows
}

// replSystemdStartType names how a unit starts in the same words the Windows
// picker uses. Units without a unit file state (transient, generated) stay
// blank rather than guessed.
func replSystemdStartType(state string) string {
	switch strings.TrimSpace(state) {
	case "enabled", "enabled-runtime":
		return "Automatic"
	case "disabled", "static", "indirect", "alias", "generated":
		return "Manual"
	case "masked", "masked-runtime":
		return "Disabled"
	}
	return ""
}

// replServiceAbout keeps the picker's description to one short line. The
// description is the service's own text, never its account or binary path.
func replServiceAbout(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 240 {
		text = strings.TrimSpace(string(r[:239])) + "…"
	}
	return text
}
