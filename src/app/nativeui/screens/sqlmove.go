package screens

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Move SQL databases (the page's #tabSql, sq*, rule 72): both SQL Servers
// are read once (read only), each database gets a suggested way to move
// that the operator can change, and a plan then runs on this computer:
// the first copies, log shipping, tests, cutover and roll back, all
// through /api/sql/*. Passwords are cleared from the fields at once and
// kept in memory on this computer only. The form keeps the page's five
// steps on the shared step bar (rule 124); each saved plan shows as a card
// with its databases in the one-line list, and the ticked or picked
// databases show in the pinned details pane with their Tasks.

// SqEndpoint is sqlEndpoint: a server and how this computer signs in.
type SqEndpoint struct {
	Server string `json:"server"`
	Auth   string `json:"auth"`
	User   string `json:"user"`
}

// SqDbFacts is what was read of one database (sqlDatabase).
type SqDbFacts struct {
	Name     string  `json:"name"`
	Recovery string  `json:"recovery"`
	DataMB   float64 `json:"dataMB"`
	LogMB    float64 `json:"logMB"`
	AG       string  `json:"ag"`
	// AutoClose is the database's AUTO_CLOSE setting.
	AutoClose bool `json:"autoClose"`
}

// SqInstance is what was read of one SQL Server (sqlInstance).
type SqInstance struct {
	Server         string      `json:"server"`
	Machine        string      `json:"machine"`
	Version        string      `json:"version"`
	Edition        string      `json:"edition"`
	ServiceAccount string      `json:"serviceAccount"`
	ReadAt         string      `json:"readAt"`
	Databases      []SqDbFacts `json:"databases"`
}

// SqChoice is sqlChoice: the suggested way and why, and the ways a
// database cannot use with the reason.
type SqChoice struct {
	Method      string            `json:"method"`
	Why         string            `json:"why"`
	Unavailable map[string]string `json:"unavailable"`
}

// SqObjectItem is one server object and what happens to it.
type SqObjectItem struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Action string `json:"action"`
	Detail string `json:"detail"`
}

// SqConfigDiff is a server setting that differs.
type SqConfigDiff struct {
	Name    string `json:"name"`
	Old     string `json:"old"`
	New     string `json:"new"`
	Default bool   `json:"default"`
}

// SqSuggest is sqlSuggestion.
type SqSuggest struct {
	BackupPath    string `json:"backupPath"`
	BackupWhy     string `json:"backupWhy"`
	DataPath      string `json:"dataPath"`
	LogPath       string `json:"logPath"`
	PathWhy       string `json:"pathWhy"`
	SyncWhy       string `json:"syncWhy"`
	AliasZone     string `json:"aliasZone"`
	ObjectsWhy    string `json:"objectsWhy"`
	DisableJobs   bool   `json:"disableJobs"`
	DisableJobWhy string `json:"disableJobWhy"`
}

// SqRead is sqlReadView: both servers as read.
type SqRead struct {
	Source  *SqInstance           `json:"source"`
	Target  *SqInstance           `json:"target"`
	Choices map[string]SqChoice   `json:"choices"`
	Objects []SqObjectItem        `json:"objects"`
	Config  []SqConfigDiff        `json:"config"`
	Counts  map[string]int        `json:"counts"`
	Suggest SqSuggest             `json:"suggest"`
	Errors  map[string]string     `json:"errors"`
	Reasons map[string]SqDbReason `json:"reasons"`
}

// SqDbReason is why a database cannot move, or a warning about it.
type SqDbReason struct {
	Off string `json:"off"`
}

// SqDB is one database of a plan (sqlDB).
type SqDB struct {
	Name       string `json:"name"`
	TargetName string `json:"targetName"`
	Method     string `json:"method"`
	Wave       int    `json:"wave"`
	State      string `json:"state"`
	Step       string `json:"step"`
	Error      string `json:"error"`
	Seeded     string `json:"seeded"`
	LastRound  string `json:"lastRound"`
	CutoverAt  string `json:"cutoverAt"`
	NextTry    string `json:"nextTry"`
	// CutoverMissed is a cutover time that passed while the application was
	// closed or the plan was paused (rule 408).
	CutoverMissed string `json:"cutoverMissed"`
	Facts         struct {
		AG string `json:"ag"`
	} `json:"facts"`
	TestedAt string  `json:"testedAt"`
	Test     *SqTest `json:"test"`
	Sync     string  `json:"sync"`
	QueueKB  float64 `json:"queueKB"`
	Note     string  `json:"note"`
	// NewOff is set when a roll back stopped half way and nobody can use the
	// database: it is offline on both servers (rule 526).
	NewOff bool `json:"newOff"`
	// Gap: a part of the log is missing, so only Copy again goes on (rule 549).
	Gap bool `json:"gap"`
	// SourceHeld is "review" when the last cutover failed and the old
	// database may still be read-only.
	SourceHeld string `json:"sourceHeld"`
}

// SqTest is a database's test copy.
type SqTest struct {
	Name string `json:"name"`
}

// SqDag is a plan's distributed availability group link.
type SqDag struct {
	Name     string `json:"name"`
	SourceAG string `json:"sourceAg"`
	CutAt    string `json:"cutAt"`
	Removed  string `json:"removed"`
}

// SqPlan is a saved plan (sqlPlan).
type SqPlan struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Source      SqEndpoint `json:"source"`
	Target      SqEndpoint `json:"target"`
	SyncMinutes int        `json:"syncMinutes"`
	Paused      bool       `json:"paused"`
	Alias       struct {
		Name      string `json:"name"`
		AtCutover bool   `json:"atCutover"`
	} `json:"alias"`
	AliasState *struct {
		ChangedAt string `json:"changedAt"`
		Restored  string `json:"restored"`
	} `json:"aliasState"`
	DAGs        []SqDag        `json:"dags"`
	Databases   []SqDB         `json:"databases"`
	ObjectItems []SqObjectItem `json:"objectItems"`
	ObjectsNote string         `json:"objectsNote"`
	Note        string         `json:"note"`
}

// SqState is GET /api/sql/state's sql.
type SqState struct {
	Plans   []SqPlan          `json:"plans"`
	Running map[string]string `json:"running"`
	Ready   map[string]string `json:"ready"`
	Read    *SqRead           `json:"read"`
	Reading bool              `json:"reading"`
	Message string            `json:"message"`
	Failed  bool              `json:"failed"`
	Logs    []string          `json:"logs"`
	Signed  string            `json:"signedInAccount"`
}

func (s *SqState) plan(id string) *SqPlan {
	if s == nil {
		return nil
	}
	for i := range s.Plans {
		if s.Plans[i].ID == id {
			return &s.Plans[i]
		}
	}
	return nil
}

// sqMethodText, sqStateText and sqAuthNames are the page's words.
var sqMethodText = map[string]string{"backup": "Backup and restore at cutover", "logship": "Log shipping", "dag": "Distributed availability group"}
var sqMethodOrder = []string{"backup", "logship", "dag"}
var sqStateText = map[string]string{"waiting": "Waiting", "seeding": "First copy", "ready": "In sync", "syncing": "Shipping the log", "testing": "Test copy online", "cutting": "Cutting over", "done": "Cut over", "failed": "Failed", "rolledback": "Rolled back"}

