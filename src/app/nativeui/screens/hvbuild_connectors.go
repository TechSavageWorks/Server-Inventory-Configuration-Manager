package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The Connectors fold of Build Hyper-V hosts (ncPanel): read a physical
// switch over SSH and an iSCSI array over its HTTPS API, so the checks can
// compare each new node with the existing ones. Switches are only read;
// array changes are made only after a preview and approval. It opens as a
// right-side drawer (rule 330).

type hbConn struct {
	h          *HvBuild
	st         map[string]any
	busy       bool
	body       *ui.Box
	swStatus   *ui.Label
	sanStatus  *ui.Label
	sw, san    map[string]any // the forms: host, vendor, user, password
	swTrust    map[string]string
	sanTrust   map[string]string
	swTrustBox *ui.Box
	sanTrustBx *ui.Box
	devices    *ui.Box
	log        *ui.Label
	buttons    []*ui.Button
}

func (h *HvBuild) connectorsLink() ui.Widget {
	return hbFoldLink("Check physical switch ports or storage array access (optional)", h.openConnectors)
}

func (h *HvBuild) openConnectors() {
	if h.conn == nil {
		h.conn = &hbConn{h: h, sw: map[string]any{}, san: map[string]any{}}
	}
	h.openFold("Switches and storage array", h.conn.build(), ui.DrawerWide+80)
	h.conn.load()
}

// connectorsOpen is #hbConnectors while every step is on one page: the
// section itself instead of the link to its drawer.
func (h *HvBuild) connectorsOpen() ui.Widget {
	if h.conn == nil {
		h.conn = &hbConn{h: h, sw: map[string]any{}, san: map[string]any{}}
	}
	b := h.conn.build().(*ui.Box)
	b.Gap = 8
	sec := ui.VBox(4, hbSectionHead("Switches and storage array", "Read only, optional"), b)
	sec.StyleFn = hbSectionLook
	hbHeadSize(sec, 13)
	h.conn.load()
	return ui.VBox(10, hbLine("Check physical switch ports or storage array access (optional)", ui.ToneText), sec)
}

func (c *hbConn) status(l *ui.Label, text string, bad bool) {
	l.Text, l.Hidden = text, text == ""
	l.Tone = ui.ToneMuted
	if bad {
		l.Tone = ui.ToneBad
	}
}

func (c *hbConn) btn(text string, fn func()) *ui.Button {
	b := ui.SecondaryButton(text, "", fn)
	b.Disabled = c.busy
	c.buttons = append(c.buttons, b)
	return b
}

func (c *hbConn) form(kind string) ui.Widget {
	sw := kind == "switch"
	f, title, from := c.san, "Storage array", "HTTPS management API"
	addr, ph := "Array address", "me5-a.example.com"
	vendorLabel, vendors := "Array", hbMaps(c.st, "arrayVendors")
	if sw {
		f, title, from = c.sw, "Switch", "SSH, read commands only"
		addr, ph = "Switch address", "core-sw1.example.com or 10.0.0.2"
		vendorLabel, vendors = "Operating system", hbMaps(c.st, "switchVendors")
	}
	in := func(key, label, placeholder string, max int, pass bool) ui.Widget {
		t := formInput(placeholder, 0)
		t.Password = pass
		t.SetValue(hbStr(f, key))
		t.OnChange = func(v string) {
			if r := []rune(v); len(r) > max {
				v = string(r[:max])
				t.SetValue(v)
			}
			f[key] = v
		}
		return ui.VBox(4, dcLabel(label), t)
	}
	var opts []ui.Option
	for _, v := range vendors {
		t := hbStr(v, "label")
		if !sw && !hbBool(v, "ready") {
			t += " (not yet)"
		} else if !sw && hbStr(v, "id") != "detect" && !hbBool(v, "fieldTested") {
			t += " (not field-tested)"
		}
		opts = append(opts, ui.Option{Value: hbStr(v, "id"), Text: t, Disabled: !sw && !hbBool(v, "ready")})
	}
	if len(opts) == 0 {
		opts = []ui.Option{{Value: "", Text: "The list could not be read: open this section again", Disabled: true}}
	}
	if hbStr(f, "vendor") == "" {
		for _, o := range opts {
			if !o.Disabled {
				f["vendor"] = o.Value
				break
			}
		}
	}
	vsel := ui.NewSelect(opts, hbStr(f, "vendor"), func(v string) { f["vendor"] = v })
	vsel.PageLook = true
	grid := hbGrid(in("host", addr, ph, 260, false), ui.VBox(4, dcLabel(vendorLabel), vsel), in("user", "Account", "", 128, false), in("password", "Password", "", 256, true))
	st := ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	st.Wrap, st.Hidden = true, true
	trust := ui.VBox(6)
	if sw {
		c.swStatus, c.swTrustBox = st, trust
	} else {
		c.sanStatus, c.sanTrustBx = st, trust
	}
	go_ := c.btn("Connect and read", func() { c.connect(kind, "", "") })
	return hbCard(hbHead(title, formHelp(from)), grid, ui.HBox(8, go_, grow(st)), trust)
}

