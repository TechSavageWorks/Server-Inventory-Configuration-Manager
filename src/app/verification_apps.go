package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Targets are relative to the paired endpoint. A plan cannot contain
// commands, connection strings, arbitrary URLs or a second server.
type vrApp struct {
	Kind     string `json:"kind"`
	Target   string `json:"target"`
	Expected string `json:"expected,omitempty"`
}

type vrAppResult struct {
	vrObservation
	Check    vrApp     `json:"check"`
	Phase    string    `json:"phase"`
	Revision string    `json:"revision"`
	Endpoint string    `json:"endpoint"`
	Origin   string    `json:"origin"`
	Cutover  time.Time `json:"cutover,omitempty"`
}

var (
	vrPage        = regexp.MustCompile(`^/[a-zA-Z0-9/_~.-]{0,199}$`)
	vrInstance    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,15}$`)
	vrBlockedPart = regexp.MustCompile(`(?i)^(?:con|nul|prn|aux|com[1-9]|lpt[1-9])(?:\.|$)`)
	vrHost        = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,252}$`)
)

func vrSafeRelative(p string) bool {
	for _, part := range strings.Split(p, `\`) {
		if part == "" || strings.TrimSpace(part) != part || strings.HasSuffix(part, ".") ||
			strings.ContainsAny(part, `:/<>|?*"`) || vrBlockedPart.MatchString(part) {
			return false
		}
	}
	return true
}

