package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Build > Domain controllers (the page's #tabDc, dc*): replace a domain
// controller, add one to a domain, or create a new forest on a workgroup
// server (rule 326). The six-step plan form (servers and account, the new
// DC, FSMO roles and time, address and clients, joining the domain, review)
// sits in the card with the shared step bar (rule 124), and each saved plan
// shows as a card with its phases, checks, passwords, schedule and Roll
// back. Everything goes through /api/dc/*, as the page does.

// DcFinding is a vmFinding of a check.
type DcFinding struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	Action   string `json:"action"`
	Detail   string `json:"detail"`
}

// DcAddr is one address of a server.
type DcAddr struct {
	Address string   `json:"address"`
	Prefix  int      `json:"prefix"`
	DNS     []string `json:"dns"`
	DHCP    bool     `json:"dhcp"`
}

// DcPeer is a domain controller of the domain.
type DcPeer struct {
	Name     string `json:"name"`
	HostName string `json:"hostName"`
	Site     string `json:"site"`
	ReadOnly bool   `json:"readOnly"`
}

// DcOld is what was read of the old DC (dcSourceInfo).
type DcOld struct {
	Name          string            `json:"name"`
	Domain        string            `json:"domain"`
	DomainMode    string            `json:"domainMode"`
	ForestMode    string            `json:"forestMode"`
	Site          string            `json:"site"`
	Sites         []string          `json:"sites"`
	OS            string            `json:"os"`
	GlobalCatalog bool              `json:"globalCatalog"`
	ReadOnly      bool              `json:"readOnly"`
	DNSServer     bool              `json:"dnsServer"`
	Roles         []string          `json:"roles"`
	RoleOwners    map[string]string `json:"roleOwners"`
	Sysvol        string            `json:"sysvol"`
	DCs           []DcPeer          `json:"dcs"`
}

// DcNew is what was read of the new server (dcTargetInfo).
type DcNew struct {
	Name          string   `json:"name"`
	OS            string   `json:"os"`
	DomainJoined  bool     `json:"domainJoined"`
	Domain        string   `json:"domain"`
	IsDC          bool     `json:"isDC"`
	PendingReboot bool     `json:"pendingReboot"`
	FreeGB        float64  `json:"freeGB"`
	Addresses     []DcAddr `json:"addresses"`
	BuiltinAdmin  string   `json:"builtinAdmin"`
}

// DcSettings is a plan's settings (dcSettings).
type DcSettings struct {
	Site          string            `json:"site"`
	InstallDNS    bool              `json:"installDns"`
	GlobalCatalog bool              `json:"globalCatalog"`
	ReplicateFrom string            `json:"replicateFrom"`
	DatabasePath  string            `json:"databasePath"`
	LogPath       string            `json:"logPath"`
	SysvolPath    string            `json:"sysvolPath"`
	MoveRoles     []string          `json:"moveRoles"`
	NtpServer     string            `json:"ntpServer"`
	Forwarders    []string          `json:"forwarders"`
	IPMode        string            `json:"ipMode"`
	OldNewAddress string            `json:"oldNewAddress"`
	OldNewPrefix  int               `json:"oldNewPrefix"`
	OldNewGateway string            `json:"oldNewGateway"`
	Repoint       bool              `json:"repoint"`
	OldDead       bool              `json:"oldDead"`
	DomainName    string            `json:"domainName"`
	NetBIOSName   string            `json:"netbiosName"`
	Suggested     map[string]bool   `json:"suggested"`
	Why           map[string]string `json:"why"`
}

// DcStep is one step's state.
type DcStep struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

// DcHealth is one DC's last check.
type DcHealth struct {
	DC        string      `json:"dc"`
	CheckedAt string      `json:"checkedAt"`
	Error     string      `json:"error"`
	Findings  []DcFinding `json:"findings"`
}

// DcPlan is a saved plan.
type DcPlan struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Kind       string            `json:"kind"`
	Source     string            `json:"source"`
	Target     string            `json:"target"`
	User       string            `json:"user"`
	Old        *DcOld            `json:"old"`
	New        *DcNew            `json:"new"`
	Settings   DcSettings        `json:"settings"`
	Steps      map[string]DcStep `json:"steps"`
	Health     []DcHealth        `json:"health"`
	RolesMoved []string          `json:"rolesMoved"`
	Schedule   *struct {
		Phase string `json:"phase"`
		At    string `json:"at"`
	} `json:"schedule"`
	Wave int    `json:"wave"`
	Note string `json:"note"`
}

// DcState is GET /api/dc/state's dc.
type DcState struct {
	Plans       []DcPlan                     `json:"plans"`
	Running     map[string]string            `json:"running"`
	Ready       map[string]string            `json:"ready"`
	Checks      map[string][]DcFinding       `json:"checks"`
	Rollback    map[string]string            `json:"rollback"`
	Guide       map[string][]string          `json:"guide"`
	ReadOld     *DcOld                       `json:"readOld"`
	ReadNew     *DcNew                       `json:"readNew"`
	ReadFor     []string                     `json:"readFor"`
	ReadKind    string                       `json:"readKind"`
	Reading     bool                         `json:"reading"`
	Message     string                       `json:"message"`
	Failed      bool                         `json:"failed"`
	User        string                       `json:"user"`
	HasDSRM     bool                         `json:"hasDsrm"`
	HasLocal    bool                         `json:"hasLocal"`
	HasNewLocal bool                         `json:"hasNewLocal"`
	Signed      string                       `json:"signedInAccount"`
	Logs        []string                     `json:"logs"`
	Roles       map[string]string            `json:"roles"`
	Steps       map[string]string            `json:"steps"`
	Phases      map[string]string            `json:"phases"`
	PhaseSteps  map[string][]string          `json:"phaseSteps"`
	IPModes     map[string]string            `json:"ipModes"`
	KindSteps   map[string]map[string]string `json:"kindSteps"`
	KindPhases  map[string]map[string]string `json:"kindPhases"`
	PhaseOrder  map[string][]string          `json:"phaseOrder"`
	RoleOrder   []string                     `json:"roleOrder"`
	Suggest     *DcSettings                  `json:"suggest"`
	Preview     []DcFinding                  `json:"preview"`
}

func dcKindOf(p *DcPlan) string {
	if p == nil || p.Kind == "" {
		return "replace"
	}
	return p.Kind
}

func (s *DcState) stepName(p *DcPlan, id string) string {
	if n := s.KindSteps[dcKindOf(p)][id]; n != "" {
		return n
	}
	if n := s.Steps[id]; n != "" {
		return n
	}
	return id
}

func (s *DcState) phaseName(p *DcPlan, ph string) string {
	if n := s.KindPhases[dcKindOf(p)][ph]; n != "" {
		return n
	}
	if n := s.Phases[ph]; n != "" {
		return n
	}
	return ph
}

func (s *DcState) phasesOf(p *DcPlan) []string {
	if o := s.PhaseOrder[dcKindOf(p)]; len(o) > 0 {
		return o
	}
	return []string{"build", "cutover", "retire"}
}