func (c *hbConn) build() ui.Widget {
	c.buttons = nil
	c.devices = ui.VBox(10)
	c.log = hbLine("", ui.ToneMuted)
	c.log.Mono = true
	help := formHelpWrap("Read the switch ports and the iSCSI array so the checks can compare each new node with the existing ones. Switches are only read: when a port is wrong, the check shows the exact commands to run yourself. Changes on the array are made only after you preview and approve them. Passwords are kept in Windows Credential Manager on this computer, never in a plan or file.")
	c.body = ui.VBox(12, help, c.form("switch"), c.form("san"), c.devices, logRow("Connector messages", func() {
		l := hbLine(strings.Join(hbStrs(c.st, "log"), "\n"), ui.ToneText)
		l.Mono = true
		c.h.openFold("Connector messages", l, ui.DrawerWide)
	}))
	c.render()
	return c.body
}

func (c *hbConn) relayout() {
	c.h.relayout()
}

func (c *hbConn) load() {
	api := c.h.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var data map[string]any
		err := api.Get(ctx, "/api/netconn/state", &data)
		c.h.onUI(func() {
			if err == nil && hbObjOf(data["state"]) != nil {
				c.st = hbObjOf(data["state"])
				c.rebuild()
			} else if c.sanStatus != nil {
				t := "The connectors could not be read. Open this section again."
				if err != nil {
					t = err.Error()
				}
				c.status(c.sanStatus, t, true)
			}
			c.relayout()
		})
	}()
}

// rebuild draws the forms again (their vendor lists) keeping what was typed.
func (c *hbConn) rebuild() {
	if c.body == nil {
		return
	}
	sws, sas := "", ""
	if c.swStatus != nil {
		sws = c.swStatus.Text
	}
	if c.sanStatus != nil {
		sas = c.sanStatus.Text
	}
	shown := c.body
	n := c.build().(*ui.Box)
	shown.Children = n.Children
	c.body = shown
	c.status(c.swStatus, sws, false)
	c.status(c.sanStatus, sas, false)
}

func (c *hbConn) post(path string, body map[string]any, st *ui.Label, done func(map[string]any, error)) {
	if c.busy {
		return
	}
	c.busy = true
	c.status(st, "Working…", false)
	for _, b := range c.buttons {
		b.Disabled = true
	}
	raw, _ := json.Marshal(body)
	api := c.h.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var data map[string]any
		err := api.Post(ctx, path, json.RawMessage(raw), &data)
		c.h.onUI(func() {
			c.busy = false
			if data == nil {
				data = map[string]any{}
			}
			if s := hbObjOf(data["state"]); s != nil {
				c.st = s
			}
			c.render()
			if err != nil {
				c.status(st, err.Error(), true)
			} else {
				c.status(st, ncDoneText(path, data), false)
			}
			if done != nil {
				done(data, err)
			}
			c.relayout()
		})
	}()
}

