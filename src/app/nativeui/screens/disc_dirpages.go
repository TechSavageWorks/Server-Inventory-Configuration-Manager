package screens

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Directory view's builders and pages, ported from the page's dxBuild,
// dx*Node and dx*Page functions one for one, with the same ids, labels,
// facts, tables, findings and actions.

// dxBld builds one source's tree and pages.
type dxBld struct {
	t          *dxTree
	r          *DxSource
	res        *DxResult
	ad, ex, on jv
	now        time.Time
	ouKids     map[string][]jv
	gpos       map[string]jv
}

func (t *dxTree) builder(r *DxSource, res *DxResult) *dxBld {
	b := &dxBld{t: t, r: r, res: res, now: time.Now()}
	if t.d.Now != nil {
		b.now = t.d.Now()
	}
	if res != nil {
		root := jvParse(res.Raw)
		b.ad, b.ex, b.on = root.o("ad"), root.o("exchange"), root.o("online")
	}
	return b
}

func (b *dxBld) mt(s string) string { return dxWhen(s, b.now) }

func (b *dxBld) level(o jv, k string) string {
	if !o.has(k) {
		return ""
	}
	n := o.i(k)
	return dxLevel(&n)
}

// gpoMap is dxGPOs.
func (b *dxBld) gpoMap() map[string]jv {
	if b.gpos == nil {
		b.gpos = map[string]jv{}
		for _, g := range b.ad.a("gpos") {
			b.gpos[strings.ToUpper(g.s("id"))] = g
		}
	}
	return b.gpos
}

func (b *dxBld) gpoName(id string) string {
	if g := b.gpoMap()[strings.ToUpper(id)]; g != nil {
		if n := g.s("name"); n != "" {
			return n
		}
		return g.s("id")
	}
	if id == "" {
		return "Unknown policy"
	}
	return id
}

func dxGPVersion(v int) string {
	return "Computer " + strconv.Itoa(v&0xffff) + ", user " + strconv.Itoa(v/65536)
}

func dxGPStatus(f int) string {
	switch f {
	case 1:
		return "User settings off"
	case 2:
		return "Computer settings off"
	case 3:
		return "All settings off"
	}
	return "Enabled"
}

// dxLink is a Group Policy link.
type dxLink struct {
	id, target         string
	order              int
	enforced, disabled bool
}

func dxLinkOf(o jv) dxLink {
	return dxLink{id: o.s("id"), order: o.i("order"), enforced: o.b("enforced"), disabled: o.b("disabled"), target: o.s("target")}
}

// linksOf is dxLinksOf: a place's links in link order.
func (b *dxBld) linksOf(dn string) []dxLink {
	k := dxLc(dn)
	sortL := func(l []dxLink) []dxLink {
		sort.SliceStable(l, func(i, j int) bool { return l[i].order < l[j].order })
		return l
	}
	if k == dxLc(b.ad.s("domainDn")) && len(b.ad.a("domainLinks")) > 0 {
		var out []dxLink
		for _, o := range b.ad.a("domainLinks") {
			out = append(out, dxLinkOf(o))
		}
		return sortL(out)
	}
	for _, ou := range b.ad.a("ous") {
		if dxLc(ou.s("dn")) == k && len(ou.a("gpLinks")) > 0 {
			var out []dxLink
			for _, o := range ou.a("gpLinks") {
				out = append(out, dxLinkOf(o))
			}
			return sortL(out)
		}
	}
	var out []dxLink
	for _, g := range b.ad.a("gpos") {
		found := false
		for _, d := range g.a("linkDetails") {
			if dxLc(d.s("target")) == k {
				out = append(out, dxLink{id: g.s("id"), order: d.i("order"), enforced: d.b("enforced"), disabled: d.b("disabled")})
				found = true
				break
			}
		}
		if !found {
			for _, x := range g.sa("links") {
				if dxLc(x) == k {
					out = append(out, dxLink{id: g.s("id")})
					break
				}
			}
		}
	}
	ord := func(l dxLink) int {
		if l.order == 0 {
			return 99
		}
		return l.order
	}
	sort.SliceStable(out, func(i, j int) bool { return ord(out[i]) < ord(out[j]) })
	return out
}

func (b *dxBld) blocked(dn string) bool {
	if dxLc(dn) == dxLc(b.ad.s("domainDn")) {
		return b.ad.b("domainBlocked")
	}
	for _, ou := range b.ad.a("ous") {
		if dxLc(ou.s("dn")) == dxLc(dn) {
			return ou.b("blocked")
		}
	}
	return false
}

// ouKidsOf is dxOUKids.
func (b *dxBld) ouKidsOf(dn string) []jv {
	if b.ouKids == nil {
		b.ouKids = map[string][]jv{}
		for _, o := range b.ad.a("ous") {
			p := dxLc(dxParentDN(o.s("dn")))
			b.ouKids[p] = append(b.ouKids[p], o)
		}
		for _, l := range b.ouKids {
			sort.SliceStable(l, func(i, j int) bool { return dxLc(l[i].s("name")) < dxLc(l[j].s("name")) })
		}
	}
	return b.ouKids[dxLc(dn)]
}

// lookKids is dxLookKids: a folder's contents read on demand, merged with
// the OUs the read already knows.
func (b *dxBld) lookKids(dn string, known []*dxNode, mk func(jv) *dxNode) []*dxNode {
	look := b.t.look[dxLc(dn)]
	out := append([]*dxNode{}, known...)
	seen := map[string]bool{}
	for _, n := range known {
		if n.dn != "" {
			seen[dxLc(n.dn)] = true
		} else {
			seen[n.id] = true
		}
	}
	if look == nil {
		return out
	}
	if look.loading {
		return append(out, dxN("note:"+dn, "note", "Reading…"))
	}
	if look.err != "" {
		if look.need {
			return append(out, dxN("note:"+dn, "note", look.err))
		}
		n := dxN("note:"+dn, "note", "Could not read: "+look.err)
		n.retry = dn
		return append(out, n)
	}
	for _, it := range look.items {
		if seen[dxLc(it.s("dn"))] {
			continue
		}
		out = append(out, mk(it))
	}
	if look.more {
		out = append(out, dxN("note:"+dn, "note", "Showing the first 2,000; open the folder in Active Directory Users and Computers for the rest."))
	}
	return out
}

// objNode is dxObjNode.
func (b *dxBld) objNode(it jv) *dxNode {
	k := dxClassKind(it.s("class"))
	cont := k == "ou" || k == "container"
	dn := it.s("dn")
	pre := "obj:"
	if cont {
		pre = "ou:"
	}
	label := it.s("name")
	if label == "" {
		label = dxRDN(dn)
	}
	if it.s("displayName") != "" && k == "user" {
		label = it.s("displayName")
	}
	n := dxN(pre+dxLc(dn), k, label)
	n.dn, n.item, n.off, n.warn, n.sub = dn, it, it.b("disabled"), it.b("locked"), it.s("os")
	if cont {
		n.lazy = dn
		n.kids = func() []*dxNode { return b.lookKids(dn, nil, b.objNode) }
	}
	n.page = func() *dxPage {
		if cont && b.ad != nil {
			return b.containerPage(dn, k, "")
		}
		return b.adObjectPage(dn, k, it)
	}
	return n
}

func (b *dxBld) ouNode(o jv) *dxNode {
	dn := o.s("dn")
	label := o.s("name")
	if label == "" {
		label = dxRDN(dn)
	}
	n := dxN("ou:"+dxLc(dn), "ou", label)
	n.dn, n.lazy = dn, dn
	n.kids = func() []*dxNode {
		var known []*dxNode
		for _, c := range b.ouKidsOf(dn) {
			known = append(known, b.ouNode(c))
		}
		return b.lookKids(dn, known, b.objNode)
	}
	n.page = func() *dxPage { return b.containerPage(dn, "ou", "") }
	return n
}

func (b *dxBld) gpLinkNode(target string, l dxLink) *dxNode {
	g := b.gpoMap()[strings.ToUpper(l.id)]
	label := b.gpoName(l.id)
	if l.order != 0 {
		label = strconv.Itoa(l.order) + ". " + label
	}
	n := dxN("gplink:"+dxLc(target)+"|"+l.id, "link", label)
	n.off = l.disabled
	if l.enforced {
		n.sub = "Enforced"
	} else if l.disabled {
		n.sub = "Link off"
	}
	n.page = func() *dxPage {
		gg := g
		if gg == nil {
			gg = jv{"id": l.id, "name": b.gpoName(l.id)}
		}
		return b.gpoPage(gg, &dxAt{target: target, link: l})
	}
	return n
}

func (b *dxBld) gpPlace(dn, label, kind string) *dxNode {
	n := dxN("gpou:"+dxLc(dn), kind, label)
	n.dn = dn
	n.kids = func() []*dxNode {
		var out []*dxNode
		for _, l := range b.linksOf(dn) {
			out = append(out, b.gpLinkNode(dn, l))
		}
		for _, c := range b.ouKidsOf(dn) {
			out = append(out, b.gpPlace(c.s("dn"), c.s("name"), "ou"))
		}
		return out
	}
	n.warn = b.blocked(dn)
	if n.warn {
		n.sub = "Inheritance blocked"
	}
	n.page = func() *dxPage { return b.containerPage(dn, kind, "gp") }
	return n
}

func (b *dxBld) folder(id, label string, list []*dxNode, kind string) *dxNode {
	n := dxN(id, "folder", label).withCount(len(list))
	n.kids = func() []*dxNode { return list }
	n.page = func() *dxPage { return b.folderPage(label, list, kind) }
	return n
}

// simplePage is a page with one Summary tab of facts.
func simplePage(kind, title string, meta []string, facts []dxFact, more func(*dxB)) *dxPage {
	return &dxPage{kind: kind, title: title, meta: meta, tabs: []dxTab{{id: "sum", label: "Summary", draw: func(bb *dxB) {
		bb.facts(facts)
		if more != nil {
			more(bb)
		}
	}}}}
}

func yesNo(v bool) string {
	if v {
		return "Yes"
	}
	return "No"
}

