package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAlertSetupIsolatesTheTestRecipient(t *testing.T) {
	for _, auth := range []string{alAuthNone, alAuthPassword} {
		t.Run(auth, func(t *testing.T) {
			implicit := auth == alAuthPassword
			f, sender, port := alStartFakeSMTP(t, implicit, "PLAIN", func(mech, body string) bool {
				return mech == "PLAIN" && body == "\x00login\x00example"
			})
			m, _ := alTestManager(t, sender)
			address := "test@example.com"
			c := alChannel{ID: "setup", Name: "Setup", Kind: alKindSMTP, Host: "mail.example.com",
				Port: port, Security: alSecStartTLS, Auth: auth, From: "alerts@example.com",
				To: []string{"group@example.com", address}}
			in := alChannelInput{alChannel: c}
			if implicit {
				in.Security, in.User = alSecTLS, "login"
				in.Secrets = map[string]string{"password": "example"}
			}
			if err := m.Save(alSettingsInput{Channels: []alChannelInput{in}}); err != nil {
				t.Fatal(err)
			}
			for _, invalid := range []string{"", "someone@example.com"} {
				if m.sendTestTo(c.ID, &invalid) == nil {
					t.Fatal("unexpected address accepted")
				}
			}
			if err := m.sendTestTo(c.ID, &address); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if !f.tlsUsed || len(f.rcpts) != 1 || !strings.Contains(f.rcpts[0], address) ||
				strings.Contains(f.data, c.To[0]) || (f.authed != "") != implicit {
				t.Fatalf("unexpected delivery to %v", f.rcpts)
			}
			v := m.View()
			if v.Settings.Enabled || v.Settings.Channels[0].Enabled || len(v.Settings.Channels[0].To) != 2 ||
				len(v.History) != 1 || !v.History[0].Test {
				t.Fatal("testing changed the channel or sent more than once")
			}
		})
	}
}

func TestAlertSetupBindsCredentialsToTheMailConnection(t *testing.T) {
	for k, edit := range map[string]func(*alChannel){
		"server":     func(c *alChannel) { c.Host = "other.example.com" },
		"account":    func(c *alChannel) { c.User = "second@example.com" },
		"port":       func(c *alChannel) { c.Port = 2525 },
		"encryption": func(c *alChannel) { c.Security = alSecTLS },
	} {
		t.Run(k, func(t *testing.T) {
			m, _ := alTestManager(t, &alFakeSender{})
			ch := alChannel{ID: "mail", Name: "Mail", Kind: alKindSMTP, Host: "mail.example.com",
				User: "sender@example.com", From: "sender@example.com", To: []string{"ops@example.com"}, Auth: alAuthPassword}
			save := func(pass string) alChannelView {
				t.Helper()
				in := alChannelInput{alChannel: ch, Secrets: map[string]string{"password": pass}}
				if err := m.Save(alSettingsInput{Channels: []alChannelInput{in}}); err != nil {
					t.Fatal(err)
				}
				return m.View().Settings.Channels[0]
			}
			save("example")
			ch.Host, ch.To = "MAIL.example.com", []string{"two@example.com"}
			if !save("").Has["password"] {
				t.Fatal("non-login edit lost password")
			}
			edit(&ch)
			if save("").Has["password"] {
				t.Fatal("different connection kept an old password")
			}
			ch.Host = "new.example.com"
			if !save("replacement").Has["password"] {
				t.Fatal("explicit replacement lost")
			}
		})
	}
}

