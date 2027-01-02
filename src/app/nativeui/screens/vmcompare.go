package screens

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// VmCompare is Compare before and after (#vmViewCompare, Reports >
// Compare before & after): two inventory packages, optional folder
// permissions below share roots, and the comparison's result from
// GET /api/vmware/compare.
type VmCompare struct {
	runs appRuns
	ui.Node
	api      API
	Post     func(func())
	Relayout func()

	ctx  *ui.Ctx
	stop chan struct{}

	v         jv
	last      string
	serial    float64
	loaded    bool
	loading   bool
	result    jv
	datasets  []jv
	before    string
	after     string
	selected  []string
	sharesTok int
	busy      bool

	beforeText, afterText *ui.Label
	beforeB, afterB, useB *ui.Button
	aclUse                *ui.Checkbox
	aclCount              *ui.Chip
	aclBox                *ui.Box
	aclPath               *ui.TextField
	aclAdd                *ui.Button
	aclList               *ui.LinkButton
	aclShares             *ui.Box
	aclPaths              *ui.Box
	aclHint               *ui.Label
	runB                  *ui.Button
	openB                 []*ui.Button
	status                *ui.Label
	resultBox             *ui.Box
	body                  *ui.Box
	head                  *vmToolHead
	log                   *vmToolLog

	// OpenLog opens the whole log; OpenTool shows the tool that holds a
	// step up.
	OpenLog  func(name string)
	OpenTool func(tool string)
}

// NewVmCompare builds the view.
func NewVmCompare(api API) *VmCompare {
	c := &VmCompare{api: api}
	c.build()
	return c
}

func (c *VmCompare) onUI(fn func()) {
	if c.Post != nil {
		c.Post(fn)
	} else {
		fn()
	}
}

func (c *VmCompare) relayout() {
	if c.Relayout != nil {
		c.Relayout()
	} else if c.ctx != nil && c.ctx.UI != nil {
		c.ctx.UI.Layout()
		c.ctx.Invalidate()
	}
}

func vcCard(title string, kids ...ui.Widget) *ui.Box {
	return mgCard(title, kids...).(*ui.Box)
}

