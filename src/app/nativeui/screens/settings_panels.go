package screens

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The other categories of Help > Settings, each the page's panel of the
// same name with the same requests and messages.

// PgSettings is prodguard.go's pgSettings.
type PgSettings struct {
	Schema                  int         `json:"schema"`
	ReservePercent          int         `json:"reservePercent"`
	ReserveGB               int         `json:"reserveGB"`
	StopPercent             int         `json:"stopPercent"`
	StopGB                  int         `json:"stopGB"`
	GrowthPercent           int         `json:"growthPercent"`
	GrowthMinGB             int         `json:"growthMinGB"`
	MaxCopies               int         `json:"maxCopies"`
	MaxPerDatastore         int         `json:"maxPerDatastore"`
	MaxPerSourceHost        int         `json:"maxPerSourceHost"`
	MaxPerTarget            int         `json:"maxPerTarget"`
	MaxRunningPerSourceHost int         `json:"maxRunningPerSourceHost"`
	MaxRunningPerDatastore  int         `json:"maxRunningPerDatastore"`
	Bandwidth               PgBandwidth `json:"bandwidth"`
}

// PgBandwidth is vmThrottleSchedule.
type PgBandwidth struct {
	BusinessMbps  int `json:"businessMbps"`
	LimitMbps     int `json:"limitMbps"`
	BusinessStart int `json:"businessStart"`
	BusinessEnd   int `json:"businessEnd"`
}

// PgView is the state's production (pgView).
type PgView struct {
	Settings PgSettings `json:"settings"`
	Defaults PgSettings `json:"defaults"`
	Holds    []struct {
		Owner  string `json:"owner"`
		Reason string `json:"reason"`
		Kind   string `json:"kind"`
	} `json:"holds"`
	Active []struct {
		Owner  string `json:"owner"`
		Growth int64  `json:"growth"`
	} `json:"active"`
}

func (v *PgView) settings() *PgSettings {
	if v == nil {
		return nil
	}
	return &v.Settings
}

// PtPolicy is the state's recoveryPoints (vmPointPolicy).
type PtPolicy struct {
	Keep                int  `json:"keep"`
	MaxHours            int  `json:"maxHours"`
	MinFreePercent      int  `json:"minFreePercent"`
	MinFreeGB           int  `json:"minFreeGB"`
	MaxPercent          int  `json:"maxPercent"`
	NoCheckpoint        bool `json:"noCheckpoint"`
	CheckpointHours     int  `json:"checkpointHours"`
	CheckpointWarnHours int  `json:"checkpointWarnHours"`
}

// ptDefaults is the page's ptDefaults.
var ptDefaults = PtPolicy{Keep: 8, MaxHours: 48, MinFreePercent: 15, MinFreeGB: 20, MaxPercent: 100, CheckpointHours: 72, CheckpointWarnHours: 24}

var setWhole = regexp.MustCompile(`^\d+$`)

// setNum is pgNum: a whole number, or -1.
func setNum(f *ui.TextField) int {
	v := strings.TrimSpace(f.Value)
	if !setWhole.MatchString(v) {
		return -1
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return -1
	}
	return n
}

func setNumField(onChange func(string)) *ui.TextField { return setInput("", onChange) }

// --- Copy Protection & Bandwidth (#pgSettings) ---

type pgPanel struct {
	s      *Settings
	box    *ui.Box
	in     map[string]*ui.TextField
	sel    map[string]*ui.Select
	save   *ui.Button
	status *setStatus
	holds  *ui.Box
	dirty  bool
}

