package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The replication job's log (the page's #rpLogDrawer, openRpLogDrawer):
// the old server's, the target server's and this computer's lines in time
// order (rule 300), read with POST /api/repl/job log every 3 s while it is
// open, with a filter, Follow new lines, Only the cutover (rule 303), Copy
// all, Save as… and Refresh.

type rpLogWin struct {
	r             *Replicate
	agent, id     string
	name          string
	lines         []string
	notes         []string
	merged, here  bool
	sig           string
	loading       bool
	closed        bool
	stop          chan struct{}
	d             *ui.Drawer
	text          *ui.TextArea
	filter        *ui.TextField
	follow, onlyC *ui.Checkbox
	count, status *ui.Label
	foot          *ui.Label
}

// openJobLog is openRpLogDrawer; fromCutover starts at the live cutover.
func (r *Replicate) openJobLog(agent, id string, fromCutover bool) *rpLogWin {
	a, j, ok := r.job(agent, id)
	if !ok || r.ctx == nil {
		return nil
	}
	w := &rpLogWin{r: r, agent: agent, id: id, name: j.Spec.Name, stop: make(chan struct{})}
	if w.name == "" {
		w.name = "Job"
	}
	w.text = &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, FzMin: 10.5, Radius: 8, Fill: logFill, Line: logLine, Ink: logInk, Value: "Loading…"}
	w.text.MinH, w.text.Rows = 180, 26
	w.text.Base().Grow = 1
	w.filter = formInput("Filter lines…", 0)
	w.filter.Grow, w.filter.Shrink = 1, true
	w.filter.OnChange = func(string) { w.render(false) }
	w.follow = ui.NewCheckbox("Follow new lines", true, func(on bool) {
		if on {
			w.text.CaretToEnd()
			r.relayout()
		}
	})
	w.onlyC = ui.NewCheckbox("Only the cutover", fromCutover, func(bool) { w.render(true) })
	w.onlyC.ColorFn = tickInk("#334156")
	w.onlyC.Tooltip = "Only the lines from where the live cutover began"
	w.onlyC.Hidden = !fromCutover
	copyB := ui.SecondaryButton("Copy all", "", w.copyAll)
	save := ui.SecondaryButton("Save as…", "", w.save)
	refresh := ui.SecondaryButton("Refresh", "", func() { w.setStatus("Refreshing…", false); w.fetch(false, false) })
	bar := ui.HBox(8, copyB, save, refresh, w.follow, w.onlyC, w.filter)
	bar.Align = ui.AlignCenter
	w.count = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	meta := ui.HBox(8, w.count, ui.Spacer(), w.status)
	srv := agentName(a)
	sub := rpStateText(j)
	if srv != "" {
		sub = srv + " · " + sub
	}
	w.foot = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	w.foot.Wrap = true
	done := ui.SecondaryButton("Close", "", nil)
	body := ui.VBox(8, bar, meta, w.text)
	body.Grow = 1
	w.d = ui.NewDrawer("Log: "+w.name, body, done).Cross(false)
	w.d.TitleSize, w.d.TitleMin = 15, 13.5
	w.d.Width, w.d.Fill, w.d.FillMin = 680, true, 360
	w.d.SetSub(sub)
	w.d.SetFootLead(ui.Spacer(), w.foot)
	w.d.OnClose = func() {
		if !w.closed {
			w.closed = true
			close(w.stop)
		}
	}
	closeFn := w.d.Open(r.ctx)
	done.OnClick = func() { closeFn() }
	w.fetch(true, false)
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-w.stop:
				return
			case <-t.C:
				r.onUI(func() {
					if !w.closed && !w.loading {
						w.fetch(false, true)
					}
				})
			}
		}
	}()
	return w
}

func (w *rpLogWin) setStatus(t string, bad bool) {
	w.status.Text, w.status.Tone = t, ui.ToneMuted
	if bad {
		w.status.Tone = ui.ToneBad
	}
	w.r.relayout()
}

