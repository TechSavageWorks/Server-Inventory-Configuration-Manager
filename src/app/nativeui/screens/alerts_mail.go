package screens

import (
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// alMailSetup is alStartMailSetup (#alMailSetup): Add e-mail as three
// steps (Sender, Settings, Test and finish). The new channel is saved off
// and stays off until a test was accepted and the operator turns it on,
// choosing the rules it serves.
type alMailSetup struct {
	a      *Alerts
	dlg    *ui.Dialog
	steps  *mailSteps
	fields *ui.Box
	status *alWhy

	id, sender, service, name, destinations string
	automatic, busy, ready, tested          bool
	providers                               [][2]string
	refresh                                 func()
	all, left, right                        []ui.Widget
	// halfRow is the row whose second half is still free (alField without
	// al-wide).
	halfRow *equalCols
}

func (a *Alerts) startMailSetup() {
	if a.busy || a.mail != nil || a.state == nil || a.x == nil || a.x.UI == nil {
		return
	}
	m := &alMailSetup{a: a, id: alNewID(), automatic: true}
	av := a.state.Alerts.MailProviders
	m.providers = [][2]string{{"", "Choose a service"}}
	if av["m365"] {
		m.providers = append(m.providers, [2]string{"m365", "Microsoft 365 (work or school)"}, [2]string{"personal", "Outlook.com or Hotmail (personal)"})
	}
	if av["gmail"] {
		m.providers = append(m.providers, [2]string{"google", "Google Workspace or Gmail"})
	}
	for _, p := range alProviders {
		m.providers = append(m.providers, [2]string{"smtp-" + p.key, p.label})
	}
	m.providers = append(m.providers, [2]string{"other", "Other SMTP service"}, [2]string{"relay", "Client relay (approved computer)"}, [2]string{"connector", "Microsoft 365 relay connector"})
	m.steps = &mailSteps{names: []string{"Sender", "Settings", "Test and finish"}}
	m.steps.Label = "Email setup"
	m.fields = ui.VBox(12)
	m.status = newAlWhy()
	in := ui.VBox(8, m.fields, m.status.Label)
	in.Style.Padding = ui.Sym(16, 20)
	m.dlg = webDialog("Add an email sender", ui.VBox(0, m.steps, in), 650)
	m.dlg.HeadH, m.dlg.PadX, m.dlg.Card = 50, 13, true
	m.dlg.SetPadding(ui.Insets{}, ui.Sym(12, 20))
	m.dlg.UseCloseText("Cancel")
	if b := m.dlg.CloseTextButton(); b != nil {
		b.Height, b.FontSize, b.PadX, b.Weight = 28, 12, 9, 500
	}
	m.dlg.OnClose = func() {
		if a.mail == m {
			a.mail = nil
		}
	}
	a.mail = m
	m.dlg.Show(a.x)
	m.senderStep()
}

func (m *alMailSetup) close() {
	if m.dlg != nil {
		m.dlg.Close()
	}
}

func (m *alMailSetup) relayout() { m.a.relayout() }

func (m *alMailSetup) message(text string, bad bool) {
	m.status.Say(text, map[bool]string{true: "error", false: ""}[bad])
	m.relayout()
}

func (m *alMailSetup) flag(f ui.Widget, text string) {
	if t, ok := f.(*ui.TextField); ok {
		t.Invalid = true
	}
	if m.a.x != nil {
		m.a.x.Focus(f)
	}
	m.message(text, true)
}

// mailSteps is .al-steps: numbered circles with their names, the step shown
// now in the accent color.
type mailSteps struct {
	ui.Node
	names []string
	at    int
}

func (s *mailSteps) font(x *ui.Ctx) ui.Font { return x.Theme.SansFont(11.5, ui.WeightSemibold) }

func (s *mailSteps) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: 43} }
func (s *mailSteps) Layout(_ *ui.Ctx, r ui.Rect)          { s.Bounds = r }
func (s *mailSteps) Event(*ui.Ctx, *ui.Event) bool        { return false }

