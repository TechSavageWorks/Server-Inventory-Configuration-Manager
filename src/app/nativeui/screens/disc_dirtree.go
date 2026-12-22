package screens

import (
	"encoding/json"
	"regexp"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// dxTree is the Directory side of Directory and Exchange (#dxExplore,
// dxTreeDraw and dxPageDraw): at the left the source, the views of its
// kind (Directory, Group Policy, Sites, Domain for a domain; Organization,
// Mail flow, Mailboxes for Exchange; Tenant for Microsoft 365), the filter,
// the password line when the read's account must sign in again, and the
// tree; at the right the selected thing's page with Back, its kind, title,
// actions, facts, badges and tabs. OUs and containers are read on demand
// (browse) and objects in full when opened (object), as the page does;
// users, groups, computers and contacts show Active Directory Users and
// Computers' property tabs. The builders are in disc_dirpages.go.
type dxTree struct {
	ui.Box
	d *Directory

	src, view string
	opened    map[string]bool
	sel       string
	stack     []string
	tab       map[string]string
	look      map[string]*dxState
	obj       map[string]*dxState
	q         string
	more      map[string]int
	nodes     map[string]*dxNode
	pending   *dxNode
	needPass  *dxNeedPass
	rowNode   map[string]*dxNode
	rows      []ui.TreeRow
	srcSig    string
	signSig   string
	curPage   *dxPage

	nav      *ui.Box
	srcSel   *ui.Select
	views    *dxStrip
	filter   *ui.TextField
	sign     *ui.Box
	signText *ui.Label
	pass     *ui.TextField
	signGo   *ui.Button
	signCur  *ui.Button
	signWhy  *ui.Label
	tree     *ui.Tree

	back   *ui.Button
	kindL  *ui.Label
	icon   *dxKindIcon
	title  *ui.Label
	acts   *ui.Box
	meta   *ui.Box
	tabs   *dxStrip
	body   *ui.Box
	scroll *ui.Scroll
}

// dxState is a read on demand: a folder's contents (look) or one object
// (obj).
type dxState struct {
	loading bool
	items   []jv
	more    bool
	data    jv
	err     string
	need    bool
}

type dxNeedPass struct{ src, user string }

// dxNode is one thing of the tree (dxNode).
type dxNode struct {
	id, kind, label, dn, sub, lazy, retry string
	count                                 int
	hasCount, warn, off                   bool
	item                                  jv
	kids                                  func() []*dxNode
	page                                  func() *dxPage
}

func dxN(id, kind, label string) *dxNode { return &dxNode{id: id, kind: kind, label: label} }

func (n *dxNode) withCount(c int) *dxNode { n.count, n.hasCount = c, true; return n }

// dxPage is what the right side shows for a node.
type dxPage struct {
	kind, title string
	meta        []string
	badges      []dxBadge
	tab         string
	tabs        []dxTab
	actions     func(add func(ui.Widget))
	ensure      func()
}

type dxBadge struct {
	text string
	tone ui.ChipTone
}

type dxTab struct {
	id, label string
	count     int
	hasCount  bool
	draw      func(b *dxB)
}

// dxViews are dxViews: each kind's views with their icons.
var dxViews = map[string][][3]string{
	"ad":       {{"dir", "Directory", "domain"}, {"gp", "Group Policy", "gpo"}, {"sites", "Sites", "site"}, {"dom", "Domain", "zone"}},
	"exchange": {{"org", "Organization", "exserver"}, {"flow", "Mail flow", "connector"}, {"rcpt", "Mailboxes", "mailbox"}},
	"online":   {{"tenant", "Tenant", "tenant"}},
}

// dxKindNames is dxKindNames.
var dxKindNames = map[string]string{"domain": "Domain", "ou": "Organizational unit", "container": "Container", "user": "User", "computer": "Computer", "group": "Group", "contact": "Contact", "msa": "Managed service account", "gpo": "Group Policy object", "link": "Group Policy link", "site": "Site", "subnet": "Subnet", "dc": "Domain controller", "sitelink": "Site link", "zone": "DNS zone", "trust": "Trust", "folder": "Folder", "admin": "Administrator", "exorg": "Exchange organization", "exserver": "Exchange server", "database": "Mailbox database", "dag": "Database availability group", "mailbox": "Mailbox", "connector": "Connector", "cert": "Certificate", "url": "Client address", "accepted": "Accepted domain", "upn": "UPN suffix", "federation": "Federation and sync", "tenant": "Microsoft 365 tenant", "license": "License", "note": ""}

const dxTreeLimit = 200

func newDxTree(d *Directory) *dxTree {
	t := &dxTree{d: d, opened: map[string]bool{}, tab: map[string]string{}, look: map[string]*dxState{}, obj: map[string]*dxState{}, more: map[string]int{}, nodes: map[string]*dxNode{}}
	t.Axis, t.Grow = ui.AxisRow, 1
	t.Align = ui.AlignStretch
	t.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 10, Border: x.Theme.Themed(ui.Hex("#d5dde8"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill)}
	}

	t.srcSel = ui.NewSelect(nil, "", func(v string) { t.pickSource(v) })
	srcLab := ui.Text("Source", 12, ui.WeightSemibold, ui.ToneMuted)
	src := ui.VBox(4, srcLab, t.srcSel)
	src.Style.Padding = ui.Insets{Top: 8, Right: 8, Left: 8}
	t.views = newDxStrip(true, func(v string) {
		t.set(t.src, v)
		t.opened = map[string]bool{}
		t.draw()
	})
	t.filter = ui.NewTextField("Filter by name", func(s string) { t.q = strings.TrimSpace(s); t.draw() })
	t.filter.Search, t.filter.Clear = true, true
	fbox := ui.VBox(0, t.filter)
	fbox.Style.Padding = ui.Insets{Top: 6, Right: 8, Bottom: 6, Left: 8}

	t.signText = discHelp("")
	t.pass = ui.NewTextField("", nil)
	t.pass.Password = true
	t.pass.OnEnter = func() { t.signGo.OnClick() }
	t.signGo = ui.PrimaryButton("Open folders", nil)
	t.signGo.OnClick = func() {
		r := t.row()
		if r == nil {
			return
		}
		if t.pass.Value == "" {
			t.signWhy.Text, t.signWhy.Tone = "Type the password of "+r.User+".", ui.ToneBad
			t.signWhy.Hidden = false
			if t.d.ctx != nil {
				t.d.ctx.Focus(t.pass)
			}
			return
		}
		t.sendSign(r.User, t.pass.Value)
	}
	t.signCur = ui.SecondaryButton("Use my current sign-in", "", func() { t.sendSign("", "") })
	t.signWhy = discHelp("")
	t.signWhy.Hidden = true
	passField := ui.Field("Password", t.pass, "")
	passField.Grow, passField.Shrink = 1, true
	signRow := ui.HBox(8, passField, t.signGo, t.signCur)
	signRow.Align, signRow.Wrap = ui.AlignEnd, true
	t.sign = ui.VBox(8, t.signText, signRow, t.signWhy)
	t.sign.Hidden = true
	t.sign.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#d8dee8"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Padding: ui.Uniform(12)}
	}
	signWrap := ui.VBox(0, t.sign)
	signWrap.Style.Padding = ui.Insets{Top: 8, Right: 8, Left: 8}

	t.tree = ui.NewTree(func() []ui.TreeRow { return t.rows })
	t.tree.Label = "Directory"
	t.tree.OnSelect = func(id string) { t.selectNode(id, true) }
	t.tree.OnToggle = func(id string) {
		if n := t.rowNode[id]; n != nil {
			t.toggle(n)
		}
	}
	t.tree.OnContext = t.rowMenu
	t.tree.OnMore = func(id string) {
		key := strings.TrimPrefix(id, "more:")
		lim := t.more[key]
		if lim == 0 {
			lim = dxTreeLimit
		}
		t.more[key] = lim + 500
		t.draw()
	}
	t.tree.OnNote = func(id string) {
		if n := t.rowNode[id]; n != nil && n.retry != "" {
			t.lookFolder(n.retry, true)
		}
	}
	t.nav = ui.VBox(0, src, t.views, fbox, signWrap, t.tree)
	// The nav's fill (rounded at the left only) is painted by dxTree.Paint.
	t.nav.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e0e6ee"), ui.TwinFill), BorderSides: ui.Sides(false, true, false, false)}
	}

	t.back = ui.SecondaryButton("", "", func() {
		if n := len(t.stack); n > 0 {
			t.sel = t.stack[n-1]
			t.stack = t.stack[:n-1]
			t.draw()
		}
	})
	t.back.Height = 26
	t.kindL = ui.Text("", 11, ui.WeightBold, ui.ToneMuted)
	t.kindL.Upper, t.kindL.Spacing = true, 0.44
	crumbs := ui.HBox(8, t.back, t.kindL, ui.Spacer())
	crumbs.FixedH = 26
	t.icon = &dxKindIcon{Size: 22}
	t.title = ui.Text("", 18, ui.WeightBold, ui.ToneText)
	t.title.Shrink = true
	t.acts = ui.HBox(6)
	t.acts.Wrap, t.acts.Justify, t.acts.RowGap = true, ui.AlignEnd, 6
	t.acts.Shrink = true
	// .vm-obj-actions{margin-left:auto}: the actions sit at the right.
	titleRow := ui.HBox(8, t.icon, t.title, ui.Spacer(), t.acts)
	t.meta = ui.HBox(10)
	t.meta.Wrap, t.meta.RowGap = true, 6
	t.tabs = newDxStrip(false, func(id string) {
		if pg := t.curPage; pg != nil {
			t.tab[pg.kind] = id
		}
		t.drawPage()
	})
	head := ui.VBox(6, crumbs, titleRow, t.meta, t.tabs)
	head.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 8, Right: 16, Left: 16}, BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e0e6ee"), ui.TwinFill), BorderSides: ui.Sides(false, false, true, false)}
	}
	t.body = ui.VBox(10)
	t.body.Style.Padding = ui.Insets{Top: 12, Right: 16, Bottom: 16, Left: 16}
	t.scroll = ui.NewScroll(t.body)
	objCol := ui.VBox(0, head, t.scroll)
	objCol.Grow, objCol.Shrink = 1, true
	t.Children = []ui.Widget{t.nav, objCol}
	return t
}

