package screens

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
)

// Alerts (rule 107): the page's #tabAlerts data. GET /api/alerts gives the
// settings (secrets never come back, only which are set), the event
// catalog, what was sent and the migration plans; Save sends the whole
// draft, with any secret typed (blank keeps the saved one).

// AlQuiet is a channel's quiet hours.
type AlQuiet struct {
	Enabled bool   `json:"enabled"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Days    []int  `json:"days"`
	Urgent  bool   `json:"urgent"`
}

// AlChannel is one channel as saved (alChannel).
type AlChannel struct {
	Company     string          `json:"company,omitempty"`
	LogoPath    string          `json:"logoPath,omitempty"`
	Accent      string          `json:"accent,omitempty"`
	LogoData    json.RawMessage `json:"logoData,omitempty"`
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	Enabled     bool            `json:"enabled"`
	Host        string          `json:"host,omitempty"`
	Port        int             `json:"port,omitempty"`
	Security    string          `json:"security,omitempty"`
	From        string          `json:"from,omitempty"`
	To          []string        `json:"to"`
	Auth        string          `json:"auth,omitempty"`
	User        string          `json:"user,omitempty"`
	Tenant      string          `json:"tenant,omitempty"`
	CloudMail   bool            `json:"cloudMail,omitempty"`
	ClientID    string          `json:"clientId,omitempty"`
	OAuthUser   string          `json:"oauthUser,omitempty"`
	OAuthAt     string          `json:"oauthAt,omitempty"`
	URLHint     string          `json:"urlHint,omitempty"`
	HeaderName  string          `json:"headerName,omitempty"`
	SNMPVersion string          `json:"snmpVersion,omitempty"`
	SNMPAuth    string          `json:"snmpAuth,omitempty"`
	SNMPPriv    string          `json:"snmpPriv,omitempty"`
	EngineID    string          `json:"engineId,omitempty"`
	Enterprise  string          `json:"enterprise,omitempty"`
	Quiet       AlQuiet         `json:"quiet"`
}

// AlChannelView is a saved channel with what the page may know about it.
type AlChannelView struct {
	AlChannel
	Has      map[string]bool `json:"has"`
	Problem  string          `json:"problem,omitempty"`
	Held     int             `json:"held"`
	QuietNow bool            `json:"quietNow"`
}

// AlRule is one rule: events, the channels they go to and a filter.
type AlRule struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Events   []string `json:"events"`
	Plans    []string `json:"plans"`
	Match    string   `json:"match"`
	Channels []string `json:"channels"`
}

// AlSettings is the saved settings (alView.settings).
type AlSettings struct {
	Enabled        bool            `json:"enabled"`
	Channels       []AlChannelView `json:"channels"`
	Rules          []AlRule        `json:"rules"`
	RepeatMinutes  int             `json:"repeatMinutes"`
	OfflineMinutes int             `json:"offlineMinutes"`
}

// AlHistory is one line of Sent recently.
type AlHistory struct {
	Time    string `json:"time"`
	Channel string `json:"channel"`
	Name    string `json:"name"`
	Subject string `json:"subject"`
	Count   int    `json:"count"`
	Result  string `json:"result"`
	Error   string `json:"error,omitempty"`
	Test    bool   `json:"test,omitempty"`
}

// AlOAuth is a browser sign-in in progress or just ended.
type AlOAuth struct {
	Channel string `json:"channel"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	URL     string `json:"url,omitempty"`
}

// AlView is /api/alerts' "alerts".
type AlView struct {
	Accents       []map[string]string `json:"accents"`
	MailProviders map[string]bool     `json:"mailProviders"`
	Settings      AlSettings          `json:"settings"`
	Events        []struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		Desc     string `json:"desc"`
		Severity string `json:"severity"`
	} `json:"events"`
	History   []AlHistory `json:"history"`
	Queued    int         `json:"queued"`
	OAuth     *AlOAuth    `json:"oauth,omitempty"`
	Warning   string      `json:"warning,omitempty"`
	LoadError string      `json:"loadError,omitempty"`
}

// AlState is the whole GET /api/alerts answer.
type AlState struct {
	Alerts   AlView                      `json:"alerts"`
	Plans    []struct{ ID, Name string } `json:"plans"`
	Computer string                      `json:"computer"`
	Redirect map[string]string           `json:"redirect"`
}

