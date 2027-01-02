package screens

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Cutover settings (#rpcoDialog, rpcoOpen and rpcoSave): the plan saved
// with a job for its cutover. Will the server keep its IP address (and the
// DNS records to move if not), the computer name after a live move, and
// what happens to shadow copies and Previous Versions. From the job
// editor the choices are a draft saved with the job; for a saved job they
// are saved at once through /api/repl/jobdns.

// RpcoDrive is cutoverDrive.
type RpcoDrive struct {
	GB       float64 `json:"gb,omitempty"`
	Schedule bool    `json:"schedule,omitempty"`
}

// RpcoPlan is repl_cutover_plan.go's cutoverPlan.
type RpcoPlan struct {
	Network  string               `json:"network"`
	Address  string               `json:"address,omitempty"`
	Storage  string               `json:"storage"`
	Drives   map[string]RpcoDrive `json:"drives,omitempty"`
	Checked  map[string]bool      `json:"checked,omitempty"`
	Target   string               `json:"target,omitempty"`
	Revision uint64               `json:"revision,omitempty"`
	Name     string               `json:"name,omitempty"`
	NewName  string               `json:"newName,omitempty"`
}

// RpcoSettings is repl_jobdns.go's jdSettings.
type RpcoSettings struct {
	Enabled    bool   `json:"enabled"`
	Server     string `json:"server"`
	Zone       string `json:"zone"`
	HostName   string `json:"hostName"`
	OldAddress string `json:"oldAddress,omitempty"`
	NewAddress string `json:"newAddress"`
	Auto       bool   `json:"auto"`
	Approved   string `json:"approved,omitempty"`
	ApprovedAt string `json:"approvedAt,omitempty"`
}

// RpcoEntry is GET /api/repl/jobdns's entry.
type RpcoEntry struct {
	Settings RpcoSettings `json:"settings"`
	Plan     *RpcoPlan    `json:"plan"`
	Status   struct {
		State   string     `json:"state"`
		At      string     `json:"at"`
		Message string     `json:"message"`
		Record  string     `json:"record"`
		Undone  bool       `json:"undone"`
		Preview *JdPreview `json:"preview"`
	} `json:"status"`
}

// JdPreview is the change list read from the DNS server.
type JdPreview struct {
	Hash    string     `json:"hash"`
	Block   string     `json:"block"`
	FQDN    string     `json:"fqdn"`
	Old     string     `json:"old"`
	New     string     `json:"new"`
	Changes []JdChange `json:"changes"`
	Notes   []string   `json:"notes"`
}

// JdChange is one DNS record change.
type JdChange struct {
	Op    string `json:"op"`
	Type  string `json:"type"`
	Name  string `json:"name"`
	Zone  string `json:"zone"`
	Data  string `json:"data"`
	State string `json:"state"`
}

// rpcoDefault is rpcoDefault: the saved plan, or the one its DNS settings imply.
func rpcoDefault(e RpcoEntry) RpcoPlan {
	p := RpcoPlan{Network: "later", Storage: "review", Drives: map[string]RpcoDrive{}, Checked: map[string]bool{}}
	if e.Settings.Enabled {
		p.Network = "change"
	}
	p.Address = e.Settings.NewAddress
	if e.Plan != nil {
		q := *e.Plan
		if q.Network == "" {
			q.Network = p.Network
		}
		if q.Storage == "" {
			q.Storage = p.Storage
		}
		if q.Address == "" {
			q.Address = p.Address
		}
		if q.Drives == nil {
			q.Drives = map[string]RpcoDrive{}
		}
		if q.Checked == nil {
			q.Checked = map[string]bool{}
		}
		p = q
	}
	return p
}

var rpcoNameRe = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
var rpcoDigitsRe = regexp.MustCompile(`^\d+$`)

// rpcoNameProblem is rpcoNameProblem (cxComputerNameProblem).
func rpcoNameProblem(n string) string {
	switch {
	case n == "":
		return "Type the new computer name."
	case len(n) > 15:
		return "A Windows computer name has at most 15 characters."
	case !rpcoNameRe.MatchString(n):
		return "A computer name may use only letters, digits and hyphens."
	case strings.HasPrefix(n, "-") || strings.HasSuffix(n, "-"):
		return "A computer name cannot start or end with a hyphen."
	case rpcoDigitsRe.MatchString(n):
		return "A computer name cannot be only digits."
	}
	return ""
}

// rpcoCtx is rpcoCurrent.
type rpcoCtx struct {
	r      *Replicate
	agent  string
	id     string
	editor *rpEditor
	// post is set for the Post-cutover checklist (rpcoOpen(false, true)).
	post   *rpcoPost
	plan   RpcoPlan
	set    RpcoSettings
	dirty  bool
	closed bool
	audit  *VSSAnswer

	server, target, sourceIP, targetName string
	linux, live                          bool

	d                          *ui.Drawer
	closeFn                    func()
	network                    *ui.Select
	changeBox                  *ui.Box
	address                    *ui.TextField
	dns                        *ui.Checkbox
	dnsBox                     *ui.Box
	dnsServer, host, zone, old *ui.TextField
	auto                       *ui.Checkbox
	netNote                    *ui.Label
	nameBox                    *ui.Box
	name                       *ui.Select
	newName                    *ui.TextField
	newNameF                   ui.Widget
	nameNote                   *ui.Label
	storageCard                *ui.Box
	storageF                   ui.Widget
	storage                    *ui.Select
	drives                     *ui.Box
	driveGB                    map[string]*ui.TextField
	driveSched                 map[string]*ui.Checkbox
	driveRows                  []*ui.Box
	auditNote                  *ui.Label
	status                     *ui.Label
	save                       *ui.Button
	// onClosed runs after the drawer closes (the Cut over review reads again).
	onClosed func()
}

// openCutoverSettings is rpcoOpen(editor, false). From the editor the
// choices stay a draft until the job is saved.
func (r *Replicate) openCutoverSettings(agent, id string, e *rpEditor) *rpcoCtx {
	if r.ctx == nil {
		return nil
	}
	c := &rpcoCtx{r: r, agent: agent, id: id, editor: e, driveGB: map[string]*ui.TextField{}, driveSched: map[string]*ui.Checkbox{}}
	c.context()
	c.build()
	if e != nil && e.cutover != nil {
		c.fill(*e.cutover)
		return c
	}
	c.status.Text = "Loading saved settings..."
	c.save.Disabled = true
	c.get(func(err error, entry RpcoEntry) {
		if c.closed {
			return
		}
		c.status.Text = ""
		if err != nil {
			c.say(err.Error(), true)
			return
		}
		c.fill(entry)
	})
	return c
}

// context is rpcoContext.
func (c *rpcoCtx) context() {
	r := c.r
	a, _ := r.agent(c.agent)
	var j *RpJob
	if _, jj, ok := r.job(c.agent, c.id); ok {
		j = &jj
	}
	var pl *VSPlan
	if r.vs != nil && j != nil {
		pl = r.vs.PlanFor(c.agent, c.id)
	}
	switch {
	case pl != nil && pl.Source != "":
		c.server = pl.Source
	case a.Live.Computer != "":
		c.server = a.Live.Computer
	case a.Name != "":
		c.server = a.Name
	default:
		c.server = vssHostOf(a.Address)
	}
	if c.editor != nil {
		addr, _, _ := c.editor.fields.Values()
		if c.editor.useLocal || r.state.isLocal(addr) {
			c.target = "local"
		} else {
			c.target = vssHostOf(addr)
		}
	} else if j != nil {
		c.target = r.vssTarget(*j)
	}
	c.sourceIP = vssHostOf(a.Address)
	c.linux = rpLinuxRe.MatchString(a.Live.Platform + " " + a.OS)
	c.live = pl != nil || (j != nil && j.Spec.FilesOnly) || (c.editor != nil && c.editor.filesWanted())
	if c.editor == nil && c.live && c.target != "local" && c.server != "" && j != nil && j.Status.State == "cut-over" {
		c.target = c.server
	}
	name := ""
	if j != nil {
		if t := rpTargetForJob(r.state, *j); t != nil {
			name = t.Name
			if t.Live.Info != nil && t.Live.Info.Computer != "" {
				name = t.Live.Info.Computer
			}
		}
	}
	if name == "" {
		if c.target == "local" {
			name = r.localInfo().Computer
		} else {
			name = c.target
		}
	}
	c.targetName = strings.ToUpper(strings.Split(name, ".")[0])
}

// vssTarget is vssTargetHint: where the job's copy runs after cutover.
func (r *Replicate) vssTarget(j RpJob) string {
	if r.state.isLocal(j.Spec.Receiver.Address) {
		return "local"
	}
	return vssHostOf(j.Spec.Receiver.Address)
}

func (c *rpcoCtx) say(t string, bad bool) {
	c.status.Text = t
	c.status.Tone = ui.ToneMuted
	if bad {
		c.status.Tone = ui.ToneBad
	}
	c.status.Hidden = t == ""
	c.r.relayout()
}

func (c *rpcoCtx) build() {
	r := c.r
	title := "Cutover settings"
	name := ""
	if c.editor != nil {
		name = strings.TrimSpace(c.editor.name.Value)
	} else if _, j, ok := r.job(c.agent, c.id); ok {
		name = j.Spec.Name
	}
	if name != "" {
		title += " - " + name
	}
	intro := "Save the plan now. Review DNS before cutover and confirm shadow copy changes after startup."
	if c.post != nil {
		title = strings.Replace(title, "Cutover settings", "Post-cutover checklist", 1)
	}
	switch {
	case c.post != nil:
		intro = "Check the replacement before retiring the old server. Confirmations are saved with this job."
		if cv := r.rpLiveCutoverFor(c.agent, c.id); cv != nil && cv.Done {
			if v := r.lcStopPart(c.agent, cv); v != nil {
				intro = v.Text + " " + intro
			}
		}
	case c.editor != nil:
		intro = "Optional. Save these choices with the job. No changes are made to either server."
	case r.editor != nil:
		intro = "Saving here leaves other changes to the job unsaved."
	}

	// Network and DNS.
	c.network = pageSelect([]ui.Option{{Value: "later", Text: "Decide at cutover"}, {Value: "keep", Text: "Keep the existing IP address"}, {Value: "change", Text: "Use a different IP address"}}, "later")
	c.address = formInput("192.0.2.20/24", 0)
	c.dns = ui.NewCheckbox("Update DNS records for this address", false, nil)
	c.dnsServer = formInput("dc01.example.com", 0)
	c.host = formInput("app01.example.com", 0)
	c.zone = formInput("example.com", 0)
	c.old = formInput("Look up in DNS", 0)
	c.auto = ui.NewCheckbox("Apply approved records automatically at supported cutovers", true, nil)
	c.dnsBox = ui.VBox(8,
		endRow(grow(wideField("Windows DNS server", c.dnsServer)), grow(wideField("Server DNS name", c.host))),
		endRow(grow(wideField("Zone if using a short name", c.zone)), grow(wideField("Current IP (optional)", c.old))),
		c.auto, formHelp("Save first, then preview and approve the exact records. Rollback uses the saved original records."))
	c.changeBox = ui.VBox(8, wideField("New IPv4 address and subnet mask", c.address),
		formHelp("Configure this address on the new server separately. This plan does not change network adapters."), c.dns, c.dnsBox)
	c.netNote = formHelp("")
	c.name = pageSelect([]ui.Option{{Value: "source", Text: "Keep the old server's name"}, {Value: "target", Text: "Keep the new server's name"}, {Value: "new", Text: "Give it a new name"}}, "source")
	c.newName = formInput("APP02", 0)
	c.newNameF = wideField("New computer name", c.newName)
	c.nameNote = formHelp("")
	c.nameBox = ui.VBox(8, wideField("Computer name after the move", c.name), c.newNameF, c.nameNote)
	src := ""
	if c.sourceIP != "" {
		src = "Source connection - " + c.sourceIP
	}
	head := ui.HBox(8, ui.Text("Network and DNS", 14, ui.WeightBold, ui.ToneText), ui.Spacer(), formHelp(src))
	head.Align = ui.AlignCenter
	netKids := []ui.Widget{head, spaceOver(8, 0, wideField("Will the server keep its IP address?", c.network)), c.changeBox, c.netNote, c.nameBox}
	if c.editor == nil {
		jd := ui.SecondaryButton("Review DNS records and rollback", "", func() {
			if c.dirty {
				c.say("Save settings first to review the updated records.", true)
				return
			}
			c.r.openJobDNS(c.agent, c.id)
		})
		netKids = append(netKids, ui.HBox(0, jd, ui.Spacer()))
	}
	netCard := rpcoCard(netKids...)

	// Shadow copies and Previous Versions.
	c.storage = pageSelect([]ui.Option{{Value: "review", Text: "Review recommendations"}, {Value: "match", Text: "Match safe limits and existing schedules"}, {Value: "custom", Text: "Customize by drive"}, {Value: "skip", Text: "Leave unchanged"}, {Value: "later", Text: "Decide at cutover"}}, "review")
	c.drives = ui.VBox(8)
	c.storageF = spaceOver(8, 0, wideField("After the replacement starts", c.storage))
	c.storageF.Base().Hidden = c.post != nil
	c.auditNote = formHelp("")
	stKids := []ui.Widget{ui.Text("Shadow copies and Previous Versions", 14, ui.WeightBold, ui.ToneText),
		formHelp("The Previous Versions of files made so far do not come along, whether a drive is copied as a disk or as files. They stay on the old server, so keep it as long as someone may need an older version. Backup snapshots do not imply a Previous Versions schedule."),
		c.storageF, c.drives, c.auditNote}
	if c.editor == nil {
		adv := ui.SecondaryButton("Advanced shadow copy settings", "", c.openAdvanced)
		stKids = append(stKids, ui.HBox(0, adv, ui.Spacer()))
	}
	c.storageCard = rpcoCard(stKids...)
	c.storageCard.Hidden = c.linux

	for _, s := range []*ui.Select{c.network, c.storage, c.name} {
		s.OnChange = func(string) { c.dirty = true; c.sync() }
	}
	c.dns.OnChange = func(bool) { c.dirty = true; c.sync() }
	for _, f := range []*ui.TextField{c.address, c.dnsServer, c.host, c.zone, c.old, c.newName} {
		f.OnChange = func(string) { c.dirty = true }
	}

	c.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	c.status.Wrap, c.status.Hidden = true, true
	saveText := "Save settings"
	if c.editor != nil {
		saveText = "Use these settings"
	} else if c.post != nil {
		saveText = "Save checklist"
	}
	c.save = ui.PrimaryButton(saveText, c.doSave)
	cancel := ui.SecondaryButton("Cancel", "", func() { c.close() })
	body := ui.VBox(12, formHelp(intro), netCard, c.storageCard)
	if c.post != nil {
		netCard.Hidden = true
		body.Children = append(body.Children, c.postCard())
	}
	c.d = ui.NewDrawer(title, body, cancel, c.save).Center(520)
	c.d.Fields = ui.RowFields
	c.d.SetFootLead(ui.Spacer(), c.status)
	c.d.OnClose = func() {
		c.closed = true
		if c.onClosed != nil {
			c.onClosed()
		}
	}
	c.closeFn = c.d.Open(r.ctx)
	r.rpco = c
}

// rpcoLineCol is rgba(128,147,172,.3), the lines of #rpcoDialog's cards.
var rpcoLineCol = ui.Color{R: 128, G: 147, B: 172, A: 77}

func rpcoCard(kids ...ui.Widget) *ui.Box {
	b := ui.VBox(8, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 9, Border: rpcoLineCol, Background: ui.Color{R: 128, G: 147, B: 172, A: 18}, Padding: ui.Insets{Top: 11, Right: 13, Bottom: 11, Left: 13}}
	}
	return b
}

