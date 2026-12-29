package screens

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Directory and Exchange windows (#dxAddDialog, #dxRepDialog and
// #dxFixDialog), each a right-side drawer (rule 330).

// dxAddWin is the add or change-account window (dxAddOpen, dxAddGo).
type dxAddWin struct {
	d        *Directory
	dr       *ui.Drawer
	close    func()
	kind     string
	forID    string
	name     *ui.TextField
	user     *ui.TextField
	pass     *ui.TextField
	clientID *ui.TextField
	sign     *installSignIn
	go1      *ui.Button
	why      *ui.Label
}

func (w *dxAddWin) say(s string) { w.why.Text = s }

// openAdd is dxAddOpen.
func (d *Directory) openAdd(kind string, existing *DxSource) {
	if d.ctx == nil {
		return
	}
	w := &dxAddWin{d: d, kind: kind}
	title := map[string]string{"ad": "Read Active Directory", "exchange": "Read Exchange Server", "online": "Sign in to Exchange Online"}[kind]
	if existing != nil {
		w.forID = existing.ID
		if kind != "online" {
			title = "Change the account for " + dxName(*existing)
		}
	}
	lead := map[string]string{
		"ad":       "Reads the domain over LDAP from this computer: domain controllers, replication, sites, Group Policy, accounts, DNS zones and DHCP authorization. Leave the domain empty for this computer’s own domain.",
		"exchange": "Reads the organization through Exchange’s own PowerShell endpoint on the server you name (HTTP 80, Kerberos): servers, databases, mailboxes, connectors, certificates and client addresses. Type the server’s DNS name; the account needs the View-Only Organization Management role or more.",
		"online":   "Opens Microsoft’s sign-in page in your browser. Sign in with a Global Reader or Global Administrator; the application asks only for read permissions and keeps the sign-in only while it is open. Leave the tenant empty to read the tenant of the account that signs in.",
	}[kind]
	nameLabel := map[string]string{"ad": "Domain (optional)", "exchange": "Exchange server", "online": "Tenant (optional)"}[kind]
	ph := map[string]string{"ad": "corp.example.com", "exchange": "exch01.corp.example.com", "online": "contoso.onmicrosoft.com"}[kind]
	w.name = formInput(ph, 0)
	if existing != nil {
		if existing.Name != "organizations" {
			w.name.SetValue(existing.Name)
		}
		w.name.Disabled = true
	}
	kids := []ui.Widget{discHelp(lead), formField(nameLabel, w.name)}
	w.user = formInput(`DOMAIN\user`, 0)
	w.pass = formInput("", 0)
	w.pass.Password = true
	userF, passF := formField("User", w.user), formField("Password", w.pass)
	userF.Base().Grow, passF.Base().Grow = 1, 1
	if kind != "online" {
		w.sign = &installSignIn{key: "dxread", user: w.user, pass: w.pass, userF: userF, passF: passF, nearby: true, label: "Read as", relayout: d.relayout}
		w.sign.noteFn = func() string { return "" }
		if existing != nil && existing.User != "" {
			w.sign.held = true
		}
		w.sign.build()
		if existing != nil && existing.User != "" {
			w.user.SetValue(existing.User)
		}
		w.sign.readFrom(d.api, d.onUI)
		kids = append(kids, w.sign.box, ui.HBox(10, userF, passF))
	} else {
		w.clientID = formInput("00000000-0000-0000-0000-000000000000", 0)
		if existing != nil {
			w.clientID.SetValue(existing.ClientID)
		}
		more := ui.NewLinkButton("Use your organization's own app registration", func() {
			closeBtn := ui.SecondaryButton("Done", "", nil)
			dr := ui.NewDrawer("Use your organization's own app registration", ui.VBox(10, formField("Application (client) ID", w.clientID),
				discHelp("Leave it empty to use Microsoft Graph Command Line Tools, Microsoft's own app. Your own registration needs the redirect address http://localhost as a mobile and desktop application, and the delegated permissions Organization.Read.All, Directory.Read.All and Reports.Read.All.")), closeBtn)
			closeBtn.OnClick = dr.Open(d.ctx)
		})
		kids = append(kids, ui.HBox(0, more, ui.Spacer()))
	}
	w.why = formHelp("")
	w.why.Wrap = true
	kids = append(kids, w.why)
	label := "Read"
	switch {
	case kind == "online":
		label = "Sign in and read"
	case existing != nil:
		label = "Save and read"
	}
	w.go1 = ui.PrimaryButton(label, w.submit)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	w.dr = ui.NewDrawer(title, ui.VBox(12, kids...), w.go1, cancel).Center(520)
	w.close = w.dr.Open(d.ctx)
	cancel.OnClick = w.close
	w.dr.OnClose = w.close
	d.addWin = w
	switch {
	case existing == nil:
		d.ctx.Focus(w.name)
	case kind == "online":
		d.ctx.Focus(w.go1)
	case existing.User != "":
		d.ctx.Focus(w.pass) // hidden while this Windows account reads
	}
}

// submit is dxAddGo.
func (w *dxAddWin) submit() {
	d := w.d
	name := strings.TrimSpace(w.name.Value)
	other := w.kind != "online" && w.sign != nil && !w.sign.isCurrent()
	u, p := "", ""
	if other {
		u, p = strings.TrimSpace(w.user.Value), w.pass.Value
	}
	switch {
	case w.kind == "exchange" && w.forID == "" && name == "":
		w.say("Type the Exchange server’s DNS name.")
		return
	case other && u == "":
		w.say(`Type the user name, such as DOMAIN\admin.`)
		return
	case other && p == "":
		w.say("Type the password of " + u + ".")
		return
	}
	w.go1.Disabled = true
	if w.kind == "online" {
		w.say("Opening Microsoft’s sign-in page…")
	} else {
		w.say("Starting the read…")
	}
	done := func(err error, raw json.RawMessage) {
		w.go1.Disabled = false
		w.pass.SetValue("")
		if err != nil {
			w.say(err.Error())
			return
		}
		w.close()
		if d.addWin == w {
			d.addWin = nil
		}
		id := w.forID
		if id == "" {
			var out struct {
				ID string `json:"id"`
			}
			discJSON(raw, &out)
			id = out.ID
		}
		if id != "" {
			d.paneKey = id
			if d.Places != nil {
				d.Places.SetPick("dx", id)
			}
			d.render()
		}
	}
	if w.forID != "" {
		if w.kind == "online" {
			d.post(map[string]any{"action": "read", "id": w.forID}, done)
			return
		}
		id := w.forID
		d.post(map[string]any{"action": "account", "id": id, "user": u, "password": p}, func(err error, raw json.RawMessage) {
			if err != nil {
				done(err, raw)
				return
			}
			d.post(map[string]any{"action": "read", "id": id}, done)
		})
		return
	}
	cid := ""
	if w.clientID != nil {
		cid = strings.TrimSpace(w.clientID.Value)
	}
	d.post(map[string]any{"action": "add", "kind": w.kind, "name": name, "user": u, "password": p, "clientId": cid, "read": true}, done)
}

// dxRepWin is Write report (dxRepOpen, dxRepWrite): the formats, none
// ticked, and the files written with Open and Save as….
type dxRepWin struct {
	d       *Directory
	id      string
	boxes   map[string]*ui.Checkbox
	go1     *ui.Button
	why     *ui.Label
	out     *ui.Box
	busy    bool
	dr      *ui.Drawer
	formats []string
}

// openReport is dxRepOpen.
func (d *Directory) openReport(r DxSource) {
	if d.ctx == nil {
		return
	}
	w := &dxRepWin{d: d, id: r.ID, boxes: map[string]*ui.Checkbox{}}
	var kids []ui.Widget
	kids = append(kids, discHelp("Writes the last read of this source into its folder. Pick one or more formats."))
	for _, f := range [][2]string{{"html", "Interactive web page (search, navigation and links)"}, {"docx", "Word (contents, headings and tables)"}, {"pdf", "PDF (contents, bookmarks and links)"}} {
		cb := ui.NewCheckbox(f[1], false, func(bool) { w.sync() })
		w.boxes[f[0]] = cb
		w.formats = append(w.formats, f[0])
		kids = append(kids, cb)
	}
	all := ui.SecondaryButton("Select all", "", func() {
		for _, cb := range w.boxes {
			cb.Checked = true
		}
		w.sync()
	})
	w.go1 = ui.PrimaryButton("Write report", w.write)
	w.why = formHelp("")
	row := ui.HBox(8, all, w.go1, w.why, ui.Spacer())
	row.Align = ui.AlignCenter
	w.out = ui.VBox(8)
	kids = append(kids, row, w.out)
	w.dr = ui.NewDrawer("Write report: "+dxName(r), ui.VBox(10, kids...)).Center(520)
	close := w.dr.Open(d.ctx)
	w.dr.OnClose = close
	d.repWin = w
	w.sync()
}

func (w *dxRepWin) picked() []string {
	var out []string
	for _, f := range w.formats {
		if w.boxes[f].Checked {
			out = append(out, f)
		}
	}
	return out
}

// sync is dxRepSync.
func (w *dxRepWin) sync() {
	n := len(w.picked())
	w.go1.Disabled = w.busy || n == 0
	switch {
	case w.busy:
		w.why.Text = "Writing…"
	case n == 0:
		w.why.Text = "Pick at least one format."
	default:
		w.why.Text = ""
	}
}

// write is dxRepWrite.
func (w *dxRepWin) write() {
	formats := w.picked()
	if len(formats) == 0 || w.busy {
		return
	}
	w.busy = true
	w.sync()
	w.out.Children = nil
	d := w.d
	d.post(map[string]any{"action": "report", "id": w.id, "formats": formats}, func(err error, raw json.RawMessage) {
		w.busy = false
		w.sync()
		w.out.Children = nil
		if err != nil {
			e := ui.Text(err.Error(), 12.5, ui.WeightNormal, ui.ToneBad)
			e.Wrap = true
			w.out.Children = []ui.Widget{e}
			return
		}
		var out struct {
			Files []struct {
				Format   string `json:"format"`
				Name     string `json:"name"`
				OpenKind string `json:"openKind"`
			} `json:"files"`
			Error  any    `json:"error"`
			Folder string `json:"folder"`
		}
		discJSON(raw, &out)
		if out.Error != nil && out.Error != "" {
			w.out.Children = append(w.out.Children, discInfo(fmt.Sprint(msgText(out.Error))))
		}
		w.out.Children = append(w.out.Children, discHelp("Wrote "+plural(len(out.Files), "file")+"."))
		names := map[string]string{"html": "Web page", "docx": "Word", "pdf": "PDF", "xlsx": "Excel"}
		saved := formHelp("")
		for i, f := range out.Files {
			kind := f.OpenKind
			if kind == "" {
				kind = fmt.Sprintf("statusreport:%d", i)
			}
			nm := names[f.Format]
			if nm == "" {
				nm = f.Format
			}
			open := ui.SecondaryButton("Open", "", func() { d.post2("/api/open", map[string]any{"kind": kind}, nil) })
			save := ui.SecondaryButton("Save as…", "", func() {
				saved.Text = "Choose where to save the copy…"
				d.post2("/api/report/savecopy", map[string]any{"kind": kind}, func(err error, raw json.RawMessage) {
					if err != nil {
						saved.Text = err.Error()
						return
					}
					var s struct {
						Path      string `json:"path"`
						Cancelled bool   `json:"cancelled"`
					}
					discJSON(raw, &s)
					if s.Cancelled {
						saved.Text = "Nothing was saved."
					} else {
						saved.Text = "Saved a copy to " + s.Path + "."
					}
				})
			})
			fn := formHelp(f.Name)
			fn.Shrink = true
			line := ui.HBox(8, ui.Text(nm, 12.5, ui.WeightSemibold, ui.ToneText), grow(fn), open, save)
			line.Align = ui.AlignCenter
			w.out.Children = append(w.out.Children, line)
		}
		id := w.id
		fb := ui.SecondaryButton("Open folder", "", func() { d.post(map[string]any{"action": "folder", "id": id}, nil) })
		tools := ui.HBox(8, fb, formHelp(out.Folder), ui.Spacer())
		tools.Align = ui.AlignCenter
		w.out.Children = append(w.out.Children, tools, saved)
	})
}

// msgText is the say and do of a page message, or its text.
func msgText(v any) string {
	if m, ok := v.(map[string]any); ok {
		s, _ := m["say"].(string)
		if do, _ := m["do"].(string); do != "" {
			s += " " + do
		}
		return s
	}
	return fmt.Sprint(v)
}

// post2 posts to any route and runs done on the UI thread.
func (d *Directory) post2(path string, body any, done func(error, json.RawMessage)) {
	go func() {
		var raw json.RawMessage
		err := discPost(d.api, path, body, &raw)
		d.onUI(func() {
			if done != nil {
				done(err, raw)
			}
			d.relayout()
		})
	}()
}

// dxFixWin is a guided fix or Undo (dxFixOpen and the rest): what changes,
// the items to tick, the typed or chosen values, Preview changes, the
// preview, the confirmation and Apply.
type dxFixWin struct {
	d       *Directory
	id      string
	name    string
	fix     string
	offer   *DxOffer
	record  *DxRecord
	picked  map[string]bool
	items   map[string]*ui.Checkbox
	input   *ui.TextField
	choose  *ui.Select
	more    []ui.Widget
	moreVal []func() string
	count   *ui.Label
	prevGo  *ui.Button
	prevWhy *ui.Label
	preview *ui.Box
	pv      *dxPreview
	busy    bool
	tick    *ui.ConfirmTick
	why     *ui.Label
	apply   *ui.Button
	dr      *ui.Drawer
	close   func()
}

type dxPreview struct {
	Title   string     `json:"title"`
	Confirm string     `json:"confirm"`
	At      string     `json:"at"`
	Changes []DxChange `json:"changes"`
	Blocks  []string   `json:"blocks"`
	Met     []string   `json:"met"`
}

// openFix is dxFixOpen.
func (d *Directory) openFix(r DxSource, offer *DxOffer, record *DxRecord) {
	if d.ctx == nil {
		return
	}
	w := &dxFixWin{d: d, id: r.ID, name: dxName(r), offer: offer, record: record, picked: map[string]bool{}, items: map[string]*ui.Checkbox{}}
	var title, say string
	if offer != nil {
		w.fix, title, say = offer.ID, offer.Title, offer.Say
	} else {
		w.fix = "undo:" + record.ID
		title = record.Undo
		if title == "" {
			title = "Undo " + record.Title
		}
		say = "Puts back what “" + record.Title + "” changed on " + discTime(record.AppliedAt, d.Now()) + ", and only that."
	}
	kids := []ui.Widget{discHelp(say)}
	if offer != nil && offer.Irreversible {
		kids = append(kids, &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}, Node: ui.Node{Children: []ui.Widget{discHelp(offer.Undo)}}})
	} else if offer != nil && offer.Undo != "" {
		kids = append(kids, discHelp(offer.Undo))
	}
	if offer != nil && len(offer.Items) > 0 {
		w.count = formHelp("")
		all := ui.SecondaryButton("Select all", "", func() {
			for k, cb := range w.items {
				cb.Checked = true
				w.picked[k] = true
			}
			w.changed()
		})
		none := ui.SecondaryButton("Select none", "", func() {
			for _, cb := range w.items {
				cb.Checked = false
			}
			w.picked = map[string]bool{}
			w.changed()
		})
		bar := ui.HBox(8, all, none, w.count, ui.Spacer())
		bar.Align = ui.AlignCenter
		var rows [][]ui.Widget
		for _, it := range offer.Items {
			key := it.Key
			cb := ui.NewCheckbox("", false, func(on bool) {
				if on {
					w.picked[key] = true
				} else {
					delete(w.picked, key)
				}
				w.changed()
			})
			cb.Tooltip = "Tick " + it.Label
			w.items[key] = cb
			rows = append(rows, []ui.Widget{cb, dxCell(it.Label), dxCell(it.Detail)})
		}
		t := dxFixList([]string{"", "Account", "Last sign-in"}, rows)
		t.PickCol = true
		kids = append(kids, bar, t)
	}
	if offer != nil && offer.Input != nil {
		kids = append(kids, formField(offer.Input.Label, w.inputBox(offer.Input, true)))
	}
	if offer != nil {
		for i := range offer.Inputs {
			in := offer.Inputs[i]
			kids = append(kids, formField(in.Label, w.inputBox(&in, false)))
		}
	}
	w.prevGo = ui.SecondaryButton("Preview changes", "", w.runPreview)
	w.prevWhy = formHelp("")
	pr := ui.HBox(8, w.prevGo, w.prevWhy, ui.Spacer())
	pr.Align = ui.AlignCenter
	w.preview = ui.VBox(8)
	w.tick = ui.NewConfirmTick("", nil)
	w.tick.OnChange = func(bool) { w.sync() }
	w.tick.Hidden = true
	w.why = formHelp("")
	w.why.Wrap = true
	kids = append(kids, pr, w.preview, w.tick, w.why)
	w.apply = ui.PrimaryButton("Apply changes", w.applyGo)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	w.dr = ui.NewDrawer(title, ui.VBox(12, kids...), w.apply, cancel).Center(520)
	w.close = w.dr.Open(d.ctx)
	cancel.OnClick = func() { w.close(); d.fixWin = nil }
	w.dr.OnClose = cancel.OnClick
	d.fixWin = w
	w.sync()
}

