package screens

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// jobsDock is #asBar's row: "No servers selected." and, once an action ran
// on servers from here, its progress with Details and Stop (#asBulkLine).
type jobsDock struct {
	count      *ui.Label
	drop       *ui.LinkButton
	why        *ui.Label
	line       *ui.Box
	bar        *bulkBar
	text       *ui.Label
	stop       *ui.Button
	stopping   *ui.Label
	shown      bool
	tell       string
	results    *ui.Dialog
	resultsBar *bulkBar
	resultsBox *ui.Box
	open       bool
}

// bulkBar is .as-bar: a 10 px bar in the action's tone.
type bulkBar struct {
	ui.Node
	Pct  int
	Tone string
	// Busy is a step that reports no percentage: the whole bar, paler.
	Busy bool
}

func (b *bulkBar) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	w := b.FixedW
	if w == 0 {
		w = avail.W
	}
	return ui.Size{W: w, H: 10}
}
func (b *bulkBar) Layout(_ *ui.Ctx, r ui.Rect)   { b.Bounds = r }
func (b *bulkBar) Event(*ui.Ctx, *ui.Event) bool { return false }
func (b *bulkBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	c.FillRoundRect(r, 5, x.Theme.Themed(barTrack, ui.TwinFill))
	col := ui.Hex("#2563eb")
	switch b.Tone {
	case "good":
		col = ui.Hex("#1d8a52")
	case "danger":
		col = ui.Hex("#c2413a")
	case "verify":
		col = ui.Hex("#0f7f74")
	}
	if b.Busy {
		c.FillRoundRect(r, 5, col.WithAlpha(0.55))
		return
	}
	if b.Pct > 0 {
		c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: r.W * math.Min(100, float64(b.Pct)) / 100, H: r.H}, 5, col)
	}
}

func (j *Jobs) newDock() ui.Widget {
	d := &j.dock
	d.count = inked(ui.Text("No servers selected.", 10.5, ui.WeightBold, ui.ToneText), "#1f2d3d")
	d.count.Shrink = true
	d.bar = &bulkBar{}
	d.bar.FixedW = 120
	d.text = ui.Text("", 11.5, ui.WeightNormal, ui.ToneText)
	details := ui.SecondaryButton("Details…", "", j.openBulkResults)
	d.stop = ui.SecondaryButton("Stop after this server", "", j.stopBulk)
	d.stopping = formHelp("")
	d.stopping.Hidden = true
	d.line = ui.HBox(8, d.bar, d.text, details, d.stop, d.stopping)
	d.line.Align = ui.AlignCenter
	d.line.Hidden = true
	d.drop = ui.NewLinkButton("Unselect the hidden ones", func() {
		for _, r := range j.hiddenTicked(j.ticked()) {
			delete(j.list.Checked, r.Key)
		}
		j.showPane()
		j.relayout()
	})
	d.drop.Hidden = true
	d.why = paneInk("", 12, ui.WeightNormal, "#52647c")
	d.why.Wrap = false
	d.why.Shrink, d.why.Grow = true, 1
	row := ui.HBox(8, d.count, d.drop, d.why, d.line)
	row.Align = ui.AlignCenter
	row.Style.Padding = ui.Insets{Top: 8}
	return row
}

// bulkState is renderAsResults' words, percent and tone.
func bulkState(b *JobsBulk) (text string, pct int, tone string) {
	name := actionName(b.Action)
	if name == "" {
		name = b.Action
	}
	done, bad := len(b.Results), 0
	for _, r := range b.Results {
		if !r.OK {
			bad++
		}
	}
	if b.Total > 0 {
		pct = int(math.Round(float64(done) * 100 / float64(b.Total)))
	}
	if b.Running {
		return name + ": " + strconv.Itoa(done) + " of " + strconv.Itoa(b.Total) + " done", pct, "active"
	}
	// asBulkEnd: a cutover, a round or a test has only started, or a cutover
	// only got its time, when the action ends, so its bar never says done.
	end, timed := " done", done > bad
	for _, r := range b.Results {
		timed = timed && (!r.OK || r.Scheduled)
	}
	switch {
	case timed:
		name, end = "Cutover time", " set"
	case b.Action == "cutover" || b.Action == "resumecutover" || b.Action == "sync" || b.Action == "test":
		end = " started"
	}
	text, tone = name+": "+strconv.Itoa(b.Total-bad)+" of "+strconv.Itoa(b.Total)+end, "good"
	if bad > 0 {
		text, tone = text+", "+strconv.Itoa(bad)+" not", "danger"
	}
	return text, pct, tone
}

func (j *Jobs) bulk() *JobsBulk {
	if j.state == nil || j.state.Bulk == nil || j.state.Bulk.Action == "" {
		return nil
	}
	return j.state.Bulk
}

