package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The New folder replication job wizard (#ffWizard, ffWizardOpen, rule
// 124's parts): Servers, Folders, Where, When and Review, in the shared
// step bar, body and footer. Text typed in a box only checks the footer
// again; a tick, a choice or a read builds the step again, as the page does.

var ffWzNames = []string{"Servers", "Folders", "Where", "When", "Review"}

var ffDrivePath = regexp.MustCompile(`^[A-Za-z]:\\.`)

func ffKey(p string) string { return strings.ToLower(p) }

// ffWzRow is one folder the wizard knows: read from the old server or
// added by its path.
type ffWzRow struct {
	key      string
	item     FfItem
	system   bool
	warnings []string
}

type ffWzDest struct {
	path, name string
	edited     bool
}

type ffWzFo struct {
	shutdown, takeAddress                   bool
	address, adapter, name, dnsServer, zone string
}

type ffWizard struct {
	f   *ReplicateFolders
	dlg *ui.Dialog

	step                             int
	id                               string
	source, sourceUser, sourcePass   string
	here                             bool
	target, targetUser, targetPass   string
	list                             []*ffWzRow
	picked                           map[string]bool
	listSrc, discovered, discoverErr string
	discovering                      bool
	root                             string
	dest                             map[string]*ffWzDest
	minutes, bw                      string
	fo                               ffWzFo
	name                             string
	nameEdited, saving               bool
	err                              string
	heldSource, heldTarget           bool
	heldSourceUser, heldTargetUser   string
	st                               SignInState
	srcSign, tgtSign                 *installSignIn
	stepper                          *ui.Stepper
	body                             *ui.Box
	scroll                           *ui.Scroll
	foot                             *ui.WizardFooter
	back, next                       *ui.Button
	count                            *ui.Label
	addNote                          *ui.Label
	saved                            bool
}

// OpenWizard is ffWizardOpen: j is the job to change, nil for a new one.
// closed, when set, runs once the wizard closes with whether it saved.
func (f *ReplicateFolders) OpenWizard(j *FfJob, closed func(saved bool)) {
	if f.ctx == nil {
		return
	}
	wz := &ffWizard{f: f, here: true, picked: map[string]bool{}, dest: map[string]*ffWzDest{}, minutes: "15", bw: "0"}
	if j != nil {
		wz.id, wz.source, wz.sourceUser = j.ID, j.Source, j.SourceUser
		wz.here, wz.target, wz.targetUser = j.Target == "", j.Target, j.TargetUser
		if j.Minutes > 0 {
			wz.minutes = strconv.Itoa(j.Minutes)
		}
		wz.bw = strconv.Itoa(j.BandwidthMbps)
		fo := j.Failover
		wz.fo = ffWzFo{shutdown: fo.Shutdown, takeAddress: fo.TakeAddress, adapter: fo.Adapter, name: fo.Name, dnsServer: fo.DNSServer, zone: fo.DNSZone}
		if fo.Address != "" {
			wz.fo.address = IPMaskText(fo.Address)
		}
		wz.name, wz.nameEdited, wz.listSrc = j.Name, true, ffKey(j.Source)
		wz.heldSource, wz.heldTarget, wz.heldSourceUser, wz.heldTargetUser = j.SourceHeld, j.TargetHeld, j.SourceUser, j.TargetUser
		for _, it := range j.Items {
			k := ffKey(it.Path)
			wz.list = append(wz.list, &ffWzRow{key: k, item: it})
			wz.picked[k] = true
			wz.dest[k] = &ffWzDest{path: it.DestPath, name: it.DestName, edited: true}
		}
	}
	f.wz, f.wzClosed = wz, closed
	wz.stepper = ui.NewStepper(ffWzNames...)
	wz.stepper.OnPick = func(i int) {
		if i < wz.step && !wz.saving {
			wz.step = i
			wz.render()
		}
	}
	wz.body = ui.VBox(12)
	wz.scroll = ui.NewScroll(wz.body)
	wz.scroll.Grow = 1
	wz.back = ui.SecondaryButton("Back", "", func() {
		if wz.step > 0 && !wz.saving {
			wz.step--
			wz.render()
		}
	})
	wz.next = ui.PrimaryButton("Next", wz.onNext)
	wz.foot = ui.NewWizardFooter(wz.back, wz.next)
	frame := ui.VBox(10, wz.stepper, wz.scroll, wz.foot)
	h := 560.0
	if ws := f.ctx.WindowSize(); ws.H > 0 {
		h = math.Max(360, math.Min(ws.H-130, 620))
	}
	frame.FixedH = h
	title := "New folder replication job"
	if j != nil {
		title = "Change " + j.Name
	}
	wz.dlg = ui.NewDialog(title, frame)
	wz.dlg.Width, wz.dlg.HeadH, wz.dlg.TitleSize, wz.dlg.PadX = 960, 48, 14, 14
	wz.dlg.SetPadding(ui.Insets{Top: 10, Right: 14, Bottom: 12, Left: 14}, ui.Insets{})
	wz.dlg.UseCloseText("Close")
	wz.dlg.OnClose = func() {
		if f.wz == wz {
			f.wz = nil
		}
		if cb := f.wzClosed; cb != nil {
			f.wzClosed = nil
			cb(wz.saved)
		}
	}
	wz.dlg.Show(f.ctx)
	wz.render()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var st SignInState
		if f.api.Get(ctx, "/api/state", &st) == nil {
			f.onUI(func() {
				wz.st = st
				for _, s := range []*installSignIn{wz.srcSign, wz.tgtSign} {
					if s != nil {
						s.st = st
						s.apply()
					}
				}
				wz.nav()
			})
		}
	}()
}

