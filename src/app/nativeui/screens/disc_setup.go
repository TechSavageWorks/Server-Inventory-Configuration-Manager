package screens

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	ui "serverinventory/src/app/nativeui"
)

// ServerSetup is Discovery > Servers > What to collect (#tabSetup): the
// output folder, the collection profile, the inventory categories by group,
// Optional configuration exports (a right-side drawer, rule 330), Allow
// sensitive exports, Prepare this package for a new server, and the pinned
// action bar with Save choices and Start collection. The choices are the
// scope of every read in the Server list (rdScope).
type ServerSetup struct {
	ui.Node
	api      API
	Post     func(func())
	Relayout func()
	// OpenTool shows the tool that holds a collection up.
	OpenTool func(tool string)
	// Started runs after a collection starts (switchTab collection).
	Started func()

	ctx           *ui.Ctx
	st            *CollState
	busy          bool // configurationBusy
	dirty, loaded bool

	inv, exp     map[string]bool
	sensitive    bool
	bundle       bool
	webContent   bool
	output       *ui.TextField
	browse       *ui.Button
	presets      map[string]*ui.Button
	profile      *ui.Chip
	prefStatus   *ui.Label
	revert       *ui.LinkButton
	search       *ui.TextField
	searchStatus *ui.Label
	noMatch      *ui.Label
	invCount     *ui.Label
	groups       []*catGroupW
	cards        map[string]*catCard
	expCards     map[string]*catCard
	eventDays    *ui.TextField
	expCount     *ui.Label
	aclTimeout   *ui.TextField
	sensCard     *optCard
	sensWarn     *ui.Label
	bundleCard   *optCard
	pass1, pass2 *ui.TextField
	webTick      *ui.Checkbox
	limit        *ui.TextField
	bundleWhy    *ui.Label
	lock         *vmNotice
	summary      *ui.Label
	hint         *ui.Label
	save         *ui.Button
	start        *ui.Button
	errLine      *ui.Label
}

// catDef is one category check (label.category-check).
type catDef struct{ Value, Title, Desc string }

// catGroups are #inventoryCategories' groups.
var catGroups = []struct {
	ID, Title string
	Cats      []catDef
}{
	{"platform", "Platform and operating system", []catDef{
		{"Hardware", "Hardware", "System, CPU, memory, firmware, devices, drivers"},
		{"OperatingSystem", "Operating system", "Windows build, activation, environment, boot baseline"},
		{"Storage", "Storage", "Disks, volumes, partitions, pools, iSCSI, MPIO"},
		{"Networking", "Networking", "IP, DNS client, gateways, routes, listeners, adapters"},
		{"Power", "Power / boot / recovery", "Power plans, pagefile, boot and Windows Recovery Environment"},
		{"TimeNTP", "Time / NTP", "W32Time configuration, peers and status"},
		{"WindowsFeaturesRoles", "Windows Features / Roles", "Installed roles, features and management components"},
		{"WindowsUpdate", "Windows Update / WSUS", "Hotfixes, packages, update configuration and WSUS metadata"},
	}},
	{"workloads", "Workloads and applications", []catDef{
		{"Services", "Services", "Accounts, binaries, startup, dependencies and recovery details"},
		{"ScheduledTasks", "Scheduled Tasks", "Tasks, principals, triggers, actions and state"},
		{"InstalledSoftware", "Installed software / ODBC", "Applications, components, application folders and data sources"},
		{"IIS", "IIS", "Sites, pools, bindings, applications, virtual directories"},
		{"SQLServer", "SQL Server", "Instances, databases, files, jobs, backups, ports, metadata"},
		{"HyperV", "Hyper-V", "Host, VMs, disks, switches, adapters and replication"},
		{"FailoverClustering", "Failover Clustering", "Nodes, groups, resources, networks, CSVs, dependencies"},
	}},
	{"identity", "Identity and network roles", []catDef{
		{"ActiveDirectory", "Active Directory", "Topology, FSMO, users, groups, OUs, sites, replication"},
		{"GroupPolicy", "Group Policy", "GPOs, links, permissions, inheritance, effective policy"},
		{"DNS", "DNS Server", "Zones, records, forwarders, scavenging, settings"},
		{"DHCP", "DHCP Server", "Scopes, leases, exclusions, reservations, policies, failover"},
		{"Certificates", "Certificates / AD CS", "Certificate metadata, stores and CA configuration without keys"},
		{"NPS", "NPS / RADIUS", "Policies, RADIUS clients and configuration summary"},
		{"RRAS", "RRAS / Routing", "Routing, VPN and RemoteAccess configuration when present"},
	}},
	{"files", "File, print and backup", []catDef{
		{"FileServices", "File services", "FSRM, advanced storage, NFS, file-service configuration"},
		{"SharesPermissions", "Shares and permissions", "SMB shares, share ACLs, NTFS roots and optional recursion"},
		{"SMB", "SMB configuration", "Server/client configuration, shares and protocol settings"},
		{"DFS", "DFS", "Namespaces, targets, replication groups and memberships"},
		{"PrintServices", "Print services", "Queues, drivers, ports and print-server configuration"},
		{"WindowsServerBackup", "Windows Server Backup", "Policy, schedule, status and available backup versions"},
	}},
	{"security", "Security, access and diagnostics", []catDef{
		{"Security", "Security configuration", "Local policy, audit, Defender, TLS, RDP and security metadata"},
		{"Firewall", "Firewall / IPsec", "Profiles, rules, filters and policy"},
		{"BitLocker", "BitLocker", "Volume encryption status without recovery keys"},
		{"LocalAccounts", "Local users / groups", "Accounts, groups, memberships and account policy"},
		{"RemoteManagement", "Remote management", "WinRM, PowerShell remoting and HTTP.sys configuration"},
		{"EventLogs", "Event-log summaries", "Recent Critical, Error and Warning events"},
	}},
}

