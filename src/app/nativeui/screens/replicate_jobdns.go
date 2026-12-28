package screens

import (
	"context"
	"net/url"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// DNS at cutover and failover for agent jobs (jdDialog, jdOpen, jdRender and
// jdPost, rule 223): the settings, the change list read from the DNS server,
// its approval by hash, making the changes now and putting the old records
// back, in one window. The tick box is the confirmation (rule 55).

type jdCtx struct {
	r                  *Replicate
	agent, job, name   string
	entry              *RpcoEntry
	closed             bool
	closeFn            func()
	d                  *ui.Drawer
	enabled, auto      *ui.Checkbox
	server, host, zone *ui.TextField
	newAddr, oldAddr   *ui.TextField
	saveBtn            *ui.Button
	preview            *ui.Box
	tick               *ui.ConfirmTick
	why, status        *ui.Label
	approve, apply     *ui.Button
	undo               *ui.Button
}

// openJobDNS is jdOpen for one job.
func (r *Replicate) openJobDNS(agent, job string) {
	if r.ctx == nil {
		return
	}
	a, j, ok := r.job(agent, job)
	if !ok {
		return
	}
	c := &jdCtx{r: r, agent: agent, job: job, name: j.Spec.Name}
	r.jd = c
	c.build()
	c.render()
	c.load(func(err error) {
		if err != nil {
			c.say(err.Error(), true)
		}
		c.fill()
		if strings.TrimSpace(c.host.Value) == "" {
			c.host.SetValue(strings.ToLower(agentName(a)))
		}
		c.render()
	})
}

func (c *jdCtx) build() {
	r := c.r
	c.enabled = ui.NewCheckbox("Change DNS records when this server is cut over or failed over", false, func(bool) { c.render() })
	c.server = formInput("dc01.example.com", 320)
	c.host = formInput("app01", 320)
	c.zone = formInput("example.com", 320)
	c.newAddr = formInput("10.20.0.15 255.255.255.0", 320)
	c.oldAddr = formInput("", 320)
	c.auto = ui.NewCheckbox("Automatic: make the approved changes at cutover by themselves", true, nil)
	c.saveBtn = ui.SecondaryButton("Save and read DNS", "", c.saveRead)
	c.preview = ui.VBox(6)
	c.tick = typedAs(ui.NewConfirmTick("I understand these DNS records change on the DNS server", func(bool) { c.render() }), c.name, "Type the job name to confirm")
	c.why = formHelp("")
	c.status = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	c.status.Wrap = true
	c.approve = ui.PrimaryButton("Approve these changes", c.doApprove)
	c.apply = ui.SecondaryButton("Make the changes now", "", c.doApply)
	c.undo = ui.SecondaryButton("Put the old records back", "", c.doUndo)
	cancel := ui.SecondaryButton("Cancel", "", func() { c.close() })
	fields := ui.VBox(8,
		endRow(grow(formField("Windows DNS server", c.server)), grow(formField("Server's DNS name", c.host))),
		endRow(grow(formField("Zone (blank if the name is full)", c.zone)), grow(formField("New address and subnet mask", c.newAddr))),
		endRow(grow(formField("Old address (blank looks it up)", c.oldAddr)), jdBlank()))
	body := ui.VBox(12,
		formHelp("When the new server answers on another address after cutover or failover, its A record and the PTR records of its old and new address move on a Windows DNS server. Nothing changes until you approve the list; with Automatic on, the approved list is made at cutover only while DNS still holds what you approved. The old records are saved first and Roll back puts them back."),
		c.enabled, fields, c.auto, ui.HBox(0, c.saveBtn, ui.Spacer()), c.preview, c.tick, c.why)
	c.d = ui.NewDrawer("DNS at cutover for "+c.name, body, c.approve, c.apply, c.undo, cancel).Center(520)
	c.d.Fields = ui.RowFields
	c.d.SetFootLead(ui.Spacer(), c.status)
	c.d.OnClose = func() {
		c.closed = true
		if r.jd == c {
			r.jd = nil
		}
	}
	c.closeFn = c.d.Open(r.ctx)
}

func (c *jdCtx) close() {
	if c.closeFn != nil && !c.closed {
		c.closeFn()
	}
}

func (c *jdCtx) say(t string, bad bool) {
	c.status.Text, c.status.Tone = t, ui.ToneMuted
	if bad {
		c.status.Tone = ui.ToneBad
	}
	c.r.relayout()
}

// fill is jdFill.
func (c *jdCtx) fill() {
	var s RpcoSettings
	if c.entry != nil {
		s = c.entry.Settings
	} else {
		s.Auto = true
	}
	c.enabled.Checked = s.Enabled
	c.server.SetValue(s.Server)
	c.host.SetValue(s.HostName)
	c.zone.SetValue(s.Zone)
	na := ""
	if s.NewAddress != "" {
		na = IPMaskText(s.NewAddress)
	}
	c.newAddr.SetValue(na)
	c.oldAddr.SetValue(s.OldAddress)
	c.auto.Checked = s.Auto
}

// settings is jdSettingsFromForm.
func (c *jdCtx) settings() map[string]any {
	return map[string]any{"enabled": c.enabled.Checked, "server": strings.TrimSpace(c.server.Value), "hostName": strings.TrimSpace(c.host.Value),
		"zone": strings.TrimSpace(c.zone.Value), "newAddress": strings.TrimSpace(c.newAddr.Value), "oldAddress": strings.TrimSpace(c.oldAddr.Value), "auto": c.auto.Checked}
}

func jdChangeText(ch JdChange) string {
	op := "Remove "
	if ch.Op == "add" {
		op = "Add "
	}
	t := op + ch.Type + " " + ch.Name
	if ch.Zone != "" {
		t += " in " + ch.Zone
	}
	return t + " to " + ch.Data
}

// render is jdRender.
func (c *jdCtx) render() {
	if c.closed {
		return
	}
	var e RpcoEntry
	if c.entry != nil {
		e = *c.entry
	}
	st, s, p := e.Status, e.Settings, e.Status.Preview
	on := c.enabled.Checked
	for _, f := range []*ui.TextField{c.server, c.host, c.zone, c.newAddr, c.oldAddr} {
		f.Disabled = !on
	}
	c.auto.Disabled = !on
	now := time.Now()
	var kids []ui.Widget
	if st.State != "" {
		word := map[string]string{"done": "Done", "failed": "Failed", "waiting": "Waiting", "running": "Changing now", "skipped": "Not changed"}[st.State]
		if st.At != "" {
			word += " " + FmtWhen(st.At, now, false)
		}
		l := formHelp(word + ": " + st.Message)
		if st.State == "failed" {
			l.Tone = ui.ToneWarn
		}
		kids = append(kids, l)
	}
	if p != nil {
		if p.FQDN != "" {
			o, n := p.Old, p.New
			if o == "" {
				o = "?"
			}
			if n == "" {
				n = "?"
			}
			kids = append(kids, formHelp(p.FQDN+": "+o+" to "+n))
		}
		if p.Block != "" {
			l := formHelp("Nothing can change yet: " + p.Block + ".")
			l.Tone = ui.ToneWarn
			kids = append(kids, l)
		}
		for _, ch := range p.Changes {
			t := "•  " + jdChangeText(ch)
			if ch.State != "" && ch.State != "pending" {
				t += " (" + ch.State + ")"
			}
			l := ui.Text(t, 12.5, ui.WeightNormal, ui.ToneText)
			l.Wrap = true
			kids = append(kids, l)
		}
		for _, n := range p.Notes {
			kids = append(kids, formHelp(n))
		}
		ap := "Not approved yet."
		if s.Approved != "" && s.Approved == p.Hash {
			ap = "Approved"
			if s.ApprovedAt != "" {
				ap += " " + FmtWhen(s.ApprovedAt, now, false)
			}
			if s.Auto {
				ap += ": made by itself at cutover."
			} else {
				ap += "."
			}
		}
		kids = append(kids, formHelp(ap))
	}
	c.preview.Children = kids
	ok := c.tick.Checked
	hasList := p != nil && p.Block == "" && len(p.Changes) > 0 && p.Hash != ""
	approved := p != nil && s.Approved == p.Hash
	undoable := st.Record != "" && !st.Undone
	c.approve.Disabled = !hasList || approved || !ok
	c.apply.Disabled = !hasList || !ok
	c.undo.Disabled = !undoable || !ok
	why := ""
	switch {
	case !s.Enabled:
		why = "Turn DNS changes on, fill in the server and addresses, then Save and read DNS."
	case p == nil:
		why = "Save and read DNS to see what would change."
	case p.Block != "":
	case len(p.Changes) == 0 && !undoable:
		why = "Nothing to change: DNS already points at the new address."
	case !ok:
		why = `Tick "I understand" to approve or make the changes.`
	}
	c.why.Text = why
	c.r.relayout()
}

// load is jdLoad.
func (c *jdCtx) load(done func(error)) {
	path := "/api/repl/jobdns?agent=" + url.QueryEscape(c.agent) + "&job=" + url.QueryEscape(c.job)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Entry *RpcoEntry `json:"entry"`
		}
		err := c.r.api.Get(ctx, path, &out)
		c.r.onUI(func() {
			if c.closed {
				return
			}
			if err == nil {
				c.entry = out.Entry
			}
			if done != nil {
				done(err)
			}
		})
	}()
}