func newPgPanel(s *Settings) *pgPanel {
	p := &pgPanel{s: s, in: map[string]*ui.TextField{}, sel: map[string]*ui.Select{}}
	touch := func(string) { p.dirty = true }
	num := func(key, label string) ui.Widget {
		f := setNumField(touch)
		p.in[key] = f
		return setField(label, f)
	}
	pick := func(key, label string, opts []ui.Option) ui.Widget {
		sl := setSelect(opts, "", touch)
		p.sel[key] = sl
		return setField(label, sl)
	}
	var copies, caps []ui.Option
	for n := 1; n <= 8; n++ {
		copies = append(copies, ui.Option{Value: strconv.Itoa(n), Text: strconv.Itoa(n)})
	}
	for n := 0; n <= 8; n++ {
		t := strconv.Itoa(n)
		if n == 0 {
			t = "No cap"
		}
		caps = append(caps, ui.Option{Value: strconv.Itoa(n), Text: t})
	}
	hour := func(key, label string) ui.Widget {
		w := pick(key, label, hourSelect(24, 0).Options)
		p.sel[key].TextOf = hourName
		return w
	}
	grid1 := setGrid(3,
		num("reservePercent", "Keep free on each datastore or volume (% of its size)"),
		num("reserveGB", "and at least (GB free)"),
		num("growthPercent", "Expect a snapshot to grow by (% of the VM's disks there)"),
		num("growthMinGB", "and at least (GB)"),
		num("stopPercent", "Stop a running copy below (% free)"),
		num("stopGB", "or below (GB free)"),
		pick("maxCopies", "Copies at once on this computer", copies),
		pick("maxPerDatastore", "At once per source datastore (0: no cap)", caps),
		pick("maxPerSourceHost", "At once per source host", caps),
		pick("maxPerTarget", "At once per destination host", caps),
		pick("maxRunningPerSourceHost", "Running VMs read at once per source host", caps),
		pick("maxRunningPerDatastore", "Running VMs read at once per source datastore", caps),
	)
	grid2 := setGrid(3,
		num("businessMbps", "Limit during business hours (Mbps, 0 for none)"),
		num("limitMbps", "Limit at other times (Mbps, 0 for none)"),
		hour("businessStart", "Business hours start (Monday to Friday)"),
		hour("businessEnd", "Business hours end"),
	)
	p.save = setButton("Save", true, func() { p.doSave() })
	defaults := setButton("Use the recommended values", false, func() {
		st := s.state
		if st != nil && st.Production != nil {
			p.fill(&st.Production.Defaults)
			p.dirty = true
			p.status.Say("The recommended values are filled in. Press Save to use them.", false)
		}
	})
	p.status = newSetStatus()
	p.holds = ui.VBox(4)
	p.box = ui.VBox(6,
		setBelow(setHelp("While a running VM is copied, everything it writes lands in a snapshot (VMware) or checkpoint (Hyper-V) on its own datastore or volume, next to your production VMs, and copies at once add up. Before each snapshot this computer checks the space it would leave; a copy waits instead of starting when it would leave less than you keep here, and a running copy is stopped (its snapshot removed) at the stop level. Waiting is never a failure: it tries again by itself.")),
		grid1,
		setBelow(setHelp("Bandwidth for everything this computer copies without an agent (Move VMs, migration plans, Hyper-V moves), on top of each plan's and wave's own limit, whichever is lower. It also limits file share copies and is the starting limit of new replication jobs, which keep their own.")),
		grid2,
		setBelow(setActions(p.save, defaults)),
		setBelow(p.status),
		p.holds,
	)
	return p
}

func (p *pgPanel) fill(v *PgSettings) {
	if v == nil {
		return
	}
	for k, n := range map[string]int{"reservePercent": v.ReservePercent, "reserveGB": v.ReserveGB, "stopPercent": v.StopPercent, "stopGB": v.StopGB, "growthPercent": v.GrowthPercent, "growthMinGB": v.GrowthMinGB, "businessMbps": v.Bandwidth.BusinessMbps, "limitMbps": v.Bandwidth.LimitMbps} {
		p.in[k].SetValue(strconv.Itoa(n))
	}
	for k, n := range map[string]int{"maxCopies": v.MaxCopies, "maxPerDatastore": v.MaxPerDatastore, "maxPerSourceHost": v.MaxPerSourceHost, "maxPerTarget": v.MaxPerTarget, "maxRunningPerSourceHost": v.MaxRunningPerSourceHost, "maxRunningPerDatastore": v.MaxRunningPerDatastore, "businessStart": v.Bandwidth.BusinessStart, "businessEnd": v.Bandwidth.BusinessEnd} {
		p.sel[k].Value = strconv.Itoa(n)
	}
}

func (p *pgPanel) selNum(k string) int { n, _ := strconv.Atoi(p.sel[k].Value); return n }

// doSave is pgSave(pgFromForm()).
func (p *pgPanel) doSave() {
	v := PgSettings{Schema: 1, ReservePercent: setNum(p.in["reservePercent"]), ReserveGB: setNum(p.in["reserveGB"]), StopPercent: setNum(p.in["stopPercent"]), StopGB: setNum(p.in["stopGB"]), GrowthPercent: setNum(p.in["growthPercent"]), GrowthMinGB: setNum(p.in["growthMinGB"]),
		MaxCopies: p.selNum("maxCopies"), MaxPerDatastore: p.selNum("maxPerDatastore"), MaxPerSourceHost: p.selNum("maxPerSourceHost"), MaxPerTarget: p.selNum("maxPerTarget"), MaxRunningPerSourceHost: p.selNum("maxRunningPerSourceHost"), MaxRunningPerDatastore: p.selNum("maxRunningPerDatastore"),
		Bandwidth: PgBandwidth{BusinessMbps: setNum(p.in["businessMbps"]), LimitMbps: setNum(p.in["limitMbps"]), BusinessStart: p.selNum("businessStart"), BusinessEnd: p.selNum("businessEnd")}}
	for _, n := range []int{v.ReservePercent, v.ReserveGB, v.StopPercent, v.StopGB, v.GrowthPercent, v.GrowthMinGB} {
		if n < 0 {
			p.status.Say("Type each value as a whole number.", true)
			return
		}
	}
	if v.Bandwidth.BusinessMbps < 0 || v.Bandwidth.LimitMbps < 0 {
		p.status.Say("Type the bandwidth limits as whole numbers of Mbps (0 for none).", true)
		return
	}
	p.save.Disabled = true
	p.status.Say("Saving…", false)
	p.s.postJSON("/api/production", v, func(raw json.RawMessage, err error) {
		p.save.Disabled = false
		if err != nil {
			p.status.Say(err.Error(), true)
			return
		}
		var out struct {
			Production *PgView `json:"production"`
		}
		_ = readJSON(raw, &out)
		if out.Production != nil {
			if p.s.state != nil {
				p.s.state.Production = out.Production
			}
			p.fill(&out.Production.Settings)
			p.renderHolds(out.Production)
		}
		p.dirty = false
		p.status.Say("Saved. Copies that start from now on follow these values; the bandwidth limit changes at once.", false)
	})
}