// row is dxTreeRow: the source shown.
func (t *dxTree) row() *DxSource {
	for i := range t.d.rows {
		if t.d.rows[i].ID == t.src {
			return &t.d.rows[i]
		}
	}
	return nil
}

func (t *dxTree) result() *DxResult {
	r := t.row()
	if r == nil {
		return nil
	}
	return t.d.result(*r)
}

func (t *dxTree) Layout(x *ui.Ctx, r ui.Rect) {
	// minmax(200px, clamp(264px, 16vw, 400px)).
	w := 0.16 * x.ViewW()
	if w < 264 {
		w = 264
	}
	if w > 400 {
		w = 400
	}
	if w > r.W/2 {
		w = r.W / 2
	}
	if w < 200 {
		w = 200
	}
	t.nav.FixedW = w
	t.Box.Layout(x, r)
}

// Paint draws the frame, the nav's fill rounded at the left
// (border-radius:10px 0 0 10px) and the two sides.
func (t *dxTree) Paint(x *ui.Ctx, c ui.Canvas) {
	st := t.StyleFn(x)
	r := t.Bounds
	c.FillRoundRect(r, 10, st.Background)
	n := t.nav.Bounds
	fill := x.Theme.Themed(ui.Hex("#f7f9fc"), ui.TwinFill)
	in := ui.Rect{X: r.X + 1, Y: r.Y + 1, W: n.W, H: r.H - 2}
	c.FillRoundRect(in, 9, fill)
	c.FillRect(ui.Rect{X: in.X + in.W/2, Y: in.Y, W: in.W / 2, H: in.H}, fill)
	ui.PaintChildren(x, c, &t.Node)
	c.StrokeRoundRect(r, 10, 1, st.Border)
}