func ncDoneText(path string, data map[string]any) string {
	if data["preview"] != nil {
		return ""
	}
	if strings.HasSuffix(path, "/forget") {
		return "Forgotten."
	}
	if path == "/api/san/connect" || path == "/api/san/read" {
		sn := hbObjOf(data["snapshot"])
		if sn == nil {
			return "Nothing was read. Check the address and the family, then try again."
		}
		name := hbStr(sn, "system")
		if name == "" {
			name = hbStr(sn, "array")
		}
		if name == "" {
			name = "the array"
		}
		if m := hbStr(sn, "model"); m != "" {
			name += " (" + m + ")"
		}
		return fmt.Sprintf("Read %s: %d host groups, %d hosts, %d volumes.", name, len(hbArr(sn, "groups")), len(hbArr(sn, "hosts")), len(hbArr(sn, "volumes")))
	}
	return "Done."
}

func (c *hbConn) connect(kind, thumb, trustHost string) {
	sw := kind == "switch"
	f, st, trustBox := c.san, c.sanStatus, c.sanTrustBx
	path, what, keyWord, keyField := "/api/san/connect", "array", "certificate", "thumbprint"
	if sw {
		f, st, trustBox = c.sw, c.swStatus, c.swTrustBox
		path, what, keyWord, keyField = "/api/netconn/connect", "switch", "SSH host key", "hostKey"
	}
	host := strings.TrimSpace(hbStr(f, "host"))
	if host == "" {
		c.status(st, "Type the "+what+" address first.", true)
		c.relayout()
		return
	}
	body := map[string]any{"host": host, "vendor": hbStr(f, "vendor"), "user": strings.TrimSpace(hbStr(f, "user")), "password": hbStr(f, "password")}
	if thumb != "" {
		body[keyField] = thumb
		if trustHost != "" {
			body["trustHost"] = trustHost
		}
	}
	c.post(path, body, st, func(data map[string]any, err error) {
		trustBox.Children = nil
		if t := hbStr(data, "trust"); t != "" {
			th := hbStr(data, "trustHost")
			var text string
			switch {
			case hbBool(data, "changed"):
				who := th
				if who == "" {
					who = host
				}
				text = "The " + keyWord + " of " + who + " CHANGED since you trusted it. Check with the " + what + "'s console before trusting: " + t
			case th != "":
				text = host + " did not answer. This computer does not know the other controller " + th + " yet. Check that this " + keyWord + " is the " + what + "'s own: " + t
			default:
				text = "This computer does not know " + host + " yet. Check that this " + keyWord + " is the " + what + "'s own: " + t
			}
			label := "Trust this certificate and read"
			if sw {
				label = "Trust this key and read"
			}
			trustBox.Children = []ui.Widget{warnAlert(text), ui.HBox(0, c.btn(label, func() { c.connect(kind, t, th) }), ui.Spacer())}
			return
		}
		if err == nil {
			f["password"] = ""
			c.rebuild()
		}
	})
}