// renderHolds is renderPgHolds: copies holding a snapshot and copies
// waiting for space or a slot.
func (p *pgPanel) renderHolds(v *PgView) {
	p.holds.Children = nil
	if v == nil {
		return
	}
	if len(v.Active) > 0 {
		var parts []string
		for _, a := range v.Active {
			t := a.Owner
			if a.Growth > 0 {
				t += " (may grow by " + BytesShort(float64(a.Growth)) + ")"
			}
			parts = append(parts, t)
		}
		p.holds.Children = append(p.holds.Children, setHelp("Copies holding a snapshot now: "+strings.Join(parts, ", ")+"."))
	}
	for _, h := range v.Holds {
		kind := "Waiting for space"
		switch h.Kind {
		case "stopped":
			kind = "Stopped"
		case "slot":
			kind = "Queued"
		}
		l := ui.Text(kind+": "+h.Owner+"  "+h.Reason, 11.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		if h.Kind == "stopped" {
			l.Tone = ui.ToneBad
		}
		p.holds.Children = append(p.holds.Children, l)
	}
	if len(v.Holds) == 0 && len(v.Active) == 0 {
		p.holds.Children = append(p.holds.Children, setHelp("Nothing is waiting for space or a copy slot."))
	}
}

// --- Recovery Points (#ptSettings) ---

type ptPanel struct {
	s      *Settings
	box    *ui.Box
	in     map[string]*ui.TextField
	cp     *setCard
	save   *ui.Button
	status *setStatus
}

func newPtPanel(s *Settings) *ptPanel {
	p := &ptPanel{s: s, in: map[string]*ui.TextField{}}
	num := func(key, label string) ui.Widget {
		f := setNumField(nil)
		p.in[key] = f
		return setField(label, f)
	}
	grid := setGrid(3,
		num("keep", "Earlier points to keep (0 keeps only the newest copy)"),
		num("maxHours", "Remove points older than (hours, 0 for no limit)"),
		num("maxPercent", "Points of a disk use at most (% of its size, 0 for no limit)"),
		num("minFreePercent", "Keep free on the copies' volume (% of its size)"),
		num("minFreeGB", "and at least (GB)"),
		num("checkpointWarnHours", "Warn about a kept checkpoint after (hours)"),
	)
	p.cp = newSetCard("Checkpoint each new Hyper-V VM before its first start, and before Fix up now",
		"A cutover takes a checkpoint of the new VM just before it starts, so Go back returns it to the moment before Windows first ran on Hyper-V and before the fix-up changed anything. Going back shuts the guest down (never turns it off), applies the checkpoint and starts the VM again. The checkpoint is removed by itself, merged while the VM runs, once Windows answers and the fix-up and any SQL Server or domain controller checks pass. One kept longer than the hours above is shown as a risk, because applying it loses data and it blocks application-aware backups.", true, nil)
	p.save = setButton("Save", true, p.doSave)
	p.status = newSetStatus()
	p.box = ui.VBox(6,
		setBelow(setHelp("Each copy round keeps the blocks it overwrites, so a test or cutover can start from an earlier copy, for example one taken before a problem reached the source. Only the blocks that changed are kept. The oldest points are removed first when there are too many, when they are too old, or when the copies' volume runs short of free space. Migration plans can set their own.")),
		grid, p.cp,
		setBelow(setActions(p.save, setButton("Use the recommended values", false, func() { d := ptDefaults; p.fill(&d) }))),
		setBelow(p.status))
	d := ptDefaults
	p.fill(&d)
	return p
}

func (p *ptPanel) fill(v *PtPolicy) {
	if v == nil {
		d := ptDefaults
		v = &d
	}
	warn := v.CheckpointWarnHours
	if warn == 0 {
		warn = 24
	}
	for k, n := range map[string]int{"keep": v.Keep, "maxHours": v.MaxHours, "maxPercent": v.MaxPercent, "minFreePercent": v.MinFreePercent, "minFreeGB": v.MinFreeGB, "checkpointWarnHours": warn} {
		p.in[k].SetValue(strconv.Itoa(n))
	}
	p.cp.Checked = !v.NoCheckpoint
	p.status.Say("", false)
}

// doSave is ptSetSave.
func (p *ptPanel) doSave() {
	cur := ptDefaults
	if p.s.state != nil && p.s.state.RecoveryPoints != nil {
		cur = *p.s.state.RecoveryPoints
	}
	hours := cur.CheckpointHours
	if hours == 0 {
		hours = 72
	}
	v := PtPolicy{Keep: setNum(p.in["keep"]), MaxHours: setNum(p.in["maxHours"]), MaxPercent: setNum(p.in["maxPercent"]), MinFreePercent: setNum(p.in["minFreePercent"]), MinFreeGB: setNum(p.in["minFreeGB"]), CheckpointHours: hours, CheckpointWarnHours: setNum(p.in["checkpointWarnHours"]), NoCheckpoint: !p.cp.Checked}
	for _, n := range []int{v.Keep, v.MaxHours, v.MaxPercent, v.MinFreePercent, v.MinFreeGB, v.CheckpointWarnHours} {
		if n < 0 {
			p.status.Say("Type each value as a whole number.", true)
			return
		}
	}
	p.save.Disabled = true
	p.status.Say("Saving…", false)
	p.s.postJSON("/api/recovery-points", v, func(_ json.RawMessage, err error) {
		p.save.Disabled = false
		if err != nil {
			p.status.Say(err.Error(), true)
			return
		}
		if p.s.state != nil {
			p.s.state.RecoveryPoints = &v
		}
		if v.Keep > 0 {
			p.status.Say(fmt.Sprintf("Saved. The next copy rounds keep up to %d earlier points.", v.Keep), false)
		} else {
			p.status.Say("Saved. Copies keep only the newest copy; earlier points are removed after the next round.", false)
		}
	})
}

// --- Sign-ins & Security (#vcRememberSettings) ---

type vcEntry struct {
	Kind   string    `json:"kind"`
	Server string    `json:"server"`
	User   string    `json:"user"`
	Saved  time.Time `json:"saved"`
}

type vcView struct {
	Enabled bool      `json:"enabled"`
	Entries []vcEntry `json:"entries"`
	Notice  string    `json:"notice"`
}

type vcPanel struct {
	s      *Settings
	box    *ui.Box
	on     *setCard
	list   *ui.Box
	status *setStatus
	view   *vcView
}

func newVcPanel(s *Settings) *vcPanel {
	p := &vcPanel{s: s}
	p.on = newSetCard("Remember sign-ins on this computer, so plans carry on after a restart or update",
		"Off: passwords are kept in memory only, and plans wait after every restart until someone signs in again. On: each sign-in that reads vCenter or ESXi, and the guest administrator account that fixes up new VMs after cutover, is kept encrypted by Windows for your account on this computer (DPAPI), never in logs, plans or reports, and is used again by itself. A password the server refuses is forgotten at once. Anyone who can sign in to Windows as you on this computer could use it, so use a dedicated vCenter account with only the permissions migrations need, not an administrator's own account.", false, func(on bool) {
			p.postBody(map[string]any{"enabled": on})
		})
	p.list = ui.VBox(4)
	p.status = newSetStatus()
	p.box = ui.VBox(6, p.on, p.list, setBelow(p.status))
	return p
}

func (p *vcPanel) load() {
	p.s.get("/api/vmware/remember", p.took)
}

func (p *vcPanel) postBody(body map[string]any) {
	p.s.postJSON("/api/vmware/remember", body, p.took)
}

func (p *vcPanel) took(raw json.RawMessage, err error) {
	var out struct {
		Remember *vcView `json:"remember"`
	}
	if err == nil {
		_ = readJSON(raw, &out)
		if out.Remember != nil {
			p.view = out.Remember
		}
	}
	p.render(err)
}

// vcWho is the line vcRememberRender writes for one saved sign-in.
func vcWho(e vcEntry) string {
	srv := e.Server
	switch e.Kind {
	case "guest":
		return e.User + " (guest administrator account for fix-ups)"
	case "hyperv":
		return e.User + " on Hyper-V host " + strings.TrimPrefix(srv, "hyperv:")
	case "directory":
		what := " (Active Directory)"
		if strings.HasPrefix(srv, "directory:exchange:") {
			what = " (Exchange)"
		}
		return e.User + " for " + regexp.MustCompile(`^directory:(ad|exchange):`).ReplaceAllString(srv, "") + what
	case "files":
		side := "new server"
		if strings.HasSuffix(srv, ":source") {
			side = "old server"
		}
		return e.User + " for a file replication job (" + side + ")"
	case "agent":
		return e.User + " on " + strings.TrimPrefix(srv, "repl:") + " (replication agent)"
	case "volsync":
		return e.User + " on " + strings.TrimPrefix(srv, "volsync:") + " (drive copies)"
	}
	return e.User + " on " + srv
}

func (p *vcPanel) render(err error) {
	v := p.view
	if v == nil {
		v = &vcView{}
	}
	p.on.Checked = v.Enabled
	p.list.Children = nil
	for _, e := range v.Entries {
		e := e
		t := vcWho(e)
		if !e.Saved.IsZero() {
			t += " (saved " + whenLocal(e.Saved) + ")"
		}
		l := ui.Text(t, 11.5, ui.WeightNormal, ui.ToneText)
		l.Shrink = true
		row := ui.HBox(5, l, setButton("Forget", false, func() { p.postBody(map[string]any{"forget": e.Server}) }), ui.Spacer())
		row.Align = ui.AlignCenter
		p.list.Children = append(p.list.Children, row)
	}
	text := v.Notice
	switch {
	case err != nil:
		p.status.Say(err.Error(), true)
		return
	case text != "":
	case v.Enabled && len(v.Entries) > 0:
		text = "These are used again by themselves after a restart."
	case v.Enabled:
		text = "The next sign-in that reads vCenter or ESXi, and the next guest administrator account, are remembered."
	default:
		text = "Not remembered: passwords are kept in memory only."
	}
	p.status.Say(text, false)
}

// whenLocal is mpTime: the date and time of day.
func whenLocal(t time.Time) string { return whenOf(t.Local(), false) }

// --- VMware VDDK (#vddkSettings) ---

type vddkView struct {
	Folder  string `json:"folder"`
	Ready   bool   `json:"ready"`
	Message string `json:"message"`
}

type vddkPanel struct {
	s         *Settings
	box       *ui.Box
	folder    *ui.TextField
	save, off *ui.Button
	status    *setStatus
}

func newVddkPanel(s *Settings) *vddkPanel {
	p := &vddkPanel{s: s}
	p.folder = setInput(`C:\VDDK\VMware-vix-disklib-8.0.3`, nil)
	p.folder.FixedW = 520
	browse := PathBrowse(s.api, s.post, p.folder, nil, PathPick{Title: `Choose the folder you extracted the Windows VDDK download into (it holds bin\vixDiskLib.dll).`})
	browse.Height, browse.ExactHeight, browse.FontSize, browse.PadX, browse.Weight = 28, true, 12, 9, 500
	row := ui.HBox(6, p.folder, browse)
	row.Align = ui.AlignCenter
	p.save = setButton("Check and save", true, func() { p.doSave(strings.TrimSpace(p.folder.Value)) })
	p.off = setButton("Turn off", false, func() { p.doSave("") })
	p.status = newSetStatus()
	p.status.Say("Checking the VDDK folder…", false)
	p.box = ui.VBox(6,
		setBelow(setHelp("With VMware's Virtual Disk Development Kit, each copy round of a running VMware VM reads only the blocks that changed, straight from the ESXi host (NBDSSL, port 902). Without it, the round streams the whole disk through vSphere's export. VMware's license does not let this application include VDDK: download VDDK 7.0.3, 8 or 9 for Windows from Broadcom, extract it, and choose its folder here. Every DLL in it must carry VMware's or Broadcom's signature.")),
		setField("VDDK folder (blank turns it off)", row),
		setBelow(setActions(p.save, p.off)),
		setBelow(p.status))
	return p
}

func (p *vddkPanel) show(v *vddkView, text string, bad bool) {
	if text == "" && v != nil {
		text = v.Message
	}
	p.status.Say(text, bad || (v != nil && v.Folder != "" && !v.Ready))
}

func (p *vddkPanel) load() {
	p.s.get("/api/vddk", func(raw json.RawMessage, err error) {
		if err != nil {
			p.show(nil, err.Error(), true)
			return
		}
		var out struct {
			VDDK *vddkView `json:"vddk"`
		}
		_ = readJSON(raw, &out)
		if out.VDDK != nil {
			p.folder.SetValue(out.VDDK.Folder)
		}
		p.show(out.VDDK, "", false)
	})
}

// doSave is vddkSave.
func (p *vddkPanel) doSave(folder string) {
	p.save.Disabled, p.off.Disabled = true, true
	if folder != "" {
		p.show(nil, "Checking the signatures in "+folder+"…", false)
	} else {
		p.show(nil, "Turning VDDK off…", false)
	}
	p.s.postJSON("/api/vddk", map[string]any{"folder": folder}, func(raw json.RawMessage, err error) {
		p.save.Disabled, p.off.Disabled = false, false
		if err != nil {
			p.show(nil, err.Error(), true)
			return
		}
		var out struct {
			VDDK *vddkView `json:"vddk"`
		}
		_ = readJSON(raw, &out)
		msg := ""
		if out.VDDK != nil {
			p.folder.SetValue(out.VDDK.Folder)
			msg = out.VDDK.Message
		}
		if folder != "" {
			msg = "Saved. " + msg
		}
		p.show(out.VDDK, msg, false)
	})
}

// --- Automation (#apiSettings) ---

type autoKey struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Access   string    `json:"access"`
	Prefix   string    `json:"prefix"`
	LastUsed time.Time `json:"lastUsed"`
}