// build is dxBuild: the roots of the view shown.
func (b *dxBld) build() []*dxNode {
	v, ad, ex, on := b.t.view, b.ad, b.ex, b.on
	if ad != nil {
		dom := ad.s("domainDn")
		domName := ad.s("domain")
		if domName == "" {
			domName = dom
		}
		switch v {
		case "dir":
			n := dxN("ou:"+dxLc(dom), "domain", domName)
			n.dn, n.lazy = dom, dom
			n.kids = func() []*dxNode {
				var known []*dxNode
				for _, o := range b.ouKidsOf(dom) {
					known = append(known, b.ouNode(o))
				}
				return b.lookKids(dom, known, b.objNode)
			}
			n.page = func() *dxPage { return b.domainPage() }
			return []*dxNode{n}
		case "gp":
			gl := append([]jv{}, ad.a("gpos")...)
			sort.SliceStable(gl, func(i, j int) bool {
				hi, hj := gl[i].b("hidden"), gl[j].b("hidden")
				if hi != hj {
					return !hi
				}
				return dxLc(gl[i].s("name")) < dxLc(gl[j].s("name"))
			})
			var all []*dxNode
			for _, g := range gl {
				g := g
				name := g.s("name")
				if name == "" {
					name = g.s("id")
				}
				n := dxN("gpo:"+g.s("id"), "gpo", name)
				n.off, n.warn = g.i("flags") == 3, g.b("hidden")
				switch {
				case g.b("hidden"):
					n.sub = "Not readable"
				case len(g.a("linkDetails")) == 0 && len(g.sa("links")) == 0:
					n.sub = "Not linked"
				}
				n.page = func() *dxPage { return b.gpoPage(g, nil) }
				all = append(all, n)
			}
			var siteKids []*dxNode
			for _, s := range ad.a("sites") {
				s := s
				var ls []dxLink
				for _, g := range ad.a("gpos") {
					for _, d := range g.a("linkDetails") {
						if dxLc(d.s("label")) == dxLc("Site "+s.s("name")) {
							ls = append(ls, dxLink{id: g.s("id"), order: d.i("order"), enforced: d.b("enforced"), disabled: d.b("disabled"), target: d.s("target")})
						}
					}
				}
				sort.SliceStable(ls, func(i, j int) bool { return ls[i].order < ls[j].order })
				if len(ls) == 0 {
					continue
				}
				n := dxN("gpsite:"+dxLc(s.s("name")), "site", s.s("name"))
				n.kids = func() []*dxNode {
					var out []*dxNode
					for _, l := range ls {
						out = append(out, b.gpLinkNode(l.target, l))
					}
					return out
				}
				n.page = func() *dxPage { return b.sitePage(s) }
				siteKids = append(siteKids, n)
			}
			roots := []*dxNode{b.gpPlace(dom, domName, "domain"), b.folder("gpall", "Group Policy objects", all, "gpo")}
			if len(siteKids) > 0 {
				roots = append(roots, b.folder("gpsites", "Sites with policies", siteKids, "site"))
			}
			// Say when the list may be short, never present it as whole: a
			// read before 3.5.11 did not count policies hidden from the account.
			hid := ad.i("gposHidden")
			note := ""
			switch {
			case !ad.b("gpoCheck"):
				note = "This read is from an earlier version: read the source again to list every policy and its links, including policies the account cannot read."
			case hid > 0:
				as := ad.s("readAs")
				if as == "" {
					as = "the account"
				}
				note = formatCount(hid) + " of " + formatCount(len(ad.a("gpos"))) + " policies could not be read with " + as + ": their permissions hide them, or they were deleted and left a link or folder behind. Read again as a Domain Admin to see their names and settings."
			case !ad.b("gpoFoldersRead"):
				note = "SYSVOL could not be listed, so a policy hidden from the account and linked nowhere would be missing here."
			}
			if note != "" {
				n := dxN("note:gp", "note", note)
				n.warn = true
				roots = append(roots, n)
			}
			return roots
		case "sites":
			var sites []*dxNode
			for _, s := range ad.a("sites") {
				s := s
				var kids []*dxNode
				for _, nm := range s.sa("dcs") {
					var dc jv
					for _, d := range ad.a("dcs") {
						if dxLc(d.s("name")) == dxLc(nm) {
							dc = d
						}
					}
					if dc != nil {
						kids = append(kids, b.dcNode(dc))
					} else {
						kids = append(kids, dxN("dcname:"+dxLc(nm), "dc", nm))
					}
				}
				for _, sn := range s.sa("subnets") {
					sn := sn
					n := dxN("subnet:"+sn, "subnet", sn)
					n.page = func() *dxPage {
						p := simplePage("subnet", sn, []string{"Site " + s.s("name")}, []dxFact{{Label: "Subnet", Value: sn}, {Label: "Site", Value: s.s("name")}}, nil)
						p.actions = func(add func(ui.Widget)) { b.offerButton(add, "subnetsite:"+sn) }
						return p
					}
					kids = append(kids, n)
				}
				n := dxN("site:"+dxLc(s.s("name")), "site", s.s("name")).withCount(len(s.sa("dcs")))
				n.kids = func() []*dxNode { return kids }
				n.page = func() *dxPage { return b.sitePage(s) }
				sites = append(sites, n)
			}
			var links []*dxNode
			for _, l := range ad.a("siteLinks") {
				l := l
				n := dxN("slink:"+dxLc(l.s("name")), "sitelink", l.s("name"))
				n.sub = "Cost " + l.s("cost")
				n.page = func() *dxPage {
					return simplePage("sitelink", l.s("name"), []string{"Cost " + l.s("cost"), "Every " + l.s("interval") + " minutes"},
						[]dxFact{{Label: "Cost", Value: l.s("cost")}, {Label: "Replicates every", Value: l.s("interval") + " minutes"}}, func(bb *dxB) {
							var rows [][]any
							for _, x := range l.sa("sites") {
								rows = append(rows, []any{bb.ref("site:"+dxLc(x), x, "sites")})
							}
							bb.table("Sites", []string{"Site"}, rows, nil, -1)
						})
				}
				links = append(links, n)
			}
			var dcs []*dxNode
			for _, dc := range ad.a("dcs") {
				dcs = append(dcs, b.dcNode(dc))
			}
			return []*dxNode{b.folder("sitesf", "Sites", sites, "site"), b.folder("slinks", "Site links", links, "sitelink"), b.folder("dcs", "Domain controllers", dcs, "dc")}
		}
		return b.domainView()
	}
	if ex != nil {
		switch v {
		case "org":
			var srv, dbs, dags []*dxNode
			for _, s := range ex.a("servers") {
				srv = append(srv, b.exServerNode(s))
			}
			for _, d := range ex.a("databases") {
				dbs = append(dbs, b.dbNode(d))
			}
			for _, g := range ex.a("dags") {
				g := g
				n := dxN("dag:"+dxLc(g.s("name")), "dag", g.s("name")).withCount(len(g.sa("servers")))
				n.kids = func() []*dxNode {
					var out []*dxNode
					for _, nm := range g.sa("servers") {
						var s jv
						for _, x := range ex.a("servers") {
							if dxLc(x.s("name")) == dxLc(nm) {
								s = x
							}
						}
						if s != nil {
							out = append(out, b.exServerNode(s))
						} else {
							out = append(out, dxN("exs:"+dxLc(nm), "exserver", nm))
						}
					}
					return out
				}
				n.page = func() *dxPage {
					return simplePage("dag", g.s("name"), []string{strconv.Itoa(len(g.sa("servers"))) + " servers"}, []dxFact{{Label: "Witness", Value: g.s("witness")}}, func(bb *dxB) {
						var rows [][]any
						for _, nm := range g.sa("servers") {
							rows = append(rows, []any{bb.ref("exs:"+dxLc(nm), nm, "org")})
						}
						bb.table("Servers", []string{"Server"}, rows, nil, -1)
						rows = nil
						for _, d := range ex.a("databases") {
							if dxLc(d.s("dag")) == dxLc(g.s("name")) {
								rows = append(rows, []any{bb.ref("db:"+dxLc(d.s("name")), d.s("name"), "org"), d.s("server"), yesNo(d.b("mounted"))})
							}
						}
						bb.table("Databases", []string{"Database", "Server", "Mounted"}, rows, nil, -1)
					})
				}
				dags = append(dags, n)
			}
			org := ex.s("organization")
			if org == "" {
				org = "Exchange organization"
			}
			n := dxN("exorg", "exorg", org)
			n.kids = func() []*dxNode {
				k := []*dxNode{b.folder("exservers", "Servers", srv, "exserver"), b.folder("exdbs", "Mailbox databases", dbs, "database")}
				if len(dags) > 0 {
					k = append(k, b.folder("exdags", "Database availability groups", dags, "dag"))
				}
				return k
			}
			n.page = func() *dxPage { return b.exOrgPage() }
			return []*dxNode{n}
		case "flow":
			var acc, send, recv []*dxNode
			for _, a := range ex.a("acceptedDomains") {
				a := a
				n := dxN("acc:"+dxLc(a.s("name")), "accepted", a.s("name"))
				n.sub = a.s("type")
				if a.b("default") {
					n.sub = "Default"
				}
				def := ""
				if a.b("default") {
					def = "Default"
				}
				n.page = func() *dxPage {
					return simplePage("accepted", a.s("name"), []string{a.s("type"), def}, []dxFact{{Label: "Domain", Value: a.s("name")}, {Label: "Kind", Value: a.s("type")}, {Label: "Default", Value: yesNo(a.b("default"))}}, nil)
				}
				acc = append(acc, n)
			}
			for _, c := range ex.a("sendConnectors") {
				c := c
				n := dxN("send:"+dxLc(c.s("name")), "connector", c.s("name"))
				n.off, n.sub = !c.b("enabled"), "Send"
				n.page = func() *dxPage { return b.sendPage(c) }
				send = append(send, n)
			}
			for _, c := range ex.a("receiveConnectors") {
				c := c
				n := dxN("recv:"+dxLc(c.s("server")+"\\"+c.s("name")), "connector", c.s("name"))
				n.off, n.sub = !c.b("enabled"), c.s("server")
				n.page = func() *dxPage { return b.recvPage(c) }
				recv = append(recv, n)
			}
			roots := []*dxNode{b.folder("acc", "Accepted domains", acc, "accepted"), b.folder("send", "Send connectors", send, "connector"), b.folder("recv", "Receive connectors", recv, "connector")}
			if hy := ex.o("hybrid"); hy != nil {
				n := dxN("hybrid", "exorg", "Hybrid configuration")
				n.page = func() *dxPage {
					return simplePage("exorg", "Hybrid configuration", nil, []dxFact{{Label: "Domains", Value: strings.Join(hy.sa("domains"), ", ")}, {Label: "Features", Value: strings.Join(hy.sa("features"), ", ")}, {Label: "On-premises smart host", Value: hy.s("onPremisesSmartHost")}}, nil)
				}
				roots = append(roots, n)
			}
			return roots
		}
		byDb := map[string][]*dxNode{}
		var keys []string
		for _, m := range ex.a("mailboxes") {
			k := m.s("database")
			if k == "" {
				k = "(no database)"
			}
			if _, ok := byDb[k]; !ok {
				keys = append(keys, k)
			}
			byDb[k] = append(byDb[k], b.mailboxNode(m))
		}
		sort.Strings(keys)
		var out []*dxNode
		for _, k := range keys {
			out = append(out, b.folder("mbdb:"+dxLc(k), k, byDb[k], "mailbox"))
		}
		return out
	}
	if on != nil {
		return b.tenantView()
	}
	return nil
}

func (b *dxBld) tenantView() []*dxNode {
	on := b.on
	var doms, lic, mbx []*dxNode
	for _, d := range on.a("domains") {
		d := d
		n := dxN("tdom:"+dxLc(d.s("name")), "accepted", d.s("name"))
		switch {
		case d.b("default"):
			n.sub = "Default"
		case !d.b("verified"):
			n.sub = "Not verified"
		case d.has("federation"):
			n.sub = "Federated"
		}
		n.warn = !d.b("verified")
		ver := "Not verified"
		if d.b("verified") {
			ver = "Verified"
		}
		n.page = func() *dxPage {
			return simplePage("accepted", d.s("name"), []string{ver}, []dxFact{{Label: "Domain", Value: d.s("name")}, {Label: "Verified", Value: yesNo(d.b("verified"))}, {Label: "Default", Value: yesNo(d.b("default"))}, {Label: "Sign-in", Value: d.s("auth")}, {Label: "Used for", Value: strings.Join(d.sa("services"), ", ")}}, func(bb *dxB) {
				if fd := d.o("federation"); fd != nil {
					bb.subhead("Federation")
					if fd.s("error") != "" {
						bb.alert("Not read: "+fd.s("error"), "warning")
					}
					cert := b.mt(fd.s("certExpires"))
					if fd.s("certSubject") != "" {
						cert = fd.s("certSubject") + ", expires " + cert
					}
					bb.facts([]dxFact{{Label: "Sign-in page", Value: fd.s("signInUrl")}, {Label: "Issuer", Value: fd.s("issuer")}, {Label: "Token-signing certificate", Value: cert}, {Label: "Next certificate expires", Value: b.mt(fd.s("nextCertExpires"))}, {Label: "Protocol", Value: fd.s("protocol")}, {Label: "Multifactor", Value: fd.s("mfaBehavior")}})
				}
				bb.findings(func(f DxFinding) bool {
					return f.Area == "Federation" && strings.Contains(dxLc(f.Say), dxLc(d.s("name")))
				})
			})
		}
		doms = append(doms, n)
	}
	for _, l := range on.a("licenses") {
		l := l
		free := l.i("total") - l.i("used")
		name := l.s("name")
		if name == "" {
			name = l.s("sku")
		}
		n := dxN("lic:"+dxLc(l.s("sku")), "license", name)
		n.sub, n.warn = strconv.Itoa(free)+" free", free < 0
		n.page = func() *dxPage {
			return simplePage("license", name, []string{l.s("sku")}, []dxFact{{Label: "Product", Value: l.s("sku")}, {Label: "Bought", Value: strconv.Itoa(l.i("total"))}, {Label: "Assigned", Value: strconv.Itoa(l.i("used"))}, {Label: "Free", Value: strconv.Itoa(free)}, {Label: "In warning", Value: strconv.Itoa(l.i("warning"))}, {Label: "Suspended", Value: strconv.Itoa(l.i("suspended"))}, {Label: "Status", Value: l.s("status")}}, nil)
		}
		lic = append(lic, n)
	}
	for _, m := range on.a("mailboxes") {
		m := m
		id := m.s("upn")
		if id == "" {
			id = m.s("name")
		}
		name := m.s("name")
		if name == "" {
			name = m.s("upn")
		}
		n := dxN("omb:"+dxLc(id), "mailbox", name)
		n.sub = formatBytesShort(m.n("bytes"))
		n.page = func() *dxPage {
			quota := ""
			if m.n("quotaBytes") > 0 {
				quota = formatBytesShort(m.n("quotaBytes"))
			}
			last := b.mt(m.s("lastActivity"))
			if last == "" {
				last = "None"
			}
			return simplePage("mailbox", name, []string{m.s("upn"), m.s("type")}, []dxFact{{Label: "Address", Value: m.s("upn")}, {Label: "Kind", Value: m.s("type")}, {Label: "Size", Value: formatBytesShort(m.n("bytes"))}, {Label: "Items", Value: formatCount(m.i("items"))}, {Label: "Quota", Value: quota}, {Label: "Last activity", Value: last}}, nil)
		}
		mbx = append(mbx, n)
	}
	name := on.s("name")
	if name == "" {
		name = "Tenant"
	}
	n := dxN("tenant", "tenant", name)
	n.kids = func() []*dxNode {
		return []*dxNode{b.folder("tdoms", "Domains", doms, "accepted"), b.folder("tlic", "Licenses", lic, "license"), b.folder("tmbx", "Mailboxes", mbx, "mailbox")}
	}
	n.page = func() *dxPage { return b.tenantPage() }
	return []*dxNode{n}
}

