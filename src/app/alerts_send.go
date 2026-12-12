package main

// Alerts (rule 107): sending. E-mail goes over SMTP with STARTTLS, TLS or
// (for an internal relay without sign-in) plain, signing in with a password
// (PLAIN or LOGIN) or OAuth (XOAUTH2) for Microsoft 365 and Gmail. Webhooks
// are one HTTPS POST of JSON: an Adaptive Card for Teams, Block Kit for Slack
// or the application's own body, optionally with a header and an HMAC-SHA256
// signature. Nothing here logs or returns a secret.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/smtp"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	alSendTimeout  = 60 * time.Second
	alOAuthTimeout = 5 * time.Minute
)

// alOAuthProvider names one sign-in service's endpoints.
type alOAuthProvider struct {
	AuthURL  string
	TokenURL string
	Scope    string
	// Redirect host: Microsoft registers http://localhost, Google accepts
	// the loopback address.
	RedirectHost string
}

func alOAuthEndpoints(auth, tenant string) (alOAuthProvider, error) {
	switch auth {
	case alAuthMicrosoft:
		if tenant == "" {
			tenant = "organizations"
		}
		if !alTenantPattern.MatchString(tenant) {
			return alOAuthProvider{}, errors.New("The tenant is not valid.")
		}
		base := "https://login.microsoftonline.com/" + url.PathEscape(tenant) + "/oauth2/v2.0/"
		return alOAuthProvider{AuthURL: base + "authorize", TokenURL: base + "token", Scope: "https://outlook.office.com/SMTP.Send offline_access", RedirectHost: "localhost"}, nil
	case alAuthGoogle:
		return alOAuthProvider{AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token", Scope: "https://mail.google.com/", RedirectHost: "127.0.0.1"}, nil
	}
	return alOAuthProvider{}, errors.New("This channel does not sign in with OAuth.")
}

// alRedirectURI is what the operator registers in the app registration.
func alRedirectURI(auth string) string {
	if auth == alAuthMicrosoft {
		return "http://localhost"
	}
	return "http://127.0.0.1"
}

type alPKCE struct{ Verifier, Challenge string }

func alNewPKCE() alPKCE {
	var b [32]byte
	_, _ = rand.Read(b[:])
	v := base64.RawURLEncoding.EncodeToString(b[:])
	sum := sha256.Sum256([]byte(v))
	return alPKCE{Verifier: v, Challenge: base64.RawURLEncoding.EncodeToString(sum[:])}
}

func alAuthorizeURL(p alOAuthProvider, clientID, redirect, state, challenge, loginHint string) string {
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirect)
	q.Set("scope", p.Scope)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if strings.Contains(p.AuthURL, "google") {
		q.Set("access_type", "offline")
		q.Set("prompt", "consent")
	} else {
		q.Set("prompt", "select_account")
	}
	if loginHint != "" {
		q.Set("login_hint", loginHint)
	}
	return p.AuthURL + "?" + q.Encode()
}

type alToken struct {
	Access  string
	Refresh string
	Expiry  time.Time
}

// alTokenRequest posts a token request and never puts the response body
// (which may hold a token) in an error.
func alTokenRequest(ctx context.Context, client *http.Client, tokenURL string, form url.Values) (alToken, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return alToken{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return alToken{}, fmt.Errorf("the sign-in service did not answer: %v", alScrubError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var body struct {
		Access    string `json:"access_token"`
		Refresh   string `json:"refresh_token"`
		ExpiresIn int    `json:"expires_in"`
		Error     string `json:"error"`
		Desc      string `json:"error_description"`
	}
	_ = json.Unmarshal(raw, &body)
	if resp.StatusCode != http.StatusOK || body.Access == "" {
		msg := body.Error
		if body.Desc != "" {
			msg += ": " + strings.SplitN(body.Desc, "\r\n", 2)[0]
		}
		if msg == "" {
			msg = resp.Status
		}
		return alToken{}, fmt.Errorf("the sign-in service refused: %s", alCleanText(msg, 300))
	}
	t := alToken{Access: body.Access, Refresh: body.Refresh}
	if body.ExpiresIn > 0 {
		t.Expiry = time.Now().Add(time.Duration(body.ExpiresIn) * time.Second)
	} else {
		t.Expiry = time.Now().Add(30 * time.Minute)
	}
	return t, nil
}

func alExchangeCode(ctx context.Context, client *http.Client, p alOAuthProvider, clientID, clientSecret, code, redirect, verifier string) (alToken, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier}, "scope": {p.Scope}}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	return alTokenRequest(ctx, client, p.TokenURL, form)
}

