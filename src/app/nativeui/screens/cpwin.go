package screens

import (
	"context"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Checkpoints of new VMs: the banner above Jobs (cpBannerRender) and the
// Review checkpoints window (#cpDialog, cpRender). Each cutover keeps one
// checkpoint of the new VM until it passes its checks; old ones and failed
// removals need the user, and a scan lists every checkpoint on the hosts.

// TcScan is GET /api/state's targetCheckpointScan.
type TcScan struct {
	At        string            `json:"at"`
	Computers []string          `json:"computers"`
	Errors    map[string]string `json:"errors"`
	Findings  []TcFinding       `json:"findings"`
	Running   bool              `json:"running"`
}

// TcFinding is tcFinding: one checkpoint (or .avhdx disk) on a host.
type TcFinding struct {
	Computer     string   `json:"computer"`
	VM           string   `json:"vm"`
	CheckpointID string   `json:"checkpointId"`
	Name         string   `json:"name"`
	Created      string   `json:"created"`
	Owned        bool     `json:"owned"`
	AVHDX        []string `json:"avhdx"`
	Status       string   `json:"status"`
	Note         string   `json:"note"`
}

// tcKept is tcKept: the checkpoints this application keeps.
func tcKept(list []Checkpoint) []Checkpoint {
	var out []Checkpoint
	for _, c := range list {
		if c.State == "kept" || c.State == "restored" {
			out = append(out, c)
		}
	}
	return out
}

// tcRemoveFailed is tcRemoveFailed. A refused or failed way back is no
// failed removal: the checkpoint is still kept on purpose (rule 591).
func tcRemoveFailed(c Checkpoint) bool {
	return tcHandRe.MatchString(c.Note) && !strings.HasPrefix(c.Note, "Going back failed")
}

// tcNeedsHand is tcNeedsHand.
func tcNeedsHand(c Checkpoint) bool {
	return c.Old || tcRemoveFailed(c) || strings.Contains(c.Hold, "failed") || strings.Contains(c.Hold, tcHalfHold)
}

// tcHalfHold is why a checkpoint stays while a roll back stopped part way.
const tcHalfHold = "roll back is not finished"

// tcOfRolledBack: the checkpoint of a rolled back VM holds what was written
// on it. Going back would delete that and start the VM beside the old one
// (rule 649).
func (a *AfterCutover) tcOfRolledBack(c Checkpoint) bool {
	if r := a.rbFor(c.VM); r != nil && (r.State == "partial" || rbUnsure(r)) {
		return true
	}
	return strings.HasPrefix(c.Hold, "Kept with the rolled back VM") || strings.Contains(c.Hold, tcHalfHold)
}

// tcAgeText is tcAgeText: how long ago the checkpoint was taken.
func tcAgeText(c string, now time.Time) string {
	t := rbTime(c)
	if t.IsZero() {
		return ""
	}
	return mpDuration(maxF(0, now.Sub(t).Seconds()))
}

// CpBannerText is cpBannerRender's words; "" hides the banner.
func CpBannerText(list []Checkpoint, now time.Time) (bold, rest string) {
	kept := tcKept(list)
	var old, hand []Checkpoint
	for _, c := range kept {
		if c.Old {
			old = append(old, c)
		}
		if tcNeedsHand(c) {
			hand = append(hand, c)
		}
	}
	if len(hand) == 0 {
		return "", ""
	}
	if len(old) > 0 {
		if len(old) == 1 {
			bold = "A checkpoint of " + old[0].VM + " is " + tcAgeText(old[0].Created, now) + " old. "
		} else {
			bold = itoa(len(old)) + " checkpoints of new VMs are over a day old. "
		}
		return bold, "Applying one now loses data, and they block application-aware backups. Remove them."
	}
	// One kept because a fix-up or a role check failed is kept on purpose; only
	// a removal that failed needs cleaning up (rule 571).
	head, rest := "Checkpoints are kept on purpose: ", "A fix-up or a role check failed, so going back stays possible. They are removed once it passes or you mark it as done."
	var failed []Checkpoint
	for _, c := range hand {
		if tcRemoveFailed(c) {
			failed = append(failed, c)
		}
	}
	if len(failed) > 0 {
		hand, head, rest = failed, "Checkpoints need cleanup: ", "Their removal did not finish."
	} else {
		half := true
		for _, c := range hand {
			half = half && strings.Contains(c.Hold, tcHalfHold)
		}
		if half {
			rest = "The roll back is not finished. Choose Roll back again."
		}
	}
	var names []string
	for i, c := range hand {
		if i < 3 {
			names = append(names, c.VM)
		}
	}
	n := strings.Join(names, ", ")
	if len(hand) > 3 {
		n += " and " + itoa(len(hand)-3) + " more"
	}
	return head + n + ". ", rest
}

// cpBanner is .cp-banner, filled by syncCpBanner.
type cpBanner struct {
	NoteBox
	bold, rest *ui.Label
	open       *ui.Button
	// wrap is the box that also holds the gap below; it hides with it.
	wrap *ui.Box
}

func newCpBanner(open func()) *cpBanner {
	b := &cpBanner{}
	b.bold = ui.Text("", 13, ui.WeightBold, ui.ToneText)
	b.rest = ui.Text("", 13, ui.WeightNormal, ui.ToneText)
	b.rest.Wrap = true
	b.open = ui.SecondaryButton("Review checkpoints…", "", open)
	row := ui.HBox(6, b.bold, grow(b.rest), b.open)
	row.Align = ui.AlignCenter
	b.Children = []ui.Widget{row}
	b.Fill, b.Line = ui.Hex("#fff6e0"), ui.Hex("#e0b252")
	b.Pad = ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}
	b.Hidden = true
	return b
}