func (wz *ffWizard) this() string { return wz.f.this() }

func (wz *ffWizard) pickedRows() []*ffWzRow {
	var out []*ffWzRow
	for _, c := range wz.list {
		if wz.picked[c.key] {
			out = append(out, c)
		}
	}
	return out
}

func (wz *ffWizard) destOf(c *ffWzRow) ffWzDest {
	if d := wz.dest[c.key]; d != nil && d.edited {
		return *d
	}
	root := strings.TrimRight(strings.TrimSpace(wz.root), `\`)
	leaf := c.item.Share
	if leaf == "" {
		leaf = c.item.Name
	}
	d := ffWzDest{name: c.item.Share}
	if root != "" {
		d.path = root + `\` + leaf
	}
	return d
}

// why is ffWzWhy.
func (wz *ffWizard) why() string {
	t := strings.TrimSpace
	switch wz.step {
	case 0:
		switch {
		case t(wz.source) == "":
			return "Type the old server's name."
		case !wz.here && t(wz.target) == "":
			return "Type the new server's name."
		case !wz.here && t(wz.sourceUser) == "":
			return "Type an account for the old server: the new server signs in to it."
		case wz.sourceUser != "" && wz.sourcePass == "" && !wz.heldSource:
			return "Type the old server's password."
		case !wz.here && wz.targetUser != "" && wz.targetPass == "" && !wz.heldTarget:
			return "Type the new server's password."
		case !wz.here && ffSameServer(wz.target, wz.source):
			return "The new server must be another computer."
		}
	case 1:
		if wz.discovering {
			return "Reading the old server's shares…"
		}
		if len(wz.pickedRows()) == 0 {
			return "Tick at least one share or add a folder."
		}
	case 2:
		seen := map[string]bool{}
		dup := ""
		for _, c := range wz.pickedRows() {
			d := wz.destOf(c)
			if !ffDrivePath.MatchString(d.path) {
				return "Give " + c.item.Name + ` a full folder path on the new server, such as D:\Shares\` + c.item.Name + "."
			}
			if n := strings.ToLower(d.name); n != "" {
				if seen[n] {
					dup = n
				}
				seen[n] = true
			}
		}
		if dup != "" {
			return "Two folders are shared as " + dup + "."
		}
	case 3:
		m, err := strconv.ParseFloat(t(wz.minutes), 64)
		if err != nil || m < 1 || m > 1440 {
			return "Copy every 1 to 1440 minutes."
		}
		if wz.fo.takeAddress {
			if IPMaskParse(wz.fo.address) == nil {
				return "Type the old server's address with its mask, such as 10.0.0.11 / 255.255.255.0."
			}
		}
		if wz.fo.name == "dns" && wz.fo.takeAddress {
			return "Taking the address already keeps the name working; leave DNS as it is."
		}
		if wz.fo.name == "dns" && t(wz.fo.dnsServer) == "" {
			return "Type the DNS server to change."
		}
	case 4:
		if t(wz.name) == "" {
			return "Name the job."
		}
		if wz.saving {
			return "Saving…"
		}
		return wz.err
	}
	return ""
}

// nav is ffWzNav.
func (wz *ffWizard) nav() {
	why := wz.why()
	wz.back.Disabled = wz.step == 0 || wz.saving
	wz.next.Text = "Next"
	if wz.step == 4 {
		wz.next.Text = "Save and start copying"
		if wz.id != "" {
			wz.next.Text = "Save changes"
		}
	}
	wz.next.Disabled = why != "" && !(wz.step == 4 && wz.err != "" && !wz.saving && strings.TrimSpace(wz.name) != "")
	wz.foot.Why.Text, wz.foot.Why.ColorFn, wz.foot.Why.Tone = why, nil, ui.ToneMuted
	if wz.err != "" && wz.step == 4 {
		wz.foot.Why.Tone = ui.ToneBad
	}
	if wz.count != nil {
		wz.count.Text = fmt.Sprintf("%d of %d ticked", len(wz.pickedRows()), len(wz.list))
	}
	wz.f.relayout()
}

// field is ffWzField: a labeled box that calls on and checks the footer.
func (wz *ffWizard) field(label, value, placeholder string, password bool, on func(string)) (ui.Widget, *ui.TextField) {
	in := formInput(placeholder, 0)
	in.Height, in.Password = 32, password
	in.SetValue(value)
	in.OnChange = func(v string) { on(v); wz.nav() }
	return formField(label, in), in
}

func ffRow(ws ...ui.Widget) *ui.Box {
	cols := newEqualCols(len(ws), 12)
	cols.Children = ws
	return ui.VBox(0, cols)
}

// render is ffWzRender.
func (wz *ffWizard) render() {
	for i, s := range wz.stepper.Steps {
		switch {
		case i == wz.step:
			s.State = ui.StepCurrent
		case i < wz.step:
			s.State = ui.StepDone
		default:
			s.State = ui.StepTodo
		}
		s.Sum = ""
		if i >= wz.step {
			continue
		}
		switch i {
		case 0:
			tgt := wz.target
			if wz.here {
				tgt = wz.this()
			}
			s.Sum = ffShort(wz.source) + " → " + ffShort(tgt)
		case 1:
			s.Sum = plural(len(wz.pickedRows()), "folder")
		case 3:
			s.Sum = "Every " + strings.TrimSpace(wz.minutes) + " min"
		}
	}
	wz.count, wz.srcSign, wz.tgtSign = nil, nil, nil
	switch wz.step {
	case 0:
		wz.body.Children = wz.servers()
	case 1:
		wz.body.Children = wz.folders()
	case 2:
		wz.body.Children = wz.where()
	case 3:
		wz.body.Children = wz.when()
	default:
		wz.body.Children = wz.review()
	}
	wz.nav()
}

func (wz *ffWizard) heading(t string) ui.Widget {
	return bodyText(t, 14, ui.WeightBold, "#1b2942")
}

// servers is ffWzServers.
func (wz *ffWizard) servers() []ui.Widget {
	src, _ := wz.field("Old server (where the folders are now)", wz.source, "FS01.example.com", false, func(v string) { wz.source = v })
	suF, su := wz.field("User name", wz.sourceUser, `EXAMPLE\admin`, false, func(v string) { wz.sourceUser = v })
	spF, sp := wz.field("Password", wz.sourcePass, "", true, func(v string) { wz.sourcePass = v })
	if wz.heldSource {
		sp.Placeholder = "(kept)"
	}
	wz.srcSign = &installSignIn{user: su, pass: sp, userF: suF, passF: spF, st: wz.st, label: "Connect to the old server as",
		held: wz.heldSourceUser != "", relayout: wz.f.relayout}
	wz.srcSign.cant = func() string {
		if wz.here {
			return ""
		}
		return "the new server signs in to the old one, and Windows does not pass your sign-in on to a second computer. Type an account."
	}
	wz.srcSign.onCurrent = func() { wz.sourceUser, wz.sourcePass = "", ""; wz.nav() }
	wz.srcSign.build()
	if !wz.srcSign.isCurrent() {
		wz.sourceUser = su.Value
	}
	out := []ui.Widget{ffRow(src, ui.Spacer()), wz.srcSign.box, ffRow(suF, spF), wz.heading("New server (where the folders go)")}
	cards := ui.NewChoiceGrid(&ui.Choice{Title: "This computer", Desc: wz.this() + " pulls the folders itself."},
		&ui.Choice{Title: "Another server", Desc: "It pulls straight from the old server; files never pass through this computer."})
	cards.Selected = 1
	if wz.here {
		cards.Selected = 0
	}
	cards.OnPick = func(i int) { wz.here = i == 0; wz.render() }
	out = append(out, cards)
	if !wz.here {
		tg, _ := wz.field("New server", wz.target, "FS02.example.com", false, func(v string) { wz.target = v })
		tuF, tu := wz.field("User name", wz.targetUser, "", false, func(v string) { wz.targetUser = v })
		tpF, tp := wz.field("Password", wz.targetPass, "", true, func(v string) { wz.targetPass = v })
		if wz.heldTarget {
			tp.Placeholder = "(kept)"
		}
		wz.tgtSign = &installSignIn{user: tu, pass: tp, userF: tuF, passF: tpF, st: wz.st, label: "Connect to the new server as",
			held: wz.heldTargetUser != "", relayout: wz.f.relayout}
		wz.tgtSign.onCurrent = func() { wz.targetUser, wz.targetPass = "", ""; wz.nav() }
		wz.tgtSign.build()
		if !wz.tgtSign.isCurrent() {
			wz.targetUser = tu.Value
		}
		out = append(out, ffRow(tg, ui.Spacer()), wz.tgtSign.box, ffRow(tuF, tpF))
	}
	// A choice of the sign-in changes the user box, so keep the job in step.
	for _, s := range []*installSignIn{wz.srcSign, wz.tgtSign} {
		if s == nil {
			continue
		}
		s := s
		pick := s.oth.OnPick
		s.oth.OnPick = func() {
			pick()
			if s == wz.srcSign {
				wz.sourceUser = s.user.Value
			} else {
				wz.targetUser = s.user.Value
			}
			wz.nav()
		}
	}
	return out
}

// discover is ffWzDiscover.
func (wz *ffWizard) discover() {
	src := ffKey(strings.TrimSpace(wz.source))
	if wz.listSrc != "" && wz.listSrc != src {
		wz.list, wz.picked, wz.dest = nil, map[string]bool{}, map[string]*ffWzDest{}
	}
	wz.listSrc, wz.discovering, wz.discoverErr = src, true, ""
	wz.discovered = ffKey(wz.source) + "|" + wz.sourceUser
	wz.render()
	f := wz.f
	body := map[string]any{"action": "discover", "id": wz.id, "source": strings.TrimSpace(wz.source), "sourceUser": strings.TrimSpace(wz.sourceUser), "sourcePassword": wz.sourcePass}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		var out struct {
			Shares []ffDiscShare `json:"shares"`
		}
		err := f.api.Post(ctx, "/api/filejobs", body, &out)
		f.onUI(func() {
			if f.wz != wz {
				return
			}
			wz.discovering = false
			if err != nil {
				wz.discoverErr, wz.discovered = err.Error(), ""
				wz.render()
				return
			}
			wz.merge(out.Shares)
			wz.render()
		})
	}()
}

// ffDiscShare is one share the old server reported.
type ffDiscShare struct {
	FfShareDef
	Path     string   `json:"path"`
	System   bool     `json:"system"`
	Warnings []string `json:"warnings"`
}

// merge applies a read: a folder keeps its tick and destination, but its
// share details always come from this read.
func (wz *ffWizard) merge(shares []ffDiscShare) {
	groups := map[string][]ffDiscShare{}
	var order []string
	for _, x := range shares {
		k := ffKey(x.Path)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], x)
	}
	keep := wz.list[:0]
	for _, c := range wz.list {
		if c.item.Share == "" || groups[c.key] != nil {
			keep = append(keep, c)
			continue
		}
		if wz.picked[c.key] {
			c.warnings = []string{"The old server no longer shares this folder; it is copied but not shared at failover."}
			c.item.Share, c.item.AlsoShares, c.item.Access = "", nil, nil
			if d := wz.dest[c.key]; d != nil {
				d.name = ""
			}
			keep = append(keep, c)
			continue
		}
		delete(wz.dest, c.key)
	}
	wz.list = keep
	for _, k := range order {
		g := groups[k]
		var hit *ffWzRow
		for _, c := range wz.list {
			if c.key == k {
				hit = c
			}
		}
		want := ""
		if hit != nil {
			want = strings.ToLower(hit.item.Share)
		}
		main := g[0]
		for _, x := range g {
			if strings.ToLower(x.Name) == want {
				main = x
				break
			}
		}
		var item FfItem
		if hit != nil {
			item = hit.item
		}
		name := main.Name
		if hit != nil && hit.item.Share == "" {
			name = hit.item.Name
		}
		m := main.FfShareDef
		item.Description, item.FolderEnumerationMode, item.CachingMode = m.Description, m.FolderEnumerationMode, m.CachingMode
		item.EncryptData, item.ConcurrentUserLimit, item.Access = m.EncryptData, m.ConcurrentUserLimit, m.Access
		item.Name, item.Share, item.Path = name, main.Name, main.Path
		item.AlsoShares = nil
		for _, x := range g {
			if x.Name == main.Name && x.Path == main.Path {
				continue
			}
			a := x.FfShareDef
			a.DestName = x.Name
			item.AlsoShares = append(item.AlsoShares, a)
		}
		sys := true
		var warn []string
		for _, x := range g {
			sys = sys && x.System
			warn = append(warn, x.Warnings...)
		}
		if hit != nil {
			hit.item, hit.system, hit.warnings = item, sys, warn
		} else {
			wz.list = append(wz.list, &ffWzRow{key: k, item: item, system: sys, warnings: warn})
		}
	}
}

// folders is ffWzFolders.
func (wz *ffWizard) folders() []ui.Widget {
	var out []ui.Widget
	if !wz.discovering && wz.discovered != ffKey(wz.source)+"|"+wz.sourceUser && wz.discoverErr == "" {
		wz.f.onUI(func() {
			if wz.step == 1 && !wz.discovering {
				wz.discover()
			}
		})
	}
	if wz.discovering {
		out = append(out, formHelp("Reading the shares of "+ffShort(wz.source)+"…"))
	}
	if wz.discoverErr != "" {
		out = append(out, wz.f.errLine2("Could not read the shares of "+ffShort(wz.source)+": "+wz.discoverErr),
			ui.HBox(0, ui.SecondaryButton("Read again", "", wz.discover), ui.Spacer()))
	}
	wz.count = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	bar := ui.HBox(8, ui.SecondaryButton("Select all", "", func() {
		for _, c := range wz.list {
			if !c.system {
				wz.picked[c.key] = true
			}
		}
		wz.render()
	}), ui.SecondaryButton("Select none", "", func() { wz.picked = map[string]bool{}; wz.render() }), wz.count, ui.Spacer())
	bar.Align = ui.AlignCenter
	out = append(out, bar)
	head := ui.HBox(10, ffCell(ui.Text("", 12, ui.WeightSemibold, ui.ToneMuted), 24), ffCell(ui.Text("Share", 12, ui.WeightSemibold, ui.ToneMuted), 280),
		ffCell(ui.Text("Folder on the old server", 12, ui.WeightSemibold, ui.ToneMuted), 280), ffCell(ui.Text("Description", 12, ui.WeightSemibold, ui.ToneMuted), 0))
	rows := []ui.Widget{head}
	for _, c := range wz.list {
		c := c
		cb := ui.NewCheckbox("", wz.picked[c.key], func(on bool) {
			if on {
				wz.picked[c.key] = true
			} else {
				delete(wz.picked, c.key)
			}
			wz.nav()
		})
		share := c.item.Share
		if share == "" {
			share = "Folder only"
		}
		nameCol := []ui.Widget{ui.Text(share, 12.5, ui.WeightSemibold, ui.ToneText)}
		if len(c.item.AlsoShares) > 0 {
			var n []string
			for _, a := range c.item.AlsoShares {
				n = append(n, a.Name)
			}
			nameCol = append(nameCol, formHelp("Also shared as "+strings.Join(n, ", ")+". The folder is copied once and every share is created again at failover."))
		}
		if c.system {
			nameCol = append(nameCol, formHelp("System share: Windows or a role makes it; tick it only if you mean to"))
		}
		pathCol := []ui.Widget{ui.Text(c.item.Path, 12.5, ui.WeightNormal, ui.ToneText)}
		if c.item.Share == "" {
			pathCol = append(pathCol, ui.HBox(0, ui.SecondaryButton("Remove", "", func() {
				for i, x := range wz.list {
					if x == c {
						wz.list = append(wz.list[:i], wz.list[i+1:]...)
						break
					}
				}
				delete(wz.picked, c.key)
				wz.render()
			}), ui.Spacer()))
		}
		descCol := []ui.Widget{formHelp(c.item.Description)}
		for _, w := range c.warnings {
			descCol = append(descCol, mgNote(w, "warn"))
		}
		r := ui.HBox(10, ffCell(cb, 24), ffCell(ui.VBox(3, nameCol...), 280), ffCell(ui.VBox(4, pathCol...), 280), ffCell(ui.VBox(3, descCol...), 0))
		r.Align = ui.AlignStart
		rows = append(rows, r)
	}
	if len(wz.list) == 0 && !wz.discovering {
		t := "The old server shares no folders. Add a folder by its path below."
		if wz.discoverErr != "" {
			t = "No shares read."
		}
		rows = append(rows, formHelp(t))
	}
	tbl := ui.VBox(8, rows...)
	out = append(out, ffFrame(tbl))
	wz.addNote = formHelp("")
	wz.addNote.Hidden = true
	addF, add := wz.field("Add a folder by its path on the old server", "", `D:\Data\Projects`, false, func(string) {})
	addIt := func() {
		p := strings.TrimRight(strings.TrimSpace(add.Value), `\`)
		if !ffDrivePath.MatchString(p) {
			wz.foot.Why.Text, wz.foot.Why.Tone = `Type a full folder path on the old server, such as D:\Data\Projects.`, ui.ToneBad
			wz.f.relayout()
			return
		}
		k := ffKey(p)
		for _, c := range wz.list {
			if c.key == k {
				wz.picked[k] = true
				wz.render()
				return
			}
		}
		parts := strings.Split(p, `\`)
		leaf := parts[len(parts)-1]
		name, n := leaf, 2
		for wz.nameTaken(name) {
			name = fmt.Sprintf("%s-%d", leaf, n)
			n++
		}
		wz.list = append(wz.list, &ffWzRow{key: k, item: FfItem{Name: name, Path: p}})
		wz.picked[k] = true
		wz.render()
	}
	add.OnEnter = addIt
	browse := PathBrowse(wz.f.api, wz.f.Post, add, wz.addNote, PathPick{Title: "Folder on the old server", NoHost: "Type the old server first.", Remote: func() string { return strings.TrimSpace(wz.source) }})
	ab := ui.SecondaryButton("Add folder", "", addIt)
	addRow := ui.HBox(8, grow(addF), browse, ab)
	addRow.Align = ui.AlignEnd
	out = append(out, addRow, wz.addNote)
	return out
}

func (wz *ffWizard) nameTaken(n string) bool {
	for _, c := range wz.list {
		if strings.EqualFold(c.item.Name, n) {
			return true
		}
	}
	return false
}

// ffCell gives a table cell a fixed width, or an equal share when w is 0.
func ffCell(w ui.Widget, width float64) ui.Widget {
	b := ui.VBox(0, w)
	if width > 0 {
		b.FixedW = width
	} else {
		b.Grow, b.Shrink = 1, true
	}
	return b
}

// where is ffWzWhere.
func (wz *ffWizard) where() []ui.Widget {
	note := formHelp("")
	note.Hidden = true
	remote := func() string { return strings.TrimSpace(wz.target) }
	if wz.here {
		remote = nil
	}
	var fields [][2]*ui.TextField
	sync := func() {
		for i, c := range wz.pickedRows() {
			d := wz.destOf(c)
			for j, v := range []string{d.path, d.name} {
				if fl := fields[i][j]; wz.f.ctx == nil || wz.f.ctx.UI == nil || wz.f.ctx.UI.Focus() != ui.Widget(fl) {
					fl.SetValue(v)
				}
			}
		}
	}
	rootF, root := wz.field("Put the folders under (on the new server)", wz.root, `D:\Shares`, false, func(v string) { wz.root = v; sync() })
	rb := PathBrowse(wz.f.api, wz.f.Post, root, note, PathPick{Title: "Folder for the replicated folders", NoHost: "Type the new server first.", Remote: remote})
	rootRow := ui.HBox(8, grow(rootF), rb)
	rootRow.Align = ui.AlignEnd
	out := []ui.Widget{rootRow, note, formHelp("Each folder goes into its own folder there, which must be empty or one this job made. Shares are created on the new server only when you fail over.")}
	head := ui.HBox(10, ffCell(ui.Text("Folder", 12, ui.WeightSemibold, ui.ToneMuted), 260), ffCell(ui.Text("Goes to", 12, ui.WeightSemibold, ui.ToneMuted), 0), ffCell(ui.Text("Share it as", 12, ui.WeightSemibold, ui.ToneMuted), 220))
	rows := []ui.Widget{head}
	for _, c := range wz.pickedRows() {
		c := c
		d := wz.destOf(c)
		p := formInput("", 0)
		n := formInput("Not shared", 0)
		p.Height, n.Height = 32, 32
		p.SetValue(d.path)
		n.SetValue(d.name)
		edit := func(k int) func(string) {
			return func(v string) {
				cur := wz.destOf(c)
				nd := &ffWzDest{path: cur.path, name: cur.name, edited: true}
				if k == 0 {
					nd.path = v
				} else {
					nd.name = v
				}
				wz.dest[c.key] = nd
				wz.nav()
			}
		}
		p.OnChange, n.OnChange = edit(0), edit(1)
		fields = append(fields, [2]*ui.TextField{p, n})
		pb := PathBrowse(wz.f.api, wz.f.Post, p, note, PathPick{Title: "Folder for " + c.item.Name, NoHost: "Type the new server first.", Remote: remote})
		goes := ui.HBox(6, grow(p), pb)
		goes.Align = ui.AlignCenter
		r := ui.HBox(10, ffCell(ui.Text(c.item.Path, 12.5, ui.WeightNormal, ui.ToneText), 260), ffCell(goes, 0), ffCell(n, 220))
		r.Align = ui.AlignCenter
		rows = append(rows, r)
	}
	out = append(out, ffFrame(ui.VBox(8, rows...)))
	return out
}

// when is ffWzWhen.
func (wz *ffWizard) when() []ui.Widget {
	m, _ := wz.field("Copy changes every (minutes)", wz.minutes, "", false, func(v string) { wz.minutes = v })
	b, _ := wz.field("Bandwidth limit (Mbps, 0 for none)", wz.bw, "", false, func(v string) { wz.bw = v })
	out := []ui.Widget{ffRow(m, b, ui.Spacer()), wz.heading("When you fail over"),
		formHelp("The shares always move to the new server with their names and permissions. Choose what else happens; each step is previewed and Undo puts it back.")}
	tick := func(text string, on *bool) ui.Widget {
		c := ui.NewCheckbox(text, *on, func(v bool) { *on = v; wz.render() })
		c.Wrap = true
		return c
	}
	out = append(out, tick("Shut the old server down after the last copy", &wz.fo.shutdown),
		tick("Give the old server's address to the new server, so everything that uses the address keeps working", &wz.fo.takeAddress))
	if wz.fo.takeAddress {
		a, _ := wz.field("Old server's address and mask", wz.fo.address, "10.0.0.11 / 255.255.255.0", false, func(v string) { wz.fo.address = v })
		ad, _ := wz.field("Adapter on the new server (empty: the one in that subnet)", wz.fo.adapter, "Ethernet", false, func(v string) { wz.fo.adapter = v })
		out = append(out, ffRow(a, ad), formHelp("The old server must be off or have released the address first, so tick Shut the old server down as well unless you turn it off yourself."))
	}
	out = append(out, wz.heading("The old server's name"))
	dns := &ui.Choice{Title: "Point the old name's DNS record at the new server", Desc: "The A record of the old name moves to the new server's address on a Windows DNS server.", Disabled: wz.fo.takeAddress}
	if wz.fo.takeAddress {
		dns.Tooltip = "Not needed: the address moves with the name."
	}
	cards := ui.NewChoiceGrid(&ui.Choice{Title: "Leave it", Desc: "Users and mapped drives move to the new name themselves."},
		&ui.Choice{Title: "Answer to the old name", Desc: "The new server adds the old name as an alias (netdom), once the old name no longer answers."}, dns)
	names := []string{"", "alias", "dns"}
	for i, n := range names {
		if n == wz.fo.name {
			cards.Selected = i
		}
	}
	cards.OnPick = func(i int) { wz.fo.name = names[i]; wz.render() }
	out = append(out, cards)
	if wz.fo.name == "dns" {
		ds, _ := wz.field("DNS server", wz.fo.dnsServer, "DC01.example.com", false, func(v string) { wz.fo.dnsServer = v })
		dz, _ := wz.field("Zone (empty: from the old server's name)", wz.fo.zone, "example.com", false, func(v string) { wz.fo.zone = v })
		out = append(out, ffRow(ds, dz))
	}
	return out
}

// review is ffWzReview.
func (wz *ffWizard) review() []ui.Widget {
	tgt := strings.TrimSpace(wz.target)
	if wz.here {
		tgt = wz.this()
	}
	if !wz.nameEdited && wz.name == "" {
		wz.name = ffShort(wz.source) + " to " + ffShort(tgt) + " folders"
	}
	n, _ := wz.field("Job name", wz.name, "", false, func(v string) { wz.name, wz.nameEdited, wz.err = v, true, "" })
	var lines []string
	where := tgt
	if wz.here {
		where += " (this computer)"
	}
	picked := wz.pickedRows()
	lines = append(lines, plural(len(picked), "folder")+" from "+strings.TrimSpace(wz.source)+" to "+where+".")
	for _, c := range picked {
		d := wz.destOf(c)
		l := c.item.Path + " → " + d.path
		if d.name != "" {
			names := []string{d.name}
			for _, a := range c.item.AlsoShares {
				if a.DestName != "" {
					names = append(names, a.DestName)
				} else {
					names = append(names, a.Name)
				}
			}
			l += ", shared as " + strings.Join(names, ", ") + " at failover"
		}
		lines = append(lines, l)
	}
	mins := strings.TrimSpace(wz.minutes)
	c := "Changed files are copied every " + mins + " minute"
	if mins != "1" {
		c += "s"
	}
	if bw, _ := strconv.Atoi(strings.TrimSpace(wz.bw)); bw > 0 {
		c += fmt.Sprintf(", at most %d Mbps", bw)
	}
	lines = append(lines, c+".")
	var fo []string
	if wz.fo.shutdown {
		fo = append(fo, "shut the old server down")
	}
	if wz.fo.takeAddress {
		fo = append(fo, "give its address "+wz.fo.address+" to the new server")
	}
	if wz.fo.name == "alias" {
		fo = append(fo, "add the old name to the new server")
	}
	if wz.fo.name == "dns" {
		fo = append(fo, "move the old name's DNS record on "+wz.fo.dnsServer)
	}
	t := "Fail over shares the folders on the new server"
	if len(fo) > 0 {
		t += ", then " + strings.Join(fo, ", ")
	}
	lines = append(lines, t+".")
	var list []ui.Widget
	for _, l := range lines {
		r := ui.HBox(8, ui.Text("•", 12.5, ui.WeightNormal, ui.ToneMuted), grow(ffWrap(l)))
		r.Align = ui.AlignStart
		list = append(list, r)
	}
	out := []ui.Widget{ffRow(n, ui.Spacer()), ui.VBox(6, list...)}
	if wz.err != "" {
		out = append(out, wz.f.errLine2(wz.err))
	}
	return out
}

func ffWrap(s string) *ui.Label {
	l := ui.Text(s, 12.5, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	return l
}

// job is ffWzJob: the old items keep every field the wizard doesn't show.
func (wz *ffWizard) job() map[string]any {
	old := map[string]FfItem{}
	customer := ""
	if j, ok := wz.f.job(wz.id); ok && wz.id != "" {
		for _, i := range j.Items {
			old[ffKey(i.Path)] = i
		}
		customer = j.Customer
	}
	var items []map[string]any
	for _, c := range wz.pickedRows() {
		d := wz.destOf(c)
		it := map[string]any{}
		if o, ok := old[c.key]; ok {
			ffMergeItem(it, o)
		}
		ffMergeItem(it, c.item)
		it["destPath"], it["destName"] = strings.TrimSpace(d.path), strings.TrimSpace(d.name)
		items = append(items, it)
	}
	fo := map[string]any{"shutdown": wz.fo.shutdown, "takeAddress": wz.fo.takeAddress, "name": wz.fo.name}
	if wz.fo.takeAddress {
		if p := IPMaskParse(wz.fo.address); p != nil {
			fo["address"] = p.CIDR
		} else {
			fo["address"] = strings.TrimSpace(wz.fo.address)
		}
		fo["adapter"] = strings.TrimSpace(wz.fo.adapter)
	}
	if wz.fo.name == "dns" {
		fo["dnsServer"], fo["dnsZone"] = strings.TrimSpace(wz.fo.dnsServer), strings.TrimSpace(wz.fo.zone)
	}
	target, targetUser := strings.TrimSpace(wz.target), strings.TrimSpace(wz.targetUser)
	if wz.here {
		target, targetUser = "", ""
	}
	mins, _ := strconv.ParseFloat(strings.TrimSpace(wz.minutes), 64)
	if mins == 0 {
		mins = 15
	}
	bw, _ := strconv.ParseFloat(strings.TrimSpace(wz.bw), 64)
	if items == nil {
		items = []map[string]any{}
	}
	return map[string]any{"id": wz.id, "name": strings.TrimSpace(wz.name), "source": strings.TrimSpace(wz.source), "sourceUser": strings.TrimSpace(wz.sourceUser),
		"target": target, "targetUser": targetUser, "items": items, "minutes": mins, "bandwidthMbps": bw, "failover": fo, "customer": customer}
}

var ffItemKeys = []string{"name", "share", "path", "destPath", "destName", "description", "folderEnumerationMode", "cachingMode", "encryptData", "concurrentUserLimit", "access", "alsoShares"}

// ffMergeItem copies every field of i (its raw JSON included) into m.
func ffMergeItem(m map[string]any, i FfItem) {
	for k, x := range i.Extra {
		m[k] = x
	}
	// The fields the window knows come from the item as it stands now, so a
	// share the old server dropped is not saved back from the first read.
	for _, k := range ffItemKeys {
		delete(m, k)
	}
	b, err := json.Marshal(i)
	if err != nil {
		return
	}
	var v map[string]any
	if json.Unmarshal(b, &v) == nil {
		for k, x := range v {
			m[k] = x
		}
	}
}

// onNext is ffWzNext.
func (wz *ffWizard) onNext() {
	if wz.step < 4 {
		if wz.why() != "" {
			return
		}
		wz.step++
		wz.render()
		return
	}
	if strings.TrimSpace(wz.name) == "" || wz.saving {
		return
	}
	wz.saving, wz.err = true, ""
	wz.nav()
	tp := wz.targetPass
	if wz.here {
		tp = ""
	}
	body := map[string]any{"action": "save", "job": wz.job(), "sourcePassword": wz.sourcePass, "targetPassword": tp}
	f := wz.f
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out struct {
			ID string `json:"id"`
		}
		err := f.api.Post(ctx, "/api/filejobs", body, &out)
		f.onUI(func() {
			wz.saving = false
			if err != nil {
				wz.err = err.Error()
				wz.render()
				return
			}
			wz.sourcePass, wz.targetPass = "", ""
			wasNew := wz.id == ""
			f.pick, wz.saved = out.ID, true
			if f.Places != nil {
				f.Places.SetPick("ff", out.ID)
			}
			wz.dlg.Close()
			if wasNew {
				f.postAct(map[string]any{"action": "sync", "id": out.ID}, nil)
			} else {
				go f.load()
			}
		})
	}()
}

// ffFrame is the page's .vm-table-wrap: a bordered box around a table.
func ffFrame(w ui.Widget) ui.Widget {
	n := &NoteBox{Fill: ui.Hex("#ffffff"), Line: ui.Hex("#d5dde8"), Pad: ui.Uniform(10)}
	n.Children = []ui.Widget{w}
	return n
}