func (c *VmCompare) build() {
	c.beforeText = vpHelp("Not chosen yet.")
	c.afterText = vpHelp("Not chosen yet.")
	c.beforeB = ui.SecondaryButton("Choose package…", "", func() { c.choose("before") })
	c.afterB = ui.SecondaryButton("Choose package…", "", func() { c.choose("after") })
	c.useB = ui.SecondaryButton("Use the last collection", "", func() {
		if c.last == "" {
			return
		}
		c.after = c.last
		c.afterText.Text = "The last collection - " + c.last
		c.sync()
		c.relayout()
	})
	c.useB.Hidden = true
	two := newEqualCols(2, 7)
	two.Top = true
	two.Children = []ui.Widget{
		vcCard("Before the move", c.beforeText, ui.HBox(8, c.beforeB, ui.Spacer())),
		vcCard("After the move", c.afterText, ui.HBox(8, c.afterB, c.useB, ui.Spacer())),
	}

	c.aclUse = ui.NewCheckbox("Compare permissions below share roots", false, func(bool) { c.sync(); c.relayout() })
	c.aclUse.Weight = ui.WeightSemibold
	c.aclCount = ui.NewChip("Optional", ui.ChipNeutral)
	aclHead := ui.HBox(10, c.aclUse, ui.Spacer(), c.aclCount)
	aclHead.Align = ui.AlignCenter
	c.aclPath = ui.NewTextField("Share\\Subfolder", func(string) { c.sync() })
	c.aclPath.Height, c.aclPath.Label = 28, "Share and subfolder"
	c.aclPath.OnEnter = c.add
	c.aclAdd = ui.SecondaryButton("Add path", "", c.add)
	c.aclList = ui.NewLinkButton("List exported shares", c.listShares)
	edit := ui.HBox(8, vmText("Share and subfolder", 12, ui.WeightSemibold, ui.ToneText), grow(c.aclPath), c.aclAdd, c.aclList)
	edit.Align = ui.AlignCenter
	c.aclShares = ui.HBox(6)
	c.aclShares.Wrap = true
	c.aclPaths = ui.VBox(4)
	c.aclHint = vpHelp("")
	what := ui.NewLinkButton("What can be checked?…", func() {
		if c.ctx == nil {
			return
		}
		dr := ui.NewDrawer("What can be checked?", ui.VBox(10,
			vpHelp("The comparison shows rule changes, inheritance and ownership when recorded. Account checks use the saved local users and groups. A missing export or unreadable entry remains unverified."),
			vpHelp("Select up to 8 paths. Each inventory allows up to 16 MiB per share export, 32 MiB total, 75,000 scanned entries, 4,000 selected entries and 32,768 selected rules.")))
		dr.Kind = ui.DrawerFold
		dr.Open(c.ctx)
	})
	c.aclBox = ui.VBox(8, vpHelp("Choose a path within a share. This checks the folder and its contents using saved permissions in both inventories. No server or file permissions are changed."), edit, c.aclShares, c.aclPaths, c.aclHint, what)
	c.aclBox.Hidden = true

	c.runB = ui.PrimaryButton("Compare", c.run)
	row := ui.HBox(8, c.runB)
	for _, o := range [][2]string{{"Open comparison report", "comparereport"}, {"Open in Word", "comparereportdocx"}, {"Open PDF", "comparereportpdf"}, {"Open folder", "comparefolder"}} {
		kind := o[1]
		b := ui.SecondaryButton(o[0], "", func() { c.openKind(kind) })
		b.Hidden = true
		c.openB = append(c.openB, b)
		row.Children = append(row.Children, b)
	}
	row.Align, row.Wrap = ui.AlignCenter, true
	c.status = vpHelp("")
	c.status.Hidden = true
	c.resultBox = ui.VBox(8)
	c.resultBox.Hidden = true

	// #cmpAcl: a bordered row, tinted while its box is ticked.
	acl := ui.VBox(8, aclHead, c.aclBox)
	acl.StyleFn = func(x *ui.Ctx) ui.Style {
		bg := "#ffffff"
		if c.aclUse.Checked {
			bg = "#f7faff"
		}
		return ui.Style{Background: x.Theme.Themed(ui.Hex(bg), ui.TwinFill), Border: x.Theme.LineToken, BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 12, Right: 15, Bottom: 12, Left: 15}}
	}
	c.head = newVMToolHead(c.api, "compare", c.onUI, c.relayout)
	c.head.OpenTool = func(tool string) {
		if c.OpenTool != nil {
			c.OpenTool(tool)
		}
	}
	// The page shows no Moving to here.
	c.head.Target.Hidden = true
	c.log = newVMToolLog(c.api, c.onUI, c.relayout, func() *ui.Ctx { return c.ctx })
	c.log.OpenWhole = func() {
		if c.OpenLog != nil {
			c.OpenLog("")
		}
	}
	c.body = ui.VBox(8, c.head.Message, c.head.Busy,
		vpHelp("Collect an inventory of the server with Discovery, Servers, before the move, and again once it runs on the new platform. Then compare the two packages. Changes you would expect from a move, such as VMware Tools going away, are counted separately from the ones to check."),
		two, acl, row, c.status, c.resultBox, c.log.Link)
	sc := ui.NewScroll(c.body)
	sc.Grow = 1
	card := ui.NewToolCard("Compare before and after", c.openAbout, sc)
	card.SetFoot(c.log.Bar)
	card.Grow = 1
	c.Children = []ui.Widget{card}
	c.sync()
}

func (c *VmCompare) openAbout() {
	if c.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Compare before and after", aboutBox("compare",
		vpHelp("Compare the inventory collected before the move with the one collected after it."),
		vpHelp("Runs on any computer with both inventory packages.")))
	dr.Kind = ui.DrawerFold
	dr.Open(c.ctx)
}

// Start reads the state and the comparison while the view shows.
func (c *VmCompare) Start() {
	if c.stop != nil {
		return
	}
	c.stop = make(chan struct{})
	stop := c.stop
	c.loadState()
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
				c.onUI(func() {
					if c.stop == stop {
						c.loadState()
					}
				})
			}
		}
	}()
}