type autoView struct {
	Listen     bool      `json:"listen"`
	Port       int       `json:"port"`
	Network    bool      `json:"network"`
	Listening  string    `json:"listening"`
	Error      string    `json:"error"`
	Firewall   string    `json:"firewall"`
	Thumbprint string    `json:"thumbprint"`
	LocalURL   string    `json:"localUrl"`
	Keys       []autoKey `json:"keys"`
	Module     string    `json:"module"`
}

type autoPanel struct {
	s         *Settings
	box       *ui.Box
	install   *ui.Button
	port      *ui.TextField
	listen    *ui.Select
	lStatus   *setStatus
	copyThumb *dxCopyBtn
	thumb     string
	keys      *ui.Box
	keyName   *ui.TextField
	keyAccess *ui.Select
	newKey    *ui.Box
	newKeyTxt *ui.Label
	copyKey   *dxCopyBtn
	key       string
	status    *setStatus
}

func newAutoPanel(s *Settings) *autoPanel {
	p := &autoPanel{s: s}
	p.install = setButton("Install the PowerShell module for me", true, func() {
		p.post(map[string]any{"action": "installModule"}, p.status, func(out map[string]any) string {
			return "The module is in " + str(out["folder"]) + ". In PowerShell: Import-Module MigrationManager; Connect-MigrationManager; Get-MigrationManagerStatus"
		})
	})
	saveMod := setButton("Save the module to a folder…", false, func() {
		p.post(map[string]any{"action": "saveModule"}, p.status, func(out map[string]any) string { return "Saved the module in " + str(out["folder"]) + "." })
	})
	p.port = setInput("", nil)
	p.listen = setSelect([]ui.Option{{Value: "off", Text: "Off (this computer's scripts only)"}, {Value: "local", Text: "On this computer only"}, {Value: "network", Text: "On the network (domain and private)"}}, "off", nil)
	listenSave := setButton("Save", false, func() {
		m := p.listen.Value
		port, _ := strconv.Atoi(strings.TrimSpace(p.port.Value))
		p.post(map[string]any{"action": "listener", "listen": m != "off", "network": m == "network", "port": port}, p.lStatus, func(out map[string]any) string {
			a, _ := out["automation"].(map[string]any)
			switch {
			case a != nil && str(a["error"]) != "":
				return str(a["error"])
			case a != nil && str(a["listening"]) != "":
				u := str(a["localUrl"])
				if u == "" {
					u = str(a["listening"])
				}
				return "Listening at " + u + "."
			}
			return "Not listening on a port."
		})
	})
	p.lStatus = newSetStatus()
	p.copyThumb = newDxCopy("", "certificate thumbprint")
	p.copyThumb.Hidden = true
	p.keys = ui.VBox(4)
	p.keyName = setInput("Monitoring", nil)
	p.keyAccess = setSelect([]ui.Option{{Value: "read", Text: "Read status only"}, {Value: "operate", Text: "Read and start actions"}}, "read", nil)
	create := setButton("Make a key", false, p.makeKey)
	p.newKeyTxt = ui.Text("", 12, ui.WeightNormal, ui.ToneText)
	p.newKeyTxt.Mono, p.newKeyTxt.Wrap = true, true
	p.copyKey = newDxCopy("", "API key")
	p.newKey = ui.VBox(4, ui.Text("Copy this key now. It is shown only once:", 11.5, ui.WeightBold, ui.ToneText), ui.HBox(4, p.newKeyTxt, p.copyKey))
	p.newKey.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#f2f7fd"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#2f6fb5"), ui.TwinText), BorderW: 1, Radius: 9, Padding: ui.Sym(7, 9)}
	}
	p.newKey.Hidden = true
	p.status = newSetStatus()
	blank := func(w ui.Widget) ui.Widget { return ui.VBox(4, ui.Text(" ", 11.5, ui.WeightNormal, ui.ToneText), w) }
	lrow := ui.HBox(6, p.lStatus, p.copyThumb, ui.Spacer())
	lrow.Align = ui.AlignStart
	p.lStatus.Shrink = true
	p.box = ui.VBox(6,
		setBelow(setHelp("Scripts, schedulers and monitoring can read status and start syncs, tests and cutovers through the same checks as the buttons here. The MigrationManager PowerShell module (Windows PowerShell 3.0 or later) uses this computer's own connection; other computers need the HTTPS port and an API key.")),
		setBelow(setActions(p.install, saveMod)),
		setGrid(3, setField("HTTPS port", p.port), setField("Listen", p.listen), blank(listenSave)),
		setBelow(lrow),
		p.keys,
		setGrid(3, setField("New key's name (who uses it)", p.keyName), setField("It may", p.keyAccess), blank(create)),
		p.newKey,
		setBelow(p.status))
	return p
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func (p *autoPanel) load() {
	p.newKey.Hidden = true
	p.status.Say("", false)
	p.s.get("/api/automation", func(raw json.RawMessage, err error) {
		if err != nil {
			p.lStatus.Say(err.Error(), true)
			return
		}
		var out struct {
			Automation *autoView `json:"automation"`
		}
		_ = readJSON(raw, &out)
		p.fill(out.Automation)
	})
}