// sqSize is sqSize: MB below a GB, else GB to one decimal.
func sqSize(mb float64) string {
	if mb >= 1024 {
		return strconv.FormatFloat(math.Round(mb/102.4)/10, 'f', -1, 64) + " GB"
	}
	return strconv.Itoa(int(math.Round(mb))) + " MB"
}

// sqAuth is sqAuthBox: Connect as My current sign-in, a different
// Windows account or a SQL Server login, with the account fields.
type sqAuth struct {
	mode          string
	cur, win, sql *radioOpt
	user, pass    *ui.TextField
	fields        *ui.Box
	why           *ui.Label
	box           *ui.Box
	signed        func() string
	relayout      func()
}

func newSqAuth(signed func() string, relayout func()) *sqAuth {
	a := &sqAuth{mode: "current", signed: signed, relayout: relayout}
	a.cur = &radioOpt{Text: "My current sign-in", On: true}
	a.win = &radioOpt{Text: "A different Windows account"}
	a.sql = &radioOpt{Text: "A SQL Server login"}
	a.cur.OnPick = func() { a.set("current") }
	a.win.OnPick = func() { a.set("windows") }
	a.sql.OnPick = func() { a.set("sql") }
	a.user, a.pass = formInput(`DOMAIN\user`, 0), formInput("", 0)
	a.pass.Password = true
	a.fields = newEqualCols(3, 12).box(cardField("Account", a.user), cardField("Password", a.pass), ui.Spacer())
	a.why = formHelp("")
	a.why.Wrap = true
	head := ui.HBox(11.2, mgLabel("Connect as"), a.cur, a.win, a.sql)
	head.Align, head.Wrap = ui.AlignCenter, true
	a.box = ui.VBox(8, head, a.fields, a.why)
	a.sync()
	return a
}

func (a *sqAuth) set(m string) {
	a.mode = m
	a.sync()
	if a.relayout != nil {
		a.relayout()
	}
}

func (a *sqAuth) sync() {
	a.cur.On, a.win.On, a.sql.On = a.mode == "current", a.mode == "windows", a.mode == "sql"
	if s := a.signed(); s != "" {
		a.cur.Text = "My current sign-in (" + s + ")"
	} else {
		a.cur.Text = "My current sign-in"
	}
	a.fields.Hidden = a.mode == "current"
	a.user.Placeholder = `DOMAIN\user`
	if a.mode == "sql" {
		a.user.Placeholder = "SQL Server login"
	}
	switch a.mode {
	case "windows":
		a.why.Text = "The account is used on that SQL Server's own computer (PowerShell remoting), where it signs in to SQL Server with Windows authentication."
	case "sql":
		a.why.Text = "Connects directly with SQL Server authentication."
	default:
		a.why.Text = ""
	}
	a.why.Hidden = a.why.Text == ""
}

// endpoint is sqEndpoint.
func (a *sqAuth) endpoint(server string) SqEndpoint {
	e := SqEndpoint{Server: strings.TrimSpace(server), Auth: a.mode}
	if a.mode != "current" {
		e.User = strings.TrimSpace(a.user.Value)
	}
	return e
}

// box lays ws out as the equal columns.
func (c *equalCols) box(ws ...ui.Widget) *ui.Box {
	c.Children, c.Top = ws, true
	return ui.VBox(0, c)
}

// sqDbForm is sqForm: the operator's changes to the suggestion.
type sqDbForm struct {
	methods map[string]string
	waves   map[string]int
	names   map[string]string
	touched map[string]bool
}

func newSqDbForm() sqDbForm {
	return sqDbForm{methods: map[string]string{}, waves: map[string]int{}, names: map[string]string{}, touched: map[string]bool{}}
}

// SqlMove is the screen.
type SqlMove struct {
	ui.Node
	api API
	// Post runs fn on the UI thread; Relayout lays the window out again.
	Post     func(func())
	Relayout func()
	// OpenJobs shows the plan's row in Jobs (asOpenFor task:sql:ID).
	OpenJobs func(key string)
	Now      func() time.Time
	// Places remembers the details pane and the database picked.
	Places *Places

	ctx   *ui.Ctx
	stop  chan struct{}
	state *SqState
	busy  bool

	pick     map[string]bool
	form     sqDbForm
	readKey  string
	dbSig    string
	objSig   string
	plansSig string
	planPick map[string]map[string]bool
	paneKey  string
	// paneOne has a clicked row shown while others are ticked (sqPaneOne).
	paneOne bool
	// cutTicks are the ticks that a cutover of one database borrowed; its
	// window gives them back when it closes (sqTicksBorrow).
	cutTicks map[string]map[string]bool
	scroll   *ui.Scroll
	openPlan planPick
	cards    map[string]ui.Widget
	step     int
	showAll  bool
	lastMile int
	logW     *logDrawer

	notice                         *ui.Label
	plans                          *ui.Box
	newBox                         *ui.Box
	stepper                        *ui.Stepper
	panes                          []*ui.Box
	rest                           *ui.Box // the panes after the first
	srcF, dstF                     *ui.TextField
	srcA, dstA                     *sqAuth
	readB                          *ui.Button
	readStatus                     *ui.Label
	facts                          *ui.Box
	dbBox                          *ui.Box
	pickAll                        *ui.Checkbox
	offRow                         ui.Widget
	offLink                        *ui.LinkButton
	offList                        []string
	pickCount                      *ui.Label
	objBox                         *ui.Box
	objTicks                       map[string]*ui.Checkbox
	cfgTicks                       map[string]*ui.Checkbox
	backupF                        *ui.TextField
	backupNote                     *ui.Label
	checkFolderB                   *ui.Button
	folderStatus                   *ui.Label
	dataF, logF                    *ui.TextField
	syncS, concS, modeS            *ui.Select
	startAtF                       *ui.TextField
	startAtBox                     *ui.Box
	suggestNote                    *ui.Label
	aliasName, aliasZone, aliasDNS *ui.TextField
	aliasSpn, aliasAuto            *ui.Checkbox
	nameF                          *ui.TextField
	findings                       *ui.Box
	checkB, startB                 *ui.Button
	confirm                        *ui.ConfirmTick
	startStatus                    *ui.Label
	back, next, viewB              *ui.Button
	why                            *ui.Label

	lists      map[string]*ui.List
	planStatus map[string]string
	planSaid   map[string]time.Time // when each was said (sqSaid)
	planRan    map[string]bool      // its step was seen running since
	planBad    map[string]bool
	planPass   map[string]map[string]*ui.TextField
	pane       *ui.DetailsPane
	paneBody   *ui.Box
	tasks      *ui.TaskList
	cutTick    *ui.ConfirmTick
	lastDialog *ui.ConfirmTick
	sugg       map[*ui.TextField]string
}

