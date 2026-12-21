package main

import (
	"fmt"
	"sort"
	"strings"
)

// Rule 359: the other DCs' SYSVOL replication service. A moved DC's SYSVOL
// syncs from its partners (DFS Replication event 4614, then 4604), so a
// partner whose DFS Replication (or FRS) is stopped holds the moved DC's
// SYSVOL, logon scripts and Group Policy back until it runs. The console
// reads each partner's service with its own Windows sign-in and can start
// it; readiness and the after-cutover checks warn while one is not running.

// dcPartner is another DC's SYSVOL replication service as this console
// read it.
type dcPartner struct {
	Name    string `json:"name"`
	Service string `json:"service"`         // DFSR or NtFrs
	State   string `json:"state,omitempty"` // running, stopped, starting, stopping, paused
	Start   string `json:"start,omitempty"` // auto, manual, disabled
	Err     string `json:"err,omitempty"`   // why it could not be read
}

// dcPartnerService is the service that replicates SYSVOL in this domain.
func dcPartnerService(dc *lrDC) string {
	if dc != nil && strings.EqualFold(dc.Replication, "FRS") {
		return "NtFrs"
	}
	return "DFSR"
}

func dcServiceTitle(name string) string {
	if name == "NtFrs" {
		return "File Replication (NtFrs)"
	}
	return "DFS Replication"
}

// dcPartnerVerdict judges the partners: "" (no row: no other DC, or none
// read yet), "pass", "warn" or "unknown"; startable are the partners a
// Start button can start (stopped and not disabled).
func dcPartnerVerdict(dc *lrDC) (status, detail string, startable []string) {
	if dc == nil || !dc.PartnersRead || len(dc.Partners) == 0 {
		return "", "", nil
	}
	parts := append([]dcPartner(nil), dc.Partners...)
	sort.Slice(parts, func(i, j int) bool { return parts[i].Name < parts[j].Name })
	title := dcServiceTitle(parts[0].Service)
	var running, unread, disabled, down []string
	for _, p := range parts {
		switch {
		case p.Err != "":
			unread = append(unread, p.Name+" ("+strings.TrimSuffix(p.Err, ".")+")")
		case p.State == "running":
			running = append(running, p.Name)
		case p.Start == "disabled":
			disabled = append(disabled, p.Name)
		default:
			down = append(down, fmt.Sprintf("%s (%s)", p.Name, orText(p.State, "not running")))
			if p.State == "stopped" {
				startable = append(startable, p.Name)
			}
		}
	}
	unreadText := ""
	if len(unread) > 0 {
		unreadText = " Not read with this console's Windows sign-in: " + strings.Join(unread, ", ") + "."
	}
	switch {
	case len(down) > 0 || len(disabled) > 0:
		var parts []string
		if len(down) > 0 {
			parts = append(parts, title+" is not running on "+strings.Join(down, ", ")+".")
		}
		if len(disabled) > 0 {
			parts = append(parts, title+" is disabled on "+strings.Join(disabled, ", ")+"; set it to Automatic there before it can start.")
		}
		detail = strings.Join(parts, " ") + " The moved DC's SYSVOL syncs from its partners, so its logon scripts and Group Policy wait (DFS Replication event 4614, and 5002 naming the partner) until it runs there."
		if len(startable) > 0 {
			detail += " Start it starts the service with this console's Windows sign-in."
		}
		return "warn", detail + unreadText, startable
	case len(running) == 0:
		return "unknown", title + " on the other domain controllers could not be read." + unreadText, nil
	}
	return "pass", title + " runs on " + strings.Join(running, ", ") + ", so the moved DC's SYSVOL can sync from it." + unreadText, nil
}

// dcPartnerReady is the readiness row for the partners' SYSVOL replication.
func dcPartnerReady(dc *lrDC) (rdyCheck, bool) {
	status, detail, startable := dcPartnerVerdict(dc)
	c := rdyCheck{ID: "role-dc-partner-sysvol", Title: "SYSVOL replication on the other DCs", Detail: detail}
	switch status {
	case "":
		return c, false
	case "pass":
		c.Status = rdyPass
	case "unknown":
		c.Status, c.Fix, c.Action = rdyUnknown, "Check again.", "rolecheck"
	default:
		c.Status, c.Fix = rdyWarn, "Start "+dcServiceTitle(dcPartnerService(dc))+" on those DCs before the cutover."
		if len(startable) > 0 {
			c.Action = "dcpartnerstart"
		}
	}
	return c, true
}

// dcPartnerAfter is the after-cutover row for the partners.
func dcPartnerAfter(dc *lrDC) (acCheck, bool) {
	status, detail, startable := dcPartnerVerdict(dc)
	c := acCheck{ID: "role:dc-partners", Area: "roles", Name: "SYSVOL replication on the other DCs", Evidence: detail}
	switch status {
	case "":
		return c, false
	case "pass":
		c.Result = "pass"
	default:
		c.Result = "warn"
		if len(startable) > 0 {
			c.Fix = "dcpartner"
		}
	}
	return c, true
}