// set is dxTreeSet.
func (t *dxTree) set(src, view string) {
	t.src, t.view, t.stack, t.sel = src, view, nil, ""
	t.savePlace()
}

type dxPlace struct {
	Src  string          `json:"src"`
	View string          `json:"view"`
	Open map[string]bool `json:"open"`
	Sel  string          `json:"sel"`
}

func (t *dxTree) place() dxPlace {
	var p dxPlace
	if t.d.Places != nil {
		_ = json.Unmarshal(t.d.Places.Raw("dxtree"), &p)
	}
	return p
}

func (t *dxTree) savePlace() {
	if t.d.Places != nil {
		t.d.Places.SetRaw("dxtree", dxPlace{Src: t.src, View: t.view, Open: t.opened, Sel: t.sel})
	}
}

// open is dxTreeMode(true, id): the source asked for, the last one shown
// or the first that has a read.
func (t *dxTree) open(id string) {
	pl := t.place()
	if id == "" {
		id = t.src
	}
	if id == "" {
		id = pl.Src
	}
	var r *DxSource
	for i := range t.d.rows {
		if t.d.rows[i].ID == id && t.d.rows[i].LastRead != "" {
			r = &t.d.rows[i]
		}
	}
	if r == nil {
		for i := range t.d.rows {
			if t.d.rows[i].LastRead != "" {
				r = &t.d.rows[i]
				break
			}
		}
	}
	if r != nil && r.ID != t.src {
		view := dxViews[r.Kind][0][0]
		if pl.Src == r.ID && pl.View != "" {
			view = pl.View
		}
		t.set(r.ID, view)
		if pl.Src == r.ID && pl.Open != nil {
			t.opened = map[string]bool{}
			for k, v := range pl.Open {
				t.opened[k] = v
			}
			t.sel = pl.Sel
		}
	}
	t.draw()
}