// NewSqlMove makes the screen; Start reads /api/sql/state.
func NewSqlMove(api API) *SqlMove {
	s := &SqlMove{api: api, Now: time.Now, pick: map[string]bool{}, form: newSqDbForm(), planPick: map[string]map[string]bool{},
		objTicks: map[string]*ui.Checkbox{}, cfgTicks: map[string]*ui.Checkbox{}, lists: map[string]*ui.List{},
		planStatus: map[string]string{}, planSaid: map[string]time.Time{}, planRan: map[string]bool{}, planBad: map[string]bool{}, planPass: map[string]map[string]*ui.TextField{}}
	s.notice = ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	s.notice.Wrap, s.notice.Hidden = true, true
	s.plans = ui.VBox(8.4)
	s.plans.Hidden = true
	s.build()
	activity := ui.HBox(0, foldText("Activity", 14, false, "#1b2333", s.openLog), ui.Spacer())
	body := ui.VBox(7, s.plans, s.newBox, activity)
	sc := ui.NewScroll(body)
	s.scroll = sc
	sc.Grow = 1
	s.paneBody = ui.VBox(8)
	s.tasks = &ui.TaskList{}
	s.pane = ui.NewDetailsPane(s.paneBody, s.tasks)
	pagePane(s.pane, "sq", func() *Places { return s.Places }, s.relayout)
	s.pane.Hidden = true
	card := ui.NewToolCard("Move SQL databases", s.openAbout, s.notice, sc, ui.NewDockBar(s.pane)).AsDock(10)
	card.Grow = 1
	s.Children = []ui.Widget{card}
	s.Grow = 1
	return s
}

func (s *SqlMove) onUI(fn func()) {
	if s.Post != nil {
		s.Post(fn)
	} else {
		fn()
	}
}

func (s *SqlMove) relayout() {
	if s.Relayout != nil {
		s.Relayout()
	} else if s.ctx != nil && s.ctx.UI != nil {
		s.ctx.UI.Layout()
	}
}

// Ctx is the window's context once laid out.
func (s *SqlMove) Ctx() *ui.Ctx { return s.ctx }

