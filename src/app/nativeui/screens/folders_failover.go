package screens

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Fail over (ffFoOpen, rule 164) and Type passwords (ffPassOpen) as
// right-side drawers (rule 330): Preview the steps reads both servers, the
// confirmation follows Help > Settings, and Fail over now sends the
// preview's hash so the server refuses a plan that changed since.

// FfPreview is failoverPreview's answer.
type FfPreview struct {
	// Alert is what would be lost, said first in red.
	Alert string   `json:"alert"`
	Steps []FfStep `json:"steps"`
	DNS   []struct {
		Op    string `json:"op"`
		Name  string `json:"name"`
		Zone  string `json:"zone"`
		Type  string `json:"type"`
		State string `json:"state"`
		Data  string `json:"data"`
	} `json:"dns"`
	DNSNote string `json:"dnsNote"`
	// NameNote says why the old name would not open the shares afterwards.
	NameNote string   `json:"nameNote"`
	Hash     string   `json:"hash"`
	Confirm  string   `json:"confirm"`
	Notes    []string `json:"notes"`
}

func (f *ReplicateFolders) openFailover(j FfJob) {
	if f.ctx == nil {
		return
	}
	src, tgt := ffShort(j.Source), ffShort(ffTargetName(j, f.this()))
	var more []string
	fo := j.Failover
	if fo.Shutdown {
		more = append(more, "shuts "+src+" down")
	}
	if fo.TakeAddress {
		more = append(more, "gives this address to "+tgt+": "+IPMaskText(fo.Address))
	}
	if fo.Name == "alias" {
		more = append(more, "makes "+tgt+" answer to the old name")
	}
	if fo.Name == "dns" {
		more = append(more, "points the old name's DNS record at the new server")
	}
	say := "Disconnect users from " + src + " and stop them writing to it first: the application does not close its shares, and changes made after the last copy stay there. "
	if j.Kept {
		say += tgt + " keeps the folders the last try copied and shared, and nothing is copied again"
	} else {
		say += "A last copy is made, then " + tgt + " shares the folders with the old names and permissions"
	}
	if len(more) > 0 {
		say += ", and " + strings.Join(more, ", ")
	}
	say += ". Undo puts the old server back; files saved on the new server by then stay on the new server."
	down := false
	var preview *FfPreview
	gen := 0
	plan := ui.VBox(10)
	errL := ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	errL.Wrap, errL.Hidden = true, true
	tick := ui.NewConfirmTick("I understand the shares move to the new server now", nil)
	tick.Hidden = true
	why := formHelp("")
	go_ := ui.PrimaryButton("Fail over now", nil)
	go_.Kind = ui.BtnDanger
	cancel := ui.SecondaryButton("Cancel", "", nil)
	var pv *ui.Button
	sync := func() {
		ok := preview != nil && cfmOk(tick)
		if preview != nil {
			for _, s := range preview.Steps {
				ok = ok && s.State != "failed"
			}
		}
		go_.Disabled = !ok
		go_.Tooltip = ""
		if !ok {
			go_.Tooltip = "Confirm first."
			if preview == nil {
				go_.Tooltip = "Preview the steps first."
			}
		}
		f.relayout()
	}
	clear := func() {
		preview = nil
		plan.Children = nil
		tick.Hidden, tick.Checked = true, false
		tick.Expected = ""
		sync()
	}
	downBox := ui.NewCheckbox("The old server is already off or not answering (skip the last copy from it)", false, func(v bool) {
		down = v
		gen++
		clear()
		why.Text = ""
	})
	downBox.Wrap = true
	pv = ui.SecondaryButton("Preview the steps", "", func() {
		gen++
		my := gen
		pv.Disabled = true
		why.Text = "Reading both servers…"
		clear()
		body := map[string]any{"action": "failoverPreview", "id": j.ID, "sourceDown": down}
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
			defer c()
			var out struct {
				Preview FfPreview `json:"preview"`
			}
			err := f.api.Post(ctx, "/api/filejobs", body, &out)
			f.onUI(func() {
				pv.Disabled = false
				if my != gen {
					why.Text = "Preview the steps again."
					f.relayout()
					return
				}
				if err != nil {
					why.Text = ""
					errL.Text, errL.Hidden = err.Error(), false
					f.relayout()
					return
				}
				errL.Hidden = true
				why.Text = "Read " + mgClock(f.Now().UnixMilli(), f.Now()) + "."
				p := out.Preview
				preview = &p
				plan.Children = ffPlan(p, ffKeepOff(j))
				typedAs(tick, p.Confirm, "Type "+p.Confirm+" to fail over")
				tick.Text = "I understand " + p.Confirm + "'s shares move to " + tgt + " now"
				tick.Hidden = ui.ConfirmStyle == "prompt" || ui.ConfirmStyle == "none"
				tick.Checked = false
				sync()
			})
		}()
	})
	tick.OnChange = func(bool) { sync() }
	pvRow := ui.HBox(10, pv, grow(why))
	pvRow.Align = ui.AlignCenter
	body := ui.VBox(12, formHelp(say), downBox, pvRow, errL, plan, tick)
	d := ui.NewDrawer("Fail over "+j.Name, body, cancel, go_).Center(520)
	var closeFn func()
	cancel.OnClick = func() { closeFn() }
	go_.OnClick = func() {
		p := preview
		if p == nil {
			return
		}
		// With no account for the old name it asks whatever the style.
		ask := cfmAsk
		if p.NameNote != "" {
			ask = func(x *ui.Ctx, title string, paras []string, button string, fn func()) {
				cfmAskAlert(x, title, p.NameNote, paras, button, fn)
			}
		}
		ask(f.ctx, "Fail over now", []string{"The shares move to the new server now."}, "Fail over", func() {
			go_.Disabled = true
			f.postAct(map[string]any{"action": "failover", "id": j.ID, "hash": p.Hash, "confirm": cfmVal(tick)}, func(err error, _ json.RawMessage) {
				if err != nil {
					errL.Text, errL.Hidden = err.Error(), false
					sync()
					return
				}
				f.pick = j.ID
				closeFn()
				go f.load()
			})
		})
	}
	sync()
	closeFn = d.Open(f.ctx)
}