// render draws the read switches and arrays.
func (c *hbConn) render() {
	if c.devices == nil {
		return
	}
	c.devices.Children = nil
	for _, sw := range hbMaps(c.st, "switches") {
		sw := sw
		label := hbStr(sw, "label")
		if label == "" {
			label = hbStr(sw, "vendor")
		}
		line := "Read when the checks run"
		tone := ui.ToneMuted
		switch {
		case hbStr(sw, "error") != "":
			line, tone = "Not read: "+hbStr(sw, "error"), ui.ToneWarn
		case hbT(hbStr(sw, "readAt")).IsZero():
		default:
			line = fmt.Sprintf("%d ports, %d MAC addresses, %d LLDP neighbors, read %s", int(hbNum(sw, "ports")), int(hbNum(sw, "macs")), int(hbNum(sw, "lldp")), c.h.when(hbStr(sw, "readAt")))
		}
		text := ui.VBox(2, hbLine(hbStr(sw, "host")+" · "+label+" · "+hbStr(sw, "user"), ui.ToneText), hbLine(line, tone))
		row := ui.HBox(8, grow(text), c.btn("Read again", func() {
			c.post("/api/netconn/read", map[string]any{"host": hbStr(sw, "host"), "vendor": hbStr(sw, "vendor"), "user": hbStr(sw, "user")}, c.swStatus, nil)
		}), c.btn("Forget", func() { c.post("/api/netconn/forget", map[string]any{"host": hbStr(sw, "host")}, c.swStatus, nil) }))
		row.Align = ui.AlignCenter
		c.devices.Children = append(c.devices.Children, hbCard(row))
	}
	for _, a := range hbMaps(c.st, "arrays") {
		c.devices.Children = append(c.devices.Children, c.arrayCard(a))
	}
	busy := c.busy || hbBool(c.st, "busy")
	for _, b := range c.buttons {
		b.Disabled = busy
	}
}

var ncStateWords = map[string]string{"ready": "Ready", "blocked": "Blocked", "noinitiator": "No initiator yet", "incomplete": "Read incomplete"}