// domainView is the Domain view: DNS zones, trusts, UPN suffixes,
// federation, administrators, accounts not used and DHCP servers.
func (b *dxBld) domainView() []*dxNode {
	ad := b.ad
	var zones, trusts, upns, admins, stale, dhcp []*dxNode
	for _, z := range ad.a("dnsZones") {
		z := z
		short, long := dxZoneKind(z)
		n := dxN("zone:"+dxLc(z.s("name")), "zone", z.s("name"))
		n.sub = short
		n.page = func() *dxPage {
			return simplePage("zone", z.s("name"), []string{long, z.s("partition")}, []dxFact{{Label: "Zone", Value: z.s("name")}, {Label: "Kind", Value: long}, {Label: "Asks", Value: strings.Join(z.sa("masters"), ", ")}, {Label: "Stored in", Value: z.s("partition")}, {Label: "Changed", Value: b.mt(z.s("changed"))}}, nil)
		}
		zones = append(zones, n)
	}
	for _, t := range ad.a("trusts") {
		t := t
		n := dxN("trust:"+dxLc(t.s("name")), "trust", t.s("name"))
		n.sub, n.warn = dxTrustDir(t.i("direction")), t.s("check") == "failed" || t.s("check") == "timeout"
		n.page = func() *dxPage { return b.trustPage(t) }
		trusts = append(trusts, n)
	}
	for _, u := range dxUPNList(ad) {
		u := u
		n := dxN("upn:"+dxLc(u.suffix), "upn", u.suffix)
		switch {
		case u.users > 0:
			n.sub = formatCount(u.users) + " users"
		case u.listed:
			n.sub = "Not used here"
		default:
			n.sub = "Not listed"
		}
		n.warn = u.users > 0 && (u.nonRoutable || !u.listed)
		n.page = func() *dxPage { return b.upnPage(u) }
		upns = append(upns, n)
	}
	fed := dxN("federation", "federation", "Federation and sync")
	fed.sub = dxFedSummary(ad)
	fed.page = func() *dxPage { return b.federationPage() }
	for i, a := range ad.a("admins") {
		a := a
		name := a.s("name")
		if name == "" {
			name = a.s("account")
		}
		n := dxN("admin:"+strconv.Itoa(i), "admin", name)
		n.off, n.sub = !a.b("enabled"), a.s("group")
		n.page = func() *dxPage {
			last := b.mt(a.s("lastLogon"))
			if last == "" {
				last = "Never"
			}
			return simplePage("admin", name, []string{a.s("group")}, []dxFact{{Label: "Account", Value: a.s("account")}, {Label: "Group", Value: a.s("group")}, {Label: "Enabled", Value: yesNo(a.b("enabled"))}, {Label: "Last sign-in", Value: last}, {Label: "Password set", Value: b.mt(a.s("passwordSet"))}}, nil)
		}
		admins = append(admins, n)
	}
	staleOf := func(list []jv, pre, kind string) {
		for i, a := range list {
			a := a
			name := a.s("name")
			if name == "" && kind == "user" {
				name = a.s("account")
			}
			n := dxN(pre+strconv.Itoa(i), kind, name)
			n.sub = b.mt(a.s("lastLogon"))
			if n.sub == "" {
				n.sub = "Never signed in"
			}
			n.page = func() *dxPage { return b.stalePage(a, kind) }
			stale = append(stale, n)
		}
	}
	staleOf(ad.a("staleUsers"), "stu:", "user")
	staleOf(ad.a("staleComputers"), "stc:", "computer")
	for _, nm := range ad.sa("dhcpServers") {
		nm := nm
		n := dxN("dhcp:"+dxLc(nm), "dc", nm)
		n.page = func() *dxPage {
			return simplePage("dc", nm, []string{"Authorized DHCP server"}, []dxFact{{Label: "DHCP server", Value: nm}, {Label: "Authorized in", Value: ad.s("domain")}}, nil)
		}
		dhcp = append(dhcp, n)
	}
	return []*dxNode{b.folder("zones", "DNS zones", zones, "zone"), b.folder("trusts", "Trusts", trusts, "trust"), b.folder("upns", "UPN suffixes", upns, "upn"), fed,
		b.folder("admins", "Administrators", admins, "admin"), b.folder("stale", "Accounts not used for 90 days", stale, "user"), b.folder("dhcp", "DHCP servers", dhcp, "dc")}
}

func dxTrustDir(d int) string {
	switch d {
	case 1:
		return "Inbound (they trust us)"
	case 2:
		return "Outbound (we trust them)"
	case 3:
		return "Two-way"
	}
	return "Disabled"
}

var dxPrivateEnds = []string{".local", ".lan", ".internal", ".intranet", ".intra", ".corp", ".localdomain", ".home", ".private", ".domain", ".priv", ".ad", ".test", ".example", ".invalid", ".localhost"}

func dxNonRoutable(x string) bool {
	x = dxLc(x)
	if !strings.Contains(x, ".") {
		return true
	}
	for _, e := range dxPrivateEnds {
		if strings.HasSuffix(x, e) {
			return true
		}
	}
	return false
}

type dxUPN struct {
	suffix, how         string
	users               int
	listed, nonRoutable bool
}

func dxUPNList(ad jv) []*dxUPN {
	m := map[string]*dxUPN{}
	var out []*dxUPN
	add := func(sfx, how string) {
		k := dxLc(sfx)
		if k == "" {
			return
		}
		if m[k] == nil {
			m[k] = &dxUPN{suffix: sfx}
			out = append(out, m[k])
		}
		if how != "" {
			m[k].listed = true
			if m[k].how == "" {
				m[k].how = how
			}
		}
	}
	for _, d := range ad.a("domains") {
		add(d.s("name"), "Domain name of the forest")
	}
	if ad.s("domain") != "" {
		add(ad.s("domain"), "Domain name of the forest")
	}
	for _, x := range ad.sa("upnSuffixes") {
		add(x, "UPN suffix of the forest")
	}
	for _, u := range ad.a("upnUse") {
		add(u.s("suffix"), "")
		if e := m[dxLc(u.s("suffix"))]; e != nil {
			e.users = u.i("users")
		}
	}
	for _, u := range out {
		u.nonRoutable = dxNonRoutable(u.suffix)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].users != out[j].users {
			return out[i].users > out[j].users
		}
		return out[i].suffix < out[j].suffix
	})
	return out
}

func dxZoneKind(z jv) (string, string) {
	switch z.i("type") {
	case 4:
		return "Conditional forwarder", "Conditional forwarder"
	case 3:
		return "Stub zone", "Stub zone"
	}
	if z.b("reverse") {
		return "Reverse", "Reverse lookup"
	}
	return "", "Forward lookup"
}

func dxTrustKind(t jv) string {
	a := t.i("attributes")
	switch {
	case t.i("type") == 3:
		return "Kerberos realm trust"
	case a&32 != 0:
		return "Trust inside the forest"
	case a&8 != 0:
		return "Forest trust"
	}
	return "External trust"
}

func dxFedSummary(ad jv) string {
	f := ad.o("federation")
	if f == nil {
		return "Read again to see"
	}
	var w []string
	for _, c := range f.a("connect") {
		if c.b("enabled") {
			w = append(w, "Entra Connect")
			break
		}
	}
	if len(f.a("cloudSync")) > 0 {
		w = append(w, "Cloud sync")
	}
	if f.b("adfs") {
		w = append(w, "AD FS")
	}
	if len(w) == 0 {
		return "None found"
	}
	return strings.Join(w, ", ")
}

func (b *dxBld) dcNode(dc jv) *dxNode {
	bad := dc.s("error") != ""
	for _, n := range dc.a("replication") {
		bad = bad || n.b("result") || n.b("failures")
	}
	n := dxN("dc:"+dxLc(dc.s("name")), "dc", dc.s("name"))
	n.sub, n.warn = dc.s("site"), bad
	n.page = func() *dxPage { return b.dcPage(dc) }
	return n
}

func (b *dxBld) exServerNode(s jv) *dxNode {
	var dbs []jv
	for _, d := range b.ex.a("databases") {
		if dxLc(d.s("server")) == dxLc(s.s("name")) {
			dbs = append(dbs, d)
		}
	}
	n := dxN("exs:"+dxLc(s.s("name")), "exserver", s.s("name")).withCount(len(dbs))
	n.sub = s.s("version")
	n.kids = func() []*dxNode {
		var out []*dxNode
		for _, d := range dbs {
			out = append(out, b.dbNode(d))
		}
		return out
	}
	n.page = func() *dxPage { return b.exServerPage(s) }
	return n
}

func (b *dxBld) dbNode(d jv) *dxNode {
	var mb []jv
	for _, m := range b.ex.a("mailboxes") {
		if dxLc(m.s("database")) == dxLc(d.s("name")) {
			mb = append(mb, m)
		}
	}
	n := dxN("db:"+dxLc(d.s("name")), "database", d.s("name"))
	n.warn = !d.b("mounted")
	n.sub = "Dismounted"
	if d.b("mounted") {
		n.sub = formatBytesShort(d.n("sizeBytes"))
	}
	if len(mb) > 0 {
		n.withCount(len(mb))
		n.kids = func() []*dxNode {
			var out []*dxNode
			for _, m := range mb {
				out = append(out, b.mailboxNode(m))
			}
			return out
		}
	}
	n.page = func() *dxPage { return b.dbPage(d) }
	return n
}

func (b *dxBld) mailboxNode(m jv) *dxNode {
	id := m.s("primary")
	if id == "" {
		id = m.s("name")
	}
	n := dxN("mb:"+dxLc(id), "mailbox", m.s("name"))
	n.sub = formatBytesShort(m.n("bytes"))
	n.page = func() *dxPage {
		last := b.mt(m.s("lastLogon"))
		if last == "" {
			last = "Never"
		}
		return simplePage("mailbox", m.s("name"), []string{m.s("primary"), m.s("type")}, []dxFact{{Label: "Address", Value: m.s("primary"), Copy: "e-mail address"}, {Label: "Kind", Value: m.s("type")}, {Label: "Database", Value: m.s("database")}, {Label: "Size", Value: formatBytesShort(m.n("bytes"))}, {Label: "Items", Value: formatCount(m.i("items"))}, {Label: "Archive", Value: yesNo(m.b("archive"))}, {Label: "Last sign-in", Value: last}}, func(bb *dxB) {
			if db := m.s("database"); db != "" {
				bb.line("Database: ", bb.ref("db:"+dxLc(db), db, "org"))
			}
		})
	}
	return n
}

// ----- actions -----

// offerButton is dxOfferButton: an offered guided fix by id.
func (b *dxBld) offerButton(add func(ui.Widget), id string) {
	if b.r == nil || b.res == nil {
		return
	}
	for i := range b.res.Offers {
		if b.res.Offers[i].ID != id {
			continue
		}
		o := b.res.Offers[i]
		r := *b.r
		bt := ui.SecondaryButton(o.Button, "", func() { b.t.d.openFix(r, &o, nil) })
		if dxBusy(r) {
			bt.Disabled, bt.Tooltip = true, "Wait for the read or change to finish."
		}
		add(bt)
		return
	}
}