// inputBox makes a typed field or a choice for one of the offer's boxes.
func (w *dxFixWin) inputBox(in *DxOfferInput, first bool) ui.Widget {
	if len(in.Options) > 0 {
		opts := []ui.Option{{Value: "", Text: "Choose…"}}
		for _, o := range in.Options {
			opts = append(opts, ui.Option{Value: o.Value, Text: o.Label})
		}
		s := ui.NewSelect(opts, "", func(string) { w.changed() })
		s.PageLook = true
		if first {
			w.choose = s
		} else {
			w.moreVal = append(w.moreVal, func() string { return s.Value })
		}
		return s
	}
	t := formInput("", 0)
	t.OnChange = func(string) { w.changed() }
	if first {
		w.input = t
	} else {
		w.moreVal = append(w.moreVal, func() string { return strings.TrimSpace(t.Value) })
	}
	return t
}

// inputValue is dxFixInputValue.
func (w *dxFixWin) inputValue() string {
	switch {
	case w.choose != nil:
		return w.choose.Value
	case w.input != nil:
		return strings.TrimSpace(w.input.Value)
	}
	return ""
}

func (w *dxFixWin) moreValues() []string {
	out := make([]string, len(w.moreVal))
	for i, f := range w.moreVal {
		out[i] = f()
	}
	return out
}