// Stop ends the reads.
func (c *VmCompare) Stop() {
	if c.stop != nil {
		close(c.stop)
		c.stop = nil
	}
}

type vcStateOut struct {
	Vmware  json.RawMessage `json:"vmware"`
	Restore struct {
		Packages struct {
			LastCollection string `json:"lastCollection"`
		} `json:"packages"`
	} `json:"restore"`
}

func (c *VmCompare) loadState() {
	api := c.api
	go func() {
		var raw json.RawMessage
		var out vcStateOut
		err := discGet(api, "/api/state", &raw)
		if err == nil {
			err = readJSON(raw, &out)
		}
		c.onUI(func() {
			if err != nil {
				c.say(err.Error(), true)
				c.relayout()
				return
			}
			c.v, c.runs = jvParse(out.Vmware), readRuns(raw)
			c.last = out.Restore.Packages.LastCollection
			c.head.sync(raw, c.busy)
			c.log.syncState(c.v)
			if (!c.loaded || c.v.n("compareSerial") != c.serial) && !c.loading {
				c.loadCompare()
			}
			switch {
			case c.v.b("running") && c.v.s("action") == "compare":
				c.say("Comparing the two packages.", false)
			case c.v.s("compareError") != "":
				c.say(c.v.s("compareError"), true)
			}
			c.sync()
			c.relayout()
		})
	}()
}

func (c *VmCompare) loadCompare() {
	c.loading = true
	api := c.api
	go func() {
		var raw json.RawMessage
		err := discGet(api, "/api/vmware/compare", &raw)
		c.onUI(func() {
			c.loading = false
			if err != nil {
				c.say(err.Error(), true)
				c.relayout()
				return
			}
			d := jvParse(raw)
			c.loaded, c.serial = true, d.n("serial")
			c.result, c.datasets = d.o("result"), d.a("datasets")
			c.render()
			c.sync()
			c.relayout()
		})
	}()
}

func (c *VmCompare) say(text string, bad bool) {
	c.status.Text, c.status.Hidden = text, text == ""
	c.status.Tone = ui.ToneMuted
	if bad {
		c.status.Tone = ui.ToneBad
	}
}

func (c *VmCompare) locked() bool { return c.busy || c.v.b("running") || c.runs.any() }

// aclValue is caValue.
func (c *VmCompare) aclValue() string {
	return strings.ReplaceAll(strings.TrimSpace(c.aclPath.Value), "/", "\\")
}

var vcReserved = map[string]bool{"con": true, "prn": true, "aux": true, "nul": true}

// AclProblem is caProblem: why a typed path can't be added, or "".
func AclProblem(value string, selected []string) string {
	if value == "" {
		return ""
	}
	parts := strings.Split(value, "\\")
	bad := len(parts) < 2
	for _, s := range parts {
		low := strings.ToLower(s)
		base := low
		if i := strings.Index(base, "."); i >= 0 {
			base = base[:i]
		}
		reserved := vcReserved[base] || (len(base) == 4 && (strings.HasPrefix(base, "com") || strings.HasPrefix(base, "lpt")) && base[3] >= '1' && base[3] <= '9')
		if s == "" || s == "." || s == ".." || s != strings.TrimSpace(s) || strings.ContainsAny(s, ":*?\"<>|") || strings.HasSuffix(s, ".") || reserved {
			bad = true
		}
		for _, r := range s {
			if r < 0x20 {
				bad = true
			}
		}
	}
	if bad {
		return "Use a share and a relative folder, such as Finance\\Invoices."
	}
	k := strings.ToLower(value)
	for _, old := range selected {
		o := strings.ToLower(old)
		if k == o || strings.HasPrefix(k, o+"\\") || strings.HasPrefix(o, k+"\\") {
			return "This path overlaps a selection. Each folder already includes its children."
		}
	}
	return ""
}

