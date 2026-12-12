package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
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
		c.LogoData = alTestLogo(t)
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
			if auth == alAuthMicrosoft && (!bytes.Contains(b, []byte("simm-logo@simm.local")) || !bytes.Contains(b, []byte(base64.StdEncoding.EncodeToString(c.LogoData)))) {
				t.Fatal("missing inline Graph logo")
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

func alTestLogo(t *testing.T) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 500, 100))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestAlertBrand(t *testing.T) {
	data := alTestLogo(t)
	c := alChannel{Kind: alKindSMTP, Company: "Ops & Co", Accent: "purple", From: "ops@example.com", To: []string{"a@example.com"}, LogoData: data}
	if path := filepath.Join(t.TempDir(), "client.png"); srFullPath(path) {
		c.LogoPath = path
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := alSetBrand(&c, alChannel{}, false); err != nil {
			t.Fatal(err)
		}
		old := c
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := alSetBrand(&c, old, false); err != nil || !bytes.Equal(c.LogoData, old.LogoData) {
			t.Fatal("snapshot lost", err)
		}
	}
	raw := alMailMessage(c, []alEvent{{Kind: alTestSend, Time: time.Now()}}, "OPS", time.Now())
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	r := multipart.NewReader(msg.Body, params["boundary"])
	plain, err := r.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(plain)
	if !bytes.Contains(text, []byte("Ops & Co")) {
		t.Fatal("missing plain text company")
	}
	rel, err := r.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	typ, params, _ := mime.ParseMediaType(rel.Header.Get("Content-Type"))
	if typ != "multipart/related" {
		t.Fatal(typ)
	}
	inner := multipart.NewReader(rel, params["boundary"])
	html, err := inner.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(html)
	for _, want := range []string{"cid:simm-logo@simm.local", "Ops &amp; Co", "#6B46C1", "width=\"184\""} {
		if !bytes.Contains(body, []byte(want)) {
			t.Fatal("missing", want)
		}
	}
	img, err := inner.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	logo, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, img))
	if err != nil || !bytes.Equal(logo, c.LogoData) || img.Header.Get("Content-ID") != "<simm-logo@simm.local>" || bytes.Contains(raw, []byte("client.png")) {
		t.Fatal("invalid inline logo", err)
	}
	c.LogoPath = ""
	if err := alSetBrand(&c, c, false); err != nil || len(c.LogoData) > 0 {
		t.Fatal("logo was not cleared")
	}
}