// post is apiPost.
func (p *autoPanel) post(body map[string]any, st *setStatus, done func(map[string]any) string) {
	st.Say("Working…", false)
	p.s.postJSON("/api/automation", body, func(raw json.RawMessage, err error) {
		if err != nil {
			st.Say(err.Error(), true)
			return
		}
		var out map[string]any
		_ = readJSON(raw, &out)
		var typed struct {
			Automation *autoView `json:"automation"`
			Key        string    `json:"key"`
		}
		_ = readJSON(raw, &typed)
		if typed.Automation != nil {
			p.fill(typed.Automation)
		}
		if c, _ := out["cancelled"].(bool); c {
			st.Say("", false)
		} else if done != nil {
			st.Say(done(out), false)
		} else {
			st.Say("Saved.", false)
		}
		if typed.Key != "" {
			p.key = typed.Key
			p.newKeyTxt.Text, p.copyKey.Text = typed.Key, typed.Key
			p.newKey.Hidden = false
			p.keyName.SetValue("")
		}
	})
}

func (p *autoPanel) makeKey() {
	name := strings.TrimSpace(p.keyName.Value)
	if name == "" {
		p.status.Say("Type who uses the key, for example Monitoring.", true)
		if p.s.x != nil {
			p.s.x.Focus(p.keyName)
		}
		return
	}
	p.post(map[string]any{"action": "createKey", "name": name, "access": p.keyAccess.Value}, p.status, func(map[string]any) string { return "" })
}