// sync is syncVmButtons' and caSync's part for this view.
func (c *VmCompare) sync() {
	locked := c.locked()
	c.beforeB.Disabled, c.afterB.Disabled, c.useB.Disabled = locked, locked, locked
	c.useB.Hidden = c.last == ""
	on := c.aclUse.Checked
	c.aclBox.Hidden = !on
	c.aclUse.Disabled = locked
	value := c.aclValue()
	why := AclProblem(value, c.selected)
	full, empty := len(c.selected) >= 8, len(c.selected) == 0
	c.aclCount.Text = "Optional"
	if on {
		c.aclCount.Text = strconv.Itoa(len(c.selected)) + " of 8 paths"
	}
	c.aclPath.Disabled = locked || full
	c.aclPath.Invalid = why != ""
	c.aclAdd.Disabled = locked || full || why != "" || value == ""
	c.aclList.Disabled = locked || c.before == "" || c.after == "" || full
	msg := why
	switch {
	case msg != "":
	case value != "":
		msg = "Press Enter or Add path to include it."
	case empty:
		msg = "Enter a path or choose both packages to list the exported shares."
	case full:
		msg = "All eight paths are selected."
	default:
		msg = "The selected folders will be included in the comparison."
	}
	c.aclHint.Text = msg
	aclBlocks := on && (empty || value != "")
	c.runB.Disabled = aclBlocks || locked || c.before == "" || c.after == ""
	has := c.result != nil && c.result.s("reportPath") != ""
	for i, b := range c.openB {
		b.Hidden = !has
		if i == 3 {
			b.Hidden = c.result == nil
		}
	}
}

func (c *VmCompare) renderPaths() {
	c.aclPaths.Children = nil
	for i, s := range c.selected {
		i, s := i, s
		rm := ui.NewIconButton("close", "Remove "+s, func() {
			c.selected = append(c.selected[:i], c.selected[i+1:]...)
			c.renderPaths()
			c.sync()
			c.relayout()
		})
		r := ui.HBox(6, vmText(s, 12.5, ui.WeightNormal, ui.ToneText), rm)
		r.Align = ui.AlignCenter
		c.aclPaths.Children = append(c.aclPaths.Children, r)
	}
}

// add is caAdd.
func (c *VmCompare) add() {
	v := c.aclValue()
	if v == "" || len(c.selected) >= 8 || AclProblem(v, c.selected) != "" || c.aclAdd.Disabled {
		return
	}
	c.selected = append(c.selected, v)
	c.aclPath.SetValue("")
	c.renderPaths()
	c.sync()
	c.relayout()
}

// listShares is caList.
func (c *VmCompare) listShares() {
	if c.locked() || c.before == "" || c.after == "" || len(c.selected) >= 8 {
		return
	}
	c.sharesTok++
	tok := c.sharesTok
	c.aclShares.Children = []ui.Widget{vpHelp("Reading the saved share lists…")}
	c.relayout()
	api, body := c.api, map[string]any{"action": "permission-shares", "before": c.before, "after": c.after}
	go func() {
		var raw json.RawMessage
		err := discPost(api, "/api/vmware/compare", body, &raw)
		c.onUI(func() {
			if tok != c.sharesTok {
				return
			}
			c.aclShares.Children = nil
			if err != nil {
				c.aclShares.Children = []ui.Widget{vpHelp("The stored share list could not be read. You can still enter a path.")}
				c.relayout()
				return
			}
			shares := jvParse(raw).a("shares")
			for i, s := range shares {
				if i >= 32 {
					break
				}
				s := s
				text := s.s("name")
				switch {
				case s.b("before") && s.b("after"):
				case !s.b("before") && !s.b("after"):
					text += " · Incomplete"
				case s.b("before"):
					text += " · Before only"
				default:
					text += " · After only"
				}
				b := ui.SecondaryButton(text, "", func() {
					parts := strings.Split(c.aclValue(), "\\")
					rest := parts[0]
					if len(parts) > 1 {
						rest = strings.Join(parts[1:], "\\")
					}
					c.aclPath.SetValue(s.s("name") + "\\" + rest)
					c.sync()
					if c.ctx != nil {
						c.ctx.Focus(c.aclPath)
					}
					c.relayout()
				})
				b.Small = true
				c.aclShares.Children = append(c.aclShares.Children, b)
			}
			if len(shares) > 32 {
				c.aclShares.Children = append(c.aclShares.Children, vpHelp("Showing 32 of "+strconv.Itoa(len(shares))+" shares. Type any other share by name."))
			}
			if len(shares) == 0 {
				c.aclShares.Children = []ui.Widget{vpHelp("No recursive exports were listed.")}
			}
			c.relayout()
		})
	}()
}

