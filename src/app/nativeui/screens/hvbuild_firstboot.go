package screens

import (
	"context"
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Hands-off first boot (hvbuild_firstboot.go on the server): per node, the
// Windows Setup answer files from the plan and the ESXi host's saved layout,
// packed as an ISO after a preview; optionally attached with the Windows ISO
// through the server's iDRAC or iLO (Redfish). Passwords live only in the
// form here and are cleared after use; the plan keeps the settings without
// secrets.

type hbFirstBoot struct {
	node    string
	preview map[string]any
	stale   bool
	bmc     map[string]any // {view, plan}
	cert    map[string]any
	form    map[string]any

	status   *ui.Label
	confirm  *ui.ConfirmTick
	bmcTick  *ui.ConfirmTick
	live     func()
	buildB   *ui.Button
	buildWhy *ui.Label
	applyB   *ui.Button
	applyWhy *ui.Label
}

var hbFbEditions = [][2]string{{"1", "Standard (Server Core)"}, {"2", "Standard (Desktop Experience)"}, {"3", "Datacenter (Server Core)"}, {"4", "Datacenter (Desktop Experience)"}}

func (h *HvBuild) fbKey() string { return strings.ToUpper(h.fb.node) }

func (h *HvBuild) fbForm() map[string]any {
	if h.fb.form == nil {
		h.fb.form = map[string]any{}
	}
	return h.fb.form
}

// fbEntry is hbFbEntry: the plan's first boot settings of the node.
func (h *HvBuild) fbEntry(plan map[string]any) map[string]any {
	if h.fb.preview == nil {
		return nil
	}
	var e map[string]any
	for _, f := range hbMaps(plan, "firstBoot") {
		if strings.ToUpper(hbStr(f, "node")) == h.fbKey() {
			e = f
		}
	}
	if e == nil {
		e = hbObjOf(hbClone(h.fb.preview["firstBoot"]))
		if e == nil {
			e = map[string]any{}
		}
		plan["firstBoot"] = append(hbArr(plan, "firstBoot"), e)
	}
	for k, v := range hbObjOf(h.fb.preview["why"]) {
		if s, ok := v.(string); ok {
			h.whys.set(e, k, s)
		}
	}
	return e
}

func (h *HvBuild) fbSay(text string, bad bool) {
	if h.fb.status == nil {
		return
	}
	h.fb.status.Text, h.fb.status.Hidden = text, text == ""
	h.fb.status.Tone = ui.ToneMuted
	if bad {
		h.fb.status.Tone = ui.ToneBad
	}
}

// fbPost is vmPost into the first boot card's status line.
func (h *HvBuild) fbPost(path string, body map[string]any, done func(error, map[string]any)) {
	h.busy = true
	h.syncChrome()
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		var data map[string]any
		err := h.api.Post(ctx, path, body, &data)
		h.onUI(func() {
			h.busy = false
			if err != nil {
				h.fbSay(err.Error(), true)
			}
			if done != nil {
				done(err, data)
			}
			h.syncChrome()
			h.relayout()
		})
		h.load()
	}()
}

// fbPreview is hbFbPreview.
func (h *HvBuild) fbPreview() {
	if h.fb.node == "" {
		return
	}
	h.saveThen(func() {
		h.fbPost("/api/hvbuild/firstboot/preview", map[string]any{"node": h.fb.node}, func(err error, data map[string]any) {
			if err != nil {
				return
			}
			h.fb.preview = hbObjOf(data["preview"])
			h.fb.stale = false
			if h.plan != nil && h.fb.preview != nil {
				var keep []any
				for _, f := range hbMaps(h.plan, "firstBoot") {
					if strings.ToUpper(hbStr(f, "node")) != h.fbKey() {
						keep = append(keep, f)
					}
				}
				h.plan["firstBoot"] = append(keep, hbClone(h.fb.preview["firstBoot"]))
			}
			h.refreshFold()
		})
	})
}

