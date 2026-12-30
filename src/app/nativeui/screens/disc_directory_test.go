package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Fictional sources, a fictional domain read and fictional objects.
const dxSourcesJSON = `{"view":{"sources":[
 {"id":"ad1","kind":"ad","kindName":"Active Directory","name":"corp.example.com","title":"corp.example.com","lastRead":"2026-12-21T09:00:00Z","state":"done","summary":"2 domain controllers, 140 users","bad":1,"warn":1,"hasPassword":true,"folder":"C:\\Output\\Directory\\corp.example.com"},
 {"id":"ex1","kind":"exchange","kindName":"Exchange Server","name":"mail.example.com","lastRead":"2026-12-20T18:00:00Z","state":"done","summary":"1 server, 2 databases"},
 {"id":"on1","kind":"online","kindName":"Exchange Online","name":"example.onmicrosoft.com","state":"reading","step":"Reading licenses","percent":40}]}}`

const dxADResultJSON = `{"result":{"kind":"ad","findings":[
  {"severity":"bad","area":"Replication","say":"DC02 has not replicated for 3 days.","do":"Check the network between the sites.","evidence":"dc02.corp.example.com 8456"},
  {"severity":"warn","area":"Sign-in names","say":"12 users sign in with @corp.local.","do":"Add a routable UPN suffix."}],
 "ad":{"domain":"corp.example.com","netbios":"CORP","forest":"corp.example.com","domainDn":"DC=corp,DC=example,DC=com","domainLevel":7,"forestLevel":7,"recycleBin":true,
  "fsmo":{"pdc":"DC01.corp.example.com","rid":"DC01.corp.example.com","infrastructure":"DC01.corp.example.com","schema":"DC01.corp.example.com","naming":"DC01.corp.example.com"},
  "users":{"enabled":140,"total":152},"computers":{"enabled":48,"total":50},"passwordPolicy":{"minLength":12,"complexity":true,"lockoutThreshold":10},
  "ous":[{"dn":"OU=Staff,DC=corp,DC=example,DC=com","name":"Staff","gpLinks":[{"id":"{AAAA-1}","order":1}]},{"dn":"OU=Servers,DC=corp,DC=example,DC=com","name":"Servers","blocked":true}],
  "domainLinks":[{"id":"{BBBB-2}","order":1,"enforced":true}],
  "gpos":[{"id":"{AAAA-1}","name":"Staff desktop","flags":0,"version":131074,"linkDetails":[{"target":"OU=Staff,DC=corp,DC=example,DC=com","order":1}]},{"id":"{BBBB-2}","name":"Default Domain Policy","flags":0,"linkDetails":[{"target":"DC=corp,DC=example,DC=com","order":1,"enforced":true}]},{"id":"{CCCC-3}","name":"Old printers","flags":3}],
  "gpoCheck":true,"gpoFoldersRead":true,
  "sites":[{"name":"Main","dcs":["DC01","DC02"],"subnets":["192.0.2.0/24"]}],"siteLinks":[{"name":"DEFAULTIPSITELINK","cost":100,"interval":180,"sites":["Main"]}],
  "dcs":[{"name":"DC01","dns":"dc01.corp.example.com","os":"Windows Server 2019","site":"Main","gc":true,"reachable":true,"addresses":["192.0.2.10"]},{"name":"DC02","dns":"dc02.corp.example.com","os":"Windows Server 2016","site":"Main","gc":true,"reachable":true,"replication":[{"partner":"DC01","nc":"DC=corp,DC=example,DC=com","lastSuccess":"2026-12-18T09:00:00Z","result":8456,"failures":3}]}],
  "dnsZones":[{"name":"corp.example.com","partition":"DomainDnsZones"},{"name":"2.0.192.in-addr.arpa","reverse":true,"partition":"DomainDnsZones"}],
  "trusts":[{"name":"partner.example.net","flatName":"PARTNER","direction":3,"attributes":8,"check":"ok","checkedAt":"2026-12-21T09:00:00Z"}],
  "upnSuffixes":["corp.local"],"upnUse":[{"suffix":"corp.local","users":12},{"suffix":"corp.example.com","users":128}],
  "admins":[{"account":"admin1","name":"Admin One","group":"Domain Admins","enabled":true,"lastLogon":"2026-12-20T08:00:00Z"}],
  "staleUsers":[{"account":"olduser","name":"Old User","lastLogon":"2026-06-01T08:00:00Z"}],"dhcpServers":["dc01.corp.example.com"]}},
 "offers":[{"id":"upnremove:corp.local","kind":"upnremove","button":"Remove corp.local…","title":"Remove the UPN suffix corp.local","say":"Removes corp.local from the forest list."}],
 "changes":[]}`