// choose is chooseVmComparePackage: the server's own file picker.
func (c *VmCompare) choose(side string) {
	api := c.api
	go func() {
		var raw json.RawMessage
		err := discPost(api, "/api/vmware/compare/browse", map[string]any{"side": side}, &raw)
		c.onUI(func() {
			if err != nil {
				c.say(err.Error(), true)
				c.relayout()
				return
			}
			d := jvParse(raw)
			if !d.b("selected") {
				return
			}
			text := d.s("computer")
			if d.s("collectedAt") != "" {
				text += ", collected " + d.s("collectedAt")
			}
			text += " - " + d.s("path")
			if side == "before" {
				c.before, c.beforeText.Text = d.s("path"), text
			} else {
				c.after, c.afterText.Text = d.s("path"), text
			}
			c.sync()
			c.relayout()
		})
	}()
}

// run is #vmCompareRun.
func (c *VmCompare) run() {
	body := map[string]any{"before": c.before, "after": c.after}
	if c.aclUse.Checked {
		if len(c.selected) == 0 || c.aclValue() != "" {
			return
		}
		body["subfolders"] = append([]string{}, c.selected...)
	}
	c.busy = true
	c.sync()
	api := c.api
	go func() {
		var raw json.RawMessage
		err := discPost(api, "/api/vmware/compare", body, &raw)
		c.onUI(func() {
			c.busy = false
			if err != nil {
				c.say(err.Error(), true)
			} else {
				c.say("Comparing the two packages.", false)
				c.loadState()
			}
			c.sync()
			c.relayout()
		})
	}()
}

func (c *VmCompare) openKind(kind string) {
	api := c.api
	go func() {
		var raw json.RawMessage
		if err := discPost(api, "/api/open", map[string]any{"kind": kind}, &raw); err != nil {
			c.onUI(func() { c.say(err.Error(), true); c.relayout() })
		}
	}()
}

// VcChangeText is vmChangeText.
func VcChangeText(ch jv) string {
	verb := map[string]string{"added": "New", "removed": "Gone", "changed": "Changed", "incompatible": "Not compatible", "unverified": "Not verified"}[ch.s("kind")]
	if verb == "" {
		verb = ch.s("kind")
	}
	var fields []string
	if ch.s("incompatible") != "" {
		fields = append(fields, ch.s("incompatible"))
	}
	if ch.s("unverified") != "" {
		fields = append([]string{ch.s("unverified")}, fields...)
	}
	for _, f := range ch.a("fields") {
		b, a := f.s("before"), f.s("after")
		if b == "" {
			b = "(empty)"
		}
		if a == "" {
			a = "(empty)"
		}
		fields = append(fields, f.s("name")+": "+b+" → "+a)
	}
	t := verb + ": " + ch.s("item")
	if len(fields) > 0 {
		t += " (" + strings.Join(fields, "; ") + ")"
	}
	return t
}

