package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestAlertEmailAlternatives(t *testing.T) {
	now := time.Now()
	c := alChannel{From: "sender@example.com", To: []string{"one@example.com"}}
	ev := []alEvent{{Kind: alTestSend, Name: "Alert channel Ops & <night>", Time: now}}
	raw := alMailMessage(c, ev, "OPS01", now)
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if m.Header.Get("Subject") != "SIMM notification test - OPS01" || m.Header.Get("Message-ID") == "" || m.Header.Get("From") != "SIMM Notifications <sender@example.com>" {
		t.Fatal(m.Header)
	}
	mt, p, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatal(mt, err)
	}
	r := multipart.NewReader(m.Body, p["boundary"])
	for _, typ := range []string{"text/plain", "text/html"} {
		part, err := r.NextPart()
		if err != nil || !strings.HasPrefix(part.Header.Get("Content-Type"), typ) {
			t.Fatal(typ, err)
		}
		b, err := io.ReadAll(part)
		want := "Ops & <night>"
		if typ == "text/html" {
			want = "Ops &amp; &lt;night&gt;"
		}
		if err != nil || !strings.Contains(string(b), want) || !strings.Contains(string(b), "OPS01") || bytes.Contains(b, []byte("ZgotmplZ")) {
			t.Fatal(typ, string(b))
		}
	}
	if _, err := r.NextPart(); err != io.EOF {
		t.Fatal(err)
	}
	c.To = append(c.To, "bad@example.com\r\nBcc: bad@example.com")
	if alMailMessage(c, ev, "", now) != nil {
		t.Fatal("multiple addresses in one message")
	}
	if _, err := newAlNetSender("OPS01").Send(alChannel{Kind: alKindSMTP, From: c.From, To: c.To}, alSecrets{}, ev); err == nil || !strings.Contains(err.Error(), "Invalid recipient") {
		t.Fatal(err)
	}
}

func TestAlertEmailPrivateRetry(t *testing.T) {
	for _, auth := range []string{alAuthGoogle, alAuthMicrosoft} {
		s := newAlNetSender("OPS01")
		m, now := alTestManager(t, s)
		c := alChannel{ID: "ops", Kind: alKindSMTP, Enabled: true, CloudMail: true, Auth: auth, OAuthUser: "sender@example.com", To: []string{"one@example.com", "two@example.com", "ONE@example.com"}}
		m.settings.Channels = []alChannel{c}
		if err := m.SetOAuth(c, "refresh", c.OAuthUser); err != nil {
			t.Fatal(err)
		}
		s.tokens[c.ID] = alToken{Access: "fixture", Refresh: "refresh", Expiry: time.Now().Add(time.Hour)}
		var sent []string
		s.HTTP.Transport = alCloudTransport(func(req *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(req.Body)
			if auth == alAuthGoogle {
				var envelope struct{ Raw string }
				if json.Unmarshal(b, &envelope) != nil {
					t.Fatal("invalid envelope")
				}
				b, _ = base64.RawURLEncoding.DecodeString(envelope.Raw)
			} else if !bytes.Contains(b, []byte("\"contentType\":\"HTML\"")) {
				t.Fatal("missing HTML")
			}
			one, two := strings.Contains(string(b), "one@example.com"), strings.Contains(string(b), "two@example.com")
			if one == two || !strings.Contains(string(b), "OPS01") {
				t.Fatal("incorrect recipient or subject")
			}
			status := 200
			if one {
				sent = append(sent, "one")
			} else {
				sent = append(sent, "two")
				if len(sent) == 2 {
					status = 503
				}
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		m.deliver(alDelivery{Channel: c.ID, Events: []alEvent{{Title: "Job failed", Severity: "error", Time: *now}}})
		if len(m.store.Queue) != 1 || strings.Join(m.store.Queue[0].Pending, ",") != "two@example.com" {
			t.Fatal(m.store.Queue)
		}
		m.deliver(m.store.Queue[0])
		if strings.Join(sent, ",") != "one,two,two" {
			t.Fatal(sent)
		}
	}
}