// phaseDone is dcPhaseDone.
func (s *DcState) phaseDone(p *DcPlan, ph string) bool {
	for _, id := range s.PhaseSteps[ph] {
		st, ok := p.Steps[id]
		if !ok || st.State != "done" && st.State != "skipped" {
			return false
		}
	}
	return true
}

// nextPhase is dcNextPhase.
func (s *DcState) nextPhase(p *DcPlan) string {
	for _, ph := range s.phasesOf(p) {
		if !s.phaseDone(p, ph) {
			return ph
		}
	}
	return ""
}

func (s *DcState) plan(id string) *DcPlan {
	for i := range s.Plans {
		if s.Plans[i].ID == id {
			return &s.Plans[i]
		}
	}
	return nil
}

var dcStepStateText = map[string]string{"pending": "Not started", "running": "Running", "done": "Done", "failed": "Failed", "skipped": "Not needed"}

var dcSuggestKeys = []string{"site", "installDns", "globalCatalog", "replicateFrom", "paths", "moveRoles", "ntpServer", "forwarders", "ipMode", "oldNewAddress", "repoint", "netbiosName"}

// dcForm is dcFormSource: the plan being changed, or a new plan from the
// last read.
type dcForm struct {
	old      *DcOld
	tgt      *DcNew
	settings DcSettings
	plan     *DcPlan
	kind     string
}

// DomainControllers is the screen.
type DomainControllers struct {
	ui.Node
	api API
	// Post runs fn on the UI thread; Relayout lays the window out again.
	Post     func(func())
	Relayout func()
	// OpenJobs shows the plan's row in Jobs (asOpenFor task:dc:ID).
	OpenJobs func(key string)
	Now      func() time.Time

	ctx   *ui.Ctx
	stop  chan struct{}
	state *DcState
	busy  bool

	kind     string
	edit     string
	formKey  string
	touched  map[string]bool
	plansSig string
	step     int
	showAll  bool
	lastMile int

	notice  *ui.Label
	plans   *ui.Box
	kinds   *ui.ChoiceGrid
	newBox  *ui.Box
	title   *ui.Label
	editing *ui.Box
	editTxt *ui.Label
	stepper *ui.Stepper
	panes   []*ui.Box
	facts   *ui.Box

	srcF, dstF      *ui.TextField
	srcL, dstL      *ui.Label
	srcBox          *ui.Box
	userL           *ui.Label
	user, pass      *ui.TextField
	sign            *installSignIn
	forestNote      *ui.Label
	readB           *ui.Button
	readStatus      *ui.Label
	forestNames     *ui.Box
	domainF, nbF    *ui.TextField
	siteRow         *ui.Box
	site, replFrom  *ui.Select
	buildTicks      *ui.Box
	dns, gc         *ui.Checkbox
	dbF, logF, svF  *ui.TextField
	newDcTitle      *ui.Label
	rolesBox        *ui.Box
	roles           *ui.Box
	roleTicks       map[string]*ui.Checkbox
	fsmoTitle       *ui.Label
	ntpBox          *ui.Box
	ntpL            *ui.Label
	ntp, fwd        *ui.TextField
	ipTake, ipRep   *radioOpt
	ipNote          *ui.Label
	spareA, spareM  *ui.TextField
	spareG          *ui.TextField
	repoint, dead   *ui.Checkbox
	joinBox         *ui.Box
	joinWhy         *ui.Label
	joinSkipped     *ui.Label
	joinU, joinP    *ui.TextField
	reviewTitle     *ui.Label
	nameF, waveF    *ui.TextField
	preview         *ui.Box
	save            *ui.Button
	saveStatus      *ui.Label
	tags            map[string]*ui.Box
	whys            map[string]*ui.Label
	back, next      *ui.Button
	viewB           *ui.Button
	why             *ui.Label
	logW            *cvLogWin
	planStatus      map[string]string
	planStatusBad   map[string]bool
	planInputs      map[string]map[string]*ui.TextField
	schedPhase      map[string]string
	schedAt         map[string]string
	rbNew           map[string]bool
	rbPass          map[string]string
	lastMigrateTick *ui.ConfirmTick
}

// NewDomainControllers makes the screen; Start reads /api/dc/state.
func NewDomainControllers(api API) *DomainControllers {
	d := &DomainControllers{api: api, kind: "replace", touched: map[string]bool{}, Now: time.Now,
		tags: map[string]*ui.Box{}, whys: map[string]*ui.Label{}, roleTicks: map[string]*ui.Checkbox{},
		planStatus: map[string]string{}, planStatusBad: map[string]bool{}, planInputs: map[string]map[string]*ui.TextField{},
		schedPhase: map[string]string{}, schedAt: map[string]string{}, rbNew: map[string]bool{}, rbPass: map[string]string{}}
	d.notice = ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	d.notice.Wrap, d.notice.Hidden = true, true
	d.plans = ui.VBox(12)
	d.build()
	logRow := ui.HBox(0, ui.NewLinkButton("Activity", d.openLog), ui.Spacer())
	body := ui.VBox(16, d.plans, d.newBox, logRow)
	body.Style.Padding = ui.Insets{Top: 4, Right: 4, Bottom: 8, Left: 4}
	sc := ui.NewScroll(body)
	sc.Grow = 1
	card := ui.NewToolCard("Domain controllers", d.openAbout, d.notice, sc)
	card.Grow = 1
	d.Children = []ui.Widget{card}
	d.Grow = 1
	return d
}

func (d *DomainControllers) onUI(fn func()) {
	if d.Post != nil {
		d.Post(fn)
	} else {
		fn()
	}
}

func (d *DomainControllers) relayout() {
	if d.Relayout != nil {
		d.Relayout()
	} else if d.ctx != nil && d.ctx.UI != nil {
		d.ctx.UI.Layout()
	}
}

