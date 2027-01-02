package screens

import (
	"context"
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Installing agents from Jobs (renderAsPush): the bar at the bottom says
// that agents are being set up, Details… shows the log as it grows, and the
// end says how many servers have the agent, with a fix for each that does
// not.

// jobsPush is an install started here, as /api/repl/state last told it.
type jobsPush struct {
	log     []string
	results []RpPushResult
	done    bool
}

var pushPoll = 2 * time.Second

// watchPush follows the install until it ends.
func (j *Jobs) watchPush() {
	p := &jobsPush{}
	j.push, j.dock.shown = p, true
	j.syncDock()
	go func() {
		// The longest install of many servers ends well within this.
		for end := time.Now().Add(6 * time.Hour); time.Now().Before(end); time.Sleep(pushPoll) {
			var st RpFull
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err := j.api.Get(ctx, "/api/repl/state", &st)
			cancel()
			stop := make(chan bool, 1)
			j.onUI(func() {
				if j.push != p {
					stop <- true
					return
				}
				if err == nil {
					p.log = st.PushLog
					if !st.Pushing && len(st.PushLog) > 0 {
						p.results, p.done = st.PushResults, true
						j.pushEnded(p)
					}
				}
				j.syncDock()
				j.relayout()
				stop <- p.done
			})
			if <-stop {
				j.load()
				return
			}
		}
	}()
}

// pushText is the end's one line (vmSetStatus('asStatus', …)).
func pushText(res []RpPushResult) (text string, bad bool) {
	ok, key := 0, false
	for _, r := range res {
		if r.OK {
			ok++
		}
		key = key || r.HostKey != nil
	}
	text = fmt.Sprintf("Agents installed on %d of %d servers.", ok, len(res))
	if key {
		text += " Some Linux servers need their SSH key trusted in Replicate servers."
	}
	return text, ok < len(res)
}

func (j *Jobs) pushEnded(p *jobsPush) {
	text, bad := pushText(p.results)
	j.actErr, j.note = "", text
	if bad {
		j.actErr, j.note = text, ""
	}
	j.showPane()
}

// pushRows is what Details… lists for an install.
func (j *Jobs) pushRows(p *jobsPush) []ui.Widget {
	leave := func(fn func()) func() {
		return func() {
			if j.dock.results != nil {
				j.dock.results.Close()
			}
			fn()
		}
	}
	rows := pushResultRows(p.results, func(kind, host string) func() {
		switch {
		case kind == "pushlocal" && j.OpenAgentSetup != nil:
			return leave(func() { j.OpenAgentSetup(host) })
		case kind == "account":
			return leave(func() {
				if f := j.openInstall(j.ctx, []JobRow{{Host: host}}); f != nil {
					f.sign.current, f.sign.picked = false, true
					f.sign.apply()
				}
			})
		}
		return nil
	}, nil)
	if len(p.log) > 0 {
		l := &ui.Label{Text: strings.Join(p.log, "\n"), Size: 11, Mono: true, Tone: ui.ToneMuted, Wrap: true}
		rows = append(rows, mhCard(0, "#e4e8ef", "#f8fafc", ui.Insets{Top: 6, Right: 8, Bottom: 6, Left: 8}, l))
	}
	return rows
}

// pushResultRows is pushResultItem for each server: installed, waiting for a
// pause, or what went wrong with its fix. A screen
// that can set the agent up on the server itself offers that for a sign-in this
// computer isn't allowed; the others offer Allow the sign-in. trust offers a waiting SSH key.
func pushResultRows(res []RpPushResult, fix func(kind, host string) func(), trust func(RpPushResult)) []ui.Widget {
	var kids []ui.Widget
	say := func(t string, tone ui.Tone) *ui.Label {
		l := ui.Text(t, 12, ui.WeightNormal, tone)
		l.Wrap = true
		return l
	}
	for _, p := range res {
		p := p
		if p.OK {
			kids = append(kids, say(p.Host+": installed and answering.", ui.ToneGood))
			continue
		}
		if p.Waiting {
			kids = append(kids, say(p.Host+": copying now. Its agent is updated in the next pause between two rounds.", ui.ToneGood))
			continue
		}
		var row []ui.Widget
		e := catalogHelp(p.Error)
		if t := trustHelp(p.Error); t != nil && fix("pushlocal", p.Host) == nil {
			e = t
		}
		if e != nil {
			raw := ui.Text(p.Host+": "+p.Error, 11, ui.WeightNormal, ui.ToneMuted)
			raw.Wrap = true
			row = append(row, NewErrHelp(e, e.FixText, fix(e.Fix, p.Host)), raw)
		} else {
			t := p.Host + ": " + p.Error
			if p.HostKey != nil {
				t += "."
			}
			row = append(row, say(t, ui.ToneWarn))
		}
		if p.HostKey != nil && trust != nil {
			text := "Trust this key and install"
			if p.Changed {
				text = "Trust the new key and install"
			}
			row = append(row, ui.HBox(0, ui.SecondaryButton(text, "", func() { trust(p) }), ui.Spacer()))
		}
		kids = append(kids, ui.VBox(4, row...))
	}
	return kids
}
