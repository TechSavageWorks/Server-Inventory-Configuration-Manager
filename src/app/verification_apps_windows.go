//go:build windows

package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Use the same interactive Windows identity and time-bounded helper as
// After cutover. Only fixed result codes cross the process boundary.
func vrDatabaseScript(host string, c vrApp) string {
	if c.Expected != "" {
		host += `\` + c.Expected
	}
	return `$ErrorActionPreference='Stop'
$b=New-Object System.Data.SqlClient.SqlConnectionStringBuilder
$b.DataSource=` + vmPSQuote(host) + `
$b.IntegratedSecurity=$true
$b.ConnectTimeout=8
$b.ApplicationName='SIMM application check'
$db=New-Object System.Data.SqlClient.SqlConnection $b.ConnectionString
try {
 $db.Open()
 $cmd=$db.CreateCommand()
 $cmd.CommandTimeout=8
 $cmd.CommandText='SELECT state_desc FROM sys.databases WHERE name=@database'
 $p=$cmd.Parameters.Add('@database',[System.Data.SqlDbType]::NVarChar,128)
 $p.Value=` + vmPSQuote(c.Target) + `
 $state=$cmd.ExecuteScalar()
 if ($state -eq 'ONLINE') { 'ONLINE' } elseif ($null -eq $state) { 'ABSENT' } else { 'OFFLINE' }
} finally { $db.Dispose() }`
}

func vrShareScript(host string, c vrApp) string {
	return `$ErrorActionPreference='Stop'
$path=` + vmPSQuote(`\\`+host+`\`+c.Target) + `
$expected=` + vmPSQuote(c.Expected) + `
try {
 $f=[System.IO.File]::Open($path,'Open','Read','ReadWrite')
 try {
  if (!$expected) { [void]$f.ReadByte(); 'OPENED'; return }
  $r=New-Object System.IO.StreamReader $f
  try {
   $chars=New-Object char[] 65537
   $n=$r.ReadBlock($chars,0,$chars.Length)
   if ((New-Object System.String($chars,0,[Math]::Min(65536,$n))).Contains($expected)) { 'FOUND' }
   elseif ($n -gt 65536) { 'LIMIT' } else { 'DIFFERENT' }
  } finally { $r.Dispose() }
 } finally { $f.Dispose() }
} catch [System.IO.FileNotFoundException] { 'MISSING' }
catch [System.IO.DirectoryNotFoundException] { 'MISSING' }
catch [System.UnauthorizedAccessException] { 'DENIED' }`
}

func vrWindowsResult(code string, err error) (string, string) {
	if err == nil {
		switch strings.TrimSpace(code) {
		case "ONLINE":
			return rdyPass, "The named database is online."
		case "OFFLINE":
			return rdyFail, "The database is visible but is not online."
		case "ABSENT":
			return rdyUnknown, "The database was absent or hidden from this Windows sign-in."
		case "OPENED":
			return rdyPass, "The selected file opened for reading."
		case "FOUND":
			return rdyPass, "The file contained the expected text."
		case "MISSING":
			return rdyFail, "The requested file or folder was missing."
		case "DENIED":
			return rdyFail, "This Windows sign-in could not open the file."
		case "DIFFERENT":
			return rdyFail, "The selected file did not contain the expected text."
		case "LIMIT":
			return rdyUnknown, "The text was absent from the first 65,536 characters. Choose a shorter file."
		}
	}
	return rdyUnknown, "The check did not return a verifiable answer. Check connectivity and this Windows sign-in's access."
}

func vrWindowsProbe(host string, client replAgentAPI) vrProbe {
	return func(ctx context.Context, c vrApp) (string, string, string) {
		switch c.Kind {
		case "service":
			rows, why := acServiceStates(ctx, client)
			status, detail := vrAppService(rows, why, c.Target)
			return status, detail, "Paired agent"
		case "https", "http":
			web := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSHandshakeTimeout: 8 * time.Second}, Timeout: 15 * time.Second}
			status, detail := vrWebPage(ctx, web, host, c)
			return status, detail, "Console web request"
		case "sql", "share":
			if strings.Contains(host, ":") {
				return rdyUnknown, "Pair using a DNS name to check SQL or a share.", "Console"
			}
			var script, source string
			if c.Kind == "sql" {
				script, source = vrDatabaseScript(host, c), "SQL with Windows sign-in"
			} else {
				script, source = vrShareScript(host, c), "File with Windows sign-in"
			}
			status, detail := vrWindowsResult(acPS(ctx, script, 19*time.Second))
			return status, detail, source
		}
		return rdyUnknown, "No agent check is available.", "Console"
	}
}

func (a *application) vrRunApps(parent context.Context, console *replConsole, client replAgentAPI, in rdyInput, q vrRequest) error {
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	rec, found := console.Record(in.Agent)
	host := vrAppHost(rec.Address)
	if !found || host == "" || vmNormalizeThumbprint(rec.Thumbprint) == "" {
		return errors.New("the paired server address or certificate is unavailable")
	}
	h, err := client.Hello(ctx)
	if err != nil {
		return errors.New("the paired agent did not answer. Check its connection and retry")
	}
	if err = vrAppRole(in, h, q.Phase); err != nil {
		return err
	}
	var observation *vrObservation
	who := h.Computer
	if q.Action == "observe" {
		if q.Index < 0 || !q.Confirmed {
			return errors.New("confirm the application owner checked this workflow on the selected computer")
		}
		observation, err = vrObserved(q.Owner, q.Status, q.Note, in.Now)
		if err != nil {
			return err
		}
		if q.Phase == "rehearsal" {
			who = "Isolated rehearsal"
			if q.ID != "" {
				found := false
				for _, t := range in.Verification.Tests {
					if t.ID == q.ID && vrSameCopy(t, in, q.Revision) && t.Cleanup == "running" {
						who = t.Name + " · " + t.ID
						found = true
					}
				}
				if !found {
					return errors.New("the chosen rehearsal copy changed or ended")
				}
			}
		}
	} else if q.Phase == "rehearsal" {
		return errors.New("inspect the isolated test through its console and record the observation")
	}
	rows, err := vrAppRun(ctx, in, who, q.Phase, q.Index, observation, vrWindowsProbe(host, client), time.Now)
	if err != nil {
		return err
	}
	// A role change during a read must not count as an observation on the
	// reviewed computer. Recheck the paired endpoint, cutover and plan.
	if current, ok := console.Record(in.Agent); !ok || current.Thumbprint != rec.Thumbprint || current.Address != rec.Address {
		return errors.New("the paired computer changed. Review the saved job")
	}
	h2, err := client.Hello(ctx)
	if err != nil || h2.Computer != h.Computer || vrAppRole(in, h2, q.Phase) != nil {
		return errors.New("the server role could not be verified after the check. Repeat it on the intended computer")
	}
	jobs, err := client.Jobs(ctx)
	if err != nil {
		return errors.New("the job could not be verified after the checks")
	}
	for _, j := range jobs.Jobs {
		if j.Spec.ID != in.View.Spec.ID {
			continue
		}
		now := time.Now().UTC()
		live := a.rdyInputFor(in.Agent, j, true, now, now)
		if vrAppRole(live, h2, q.Phase) != nil || !j.Status.CutoverAt.Equal(in.View.Status.CutoverAt) || rdyRevision(live) != q.Revision {
			break
		}
		return a.readiness().vrChange(in.Agent, j.Spec.ID, &q.Sequence, func(v *vrRecord) error {
			v.AppResults = append(v.AppResults, rows...)
			v.snapshot(live)
			return nil
		})
	}
	return errors.New("the job or its role changed during the checks. Refresh before repeating them")
}