func (s *mailSteps) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r := x.Theme, s.Bounds
	line := t.Themed(ui.Hex("#dbe3ed"), ui.TwinFill)
	c.FillRect(ui.Rect{X: r.X, Y: r.Bottom() - 1, W: r.W, H: 1}, line)
	f, nf := s.font(x), t.SansFont(12, ui.WeightSemibold)
	px := r.X + 20
	for i, name := range s.names {
		ring, ink := line, t.Themed(ui.Hex("#596b80"), ui.TwinText)
		o := ui.Rect{X: px, Y: r.Y + 10, W: 22, H: 22}
		if i+1 == s.at {
			ink = t.Themed(ui.Hex("#2563eb"), ui.TwinText)
			ring = ink
			c.FillRoundRect(o, 11, t.Themed(ui.Hex("#eff6ff"), ui.TwinFill))
		}
		c.StrokeRoundRect(o, 11, 1, ring)
		n := strconv.Itoa(i + 1)
		ui.TextCentered(c, nf, ink, o.X+(o.W-c.MeasureText(nf, n).W)/2, o, n)
		ui.TextCentered(c, f, ink, o.Right()+7, o, name)
		px = o.Right() + 7 + c.MeasureText(f, name).W + 18
	}
}

func (m *alMailSetup) begin(n int) {
	m.fields.Children, m.all, m.left, m.right, m.halfRow = nil, nil, nil, nil, nil
	m.refresh = nil
	m.message("", false)
	m.steps.at = n
}

func (m *alMailSetup) note(text string) *ui.Label {
	l := mutedVar(alNote(text))
	l.Size = 11.5
	m.fields.Children = append(m.fields.Children, l)
	return l
}

func (m *alMailSetup) summary(title, detail string) {
	t := ui.Text(title, 11.5, ui.WeightBold, ui.ToneText)
	d := ui.Text(detail, 11.5, ui.WeightNormal, ui.ToneText)
	d.Wrap = true
	nb := &NoteBox{Fill: ui.Hex("#eff6ff"), Line: ui.Hex("#eff6ff"), Pad: ui.Insets{Top: 9, Right: 11, Bottom: 9, Left: 11}}
	nb.Children = []ui.Widget{ui.VBox(4, t, d)}
	m.fields.Children = append(m.fields.Children, nb)
}

func (m *alMailSetup) input(label, value, placeholder string) *ui.TextField {
	f := setInput(placeholder, nil)
	f.SetValue(value)
	f.OnChange = func(string) { f.Invalid = false }
	m.fields.Children = append(m.fields.Children, setField(label, f))
	m.all = append(m.all, f)
	return f
}

func (m *alMailSetup) choice(label string, opts [][2]string, value string, onChange func(string)) *ui.Select {
	var o []ui.Option
	for _, p := range opts {
		o = append(o, ui.Option{Value: p[0], Text: p[1]})
	}
	s := setSelect(o, value, onChange)
	m.fields.Children = append(m.fields.Children, setField(label, s))
	m.all = append(m.all, s)
	return s
}

// half puts the field just added beside the one before it, two in a row.
func (m *alMailSetup) half() {
	k := m.fields.Children
	f := k[len(k)-1]
	if r := m.halfRow; r != nil && len(k) > 1 && k[len(k)-2] == ui.Widget(r) {
		r.Children = append(r.Children, f)
		m.fields.Children, m.halfRow = k[:len(k)-1], nil
		return
	}
	r := newEqualCols(2, 12)
	r.Children = []ui.Widget{f}
	k[len(k)-1], m.halfRow = r, r
}

// button adds a footer button; left ones sit before the gap, as the
// page's data-left buttons.
func (m *alMailSetup) button(label string, main, left bool, run func()) *ui.Button {
	b := setButton(label, main, func() {
		if !m.busy {
			run()
		}
	})
	if left {
		m.left = append(m.left, b)
	} else {
		m.right = append(m.right, b)
	}
	m.dlg.Foot = m.right
	m.dlg.SetFootStart(m.left...)
	m.all = append(m.all, b)
	return b
}

// lock disables every control while a request runs.
func (m *alMailSetup) lock(on bool) {
	m.busy = on
	for _, w := range m.all {
		switch c := w.(type) {
		case *ui.Button:
			c.Disabled = on
		case *ui.TextField:
			c.Node.Disabled = on
		case *ui.Select:
			c.Node.Disabled = on
		}
	}
	if b := m.dlg.CloseTextButton(); b != nil {
		b.Disabled = on
	}
	m.relayout()
}