func (b *cpBanner) sync(list []Checkpoint, now time.Time) {
	b.bold.Text, b.rest.Text = CpBannerText(list, now)
	b.Hidden = b.bold.Text == ""
	if b.wrap != nil {
		b.wrap.Hidden = b.Hidden
	}
}

// CpWindow is #cpDialog.
type CpWindow struct {
	j      *Jobs
	api    API
	onUI   func(func())
	ctx    *ui.Ctx
	now    func() time.Time
	dlg    *ui.Dialog
	owned  *ui.Box
	found  *ui.Box
	scan   *ui.Button
	scanAt *ui.Label
	err    *ui.Label
	stop   chan struct{}
	list   []Checkpoint
	sc     *TcScan
}

// OpenCheckpoints is cpOpen: the window reads /api/state every 2 s while
// it is open, as the page redraws it on every state.
func (j *Jobs) OpenCheckpoints(x *ui.Ctx) *CpWindow {
	if x == nil {
		return nil
	}
	j.useCtx(x)
	w := &CpWindow{j: j, api: j.api, onUI: j.onUI, ctx: x, now: j.Now, stop: make(chan struct{})}
	w.scan = ui.SecondaryButton("Check every host now", "", w.doScan)
	w.scan.Tooltip = "Lists every checkpoint on each Hyper-V host and cluster node. Changes nothing."
	w.scanAt = formHelp("")
	w.err = discError()
	scanRow := ui.HBox(10, w.scan, grow(w.scanAt))
	scanRow.Align = ui.AlignCenter
	w.owned = ui.VBox(0)
	w.found = ui.VBox(0)
	body := ui.VBox(10,
		formHelpWrap("Each cutover takes one checkpoint of the new VM before its first start, so Go back can return to that moment. It is removed once the VM passed its checks. A kept checkpoint grows while the VM runs, blocks application-aware backups and loses everything written since if it is applied."),
		scanRow, w.err,
		ui.Text("Needs cleanup", 14, ui.WeightSemibold, ui.ToneText), w.owned,
		ui.Text("Found on the hosts", 14, ui.WeightSemibold, ui.ToneText), w.found)
	w.dlg = ui.NewDialog("Checkpoints of new VMs", body)
	w.dlg.Width, w.dlg.HeadH, w.dlg.TitleSize, w.dlg.PadX = 980, 48, 14, 14
	w.dlg.UseCloseText("Close")
	w.dlg.BodyMaxH = func(h float64) float64 { return h - 120 }
	w.dlg.OnClose = func() { w.halt() }
	if j.after != nil {
		w.list = j.after.Checkpoints
	}
	w.render()
	w.dlg.Show(x)
	go w.poll()
	return w
}

func (w *CpWindow) halt() {
	if w.stop != nil {
		close(w.stop)
		w.stop = nil
	}
}

func (w *CpWindow) poll() {
	stop := w.stop
	for {
		w.load()
		select {
		case <-stop:
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (w *CpWindow) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out struct {
		Checkpoints []Checkpoint `json:"targetCheckpoints"`
		Scan        *TcScan      `json:"targetCheckpointScan"`
	}
	err := w.api.Get(ctx, "/api/state", &out)
	w.onUI(func() {
		if err != nil {
			discSay(w.err, "The checkpoints could not be read: "+err.Error())
		} else {
			discSay(w.err, "")
			w.list, w.sc = out.Checkpoints, out.Scan
		}
		w.render()
	})
}

// doScan is cpScan: POST /api/target-checkpoints {action: scan}.
func (w *CpWindow) doScan() {
	w.scan.Disabled = true
	w.scanAt.Text = "Checking the hosts…"
	w.relayout()
	api := w.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := api.Post(ctx, "/api/target-checkpoints", map[string]any{"action": "scan"}, nil)
		if err != nil {
			w.onUI(func() {
				w.scan.Disabled = false
				discSay(w.err, err.Error())
				w.relayout()
			})
		}
	}()
}

func (w *CpWindow) relayout() {
	if w.ctx != nil && w.ctx.UI != nil {
		w.ctx.UI.Layout()
	}
}

func cpCell(text string, width float64, tone ui.Tone) ui.Widget {
	l := ui.Text(text, 12.5, ui.WeightNormal, tone)
	l.Wrap = true
	return hbCell(l, width)
}

func cpRow(cells ...ui.Widget) ui.Widget {
	r := ui.HBox(12, cells...)
	bottom := &[4]bool{false, false, true, false}
	r.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Top: 6, Bottom: 6, Left: 8, Right: 8}, BorderW: 1, BorderSides: bottom, Border: x.Theme.Themed(ui.Hex("#e3e7ee"), ui.TwinFill)}
	}
	return r
}