func alRefresh(ctx context.Context, client *http.Client, p alOAuthProvider, clientID, clientSecret, refresh string) (alToken, error) {
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {refresh}, "scope": {p.Scope}}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	return alTokenRequest(ctx, client, p.TokenURL, form)
}

// alScrubError removes the query string from URL errors (webhook URLs hold
// their token there and in the path).
func alScrubError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return alCleanText(ue.Err.Error(), 300)
	}
	return alCleanText(err.Error(), 300)
}

// Mail.

func alHeaderText(s string) string {
	s = alCleanText(s, 300)
	for _, r := range s {
		if r > 127 {
			return mime.QEncoding.Encode("utf-8", s)
		}
	}
	return s
}

func alMessageID(from string) string {
	domain := "localhost"
	if i := strings.LastIndex(from, "@"); i >= 0 {
		domain = from[i+1:]
	}
	return "<" + alNewID() + alNewID() + "@" + domain + ">"
}

type alMailFailure struct {
	pending []string
	cause   error
	total   int
}

func (e *alMailFailure) Error() string {
	if e.total == 1 {
		return e.cause.Error()
	}
	return fmt.Sprintf("Delivery unconfirmed for %d of %d recipients. %s", len(e.pending), e.total, e.cause)
}

func (s *alNetSender) sendIndividually(ctx context.Context, c alChannel, sec alSecrets, events []alEvent) (alSecrets, error) {
	if len(c.To) == 0 || len(c.To) > alMaxRecipients || (!c.CloudMail && !alValidAddress(c.From)) {
		return sec, errors.New("Check the mail sender and recipients.")
	}
	addresses := map[string]bool{}
	for _, to := range c.To {
		if !alValidAddress(to) {
			return sec, errors.New("Invalid recipient address.")
		}
		addresses[strings.ToLower(to)] = true
	}
	failure := &alMailFailure{total: len(addresses)}
	for _, to := range c.To {
		key := strings.ToLower(to)
		if !addresses[key] {
			continue
		}
		delete(addresses, key)
		single := c
		single.To = []string{to}
		err := ctx.Err()
		if err == nil {
			sec, err = s.sendMail(ctx, single, sec, events)
		}
		if err != nil {
			failure.pending = append(failure.pending, to)
			if failure.cause == nil {
				failure.cause = err
			}
		}
	}
	if failure.cause != nil {
		return sec, failure
	}
	return sec, nil
}

func alMailMessage(c alChannel, events []alEvent, computer string, now time.Time) []byte {
	if len(c.To) != 1 || !alValidAddress(c.To[0]) || !alValidAddress(c.From) {
		return nil
	}
	v := alEmailContent(events, computer)
	v.applyBrand(c)
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	b.WriteString("From: SIMM Notifications <" + c.From + ">\r\n")
	b.WriteString("To: " + c.To[0] + "\r\n")
	b.WriteString("Subject: " + alHeaderText(v.Subject) + "\r\n")
	b.WriteString("Date: " + now.Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: " + alMessageID(c.From) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/alternative;\r\n boundary=\"" + m.Boundary() + "\"\r\n")
	b.WriteString("Auto-Submitted: auto-generated\r\nX-Auto-Response-Suppress: All\r\n\r\n")
	alTextPart(m, "text/plain", v.plain())
	if v.LogoType != "" {
		alRelated(m, v.html(), v, c.LogoData)
	} else {
		alTextPart(m, "text/html", v.html())
	}
	_ = m.Close()
	return b.Bytes()
}

func alTextPart(m *multipart.Writer, typ, content string) {
	out, _ := m.CreatePart(textproto.MIMEHeader{"Content-Type": {typ + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
	w := quotedprintable.NewWriter(out)
	_, _ = w.Write([]byte(content))
	_ = w.Close()
}

type alLoginAuth struct{ user, password string }

func (a alLoginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("the password is only sent over an encrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a alLoginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(string(fromServer))
	switch {
	case strings.Contains(prompt, "user"):
		return []byte(a.user), nil
	case strings.Contains(prompt, "pass"):
		return []byte(a.password), nil
	}
	return nil, errors.New("the mail server asked for something other than a user name and password")
}

type alXOAuth2 struct{ user, token string }

func (a alXOAuth2) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("the sign-in is only sent over an encrypted connection")
	}
	return "XOAUTH2", []byte("user=" + a.user + "\x01auth=Bearer " + a.token + "\x01\x01"), nil
}

func (a alXOAuth2) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		// The server sent an error as a challenge; an empty answer ends it.
		return []byte{}, nil
	}
	return nil, nil
}

