package screens

import (
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// tickedHere is dpTickedHere: the ticked rows the buttons in the details act
// on (rule 627). The details follow the last thing done: a tick shows what is
// ticked, a click on a row shows that row (one) with its own buttons. The
// ticks stay.
func tickedHere[T any](list []T, key func(T) string, shown string, one bool) []T {
	if len(list) == 1 {
		if key(list[0]) == shown {
			return list
		}
		return nil
	}
	if one {
		return nil
	}
	return list
}

// backToTicked is dpBackToTicked.
func backToTicked(n int, noun string, run func()) dpBtn {
	k := strconv.Itoa(n) + " ticked"
	return dpBtn{Label: "Back to the " + k, Tooltip: "Shows the " + k + " " + noun + " again", Group: "More", OnClick: run}
}

// hvWaitLine is #asHvLine: Jobs keeps its room for the list, so the Hyper-V
// hosts the plans wait for take one line there, and the account is asked for
// in a window (#asHvDialog) that closes once no host waits any more.
type hvWaitLine struct {
	NoteBox
	text *ui.Label
	open *ui.Button
	wrap *ui.Box
	dlg  *ui.Dialog
	ask  func() // opens the window
}

// hvAskEvery and hvAskTries are how long the page's hvask looks for the host
// among those that wait.
var hvAskEvery = 300 * time.Millisecond

const hvAskTries = 20

// AskHost is hvask of the page: the window that asks for the account of a
// Hyper-V host, once the application says that it waits for that host.
func (j *Jobs) AskHost(host string) { j.askHost(host, hvAskTries) }

func (j *Jobs) askHost(host string, left int) {
	for _, h := range j.hvw.list {
		if strings.EqualFold(h.Host, host) {
			j.hvLine.ask()
			return
		}
	}
	if left--; left <= 0 {
		j.answer("Connect to "+host+" in New migration, under Where.", true)
		return
	}
	j.hvw.refresh(j.onUI)
	time.AfterFunc(hvAskEvery, func() { j.onUI(func() { j.askHost(host, left) }) })
}

func newHvWaitLine(w *hvWaits, ctx func() *ui.Ctx) *hvWaitLine {
	b := &hvWaitLine{text: ui.Text("", 13, ui.WeightBold, ui.ToneText)}
	b.text.Wrap = true
	b.ask = func() {
		x := ctx()
		if x == nil || b.dlg != nil {
			return
		}
		d := actDialog(x, "Connect to the Hyper-V host", w)
		d.OnClose = func() { b.dlg = nil }
		b.dlg = d
		d.Show(x)
	}
	b.open = ui.PrimaryButton("Connect…", b.ask)
	row := ui.HBox(6, grow(b.text), b.open)
	row.Align = ui.AlignCenter
	b.Children = []ui.Widget{row}
	b.Fill, b.Line = ui.Hex("#fff6e0"), ui.Hex("#e0b252")
	b.Pad = ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}
	gap := ui.Spacer()
	gap.Base().Grow, gap.Base().FixedH = 0, 8
	b.wrap = ui.VBox(0, b, gap)
	b.wrap.Hidden = true
	w.changed = func() { b.sync(w.list) }
	return b
}

// sync is hvWaitLine of the page.
func (b *hvWaitLine) sync(list []HvWaitNow) {
	b.wrap.Hidden = len(list) == 0
	if len(list) == 0 {
		if b.dlg != nil {
			b.dlg.Close()
		}
		return
	}
	busy, names := true, ""
	for i, h := range list {
		busy = busy && h.Connecting
		if i < 2 {
			if i > 0 {
				names += ", "
			}
			names += h.Host
		}
	}
	if len(list) > 2 {
		names += " and " + strconv.Itoa(len(list)-2) + " more"
	}
	b.open.Hidden = busy
	it := "it"
	if len(list) > 1 {
		it = "them"
	}
	b.text.Text = "Not connected to " + names + ", so the plans that use " + it + " can’t copy."
	if busy {
		b.text.Text = "Connecting to " + names + "…"
	}
}