func (c *rpcoCtx) close() {
	if c.closeFn != nil && !c.closed {
		c.closeFn()
	}
}

// get is rpcoGet.
func (c *rpcoCtx) get(done func(error, RpcoEntry)) {
	if c.id == "" {
		done(nil, RpcoEntry{Settings: RpcoSettings{Auto: true}})
		return
	}
	r := c.r
	path := "/api/repl/jobdns?agent=" + url.QueryEscape(c.agent) + "&job=" + url.QueryEscape(c.id)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Entry *RpcoEntry `json:"entry"`
		}
		err := r.api.Get(ctx, path, &out)
		r.onUI(func() {
			if err == nil && out.Entry == nil {
				err = errors.New("Cannot read saved settings.")
			}
			if err != nil {
				done(err, RpcoEntry{})
				return
			}
			done(nil, *out.Entry)
		})
	}()
}

// fill is rpcoFill.
func (c *rpcoCtx) fill(e RpcoEntry) {
	c.plan, c.set = rpcoDefault(e), e.Settings
	p, s := c.plan, c.set
	c.dirty = false
	c.network.Value, c.storage.Value = p.Network, p.Storage
	addr := p.Address
	if addr == "" {
		addr = s.NewAddress
	}
	c.address.SetValue(addr)
	c.dns.Checked = s.Enabled
	c.dnsServer.SetValue(s.Server)
	host := s.HostName
	if host == "" {
		host = c.server
	}
	c.host.SetValue(host)
	c.zone.SetValue(s.Zone)
	c.old.SetValue(s.OldAddress)
	c.auto.Checked = s.Auto
	c.nameBox.Hidden = !c.live || c.linux
	tn := "Keep the new server's name"
	if c.targetName != "" {
		tn += " (" + c.targetName + ")"
	}
	c.name.Options[1] = ui.Option{Value: "target", Text: tn, Disabled: c.targetName == ""}
	c.name.Value = "source"
	if p.Name == "target" || p.Name == "new" {
		c.name.Value = p.Name
	}
	if p.Name == "new" {
		c.newName.SetValue(p.NewName)
	}
	c.save.Disabled = false
	if p.Target != "" && p.Target != c.target {
		c.say("The destination has changed. Verify the target before applying saved settings.", true)
	}
	c.sync()
	if c.post != nil {
		c.drawPost(VSSAnswer{})
	}
	c.inspect(false)
}