// alNetSender is the sender used by the application.
type alNetSender struct {
	Computer string
	HTTP     *http.Client
	// Dial opens the TCP connection to a mail server; TLSConfig gives the
	// TLS settings for a host. Tests replace both.
	Dial      func(ctx context.Context, address string) (net.Conn, error)
	TLSConfig func(host string) *tls.Config
	// Endpoints gives a channel's OAuth endpoints (tests replace it).
	Endpoints func(auth, tenant string) (alOAuthProvider, error)
	mu        sync.Mutex
	tokens    map[string]alToken
}

func newAlNetSender(computer string) *alNetSender {
	s := &alNetSender{Computer: computer, tokens: map[string]alToken{}, Endpoints: alOAuthEndpoints}
	s.HTTP = &http.Client{Timeout: alSendTimeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Host != via[0].URL.Host || req.URL.Scheme != "https" {
			return errors.New("the webhook redirected to another address")
		}
		return nil
	}}
	s.Dial = func(ctx context.Context, address string) (net.Conn, error) {
		d := net.Dialer{Timeout: 20 * time.Second}
		return d.DialContext(ctx, "tcp", address)
	}
	s.TLSConfig = func(host string) *tls.Config { return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12} }
	return s
}

func (s *alNetSender) Send(c alChannel, sec alSecrets, events []alEvent) (alSecrets, error) {
	ctx, cancel := context.WithTimeout(context.Background(), alSendTimeout)
	defer cancel()
	switch c.Kind {
	case alKindSMTP:
		return s.sendIndividually(ctx, c, sec, events)
	case alKindTeams:
		return sec, s.post(ctx, c, sec, alTeamsPayload(events, s.Computer))
	case alKindSlack:
		return sec, s.post(ctx, c, sec, alSlackPayload(events, s.Computer))
	case alKindWebhook:
		return sec, s.post(ctx, c, sec, alWebhookPayload(events, s.Computer))
	case alKindSNMP:
		return sec, s.sendSNMP(ctx, c, sec, events)
	}
	return sec, errors.New("unknown channel kind")
}