// expCats are #exportCategories.
var expCats = []catDef{
	{"DHCP", "DHCP", "XML export and DHCP database backup"},
	{"DNS", "DNS", "Zone-file exports where supported"},
	{"GroupPolicy", "Group Policy", "Backup-GPO output and reports"},
	{"IIS", "IIS", "AppCmd configuration backup"},
	{"Firewall", "Firewall", "Importable Windows Firewall policy"},
	{"Certificates", "Public certificates", "Exports public .CER files only; never private keys or PFX passwords"},
	{"ScheduledTasks", "Scheduled Tasks", "Task definitions where supported"},
	{"SharesPermissions", "Share / NTFS ACLs", "Bounded recursive permission export with per-share progress and Skip"},
	{"PrintServices", "Print services", "PrintBRM migration export"},
	{"RRAS", "RRAS", "Routing reconstruction reference"},
	{"SQLServer", "SQL configuration", "Registry/configuration metadata only, not databases"},
	{"Registry", "Relevant registry exports", "Selected role and configuration registry branches"},
	{"NPS", "NPS full export", "Requires Sensitive exports below; may include RADIUS shared secrets"},
}

// coreCategories is the Core server profile.
var coreCategories = []string{"Hardware", "OperatingSystem", "Storage", "Networking", "WindowsFeaturesRoles", "Services", "InstalledSoftware", "WindowsUpdate", "LocalAccounts", "Security", "TimeNTP", "WindowsServerBackup"}

func allInv() []string {
	var out []string
	for _, g := range catGroups {
		for _, c := range g.Cats {
			out = append(out, c.Value)
		}
	}
	return out
}

// NewServerSetup builds the screen with every category ticked (the page's
// defaults) until the saved choices arrive.
func NewServerSetup(api API) *ServerSetup {
	s := &ServerSetup{api: api, inv: map[string]bool{}, exp: map[string]bool{}, webContent: true, cards: map[string]*catCard{}, expCards: map[string]*catCard{}, presets: map[string]*ui.Button{}}
	for _, v := range allInv() {
		s.inv[v] = true
	}
	for _, c := range expCats {
		s.exp[c.Value] = c.Value != "NPS"
	}
	s.errLine = discError()
	s.output = formInput("", 0)
	s.output.OnChange = func(string) { s.markDirty() }
	s.browse = ui.SecondaryButton("Browse", "", s.doBrowse)
	pathRow := ui.HBox(8, grow(s.output), s.browse)
	pathRow.Align = ui.AlignCenter
	outF := ui.VBox(6, ui.Text("Output parent directory", 12, ui.WeightSemibold, ui.ToneText), pathRow,
		formHelp("A timestamped inventory folder and ZIP archive will be created inside this directory."))

	for _, p := range [][2]string{{"maximum", "Maximum capture"}, {"inventory", "Inventory only"}, {"core", "Core server"}, {"clear", "Clear"}} {
		p := p
		s.presets[p[0]] = ui.SecondaryButton(p[1], "", func() { s.applyPreset(p[0]) })
		s.presets[p[0]].Pressed = &ui.ChipColors{Ink: ui.Hex("#1749a1"), Fill: ui.Hex("#eaf2ff"), Border: ui.Hex("#8eb4ed")}
	}
	profHead := ui.VBox(3, ui.Text("Collection profile", 12, ui.WeightSemibold, ui.ToneText), formHelp("Maximum includes safe exports. Inventory only skips exports. Core covers common server essentials."))
	profRow := ui.HBox(12, profHead, s.presets["maximum"], s.presets["inventory"], s.presets["core"], s.presets["clear"], ui.Spacer())
	profRow.Align, profRow.Wrap = ui.AlignCenter, true
	s.profile = ui.NewChip("Maximum capture", ui.ChipActive)
	// .profile-chip has no edge.
	s.profile.Colors = ui.ChipColors{Ink: ui.Hex("#1749a1"), Fill: ui.Hex("#eaf2ff"), Border: ui.Transparent}
	s.profile.Weight, s.profile.Radius, s.profile.PadX, s.profile.PadY = ui.WeightBold, 6, 5.3, 1.8
	chip := s.profile
	s.prefStatus = formHelp("Choices are saved when collection starts, or with Save choices.")
	s.revert = ui.NewLinkButton("Revert to saved", s.revertChoices)
	s.revert.Hidden = true
	sumRow := ui.HBox(8, chip, s.prefStatus, s.revert, ui.Spacer())
	sumRow.Align = ui.AlignCenter

	s.search = formInput("Search names or descriptions, such as DNS or backup", 0)
	s.search.OnChange = func(string) { s.filter(); s.relayout() }
	clear := ui.SecondaryButton("Clear search", "", func() { s.search.SetValue(""); s.filter(); s.relayout() })
	s.searchStatus = formHelp("")
	searchRow := ui.HBox(8, ui.Text("Find a category", 12, ui.WeightNormal, ui.ToneMuted), grow(s.search), clear, s.searchStatus)
	searchRow.Align = ui.AlignCenter
	s.noMatch = formHelp("No matching categories. Clear the search to see all choices.")
	s.noMatch.Hidden = true

	s.invCount = mutedVar(ui.Text("0 selected", 12, ui.WeightBold, ui.ToneMuted))
	invHead := ui.HBox(12, ui.VBox(4, ui.Text("Inventory categories", 15, ui.WeightBold, ui.ToneText),
		formHelp("Select the information to query. Unsupported roles or cmdlets are skipped or collected through legacy fallbacks where practical.")), ui.Spacer(), s.invCount)
	inv := ui.VBox(14, invHead)
	inv.GapFn = func(x *ui.Ctx, _ ui.Widget) float64 { return 16 * x.Sp() }
	for _, g := range catGroups {
		gw := s.newGroup(g.ID, g.Title, g.Cats)
		s.groups = append(s.groups, gw)
		inv.Children = append(inv.Children, gw)
	}
	s.eventDays = formInput("", 65)
	s.eventDays.SetValue("30")
	s.eventDays.OnChange = func(string) { s.markDirty() }
	days := ui.HBox(6, formHelp("Event history window"), s.eventDays, formHelp("days"), ui.Spacer())
	days.Align = ui.AlignCenter
	inv.Children = append(inv.Children, days)
	invPanel := scopePanel(inv, false)

	s.expCount = mutedVar(ui.Text("0 selected", 12, ui.WeightBold, ui.ToneMuted))
	expOpen := ui.SecondaryButton("Choose exports…", "", s.openExports)
	expHead := ui.HBox(12, ui.VBox(4, ui.Text("Optional configuration exports", 15, ui.WeightBold, ui.ToneText),
		formHelp("These are separate from inventory. They create supported configuration exports or restoration references when the role is present. No restore operation runs automatically.")), ui.Spacer(), s.expCount, expOpen)
	expHead.Align = ui.AlignCenter
	expPanel := scopePanel(expHead, true)
	for _, c := range expCats {
		c := c
		card := newCatCard(c, func(on bool) { s.setExp(c.Value, on) })
		card.sensitive = c.Value == "NPS"
		s.expCards[c.Value] = card
	}
	s.aclTimeout = formInput("", 80)
	s.aclTimeout.SetValue("120")
	s.aclTimeout.OnChange = func(string) { s.markDirty() }

	s.sensCard = newOptCard("Allow sensitive exports", "Required for explicitly selected exports that can contain reusable secrets, such as a complete NPS configuration. Passwords, private certificate keys, DPAPI secrets and SQL credentials are never automatically collected.", func(on bool) {
		s.sensitive = on
		s.sync()
		s.markDirty()
	})
	s.sensWarn = ui.Text("", 11.5, ui.WeightNormal, ui.ToneText)
	s.sensWarn.Wrap = true
	s.sensWarn.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
	warn := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 11, Right: 12, Bottom: 11, Left: 12}}
	warn.Children = []ui.Widget{s.sensWarn}

	s.pass1 = formInput("", 0)
	s.pass1.Password = true
	s.pass2 = formInput("", 0)
	s.pass2.Password = true
	s.pass1.OnChange = func(string) { s.sync(); s.relayout() }
	s.pass2.OnChange = s.pass1.OnChange
	s.webTick = &ui.Checkbox{Text: "Include website files, up to", Checked: true, OnChange: func(on bool) { s.webContent = on; s.sync(); s.markDirty() }}
	s.webTick.Focusable, s.webTick.Cursor = true, ui.CursorHand
	s.limit = formInput("", 64)
	s.limit.SetValue("10")
	s.limit.OnChange = func(string) { s.sync(); s.markDirty() }
	p1, p2 := formField("Passphrase (at least 12 characters)", s.pass1), formField("Type it again", s.pass2)
	p1.Base().MinW, p2.Base().MinW = 220, 220
	p1.Base().Grow, p2.Base().Grow = 1, 1
	web := ui.HBox(6, s.webTick, s.limit, formHelp("GB"))
	web.Align = ui.AlignCenter
	fields := ui.HBox(12, p1, p2, web)
	fields.Align, fields.Wrap = ui.AlignEnd, true
	s.bundleWhy = mutedVar(ui.Text("", 11.5, ui.WeightNormal, ui.ToneMuted))
	s.bundleWhy.Wrap = true
	s.bundleCard = newOptCard("Prepare this package for a new server", "Adds a migration bundle, so Restore on a different server can rebuild this one's roles working: roles and features, local users and groups, file shares, scheduled tasks, certificates with their private keys, IIS with its passwords, HTTPS bindings and website files. Certificates and passwords are encrypted with a passphrase you choose. The app never saves it, so keep it with your migration notes. Needs administrator rights.", func(on bool) {
		s.bundle = on
		s.sync()
		s.markDirty()
	})
	s.bundleCard.extra = []ui.Widget{fields, s.bundleWhy}

	s.lock = vmBusyNotice(false)

	body := ui.VBox(14, outF, profRow, sumRow, searchRow, s.noMatch, invPanel, expPanel, s.sensCard, warn, s.bundleCard)
	sc := ui.NewScroll(body)
	sc.Gutter = true

	s.summary = ui.Text("", 12, ui.WeightSemibold, ui.ToneText)
	s.hint = formHelp("Selections are recorded in the report.")
	s.save = ui.SecondaryButton("Save choices", "", s.saveChoices)
	s.start = ui.PrimaryButton("Start collection", s.StartCollection)
	bar := ui.HBox(8, grow(ui.VBox(2, s.summary, s.hint)), s.save, s.start)
	bar.Align = ui.AlignCenter
	bar.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e7ecf2"), ui.TwinFill), BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 10}}
	}
	card := ui.NewToolCard("What to collect", s.openAbout, s.errLine, sc, s.lock, bar)
	card.Grow = 1
	s.Children = []ui.Widget{card}
	s.Grow = 1
	s.sync()
	return s
}

