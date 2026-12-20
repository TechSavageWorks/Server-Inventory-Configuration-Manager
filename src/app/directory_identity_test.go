package main

import (
	"strings"
	"testing"
	"time"
)

// Rule 354: sign-in names, trusts, sites and federation. Every name below
// is fictional.
func identitySample() dxResult {
	ad := &dxAD{
		Domain: "corp.example.com", Forest: "corp.example.com", NetBIOS: "CORP",
		UPNSuffixes: dxList[string]{"example.com", "corp.local"},
		UPNUse: dxList[dxUPNUse]{
			{Suffix: "corp.local", Users: 12},
			{Suffix: "example.com", Users: 40},
			{Suffix: "gone.example.net", Users: 2},
		},
		UPNUsers: dxList[dxUPNUser]{
			{Account: "anna", Name: "Anna Example", UPN: "anna@corp.local", DN: "CN=Anna Example,OU=Staff,DC=corp,DC=example,DC=com"},
			{Account: "ben", Name: "Ben Example", UPN: "ben@corp.local", DN: "CN=Ben Example,OU=Staff,DC=corp,DC=example,DC=com"},
			{Account: "cara", Name: "Cara Example", UPN: "cara@example.com", DN: "CN=Cara Example,OU=Staff,DC=corp,DC=example,DC=com"},
		},
		UsersWithoutUPN: 3,
		Sites: dxList[dxSite]{
			{Name: "HQ", Subnets: dxList[string]{"10.10.0.0/16"}},
			{Name: "Branch", Subnets: dxList[string]{"10.20.0.0/16"}},
		},
		SiteLinks: dxList[dxSiteLink]{{Name: "DEFAULTIPSITELINK", Cost: 100}},
		DCs:       dxList[dxDC]{{Name: "DC1", Site: "HQ"}},
		Trusts: dxList[dxTrust]{
			{Name: "partner.example.org", Type: 2, Direction: 3, Attributes: 0, Check: "failed", CheckError: "The RPC server is unavailable."},
			{Name: "fabrikam.example", Type: 2, Direction: 3, Attributes: dxTrustAttrForest, Check: "ok"},
			{Name: "child.corp.example.com", Type: 2, Direction: 3, Attributes: dxTrustAttrInside, Check: "ok"},
		},
		DNSZones: dxList[dxZone]{{Name: "fabrikam.example", Type: 4, Masters: dxList[string]{"192.0.2.10"}}},
		Federation: &dxFederation{
			Connect:     dxList[dxConnectAccount]{{Account: "MSOL_0123abcd", Server: "DC1", Tenant: "example.onmicrosoft.com", Enabled: true}},
			SeamlessSSO: true, SSOKeySet: "2026-01-01T00:00:00Z",
		},
	}
	return dxResult{Kind: dxKindAD, Name: "corp", AD: ad}
}

func identityHas(t *testing.T, list []dxFinding, sev, fix, text string) {
	t.Helper()
	for _, f := range list {
		if f.Severity == sev && f.Fix == fix && strings.Contains(f.Say, text) {
			return
		}
	}
	t.Fatalf("no %s finding with fix %q saying %q in %+v", sev, fix, text, list)
}

func TestIdentityFindings(t *testing.T) {
	r := identitySample()
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	got := dxIdentityFindings(r.AD, now)
	identityHas(t, got, "warn", "upnadd:gone.example.net", "no longer lists")
	// The domain syncs, so a non-routable suffix is a warning with a fix.
	identityHas(t, got, "warn", "upnchange:corp.local", "does not exist on the internet")
	identityHas(t, got, "info", "", "have no UPN")
	identityHas(t, got, "bad", "", "partner.example.org does not work")
	identityHas(t, got, "warn", "trustsidfilter:partner.example.org", "SID filtering is off")
	identityHas(t, got, "warn", "", "runs on the domain controller DC1")
	identityHas(t, got, "warn", "", "Seamless single sign-on key")
	for _, f := range got {
		if strings.Contains(f.Say, "child.corp.example.com") || strings.Contains(f.Say, "No conditional forwarder or stub zone for fabrikam") {
			t.Fatalf("unexpected finding %+v", f)
		}
	}
	// Without sync the non-routable suffix is only information.
	r.AD.Federation = nil
	identityHas(t, dxIdentityFindings(r.AD, now), "info", "upnchange:corp.local", "does not exist on the internet")
}