// sync is rpcoSync.
func (c *rpcoCtx) sync() {
	different := c.network.Value == "change"
	dns := different && c.dns.Checked
	c.changeBox.Hidden = !different
	c.dnsBox.Hidden = !dns
	switch {
	case !dns && c.set.Enabled:
		c.netNote.Text = "Saving will turn off the previous DNS plan and clear approval."
	case dns:
		c.netNote.Text = "DNS changes require approval after the job is saved."
	case different:
		c.netNote.Text = "Update DNS separately if required."
	default:
		c.netNote.Text = "No DNS changes will be scheduled."
	}
	nm := c.name.Value
	c.newNameF.Base().Hidden = nm != "new"
	if nm == "source" {
		c.nameNote.Text = "The moved server answers as the old server, so clients, shares and DNS keep working."
	} else {
		to := ""
		if nm == "target" && c.targetName != "" {
			to = " to " + c.targetName
		}
		c.nameNote.Text = "After the cutover, the moved server's checks offer Rename, which renames it" + to + " and restarts it once. Clients that used the old name need DNS or an alias."
	}
	st := c.storage.Value
	c.drives.Hidden = st == "later" || st == "skip"
	for _, row := range c.driveRows {
		row.Hidden = st != "custom"
	}
	c.r.relayout()
}

