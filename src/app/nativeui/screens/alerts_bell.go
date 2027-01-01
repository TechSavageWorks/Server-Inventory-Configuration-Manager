package screens

import (
	"context"
	"strings"
	"time"
)

// The frame's counts: the top bar's "N fixes", the status bar's agents
// (sdFixesRender) and the bell's badge (syncAlertsBell).

// FixesAndAgents counts the Jobs rows that need you, and says how many
// servers have the agent ("" for none).
func FixesAndAgents(rows []JobRow) (fixes int, agents string) {
	seen := map[string]bool{} // a server with several jobs has one agent
	for _, r := range rows {
		if NeedsYou(r) {
			fixes++
		}
		if r.Kind == "job" || r.State == "agent" {
			seen[firstNonEmpty(r.Agent, r.Key)] = true
		}
	}
	if n := len(seen); n > 0 {
		agents = plural(n, "agent")
	}
	return fixes, agents
}

// bellWatches says whether alerts are sent, so the bell has something to
// report.
func bellWatches(v AlView) bool { return v.Settings.Enabled && len(v.Settings.Channels) > 0 }

// BellProblems is what the bell's badge counts: channels that need setup or
// whose last delivery failed (bad), and ones still retrying. Held messages
// say nothing about delivery, and a later success settles earlier attempts.
func BellProblems(v AlView) (n int, bad bool, tip string) {
	if !bellWatches(v) {
		return 0, false, "Alerts"
	}
	var errs, warns []string
	if v.LoadError != "" {
		errs = append(errs, "Alert settings could not be read")
	}
	if v.Warning != "" {
		warns = append(warns, v.Warning)
	}
	latest := map[string]string{} // newest first
	for _, h := range v.History {
		if h.Channel != "" && latest[h.Channel] == "" && (h.Result == "sent" || h.Result == "failed" || h.Result == "retrying") {
			latest[h.Channel] = h.Result
		}
	}
	for _, c := range v.Settings.Channels {
		if !c.Enabled {
			continue
		}
		name := c.Name
		if name == "" {
			name = "Channel"
		}
		switch {
		case c.Problem != "":
			errs = append(errs, name+" needs setup")
		case latest[c.ID] == "failed":
			errs = append(errs, name+" delivery failed")
		case latest[c.ID] == "retrying":
			warns = append(warns, name+" retrying delivery")
		}
	}
	n = len(errs) + len(warns)
	if n == 0 {
		return 0, false, "Alerts"
	}
	need := " need"
	if n == 1 {
		need = " needs"
	}
	return n, len(errs) > 0, "Alerts (" + itoa(n) + need + " attention) - " + strings.Join(append(errs, warns...), ", ")
}

// WatchBell reads the alerts now and every 30 s while the drawer, which
// reads them itself, is closed (refreshAlertsBell).
func WatchBell(api API, post func(func()), drawerOpen func() bool, show func(AlView)) {
	go func() {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			var st AlState
			err := api.Get(ctx, "/api/alerts", &st)
			cancel()
			if err == nil {
				post(func() {
					if !drawerOpen() {
						show(st.Alerts)
					}
				})
			}
			time.Sleep(30 * time.Second)
		}
	}()
}