// fill is apiFill.
func (p *autoPanel) fill(v *autoView) {
	if v == nil {
		return
	}
	port := v.Port
	if port == 0 {
		port = 47443
	}
	p.port.SetValue(strconv.Itoa(port))
	switch {
	case !v.Listen:
		p.listen.Value = "off"
	case v.Network:
		p.listen.Value = "network"
	default:
		p.listen.Value = "local"
	}
	switch {
	case v.Error != "":
		p.lStatus.Say(v.Error, true)
	case v.Listening != "":
		u := v.LocalURL
		if u == "" {
			u = v.Listening
		}
		t := "Listening at " + u + ". Certificate SHA-256 " + v.Thumbprint + "."
		if v.Firewall != "" {
			t += " " + v.Firewall
		}
		p.lStatus.Say(t, false)
	default:
		p.lStatus.Say("Not listening on a port. Scripts on this computer still reach it through the module.", false)
	}
	p.thumb = v.Thumbprint
	p.copyThumb.Hidden = v.Listening == "" || v.Thumbprint == ""
	p.copyThumb.Text = v.Thumbprint
	if v.Module != "" {
		p.install.Text = "Update the PowerShell module"
	} else {
		p.install.Text = "Install the PowerShell module for me"
	}
	p.keys.Children = nil
	if len(v.Keys) == 0 {
		p.keys.Children = append(p.keys.Children, setHelp("No API keys yet. The module on this computer needs none."))
		return
	}
	for _, k := range v.Keys {
		k := k
		access := "Read only"
		if k.Access == "operate" {
			access = "Read and act"
		}
		used := "Never used"
		if !k.LastUsed.IsZero() {
			used = "Used " + whenLocal(k.LastUsed)
		}
		name := ui.Text(k.Name, 11.5, ui.WeightBold, ui.ToneText)
		pre := ui.Text(k.Prefix+"…", 10.5, ui.WeightNormal, ui.ToneText)
		pre.Mono = true
		u := setHelp(used)
		u.Wrap = false
		rm := setButton("Remove", false, func() {
			cfmAskAlways(p.s.x, "Remove the key "+k.Name+"?", []string{"Scripts that use it stop working at once."}, "Remove", func() {
				p.post(map[string]any{"action": "removeKey", "id": k.ID}, p.status, func(map[string]any) string { return "Removed the key " + k.Name + "." })
			})
		})
		// .api-key-row: the name at least 8em wide, .api-access as a filled
		// pill, everything 8 px apart from the left and a line below.
		who := ui.VBox(0, name)
		who.MinW = 92
		pill := ui.NewChip(access, ui.ChipNeutral)
		pill.Colors = ui.ChipColors{Ink: ui.Hex("#1b2333"), Fill: ui.Hex("#e8eef9"), Border: ui.Hex("#e8eef9")}
		row := ui.HBox(8, who, pill, pre, u, rm, ui.Spacer())
		row.Align = ui.AlignCenter
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e3e7ee"), ui.TwinFill), BorderSides: ui.Sides(false, false, true, false), Padding: ui.Insets{Top: 3, Bottom: 3}}
		}
		p.keys.Children = append(p.keys.Children, row)
	}
}

