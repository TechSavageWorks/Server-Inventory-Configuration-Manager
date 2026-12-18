package main

// A status report of All jobs and servers for one customer or site, or for
// everything (2026-11-30, comparison report UX idea 1: "filter ... reports
// by customer"). It is a self-contained HTML page with no script and no
// request, plus the same rows as CSV, written from the list the screen
// shows. Writing it changes nothing anywhere.

import (
	"bytes"
	"html/template"
	"sort"
	"strconv"
	"strings"
	"time"
)

type asReportModel struct {
	Title     string
	Customer  string
	Generated time.Time
	Generator string
	Tiles     []asReportTile
	Customers []asCustomerSummary
	Rows      []asRow
}

type asReportTile struct {
	Label string
	Count int
	Class string
}

var asReportClass = map[string]string{asFailed: "bad", asUnreachable: "bad", asBehind: "warn", asRolledBack: "warn", asTesting: "warn", asPaused: "warn", asInSync: "good", asCutOver: "good", asFinished: "good", asSeeding: "live", asSyncing: "live", asCuttingOver: "live", asRunning: "live"}

// asReportRows keeps the rows of one customer (customer "" keeps all, and
// asCustomerNone the rows without one).
const asCustomerNone = "\x00none"

func asReportRows(rows []asRow, customer string) []asRow {
	out := []asRow{}
	for _, r := range rows {
		switch {
		case customer == "":
		case customer == asCustomerNone:
			if r.Customer != "" {
				continue
			}
		case !strings.EqualFold(r.Customer, customer):
			continue
		}
		out = append(out, r)
	}
	return out
}

func asReportBuild(rows []asRow, customer string, now time.Time) asReportModel {
	rows = asReportRows(rows, customer)
	spelled := customer
	if len(rows) > 0 && customer != "" && customer != asCustomerNone {
		spelled = rows[0].Customer
	}
	sort.SliceStable(rows, func(i, j int) bool { return asStateRank(rows[i].State) < asStateRank(rows[j].State) })
	m := asReportModel{Customer: customer, Generated: now, Generator: vmReportGeneratorLine, Rows: rows}
	switch customer {
	case "":
		m.Title = "Status of every server"
		m.Customers = asCustomerSummaries(rows)
	case asCustomerNone:
		m.Title, m.Customer = "Status of servers with no customer", ""
	default:
		m.Customer = spelled
		m.Title = "Status of " + m.Customer
	}
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.State]++
	}
	for _, state := range asStateSeverity {
		if counts[state] > 0 {
			m.Tiles = append(m.Tiles, asReportTile{Label: asStateText[state], Count: counts[state], Class: asReportClass[state]})
		}
	}
	return m
}

