package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type alCloudTransport func(*http.Request) (*http.Response, error)

func (f alCloudTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAlertCloudMail(t *testing.T) {
	oldMS, oldGoogle, oldKey := alMicrosoftID, alGoogleID, alGoogleDesktopKey
	defer func() { alMicrosoftID, alGoogleID, alGoogleDesktopKey = oldMS, oldGoogle, oldKey }()
	alMicrosoftID, alGoogleID, alGoogleDesktopKey = "", "", ""
	m, _ := alTestManager(t, &alFakeSender{})
	in := alSettingsInput{Channels: []alChannelInput{{alChannel: alChannel{ID: "test", Name: "Mail", Kind: alKindSMTP, CloudMail: true, Auth: alAuthMicrosoft, Enabled: true}}}}
	if m.Save(in) == nil {
		t.Fatal("missing registration accepted")
	}
	alMicrosoftID, alGoogleID, alGoogleDesktopKey = "desktop", "desktop.apps.googleusercontent.com", "desktop-key"
	s := newAlNetSender("PC")
	for _, auth := range []string{alAuthMicrosoft, alAuthGoogle} {
		in.Channels[0].Auth = auth
		if err := m.Save(in); err != nil {
			t.Fatal(err)
		}
		c := m.View().Settings.Channels[0].alChannel
		if c.ClientID != alCloudID(auth) || c.OAuthUser != "" || alChannelProblem(c, alSecrets{}) == "" {
			t.Fatal("incorrect provider state")
		}
		p, _, err := c.mailProvider(s, alSecrets{})
		if err != nil || !strings.Contains(p.Scope, map[string]string{alAuthMicrosoft: "Mail.Send", alAuthGoogle: "gmail.send"}[auth]) {
			t.Fatal(p, err)
		}
		if err = m.SetOAuth(c, "refresh", "sender@example.com"); err != nil {
			t.Fatal(err)
		}
		in.Channels[0].To = []string{"ops@example.com"}
		if err = m.Save(in); err != nil {
			t.Fatal(err)
		}
		c = m.View().Settings.Channels[0].alChannel
		if c.OAuthUser != "sender@example.com" {
			t.Fatal("recipient edit lost account")
		}
		s.tokens[c.ID] = alToken{Access: "test-access", Refresh: "refresh", Expiry: time.Now().Add(time.Hour)}
		status := 202
		s.HTTP.Transport = alCloudTransport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "Bearer test-access" {
				t.Fatal("missing access token")
			}
			if r.URL.Host == "openidconnect.googleapis.com" {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"email":"sender@example.com","email_verified":true}`))}, nil
			}
			b, _ := io.ReadAll(r.Body)
			if auth == alAuthGoogle {
				if r.URL.String() != "https://gmail.googleapis.com/gmail/v1/users/me/messages/send" {
					t.Fatal(r.URL)
				}
				var envelope struct{ Raw string }
				if json.Unmarshal(b, &envelope) != nil {
					t.Fatal("bad envelope")
				}
				b, _ = base64.RawURLEncoding.DecodeString(envelope.Raw)
				if !strings.Contains(string(b), "sender@example.com") {
					t.Fatal("missing sender")
				}
			} else if r.URL.String() != "https://graph.microsoft.com/v1.0/me/sendMail" || !strings.Contains(string(b), "toRecipients") {
				t.Fatal("bad graph request")
			}
			if r.Method != "POST" || !strings.Contains(string(b), "ops@example.com") {
				t.Fatal("bad request")
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("private"))}, nil
		})
		if auth == alAuthGoogle {
			status = 200
			if addr, err := alGoogleAddress(context.Background(), s.HTTP, "test-access"); err != nil || addr != c.OAuthUser {
				t.Fatal(addr, err)
			}
		}
		if _, err = s.Send(c, alSecrets{RefreshToken: "refresh"}, []alEvent{{Title: "Test"}}); err != nil {
			t.Fatal(err)
		}
		status = 403
		if _, err = s.Send(c, alSecrets{RefreshToken: "refresh"}, []alEvent{{Title: "Test"}}); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
}