// Start reads the state now and every 3 seconds until Stop (the page's
// timer while the tool shows).
func (d *DomainControllers) Start() {
	if d.stop != nil {
		return
	}
	d.stop = make(chan struct{})
	stop := d.stop
	go func() {
		for {
			d.load()
			select {
			case <-stop:
				return
			case <-time.After(3 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (d *DomainControllers) Stop() {
	if d.stop != nil {
		close(d.stop)
		d.stop = nil
	}
}

func (d *DomainControllers) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out struct {
		DC *DcState `json:"dc"`
	}
	err := d.api.Get(ctx, "/api/dc/state", &out)
	var st struct {
		UI struct {
			ConfirmStyle string `json:"confirmStyle"`
		} `json:"ui"`
		SignInState
	}
	errSt := d.api.Get(ctx, "/api/state", &st)
	d.onUI(func() {
		if errSt == nil {
			noteConfirmStyle(st.UI.ConfirmStyle)
			d.sign.st = st.SignInState
		}
		if err == nil && out.DC != nil {
			d.state = out.DC
			d.render()
			d.relayout()
		}
	})
}

// post is dcPost: one request at a time; its answer or refusal shows in
// the status given, and the state is read again.
func (d *DomainControllers) post(path string, body any, status func(string, bool), done func(err error, raw json.RawMessage)) {
	if d.busy {
		return
	}
	d.busy = true
	if status != nil {
		status("", false)
	}
	api := d.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := api.Post(ctx, "/api/dc/"+path, body, &raw)
		d.onUI(func() {
			d.busy = false
			if status != nil {
				msg := ""
				if err != nil {
					msg = err.Error()
				} else {
					var m struct {
						Message string `json:"message"`
					}
					_ = json.Unmarshal(raw, &m)
					msg = m.Message
				}
				status(msg, err != nil)
			}
			if done != nil {
				done(err, raw)
			}
			d.render()
			d.relayout()
		})
		d.load()
	}()
}

func (d *DomainControllers) sayRead(s string, bad bool) {
	d.readStatus.Text, d.readStatus.Hidden = s, s == ""
	d.readStatus.Tone = ui.ToneMuted
	if bad {
		d.readStatus.Tone = ui.ToneBad
	}
}

func (d *DomainControllers) saySave(s string, bad bool) {
	d.saveStatus.Text, d.saveStatus.Hidden = s, s == ""
	d.saveStatus.Tone = ui.ToneMuted
	if bad {
		d.saveStatus.Tone = ui.ToneBad
	}
}

// field is a labeled field with its Suggested or Set by you tag (data-dc-tag)
// and, under it, why it was suggested (data-dc-why).
func (d *DomainControllers) field(label *ui.Label, key string, w ui.Widget) ui.Widget {
	head := ui.HBox(6, label)
	head.Align, head.Wrap = ui.AlignCenter, true
	if key != "" {
		t := ui.HBox(0)
		d.tags[key] = t
		head.Children = append(head.Children, t)
	}
	kids := []ui.Widget{head, w}
	if key != "" && d.whys[key] == nil {
		y := dcWhy()
		d.whys[key] = y
		kids = append(kids, y)
	}
	return ui.VBox(4, kids...)
}

// dcWhy is .hb-why: why a value was suggested, 11 px under its field.
func dcWhy() *ui.Label {
	l := ui.Text("", 11, ui.WeightNormal, ui.ToneMuted)
	l.Wrap = true
	return l
}

func dcLabel(s string) *ui.Label { return ui.Text(s, 12.5, ui.WeightSemibold, ui.ToneText) }

// tickWith is a tick box with its tag beside it and its why under it.
func (d *DomainControllers) tickWith(cb *ui.Checkbox, key string) ui.Widget {
	t := ui.HBox(0)
	d.tags[key] = t
	row := ui.HBox(6, cb, t)
	row.Align = ui.AlignCenter
	y := dcWhy()
	d.whys[key] = y
	return ui.VBox(2, row, y)
}

func dcThree(ws ...ui.Widget) ui.Widget {
	c := newEqualCols(3, 12)
	c.Children, c.Top = ws, true
	return c
}

func (d *DomainControllers) touch(key string) func(string) {
	return func(string) {
		d.touched[key] = true
		d.tagsRender(d.formSource())
		d.relayout()
	}
}

func (d *DomainControllers) build() {
	d.title = ui.Text("New domain controller plan", 14, ui.WeightBold, ui.ToneText)
	d.editTxt = formHelp("")
	d.editTxt.Wrap = true
	d.editing = ui.VBox(4, d.editTxt, ui.HBox(0, ui.NewLinkButton("Stop changing it", func() {
		d.edit, d.formKey = "", ""
		d.render()
		d.relayout()
	}), ui.Spacer()))
	d.editing.Hidden = true
	d.stepper = ui.NewStepper("Servers and account", "New DC", "FSMO, time and DNS", "Address and clients", "Join domain", "Review and save")
	d.stepper.OnPick = func(i int) { d.goStep(i) }

	// 1. What, servers and account.
	d.kinds = ui.NewChoiceGrid()
	for _, k := range dcKindCards {
		d.kinds.Choices = append(d.kinds.Choices, &ui.Choice{Title: k[1], Desc: k[2]})
	}
	d.kinds.OnPick = func(i int) {
		if d.edit != "" || i < 0 || i >= len(dcKindCards) || dcKindCards[i][0] == d.kind {
			return
		}
		d.kind, d.formKey = dcKindCards[i][0], ""
		d.render()
		d.relayout()
	}
	d.srcF = formInput("DC01 or dc01.corp.example.com", 0)
	d.dstF = formInput("DC03", 0)
	d.srcL, d.dstL = dcLabel("Domain controller you are replacing"), dcLabel("New server (Windows Server 2016 or later, static address)")
	d.srcBox = ui.VBox(4, d.srcL, d.srcF)
	servers := newEqualCols(2, 12)
	servers.Top = true
	servers.Children = []ui.Widget{d.srcBox, ui.VBox(4, d.dstL, d.dstF)}
	d.user, d.pass = formInput(`CORP\admin`, 0), formInput("", 0)
	d.pass.Password = true
	d.userL = dcLabel("Domain Admin account")
	userF, passF := ui.VBox(4, d.userL, d.user), ui.VBox(4, dcLabel("Password"), d.pass)
	d.sign = &installSignIn{user: d.user, pass: d.pass, userF: userF, passF: passF, nearby: true, relayout: func() { d.relayout() }}
	d.sign.cant = func() string {
		if d.kind == "forest" {
			return "a new forest is created with the new server's own built-in Administrator, which you type here."
		}
		return ""
	}
	d.sign.noteFn = func() string {
		return "Your current sign-in reads both servers and checks the domain. Building, moving the roles and retiring need a Domain Admin account typed here, because the steps pass it on to the other domain controllers."
	}
	d.sign.onCurrent = func() {
		if d.state != nil && d.state.User != "" {
			d.post("forget", map[string]any{}, nil, nil)
		}
	}
	d.sign.build()
	acct := dcThree(userF, passF, ui.Spacer())
	d.forestNote = formHelp("")
	d.forestNote.Wrap, d.forestNote.Hidden = true, true
	d.readB = ui.PrimaryButton("Read both servers", d.doRead)
	d.readStatus = formHelp("")
	d.readStatus.Wrap, d.readStatus.Hidden = true, true
	readRow := ui.HBox(10, d.readB, grow(d.readStatus))
	readRow.Align = ui.AlignCenter
	p0 := ui.VBox(12, ui.Text("1. What, servers and account", 13, ui.WeightSemibold, ui.ToneText), d.kinds, servers, d.sign.box, acct, d.forestNote, readRow)

	// 2. The new domain controller.
	d.newDcTitle = ui.Text("2. The new domain controller", 13, ui.WeightSemibold, ui.ToneText)
	d.domainF = formInput("ad.example.com", 0)
	d.domainF.OnChange = func(v string) {
		if !d.touched["netbiosName"] {
			d.nbF.SetValue(dcNetbiosFrom(v))
		}
		d.tagsRender(d.formSource())
		d.relayout()
	}
	d.nbF = formInput("EXAMPLE", 0)
	d.nbF.OnChange = func(v string) {
		if r := []rune(v); len(r) > 15 {
			d.nbF.SetValue(string(r[:15]))
		}
		d.touch("netbiosName")(v)
	}
	d.forestNames = ui.VBox(0, dcThree(ui.VBox(4, dcLabel("New domain name"), d.domainF), d.field(dcLabel("NetBIOS name"), "netbiosName", d.nbF), ui.Spacer()))
	d.site = ui.NewSelect(nil, "", func(string) { d.touch("site")("") })
	d.replFrom = ui.NewSelect(nil, "", func(string) { d.touch("replicateFrom")("") })
	d.site.PageLook, d.replFrom.PageLook = true, true
	d.siteRow = ui.VBox(0, dcThree(d.field(dcLabel("Site"), "site", d.site), d.field(dcLabel("First copy of the directory from"), "replicateFrom", d.replFrom), ui.Spacer()))
	d.dns = ui.NewCheckbox("Install DNS Server on it", false, func(bool) { d.touch("installDns")("") })
	d.gc = ui.NewCheckbox("Make it a global catalog", false, func(bool) { d.touch("globalCatalog")("") })
	d.buildTicks = ui.VBox(6, d.tickWith(d.dns, "installDns"), d.tickWith(d.gc, "globalCatalog"))
	d.dbF, d.logF, d.svF = formInput("", 0), formInput("", 0), formInput("", 0)
	for _, f := range []*ui.TextField{d.dbF, d.logF, d.svF} {
		f.OnChange = d.touch("paths")
	}
	pathsHead := ui.HBox(6, dcLabel("Database folder"))
	pathsHead.Align = ui.AlignCenter
	pt := ui.HBox(0)
	d.tags["paths"] = pt
	pathsHead.Children = append(pathsHead.Children, pt)
	d.whys["paths"] = dcWhy()
	paths := dcThree(ui.VBox(4, pathsHead, d.dbF), ui.VBox(4, dcLabel("Log folder"), d.logF), ui.VBox(4, dcLabel("SYSVOL folder"), d.svF))
	p1 := ui.VBox(12, d.newDcTitle, d.forestNames, d.siteRow, d.buildTicks, paths, d.whys["paths"])

	// 3. FSMO roles, time and DNS forwarders.
	d.fsmoTitle = ui.Text("3. FSMO roles, time and DNS forwarders", 13, ui.WeightSemibold, ui.ToneText)
	d.roles = ui.HBox(14)
	d.roles.Wrap = true
	rt := ui.HBox(0)
	d.tags["moveRoles"] = rt
	d.whys["moveRoles"] = dcWhy()
	d.rolesBox = ui.VBox(6, d.roles, rt, d.whys["moveRoles"])
	d.ntp, d.fwd = formInput("", 0), formInput("", 0)
	d.ntp.OnChange, d.fwd.OnChange = d.touch("ntpServer"), d.touch("forwarders")
	d.ntpL = dcLabel("Time source for the new PDC emulator")
	d.ntpBox = ui.VBox(0, d.field(d.ntpL, "ntpServer", d.ntp))
	timeRow := newEqualCols(3, 12)
	timeRow.Top = true
	timeRow.Children = []ui.Widget{d.ntpBox, d.field(dcLabel("DNS forwarders (comma between)"), "forwarders", d.fwd), ui.Spacer()}
	p2 := ui.VBox(12, d.fsmoTitle, d.rolesBox, timeRow)

	// 4. Address and clients.
	d.ipTake = &radioOpt{Text: "The new DC takes over the old DC's IP address"}
	d.ipRep = &radioOpt{Text: "The new DC keeps its own address"}
	d.ipTake.OnPick = func() { d.setIPMode("takeover") }
	d.ipRep.OnPick = func() { d.setIPMode("repoint") }
	ipRow := ui.HBox(16, dcLabel("After the old DC is retired"), d.ipTake, d.ipRep)
	ipRow.Align, ipRow.Wrap = ui.AlignCenter, true
	it := ui.HBox(0)
	d.tags["ipMode"] = it
	d.whys["ipMode"] = dcWhy()
	d.ipNote = formHelp("")
	d.ipNote.Wrap = true
	d.spareA, d.spareM, d.spareG = formInput("192.0.2.250", 0), formInput("255.255.255.0 or /24", 0), formInput("", 0)
	for _, f := range []*ui.TextField{d.spareA, d.spareM, d.spareG} {
		f.OnChange = d.touch("oldNewAddress")
	}
	spare := dcThree(d.field(dcLabel("Spare address for the old server"), "oldNewAddress", d.spareA), ui.VBox(4, dcLabel("Subnet mask"), d.spareM), ui.VBox(4, dcLabel("Gateway"), d.spareG))
	d.repoint = ui.NewCheckbox("Point DHCP scopes and the other DCs' DNS settings at the new DC", false, func(bool) { d.touch("repoint")("") })
	d.dead = ui.NewCheckbox("The old DC is dead and will never start again (seize the roles and clean up its records instead of demoting it)", false, func(bool) {
		d.tagsRender(d.formSource())
		d.relayout()
	})
	p3 := ui.VBox(10, ui.Text("4. Address and clients", 13, ui.WeightSemibold, ui.ToneText), ipRow, ui.HBox(0, it, ui.Spacer()), d.whys["ipMode"], d.ipNote, spare, d.tickWith(d.repoint, "repoint"), d.dead)

	// 5. Join the new server to the domain.
	d.joinWhy = formHelp("")
	d.joinWhy.Wrap = true
	d.joinU, d.joinP = formInput(`DC03\Administrator`, 0), formInput("", 0)
	d.joinP.Password = true
	d.joinBox = ui.VBox(10, ui.Text("5. Join the new server to the domain", 13, ui.WeightSemibold, ui.ToneText), d.joinWhy,
		dcThree(ui.VBox(4, dcLabel("Local Administrator on the new server"), d.joinU), ui.VBox(4, dcLabel("Password"), d.joinP), ui.Spacer()))
	d.joinSkipped = formHelp("The new server is already joined to the domain. No local Administrator account is needed here; continue to Review and save.")
	d.joinSkipped.Wrap, d.joinSkipped.Hidden = true, true
	p4 := ui.VBox(10, d.joinBox, d.joinSkipped)

	// 6. Review and save.
	d.reviewTitle = ui.Text("6. Review and save", 13, ui.WeightSemibold, ui.ToneText)
	d.nameF, d.waveF = formInput("", 0), formInput("", 0)
	d.waveF.SetValue("0")
	d.waveF.OnChange = func(v string) {
		if r := []rune(v); len(r) > 2 {
			d.waveF.SetValue(string(r[:2]))
		}
	}
	d.preview = ui.VBox(8)
	d.save = ui.PrimaryButton("Save the plan", d.doSave)
	d.saveStatus = formHelp("")
	d.saveStatus.Wrap, d.saveStatus.Hidden = true, true
	saveRow := ui.HBox(10, d.save, grow(d.saveStatus))
	saveRow.Align = ui.AlignCenter
	p5 := ui.VBox(12, d.reviewTitle, dcThree(ui.VBox(4, dcLabel("Plan name"), d.nameF), ui.VBox(4, dcLabel("Wave"), d.waveF), ui.Spacer()), d.preview, saveRow)

	d.panes = []*ui.Box{p0, p1, p2, p3, p4, p5}
	d.facts = ui.VBox(4)
	d.facts.Hidden = true

	d.back = ui.SecondaryButton("Back", "", func() {
		if i := d.prevStep(d.step); i >= 0 {
			d.goStep(i)
		}
	})
	d.viewB = ui.SecondaryButton("Show all steps", "", func() {
		d.showAll = !d.showAll
		d.syncStepper()
		d.relayout()
	})
	d.why = formHelp("")
	d.why.Wrap = true
	d.next = ui.PrimaryButton("Next: New DC", func() {
		if i := d.nextStep(d.step); i >= 0 {
			d.goStep(i)
		}
	})
	foot := ui.HBox(8, d.back, d.viewB, grow(d.why), d.next)
	foot.Align = ui.AlignCenter
	foot.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Line, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 10}}
	}
	kids := []ui.Widget{d.title, d.editing, d.stepper, p0, d.facts}
	for _, p := range d.panes[1:] {
		kids = append(kids, p)
	}
	kids = append(kids, foot)
	d.newBox = ui.VBox(14, kids...)
	d.newBox.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Line, Radius: 10, Padding: ui.Uniform(14)}
	}
}