func (m *alMailSetup) senderStep() {
	m.begin(1)
	av := m.a.state.Alerts.MailProviders
	address := m.input("Sender email", m.sender, "alerts@example.com")
	var help *ui.Label
	var sel *ui.Select
	suggest := func() {
		if m.automatic {
			sel.Value = alSuggestedService(address.Value, av)
		}
		hint := "For a company address, choose the service that sends its mail or the client’s approved relay."
		if m.automatic && sel.Value != "" {
			hint = "Suggested from the address. You can choose another service."
		}
		if !av["m365"] || !av["gmail"] {
			who := "Google"
			if !av["m365"] && !av["gmail"] {
				who = "Microsoft and Google"
			} else if !av["m365"] {
				who = "Microsoft"
			}
			hint += " Direct sign-in with " + who + " is unavailable in this build. You can still use SMTP or an approved relay."
		}
		help.Text = hint
		m.relayout()
	}
	sel = m.choice("Mail service", m.providers, m.service, func(v string) { m.automatic = v == ""; suggest() })
	help = m.note("")
	channel := m.input("Channel name (optional)", m.name, "Use the sender address")
	address.OnChange = func(string) { address.Invalid = false; suggest() }
	suggest()
	m.button("Full settings", false, true, func() {
		m.close()
		m.a.addChannel("smtp")
	})
	m.button("Next", true, false, func() {
		m.sender = strings.TrimSpace(address.Value)
		m.name = strings.TrimSpace(channel.Value)
		m.service = sel.Value
		if m.sender == "" || !alAddrOK.MatchString(m.sender) {
			m.flag(address, "Enter the full email address used to send alerts.")
			return
		}
		if m.service == "" {
			m.flag(sel, "Choose a mail service. The address alone does not identify one.")
			return
		}
		m.settingsStep()
	})
	if m.a.x != nil {
		m.a.x.Focus(address)
	}
	m.relayout()
}

func (m *alMailSetup) label() string {
	for _, p := range m.providers {
		if p[0] == m.service {
			return p[1]
		}
	}
	return m.service
}