// shown is rpLogFilteredLines.
func (w *rpLogWin) shown() []string {
	lines := w.lines
	if w.onlyC.Checked {
		for i, l := range lines {
			if strings.Contains(l, "Live cutover of ") {
				if i > 0 {
					lines = lines[i:]
				}
				break
			}
		}
	}
	q := strings.ToLower(strings.TrimSpace(w.filter.Value))
	if q == "" {
		return lines
	}
	var out []string
	for _, l := range lines {
		if strings.Contains(strings.ToLower(l), q) {
			out = append(out, l)
		}
	}
	return out
}

// render is renderRpLogText.
func (w *rpLogWin) render(bottom bool) {
	all, shown, q := w.lines, w.shown(), strings.TrimSpace(w.filter.Value)
	switch {
	case len(all) == 0:
		w.count.Text = "0 lines"
		w.text.Value = "No log lines recorded for this job yet."
	case len(shown) == 0:
		w.count.Text = formatCount(len(shown)) + " of " + plural(len(all), "line")
		w.text.Value = "No log lines match “" + q + "”."
	default:
		w.count.Text = plural(len(all), "line")
		if q != "" {
			w.count.Text = formatCount(len(shown)) + " of " + plural(len(all), "line")
		}
		w.text.Value = strings.Join(shown, "\n")
	}
	if w.follow.Checked || bottom {
		w.text.CaretToEnd()
	}
	w.r.relayout()
}

// fetch is rpLogFetch.
func (w *rpLogWin) fetch(bottom, quiet bool) {
	if w.closed || w.loading {
		return
	}
	w.loading = true
	r := w.r
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		var out struct {
			Lines      []string `json:"lines"`
			Notes      []string `json:"notes"`
			Merged     bool     `json:"merged"`
			TargetHere bool     `json:"targetHere"`
		}
		err := r.api.Post(ctx, "/api/repl/job", map[string]any{"agent": w.agent, "id": w.id, "action": "log"}, &out)
		r.onUI(func() {
			w.loading = false
			if w.closed {
				return
			}
			if err != nil {
				w.setStatus(err.Error(), true)
				if w.sig == "" {
					w.text.Value = "The log could not be read: " + err.Error()
				}
				return
			}
			sig := itoa(len(out.Lines)) + "\n" + strings.Join(out.Lines, "\n")
			changed := sig != w.sig || w.sig == ""
			w.lines, w.sig, w.notes, w.merged, w.here = out.Lines, sig, out.Notes, out.Merged, out.TargetHere
			if changed || bottom {
				w.render(bottom)
			}
			foot := ""
			if len(w.notes) > 0 {
				foot = strings.Join(w.notes, " ") + " · "
			}
			if w.merged {
				if w.here {
					foot += "[old server] and [target server] (this computer) lines in time order · "
				} else {
					foot += "[old server], [target server] and [this computer] lines in time order · "
				}
			}
			w.foot.Text = foot + "Updated " + clockOf(time.Now(), false) + " · refreshes every 3 seconds"
			if !quiet {
				w.setStatus("", false)
			}
			r.relayout()
		})
	}()
}

func (w *rpLogWin) copyAll() {
	shown := w.shown()
	if len(shown) == 0 {
		w.setStatus("Nothing to copy yet.", false)
		return
	}
	x := w.r.ctx
	if x != nil && x.Host != nil && x.Host.SetClipboardText(strings.Join(shown, "\r\n")) {
		w.setStatus("Copied "+plural(len(shown), "line")+".", false)
		return
	}
	w.setStatus("Copying was refused. Select the lines and press Ctrl+C.", true)
}

func (w *rpLogWin) save() {
	text := strings.Join(w.lines, "\n")
	if text == "" {
		w.setStatus("Nothing to save yet.", false)
		return
	}
	w.setStatus("Choose where to save it…", false)
	r := w.r
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 10*time.Minute)
		defer c()
		var out struct {
			Path      string `json:"path"`
			Cancelled bool   `json:"cancelled"`
		}
		err := r.api.Post(ctx, "/api/savetext", map[string]any{"name": "Log of " + w.name, "text": text}, &out)
		r.onUI(func() {
			switch {
			case err != nil:
				w.setStatus(err.Error(), true)
			case out.Cancelled:
				w.setStatus("", false)
			default:
				p := out.Path
				if p == "" {
					p = "the file you chose"
				}
				w.setStatus("Saved to "+p+".", false)
			}
		})
	}()
}