// syncDock is renderAsResults and the count of ticked servers.
func (j *Jobs) syncDock() {
	d := &j.dock
	if d.count == nil {
		return
	}
	sel := j.ticked()
	d.count.Text, d.drop.Hidden = "No servers selected.", true
	d.why.Text = j.bulkWhy(sel)
	d.why.Tooltip = d.why.Text
	if len(sel) > 0 {
		d.count.Text = plural(len(sel), "server") + " selected"
		if hid := j.hiddenTicked(sel); len(hid) > 0 {
			var names []string
			for _, r := range hid {
				names = append(names, r.Name)
			}
			d.drop.Hidden = false
			d.count.Text += " (" + formatCount(len(hid)) + " hidden by the filter: " + strings.Join(names, ", ") + ")"
		}
	}
	if j.push != nil {
		j.syncPush()
		return
	}
	b := j.bulk()
	if b == nil {
		d.line.Hidden = true
		return
	}
	d.line.Hidden = !(b.Running || d.shown)
	d.text.Text, d.bar.Pct, d.bar.Tone = bulkState(b)
	d.stop.Hidden = !b.Running
	if !b.Running {
		d.stopping.Hidden = true
	}
	if d.open {
		d.results.Title = d.text.Text
		d.resultsBar.Pct, d.resultsBar.Tone = d.bar.Pct, d.bar.Tone
		d.resultsBox.Children = bulkRows(b)
	}
}

// syncPush shows an install of agents in the bar's place.
func (j *Jobs) syncPush() {
	d, p := &j.dock, j.push
	d.line.Hidden, d.stop.Hidden, d.stopping.Hidden = false, true, true
	d.text.Text, d.bar.Pct, d.bar.Tone, d.bar.Busy = "Setting up agents", 0, "active", !p.done
	if p.done {
		text, bad := pushText(p.results)
		d.text.Text, d.bar.Pct, d.bar.Tone = text, 100, "good"
		if bad {
			d.bar.Tone = "danger"
		}
	}
	if d.open {
		d.results.Title = "Setting up agents"
		*d.resultsBar = bulkBar{Node: d.resultsBar.Node, Pct: d.bar.Pct, Tone: d.bar.Tone, Busy: d.bar.Busy}
		d.resultsBox.Children = j.pushRows(p)
	}
}

// bulkRows lists the refused servers first (rule 391).
func bulkRows(b *JobsBulk) []ui.Widget {
	var bad, good []ui.Widget
	for _, r := range b.Results {
		tone := ui.ToneBad
		if r.OK {
			tone = ui.ToneGood
		}
		n, t := ui.Text("• "+r.Name+":", 12, ui.WeightBold, tone), ui.Text(r.Text, 12, ui.WeightNormal, tone)
		t.Wrap = true
		row := ui.HBox(4, n, grow(t))
		if r.OK {
			good = append(good, row)
		} else {
			bad = append(bad, row)
		}
	}
	return append(bad, good...)
}

// openBulkResults is #asResults.
func (j *Jobs) openBulkResults() {
	b, d := j.bulk(), &j.dock
	if b == nil && j.push == nil || j.ctx == nil || d.open {
		return
	}
	d.resultsBar, d.resultsBox = &bulkBar{}, ui.VBox(4)
	d.results = ui.NewDialog("", ui.VBox(8, d.resultsBar, d.resultsBox))
	d.results.UseCloseText("Close")
	d.results.Width = 520
	d.results.OnClose = func() { d.open = false }
	d.open = true
	j.syncDock()
	d.results.Show(j.ctx)
	j.relayout()
}

func (j *Jobs) stopBulk() {
	d := &j.dock
	d.stop.Disabled = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := j.api.Post(ctx, "/api/servers", map[string]any{"action": "stop"}, nil)
		j.onUI(func() {
			d.stop.Disabled, d.stopping.Hidden = false, false
			d.stopping.Text = "Stopping after the server in progress."
			if err != nil {
				d.stopping.Text = err.Error()
			}
			j.relayout()
		})
		j.load()
	}()
}

func bulkKeys(keys []string) string {
	k := append([]string(nil), keys...)
	sort.Strings(k)
	return strings.Join(k, "|")
}

// bulkStarted is asPost's answer: the row shows the action, and a cutover's
// refusals are told once it ends.
func (j *Jobs) bulkStarted(action string, keys []string) {
	j.push, j.dock.bar.Busy = nil, false
	j.dock.shown, j.dock.tell = true, ""
	if action == "cutover" {
		j.dock.tell = bulkKeys(keys)
	}
	j.syncDock()
}

// tellRefused is asTellRefused (rule 391): a server whose cutover did not
// start says why without a press. Once for each press, and never over
// another open window.
func (j *Jobs) tellRefused() {
	b, d := j.bulk(), &j.dock
	if d.tell == "" || b == nil || b.Running || b.Action != "cutover" {
		return
	}
	var keys []string
	bad := false
	for _, r := range b.Results {
		keys = append(keys, r.Key)
		bad = bad || !r.OK
	}
	if bulkKeys(keys) != d.tell {
		return
	}
	d.tell = ""
	if bad && j.stop != nil && !j.bg && j.ctx != nil && j.ctx.UI != nil && len(j.ctx.UI.Overlays()) == 0 {
		j.openBulkResults()
	}
}