// alDraftChannel is a channel being edited: the saved fields plus the
// secrets typed and the ones to clear.
type alDraftChannel struct {
	AlChannel
	ReloadLogo bool              `json:"reloadLogo,omitempty"`
	Secrets    map[string]string `json:"secrets"`
	Clear      []string          `json:"clear"`
}

// alDraft is the settings being edited; it marshals as /api/alerts/save's body.
type alDraft struct {
	Enabled        bool              `json:"enabled"`
	RepeatMinutes  int               `json:"repeatMinutes"`
	OfflineMinutes int               `json:"offlineMinutes"`
	Channels       []*alDraftChannel `json:"channels"`
	Rules          []*AlRule         `json:"rules"`
}

// alKindName is alKindName.
var alKindName = map[string]string{"smtp": "E-mail", "teams": "Microsoft Teams", "slack": "Slack", "webhook": "Webhook (JSON)", "snmp": "SNMP traps"}

func alKind(k string) string {
	if n := alKindName[k]; n != "" {
		return n
	}
	return k
}

// alProvider is one of the page's local SMTP suggestions (alProviders).
type alProvider struct {
	key, label, host string
	port             int
	auth             string
	domains          []string
	help             string
}

// alProviders is alProviders in the page's order. Local suggestions only:
// a server is never derived from an unknown domain.
var alProviders = []alProvider{
	{"gmail", "Gmail with app password", "smtp.gmail.com", 587, "password", []string{"gmail.com", "googlemail.com"}, "Use a Google app password from an account with 2-Step Verification. Google may restrict app passwords."},
	{"yahoo", "Yahoo Mail", "smtp.mail.yahoo.com", 465, "password", []string{"yahoo.com", "ymail.com", "rocketmail.com"}, "Generate an app password in Yahoo Account Security."},
	{"icloud", "iCloud Mail", "smtp.mail.me.com", 587, "password", []string{"icloud.com", "me.com", "mac.com"}, "Use your full iCloud Mail address and an app-specific password from your Apple Account."},
	{"fastmail", "Fastmail", "smtp.fastmail.com", 465, "password", []string{"fastmail.com", "fastmail.fm"}, "Use your Fastmail username and a Fastmail app password for mail."},
	{"smtp2go", "SMTP2GO", "mail.smtp2go.com", 465, "password", nil, "Use an SMTP user from your SMTP2GO account and a verified sender address."},
	{"brevo", "Brevo", "smtp-relay.brevo.com", 465, "password", nil, "Use your Brevo SMTP login, SMTP key and a verified sender address."},
	{"m365", "Microsoft 365 SMTP", "smtp.office365.com", 587, "microsoft", nil, "This mailbox must allow authenticated SMTP. Your desktop app registration needs delegated SMTP.Send and the redirect address http://localhost."},
	{"outlook", "Outlook.com SMTP", "smtp-mail.outlook.com", 587, "microsoft", []string{"outlook.com", "hotmail.com", "live.com", "msn.com"}, "Use a desktop registration that supports personal Microsoft accounts, delegated SMTP.Send and the redirect address http://localhost."},
}

func alProviderByKey(k string) *alProvider {
	for i := range alProviders {
		if alProviders[i].key == k {
			return &alProviders[i]
		}
	}
	return nil
}

// alSuggestedService is alSuggestedService: the setup's service for a
// sender address, from the known consumer domains only.
func alSuggestedService(address string, available map[string]bool) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(address)), "@")
	if len(parts) != 2 || parts[0] == "" {
		return ""
	}
	key := ""
	for _, p := range alProviders {
		for _, d := range p.domains {
			if d == parts[1] && key == "" {
				key = p.key
			}
		}
	}
	if key == "gmail" && available["gmail"] {
		return "google"
	}
	if key == "outlook" && available["m365"] {
		return "personal"
	}
	if key == "" {
		return ""
	}
	return "smtp-" + key
}

// alProviderOf is the preset a channel's server matches ("other" for none).
func alProviderOf(c *alDraftChannel) string {
	host := strings.ToLower(c.Host)
	for _, p := range alProviders {
		if p.host == host {
			return p.key
		}
	}
	return "other"
}

// alMailService is the Mail service choice a channel shows.
func alMailService(c *AlChannel) string {
	if !c.CloudMail {
		return "other"
	}
	if c.Auth == "google" {
		return "gmail"
	}
	if c.Tenant == "consumers" {
		return "personal"
	}
	return "m365"
}