// refreshFold draws the editor again, and the open first boot drawer.
func (h *HvBuild) refreshFold() {
	h.renderEditor()
	if h.fbBody != nil {
		h.fbBody.Children = []ui.Widget{h.firstBootInner(h.plan)}
	}
	h.relayout()
}

func (h *HvBuild) fbTouch() {
	if h.fb.preview != nil {
		h.fb.stale = true
	}
	h.touch()
}

// fbBuildWhy is hbFbBuildWhy.
func (h *HvBuild) fbBuildWhy() string {
	p := h.fb.preview
	if p == nil {
		return "Preview first."
	}
	if h.fb.stale || h.dirty {
		return "Settings changed: save and preview again."
	}
	if len(hbArr(p, "blocks")) > 0 {
		return "Fix what the preview lists first."
	}
	f := h.fbForm()
	if hbStr(f, "adminPassword") == "" {
		return "Type the local Administrator password."
	}
	if hbStr(f, "adminPassword") != hbStr(f, "adminPassword2") {
		return "The two passwords differ."
	}
	if !cfmOk(h.fb.confirm) {
		if ui.ConfirmStyle == "typed" {
			return "Type " + hbStr(hbObjOf(p["firstBoot"]), "computerName") + " to confirm."
		}
		return "Tick the box to confirm."
	}
	return ""
}

// fbApplyWhy is hbFbApplyWhy.
func (h *HvBuild) fbApplyWhy() string {
	b, fb := h.fb.bmc, hbObjOf(h.fb.preview["firstBoot"])
	if b == nil || fb == nil {
		return "Read the controller first."
	}
	bp := hbObjOf(b["plan"])
	if len(hbArr(bp, "blocks")) > 0 {
		return "Fix what the controller check lists first."
	}
	if len(hbArr(bp, "changes")) == 0 {
		return "Nothing to change."
	}
	if !cfmOk(h.fb.bmcTick) {
		if ui.ConfirmStyle == "typed" {
			return "Type " + hbStr(fb, "computerName") + " to confirm."
		}
		return "Tick the box to confirm."
	}
	return ""
}

func hbFbList(title string, items []string, tone ui.Tone) ui.Widget {
	if len(items) == 0 {
		return nil
	}
	size, ink := 14.0, "#1b2333"
	switch tone {
	case ui.ToneMuted:
		size, ink = 12, "#52647c" // .vm-note
	}
	list := ui.VBox(0)
	list.Style.Padding = ui.Insets{Top: 12, Bottom: 12, Left: 27}
	for _, it := range items {
		dot := bodyText("•", size, ui.WeightNormal, ink)
		dot.FixedW = 13
		list.Children = append(list.Children, ui.HBox(0, dot, grow(bodyText(it, size, ui.WeightNormal, ink))))
	}
	b := ui.VBox(0)
	if title == "" {
		list.Style.Padding.Top = 0 // its margin falls into the list above's
	} else {
		b.Children = append(b.Children, bodyText(title, 14, ui.WeightBold, "#1b2333"))
	}
	b.Children, b.Above = append(b.Children, list), -1
	return b
}

func appendW(b *ui.Box, ws ...ui.Widget) {
	for _, w := range ws {
		if w != nil {
			b.Children = append(b.Children, w)
		}
	}
}

// firstBootCard is hbFirstBootCard; the drawer redraws its inner part.
func (h *HvBuild) firstBootCard(plan map[string]any) ui.Widget {
	h.fbBody = ui.VBox(0, h.firstBootInner(plan))
	return h.fbBody
}