func cpHead(cols [][2]any) ui.Widget {
	var cells []ui.Widget
	for _, c := range cols {
		l := ui.Text(c[0].(string), 12.5, ui.WeightSemibold, ui.ToneText)
		cells = append(cells, hbCell(l, c[1].(float64)))
	}
	return cpRow(cells...)
}

// render is cpRender.
func (w *CpWindow) render() {
	now := w.now()
	kept := tcKept(w.list)
	rows := []ui.Widget{cpHead([][2]any{{"VM", 200.0}, {"Host", 160.0}, {"Age", 110.0}, {"State", 0.0}, {"Action", 150.0}})}
	if len(kept) == 0 {
		rows = append(rows, cpRow(cpCell("No checkpoint made by this application is kept.", 0, ui.ToneMuted)))
	}
	for _, c := range kept {
		c := c
		host := c.Host
		if host == "" {
			host = "This host"
		}
		st, tone := "", ui.ToneText
		switch {
		case c.Busy == "going back":
			st = "Going back…"
		case c.Busy == "removing": // no merge yet (rule 604)
			st = "Checking whether it can be removed…"
		case c.Busy != "":
			st = "Removing"
			if c.Percent > 0 {
				st += " " + itoa(c.Percent) + "%"
			}
			st += "…"
		case c.Old:
			st, tone = tcOldWhy, ui.ToneWarn
		default:
			st = c.Hold
			if st == "" {
				st = c.Note
			}
			if st == "" {
				st = "Kept until the VM passes its checks."
			}
		}
		var act ui.Widget
		if c.Busy == "" {
			if w.j.after.tcOfRolledBack(c) {
				act = ui.HBox(0, ui.Spacer()) // it stays with the rolled back VM
			} else {
				b := ui.SecondaryButton("Remove…", "", func() { w.j.tcRemoveAsk(c) })
				if c.Old {
					b.Kind = ui.BtnPrimary
				}
				act = ui.HBox(0, b, ui.Spacer())
			}
		} else if c.Busy == "removing" {
			act = ui.HBox(0, ui.Spacer())
		} else {
			act = lcBar(c.Percent, "")
		}
		rows = append(rows, cpRow(cpCell(c.VM, 200, ui.ToneText), cpCell(host, 160, ui.ToneText), cpCell(tcAgeText(c.Created, now), 110, ui.ToneText), cpCell(st, 0, tone), hbCell(act, 150)))
	}
	w.owned.Children = rows

	sc := w.sc
	switch {
	case sc != nil && sc.Running:
		w.scanAt.Text = "Checking the hosts…"
	case sc != nil && !rbTime(sc.At).IsZero():
		t := "Hosts checked " + FmtWhen(sc.At, now, false)
		if len(sc.Computers) > 0 {
			t += ": " + strings.Join(sc.Computers, ", ")
		}
		w.scanAt.Text = t + "."
	default:
		w.scanAt.Text = "The hosts have not been checked yet."
	}
	w.scan.Disabled = sc != nil && sc.Running
	found := []ui.Widget{cpHead([][2]any{{"VM", 180.0}, {"Host", 140.0}, {"Checkpoint", 0.0}, {"Age", 100.0}, {"Made by", 170.0}, {"Note", 200.0}})}
	if sc != nil {
		var keys []string
		for k := range sc.Errors {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			found = append(found, cpRow(cpCell(k+" did not answer: "+acFirst(sc.Errors[k]), 0, ui.ToneBad)))
		}
	}
	if sc == nil || len(sc.Findings) == 0 {
		t := "Check every host now to list every checkpoint."
		if sc != nil && !rbTime(sc.At).IsZero() {
			t = "No checkpoints on the hosts."
		}
		found = append(found, cpRow(cpCell(t, 0, ui.ToneMuted)))
	} else {
		for _, f := range sc.Findings {
			name := tcPlain(f.Name)
			if name == "" && len(f.AVHDX) > 0 {
				name = ".avhdx disk with no checkpoint"
			}
			by := "Not made by this application"
			if f.Owned {
				by = "This application"
			}
			tone := ui.ToneText
			if f.Status == "fail" {
				tone = ui.ToneWarn
			}
			found = append(found, cpRow(cpCell(f.VM, 180, tone), cpCell(f.Computer, 140, tone), cpCell(name, 0, tone), cpCell(tcAgeText(f.Created, now), 100, tone), cpCell(by, 170, tone), cpCell(f.Note, 200, tone)))
		}
	}
	w.found.Children = found
	w.relayout()
}