func vrAppsValidate(checks []vrApp) error {
	if len(checks) > 16 {
		return errors.New("choose up to 16 application checks")
	}
	seen := map[vrApp]bool{}
	for i, c := range checks {
		c.Kind = strings.TrimSpace(c.Kind)
		c.Target = strings.TrimSpace(c.Target)
		c.Expected = strings.TrimSpace(c.Expected)
		if !vrValidText(c.Target, 1, 220) || !vrValidText(c.Expected, 0, 160) {
			return fmt.Errorf("check %d needs a name or relative path on one line", i+1)
		}
		switch c.Kind {
		case "https", "http":
			if !vrPage.MatchString(c.Target) || strings.Contains(c.Target, "//") || strings.Contains(c.Target, "..") || c.Expected == "" {
				return errors.New("give a local web path such as /health and the exact text you expect on the page")
			}
		case "share":
			c.Target = strings.ReplaceAll(c.Target, "/", `\`)
			share, _, child := strings.Cut(c.Target, `\`)
			if !child || !vrSafeRelative(c.Target) || strings.HasSuffix(share, "$") {
				return errors.New("enter an ordinary share and a file below it, such as Documents\\Welcome.txt")
			}
		case "sql":
			if len([]rune(c.Target)) > 128 || c.Expected != "" && !vrInstance.MatchString(c.Expected) {
				return errors.New("give a database name and an optional local SQL instance name")
			}
			if strings.EqualFold(c.Expected, "MSSQLSERVER") {
				c.Expected = ""
			}
		case "service":
			if strings.ContainsAny(c.Target, `/\,;`) || c.Expected != "" {
				return errors.New("give one Windows service name to check for Running")
			}
		case "workflow":
			if c.Expected == "" {
				return errors.New("describe the outcome the application owner should check")
			}
		default:
			return errors.New("choose a supported application check")
		}
		key := c
		if c.Kind != "http" && c.Kind != "https" {
			key.Target = strings.ToLower(key.Target)
		}
		if seen[key] {
			return errors.New("the plan contains the same check twice")
		}
		seen[key] = true
		checks[i] = c
	}
	return nil
}

func (v *vrRecord) saveApps(checks []vrApp, rto int) error {
	if err := vrAppsValidate(checks); err != nil {
		return err
	}
	if rto < 0 || rto > 7*24*60 {
		return errors.New("choose an access goal of 1 to 10,080 minutes or leave it blank")
	}
	if len(checks) == 0 {
		checks = nil
	}
	if vrHash(v.Apps) != vrHash(checks) || rto != v.RTO {
		v.AppEpoch++
		v.Apps = append([]vrApp(nil), checks...)
		v.RTO = rto
	}
	return nil
}

func vrAppPhase(in rdyInput) string {
	if in.View.Status.State == replStateCutDone {
		return "moved"
	}
	return "source"
}

// A saved rehearsal may document the isolated VM's console, but it cannot
// stand in for a source baseline or a production result.
func vrAppLatest(v vrRecord, revision, phase string, cut time.Time) map[vrApp]vrAppResult {
	latest := map[vrApp]vrAppResult{}
	for _, r := range v.AppResults {
		if r.Revision != revision || r.Phase != phase || phase == "moved" && (rdyZero(cut) || !cut.Equal(r.Cutover) || r.At.Before(cut)) {
			continue
		}
		latest[r.Check] = r
	}
	return latest
}

func vrAppCheck(in rdyInput, revision string) rdyCheck {
	c := rdyCheck{ID: "application", Title: "Application validation", Source: "This console's verification record", Status: rdyUnknown,
		Detail: "No application checks are saved.", Fix: "Open Verification to choose application checks and record results."}
	v := in.Verification
	if in.VerificationError {
		c.Detail = "The verification record is unavailable."
		return c
	}
	if len(v.Apps) == 0 {
		return c
	}
	phase := vrAppPhase(in)
	latest := vrAppLatest(v, revision, phase, in.View.Status.CutoverAt)
	passed, failed, expired := 0, 0, 0
	for _, app := range v.Apps {
		r, ok := latest[app]
		if !ok || rdyZero(r.At) || r.At.After(in.Now) {
			continue
		}
		if c.ObservedAt.IsZero() || r.At.Before(c.ObservedAt) {
			c.ObservedAt = r.At
		}
		switch r.Status {
		case rdyFail:
			failed++
		case rdyPass:
			if phase == "source" && !r.At.Add(24*time.Hour).After(in.Now) {
				expired++
			} else {
				passed++
			}
		}
	}
	if !c.ObservedAt.IsZero() && phase == "source" {
		c.ExpiresAt = c.ObservedAt.Add(24 * time.Hour)
	}
	where := "Source"
	if phase == "moved" {
		where = "After the move"
	}
	c.Detail = fmt.Sprintf("%s · %d of %d passed", where, passed, len(v.Apps))
	c.Fix = "Run the outstanding checks in Verification. Rehearsal results are separate."
	switch {
	case failed > 0:
		c.Status = rdyFail
		c.Detail += fmt.Sprintf(" · %d failed.", failed)
		c.Fix = "Review failed checks, record the correction and retest."
	case expired > 0:
		c.Status = rdyStale
		c.Detail += ". Refresh source checks older than 24 hours."
	case passed == len(v.Apps):
		c.Status = rdyPass
		c.Detail += "."
		c.Fix = ""
	case len(latest) == 0 && len(v.AppResults) > 0:
		c.Detail += ". Earlier results belong to another phase, move or revision."
	default:
		c.Detail += ". Unverified checks remain."
	}
	return c
}

func vrAppRole(in rdyInput, h replAgentHello, phase string) error {
	st := in.View.Status
	if strings.TrimSpace(h.Computer) == "" || st.Rehearsing || st.RestoringServices || st.State == replStateCutover || st.Native != nil {
		return errors.New("wait for the current operation to finish and verify the paired computer")
	}
	if phase == "rehearsal" && st.State != replStateCutDone && len(h.MovedFor) == 0 {
		return nil
	}
	if phase == "source" && st.State != replStateCutDone && len(h.MovedFor) == 0 {
		return nil
	}
	if phase == "moved" && st.State == replStateCutDone && !rdyZero(st.CutoverAt) && !st.CutoverAt.After(in.Now) {
		for _, id := range h.MovedFor {
			if id == in.View.Spec.ID && in.View.Spec.FilesOnly {
				return nil
			}
		}
	}
	return errors.New("the paired agent could not confirm this job and server role. Verify the move before recording production results")
}

func vrAppHost(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = strings.Trim(address, "[]")
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	if !vrHost.MatchString(host) || strings.Contains(host, "..") {
		return ""
	}
	return host
}

func vrWebPage(ctx context.Context, client *http.Client, host string, check vrApp) (string, string) {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	u := url.URL{Scheme: check.Kind, Host: host, Path: check.Target}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return rdyUnknown, "The paired web address is unavailable."
	}
	req.Header.Set("Cache-Control", "no-cache")
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return rdyUnknown, "The page could not be read. Check the paired address, web service and certificate."
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return rdyFail, fmt.Sprintf("The page returned HTTP %d. Expected 200.", resp.StatusCode)
	}
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return rdyUnknown, "The page could not be read completely."
	}
	sample := body
	if len(sample) > limit {
		sample = sample[:limit]
	}
	if bytes.Contains(sample, []byte(check.Expected)) {
		return rdyPass, "HTTP 200 with the expected text."
	}
	if len(body) > limit {
		return rdyUnknown, "The expected text was absent from the first MiB. Choose a shorter status page."
	}
	return rdyFail, "HTTP 200, but the expected text was missing."
}

func vrAppService(rows map[string]string, why, name string) (string, string) {
	if why != "" {
		return rdyUnknown, "The paired agent could not read the service list."
	}
	state, ok := rows[strings.ToLower(name)]
	if !ok {
		return rdyFail, "The named service was absent from the agent's list."
	}
	if strings.EqualFold(state, "running") {
		return rdyPass, "The selected service is running."
	}
	return rdyFail, "The selected service is not running."
}

type vrProbe func(context.Context, vrApp) (string, string, string)

func vrAppRun(ctx context.Context, in rdyInput, who, phase string, index int, manual *vrObservation, probe vrProbe, now func() time.Time) ([]vrAppResult, error) {
	v := in.Verification
	if len(v.Apps) == 0 || index < -1 || index >= len(v.Apps) {
		return nil, errors.New("choose a saved application check")
	}
	if err := vrAppsValidate(append([]vrApp(nil), v.Apps...)); err != nil {
		return nil, err
	}
	if !vrValidText(who, 1, 255) {
		return nil, errors.New("the computer being checked could not be identified")
	}
	if phase != "source" && phase != "moved" && phase != "rehearsal" {
		return nil, errors.New("choose the source, rehearsal or moved server")
	}
	rev := rdyRevision(in)
	var out []vrAppResult
	for i, check := range v.Apps {
		if index >= 0 && i != index {
			continue
		}
		row := vrAppResult{Check: check, Phase: phase, Revision: rev, Endpoint: who}
		if phase == "moved" {
			row.Cutover = in.View.Status.CutoverAt
		}
		if check.Kind == "workflow" || phase == "rehearsal" {
			if index < 0 {
				continue
			}
			if manual == nil {
				return nil, errors.New("the application owner must record the observed result")
			}
			row.vrObservation = *manual
			row.Origin = "Application owner"
		} else {
			if manual != nil || probe == nil {
				return nil, errors.New("use the saved check for this application")
			}
			c, cancel := context.WithTimeout(ctx, 20*time.Second)
			row.Status, row.Note, row.Origin = probe(c, check)
			if c.Err() != nil {
				row.Status, row.Note = rdyUnknown, "The check did not finish within the time limit."
			}
			cancel()
			row.At = now().UTC()
		}
		out = append(out, row)
	}
	if len(out) == 0 {
		return nil, errors.New("these checks need an observation from the application owner")
	}
	return out, nil
}