// inspect is rpcoInspect: the old and new server's volumes, read from the
// source agent and the target (POST /api/repl/vss inspect).
func (c *rpcoCtx) inspect(refresh bool) {
	if c.linux {
		c.auditNote.Text = "Windows shadow copies do not apply to Linux."
		return
	}
	c.auditNote.Text = "Reading volume settings..."
	if c.post != nil {
		c.post.verify.Disabled = true
	}
	target := c.target
	if c.editor != nil {
		target = ""
	}
	r := c.r
	body := map[string]any{"action": "inspect", "agent": c.agent, "server": c.server, "target": target, "refresh": refresh}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var d VSSAnswer
		err := r.api.Post(ctx, "/api/repl/vss", body, &d)
		r.onUI(func() {
			if c.closed {
				return
			}
			c.audit = &d
			switch {
			case err != nil:
				c.auditNote.Text = err.Error()
			case d.TargetError != "":
				c.auditNote.Text = d.TargetError
			case d.SourceNote != "":
				c.auditNote.Text = d.SourceNote
			case d.Source == nil:
				c.auditNote.Text = "Source details unavailable. Check again before applying."
			default:
				c.auditNote.Text = "Limits and schedules need confirmation on the replacement."
			}
			if c.post != nil {
				c.post.verify.Disabled = false
				c.drawPost(d)
				return
			}
			c.drawDrives(d)
		})
	}()
}