func TestIdentityOfferRequests(t *testing.T) {
	r := identitySample()
	ok := func(fix string, items []string) dxFixRequest {
		t.Helper()
		_, req, err := dxIdentityOffer(r, fix, items, true, nil)
		if err != nil {
			t.Fatalf("%s %v: %v", fix, items, err)
		}
		return req
	}
	refuse := func(fix string, items []string) {
		t.Helper()
		if _, _, err := dxIdentityOffer(r, fix, items, true, nil); err == nil {
			t.Fatalf("%s %v was accepted", fix, items)
		}
	}
	if req := ok("upnadd", []string{"Contoso.Example."}); req.Target != "contoso.example" || len(req.Items) != 0 {
		t.Fatalf("upnadd request %+v", req)
	}
	refuse("upnadd", []string{"bad name!"})
	refuse("upnadd", nil)
	refuse("upnremove:corp.local", nil) // still used
	refuse("upnremove:nothere.example", nil)

	anna := "CN=Anna Example,OU=Staff,DC=corp,DC=example,DC=com"
	req := ok("upnchange:corp.local", []string{"example.com", anna, strings.ToLower(anna)})
	if len(req.Items) != 2 || req.Items[0] != "example.com" || req.Items[1] != anna {
		t.Fatalf("upnchange request %+v", req)
	}
	refuse("upnchange:corp.local", []string{"example.com", "CN=Cara Example,OU=Staff,DC=corp,DC=example,DC=com"}) // not offered
	refuse("upnchange:corp.local", []string{"elsewhere.example", anna})                                           // not a forest suffix
	refuse("upnchange:corp.local", []string{"example.com"})

	if req := ok("newsite", []string{"Branch-2", "DEFAULTIPSITELINK"}); strings.Join(req.Items, "|") != "Branch-2|DEFAULTIPSITELINK" {
		t.Fatalf("newsite request %+v", req)
	}
	refuse("newsite", []string{"hq", "DEFAULTIPSITELINK"})
	refuse("newsite", []string{"Bad Name", "DEFAULTIPSITELINK"})
	refuse("newsite", []string{"Branch-3", "OTHERLINK"})

	if req := ok("newsubnet:hq", []string{"10.30.0.0/16"}); req.Target != "HQ" || req.Items[0] != "10.30.0.0/16" {
		t.Fatalf("newsubnet request %+v", req)
	}
	refuse("newsubnet:HQ", []string{"10.30.0.1/16"}) // not the network address
	refuse("newsubnet:HQ", []string{"10.20.0.0/16"}) // exists
	refuse("newsubnet:Nowhere", []string{"10.40.0.0/16"})

	if req := ok("subnetsite:10.10.0.0/16", []string{"Branch"}); req.Items[0] != "Branch" {
		t.Fatalf("subnetsite request %+v", req)
	}
	refuse("subnetsite:10.10.0.0/16", []string{"HQ"})

	ok("trustsidfilter:partner.example.org", nil)
	ok("trustselective:fabrikam.example", nil)
	refuse("trustsidfilter:fabrikam.example", nil)       // forest trusts always filter
	refuse("trustselective:child.corp.example.com", nil) // inside the forest
	r.AD.Trusts[0].Direction = 1
	refuse("trustsidfilter:partner.example.org", nil) // incoming only
}

func TestIdentityNewTrust(t *testing.T) {
	r := identitySample()
	partners := []dxPartnerSource{
		{ID: "p1", Name: "Northwind", Domain: "northwind.example", Forest: "northwind.example", Root: true},
		{ID: "p2", Name: "Same forest", Domain: "child.corp.example.com", Forest: "corp.example.com"},
		{ID: "p3", Name: "Already", Domain: "fabrikam.example", Forest: "fabrikam.example", Root: true},
	}
	o, req, err := dxIdentityOffer(r, "newtrust:p1", []string{"forest", "both"}, true, partners)
	if err != nil {
		t.Fatal(err)
	}
	if req.Partner != "p1" || strings.Join(req.Items, "|") != "forest|both|northwind.example" || len(o.Inputs) != 2 {
		t.Fatalf("newtrust offer %+v request %+v", o, req)
	}
	if _, _, err := dxIdentityOffer(r, "newtrust:p1", []string{"realm", "both"}, true, partners); err == nil {
		t.Fatal("an unknown trust kind was accepted")
	}
	for _, id := range []string{"p2", "p3", "missing"} {
		if _, _, err := dxIdentityOffer(r, "newtrust:"+id, []string{"external", "both"}, true, partners); err == nil {
			t.Fatalf("newtrust with %s was accepted", id)
		}
	}
	// The forest kind needs both sides to be forest roots.
	partners[0].Root = false
	o, _, _ = dxIdentityOffer(r, "newtrust:p1", nil, false, partners)
	for _, opt := range o.Inputs[0].Options {
		if opt.Value == "forest" {
			t.Fatal("forest trust offered with a domain that is not a forest root")
		}
	}
	// The tree lists one offer per partner that can be trusted.
	var trusts int
	for _, a := range dxIdentityActions(r, partners) {
		if a.Kind == dxActNewTrust {
			trusts++
		}
	}
	if trusts != 1 {
		t.Fatalf("%d new trust offers, want 1", trusts)
	}
}