// Start reads the state now and every 3 seconds until Stop (the page's
// timer while the tool shows).
func (s *SqlMove) Start() {
	if s.stop != nil {
		return
	}
	s.stop = make(chan struct{})
	stop := s.stop
	go func() {
		for {
			s.load()
			select {
			case <-stop:
				return
			case <-time.After(3 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (s *SqlMove) Stop() {
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
}

// RefreshList is F5: read the plans again.
func (s *SqlMove) RefreshList() { go s.load() }

func (s *SqlMove) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out struct {
		SQL *SqState `json:"sql"`
	}
	err := s.api.Get(ctx, "/api/sql/state", &out)
	var st struct {
		UI struct {
			ConfirmStyle string `json:"confirmStyle"`
		} `json:"ui"`
	}
	errSt := s.api.Get(ctx, "/api/state", &st)
	s.onUI(func() {
		if errSt == nil {
			noteConfirmStyle(st.UI.ConfirmStyle)
		}
		if err == nil && out.SQL != nil {
			s.state = out.SQL
			s.render()
			s.relayout()
		}
	})
}

// post is sqPost: one request at a time; its answer or refusal shows in
// the status given, and the state is read again.
func (s *SqlMove) post(path string, body any, status func(string, bool), done func(err error, raw json.RawMessage)) {
	if s.busy {
		return
	}
	s.busy = true
	if status != nil {
		status("", false)
	}
	s.syncButtons()
	api := s.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := api.Post(ctx, "/api/sql/"+path, body, &raw)
		s.onUI(func() {
			s.busy = false
			if status != nil {
				msg := ""
				if err != nil {
					msg = err.Error()
				} else {
					var m struct {
						Message string `json:"message"`
					}
					_ = readJSON(raw, &m)
					msg = m.Message
				}
				status(msg, err != nil)
			}
			if done != nil {
				done(err, raw)
			}
			s.plansSig = ""
			s.render()
			s.relayout()
		})
		s.load()
	}()
}

func sqSay(l *ui.Label) func(string, bool) {
	return func(t string, bad bool) {
		l.Text, l.Hidden = t, t == ""
		l.Tone = ui.ToneMuted
		if bad {
			l.Tone = ui.ToneBad
		}
	}
}

func (s *SqlMove) signed() string {
	if s.state != nil {
		return s.state.Signed
	}
	return ""
}

// view is sqView: both servers as read, or nil.
func (s *SqlMove) view() *SqRead {
	if s.state == nil || s.state.Read == nil || s.state.Read.Source == nil || s.state.Read.Target == nil {
		return nil
	}
	return s.state.Read
}

func sqHeading(t string) *ui.Label { return bodyText(t, 14, ui.WeightBold, "#1b2942") }

// sqFold is a fold's line on this form, which opens as a side drawer.
func sqFold(text string, open func()) ui.Widget {
	return ui.HBox(0, foldText(text, 12, false, "#52647c", open), ui.Spacer())
}

// sqServer is .sq-server: one server's name and sign-in in a card.
func sqServer(label string, f *ui.TextField, a *sqAuth) ui.Widget {
	b := ui.VBox(8, boxField(label, f), a.box)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#d9e1ec"), ui.TwinFill), Radius: 8, Padding: ui.Insets{Top: 16, Right: 8, Bottom: 8, Left: 8}}
	}
	return b
}

func (s *SqlMove) build() {
	s.stepper = ui.NewStepper("Servers", "Databases", "Server objects", "Copy and cutover", "Review and start")
	s.stepper.OnPick = func(i int) { s.goStep(i) }

	// 1. Servers.
	s.srcF = formInput(`OLDSQL or OLDSQL\INSTANCE`, 0)
	s.dstF = formInput(`NEWSQL or NEWSQL\INSTANCE`, 0)
	s.srcA = newSqAuth(s.signed, s.relayout)
	s.dstA = newSqAuth(s.signed, s.relayout)
	servers := newEqualCols(2, 8.4)
	servers.Stretch = true
	servers.Children = []ui.Widget{sqServer("Old SQL Server", s.srcF, s.srcA), sqServer("New SQL Server", s.dstF, s.dstA)}
	s.readB = ui.PrimaryButton("Read both servers", s.doRead)
	s.readStatus = formHelp("")
	s.readStatus.Hidden = true
	readRow := ui.HBox(10, s.readB, grow(s.readStatus))
	readRow.Align = ui.AlignCenter
	p0 := ui.VBox(8, stepHead(sqHeading("1. Servers"), servers), readRow)

	// 2. Databases.
	s.pickAll = ui.NewCheckbox("", false, func(on bool) {
		if v := s.view(); v != nil {
			for _, d := range v.Source.Databases {
				if s.canPick(d.Name) {
					s.pick[d.Name] = on
				}
			}
		}
		s.dbSig = ""
		s.renderDbs()
		s.syncButtons()
		s.relayout()
	})
	s.pickAll.Label = "Tick every database that can move"
	s.dbBox = ui.VBox(0)
	s.offLink = foldText("", 12, false, "#52647c", func() {
		if s.ctx == nil {
			return
		}
		body := ui.VBox(6)
		for _, t := range s.offList {
			body.Children = append(body.Children, formHelp(t))
		}
		dr := ui.NewDrawer(s.offLink.Text, body)
		dr.Kind = ui.DrawerFold
		dr.Open(s.ctx)
	})
	s.pickCount = formHelp("")
	s.offRow = spaceOver(6, 0, ui.HBox(0, s.offLink, ui.Spacer()))
	p1 := ui.VBox(0, sqHeading("2. Databases"), spaceOver(7, 0, s.dbBox), s.offRow, spaceOver(1, 0, s.pickCount))

	// 3. Logins, jobs and other server objects.
	s.objBox = ui.VBox(9)
	p2 := ui.VBox(8, sqHeading("3. Logins, jobs and other server objects"), s.objBox)

	// 4. Copy and cutover.
	s.backupF = formInput(`\\fileserver\share\SQLMove`, 0)
	s.backupF.OnChange = func(string) { s.syncButtons(); s.relayout() }
	s.backupNote = formHelp("")
	s.backupNote.Hidden = true
	browse := PathBrowse(s.api, s.Post, s.backupF, s.backupNote, PathPick{Title: "Choose the backup folder both SQL Servers can reach"})
	brow := ui.HBox(4, capWide(520, s.backupF), browse)
	brow.Align = ui.AlignCenter
	s.checkFolderB = ui.SecondaryButton("Check backup folder", "", s.doCheckFolder)
	s.folderStatus = formHelp("")
	s.folderStatus.Hidden = true
	frow := ui.HBox(10, s.checkFolderB, grow(s.folderStatus))
	frow.Align = ui.AlignCenter
	s.dataF, s.logF = formInput("", 0), formInput("", 0)
	s.syncS = pageSelect([]ui.Option{{Value: "5", Text: "5 minutes"}, {Value: "10", Text: "10 minutes"}, {Value: "15", Text: "15 minutes"}, {Value: "30", Text: "30 minutes"}, {Value: "60", Text: "hour"}}, "15")
	s.concS = pageSelect([]ui.Option{{Value: "1", Text: "1"}, {Value: "2", Text: "2"}, {Value: "3", Text: "3"}, {Value: "4", Text: "4"}}, "2")
	s.modeS = pageSelect([]ui.Option{{Value: "now", Text: "Now"}, {Value: "at", Text: "At a time I choose"}}, "now")
	s.startAtF = whenInput(0)
	s.startAtBox = ui.VBox(0, cardField("Start at (this computer's time)", s.startAtF))
	s.startAtBox.Hidden = true
	s.modeS.OnChange = func(v string) { s.startAtBox.Hidden = v != "at"; s.relayout() }
	row1 := newEqualCols(3, 12)
	row1.Top = true
	row1.Children = []ui.Widget{cardField("Data files on the new server", s.dataF), cardField("Log files on the new server", s.logF), cardField("Ship the log every", s.syncS)}
	row2 := newEqualCols(3, 12)
	row2.Top = true
	row2.Children = []ui.Widget{cardField("Databases copied at once", s.concS), cardField("Start the first copies", s.modeS), s.startAtBox}
	s.suggestNote = formHelp("")
	s.aliasName, s.aliasZone, s.aliasDNS = formInput("sql-app", 0), formInput("corp.example.com", 0), formInput("DC1", 0)
	for _, f := range []*ui.TextField{s.aliasName, s.aliasZone, s.aliasDNS} {
		f.OnChange = func(string) { s.relayout() }
	}
	s.aliasSpn = ui.NewCheckbox("Move the alias's Kerberos names (SPNs) to the new server's account", true, nil)
	s.aliasSpn.ColorFn = tickInk("#52647c")
	s.aliasAuto = ui.NewCheckbox("Move the alias when the last database is cut over", true, nil)
	s.aliasAuto.ColorFn = tickInk("#52647c")
	p3 := ui.VBox(0, sqHeading("4. Copy and cutover"), spaceOver(9, 0, cardField("Backup folder both SQL Servers can reach", brow)), s.backupNote,
		spaceOver(9, 0, frow), spaceOver(9, 0, row1), spaceOver(9, 0, row2), s.suggestNote, sqFold("Move a DNS alias at cutover (optional)", s.openAlias))

	// 5. Review and start.
	s.nameF = formInput("Finance SQL to NEWSQL", 0)
	s.nameF.OnChange = func(v string) { s.syncConfirm(); s.syncButtons(); s.relayout() }
	s.findings = ui.VBox(6)
	s.checkB = ui.SecondaryButton("Check the plan", "", s.doCheck)
	s.confirm = ui.NewConfirmTick("I understand this plan starts copying the chosen databases from the old server", func(bool) { s.syncButtons(); s.relayout() })
	s.startB = ui.PrimaryButton("Start", s.doStart)
	s.startStatus = formHelp("")
	s.startStatus.Hidden = true
	startRow := ui.HBox(9, s.checkB, s.confirm, s.startB, grow(s.startStatus))
	startRow.Align = ui.AlignCenter
	p4 := ui.VBox(0, sqHeading("5. Review and start"), spaceOver(9, 0, smallField("Plan name", s.nameF)), s.findings, spaceOver(9, 0, startRow))

	s.panes = []*ui.Box{p0, p1, p2, p3, p4}
	s.facts = ui.VBox(4)
	s.facts.Hidden = true

	s.back = ui.SecondaryButton("Back", "", func() { s.goStep(s.step - 1) })
	s.viewB = ui.SecondaryButton("Show all steps", "", func() {
		s.showAll = !s.showAll
		s.syncStepper()
		s.relayout()
	})
	s.why = formHelp("")
	s.next = ui.PrimaryButton("Next: Databases", func() { s.goStep(s.step + 1) })
	kids := []ui.Widget{bodyText("New SQL migration", 13, ui.WeightBold, "#1b2942"), stepBar(s.stepper), p0, s.facts}
	s.rest = ui.VBox(3, p1, p2, p3, p4)
	kids = append(kids, s.rest)
	s.newBox = wizardCard(append(kids, wizardFoot(s.back, s.viewB, s.why, s.next))...)
	s.syncConfirm()
	s.syncStepper()
}

// syncConfirm is cfmBox's what: the plan's name in the tick box's words,
// and the typed style asks for that name.
func (s *SqlMove) syncConfirm() {
	n := strings.TrimSpace(s.nameF.Value)
	what := "this plan"
	if n != "" {
		what = n
	}
	s.confirm.Text = "I understand " + what + " starts copying the chosen databases from the old server"
	typedAs(s.confirm, n, "Type the plan name to start it")
}

// openAlias is the page's alias fold as a right-side drawer (rule 330).
func (s *SqlMove) openAlias() {
	if s.ctx == nil {
		return
	}
	help := formHelp("Applications that connect through an alias (a DNS CNAME such as sql-app) keep working without a change: the alias is pointed at the new server once every database is cut over, and Roll back points it back. The old server's own name is never changed.")
	fields := newEqualCols(3, 12)
	fields.Top = true
	fields.Children = []ui.Widget{cardField("Alias", s.aliasName), cardField("DNS zone", s.aliasZone), cardField("DNS server", s.aliasDNS)}
	done := ui.PrimaryButton("Done", nil)
	dr := ui.NewDrawer("Move a DNS alias at cutover (optional)", ui.VBox(12, help, fields, s.aliasSpn, s.aliasAuto), done)
	dr.Kind = ui.DrawerFold
	cl := dr.Open(s.ctx)
	done.OnClick = func() { cl(); s.relayout() }
	dr.OnClose = s.relayout
}

// doRead is #sqRead.
func (s *SqlMove) doRead() {
	src, dst := s.srcA.endpoint(s.srcF.Value), s.dstA.endpoint(s.dstF.Value)
	if src.Server == "" || dst.Server == "" {
		sqSay(s.readStatus)("Type both SQL Servers.", true)
		s.relayout()
		return
	}
	sp, dp := s.srcA.pass.Value, s.dstA.pass.Value
	s.srcA.pass.SetValue("")
	s.dstA.pass.SetValue("")
	s.post("read", map[string]any{"source": src, "target": dst, "sourcePassword": sp, "targetPassword": dp}, sqSay(s.readStatus), nil)
}

func (s *SqlMove) choice(name string) (SqChoice, bool) {
	v := s.view()
	if v == nil {
		return SqChoice{}, false
	}
	c, ok := v.Choices[name]
	return c, ok
}

// methodFor is sqMethodFor.
func (s *SqlMove) methodFor(name string) string {
	if m := s.form.methods[name]; m != "" {
		return m
	}
	if c, _ := s.choice(name); c.Method != "" {
		return c.Method
	}
	return "backup"
}

// canPick is sqCanPick: a database whose name is taken on the new server can
// move under a name that is free there (rule 515).
func (s *SqlMove) canPick(name string) bool {
	v := s.view()
	if v == nil {
		return false
	}
	if _, ok := v.Choices[name]; !ok {
		return false
	}
	if v.Reasons[name].Off == "" {
		return true
	}
	want := strings.TrimSpace(s.form.names[name])
	if want == "" {
		return false
	}
	for _, d := range v.Target.Databases {
		if strings.EqualFold(d.Name, want) {
			return false
		}
	}
	return true
}

// picked is sqPicked: the ticked databases that can move.
func (s *SqlMove) picked() []SqDbFacts {
	v := s.view()
	if v == nil {
		return nil
	}
	var out []SqDbFacts
	for _, d := range v.Source.Databases {
		if s.pick[d.Name] && s.canPick(d.Name) {
			out = append(out, d)
		}
	}
	return out
}

// fillSuggestions is sqFillSuggestions: a new read fills the form once.
func (s *SqlMove) fillSuggestions(v *SqRead) {
	key := v.Source.Server + "|" + v.Target.Server + "|" + v.Source.ReadAt
	if key == s.readKey {
		return
	}
	// The same two servers read again (Turn off AUTO_CLOSE does that): what the
	// operator ticked, named and chose stays (rule 521).
	again := strings.HasPrefix(s.readKey, v.Source.Server+"|"+v.Target.Server+"|")
	s.readKey = key
	// A read started in New migration names its servers here too.
	for _, x := range []struct {
		f *ui.TextField
		i *SqInstance
	}{{s.srcF, v.Source}, {s.dstF, v.Target}} {
		if x.i != nil && x.i.Server != "" && strings.TrimSpace(x.f.Value) == "" {
			x.f.SetValue(x.i.Server)
		}
	}
	if !again {
		s.pick, s.form = map[string]bool{}, newSqDbForm()
	}
	var gone []string
	for n, on := range s.pick {
		if on && !s.canPick(n) {
			gone = append(gone, n)
			delete(s.pick, n)
		}
	}
	if len(gone) > 0 {
		sort.Strings(gone)
		are := " are"
		if len(gone) == 1 {
			are = " is"
		}
		s.findings.Children = nil
		sqSay(s.startStatus)(strings.Join(gone, ", ")+are+" no longer chosen: what both servers hold has changed. Look at the list of databases again.", true)
	}
	sg := v.Suggest
	fill := func(f *ui.TextField, val string) {
		if f.Value == "" || f.Value == s.suggested(f) {
			f.SetValue(val)
		}
		s.markSuggested(f, val)
	}
	fill(s.backupF, sg.BackupPath)
	fill(s.dataF, sg.DataPath)
	fill(s.logF, sg.LogPath)
	fill(s.aliasZone, sg.AliasZone)
	if strings.TrimSpace(s.nameF.Value) == "" {
		a, b := v.Source.Machine, v.Target.Machine
		if a == "" {
			a = v.Source.Server
		}
		if b == "" {
			b = v.Target.Server
		}
		s.nameF.SetValue(a + " to " + b)
		s.syncConfirm()
	}
	var parts []string
	if sg.BackupWhy != "" {
		parts = append(parts, "Backup folder: "+sg.BackupWhy)
	}
	if sg.PathWhy != "" {
		parts = append(parts, "Data and log folders: "+sg.PathWhy)
	}
	if sg.SyncWhy != "" {
		parts = append(parts, "Log shipping: "+sg.SyncWhy)
	}
	s.suggestNote.Text = strings.Join(parts, " ")
	s.suggestNote.Hidden = s.suggestNote.Text == ""
	s.objSig, s.dbSig = "", ""
}

// suggested and markSuggested keep each field's last suggested value
// (data-suggested), so a new read refills only what was not changed.
func (s *SqlMove) suggested(f *ui.TextField) string { return s.sugg[f] }
func (s *SqlMove) markSuggested(f *ui.TextField, v string) {
	if s.sugg == nil {
		s.sugg = map[*ui.TextField]string{}
	}
	s.sugg[f] = v
}

// renderFacts is renderSqFacts.
func (s *SqlMove) renderFacts(v *SqRead) {
	s.facts.Children = nil
	for _, x := range []struct {
		who string
		i   *SqInstance
	}{{"Old", v.Source}, {"New", v.Target}} {
		if x.i == nil {
			continue
		}
		var parts []string
		for _, t := range []string{x.i.Edition, "version " + x.i.Version, plural(len(x.i.Databases), "database")} {
			if t != "" && t != "version " {
				parts = append(parts, t)
			}
		}
		if x.i.ServiceAccount != "" {
			parts = append(parts, "service account "+x.i.ServiceAccount)
		}
		row := ui.HBox(4, bodyText(x.who+": "+x.i.Server, 12, ui.WeightBold, "#52647c"), grow(formHelp(strings.Join(parts, ", ")+".")))
		row.Align = ui.AlignCenter
		s.facts.Children = append(s.facts.Children, row)
	}
}

// renderDbs is renderSqDbs: the databases table with each one's tick box,
// size, recovery model, how it moves (with Suggested or Set by you), wave,
// name on the new server and why.
func (s *SqlMove) renderDbs() {
	v := s.view()
	if v == nil {
		return
	}
	sig := s.dbsNow()
	if sig == s.dbSig {
		return
	}
	s.dbSig = sig
	var rows [][]any
	s.offList = nil
	for _, d := range v.Source.Databases {
		d := d
		reason := v.Reasons[d.Name].Off
		ch, ok := v.Choices[d.Name]
		if !ok {
			why := reason
			if why == "" {
				why = "It cannot be moved."
			}
			s.offList = append(s.offList, d.Name+": "+why)
			continue
		}
		can := s.canPick(d.Name)
		cb := ui.NewCheckbox("", s.pick[d.Name] && can, func(on bool) {
			s.pick[d.Name] = on
			s.dbSig = s.dbsNow()
			s.countDbs()
			s.syncButtons()
			s.relayout()
		})
		cb.Label = "Move " + d.Name
		if !can {
			cb.Disabled, cb.Tooltip = true, reason
		}
		var taken *ui.Label // the reason, until the new name is a free one
		name := ui.VBox(2, ui.Text(d.Name, 12.5, ui.WeightBold, ui.ToneText))
		if d.AG != "" {
			name.Children = append(name.Children, formHelp("In "+d.AG))
		}
		var opts []ui.Option
		for _, m := range sqMethodOrder {
			opts = append(opts, ui.Option{Value: m, Text: sqMethodText[m], Disabled: ch.Unavailable[m] != ""})
		}
		sel := pageSelect(opts, s.methodFor(d.Name))
		sel.Label = "How " + d.Name + " moves"
		sel.Grow = 1
		sel.OnChange = func(m string) {
			s.form.methods[d.Name] = m
			s.form.touched[d.Name] = m != ch.Method
			s.dbSig = ""
			s.renderDbs()
			s.syncButtons()
			s.relayout()
		}
		tag := ui.NewChip("Suggested", ui.ChipNeutral)
		if s.form.touched[d.Name] {
			tag.Text = "Set by you"
		}
		wave := formInput("0", 0)
		wave.SetValue(strconv.Itoa(s.form.waves[d.Name]))
		wave.Label = "Wave of " + d.Name
		wave.Grow = 1
		wave.OnChange = func(t string) {
			w, err := strconv.Atoi(strings.TrimSpace(t))
			if err != nil || w < 0 {
				w = 0
			}
			if w > 99 {
				w = 99
			}
			s.form.waves[d.Name] = w
		}
		nm := formInput(d.Name, 0)
		nm.SetValue(s.form.names[d.Name])
		nm.Label = "Name of " + d.Name + " on the new server"
		nm.OnChange = func(t string) {
			s.form.names[d.Name] = strings.TrimSpace(t)
			if taken == nil {
				return
			}
			can := s.canPick(d.Name)
			cb.Disabled, cb.Checked, cb.Tooltip, taken.Hidden = !can, can && s.pick[d.Name], "", can
			if !can {
				cb.Tooltip = reason
			}
			s.dbSig = s.dbsNow()
			s.countDbs()
			s.syncButtons()
			s.relayout()
		}
		nameCol := ui.VBox(2, nm)
		if reason != "" {
			taken = ui.Text(reason, 11.5, ui.WeightNormal, ui.ToneWarn)
			taken.Wrap, taken.Hidden = true, can
			nameCol.Children = append(nameCol.Children, taken)
		}
		why := ch.Why
		if s.form.touched[d.Name] {
			why = "Chosen by you."
		}
		wave.FixedW, wave.Grow = 50, 0 // .sq-wave, 4.5em
		sel.Grow = 0
		moves := ui.HBox(6, sel, tag)
		moves.Align = ui.AlignCenter
		rows = append(rows, []any{cb, name, vmLine(sqSize(d.DataMB + d.LogMB)), vmLine(strings.ToLower(d.Recovery)), moves, wave, nameCol, s.longLine(why, ui.ToneMuted)})
	}
	t := vmTable([]string{"", "Database", "Size", "Recovery", "How it moves", "Wave", "Name on the new server", "Why"}, rows).pickHead(s.pickAll).tall()
	t.Cols.Key = "sqDbRows"
	if len(s.dbBox.Children) == 1 {
		if was, ok := s.dbBox.Children[0].(*vmTableW); ok {
			t.sy = was.sy
		}
	}
	s.dbBox.Children = []ui.Widget{t}
	s.offLink.Text = plural(len(s.offList), "database") + " cannot move"
	s.offRow.Base().Hidden = len(s.offList) == 0
	s.countDbs()
}

// dbsNow is what the databases table shows, to draw it only on a change.
func (s *SqlMove) dbsNow() string {
	sig, _ := json.Marshal([]any{s.readKey, s.pick, s.form.methods, s.form.waves, s.form.names, s.form.touched})
	return string(sig)
}

// countDbs shows how many databases are ticked, and in the heading's box.
func (s *SqlMove) countDbs() {
	v, shown := s.view(), 0
	if v == nil {
		return
	}
	for _, d := range v.Source.Databases {
		if s.canPick(d.Name) {
			shown++
		}
	}
	picked := s.picked()
	s.pickAll.Checked = shown > 0 && len(picked) == shown
	if len(picked) > 0 {
		mb := 0.0
		for _, d := range picked {
			mb += d.DataMB + d.LogMB
		}
		s.pickCount.Text = plural(len(picked), "database") + " chosen, " + sqSize(mb) + "."
	} else {
		s.pickCount.Text = "Tick the databases to move."
	}
}

// renderObjects is renderSqObjects.
func (s *SqlMove) renderObjects(v *SqRead) {
	sig, _ := json.Marshal([]any{s.readKey, v.Counts, v.Config, v.Objects, v.Errors})
	if string(sig) == s.objSig {
		return
	}
	s.objSig = string(sig)
	s.objBox.Children = nil
	s.objTicks = map[string]*ui.Checkbox{}
	c, sg := v.Counts, v.Suggest
	tick := func(id, text string, on bool, why string) {
		cb := ui.NewCheckbox(text, on, nil)
		s.objTicks[id] = cb
		s.objBox.Children = append(s.objBox.Children, cb)
		if why != "" {
			s.objBox.Children = append(s.objBox.Children, formHelp(why))
		}
	}
	express := v.Target != nil && strings.Contains(strings.ToLower(v.Target.Edition), "express")
	tick("logins", "Logins ("+formatCount(c["logins"])+"), with their SIDs and passwords, server roles and permissions", true, sg.ObjectsWhy)
	tick("jobs", "SQL Server Agent jobs ("+formatCount(c["jobs"])+"), created turned off and turned on at cutover", c["jobs"] > 0 && !express, "")
	tick("linked", "Linked servers ("+formatCount(c["linked"])+")", c["linked"] > 0, "")
	tick("operators", "Operators ("+formatCount(c["operators"])+")", c["operators"] > 0, "")
	tick("disableJobs", "Turn the old server's jobs for these databases off at cutover", sg.DisableJobs, sg.DisableJobWhy)
	notes := ui.VBox(3)
	if e := v.Errors["objects"]; e != "" {
		notes.Children = append(notes.Children, &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10},
			Node: ui.Node{Children: []ui.Widget{inkErrLine("Instance objects could not be read: "+e, "#74551f")}}})
	}
	if e := v.Errors["partial"]; e != "" {
		notes.Children = append(notes.Children, &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10},
			Node: ui.Node{Children: []ui.Widget{inkErrLine(e, "#74551f")}}})
	}
	if e := v.Errors["jobs"]; e != "" {
		notes.Children = append(notes.Children, formHelp(e))
	}
	// Server settings that differ: a link that opens their tick boxes in a
	// right-side drawer (rule 330); the ticks stay with the form.
	old := s.cfgTicks
	s.cfgTicks = map[string]*ui.Checkbox{}
	if len(v.Config) > 0 {
		var ticks []ui.Widget
		for _, x := range v.Config {
			on := x.Default
			if o := old[x.Name]; o != nil {
				on = o.Checked
			}
			cb := ui.NewCheckbox(x.Name+": "+x.Old+" on the old server, "+x.New+" on the new one", on, nil)
			s.cfgTicks[x.Name] = cb
			ticks = append(ticks, cb)
		}
		title := "Server settings that differ (" + strconv.Itoa(len(v.Config)) + ")"
		notes.Children = append(notes.Children, sqFold(title, func() {
			if s.ctx == nil {
				return
			}
			done := ui.PrimaryButton("Done", nil)
			dr := ui.NewDrawer(title, ui.VBox(8, ticks...), done)
			dr.Kind = ui.DrawerFold
			cl := dr.Open(s.ctx)
			done.OnClick = cl
		}))
	}
	if len(v.Objects) > 0 {
		groups := map[string][]SqObjectItem{}
		for _, it := range v.Objects {
			a := it.Action
			switch a {
			case "create", "exists", "manual", "conflict":
			default:
				a = "skip"
			}
			groups[a] = append(groups[a], it)
		}
		title := formatCount(len(groups["create"])) + " to create, " + formatCount(len(groups["exists"])) + " already there, " + formatCount(len(groups["manual"])+len(groups["conflict"])) + " by hand"
		notes.Children = append(notes.Children, sqFold(title, func() { s.openObjects(title, groups) }))
	}
	if len(notes.Children) > 0 {
		s.objBox.Children = append(s.objBox.Children, notes)
	}
}