// setView is the stat tiles' jump to a view of a source.
func (t *dxTree) setView(id, view string) {
	t.set(id, view)
	t.opened = map[string]bool{}
}

func (t *dxTree) pickSource(id string) {
	for _, r := range t.d.rows {
		if r.ID == id {
			t.set(r.ID, dxViews[r.Kind][0][0])
			t.opened, t.look, t.obj = map[string]bool{}, map[string]*dxState{}, map[string]*dxState{}
			t.draw()
			return
		}
	}
}

func (t *dxTree) sourcesChanged() {
	if !t.Hidden {
		t.draw()
	}
}

func (t *dxTree) resultArrived(id string) {
	if !t.Hidden && id == t.src {
		t.draw()
	}
}

// forget drops what was read on demand (after a change).
func (t *dxTree) forget() {
	t.look, t.obj = map[string]*dxState{}, map[string]*dxState{}
	if !t.Hidden {
		t.draw()
	}
}

// dxLookErr is dxLookErr.
func (t *dxTree) lookErr(err error, raw json.RawMessage) *dxState {
	var v struct {
		NeedPassword bool   `json:"needPassword"`
		User         string `json:"user"`
	}
	discJSON(raw, &v)
	if eb, ok := err.(interface{ ErrBody() []byte }); ok {
		discJSON(eb.ErrBody(), &v)
	}
	if v.NeedPassword {
		t.needPass = &dxNeedPass{src: t.src, user: v.User}
		return &dxState{err: "Type the password above the directory to open this.", need: true}
	}
	return &dxState{err: err.Error()}
}

// lookFolder is dxLook: one OU's or container's contents.
func (t *dxTree) lookFolder(dn string, refresh bool) {
	k := dxLc(dn)
	t.look[k] = &dxState{loading: true}
	t.d.post2("/api/directory", map[string]any{"action": "browse", "id": t.src, "dn": dn, "refresh": refresh}, func(err error, raw json.RawMessage) {
		if err != nil {
			t.look[k] = t.lookErr(err, raw)
		} else {
			var v struct {
				Browse struct {
					Items []json.RawMessage `json:"items"`
					More  bool              `json:"more"`
				} `json:"browse"`
			}
			discJSON(raw, &v)
			st := &dxState{more: v.Browse.More}
			for _, it := range v.Browse.Items {
				st.items = append(st.items, jvParse(it))
			}
			t.look[k] = st
		}
		t.draw()
	})
}

// lookObject is dxObject: one object in full.
func (t *dxTree) lookObject(dn string, refresh bool) {
	k := dxLc(dn)
	t.obj[k] = &dxState{loading: true}
	t.d.post2("/api/directory", map[string]any{"action": "object", "id": t.src, "dn": dn, "refresh": refresh}, func(err error, raw json.RawMessage) {
		if err != nil {
			t.obj[k] = t.lookErr(err, raw)
		} else {
			var v struct {
				Object struct {
					Object json.RawMessage `json:"object"`
				} `json:"object"`
			}
			discJSON(raw, &v)
			t.obj[k] = &dxState{data: jvParse(v.Object.Object)}
		}
		if t.sel == "obj:"+k || t.sel == "ou:"+k {
			t.drawPage()
			t.d.relayout()
		}
	})
}

// sendSign is dxSignDraw's send: the account for live reads.
func (t *dxTree) sendSign(user, pass string) {
	r := t.row()
	if r == nil {
		return
	}
	id := r.ID
	t.signWhy.Text, t.signWhy.Tone, t.signWhy.Hidden = "Checking…", ui.ToneMuted, false
	t.signGo.Disabled, t.signCur.Disabled = true, true
	t.d.post2("/api/directory", map[string]any{"action": "account", "id": id, "user": user, "password": pass}, func(err error, _ json.RawMessage) {
		t.pass.SetValue("")
		t.signGo.Disabled, t.signCur.Disabled = false, false
		if err != nil {
			t.signWhy.Text, t.signWhy.Tone = err.Error(), ui.ToneBad
			return
		}
		t.needPass = nil
		for k, v := range t.look {
			if v.need {
				delete(t.look, k)
			}
		}
		for k, v := range t.obj {
			if v.need {
				delete(t.obj, k)
			}
		}
		for i := range t.d.rows {
			if t.d.rows[i].ID == id {
				t.d.rows[i].HasPassword, t.d.rows[i].User = pass != "", user
			}
		}
		t.signSig = ""
		t.d.load()
		t.draw()
	})
}

