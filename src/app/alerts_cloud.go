package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Public desktop registrations only. Never ship a confidential web client.
var alMicrosoftID, alGoogleID, alGoogleDesktopKey string

func alCloudID(auth string) string {
	switch auth {
	case alAuthMicrosoft:
		return alMicrosoftID
	case alAuthGoogle:
		if alGoogleDesktopKey != "" {
			return alGoogleID
		}
	}
	return ""
}

func (c alChannel) mailProvider(s *alNetSender, sec alSecrets) (alOAuthProvider, string, error) {
	p, err := s.Endpoints(c.Auth, c.Tenant)
	if err != nil || !c.CloudMail {
		return p, sec.ClientSecret, err
	}
	if c.ClientID == "" || c.ClientID != alCloudID(c.Auth) {
		return p, "", errors.New("This build does not have a matching email registration. Choose custom SMTP or reconnect in a configured build.")
	}
	if c.Auth == alAuthGoogle {
		p.Scope = "openid email https://www.googleapis.com/auth/gmail.send"
		return p, alGoogleDesktopKey, nil
	}
	p.Scope = "https://graph.microsoft.com/Mail.Send offline_access"
	return p, "", nil
}

func alGoogleAddress(ctx context.Context, client *http.Client, access string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://openidconnect.googleapis.com/v1/userinfo", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("Could not contact Google to confirm the sender.")
	}
	defer res.Body.Close()
	var profile struct {
		Email    string
		Verified bool `json:"email_verified"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&profile) != nil || !profile.Verified || !alValidAddress(profile.Email) {
		return "", errors.New("Google did not confirm the sender address.")
	}
	return profile.Email, nil
}

func (s *alNetSender) sendCloudMail(ctx context.Context, c alChannel, token string, events []alEvent) error {
	endpoint := "https://graph.microsoft.com/v1.0/me/sendMail"
	var payload any
	if c.Auth == alAuthGoogle {
		if !alValidAddress(c.OAuthUser) {
			return errors.New("Sign in with Google again to confirm the sender.")
		}
		c.From = c.OAuthUser
		endpoint = "https://gmail.googleapis.com/gmail/v1/users/me/messages/send"
		payload = map[string]string{"raw": base64.RawURLEncoding.EncodeToString(alMailMessage(c, events, s.Computer, time.Now()))}
	} else {
		// Graph supplies the signed-in mailbox identity and converts the HTML body for transport.
		v := alEmailContent(events, s.Computer)
		v.applyBrand(c)
		message := map[string]any{
			"subject":      v.Subject,
			"body":         map[string]string{"contentType": "HTML", "content": v.html()},
			"toRecipients": []any{map[string]any{"emailAddress": map[string]string{"address": c.To[0]}}},
		}
		if v.LogoType != "" {
			message["attachments"] = []any{map[string]any{"@odata.type": "#microsoft.graph.fileAttachment", "contentType": v.LogoType, "name": v.LogoName, "contentId": "simm-logo@simm.local", "isInline": true, "contentBytes": c.LogoData}}
		}
		payload = map[string]any{"message": message}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.HTTP.Do(req)
	if err != nil {
		return errors.New("Could not confirm email submission. Check delivery before retrying.")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200, 202:
		return nil
	case 401, 403:
		s.forgetToken(c.ID)
		return errors.New("Email permission was denied. Sign in again or check organization consent.")
	default:
		return fmt.Errorf("email provider returned HTTP %d", res.StatusCode)
	}
}