// ffPlan is the preview: the steps in order, the DNS changes, whether the
// old server must stay off (keepOff) and notes.
func ffPlan(p FfPreview, keepOff string) []ui.Widget {
	var out []ui.Widget
	if p.Alert != "" {
		out = append(out, dangerAlert(p.Alert))
	}
	out = append(out, ui.Text("What happens, in order", 13, ui.WeightSemibold, ui.ToneText))
	for i, s := range p.Steps {
		t := ui.Text(itoa(i+1)+". "+s.Title, 12.5, ui.WeightNormal, ui.ToneText)
		t.Wrap = true
		out = append(out, t)
		if s.Message != "" {
			out = append(out, ffIndent(formHelp(s.Message)))
		}
	}
	if len(p.DNS) > 0 {
		dns := p.DNS
		out = append(out, ui.Text("DNS changes", 13, ui.WeightSemibold, ui.ToneText))
		t := ui.NewTable([]ui.Column{{Title: "Change", Width: 90}, {Title: "Record", Flex: 2}, {Title: "Now"}, {Title: "After"}}, func() int { return len(dns) }, func(r, c int) string {
			x := dns[r]
			switch c {
			case 0:
				return x.Op
			case 1:
				n := x.Name
				if x.Zone != "" {
					n += "." + x.Zone
				}
				return n + " (" + x.Type + ")"
			case 2:
				return x.State
			}
			return x.Data
		})
		t.RowH, t.Grow = 30, 0
		out = append(out, t)
	}
	if p.DNSNote != "" {
		out = append(out, warnAlert(p.DNSNote))
	}
	if p.NameNote != "" {
		out = append(out, warnAlert(p.NameNote))
	}
	if keepOff != "" {
		out = append(out, warnAlert(keepOff))
	}
	for _, n := range p.Notes {
		out = append(out, formHelp(n))
	}
	return out
}

// openPasswords is ffPassOpen.
func (f *ReplicateFolders) openPasswords(j FfJob) {
	if f.ctx == nil {
		return
	}
	say := "Passwords are kept in memory until the application closes"
	if f.RememberOn {
		say += ", and remembered on this computer because Remember sign-ins is on"
	}
	say += ". Leave a box empty to keep the one held."
	needSrc, needTgt := j.SourceUser != "", j.Target != "" && j.TargetUser != ""
	if !needSrc && !needTgt {
		say = "This job uses your current sign-in on both servers, so it needs no password."
	}
	who := func(u string) string {
		if u == "" {
			return "your account"
		}
		return u
	}
	sp, tp := formInput("", 0), formInput("", 0)
	sp.Password, tp.Password, sp.Height, tp.Height = true, true, 28, 28
	srcF := formField("Password of "+who(j.SourceUser)+" on "+ffShort(j.Source), sp)
	tgtF := formField("Password of "+who(j.TargetUser)+" on "+ffShort(ffTargetName(j, f.this())), tp)
	srcF.Base().Hidden, tgtF.Base().Hidden = !needSrc, !needTgt
	errL := ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	errL.Wrap, errL.Hidden = true, true
	use := ui.PrimaryButton("Use these passwords", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Type the passwords of "+j.Name, ui.VBox(12, formHelp(say), srcF, tgtF, errL), cancel, use).Center(520)
	var closeFn func()
	cancel.OnClick = func() { closeFn() }
	use.OnClick = func() {
		use.Disabled = true
		f.postAct(map[string]any{"action": "passwords", "id": j.ID, "sourcePassword": sp.Value, "targetPassword": tp.Value}, func(err error, _ json.RawMessage) {
			use.Disabled = false
			if err != nil {
				errL.Text, errL.Hidden = err.Error(), false
				return
			}
			closeFn()
		})
	}
	closeFn = d.Open(f.ctx)
}
