package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/textproto"
	"strings"
)

// Snapshot the selected artwork. Scheduled mail must never pick up another
// customer's branding when a report changes or a file is replaced.
func alSetBrand(c *alChannel, old alChannel, reload bool) error {
	c.LogoData = nil
	c.Company = alCleanText(c.Company, 120)
	c.LogoPath = strings.TrimSpace(c.LogoPath)
	if c.Kind != alKindSMTP {
		c.Company, c.LogoPath, c.Accent = "", "", ""
		return nil
	}
	if c.Accent != "" {
		ok := false
		for _, a := range srAccents {
			if c.Accent == a.ID {
				ok = true
			}
		}
		if !ok {
			return errors.New("Choose an available report accent colour.")
		}
	}
	if c.LogoPath == "" {
		return nil
	}
	if !reload && old.LogoPath == c.LogoPath && len(old.LogoData) > 0 {
		c.LogoData = old.LogoData
		return nil
	}
	if !srFullPath(c.LogoPath) {
		return errors.New("Choose a PNG or JPEG file for the email logo.")
	}
	data, kind, err := srLoadLogo(c.LogoPath)
	if err != nil {
		return err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 16000000 {
		return errors.New("Choose a readable logo up to 16 megapixels.")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return errors.New("The email logo could not be decoded.")
	}
	// Re-encode pixels only, excluding file metadata from the message.
	var out bytes.Buffer
	if kind == "jpeg" {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 90})
	} else {
		err = png.Encode(&out, img)
	}
	if err != nil || out.Len() > srLogoLimit {
		return errors.New("Choose a smaller email logo. The embedded image must fit in 1 MB.")
	}
	c.LogoData = out.Bytes()
	return nil
}

func (v *alEmailView) applyBrand(c alChannel) {
	v.Company = c.Company
	v.Accent = "#26c6b1"
	if c.Accent != "" {
		v.Accent = "#" + srAccentHex(c.Accent)
	}
	if len(c.LogoData) == 0 {
		return
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(c.LogoData))
	if err != nil || (kind != "png" && kind != "jpeg") || cfg.Width <= 0 || cfg.Height <= 0 {
		return
	}
	v.LogoType = "image/" + kind
	v.LogoName = "logo." + kind
	scale := 1.0
	if cfg.Width > 184 {
		scale = 184 / float64(cfg.Width)
	}
	if float64(cfg.Height)*scale > 64 {
		scale = 64 / float64(cfg.Height)
	}
	v.Width = int(float64(cfg.Width)*scale + 0.5)
	if v.Width < 1 {
		v.Width = 1
	}
}

// The HTML and its inline image are one alternative to the text body.
func alRelated(w *multipart.Writer, html string, v alEmailView, logo []byte) {
	var buf bytes.Buffer
	related := multipart.NewWriter(&buf)
	alTextPart(related, "text/html", html)
	img, _ := related.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {v.LogoType},
		"Content-Disposition":       {"inline; filename=" + v.LogoName},
		"Content-ID":                {"<simm-logo@simm.local>"},
		"Content-Transfer-Encoding": {"base64"},
	})
	for len(logo) > 0 {
		n := 57
		if len(logo) < n {
			n = len(logo)
		}
		io.WriteString(img, base64.StdEncoding.EncodeToString(logo[:n])+"\r\n")
		logo = logo[n:]
	}
	_ = related.Close()
	part, _ := w.CreatePart(textproto.MIMEHeader{"Content-Type": {"multipart/related; type=\"text/html\"; boundary=\"" + related.Boundary() + "\""}})
	_, _ = part.Write(buf.Bytes())
}