func TestIdentityUndo(t *testing.T) {
	anna := "CN=Anna Example,OU=Staff,DC=corp,DC=example,DC=com"
	good := []dxFixRequest{
		{Kind: dxActUPNAdd, Target: "example.com"},
		{Kind: dxActUPNRemove, Target: "example.com"},
		{Kind: dxActUPNSet, Items: []string{anna + "\nanna@example.com\nanna@corp.local"}},
		{Kind: dxActSubnetSite, Target: "10.10.0.0/16", Items: []string{"HQ"}},
		{Kind: dxActTrustNoSID, Target: "partner.example.org"},
	}
	for _, req := range good {
		if !dxIdentityUndoKind(req.Kind) {
			t.Fatalf("%s is not an undo kind", req.Kind)
		}
		if err := dxCheckIdentityUndo(req); err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
	}
	bad := []dxFixRequest{
		{Kind: dxActUPNAdd, Target: "bad name"},
		{Kind: dxActUPNSet, Items: []string{anna + "\nanna@example.com"}},
		{Kind: dxActSubnetSite, Target: "10.10.0.1/16", Items: []string{"HQ"}},
		{Kind: dxActTrustSID, Target: "a b"},
	}
	for _, req := range bad {
		if err := dxCheckIdentityUndo(req); err == nil {
			t.Fatalf("%+v was accepted", req)
		}
	}
	for _, k := range []string{dxActNewSite, dxActNewSubnet, dxActNewTrust} {
		if dxIdentityUndoKind(k) {
			t.Fatalf("%s must not be undone by this application", k)
		}
	}
	merged := dxMergeUPNUndo([]dxChange{
		{OK: true, UndoReq: &dxFixRequest{Kind: dxActUPNSet, Items: []string{"a"}}},
		{OK: false, UndoReq: &dxFixRequest{Kind: dxActUPNSet, Items: []string{"b"}}},
		{OK: true, UndoReq: &dxFixRequest{Kind: dxActUPNSet, Items: []string{"c"}}},
	})
	if merged == nil || strings.Join(merged.Items, ",") != "a,c" {
		t.Fatalf("merged undo %+v", merged)
	}
}

func TestIdentitySuffixHelpers(t *testing.T) {
	for _, s := range []string{"corp.local", "x.lan", "intra.internal", "ad.corp"} {
		if !dxNonRoutable(s) {
			t.Fatalf("%s should be non-routable", s)
		}
	}
	if dxNonRoutable("example.com") {
		t.Fatal("example.com is routable")
	}
	for _, s := range []string{"example.com", "a-b.example.org"} {
		if !dxValidSuffix(s) {
			t.Fatalf("%s should be valid", s)
		}
	}
	for _, s := range []string{"", "-bad.com", "two..dots", "sp ace.com"} {
		if dxValidSuffix(s) {
			t.Fatalf("%q should be refused", s)
		}
	}
}

func TestDcIdentityFindings(t *testing.T) {
	p := &dcPlan{Source: "OLDDC", Old: &dcSourceInfo{Domain: "corp.example.com",
		Trusts:         []dcTrustInfo{{Name: "partner.example.org", Direction: "BiDirectional"}},
		CondForwarders: []dcCondForwarder{{Zone: "partner.example.org", Masters: []string{"192.0.2.20"}}},
		SyncServer:     true, ADFSServer: true}}
	p.Settings.IPMode = dcIPRepoint
	codes := map[string]bool{}
	for _, f := range dcIdentityFindings(p) {
		codes[f.Code] = true
	}
	for _, c := range []string{"dc-old-trusts", "dc-old-condfwd", "dc-old-sync", "dc-old-adfs"} {
		if !codes[c] {
			t.Fatalf("missing %s in %v", c, codes)
		}
	}
	p.Settings.IPMode, p.Settings.InstallDNS = dcIPTakeover, true
	p.Old.SyncServer, p.Old.ADFSServer = false, false
	if got := dcIdentityFindings(p); len(got) != 0 {
		t.Fatalf("takeover with DNS should raise nothing, got %+v", got)
	}
	s := dcSuggest(dcSettings{}, p.Old, nil)
	if len(s.CondForwarders) != 1 || !strings.Contains(s.Why["forwarders"], "conditional forwarders") {
		t.Fatalf("suggested settings %+v", s)
	}
}