func (w *dxFixWin) pickedKeys() []string {
	var out []string
	if w.offer != nil {
		for _, it := range w.offer.Items {
			if w.picked[it.Key] {
				out = append(out, it.Key)
			}
		}
	}
	return out
}

// sent is dxFixPicked: the fixed items, the values in order, then the
// ticked items.
func (w *dxFixWin) sent() []string {
	o := w.offer
	if o != nil && (len(o.Fixed) > 0 || o.Input != nil || len(o.Inputs) > 0) {
		v := append([]string{}, o.Fixed...)
		if o.Input != nil {
			if x := w.inputValue(); x != "" {
				v = append(v, x)
			}
		}
		for _, m := range w.moreValues() {
			if m != "" {
				v = append(v, m)
			}
		}
		if len(o.Items) > 0 {
			v = append(v, w.pickedKeys()...)
		}
		return v
	}
	keys := w.pickedKeys()
	sort.Strings(keys)
	return keys
}

// changed is dxFixChanged: a new choice needs a new preview.
func (w *dxFixWin) changed() {
	w.pv = nil
	w.preview.Children = nil
	w.tick.Checked = false
	w.sync()
}

// sync is dxFixSync.
func (w *dxFixWin) sync() {
	o := w.offer
	n := len(w.picked)
	if w.count != nil {
		w.count.Text = fmt.Sprintf("%d of %d ticked", n, len(o.Items))
	}
	max := 200
	if o != nil && o.MaxItems > 0 {
		max = o.MaxItems
	}
	pwhy := ""
	if o != nil {
		miss := -1
		mv := w.moreValues()
		for i := range o.Inputs {
			if miss < 0 && mv[i] == "" {
				miss = i
			}
		}
		switch {
		case o.Input != nil && w.inputValue() == "":
			lab := strings.ToLower(o.Input.Label)
			switch {
			case len(o.Input.Options) > 0 && len(o.Items) > 0:
				pwhy = "Choose the " + lab + " first."
			case len(o.Input.Options) > 0:
				pwhy = "Choose where to move it first."
			case len(o.Items) > 0 || len(o.Inputs) > 0:
				pwhy = "Type the " + lab + " first."
			default:
				pwhy = "Type the name first."
			}
		case miss >= 0:
			verb := "Type the "
			if len(o.Inputs[miss].Options) > 0 {
				verb = "Choose the "
			}
			pwhy = verb + strings.ToLower(o.Inputs[miss].Label) + " first."
		case len(o.Items) > 0 && n == 0:
			pwhy = "Tick the accounts to change first."
		case n > max:
			pwhy = fmt.Sprintf("Tick at most %d at a time.", max)
		}
	}
	w.prevGo.Disabled = pwhy != "" || w.busy
	if !w.busy {
		w.prevWhy.Text = pwhy
	}
	pv := w.pv
	w.tick.Hidden = pv == nil || ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"
	if pv != nil {
		x := w.name
		if x == "" {
			x = "this source"
		}
		if o != nil && o.Irreversible {
			w.tick.Text = "I understand this changes " + x + " and cannot be undone"
		} else {
			w.tick.Text = "I understand the changes listed are made in " + x
		}
		w.tick.Expected, w.tick.TypedLabel = pv.Confirm, "Type "+pv.Confirm+" to confirm"
	}
	why := ""
	switch {
	case w.busy:
		why = "Wait for the preview."
	case pv == nil:
		why = "Preview the changes first."
	case len(pv.Blocks) > 0:
		why = "Something stops this change; see the preview."
	case len(pv.Changes) == 0:
		why = "Nothing needs changing."
	case !w.tick.Hidden && !w.tick.Checked:
		if w.tick.Typed() {
			why = "Type " + pv.Confirm + " to confirm."
		} else {
			why = "Tick “I understand” first."
		}
	}
	w.why.Text = why
	w.apply.Disabled = why != ""
	w.apply.Text = "Apply changes"
	if pv != nil && len(pv.Changes) == 1 {
		w.apply.Text = "Apply the change"
	} else if pv != nil && len(pv.Changes) > 1 {
		w.apply.Text = fmt.Sprintf("Apply %d changes", len(pv.Changes))
	}
}