var sqObjectGroups = [][2]string{{"create", "Created on the new server"}, {"conflict", "Different on the new server: left as it is"}, {"manual", "Move by hand"}, {"exists", "Already on the new server"}, {"skip", "Not copied"}}

// openObjects is the page's object list fold as a right-side drawer.
func (s *SqlMove) openObjects(title string, groups map[string][]SqObjectItem) {
	if s.ctx == nil {
		return
	}
	body := ui.VBox(8)
	for _, g := range sqObjectGroups {
		list := groups[g[0]]
		if len(list) == 0 {
			continue
		}
		body.Children = append(body.Children, ui.Text(g[1], 12.5, ui.WeightSemibold, ui.ToneText))
		for _, it := range list {
			t := it.Kind + " " + it.Name
			if it.Detail != "" {
				t += ": " + it.Detail
			}
			l := ui.Text("•  "+t, 12.5, ui.WeightNormal, ui.ToneText)
			l.Wrap = true
			body.Children = append(body.Children, l)
		}
	}
	dr := ui.NewDrawer(title, body)
	dr.Kind = ui.DrawerFold
	dr.Open(s.ctx)
}

// input is sqInput: what check and create send.
func (s *SqlMove) input() map[string]any {
	on := func(id string) bool { c := s.objTicks[id]; return c != nil && c.Checked }
	var cfg []string
	for name, c := range s.cfgTicks {
		if c.Checked {
			cfg = append(cfg, name)
		}
	}
	sort.Strings(cfg)
	if cfg == nil {
		cfg = []string{}
	}
	startAt := "0001-01-01T00:00:00Z"
	if s.modeS.Value == "at" {
		if t, ok := parseLocal(s.startAtF.Value, s.Now().Location()); ok {
			startAt = t.UTC().Format(time.RFC3339)
		}
	}
	sync, _ := strconv.Atoi(s.syncS.Value)
	conc, _ := strconv.Atoi(s.concS.Value)
	dbs := []map[string]any{}
	for _, d := range s.picked() {
		dbs = append(dbs, map[string]any{"name": d.Name, "method": s.methodFor(d.Name), "wave": s.form.waves[d.Name], "targetName": s.form.names[d.Name], "switchToFull": false})
	}
	return map[string]any{
		"name": strings.TrimSpace(s.nameF.Value), "source": s.srcA.endpoint(s.srcF.Value), "target": s.dstA.endpoint(s.dstF.Value),
		"backupPath": strings.TrimSpace(s.backupF.Value), "dataPath": strings.TrimSpace(s.dataF.Value), "logPath": strings.TrimSpace(s.logF.Value),
		"syncMinutes": sync, "concurrency": conc, "startAt": startAt,
		"objects":   map[string]any{"logins": on("logins"), "jobs": on("jobs"), "linkedServers": on("linked"), "operators": on("operators"), "disableSourceJobs": on("disableJobs"), "config": cfg},
		"alias":     map[string]any{"name": strings.TrimSpace(s.aliasName.Value), "zone": strings.TrimSpace(s.aliasZone.Value), "dnsServer": strings.TrimSpace(s.aliasDNS.Value), "spn": s.aliasSpn.Checked, "atCutover": s.aliasAuto.Checked},
		"databases": dbs,
	}
}