// arrayCard is ncArrayCard.
func (c *hbConn) arrayCard(a map[string]any) ui.Widget {
	h := c.h
	host := hbStr(a, "host")
	snap, an := hbObjOf(a["snapshot"]), hbObj(a, "analysis")
	label := hbStr(a, "label")
	if label == "" {
		label = hbStr(a, "vendor")
	}
	text := ui.VBox(2, ui.Text(host+" · "+label+" · "+hbStr(a, "user"), 12.5, ui.WeightBold, ui.ToneText))
	if d := hbStr(a, "detected"); d != "" {
		t := "Detected: " + d
		if rf := hbStr(a, "readFrom"); rf != "" && rf != host {
			t += " · read through " + rf
		}
		text.Children = append(text.Children, hbLine(t, ui.ToneMuted))
	}
	switch {
	case hbStr(a, "error") != "":
		text.Children = append(text.Children, hbWarnLine("Not read: "+hbStr(a, "error")))
	case snap != nil && hbStr(a, "readAt") != "":
		text.Children = append(text.Children, hbLine("Read "+h.when(hbStr(a, "readAt")), ui.ToneMuted))
	default:
		text.Children = append(text.Children, hbLine("Not read yet: select Read again.", ui.ToneMuted))
	}
	read := func() {
		c.post("/api/san/read", map[string]any{"host": host, "vendor": hbStr(a, "vendor"), "user": hbStr(a, "user")}, c.sanStatus, nil)
	}
	head := ui.HBox(8, grow(text), c.btn("Read again", read), c.btn("Forget", func() { c.post("/api/san/forget", map[string]any{"host": host}, c.sanStatus, nil) }))
	card := hbCard(head)
	if snap == nil {
		return card
	}
	inits := hbMaps(snap, "initiators")
	logged := 0
	for _, i := range inits {
		if hbBool(i, "discovered") {
			logged++
		}
	}
	facts := ui.VBox(3)
	fact := func(k, v string) {
		if v == "" {
			return
		}
		r := ui.HBox(12, hbCell(hbLine(k, ui.ToneMuted), 160), grow(hbLine(v, ui.ToneText)))
		facts.Children = append(facts.Children, r)
	}
	fact("Name", hbStr(snap, "system"))
	fact("Model", hbStr(snap, "model"))
	fact("Firmware", hbStr(snap, "firmware"))
	fact("Connected by", strings.ReplaceAll(strings.ToUpper(hbStr(snap, "transport")), ",", ", "))
	for _, ct := range hbMaps(snap, "controllers") {
		var p []string
		if ad := hbStr(ct, "address"); ad != "" {
			p = append(p, IPMaskText(ad))
		}
		if s := hbStr(ct, "state"); s != "" {
			p = append(p, s)
		}
		if f := hbStr(ct, "firmware"); f != "" {
			p = append(p, "firmware "+f)
		}
		v := strings.Join(p, " · ")
		if v == "" {
			v = "Read"
		}
		fact("Controller "+hbStr(ct, "name"), v)
	}
	fact("Host groups", fmt.Sprint(len(hbArr(snap, "groups"))))
	fact("Hosts", fmt.Sprint(len(hbArr(snap, "hosts"))))
	fact("Initiators", fmt.Sprintf("%d (%d logged in)", len(inits), logged))
	fact("Volumes", fmt.Sprint(len(hbArr(snap, "volumes"))))
	fact("Mappings", fmt.Sprint(len(hbArr(snap, "mappings"))))
	card.Children = append(card.Children, facts)
	for _, n := range append(hbStrs(snap, "notes"), hbStrs(an, "notes")...) {
		card.Children = append(card.Children, hbLine(n, ui.ToneMuted))
	}
	if b := hbStr(an, "blocked"); b != "" {
		card.Children = append(card.Children, warnAlert(b))
	}
	for _, n := range hbMaps(an, "nodes") {
		n := n
		word := ncStateWords[hbStr(n, "state")]
		if word == "" {
			word = "Needs array steps"
		}
		chipCls := "run-canceled"
		switch hbStr(n, "state") {
		case "ready":
			chipCls = "run-succeeded"
		case "blocked":
			chipCls = "run-failed"
		}
		tx := ui.VBox(2, ui.HBox(8, runChip(word, chipCls), grow(hbLine(hbStr(n, "text"), ui.ToneText))))
		if w := hbStr(n, "why"); w != "" {
			tx.Children = append(tx.Children, hbLine(w, ui.ToneMuted))
		}
		row := ui.HBox(8, grow(tx))
		steps := hbMaps(n, "steps")
		if len(steps) > 0 && hbBool(n, "canApply") && hbStr(n, "state") != "blocked" {
			row.Children = append(row.Children, c.btn("Prepare the array for "+hbStr(n, "label")+"…", func() { c.prepare(host, n) }))
		}
		if hbStr(n, "state") == "ready" {
			nl := hbStr(n, "label")
			b := c.btn("Check "+nl+" sees the disks", func() {
				h.verify("storage")
				c.status(c.sanStatus, "Checking "+nl+". Results show under Connect storage. Nothing is changed.", false)
			})
			b.Tooltip = "Runs the storage checks on the node: iSCSI sessions and logins, each array disk shown once, MPIO and the array mappings. Nothing is changed."
			row.Children = append(row.Children, b)
		}
		card.Children = append(card.Children, row)
		if len(steps) > 0 && !hbBool(n, "canApply") {
			var lines []string
			for i, x := range steps {
				t := fmt.Sprintf("%d. %s", i+1, hbStr(x, "text"))
				if cmd := hbStr(x, "command"); cmd != "" {
					t += " (" + cmd + ")"
				}
				lines = append(lines, t)
			}
			card.Children = append(card.Children, hbBullets(lines, ui.ToneText), ui.HBox(0, c.btn("Check again", read), ui.Spacer()))
		}
	}
	card.Children = append(card.Children, c.groupsLink(host, snap, an), c.volumesLink(host, snap, an))
	return card
}