// drawDrives is rpcoDrives: each drive's snapshots, its old limit, the
// space on the target and, for Customize by drive, a limit and schedule.
func (c *rpcoCtx) drawDrives(d VSSAnswer) {
	var kids []ui.Widget
	c.driveGB, c.driveSched, c.driveRows = map[string]*ui.TextField{}, map[string]*ui.Checkbox{}, nil
	var vols []VSSVolPlan
	if d.Plan != nil {
		vols = d.Plan.Volumes
	}
	for _, v := range vols {
		k := v.key()
		if len(k) != 1 || k[0] < 'A' || k[0] > 'Z' || v.Source == nil {
			continue
		}
		s := v.Source
		var tags []string
		if s.Shadows.PersistentBackup > 0 || s.Shadows.FileShareBackup > 0 {
			tags = append(tags, "Backup snapshots")
		}
		if s.Shadows.AppRollback > 0 {
			tags = append(tags, "Application recovery")
		}
		if s.Shadows.Transient > 0 {
			tags = append(tags, "Temporary snapshots")
		}
		if s.Shadows.PreviousVersions > 0 {
			tags = append(tags, "Previous Versions history")
		}
		if s.Schedule != nil && s.Schedule.Enabled {
			tags = append(tags, "Scheduled Previous Versions")
		}
		if s.SVIFeatures.DFSR {
			tags = append(tags, "Check DFS Replication")
		}
		tagText := strings.Join(tags, " · ")
		if tagText == "" {
			tagText = "No active schedule detected"
		}
		cap := s.DiffArea
		info := "No source limit"
		switch {
		case cap != nil && cap.Unbounded:
			info = "Unlimited on source"
		case cap != nil && cap.MaxBytes > 0:
			info = "Old limit " + BytesShort(float64(cap.MaxBytes))
		}
		if cap != nil && cap.UsedBytes > 0 {
			info += " · " + BytesShort(float64(cap.UsedBytes)) + " used"
		}
		if v.Target != nil {
			info += " · " + BytesShort(float64(v.Target.FreeBytes)) + " free on target"
		}
		advice := "No change required."
		switch {
		case v.Target == nil:
			advice = "Verify available space after startup."
		case !safeCap(v, v.SuggestedCapBytes):
			advice = "Review capacity before selecting a limit."
		case v.Recommended:
			advice = "Suggested maximum " + BytesShort(float64(v.SuggestedCapBytes))
		}
		dr := c.plan.Drives[k]
		gb := formInput("Unchanged", 120)
		if dr.GB > 0 {
			gb.SetValue(strconv.FormatFloat(dr.GB, 'f', -1, 64))
		}
		gb.Label = "Maximum GB for " + k + ":"
		gb.OnChange = func(string) { c.dirty = true }
		schedText := "Create weekday copies at 7 AM and noon"
		if s.Schedule != nil && s.Schedule.Enabled {
			schedText = "Restore existing schedule"
		}
		sched := ui.NewCheckbox(schedText, dr.Schedule, func(bool) { c.dirty = true })
		c.driveGB[k], c.driveSched[k] = gb, sched
		gbF := wideField("Maximum GB", gb)
		gbRow := ui.HBox(12, gbF, sched)
		gbRow.Align = ui.AlignEnd
		c.driveRows = append(c.driveRows, gbRow)
		title := ui.Text(k+": "+tagText, 14, ui.WeightBold, ui.ToneText)
		title.Wrap = true
		row := ui.VBox(5, title, formHelp(info), formHelp(advice), gbRow)
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, BorderSides: ui.Sides(true, false, false, false), Border: rpcoLineCol, Padding: ui.Insets{Top: 9, Bottom: 8}}
		}
		kids = append(kids, row)
	}
	c.drives.Children = kids
	c.sync()
}