func (s *SqlMove) doCheckFolder() {
	i := s.input()
	s.post("checkfolder", map[string]any{"source": i["source"], "target": i["target"], "backupPath": i["backupPath"]}, sqSay(s.folderStatus), nil)
}

// SqFinding is sqlFinding.
type SqFinding struct {
	DB       string `json:"db"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// sqClosingButton turns AUTO_CLOSE off for names on the old server: it asks
// first, then both servers are read again.
func sqClosingButton(ctx func() *ui.Ctx, api API, onUI func(func()), names []string, off bool, done func(error)) *ui.Button {
	b := ui.SecondaryButton("Turn off AUTO_CLOSE", "", nil)
	b.Disabled = off
	b.Tooltip = "Changes this one setting of " + strings.Join(names, ", ") + " on the old server. No data changes, and users stay connected."
	b.OnClick = func() {
		cfmAsk(ctx(), "Turn off AUTO_CLOSE?", []string{"This changes one setting on the old server. No data changes, and users stay connected. Both servers are then read again.", cfmNames(names)}, "Turn off", func() {
			b.Disabled, b.Text = true, "Turning off…"
			go func() {
				c, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				err := api.Post(c, "/api/sql/autoclose", map[string]any{"databases": names}, nil)
				onUI(func() {
					if err != nil {
						b.Disabled, b.Text = false, "Turn off AUTO_CLOSE"
					} else {
						b.Text = "Turned off. Reading both servers again…"
					}
					done(err)
				})
			}()
		})
	}
	return b
}

// renderFindings is renderSqFindings.
func (s *SqlMove) renderFindings(list []SqFinding) {
	s.findings.Children = nil
	if len(list) == 0 {
		s.findings.Children = append(s.findings.Children, formHelp("No problems found."))
		return
	}
	for _, f := range list {
		chip := ui.NewChip("Note", ui.ChipNeutral)
		switch f.Severity {
		case "blocker":
			chip = ui.NewChip("Fix first", ui.ChipDanger)
		case "warning":
			chip = ui.NewChip("Review", ui.ChipWarning)
		case "info":
		default:
			chip.Text = f.Severity
		}
		t := f.Message
		if f.DB != "" {
			t = f.DB + ": " + t
		}
		row := ui.HBox(8, chip, grow(s.longLine(t, ui.ToneText)))
		if f.Code == "auto-close" && f.DB != "" {
			row.Children = append(row.Children, sqClosingButton(func() *ui.Ctx { return s.ctx }, s.api, s.onUI, []string{f.DB}, s.state != nil && s.state.Reading, func(err error) {
				if err != nil {
					sqSay(s.startStatus)(err.Error(), true)
				} else {
					s.findings.Children = nil
					go s.load()
				}
				s.relayout()
			}))
		}
		s.findings.Children = append(s.findings.Children, row)
	}
}

func sqFindingsOf(raw json.RawMessage) ([]SqFinding, bool) {
	var out struct {
		Findings *[]SqFinding `json:"findings"`
	}
	_ = readJSON(raw, &out)
	if out.Findings == nil {
		return nil, false
	}
	return *out.Findings, true
}

func (s *SqlMove) doCheck() {
	s.post("check", s.input(), sqSay(s.startStatus), func(err error, raw json.RawMessage) {
		if f, ok := sqFindingsOf(raw); ok && err == nil {
			s.renderFindings(f)
		}
	})
}

// doStart is #sqStart: the confirmation, then cfmAsk, then create.
func (s *SqlMove) doStart() {
	i := s.input()
	name := i["name"].(string)
	if !cfmOk(s.confirm) {
		return
	}
	i["confirm"] = cfmVal(s.confirm)
	var names []string
	for _, d := range i["databases"].([]map[string]any) {
		names = append(names, d["name"].(string))
	}
	cfmAsk(s.ctx, "Start "+name+"?", []string{"The chosen databases start copying from the old server. Nothing stops there until each database is cut over.", strings.Join(names, ", ")}, "Start", func() {
		s.post("create", i, sqSay(s.startStatus), func(err error, raw json.RawMessage) {
			if f, ok := sqFindingsOf(raw); ok {
				s.renderFindings(f)
			}
			if err == nil {
				s.confirm.Checked = false
				s.pick = map[string]bool{}
				s.dbSig = ""
				sqSay(s.startStatus)("Started. The plan is listed above.", false)
			}
		})
	})
}

// syncButtons is syncSqButtons.
func (s *SqlMove) syncButtons() {
	v := s.view()
	reading := s.state != nil && s.state.Reading
	s.readB.Disabled = s.busy || reading
	n := len(s.picked())
	name := strings.TrimSpace(s.nameF.Value)
	s.checkB.Disabled = s.busy || reading || v == nil || n == 0
	s.checkFolderB.Disabled = s.busy || v == nil || strings.TrimSpace(s.backupF.Value) == ""
	s.startB.Disabled = s.busy || reading || v == nil || n == 0 || name == "" || !cfmOk(s.confirm)
	s.confirm.Hidden = ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"
	s.syncStepper()
}

func (s *SqlMove) goStep(i int) {
	if i < 0 || i >= len(s.panes) {
		return
	}
	if i > 0 && s.view() == nil {
		i = 0
	}
	s.step = i
	s.syncStepper()
	s.relayout()
}

// syncMilestone is the stepper's syncMilestone: reading the servers moves
// to step 2 once.
func (s *SqlMove) syncMilestone(m int) {
	if m == 0 && s.lastMile > 0 {
		s.step = 0
	} else if m > s.lastMile && !s.showAll {
		s.step = m
	}
	s.lastMile = m
	s.syncStepper()
}

var sqStepNames = []string{"Servers", "Databases", "Server objects", "Copy and cutover", "Review and start"}

// syncStepper is initSqlStepper's isDisabled, isDone, summary and hint.
func (s *SqlMove) syncStepper() {
	has := s.view() != nil
	if !has {
		s.step = 0
	}
	n := len(s.picked())
	for i, st := range s.stepper.Steps {
		st.Name, st.Sum = sqStepNames[i], ""
		done := false
		switch i {
		case 0:
			done = has
		case 1:
			done = has && n > 0
			if has && n > 0 {
				st.Sum = strconv.Itoa(n) + " chosen"
			}
		case 2:
			done = has && s.step > 2
		case 3:
			done = has && strings.TrimSpace(s.backupF.Value) != "" && s.step > 3
		}
		switch {
		case i == s.step:
			st.State = ui.StepCurrent
		case i > 0 && !has:
			st.State = ui.StepTodo
		case done:
			st.State = ui.StepDone
		default:
			st.State = ui.StepOpen
		}
	}
	for i, p := range s.panes {
		p.Hidden = !s.showAll && i != s.step
		if i > 0 && !has {
			p.Hidden = true
		}
	}
	s.rest.Hidden = true
	for _, p := range s.panes[1:] {
		s.rest.Hidden = s.rest.Hidden && p.Hidden
	}
	if s.showAll {
		s.viewB.Text = "Use guided setup"
	} else {
		s.viewB.Text = "Show all steps"
	}
	last := len(s.panes) - 1
	s.back.Hidden = s.showAll || s.step == 0
	s.next.Hidden = s.showAll || s.step >= last
	s.next.Disabled = !has
	if s.step < last {
		s.next.Text = "Next: " + sqStepNames[s.step+1]
	}
	switch {
	case s.showAll:
		s.why.Text = "All five steps are open on one page."
	case !has:
		s.why.Text = "Enter both SQL Servers and select Read both servers to continue."
	case s.step == 1 && n == 0:
		s.why.Text = "Tick at least one database to move."
	case s.step == 3 && strings.TrimSpace(s.backupF.Value) == "":
		s.why.Text = "Enter a shared backup folder both SQL Servers can reach."
	case s.step == 4 && ui.ConfirmStyle != "typed":
		s.why.Text = "Check the plan, confirm it, then select Start."
	case s.step == 4:
		s.why.Text = "Check the plan, type the plan name to confirm, then select Start."
	default:
		s.why.Text = ""
	}
}

const sqReadingAgain = "Reading both servers again… Check the plan and Start come back when it is done."

// render is renderSql.
func (s *SqlMove) render() {
	st := s.state
	if st == nil {
		return
	}
	if st.Reading {
		msg := st.Message
		if msg == "" {
			msg = "Reading…"
		}
		sqSay(s.readStatus)(msg, false)
	} else if st.Message != "" && !s.busy {
		sqSay(s.readStatus)(st.Message, st.Failed)
	}
	s.srcA.sync()
	s.dstA.sync()
	v := s.view()
	s.facts.Hidden = v == nil
	// The last step may be on screen while both servers are read again: say
	// so, because what it shows is from before (rule 525).
	if again := s.startStatus.Text == sqReadingAgain; st.Reading && v != nil && !again {
		s.findings.Children = nil
		sqSay(s.startStatus)(sqReadingAgain, false)
	} else if !st.Reading && again {
		sqSay(s.startStatus)("", false)
	}
	if v != nil {
		s.fillSuggestions(v)
		s.renderFacts(v)
		s.renderDbs()
		s.renderObjects(v)
	}
	s.renderPlans()
	s.showPick()
	if s.logW != nil {
		s.logW.set(st.Logs)
	}
	m := 0
	if v != nil {
		m = 1
	}
	s.syncButtons()
	s.syncMilestone(m)
}

// longLine is errLine.
func (s *SqlMove) longLine(text string, tone ui.Tone) ui.Widget {
	return errLineOf(text, 12.5, tone)
}

func (s *SqlMove) openAbout() {
	if s.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Move SQL databases", aboutBox("sqlmove",
		formHelp("Move databases from one SQL Server to another, with their logins, jobs and linked servers. Each database moves the way that suits it: backup and restore at cutover, log shipping that keeps a copy minutes behind, or a distributed availability group for databases already in one. Nothing is installed on either server.")))
	dr.Kind = ui.DrawerFold
	dr.Open(s.ctx)
}

// AboutScreen is the app menu's About this screen.
func (s *SqlMove) AboutScreen() bool { s.openAbout(); return true }

// openLog is the Activity fold as a right-side drawer (rule 330).
func (s *SqlMove) openLog() {
	if s.ctx == nil {
		return
	}
	var log []string
	if s.state != nil {
		log = s.state.Logs
	}
	s.logW = openFoldLog(s.ctx, "Activity", s.api, s.onUI, log, func() { s.logW = nil })
}

func (s *SqlMove) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (s *SqlMove) Layout(x *ui.Ctx, rc ui.Rect) {
	s.ctx = x
	s.Bounds = rc
	s.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (s *SqlMove) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &s.Node) }

func (s *SqlMove) Event(*ui.Ctx, *ui.Event) bool { return false }