func ncSize(b float64) string {
	if b <= 0 {
		return ""
	}
	u := []string{"bytes", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for b >= 1024 && i < len(u)-1 {
		b /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%g %s", b, u[i])
	}
	if b >= 100 {
		return fmt.Sprintf("%.0f %s", b, u[i])
	}
	return fmt.Sprintf("%.1f %s", b, u[i])
}

func (c *hbConn) groupsLink(host string, snap, an map[string]any) ui.Widget {
	vmHosts, vmGroups := hbStrs(an, "vmwareHosts"), hbStrs(an, "vmwareGroups")
	clusterGroup := hbStr(an, "clusterGroup")
	initBy := map[string]map[string]any{}
	for _, i := range hbMaps(snap, "initiators") {
		initBy[strings.ToLower(hbStr(i, "id"))] = i
	}
	idLine := func(id string) string {
		i := initBy[strings.ToLower(id)]
		t := id
		if nk := hbStr(i, "nickname"); nk != "" {
			t += " (" + nk + ")"
		}
		if hbBool(i, "discovered") {
			return t + " · logged in"
		}
		return t + " · not logged in"
	}
	type grow3 struct{ g, h, ids string }
	var rows []grow3
	inGroup := map[string]bool{}
	for _, g := range hbMaps(snap, "groups") {
		for _, hn := range hbStrs(g, "hosts") {
			inGroup[hn] = true
		}
	}
	hostIDs := func(hn string) string {
		for _, x := range hbMaps(snap, "hosts") {
			if hbStr(x, "name") == hn {
				var l []string
				for _, id := range hbStrs(x, "initiators") {
					l = append(l, idLine(id))
				}
				return strings.Join(l, "\n")
			}
		}
		return ""
	}
	tagged := func(g, hn string) string {
		t := g
		if t == "" {
			t = "(no group)"
		}
		if g != "" && g == clusterGroup {
			t += " [This cluster]"
		}
		if (g != "" && indexStr(vmGroups, g) >= 0) || indexStr(vmHosts, hn) >= 0 {
			t += " [VMware]"
		}
		return t
	}
	for _, g := range hbMaps(snap, "groups") {
		for _, hn := range hbStrs(g, "hosts") {
			rows = append(rows, grow3{tagged(hbStr(g, "name"), hn), hn, hostIDs(hn)})
		}
	}
	known := map[string]bool{}
	for _, x := range hbMaps(snap, "hosts") {
		if !inGroup[hbStr(x, "name")] {
			rows = append(rows, grow3{tagged("", hbStr(x, "name")), hbStr(x, "name"), hostIDs(hbStr(x, "name"))})
		}
		for _, id := range hbStrs(x, "initiators") {
			known[strings.ToLower(id)] = true
		}
	}
	for _, i := range hbMaps(snap, "initiators") {
		if !known[strings.ToLower(hbStr(i, "id"))] {
			rows = append(rows, grow3{"(in no host)", hbStr(i, "nickname"), idLine(hbStr(i, "id"))})
		}
	}
	title := fmt.Sprintf("Host groups and hosts (%d)", len(rows))
	return hbFoldLink(title, func() {
		head := newEqualCols(3, 10)
		head.Children = []ui.Widget{dcLabel("Group"), dcLabel("Host"), dcLabel("Initiators")}
		t := ui.VBox(5, head)
		for _, r := range rows {
			cols := newEqualCols(3, 10)
			cols.Top = true
			ids := hbLine(r.ids, ui.ToneText)
			ids.Mono = true
			cols.Children = []ui.Widget{hbLine(r.g, ui.ToneText), hbLine(r.h, ui.ToneText), ids}
			t.Children = append(t.Children, cols)
		}
		c.h.openFold(host+": "+title, t, ui.DrawerWide+120)
	})
}

func (c *hbConn) volumesLink(host string, snap, an map[string]any) ui.Widget {
	vols := hbMaps(snap, "volumes")
	uses := hbObj(an, "volumes")
	title := fmt.Sprintf("Volumes (%d)", len(vols))
	return hbFoldLink(title, func() {
		head := newEqualCols(4, 10)
		head.Children = []ui.Widget{dcLabel("Volume"), dcLabel("Size"), dcLabel("WWN or serial"), dcLabel("Mapped to")}
		t := ui.VBox(5, head)
		for _, v := range vols {
			u := hbObj(uses, hbStr(v, "name"))
			name := hbStr(v, "name")
			switch hbStr(u, "use") {
			case "cluster":
				if d := hbStr(u, "disk"); d != "" {
					name += " [Cluster disk " + d + "]"
				} else {
					name += " [This cluster]"
				}
			case "vmware":
				name += " [VMware, never offered]"
			}
			var maps []string
			for _, m := range hbMaps(snap, "mappings") {
				if hbStr(m, "volume") != hbStr(v, "name") {
					continue
				}
				var t string
				switch hbStr(m, "kind") {
				case "all":
					t = "Everyone (default map)"
				case "group":
					t = "Group " + hbStr(m, "target")
				case "host":
					t = "Host " + hbStr(m, "target")
				default:
					t = hbStr(m, "target")
				}
				t += " · LUN " + hbStr(m, "lun") + " · " + hbStr(m, "access")
				if p := hbStr(m, "ports"); p != "" {
					t += " · ports " + p
				}
				maps = append(maps, t)
			}
			if via := hbStr(u, "via"); via != "" {
				if via == "both" {
					maps = append(maps, "Cluster access: both the group and the host's own map (harmless; the host map can go, the group map must stay)")
				} else {
					maps = append(maps, "Cluster access: "+via)
				}
			}
			id := hbStr(v, "wwn")
			if id == "" {
				id = hbStr(v, "serial")
			}
			idl := hbLine(id, ui.ToneText)
			idl.Mono = true
			cols := newEqualCols(4, 10)
			cols.Top = true
			cols.Children = []ui.Widget{hbLine(name, ui.ToneText), hbLine(ncSize(hbNum(v, "sizeBytes")), ui.ToneText), idl, hbLine(strings.Join(maps, "\n"), ui.ToneText)}
			t.Children = append(t.Children, cols)
		}
		c.h.openFold(host+": "+title, t, ui.DrawerWide+120)
	})
}

// prepare is ncPreview: previews the array steps for a node, then asks.
func (c *hbConn) prepare(host string, n map[string]any) {
	target := hbStr(n, "label") + " on " + host
	c.post("/api/san/apply", map[string]any{"target": target}, c.sanStatus, func(data map[string]any, err error) {
		p := hbObjOf(data["preview"])
		if err != nil || p == nil {
			return
		}
		steps := hbMaps(p, "steps")
		if len(steps) == 0 {
			c.status(c.sanStatus, hbStr(n, "label")+" already has the same access on "+host+". Nothing to change.", false)
			return
		}
		var list []string
		for i, x := range steps {
			t := fmt.Sprintf("%d. %s", i+1, hbStr(x, "text"))
			if cmd := hbStr(x, "command"); cmd != "" {
				t += " (" + cmd + ")"
			}
			list = append(list, t)
		}
		exp := hbStr(p, "confirm")
		if exp == "" {
			exp = hbStr(hbObjOf(p["req"]), "node")
		}
		h := c.h
		h.lastTick = openMigrateDialog(h.ctx, h.api, h.onUI, h.relayout, migrateDialog{Title: "Prepare " + host + " for " + hbStr(n, "label"),
			Understand: "I understand these changes are made on the array " + host + " now", Path: "/api/san/apply", Body: map[string]any{"target": target, "hash": p["hash"]},
			Expected: exp, Label: "Type the plan's name to approve", Button: "Approve and apply",
			Paras: []string{"These steps run on the array in this order, and nothing else. If the array changed since this preview, nothing runs and you preview again. Nothing is removed, unmapped or replaced."},
			List:  list,
			After: func() {
				c.status(c.sanStatus, "Done on "+host+", then read again. Run the checks again to confirm.", false)
				c.load()
			},
			Failed: func(e string) { c.status(c.sanStatus, e, true); c.relayout() }})
	})
}
