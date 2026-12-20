package main

// UPN suffixes, trusts, sites and federation (AGENTS rule 355, 2026-12-20,
// James: "adding a new UPN suffix to a domain was one of the things i wanted
// to explore as well as adding new trusts, or federations, or at least
// having discovery and migration features account for them"; the
// coordinator placed the management in Discovery's directory view, next to
// rule 180's tree actions, with no new left-bar entry).
//
// Discovery (Read-Directory.ps1, read only) adds the forest's UPN suffixes
// and how many enabled users sign in with each, each trust's settings and an
// outgoing check, AD-stored conditional forwarders and stub zones, and what
// Active Directory shows of federation and sync with Microsoft 365 (Entra
// Connect, cloud sync, Seamless single sign-on, hybrid join, AD FS); a
// Microsoft 365 source adds each federated domain's sign-in page and
// token-signing certificate. dxIdentityFindings turns them into findings.
//
// Management is rule 176's preview, approval, record and undo, made by
// Set-Directory.ps1 through LDAP (and, for a new trust, .NET's
// System.DirectoryServices.ActiveDirectory with both domains' accounts):
//
//   upnadd:<suffix>        add a UPN suffix to the forest ("" = typed)
//                          undo: upnremove
//   upnremove:<suffix>     remove a UPN suffix no account in the forest uses
//                          undo: upnadd
//   upnchange:<from>       give ticked users of one suffix another one
//                          (items[0] the new suffix, then the users' DNs)
//                          undo: upnset (each user back to their old UPN)
//   newsite                make a site (items: name, site link to join)
//   newsubnet:<site>       make a subnet in a site (items: prefix)
//   subnetsite:<subnet>    move a subnet to another site (items: site)
//                          undo: subnetsite back
//   trustselective:<name>, trustwide:<name>
//                          turn selective authentication on or off on a
//                          trust (trustAttributes 0x10); undo: the other
//   trustsidfilter:<name>, trustnosidfilter:<name>
//                          turn SID filtering on or off on an external trust
//                          (trustAttributes 0x4); undo: the other
//   newtrust:<source id>   make a trust with another Active Directory
//                          source of this application (items: kind forest or
//                          external, direction both, out or in)
//
// Nothing is deleted (rule 176): a new site, subnet or trust is not removed
// by undo; Active Directory Sites and Services or Domains and Trusts removes
// them. Removing a UPN suffix removes a value of the forest's Partitions
// object, never an object, and only while no account uses it.

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	dxActUPNAdd        = "upnadd"
	dxActUPNRemove     = "upnremove"
	dxActUPNChange     = "upnchange"
	dxActUPNSet        = "upnset" // undo only
	dxActNewSite       = "newsite"
	dxActNewSubnet     = "newsubnet"
	dxActSubnetSite    = "subnetsite"
	dxActTrustSelect   = "trustselective"
	dxActTrustWide     = "trustwide"
	dxActTrustSID      = "trustsidfilter"
	dxActTrustNoSID    = "trustnosidfilter"
	dxActNewTrust      = "newtrust"
	dxSSOKeyRollDays   = 30
	dxTrustAttrForest  = 0x8
	dxTrustAttrInside  = 0x20
	dxTrustAttrSelect  = 0x10
	dxTrustAttrQuarant = 0x4
)

