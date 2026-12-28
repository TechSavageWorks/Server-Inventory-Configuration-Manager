package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Move VMs card's shared Log fold and action bar (the page's #vmLogBlock
// and #vmActionBar under every #tabVmware view: Receive and send disks,
// Prepare and fix up and the others). Log is a link opening a right-side
// drawer (rule 330) with the card's messages (GET /api/state's vmware.logs,
// renderVmLog), Open the whole log… and Open log folder. The bar shows only
// while a run that can be stopped is going: its note and Stop
// (POST /api/vmware/cancel), Stopping... once asked.

// VmLogLine is one line of vmware.logs.
type VmLogLine struct {
	Index int    `json:"index"`
	Text  string `json:"text"`
}

// vmStoppable are the runs the bar's Stop ends (the page's vmStop list).
var vmStoppable = map[string]bool{"connect": true, "hyperv": true, "compare": true, "move": true, "hvconnect": true, "hvmove": true, "media": true, "upload": true, "target-create": true, "send": true}

// vmToolLog is the fold and the bar for one tool.
type vmToolLog struct {
	api      API
	onUI     func(func())
	relayout func()
	ctx      func() *ui.Ctx
	// OpenWhole opens the whole log window (openVmLog('')).
	OpenWhole func()

	// Link is the Log row; Bar is the action bar.
	Link *ui.Box
	Bar  *ui.Box
	stop *ui.Button

	lines  []string
	key    string
	text   *ui.TextArea
	pane   *logPane
	closeD func()
}

func newVMToolLog(api API, onUI func(func()), relayout func(), ctx func() *ui.Ctx) *vmToolLog {
	l := &vmToolLog{api: api, onUI: onUI, relayout: relayout, ctx: ctx}
	l.Link = logRow("Log", l.open)
	note := ui.Text("Reading vCenter or ESXi changes nothing there. Every change asks first.", 12, ui.WeightNormal, ui.ToneMuted)
	note.Wrap, note.Grow, note.Shrink = true, 1, true
	l.stop = ui.SecondaryButton("Stop", "", l.cancel)
	l.stop.Kind = ui.BtnDanger
	l.Bar = ui.HBox(10, note, l.stop)
	l.Bar.Hidden = true
	return l
}

// sync takes a new state read: the run, whether Stop was asked, and the
// card's messages.
func (l *vmToolLog) sync(running bool, action string, cancelRequested bool, logs []VmLogLine) {
	show := running && vmStoppable[action]
	l.Bar.Hidden = !show
	l.stop.Disabled = cancelRequested
	l.stop.Text = "Stop"
	if cancelRequested {
		l.stop.Text = "Stopping..."
	}
	key := itoa(len(logs))
	if len(logs) > 0 {
		key += ":" + itoa(logs[len(logs)-1].Index)
	}
	if key == l.key {
		return
	}
	l.key = key
	l.lines = l.lines[:0]
	for _, x := range logs {
		l.lines = append(l.lines, x.Text)
	}
	l.fill()
}

// syncState is sync for a tool that keeps the state's vmware part as it is.
func (l *vmToolLog) syncState(v jv) {
	var logs []VmLogLine
	for _, x := range v.a("logs") {
		logs = append(logs, VmLogLine{Index: int(x.n("index")), Text: x.s("text")})
	}
	l.sync(v.b("running"), v.s("action"), v.b("cancelRequested"), logs)
}

const noVMMessages = "No VMware messages yet."

func (l *vmToolLog) value() string {
	if len(l.lines) == 0 {
		return noVMMessages
	}
	return strings.Join(l.lines, "\n")
}

func (l *vmToolLog) fill() {
	if l.text == nil {
		return
	}
	atEnd := l.ctx() != nil && l.text.AtEnd(l.ctx())
	l.text.Value = l.value()
	if atEnd {
		l.text.CaretToEnd()
	}
}

// open shows the fold's content as a right-side drawer.
func (l *vmToolLog) open() {
	x := l.ctx()
	if x == nil {
		return
	}
	whole := ui.SecondaryButton("Open the whole log…", "", func() {
		if l.OpenWhole != nil {
			l.OpenWhole()
		}
	})
	whole.Hidden = l.OpenWhole == nil
	folder := ui.SecondaryButton("Open log folder", "", func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = l.api.Post(ctx, "/api/open", map[string]any{"kind": "vmlogfolder"}, nil)
		}()
	})
	note := formHelp("Every VM also has its own log: use Log on its row in Migration plans, Move VMs or Jobs.")
	row := ui.HBox(8, whole, folder)
	row.Wrap, row.RowGap = true, 6
	l.pane = newLogPane("Log", l.api, l.ctx, l.onUI)
	l.pane.empty = noVMMessages
	l.text = l.pane.text
	l.text.MinH, l.text.Rows = 240, 24
	l.text.Value = l.value()
	l.text.CaretToEnd()
	d := ui.NewDrawer("Log", ui.VBox(8, row, note, l.pane.box))
	d.Kind, d.Stay = ui.DrawerFold, true
	d.OnClose = func() { l.text, l.pane = nil, nil }
	l.closeD = d.Open(x)
}

// cancel is vmStop: POST /api/vmware/cancel.
func (l *vmToolLog) cancel() {
	l.stop.Disabled = true
	l.relayout()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := l.api.Post(ctx, "/api/vmware/cancel", map[string]any{}, nil)
		l.onUI(func() {
			if err != nil {
				l.stop.Disabled = false
			} else {
				l.stop.Text = "Stopping..."
			}
			l.relayout()
		})
	}()
}