// scopePanel is .scope-panel: a 14 px rounded box, dashed for the exports.
func scopePanel(w ui.Widget, dashed bool) ui.Widget {
	b := ui.VBox(0, w)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Border: x.Theme.Line, BorderW: 1, Radius: 14, Padding: ui.Uniform(14)}
	}
	_ = dashed
	return b
}

func (s *ServerSetup) onUI(fn func()) {
	if s.Post != nil {
		s.Post(fn)
	} else {
		fn()
	}
}

func (s *ServerSetup) relayout() {
	if s.Relayout != nil {
		s.Relayout()
	} else if s.ctx != nil && s.ctx.UI != nil {
		s.ctx.UI.Layout()
	}
}

// Start and Stop are the view's: the state is read by Servers.
func (s *ServerSetup) Start() {}
func (s *ServerSetup) Stop()  {}

// SetState is renderState's part for this view: the saved choices once,
// the lock, the bundle's administrator check.
func (s *ServerSetup) SetState(st *CollState) {
	s.st = st
	if !s.loaded {
		s.loaded = true
		if !s.dirty {
			if st.CollectionPreferences != nil {
				s.applySaved(st.CollectionPreferences.Options)
				s.prefStatus.Text = "Saved choices restored"
			} else {
				s.output.SetValue(st.DefaultOutputRoot)
			}
			s.dirty = false
		}
	}
	s.sync()
}

func (s *ServerSetup) saved() *CollOptions {
	if s.st != nil && s.st.CollectionPreferences != nil {
		return &s.st.CollectionPreferences.Options
	}
	return nil
}

// applySaved is applySavedOptions.
func (s *ServerSetup) applySaved(o CollOptions) {
	s.inv, s.exp = map[string]bool{}, map[string]bool{}
	for _, v := range o.InventoryCategories {
		s.inv[v] = true
	}
	for _, v := range o.ExportCategories {
		if v != "NPS" {
			s.exp[v] = true
		}
	}
	if o.OutputRoot != "" {
		s.output.SetValue(o.OutputRoot)
	}
	d := o.EventLogDays
	if d == 0 {
		d = 30
	}
	t := o.AclExportTimeoutSeconds
	if t == 0 {
		t = 120
	}
	s.eventDays.SetValue(strconv.Itoa(d))
	s.aclTimeout.SetValue(strconv.Itoa(t))
	s.sensitive, s.bundle = false, false
	s.sync()
}

