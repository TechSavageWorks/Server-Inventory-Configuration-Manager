package screens

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The pane's cards: alChannelCard and alRuleCard. Every edit changes the
// draft and marks it unsaved; a choice that changes which fields apply
// (service, preset, sign-in, version) draws the card again, as alRender.

// alText is alInput for text: set gets the trimmed or raw value.
func (a *Alerts) alText(value, placeholder string, set func(string)) *ui.TextField {
	f := setInput(placeholder, nil)
	f.SetValue(value)
	f.OnChange = func(v string) {
		f.Invalid = false
		set(v)
		a.setDirty()
	}
	return f
}

// alSecretField is alSecret: blank keeps the saved secret.
func (a *Alerts) alSecretField(c *alDraftChannel, name, label, placeholder string) ui.Widget {
	ph := placeholder
	if a.has(c, name) {
		ph = "Saved. Type to replace"
	}
	f := a.alText(c.Secrets[name], ph, func(v string) { c.Secrets[name] = v })
	f.Password = true
	return alField(label, f)
}

// alChoice is alSelect; redraw draws the card again after the change.
func (a *Alerts) alChoice(opts [][2]string, value string, set func(string), redraw bool) *ui.Select {
	var o []ui.Option
	for _, p := range opts {
		o = append(o, ui.Option{Value: p[0], Text: p[1]})
	}
	s := setSelect(o, value, nil)
	s.OnChange = func(v string) {
		set(v)
		a.dirty = true
		if redraw {
			a.redraw()
		}
		a.renderLive()
		a.relayout()
	}
	return s
}