const dxBrowseStaff = `{"browse":{"items":[
 {"dn":"CN=Ann Example,OU=Staff,DC=corp,DC=example,DC=com","class":"user","name":"Ann Example","displayName":"Ann Example","account":"ann","lastLogon":"2026-12-20T08:30:00Z","description":"Accounts"},
 {"dn":"CN=Bob Sample,OU=Staff,DC=corp,DC=example,DC=com","class":"user","name":"Bob Sample","account":"bob","disabled":true},
 {"dn":"CN=Staff Team,OU=Staff,DC=corp,DC=example,DC=com","class":"group","name":"Staff Team"}],"more":false}}`

const dxObjAnn = `{"object":{"object":{"dn":"CN=Ann Example,OU=Staff,DC=corp,DC=example,DC=com","class":"user","name":"Ann Example","displayName":"Ann Example","givenName":"Ann","sn":"Example",
 "upn":"ann@corp.example.com","account":"ann","mail":"ann@example.com","phone":"555-0100","title":"Accountant","department":"Finance","company":"Example Ltd",
 "manager":"CN=Carol Boss,OU=Staff,DC=corp,DC=example,DC=com","memberOf":["CN=Staff Team,OU=Staff,DC=corp,DC=example,DC=com"],"primaryGroup":"CN=Domain Users,CN=Users,DC=corp,DC=example,DC=com",
 "passwordSet":"2026-11-01T08:00:00Z","lastLogon":"2026-12-20T08:30:00Z","logonCount":321,"uac":512,"passwordNeverExpires":true,
 "logonHours":"000000feff00feff00feff00feff00feff00000000","guid":"11111111-2222-3333-4444-555555555555","sid":"S-1-5-21-1000-2000-3000-1105",
 "canonicalName":"corp.example.com/Staff/Ann Example","created":"2025-01-10T08:00:00Z","changed":"2026-12-01T08:00:00Z","usnCreated":"12345","usnChanged":"67890",
 "street":"1 Example Street","city":"Springfield","state":"ST","postalCode":"00000","country":"Example Land"}}}`

func newDxAPI() *discAPI {
	api := &discAPI{get: map[string]string{
		"/api/directory":        dxSourcesJSON,
		"/api/directory?id=ad1": dxADResultJSON,
	}}
	api.replyFn = func(path string, b map[string]any) string {
		if path != "/api/directory" {
			return ""
		}
		switch b["action"] {
		case "browse":
			if strings.HasPrefix(strings.ToLower(b["dn"].(string)), "ou=staff") {
				return dxBrowseStaff
			}
			return `{"browse":{"items":[],"more":false}}`
		case "object":
			if strings.HasPrefix(b["dn"].(string), "CN=Ann") {
				return dxObjAnn
			}
			return `{"object":{"object":{"dn":"` + b["dn"].(string) + `","class":"group","name":"Staff Team","members":["CN=Ann Example,OU=Staff,DC=corp,DC=example,DC=com"],"security":true,"scope":"Global"}}}`
		}
		return ""
	}
	return api
}