// render is renderVmCompare.
func (c *VmCompare) render() {
	r := c.result
	c.resultBox.Hidden = r == nil
	c.resultBox.Children = nil
	if r == nil {
		return
	}
	pkg := func(p jv) string {
		if p == nil {
			return "?"
		}
		t := p.s("computer")
		if t == "" {
			t = "?"
		}
		if p.s("collectedAt") != "" {
			t += ", " + p.s("collectedAt")
		}
		return t
	}
	facts := newDxGrid(180, 12, 8)
	for _, f := range [][2]string{{"Before", pkg(r.o("before"))}, {"After", pkg(r.o("after"))}, {"To check", vmPlural(r.i("attentionCount"), "change")}, {"Expected after a move", vmPlural(r.i("expectedCount"), "change")}} {
		v := vmText(f[1], 12.5, ui.WeightSemibold, ui.ToneText)
		v.Wrap = true
		facts.Children = append(facts.Children, ui.VBox(2, vmText(f[0], 11.5, ui.WeightNormal, ui.ToneMuted), v))
	}
	title := "Check these"
	if r.i("attentionCount") > 100 {
		title = "Check these (first 100 of " + formatCount(r.i("attentionCount")) + ", all are in the report)"
	}
	list := ui.VBox(4)
	for i, ch := range r.a("attention") {
		if i >= 100 {
			break
		}
		tone := "warn"
		if ch.b("important") {
			tone = "bad"
		}
		list.Children = append(list.Children, vcFinding(ch.s("label")+". "+VcChangeText(ch), tone))
	}
	for _, n := range r.sa("notCompared") {
		list.Children = append(list.Children, vcFinding("Not compared, so unknown: "+n+".", "warn"))
	}
	if len(list.Children) == 0 {
		list.Children = append(list.Children, vcFinding("Nothing needs checking. Every difference is one you would expect from a move.", "good"))
	}
	var rows [][]any
	for _, d := range c.datasets {
		name := ui.VBox(2, vmText(d.s("label"), 12, ui.WeightBold, ui.ToneText))
		if !d.b("available") {
			note := d.s("note")
			if note == "" {
				note = "Not in both packages."
			}
			name.Children = append(name.Children, vmText(note, 11, ui.WeightNormal, ui.ToneMuted))
		}
		row := []any{name}
		for _, k := range []string{"beforeCount", "afterCount", "added", "removed", "changed", "expected"} {
			v := ""
			if d.b("available") {
				v = formatCount(d.i(k))
			}
			row = append(row, v)
		}
		rows = append(rows, row)
	}
	t := vmTable([]string{"Area", "Before", "After", "Added", "Removed", "Changed", "Expected"}, rows)
	t.Cols.Key = "vmCompareBody"
	t.tall()
	t.OnRow = func(i int) {
		if i >= 0 && i < len(c.datasets) {
			c.openDataset(c.datasets[i])
		}
	}
	c.resultBox.Children = []ui.Widget{facts, vmText(title, 13, ui.WeightBold, ui.ToneText), list, t}
}

// openDataset is a dataset row's changes, opened as a drawer (rule 330)
// where the page expands the row in place.
func (c *VmCompare) openDataset(d jv) {
	if c.ctx == nil {
		return
	}
	b := ui.VBox(6)
	for _, ch := range d.a("changes") {
		t := VcChangeText(ch)
		tone := "warn"
		if ch.b("expected") {
			t += " (expected)"
			tone = ""
		}
		b.Children = append(b.Children, vcFinding(t, tone))
	}
	if len(b.Children) == 0 {
		t := "No differences."
		if !d.b("available") {
			note := d.s("note")
			if note == "" {
				note = "The saved information is missing."
			}
			t = "Not compared. " + note
		}
		b.Children = append(b.Children, vpHelp(t))
	}
	if d.i("more") > 0 {
		b.Children = append(b.Children, vpHelp("And "+formatCount(d.i("more"))+" more in the report."))
	}
	dr := ui.NewDrawer(d.s("label"), b)
	dr.Kind = ui.DrawerFold
	dr.Open(c.ctx)
}

func (c *VmCompare) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (c *VmCompare) Layout(x *ui.Ctx, rc ui.Rect) {
	c.ctx = x
	c.Bounds = rc
	for _, k := range c.Children {
		k.Layout(x, rc)
	}
}

func (c *VmCompare) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &c.Node) }
func (c *VmCompare) Event(*ui.Ctx, *ui.Event) bool { return false }

// vcFinding is a .vm-findings item: blocker red, warning amber, good green.
func vcFinding(t, tone string) ui.Widget {
	col := ui.Hex("#334156")
	switch tone {
	case "bad":
		col = ui.Hex("#a33b3b")
	case "warn":
		col = ui.Hex("#8a5612")
	case "good":
		col = ui.Hex("#1d6b43")
	}
	l := vmText("•  "+t, 12, ui.WeightNormal, ui.ToneText)
	l.Wrap, l.Shrink = true, true
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(col, ui.TwinText) }
	return l
}