// runPreview is dxFixPreviewGo.
func (w *dxFixWin) runPreview() {
	w.busy, w.pv = true, nil
	w.preview.Children = nil
	w.prevWhy.Text = "Reading what is there now… nothing is changed."
	w.sync()
	d := w.d
	d.post2("/api/directory", map[string]any{"action": "fixPreview", "id": w.id, "fix": w.fix, "items": w.sent()}, func(err error, raw json.RawMessage) {
		if d.fixWin != w {
			return
		}
		w.busy = false
		w.prevWhy.Text = ""
		if err != nil {
			e := ui.Text(err.Error(), 12.5, ui.WeightNormal, ui.ToneBad)
			e.Wrap = true
			w.preview.Children = []ui.Widget{e}
			w.sync()
			return
		}
		var out struct {
			Preview *dxPreview `json:"preview"`
		}
		discJSON(raw, &out)
		w.pv = out.Preview
		w.render()
		w.sync()
	})
}

// render is dxFixRenderPreview.
func (w *dxFixWin) render() {
	pv := w.pv
	w.preview.Children = nil
	if pv == nil {
		return
	}
	for _, b := range pv.Blocks {
		e := ui.Text(b, 12.5, ui.WeightNormal, ui.ToneBad)
		e.Wrap = true
		w.preview.Children = append(w.preview.Children, e)
	}
	head := "Nothing to change"
	if n := len(pv.Changes); n > 0 {
		head = plural(n, "change") + " (read " + dxClock(pv.At, w.d.Now()) + ")"
	}
	w.preview.Children = append(w.preview.Children, ui.Text(head, 13, ui.WeightSemibold, ui.ToneText))
	if len(pv.Changes) > 0 {
		var rows [][]ui.Widget
		for _, c := range pv.Changes {
			rows = append(rows, []ui.Widget{dxCell(c.Target), dxCell(c.What), dxCell(c.Before), dxCell(c.After)})
		}
		t := dxFixList([]string{"Target", "Change", "Now", "After"}, rows)
		w.preview.Children = append(w.preview.Children, t,
			discHelp("Apply reads everything again first and changes nothing if it differs from this list. The preview is valid for 30 minutes."))
	}
	for _, m := range pv.Met {
		w.preview.Children = append(w.preview.Children, discHelp("• "+m))
	}
}