// --- Earlier output (#setTidy, #otDialog) ---

type outTidyItem struct {
	Name   string `json:"name"`
	What   string `json:"what"`
	Bytes  int64  `json:"bytes"`
	Exists bool   `json:"exists"`
}

type outTidyFolder struct {
	Folder string        `json:"folder"`
	Error  string        `json:"error"`
	Items  []outTidyItem `json:"items"`
}

type outTidyView struct {
	OutputRoot string          `json:"outputRoot"`
	Folders    []outTidyFolder `json:"folders"`
	err        string
	busy       bool
}

func (v *outTidyView) count() int {
	n := 0
	if v != nil {
		for _, f := range v.Folders {
			n += len(f.Items)
		}
	}
	return n
}

func tidyPlace(folder string) string {
	l := strings.ToLower(strings.TrimRight(folder, `\/`))
	if strings.HasSuffix(l, `\desktop`) || strings.HasSuffix(l, "/desktop") {
		return "on the Desktop"
	}
	return "in " + folder
}

// tidyLoad is outTidyLoad(true).
func (s *Settings) tidyLoad() {
	if s.tidy != nil && s.tidy.busy {
		return
	}
	s.get("/api/output-root/tidy", func(raw json.RawMessage, err error) {
		v := &outTidyView{}
		if err != nil {
			if s.tidy != nil {
				v = s.tidy
			}
			v.err = err.Error()
		} else {
			_ = readJSON(raw, v)
		}
		s.tidy = v
		s.tidyShow()
	})
}