func (d *DomainControllers) setIPMode(m string) {
	d.ipTake.On, d.ipRep.On = m == "takeover", m == "repoint"
	d.touched["ipMode"] = true
	d.tagsRender(d.formSource())
	d.relayout()
}

func (d *DomainControllers) userBody() map[string]any {
	u, p := strings.TrimSpace(d.user.Value), d.pass.Value
	d.pass.SetValue("")
	if d.sign.isCurrent() {
		return map[string]any{}
	}
	return map[string]any{"user": u, "password": p}
}

// doRead is #dcRead: the account first when one was typed, then the read.
func (d *DomainControllers) doRead() {
	forest := d.kind == "forest"
	src, dst := strings.TrimSpace(d.srcF.Value), strings.TrimSpace(d.dstF.Value)
	if forest {
		src = ""
	}
	if forest && dst == "" {
		d.sayRead("Type the server the new forest is created on.", true)
		d.relayout()
		return
	}
	if !forest && (src == "" || dst == "") {
		if d.kind == "add" {
			d.sayRead("Type a domain controller of the domain and the new server.", true)
		} else {
			d.sayRead("Type the old domain controller and the new server.", true)
		}
		d.relayout()
		return
	}
	body := d.userBody()
	pw, _ := body["password"].(string)
	who, _ := body["user"].(string)
	if pw == "" && d.state != nil {
		who = d.state.User
	}
	// A new forest signs in with the server's own built-in Administrator: a
	// held domain account cannot reach a workgroup server.
	if forest {
		hp := ""
		if i := strings.Index(who, `\`); i > 0 {
			hp = strings.ToUpper(who[:i])
		}
		if who == "" || hp != "" && hp != "." && hp != strings.ToUpper(strings.Split(dst, ".")[0]) {
			d.sayRead("Type the new server's built-in Administrator account and password.", true)
			d.relayout()
			return
		}
	}
	read := func() {
		d.post("read", map[string]any{"kind": d.kind, "source": src, "target": dst}, d.sayRead, nil)
	}
	if pw != "" {
		d.post("account", map[string]any{"user": who, "password": pw}, d.sayRead, func(err error, _ json.RawMessage) {
			if err == nil {
				read()
			}
		})
		return
	}
	read()
}

func (d *DomainControllers) formPlan() *DcPlan {
	if d.edit == "" || d.state == nil {
		return nil
	}
	return d.state.plan(d.edit)
}

// formSource is dcFormSource.
func (d *DomainControllers) formSource() *dcForm {
	if p := d.formPlan(); p != nil {
		return &dcForm{old: p.Old, tgt: p.New, settings: p.Settings, plan: p, kind: dcKindOf(p)}
	}
	s := d.state
	if s == nil || s.ReadNew == nil || s.Suggest == nil {
		return nil
	}
	rk := s.ReadKind
	if rk == "" {
		rk = "replace"
	}
	if rk != d.kind || d.kind != "forest" && s.ReadOld == nil {
		return nil
	}
	return &dcForm{old: s.ReadOld, tgt: s.ReadNew, settings: *s.Suggest, kind: d.kind}
}

func dcOptions(values []string, value string) []ui.Option {
	seen := map[string]bool{}
	var out []ui.Option
	for _, v := range append(append([]string{}, values...), value) {
		if v == "" || seen[strings.ToLower(v)] {
			continue
		}
		seen[strings.ToLower(v)] = true
		out = append(out, ui.Option{Value: v, Text: v})
	}
	return out
}

// fill is dcFill.
func (d *DomainControllers) fill(f *dcForm) {
	s := f.settings
	old, tgt := f.old, f.tgt
	if old == nil {
		old = &DcOld{}
	}
	if tgt == nil {
		tgt = &DcNew{}
	}
	d.site.Options, d.site.Value = dcOptions(old.Sites, s.Site), s.Site
	var writable []string
	for _, p := range old.DCs {
		if !p.ReadOnly {
			n := p.HostName
			if n == "" {
				n = p.Name
			}
			writable = append(writable, n)
		}
	}
	d.replFrom.Options, d.replFrom.Value = dcOptions(writable, s.ReplicateFrom), s.ReplicateFrom
	d.dns.Checked, d.gc.Checked = s.InstallDNS, s.GlobalCatalog
	d.dbF.SetValue(s.DatabasePath)
	d.logF.SetValue(s.LogPath)
	d.svF.SetValue(s.SysvolPath)
	d.roles.Children = nil
	d.roleTicks = map[string]*ui.Checkbox{}
	order := d.state.RoleOrder
	if len(order) == 0 {
		order = []string{"SchemaMaster", "DomainNamingMaster", "PDCEmulator", "RIDMaster", "InfrastructureMaster"}
	}
	for _, r := range order {
		name := d.state.Roles[r]
		if name == "" {
			name = r
		}
		if owner := old.RoleOwners[r]; owner != "" {
			name += " (now on " + strings.Split(owner, ".")[0] + ")"
		}
		cb := ui.NewCheckbox(name, containsStr(s.MoveRoles, r), func(bool) { d.touch("moveRoles")("") })
		d.roleTicks[r] = cb
		d.roles.Children = append(d.roles.Children, cb)
	}
	d.ntp.SetValue(s.NtpServer)
	d.fwd.SetValue(strings.Join(s.Forwarders, ", "))
	d.ipTake.On, d.ipRep.On = s.IPMode != "repoint", s.IPMode == "repoint"
	d.spareA.SetValue(s.OldNewAddress)
	if s.OldNewPrefix > 0 {
		d.spareM.SetValue(IPMaskOf(s.OldNewPrefix))
	} else {
		d.spareM.SetValue("")
	}
	d.spareG.SetValue(s.OldNewGateway)
	d.repoint.Checked, d.dead.Checked = s.Repoint, s.OldDead
	d.domainF.SetValue(s.DomainName)
	d.nbF.SetValue(s.NetBIOSName)
	switch {
	case f.plan != nil:
		d.nameF.SetValue(f.plan.Name)
		d.waveF.SetValue(strconv.Itoa(f.plan.Wave))
	case f.kind == "forest":
		d.nameF.SetValue("New forest on " + tgt.Name)
		d.waveF.SetValue("0")
	case f.kind == "add":
		dom := old.Domain
		if dom == "" {
			dom = "the domain"
		}
		d.nameF.SetValue("Add " + tgt.Name + " to " + dom)
		d.waveF.SetValue("0")
	default:
		d.nameF.SetValue(old.Name + " to " + tgt.Name)
		d.waveF.SetValue("0")
	}
	d.touched = map[string]bool{}
	for _, k := range dcSuggestKeys {
		if v, ok := s.Suggested[k]; ok && !v {
			d.touched[k] = true
		}
	}
}

// settingsFromForm is dcSettingsFromForm.
func (d *DomainControllers) settingsFromForm(f *dcForm) map[string]any {
	roles := []string{}
	order := d.state.RoleOrder
	if len(order) == 0 {
		order = []string{"SchemaMaster", "DomainNamingMaster", "PDCEmulator", "RIDMaster", "InfrastructureMaster"}
	}
	for _, r := range order {
		if cb := d.roleTicks[r]; cb != nil && cb.Checked {
			roles = append(roles, r)
		}
	}
	sug := map[string]bool{}
	for _, k := range dcSuggestKeys {
		sug[k] = !d.touched[k]
	}
	fwd := []string{}
	for _, x := range strings.FieldsFunc(d.fwd.Value, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' }) {
		if x = strings.TrimSpace(x); x != "" {
			fwd = append(fwd, x)
		}
	}
	mode := "takeover"
	if d.ipRep.On {
		mode = "repoint"
	}
	why := f.settings.Why
	if why == nil {
		why = map[string]string{}
	}
	return map[string]any{"site": d.site.Value, "installDns": d.dns.Checked, "globalCatalog": d.gc.Checked, "replicateFrom": d.replFrom.Value,
		"databasePath": strings.TrimSpace(d.dbF.Value), "logPath": strings.TrimSpace(d.logF.Value), "sysvolPath": strings.TrimSpace(d.svF.Value), "moveRoles": roles,
		"ntpServer": strings.TrimSpace(d.ntp.Value), "forwarders": fwd,
		"ipMode": mode, "oldNewAddress": strings.TrimSpace(d.spareA.Value), "oldNewPrefix": int(math.Max(0, float64(IPPrefixOf(d.spareM.Value)))), "oldNewGateway": strings.TrimSpace(d.spareG.Value),
		"repoint": d.repoint.Checked, "oldDead": d.dead.Checked, "domainName": strings.ToLower(strings.TrimSpace(d.domainF.Value)), "netbiosName": strings.ToUpper(strings.TrimSpace(d.nbF.Value)),
		"suggested": sug, "why": why}
}

// tagsRender is dcTags.
func (d *DomainControllers) tagsRender(f *dcForm) {
	var why map[string]string
	if f != nil {
		why = f.settings.Why
	}
	for k, h := range d.tags {
		if d.touched[k] {
			h.Children = []ui.Widget{hbTag("Set by you", "#e9f6ee", "#17663a", "")}
		} else {
			h.Children = []ui.Widget{hbTag("Suggested", "#e6eefb", "#1d4ed8", why[k])}
		}
	}
	for k, l := range d.whys {
		l.Text = ""
		if !d.touched[k] {
			l.Text = why[k]
		}
		l.Hidden = l.Text == ""
	}
	take := d.ipTake.On
	if d.state != nil {
		if take {
			d.ipNote.Text = d.state.IPModes["takeover"]
		} else {
			d.ipNote.Text = d.state.IPModes["repoint"]
		}
	}
	d.ipNote.Hidden = d.ipNote.Text == ""
	off := !take || d.dead.Checked
	d.spareA.Disabled, d.spareM.Disabled, d.spareG.Disabled = off, off, off
}

// applyKind is dcApplyKind: the labels, fields and steps that differ by kind.
func (d *DomainControllers) applyKind() {
	k := d.kind
	forest, add := k == "forest", k == "add"
	d.srcBox.Hidden = forest
	if add {
		d.srcL.Text = "A domain controller of the domain (any writable one)"
	} else {
		d.srcL.Text = "Domain controller you are replacing"
	}
	if forest {
		d.dstL.Text = "Server for the new forest (Windows Server 2016 or later, workgroup, static address)"
		d.userL.Text = "The new server's built-in Administrator"
		d.user.Placeholder = `DC01\Administrator`
		d.forestNote.Text = "The server must be in a workgroup. Its built-in Administrator creates the forest and becomes the new domain's Administrator with the same password. Run this from another computer: the server restarts during the build."
		d.readB.Text = "Read the server"
		d.newDcTitle.Text = "2. The new forest"
		d.ntpL.Text = "Time source for the whole domain"
	} else {
		d.dstL.Text = "New server (Windows Server 2016 or later, static address)"
		d.userL.Text = "Domain Admin account"
		d.user.Placeholder = `CORP\admin`
		d.forestNote.Text = ""
		d.readB.Text = "Read both servers"
		d.newDcTitle.Text = "2. The new domain controller"
		d.ntpL.Text = "Time source for the new PDC emulator"
	}
	d.forestNote.Hidden = !forest
	d.forestNames.Hidden = !forest
	d.siteRow.Hidden, d.buildTicks.Hidden = forest, forest
	d.rolesBox.Hidden = k != "replace"
	switch {
	case k == "replace":
		d.fsmoTitle.Text = "3. FSMO roles, time and DNS forwarders"
	case forest:
		d.fsmoTitle.Text = "3. Time and DNS forwarders"
	default:
		d.fsmoTitle.Text = "3. DNS forwarders"
	}
	d.ntpBox.Hidden = add
	d.sign.apply()
	for i, c := range dcKindCards {
		d.kinds.Choices[i].Disabled = d.edit != "" && d.kind != c[0]
		if c[0] == d.kind {
			d.kinds.Selected = i
		}
	}
}

// render is renderDc.
func (d *DomainControllers) render() {
	s := d.state
	if s == nil {
		return
	}
	if s.Reading {
		msg := s.Message
		if msg == "" {
			msg = "Reading…"
		}
		d.sayRead(msg, false)
	} else if s.Message != "" && !d.busy {
		d.sayRead(s.Message, s.Failed)
	}
	if d.edit != "" && d.formPlan() == nil {
		d.edit = ""
	}
	if p := d.formPlan(); p != nil {
		d.kind = dcKindOf(p)
	}
	d.applyKind()
	f := d.formSource()
	d.editing.Hidden = d.edit == ""
	if d.edit != "" {
		d.title.Text = "Change a domain controller plan"
		d.editTxt.Text = "Changing " + d.formPlan().Name + ". Read both servers again to bring the facts up to date."
		d.save.Text = "Save the changes"
	} else {
		d.title.Text = "New domain controller plan"
		d.save.Text = "Save the plan"
	}
	d.facts.Hidden = f == nil
	if f != nil {
		key := "edit|" + d.edit
		if d.edit == "" {
			w, _ := json.Marshal(s.Suggest.Why)
			key = "new|" + strings.Join(s.ReadFor, "|") + "|" + string(w)
		}
		if key != d.formKey {
			d.formKey = key
			d.fill(f)
		}
		d.factsRender(f)
		d.tagsRender(f)
		joined := f.tgt != nil && f.tgt.DomainJoined || f.kind == "forest"
		d.joinBox.Hidden = joined
		n := "6"
		switch {
		case f.kind == "forest":
			n = "4"
		case f.kind == "add" && joined:
			n = "4"
		case f.kind == "add" || joined:
			n = "5"
		}
		d.reviewTitle.Text = n + ". Review and save"
		d.joinWhy.Text = ""
		if !joined {
			name := "The new server"
			if f.tgt != nil {
				name = f.tgt.Name
			}
			d.joinWhy.Text = name + " is not joined to a domain. The build joins it with the Domain Admin account; it needs its own local Administrator account to accept that."
		}
		pv := s.Preview
		if d.edit != "" {
			pv = s.Checks[d.edit]
		}
		d.preview.Children = nil
		for _, x := range pv {
			d.preview.Children = append(d.preview.Children, d.findingRow(x))
		}
		if len(pv) == 0 {
			d.preview.Children = append(d.preview.Children, formHelp("Nothing to fix before saving. The domain itself is checked when you start."))
		}
	}
	d.renderPlans()
	if d.logW != nil {
		d.logW.sync(s.Logs)
	}
	m := 0
	if f != nil {
		m = 1
	}
	d.syncMilestone(m)
}

// factsRender is dcFacts.
func (d *DomainControllers) factsRender(f *dcForm) {
	d.facts.Children = nil
	add := func(s string) {
		l := ui.Text(s, 12.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		d.facts.Children = append(d.facts.Children, l)
	}
	o, t := f.old, f.tgt
	if o == nil {
		o = &DcOld{}
	}
	if t == nil {
		t = &DcNew{}
	}
	tgtLine := func() string {
		osName := t.OS
		if osName == "" {
			osName = "Windows"
		}
		where := "is in a workgroup"
		if t.IsDC {
			where = "is already a domain controller of " + t.Domain
		} else if t.DomainJoined {
			where = "is joined to " + t.Domain
		}
		s := fmt.Sprintf("%s (%s) %s, %s GB free", t.Name, osName, where, strconv.FormatFloat(math.Round(t.FreeGB*10)/10, 'f', -1, 64))
		if t.PendingReboot {
			s += ", waiting for a restart"
		}
		return s + "."
	}
	if f.kind == "forest" {
		add(tgtLine())
		if len(t.Addresses) > 0 {
			a := t.Addresses[0]
			s := a.Address + " " + IPMaskOf(a.Prefix)
			if a.DHCP {
				s += " from DHCP"
			} else {
				s += " (static)"
			}
			if len(a.DNS) > 0 {
				s += ", DNS servers " + strings.Join(a.DNS, ", ")
			}
			add(s + ".")
		}
		if t.BuiltinAdmin != "" {
			add("Its built-in Administrator is " + t.BuiltinAdmin + "; it becomes the new domain's Administrator.")
		}
		return
	}
	osName := o.OS
	if osName == "" {
		osName = "Windows"
	}
	ro := ""
	if o.ReadOnly {
		ro = "read-only "
	}
	line := o.Name + " (" + osName + ") is a " + ro + "domain controller of " + o.Domain + " in site " + o.Site
	if o.GlobalCatalog {
		line += ", a global catalog"
	}
	if o.DNSServer {
		line += " and a DNS server"
	}
	sysvol := o.Sysvol
	if sysvol == "" {
		sysvol = "DFSR"
	}
	add(line + ". Domain level " + o.DomainMode + ", forest level " + o.ForestMode + ", SYSVOL on " + sysvol + ".")
	if f.kind != "add" {
		var held []string
		for _, r := range o.Roles {
			if n := d.state.Roles[r]; n != "" {
				held = append(held, n)
			} else {
				held = append(held, r)
			}
		}
		if len(held) > 0 {
			add("FSMO roles on it: " + strings.Join(held, ", ") + ".")
		} else {
			add("It holds no FSMO roles.")
		}
	}
	var dcs []string
	for _, p := range o.DCs {
		n := p.Name
		if p.Site != "" {
			n += " (" + p.Site + ")"
		}
		dcs = append(dcs, n)
	}
	add(plural(len(o.DCs), "domain controller") + " in the domain: " + strings.Join(dcs, ", ") + ".")
	add(tgtLine())
}

// longLine is errLine: a text over 120 characters shows its first sentence
// with Details, which opens the whole text in a right-side drawer (rule 330).
func (d *DomainControllers) longLine(text string, tone ui.Tone) ui.Widget {
	l := ui.Text(text, 12.5, ui.WeightNormal, tone)
	l.Wrap = true
	if len([]rune(text)) <= 120 {
		return l
	}
	l.Text = errHead(text)
	row := ui.HBox(6, l, ui.NewLinkButton("Details", func() { openDetails(d.ctx, "Details", text) }))
	row.Align = ui.AlignCenter
	return row
}

// errHead is the page's errHead: the first sentence of 20 to 110
// characters, or the first 100 cut at a word, with an ellipsis.
func errHead(t string) string {
	r := []rune(t)
	for i := 19; i < len(r) && i < 110; i++ {
		if (r[i] == '.' || r[i] == ';' || r[i] == ':') && (i+1 == len(r) || r[i+1] == ' ' || r[i+1] == '\n' || r[i+1] == '\t') {
			return string(r[:i+1])
		}
	}
	if len(r) > 100 {
		r = r[:100]
	}
	s := string(r)
	if i := strings.LastIndexAny(s, " \t\n"); i > 0 {
		s = s[:i]
	}
	return s + "…"
}

// findingRow is dcFindingRow.
func (d *DomainControllers) findingRow(f DcFinding) ui.Widget {
	chip := ui.NewChip("Note", ui.ChipNeutral)
	switch f.Severity {
	case "blocker":
		chip = ui.NewChip("Blocks", ui.ChipDanger)
	case "warning":
		chip = ui.NewChip("Review", ui.ChipWarning)
	}
	txt := ui.VBox(2, d.longLine(f.Message, ui.ToneText))
	if f.Action != "" {
		txt.Children = append(txt.Children, formHelp(f.Action))
	}
	row := ui.HBox(8, chip, grow(txt))
	return row
}

// doSave is #dcSave.
func (d *DomainControllers) doSave() {
	f := d.formSource()
	if f == nil {
		return
	}
	wave, _ := strconv.Atoi(strings.TrimSpace(d.waveF.Value))
	body := d.userBody()
	body["id"] = d.edit
	body["kind"] = f.kind
	body["name"] = strings.TrimSpace(d.nameF.Value)
	readFor := append(d.state.ReadFor, "", "")
	switch {
	case f.kind == "forest":
		body["source"] = ""
	case f.plan != nil:
		body["source"] = f.plan.Source
	default:
		src := strings.TrimSpace(d.srcF.Value)
		if src == "" {
			src = readFor[0]
		}
		body["source"] = src
	}
	if f.plan != nil {
		body["target"] = f.plan.Target
	} else {
		dst := strings.TrimSpace(d.dstF.Value)
		if dst == "" {
			dst = readFor[1]
		}
		body["target"] = dst
	}
	if u, _ := body["user"].(string); u == "" && d.state.User != "" {
		body["user"] = d.state.User
	}
	body["wave"] = wave
	body["settings"] = d.settingsFromForm(f)
	if ju := strings.TrimSpace(d.joinU.Value); ju != "" {
		body["joinUser"] = ju
	}
	if jp := d.joinP.Value; jp != "" {
		body["joinPassword"] = jp
	}
	d.joinP.SetValue("")
	d.post("save", body, d.saySave, func(err error, raw json.RawMessage) {
		if err != nil {
			return
		}
		var out struct {
			Plan struct {
				Name string `json:"name"`
			} `json:"plan"`
		}
		_ = json.Unmarshal(raw, &out)
		name := out.Plan.Name
		if name == "" {
			name = "the plan"
		}
		d.edit, d.formKey = "", ""
		d.saySave("Saved "+name+". Check the domain, then build.", false)
	})
}

// The step bar (initDcStepper and initCardStepper).

// skips is dcWizardSkips.
func (d *DomainControllers) skips(i int) string {
	if i == 3 && d.kind != "replace" {
		return "Not needed"
	}
	if i == 4 {
		if d.kind == "forest" {
			return "Not needed"
		}
		if f := d.formSource(); f != nil && f.tgt != nil && f.tgt.DomainJoined {
			return "Already joined"
		}
	}
	return ""
}

func (d *DomainControllers) stepOff(i int) bool { return i > 0 && d.formSource() == nil }

func (d *DomainControllers) nextStep(from int) int {
	for i := from + 1; i < len(d.panes); i++ {
		if d.skips(i) == "" && !d.stepOff(i) {
			return i
		}
	}
	return -1
}

func (d *DomainControllers) prevStep(from int) int {
	for i := from - 1; i >= 0; i-- {
		if d.skips(i) == "" && !d.stepOff(i) {
			return i
		}
	}
	return -1
}

func (d *DomainControllers) goStep(i int) {
	if i < 0 || i >= len(d.panes) {
		return
	}
	if d.stepOff(i) {
		i = 0
	}
	d.step = i
	d.syncStepper()
	d.relayout()
}

// syncMilestone is syncMilestone: reading the servers moves to step 2 once.
func (d *DomainControllers) syncMilestone(m int) {
	if m == 0 && d.lastMile > 0 {
		d.step = 0
	} else if m > d.lastMile && !d.showAll {
		d.step = m
	}
	d.lastMile = m
	d.syncStepper()
}

func (d *DomainControllers) syncStepper() {
	if d.stepOff(d.step) {
		d.step = 0
	}
	names := []string{"Servers and account", "New DC", "FSMO, time and DNS", "Address and clients", "Join domain", "Review and save"}
	switch d.kind {
	case "forest":
		names[0], names[1], names[2] = "Server and account", "New forest", "Time and DNS"
	case "add":
		names[2] = "DNS forwarders"
	}
	f := d.formSource()
	for i, st := range d.stepper.Steps {
		st.Name, st.Sum = names[i], d.skips(i)
		switch {
		case i == d.step:
			st.State = ui.StepCurrent
		case d.stepOff(i):
			st.State = ui.StepTodo
		case f != nil && (i == 0 || d.skips(i) != "" || i < d.step):
			st.State = ui.StepDone
		default:
			st.State = ui.StepOpen
		}
	}
	d.stepper.Hidden = d.showAll
	for i, p := range d.panes {
		p.Hidden = !d.showAll && i != d.step
		if i > 0 && f == nil {
			p.Hidden = true
		}
	}
	d.joinSkipped.Hidden = !(f != nil && f.tgt != nil && f.tgt.DomainJoined)
	if d.showAll {
		d.viewB.Text = "Use guided setup"
	} else {
		d.viewB.Text = "Show all steps"
	}
	prev, next := d.prevStep(d.step), d.nextStep(d.step)
	d.back.Hidden = d.showAll || prev < 0
	last := len(d.panes) - 1
	d.next.Hidden = d.showAll || d.step >= last
	d.next.Disabled = next < 0 || f == nil
	target := next
	if target < 0 && d.step+1 <= last {
		target = d.step + 1
	}
	if target >= 0 {
		d.next.Text = "Next: " + names[target]
	}
	switch {
	case d.showAll:
		d.why.Text = "All six steps are open on one page."
	case f == nil && d.kind == "forest":
		d.why.Text = "Enter the server and its built-in Administrator, then select Read the server."
	case f == nil && d.kind == "add":
		d.why.Text = "Enter a DC of the domain and the new server, then select Read both servers."
	case f == nil:
		d.why.Text = "Enter the old DC and the new server, then select Read both servers."
	case d.step == 5:
		d.why.Text = "Review the checks and select Save the plan."
	default:
		d.why.Text = ""
	}
}

func (d *DomainControllers) openAbout() {
	if d.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Domain controllers", ui.VBox(10,
		formHelp("Replace a domain controller with a new one, add a domain controller to a domain, or create a new forest on a new server. The domain is checked before every change. Nothing is installed on any server, and a DC is never cloned or copied.")))
	dr.Kind = ui.DrawerFold
	dr.Open(d.ctx)
}

// openLog is the Activity fold as a right-side drawer (rule 330).
func (d *DomainControllers) openLog() {
	if d.ctx == nil {
		return
	}
	w := &cvLogWin{count: -1}
	w.text = &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, Radius: 8, Fill: logFill, Line: logLine, Ink: logInk}
	w.text.MinH, w.text.Rows = 360, 24
	copyB := ui.SecondaryButton("Copy all", "", func() {
		if d.ctx != nil && d.ctx.Host != nil {
			d.ctx.Host.SetClipboardText(w.text.Value)
		}
	})
	closeB := ui.SecondaryButton("Close", "", nil)
	w.d = ui.NewDrawer("Activity", w.text, copyB, closeB)
	w.d.Width = ui.DrawerWide
	var log []string
	if d.state != nil {
		log = d.state.Logs
	}
	w.sync(log)
	d.logW = w
	cl := w.d.Open(d.ctx)
	done := func() { d.logW = nil; cl() }
	closeB.OnClick = done
	w.d.OnClose = done
}

func (d *DomainControllers) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (d *DomainControllers) Layout(x *ui.Ctx, rc ui.Rect) {
	d.ctx = x
	d.Bounds = rc
	d.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (d *DomainControllers) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &d.Node) }

func (d *DomainControllers) Event(*ui.Ctx, *ui.Event) bool { return false }