// alResetLogin forgets the channel's sign-in: a changed server or account
// must never reuse the old password or token.
func (a *Alerts) alResetLogin(c *alDraftChannel) {
	c.Secrets = map[string]string{}
	c.Clear = []string{"password", "clientSecret", "refreshToken"}
	c.OAuthUser, c.OAuthAt = "", ""
	delete(a.chMsg, c.ID)
}

// alUsePreset fills a channel from a preset.
func (a *Alerts) alUsePreset(c *alDraftChannel, key string) {
	p := alProviderByKey(key)
	c.Host, c.Port, c.Auth = "", 587, "none"
	if p != nil {
		c.Host, c.Port, c.Auth = p.host, p.port, p.auth
	}
	c.Security = "starttls"
	if c.Port == 465 {
		c.Security = "tls"
	}
	c.Tenant = ""
	if key == "outlook" {
		c.Tenant = "consumers"
	} else if c.Auth == "microsoft" {
		c.Tenant = "organizations"
	}
	c.ClientID, c.User = "", ""
	if p != nil && key != "smtp2go" && key != "brevo" {
		c.User = c.From
	}
	a.alResetLogin(c)
}

var alDayNames = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// alDefaultEvents are the events a new rule starts with.
var alDefaultEvents = []string{"jobfailed", "rpo", "cutoverdone", "cutoverfailed", "testready", "verifyfailed", "agentoffline"}

func alNewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// alFirstRule is the rule a first channel gets.
func alFirstRule(id string) *AlRule {
	return &AlRule{ID: alNewID(), Name: "Failures, cutovers and tests", Enabled: true, Events: append([]string(nil), alDefaultEvents...), Channels: []string{id}, Plans: []string{}}
}

// alTakeDraft copies the saved settings into a new draft.
func alTakeDraft(s *AlSettings) *alDraft {
	d := &alDraft{}
	if s == nil {
		return d
	}
	d.Enabled, d.RepeatMinutes, d.OfflineMinutes = s.Enabled, s.RepeatMinutes, s.OfflineMinutes
	raw, _ := json.Marshal(s)
	var cp AlSettings
	_ = json.Unmarshal(raw, &cp)
	for _, v := range cp.Channels {
		c := &alDraftChannel{AlChannel: v.AlChannel, Secrets: map[string]string{}, Clear: []string{}}
		if c.To == nil {
			c.To = []string{}
		}
		if c.Quiet.Start == "" && c.Quiet.End == "" && !c.Quiet.Enabled {
			c.Quiet = AlQuiet{Start: "22:00", End: "07:00", Urgent: true}
		}
		if c.Quiet.Days == nil {
			c.Quiet.Days = []int{}
		}
		d.Channels = append(d.Channels, c)
	}
	for i := range cp.Rules {
		r := cp.Rules[i]
		for _, l := range []*[]string{&r.Events, &r.Channels, &r.Plans} {
			if *l == nil {
				*l = []string{}
			}
		}
		d.Rules = append(d.Rules, &r)
	}
	return d
}

// body is alBody: the draft as /api/alerts/save takes it, with only the
// secrets typed.
func (d *alDraft) body() *alDraft {
	out := *d
	out.Channels = nil
	for _, c := range d.Channels {
		x := *c
		x.Secrets = map[string]string{}
		for k, v := range c.Secrets {
			if v != "" {
				x.Secrets[k] = v
			}
		}
		out.Channels = append(out.Channels, &x)
	}
	if out.Channels == nil {
		out.Channels = []*alDraftChannel{}
	}
	if out.Rules == nil {
		out.Rules = []*AlRule{}
	}
	return &out
}

func (d *alDraft) channel(id string) *alDraftChannel {
	for _, c := range d.Channels {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (d *alDraft) rule(id string) *AlRule {
	for _, r := range d.Rules {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func alHasStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func alToggle(list []string, s string, on bool) []string {
	out := []string{}
	for _, x := range list {
		if x != s {
			out = append(out, x)
		}
	}
	if on {
		out = append(out, s)
	}
	return out
}

func alSplitAddrs(v string) []string {
	out := []string{}
	for _, p := range regexp.MustCompile(`[,;]`).Split(v, -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

var alAddrOK = regexp.MustCompile(`^[^@\s<>]+@[^@\s<>]+$`)