// tidyShow is outTidyShow.
func (s *Settings) tidyShow() {
	d := s.tidy
	n := d.count()
	var places []string
	for _, f := range d.Folders {
		if len(f.Items) > 0 {
			places = append(places, tidyPlace(f.Folder))
		}
	}
	switch {
	case d.err != "" && d.Folders == nil:
		s.tidyText.Text = "Could not look for earlier output."
	case n > 0:
		s.tidyText.Text = fmt.Sprintf("%d earlier item%s this application wrote %s.", n, plural1(n), strings.Join(places, " and "))
	default:
		s.tidyText.Text = "No earlier output outside this folder."
	}
	s.tidyFound = n > 0
	s.tidyBtn.Disabled = n == 0 || d.busy
	s.tidyBtn.Tooltip = ""
	if n == 0 {
		s.tidyBtn.Tooltip = "Nothing to move."
	}
}

func plural1(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// openTidy is outTidyOpen: tick what to move into the output folder.
func (s *Settings) openTidy() {
	d := s.tidy
	if d == nil || d.count() == 0 || s.x == nil {
		return
	}
	type pick struct {
		from, name string
		cb         *ui.Checkbox
	}
	var picks []*pick
	list := ui.VBox(6)
	why := newSetStatus()
	var move *ui.Button
	sync := func() {
		n := 0
		for _, p := range picks {
			if p.cb.Checked {
				n++
			}
		}
		move.Disabled = n == 0 || d.busy
		move.Text = "Move"
		if n > 0 {
			move.Text = fmt.Sprintf("Move %d item%s", n, plural1(n))
		}
	}
	for _, f := range d.Folders {
		list.Children = append(list.Children, ui.Text("From "+f.Folder, 11.5, ui.WeightBold, ui.ToneText))
		if f.Error != "" {
			e := setHelp(f.Error)
			e.Tone, e.ColorFn = ui.ToneBad, nil
			list.Children = append(list.Children, e)
		}
		for _, it := range f.Items {
			what := it.What
			if it.Exists {
				what += ", merges with the one already there"
			}
			p := &pick{from: f.Folder, name: it.Name}
			p.cb = ui.NewCheckbox(it.Name+"  ·  "+what+"  ·  "+BytesShort(float64(it.Bytes)), true, func(bool) { sync(); s.relayout() })
			picks = append(picks, p)
			list.Children = append(list.Children, p.cb)
		}
	}
	intro := setHelp("This application wrote these outside the output folder, " + d.OutputRoot + ". Tick what to move there. A folder that already exists there is merged into; a file with the same name on both sides stays where it is. Nothing is deleted.")
	var dlg *ui.Dialog
	move = ui.PrimaryButton("Move", func() {
		groups := map[string][]string{}
		var order []string
		for _, p := range picks {
			if p.cb.Checked {
				if groups[p.from] == nil {
					order = append(order, p.from)
				}
				groups[p.from] = append(groups[p.from], p.name)
			}
		}
		if len(order) == 0 || d.busy {
			return
		}
		d.busy = true
		sync()
		why.Say("Moving…", false)
		moved, left, failed := 0, []string{}, []string{}
		var next func(i int)
		next = func(i int) {
			if i >= len(order) {
				d.busy = false
				s.tidyShow()
				var parts []string
				if moved > 0 {
					parts = append(parts, fmt.Sprintf("Moved %d item%s into %s.", moved, plural1(moved), d.OutputRoot))
				} else {
					parts = append(parts, "Nothing was moved.")
				}
				if len(left) > 0 {
					parts = append(parts, fmt.Sprintf("%d file%s stayed where they were, because the output folder already has one with the same name: %s. Delete them by hand if they are not needed.", len(left), plural1(len(left)), strings.Join(firstNames(left, 3), ", ")))
				}
				if len(failed) > 0 {
					parts = append(parts, "Could not move: "+strings.Join(firstNames(failed, 3), "; ")+".")
				}
				why.Say(strings.Join(parts, " "), len(failed) > 0)
				sync()
				return
			}
			s.postJSON("/api/output-root/tidy", map[string]any{"from": order[i], "names": groups[order[i]]}, func(raw json.RawMessage, err error) {
				if err != nil {
					failed = append(failed, err.Error())
				} else {
					var out struct {
						OutputRoot string          `json:"outputRoot"`
						Folders    []outTidyFolder `json:"folders"`
						Result     struct {
							Moved  []string `json:"moved"`
							Left   []string `json:"left"`
							Failed []string `json:"failed"`
						} `json:"result"`
					}
					_ = readJSON(raw, &out)
					moved += len(out.Result.Moved)
					left = append(left, out.Result.Left...)
					failed = append(failed, out.Result.Failed...)
					d.OutputRoot, d.Folders = out.OutputRoot, out.Folders
				}
				next(i + 1)
			})
		}
		next(0)
	})
	cancel := ui.SecondaryButton("Close", "", func() { dlg.Close() })
	dlg = ui.NewDialog("Move earlier output into the output folder", ui.VBox(10, intro, list, why), cancel, move)
	dlg.Width = 640
	sync()
	dlg.Show(s.x)
}

func firstNames(s []string, n int) []string {
	if len(s) > n {
		out := append([]string(nil), s[:n]...)
		return append(out, fmt.Sprintf("and %d more", len(s)-n))
	}
	return s
}
