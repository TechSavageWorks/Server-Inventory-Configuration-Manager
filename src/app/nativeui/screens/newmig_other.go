package screens

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The sources other than VMs and servers (renderNwTaskWhat, Where, How and
// the checks): file shares, disk images, SQL Server databases, a Windows
// server's roles and domain controllers. Each ends in a plan in Jobs.

// nwOther is nw.other: the typed answers (nwResetOther). Messages and busy
// flags are never saved with a draft (nwDraftDrop).
type nwOther struct {
	ShareSource     string `json:"shareSource"`
	ShareUser       string `json:"shareUser"`
	ShareTarget     string `json:"shareTarget"`
	ShareTargetUser string `json:"shareTargetUser"`
	ShareFolder     string `json:"shareFolder"`
	ShareAuto       int    `json:"shareAuto"`
	ImgSource       string `json:"imgSource"`
	ImgTarget       string `json:"imgTarget"`
	ImgFormat       string `json:"imgFormat"`
	ImgFormatSet    bool   `json:"imgFormatSet,omitempty"` // chosen in How
	ImgVerify       bool   `json:"imgVerify"`
	SQLOld          string `json:"sqlOld"`
	SQLNew          string `json:"sqlNew"`
	SQLBackup       string `json:"sqlBackup"`
	RoleOld         string `json:"roleOld"`
	RoleNew         string `json:"roleNew"`
	RolePkg         string `json:"rolePkg"`
	DCKind          string `json:"dcKind"`
	DCDomain        string `json:"dcDomain"`
	DCNetbios       string `json:"dcNetbios"`
	DCNetbiosSet    bool   `json:"dcNetbiosSet"`
	DCUser          string `json:"dcUser"`
	DCOld           string `json:"dcOld"`
	DCNew           string `json:"dcNew"`
	// DCIP is who gets the old address when it was chosen here, and DCSpare
	// the free address the old server gets then (rule 499).
	DCIP       string `json:"dcIp,omitempty"`
	DCSpare    string `json:"dcSpare,omitempty"`
	PlanChoice string `json:"planChoice"`

	// Not saved: each read's state and answer, and the forest password
	// until it is sent.
	busy, bad map[string]bool
	shareWait *nwShareWait
	msg       map[string]string
	reading   map[string]bool // a read runs in the background
	roleAsked time.Time       // when Read old server was pressed
	roleSeen  bool            // the program said that this read runs
	said      *saidLine       // the answer of Read old server
	dcPass    string
}

func newOther() *nwOther {
	return &nwOther{ImgFormat: "vhdx", ImgVerify: true, DCKind: "replace", PlanChoice: "new", busy: map[string]bool{}, bad: map[string]bool{}, msg: map[string]string{}, reading: map[string]bool{}}
}

// NwSQLState is the part of GET /api/sql/state New migration reads.
type NwSQLState struct {
	nwReading
	Plans []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"plans"`
	Read *struct {
		Source *struct {
			Server    string `json:"server"`
			Databases []struct {
				Name      string `json:"name"`
				AutoClose bool   `json:"autoClose"`
			} `json:"databases"`
		} `json:"source"`
		Target *struct {
			Server string `json:"server"`
		} `json:"target"`
		Choices map[string]struct {
			Method string `json:"method"`
		} `json:"choices"`
		Reasons map[string]struct {
			Off string `json:"off"`
		} `json:"reasons"`
		Suggest struct {
			BackupPath string `json:"backupPath"`
			DataPath   string `json:"dataPath"`
			LogPath    string `json:"logPath"`
		} `json:"suggest"`
		Counts map[string]int    `json:"counts"`
		Errors map[string]string `json:"errors"`
	} `json:"read"`
}

// NwDCState is the part of GET /api/dc/state New migration reads.
type NwDCState struct {
	nwReading
	Plans []struct {
		ID string `json:"id"`
	} `json:"plans"`
	ReadOld *struct {
		Name string `json:"name"`
	} `json:"readOld"`
	ReadNew *struct {
		Name string `json:"name"`
	} `json:"readNew"`
	ReadFor  [2]string       `json:"readFor"`
	ReadKind string          `json:"readKind"`
	User     string          `json:"user"`
	Suggest  json.RawMessage `json:"suggest"`
}

// dcKindCards is the Domain controllers tool's kind cards.
var dcKindCards = [][3]string{
	{"replace", "Replace a domain controller", "Build a new DC like the old one, move the FSMO roles to it and retire the old DC."},
	{"add", "Add a domain controller", "Promote a new server in a domain you already have. Nothing else changes."},
	{"forest", "Create a new forest", "Make a workgroup server the first DC of a brand-new domain."},
}

// dcNetbiosFrom is dcNetbiosFrom: the domain's first label, upper case.
func dcNetbiosFrom(d string) string {
	l := strings.Split(strings.ToUpper(strings.TrimSpace(d)), ".")[0]
	if len(l) > 15 {
		l = l[:15]
	}
	return strings.TrimRight(l, "-")
}

func (m *NewMigration) o() *nwOther {
	if m.other == nil {
		m.other = newOther()
	}
	return m.other
}

// otherField is a text field bound to one of nw.other's answers.
func (m *NewMigration) otherField(ph string, val *string, nav bool) *ui.TextField {
	f := formInput(ph, 0)
	f.Grow = 1
	f.SetValue(*val)
	f.OnChange = func(s string) {
		*val = s
		if nav {
			m.renderNav()
		}
	}
	return f
}

func (m *NewMigration) two(a, b ui.Widget) {
	// .rp-two: two equal columns, an input no wider than 520 px.
	c := newEqualCols(2, 10)
	c.Top = true
	for _, w := range []ui.Widget{a, b} {
		cap520(w)
		c.Children = append(c.Children, w)
	}
	m.add(c)
}

// cap520 keeps a field's input at most 520 px wide; a field kept between
// renders is only wrapped once.
func cap520(w ui.Widget) {
	f, ok := w.(*ui.Box)
	if !ok || len(f.Children) < 2 {
		return
	}
	if in, ok := f.Children[0].(*ui.Box); ok {
		cap520(in)
		return
	}
	if b, ok := f.Children[1].(*ui.Box); ok && len(b.Children) == 1 && b.Children[0].Base().MaxW == 520 {
		return
	}
	if b, ok := f.Children[1].(*ui.Box); ok && len(b.Children) > 1 && b.Axis == ui.AxisRow {
		b.Children[0].Base().MaxW = 520 // its button follows it
		return
	}
	f.Children[1] = upTo(520, f.Children[1])
}

// readRow is a read button with its answer beside it.
func (m *NewMigration) readRow(key, text, busyText string, fn func()) {
	o := m.o()
	t := text
	if o.busy[key] {
		t = busyText
	}
	b := ui.SecondaryButton(t, "", fn)
	b.Disabled = o.busy[key]
	label := ui.Text(o.msg[key], 12.5, ui.WeightNormal, ui.ToneMuted)
	label.Wrap = true
	if o.bad[key] {
		label.Tone = ui.ToneBad
	}
	var msg ui.Widget = label
	if key == "role" {
		// The step is built again on every state, so the line itself is kept
		// (nwSaid).
		if o.said == nil {
			o.said = newSaidLine(label, func(server string, done func(string, bool)) {
				askTrust(m.ctx, m.api, m.post, server, func(text string, bad bool) { done(text, bad); m.relayout() })
			})
		}
		o.said.Say(o.msg[key], o.bad[key])
		msg = o.said
	}
	row := ui.HBox(10, b, grow(msg))
	row.Align = ui.AlignCenter
	m.add(under8(row))
}

// otherPost runs one of What's reads and shows its answer.
func (m *NewMigration) otherPost(key, path string, body any, ok func(json.RawMessage) string, after func()) {
	o := m.o()
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out json.RawMessage
		err := api.Post(ctx, path, body, &out)
		m.post(func() {
			o.busy[key] = false
			if err != nil {
				o.bad[key], o.msg[key] = true, err.Error()
			} else {
				o.bad[key], o.msg[key] = false, ok(out)
				if after != nil {
					after()
				}
			}
			m.rerender()
		})
	}()
}

func (m *NewMigration) otherFail(key, msg string) {
	o := m.o()
	o.bad[key], o.msg[key] = true, msg
	m.rerender()
}

func (m *NewMigration) otherStart(key, msg string) {
	o := m.o()
	o.busy[key], o.bad[key], o.msg[key] = true, false, msg
	m.rerender()
}

// nwReading is how a read of two servers is going.
type nwReading struct {
	Reading bool   `json:"reading"`
	Message string `json:"message"`
	Failed  bool   `json:"failed"`
}

// followRead shows a read the program does in the background: it asks again
// while the read runs, then shows the result or why it failed. The page only
// asks again by itself once a plan exists; without this the step would stay
// on "Reading" for good.
func (m *NewMigration) followRead(key string, r nwReading, again func()) {
	o := m.o()
	if r.Reading {
		o.reading[key] = true
		stop := m.stop
		if stop == nil {
			return
		}
		go func() {
			select {
			case <-stop:
			case <-time.After(nwReadEvery):
				m.post(func() {
					if m.stop == stop {
						again()
					}
				})
			}
		}()
		return
	}
	if !o.reading[key] {
		return
	}
	o.reading[key] = false
	o.bad[key], o.msg[key] = false, ""
	if r.Failed {
		o.bad[key], o.msg[key] = true, r.Message
	}
}

// nwReadEvery is how often a running read is asked about.
var nwReadEvery = 1500 * time.Millisecond

// loadSQL reads /api/sql/state (sqLoad).
func (m *NewMigration) loadSQL() {
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			SQL NwSQLState `json:"sql"`
		}
		err := api.Get(ctx, "/api/sql/state", &out)
		m.post(func() {
			if err == nil {
				s := out.SQL
				m.sq = &s
				m.followRead("sql", s.nwReading, m.loadSQL)
				m.rerender()
			} else if m.o().reading["sql"] {
				m.followRead("sql", nwReading{Reading: true}, m.loadSQL)
			}
		})
	}()
}

// loadDC reads /api/dc/state (dcLoad).
func (m *NewMigration) loadDC() {
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			DC *NwDCState `json:"dc"`
		}
		err := api.Get(ctx, "/api/dc/state", &out)
		m.post(func() {
			if err == nil && out.DC != nil {
				m.dc = out.DC
				m.followRead("dc", out.DC.nwReading, m.loadDC)
				m.rerender()
			} else if m.o().reading["dc"] {
				m.followRead("dc", nwReading{Reading: true}, m.loadDC)
			}
		})
	}()
}

// dcRead is nwDcRead: whether the last read fits the chosen kind.
func (m *NewMigration) dcRead() bool {
	o := m.o()
	if m.dc == nil || m.dc.ReadNew == nil {
		return false
	}
	k := m.dc.ReadKind
	if k == "" {
		k = "replace"
	}
	if k != o.DCKind {
		return false
	}
	return o.DCKind == "forest" || m.dc.ReadOld != nil
}

// sqlRead is sqState.read with both servers.
func (m *NewMigration) sqlRead() bool {
	return m.sq != nil && m.sq.Read != nil && m.sq.Read.Source != nil && m.sq.Read.Target != nil
}

// renderTaskWhat is renderNwTaskWhat.
func (m *NewMigration) renderTaskWhat() {
	o := m.o()
	switch m.source {
	case "shares":
		m.heading("Old file server")
		m.two(pageField("Old file server (name or address)", m.otherField("FS01.example.com", &o.ShareSource, true)),
			pageField("Administrator account (optional)", m.otherField(`EXAMPLE\admin`, &o.ShareUser, false)))
		if d := m.sharesRead(); d != nil && o.msg["share"] == "" {
			o.msg["share"] = sharesSaid(d)
		}
		m.readRow("share", "Read shares", "Reading…", m.readShares)
		m.add(formHelp("Next: choose where the shares go, create the plan and track it in Jobs."))
	case "images":
		m.heading("Disk image file")
		f := m.otherField(`D:\Exports\server.vmdk`, &o.ImgSource, true)
		note := formHelp("")
		note.Hidden = true
		row := ui.HBox(6, f, PathBrowse(m.api, m.Post, f, note, PathPick{Kind: "file", Title: "Choose a disk image file"}))
		row.Align = ui.AlignCenter
		field := pageField("Source disk image (optional)", row)
		cap520(field)
		m.add(field, formHelp("VMDK, VHD, VHDX, qcow2 or raw file."), note)
		m.readRow("img", "Check disk", "Checking…", m.inspectImage)
	case "sqldbs":
		if !m.sqAsked {
			m.sqAsked = true
			m.loadSQL()
		}
		m.heading("SQL Servers")
		m.two(pageField("Old SQL Server", m.otherField("OLDSQL.example.com", &o.SQLOld, true)),
			pageField("New SQL Server", m.otherField("NEWSQL.example.com", &o.SQLNew, true)))
		if m.sqlRead() && o.msg["sql"] == "" {
			r := m.sq.Read
			o.msg["sql"] = "Read " + r.Source.Server + " and " + r.Target.Server + " (" + plural(len(r.Source.Databases), "database") + ")."
		}
		m.readRow("sql", "Read SQL Servers", "Reading…", m.readSQL)
	case "roles":
		m.heading("Windows server or collected package")
		pk := m.otherField(`C:\Reports\SRV-DEMO-01`, &o.RolePkg, true)
		note := formHelp("")
		note.Hidden = true
		prow := ui.HBox(6, pk, PathBrowse(m.api, m.Post, pk, note, PathPick{Title: "Choose the collected package folder"}))
		prow.Align = ui.AlignCenter
		m.two(pageField("Old Windows server (for a live move)", m.roleOldField()),
			ui.VBox(4, pageField("Or collected package folder", prow), note))
		m.readRow("role", "Read old server", "Reading…", m.discoverServerMove)
	case "dcs":
		if !m.dcAsked {
			m.dcAsked = true
			m.loadDC()
		}
		m.heading("Domain controllers")
		var cs []*ui.Choice
		sel := -1
		for i, k := range dcKindCards {
			cs = append(cs, &ui.Choice{Title: k[1], Desc: k[2]})
			if k[0] == o.DCKind {
				sel = i
			}
		}
		g := ui.NewChoiceGrid(cs...)
		g.Selected = sel
		g.OnPick = func(i int) {
			if k := dcKindCards[i][0]; k != o.DCKind {
				o.DCKind, o.msg["dc"], o.bad["dc"] = k, "", false
			}
			m.rerender()
		}
		m.add(g)
		forest := o.DCKind == "forest"
		if forest {
			m.two(pageField("Server for the new forest (workgroup)", m.otherField("DC01 or 192.0.2.10", &o.DCNew, true)),
				pageField("New domain name", m.dcDomainField()))
			m.two(pageField("NetBIOS name", m.dcNetbiosField()), ui.Spacer())
			pass := formInput("", 0)
			pass.Grow, pass.Password = 1, true
			pass.SetValue(o.dcPass)
			pass.OnChange = func(s string) { o.dcPass = s }
			m.two(pageField("The server's built-in Administrator", m.otherField(`DC01\Administrator`, &o.DCUser, false)), pageField("Password", pass))
			m.add(formHelp("It creates the forest and becomes the new domain's Administrator with the same password. Run this from another computer: the server restarts during the build."))
		} else {
			lab := "Old domain controller"
			if o.DCKind == "add" {
				lab = "A domain controller of the domain"
			}
			m.two(pageField(lab, m.otherField("DC01.corp.example.com", &o.DCOld, true)),
				pageField("New Windows server", m.otherField("DC03.corp.example.com", &o.DCNew, true)))
		}
		if m.dcRead() && o.msg["dc"] == "" {
			if forest {
				o.msg["dc"] = "Read " + m.dc.ReadNew.Name + "."
			} else {
				o.msg["dc"] = "Read " + m.dc.ReadOld.Name + " and " + m.dc.ReadNew.Name + "."
			}
		}
		t := "Read domain controllers"
		if forest {
			t = "Read the server"
		}
		m.readRow("dc", t, "Reading…", m.readDC)
	default:
		m.add(formHelp("Next: choose where it is going."))
	}
}

func (m *NewMigration) dcDomainField() *ui.TextField {
	o := m.o()
	f := formInput("ad.example.com", 0)
	f.Grow = 1
	f.SetValue(o.DCDomain)
	f.OnChange = func(s string) {
		o.DCDomain = s
		if !o.DCNetbiosSet {
			o.DCNetbios = dcNetbiosFrom(s)
			if m.dcNB != nil {
				m.dcNB.SetValue(o.DCNetbios)
			}
		}
		m.renderNav()
	}
	return f
}

func (m *NewMigration) dcNetbiosField() *ui.TextField {
	o := m.o()
	f := formInput("EXAMPLE", 0)
	f.Grow = 1
	f.SetValue(o.DCNetbios)
	f.OnChange = func(s string) { o.DCNetbios, o.DCNetbiosSet = s, true; m.renderNav() }
	m.dcNB = f
	return f
}

// readShares is nwReadShares.
func (m *NewMigration) readShares() {
	o := m.o()
	src := strings.TrimSpace(o.ShareSource)
	if src == "" {
		m.otherFail("share", "Type the old file server first.")
		return
	}
	reading := "Reading shares on " + src + "…"
	m.otherStart("share", reading)
	before := m.st.Migrate.EndedAtUnixMs
	m.otherPost("share", "/api/migrate/discover", map[string]any{"source": src, "user": strings.TrimSpace(o.ShareUser)}, func(json.RawMessage) string { return reading }, func() {
		// The answer only says that the read has started (rule 541).
		o.busy["share"], o.shareWait = true, &nwShareWait{ended: before}
		m.sharesFollow()
	})
}

// nwShareWait is a read of the old server's shares that has started: ended
// is when the step before it ended.
type nwShareWait struct{ ended int64 }

// sharesRead is nwSharesRead: the shares read from the old server typed in
// What, or nil.
func (m *NewMigration) sharesRead() *MgDiscovery {
	ms := &m.st.Migrate
	d, want := ms.Discovery, strings.TrimSpace(m.o().ShareSource)
	if d == nil || ms.Action == "discover" || want != "" && !strings.EqualFold(want, d.Source) && !strings.EqualFold(want, d.SourceFqdn) {
		return nil
	}
	return d
}

// sharesSaid is nwSharesSaid.
func sharesSaid(d *MgDiscovery) string {
	n := 0
	for _, s := range d.Shares {
		if !s.System {
			n++
		}
	}
	return "Read " + d.Source + ": " + vmPlural(n, "share") + "."
}

// sharesFollow is nwSharesFollow: with every state until the read has ended.
// It says whether something changed.
func (m *NewMigration) sharesFollow() bool {
	o, ms := m.o(), &m.st.Migrate
	if o.shareWait == nil || ms.Running || ms.EndedAtUnixMs == o.shareWait.ended {
		return false
	}
	o.shareWait, o.busy["share"] = nil, false
	d := m.sharesRead()
	if d != nil && ms.Status != "discoverfailed" {
		o.bad["share"], o.msg["share"] = false, sharesSaid(d)
		return true
	}
	o.bad["share"], o.msg["share"] = true, ms.Message
	if ms.Message == "" {
		o.msg["share"] = "The shares could not be read."
	}
	return true
}

// roleOldField is the old server of a live role move. Another name ends what
// the last read said about the one before it (rule 723).
func (m *NewMigration) roleOldField() *ui.TextField {
	o := m.o()
	f := m.otherField("WEB01.example.com", &o.RoleOld, true)
	set := f.OnChange
	f.OnChange = func(s string) {
		if strings.TrimSpace(s) != strings.TrimSpace(o.RoleOld) {
			o.bad["role"], o.msg["role"] = false, ""
		}
		set(s)
	}
	return f
}

// imgFormat is nwImgFormat: the format follows the platform until one is
// chosen (rule 723).
func (m *NewMigration) imgFormat() string {
	o := m.o()
	if o.ImgFormatSet && o.ImgFormat != "" {
		return o.ImgFormat
	}
	if !o.ImgFormatSet {
		switch m.target {
		case "vsphere":
			return "vmdk"
		case "proxmox":
			return "qcow2"
		}
	}
	return "vhdx"
}

// imgNameWhy is nwImgNameWhy: the file name belongs to another format.
func (m *NewMigration) imgNameWhy() string {
	name, f := strings.TrimSpace(m.o().ImgTarget), m.imgFormat()
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		name = name[i+1:]
	}
	i := strings.LastIndex(name, ".")
	if i < 0 {
		return ""
	}
	end, want := strings.ToLower(name[i+1:]), f
	if f == "raw" {
		want = "img"
	}
	switch end {
	case "vhdx", "vhd", "vmdk", "qcow2", "vdi", "raw", "img":
	default:
		return ""
	}
	if end == want || f == "raw" && end == "raw" {
		return ""
	}
	return "The converted disk is named " + name + ", but the chosen format is " + strings.ToUpper(f) + ". End the name in ." + want + " in Where, or choose another format in How."
}

// inspectImage is nwInspectImage. The page sent the file as "source", which
// the engine does not read, so there its check always failed.
func (m *NewMigration) inspectImage() {
	o := m.o()
	src := strings.TrimSpace(o.ImgSource)
	if src == "" {
		m.otherFail("img", "Choose a disk image file first.")
		return
	}
	m.otherStart("img", "Checking disk…")
	m.otherPost("img", "/api/convert/inspect", map[string]any{"path": src, "format": m.imgFormat()}, func(raw json.RawMessage) string {
		var v struct {
			Info struct {
				Format string `json:"format"`
			} `json:"info"`
		}
		_ = readJSON(raw, &v)
		if v.Info.Format != "" {
			return strings.ToUpper(v.Info.Format) + " ready."
		}
		return "Disk ready."
	}, nil)
}

// readSQL is nwReadSql.
func (m *NewMigration) readSQL() {
	o := m.o()
	old, nw := strings.TrimSpace(o.SQLOld), strings.TrimSpace(o.SQLNew)
	if old == "" || nw == "" {
		m.otherFail("sql", "Type both the old and new SQL Server names.")
		return
	}
	m.otherStart("sql", "Reading SQL Servers…")
	body := map[string]any{"source": map[string]any{"server": old, "auth": "current", "user": ""}, "target": map[string]any{"server": nw, "auth": "current", "user": ""}}
	m.otherPost("sql", "/api/sql/read", body, func(json.RawMessage) string { return "Reading " + old + " and " + nw + "." }, func() {
		o.reading["sql"] = true
		m.loadSQL()
	})
}

// sqlClosing is sqClosing: the databases to be copied by backup and
// restore whose AUTO_CLOSE must be off first.
func (m *NewMigration) sqlClosing() (out []string) {
	if m.sq == nil || m.sq.Read == nil || m.sq.Read.Source == nil {
		return nil
	}
	r := m.sq.Read
	for _, d := range r.Source.Databases {
		if c, ok := r.Choices[d.Name]; ok && d.AutoClose && r.Reasons[d.Name].Off == "" && c.Method == "backup" {
			out = append(out, d.Name)
		}
	}
	return out
}

// nwSQLFolder is whether both SQL Server services can use the backup
// folder, asked once per folder and pair of servers, and by Recheck.
type nwSQLFolder struct {
	key, folder, err string
	busy             bool
}

// postSQLFolder asks both SQL Servers whether they can use folder.
func (m *NewMigration) postSQLFolder(folder string, done func(string, error)) {
	r, api := m.sq.Read, m.api
	body := map[string]any{"source": map[string]any{"server": r.Source.Server, "auth": "current", "user": ""}, "target": map[string]any{"server": r.Target.Server, "auth": "current", "user": ""}, "backupPath": folder}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var out struct {
			Message string `json:"message"`
		}
		err := api.Post(ctx, "/api/sql/checkfolder", body, &out)
		m.post(func() { done(out.Message, err) })
	}()
}

// sqlFolder is nwSqlFolder.
func (m *NewMigration) sqlFolder() *nwSQLFolder {
	if !m.sqlRead() || m.sq.Reading {
		return nil
	}
	r, uses := m.sq.Read, false
	for _, c := range r.Choices {
		uses = uses || c.Method == "backup" || c.Method == "logship"
	}
	folder := strings.TrimSpace(m.o().SQLBackup)
	if folder == "" {
		folder = strings.TrimSpace(r.Suggest.BackupPath)
	}
	if !uses || folder == "" {
		return nil
	}
	key := r.Source.Server + "|" + r.Target.Server + "|" + folder
	if m.sqFolder != nil && m.sqFolder.key == key {
		return m.sqFolder
	}
	f := &nwSQLFolder{key: key, folder: folder, busy: true}
	m.sqFolder = f
	m.postSQLFolder(folder, func(_ string, err error) {
		if m.sqFolder != f {
			return
		}
		f.busy = false
		if err != nil {
			f.err = err.Error()
		}
		m.rerender()
	})
	return f
}

// discoverServerMove is nwDiscoverServerMove.
func (m *NewMigration) discoverServerMove() {
	o := m.o()
	old := strings.TrimSpace(o.RoleOld)
	if old == "" {
		m.otherFail("role", "Type the old Windows server first.")
		return
	}
	m.otherStart("role", "Reading "+old+"…")
	m.otherPost("role", "/api/servermove/discover", map[string]any{"old": old, "new": strings.TrimSpace(o.RoleNew)}, func(json.RawMessage) string { return "Reading " + old + "." }, func() {
		// The answer only says that the read has started (rule 541).
		o.reading["role"], o.busy["role"] = true, true
		o.roleAsked, o.roleSeen = time.Now(), false
		m.loadRole()
	})
}

// roleGrace is how long a state from before the read may still arrive.
var roleGrace = 4 * time.Second

// loadRole is nwRoleFollow: it asks until the read of the old server has
// ended, then shows the result or why it failed.
func (m *NewMigration) loadRole() {
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var st struct {
			ServerMove *RsMove `json:"serverMove"`
		}
		err := api.Get(ctx, "/api/state", &st)
		m.post(func() {
			o := m.o()
			if !o.reading["role"] {
				return
			}
			sm := st.ServerMove
			wait := err != nil || sm == nil
			if !wait && sm.Status == "discovering" {
				o.roleSeen, wait = true, true
			}
			if wait || !o.roleSeen && time.Since(o.roleAsked) < roleGrace {
				m.followRead("role", nwReading{Reading: true}, m.loadRole)
				return
			}
			o.busy["role"] = false
			if sm.Status == "failed" || sm.Discovery == nil {
				msg := sm.Message
				if msg == "" {
					msg = "The old server could not be read."
				}
				m.followRead("role", nwReading{Failed: true, Message: msg}, nil)
			} else {
				m.followRead("role", nwReading{}, nil)
				old := sm.Old
				if old == "" {
					old = strings.TrimSpace(o.RoleOld)
				}
				o.msg["role"] = "Read " + old + "."
			}
			m.rerender()
		})
	}()
}

// readDC is nwReadDc.
func (m *NewMigration) readDC() {
	o := m.o()
	if o.DCKind == "forest" {
		pass := o.dcPass
		o.dcPass = ""
		srv, user := strings.TrimSpace(o.DCNew), strings.TrimSpace(o.DCUser)
		held := m.dc != nil && m.dc.User != "" && strings.EqualFold(m.dc.User, user)
		if srv == "" || user == "" || (pass == "" && !held) {
			m.otherFail("dc", "Type the server, its built-in Administrator and the password.")
			return
		}
		m.otherStart("dc", "Reading "+srv+"…")
		read := func() {
			m.otherPost("dc", "/api/dc/read", map[string]any{"kind": "forest", "source": "", "target": srv}, func(json.RawMessage) string { return "Reading " + srv + "." }, func() {
				o.reading["dc"] = true
				m.loadDC()
			})
		}
		if pass == "" {
			read()
			return
		}
		api := m.api
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			err := api.Post(ctx, "/api/dc/account", map[string]any{"user": user, "password": pass}, nil)
			m.post(func() {
				if err != nil {
					o.busy["dc"] = false
					m.otherFail("dc", err.Error())
					return
				}
				read()
			})
		}()
		return
	}
	old, nw := strings.TrimSpace(o.DCOld), strings.TrimSpace(o.DCNew)
	if old == "" || nw == "" {
		if o.DCKind == "add" {
			m.otherFail("dc", "Type a domain controller of the domain and the new Windows server.")
		} else {
			m.otherFail("dc", "Type both the old DC and new Windows server.")
		}
		return
	}
	m.otherStart("dc", "Reading domain controllers…")
	m.otherPost("dc", "/api/dc/read", map[string]any{"kind": o.DCKind, "source": old, "target": nw}, func(json.RawMessage) string { return "Reading " + old + " and " + nw + "." }, func() {
		o.reading["dc"] = true
		m.loadDC()
	})
}

// renderTaskWhere is renderNwTaskWhere.
func (m *NewMigration) renderTaskWhere() {
	o := m.o()
	switch m.source {
	case "shares":
		remote := m.target == "fileremote"
		if remote {
			m.heading("New file server")
			m.two(pageField("New file server (name or address)", m.otherField("FS02.example.com", &o.ShareTarget, true)),
				pageField("Administrator account (optional)", m.otherField(`EXAMPLE\admin`, &o.ShareTargetUser, false)))
		} else {
			m.heading("Destination folder on this server")
		}
		f := m.otherField(`D:\Shares`, &o.ShareFolder, false)
		var w ui.Widget = f
		note := formHelp("")
		note.Hidden = true
		if !remote {
			row := ui.HBox(6, f, PathBrowse(m.api, m.Post, f, note, PathPick{Title: "Choose the folder for copied shares"}))
			row.Align = ui.AlignCenter
			w = row
		}
		m.add(pageField("Folder for copied shares (optional)", w), formHelp("Leave empty to choose folders per share after reading."), note)
	case "images":
		m.heading("Where the converted disk goes")
		f := m.otherField(`E:\Converted\server.`+m.imgFormat(), &o.ImgTarget, false)
		note := formHelp("")
		note.Hidden = true
		row := ui.HBox(6, f, PathBrowse(m.api, m.Post, f, note, PathPick{Title: "Choose the folder for the converted disk"}))
		row.Align = ui.AlignCenter
		m.add(pageField("Destination path (optional)", row), formHelp("Leave empty to choose the file name in Convert disk images."), note)
	case "sqldbs":
		m.heading("Target SQL Server and backup share")
		folder := m.otherField(`\\NEWSQL\SQLBackup`, &o.SQLBackup, false)
		if o.SQLBackup == "" && m.sq != nil && m.sq.Read != nil {
			folder.SetValue(m.sq.Read.Suggest.BackupPath)
		}
		fb := pageField("Shared backup folder", folder).(*ui.Box)
		fb.Children = append(fb.Children, formHelp("Both SQL Server service accounts need to read and write here."))
		m.two(pageField("New SQL Server", m.otherField("NEWSQL.example.com", &o.SQLNew, true)), fb)
		say := ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
		say.Wrap = true
		check := ui.SecondaryButton("Check backup folder", "", nil)
		check.Disabled = !m.sqlRead()
		check.OnClick = func() {
			check.Disabled = true
			sqSay(say)("Checking…", false)
			m.relayout()
			m.postSQLFolder(strings.TrimSpace(folder.Value), func(msg string, err error) {
				check.Disabled = false
				if err != nil {
					msg = err.Error()
				}
				sqSay(say)(msg, err != nil)
				m.relayout()
			})
		}
		fr := ui.HBox(10, check, grow(say))
		fr.Align = ui.AlignCenter
		m.add(under8(fr))
	case "roles":
		m.heading("New Windows server")
		m.add(pageField("Target Windows server (empty uses this computer)", m.otherField("NEWSERVER01", &o.RoleNew, true)))
	case "dcs":
		m.heading("New domain controller")
		m.add(pageField("Windows server to promote", m.otherField("DC03.example.com", &o.DCNew, true)))
	}
}

// renderOtherHow is renderNwTaskHow for the other sources.
func (m *NewMigration) renderOtherHow() {
	o := m.o()
	md := ModeByID(m.method)
	switch m.source {
	case "shares":
		m.heading("Options for moving file shares")
		var opts []ui.Option
		for _, x := range [][2]string{{"0", "Copy once when I run Copy"}, {"15", "Keep copying every 15 minutes"}, {"30", "Keep copying every 30 minutes"}, {"60", "Keep copying every hour"}, {"240", "Keep copying every 4 hours"}, {"1440", "Keep copying once a day"}} {
			opts = append(opts, ui.Option{Value: x[0], Text: x[1]})
		}
		s := pageSelect(opts, strconv.Itoa(o.ShareAuto))
		s.FixedW = 320
		s.OnChange = func(v string) { o.ShareAuto, _ = strconv.Atoi(v) }
		m.add(pageField("Repeat copy schedule", ui.HBox(0, s, ui.Spacer())), formHelp("Copies changed files while users keep working until you cut over."))
		return
	case "images":
		m.heading("Options for converting the disk image")
		var opts []ui.Option
		for _, x := range [][2]string{{"vhdx", "VHDX (Hyper-V)"}, {"vhd", "VHD (older Hyper-V / legacy)"}, {"vmdk", "VMDK (VMware)"}, {"qcow2", "qcow2 (Proxmox / KVM)"}, {"raw", "raw (img)"}} {
			opts = append(opts, ui.Option{Value: x[0], Text: x[1]})
		}
		s := pageSelect(opts, m.imgFormat())
		s.FixedW = 320
		s.OnChange = func(v string) { o.ImgFormat, o.ImgFormatSet = v, true }
		m.add(pageField("Output format", ui.HBox(0, s, ui.Spacer())))
		m.add(nwCheck("Verify the output disk after writing", o.ImgVerify, func(on bool) { o.ImgVerify = on }))
		return
	case "sqldbs":
		m.heading("Databases and migration ways")
		if m.sqlRead() && len(m.sq.Read.Source.Databases) > 0 {
			m.add(formHelp("Each database gets a suggested method (log shipping, backup and restore, or distributed availability group) you can adjust in Move SQL databases from Jobs."))
			dbs := m.sq.Read.Source.Databases
			if len(dbs) > 12 {
				dbs = dbs[:12]
			}
			for _, d := range dbs {
				md := m.sq.Read.Choices[d.Name].Method
				name := map[string]string{"logship": "Log shipping", "dag": "Distributed AG"}[md]
				if md == "" {
					name = "Log shipping"
				} else if name == "" {
					name = "Backup and restore"
				}
				m.add(ui.Text(d.Name+" ("+name+")", 12.5, ui.WeightNormal, ui.ToneGood))
			}
		} else {
			m.add(formHelp("Read the old and new SQL Servers in What, or open the plan from Jobs later to pick databases, logins, Agent jobs and linked servers."))
		}
		return
	case "roles":
		if m.method == "servermove" {
			m.heading("Live server role move")
			m.add(formHelp("Reads IIS sites, certificates, local accounts, shares and roles over PowerShell remoting, copies them to the new server and restores with automatic rollback. Scheduled tasks and files in shares are not part of it."))
		} else {
			m.heading("Restore from a collected package")
			m.add(formHelp("Checks every file against its SHA-256 manifest, backs up current configuration before changing each item, and restores roles onto this server."))
		}
		return
	case "dcs":
		switch o.DCKind {
		case "forest":
			m.heading("How the forest is created")
			m.add(formHelp("Checks that the names are free, adds the domain controller and DNS roles, creates the forest at functional level Windows Server 2016, restarts the server and checks that the domain, DNS, SYSVOL and NETLOGON work. The time source and DNS forwarders are set on it."))
		case "add":
			m.heading("How the domain controller is added")
			m.add(formHelp("Joins the new Windows server to the domain if needed, promotes it with the site and folders suggested from the domain, and checks AD replication, SYSVOL and NETLOGON. Nothing else in the domain changes."))
		default:
			m.heading("How the domain controller moves")
			m.add(formHelp(dcMoveHow))
		}
		m.renderDCSwap()
		return
	}
	if md != nil {
		note := md.Note
		if note == "" {
			note = "Added to Jobs so you can pair, copy and monitor from one place."
		}
		m.heading(md.Name)
		m.add(formHelp(note))
	}
}

// otherChecks is nwTaskChecks for the other sources.
func (m *NewMigration) otherChecks(add func(s, t, fix string)) {
	o := m.o()
	admin := !m.stRead || m.st.IsAdministrator
	switch m.source {
	case "servers":
		sp := m.srvPicked()
		h := strings.TrimSpace(m.srv().Hosts)
		switch {
		case len(sp) > 0:
			add("ok", plural(len(sp), "server")+" chosen.", "")
		case h != "":
			add("ok", "Source servers entered: "+h, "")
		default:
			add("block", "Choose or enter servers in What.", "")
		}
		add("ok", "Uses Receive and send disks for direct copy.", "")
	case "shares":
		ms := m.st.Migrate
		src := strings.TrimSpace(o.ShareSource)
		if src == "" {
			src = ms.Source
		}
		if d := m.sharesRead(); d != nil {
			add("ok", "Old file server: "+sharesSaid(d), "")
		} else if o.bad["share"] && src != "" {
			add("warn", "The shares on "+src+" could not be read. "+o.msg["share"], "what")
		} else if src != "" {
			add("unknown", "Old file server: "+src+". Its shares were not read yet.", "what")
		} else {
			add("unknown", "You can type the old file server in What, or open Move file shares from Jobs.", "what")
		}
		if m.target == "fileremote" {
			tg := strings.TrimSpace(o.ShareTarget)
			if tg == "" {
				tg = ms.Target
			}
			if tg != "" {
				add("ok", "New file server: "+tg+".", "")
			} else {
				add("unknown", "Type the new file server in Where, or set it in Move file shares.", "where")
			}
		}
		if !admin {
			add("warn", "Moving shares needs administrator rights on the file server.", "")
		}
	case "images":
		src := strings.TrimSpace(o.ImgSource)
		if src == "" {
			src = m.st.Convert.Source
		}
		if src != "" {
			add("ok", "Disk file: "+src+".", "")
		} else {
			add("unknown", "Choose a disk image in What or in Convert disk images.", "")
		}
		if why := m.imgNameWhy(); why != "" {
			add("block", why, "where")
			break
		}
		t := "Output format: " + strings.ToUpper(m.imgFormat())
		if o.ImgVerify {
			t += ", verified after writing"
		}
		add("ok", t+".", "")
	case "sqldbs":
		if m.sqlRead() {
			r := m.sq.Read
			add("ok", "Read "+r.Source.Server+" and "+r.Target.Server+" ("+plural(len(r.Source.Databases), "database")+").", "")
		} else {
			add("unknown", "You can read the SQL Servers in What, or read them when you open the plan.", "what")
		}
		if c := m.sqlClosing(); len(c) > 0 {
			has, it := " has", "it"
			if len(c) > 1 {
				has, it = " have", "they"
			}
			add("block", strings.Join(c, ", ")+has+" AUTO_CLOSE on, so "+it+" could open for writes again after the last copy.", "sqlac")
		}
		if f := m.sqlFolder(); f != nil {
			switch {
			case f.busy:
				add("block", "Checking whether both SQL Servers can use the backup folder "+f.folder+". This takes up to a minute.", "")
			case f.err != "":
				add("block", "The backup folder can't be used: "+f.err, "where")
			default:
				add("ok", "Both SQL Servers can use the backup folder "+f.folder+".", "")
			}
		}
	case "roles":
		if m.method == "servermove" {
			add("ok", "Live server role move via PowerShell remoting.", "")
			if n := strings.TrimSpace(o.RoleNew); n != "" {
				add("ok", "New server: "+n+".", "")
			} else {
				add("warn", "No new server was typed, so the roles go onto this computer ("+m.thisComputer()+").", "where")
			}
			if old := strings.TrimSpace(o.RoleOld); o.bad["role"] && old != "" {
				add("block", old+" could not be read, so there is nothing to move yet. "+o.msg["role"], "what")
			}
		} else {
			add("ok", "Restores roles and settings from a collected server package.", "")
		}
		if !admin {
			add("warn", "Restoring server roles needs administrator rights.", "")
		}
	case "dcs":
		dr := m.dcRead()
		if o.DCKind == "forest" {
			if dr {
				add("ok", "Read "+m.dc.ReadNew.Name+".", "")
			} else {
				add("block", "Read the server for the new forest in What.", "what")
			}
			if strings.TrimSpace(o.DCDomain) == "" {
				add("block", "Type the new domain name in What.", "what")
			}
		} else if dr {
			add("ok", "Read "+m.dc.ReadOld.Name+" and "+m.dc.ReadNew.Name+".", "")
			m.dcSwapChecks(add)
		} else {
			add("unknown", "You can read the domain controllers in What, or read them when you open the plan.", "what")
		}
	}
}

// otherSummary is nwTaskSummary's What and Where for the other sources.
func (m *NewMigration) otherSummary(step int) string {
	o := m.o()
	or := func(a, b, c string) string {
		if s := strings.TrimSpace(a); s != "" {
			return s
		}
		if b != "" {
			return b
		}
		return c
	}
	if step == 0 {
		switch m.source {
		case "servers":
			if sp := m.srvPicked(); len(sp) > 0 {
				return plural(len(sp), "server") + ": " + srvNames(sp, 0)
			}
			return or(m.srv().Hosts, "", "Direct disk copy")
		case "shares":
			return or(o.ShareSource, m.st.Migrate.Source, "File shares")
		case "images":
			return or(o.ImgSource, m.st.Convert.Source, "Disk image files")
		case "sqldbs":
			if m.sqlRead() {
				return m.sq.Read.Source.Server + " (" + plural(len(m.sq.Read.Source.Databases), "database") + ")"
			}
			return or(o.SQLOld, "", "SQL Server databases")
		case "roles":
			if m.method == "servermove" {
				return or(o.RoleOld, "", "Windows server roles (live)")
			}
			return or(o.RolePkg, "", "Collected server package")
		case "dcs":
			switch o.DCKind {
			case "forest":
				if d := strings.TrimSpace(o.DCDomain); d != "" {
					return "New forest " + d
				}
				return "New forest"
			case "add":
				return "Add " + or(o.DCNew, "", "a domain controller")
			}
			if m.dc != nil && m.dc.ReadOld != nil {
				return m.dc.ReadOld.Name
			}
			return or(o.DCOld, "", "Domain controller")
		}
		return ""
	}
	name := m.target
	if t, ok := NwTargetInfo[m.target]; ok {
		name = t[0]
	}
	if m.source == "shares" && strings.TrimSpace(o.ShareTarget) != "" {
		return name + " (" + strings.TrimSpace(o.ShareTarget) + ")"
	}
	if m.source == "images" && strings.TrimSpace(o.ImgTarget) != "" {
		return name + " (" + strings.TrimSpace(o.ImgTarget) + ")"
	}
	if m.source == "roles" && m.method == "servermove" {
		return name + " (" + firstNonEmpty(strings.TrimSpace(o.RoleNew), "this computer, "+m.thisComputer()) + ")"
	}
	return name
}

// thisComputer is vmComputer.
func (m *NewMigration) thisComputer() string {
	return firstNonEmpty(m.st.ComputerName, "this computer")
}

// otherKeys is nwTaskKeys for the other sources.
func (m *NewMigration) otherKeys() []string {
	switch m.source {
	case "servers":
		if ks := keysOf(m.srvPicked()); len(ks) > 0 {
			return ks
		}
		return []string{"task:diskcopy"}
	case "shares":
		return []string{"task:shares"}
	case "images":
		return []string{"task:convert"}
	case "sqldbs":
		if m.sq != nil && len(m.sq.Plans) > 0 {
			return []string{"task:sql:" + m.sq.Plans[0].ID}
		}
		return []string{"task:sql"}
	case "roles":
		if m.method == "servermove" {
			return []string{"task:servermove"}
		}
		return []string{"task:restore"}
	case "dcs":
		if m.dc != nil && len(m.dc.Plans) > 0 {
			return []string{"task:dc:" + m.dc.Plans[0].ID}
		}
		return []string{"task:dc"}
	}
	return nil
}

// startOther runs nwStartTask's source step before the plan is made, then
// commit with the keys and the row to pick.
func (m *NewMigration) startOther(pname string, commit func(keys []string, focus string), fail func(string)) bool {
	o := m.o()
	api := m.api
	run := func(path string, body any, then func(json.RawMessage)) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			var out json.RawMessage
			err := api.Post(ctx, path, body, &out)
			m.post(func() {
				if err != nil && then != nil && path != "/api/migrate/discover" {
					fail(err.Error())
					return
				}
				then(out)
			})
		}()
	}
	switch {
	case m.source == "sqldbs" && m.sqlRead():
		r := m.sq.Read
		var dbs []map[string]any
		for _, d := range r.Source.Databases {
			c, chosen := r.Choices[d.Name]
			if !chosen || r.Reasons[d.Name].Off != "" {
				continue
			}
			md := c.Method
			if md == "" {
				md = "logship"
			}
			dbs = append(dbs, map[string]any{"name": d.Name, "method": md, "wave": 1, "targetName": "", "switchToFull": false})
		}
		if len(dbs) == 0 {
			return false
		}
		bp := strings.TrimSpace(o.SQLBackup)
		if bp == "" {
			bp = r.Suggest.BackupPath
		}
		body := map[string]any{"name": pname,
			"source":     map[string]any{"server": r.Source.Server, "auth": "current", "user": ""},
			"target":     map[string]any{"server": r.Target.Server, "auth": "current", "user": ""},
			"backupPath": bp, "dataPath": r.Suggest.DataPath, "logPath": r.Suggest.LogPath, "syncMinutes": 15, "concurrency": 2,
			"startAt":   "0001-01-01T00:00:00Z",
			"objects":   map[string]any{"logins": true, "jobs": false, "linkedServers": r.Counts["linked"] > 0, "operators": false, "disableSourceJobs": false, "config": []any{}},
			"alias":     map[string]any{"name": "", "zone": "", "dnsServer": "", "spn": false, "atCutover": false},
			"databases": dbs, "confirm": pname}
		run("/api/sql/create", body, func(out json.RawMessage) {
			var v struct {
				Plan string `json:"plan"`
			}
			_ = readJSON(out, &v)
			k := "task:sql"
			if v.Plan != "" {
				k += ":" + v.Plan
			}
			commit([]string{k}, k)
		})
		return true
	case m.source == "dcs" && m.dcRead():
		kind := o.DCKind
		var set map[string]any
		_ = readJSON(m.dc.Suggest, &set)
		if set == nil {
			set = map[string]any{}
		}
		if kind == "forest" {
			set["domainName"] = strings.ToLower(strings.TrimSpace(o.DCDomain))
			set["netbiosName"] = strings.ToUpper(strings.TrimSpace(o.DCNetbios))
			if o.DCNetbiosSet {
				sg, _ := set["suggested"].(map[string]any)
				if sg == nil {
					sg = map[string]any{}
				}
				sg["netbiosName"] = false
				set["suggested"] = sg
			}
		}
		if m.dcSwaps() {
			sg, _ := set["suggested"].(map[string]any)
			if sg == nil {
				sg = map[string]any{}
			}
			if o.DCIP != "" {
				set["ipMode"], sg["ipMode"] = o.DCIP, false
			}
			if m.dcIPMode() == "takeover" {
				set["oldNewAddress"], sg["oldNewAddress"] = strings.TrimSpace(o.DCSpare), false
			}
			set["suggested"] = sg
		}
		src := ""
		if kind != "forest" {
			src = m.dc.ReadFor[0]
			if src == "" && m.dc.ReadOld != nil {
				src = m.dc.ReadOld.Name
			}
		}
		tgt := m.dc.ReadFor[1]
		if tgt == "" {
			tgt = m.dc.ReadNew.Name
		}
		run("/api/dc/save", map[string]any{"name": pname, "kind": kind, "source": src, "target": tgt, "user": m.dc.User, "settings": set, "wave": 1}, func(out json.RawMessage) {
			var v struct {
				Plan struct {
					ID string `json:"id"`
				} `json:"plan"`
			}
			_ = readJSON(out, &v)
			k := "task:dc"
			if v.Plan.ID != "" {
				k += ":" + v.Plan.ID
			}
			commit([]string{k}, k)
		})
		return true
	case m.source == "shares" && strings.TrimSpace(o.ShareSource) != "" && m.st.Migrate.Source == "":
		tg, tu := "", ""
		if m.target == "fileremote" {
			tg, tu = strings.TrimSpace(o.ShareTarget), strings.TrimSpace(o.ShareTargetUser)
		}
		run("/api/migrate/discover", map[string]any{"source": strings.TrimSpace(o.ShareSource), "user": strings.TrimSpace(o.ShareUser), "target": tg, "targetUser": tu}, func(json.RawMessage) {
			commit([]string{"task:shares"}, "task:shares")
		})
		return true
	case m.source == "roles" && m.method == "servermove" && strings.TrimSpace(o.RoleOld) != "":
		run("/api/servermove/discover", map[string]any{"old": strings.TrimSpace(o.RoleOld), "new": strings.TrimSpace(o.RoleNew), "newChosen": true}, func(json.RawMessage) {
			commit([]string{"task:servermove"}, "task:servermove")
		})
		return true
	case m.source == "roles" && m.method == "restorepkg" && strings.TrimSpace(o.RolePkg) != "":
		run("/api/restore/scan", map[string]any{"packagePath": strings.TrimSpace(o.RolePkg)}, func(json.RawMessage) {
			commit([]string{"task:restore"}, "task:restore")
		})
		return true
	}
	return false
}

const dcMoveHow = "Promotes the new Windows server as a domain controller alongside the old one, verifies AD replication and SYSVOL, transfers FSMO roles, repoints DNS and DHCP clients, and demotes the old DC cleanly."