func (s *ServerSetup) markDirty() {
	s.dirty = true
	s.prefStatus.Text = "Unsaved choices"
	s.sync()
	s.relayout()
}

func (s *ServerSetup) revertChoices() {
	o := s.saved()
	if o == nil || s.busy || s.running() {
		return
	}
	s.applySaved(*o)
	s.dirty = false
	s.prefStatus.Text = "Saved choices restored"
	discSay(s.errLine, "")
	s.sync()
	s.relayout()
}

func (s *ServerSetup) running() bool { return s.st != nil && s.st.Running }

// Busy is #startButton's disabled state (the Server list's This server Read).
func (s *ServerSetup) Busy() bool { return s.busy || s.running() || s.lockWhy() != "" }

// lockWhy is what holds a collection up, or nothing.
func (s *ServerSetup) lockWhy() string { why, _, _ := s.lockedBy(); return why }

// lockedBy is busyWhy({skip:['collection','plan','read']}) from the state:
// the reason, what its button says and the tool that shows it.
func (s *ServerSetup) lockedBy() (why, label, tool string) {
	if s.st == nil || s.st.Running {
		return "", "", ""
	}
	switch {
	case s.st.Restore.Status == "running":
		return "A restore is running.", "Open Restore", "restore"
	case s.st.Migrate.Running:
		return "A file share migration step is running.", "Open Move file shares", "shares"
	case s.st.Convert.Running:
		return "A disk conversion is running.", "Open Convert disk images", "convert"
	case s.st.VMware.Running && !vmReadAction[s.st.VMware.Action]:
		return "Another step is running: " + vmBusyName(s.st.VMware.Action) + ".", "Open it", vmActionTool(s.st.VMware.Action)
	}
	return "", "", ""
}

// vmReadAction are the VMware actions a Discovery read runs (vmReadActions).
var vmReadAction = map[string]bool{"inventory": true, "connect": true, "read": true, "hostread": true}

func (s *ServerSetup) values(set map[string]bool, order []string) []string {
	var out []string
	for _, v := range order {
		if set[v] {
			out = append(out, v)
		}
	}
	return out
}

func expOrder() []string {
	var out []string
	for _, c := range expCats {
		out = append(out, c.Value)
	}
	return out
}

// choices is choices().
func (s *ServerSetup) choices() CollOptions {
	inv := s.values(s.inv, allInv())
	days, err := strconv.Atoi(strings.TrimSpace(s.eventDays.Value))
	if !contains(inv, "EventLogs") && (err != nil || days < 1 || days > 365) {
		days = 30
	} else if err != nil {
		days = -1
	}
	acl, err := strconv.Atoi(strings.TrimSpace(s.aclTimeout.Value))
	if err != nil {
		acl = -1
	}
	lim, err := strconv.Atoi(strings.TrimSpace(s.limit.Value))
	if err != nil {
		lim = -1
	}
	return CollOptions{OutputRoot: strings.TrimSpace(s.output.Value), InventoryCategories: inv, ExportCategories: s.values(s.exp, expOrder()), EventLogDays: days,
		AclExportTimeoutSeconds: acl, IncludeSensitive: s.sensitive, MigrationBundle: s.bundle, BundleWebContent: s.webContent, BundleContentLimitGB: lim}
}

var absPath = regexp.MustCompile(`^(?:[a-zA-Z]:[\\/]|\\\\[^\\]+\\[^\\]+)`)

// validate is validateChoices: the choices, or what is wrong.
func (s *ServerSetup) validate() (*CollOptions, string) {
	v := s.choices()
	switch {
	case !absPath.MatchString(v.OutputRoot):
		return nil, `Choose an absolute output folder, such as C:\Reports or \\server\share.`
	case len(v.InventoryCategories) == 0:
		return nil, "Select at least one inventory category."
	case v.EventLogDays < 1 || v.EventLogDays > 365:
		return nil, "Event history must be a whole number from 1 to 365 days."
	case v.AclExportTimeoutSeconds < 30 || v.AclExportTimeoutSeconds > 3600:
		return nil, "Recursive ACL export timeout must be a whole number from 30 to 3600 seconds per share."
	case contains(v.ExportCategories, "NPS") && !v.IncludeSensitive:
		return nil, "Enable Allow sensitive exports for NPS full export, or deselect that export."
	case v.MigrationBundle && v.BundleWebContent && (v.BundleContentLimitGB < 1 || v.BundleContentLimitGB > 2048):
		return nil, "The website files limit must be a whole number from 1 to 2048 GB."
	}
	return &v, ""
}

// Scope is rdScope: the categories a read of another server uses; NPS is
// never sent.
func (s *ServerSetup) Scope() (map[string]any, string) {
	c := s.choices()
	if len(c.InventoryCategories) == 0 {
		return nil, "Choose at least one inventory category in What to collect first."
	}
	var exp []string
	for _, x := range c.ExportCategories {
		if x != "NPS" {
			exp = append(exp, x)
		}
	}
	if exp == nil {
		exp = []string{}
	}
	return map[string]any{"inventoryCategories": c.InventoryCategories, "exportCategories": exp, "eventLogDays": c.EventLogDays, "aclExportTimeoutSeconds": c.AclExportTimeoutSeconds}, ""
}

// Summary is #selectionSummary.
func (s *ServerSetup) Summary() string {
	c := s.choices()
	return fmt.Sprintf("%d inventory categories / %d configuration exports", len(c.InventoryCategories), len(c.ExportCategories))
}

// Output is #outputPath.
func (s *ServerSetup) Output() string { return strings.TrimSpace(s.output.Value) }

// profileLabel is profileLabel.
func profileLabel(inv, exp []string) string {
	all := len(allInv())
	switch {
	case len(inv) == 0 && len(exp) == 0:
		return "No categories"
	case len(inv) == all && len(exp) == 0:
		return "Inventory only"
	case len(inv) == all && len(exp) == 12 && !contains(exp, "NPS"):
		return "Maximum capture"
	}
	if len(exp) == 0 && len(inv) == len(coreCategories) {
		ok := true
		for _, c := range coreCategories {
			if !contains(inv, c) {
				ok = false
			}
		}
		if ok {
			return "Core server"
		}
	}
	return "Custom scope"
}