func (b *dxBld) offersOf(kind string) []DxOffer {
	var out []DxOffer
	for _, o := range b.res.Offers {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out
}

// dxActOpt is dxActButton's options.
type dxActOpt struct {
	say, undo    string
	irreversible bool
	items        []string
	input        map[string]any
}

// actButton is dxActButton: a tree action opening the same preview and
// approval as a guided fix (rule 180).
func (b *dxBld) actButton(add func(ui.Widget), label, fix string, o dxActOpt) {
	if b.r == nil {
		return
	}
	undo := o.undo
	if undo == "" {
		undo = "Undo is offered under Changes made once it is done."
	}
	items := o.items
	if items == nil {
		items = []string{}
	}
	spec := map[string]any{"id": fix, "title": label, "button": label, "say": o.say, "undo": undo, "irreversible": o.irreversible, "fixed": items}
	if o.input != nil {
		spec["input"] = o.input
	}
	raw, _ := json.Marshal(spec)
	var offer DxOffer
	_ = json.Unmarshal(raw, &offer)
	r := *b.r
	bt := ui.SecondaryButton(label+"…", "", func() { b.t.d.openFix(r, &offer, nil) })
	if dxBusy(r) {
		bt.Disabled, bt.Tooltip = true, "Wait for the read or change to finish."
	}
	add(bt)
}

func (b *dxBld) underDomain(dn string) bool {
	d := dxLc(b.ad.s("domainDn"))
	dn = dxLc(dn)
	return d != "" && (dn == d || strings.HasSuffix(dn, ","+d))
}

func (b *dxBld) placeName(dn string) string {
	if dxLc(dn) == dxLc(b.ad.s("domainDn")) {
		return b.ad.s("domain")
	}
	return dxRDN(dn)
}

func (b *dxBld) containerActs(add func(ui.Widget), dn string) {
	if b.ad == nil || !b.underDomain(dn) {
		return
	}
	nm := b.placeName(dn)
	if b.blocked(dn) {
		b.actButton(add, "Allow inheritance on "+nm, "unblockinherit:"+dn, dxActOpt{say: "Policies linked above " + nm + " apply here again."})
	} else {
		b.actButton(add, "Block inheritance on "+nm, "blockinherit:"+dn, dxActOpt{say: "Policies linked above " + nm + " stop applying here, except enforced ones."})
	}
	b.actButton(add, "New OU in "+nm, "newou:"+dn, dxActOpt{say: "Makes an organizational unit in " + nm + ", protected from accidental deletion.", undo: "A new OU is not removed by this application; delete it yourself if it is not wanted.", input: map[string]any{"label": "Name of the new OU"}})
}

func (b *dxBld) linkActs(add func(ui.Widget), target string, l dxLink) {
	if !b.underDomain(target) {
		return
	}
	g := strings.ToUpper(l.id)
	gn, nm, it := b.gpoName(g), b.placeName(target), []string{g}
	if l.disabled {
		b.actButton(add, "Turn on the link at "+nm, "gplinkon:"+target, dxActOpt{items: it, say: gn + " applies at " + nm + " again."})
	} else {
		b.actButton(add, "Turn off the link at "+nm, "gplinkoff:"+target, dxActOpt{items: it, say: gn + " stops applying at " + nm + "; the link stays."})
	}
	if l.enforced {
		b.actButton(add, "Stop enforcing at "+nm, "gplinkunenforce:"+target, dxActOpt{items: it, say: "Blocked inheritance below " + nm + " can stop " + gn + " again."})
	} else {
		b.actButton(add, "Enforce at "+nm, "gplinkenforce:"+target, dxActOpt{items: it, say: gn + " applies below " + nm + " even where inheritance is blocked."})
	}
	b.actButton(add, "Remove the link at "+nm, "gplinkremove:"+target, dxActOpt{items: it, say: "The link of " + gn + " at " + nm + " is removed. The policy itself is not deleted."})
}

func (b *dxBld) objActs(add func(ui.Widget), dn string, x jv) {
	if b.ad == nil || !b.underDomain(dn) || x == nil || x.s("class") == "" {
		return
	}
	nm := x.s("displayName")
	if nm == "" {
		nm = x.s("name")
	}
	if nm == "" {
		nm = dxRDN(dn)
	}
	cl := x.s("class")
	if cl == "user" || cl == "computer" {
		if x.b("disabled") {
			b.actButton(add, "Enable "+nm, "acctenable:"+dn, dxActOpt{say: nm + " can sign in again."})
		} else {
			b.actButton(add, "Disable "+nm, "acctdisable:"+dn, dxActOpt{say: nm + " can no longer sign in. Nothing is deleted."})
		}
		if x.b("lockedAt") {
			b.actButton(add, "Unlock "+nm, "acctunlock:"+dn, dxActOpt{say: "Clears the lockout so " + nm + " can sign in.", undo: "An unlock is not undone; the account locks again after failed sign-ins."})
		}
	}
	if cl == "user" || cl == "computer" || cl == "group" {
		here := dxLc(dxParentDN(dn))
		var opts []map[string]any
		if dxLc(b.ad.s("domainDn")) != here {
			opts = append(opts, map[string]any{"value": b.ad.s("domainDn"), "label": b.ad.s("domain")})
		}
		for _, o := range b.ad.a("ous") {
			if dxLc(o.s("dn")) != here {
				opts = append(opts, map[string]any{"value": o.s("dn"), "label": o.s("dn")})
			}
		}
		b.actButton(add, "Move "+nm, "move:"+dn, dxActOpt{say: "Moves " + nm + " to another OU. Group Policy of the new OU applies to it.", input: map[string]any{"label": "Move to", "options": opts}})
	}
}

// ----- pages -----

func (b *dxBld) contentsTab(dn string) dxTab {
	return dxTab{id: "contents", label: "Contents", draw: func(bb *dxB) {
		look := b.t.look[dxLc(dn)]
		if look == nil {
			b.t.lookFolder(dn, false)
			bb.help("Reading the contents…")
			return
		}
		if look.loading {
			bb.help("Reading the contents…")
			return
		}
		if look.err != "" {
			bb.alert(look.err, "danger")
			return
		}
		if len(look.items) == 0 {
			bb.help("Nothing is in here.")
			return
		}
		var rows [][]any
		for _, it := range look.items {
			k := dxClassKind(it.s("class"))
			pre := "obj:"
			if k == "ou" || k == "container" {
				pre = "ou:"
			}
			var state any = ""
			if it.b("disabled") {
				state = dxChipV{"Off", ui.ChipNeutral}
			} else if it.b("locked") {
				state = dxChipV{"Locked", ui.ChipWarning}
			}
			rows = append(rows, []any{bb.ref(pre+dxLc(it.s("dn")), it.s("name"), "dir"), dxKindNames[k], it.s("account"), b.mt(it.s("lastLogon")), state, it.s("description")})
		}
		bb.table("", []string{"Name", "Type", "Account", "Signed in", "State", "Description"}, rows, []int{1, 3, 4}, 5)
		if look.more {
			bb.help("Showing the first 2,000.")
		}
	}}
}

func (b *dxBld) linksTab(dn string) dxTab {
	ls := b.linksOf(dn)
	return dxTab{id: "gp", label: "Group Policy", count: len(ls), hasCount: true, draw: func(bb *dxB) {
		inh := "Inherited from above"
		if b.blocked(dn) {
			inh = "Blocked: policies linked above do not apply here (unless enforced)"
		}
		bb.facts([]dxFact{{Label: "Inheritance", Value: inh}})
		var rows [][]any
		for _, l := range ls {
			ord := ""
			if l.order != 0 {
				ord = strconv.Itoa(l.order)
			}
			var enf any = "No"
			if l.enforced {
				enf = dxChipV{"Enforced", ui.ChipWarning}
			}
			var on any = dxChipV{"On", ui.ChipGood}
			if l.disabled {
				on = dxChipV{"Off", ui.ChipNeutral}
			}
			rows = append(rows, []any{ord, bb.ref("gpo:"+strings.ToUpper(l.id), b.gpoName(l.id), "gp"), enf, on})
		}
		bb.table("Linked Group Policy objects", []string{"Order", "Group Policy object", "Enforced", "Link"}, rows, nil, -1)
	}}
}

func (b *dxBld) domainPage() *dxPage {
	ad := b.ad
	fs := ad.o("fsmo")
	if fs == nil {
		fs = jv{}
	}
	pp := ad.o("passwordPolicy")
	if pp == nil {
		pp = jv{}
	}
	users, comps := ad.o("users"), ad.o("computers")
	if users == nil {
		users = jv{}
	}
	if comps == nil {
		comps = jv{}
	}
	dom := ad.s("domain")
	if ad.s("netbios") != "" {
		dom += " (" + ad.s("netbios") + ")"
	}
	pw := "At least " + strconv.Itoa(pp.i("minLength")) + " characters"
	if pp.b("complexity") {
		pw += ", complex"
	}
	lock := "no"
	if pp.i("lockoutThreshold") != 0 {
		lock = pp.s("lockoutThreshold")
	}
	pw += ", locks after " + lock + " tries"
	rb := "Off"
	if ad.b("recycleBin") {
		rb = "On"
	}
	dcs := ad.a("dcs")
	return &dxPage{kind: "domain", title: ad.s("domain"), meta: []string{ad.s("netbios"), b.level(ad, "domainLevel")},
		actions: func(add func(ui.Widget)) {
			for _, id := range []string{"recyclebin", "disableusers", "disablecomputers", "upnadd"} {
				b.offerButton(add, id)
			}
			for _, o := range b.offersOf("newtrust") {
				b.offerButton(add, o.ID)
			}
			b.containerActs(add, ad.s("domainDn"))
		},
		tabs: []dxTab{
			{id: "sum", label: "Summary", draw: func(bb *dxB) {
				bb.facts([]dxFact{{Label: "Domain", Value: dom, Copy: "domain name"}, {Label: "Distinguished name", Value: ad.s("domainDn"), Copy: "distinguished name"}, {Label: "Forest", Value: ad.s("forest")}, {Label: "Domain level", Value: b.level(ad, "domainLevel")}, {Label: "Forest level", Value: b.level(ad, "forestLevel")}, {Label: "Recycle Bin", Value: rb},
					{Label: "PDC emulator", Value: fs.s("pdc")}, {Label: "RID master", Value: fs.s("rid")}, {Label: "Infrastructure master", Value: fs.s("infrastructure")}, {Label: "Schema master", Value: fs.s("schema")}, {Label: "Domain naming master", Value: fs.s("naming")},
					{Label: "Users", Value: formatCount(users.i("enabled")) + " enabled of " + formatCount(users.i("total"))}, {Label: "Computers", Value: formatCount(comps.i("enabled")) + " enabled"}, {Label: "Password policy", Value: pw}})
				bb.findings(func(DxFinding) bool { return true })
			}},
			b.contentsTab(ad.s("domainDn")), b.linksTab(ad.s("domainDn")),
			{id: "dcs", label: "Domain controllers", count: len(dcs), hasCount: true, draw: func(bb *dxB) {
				var rows [][]any
				for _, dc := range dcs {
					f := 0
					for _, n := range dc.a("replication") {
						if n.b("result") || n.b("failures") {
							f++
						}
					}
					var st any = dxChipV{"OK", ui.ChipGood}
					if dc.s("error") != "" {
						st = dxChipV{"Not read", ui.ChipDanger}
					} else if f > 0 {
						st = dxChipV{strconv.Itoa(f) + " failing", ui.ChipDanger}
					}
					rows = append(rows, []any{bb.ref("dc:"+dxLc(dc.s("name")), dc.s("name"), "sites"), dc.s("os"), dc.s("site"), yesNo(dc.b("gc")), st})
				}
				bb.table("", []string{"Name", "Windows", "Site", "Global catalog", "Replication"}, rows, nil, -1)
			}}}}
}

// containerPage is dxContainerPage: an OU or container, opening at its
// contents as Active Directory Users and Computers does.
func (b *dxBld) containerPage(dn, kind, view string) *dxPage {
	if b.ad == nil {
		return &dxPage{kind: kind, title: dxRDN(dn), tabs: []dxTab{b.contentsTab(dn)}}
	}
	if dxLc(dn) == dxLc(b.ad.s("domainDn")) {
		p := b.domainPage()
		if view == "gp" {
			p.tab = "gp"
		}
		return p
	}
	var ou jv
	for _, o := range b.ad.a("ous") {
		if dxLc(o.s("dn")) == dxLc(dn) {
			ou = o
		}
	}
	plain := kind == "container"
	tabs := []dxTab{b.contentsTab(dn), {id: "sum", label: "Summary", draw: func(bb *dxB) {
		facts := []dxFact{{Label: "Name", Value: dxRDN(dn)}, {Label: "Location", Value: dn}}
		if !plain {
			inh := "Inherited"
			if b.blocked(dn) {
				inh = "Blocked"
			}
			facts = append(facts, dxFact{Label: "Linked policies", Value: strconv.Itoa(len(b.linksOf(dn)))}, dxFact{Label: "Inheritance", Value: inh})
		}
		bb.facts(facts)
		bb.objectFacts(dn)
	}}}
	if !plain {
		tabs = append(tabs, b.linksTab(dn))
	}
	title, meta := dxRDN(dn), dn
	if ou != nil {
		title, meta = ou.s("name"), ou.s("dn")
	}
	if co := b.t.obj[dxLc(dn)]; co != nil && co.data != nil {
		if co.data.s("name") != "" {
			title = co.data.s("name")
		}
		if co.data.s("dn") != "" {
			meta = co.data.s("dn")
		}
	}
	tab := "contents"
	if view == "gp" {
		tab = "gp"
	}
	p := &dxPage{kind: kind, title: title, meta: []string{meta}, tab: tab, tabs: tabs}
	if !plain {
		p.actions = func(add func(ui.Widget)) { b.containerActs(add, dn) }
	}
	return p
}

// needObj is dxNeedObj: the object in full, or the reading line.
func (b *dxBld) needObj(bb *dxB, dn string) jv {
	o := b.t.obj[dxLc(dn)]
	if o == nil {
		b.t.lookObject(dn, false)
	}
	if o == nil || o.loading {
		bb.help("Reading the details…")
		return nil
	}
	if o.err != "" {
		bb.alert(o.err, "danger")
		return nil
	}
	if o.data == nil {
		return jv{}
	}
	return o.data
}

func (b *dxBld) when(t, none string) string {
	if s := b.mt(t); s != "" {
		return s
	}
	return none
}

func (b *dxBld) pre2000(x jv) string {
	if x.s("account") == "" {
		return ""
	}
	if nb := b.ad.s("netbios"); nb != "" {
		return nb + "\\" + x.s("account")
	}
	return x.s("account")
}

var dxUAC = map[string]int{"reversible": 0x80, "smartcard": 0x40000, "delegation": 0x80000, "sensitive": 0x100000, "des": 0x200000, "nopreauth": 0x400000, "notrequired": 0x20, "constrained": 0x1000000, "dc": 0x2000}

func dxHasUAC(x jv, k string) bool { return x.i("uac")&dxUAC[k] != 0 }

func (b *dxBld) objBadges(x jv) []dxBadge {
	k := dxClassKind(x.s("class"))
	var out []dxBadge
	if k == "group" {
		sc := x.s("scope")
		if sc == "" {
			sc = "Group"
		}
		ty := "Distribution"
		if x.b("security") {
			ty = "Security"
		}
		return []dxBadge{{sc, ui.ChipNeutral}, {ty, ui.ChipNeutral}}
	}
	if k == "contact" {
		return nil
	}
	if x.b("disabled") {
		out = append(out, dxBadge{"Disabled", ui.ChipDanger})
	} else {
		out = append(out, dxBadge{"Enabled", ui.ChipGood})
	}
	if k == "computer" && dxHasUAC(x, "dc") {
		out = append(out, dxBadge{"Domain controller", ui.ChipNeutral})
	}
	if x.b("lockedAt") {
		out = append(out, dxBadge{"Locked", ui.ChipDanger})
	}
	if ae := x.s("accountExpires"); ae != "" {
		if t, err := time.Parse(time.RFC3339, ae); err == nil {
			if t.Before(b.now) {
				out = append(out, dxBadge{"Account expired", ui.ChipDanger})
			} else {
				tone := ui.ChipNeutral
				if t.Sub(b.now) < 30*24*time.Hour {
					tone = ui.ChipWarning
				}
				out = append(out, dxBadge{"Expires " + t.Local().Format("2006-01-02"), tone})
			}
		}
	}
	if k == "user" {
		if x.b("mustChangePassword") {
			out = append(out, dxBadge{"Must change password", ui.ChipWarning})
		} else if x.b("passwordExpired") {
			out = append(out, dxBadge{"Password expired", ui.ChipDanger})
		}
		if x.b("passwordNeverExpires") {
			out = append(out, dxBadge{"Password never expires", ui.ChipWarning})
		}
	}
	return out
}

func dxStrs(l []string) string { return strings.Join(l, "\n") }

func (b *dxBld) generalUser(bb *dxB, x jv) {
	k := dxClassKind(x.s("class"))
	disp := x.s("displayName")
	if disp == "" {
		disp = x.s("name")
	}
	var addrs []string
	for _, a := range x.sa("proxyAddresses") {
		if strings.HasPrefix(a, "SMTP:") {
			addrs = append(addrs, a[5:]+" (primary)")
		} else {
			addrs = append(addrs, strings.TrimPrefix(a, "smtp:"))
		}
	}
	secs := []dxSec{
		{Title: "Name", Facts: []dxFact{{Label: "Display name", Value: disp, Copy: "name"}, {Label: "First name", Value: x.s("givenName")}, {Label: "Initials", Value: x.s("initials")}, {Label: "Last name", Value: x.s("sn")}, {Label: "Description", Value: x.s("description")}}},
		{Title: "Contact", Facts: []dxFact{{Label: "Office", Value: x.s("office")}, {Label: "Telephone", Value: x.s("phone"), Copy: "telephone number"}, {Label: "Other telephones", Value: dxStrs(x.sa("otherPhones"))}, {Label: "E-mail", Value: x.s("mail"), Copy: "e-mail address"}, {Label: "Web page", Value: x.s("webPage"), Copy: "web page"}, {Label: "Other web pages", Value: dxStrs(x.sa("otherWebPages"))}}},
		{Title: "E-mail addresses", Facts: []dxFact{{Label: "Alias", Value: x.s("alias")}, {Label: "Addresses", Value: dxStrs(addrs)}}},
	}
	if k == "user" {
		pw := b.when(x.s("passwordSet"), "")
		if pw == "" && x.b("mustChangePassword") {
			pw = "Must change at next sign-in"
		}
		groups := len(x.sa("memberOf"))
		if x.s("primaryGroup") != "" {
			groups++
		}
		secs = append(secs, dxSec{Title: "At a glance", Facts: []dxFact{{Label: "Signs in as", Value: x.s("upn"), Copy: "sign-in name"}, {Label: "Last sign-in", Value: b.when(x.s("lastLogon"), "Never")}, {Label: "Password set", Value: pw}, {Label: "Groups", Value: strconv.Itoa(groups)}}})
	}
	bb.add(dxSecsW(secs, ""))
}

func (b *dxBld) accountTab(bb *dxB, x jv) {
	k := dxClassKind(x.s("class"))
	pw := ""
	switch {
	case x.b("mustChangePassword"):
		pw = "Must be changed at the next sign-in"
	case x.b("passwordNeverExpires"):
		pw = "Never expires"
	case x.s("passwordExpires") != "":
		pw = b.mt(x.s("passwordExpires"))
		if x.b("passwordExpired") {
			pw = "Expired " + pw
		}
	}
	var ws []string
	for _, w := range strings.Split(x.s("workstations"), ",") {
		if w != "" {
			ws = append(ws, w)
		}
	}
	logTo := "All computers"
	if len(ws) > 0 {
		logTo = strings.Join(ws, ", ")
	}
	locked := "No"
	if x.s("lockedAt") != "" {
		locked = "Since " + b.mt(x.s("lockedAt"))
	}
	bad := "0"
	if x.i("badPasswordCount") != 0 {
		bad = x.s("badPasswordCount")
		if x.s("badPasswordAt") != "" {
			bad += ", last " + b.mt(x.s("badPasswordAt"))
		}
	}
	count := ""
	if x.i("logonCount") != 0 {
		count = formatCount(x.i("logonCount"))
	}
	acct := "Enabled"
	if x.b("disabled") {
		acct = "Disabled"
	}
	set := b.when(x.s("passwordSet"), "")
	if x.b("mustChangePassword") {
		set = "Not set yet"
	}
	exp := "Never"
	if x.s("accountExpires") != "" {
		exp = b.mt(x.s("accountExpires"))
	}
	hours, grid := "", ui.Widget(nil)
	if k == "user" {
		hours = dxHoursText(x.s("logonHours"), b.now)
		grid = dxHoursGrid(x.s("logonHours"), b.now)
	}
	var opts []dxOpt
	if k == "user" {
		opts = []dxOpt{{"User must change password at next sign-in", x.b("mustChangePassword")}, {"Account is disabled", x.b("disabled")}, {"Password never expires", x.b("passwordNeverExpires")}, {"Store password using reversible encryption", dxHasUAC(x, "reversible")}, {"Smart card is required for interactive sign-in", dxHasUAC(x, "smartcard")}, {"Account is sensitive and cannot be delegated", dxHasUAC(x, "sensitive")}, {"Use only Kerberos DES encryption types", dxHasUAC(x, "des")}, {"Do not require Kerberos preauthentication", dxHasUAC(x, "nopreauth")}, {"Password not required", dxHasUAC(x, "notrequired")}}
	} else {
		opts = []dxOpt{{"Account is disabled", x.b("disabled")}, {"Trusted for delegation to any service", dxHasUAC(x, "delegation")}, {"Trusted for delegation to specified services", dxHasUAC(x, "constrained")}}
	}
	bb.add(dxSecsW([]dxSec{
		{Title: "Sign-in names", Facts: []dxFact{{Label: "Sign-in name", Value: x.s("upn"), Copy: "sign-in name"}, {Label: "Pre-Windows 2000 name", Value: b.pre2000(x), Copy: "pre-Windows 2000 name"}, {Label: "Account name", Value: x.s("account"), Copy: "account name"}}},
		{Title: "Status", Facts: []dxFact{{Label: "Account", Value: acct}, {Label: "Locked out", Value: locked}, {Label: "Bad password tries", Value: bad}, {Label: "Last sign-in", Value: b.when(x.s("lastLogon"), "Never")}, {Label: "Sign-ins counted", Value: count}},
			Extra: discHelp("Last sign-in can lag up to 14 days, and bad password tries and sign-ins are counted by the domain controller that answered.")},
		{Title: "Password", Facts: []dxFact{{Label: "Last set", Value: set}, {Label: "Expires", Value: pw}}},
		{Title: "Restrictions", Facts: []dxFact{{Label: "Account expires", Value: exp}, {Label: "Log on to", Value: logTo}, {Label: "Sign-in hours", Value: hours}}, Extra: grid},
		{Title: "Account options", Extra: &dxOptsW{Items: opts}},
	}, ""))
}

func (b *dxBld) profileTab(bb *dxB, x jv) {
	home := x.s("homeDirectory")
	if x.s("homeDrive") != "" {
		home = "Connect " + x.s("homeDrive") + " to " + x.s("homeDirectory")
	}
	bb.add(dxSecsW([]dxSec{{Title: "User profile", Facts: []dxFact{{Label: "Profile path", Value: x.s("profilePath"), Copy: "profile path"}, {Label: "Logon script", Value: x.s("logonScript"), Copy: "logon script"}}},
		{Title: "Home folder", Facts: []dxFact{{Label: "Home folder", Value: home}, {Label: "Path", Value: x.s("homeDirectory"), Copy: "home folder path"}}}}, "No profile path, logon script or home folder is set."))
}

func dxAddressLines(x jv) string {
	po := ""
	if x.s("poBox") != "" {
		po = "PO Box " + x.s("poBox")
	}
	return dxJoin([]string{x.s("street"), po, dxJoin([]string{x.s("city"), dxJoin([]string{x.s("state"), x.s("postalCode")}, " ")}, ", "), x.s("country")}, "\n")
}

func (b *dxBld) addressTab(bb *dxB, x jv) {
	a := dxAddressLines(x)
	var pre ui.Widget
	if a != "" {
		l := ui.Text(a, 12, ui.WeightNormal, ui.ToneText)
		l.Wrap, l.Shrink = true, true
		box := ui.HBox(6, l, ui.Spacer(), newDxCopy(a, "address"))
		box.Align = ui.AlignStart
		box.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, Radius: 6, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Padding: ui.Uniform(8)}
		}
		pre = box
	}
	country := x.s("country")
	if x.s("countryCode") != "" {
		if country != "" {
			country += " (" + x.s("countryCode") + ")"
		} else {
			country = x.s("countryCode")
		}
	}
	bb.add(dxSecsW([]dxSec{{Title: "Address", Facts: []dxFact{{Label: "Street", Value: x.s("street")}, {Label: "PO box", Value: x.s("poBox")}, {Label: "City", Value: x.s("city")}, {Label: "State or province", Value: x.s("state")}, {Label: "Postal code", Value: x.s("postalCode")}, {Label: "Country", Value: country}}, Extra: pre}}, "No address is set."))
}