func (m *alMailSetup) settingsStep() {
	m.begin(2)
	a := m.a
	s := m.service
	cloud := s == "m365" || s == "personal" || s == "google"
	relay := s == "relay" || s == "connector"
	preset := ""
	if strings.HasPrefix(s, "smtp-") {
		preset = s[5:]
	}
	p := alProviderByKey(preset)
	name := m.name
	if name == "" {
		name = m.sender
		if len(name) > 80 {
			name = name[:80]
		}
	}
	c := &alDraftChannel{AlChannel: AlChannel{ID: m.id, Name: name, Kind: "smtp", CloudMail: cloud, To: []string{}, Quiet: AlQuiet{Start: "22:00", End: "07:00", Days: []int{}, Urgent: true}}, Secrets: map[string]string{}, Clear: []string{}}
	switch {
	case cloud && s == "google":
		c.Auth = "google"
	case cloud:
		c.Auth = "microsoft"
	case relay:
		c.Auth = "none"
	default:
		c.Auth = "password"
	}
	if !cloud {
		c.From = m.sender
	}
	if !relay {
		c.User = m.sender
	}
	if s == "personal" {
		c.Tenant = "consumers"
	}
	if p != nil {
		a.alUsePreset(c, preset)
		c.Clear = []string{}
	}
	detail := m.label()
	if p != nil {
		enc := "STARTTLS"
		if p.port == 465 {
			enc = "TLS"
		}
		detail += " · " + p.host + " · " + strconv.Itoa(p.port) + " · " + enc
	}
	m.summary(m.sender, detail)
	var host, port, login, password, client, tenant *ui.TextField
	var security *ui.Select
	switch {
	case cloud:
		switch s {
		case "google":
			m.note("Sign in with this Google account after saving. If Google limits access, use Gmail with an app password when available.")
		case "personal":
			m.note("Sign in with the personal Microsoft account that will send the alerts. The application registration must support personal accounts.")
		default:
			m.note("Use the sending mailbox when you sign in. If your organization requires admin approval, ask for consent or use its approved relay.")
		}
	case p != nil:
		m.note(p.help)
	default:
		switch {
		case s == "connector":
			m.note("Use the Microsoft 365 MX endpoint for an existing connector that accepts this site’s fixed public IP. Direct Send alone reaches internal recipients only.")
		case relay:
			m.note("The relay must allow this computer to send without a password. Use Other SMTP service if it requires an account.")
		default:
			m.note("Use the outgoing mail server and the sign-in supplied by your provider. For Microsoft or Google browser sign-in, go back and choose that service.")
		}
		if s == "connector" {
			host = m.input("Microsoft 365 MX endpoint", "", "example-com.mail.protection.outlook.com")
		} else {
			host = m.input("Mail server", "", "smtp.example.com")
		}
		c.Port, c.Security = 587, "starttls"
		if relay {
			c.Port = 25
		}
		if s != "connector" {
			port = m.input("Port", strconv.Itoa(c.Port), "")
			m.half()
			choices := [][2]string{{"starttls", "STARTTLS"}, {"tls", "TLS"}}
			if relay {
				choices = append(choices, [2]string{"none", "None (internal relay only)"})
			}
			security = m.choice("Encryption", choices, "starttls", nil)
			m.half()
			port.OnChange = func(v string) {
				port.Invalid = false
				switch strings.TrimSpace(v) {
				case "465":
					security.Value = "tls"
				case "587":
					security.Value = "starttls"
				}
			}
		} else {
			m.note("Port 25 · STARTTLS · No mailbox sign-in")
		}
	}
	if c.Auth == "password" {
		user, pass := "Account", "Password or app password"
		switch s {
		case "smtp-brevo":
			user, pass = "SMTP login", "SMTP key"
		case "smtp-smtp2go":
			pass = "SMTP user password"
		default:
			if p != nil {
				pass = "App password"
			}
		}
		login = m.input(user, c.User, "SMTP username")
		m.half()
		password = m.input(pass, "", "")
		m.half()
		password.Password = true
		for _, f := range []*ui.TextField{host, port, login} {
			if f == nil {
				continue
			}
			f := f
			prev := f.OnChange
			f.OnChange = func(v string) {
				if prev != nil {
					prev(v)
				}
				if password.Value == "" {
					return
				}
				password.SetValue("")
				c.Secrets = map[string]string{}
				m.message("The connection changed. Enter the password or key for this account again.", false)
			}
		}
		m.note("Saved credentials are protected for this Windows user on this computer.")
	} else if !cloud && c.Auth == "microsoft" {
		client = m.input("Application (client) ID", "", "")
		if preset == "m365" {
			tenant = m.input("Tenant ID or domain", "organizations", "")
		}
	}
	to := m.input("Recipients (separate addresses with commas)", m.destinations, "ops@example.com")
	tail := "The channel stays off until you turn it on. No email is sent when you save."
	if a.dirty {
		tail += " Saving also saves your other alert changes."
	}
	m.note(tail)
	m.button("Back", false, true, func() { m.destinations = to.Value; m.senderStep() })
	m.button("Save and continue", true, false, func() {
		if host != nil {
			c.Host = strings.TrimSpace(host.Value)
			if c.Host == "" {
				m.flag(host, "Enter the outgoing mail server name.")
				return
			}
			if port != nil {
				n, err := strconv.Atoi(strings.TrimSpace(port.Value))
				if err != nil || n < 1 || n > 65535 {
					m.flag(port, "Enter a port from 1 to 65535.")
					return
				}
				c.Port, c.Security = n, security.Value
			}
		}
		if login != nil {
			c.User = strings.TrimSpace(login.Value)
			if c.User == "" {
				m.flag(login, "Enter the account your provider uses for sending mail.")
				return
			}
			v := password.Value
			if preset == "gmail" {
				v = strings.Join(strings.Fields(v), "")
			}
			if v == "" {
				m.flag(password, "Enter the password or key supplied for this service.")
				return
			}
			c.Secrets["password"] = v
		}
		if client != nil {
			c.ClientID = strings.TrimSpace(client.Value)
			if c.ClientID == "" {
				m.flag(client, "Enter the desktop application ID or choose direct sign-in on the first step.")
				return
			}
			if tenant != nil {
				c.Tenant = alOrS(strings.TrimSpace(tenant.Value), "organizations")
			}
		}
		c.To = alSplitAddrs(to.Value)
		bad := len(c.To) == 0 || len(c.To) > 20
		for _, addr := range c.To {
			bad = bad || !alAddrOK.MatchString(addr)
		}
		if bad {
			m.flag(to, "Enter 1 to 20 email addresses separated by commas.")
			return
		}
		next := a.draft.body()
		next.Channels = append(next.Channels, c)
		m.save(next, func() {
			c.Secrets = map[string]string{}
			if b := m.dlg.CloseTextButton(); b != nil {
				b.Text = "Keep off"
			}
			m.testStep()
		})
	})
	if a.x != nil {
		for _, w := range m.all {
			if _, isButton := w.(*ui.Button); !isButton {
				a.x.Focus(w)
				break
			}
		}
	}
	m.relayout()
}