func (h *HvBuild) firstBootInner(plan map[string]any) ui.Widget {
	box := hbStack()
	head := hbHead("Install Windows hands-off (optional)", &mvPill{text: "Answer ISO written on this computer; the server installs itself", bg: "#e6eefb", ink: "#1d4ed8", weight: ui.WeightBold})
	box.Children = append(box.Children, head, hbLine("For a server that is about to get Windows: an answer ISO, attached beside the Windows Server ISO, installs Windows and gives the server its name, management port (found by MAC address), VLAN, address, DNS servers, time zone, Remote Desktop, WinRM, the iSCSI service and, when asked, its domain membership. Then Read nodes works without anyone at the console.", ui.ToneMuted))
	var names []map[string]any
	for _, n := range hbMaps(plan, "nodes") {
		if strings.TrimSpace(hbStr(n, "name")) != "" || hbStr(n, "esxi") != "" {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		box.Children = append(box.Children, formHelp("Add a node first."))
		return hbCard(box)
	}
	nameOf := func(n map[string]any) string {
		if v := hbStr(n, "name"); v != "" {
			return v
		}
		return hbStr(n, "esxi")
	}
	if h.fb.node != "" {
		found := false
		for _, n := range names {
			if strings.ToUpper(nameOf(n)) == h.fbKey() {
				found = true
			}
		}
		if !found {
			h.fb.node, h.fb.preview = "", nil
		}
	}
	choices := [][2]string{{"", "Choose a node"}}
	all := hbMaps(plan, "nodes")
	for _, n := range names {
		idx := 0
		for i, x := range all {
			if fmt.Sprintf("%p", x) == fmt.Sprintf("%p", n) {
				idx = i
			}
		}
		t := h.nodeLabel(n, idx)
		if hbBool(n, "existingHost") {
			t += " (already Hyper-V)"
		}
		choices = append(choices, [2]string{nameOf(n), t})
	}
	pick := map[string]any{"v": h.fb.node}
	nodeSel := h.sel(pick, "v", "Node", choices, hbOpt{noTouch: true, change: func(v string) {
		h.fb.node, h.fb.preview, h.fb.bmc, h.fb.cert = v, nil, nil, nil
		h.refreshFold()
	}})
	pvText := "Fill in and preview"
	if h.fb.preview != nil {
		pvText = "Preview again"
		if h.fb.stale || h.dirty {
			pvText = "Save and preview again"
		}
	}
	var pv *ui.Button
	if h.fb.preview != nil && !h.fb.stale {
		pv = ui.SecondaryButton(pvText, "", h.fbPreview)
	} else {
		pv = ui.PrimaryButton(pvText, h.fbPreview)
	}
	pv.Disabled = h.fb.node == ""
	box.Children = append(box.Children, hbGrid(nodeSel, ui.VBox(4, ui.Spacer(), ui.HBox(0, pv, ui.Spacer()))))
	h.fb.status = dcWhy()
	h.fb.status.Hidden = true
	box.Children = append(box.Children, h.fb.status)
	p := h.fb.preview
	if p == nil {
		return hbCard(box)
	}
	fb := h.fbEntry(plan)
	if _, ok := fb["dns"].([]any); !ok {
		fb["dns"] = []any{}
	}
	sug := func(k string) *hbSug { return &hbSug{fb, k} }
	opt := func(k string, o hbOpt) hbOpt {
		o.sug = sug(k)
		o.input = func(string) { h.fbTouch() }
		return o
	}
	if l := hbStr(p, "layout"); l != "" {
		box.Children = append(box.Children, formHelp("Filled in from the saved network layout of "+l+". Everything stays changeable."))
	}
	var macW ui.Widget
	var pc [][2]string
	for _, x := range hbMaps(p, "ports") {
		t := hbStr(x, "device") + " " + hbMac(hbStr(x, "mac"))
		if sp := hbNum(x, "speedMb"); sp > 0 {
			t += " " + hbSpeedText(sp)
		}
		if !hbBool(x, "link") {
			t += " (no link)"
		}
		if sw := hbStr(x, "switch"); sw != "" {
			t += " on " + sw
		}
		if r := hbStrs(x, "roles"); len(r) > 0 {
			t += " (" + strings.Join(r, ", ") + ")"
		}
		pc = append(pc, [2]string{hbMac(hbStr(x, "mac")), t})
	}
	if len(pc) > 0 {
		if m := hbStr(fb, "mac"); m != "" {
			found := false
			for _, c := range pc {
				if c[0] == hbMac(m) {
					found = true
				}
			}
			if !found {
				pc = append(pc, [2]string{hbMac(m), hbMac(m)})
			}
		}
		macW = h.sel(fb, "mac", "Management port", append([][2]string{{"", "Choose the port"}}, pc...), hbOpt{sug: sug("mac"), change: func(string) { h.fbTouch() }})
	} else {
		macW = h.input(fb, "mac", "Management port MAC address", opt("mac", hbOpt{max: 17, placeholder: "00-1A-2B-3C-4D-5E"}))
	}
	box.Children = append(box.Children,
		hbGrid(h.input(fb, "computerName", "Computer name", opt("computerName", hbOpt{max: 15})), macW, h.input(fb, "vlan", "Management VLAN (empty for untagged)", opt("vlan", hbOpt{max: 4}))),
		hbGrid(h.input(fb, "ip", "Management address and subnet mask", opt("ip", hbOpt{max: 40, ipMask: true, placeholder: "10.0.20.11 / 255.255.255.0"})), h.input(fb, "gateway", "Default gateway", opt("gateway", hbOpt{max: 15})), h.input(fb, "dns", "DNS servers", opt("dns", hbOpt{max: 80, list: true}))),
		hbGrid(h.input(fb, "timeZone", "Time zone (Windows name)", opt("timeZone", hbOpt{max: 64})), h.input(fb, "locale", "Language and keyboard", opt("locale", hbOpt{max: 10})),
			h.sel(fb, "imageIndex", "Edition", hbFbEditions, hbOpt{number: true, sug: sug("imageIndex"), change: func(string) { h.fbTouch() }}),
			h.sel(fb, "firmware", "Firmware", [][2]string{{"uefi", "UEFI"}, {"bios", "BIOS"}}, hbOpt{sug: sug("firmware"), change: func(string) { h.fbTouch() }})),
		hbGrid(h.input(fb, "installDisk", "Install Windows on disk number", hbOpt{max: 2, number: true, input: func(string) { h.fbTouch() }})),
		h.check(fb, "eraseDisk", "Erase that disk without asking (fully hands-off). Unmap SAN LUNs from the server first, or another disk may have that number.", func() { h.fbTouch(); h.refreshFold() }),
		h.check(fb, "joinDomain", "Join the domain at first boot (offline domain join made here with your sign-in; no domain password goes on the media)", func() { hbMine(fb, "joinDomain"); h.fbTouch(); h.refreshFold() }))
	if hbBool(fb, "joinDomain") {
		box.Children = append(box.Children, hbGrid(h.input(fb, "domain", "Domain", opt("domain", hbOpt{max: 253})), h.input(fb, "ou", "Organizational unit (optional)", hbOpt{max: 512, placeholder: "OU=Hyper-V,DC=corp,DC=example,DC=com", input: func(string) { h.fbTouch() }})),
			h.check(fb, "reuseAccount", "Reuse a computer account of that name if one exists (its password is reset)", func() { h.fbTouch() }))
	}
	for _, x := range [][2]string{{"noRdp", "Remote Desktop"}, {"noWinrm", "WinRM (needed by Read nodes)"}, {"noIscsi", "iSCSI initiator service (gives the node its iSCSI name)"}} {
		x := x
		box.Children = append(box.Children, hbTick("Turn on "+x[1], !hbBool(fb, x[0]), func(on bool) { fb[x[0]] = !on; h.fbTouch() }))
	}
	foW, foF := h.inputF(fb, "folder", "Write the answer ISO in", opt("folder", hbOpt{max: 260}))
	foB := PathBrowse(h.api, h.Post, foF, nil, PathPick{Kind: "folder", Title: "Choose where the answer ISO is written. A share the server's iDRAC or iLO can reach lets it attach the ISO from there."})
	box.Children = append(box.Children, hbGrid(hbBeside(foW, foB)))
	pre := ui.VBox(0)
	pre.Above = 5
	if h.fb.stale || h.dirty {
		pre.Children = append(pre.Children, warnAlert("Changed since the preview: save and preview again before building."))
	}
	appendW(pre, hbFbList("Fix first", hbStrs(p, "blocks"), ui.ToneBad), hbFbList("Building the ISO will", hbStrs(p, "changes"), ui.ToneText), hbFbList("Notes", hbStrs(p, "notes"), ui.ToneMuted))
	for _, f := range hbMaps(p, "files") {
		f := f
		pre.Children = append(pre.Children, hbFold(hbStr(f, "path"), 14, false, "#1b2333", func() {
			openDetails(h.ctx, hbStr(f, "path"), hbStr(f, "text"))
		}))
	}
	box.Children = append(box.Children, pre)
	form := h.fbForm()
	box.Children = append(box.Children, hbGrid(
		h.input(form, "adminPassword", "Local Administrator password (used for this ISO only)", hbOpt{password: true, max: 127, noTouch: true, input: func(string) { h.fbLive() }}),
		h.input(form, "adminPassword2", "Type it again", hbOpt{password: true, max: 127, noTouch: true, input: func(string) { h.fbLive() }}),
		h.input(form, "productKey", "Product key (optional)", hbOpt{max: 29, noTouch: true, placeholder: "XXXXX-XXXXX-XXXXX-XXXXX-XXXXX", input: func(string) { h.fbLive() }})))
	cn := hbStr(fb, "computerName")
	what := "I understand an answer ISO for " + cn + " is written"
	if hbBool(fb, "joinDomain") {
		what += " and its computer account is made in " + hbStr(fb, "domain")
	}
	what += ". It holds the Administrator password: I will keep it private and delete it once the server is built."
	h.fb.confirm = typedAs(ui.NewConfirmTick(what, func(bool) { h.fbLive() }), cn, "Type "+cn+" to confirm")
	h.fb.confirm.Hidden = ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"
	box.Children = append(box.Children, h.fb.confirm)
	h.fb.buildB = ui.PrimaryButton("Build the answer ISO", func() {
		cfmAsk(h.ctx, "Build the answer ISO for "+cn+"?", hbStrs(p, "changes"), "Build", func() {
			body := map[string]any{"node": h.fb.node, "hash": p["hash"], "confirm": cfmVal(h.fb.confirm), "adminPassword": hbStr(form, "adminPassword"), "productKey": strings.TrimSpace(hbStr(form, "productKey"))}
			h.fbPost("/api/hvbuild/firstboot/build", body, func(err error, data map[string]any) {
				form["adminPassword"], form["adminPassword2"], form["productKey"] = "", "", ""
				h.fb.confirm.Checked = false
				if err == nil {
					h.fbSay("Wrote "+hbStr(data, "path")+".", false)
				}
				h.refreshFold()
			})
		})
	})
	openF := ui.SecondaryButton("Open folder", "", func() {
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
			defer c()
			if err := h.api.Post(ctx, "/api/open", map[string]any{"kind": "hvbuildfirstboot"}, nil); err != nil {
				h.onUI(func() { h.fbSay(err.Error(), true); h.relayout() })
			}
		}()
	})
	h.fb.buildWhy = dcWhy()
	built := ui.Text("", 12.5, ui.WeightNormal, ui.ToneGood)
	built.Wrap = true
	box.Children = append(box.Children, ui.HBox(8, h.fb.buildB, openF, ui.Spacer()), h.fb.buildWhy, built)
	// The Windows Server ISO.
	isoW, isoF := h.inputF(fb, "windowsIso", "Where this computer reads it (path, share or https)", hbOpt{max: 1024, input: func(string) { h.fbTouch() }})
	isoB := PathBrowse(h.api, h.Post, isoF, nil, PathPick{Kind: "file", Filter: "iso", Title: "Choose the Windows Server ISO."})
	hashGo := ui.SecondaryButton("Check its SHA-256", "", func() {
		h.saveThen(func() {
			h.fbPost("/api/hvbuild/firstboot/isohash", map[string]any{"node": h.fb.node}, func(error, map[string]any) { h.fbLive() })
		})
	})
	hashStop := ui.SecondaryButton("Stop", "", func() {
		h.fbPost("/api/hvbuild/firstboot/isohash", map[string]any{"node": h.fb.node, "stop": true}, nil)
	})
	hashStop.Kind = ui.BtnDanger
	hashL := dcWhy()
	win := hbCard(hbHead("Windows Server ISO"),
		hbGrid(hbBeside(isoW, isoB), h.input(fb, "windowsSha256", "SHA-256 from Microsoft's download page", hbOpt{max: 64, input: func(string) { h.fbTouch() }})),
		ui.HBox(8, hashGo, hashStop, ui.Spacer()), hashL)
	box.Children = append(box.Children, win)
	// The controller.
	bmc := hbCard(hbHead("Attach through the iDRAC or iLO (optional)", hbWhere("Redfish, from this computer")),
		hbLine("The controller attaches both ISOs as read-only virtual CD/DVDs from a share (iDRAC) or a web address (iDRAC or iLO), sets the next start to boot once from them and, only if you choose, powers the server on or asks it to restart. It never ejects media it did not attach and never forces a power off. The Windows ISO's hash is checked again right before it is attached.", ui.ToneMuted),
		hbGrid(h.input(fb, "bmc", "iDRAC or iLO address", hbOpt{max: 260, input: func(string) { h.fbTouch() }}), h.input(form, "bmcUser", "Controller account", hbOpt{max: 128, noTouch: true}), h.input(form, "bmcPassword", "Password (kept in memory only)", hbOpt{password: true, max: 256, noTouch: true})),
		hbGrid(h.input(fb, "windowsMedia", "Windows ISO as the controller reaches it (empty: the share path above)", hbOpt{max: 1024, input: func(string) { h.fbTouch() }}), h.input(fb, "answerMedia", "Answer ISO as the controller reaches it (empty: the share it was written to)", hbOpt{max: 1024, input: func(string) { h.fbTouch() }})),
		hbGrid(h.input(form, "shareUser", "Share account for the controller (optional)", hbOpt{max: 128, noTouch: true}), h.input(form, "sharePassword", "Share password", hbOpt{password: true, max: 256, noTouch: true}),
			h.sel(form, "power", "Then", [][2]string{{"", "Leave the server as it is"}, {"on", "Power it on (only if it is off)"}, {"restart", "Ask it to restart gracefully (only if it is on)"}}, hbOpt{noTouch: true})))
	readBmc := func(thumb string) {
		th := thumb
		if th == "" {
			th = hbStr(form, "bmcThumb")
		}
		body := map[string]any{"node": h.fb.node, "address": strings.TrimSpace(hbStr(fb, "bmc")), "user": strings.TrimSpace(hbStr(form, "bmcUser")), "password": hbStr(form, "bmcPassword"), "thumbprint": th, "power": hbStr(form, "power"), "shareUser": strings.TrimSpace(hbStr(form, "shareUser"))}
		h.saveThen(func() {
			h.fbPost("/api/hvbuild/bmc/read", body, func(err error, data map[string]any) {
				form["bmcPassword"] = ""
				if err != nil {
					h.refreshFold()
					return
				}
				if !hbBool(data, "ok") && data["certificate"] != nil {
					h.fb.cert, h.fb.bmc = hbObjOf(data["certificate"]), nil
					h.refreshFold()
					h.fbSay(hbStr(data, "error"), true)
					return
				}
				h.fb.cert = nil
				if thumb != "" {
					form["bmcThumb"] = thumb
				}
				h.fb.bmc = map[string]any{"view": data["view"], "plan": data["plan"]}
				h.refreshFold()
			})
		})
	}
	rt := "Read the controller"
	if h.fb.bmc != nil {
		rt = "Read it again"
	}
	bmc.Children = append(bmc.Children, ui.HBox(8, ui.SecondaryButton(rt, "", func() { readBmc("") }), ui.SecondaryButton("Forget the controller account", "", func() {
		h.fbPost("/api/hvbuild/bmc/forget", map[string]any{"node": h.fb.node}, func(error, map[string]any) {
			h.fb.bmc, h.fb.cert = nil, nil
			form["bmcThumb"] = ""
			h.refreshFold()
		})
	}), ui.Spacer()))
	if c := h.fb.cert; c != nil {
		th := hbStr(c, "thumbprint")
		if th == "" {
			th = hbStr(c, "sha256")
		}
		mono := ui.Text(th, 12, ui.WeightNormal, ui.ToneText)
		mono.Mono, mono.Wrap = true, true
		bmc.Children = append(bmc.Children, warnAlert("This computer does not trust the controller's certificate. Trust it only if this thumbprint is the one the controller shows:"), mono,
			ui.HBox(0, ui.SecondaryButton("Trust this certificate and read", "", func() { readBmc(th) }), ui.Spacer()))
	}
	if b := h.fb.bmc; b != nil {
		v, bp := hbObjOf(b["view"]), hbObjOf(b["plan"])
		var parts []string
		for _, x := range []string{hbStr(v, "model"), func() string {
			if s := hbStr(v, "serial"); s != "" {
				return "serial " + s
			}
			return ""
		}()} {
			if x != "" {
				parts = append(parts, x)
			}
		}
		pw := hbStr(v, "power")
		if pw == "" {
			pw = "unknown"
		}
		parts = append(parts, "power "+pw, fmt.Sprintf("%d virtual media slots", len(hbArr(v, "slots"))))
		bmc.Children = append(bmc.Children, formHelp(strings.Join(parts, " · ")))
		appendW(bmc, hbFbList("Fix first", hbStrs(bp, "blocks"), ui.ToneBad), hbFbList("Already done", hbStrs(bp, "met"), ui.ToneGood), hbFbList("Approve and attach will", hbStrs(bp, "changes"), ui.ToneText), hbFbList("", hbStrs(bp, "notes"), ui.ToneMuted))
		w := "I understand " + cn + "'s controller attaches the media"
		switch hbStr(form, "power") {
		case "restart":
			w += " and the server restarts, stopping what runs on it"
		case "on":
			w += " and the server powers on"
		}
		w += ", and Windows Setup"
		if hbBool(fb, "eraseDisk") {
			w += " erases disk " + hbStr(fb, "installDisk")
		}
		w += " starts at its next start."
		h.fb.bmcTick = typedAs(ui.NewConfirmTick(w, func(bool) { h.fbLive() }), cn, "Type "+cn+" to confirm")
		h.fb.bmcTick.Hidden = ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"
		h.fb.applyB = ui.PrimaryButton("Approve and attach", func() {
			cfmAsk(h.ctx, "Attach the media to "+cn+"?", hbStrs(bp, "changes"), "Attach", func() {
				body := map[string]any{"node": h.fb.node, "hash": bp["hash"], "confirm": cfmVal(h.fb.bmcTick), "power": hbStr(form, "power"), "shareUser": strings.TrimSpace(hbStr(form, "shareUser")), "sharePassword": hbStr(form, "sharePassword")}
				h.fbPost("/api/hvbuild/bmc/apply", body, func(err error, data map[string]any) {
					form["sharePassword"] = ""
					h.fb.bmcTick.Checked = false
					if err == nil && data != nil && data["ok"] == false {
						h.fbSay(hbStr(data, "error"), true)
					} else if err == nil {
						h.fbSay("Done. The server starts Windows Setup from the attached ISO.", false)
					}
					h.fbLive()
				})
			})
		})
		h.fb.applyWhy = dcWhy()
		bmc.Children = append(bmc.Children, h.fb.bmcTick, ui.HBox(0, h.fb.applyB, ui.Spacer()), h.fb.applyWhy)
	} else {
		h.fb.bmcTick, h.fb.applyB, h.fb.applyWhy = nil, nil, nil
	}
	bmcDone := ui.VBox(3)
	bmc.Children = append(bmc.Children, bmcDone)
	box.Children = append(box.Children, bmc)
	// hbFbLive: the parts that follow the state and the form.
	h.fb.live = func() {
		st := hbObjOf(h.s["firstBoot"])
		key := h.fbKey()
		fbe := fb
		if b := hbStr(hbObjOf(st["built"]), key); b != "" {
			built.Text, built.Hidden = "Written: "+b, false
			openF.Hidden = false
		} else {
			built.Hidden, openF.Hidden = true, true
		}
		hh := hbObjOf(hbObjOf(st["hashes"])[key])
		t, tone := "", ui.ToneMuted
		switch {
		case hh == nil && hbStr(fbe, "windowsSha256") != "":
			t = "Not checked yet."
		case hh == nil:
			t = "Type the SHA-256 from Microsoft's download page to check the file."
		case hbBool(hh, "running"):
			if tot := hbNum(hh, "total"); tot > 0 {
				t = fmt.Sprintf("Reading %s: %d%% of %s.", hbStr(hh, "path"), int(100*hbNum(hh, "done")/tot), BytesShort(tot))
			} else {
				t = "Reading " + hbStr(hh, "path") + ": " + BytesShort(hbNum(hh, "done")) + " read."
			}
		case hbStr(hh, "error") != "":
			t, tone = "Could not read "+hbStr(hh, "path")+": "+hbStr(hh, "error"), ui.ToneBad
		case hbBool(hh, "match"):
			t, tone = "SHA-256 matches ("+hbStr(hh, "actual")+"). The file is the one you expect.", ui.ToneGood
		default:
			t, tone = "SHA-256 is "+hbStr(hh, "actual")+", not "+hbStr(hh, "expected")+". Do not use this file.", ui.ToneBad
		}
		hashL.Text, hashL.Tone = t, tone
		running := hh != nil && hbBool(hh, "running")
		hashStop.Hidden = !running
		iso, media := hbStr(fbe, "windowsIso"), hbStr(fbe, "windowsMedia")
		hashGo.Disabled = running || hbStr(fbe, "windowsSha256") == "" || (iso == "" && !strings.HasPrefix(media, `\\`))
		bmcDone.Children = nil
		if b := hbObjOf(hbObjOf(st["bmc"])[key]); b != nil {
			for _, d := range hbStrs(b, "done") {
				bmcDone.Children = append(bmcDone.Children, hbLine("✓ "+d, ui.ToneGood))
			}
			if e := hbStr(b, "error"); e != "" {
				bmcDone.Children = append(bmcDone.Children, hbLine(e, ui.ToneBad))
			}
		}
		why := h.fbBuildWhy()
		h.fb.buildB.Disabled, h.fb.buildWhy.Text = why != "", why
		if h.fb.applyB != nil {
			aw := h.fbApplyWhy()
			h.fb.applyB.Disabled, h.fb.applyWhy.Text = aw != "", aw
		}
	}
	h.fb.live()
	return hbCard(box)
}

// fbLive redraws the first boot card's live parts.
func (h *HvBuild) fbLive() {
	if h.fb.live != nil {
		h.fb.live()
	}
	h.relayout()
}