// alInk is the pane's own ink for its tick boxes (.al-pane .vm-check).
func alInk(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#1b2333"), ui.TwinText) }

// alField is setField in the pane, whose text is larger (.al-pane).
func alField(label string, control ui.Widget) *ui.Box {
	l := ui.Text(label, 14, ui.WeightNormal, ui.ToneText)
	l.Wrap, l.FzMin = true, 10.5
	return ui.VBox(4, l, control)
}

// alTick is alTick: a styled tick box with its label.
func (a *Alerts) alTick(text string, value bool, set func(bool)) *ui.Checkbox {
	cb := ui.NewCheckbox(text, value, nil)
	cb.FontSize, cb.FzMin, cb.ColorFn = 14, 10.5, alInk
	cb.OnChange = func(v bool) { set(v); a.setDirty() }
	return cb
}

// redraw draws the picked card again (alRender after a choice).
func (a *Alerts) redraw() {
	a.paneSig = ""
	a.pickKey(a.pick, false)
}

func alTicks(ws ...ui.Widget) *ui.Box {
	b := ui.HBox(14, ws...)
	b.Wrap, b.RowGap = true, 4
	return b
}

func alNote(text string) *ui.Label {
	l := ui.Text(text, 10.5, ui.WeightNormal, ui.ToneMuted)
	l.Wrap = true
	return l
}

// alGrid is the card's .field-row: fields two in a row, and one on its own
// as wide as the row, up to 340 px.
func alGrid(fields ...ui.Widget) ui.Widget {
	even := len(fields) / 2 * 2
	if even == len(fields) {
		return setGrid(2, fields...)
	}
	one := newEqualCols(1, 0)
	one.Children = []ui.Widget{fields[even]}
	one.MaxW = 340
	last := ui.HBox(0, one)
	if even == 0 {
		return last
	}
	return ui.VBox(8, setGrid(2, fields[:even]...), last)
}

// channelCard is alChannelCard.
func (a *Alerts) channelCard(c *alDraftChannel) ui.Widget {
	kids := []ui.Widget{}
	name := a.alText(c.Name, "Ops team", func(v string) {
		c.Name = v
		a.pane.SetHead(a.chName(c), "")
	})
	kids = append(kids, alGrid(alField("Name", name)))
	switch c.Kind {
	case "smtp":
		kids = append(kids, a.smtpFields(c)...)
	case "snmp":
		kids = append(kids, a.snmpFields(c)...)
	default:
		kids = append(kids, a.hookFields(c)...)
	}
	kids = append(kids, a.quietFields(c)...)
	why := newAlWhy()
	a.live = append(a.live, func() {
		if a.testing[c.ID] {
			why.Say("Sending a test…", "")
			return
		}
		if m, ok := a.chMsg[c.ID]; ok {
			why.Say(m.text, map[bool]string{true: "error", false: "good"}[m.error])
			return
		}
		_, full, tone := a.rowStatus(c.ID)
		why.Say(full, tone)
	})
	test := setButton("Send test", false, func() { a.sendTest(c.ID) })
	kids = append(kids, setActions(test, why.Label))
	return ui.VBox(10, kids...)
}

func (a *Alerts) smtpFields(c *alDraftChannel) []ui.Widget {
	var out []ui.Widget
	providers := a.state.Alerts.MailProviders
	service := alMailService(&c.AlChannel)
	var resetSecrets []*ui.TextField
	reset := func() {
		a.alResetLogin(c)
		for _, f := range resetSecrets {
			f.SetValue("")
			f.Placeholder = ""
		}
	}
	choices := [][2]string{{"other", "Custom SMTP"}}
	if providers["m365"] || service == "m365" {
		choices = append(choices, [2]string{"m365", "Microsoft 365"})
	}
	if providers["m365"] || service == "personal" {
		choices = append(choices, [2]string{"personal", "Outlook.com or Hotmail"})
	}
	if providers["gmail"] || service == "gmail" {
		choices = append(choices, [2]string{"gmail", "Google Workspace or Gmail"})
	}
	g1 := []ui.Widget{alField("Mail service", a.alChoice(choices, service, func(v string) {
		c.CloudMail = v != "other"
		c.Auth = "none"
		if c.CloudMail {
			c.Auth = "microsoft"
			if v == "gmail" {
				c.Auth = "google"
			}
		}
		c.Host, c.Port, c.Security, c.User, c.From, c.ClientID = "", 587, "starttls", "", "", ""
		c.Tenant = ""
		if v == "personal" {
			c.Tenant = "consumers"
		}
		a.alResetLogin(c)
	}, true))}
	var unavailable ui.Widget
	if !providers["m365"] || !providers["gmail"] {
		who := "Google"
		if !providers["m365"] && !providers["gmail"] {
			who = "Microsoft and Google"
		} else if !providers["m365"] {
			who = "Microsoft"
		}
		unavailable = alNote(who + " direct sign-in is unavailable in this build. You can use an SMTP relay.")
	}
	var client *ui.TextField
	if !c.CloudMail {
		presets := [][2]string{{"other", "Custom server"}}
		for _, p := range alProviders {
			presets = append(presets, [2]string{p.key, p.label})
		}
		g1 = append(g1, alField("SMTP preset", a.alChoice(presets, alProviderOf(c), func(v string) { a.alUsePreset(c, v) }, true)))
		host := a.alText(c.Host, "smtp.example.com", func(v string) { c.Host = strings.TrimSpace(v); reset() })
		port := a.alText(strconv.Itoa(alOr(c.Port, 587)), "", func(v string) { c.Port, _ = strconv.Atoi(strings.TrimSpace(v)); reset() })
		sec := alOrS(c.Security, "starttls")
		enc := a.alChoice([][2]string{{"starttls", "STARTTLS (usually 587)"}, {"tls", "TLS (usually 465)"}, {"none", "None (an internal relay, usually 25)"}}, sec, func(v string) {
			c.Security = v
			a.alResetLogin(c)
			if v == "none" && c.Auth != "none" {
				c.Auth = "none"
			}
		}, true)
		g1 = append(g1, alField("Mail server", host), alField("Port", port), alField("Encryption", enc))
		out = append(out, alGrid(g1...))
		if unavailable != nil {
			out = append(out, unavailable)
		}
		g2 := []ui.Widget{alField("Sign in with", a.alChoice([][2]string{{"none", "Nothing (the relay accepts this computer)"}, {"password", "A password or app password"}, {"microsoft", "Microsoft 365 sign-in (OAuth)"}, {"google", "Google sign-in (OAuth)"}}, alOrS(c.Auth, "none"), func(v string) {
			c.Auth = v
			a.alResetLogin(c)
		}, true))}
		switch c.Auth {
		case "password":
			user := a.alText(c.User, "alerts@example.com", func(v string) { c.User = strings.TrimSpace(v); reset() })
			g2 = append(g2, alField("Account", user), a.alSecretField(c, "password", "Password or app password", ""))
		case "microsoft", "google":
			box := a.alText(c.User, "alerts@example.com", func(v string) { c.User = strings.TrimSpace(v); reset() })
			client = a.alText(c.ClientID, "Required for sign-in", func(v string) { c.ClientID = strings.TrimSpace(v); reset() })
			g2 = append(g2, alField("Mailbox", box), alField("Application (client) ID", client))
			if c.Auth == "microsoft" {
				g2 = append(g2, alField("Tenant", a.alText(alOrS(c.Tenant, "organizations"), "organizations", func(v string) { c.Tenant = strings.TrimSpace(v); reset() })))
			} else {
				g2 = append(g2, a.alSecretField(c, "clientSecret", "Client secret (desktop app)", ""))
			}
		}
		out = append(out, alGrid(g2...))
	} else {
		g1 = append(g1, alField("Sender email (optional sign-in hint)", a.alText(c.User, "alerts@example.com", func(v string) { c.User = strings.TrimSpace(v); a.alResetLogin(c) })))
		out = append(out, alGrid(g1...))
		if unavailable != nil {
			out = append(out, unavailable)
		}
	}
	key := service
	if key == "personal" {
		key = "m365"
	}
	if (c.Auth == "microsoft" || c.Auth == "google") && (!c.CloudMail || providers[key]) {
		if !c.CloudMail {
			redirect := ""
			if a.state.Redirect != nil {
				redirect = a.state.Redirect[c.Auth]
			}
			where := "a Desktop app client"
			if c.Auth == "microsoft" {
				where = "Mobile and desktop applications, with the SMTP.Send permission"
			}
			code := ui.Text(redirect, 11, ui.WeightNormal, ui.ToneText)
			code.Mono = true
			var cp *ui.Button
			cp = setButton("Copy", false, func() {
				cp.Text = map[bool]string{true: "Copied", false: "Copy failed"}[a.copyText(redirect)]
				a.relayout()
			})
			out = append(out, ui.VBox(4, alNote("Register this redirect address in the app registration ("+where+"):"), setActions(code, cp)))
		}
		why := newAlWhy()
		label := "Sign in with Google"
		if c.Auth == "microsoft" {
			label = "Sign in with Microsoft"
		}
		var sb, copyURL *ui.Button
		sb = setButton(label, false, func() { a.signIn(c.ID, client, why) })
		copyURL = setButton("Copy the sign-in address", false, func() {
			if o := a.oauthOf(c.ID); o != nil && o.URL != "" {
				a.copyText(o.URL)
			}
		})
		a.live = append(a.live, func() { a.oauthLine(c, sb, copyURL, why, label) })
		out = append(out, setActions(sb, why.Label, copyURL))
	}
	var g3 []ui.Widget
	if !c.CloudMail {
		g3 = append(g3, alField("From", a.alText(c.From, "alerts@example.com", func(v string) { c.From = strings.TrimSpace(v) })))
	}
	g3 = append(g3, alField("To (separate addresses with commas)", a.alText(strings.Join(c.To, ", "), "ops@example.com", func(v string) { c.To = alSplitAddrs(v) })))
	out = append(out, alGrid(g3...))
	out = append(out, a.brandFields(c)...)
	return out
}

// oauthLine is the sign-in part of alRenderLive.
func (a *Alerts) oauthLine(c *alDraftChannel, sb, copyURL *ui.Button, why *alWhy, label string) {
	saved := a.saved(c.ID)
	if saved == nil {
		why.Say("Not signed in.", "")
		copyURL.Hidden = true
		return
	}
	changed := c.Auth != saved.Auth || alMailService(&c.AlChannel) != alMailService(&saved.AlChannel) || alHasStr(c.Clear, "refreshToken")
	var o *AlOAuth
	if !changed {
		o = a.oauthOf(c.ID)
	}
	signed := !changed && saved.Has["refreshToken"]
	waiting := o != nil && o.State == "waiting"
	switch {
	case waiting:
		why.Say("Waiting for the sign-in in your browser. "+o.Message, "")
	case o != nil && o.State == "failed":
		why.Say(o.Message, "error")
	case signed:
		who := saved.OAuthUser
		if who == "" {
			who = "the mailbox"
		}
		t := "Signed in as " + who
		if w := fmtFull(saved.OAuthAt, false); w != "" {
			t += " on " + w
		}
		why.Say(t+".", "good")
	default:
		why.Say("Not signed in.", "")
	}
	if m, ok := a.chMsg[c.ID]; ok && m.error && !waiting {
		why.Say(m.text, "error")
	}
	sb.Text = label
	if waiting {
		sb.Text = "Stop the sign-in"
	}
	copyURL.Hidden = !(waiting && o.URL != "")
}

// brandFields is alBrandPanel, shown open (no hidden folds, rule 330).
func (a *Alerts) brandFields(c *alDraftChannel) []ui.Widget {
	var report map[string]any
	if a.o.Places != nil {
		var rem struct {
			Options map[string]any `json:"options"`
		}
		if raw := a.o.Places.Raw("reports"); len(raw) > 0 {
			_ = readJSON(raw, &rem)
		}
		report = rem.Options
	}
	str := func(k string) string {
		if v, ok := report[k].(string); ok {
			return v
		}
		return ""
	}
	company := a.alText(c.Company, "Company name", func(v string) { c.Company = v })
	logo := a.alText(c.LogoPath, "Choose a PNG or JPEG", func(v string) { c.LogoPath = strings.TrimSpace(v); c.ReloadLogo = true })
	colors := [][2]string{{"", "Default (teal)"}}
	for _, ac := range a.state.Alerts.Accents {
		colors = append(colors, [2]string{ac["id"], ac["name"]})
	}
	accent := a.alChoice(colors, c.Accent, func(v string) { c.Accent = v }, false)
	browse := PathBrowse(a.api, a.post, logo, nil, PathPick{Kind: "file", Filter: "image", Title: "Choose the company logo for this email channel"})
	apply := func(name, path, color string) {
		c.Company, c.LogoPath, c.Accent, c.ReloadLogo = name, path, color, true
		company.SetValue(name)
		logo.SetValue(path)
		accent.Value = color
		a.setDirty()
	}
	has := str("preparedBy") != "" || str("logo") != "" || str("accent") != ""
	copyB := setButton("Use report branding", false, func() {
		acc := str("accent")
		if acc == "" {
			acc = "blue"
		}
		apply(str("preparedBy"), str("logo"), acc)
	})
	copyB.Disabled = !has
	hint := "Copy the logo, color and Prepared by from Reports, or enter your own."
	if !has {
		hint = "Choose branding here or set a logo, color or Prepared by in Reports first."
	}
	logoRow := ui.HBox(6, logo, browse)
	logo.Grow = 1
	return []ui.Widget{
		inked(ui.Text("Company branding", 11.48, ui.WeightBold, ui.ToneText), "#1b2333"),
		alNote(hint),
		setActions(copyB, setButton("Clear branding", false, func() { apply("", "", "") })),
		alGrid(alField("Company name", company), alField("Accent color", accent)),
		alField("Company logo (PNG or JPEG, up to 1 MB)", logoRow),
		alNote("Saving keeps a copy for every email on this channel. Later edits to reports will not change it."),
	}
}

func (a *Alerts) snmpFields(c *alDraftChannel) []ui.Widget {
	v3 := alOrS(c.SNMPVersion, "v2c") == "v3"
	var out []ui.Widget
	out = append(out, alGrid(
		alField("Trap receiver (name or address)", a.alText(c.Host, "nms.example.com", func(v string) { c.Host = strings.TrimSpace(v) })),
		alField("Port", a.alText(strconv.Itoa(alOr(c.Port, 162)), "", func(v string) { c.Port, _ = strconv.Atoi(strings.TrimSpace(v)) })),
		alField("SNMP version", a.alChoice([][2]string{{"v2c", "v2c (community string)"}, {"v3", "v3 (signed and encrypted)"}}, alOrS(c.SNMPVersion, "v2c"), func(v string) { c.SNMPVersion = v }, true))))
	if !v3 {
		out = append(out, alGrid(a.alSecretField(c, "community", "Community string", "")))
	} else {
		f := []ui.Widget{
			alField("User", a.alText(c.User, "alerts", func(v string) { c.User = strings.TrimSpace(v) })),
			alField("Authentication", a.alChoice([][2]string{{"sha256", "SHA-256"}, {"sha", "SHA-1"}}, alOrS(c.SNMPAuth, "sha256"), func(v string) { c.SNMPAuth = v }, false)),
			a.alSecretField(c, "authKey", "Authentication password", ""),
			alField("Privacy", a.alChoice([][2]string{{"aes", "AES-128"}, {"none", "None (signed only)"}}, alOrS(c.SNMPPriv, "aes"), func(v string) { c.SNMPPriv = v }, true)),
		}
		if alOrS(c.SNMPPriv, "aes") == "aes" {
			f = append(f, a.alSecretField(c, "privKey", "Privacy password", ""))
		}
		out = append(out, alGrid(f...))
	}
	out = append(out, alGrid(alField("Enterprise OID", a.alText(alOrS(c.Enterprise, "1.3.6.1.4.1.32473.1"), "1.3.6.1.4.1.32473.1", func(v string) { c.Enterprise = strings.TrimSpace(v) }))))
	var acts []ui.Widget
	if v3 && c.EngineID != "" {
		code := ui.Text(c.EngineID, 11, ui.WeightNormal, ui.ToneText)
		code.Mono = true
		acts = append(acts, alNote("Engine ID"), code, newDxCopy(c.EngineID, "engine ID"))
	}
	ms := newAlWhy()
	mib := setButton("Save the MIB file…", false, func() {
		ms.Say("Choose where to save it…", "")
		a.relayout()
		go func() {
			var out struct {
				Path      string `json:"path"`
				Cancelled bool   `json:"cancelled"`
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			err := a.api.Post(ctx, "/api/alerts/mib", map[string]any{}, &out)
			a.post(func() {
				switch {
				case err != nil:
					ms.Say(err.Error(), "error")
				case out.Cancelled:
					ms.Say("", "")
				default:
					ms.Say("Saved to "+out.Path, "")
				}
				a.relayout()
			})
		}()
	})
	acts = append(acts, mib, ms.Label)
	out = append(out, setActions(acts...))
	return out
}

func (a *Alerts) hookFields(c *alDraftChannel) []ui.Widget {
	ph := "https://example.com/alerts"
	switch c.Kind {
	case "teams":
		ph = "https://…webhook.office.com/… or a Workflows address"
	case "slack":
		ph = "https://hooks.slack.com/services/…"
	}
	out := []ui.Widget{a.alSecretField(c, "url", "Webhook address", ph)}
	if v := a.saved(c.ID); v != nil && v.URLHint != "" && a.has(c, "url") {
		out = append(out, alNote("Saved address: "+v.URLHint))
	}
	if c.Kind == "webhook" {
		out = append(out, alGrid(
			alField("Extra header (optional)", a.alText(c.HeaderName, "Authorization", func(v string) { c.HeaderName = strings.TrimSpace(v) })),
			a.alSecretField(c, "headerValue", "Header value", ""),
			a.alSecretField(c, "signingKey", "Signing key (optional)", "")))
		out = append(out, alNote("With a signing key, each request carries X-SIMM-Timestamp and X-SIMM-Signature (sha256= HMAC of the timestamp, a dot and the body), so the receiver can check it came from here."))
	}
	return out
}

// alTimes is the quiet hours' choices: every 15 minutes, shown in the
// local 12-hour style (rule 148), plus a saved time between them.
func alTimes(have string) [][2]string {
	var out [][2]string
	found := false
	for m := 0; m < 24*60; m += 15 {
		v := fmt.Sprintf("%02d:%02d", m/60, m%60)
		found = found || v == have
		out = append(out, [2]string{v, alClock(v)})
	}
	if !found && have != "" {
		out = append(out, [2]string{have, alClock(have)})
	}
	return out
}

func alClock(hhmm string) string {
	var h, m int
	if _, err := fmt.Sscanf(hhmm, "%d:%d", &h, &m); err != nil {
		return hhmm
	}
	return clockHM(h, m)
}

func (a *Alerts) quietFields(c *alDraftChannel) []ui.Widget {
	q := &c.Quiet
	start := a.alChoice(alTimes(alOrS(q.Start, "22:00")), alOrS(q.Start, "22:00"), func(v string) { q.Start = v }, false)
	end := a.alChoice(alTimes(alOrS(q.End, "07:00")), alOrS(q.End, "07:00"), func(v string) { q.End = v }, false)
	var days []*ui.Checkbox
	var urgent *ui.Checkbox
	enable := func(on bool) {
		start.Node.Disabled, end.Node.Disabled, urgent.Node.Disabled = !on, !on, !on
		for _, d := range days {
			d.Node.Disabled = !on
		}
	}
	tick := a.alTick("Hold alerts during quiet hours and send them together when they end", q.Enabled, func(v bool) { q.Enabled = v; enable(v) })
	var dayWs []ui.Widget
	for n := 0; n < 7; n++ {
		n := n
		d := a.alTick(alDayNames[n], intIn(q.Days, n), func(v bool) {
			var keep []int
			for _, x := range q.Days {
				if x != n {
					keep = append(keep, x)
				}
			}
			if v {
				keep = append(keep, n)
			}
			if keep == nil {
				keep = []int{}
			}
			q.Days = keep
		})
		d.Tooltip = "Quiet periods that start on " + alDayNames[n] + " (none ticked: every day)"
		days = append(days, d)
		dayWs = append(dayWs, d)
	}
	urgent = a.alTick("Still send failures straight away (failed jobs, cutovers and checks, offline agents)", q.Urgent, func(v bool) { q.Urgent = v })
	enable(q.Enabled)
	return []ui.Widget{
		alSub("Quiet hours"),
		tick,
		alGrid(alField("From", start), alField("Until", end)),
		alTicks(dayWs...),
		urgent,
	}
}

func intIn(list []int, n int) bool {
	for _, x := range list {
		if x == n {
			return true
		}
	}
	return false
}

// ruleCard is alRuleCard.
func (a *Alerts) ruleCard(r *AlRule) ui.Widget {
	d := a.draft
	name := a.alText(r.Name, "", func(v string) {
		r.Name = v
		t := v
		if t == "" {
			t = "Rule"
		}
		a.pane.SetHead(t, "")
	})
	match := a.alText(r.Match, "A name or prefix", func(v string) { r.Match = v })
	kids := []ui.Widget{alGrid(alField("Name", name), alField("Only servers, VMs or plans whose name contains (optional)", match))}
	kids = append(kids, alSub("Events"))
	var ev []ui.Widget
	if a.state != nil {
		for _, e := range a.state.Alerts.Events {
			id := e.ID
			t := a.alTick(e.Title, alHasStr(r.Events, id), func(v bool) { r.Events = alToggle(r.Events, id, v) })
			t.Tooltip = e.Desc
			ev = append(ev, t)
		}
	}
	kids = append(kids, alTicks(ev...), alSub("Send to"))
	var ch []ui.Widget
	if len(d.Channels) == 0 {
		ch = append(ch, alNote("Add a channel above first."))
	}
	for _, c := range d.Channels {
		id := c.ID
		ch = append(ch, a.alTick(a.chName(c), alHasStr(r.Channels, id), func(v bool) { r.Channels = alToggle(r.Channels, id, v) }))
	}
	kids = append(kids, alTicks(ch...), alSub("Only these migration plans (none ticked: every plan, job and task)"))
	var pl []ui.Widget
	known := map[string]bool{}
	if a.state == nil || len(a.state.Plans) == 0 {
		pl = append(pl, alNote("No migration plans on this computer."))
	}
	if a.state != nil {
		for _, p := range a.state.Plans {
			id := p.ID
			known[id] = true
			pl = append(pl, a.alTick(p.Name, alHasStr(r.Plans, id), func(v bool) { r.Plans = alToggle(r.Plans, id, v) }))
		}
	}
	for _, id := range r.Plans {
		if !known[id] {
			id := id
			pl = append(pl, a.alTick("A deleted plan", true, func(v bool) { r.Plans = alToggle(r.Plans, id, v) }))
		}
	}
	kids = append(kids, alTicks(pl...))
	return ui.VBox(10, kids...)
}

func alOr(n, def int) int {
	if n == 0 {
		return def
	}
	return n
}

func alOrS(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
