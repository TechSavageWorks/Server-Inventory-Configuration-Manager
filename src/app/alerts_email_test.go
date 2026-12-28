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
	if m.Header.Get("Subject") != "Server Inventory and Migration Manager: notification test - OPS01" || m.Header.Get("Message-ID") == "" || m.Header.Get("From") != "Server Inventory and Migration Manager <sender@example.com>" {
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
	for _, want := range []string{"cid:simm-logo@simm.local", "Ops &amp; Co", "#6B46C1", "width=\"108\""} {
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

// Observe and Tick are called by the Windows watcher. Only the provider
// network is replaced here. No manual test message is involved.
func TestAlertAutomaticBrandedDelivery(t *testing.T) {
	oldID, oldKey, oldMS := alGoogleID, alGoogleDesktopKey, alMicrosoftID
	defer func() { alGoogleID, alGoogleDesktopKey, alMicrosoftID = oldID, oldKey, oldMS }()
	alGoogleID, alGoogleDesktopKey, alMicrosoftID = "fixture.apps.googleusercontent.com", "fixture", "desktop"
	for _, auth := range []string{alAuthGoogle, alAuthMicrosoft} {
		t.Run(auth, func(t *testing.T) {
			s := newAlNetSender("MONITOR")
			m, now := alTestManager(t, s)
			c := alChannel{ID: "ops", Name: "Operations", Kind: alKindSMTP, Enabled: true, Auth: auth, CloudMail: true, To: []string{"ops@example.com"}, Company: "North & West", Quiet: alQuiet{Enabled: true, Start: "22:00", End: "07:00"}}
			if err := m.Save(alSettingsInput{Enabled: true, Channels: []alChannelInput{{alChannel: c}}, Rules: []alRule{{Name: "Failures", Enabled: true, Events: []string{alJobFailed}, Channels: []string{c.ID}}}}); err != nil {
				t.Fatal(err)
			}
			c = m.View().Settings.Channels[0].alChannel
			if err := m.SetOAuth(c, "fixture-refresh", "sender@example.com"); err != nil {
				t.Fatal(err)
			}
			s.tokens[c.ID] = alToken{Access: "fixture", Refresh: "fixture-refresh", Expiry: time.Now().Add(time.Hour)}
			var bodies []string
			s.HTTP.Transport = alCloudTransport(func(req *http.Request) (*http.Response, error) {
				var html string
				if auth == alAuthGoogle {
					var env struct{ Raw string }
					if err := json.NewDecoder(req.Body).Decode(&env); err != nil {
						t.Fatal(err)
					}
					raw, err := base64.RawURLEncoding.DecodeString(env.Raw)
					if err != nil {
						t.Fatal(err)
					}
					msg, err := mail.ReadMessage(bytes.NewReader(raw))
					if err != nil {
						t.Fatal(err)
					}
					_, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
					r := multipart.NewReader(msg.Body, params["boundary"])
					if _, err = r.NextPart(); err != nil {
						t.Fatal(err)
					}
					part, err := r.NextPart()
					if err != nil {
						t.Fatal(err)
					}
					b, err := io.ReadAll(part)
					if err != nil {
						t.Fatal(err)
					}
					html = string(b)
				} else {
					var env struct {
						Message struct{ Body struct{ Content string } }
					}
					if err := json.NewDecoder(req.Body).Decode(&env); err != nil {
						t.Fatal(err)
					}
					html = env.Message.Body.Content
				}
				if !strings.Contains(html, "North &amp; West") || strings.Contains(html, "DELIVERY TEST") || !strings.Contains(html, "MONITOR") {
					t.Fatal("incorrect automatic alert content")
				}
				bodies = append(bodies, html)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			rows := []asRow{{Key: "job:a", Kind: asKindJob, Name: "FS01", State: asInSync}}
			m.Observe(rows)
			m.Tick()
			if len(bodies) != 0 {
				t.Fatal("initial state sent")
			}
			rows[0].State = asFailed
			rows[0].Reason = "Volume full"
			m.Observe(rows)
			m.Tick()
			if len(bodies) != 1 || !strings.Contains(bodies[0], "FS01") || !strings.Contains(bodies[0], "Volume full") {
				t.Fatal("job failure missing", len(bodies), m.View().History)
			}
			*now = time.Date(2026, 11, 30, 23, 0, 0, 0, time.Local)
			rows = append(rows, asRow{Key: "job:b", Kind: asKindJob, Name: "FS02", State: asFailed}, asRow{Key: "job:c", Kind: asKindJob, Name: "FS03", State: asFailed})
			m.Observe(rows)
			m.Tick()
			if len(bodies) != 1 || m.View().Settings.Channels[0].Held != 2 {
				t.Fatal("quiet hours")
			}
			*now = now.Add(9 * time.Hour)
			m.Tick()
			m.Tick()
			if len(bodies) != 2 || !strings.Contains(bodies[1], "FS02") || !strings.Contains(bodies[1], "FS03") || !strings.Contains(bodies[1], "2 alerts") {
				t.Fatal("digest missing or repeated", len(bodies))
			}
		})
	}
}