// doSave is rpcoSave.
func (c *rpcoCtx) doSave() {
	p, s := c.plan, c.set
	if c.post != nil {
		p.Checked = map[string]bool{}
		for k, cb := range c.post.ticks {
			p.Checked[k] = cb.Checked
		}
		c.persist(RpcoEntry{Settings: s, Plan: &p})
		return
	}
	s.NewAddress = ""
	p.Network = c.network.Value
	p.Storage = c.storage.Value
	if c.linux {
		p.Storage = "skip"
	}
	p.Target = c.target
	p.Address = strings.TrimSpace(c.address.Value)
	if c.live && !c.linux {
		p.Name = c.name.Value
		switch p.Name {
		case "target":
			p.NewName = c.targetName
		case "new":
			p.NewName = strings.ToUpper(strings.TrimSpace(c.newName.Value))
		}
		if p.Name == "source" {
			p.Name, p.NewName = "", ""
		} else if why := rpcoNameProblem(p.NewName); why != "" {
			c.say(why, true)
			return
		}
	}
	s.Enabled = p.Network == "change" && c.dns.Checked
	if p.Network == "change" {
		first := p.Address
		if i := strings.IndexAny(first, " /"); i >= 0 {
			first = first[:i]
		}
		if !validIPv4(strings.Split(first, ".")) {
			c.say("Enter a valid replacement IPv4 address.", true)
			return
		}
	}
	if s.Enabled {
		s.NewAddress = p.Address
		s.Server, s.HostName = strings.TrimSpace(c.dnsServer.Value), strings.TrimSpace(c.host.Value)
		s.Zone, s.OldAddress = strings.TrimSpace(c.zone.Value), strings.TrimSpace(c.old.Value)
		s.Auto = c.auto.Checked
		if s.Server == "" || s.HostName == "" || (s.Zone == "" && !strings.Contains(s.HostName, ".")) || !strings.ContainsAny(s.NewAddress, " /") {
			c.say("Enter a DNS server, full name or zone, and an address with its subnet mask.", true)
			return
		}
	}
	if p.Storage == "custom" {
		drives := map[string]RpcoDrive{}
		for k, v := range p.Drives {
			drives[k] = v
		}
		keys := make([]string, 0, len(c.driveGB))
		for k := range c.driveGB {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		valid := true
		for _, k := range keys {
			t := strings.TrimSpace(c.driveGB[k].Value)
			gb := 0.0
			if t != "" {
				n, err := strconv.ParseFloat(t, 64)
				if err != nil || n < 0.32 {
					valid = false
				}
				gb = n
			}
			drives[k] = RpcoDrive{GB: gb, Schedule: c.driveSched[k].Checked}
		}
		if !valid || len(drives) == 0 {
			c.say("Wait for drives to load and enter valid limits or choose another option.", true)
			return
		}
		p.Drives = drives
	}
	value := RpcoEntry{Settings: s, Plan: &p}
	if c.editor != nil {
		e := c.editor
		e.cutover = &value
		note := "Save the job to keep these cutover settings."
		if s.Enabled {
			note += " Preview and approve DNS after saving."
		}
		if e.job != nil {
			e.say(note, false)
		} else {
			e.coNote.Text = note
		}
		c.close()
		return
	}
	c.persist(value)
}

// persist saves the entry and closes (rpcoSave's last part).
func (c *rpcoCtx) persist(value RpcoEntry) {
	c.save.Disabled = true
	c.r.rpcoPersist(c.agent, c.id, value, func(err error, e RpcoEntry) {
		if c.closed {
			return
		}
		c.save.Disabled = false
		if err != nil {
			c.say(err.Error(), true)
			return
		}
		c.close()
		if c.post != nil {
			c.r.setNote("Checklist saved.", false)
			return
		}
		c.r.setNote("Cutover settings saved.", false)
		if e.Settings.Enabled && e.Settings.Approved == "" {
			c.r.openJobDNS(c.agent, c.id)
		}
	})
}

func validIPv4(oct []string) bool {
	if len(oct) != 4 {
		return false
	}
	for _, x := range oct {
		n, err := strconv.Atoi(x)
		if err != nil || len(x) == 0 || len(x) > 3 || n > 255 {
			return false
		}
	}
	return true
}

// rpcoPersist is rpcoPersist: POST /api/repl/jobdns save.
func (r *Replicate) rpcoPersist(agent, id string, v RpcoEntry, done func(error, RpcoEntry)) {
	// Encoded here: the settings can change while they are being sent.
	plan, _ := json.Marshal(v.Plan)
	set, _ := json.Marshal(v.Settings)
	body := map[string]any{"agent": agent, "job": id, "action": "save", "plan": json.RawMessage(plan), "settings": json.RawMessage(set)}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Entry *RpcoEntry `json:"entry"`
		}
		err := r.api.Post(ctx, "/api/repl/jobdns", body, &out)
		r.onUI(func() {
			if err == nil && (out.Entry == nil || out.Entry.Plan == nil) {
				err = errors.New("The console did not save the plan. Check the console version.")
			}
			if err != nil {
				done(err, RpcoEntry{})
				return
			}
			done(nil, *out.Entry)
		})
	}()
}

// openAdvanced is rpVssOpen: the Shadow Copies and Volume Features window
// for the job's server.
func (c *rpcoCtx) openAdvanced() {
	if c.dirty {
		c.say("Save your changes first, then reopen the advanced settings.", true)
		return
	}
	OpenVSSWindow(c.r.ctx, c.r.api, c.r.onUI, c.r.relayout, c.agent, c.server, c.target)
}

// openCutover is the editor's Cutover settings… (rpcoEditor) and, for a
// saved job, rpcoChangeOpen, whose settings are saved at once. A new
// destination is still a draft: its plan is never saved against the old
// target from here.
func (e *rpEditor) openCutover() {
	if e.job == nil {
		e.r.openCutoverSettings(e.agent, "", e)
		return
	}
	to := "local"
	if addr, _, _ := e.fields.Values(); !e.useLocal && !e.r.state.isLocal(addr) {
		to = vssHostOf(addr)
	}
	if e.cutover == nil && to == e.r.vssTarget(*e.job) {
		e.r.openCutoverSettings(e.agent, e.job.Spec.ID, nil)
		return
	}
	e.r.openCutoverSettings(e.agent, e.job.Spec.ID, e)
}