// sync is syncCategoryState, syncBundleCard, syncGroups and setConfigDisabled.
func (s *ServerSetup) sync() {
	for v, on := range s.exp {
		if on && v != "NPS" {
			if _, ok := s.cards[v]; ok {
				s.inv[v] = true
			}
		}
	}
	if s.exp["NPS"] {
		s.inv["NPS"] = true
	}
	c := s.choices()
	prof := profileLabel(c.InventoryCategories, c.ExportCategories)
	s.profile.Text = prof
	for k, b := range s.presets {
		label := map[string]string{"maximum": "Maximum capture", "inventory": "Inventory only", "core": "Core server", "clear": "No categories"}[k]
		b.Selected = prof == label
	}
	s.summary.Text = s.Summary()
	if contains(c.ExportCategories, "SharesPermissions") {
		s.hint.Text = "Recursive permission exports can take longer on large shares."
	} else {
		s.hint.Text = "HTML, Word, text summary and a ZIP package are generated."
	}
	s.invCount.Text = fmt.Sprintf("%d selected", len(c.InventoryCategories))
	s.expCount.Text = fmt.Sprintf("%d selected", len(c.ExportCategories))
	for v, card := range s.cards {
		card.On, card.export = s.inv[v], s.exp[v]
	}
	for v, card := range s.expCards {
		card.On = s.exp[v]
	}
	for _, g := range s.groups {
		g.sync(s.inv)
	}
	s.sensCard.On = s.sensitive
	if s.sensitive {
		s.sensWarn.Text = "Sensitive exports allowed. Only explicitly selected sensitive export modules will use this permission. Protect the resulting package accordingly."
	} else {
		s.sensWarn.Text = "Sensitive exports are disabled. Normal inventory and safe configuration exports do not require this option."
	}
	locked := s.busy || s.running() || s.lockWhy() != ""
	s.eventDays.Disabled = !s.inv["EventLogs"] || locked
	s.eventDays.Tooltip = ""
	if !s.inv["EventLogs"] {
		s.eventDays.Tooltip = "Select Event-log summaries to change the history window."
	}
	s.bundleCard.On = s.bundle
	s.pass1.Disabled, s.pass2.Disabled, s.webTick.Disabled = !s.bundle || locked, !s.bundle || locked, !s.bundle || locked
	s.webTick.Checked = s.webContent
	s.limit.Disabled = !s.bundle || locked || !s.webContent
	why := s.bundleProblem()
	s.bundleWhy.Text, s.bundleWhy.Hidden = "", !s.bundle
	if s.bundle {
		s.bundleWhy.Text = why
		if why == "" {
			s.bundleWhy.Text = "The passphrase is ready. You will need it on the new server."
		}
	}
	s.bundleWhy.Tone = ui.ToneMuted
	if why != "" {
		s.bundleWhy.Tone = ui.ToneWarn
	}
	// The lock (setConfigDisabled).
	lw, label, tool := s.lockedBy()
	if lw != "" {
		lw += " Collection is available again when it finishes."
	}
	s.lock.show(lw, label, tool, s.OpenTool)
	for _, w := range []*ui.Button{s.browse, s.save, s.start, s.presets["maximum"], s.presets["inventory"], s.presets["core"], s.presets["clear"]} {
		w.Disabled = locked
	}
	s.output.Disabled, s.search.Disabled, s.aclTimeout.Disabled = locked, locked, locked
	for _, c := range s.cards {
		c.Disabled = locked
	}
	for _, c := range s.expCards {
		c.Disabled = locked
	}
	for _, g := range s.groups {
		g.toggle.Disabled = locked
	}
	s.sensCard.Disabled, s.bundleCard.Disabled = locked, locked
	s.revert.Hidden = !(s.dirty && s.saved() != nil)
}

// bundleProblem is bundleProblem.
func (s *ServerSetup) bundleProblem() string {
	if !s.bundle {
		return ""
	}
	p, c := s.pass1.Value, s.pass2.Value
	switch {
	case s.st != nil && !s.st.IsAdministrator:
		return "Run the application as administrator to prepare a package for a new server."
	case len(s.values(s.exp, expOrder())) == 0:
		return "Select the configuration exports to restore under Optional configuration exports; the bundle adds to them."
	case utf8.RuneCountInString(p) < 12:
		return "Type a passphrase of at least 12 characters."
	case strings.ContainsAny(p, "\r\n"):
		return "The passphrase cannot contain line breaks."
	case p != c:
		return "The two passphrase entries do not match."
	}
	return ""
}

// applyPreset is applyPreset.
func (s *ServerSetup) applyPreset(name string) {
	s.inv, s.exp = map[string]bool{}, map[string]bool{}
	for _, v := range allInv() {
		s.inv[v] = name == "maximum" || name == "inventory" || name == "core" && contains(coreCategories, v)
	}
	for _, c := range expCats {
		s.exp[c.Value] = name == "maximum" && c.Value != "NPS"
	}
	s.sensitive = false
	s.markDirty()
}

func (s *ServerSetup) setInv(v string, on bool) {
	s.inv[v] = on
	if !on {
		s.exp[v] = false
	}
	s.markDirty()
}

func (s *ServerSetup) setExp(v string, on bool) {
	s.exp[v] = on
	s.markDirty()
}

// toggleGroup is toggleGroup.
func (s *ServerSetup) toggleGroup(cats []catDef) {
	if s.busy || s.running() {
		return
	}
	all := true
	for _, c := range cats {
		if !s.inv[c.Value] {
			all = false
		}
	}
	for _, c := range cats {
		s.inv[c.Value] = !all
		if all {
			s.exp[c.Value] = false
		}
	}
	s.markDirty()
}

// filter is filterScope: cards and groups that match the search.
func (s *ServerSetup) filter() {
	q := strings.ToLower(strings.TrimSpace(s.search.Value))
	n := 0
	match := func(c *catCard) bool {
		return q == "" || strings.Contains(strings.ToLower(c.def.Title+" "+c.def.Desc), q)
	}
	for _, g := range s.groups {
		any := false
		for _, c := range g.cards {
			c.Hidden = !match(c)
			if !c.Hidden {
				any = true
				n++
			}
		}
		g.Hidden = !any
	}
	for _, c := range s.expCards {
		c.Hidden = !match(c)
		if !c.Hidden {
			n++
		}
	}
	s.searchStatus.Text = ""
	if q != "" {
		s.searchStatus.Text = fmt.Sprintf("%d matching choices", n)
		if n == 1 {
			s.searchStatus.Text = "1 matching choice"
		}
	}
	s.noMatch.Hidden = n > 0
}