func TestDirectoryAndExchange(t *testing.T) {
	nativeuitest.LoadIcons(t)
	api := newDxAPI()
	// Before anything is read, the count under the pane says that the saved
	// sources are being read, beside the list's own card.
	if e := NewDirectory(api); e.count.Hidden || e.count.Text != "Reading the saved sources…" || !e.tiles.Hidden || e.list.Empty != "" || e.list.EmptyCard != nil {
		t.Fatalf("empty count shown %q hidden=%v", e.count.Text, e.count.Hidden)
	}
	d := NewDirectory(api)
	q := make(uiThread, 64)
	d.Post = q.post
	d.Now = func() time.Time { return time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), d)
	u.Resize(ui.Size{W: 1366, H: 768})
	go d.load()
	q.drain(func() bool { return len(d.rows) == 3 })
	if c := d.tiles.Counts; c["all"] != 3 || c["ad"] != 1 || c["exchange"] != 1 || c["online"] != 1 || c["bad"] != 1 {
		t.Fatalf("counts %v", c)
	}
	// The source that needs attention is picked, and its read fetched.
	q.drain(func() bool { return d.results["ad1|2026-12-21T09:00:00Z"] != nil })
	u.Layout()
	if d.list.Selected != "ad1" {
		t.Fatalf("selected %q", d.list.Selected)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-directory-sources")
	if got := menuFor(t, u, d.list, "ad1", ""); !strings.HasPrefix(got, "corp.example.com|Read again|Open in Directory|") {
		t.Fatalf("menu %s", got)
	}

	// The Directory side: the domain, its OUs and the domain page.
	d.setTree(true, "ad1")
	tr := d.tree
	if tr.src != "ad1" || tr.view != "dir" || len(tr.views.Items) != 4 {
		t.Fatalf("tree %q %q %d", tr.src, tr.view, len(tr.views.Items))
	}
	if tr.sel != "ou:dc=corp,dc=example,dc=com" || tr.curPage == nil || tr.curPage.kind != "domain" {
		t.Fatalf("domain page %q %+v", tr.sel, tr.curPage)
	}
	// The domain is open, so its contents are read; Staff and Servers are known.
	q.drain(func() bool { l := tr.look["dc=corp,dc=example,dc=com"]; return l != nil && !l.loading })
	labels := func() string {
		var s []string
		for _, r := range tr.rows {
			s = append(s, r.Label)
		}
		return strings.Join(s, "|")
	}
	if got := labels(); got != "corp.example.com|Servers|Staff" {
		t.Fatalf("rows %q", got)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-directory-tree")
	tr.rowMenu("ou:ou=staff,dc=corp,dc=example,dc=com", ui.Point{X: 200, Y: 300})
	if _, got := openedMenu(t, u); !strings.Contains(got, "Expand|-|Copy name|Copy distinguished name|-|Open Active Directory Users and Computers") {
		t.Fatalf("tree menu %s", got)
	}
	u.Overlays()[0].Dismiss()

	// Open Staff: its users and group arrive by browse.
	tr.toggle(tr.rowNode["ou:ou=staff,dc=corp,dc=example,dc=com"])
	q.drain(func() bool { l := tr.look["ou=staff,dc=corp,dc=example,dc=com"]; return l != nil && !l.loading })
	if got := labels(); got != "corp.example.com|Servers|Staff|Ann Example|Bob Sample|Staff Team" {
		t.Fatalf("rows %q", got)
	}
	// A user opens at General with Active Directory Users and Computers' tabs.
	ann := "obj:cn=ann example,ou=staff,dc=corp,dc=example,dc=com"
	tr.selectNode(ann, true)
	q.drain(func() bool {
		o := tr.obj["cn=ann example,ou=staff,dc=corp,dc=example,dc=com"]
		return o != nil && !o.loading
	})
	tr.drawPage()
	var tabs []string
	for _, it := range tr.tabs.Items {
		tabs = append(tabs, it.Label)
	}
	if strings.Join(tabs, ",") != "General,Account,Address,Profile,Telephones,Organization,Member of,Dial-in,Object" || tr.title.Text != "Ann Example" {
		t.Fatalf("user page %q %q", tabs, tr.title.Text)
	}
	if len(tr.stack) != 1 || tr.back.Hidden {
		t.Fatalf("back %v", tr.stack)
	}
	var badges []string
	for _, b := range tr.curPage.badges {
		badges = append(badges, b.text)
	}
	if strings.Join(badges, ",") != "Enabled,Password never expires" {
		t.Fatalf("badges %q", badges)
	}
	tr.tab["user"] = "account"
	tr.drawPage()
	tr.scroll.Offset = 260
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-directory-user")

	// Member of links to the group, which is read and shown as a group.
	tr.goTo("obj:cn=staff team,ou=staff,dc=corp,dc=example,dc=com", "dir")
	q.drain(func() bool {
		o := tr.obj["cn=staff team,ou=staff,dc=corp,dc=example,dc=com"]
		return o != nil && !o.loading
	})
	tr.drawPage()
	if tr.curPage.kind != "group" || tr.tabs.Items[1].Label != "Members" || tr.tabs.Items[1].Count != "1" {
		t.Fatalf("group page %+v %+v", tr.curPage.kind, tr.tabs.Items)
	}
	// Back returns to Ann.
	tr.back.OnClick()
	if tr.sel != ann {
		t.Fatalf("back to %q", tr.sel)
	}

	// Group Policy: the domain with its enforced link, the objects folder,
	// and Staff's link with its actions.
	tr.views.OnPick("gp")
	if got := labels(); !strings.HasPrefix(got, "corp.example.com|1. Default Domain Policy|Servers|Staff|Group Policy objects") {
		t.Fatalf("gp rows %q", got)
	}
	tr.selectNode("gplink:dc=corp,dc=example,dc=com|{BBBB-2}", false)
	var acts []string
	for _, w := range tr.acts.Children {
		acts = append(acts, w.(*ui.Button).Text)
	}
	if strings.Join(acts, "|") != "Turn off the link at corp.example.com…|Stop enforcing at corp.example.com…|Remove the link at corp.example.com…" {
		t.Fatalf("link actions %q", acts)
	}
	// An action opens the guided fix window with the policy ticked in.
	tr.acts.Children[0].(*ui.Button).OnClick()
	if d.fixWin == nil {
		t.Fatal("no fix window")
	}

	// Domain view: zones, trusts, UPN suffixes with the offer on the page.
	tr.views.OnPick("dom")
	tr.opened["upns"] = true
	tr.draw()
	tr.selectNode("upn:corp.local", false)
	if tr.curPage.kind != "upn" || len(tr.acts.Children) != 1 || tr.acts.Children[0].(*ui.Button).Text != "Remove corp.local…" {
		t.Fatalf("upn page %+v", tr.curPage)
	}

	// Filter keeps the parents of a match.
	tr.views.OnPick("sites")
	tr.q = "dc02"
	tr.draw()
	if got := labels(); got != "Sites|Main|DC02|Domain controllers|DC02" {
		t.Fatalf("filter %q", got)
	}
}