func (t *dxTree) drawSources() {
	var opts []ui.Option
	sig := ""
	for _, r := range t.d.rows {
		if r.LastRead == "" {
			continue
		}
		kn := r.KindName
		if kn == "" {
			kn = r.Kind
		}
		opts = append(opts, ui.Option{Value: r.ID, Text: dxName(r) + " (" + kn + ")"})
		sig += r.ID + r.LastRead + "|"
	}
	sig += t.src
	if sig == t.srcSig {
		return
	}
	t.srcSig = sig
	t.srcSel.Options, t.srcSel.Value = opts, t.src
	t.srcSel.Disabled = len(opts) == 0
}

// drawSign is dxSignDraw: the password line when the read's typed account
// is no longer held.
func (t *dxTree) drawSign(r *DxSource) {
	need := r != nil && r.Kind == "ad" && r.User != "" && (!r.HasPassword || t.needPass != nil && t.needPass.src == r.ID)
	t.sign.Hidden = !need
	if !need {
		t.signSig = ""
		return
	}
	sig := r.ID + "|" + r.User
	if t.signSig == sig {
		return
	}
	t.signSig = sig
	t.signText.Text = "Folders and objects are read live as " + r.User + ". Type its password once; it is kept while the application is open, and after a restart too when Remember sign-ins is on in Help > Settings."
	t.pass.Label = "Password for " + r.User
	t.signWhy.Hidden = true
}

var dxDNDC = regexp.MustCompile(`(?i)dc=`)

// draw is dxTreeDraw.
func (t *dxTree) draw() {
	if t.Hidden {
		return
	}
	t.drawSources()
	r := t.row()
	t.drawSign(r)
	t.rows, t.rowNode = nil, map[string]*dxNode{}
	if r == nil {
		t.views.Items = nil
		t.tree.Empty = "Read a source first; its directory opens here."
		t.nodes = map[string]*dxNode{}
		t.tree.Refresh()
		t.drawPage()
		t.d.relayout()
		return
	}
	vs := dxViews[r.Kind]
	ok := false
	for _, v := range vs {
		ok = ok || v[0] == t.view
	}
	if !ok && len(vs) > 0 {
		t.view = vs[0][0]
	}
	t.views.Items = t.views.Items[:0]
	for _, v := range vs {
		t.views.Items = append(t.views.Items, dxStripItem{ID: v[0], Label: v[1], Icon: v[2]})
	}
	t.views.Active = t.view
	res := t.result()
	switch {
	case res == nil:
		t.tree.Empty = "Opening the last read…"
	case res.Error != "":
		t.tree.Empty = res.Error
	}
	if res == nil || res.Error != "" {
		t.tree.Refresh()
		t.drawPage()
		t.d.relayout()
		return
	}
	t.tree.Empty = ""
	t.nodes = map[string]*dxNode{}
	b := t.builder(r, res)
	roots := b.build()
	if t.sel == "" && len(roots) > 0 {
		t.sel = roots[0].id
		t.opened[roots[0].id] = true
	}
	q := dxLc(t.q)
	var matches func(n *dxNode, depth int) bool
	matches = func(n *dxNode, depth int) bool {
		if q == "" || strings.Contains(dxLc(n.label), q) {
			return true
		}
		if depth > 6 || n.kids == nil {
			return false
		}
		for _, c := range n.kids() {
			if matches(c, depth+1) {
				return true
			}
		}
		return false
	}
	var walk func(key string, list []*dxNode, level int)
	walk = func(key string, list []*dxNode, level int) {
		var shown []*dxNode
		for _, n := range list {
			if matches(n, 0) {
				shown = append(shown, n)
			}
		}
		lim := t.more[key]
		if lim == 0 {
			lim = dxTreeLimit
		}
		for i, n := range shown {
			t.nodes[n.id] = n
			if i >= lim {
				continue
			}
			hasKids := n.kids != nil && (n.lazy != "" || len(n.kids()) > 0)
			open := hasKids && (t.opened[n.id] || q != "")
			right := ""
			if n.hasCount {
				right = formatCount(n.count)
			} else if n.sub != "" {
				right = n.sub
			}
			tip := n.label
			if n.sub != "" {
				tip += " · " + n.sub
			}
			// A thing listed twice (a domain controller under its site and
			// under Domain controllers) is selected in both places, as on the page.
			rowID := n.id
			t.rowNode[rowID] = n
			icon := n.kind
			if n.kind == "note" {
				icon = ""
			}
			t.rows = append(t.rows, ui.TreeRow{ID: rowID, Level: level, Label: n.label, Icon: icon, Right: right, HasKids: hasKids, Open: open, Off: n.off, Warn: n.warn, Note: n.kind == "note", Tooltip: tip})
			if open {
				if n.lazy != "" && t.look[dxLc(n.lazy)] == nil {
					t.lookFolder(n.lazy, false)
				}
				walk(n.id, n.kids(), level+1)
			}
		}
		if len(shown) > lim {
			t.rows = append(t.rows, ui.TreeRow{ID: "more:" + key, Level: level, Label: "Show " + formatCount(len(shown)-lim) + " more", More: true})
		}
	}
	walk("", roots, 1)
	if t.nodes[t.sel] == nil && !(t.pending != nil && t.pending.id == t.sel) && len(roots) > 0 {
		t.sel = roots[0].id
	}
	t.tree.Selected = t.sel
	t.tree.Refresh()
	t.savePlace()
	t.drawPage()
	t.d.relayout()
}