// openExports is Optional configuration exports, opened as a drawer.
func (s *ServerSetup) openExports() {
	if s.ctx == nil {
		return
	}
	var kids []ui.Widget
	for _, c := range expCats {
		kids = append(kids, s.expCards[c.Value])
	}
	grid := newDxGrid(220, 9, 9, kids...)
	grid.Cols = func(float64) int { return 2 }
	acl := ui.HBox(6, formHelp("Recursive ACL export limit per share"), s.aclTimeout, formHelp("seconds"), ui.Spacer())
	acl.Align = ui.AlignCenter
	body := ui.VBox(12, formHelp("These are separate from inventory. They create supported configuration exports or restoration references when the role is present. No restore operation runs automatically."),
		grid, acl, formHelp("Default: 2 minutes per share. Timed-out or skipped permission exports are marked incomplete; other inventory continues. Increase only when you need longer exports (30–3600 seconds)."))
	done := ui.PrimaryButton("Done", nil)
	d := ui.NewDrawer("Optional configuration exports", body, done)
	d.Width = ui.DrawerWide
	done.OnClick = d.Open(s.ctx)
}

func (s *ServerSetup) doBrowse() {
	s.browse.Disabled = true
	go func() {
		var out struct {
			Path string `json:"path"`
		}
		err := discPost(s.api, "/api/browse", map[string]any{}, &out)
		s.onUI(func() {
			s.browse.Disabled = false
			if err != nil {
				discSay(s.errLine, err.Error())
			} else if out.Path != "" {
				s.output.SetValue(out.Path)
				s.markDirty()
			}
			s.relayout()
		})
	}()
}

// saveChoices is saveChoices: POST /api/preferences.
func (s *ServerSetup) saveChoices() {
	if s.busy {
		return
	}
	v, bad := s.validate()
	if bad != "" {
		discSay(s.errLine, bad)
		s.relayout()
		return
	}
	s.busy = true
	s.sync()
	go func() {
		err := discPost(s.api, "/api/preferences", v, nil)
		s.onUI(func() {
			s.busy = false
			if err != nil {
				discSay(s.errLine, err.Error())
			} else {
				discSay(s.errLine, "")
				s.dirty = false
				s.prefStatus.Text = "Choices saved for next time"
			}
			s.sync()
			s.relayout()
		})
	}()
}

// StartCollection is startCollection: POST /api/start with the choices, after the
// sensitive exports warning when they are allowed.
func (s *ServerSetup) StartCollection() {
	if s.busy || s.start.Disabled {
		return
	}
	v, bad := s.validate()
	if bad != "" {
		discSay(s.errLine, bad)
		s.relayout()
		return
	}
	body := map[string]any{}
	discJSON(mustJSON(v), &body)
	if v.MigrationBundle {
		if bp := s.bundleProblem(); bp != "" {
			discSay(s.errLine, bp)
			if s.ctx != nil {
				s.ctx.Focus(s.pass1)
			}
			s.relayout()
			return
		}
		body["bundlePassphrase"], body["bundlePassphraseConfirm"] = s.pass1.Value, s.pass2.Value
	}
	run := func() {
		s.busy = true
		s.sync()
		s.relayout()
		go func() {
			var out struct {
				PreferencesSaved *bool `json:"preferencesSaved"`
			}
			err := discPost(s.api, "/api/start", body, &out)
			s.onUI(func() {
				s.busy = false
				if err != nil {
					discSay(s.errLine, err.Error())
					s.sync()
					s.relayout()
					return
				}
				s.pass1.SetValue("")
				s.pass2.SetValue("")
				s.dirty = false
				if s.st != nil {
					s.st.Running = true
				}
				if out.PreferencesSaved != nil && !*out.PreferencesSaved {
					discSay(s.errLine, "Collection started, but choices could not be saved for next time.")
				} else {
					discSay(s.errLine, "")
					s.prefStatus.Text = "Choices saved for next time"
				}
				s.sync()
				if s.Started != nil {
					s.Started()
				}
				s.relayout()
			})
		}()
	}
	if v.IncludeSensitive {
		askAlways(s.ctx, "Allow sensitive exports?", "Sensitive role exports can contain reusable secrets. Continue only if the output location is appropriately protected.", "Start collection", run)
		return
	}
	run()
}

// Reset is resetInterface's start: a new inventory shows What to collect.
func (s *ServerSetup) Reset() {}

// askAlways is the page's window.confirm in the app's own dialog.
func askAlways(x *ui.Ctx, title, text, button string, fn func()) {
	if x == nil {
		fn()
		return
	}
	var dlg *ui.Dialog
	goB := ui.PrimaryButton(button, func() { dlg.Close(); fn() })
	cancel := ui.SecondaryButton("Cancel", "", func() { dlg.Close() })
	dlg = ui.NewDialog(title, ui.VBox(10, formHelp(text)), cancel, goB)
	dlg.Width = 520
	dlg.Show(x)
}

func (s *ServerSetup) openAbout() {
	if s.ctx == nil {
		return
	}
	closeBtn := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("About What to collect", aboutBox("server",
		discHelp("The categories read from every server in Servers. Choose a profile, then adjust individual categories. Your last saved choices are restored when you reopen the application.")), closeBtn)
	closeBtn.OnClick = d.Open(s.ctx)
}

func (s *ServerSetup) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (s *ServerSetup) Layout(x *ui.Ctx, rc ui.Rect) {
	s.ctx = x
	s.Bounds = rc
	s.Children[0].Layout(x, rc)
}

func (s *ServerSetup) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &s.Node) }

func (s *ServerSetup) Event(*ui.Ctx, *ui.Event) bool { return false }

// catGroupW is .category-group: the uppercase title, "n of m selected",
// Select all or Clear group, and the cards in three columns.
type catGroupW struct {
	ui.Box
	count  *ui.Label
	toggle *ui.LinkButton
	cards  []*catCard
}