const asReportPage = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'"><title>{{.Title}}</title>
<style>` + vmReportStylesheet + `</style></head>
<body><main id="start"><header><div class="eyebrow">Server status</div>
<h1>{{.Title}}</h1>
<p class="sub">{{len .Rows}} {{if eq (len .Rows) 1}}server{{else}}servers{{end}} · written {{date .Generated}}</p></header>
<nav aria-label="Report navigation">{{if .Customers}}<a href="#customers">By customer</a>{{end}}<a href="#servers">Servers</a>
` + reportDensityControl + `<label class="filter"><input id="focus" type="checkbox">Hide in-sync, cut-over and finished servers</label></nav>
<div class="cards">{{range .Tiles}}<div class="card {{.Class}}"><b>{{.Count}}</b>{{.Label}}</div>{{end}}</div>
{{if .Customers}}<h2 id="customers">By customer</h2><table><thead><tr><th>Customer or site</th><th>Servers</th><th>Needs attention first</th></tr></thead><tbody>{{range .Customers}}<tr><td>{{if .Name}}{{.Name}}{{else}}<span class="muted">No customer</span>{{end}}</td><td>{{.Total}}</td><td><span class="chip {{class .Worst}}">{{.WorstText}}</span> {{.WorstN}}</td></tr>{{end}}</tbody></table>{{end}}
<h2 id="servers">Servers</h2>
<div class="scroll" role="region" tabindex="0" aria-labelledby="servers">
<table><thead><tr><th>Server</th>{{if not .Customer}}<th>Customer</th>{{end}}<th>Moved by</th><th>State</th><th>Last copy</th><th>Wave and cutover</th></tr></thead><tbody>
{{$all := not .Customer}}{{range .Rows}}<tr{{if eq (class .State) "good"}} class="quiet"{{end}}><td><strong>{{.Name}}</strong>{{if .Detail}}<br><span class="muted">{{.Detail}}</span>{{end}}</td>{{if $all}}<td>{{.Customer}}</td>{{end}}<td>{{.Method}}</td><td><span class="chip {{class .State}}">{{.StateText}}</span>{{if .Reason}}<br><span class="muted">{{.Reason}}</span>{{end}}{{with .Recovery}}<br>{{.Detail}}{{end}}</td><td>{{if not .LastSync.IsZero}}{{date .LastSync}}{{end}}</td><td>{{if .Wave}}Wave {{.Wave}}{{end}}{{if not .CutoverAt.IsZero}}{{if .Wave}}<br>{{end}}Cutover {{date .CutoverAt}}{{end}}</td></tr>
{{else}}<tr><td colspan="6" class="muted">No servers.</td></tr>{{end}}</tbody></table><p class="filter-empty">No servers match this view.</p></div>
` + reportBackLink + `
<p class="foot">{{.Generator}}. Read only: writing this report changed nothing.</p>
</main></body></html>`

var asReportTemplate = template.Must(template.New("status").Funcs(template.FuncMap{
	"date":  func(t time.Time) string { return uiWhen(t) },
	"class": func(state string) string { return asReportClass[state] },
}).Parse(asReportPage))

func asReportHTML(m asReportModel) ([]byte, error) {
	var buf bytes.Buffer
	if err := asReportTemplate.Execute(&buf, m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func asReportCSV(m asReportModel) ([]string, [][]string) {
	header := []string{"Server", "Detail", "Customer", "MovedBy", "State", "Reason", "LastCopy", "Wave", "CutoverAt", "CopyAgeSeconds", "VerifiedDiskAt", "VerifiedDiskAgeSeconds", "VerificationCurrent", "LastObserved", "Stale", "RemainingReadBytes", "BytesPerSecond", "CopyCompletedAt", "PendingPaths", "PendingFileBytes", "Evidence", "Hold"}
	out := [][]string{}
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return uiWhen(t)
	}
	for _, r := range m.Rows {
		wave := ""
		if r.Wave > 0 {
			wave = strconv.Itoa(r.Wave)
		}
		record := []string{r.Name, r.Detail, r.Customer, r.Method, r.StateText, r.Reason, stamp(r.LastSync), wave, stamp(r.CutoverAt)}
		fields := make([]string, len(header)-len(record))
		if x := r.Recovery; x != nil {
			if x.AgeSeconds >= 0 {
				fields[0] = strconv.FormatInt(x.AgeSeconds, 10)
			}
			fields[1] = stamp(x.VerifiedAt)
			if x.VerifiedAgeSeconds >= 0 {
				fields[2] = strconv.FormatInt(x.VerifiedAgeSeconds, 10)
			}
			fields[3], fields[4], fields[5] = strconv.FormatBool(x.VerifiedCurrent), stamp(x.ObservedAt), strconv.FormatBool(x.Stale)
			if x.QueueBytes != nil {
				fields[6] = strconv.FormatInt(*x.QueueBytes, 10)
			}
			if x.Rate != nil {
				fields[7] = strconv.FormatInt(*x.Rate, 10)
			}
			fields[8] = stamp(x.CompletedAt)
			if x.PendingPaths != nil {
				fields[9] = strconv.Itoa(*x.PendingPaths)
			}
			if x.PendingBytes != nil {
				fields[10] = strconv.FormatInt(*x.PendingBytes, 10)
			}
			fields[11], fields[12] = x.Evidence, x.Hold
		}
		out = append(out, append(record, fields...))
	}
	return header, out
}

// asReportFileName is the report's file name without extension.
func asReportFileName(customer string, now time.Time) string {
	name := "All-servers"
	switch {
	case customer == asCustomerNone:
		name = "No-customer"
	case customer != "":
		name = strings.Map(func(r rune) rune {
			if r < 0x20 || strings.ContainsRune(`<>:"/\|?*`, r) {
				return '-'
			}
			if r == ' ' {
				return '-'
			}
			return r
		}, customer)
	}
	return "Status-" + strings.Trim(name, ".- ") + "-" + now.Format("20060102-150405")
}