func (b *dxBld) phonesTab(bb *dxB, x jv) {
	bb.add(dxSecsW([]dxSec{
		{Title: "Numbers", Facts: []dxFact{{Label: "Office", Value: x.s("phone"), Copy: "telephone number"}, {Label: "Home", Value: x.s("homePhone"), Copy: "home telephone"}, {Label: "Mobile", Value: x.s("mobile"), Copy: "mobile number"}, {Label: "Pager", Value: x.s("pager")}, {Label: "Fax", Value: x.s("fax")}, {Label: "IP phone", Value: x.s("ipPhone")}}},
		{Title: "Other numbers", Facts: []dxFact{{Label: "Office", Value: dxStrs(x.sa("otherPhones"))}, {Label: "Home", Value: dxStrs(x.sa("otherHomePhones"))}, {Label: "Mobile", Value: dxStrs(x.sa("otherMobiles"))}, {Label: "Pager", Value: dxStrs(x.sa("otherPagers"))}, {Label: "Fax", Value: dxStrs(x.sa("otherFaxes"))}, {Label: "IP phone", Value: dxStrs(x.sa("otherIpPhones"))}}},
		{Title: "Notes", Facts: []dxFact{{Label: "Notes", Value: x.s("notes")}}},
	}, "No telephone numbers or notes are set."))
}

// dnLink is dxDNLink: the name as a link with Copy of the whole name.
func (bb *dxB) dnLink(d string) ui.Widget {
	row := ui.HBox(4, bb.ref("obj:"+dxLc(d), dxRDN(d), "dir"), newDxCopy(d, "distinguished name of "+dxRDN(d)))
	return row
}

func (b *dxBld) orgTab(bb *dxB, x jv) {
	var mgr ui.Widget
	if x.s("manager") != "" {
		mgr = bb.dnLink(x.s("manager"))
	}
	bb.add(dxSecsW([]dxSec{{Title: "Job", Facts: []dxFact{{Label: "Job title", Value: x.s("title")}, {Label: "Department", Value: x.s("department")}, {Label: "Company", Value: x.s("company")}, {Label: "Employee ID", Value: x.s("employeeId")}, {Label: "Employee number", Value: x.s("employeeNumber")}, {Label: "Employee type", Value: x.s("employeeType")}}},
		{Title: "Manager", Facts: []dxFact{{Label: "Manager", W: mgr}}}}, "No job title, department, company or manager is set."))
	if dr := x.sa("directReports"); len(dr) > 0 {
		var rows [][]any
		for _, d := range dr {
			rows = append(rows, []any{bb.ref("obj:"+dxLc(d), dxRDN(d), "dir"), dxParentDN(d)})
		}
		bb.table("Direct reports ("+formatCount(len(dr))+")", []string{"Name", "Location"}, rows, nil, -1)
	}
}

func (b *dxBld) memberOfTab(bb *dxB, x jv) {
	var rows [][]any
	if pg := x.s("primaryGroup"); pg != "" {
		rows = append(rows, []any{bb.ref("obj:"+dxLc(pg), dxRDN(pg), "dir"), dxChipV{"Primary group", ui.ChipGood}, dxParentDN(pg)})
	}
	for _, d := range x.sa("memberOf") {
		rows = append(rows, []any{bb.ref("obj:"+dxLc(d), dxRDN(d), "dir"), "Member", dxParentDN(d)})
	}
	if len(rows) == 0 {
		bb.help("Not a member of any group.")
		return
	}
	bb.table("", []string{"Group", "Kind", "Location"}, rows, nil, -1)
}

func (b *dxBld) dialinTab(bb *dxB, x jv) {
	acc := "Control access through NPS Network Policy"
	switch x.s("dialin") {
	case "TRUE":
		acc = "Allow access"
	case "FALSE":
		acc = "Deny access"
	}
	cb := x.s("callback")
	if cb == "" {
		cb = "No callback"
	}
	ip := x.s("framedIp")
	if ip == "" {
		ip = "Assigned by the server"
	}
	bb.add(dxSecsW([]dxSec{{Title: "Network access permission", Facts: []dxFact{{Label: "Access", Value: acc}}},
		{Title: "Callback and addresses", Facts: []dxFact{{Label: "Verify caller ID", Value: dxStrs(x.sa("callingStation"))}, {Label: "Callback number", Value: cb}, {Label: "Static IP address", Value: ip}}}}, ""))
}

func (b *dxBld) managedByTab(bb *dxB, x jv) {
	if x.s("managedBy") == "" {
		bb.help("Nobody is set as the manager.")
		return
	}
	m := x.o("managedByInfo")
	if m == nil {
		m = jv{}
	}
	bb.add(dxSecsW([]dxSec{{Title: "Manager", Facts: []dxFact{{Label: "Name", W: bb.dnLink(x.s("managedBy"))}, {Label: "Office", Value: m.s("office")}, {Label: "Street", Value: m.s("street")}, {Label: "City", Value: m.s("city")}, {Label: "State or province", Value: m.s("state")}, {Label: "Country", Value: m.s("country")}, {Label: "Telephone", Value: m.s("phone"), Copy: "telephone number"}, {Label: "Fax", Value: m.s("fax")}, {Label: "E-mail", Value: m.s("mail"), Copy: "e-mail address"}}}}, ""))
}