func (s *ServerSetup) newGroup(id, title string, cats []catDef) *catGroupW {
	g := &catGroupW{}
	t := ui.Text(title, 12, ui.WeightBold, ui.ToneText)
	t.Upper, t.Spacing = true, 0.48
	t.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#45526a"), ui.TwinText) }
	g.count = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	g.toggle = ui.NewLinkButton("Select all", func() { s.toggleGroup(cats) })
	head := ui.HBox(10, t, g.count, ui.Spacer(), g.toggle)
	head.Align = ui.AlignCenter
	head.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e3e8ef"), ui.TwinFill), BorderSides: ui.Sides(false, false, true, false), Padding: ui.Insets{Bottom: 6}}
	}
	var kids []ui.Widget
	for _, c := range cats {
		c := c
		card := newCatCard(c, func(on bool) { s.setInv(c.Value, on) })
		s.cards[c.Value] = card
		g.cards = append(g.cards, card)
		kids = append(kids, card)
	}
	grid := newDxGrid(300, 9, 9, kids...)
	grid.Cols, grid.SpGap = catCols, 8
	g.Box = *ui.VBox(8, head, grid)
	g.GapFn = func(x *ui.Ctx, _ ui.Widget) float64 { return 8 * x.Sp() }
	g.ID = id
	return g
}

func (g *catGroupW) sync(inv map[string]bool) {
	on := 0
	for _, c := range g.cards {
		if inv[c.def.Value] {
			on++
		}
	}
	g.count.Text = fmt.Sprintf("%d of %d selected", on, len(g.cards))
	g.toggle.Text = "Select all"
	if on == len(g.cards) {
		g.toggle.Text = "Clear group"
	}
}

// catCols is .category-grid's columns: 3, 4 from 1800 px, 5 from 2300 px,
// 2 up to 1100 px and 1 up to 720 px.
func catCols(w float64) int {
	switch {
	case w <= 720:
		return 1
	case w <= 1100:
		return 2
	case w >= 2300:
		return 5
	case w >= 1800:
		return 4
	}
	return 3
}

// catCard is label.category-check: a tick box, the bold name (with a
// "+ export" badge when its export is chosen too) and the muted line; the
// whole card toggles, and a ticked card is accent-tinted.
type catCard struct {
	ui.Node
	def       catDef
	On        bool
	export    bool
	sensitive bool
	OnToggle  func(on bool)
	press     bool
}

func newCatCard(d catDef, on func(bool)) *catCard {
	c := &catCard{def: d, OnToggle: on}
	c.Focusable, c.Cursor, c.Label = true, ui.CursorHand, d.Title
	return c
}

func (c *catCard) fonts(x *ui.Ctx) (ui.Font, ui.Font) {
	return x.Theme.SansFont(x.FzSize(13, 10.5), 700), x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
}

// place is the card's text: its left edge from the card's, the top of the
// title and of the first line under it, and the height of one such line.
func (c *catCard) place(x *ui.Ctx) (left, top, desc, line float64) {
	f, sf := c.fonts(x)
	pad := 1 + 12*x.Sp()
	return pad + 4 + 16 + 3 + 10*x.Sp(), pad, pad + f.Size*1.25 + 2, sf.Size * 1.35
}

func (c *catCard) descLines(x *ui.Ctx, w float64) []string {
	_, sf := c.fonts(x)
	left, pad, _, _ := c.place(x)
	return wrapWords(x, sf, c.def.Desc, w-left-pad)
}

func (c *catCard) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	_, pad, desc, line := c.place(x)
	return ui.Size{W: avail.W, H: math.Ceil(desc + float64(len(c.descLines(x, avail.W)))*line + pad)}
}

func (c *catCard) Layout(_ *ui.Ctx, r ui.Rect) { c.Bounds = r }

func (c *catCard) Paint(x *ui.Ctx, cv ui.Canvas) {
	t := x.Theme
	r := c.Bounds
	fill, line := t.Surface, t.Themed(ui.Hex("#dbe3ed"), ui.TwinFill)
	if c.sensitive {
		line = t.Themed(ui.Hex("#f2dcae"), ui.TwinFill)
	}
	if c.On {
		fill, line = t.Themed(ui.Hex("#eff6ff"), ui.TwinFill), t.Themed(ui.Hex("#a6c3f1"), ui.TwinFill)
	}
	cv.FillRoundRect(r, 10, fill)
	cv.StrokeRoundRect(r, 10, 1, line)
	left, pad, desc, lineH := c.place(x)
	box := ui.Rect{X: r.X + pad + 4, Y: r.Y + math.Round(pad+2), W: 16, H: 16}
	ui.PaintTickBox(x, cv, box, c.On, c.Disabled)
	f, sf := c.fonts(x)
	tx := r.X + left
	ink := t.Themed(ui.Hex("#1b2333"), ui.TwinText)
	if c.Disabled {
		ink = t.Ink2
	}
	title := ui.Rect{X: tx, Y: r.Y + pad, W: r.W, H: f.Size * 1.25}
	ui.TextCentered(cv, f, ink, tx, title, c.def.Title)
	if c.export {
		bx := tx + cv.MeasureText(f, c.def.Title).W + 6
		bf := t.SansFont(10.5, ui.WeightSemibold)
		bw := cv.MeasureText(bf, "+ export").W + 10
		bh := math.Max(13, 16*x.Fz())
		br := ui.Rect{X: bx, Y: title.Y + (title.H-bh)/2, W: bw, H: bh}
		cv.FillRoundRect(br, bh/2, t.Themed(ui.Hex("#dce8fd"), ui.TwinFill))
		ui.TextCentered(cv, bf, t.Themed(ui.Hex("#1749a1"), ui.TwinText), bx+5, br, "+ export")
	}
	y := r.Y + desc
	for _, l := range c.descLines(x, r.W) {
		ui.TextCentered(cv, sf, t.Themed(ui.Hex("#596b80"), ui.TwinText), tx, ui.Rect{X: tx, Y: y, W: r.W, H: lineH}, l)
		y += lineH
	}
	if x.FocusVisible(c) {
		cv.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 12, 2, t.Primary)
	}
}

func (c *catCard) flip(x *ui.Ctx) {
	if c.Disabled {
		return
	}
	c.On = !c.On
	if c.OnToggle != nil {
		c.OnToggle(c.On)
	}
	x.Invalidate()
}

func (c *catCard) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseDown:
		c.press = e.Button == ui.ButtonLeft
		return true
	case ui.MouseUp:
		if c.press && c.Bounds.Contains(e.Pos) {
			c.flip(x)
		}
		c.press = false
		return true
	case ui.KeyDown:
		if e.Key == ui.KeySpace || e.Key == ui.KeyEnter {
			c.flip(x)
			return true
		}
	}
	return false
}