// post is jdPost.
func (c *jdCtx) post(body map[string]any, msg string) {
	body["agent"], body["job"] = c.agent, c.job
	c.say("Working…", false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out struct {
			Entry *RpcoEntry `json:"entry"`
		}
		err := c.r.api.Post(ctx, "/api/repl/jobdns", body, &out)
		c.r.onUI(func() {
			if c.closed {
				return
			}
			if err != nil {
				c.say(err.Error(), true)
				c.load(func(error) { c.render() })
				return
			}
			c.entry = out.Entry
			c.say(msg, false)
			c.render()
		})
	}()
}

// saveRead is jdSave: save, then read the DNS server when turned on.
func (c *jdCtx) saveRead() {
	set := c.settings()
	c.say("Saving…", false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Entry *RpcoEntry `json:"entry"`
		}
		err := c.r.api.Post(ctx, "/api/repl/jobdns", map[string]any{"agent": c.agent, "job": c.job, "action": "save", "settings": set}, &out)
		c.r.onUI(func() {
			if c.closed {
				return
			}
			if err != nil {
				c.say(err.Error(), true)
				return
			}
			c.entry = out.Entry
			if !c.enabled.Checked {
				c.say("Saved. DNS is not changed for this job.", false)
				c.render()
				return
			}
			c.post(map[string]any{"action": "preview"}, "Read from "+strings.TrimSpace(c.server.Value)+". Nothing was changed.")
		})
	}()
}