func (b *dxBld) objectTab(bb *dxB, x jv, dn string) {
	d := x.s("dn")
	if d == "" {
		d = dn
	}
	bb.add(dxSecsW([]dxSec{{Title: "Object", Facts: []dxFact{{Label: "Canonical name", Value: x.s("canonicalName"), Copy: "canonical name"}, {Label: "Distinguished name", Value: d, Copy: "distinguished name"}, {Label: "Object class", Value: x.s("class")}, {Label: "Object GUID", Value: x.s("guid"), Copy: "object GUID"}, {Label: "SID", Value: x.s("sid"), Copy: "SID"}}},
		{Title: "History", Facts: []dxFact{{Label: "Created", Value: b.mt(x.s("created"))}, {Label: "Changed", Value: b.mt(x.s("changed"))}, {Label: "USN when created", Value: x.s("usnCreated")}, {Label: "USN now", Value: x.s("usnChanged")}}},
		{Title: "Service principal names", Facts: []dxFact{{Label: "Names", Value: dxStrs(x.sa("spns"))}}}}, ""))
}

func (b *dxBld) groupGeneral(bb *dxB, x jv) {
	ty := "Distribution"
	if x.b("security") {
		ty = "Security"
	}
	members := formatCount(len(x.sa("members")))
	if x.b("membersMore") {
		members += " or more"
	}
	bb.add(dxSecsW([]dxSec{{Title: "Group", Facts: []dxFact{{Label: "Name", Value: x.s("name"), Copy: "name"}, {Label: "Pre-Windows 2000 name", Value: b.pre2000(x), Copy: "pre-Windows 2000 name"}, {Label: "Description", Value: x.s("description")}, {Label: "E-mail", Value: x.s("mail"), Copy: "e-mail address"}}},
		{Title: "Scope and type", Facts: []dxFact{{Label: "Group scope", Value: x.s("scope")}, {Label: "Group type", Value: ty}, {Label: "Members", Value: members}, {Label: "Member of", Value: formatCount(len(x.sa("memberOf")))}}},
		{Title: "Notes", Facts: []dxFact{{Label: "Notes", Value: x.s("notes")}}}}, ""))
}

func (b *dxBld) computerGeneral(bb *dxB, x jv) {
	role := "Workstation or server"
	if dxHasUAC(x, "dc") {
		role = "Domain controller"
	}
	acct := "Enabled"
	if x.b("disabled") {
		acct = "Disabled"
	}
	bb.add(dxSecsW([]dxSec{{Title: "Computer", Facts: []dxFact{{Label: "Name", Value: x.s("name"), Copy: "name"}, {Label: "Pre-Windows 2000 name", Value: b.pre2000(x), Copy: "pre-Windows 2000 name"}, {Label: "DNS name", Value: x.s("dnsName"), Copy: "DNS name"}, {Label: "Role", Value: role}, {Label: "Description", Value: x.s("description")}, {Label: "Location", Value: x.s("location")}}},
		{Title: "Operating system", Facts: []dxFact{{Label: "Name", Value: x.s("os")}, {Label: "Version", Value: x.s("osVersion")}, {Label: "Service pack", Value: x.s("osServicePack")}}},
		{Title: "Account", Facts: []dxFact{{Label: "Account", Value: acct}, {Label: "Last sign-in", Value: b.when(x.s("lastLogon"), "Never")}, {Label: "Password set", Value: b.when(x.s("passwordSet"), "")}}}}, ""))
}

// adObjectPage is dxADObjectPage: a user, group, computer or contact with
// Active Directory Users and Computers' property tabs.
func (b *dxBld) adObjectPage(dn, k string, it jv) *dxPage {
	if it == nil {
		it = jv{}
	}
	T := func(id, label string, fn func(*dxB, jv), count int, has bool) dxTab {
		return dxTab{id: id, label: label, count: count, hasCount: has, draw: func(bb *dxB) {
			if x := b.needObj(bb, dn); x != nil {
				fn(bb, x)
			}
		}}
	}
	var ld jv
	if lo := b.t.obj[dxLc(dn)]; lo != nil && !lo.loading && lo.err == "" {
		ld = lo.data
	}
	general := dxTab{id: "general", label: "General", draw: func(bb *dxB) {
		o := b.t.obj[dxLc(dn)]
		if o == nil {
			b.t.lookObject(dn, false)
		}
		if o == nil || o.loading {
			bb.facts([]dxFact{{Label: "Name", Value: it.s("name"), Copy: "name"}, {Label: "Account", Value: it.s("account"), Copy: "account name"}, {Label: "Distinguished name", Value: dn, Copy: "distinguished name"}, {Label: "Location", Value: dxParentDN(dn), Copy: "location"}})
			bb.help("Reading the details…")
			return
		}
		x := b.needObj(bb, dn)
		if x == nil {
			return
		}
		switch k {
		case "group":
			b.groupGeneral(bb, x)
		case "computer":
			b.computerGeneral(bb, x)
		default:
			b.generalUser(bb, x)
		}
	}}
	mcount, mhas := 0, false
	if ld != nil {
		mcount, mhas = len(ld.sa("memberOf")), true
		if ld.s("primaryGroup") != "" {
			mcount++
		}
	}
	obj := func(bb *dxB, x jv) { b.objectTab(bb, x, dn) }
	var tabs []dxTab
	switch k {
	case "group":
		mc, mh := 0, false
		if ld != nil {
			mc, mh = len(ld.sa("members")), true
		}
		tabs = []dxTab{general, {id: "members", label: "Members", count: mc, hasCount: mh, draw: func(bb *dxB) {
			x := b.needObj(bb, dn)
			if x == nil {
				return
			}
			m := x.sa("members")
			if len(m) == 0 {
				bb.help("This group has no members.")
				return
			}
			var rows [][]any
			for _, d := range m {
				rows = append(rows, []any{bb.ref("obj:"+dxLc(d), dxRDN(d), "dir"), dxParentDN(d)})
			}
			bb.table("", []string{"Member", "Location"}, rows, nil, -1)
			if x.b("membersMore") {
				bb.help("Showing the first 1,500 members.")
			}
		}}, T("memberof", "Member of", b.memberOfTab, mcount, mhas), T("managedby", "Managed by", b.managedByTab, 0, false), T("object", "Object", obj, 0, false)}
	case "computer":
		tabs = []dxTab{general, T("account", "Delegation", b.accountTab, 0, false), T("memberof", "Member of", b.memberOfTab, mcount, mhas), T("managedby", "Managed by", b.managedByTab, 0, false), T("object", "Object", obj, 0, false)}
	case "contact":
		tabs = []dxTab{general, T("address", "Address", b.addressTab, 0, false), T("phones", "Telephones", b.phonesTab, 0, false), T("org", "Organization", b.orgTab, 0, false), T("memberof", "Member of", b.memberOfTab, mcount, mhas), T("object", "Object", obj, 0, false)}
	default:
		tabs = []dxTab{general, T("account", "Account", b.accountTab, 0, false), T("address", "Address", b.addressTab, 0, false), T("profile", "Profile", b.profileTab, 0, false), T("phones", "Telephones", b.phonesTab, 0, false), T("org", "Organization", b.orgTab, 0, false), T("memberof", "Member of", b.memberOfTab, mcount, mhas), T("dialin", "Dial-in", b.dialinTab, 0, false), T("object", "Object", obj, 0, false)}
	}
	title := dxRDN(dn)
	for _, s := range []string{it.s("name"), it.s("displayName")} {
		if s != "" {
			title = s
		}
	}
	if ld != nil {
		if s := ld.s("name"); s != "" {
			title = s
		}
		if s := ld.s("displayName"); s != "" {
			title = s
		}
	}
	p := &dxPage{kind: k, title: title, meta: []string{dxParentDN(dn)}, tabs: tabs}
	if ld != nil {
		p.badges = b.objBadges(ld)
	}
	p.actions = func(add func(ui.Widget)) {
		if ld != nil && b.res != nil {
			b.objActs(add, dn, ld)
		}
	}
	p.ensure = func() { b.t.ensurePath(dn) }
	return p
}

// ensurePath is dxEnsurePath: every container above an object found by a
// link is opened and read.
func (t *dxTree) ensurePath(dn string) {
	for p := dxParentDN(dn); p != "" && dxDNDC.MatchString(p); p = dxParentDN(p) {
		if !t.opened["ou:"+dxLc(p)] {
			t.opened["ou:"+dxLc(p)] = true
		}
		if t.look[dxLc(p)] == nil {
			t.lookFolder(p, false)
		}
	}
}

func (b *dxBld) stalePage(a jv, k string) *dxPage {
	name := a.s("name")
	if name == "" {
		name = a.s("account")
	}
	last := b.mt(a.s("lastLogon"))
	if last == "" {
		last = "Never"
	}
	p := simplePage(k, name, []string{"Not used for 90 days or more"}, []dxFact{{Label: "Account", Value: a.s("account"), Copy: "account name"}, {Label: "Name", Value: a.s("name"), Copy: "name"}, {Label: "Windows", Value: a.s("os")}, {Label: "Last sign-in", Value: last}}, func(bb *dxB) {
		bb.help("Turning it off is offered with the other accounts not used; nothing is deleted.")
	})
	p.actions = func(add func(ui.Widget)) {
		id := "disablecomputers"
		if k == "user" {
			id = "disableusers"
		}
		b.offerButton(add, id)
	}
	return p
}

type dxAt struct {
	target string
	link   dxLink
}

func (b *dxBld) gpoPage(g jv, at *dxAt) *dxPage {
	type place struct {
		target, label      string
		order              int
		enforced, disabled bool
	}
	var places []place
	if det := g.a("linkDetails"); len(det) > 0 {
		for _, d := range det {
			places = append(places, place{d.s("target"), d.s("label"), d.i("order"), d.b("enforced"), d.b("disabled")})
		}
	} else {
		for _, t := range g.sa("links") {
			lab := ""
			if strings.HasPrefix(t, "Site ") {
				lab = t
			}
			places = append(places, place{target: t, label: lab})
		}
	}
	wmi := "None"
	if g.b("wmi") {
		wmi = "Yes"
	}
	facts := []dxFact{{Label: "Name", Value: g.s("name"), Copy: "policy name"}, {Label: "ID", Value: g.s("id"), Copy: "policy ID"}, {Label: "Status", Value: dxGPStatus(g.i("flags"))}, {Label: "Version", Value: dxGPVersion(g.i("version"))}, {Label: "WMI filter", Value: wmi}, {Label: "Created", Value: b.mt(g.s("created"))}, {Label: "Changed", Value: b.mt(g.s("changed"))}}
	if at != nil {
		s := "At "
		if at.link.order != 0 {
			s = "Order " + strconv.Itoa(at.link.order) + " at "
		}
		s += b.placeName(at.target)
		if at.link.enforced {
			s += ", enforced"
		}
		if at.link.disabled {
			s += ", link turned off"
		}
		facts = append([]dxFact{{Label: "This link", Value: s}}, facts...)
	}
	linked := "Not linked"
	if len(places) > 0 {
		linked = strconv.Itoa(len(places)) + " links"
	}
	title := g.s("name")
	if title == "" {
		title = g.s("id")
	}
	return &dxPage{kind: "gpo", title: title, meta: []string{dxGPStatus(g.i("flags")), linked},
		actions: func(add func(ui.Widget)) {
			if at != nil {
				b.linkActs(add, at.target, at.link)
			}
		},
		tabs: []dxTab{{id: "sum", label: "Summary", draw: func(bb *dxB) {
			bb.facts(facts)
			if g.i("flags") == 3 {
				bb.help("All settings of this policy are turned off, so it does nothing where it is linked.")
			}
		}}, {id: "links", label: "Links", count: len(places), hasCount: true, draw: func(bb *dxB) {
			var rows [][]any
			for _, d := range places {
				lab := d.label
				if lab == "" {
					lab = b.placeName(d.target)
				}
				id := "gpou:" + dxLc(d.target)
				if strings.HasPrefix(lab, "Site ") {
					id = "gpsite:" + dxLc(lab[5:])
				}
				ord := ""
				if d.order != 0 {
					ord = strconv.Itoa(d.order)
				}
				var enf any = "No"
				if d.enforced {
					enf = dxChipV{"Enforced", ui.ChipWarning}
				}
				var on any = dxChipV{"On", ui.ChipGood}
				if d.disabled {
					on = dxChipV{"Off", ui.ChipNeutral}
				}
				rows = append(rows, []any{bb.ref(id, lab, "gp"), ord, enf, on})
			}
			bb.table("", []string{"Linked at", "Order", "Enforced", "Link"}, rows, nil, -1)
		}}}}
}

func (b *dxBld) sitePage(s jv) *dxPage {
	return &dxPage{kind: "site", title: s.s("name"), meta: []string{strconv.Itoa(len(s.sa("dcs"))) + " domain controllers", strconv.Itoa(len(s.sa("subnets"))) + " subnets"},
		actions: func(add func(ui.Widget)) {
			b.offerButton(add, "newsubnet:"+s.s("name"))
			b.offerButton(add, "newsite")
		},
		tabs: []dxTab{{id: "sum", label: "Summary", draw: func(bb *dxB) {
			var rows [][]any
			for _, n := range s.sa("dcs") {
				rows = append(rows, []any{bb.ref("dc:"+dxLc(n), n, "sites")})
			}
			bb.table("Domain controllers", []string{"Name"}, rows, nil, -1)
			rows = nil
			for _, x := range s.sa("subnets") {
				rows = append(rows, []any{x})
			}
			bb.table("Subnets", []string{"Subnet"}, rows, nil, -1)
			rows = nil
			for _, l := range b.ad.a("siteLinks") {
				for _, x := range l.sa("sites") {
					if dxLc(x) == dxLc(s.s("name")) {
						rows = append(rows, []any{bb.ref("slink:"+dxLc(l.s("name")), l.s("name"), "sites"), l.s("cost")})
						break
					}
				}
			}
			bb.table("Site links", []string{"Site link", "Cost"}, rows, nil, -1)
		}}}}
}