// save sends a whole settings body and takes the answer as the new draft.
func (m *alMailSetup) save(next *alDraft, done func()) {
	a := m.a
	if a.busy {
		m.message("Wait for the other save to finish.", true)
		return
	}
	m.lock(true)
	a.busy = true
	m.message("Saving…", false)
	a.postAlerts("/api/alerts/save", next, func(v *AlView, err error) {
		a.busy = false
		m.lock(false)
		if err != nil {
			if m.refresh != nil {
				m.refresh()
			}
			m.message(err.Error(), true)
			return
		}
		if v != nil {
			a.state.Alerts = *v
			a.pick = "ch:" + m.id
			a.takeDraft(&v.Settings)
			a.render()
		}
		done()
	})
}

func (m *alMailSetup) saved() *AlChannelView { return m.a.saved(m.id) }

func (m *alMailSetup) testStep() {
	m.begin(3)
	a := m.a
	c := m.saved()
	if c == nil {
		m.message("The channel was not saved. Close this window and try again.", true)
		return
	}
	needsAuth := c.Auth == "microsoft" || c.Auth == "google"
	prefix := ""
	if needsAuth {
		prefix = "Microsoft"
		if c.Auth == "google" {
			prefix = "Google"
		}
	}
	route := m.label()
	if !c.CloudMail {
		enc := strings.ToUpper(c.Security)
		if c.Security == "none" {
			enc = "No encryption"
		}
		route += " · " + c.Host + " · " + strconv.Itoa(c.Port) + " · " + enc
	}
	title := c.Name + " · " + m.sender
	if c.Name == m.sender {
		title = m.sender
	}
	m.summary(title, route)
	if c.CloudMail && c.Auth == "microsoft" {
		m.note("Microsoft sends from the account you choose in the browser. Check the sender on the test email before turning on alerts.")
	}
	var authLine *ui.Label
	if needsAuth {
		authLine = m.note("")
	}
	var opts [][2]string
	for _, t := range c.To {
		opts = append(opts, [2]string{t, t})
	}
	first := ""
	if len(c.To) > 0 {
		first = c.To[0]
	}
	recipient := m.choice("Send one test to", opts, first, func(string) {
		m.tested = false
		m.message("", false)
		m.refresh()
	})
	m.note("When on, this channel sends separate emails to " + strings.Join(c.To, ", ") + ".")
	rules := a.draft.Rules
	var picks []*ui.Checkbox
	if len(rules) > 0 {
		m.fields.Children = append(m.fields.Children, alSub("Rules for this channel"))
		anyOn := false
		for _, r := range rules {
			t := r.Name
			if !r.Enabled {
				t += " (off)"
			}
			cb := ui.NewCheckbox(t, false, nil)
			cb.FontSize = 11.48
			cb.Node.Disabled = !r.Enabled
			anyOn = anyOn || r.Enabled
			picks = append(picks, cb)
			m.fields.Children = append(m.fields.Children, cb)
		}
		if !anyOn {
			m.note("All rules are off. Keep this channel off and set up a rule in Alerts.")
		}
		if !a.draft.Enabled {
			m.note("Send alerts is off. Enable it in Alerts when the other channels are ready too.")
		}
	} else {
		m.note("Turning on creates the Failures, cutovers and tests rule for this channel and enables alerts.")
	}
	edit := m.button("Edit channel", false, true, func() { m.close() })
	copyB := m.button("Copy sign-in address", false, false, func() {
		if o := a.oauthOf(m.id); o != nil && o.State == "waiting" && o.URL != "" {
			ok := a.copyText(o.URL)
			m.message(map[bool]string{true: "Sign-in address copied.", false: "Could not copy the address."}[ok], !ok)
		}
	})
	var signin, send, activate *ui.Button
	signin = m.button("Sign in with "+prefix, true, false, func() {
		o := a.state.Alerts.OAuth
		waiting := o != nil && o.State == "waiting"
		if waiting && o.Channel != m.id {
			m.message("Finish the sign-in for the other channel first.", true)
			return
		}
		m.lock(true)
		path, body := "/api/alerts/oauth", any(map[string]any{"channel": m.id})
		if waiting {
			m.message("Stopping sign-in…", false)
			path, body = "/api/alerts/oauth/cancel", map[string]any{}
		} else {
			m.message("Opening sign-in…", false)
		}
		a.postAlerts(path, body, func(_ *AlView, err error) {
			m.lock(false)
			if err != nil {
				m.message(err.Error(), true)
			} else {
				m.message("", false)
			}
			m.refresh()
			go a.load()
		})
	})
	send = m.button("Send test", true, false, func() {
		if !m.ready || recipient.Value == "" {
			return
		}
		m.tested = false
		m.lock(true)
		m.message("Sending one test to "+recipient.Value+"…", false)
		a.postAlerts("/api/alerts/test", map[string]any{"channel": m.id, "recipient": recipient.Value}, func(v *AlView, err error) {
			if v != nil {
				a.state.Alerts = *v
			}
			m.tested = err == nil
			m.lock(false)
			if err != nil {
				m.message(err.Error(), true)
			} else {
				m.message("The mail service accepted the test. Check the inbox before turning on alerts.", false)
			}
			a.renderLive()
			m.refresh()
		})
	})
	activate = m.button("Turn on", true, false, func() {
		var selected []string
		for i, cb := range picks {
			if cb.Checked && !cb.Node.Disabled {
				selected = append(selected, rules[i].ID)
			}
		}
		if len(rules) > 0 && len(selected) == 0 {
			m.message("Select an active rule for this channel or keep the channel off.", true)
			return
		}
		next := a.draft.body()
		ch := next.channel(m.id)
		if ch == nil || !m.tested || !m.ready {
			return
		}
		ch.Enabled = true
		var rs []*AlRule
		for _, r := range next.Rules {
			x := *r
			if alHasStr(selected, r.ID) {
				x.Channels = append(append([]string(nil), r.Channels...), m.id)
			}
			rs = append(rs, &x)
		}
		next.Rules = rs
		if len(next.Rules) == 0 {
			next.Rules = []*AlRule{alFirstRule(m.id)}
			next.Enabled = true
		}
		m.save(next, m.close)
	})
	m.refresh = func() {
		if m.busy {
			return
		}
		saved := m.saved()
		o := a.oauthOf(m.id)
		waiting := o != nil && o.State == "waiting"
		m.ready = saved != nil && saved.Problem == "" && (!needsAuth || saved.Has["refreshToken"])
		edit.Disabled = waiting
		copyB.Hidden = !(waiting && o.URL != "")
		signin.Hidden = !needsAuth || m.ready
		signin.Text = "Sign in with " + prefix
		if waiting {
			signin.Text = "Stop sign-in"
		}
		if authLine != nil {
			switch {
			case m.ready:
				who := saved.OAuthUser
				if who == "" {
					who = prefix
				}
				authLine.Text = "Signed in with " + who + "."
			case waiting:
				authLine.Text = "Finish signing in with the sender account in your browser. " + o.Message
			case o != nil && o.State == "failed":
				authLine.Text = o.Message
			default:
				authLine.Text = "Sign in with the account that should send notifications."
			}
		}
		send.Hidden = !m.ready
		if m.tested {
			send.Kind = ui.BtnSecondary
		} else {
			send.Kind = ui.BtnPrimary
		}
		anyOn := false
		for _, r := range rules {
			anyOn = anyOn || r.Enabled
		}
		activate.Hidden = !m.tested || !m.ready || (len(rules) > 0 && !anyOn)
		for i, cb := range picks {
			cb.Node.Disabled = !rules[i].Enabled
		}
		m.relayout()
	}
	m.refresh()
	if a.x != nil {
		if needsAuth {
			a.x.Focus(signin)
		} else {
			a.x.Focus(recipient)
		}
	}
}
