package screens

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Move a server live (rule 75): Restore and move roles' "Another server,
// live". The old server is looked at first (/api/servermove/discover), each
// category lists what it has to pick, Copy what I picked reads only the
// picks into a package that is copied to the new server
// (/api/servermove/read) and checked there; the restore steps of
// restore.go then run inside the new server. Cutover stops or starts the
// old server's IIS sites (/api/servermove/sites); Finish removes the copies.

// RsDiscovery is what the old server has (smDiscovery).
type RsDiscovery struct {
	Features []struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
	} `json:"features"`
	Users []struct {
		Name     string `json:"name"`
		FullName string `json:"fullName"`
		Disabled bool   `json:"disabled"`
	} `json:"users"`
	Groups []struct {
		Name    string `json:"name"`
		BuiltIn bool   `json:"builtIn"`
		Members int    `json:"members"`
	} `json:"groups"`
	Shares []struct {
		Name string `json:"name"`
		Path string `json:"path"`
	} `json:"shares"`
	IIS struct {
		Installed bool `json:"installed"`
		Sites     []struct {
			Name string `json:"name"`
		} `json:"sites"`
		AppPools int `json:"appPools"`
		Roots    []struct {
			Path      string  `json:"path"`
			SizeBytes float64 `json:"sizeBytes"`
			Reason    string  `json:"reason"`
		} `json:"roots"`
	} `json:"iis"`
	Certificates []struct {
		Thumbprint   string   `json:"thumbprint"`
		Subject      string   `json:"subject"`
		FriendlyName string   `json:"friendlyName"`
		NotAfter     string   `json:"notAfter"`
		Exportable   bool     `json:"exportable"`
		UsedBy       []string `json:"usedBy"`
	} `json:"certificates"`
	DNS struct {
		Installed  bool     `json:"installed"`
		Forwarders []string `json:"forwarders"`
		Zones      []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"zones"`
	} `json:"dns"`
	DHCP struct {
		Authorized bool `json:"authorized"`
	} `json:"dhcp"`
}

// RsSelection is smSelection: what was picked to move.
type RsSelection struct {
	Features      []string `json:"features"`
	IIS           bool     `json:"iis"`
	WebRoots      []string `json:"webRoots"`
	Certificates  []string `json:"certificates"`
	Users         []string `json:"users"`
	Groups        []string `json:"groups"`
	Shares        []string `json:"shares"`
	DNSForwarders bool     `json:"dnsForwarders"`
	DNSZones      []string `json:"dnsZones"`
	DHCP          bool     `json:"dhcp"`
}

// RsMove is state.serverMove.
type RsMove struct {
	Status    string `json:"status"`
	Message   string `json:"message"`
	Old       string `json:"old"`
	New       string `json:"new"`
	NewIsHere bool   `json:"newIsHere"`
	// Wanted is the new server New migration's steps named before anything
	// was read; WantedHere is this computer, chosen there (rule 684).
	Wanted     string `json:"wanted"`
	WantedHere bool   `json:"wantedHere"`
	OldUser    string `json:"oldUser"`
	NewUser    string `json:"newUser"`
	LimitGB    int    `json:"limitGB"`
	ReadAt     string `json:"readAt"`
	Read       *struct {
		LocalUsers           int      `json:"localUsers"`
		LocalGroups          int      `json:"localGroups"`
		Shares               int      `json:"shares"`
		IISSites             int      `json:"iisSites"`
		CertificatesInBundle int      `json:"certificatesInBundle"`
		CertificatesLeftOut  int      `json:"certificatesLeftOut"`
		IISPasswords         int      `json:"iisPasswords"`
		WebContentFolders    int      `json:"webContentFolders"`
		Warnings             []string `json:"warnings"`
		SizeBytes            float64  `json:"sizeBytes"`
	} `json:"read"`
	Sites        []string     `json:"sites"`
	StoppedSites []string     `json:"stoppedSites"`
	Logs         []RsLog      `json:"logs"`
	Discovery    *RsDiscovery `json:"discovery"`
	DiscoveredAt string       `json:"discoveredAt"`
	Selection    *RsSelection `json:"selection"`
}

// rlItem is one thing the old server has (rlItemsFor).
type rlItem struct {
	key, label, detail, why string
	size                    float64
}

func rlCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// rlItemsFor is the page's rlItemsFor.
func rlItemsFor(cat string, d *RsDiscovery) []rlItem {
	var out []rlItem
	if d == nil {
		return out
	}
	add := func(key, label, detail, why string, size float64) {
		out = append(out, rlItem{key: key, label: label, detail: detail, why: why, size: size})
	}
	switch cat {
	case "features":
		for _, f := range d.Features {
			detail := ""
			if f.DisplayName != "" && f.DisplayName != f.Name {
				detail = f.Name
			}
			add("f:"+f.Name, firstNonEmpty(f.DisplayName, f.Name), detail, "", 0)
		}
	case "iis":
		if d.IIS.Installed {
			var names []string
			for _, s := range d.IIS.Sites {
				names = append(names, s.Name)
			}
			t := rlCount(len(names), "site", "sites")
			if len(names) > 0 {
				t += ": " + strings.Join(names, ", ")
			}
			add("iis", "IIS configuration", t+"; "+rlCount(d.IIS.AppPools, "app pool", "app pools")+". Sites, bindings and app pools move together.", "", 0)
		}
	case "webfiles":
		for _, r := range d.IIS.Roots {
			detail := ""
			if r.Reason == "" {
				detail = formatBytesShort(r.SizeBytes)
			}
			add("w:"+r.Path, r.Path, detail, r.Reason, r.SizeBytes)
		}
	case "certificates":
		for _, c := range d.Certificates {
			detail := ""
			if c.FriendlyName != "" {
				detail = c.Subject + ", "
			}
			detail += "expires " + c.NotAfter
			if len(c.UsedBy) > 0 {
				detail += ", used by " + strings.Join(c.UsedBy, ", ")
			}
			why := ""
			if !c.Exportable {
				why = "Its private key is marked not exportable, so it cannot be copied."
			}
			add("c:"+c.Thumbprint, firstNonEmpty(c.FriendlyName, firstNonEmpty(c.Subject, c.Thumbprint)), detail, why, 0)
		}
	case "accounts":
		for _, u := range d.Users {
			t := "Local user"
			if u.FullName != "" {
				t += ", " + u.FullName
			}
			if u.Disabled {
				t += ", disabled"
			}
			add("u:"+u.Name, u.Name, t, "", 0)
		}
		for _, g := range d.Groups {
			t := "Local group, " + rlCount(g.Members, "member", "members")
			if g.BuiltIn {
				t = "Built-in group: its " + rlCount(g.Members, "member", "members") + " are added"
			}
			add("g:"+g.Name, g.Name, t, "", 0)
		}
	case "shares":
		for _, s := range d.Shares {
			add("s:"+s.Name, s.Name, s.Path, "", 0)
		}
	case "dns":
		if d.DNS.Installed {
			if len(d.DNS.Forwarders) > 0 {
				add("dnsfwd", "Forwarders", strings.Join(d.DNS.Forwarders, ", "), "", 0)
			}
			for _, z := range d.DNS.Zones {
				add("z:"+z.Name, z.Name, z.Type+" zone", "", 0)
			}
		}
	case "dhcp":
		if d.DHCP.Authorized {
			add("dhcp", "Authorize the new server in Active Directory", "The old server is authorized. Scopes and leases move with DHCP’s own export.", "", 0)
		}
	}
	return out
}

type rsLive struct {
	logRow ui.Widget // Move log, open to clicks while the tool is locked
	r      *Restore

	pick    map[string]bool
	pickKey string
	moveKey string
	// hereChosen: this computer was picked by hand on this screen.
	hereChosen bool
	busy       bool
	signKey    string
	logW       *logDrawer

	old, oldUser, oldPass *ui.TextField
	newName, newUser      *ui.TextField
	newPass               *ui.TextField
	oldSign, newSign      *installSignIn
	here, other           *radioOpt
	newField              ui.Widget
	newAcct               *ui.Box
	lookB, readB          *ui.Button
	lookWhy, readWhy      *ui.Label
	status                *saidLine
	summary               *ui.Box
	cutover               *ui.Box
	stopB, startB         *ui.Button
	forgetB, jobsB        *ui.Button
	stopped               *ui.Label

	box, after *ui.Box
}

func newRsLive(r *Restore) *rsLive {
	l := &rsLive{r: r, pick: map[string]bool{}}
	l.old = formInput("web01.example.com", 0)
	l.oldUser, l.oldPass = formInput(`DOMAIN\admin`, 0), formInput("", 0)
	l.oldPass.Password = true
	oldFields := newEqualCols(2, 7).box(rlField("User", l.oldUser), rlField("Password", l.oldPass))
	l.oldSign = &installSignIn{key: "servermoveOld", user: l.oldUser, pass: l.oldPass, userF: oldFields, passF: ui.VBox(0), nearby: true, label: "Connect to the old server as", relayout: r.relayout, onCurrent: l.sync}
	l.oldSign.build()
	l.newName = formInput("web02.example.com", 0)
	l.newUser, l.newPass = formInput(`DOMAIN\admin`, 0), formInput("", 0)
	l.newPass.Password = true
	newFields := newEqualCols(2, 7).box(rlField("User", l.newUser), rlField("Password", l.newPass))
	l.newSign = &installSignIn{key: "servermoveNew", user: l.newUser, pass: l.newPass, userF: newFields, passF: ui.VBox(0), nearby: true, label: "Connect to the new server as", relayout: r.relayout, onCurrent: l.sync}
	l.newSign.build()
	l.here = &radioOpt{Text: "This server", On: true}
	l.other = &radioOpt{Text: "Another server"}
	l.here.OnPick = func() {
		l.hereChosen = l.hereChosen || !l.here.On
		l.here.On, l.other.On = true, false
		l.sync()
		r.retarget()
	}
	l.other.OnPick = func() { l.hereChosen = false; l.here.On, l.other.On = false, true; l.sync(); r.retarget() }
	for _, f := range []*ui.TextField{l.old, l.oldUser, l.oldPass} {
		f.OnChange = func(string) { l.sync() }
		f.OnEnter = l.look
	}
	for _, f := range []*ui.TextField{l.newName, l.newUser, l.newPass} {
		f.OnChange = func(string) { l.sync() }
		f.OnEnter = l.read
	}
	l.newName.OnChange = func(string) { l.sync(); r.retarget() }
	where := ui.HBox(11, l.here, l.other)
	where.Align, where.Wrap = ui.AlignCenter, true
	l.newField = rlField("Computer or DNS name", l.newName)
	l.newAcct = ui.VBox(5.6, under8(l.newSign.box), newFields)
	oldSide := rlSide("Old server", rlField("Computer or DNS name", l.old), under8(l.oldSign.box), oldFields)
	newSide := rlSide("New server", spaceOver(0, 6.3, where), l.newField, l.newAcct)
	// .restore-live-grid: side by side where each gets 300 px.
	sides := newDxGrid(300, 8.4, 8.4, oldSide, newSide)
	sides.Stretch = true
	sides.Cols = func(viewW float64) int {
		if viewW < 700 {
			return 1
		}
		return 2
	}
	l.lookB = ui.SecondaryButton("Look at the old server", "", l.look)
	l.lookWhy = mutedVar(formHelp(""))
	l.lookWhy.Wrap = true
	lookRow := ui.HBox(5.6, l.lookB, grow(l.lookWhy))
	lookRow.Align = ui.AlignCenter
	l.box = ui.VBox(7, sides, spaceOver(0, 7, lookRow))

	l.readB = ui.PrimaryButton("Copy what I picked: 0 items", l.read)
	l.readWhy = mutedVar(formHelp(""))
	l.readWhy.Wrap = true
	readRow := ui.HBox(5.6, l.readB, grow(l.readWhy))
	readRow.Align = ui.AlignCenter
	l.status = newSaidLine(formHelp(""), func(server string, done func(string, bool)) {
		askTrust(l.r.ctx, l.r.api, l.r.onUI, server, func(text string, bad bool) { done(text, bad); l.r.relayout() })
	})
	l.summary = ui.VBox(6)
	l.summary.Hidden = true
	l.stopB = ui.SecondaryButton("Stop the sites on the old server…", "", func() { l.sites("stop") })
	l.startB = ui.SecondaryButton("Start them again", "", func() { l.sites("start") })
	l.forgetB = ui.SecondaryButton("Finish and remove the copies", "", l.forget)
	l.jobsB = ui.SecondaryButton("Open in Jobs", "", func() {
		if r.OpenJobs != nil {
			r.OpenJobs("task:servermove")
		}
	})
	btns := ui.HBox(5.6, l.stopB, l.startB, l.forgetB, l.jobsB)
	btns.Wrap = true
	l.stopped = mutedVar(formHelp(""))
	l.stopped.Wrap = true
	l.cutover = ui.VBox(5.6, bodyText("Cutover", 12, ui.WeightBold, "#23334b"),
		formHelpWrap("Stop the IIS sites on the old server once the new server is restored and tested, so nothing changes there after the last copy. Read and copy again to bring over files changed since the first copy (only changes are sent). Starting them again is the way back."),
		ui.HBox(0, btns, ui.Spacer()), l.stopped)
	l.cutover.Hidden = true
	l.logRow = rsIn(under8(logRow("Move log", l.openLog)))
	l.after = ui.VBox(7, readRow, l.status, l.summary, l.cutover, l.logRow)
	return l
}

func (l *rsLive) move() *RsMove {
	if l.r.state == nil || l.r.state.ServerMove == nil {
		return &RsMove{Status: "idle"}
	}
	return l.r.state.ServerMove
}

// running is rlRunning.
func (l *rsLive) running() bool {
	if l == nil {
		return false
	}
	switch l.move().Status {
	case "discovering", "reading", "copying", "sites", "cleaning":
		return true
	}
	return l.busy
}

func (l *rsLive) discovery() *RsDiscovery { return l.move().Discovery }

func (l *rsLive) newHere() bool { return l.here.On }

// locked is the live controls' lock (syncRlButtons).
func (l *rsLive) locked() bool {
	rs := l.r.rs()
	return l.running() || l.r.busy || rsRunning(rs) || (rs != nil && rs.Status == "scanning")
}

// pickCat is rlPickCat.
func (l *rsLive) pickCat(cat string, on bool) {
	if l.running() {
		return
	}
	for _, it := range rlItemsFor(cat, l.discovery()) {
		if it.why != "" {
			continue
		}
		if on {
			l.pick[it.key] = true
		} else {
			delete(l.pick, it.key)
		}
	}
	l.depend(cat, on)
	l.sync()
	l.r.relayout()
}

// depend is rlPickDepend: website files go with IIS.
func (l *rsLive) depend(cat string, on bool) {
	if cat == "webfiles" && on && l.catCount("webfiles").on > 0 && len(rlItemsFor("iis", l.discovery())) > 0 {
		l.pick["iis"] = true
	}
	if cat == "iis" && !on {
		for k := range l.pick {
			if strings.HasPrefix(k, "w:") {
				delete(l.pick, k)
			}
		}
	}
}

type rlTally struct {
	avail, on int
	bytes     float64
}

func (l *rsLive) catCount(cat string) rlTally {
	var t rlTally
	for _, it := range rlItemsFor(cat, l.discovery()) {
		if it.why != "" {
			continue
		}
		t.avail++
		if l.pick[it.key] {
			t.on++
			t.bytes += it.size
		}
	}
	return t
}

func (l *rsLive) total() int {
	n := 0
	for _, k := range rsCatIDs {
		n += l.catCount(k).on
	}
	return n
}

// selection is rlSelection.
func (l *rsLive) selection() RsSelection {
	s := RsSelection{Features: []string{}, IIS: l.pick["iis"], WebRoots: []string{}, Certificates: []string{}, Users: []string{}, Groups: []string{}, Shares: []string{}, DNSForwarders: l.pick["dnsfwd"], DNSZones: []string{}, DHCP: l.pick["dhcp"]}
	lists := map[string]*[]string{"f:": &s.Features, "w:": &s.WebRoots, "c:": &s.Certificates, "u:": &s.Users, "g:": &s.Groups, "s:": &s.Shares, "z:": &s.DNSZones}
	// In the discovery's order, so the request reads like the lists.
	for _, cat := range rsCatIDs {
		for _, it := range rlItemsFor(cat, l.discovery()) {
			if len(it.key) > 2 && l.pick[it.key] {
				if p := lists[it.key[:2]]; p != nil {
					*p = append(*p, it.key[2:])
				}
			}
		}
	}
	return s
}

// buildPicks is rlBuildLists' pick keeping: a new look keeps picks that
// still exist; a move read earlier starts from what it carried.
// rlField is .bundle-field on a side of the move: a muted name over an input
// as wide as the side.
func rlField(label string, w ui.Widget) ui.Widget {
	return ui.VBox(2.8, mutedVar(bodyText(label, 12, ui.WeightNormal, "#596b80")), w)
}

// rlSide is .restore-live-side: one server of the move in a card.
func rlSide(title string, kids ...ui.Widget) ui.Widget {
	b := ui.VBox(5.6, append([]ui.Widget{spaceOver(0, 2.8, bodyText(title, 12, ui.WeightBold, "#23334b"))}, kids...)...)
	b.StyleFn = rsWhatStyle
	return b
}

func (l *rsLive) buildPicks() {
	m := l.move()
	d := m.Discovery
	key := ""
	if d != nil {
		key = m.Old + "|" + m.DiscoveredAt
	}
	if key == l.pickKey {
		return
	}
	keep := map[string]bool{}
	if d != nil {
		for _, k := range rsCatIDs {
			for _, it := range rlItemsFor(k, d) {
				if l.pick[it.key] && it.why == "" {
					keep[it.key] = true
				}
			}
		}
		if l.pickKey == "" && m.Selection != nil {
			sl := m.Selection
			mark := func(p string, a []string) {
				for _, n := range a {
					keep[p+n] = true
				}
			}
			mark("f:", sl.Features)
			mark("w:", sl.WebRoots)
			mark("c:", sl.Certificates)
			mark("u:", sl.Users)
			mark("g:", sl.Groups)
			mark("s:", sl.Shares)
			mark("z:", sl.DNSZones)
			if sl.IIS {
				keep["iis"] = true
			}
			if sl.DNSForwarders {
				keep["dnsfwd"] = true
			}
			if sl.DHCP {
				keep["dhcp"] = true
			}
		}
	}
	l.pick, l.pickKey = keep, key
}

// syncCats is syncRestoreCats for a live move.
func (l *rsLive) syncCats() {
	l.buildPicks()
	d := l.discovery()
	locked := l.r.locked() || l.running()
	for _, k := range rsCatIDs {
		c, t := l.r.cats[k], l.catCount(k)
		c.box.Checked = t.on > 0
		c.box.Disabled = locked || t.avail == 0
		c.items.Hidden = false
		for _, w := range c.limRow {
			w.Base().Hidden = false
		}
		if c.limit != nil {
			c.limit.Disabled = locked
		}
		switch {
		case d == nil:
			c.count.Text = "Look at the old server first"
		case k == "other":
			c.count.Text = "Not moved live"
		case t.avail == 0:
			c.count.Text = "None on the old server"
		default:
			c.count.Text = fmt.Sprintf("%d of %d picked", t.on, t.avail)
			if k == "webfiles" && t.on > 0 {
				c.count.Text += ", " + formatBytesShort(t.bytes)
			}
		}
		c.count.Hidden = false
	}
	l.r.catsAll.Disabled, l.r.catsNone.Disabled = locked || d == nil, locked || d == nil
}

// openItems is the category's Items fold as a right-side drawer.
func (l *rsLive) openItems(cat string) {
	x := l.r.ctx
	if x == nil {
		return
	}
	d := l.discovery()
	items := rlItemsFor(cat, d)
	body := ui.VBox(8)
	if len(items) == 0 {
		t := "The old server has none."
		switch {
		case d == nil:
			t = "Look at the old server to list these."
		case cat == "other":
			t = "These are not read in a live move. Restore them from a package collected on the old server."
		}
		body.Children = append(body.Children, formHelpWrap(t))
	}
	locked := l.locked()
	for _, it := range items {
		it := it
		cb := &ui.Checkbox{Text: it.label, Wrap: true, Checked: l.pick[it.key]}
		cb.Disabled = locked || it.why != ""
		cb.OnChange = func(on bool) {
			if on {
				l.pick[it.key] = true
			} else {
				delete(l.pick, it.key)
			}
			l.depend(cat, on)
			l.sync()
			l.r.relayout()
		}
		// .rl-item-detail follows the name on its line, or goes under it.
		line := ui.HBox(4, cb)
		line.Wrap, line.RowGap, line.Align = true, 2, ui.AlignCenter
		if t := firstNonEmpty(it.why, it.detail); t != "" {
			line.Children = append(line.Children, formHelp(t))
		}
		body.Children = append(body.Children, line)
	}
	dr := ui.NewDrawer(rsCatNames[cat], body)
	dr.Kind = ui.DrawerFold
	dr.Open(x)
}

func (l *rsLive) limitGB() int {
	n, err := strconv.Atoi(strings.TrimSpace(l.r.cats["webfiles"].limit.Value))
	if err != nil || n <= 0 {
		return 10
	}
	return n
}

// lookWhyNot is rlLookWhyNot.
func (l *rsLive) lookWhyNot() string {
	rs := l.r.rs()
	switch {
	case l.running():
		return "A move step is running."
	case rsRunning(rs) || (rs != nil && rs.Status == "scanning"):
		return "Wait for the package check or restore to finish."
	case l.r.state != nil && l.r.state.Running:
		return "Wait for the collection to finish first."
	case l.r.state != nil && l.r.state.Migrate.Running:
		return "Wait for the file migration step to finish first."
	case strings.TrimSpace(l.old.Value) == "":
		return "Type the old server’s name."
	}
	if !l.oldSign.isCurrent() {
		u := strings.TrimSpace(l.oldUser.Value)
		if u == "" {
			return "Type the account for the old server, or use your current sign-in."
		}
		if l.oldPass.Value == "" && u != l.move().OldUser {
			return "Type the password for the old server."
		}
	}
	return ""
}

// lookedAt is rlLookedAt: the list is of the old server typed.
func (l *rsLive) lookedAt() bool {
	m := l.move()
	return m.Discovery != nil && rlSameServer(l.old.Value, m.Old)
}

func rlSameServer(a, b string) bool {
	a, b = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a), `\\`)), strings.ToLower(b)
	if a == b || net.ParseIP(a) != nil || net.ParseIP(b) != nil {
		return a != "" && a == b
	}
	return a != "" && b != "" && (strings.Split(a, ".")[0] == strings.Split(b, ".")[0])
}

// whyNot is rlWhyNot.
func (l *rsLive) whyNot() string {
	if w := l.lookWhyNot(); w != "" {
		return w
	}
	if !l.lookedAt() {
		return "Look at " + firstNonEmpty(strings.TrimSpace(l.old.Value), "the old server") + " first, then pick what to move."
	}
	if l.total() == 0 {
		return "Pick at least one thing to move."
	}
	if f, lim := l.catCount("webfiles"), l.limitGB(); f.bytes > float64(lim)*1073741824 {
		return fmt.Sprintf("The website folders you picked hold %s, more than the %d GB limit.", formatBytesShort(f.bytes), lim)
	}
	if !l.newHere() {
		if strings.TrimSpace(l.newName.Value) == "" {
			return "Type the new server’s name."
		}
		if !l.newSign.isCurrent() {
			u := strings.TrimSpace(l.newUser.Value)
			if u == "" {
				return "Type the account for the new server, or use your current sign-in."
			}
			if l.newPass.Value == "" && u != l.move().NewUser {
				return "Type the password for the new server."
			}
		}
	} else if l.r.state != nil && l.r.state.IsAdministrator != nil && !*l.r.state.IsAdministrator {
		return "Run the application as administrator to restore onto this server."
	}
	return ""
}

// sync is syncRlButtons.
func (l *rsLive) sync() {
	look, why, m, n := l.lookWhyNot(), l.whyNot(), l.move(), l.total()
	l.lookB.Disabled = look != ""
	l.lookWhy.Text, l.lookWhy.Hidden = look, look == ""
	l.lookB.Text = "Look at the old server"
	if l.lookedAt() {
		l.lookB.Text = "Look again"
	}
	l.readB.Disabled = why != ""
	l.readWhy.Text, l.readWhy.Hidden = why, why == ""
	lead := "Copy what I picked: "
	if m.Read != nil && m.Status != "failed" {
		lead = "Copy again: "
	}
	l.readB.Text = lead + rlCount(n, "item", "items")
	locked := l.locked()
	for _, f := range []*ui.TextField{l.old, l.newName, l.oldUser, l.oldPass, l.newUser, l.newPass} {
		f.Disabled = locked
	}
	l.here.Disabled, l.other.Disabled = locked, locked
	l.r.fromPkg.Disabled, l.r.fromLive.Disabled = locked, locked
	l.r.syncCats()
	here := l.newHere()
	l.newField.Base().Hidden, l.newAcct.Hidden = here, here
	stopped, sites := len(m.StoppedSites), len(m.Sites)
	l.stopB.Disabled = locked || sites == 0 || stopped >= sites
	l.startB.Disabled = locked || stopped == 0
	l.forgetB.Disabled = locked
	l.stopB.Text = "Stop the sites on the old server…"
	if sites > 0 {
		what := "site"
		if sites > 1 {
			what = strconv.Itoa(sites) + " sites"
		}
		l.stopB.Text = "Stop the " + what + " on " + firstNonEmpty(m.Old, "the old server") + "…"
	}
}

// showsMove: the fields name the servers of the move there is. A move that has
// no new server yet leaves the one chosen here alone.
func (l *rsLive) showsMove() bool {
	m := l.move()
	to, here := m.goesTo()
	switch {
	case !rlSameServer(l.old.Value, m.Old):
		return false
	case here:
		return l.newHere()
	case to != "":
		return !l.newHere() && rlSameServer(l.newName.Value, to)
	}
	return true
}

// goesTo is the move's new server, or this computer: the one it was read for,
// else the one New migration's steps named.
func (m RsMove) goesTo() (name string, here bool) {
	if m.New != "" || m.NewIsHere || m.Read != nil {
		return m.New, m.NewIsHere
	}
	return m.Wanted, m.WantedHere && m.Wanted == ""
}

// fill shows the move there is. Without a stored new server "Another server"
// is picked with no name, which nothing can be copied or restored to.
func (l *rsLive) fill() {
	m := l.move()
	to, here := m.goesTo()
	l.old.SetValue(m.Old)
	l.here.On, l.other.On, l.hereChosen = here, !here, false
	l.newName.SetValue("")
	if !here {
		l.newName.SetValue(to)
	}
	if m.LimitGB > 0 {
		l.r.cats["webfiles"].limit.SetValue(strconv.Itoa(m.LimitGB))
	}
	// An account the server already holds is never shown as the sign-in, and
	// one typed for another server is not kept for this one.
	hold := func(s *installSignIn, name string) {
		s.current = name == ""
		s.pass.SetValue("")
		s.user.SetValue(name)
		s.apply()
	}
	hold(l.oldSign, m.OldUser)
	if m.NewIsHere {
		hold(l.newSign, "")
	} else {
		hold(l.newSign, m.NewUser)
	}
}

// render is renderRestoreLive.
func (l *rsLive) render() {
	r := l.r
	m := l.move()
	rs := r.rs()
	if r.state != nil {
		l.here.Text = "This server (" + r.state.ComputerName + ")"
		if k := r.state.SignInLabel(); k != l.signKey {
			l.signKey = k
			l.oldSign.st, l.newSign.st = r.state.SignInState, r.state.SignInState
			l.oldSign.apply()
			l.newSign.apply()
		}
	}
	if !r.touched && (m.Old != "" || (rs != nil && rs.Live)) {
		r.touched, r.live = true, true
		if m.Old == "" {
			l.fill()
		}
	}
	// The servers shown are those of the move there is, also when New migration
	// or Jobs opened the screen on it: this computer is never the new server
	// unless it was chosen.
	to, here := m.goesTo()
	if key := m.Old + "|" + to + "|" + strconv.FormatBool(here); key != l.moveKey {
		l.moveKey = key
		if m.Old != "" && !l.showsMove() {
			l.fill()
		}
	}
	l.box.Hidden, l.after.Hidden = !r.live, !r.live
	l.status.Say(m.Message, m.Status == "failed")
	l.summary.Children = nil
	l.summary.Hidden = m.Read == nil
	if rd := m.Read; rd != nil {
		lead := "Read from " + m.Old
		if m.ReadAt != "" {
			lead += " at " + m.ReadAt
		}
		dest := m.New
		if m.NewIsHere {
			dest = "this server"
		}
		certs := rlCount(rd.CertificatesInBundle, "certificate", "certificates") + " with private keys"
		if rd.CertificatesLeftOut > 0 {
			certs += fmt.Sprintf(" (%d left out)", rd.CertificatesLeftOut)
		}
		// While it copies, and after a refused sign-in, the new server does not
		// have it yet (rule 551).
		size := formatBytesShort(rd.SizeBytes) + " copied to " + dest
		if m.Status == "failed" || m.Status == "copying" {
			size = formatBytesShort(rd.SizeBytes) + " read"
		}
		parts := []string{rlCount(rd.IISSites, "IIS site", "IIS sites"), rlCount(rd.WebContentFolders, "website folder", "website folders"), certs,
			rlCount(rd.IISPasswords, "IIS password", "IIS passwords"), rlCount(rd.LocalUsers, "local user", "local users") + " and " + rlCount(rd.LocalGroups, "group", "groups"),
			rlCount(rd.Shares, "file share", "file shares"), size}
		box := ui.VBox(5.6, mvRich(lead+". ", "#1b2333", strings.Join(parts, ", ")+".", "#1b2333", nil))
		// .restore-live-summary: a light blue box.
		box.StyleFn = func(x *ui.Ctx) ui.Style {
			st := rsWhatStyle(x)
			st.Border, st.Background = x.Theme.Themed(ui.Hex("#b9d3f2"), ui.TwinFill), x.Theme.Themed(ui.Hex("#f7fbff"), ui.TwinFill)
			return st
		}
		l.summary.Children = append(l.summary.Children, box)
		if w := rd.Warnings; len(w) > 0 {
			title := rlCount(len(w), "note", "notes") + " from the read"
			box.Children = append(box.Children, rsIn(ui.HBox(0, foldText(title, 12, true, "#1f5fbf", func() { r.openList(title, w) }), ui.Spacer())))
		}
	}
	l.cutover.Hidden = !(m.Read != nil && len(m.Sites) > 0)
	l.stopped.Text, l.stopped.Hidden = "", true
	if len(m.StoppedSites) > 0 {
		l.stopped.Text, l.stopped.Hidden = "Stopped on "+m.Old+" by this move: "+strings.Join(m.StoppedSites, ", ")+".", false
	}
	if l.logW != nil {
		l.logW.set(l.logLines())
	}
	l.sync()
}

func (l *rsLive) logLines() []string {
	var out []string
	for _, x := range l.move().Logs {
		out = append(out, x.Text)
	}
	if len(out) == 0 {
		return []string{"No move messages yet."}
	}
	return out
}

// body is the sign-ins' part of a read or look.
func (l *rsLive) oldBody() map[string]any {
	b := map[string]any{"old": strings.TrimSpace(l.old.Value), "oldUser": "", "oldPassword": "", "keepAccounts": true}
	if !l.oldSign.isCurrent() {
		b["oldUser"], b["oldPassword"] = strings.TrimSpace(l.oldUser.Value), l.oldPass.Value
	}
	return b
}

// look is rlLook.
func (l *rsLive) look() {
	if l.lookWhyNot() != "" {
		return
	}
	body := l.oldBody()
	l.post("/api/servermove/discover", body, "discovering", "Looking at "+body["old"].(string)+".")
}

// read is rlRead.
func (l *rsLive) read() {
	if l.whyNot() != "" {
		return
	}
	here := l.newHere()
	body := l.oldBody()
	body["newIsHere"] = here
	if here && l.hereChosen {
		body["hereChosen"] = true
	}
	body["new"], body["newUser"], body["newPassword"] = "", "", ""
	if !here {
		body["new"] = strings.TrimSpace(l.newName.Value)
		if !l.newSign.isCurrent() {
			body["newUser"], body["newPassword"] = strings.TrimSpace(l.newUser.Value), l.newPass.Value
		}
	}
	body["selection"] = l.selection()
	body["limitGB"] = l.limitGB()
	l.r.chooser = true
	l.post("/api/servermove/read", body, "reading", "Reading "+body["old"].(string)+".")
}

// post sends a look or read; passwords leave the fields once sent.
func (l *rsLive) post(path string, body map[string]any, status, msg string) {
	if l.busy {
		return
	}
	l.busy = true
	l.sync()
	api := l.r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		err := api.Post(ctx, path, body, nil)
		l.r.onUI(func() {
			l.busy = false
			l.oldPass.SetValue("")
			l.newPass.SetValue("")
			if err != nil {
				l.status.Say(err.Error(), true)
			} else if st := l.r.state; st != nil {
				if st.ServerMove == nil {
					st.ServerMove = &RsMove{}
				}
				st.ServerMove.Status, st.ServerMove.Message = status, msg
				l.status.Say(msg, false)
			}
			l.sync()
			l.r.relayout()
		})
		l.r.load()
	}()
}

// sites is rlSites: Stop asks in the shared confirmation drawer with the
// old server's name; Start them again goes at once.
func (l *rsLive) sites(action string) {
	m := l.move()
	if m.Old == "" {
		return
	}
	r := l.r
	if action == "start" {
		r.postPlain("/api/servermove/sites", map[string]any{"action": "start", "confirm": m.Old})
		return
	}
	stopped := map[string]bool{}
	for _, s := range m.StoppedSites {
		stopped[s] = true
	}
	var list []string
	for _, s := range m.Sites {
		if !stopped[s] {
			list = append(list, s)
		}
	}
	openMigrateDialog(r.ctx, r.api, r.onUI, r.relayout, migrateDialog{
		Title: "Stop the IIS sites on " + m.Old,
		Paras: []string{"These sites stop on the old server now, so visitors and changes go only to the new server once DNS or the load balancer points there. Nothing else on " + m.Old + " changes. Start them again here to go back."},
		List:  list, Label: "Type the old server’s name to confirm", Expected: m.Old, Button: "Stop the sites",
		Understand: "I understand these sites stop on " + m.Old + " now", Path: "/api/servermove/sites",
		Body: map[string]any{"action": "stop", "sites": []string{}}, Field: "confirm",
		After: func() { go r.load() }, Failed: func(e string) { r.notice.Text, r.notice.Hidden = e, false; r.relayout() },
	})
}

// forget is Finish and remove the copies. While this move's sites are stopped
// it always asks and names them, however actions are confirmed (rule 555).
func (l *rsLive) forget() {
	r, m := l.r, l.move()
	off := len(m.StoppedSites) > 0
	paras := []string{"The packages on both servers (website files and sealed secrets) are removed. The restore’s rollback folders stay on the new server."}
	ask := cfmAsk
	if off {
		ask = cfmAskAlways
		paras = append([]string{"These sites stay stopped on " + m.Old + ": " + strings.Join(m.StoppedSites, ", ") + ". After this, start them again in IIS Manager there, not here."}, paras...)
	}
	ask(r.ctx, "Finish the move", paras, "Finish", func() {
		r.postSay("/api/servermove/forget", map[string]any{"sitesStayOff": off}, "The move from "+firstNonEmpty(m.Old, "the old server")+" is finished. Its copies are being removed.")
	})
}

// openLog is the Move log fold as a right-side drawer (rule 330).
func (l *rsLive) openLog() {
	if l.r.ctx == nil {
		return
	}
	l.logW = openLogDrawer(l.r.ctx, "Move log", l.r.api, l.r.onUI, l.logLines(), func() { l.logW = nil })
}