func (b *dxBld) dcPage(dc jv) *dxPage {
	rep := dc.a("replication")
	site, gc, ro := "", "", ""
	if dc.s("site") != "" {
		site = "Site " + dc.s("site")
	}
	if dc.b("gc") {
		gc = "Global catalog"
	}
	if dc.b("rodc") {
		ro = "Read-only"
	}
	return &dxPage{kind: "dc", title: dc.s("name"), meta: []string{dc.s("os"), site, gc, ro},
		actions: func(add func(ui.Widget)) { b.offerButton(add, "gc:"+dc.s("name")) },
		tabs: []dxTab{{id: "sum", label: "Summary", draw: func(bb *dxB) {
			if dc.s("error") != "" {
				bb.alert("Not read: "+dc.s("error"), "danger")
			}
			bb.facts([]dxFact{{Label: "DNS name", Value: dc.s("dns"), Copy: "DNS name"}, {Label: "Windows", Value: dxJoin([]string{dc.s("os"), dc.s("version")}, " ")}, {Label: "Site", Value: dc.s("site")}, {Label: "Global catalog", Value: yesNo(dc.b("gc"))}, {Label: "Read-only", Value: yesNo(dc.b("rodc"))}, {Label: "Addresses", Value: strings.Join(dc.sa("addresses"), ", ")}, {Label: "Answers", Value: yesNo(dc.b("reachable"))}})
			var roles []string
			fs := b.ad.o("fsmo")
			for _, k := range []string{"pdc", "rid", "infrastructure", "schema", "naming"} {
				if fs != nil && strings.HasPrefix(dxLc(fs.s(k)), dxLc(dc.s("name"))) {
					roles = append(roles, k)
				}
			}
			if len(roles) > 0 {
				bb.facts([]dxFact{{Label: "Operations master roles", Value: strings.Join(roles, ", ")}})
			}
			bb.findings(func(f DxFinding) bool { return strings.Contains(dxLc(f.Say+" "+f.Evidence), dxLc(dc.s("name"))) })
		}}, {id: "rep", label: "Replication", count: len(rep), hasCount: true, draw: func(bb *dxB) {
			var rows [][]any
			for _, n := range rep {
				var st any = dxChipV{"OK", ui.ChipGood}
				if n.b("result") || n.b("failures") {
					f := n.i("failures")
					if f == 0 {
						f = 1
					}
					st = dxChipV{strconv.Itoa(f) + " failing", ui.ChipDanger}
				}
				rows = append(rows, []any{n.s("partner"), n.s("nc"), b.when(n.s("lastSuccess"), "Never"), st})
			}
			bb.table("", []string{"Partner", "Naming context", "Last success", "Result"}, rows, nil, -1)
		}}}}
}

func (b *dxBld) exOrgPage() *dxPage {
	ex := b.ex
	org := ex.s("organization")
	if org == "" {
		org = "Exchange organization"
	}
	hy := "No"
	if ex.has("hybrid") {
		hy = "Configured"
	}
	return simplePage("exorg", org, []string{strconv.Itoa(len(ex.a("servers"))) + " servers", formatCount(ex.i("mailboxCount")) + " mailboxes"},
		[]dxFact{{Label: "Organization", Value: ex.s("organization")}, {Label: "Servers", Value: strconv.Itoa(len(ex.a("servers")))}, {Label: "Databases", Value: strconv.Itoa(len(ex.a("databases")))}, {Label: "Mailboxes", Value: formatCount(ex.i("mailboxCount"))}, {Label: "Mailbox data", Value: formatBytesShort(ex.n("mailboxBytes"))}, {Label: "Hybrid", Value: hy}},
		func(bb *dxB) { bb.findings(func(DxFinding) bool { return true }) })
}

func (b *dxBld) exServerPage(s jv) *dxPage {
	ex := b.ex
	mine := func(l []jv) []jv {
		var out []jv
		for _, x := range l {
			if dxLc(x.s("server")) == dxLc(s.s("name")) {
				out = append(out, x)
			}
		}
		return out
	}
	dbs, recv, certs, urls := mine(ex.a("databases")), mine(ex.a("receiveConnectors")), mine(ex.a("certificates")), mine(ex.a("urls"))
	return &dxPage{kind: "exserver", title: s.s("name"), meta: []string{s.s("version"), s.s("roles")}, tabs: []dxTab{
		{id: "sum", label: "Summary", draw: func(bb *dxB) {
			bb.facts([]dxFact{{Label: "DNS name", Value: s.s("fqdn"), Copy: "DNS name"}, {Label: "Version", Value: s.s("version")}, {Label: "Edition", Value: s.s("edition")}, {Label: "Roles", Value: s.s("roles")}, {Label: "Site", Value: s.s("site")}})
			bb.findings(func(f DxFinding) bool { return strings.Contains(dxLc(f.Say+" "+f.Evidence), dxLc(s.s("name"))) })
		}},
		{id: "dbs", label: "Databases", count: len(dbs), hasCount: true, draw: func(bb *dxB) {
			var rows [][]any
			for _, d := range dbs {
				var m any = dxChipV{"No", ui.ChipDanger}
				if d.b("mounted") {
					m = dxChipV{"Yes", ui.ChipGood}
				}
				rows = append(rows, []any{bb.ref("db:"+dxLc(d.s("name")), d.s("name"), "org"), m, formatBytesShort(d.n("sizeBytes")), d.s("mailboxes")})
			}
			bb.table("", []string{"Database", "Mounted", "Size", "Mailboxes"}, rows, nil, -1)
		}},
		{id: "recv", label: "Receive connectors", count: len(recv), hasCount: true, draw: func(bb *dxB) {
			var rows [][]any
			for _, c := range recv {
				rows = append(rows, []any{bb.ref("recv:"+dxLc(c.s("server")+"\\"+c.s("name")), c.s("name"), "flow"), strings.Join(c.sa("bindings"), ", "), c.s("auth"), yesNo(c.b("enabled"))})
			}
			bb.table("", []string{"Connector", "Bindings", "Sign-in", "Enabled"}, rows, nil, -1)
		}},
		{id: "certs", label: "Certificates", count: len(certs), hasCount: true, draw: func(bb *dxB) {
			var rows [][]any
			for _, c := range certs {
				rows = append(rows, []any{c.s("subject"), c.s("services"), b.mt(c.s("notAfter")), yesNo(c.b("selfSigned"))})
			}
			bb.table("", []string{"Subject", "Services", "Expires", "Self-signed"}, rows, nil, -1)
		}},
		{id: "urls", label: "Client addresses", count: len(urls), hasCount: true, draw: func(bb *dxB) {
			var rows [][]any
			for _, u := range urls {
				rows = append(rows, []any{u.s("kind"), u.s("internal"), u.s("external")})
			}
			bb.table("", []string{"Service", "Inside", "Outside"}, rows, nil, -1)
		}}}}
}

func (b *dxBld) dbPage(d jv) *dxPage {
	var mb []jv
	for _, m := range b.ex.a("mailboxes") {
		if dxLc(m.s("database")) == dxLc(d.s("name")) {
			mb = append(mb, m)
		}
	}
	mounted := "Dismounted"
	if d.b("mounted") {
		mounted = "Mounted"
	}
	circ := "Off"
	if d.b("circularLogging") {
		circ = "On"
	}
	return &dxPage{kind: "database", title: d.s("name"), meta: []string{d.s("server"), mounted},
		actions: func(add func(ui.Widget)) {
			b.offerButton(add, "mountdb:"+d.s("name"))
			if d.b("mounted") {
				b.actButton(add, "Dismount "+d.s("name"), "dismountdb:"+d.s("name"), dxActOpt{say: "Mailboxes in " + d.s("name") + " stop working until it is mounted again.", undo: "Mount it again under Changes made, or with Mount on this page."})
			}
		},
		tabs: []dxTab{{id: "sum", label: "Summary", draw: func(bb *dxB) {
			bb.line("Server: ", bb.ref("exs:"+dxLc(d.s("server")), d.s("server"), "org"))
			bb.facts([]dxFact{{Label: "Mounted", Value: yesNo(d.b("mounted"))}, {Label: "Size", Value: formatBytesShort(d.n("sizeBytes"))}, {Label: "White space", Value: formatBytesShort(d.n("whitespaceBytes"))}, {Label: "Mailboxes", Value: strconv.Itoa(d.i("mailboxes"))}, {Label: "Database file", Value: d.s("edbPath"), Copy: "database file path"}, {Label: "Logs", Value: d.s("logPath"), Copy: "log folder"}, {Label: "Circular logging", Value: circ},
				{Label: "Last full backup", Value: b.when(d.s("lastFullBackup"), "Never")}, {Label: "Last incremental backup", Value: b.when(d.s("lastIncrementalBackup"), "Never")}, {Label: "Availability group", Value: d.s("dag")}})
		}}, {id: "mbx", label: "Mailboxes", count: len(mb), hasCount: true, draw: func(bb *dxB) {
			var rows [][]any
			for _, m := range mb {
				id := m.s("primary")
				if id == "" {
					id = m.s("name")
				}
				rows = append(rows, []any{bb.ref("mb:"+dxLc(id), m.s("name"), "rcpt"), m.s("primary"), m.s("type"), formatBytesShort(m.n("bytes")), b.when(m.s("lastLogon"), "Never")})
			}
			bb.table("", []string{"Mailbox", "Address", "Kind", "Size", "Last sign-in"}, rows, nil, -1)
			if b.ex.b("mailboxLimitHit") {
				bb.help("The read keeps the largest mailboxes only.")
			}
		}}}}
}

func (b *dxBld) sendPage(c jv) *dxPage {
	en := "Turned off"
	if c.b("enabled") {
		en = "Enabled"
	}
	sh := strings.Join(c.sa("smartHosts"), ", ")
	if sh == "" {
		sh = "DNS (MX records)"
	}
	return simplePage("connector", c.s("name"), []string{"Send connector", en}, []dxFact{{Label: "Address spaces", Value: strings.Join(c.sa("addressSpaces"), ", ")}, {Label: "Smart hosts", Value: sh}, {Label: "Source servers", Value: strings.Join(c.sa("sources"), ", ")}, {Label: "TLS required", Value: yesNo(c.b("tls"))}, {Label: "Enabled", Value: yesNo(c.b("enabled"))}}, nil)
}

func (b *dxBld) recvPage(c jv) *dxPage {
	return simplePage("connector", c.s("name"), []string{"Receive connector", c.s("server")}, []dxFact{{Label: "Server", Value: c.s("server")}, {Label: "Bindings", Value: strings.Join(c.sa("bindings"), ", ")}, {Label: "Accepts from", Value: strings.Join(c.sa("remoteRanges"), ", ")}, {Label: "Sign-in methods", Value: c.s("auth")}, {Label: "Permissions", Value: c.s("permissions")}, {Label: "Role", Value: c.s("role")}, {Label: "Enabled", Value: yesNo(c.b("enabled"))}}, nil)
}

func (b *dxBld) tenantPage() *dxPage {
	on := b.on
	sync := "Off"
	if on.b("syncEnabled") {
		sync = "On, last " + b.mt(on.s("lastSync"))
	}
	return simplePage("tenant", on.s("name"), []string{on.s("defaultDomain")}, []dxFact{{Label: "Default domain", Value: on.s("defaultDomain")}, {Label: "Country", Value: on.s("country")}, {Label: "Directory sync", Value: sync},
		{Label: "Users", Value: formatCount(on.i("userCount")) + " (" + formatCount(on.i("guestCount")) + " guests, " + formatCount(on.i("disabledCount")) + " turned off)"}, {Label: "Licensed users", Value: formatCount(on.i("licensedUsers"))}, {Label: "Mailboxes", Value: formatCount(on.i("mailboxCount"))}, {Label: "Mailbox data", Value: formatBytesShort(on.n("mailboxBytes"))}},
		func(bb *dxB) { bb.findings(func(DxFinding) bool { return true }) })
}

func (b *dxBld) folderPage(label string, list []*dxNode, kind string) *dxPage {
	return &dxPage{kind: "folder", title: label, meta: []string{formatCount(len(list)) + " items"}, tabs: []dxTab{{id: "sum", label: "Contents", count: len(list), hasCount: true, draw: func(bb *dxB) {
		var rows [][]any
		for _, n := range list {
			if n.kind == "note" {
				continue
			}
			rows = append(rows, []any{bb.ref(n.id, n.label, ""), dxKindNames[n.kind], n.sub})
		}
		bb.table("", []string{"Name", "Kind", "Details"}, rows, nil, -1)
	}}}}
}