// alSignature is the X-SIMM-Signature value: HMAC-SHA256 of the timestamp,
// a dot and the body.
func alSignature(key, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (s *alNetSender) post(ctx context.Context, c alChannel, sec alSecrets, body []byte) error {
	if err := alCheckWebhookURL(c.Kind, sec.URL); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sec.URL, bytes.NewReader(body))
	if err != nil {
		return errors.New("the webhook address is not valid")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "SIMM-Alerts/"+alVersion)
	if c.HeaderName != "" && sec.HeaderValue != "" {
		req.Header.Set(c.HeaderName, sec.HeaderValue)
	}
	if c.Kind == alKindWebhook && sec.SigningKey != "" {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		req.Header.Set("X-SIMM-Timestamp", ts)
		req.Header.Set("X-SIMM-Signature", alSignature(sec.SigningKey, ts, body))
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("the webhook did not answer: %s", alScrubError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		text := alCleanText(string(raw), 200)
		if text != "" {
			text = ": " + text
		}
		hint := ""
		switch resp.StatusCode {
		case 401, 403:
			hint = " Check the address, or the header or signing key."
		case 404, 410:
			hint = " The webhook may have been removed; make a new one and paste its address."
		}
		return fmt.Errorf("the webhook answered %s%s.%s", resp.Status, text, hint)
	}
	return nil
}

func (s *alNetSender) accessToken(ctx context.Context, c alChannel, sec alSecrets) (string, alSecrets, error) {
	s.mu.Lock()
	t, ok := s.tokens[c.ID]
	s.mu.Unlock()
	if ok && t.Refresh == sec.RefreshToken && t.Access != "" && time.Until(t.Expiry) > 2*time.Minute {
		return t.Access, sec, nil
	}
	p, key, err := c.mailProvider(s, sec)
	if err != nil {
		return "", sec, err
	}
	t, err = alRefresh(ctx, s.HTTP, p, c.ClientID, key, sec.RefreshToken)
	if err != nil {
		return "", sec, fmt.Errorf("%v. Sign in again in Alerts", err)
	}
	if t.Refresh != "" {
		sec.RefreshToken = t.Refresh
	}
	s.mu.Lock()
	t.Refresh = sec.RefreshToken
	s.tokens[c.ID] = t
	s.mu.Unlock()
	return t.Access, sec, nil
}

func (s *alNetSender) forgetToken(id string) {
	s.mu.Lock()
	delete(s.tokens, id)
	s.mu.Unlock()
}

func (s *alNetSender) sendMail(ctx context.Context, c alChannel, sec alSecrets, events []alEvent) (alSecrets, error) {
	var auth smtp.Auth
	user := c.User
	switch c.Auth {
	case alAuthMicrosoft, alAuthGoogle:
		token, updated, err := s.accessToken(ctx, c, sec)
		if err != nil {
			return sec, err
		}
		sec = updated
		if c.CloudMail {
			return sec, s.sendCloudMail(ctx, c, token, events)
		}
		if user == "" {
			user = c.OAuthUser
		}
		if user == "" {
			user = c.From
		}
		auth = alXOAuth2{user: user, token: token}
	}
	address := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	conn, err := s.Dial(ctx, address)
	if err != nil {
		return sec, fmt.Errorf("could not reach the mail server %s: %v", address, alScrubError(err))
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	if c.Security == alSecTLS {
		tc := tls.Client(conn, s.TLSConfig(c.Host))
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return sec, fmt.Errorf("TLS with %s failed: %v", address, err)
		}
		conn = tc
	}
	client, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		conn.Close()
		return sec, fmt.Errorf("the mail server did not greet: %v", err)
	}
	defer client.Close()
	helo := alHeloName(s.Computer)
	if err := client.Hello(helo); err != nil {
		return sec, fmt.Errorf("the mail server refused the greeting: %v", err)
	}
	if c.Security == alSecStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return sec, errors.New("the mail server does not offer STARTTLS on this port. Choose TLS (usually port 465) or another port")
		}
		if err := client.StartTLS(s.TLSConfig(c.Host)); err != nil {
			return sec, fmt.Errorf("STARTTLS failed: %v", err)
		}
	}
	if c.Auth == alAuthPassword {
		mechs := ""
		if ok, list := client.Extension("AUTH"); ok {
			mechs = " " + strings.ToUpper(list) + " "
		}
		if strings.Contains(mechs, " PLAIN ") {
			auth = smtp.PlainAuth("", c.User, sec.Password, c.Host)
		} else {
			auth = alLoginAuth{user: c.User, password: sec.Password}
		}
	}
	if auth != nil {
		if ok, _ := client.Extension("AUTH"); !ok {
			return sec, errors.New("the mail server does not accept a sign-in on this port")
		}
		if err := client.Auth(auth); err != nil {
			if c.Auth == alAuthMicrosoft || c.Auth == alAuthGoogle {
				s.forgetToken(c.ID)
			}
			return sec, fmt.Errorf("the mail server refused the sign-in: %v%s", err, alAuthHint(c))
		}
	}
	if err := client.Mail(c.From); err != nil {
		return sec, fmt.Errorf("the mail server refused the sender %s: %v", c.From, err)
	}
	for _, to := range c.To {
		if err := client.Rcpt(to); err != nil {
			return sec, fmt.Errorf("the mail server refused the recipient %s: %v", to, err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return sec, fmt.Errorf("the mail server refused the message: %v", err)
	}
	if _, err := w.Write(alMailMessage(c, events, s.Computer, time.Now())); err != nil {
		return sec, fmt.Errorf("sending the message failed: %v", err)
	}
	if err := w.Close(); err != nil {
		return sec, fmt.Errorf("the mail server refused the message: %v", err)
	}
	_ = client.Quit()
	return sec, nil
}

func alAuthHint(c alChannel) string {
	host := strings.ToLower(c.Host)
	switch {
	case c.Auth == alAuthPassword && strings.Contains(host, "office365"):
		return ". Microsoft 365 turns password sign-in (SMTP AUTH) off by default; turn it on for this mailbox, or sign in with Microsoft"
	case c.Auth == alAuthPassword && strings.Contains(host, "gmail"):
		return ". Gmail needs an app password (Google account, Security, App passwords), or sign in with Google"
	case c.Auth == alAuthMicrosoft:
		return ". The mailbox needs SMTP AUTH turned on, and the app registration the SMTP.Send permission"
	}
	return ""
}

func alHeloName(computer string) string {
	name := strings.Map(func(r rune) rune {
		if r == '-' || r == '.' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return -1
	}, computer)
	if name == "" {
		return "localhost"
	}
	return name
}