// optCard is .option-card: a bordered box with its title, a toggle
// switch (.toggle .slider) and the description; on, it is tinted
// (.option-inner.enabled). extra are the fields below (the bundle's).
type optCard struct {
	ui.Box
	On     bool
	sw     *toggleSw
	extra  []ui.Widget
	inited bool
}

func newOptCard(title, desc string, onChange func(bool)) *optCard {
	o := &optCard{}
	o.sw = &toggleSw{}
	o.sw.Focusable, o.sw.Cursor, o.sw.Label = true, ui.CursorHand, title
	o.sw.OnChange = func(on bool) { o.On = on; onChange(on) }
	t := bodyText(title, 14, ui.WeightBold, "#1b2942")
	t.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#243249"), ui.TwinText) }
	head := ui.HBox(10, grow(t), o.sw)
	head.Align = ui.AlignCenter
	d := ui.Text(desc, 11, ui.WeightNormal, ui.ToneMuted)
	d.Wrap = true
	o.Box = *ui.VBox(8, head, d)
	o.StyleFn = func(x *ui.Ctx) ui.Style {
		st := ui.Style{Background: x.Theme.Surface, Border: x.Theme.Themed(ui.Hex("#dce3ec"), ui.TwinFill), BorderW: 1, Radius: 9, Padding: ui.Insets{Top: 14, Right: 14, Bottom: 12, Left: 14}}
		if o.On {
			st.Background, st.Border = x.Theme.Themed(ui.Hex("#f7faff"), ui.TwinFill), x.Theme.Themed(ui.Hex("#9dbcea"), ui.TwinFill)
		}
		return st
	}
	return o
}

func (o *optCard) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if !o.inited {
		o.inited = true
		o.Children = append(o.Children, o.extra...)
	}
	o.sw.On, o.sw.Disabled = o.On, o.Disabled
	return o.Box.Measure(x, avail)
}

// toggleSw is .toggle: a 38 x 22 pill, gray off and blue on, with a white
// 16 px knob.
type toggleSw struct {
	ui.Node
	On       bool
	OnChange func(bool)
}

func (t *toggleSw) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 38, H: 22} }
func (t *toggleSw) Layout(_ *ui.Ctx, r ui.Rect)      { t.Bounds = r }
func (t *toggleSw) Paint(x *ui.Ctx, c ui.Canvas) {
	r := t.Bounds
	col := ui.Hex("#b7c1cf")
	if t.On {
		col = ui.Hex("#2563eb")
	}
	c.FillRoundRect(r, 11, col)
	k := ui.Rect{X: r.X + 3, Y: r.Y + 3, W: 16, H: 16}
	if t.On {
		k.X += 16
	}
	c.FillRoundRect(k, 8, ui.Hex("#ffffff"))
	if x.FocusVisible(t) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 13, 2, x.Theme.Primary)
	}
}

func (t *toggleSw) Event(x *ui.Ctx, e *ui.Event) bool {
	flip := func() {
		if t.Disabled {
			return
		}
		t.On = !t.On
		if t.OnChange != nil {
			t.OnChange(t.On)
		}
		x.Invalidate()
	}
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if t.Bounds.Contains(e.Pos) {
			flip()
		}
		return true
	case ui.KeyDown:
		if e.Key == ui.KeySpace {
			flip()
			return true
		}
	}
	return false
}

// CollOptions is collectionOptions.
type CollOptions struct {
	OutputRoot              string   `json:"outputRoot"`
	InventoryCategories     []string `json:"inventoryCategories"`
	ExportCategories        []string `json:"exportCategories"`
	EventLogDays            int      `json:"eventLogDays"`
	AclExportTimeoutSeconds int      `json:"aclExportTimeoutSeconds"`
	IncludeSensitive        bool     `json:"includeSensitive"`
	MigrationBundle         bool     `json:"migrationBundle"`
	BundleWebContent        bool     `json:"bundleWebContent"`
	BundleContentLimitGB    int      `json:"bundleContentLimitGB"`
}

// CollState is the part of GET /api/state the Servers views read.
type CollState struct {
	LocalState
	Phase                 string `json:"phase"`
	RunID                 string `json:"runId"`
	TotalSteps            int    `json:"totalSteps"`
	StartedAtUnixMs       int64  `json:"startedAtUnixMs"`
	ZipPath               string `json:"zipPath"`
	DiagnosticPath        string `json:"diagnosticPath"`
	Bundle                string `json:"bundle"`
	BundleFailed          bool   `json:"bundleFailed"`
	DefaultOutputRoot     string `json:"defaultOutputRoot"`
	CollectionPreferences *struct {
		Options CollOptions `json:"options"`
	} `json:"collectionPreferences"`
	ACLExport struct {
		RunID          string `json:"runId"`
		State          string `json:"state"`
		ShareIndex     int    `json:"shareIndex"`
		ShareCount     int    `json:"shareCount"`
		ShareName      string `json:"shareName"`
		ElapsedSeconds int    `json:"elapsedSeconds"`
		TimeoutSeconds int    `json:"timeoutSeconds"`
		SkipRequested  bool   `json:"skipRequested"`
		Incomplete     bool   `json:"incomplete"`
	} `json:"aclExport"`
	Restore struct {
		Status string `json:"status"`
	} `json:"restore"`
	Migrate struct {
		Running bool `json:"running"`
	} `json:"migrate"`
	Convert struct {
		Running bool `json:"running"`
	} `json:"convert"`
	VMware struct {
		Running bool   `json:"running"`
		Action  string `json:"action"`
	} `json:"vmware"`
	Logs []struct {
		Index int    `json:"index"`
		Text  string `json:"text"`
	} `json:"logs"`
	NextLogIndex int `json:"nextLogIndex"`
}

// collPoll reads /api/state?since= every 900 ms (poll) while Servers shows.
func collPoll(api API, stop chan struct{}, since func() int, got func(*CollState, error)) {
	go func() {
		for {
			var st CollState
			err := discGet(api, fmt.Sprintf("/api/state?since=%d", since()), &st)
			got(&st, err)
			select {
			case <-stop:
				return
			case <-time.After(900 * time.Millisecond):
			}
		}
	}()
}

// wrapWords breaks s into lines no wider than w.
func wrapWords(x *ui.Ctx, f ui.Font, s string, w float64) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		try := word
		if line != "" {
			try = line + " " + word
		}
		if line != "" && x.Measure(f, try).W > w {
			out = append(out, line)
			line = word
		} else {
			line = try
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}