func TestAlertSetupSeparatesWorkAndPersonalMailboxes(t *testing.T) {
	original := alMicrosoftID
	defer func() { alMicrosoftID = original }()
	alMicrosoftID = "example-client"
	m, _ := alTestManager(t, &alFakeSender{})
	in := alSettingsInput{Channels: []alChannelInput{{alChannel: alChannel{
		ID: "mail", Name: "Mail", Kind: alKindSMTP, CloudMail: true, Auth: alAuthMicrosoft,
		User: "mail@example.com", To: []string{"one@example.com"},
	}}}}
	save := func() alChannelView {
		t.Helper()
		if err := m.Save(in); err != nil {
			t.Fatal(err)
		}
		return m.View().Settings.Channels[0]
	}
	work := save()
	if work.Tenant != "organizations" || work.From != "" || work.User != "mail@example.com" {
		t.Fatal("incorrect work account or sign-in hint")
	}
	if err := m.SetOAuth(work.alChannel, "mock", "Microsoft 365"); err != nil {
		t.Fatal(err)
	}
	work = save()
	in.Channels[0].Tenant = "consumers"
	personal := save()
	if personal.Tenant != "consumers" || personal.Has["refreshToken"] || personal.OAuthUser != "" ||
		m.SetOAuth(work.alChannel, "stale", "previous") == nil {
		t.Fatal("work sign-in carried over to a personal mailbox")
	}
	p, _, err := personal.mailProvider(newAlNetSender("PC"), alSecrets{})
	if err != nil || !strings.Contains(p.AuthURL, "/consumers/") || p.Scope != "https://graph.microsoft.com/Mail.Send offline_access" {
		t.Fatal("incorrect personal sign-in", err)
	}
	if err := m.SetOAuth(personal.alChannel, "mock2", "Outlook.com"); err != nil {
		t.Fatal(err)
	}
	alMicrosoftID = ""
	if !save().Has["refreshToken"] {
		t.Fatal("build without sign-in cleared existing mail")
	}
	in.Channels[0].User = "other@example.com"
	if save().Has["refreshToken"] {
		t.Fatal("a different mailbox inherited a sign-in")
	}
}

func TestAlertSetupGoogleChecksTheSelectedMailbox(t *testing.T) {
	oldID, oldKey := alGoogleID, alGoogleDesktopKey
	defer func() { alGoogleID, alGoogleDesktopKey = oldID, oldKey }()
	alGoogleID, alGoogleDesktopKey = "desktop.apps.googleusercontent.com", "example"
	for _, address := range []string{"another@example.com", "Sender@example.com"} {
		t.Run(address, func(t *testing.T) {
			m, _ := alTestManager(t, &alFakeSender{})
			ch := alChannel{ID: "google", Kind: alKindSMTP, Name: "Mail", CloudMail: true, Auth: alAuthGoogle,
				User: "sender@example.com", To: []string{"test@example.com"}}
			if err := m.Save(alSettingsInput{Channels: []alChannelInput{{alChannel: ch}}}); err != nil {
				t.Fatal(err)
			}
			s := newAlNetSender("PC")
			s.HTTP = &http.Client{Transport: alCloudTransport(func(r *http.Request) (*http.Response, error) {
				var body string
				switch r.URL.Host {
				case "oauth2.googleapis.com":
					body = `{"access_token":"example","refresh_token":"sample","expires_in":3600}`
				case "openidconnect.googleapis.com":
					body = fmt.Sprintf(`{"email":%q,"email_verified":true}`, address)
				default:
					return nil, fmt.Errorf("unexpected provider request to %s", r.URL.Host)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			st, err := m.StartOAuth(ch.ID, s, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer m.CancelOAuth()
			u, err := url.Parse(st.URL)
			if err != nil || u.Query().Get("login_hint") != ch.User {
				t.Fatal("missing sender hint")
			}
			redirect := u.Query().Get("redirect_uri")
			if !strings.HasPrefix(redirect, "http://127.0.0.1:") {
				t.Fatal("expected loopback redirect")
			}
			res, err := http.Get(redirect + "?code=sample&state=" + url.QueryEscape(u.Query().Get("state")))
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			for end := time.Now().Add(5 * time.Second); m.OAuthStatus().State == "waiting" && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
			status, saved := m.OAuthStatus(), m.View().Settings.Channels[0]
			if strings.EqualFold(ch.User, address) {
				if status.State != "done" || !saved.Has["refreshToken"] || saved.OAuthUser != address {
					t.Fatal("expected the selected mailbox to be connected")
				}
			} else if status.State != "failed" || !strings.Contains(status.Message, "different mailbox") || saved.Has["refreshToken"] || saved.OAuthUser != "" {
				t.Fatal("expected a different mailbox to be rejected before saving")
			}
		})
	}
}