func (c *jdCtx) previewHash() string {
	if c.entry == nil || c.entry.Status.Preview == nil {
		return ""
	}
	return c.entry.Status.Preview.Hash
}

func (c *jdCtx) doApprove() {
	if h := c.previewHash(); h != "" && c.tick.Checked {
		cfmAsk(c.r.ctx, "Approve DNS changes", []string{"Approve " + plural(len(c.entry.Status.Preview.Changes), "DNS change") + " for " + c.name + "? Nothing changes now."}, "Approve", func() {
			c.post(map[string]any{"action": "approve", "hash": h, "confirm": c.name}, "Approved.")
		})
	}
}

func (c *jdCtx) doApply() {
	if h := c.previewHash(); h != "" && c.tick.Checked {
		on := "the DNS server"
		if c.entry != nil && c.entry.Settings.Server != "" {
			on = c.entry.Settings.Server
		}
		cfmAsk(c.r.ctx, "Change DNS now", []string{"Make " + plural(len(c.entry.Status.Preview.Changes), "DNS change") + " on " + on + " now? The old records are saved first."}, "Make the changes", func() {
			c.post(map[string]any{"action": "apply", "hash": h, "confirm": c.name}, "DNS changed.")
		})
	}
}

func (c *jdCtx) doUndo() {
	if c.tick.Checked {
		cfmAsk(c.r.ctx, "Put the old records back", []string{"Put back the DNS records this job changed?"}, "Put them back", func() {
			c.post(map[string]any{"action": "undo", "confirm": c.name}, "Old records put back.")
		})
	}
}

// jdBlank keeps the last row's field to half the width, lined up.
func jdBlank() ui.Widget {
	b := ui.Spacer()
	b.Base().MinW = 320
	return b
}