func (b *dxBld) upnPage(u *dxUPN) *dxPage {
	ad := b.ad
	var users []jv
	for _, x := range ad.a("upnUsers") {
		up := x.s("upn")
		if i := strings.LastIndex(up, "@"); i >= 0 && dxLc(up[i+1:]) == dxLc(u.suffix) {
			users = append(users, x)
		}
	}
	how, kind := u.how, u.how
	if !u.listed {
		how, kind = "Not listed by the forest", "Not listed by the forest any more"
	}
	route, works := "Routable", "Yes, once verified in the tenant"
	if u.nonRoutable {
		route, works = "Not on the internet", "No: it does not exist on the internet"
	}
	return &dxPage{kind: "upn", title: u.suffix, meta: []string{how, route},
		actions: func(add func(ui.Widget)) {
			b.offerButton(add, "upnchange:"+dxLc(u.suffix))
			b.offerButton(add, "upnremove:"+u.suffix)
			b.offerButton(add, "upnadd:"+u.suffix)
		},
		tabs: []dxTab{{id: "sum", label: "Summary", draw: func(bb *dxB) {
			bb.facts([]dxFact{{Label: "UPN suffix", Value: u.suffix, Copy: "UPN suffix"}, {Label: "Kind", Value: kind}, {Label: "Works in Microsoft 365", Value: works}, {Label: "Enabled users here", Value: formatCount(u.users)}})
			bb.findings(func(f DxFinding) bool {
				return f.Area == "Sign-in names" && strings.Contains(dxLc(f.Say), "@"+dxLc(u.suffix))
			})
		}}, {id: "users", label: "Users", count: len(users), hasCount: true, draw: func(bb *dxB) {
			var rows [][]any
			for _, x := range users {
				n := x.s("name")
				if n == "" {
					n = x.s("account")
				}
				rows = append(rows, []any{n, x.s("account"), x.s("upn")})
			}
			bb.table("", []string{"Name", "Account", "Sign-in name"}, rows, nil, -1)
			if ad.b("upnUsersCut") {
				bb.help("Only the first 3,000 enabled users of the domain were read.")
			}
		}}}}
}

func (b *dxBld) trustPage(t jv) *dxPage {
	ad := b.ad
	var z jv
	for _, x := range ad.a("dnsZones") {
		if dxLc(x.s("name")) == dxLc(t.s("name")) {
			z = x
		}
	}
	attr := t.i("attributes")
	ext := attr&(8|32) == 0 && t.i("type") != 3
	ckText, ckTone := "Not checked", ui.ChipNeutral
	switch t.s("check") {
	case "ok":
		ckText, ckTone = "Works", ui.ChipGood
	case "failed":
		ckText, ckTone = "Fails", ui.ChipDanger
	case "timeout":
		ckText, ckTone = "No answer", ui.ChipWarning
	case "skipped":
		ckText = "Not checked from this side"
	}
	trans := "Yes"
	if attr&1 != 0 {
		trans = "No"
	}
	sel := "Off"
	if attr&16 != 0 {
		sel = "On: users of " + t.s("name") + " reach only computers that allow them"
	}
	sid := "Always on"
	switch {
	case attr&32 != 0:
		sid = "Inside the forest: off by design"
	case ext && attr&4 != 0:
		sid = "On"
	case ext:
		sid = "Off"
	}
	dns := "None stored in Active Directory"
	if z != nil {
		_, long := dxZoneKind(z)
		dns = long
		if m := z.sa("masters"); len(m) > 0 {
			dns += " to " + strings.Join(m, ", ")
		}
	}
	return &dxPage{kind: "trust", title: t.s("name"), meta: []string{dxTrustKind(t), dxTrustDir(t.i("direction"))},
		actions: func(add func(ui.Widget)) {
			for _, k := range []string{"trustselective", "trustwide", "trustsidfilter", "trustnosidfilter"} {
				b.offerButton(add, k+":"+t.s("name"))
			}
		},
		tabs: []dxTab{{id: "sum", label: "Summary", draw: func(bb *dxB) {
			st := []ui.Widget{ui.NewChip(ckText, ckTone)}
			if t.s("checkedAt") != "" {
				tail := "."
				if t.s("check") == "skipped" {
					tail = ": only a trust this domain uses (outgoing or two-way) is checked from here."
				}
				l := discHelp(" Checked " + b.mt(t.s("checkedAt")) + tail)
				l.Grow, l.Shrink = 1, true
				st = append(st, l)
			}
			row := ui.HBox(6, st...)
			bb.add(row)
			if t.s("checkError") != "" {
				bb.alert(t.s("checkError"), "danger")
			}
			bb.facts([]dxFact{{Label: "Trusted domain", Value: t.s("name"), Copy: "domain name"}, {Label: "Short name", Value: t.s("flatName")}, {Label: "Kind", Value: dxTrustKind(t)}, {Label: "Direction", Value: dxTrustDir(t.i("direction"))}, {Label: "Transitive", Value: trans}, {Label: "Selective authentication", Value: sel}, {Label: "SID filtering", Value: sid}, {Label: "DNS here for " + t.s("name"), Value: dns}, {Label: "Made", Value: b.mt(t.s("created"))}, {Label: "Changed", Value: b.mt(t.s("changed"))}})
			bb.findings(func(f DxFinding) bool { return f.Area == "Trusts" && strings.Contains(dxLc(f.Say), dxLc(t.s("name"))) })
		}}}}
}

func (b *dxBld) federationPage() *dxPage {
	ad := b.ad
	f := ad.o("federation")
	return &dxPage{kind: "federation", title: "Federation and sync", meta: []string{dxFedSummary(ad)}, tabs: []dxTab{{id: "sum", label: "Summary", draw: func(bb *dxB) {
		if f == nil {
			bb.help("This read is from an earlier version. Read the source again to see federation and sync.")
			return
		}
		conn := f.a("connect")
		sso := "Off"
		if f.b("seamlessSso") {
			sso = "On, key rolled over " + b.when(f.s("ssoKeySet"), "never")
		}
		var ec []string
		for _, c := range conn {
			if c.b("enabled") {
				s := c.s("server")
				if s == "" {
					s = c.s("account")
				}
				if c.s("tenant") != "" {
					s += " to " + c.s("tenant")
				}
				ec = append(ec, s)
			}
		}
		ecs := strings.Join(ec, ", ")
		if ecs == "" {
			ecs = "Not found"
		}
		var cs []string
		for _, c := range f.a("cloudSync") {
			cs = append(cs, c.s("account"))
		}
		css := strings.Join(cs, ", ")
		if css == "" {
			css = "Not found"
		}
		join := "Not set up"
		if f.s("joinTenant") != "" {
			join = f.s("joinTenant")
			if f.s("joinTenantId") != "" {
				join += " (" + f.s("joinTenantId") + ")"
			}
		}
		adfs := "Not found"
		if f.b("adfs") {
			adfs = "Set up"
			if n := f.sa("adfsNames"); len(n) > 0 {
				adfs += ": " + strings.Join(n, ", ")
			}
		}
		drs := "Not found"
		if f.b("drs") {
			drs = "Set up"
		}
		bb.facts([]dxFact{{Label: "Microsoft Entra Connect", Value: ecs}, {Label: "Cloud sync agents", Value: css}, {Label: "Seamless single sign-on", Value: sso}, {Label: "Hybrid join tenant", Value: join}, {Label: "AD FS", Value: adfs}, {Label: "Device Registration Service", Value: drs}})
		var rows [][]any
		for _, c := range conn {
			rows = append(rows, []any{c.s("account"), c.s("server"), c.s("tenant"), yesNo(c.b("enabled")), b.mt(c.s("passwordSet"))})
		}
		bb.table("Entra Connect accounts", []string{"Account", "Server", "Tenant", "Enabled", "Password set"}, rows, nil, -1)
		if acc := f.a("adfsAccounts"); len(acc) > 0 {
			rows = nil
			for _, a := range acc {
				m := "User"
				if a.b("managed") {
					m = "Group managed"
				}
				rows = append(rows, []any{a.s("account"), strings.Join(a.sa("names"), ", "), m})
			}
			bb.table("Service accounts with a federation-style name", []string{"Account", "Names", "Managed"}, rows, nil, -1)
		}
		bb.findings(func(x DxFinding) bool { return x.Area == "Federation and sync" })
	}}}}
}

// ----- the page body -----

// dxChipV is a table cell drawn as a chip.
type dxChipV struct {
	text string
	tone ui.ChipTone
}

// dxB collects a tab's body.
type dxB struct {
	t    *dxTree
	kids []ui.Widget
}

func (bb *dxB) add(w ui.Widget) {
	if w != nil {
		bb.kids = append(bb.kids, w)
	}
}

func (bb *dxB) help(s string) { bb.add(discHelp(s)) }

func (bb *dxB) facts(list []dxFact) { bb.add(dxFacts(list)) }

// alert is .restore-alert (danger or warning).
func (bb *dxB) alert(s, tone string) {
	l := discHelp(s)
	fill, line := ui.Hex("#fdecec"), ui.Hex("#f3c4c4")
	l.Tone = ui.ToneBad
	if tone == "warning" {
		fill, line = ui.Hex("#fff7e6"), ui.Hex("#f1d39a")
		l.Tone = ui.ToneText
	}
	box := &NoteBox{Fill: fill, Line: line, Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	box.Children = []ui.Widget{l}
	bb.add(box)
}

func (bb *dxB) subhead(s string) { bb.add(ui.Text(s, 12.5, ui.WeightBold, ui.ToneText)) }

// line is a paragraph of text and a link.
func (bb *dxB) line(text string, w ui.Widget) {
	row := ui.HBox(0, ui.Text(text, 12, ui.WeightNormal, ui.ToneText), w)
	bb.add(row)
}

// ref is dxRef: a link that follows to id in view.
func (bb *dxB) ref(id, label, view string) ui.Widget {
	t := bb.t
	return ui.NewLinkButton(label, func() { t.goTo(id, view) })
}

// findings is dxFindingsFor.
func (bb *dxB) findings(match func(DxFinding) bool) {
	res := bb.t.result()
	if res == nil {
		return
	}
	var kids []ui.Widget
	for _, f := range res.Findings {
		if !match(f) {
			continue
		}
		tone, word := ui.ChipNeutral, "Note"
		switch f.Severity {
		case "bad":
			tone, word = ui.ChipDanger, "Needs attention"
		case "warn":
			tone, word = ui.ChipWarning, "Review"
		}
		say := ui.Text(f.Area+" "+f.Say, 12.5, ui.WeightNormal, ui.ToneText)
		say.Wrap = true
		text := ui.VBox(3, say)
		text.Grow, text.Shrink = 1, true
		if f.Do != "" {
			text.Children = append(text.Children, discHelp(f.Do))
		}
		line := ui.HBox(10, ui.NewChip(word, tone), text)
		line.Align = ui.AlignStart
		kids = append(kids, line)
	}
	if len(kids) == 0 {
		return
	}
	bb.subhead("Findings")
	bb.add(ui.VBox(8, kids...))
}

// table is dxTable: a heading with the count, the column titles and up to
// 1,000 rows of text, chips or links.
func (bb *dxB) table(title string, cols []string, rows [][]any, short []int, wide int) {
	if title != "" {
		h := title
		if len(rows) > 0 && !strings.Contains(title, "(") {
			h += " (" + formatCount(len(rows)) + ")"
		}
		bb.subhead(h)
	}
	if len(rows) == 0 {
		bb.help("None.")
		return
	}
	isShort := map[int]bool{}
	for _, i := range short {
		isShort[i] = true
	}
	cell := func(kid ui.Widget, i int) *ui.Box {
		b := ui.HBox(0, kid)
		b.Align = ui.AlignCenter
		switch {
		case isShort[i]:
			b.Grow = 0
			b.Base().MinW = 70
		case i == wide:
			b.Grow = 2
		default:
			b.Grow = 1
		}
		b.Base().Shrink = true
		return b
	}
	var hs []ui.Widget
	for i, h := range cols {
		l := ui.Text(h, 11, ui.WeightSemibold, ui.ToneMuted)
		l.Upper, l.Spacing = true, 0.3
		hs = append(hs, cell(l, i))
	}
	lines := []ui.Widget{ui.HBox(10, hs...)}
	n := len(rows)
	if n > 1000 {
		n = 1000
	}
	for _, r := range rows[:n] {
		var cs []ui.Widget
		for i, v := range r {
			var w ui.Widget
			switch c := v.(type) {
			case ui.Widget:
				w = c
			case dxChipV:
				w = ui.NewChip(c.text, c.tone)
			case string:
				l := ui.Text(c, 12, ui.WeightNormal, ui.ToneText)
				l.Shrink = true
				l.Wrap = i == wide
				w = l
			default:
				l := ui.Text(fmt.Sprint(c), 12, ui.WeightNormal, ui.ToneText)
				l.Shrink = true
				w = l
			}
			cs = append(cs, cell(w, i))
		}
		lines = append(lines, ui.HBox(10, cs...))
	}
	tb := ui.VBox(7, lines...)
	tb.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Line, Padding: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	}
	bb.add(tb)
	if len(rows) > 1000 {
		bb.help("Showing the first 1,000.")
	}
}

// objectFacts is dxObjectFacts: one object's details read on demand.
func (bb *dxB) objectFacts(dn string) {
	t := bb.t
	o := t.obj[dxLc(dn)]
	if o == nil {
		t.lookObject(dn, false)
		bb.help("Reading the details…")
		return
	}
	if o.loading {
		bb.help("Reading the details…")
		return
	}
	if o.err != "" {
		bb.alert(o.err, "danger")
		return
	}
	x := o.data
	if x == nil {
		x = jv{}
	}
	d := x.s("dn")
	if d == "" {
		d = dn
	}
	mb := ""
	if x.s("managedBy") != "" {
		mb = dxRDN(x.s("managedBy"))
	}
	now := t.builder(nil, nil)
	bb.facts([]dxFact{{Label: "Distinguished name", Value: d, Copy: "distinguished name"}, {Label: "Object GUID", Value: x.s("guid"), Copy: "object GUID"}, {Label: "Description", Value: x.s("description")}, {Label: "Managed by", Value: mb}, {Label: "Created", Value: now.mt(x.s("created"))}, {Label: "Changed", Value: now.mt(x.s("changed"))}})
}