func dxClock(t string, now time.Time) string { return FmtWhen(t, now, true) }

// applyGo is dxFixApplyGo.
func (w *dxFixWin) applyGo() {
	if w.pv == nil {
		return
	}
	run := func() {
		pv := w.pv
		w.apply.Disabled = true
		w.why.Text = "Starting the change…"
		d := w.d
		confirm := pv.Confirm
		if !w.tick.Hidden {
			confirm = w.tick.Value()
		}
		d.post2("/api/directory", map[string]any{"action": "fixApply", "id": w.id, "fix": w.fix, "confirm": confirm}, func(err error, raw json.RawMessage) {
			if d.fixWin != w {
				return
			}
			if err != nil {
				w.why.Text = ""
				e := ui.Text(err.Error(), 12.5, ui.WeightNormal, ui.ToneBad)
				e.Wrap = true
				w.preview.Children = append(w.preview.Children, e)
				w.apply.Disabled = false
				return
			}
			w.close()
			d.fixWin = nil
			d.forget()
			d.tree.forget()
			d.why.Text = pv.Title + ": changing, then reading " + w.name + " again…"
			var v struct {
				View *struct {
					Sources []DxSource `json:"sources"`
				} `json:"view"`
			}
			discJSON(raw, &v)
			if v.View != nil {
				d.apply(v.View.Sources)
			}
		})
	}
	if ui.ConfirmStyle == "prompt" && w.d.ctx != nil {
		var dl *ui.Dialog
		ok := ui.PrimaryButton(w.apply.Text, func() { dl.Close(); run() })
		cancel := ui.SecondaryButton("Cancel", "", func() { dl.Close() })
		dl = ui.NewDialog(w.pv.Title+"?", formHelp("The changes listed are made in "+w.name+"."), cancel, ok)
		dl.Show(w.d.ctx)
		return
	}
	run()
}
