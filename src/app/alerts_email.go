package main

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
)

// Use a table layout and inline colors for desktop Outlook. The message
// remains readable without images, style blocks or network access.
var alEmailTemplate = template.Must(template.New("notification").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Subject}}</title></head>
<body style="margin:0;background:#eef3f8;color:#152c44;font-family:Segoe UI,Arial,sans-serif">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#eef3f8"><tr><td align="center" style="padding:24px 10px">
<!--[if mso]><table role="presentation" width="600"><tr><td><![endif]-->
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:600px;table-layout:fixed;background:#ffffff;border:1px solid #dae4ee;border-radius:16px;overflow:hidden;text-align:left;word-wrap:break-word;overflow-wrap:anywhere">
<tr><td bgcolor="#102940" style="padding:18px 20px;border-top:4px solid {{.Accent}};color:#ffffff">
{{if or .LogoType .Company}}
<table role="presentation" cellpadding="0" cellspacing="0" width="100%" style="table-layout:fixed"><tr>
{{if .LogoType}}<td width="{{.Width}}" valign="middle" style="vertical-align:middle"><img src="cid:simm-logo@simm.local" alt="Company logo" width="{{.Width}}" style="display:block;max-width:100%;height:auto;border:0;border-radius:4px;background:#ffffff"></td><td width="14">&nbsp;</td>{{end}}
<td valign="middle" style="vertical-align:middle;text-align:left;word-break:break-word;overflow-wrap:anywhere">
{{if .Company}}<div style="color:#ffffff;font-size:20px;line-height:25px;font-weight:700">{{.Company}}</div>{{end}}
<div style="font-size:12px;line-height:18px;letter-spacing:1px;color:#c6d9ec;font-weight:600">SIMM NOTIFICATIONS</div>
</td></tr></table>
{{else}}<span style="font-size:20px;letter-spacing:2px;font-weight:700">SIMM<span style="color:#6be4d0">.</span></span> <span style="font-size:12px;font-weight:500;letter-spacing:1px;color:#c6d9ec">&nbsp; NOTIFICATIONS</span>{{end}}
</td></tr>
{{if .Digest}}<tr><td style="padding:20px 24px;font-size:21px;font-weight:bold">{{.Summary}}</td></tr>{{end}}
{{range .Cards}}
<tr><td style="padding:24px;border-bottom:1px solid #e3eaf1">
<span style="display:inline-block;padding:5px 10px;border-radius:6px;background:{{.Tint}};color:{{.Ink}};font-size:12px;font-weight:700;letter-spacing:0.6px">{{.Label}}</span>
<h2 style="margin:12px 0 8px;font-size:24px;line-height:30px;color:#102940">{{.Heading}}</h2>
{{if .Description}}<p style="margin:0 0 18px;color:#435b71;font-size:15px;line-height:23px">{{.Description}}</p>{{end}}
<table width="100%" cellpadding="0" cellspacing="0" style="table-layout:fixed;font-size:14px;line-height:21px;text-align:left">
{{range .Rows}}<tr><th scope="row" width="35%" valign="top" style="padding:9px 6px 9px 0;text-align:left;border-top:1px solid #e3eaf1;font-weight:400;color:#526b82">{{index . 0}}</th><td valign="top" style="padding:9px 0;border-top:1px solid #e3eaf1;font-weight:600;color:#18364f">{{index . 1}}</td></tr>{{end}}
</table></td></tr>{{end}}
<tr><td bgcolor="#f7fafc" style="padding:18px 24px;font-size:13px;line-height:20px;color:#526b82">
{{if .Computer}}Sent from <strong style="color:#25435e">{{.Computer}}</strong><br>{{end}}
Server Inventory and Migration Manager {{.Version}}<br>
Manage notifications in Settings, under Alerts.</td></tr></table>
<!--[if mso]></td></tr></table><![endif]-->
</td></tr></table></body></html>`))

type alEmailCard struct {
	Label, Tint, Ink, Heading, Description string
	Rows                                   [][2]string
}
type alEmailView struct {
	Company, Accent, LogoName, LogoType string
	Width                               int
	Subject, Summary, Computer, Version string
	Digest                              bool
	Cards                               []alEmailCard
}

func alEmailContent(events []alEvent, computer string) alEmailView {
	v := alEmailView{Computer: alCleanText(computer, 100), Version: alVersion, Digest: len(events) > 1}
	v.Accent = "#26c6b1"
	v.Summary = strings.TrimPrefix(alSubject(events), "[SIMM] ")
	v.Subject = "[SIMM] " + v.Summary
	for _, e := range events {
		card := alEmailCard{Label: "INFORMATION", Tint: "#e6f0ff", Ink: "#194d95", Heading: alCleanText(e.Title, 2000)}
		switch e.Severity {
		case "error":
			card.Label, card.Tint, card.Ink = "ERROR", "#ffe7e8", "#a22038"
		case "warning":
			card.Label, card.Tint, card.Ink = "WARNING", "#fff1cc", "#844400"
		case "success":
			card.Label, card.Tint, card.Ink = "SUCCESS", "#d9f7ee", "#006652"
		}
		if e.Kind == alTestSend {
			card.Label, card.Tint, card.Ink = "DELIVERY TEST", "#d9f7ee", "#006652"
			card.Heading = "Your test notification arrived"
			card.Description = "Server Inventory and Migration Manager sent this email to check your alert settings. This test does not check server health."
			if !v.Digest {
				v.Subject = "Server Inventory and Migration Manager: notification test"
			}
		}
		for _, f := range alFacts(e, "") {
			switch f[0] {
			case "What":
				continue
			case "Why":
				if e.Kind != alTestSend {
					card.Description = f[1]
				}
				continue
			case "Server or VM":
				if e.Kind == alTestSend {
					f = [2]string{"Channel", strings.TrimPrefix(f[1], "Alert channel ")}
				}
			}
			card.Rows = append(card.Rows, f)
		}
		v.Cards = append(v.Cards, card)
	}
	if v.Computer != "" {
		v.Subject += " - " + v.Computer
	}
	return v
}

func (v alEmailView) html() string {
	var b bytes.Buffer
	if err := alEmailTemplate.Execute(&b, v); err != nil {
		return template.HTMLEscapeString(v.plain())
	}
	return b.String()
}
func (v alEmailView) plain() string {
	var b strings.Builder
	if v.Company != "" {
		fmt.Fprintf(&b, "%s\r\n\r\n", v.Company)
	}
	if v.Digest {
		fmt.Fprintf(&b, "%s\r\n\r\n", v.Summary)
	}
	for _, c := range v.Cards {
		fmt.Fprintf(&b, "%s | %s\r\n", c.Label, c.Heading)
		if c.Description != "" {
			fmt.Fprintf(&b, "%s\r\n", c.Description)
		}
		for _, r := range c.Rows {
			fmt.Fprintf(&b, "%s: %s\r\n", r[0], r[1])
		}
		b.WriteString("\r\n")
	}
	if v.Computer != "" {
		fmt.Fprintf(&b, "Sent from %s\r\n", v.Computer)
	}
	fmt.Fprintf(&b, "%s %s\r\nManage notifications in Settings, under Alerts.\r\n", alProduct, v.Version)
	return b.String()
}
