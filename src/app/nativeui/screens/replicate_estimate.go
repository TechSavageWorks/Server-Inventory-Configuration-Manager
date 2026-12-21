package screens

import (
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The estimate before a job starts (rdDialog, rdBody and rdDraw, rule 223),
// drawn as New migration's dry run. It opens from the job editor's footer
// and runs at once; nothing is copied or changed.

// estimateBody is rdBody: the ticked disks and the editor's settings.
func (e *rpEditor) estimateBody() map[string]any {
	disks := []string{}
	for _, d := range e.disks {
		if p := e.picks[d.ID]; p != nil && p.On {
			disks = append(disks, d.ID)
		}
	}
	n := func(f *ui.TextField) int {
		v, err := strconv.Atoi(strings.TrimSpace(f.Value))
		if err != nil || v <= 0 {
			return 0
		}
		return v
	}
	local := e.useLocal
	folder := ""
	if local {
		folder = strings.TrimSpace(e.localFolder.Value)
	}
	raw := !local && e.receiver != nil && !e.receiver.Folder && len(e.receiver.Disks) > 0
	interval, _ := strconv.Atoi(e.interval.Value)
	return map[string]any{
		"agent": e.agent, "disks": disks, "local": local, "folder": folder,
		"compress": e.compress.Checked, "compressLevel": e.level.Value,
		"intervalMinutes": interval, "fullReadAtCutover": e.fullRead.Checked, "rawTarget": raw,
		"throttle": map[string]any{"limitMbps": n(e.limit), "businessMbps": n(e.bizLimit), "businessStart": n(e.bizStart), "businessEnd": n(e.bizEnd)},
	}
}

// openEstimate is the rdOpen button: a fresh estimate, started at once.
func (e *rpEditor) openEstimate() {
	r := e.r
	if r.ctx == nil || e.closed {
		return
	}
	st := &DryRun{}
	box := ui.VBox(8)
	opts := DryOpts{URL: "/api/repl/dryrun", Body: e.estimateBody, Unit: "disk", UnitTitle: "Disk", DetailsTitle: "Each disk",
		Where: "the receiver", CutLabel: "Cutover (services stopped)", Intro: "Asks the server for its disks; it copies nothing."}
	var run func()
	var draw func()
	draw = func() {
		p := DryRunPanel(r.api, r.onUI, func() *ui.Ctx { return r.ctx }, st, opts, draw)
		box.Children = []ui.Widget{p}
		if run == nil {
			if b := firstButton(p); b != nil && b.OnClick != nil {
				run = b.OnClick
			}
		}
		r.relayout()
	}
	help := formHelp("Works out from the disks you ticked, the data their volumes use, the compression, schedule and bandwidth limits, and what other jobs measured on this console. Nothing is copied or changed.")
	var closeFn func()
	done := ui.SecondaryButton("Close", "", func() {
		if closeFn != nil {
			closeFn()
		}
	})
	d := ui.NewDrawer("Estimate before the job starts", ui.VBox(12, help, box), done)
	d.Width = 760
	draw()
	closeFn = d.Open(r.ctx)
	if run != nil {
		run()
	}
}

// firstButton is the first button in w's tree (the panel's Estimate).
func firstButton(w ui.Widget) *ui.Button {
	if w == nil {
		return nil
	}
	if b, ok := w.(*ui.Button); ok {
		return b
	}
	for _, c := range w.Base().Children {
		if b := firstButton(c); b != nil {
			return b
		}
	}
	return nil
}