// toggle is dxToggle.
func (t *dxTree) toggle(n *dxNode) {
	if n.kids == nil || n.lazy == "" && len(n.kids()) == 0 {
		return
	}
	t.opened[n.id] = !t.opened[n.id]
	t.draw()
}

// selectNode is dxSelect.
func (t *dxTree) selectNode(id string, push bool) {
	if id == t.sel {
		return
	}
	if push && t.sel != "" {
		t.stack = append(t.stack, t.sel)
		if len(t.stack) > 50 {
			t.stack = t.stack[1:]
		}
	}
	t.sel = id
	t.draw()
	t.tree.Reveal(id)
}

// rowMenu is ctxDxRow: actions fitted to the kind of object. Changes go
// through the page's own buttons; the rest only read, copy or open Windows'
// own console.
func (t *dxTree) rowMenu(id string, at ui.Point) {
	n, x := t.rowNode[id], t.d.ctx
	if n == nil || x == nil {
		return
	}
	copyItem := func(label, text, what string) ui.MenuItem {
		return ui.MenuItem{Text: label, Icon: "copy", Action: func() { ui.CopyNotice(x, text, what) }}
	}
	if n.kind == "note" {
		ui.OpenRowMenu(x, at, []ui.MenuItem{copyItem("Copy text", n.label, "Text")}, nil)
		return
	}
	find := func() []rowAct {
		var out []rowAct
		widgetActs(t.acts, func(a rowAct) { out = append(out, a) })
		return out
	}
	var items []ui.MenuItem
	for _, a := range find() {
		items = append(items, actItem(x, a, find))
	}
	add := func(label string, fn func()) { items = append(items, ui.MenuItem{Text: label, Action: fn}) }
	if n.kids != nil && (n.lazy != "" || len(n.kids()) > 0) {
		word := "Expand"
		if t.opened[n.id] {
			word = "Collapse"
		}
		add(word, func() { t.toggle(n) })
	}
	tab := func(id, label string) {
		add(label, func() {
			if n.page != nil {
				t.tab[n.page().kind] = id
			}
			t.drawPage()
			t.d.relayout()
		})
	}
	person := n.kind == "user" || n.kind == "computer"
	if n.kind == "group" {
		tab("members", "Show members")
	}
	if person || n.kind == "group" {
		tab("memberof", "Show member of")
	}
	if person {
		add("Show in Active Directory Users and Computers", func() { t.console("aduc") })
	}
	items = append(items, ui.MenuItem{Divider: true}, copyItem("Copy name", n.label, "Name"))
	if n.dn != "" {
		items = append(items, copyItem("Copy distinguished name", n.dn, "Distinguished name"))
	}
	if acct := n.item.s("account"); acct != "" {
		full := acct
		if res := t.result(); res != nil && res.AD != nil && res.AD.NetBIOS != "" {
			full = res.AD.NetBIOS + `\` + acct
		}
		items = append(items, copyItem("Copy sign-in name ("+acct+")", full, "Sign-in name"))
	}
	if upn := n.item.s("upn"); upn != "" {
		items = append(items, copyItem("Copy user principal name", upn, "User principal name"))
	}
	if strings.HasPrefix(n.id, "gpo:") || strings.HasPrefix(n.id, "gplink:") {
		gid := strings.TrimPrefix(n.id, "gpo:")
		gid = gid[strings.LastIndex(gid, "|")+1:]
		items = append(items, copyItem("Copy policy ID", gid, "Policy ID"))
	}
	if r := t.row(); r != nil && r.Kind == "ad" {
		items = append(items, ui.MenuItem{Divider: true})
		add("Open Active Directory Users and Computers", func() { t.console("aduc") })
		if n.kind == "gpo" || dxGPRE.MatchString(n.id) {
			add("Open Group Policy Management", func() { t.console("gpmc") })
		}
		switch n.kind {
		case "site", "sitelink", "subnet":
			add("Open Active Directory Sites and Services", func() { t.console("sites") })
		case "zone":
			add("Open DNS Manager", func() { t.console("dns") })
		}
	}
	ui.OpenRowMenu(x, at, items, nil)
}

var dxGPRE = regexp.MustCompile(`^(gpo|gplink|gpou|gpsite):`)

// console is dxConsole: opens one of Windows' own directory consoles.
func (t *dxTree) console(tool string) {
	x := t.d.ctx
	t.d.post(map[string]any{"action": "console", "id": t.src, "fix": tool}, func(err error, raw json.RawMessage) {
		if x.UI == nil || x.UI.Notice == nil {
			return
		}
		if err != nil {
			x.UI.Notice(err.Error(), true)
			return
		}
		var out struct {
			Opened string `json:"opened"`
		}
		_ = json.Unmarshal(raw, &out)
		if out.Opened == "" {
			out.Opened = "The console"
		}
		x.UI.Notice(out.Opened+" is opening.", false)
	})
}

// goTo is dxGo: follows a link on a page, switching view, opening the
// containers above and showing the object even when the tree does not
// list it yet.
func (t *dxTree) goTo(id, view string) {
	r := t.row()
	if r == nil {
		return
	}
	if view != "" && view != t.view {
		for _, v := range dxViews[r.Kind] {
			if v[0] == view {
				t.view = view
			}
		}
	}
	if m := dxGoRE.FindStringSubmatch(id); m != nil {
		pre := "ou:"
		if strings.HasPrefix(id, "gpou:") {
			pre = "gpou:"
		}
		for p := dxParentDN(m[1]); p != "" && strings.Contains(p, "dc="); p = dxParentDN(p) {
			t.opened[pre+p] = true
		}
	}
	for pre, keys := range map[string][]string{"gpo:": {"gpall"}, "dc:": {"dcs"}, "site:": {"sitesf"}, "gpsite:": {"gpsites"}, "slink:": {"slinks"}, "db:": {"exorg", "exdbs"}, "exs:": {"exorg", "exservers"}, "recv:": {"recv"}} {
		if strings.HasPrefix(id, pre) {
			for _, k := range keys {
				t.opened[k] = true
			}
		}
	}
	if strings.HasPrefix(id, "mb:") {
		for k := range t.nodes {
			if strings.HasPrefix(k, "mbdb:") {
				t.opened[k] = true
			}
		}
	}
	if t.sel != "" {
		t.stack = append(t.stack, t.sel)
	}
	t.sel = id
	if (strings.HasPrefix(id, "obj:") || strings.HasPrefix(id, "ou:")) && t.nodes[id] == nil {
		dn := id[strings.Index(id, ":")+1:]
		isOU := strings.HasPrefix(id, "ou:")
		res := t.result()
		kind, lazy := "user", ""
		if isOU {
			kind, lazy = "ou", dn
		}
		n := dxN(id, kind, dxRDN(dn))
		n.dn, n.lazy = dn, lazy
		n.page = func() *dxPage {
			if isOU && res != nil {
				return t.builder(t.row(), res).containerPage(dn, "ou", "")
			}
			return t.builder(t.row(), res).adObjectPage(dn, "user", nil)
		}
		t.pending = n
	}
	t.draw()
	t.tree.Reveal(id)
}

var dxGoRE = regexp.MustCompile(`^(?:ou|obj|gpou):(.*)$`)

// drawPage is dxPageDraw.
func (t *dxTree) drawPage() {
	n := t.nodes[t.sel]
	if n == nil && t.pending != nil && t.pending.id == t.sel {
		n = t.pending
	}
	t.back.Hidden = len(t.stack) == 0
	if len(t.stack) > 0 {
		prev := "the previous page"
		if p := t.nodes[t.stack[len(t.stack)-1]]; p != nil && p.label != "" {
			prev = p.label
		}
		t.back.Text, t.back.Tooltip = "‹ "+prev, "Back to "+prev
	}
	t.acts.Children, t.meta.Children, t.body.Children = nil, nil, nil
	t.curPage = nil
	if n == nil || n.page == nil {
		t.title.Text = "Nothing selected"
		if n != nil {
			t.title.Text = n.label
		}
		t.kindL.Text, t.icon.Kind, t.tabs.Items = "", "", nil
		msg := "Read a source first."
		if t.row() != nil {
			msg = "Pick something in the directory."
		}
		t.body.Children = []ui.Widget{discHelp(msg)}
		return
	}
	pg := n.page()
	if o := t.obj[dxLc(n.dn)]; o != nil && o.data != nil && !o.loading && strings.HasPrefix(n.id, "obj:") {
		if k2 := dxClassKind(o.data.s("class")); k2 != pg.kind {
			pg = t.builder(t.row(), t.result()).adObjectPage(n.dn, k2, n.item)
		}
	}
	t.curPage = pg
	t.title.Text = pg.title
	if t.title.Text == "" {
		t.title.Text = n.label
	}
	t.kindL.Text, t.icon.Kind = dxKindNames[pg.kind], pg.kind
	for _, m := range pg.meta {
		if m != "" {
			l := ui.Text(m, 12, ui.WeightNormal, ui.ToneMuted)
			l.Shrink = true
			t.meta.Children = append(t.meta.Children, l)
		}
	}
	if n.dn != "" {
		t.meta.Children = append(t.meta.Children, newDxCopy(n.dn, "distinguished name"))
	}
	for _, b := range pg.badges {
		t.meta.Children = append(t.meta.Children, ui.NewChip(b.text, b.tone))
	}
	add := func(w ui.Widget) {
		if bt, ok := w.(*ui.Button); ok {
			bt.Height = 24
		}
		t.acts.Children = append(t.acts.Children, w)
	}
	if n.dn != "" {
		dn, lazy := n.dn, n.lazy
		add(ui.SecondaryButton("Read again", "", func() {
			t.lookObject(dn, true)
			if lazy != "" {
				t.lookFolder(lazy, true)
			}
			t.drawPage()
		}))
	}
	if pg.actions != nil {
		pg.actions(add)
	}
	cur := t.tab[pg.kind]
	if cur == "" {
		cur = pg.tab
	}
	has := func(id string) bool {
		for _, tb := range pg.tabs {
			if tb.id == id {
				return true
			}
		}
		return false
	}
	if !has(cur) {
		cur = ""
		if pg.tab != "" && has(pg.tab) {
			cur = pg.tab
		} else if len(pg.tabs) > 0 {
			cur = pg.tabs[0].id
		}
	}
	t.tabs.Items = t.tabs.Items[:0]
	for _, tb := range pg.tabs {
		it := dxStripItem{ID: tb.id, Label: tb.label}
		if tb.hasCount {
			it.Count = formatCount(tb.count)
		}
		t.tabs.Items = append(t.tabs.Items, it)
	}
	t.tabs.Active = cur
	if pg.ensure != nil {
		pg.ensure()
	}
	for _, tb := range pg.tabs {
		if tb.id == cur {
			b := &dxB{t: t}
			tb.draw(b)
			t.body.Children = b.kids
		}
	}
	t.scroll.Offset = 0
}

// dxKindIcon is .vm-obj-icon: the kind's icon in its color.
type dxKindIcon struct {
	ui.Node
	Kind string
	Size float64
}

func (k *dxKindIcon) Measure(*ui.Ctx, ui.Size) ui.Size {
	if k.Kind == "" {
		return ui.Size{}
	}
	return ui.Size{W: k.Size, H: k.Size}
}
func (k *dxKindIcon) Layout(_ *ui.Ctx, r ui.Rect) { k.Bounds = r }
func (k *dxKindIcon) Paint(x *ui.Ctx, c ui.Canvas) {
	if k.Kind == "" {
		return
	}
	col, ok := ui.TreeIconColor[k.Kind]
	if !ok {
		col = ui.Hex("#2f6fd6")
	}
	name := "vm:" + k.Kind
	if _, ok := ui.Icons[name]; !ok {
		name = "vm:vm"
	}
	ui.Icon(c, name, k.Bounds, x.Theme.Themed(col, ui.TwinText))
}
func (k *dxKindIcon) Event(*ui.Ctx, *ui.Event) bool { return false }