var (
	dxSuffixPattern   = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	dxSiteNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9\-]{0,62}$`)
	dxSourceIDPattern = regexp.MustCompile(`^[A-Za-z0-9_\-]{1,64}$`)
)

// dxNonRoutable names suffixes that do not exist on the internet, which
// Microsoft 365 cannot verify: .local and the other private endings, and a
// name with no dot.
var dxNonRoutableEnds = []string{".local", ".lan", ".internal", ".intranet", ".intra", ".corp", ".localdomain", ".home", ".private", ".domain", ".priv", ".ad", ".test", ".example", ".invalid", ".localhost"}

func dxNonRoutable(suffix string) bool {
	s := strings.ToLower(strings.TrimSpace(suffix))
	if s == "" || !strings.Contains(s, ".") {
		return true
	}
	for _, e := range dxNonRoutableEnds {
		if strings.HasSuffix(s, e) {
			return true
		}
	}
	return false
}

func dxValidSuffix(s string) bool {
	return len(s) <= 253 && dxSuffixPattern.MatchString(s) && strings.Contains(s, ".")
}

// dxSuffixChoices are the suffixes a user may be given: the forest's
// domains and its UPN suffixes, routable ones first.
func dxSuffixChoices(ad *dxAD) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		k := strings.ToLower(strings.TrimSpace(s))
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, strings.TrimSpace(s))
		}
	}
	for _, s := range ad.UPNSuffixes {
		add(s)
	}
	for _, d := range ad.Domains {
		add(d.Name)
	}
	add(ad.Domain)
	sort.SliceStable(out, func(i, j int) bool { return !dxNonRoutable(out[i]) && dxNonRoutable(out[j]) })
	return out
}

func dxHasSuffix(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), strings.TrimSpace(s)) {
			return true
		}
	}
	return false
}

func dxUPNSuffixOf(upn string) string {
	if i := strings.LastIndex(upn, "@"); i >= 0 {
		return strings.ToLower(upn[i+1:])
	}
	return ""
}

func dxSyncTenant(f *dxFederation) string {
	if f == nil {
		return ""
	}
	for _, c := range f.Connect {
		if c.Enabled && c.Tenant != "" {
			return c.Tenant
		}
	}
	return f.JoinTenant
}

func dxSyncs(f *dxFederation) bool {
	if f == nil {
		return false
	}
	for _, c := range f.Connect {
		if c.Enabled {
			return true
		}
	}
	return len(f.CloudSync) > 0 || f.JoinTenant != ""
}

// dxTrustKind says what a trust is in plain words.
func dxTrustKind(t dxTrust) string {
	switch {
	case t.Type == 3:
		return "Kerberos realm trust"
	case t.Attributes&dxTrustAttrInside != 0:
		return "Trust inside the forest"
	case t.Attributes&dxTrustAttrForest != 0:
		return "Forest trust"
	case t.Type == 1:
		return "External trust (Windows NT domain)"
	}
	return "External trust"
}

func dxTrustExternal(t dxTrust) bool {
	return t.Type != 3 && t.Attributes&(dxTrustAttrInside|dxTrustAttrForest) == 0
}

// dxFindTrust is the read's trust with that partner.
func dxFindTrust(ad *dxAD, name string) (dxTrust, bool) {
	for _, t := range ad.Trusts {
		if strings.EqualFold(t.Name, name) || (t.FlatName != "" && strings.EqualFold(t.FlatName, name)) {
			return t, true
		}
	}
	return dxTrust{}, false
}

// dxZoneFor is the AD-stored zone, stub zone or conditional forwarder for a
// name, if any.
func dxZoneFor(ad *dxAD, name string) (dxZone, bool) {
	for _, z := range ad.DNSZones {
		if strings.EqualFold(z.Name, name) {
			return z, true
		}
	}
	return dxZone{}, false
}

// dxIdentityFindings are rule 355's findings of an Active Directory read.
func dxIdentityFindings(ad *dxAD, now time.Time) []dxFinding {
	var out []dxFinding
	add := func(sev, area, say, do, evidence, fix string) {
		out = append(out, dxFinding{Severity: sev, Area: area, Say: say, Do: do, Evidence: evidence, Fix: fix})
	}
	if ad == nil {
		return nil
	}
	f := ad.Federation
	syncs := dxSyncs(f)
	tenant := dxSyncTenant(f)
	choices := dxSuffixChoices(ad)
	routable := ""
	for _, c := range choices {
		if !dxNonRoutable(c) {
			routable = c
			break
		}
	}
	// UPN suffixes in use.
	uses := append([]dxUPNUse(nil), ad.UPNUse...)
	sort.Slice(uses, func(i, j int) bool { return uses[i].Users > uses[j].Users })
	for _, u := range uses {
		if u.Users <= 0 || u.Suffix == "" {
			continue
		}
		who := strconv.Itoa(u.Users) + " enabled users sign in as name@" + u.Suffix
		if u.Users == 1 {
			who = "1 enabled user signs in as name@" + u.Suffix
		}
		listed := dxHasSuffix(choices, u.Suffix)
		if !listed {
			add("warn", "Sign-in names", who+", a UPN suffix the forest no longer lists.", "Add "+u.Suffix+" back as a UPN suffix, or move them to one the forest lists with Change UPN suffix.", "", dxActUPNAdd+":"+u.Suffix)
			continue
		}
		if !dxNonRoutable(u.Suffix) {
			continue
		}
		sev, say := "info", who+", a name that does not exist on the internet."
		if syncs {
			sev = "warn"
			say += " Microsoft 365 cannot use it, so they sign in there as name@" + dxOr(tenant, "<tenant>.onmicrosoft.com") + " instead."
		}
		if routable != "" {
			add(sev, "Sign-in names", say, "Move them to "+routable+" (or another routable suffix) with Change UPN suffix. Their accounts, passwords and groups stay as they are; they sign in with the new name.", "", dxActUPNChange+":"+u.Suffix)
		} else {
			add(sev, "Sign-in names", say, "Add your e-mail domain as a UPN suffix of the forest, then move them to it with Change UPN suffix.", "", dxActUPNAdd)
		}
	}
	if ad.UsersWithoutUPN > 0 {
		add("info", "Sign-in names", strconv.Itoa(ad.UsersWithoutUPN)+" enabled users have no UPN, so they sign in only as "+dxOr(ad.NetBIOS, "DOMAIN")+`\name.`, "Give them a UPN in Active Directory Users and Computers (Account tab) if they use Microsoft 365 or sign in with an e-mail-style name.", "", "")
	}
	// Trusts.
	for _, t := range ad.Trusts {
		if t.Attributes&dxTrustAttrInside != 0 {
			if t.Check == "failed" || t.Check == "timeout" {
				add("bad", "Trusts", "The trust with "+t.Name+", a domain of this forest, does not work from here.", "Check replication and that "+t.Name+"'s domain controllers answer; the forest's own trusts repair themselves once they can reach each other.", t.CheckError, "")
			}
			continue
		}
		switch t.Check {
		case "failed":
			add("bad", "Trusts", "The trust with "+t.Name+" does not work from "+ad.Domain+": users of "+t.Name+" cannot reach resources here, or the other way round.", "Check that "+ad.Domain+"'s domain controllers can find "+t.Name+" in DNS (a conditional forwarder) and reach its domain controllers (TCP 53, 88, 135, 389, 445 and the RPC ports), then validate the trust in Active Directory Domains and Trusts, which resets its password.", t.CheckError, "")
		case "timeout":
			add("warn", "Trusts", "The check of the trust with "+t.Name+" got no answer within 25 seconds.", "Check that "+t.Name+"'s domain controllers are running and reachable from "+ad.Domain+"'s, then read again.", t.CheckError, "")
		}
		if dxTrustExternal(t) && t.Type == 2 && t.Direction&2 != 0 && t.Attributes&dxTrustAttrQuarant == 0 {
			add("warn", "Trusts", "SID filtering is off on the external trust with "+t.Name+", so accounts there could claim any group's identity here.", "Turn SID filtering on, unless a migration that relies on SID history still runs.", "", dxActTrustSID+":"+t.Name)
		}
		if len(ad.DNSZones) > 0 && t.Type == 2 {
			if _, ok := dxZoneFor(ad, t.Name); !ok {
				add("info", "Trusts", "No conditional forwarder or stub zone for "+t.Name+" is stored in Active Directory.", "If the trust works, each DNS server has its own forwarder for "+t.Name+": a new or replaced domain controller needs it too (the Domain controllers tool copies it).", "", "")
			}
		}
	}
	// Federation and sync.
	if f != nil {
		var active []dxConnectAccount
		for _, c := range f.Connect {
			if c.Enabled {
				active = append(active, c)
			}
		}
		if len(active) == 1 {
			c := active[0]
			add("info", "Federation and sync", "Microsoft Entra Connect syncs "+ad.Domain+" to "+dxOr(c.Tenant, "Microsoft 365")+" from "+dxOr(c.Server, "a server named in "+c.Account)+".", "Before moving or retiring "+dxOr(c.Server, "that server")+", install Entra Connect on the new server in staging mode, then switch over; two servers must never sync at the same time.", c.Account, "")
			for _, dc := range ad.DCs {
				if c.Server != "" && strings.EqualFold(strings.Split(dc.Name, ".")[0], strings.Split(c.Server, ".")[0]) {
					add("warn", "Federation and sync", "Microsoft Entra Connect runs on the domain controller "+dc.Name+".", "Move it to a member server: replacing or demoting that domain controller would stop the sync to Microsoft 365.", "", "")
				}
			}
		} else if len(active) > 1 {
			var names []string
			for _, c := range active {
				names = append(names, dxOr(c.Server, c.Account))
			}
			add("warn", "Federation and sync", strconv.Itoa(len(active))+" Microsoft Entra Connect installations have enabled accounts here ("+strings.Join(names, ", ")+"). A removed installation leaves its account behind.", "Find which server syncs now (the others are in staging mode or gone) and disable the accounts of servers that no longer exist.", "", "")
		}
		if f.SeamlessSSO {
			if t, ok := dxParseTime(f.SSOKeySet); ok && now.Sub(t) > dxSSOKeyRollDays*24*time.Hour {
				add("warn", "Federation and sync", "The Seamless single sign-on key (computer account AZUREADSSOACC) was last rolled over "+dxAgo(now.Sub(t))+"; Microsoft says to roll it over every 30 days.", "On the Entra Connect server run Update-AzureADSSOForest (Microsoft's Seamless SSO steps) as a Domain Admin.", "", "")
			}
		}
		if f.ADFS {
			names := strings.Join(f.ADFSNames, ", ")
			add("info", "Federation and sync", "AD FS is set up in "+ad.Domain+dxIf(names != "", " (federation service "+names+")", "")+".", "AD FS servers move with their certificates and service account; check sign-in at https://"+dxOr(firstOf(f.ADFSNames), "<federation service>")+"/adfs/ls/IdpInitiatedSignOn.aspx after any move, and renew the token-signing certificate before it expires.", "", "")
		}
	}
	return out
}

func dxIf(c bool, a, b string) string {
	if c {
		return a
	}
	return b
}

func firstOf(l []string) string {
	if len(l) > 0 {
		return l[0]
	}
	return ""
}

// dxIdentityKind says whether a fix kind belongs to this file.
func dxIdentityKind(kind string) bool {
	switch kind {
	case dxActUPNAdd, dxActUPNRemove, dxActUPNChange, dxActNewSite, dxActNewSubnet, dxActSubnetSite,
		dxActTrustSelect, dxActTrustWide, dxActTrustSID, dxActTrustNoSID, dxActNewTrust:
		return true
	}
	return false
}

// dxPartnerSource is another Active Directory source a trust can be made
// with.
type dxPartnerSource struct {
	ID     string
	Name   string
	Domain string
	Forest string
	Root   bool
	Level  int
}

// dxIdentityOffer describes a rule 355 action. With request false it only
// describes it (for a button); with request true items are checked and the
// request built. partners are the other Active Directory sources (newtrust).
func dxIdentityOffer(r dxResult, fix string, items []string, request bool, partners []dxPartnerSource) (dxOffer, dxFixRequest, error) {
	kind, target := dxSplitFix(fix)
	o := dxOffer{ID: fix, Kind: kind, Target: target}
	req := dxFixRequest{Kind: kind, Target: target}
	ad := r.AD
	if ad == nil {
		return o, req, errors.New("This change is made in an Active Directory source.")
	}
	clean := make([]string, 0, len(items))
	for _, it := range items {
		clean = append(clean, strings.TrimSpace(it))
	}
	choices := dxSuffixChoices(ad)
	switch kind {
	case dxActUPNAdd:
		o.Title = "Add a UPN suffix to the forest"
		o.Button = "Add UPN suffix…"
		o.Say = "Adds a name users can sign in with (name@suffix) to the forest " + dxOr(ad.Forest, ad.Domain) + ", as Active Directory Domains and Trusts does. Nobody's sign-in changes until you give users the new suffix. Use a domain you own, such as your e-mail domain, so Microsoft 365 can use it. Needs an Enterprise Admin."
		o.Undo = "Can be undone from Changes made, which removes the suffix again while no account uses it."
		suffix := target
		if suffix == "" {
			o.Input = &dxOfferInput{Label: "New UPN suffix (for example example.com)"}
			if request {
				if len(clean) != 1 {
					return o, req, errors.New("Type the new UPN suffix.")
				}
				suffix = clean[0]
			}
		} else {
			o.Title = "Add " + suffix + " as a UPN suffix"
			o.Button = "Add " + suffix + "…"
		}
		if request {
			suffix = strings.ToLower(strings.TrimSuffix(suffix, "."))
			if !dxValidSuffix(suffix) {
				return o, req, errors.New("A UPN suffix is a DNS name such as example.com: letters, digits, hyphens and dots.")
			}
			req.Target, req.Items = suffix, nil
		}
	case dxActUPNRemove:
		if !dxHasSuffix(ad.UPNSuffixes, target) {
			return o, req, errors.New(target + " is not one of the forest's UPN suffixes in the last read.")
		}
		for _, u := range ad.UPNUse {
			if strings.EqualFold(u.Suffix, target) && u.Users > 0 {
				return o, req, errors.New(strconv.Itoa(u.Users) + " users of " + ad.Domain + " sign in with " + target + ". Give them another suffix first.")
			}
		}
		o.Title = "Remove the UPN suffix " + target
		o.Button = "Remove " + target + "…"
		o.Say = "Removes " + target + " from the forest's list of UPN suffixes. The preview first checks the global catalog, so it is refused while any account in the forest still signs in with it."
		o.Undo = "Can be undone from Changes made, which adds it again."
	case dxActUPNChange:
		from := strings.ToLower(target)
		var to []dxOfferInputOption
		for _, c := range choices {
			if !strings.EqualFold(c, from) {
				label := c
				if dxNonRoutable(c) {
					label += " (not on the internet)"
				}
				to = append(to, dxOfferInputOption{Value: c, Label: label})
			}
		}
		if len(to) == 0 {
			return o, req, errors.New("The forest has no other UPN suffix to give them. Add one first with Add UPN suffix.")
		}
		for _, u := range ad.UPNUsers {
			if dxUPNSuffixOf(u.UPN) == from && u.DN != "" {
				o.Items = append(o.Items, dxOfferItem{Key: u.DN, Label: dxOr(u.Name, u.Account), Detail: u.UPN})
			}
		}
		if len(o.Items) == 0 {
			return o, req, errors.New("The last read lists no enabled users signing in with " + from + ".")
		}
		o.MaxItems = dxFixMaxItems
		o.Input = &dxOfferInput{Label: "New UPN suffix", Options: to}
		o.Title = "Change UPN suffix " + from
		o.Button = "Change UPN suffix…"
		o.Say = "Gives the ticked users of " + from + " the suffix you choose: anna@" + from + " becomes anna@<new suffix>. Their accounts, passwords and groups stay as they are; they sign in with the new name from now on (Windows sign-in with DOMAIN\\name keeps working). With Entra Connect, Microsoft 365 takes the new name at the next sync when the suffix is verified there."
		o.Undo = "Can be undone from Changes made, which gives each changed user their old name back."
		if ad.UPNUsersCut {
			o.Say += " Only the first 3,000 enabled users were read; read again after a change to see the rest."
		}
		if request {
			if len(clean) < 2 {
				return o, req, errors.New("Choose the new suffix and tick the users to change.")
			}
			newSuffix := ""
			for _, c := range to {
				if strings.EqualFold(c.Value, clean[0]) {
					newSuffix = c.Value
				}
			}
			if newSuffix == "" {
				return o, req, errors.New("Choose one of the forest's UPN suffixes.")
			}
			offered := map[string]string{}
			for _, it := range o.Items {
				offered[strings.ToLower(it.Key)] = it.Key
			}
			req.Items = []string{newSuffix}
			seen := map[string]bool{}
			for _, dn := range clean[1:] {
				k, ok := offered[strings.ToLower(dn)]
				if !ok {
					return o, req, errors.New("Tick only users from the list.")
				}
				if !seen[strings.ToLower(k)] {
					seen[strings.ToLower(k)] = true
					req.Items = append(req.Items, k)
				}
			}
			if len(req.Items) > dxFixMaxItems+1 {
				return o, req, errors.New("Tick at most " + strconv.Itoa(dxFixMaxItems) + " users at a time.")
			}
		}
	case dxActNewSite:
		var links []dxOfferInputOption
		for _, l := range ad.SiteLinks {
			links = append(links, dxOfferInputOption{Value: l.Name, Label: l.Name + " (cost " + strconv.Itoa(l.Cost) + ")"})
		}
		o.Title = "Make a new site"
		o.Button = "New site…"
		o.Say = "Makes a site in Active Directory Sites and Services and adds it to the site link you choose, so domain controllers replicate with it. Add its subnets next, so computers there find their nearest domain controller. Needs an Enterprise Admin."
		o.Undo = "A new site is not removed by this application; delete it in Active Directory Sites and Services if it is not wanted."
		o.Inputs = []dxOfferInput{{Label: "Site name (letters, digits and hyphens)"}}
		if len(links) > 0 {
			o.Inputs = append(o.Inputs, dxOfferInput{Label: "Site link", Options: links})
		}
		if request {
			if len(clean) < 1 || !dxSiteNamePattern.MatchString(clean[0]) {
				return o, req, errors.New("A site name has 1 to 63 letters, digits and hyphens.")
			}
			for _, s := range ad.Sites {
				if strings.EqualFold(s.Name, clean[0]) {
					return o, req, errors.New("A site named " + s.Name + " already exists.")
				}
			}
			req.Items = []string{clean[0]}
			if len(links) > 0 {
				if len(clean) != 2 {
					return o, req, errors.New("Choose the site link.")
				}
				ok := false
				for _, l := range links {
					if l.Value == clean[1] {
						ok = true
					}
				}
				if !ok {
					return o, req, errors.New("Choose one of the site links.")
				}
				req.Items = append(req.Items, clean[1])
			}
		}
	case dxActNewSubnet:
		site, ok := dxFindSite(ad, target)
		if !ok {
			return o, req, errors.New("The last read has no site named " + target + ".")
		}
		o.Target, req.Target = site, site
		o.Title = "Add a subnet to " + site
		o.Button = "New subnet in " + site + "…"
		o.Say = "Adds an IP subnet (such as 10.20.0.0/16) to the site " + site + ", so computers with an address in it use that site's domain controllers. Needs an Enterprise Admin."
		o.Undo = "A new subnet is not removed by this application; delete it in Active Directory Sites and Services if it is not wanted, or move it to another site from its page."
		o.Input = &dxOfferInput{Label: "Subnet (address/prefix length)"}
		if request {
			if len(clean) != 1 {
				return o, req, errors.New("Type the subnet, such as 10.20.0.0/16.")
			}
			prefix, err := dxSubnetPrefix(clean[0])
			if err != nil {
				return o, req, err
			}
			for _, s := range ad.Sites {
				for _, sn := range s.Subnets {
					if strings.EqualFold(sn, prefix) {
						return o, req, errors.New(prefix + " is already a subnet of " + dxOr(s.Name, "no site") + ".")
					}
				}
			}
			req.Items = []string{prefix}
		}
	case dxActSubnetSite:
		from := ""
		found := false
		for _, s := range ad.Sites {
			for _, sn := range s.Subnets {
				if strings.EqualFold(sn, target) {
					from, found = s.Name, true
				}
			}
		}
		if !found {
			return o, req, errors.New("The last read has no subnet " + target + ".")
		}
		var opts []dxOfferInputOption
		for _, s := range ad.Sites {
			if s.Name != "" && !strings.EqualFold(s.Name, from) {
				opts = append(opts, dxOfferInputOption{Value: s.Name, Label: s.Name})
			}
		}
		if len(opts) == 0 {
			return o, req, errors.New("There is no other site to move it to.")
		}
		o.Title = "Move the subnet " + target + " to another site"
		o.Button = "Move to another site…"
		o.Say = "Moves " + target + " from " + dxOr(from, "no site") + " to the site you choose. Computers with an address in it use that site's domain controllers from their next sign-in or restart."
		o.Undo = "Can be undone from Changes made, which moves it back."
		o.Input = &dxOfferInput{Label: "Move to site", Options: opts}
		if request {
			if len(clean) != 1 {
				return o, req, errors.New("Choose the site.")
			}
			ok := false
			for _, x := range opts {
				if x.Value == clean[0] {
					ok = true
				}
			}
			if !ok {
				return o, req, errors.New("Choose one of the sites.")
			}
			req.Items = []string{clean[0]}
		}
	case dxActTrustSelect, dxActTrustWide, dxActTrustSID, dxActTrustNoSID:
		t, ok := dxFindTrust(ad, target)
		if !ok {
			return o, req, errors.New("The last read has no trust with " + target + ".")
		}
		o.Target, req.Target = t.Name, t.Name
		if t.Type != 2 || t.Attributes&dxTrustAttrInside != 0 {
			return o, req, errors.New("Only forest and external trusts with another Active Directory domain are changed here.")
		}
		if t.Direction&2 == 0 {
			return o, req, errors.New(ad.Domain + " does not trust " + t.Name + " (the trust is incoming only), so this is set on " + t.Name + "'s side.")
		}
		switch kind {
		case dxActTrustSelect:
			o.Title = "Turn on selective authentication for " + t.Name
			o.Say = "Users of " + t.Name + " can then use only the computers of " + ad.Domain + " on which they are given Allowed to authenticate. Until you give it, they can no longer reach anything here."
			o.Undo = "Can be undone from Changes made, which allows them everywhere again."
		case dxActTrustWide:
			o.Title = "Turn off selective authentication for " + t.Name
			o.Say = "Users of " + t.Name + " can then authenticate to every computer of " + ad.Domain + " (domain-wide or forest-wide authentication). Permissions on each resource still decide what they can open."
			o.Undo = "Can be undone from Changes made, which turns selective authentication on again."
		case dxActTrustSID, dxActTrustNoSID:
			if !dxTrustExternal(t) {
				return o, req, errors.New("SID filtering is changed here only on external trusts; a forest trust always filters.")
			}
			if kind == dxActTrustSID {
				o.Title = "Turn on SID filtering for " + t.Name
				o.Say = "Accounts of " + t.Name + " can then use only their own domain's groups here, not SID history. Accounts migrated with SID history that still rely on it lose that access."
				o.Undo = "Can be undone from Changes made, which turns SID filtering off again."
			} else {
				o.Title = "Turn off SID filtering for " + t.Name
				o.Say = "Accounts of " + t.Name + " can then use SID history here, which a migration that keeps old access needs. Anyone who controls " + t.Name + " could then claim any group's identity here: turn it on again once the migration ends."
				o.Undo = "Can be undone from Changes made, which turns SID filtering on again."
			}
		}
		o.Button = o.Title + "…"
	case dxActNewTrust:
		var p *dxPartnerSource
		for i := range partners {
			if partners[i].ID == target {
				p = &partners[i]
			}
		}
		if p == nil {
			return o, req, errors.New("Add the other domain as an Active Directory source and read it first: the trust is made with that source's account.")
		}
		if strings.EqualFold(p.Domain, ad.Domain) {
			return o, req, errors.New("That source is the same domain.")
		}
		if _, ok := dxFindTrust(ad, p.Domain); ok {
			return o, req, errors.New(ad.Domain + " already has a trust with " + p.Domain + ".")
		}
		kinds := []dxOfferInputOption{{Value: "external", Label: "External trust (between these two domains only)"}}
		if p.Root && strings.EqualFold(ad.Forest, ad.Domain) && !strings.EqualFold(p.Forest, ad.Forest) {
			kinds = append([]dxOfferInputOption{{Value: "forest", Label: "Forest trust (every domain of both forests)"}}, kinds...)
		}
		if strings.EqualFold(p.Forest, ad.Forest) {
			return o, req, errors.New(p.Domain + " is in the same forest, which trusts its domains already.")
		}
		dirs := []dxOfferInputOption{
			{Value: "both", Label: "Two-way: users of each domain can use the other's resources"},
			{Value: "out", Label: "One-way: " + ad.Domain + " trusts " + p.Domain + " (its users use resources here)"},
			{Value: "in", Label: "One-way: " + p.Domain + " trusts " + ad.Domain + " (users here use resources there)"},
		}
		o.Title = "Make a trust between " + ad.Domain + " and " + p.Domain
		o.Button = "Trust with " + p.Domain + "…"
		o.Say = "Makes both sides of the trust at once with the two sources' accounts (each must be a Domain Admin, or an Enterprise Admin for a forest trust), as Domains and Trusts does. Each domain's domain controllers must find the other in DNS: the preview checks that from this computer. A new trust starts with SID filtering on and selective authentication off; change those on its page."
		o.Undo = "A new trust is not removed by this application; remove it on both sides in Active Directory Domains and Trusts if it is not wanted."
		o.Inputs = []dxOfferInput{{Label: "Kind", Options: kinds}, {Label: "Direction", Options: dirs}}
		req.Partner = p.ID
		if request {
			if len(clean) != 2 {
				return o, req, errors.New("Choose the kind and direction of the trust.")
			}
			okK, okD := false, false
			for _, k := range kinds {
				if k.Value == clean[0] {
					okK = true
				}
			}
			for _, d := range dirs {
				if d.Value == clean[1] {
					okD = true
				}
			}
			if !okK || !okD {
				return o, req, errors.New("Choose the kind and direction of the trust.")
			}
			req.Items = []string{clean[0], clean[1], p.Domain}
		}
	default:
		return o, req, errors.New("That change is not known.")
	}
	if !request {
		req.Items = nil
	}
	return o, req, nil
}

func dxFindSite(ad *dxAD, name string) (string, bool) {
	for _, s := range ad.Sites {
		if s.Name != "" && strings.EqualFold(s.Name, name) {
			return s.Name, true
		}
	}
	return "", false
}

// dxSubnetPrefix checks a subnet as Sites and Services takes it: the
// network address (host bits zero) and its prefix length.
func dxSubnetPrefix(s string) (string, error) {
	ip, n, err := net.ParseCIDR(strings.TrimSpace(s))
	if err != nil {
		return "", errors.New("Type the subnet as address/prefix length, such as 10.20.0.0/16.")
	}
	if !ip.Equal(n.IP) {
		return "", errors.New("Use the subnet's first address: " + n.String() + ".")
	}
	if ones, _ := n.Mask.Size(); ones == 0 {
		return "", errors.New("A subnet of the whole address space is not allowed.")
	}
	return n.String(), nil
}

// dxIdentityUndoKind lists the undo requests rule 355's changes write.
func dxIdentityUndoKind(kind string) bool {
	switch kind {
	case dxActUPNAdd, dxActUPNRemove, dxActUPNSet, dxActSubnetSite, dxActTrustSelect, dxActTrustWide, dxActTrustSID, dxActTrustNoSID:
		return true
	}
	return false
}

// dxCheckIdentityUndo refuses an undo request that is not one this
// application writes.
func dxCheckIdentityUndo(req dxFixRequest) error {
	bad := errors.New("That change record could not be opened.")
	switch req.Kind {
	case dxActUPNAdd, dxActUPNRemove:
		if !dxValidSuffix(req.Target) || len(req.Items) > 0 {
			return bad
		}
	case dxActUPNSet:
		if len(req.Items) == 0 || len(req.Items) > dxFixMaxItems {
			return bad
		}
		for _, it := range req.Items {
			p := strings.Split(it, "\n")
			if len(p) != 3 || !dxValidDN(p[0]) || !strings.Contains(p[1], "@") || !strings.Contains(p[2], "@") {
				return bad
			}
		}
	case dxActSubnetSite:
		if _, err := dxSubnetPrefix(req.Target); err != nil || len(req.Items) != 1 || !dxSiteNamePattern.MatchString(req.Items[0]) {
			return bad
		}
	case dxActTrustSelect, dxActTrustWide, dxActTrustSID, dxActTrustNoSID:
		if !dxValidSuffix(req.Target) && !regexp.MustCompile(`^[A-Za-z0-9\-]{1,15}$`).MatchString(req.Target) || len(req.Items) > 0 {
			return bad
		}
	}
	return nil
}

// dxMergeUPNUndo joins the undo of each user a upnchange changed into one
// upnset request.
func dxMergeUPNUndo(changes []dxChange) *dxFixRequest {
	var items []string
	for _, c := range changes {
		if !c.OK || c.UndoReq == nil || c.UndoReq.Kind != dxActUPNSet {
			continue
		}
		items = append(items, c.UndoReq.Items...)
	}
	if len(items) == 0 {
		return nil
	}
	return &dxFixRequest{Kind: dxActUPNSet, Items: items}
}

// dxPartnerKey carries the other domain's account for a new trust to the
// script in the context, so it is never part of a request, a preview or a
// change record.
type dxPartnerKey struct{}

type dxPartnerCred struct {
	Name, User, Password string
}

func dxWithPartner(ctx context.Context, p *dxPartnerCred) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, dxPartnerKey{}, *p)
}

func dxPartnerFrom(ctx context.Context) (dxPartnerCred, bool) {
	p, ok := ctx.Value(dxPartnerKey{}).(dxPartnerCred)
	return p, ok
}

// partners lists the other Active Directory sources, read at least once,
// that a trust can be made with.
func (r *dxRunner) partners(id string) []dxPartnerSource {
	r.mu.Lock()
	var list []dxSource
	for _, s := range r.sources {
		if s.ID != id && s.Kind == dxKindAD && s.Folder != "" {
			list = append(list, s)
		}
	}
	r.mu.Unlock()
	var out []dxPartnerSource
	for _, s := range list {
		res, err := dxLoadResult(filepath.Join(s.Folder, "directory.json"))
		if err != nil || res.AD == nil || res.AD.Domain == "" {
			continue
		}
		ad := res.AD
		out = append(out, dxPartnerSource{ID: s.ID, Name: s.Name, Domain: ad.Domain, Forest: ad.Forest, Root: strings.EqualFold(ad.Forest, ad.Domain), Level: ad.ForestLevel})
	}
	return out
}

// partnerCredLocked is the account of a new trust's other source, or nil
// when the request names none. r.mu is held.
func (r *dxRunner) partnerCredLocked(req dxFixRequest) (*dxPartnerCred, error) {
	if req.Kind != dxActNewTrust {
		return nil, nil
	}
	s := r.findLocked(req.Partner)
	if s == nil || s.Kind != dxKindAD {
		return nil, errors.New("The other domain's source is no longer listed. Add it again and read it.")
	}
	c := r.creds[s.ID]
	if s.User != "" && c.password == "" {
		return nil, errors.New("Type the password for " + s.User + " again on the source " + dxDisplayName(*s) + " with Change account: passwords are kept only while the application is open.")
	}
	return &dxPartnerCred{Name: s.Name, User: c.user, Password: c.password}, nil
}

// dxIdentityActions are the rule 355 actions a read offers in the tree.
func dxIdentityActions(r dxResult, partners []dxPartnerSource) []dxOffer {
	ad := r.AD
	if ad == nil {
		return nil
	}
	var out []dxOffer
	try := func(fix string) {
		if o, _, err := dxIdentityOffer(r, fix, nil, false, partners); err == nil {
			out = dxAddOffer(out, o)
		}
	}
	try(dxActUPNAdd)
	for _, s := range ad.UPNSuffixes {
		try(dxActUPNRemove + ":" + s)
	}
	for _, u := range ad.UPNUse {
		try(dxActUPNChange + ":" + u.Suffix)
	}
	try(dxActNewSite)
	for _, s := range ad.Sites {
		if s.Name != "" {
			try(dxActNewSubnet + ":" + s.Name)
		}
		for _, sn := range s.Subnets {
			try(dxActSubnetSite + ":" + sn)
		}
	}
	for _, t := range ad.Trusts {
		if t.Attributes&dxTrustAttrSelect != 0 {
			try(dxActTrustWide + ":" + t.Name)
		} else {
			try(dxActTrustSelect + ":" + t.Name)
		}
		if t.Attributes&dxTrustAttrQuarant != 0 {
			try(dxActTrustNoSID + ":" + t.Name)
		} else {
			try(dxActTrustSID + ":" + t.Name)
		}
	}
	for _, p := range partners {
		try(dxActNewTrust + ":" + p.ID)
	}
	return out
}
