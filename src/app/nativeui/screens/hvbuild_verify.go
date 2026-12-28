package screens

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Build Hyper-V hosts, step 7: Verify (rule 99). Built-in checks only read;
// a Fix opens the step that fixes it. Also the checks tables every step
// shows (hbChecksBox, hbChecksTable, hbCapsTable).

var hbCheckWords = map[string][2]string{"pass": {"Pass", "run-succeeded"}, "warn": {"Review", "run-skipped"}, "fail": {"Fail", "run-failed"}, "skip": {"Not applicable", "run-canceled"}, "expected": {"Expected before join", "run-canceled"}, "waiting": {"Waiting", "run-waiting"}}

// hbWordsFor is hbWordsFor: Microsoft's levels for cluster validation,
// Old for a finding from before a node joined.
func hbWordsFor(r map[string]any) [2]string {
	if hbStr(r, "old") != "" {
		return [2]string{"Old", "run-canceled"}
	}
	if hbStr(r, "id") == "validation" {
		switch hbStr(r, "status") {
		case "warn":
			return [2]string{"Warning", "run-skipped"}
		case "fail":
			return [2]string{"Needs fixing", "run-failed"}
		}
	}
	if w, ok := hbCheckWords[hbStr(r, "status")]; ok {
		return w
	}
	return hbCheckWords["fail"]
}

func (h *HvBuild) checkGated(step string) bool {
	for _, c := range hbMaps(h.s, "checkCatalog") {
		for _, g := range hbMaps(c, "gates") {
			if hbStr(g, "step") == step {
				return true
			}
		}
	}
	return false
}

// checkSummary is hbCheckSummary.
func (h *HvBuild) checkSummary(run map[string]any) string {
	if run == nil {
		return ""
	}
	if e := hbStr(run, "error"); e != "" {
		return "The checks could not run: " + e
	}
	rs := hbMaps(run, "results")
	allVal := len(rs) > 0
	for _, r := range rs {
		if hbStr(r, "id") != "validation" {
			allVal = false
		}
	}
	read := " Read " + h.when(hbStr(run, "at")) + "."
	if allVal {
		if hl := hbValHeadline(run); hl != "" {
			sep := ". "
			if strings.HasSuffix(hl, ".") || strings.HasSuffix(hl, ":") {
				sep = " "
			}
			return hl + sep + strings.TrimPrefix(read, " ")
		}
	}
	n := hbObjOf(run["counts"])
	c := func(k string) int { return int(hbNum(n, k)) }
	parts := []string{fmt.Sprintf("%d passed", c("pass"))}
	if c("expected") > 0 {
		parts = append(parts, fmt.Sprintf("%d expected before join", c("expected")))
	}
	if c("warn") > 0 {
		parts = append(parts, fmt.Sprintf("%d to review", c("warn")))
	}
	if c("fail") > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", c("fail")))
	}
	if c("waiting") > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting for later steps", c("waiting")))
	}
	olds := 0
	for _, r := range rs {
		if hbStr(r, "old") != "" {
			olds++
		}
	}
	if c("skip")-olds > 0 {
		parts = append(parts, fmt.Sprintf("%d not applicable", c("skip")-olds))
	}
	if olds > 0 {
		parts = append(parts, fmt.Sprintf("%d old, from a validation run before a node joined", olds))
	}
	t := strings.Join(parts, ", ") + "."
	if st := hbStr(run, "stepText"); st != "" && (c("waiting") > 0 || hbStr(run, "key") == "all") {
		t += " " + st + "."
	}
	return t + read
}

// checksBox is hbChecksBox: the summary line and the table, in place when
// something failed, otherwise in a right-side drawer.
func (h *HvBuild) checksBox(run map[string]any, key, label string) ui.Widget {
	sum := label + ": " + h.checkSummary(run)
	body := func() *ui.Box {
		b := ui.VBox(4)
		if e := hbStr(run, "error"); e != "" {
			b.Children = append(b.Children, hbWarnLine(e))
		}
		if rs := hbMaps(run, "results"); len(rs) > 0 {
			b.Children = append(b.Children, h.checksTable(rs))
		}
		return b
	}
	if hbStr(run, "worst") == "fail" || hbStr(run, "error") != "" {
		b := body()
		b.Style.Padding.Top = 4
		return over(4.2, ui.VBox(0, bodyText(sum, 12, ui.WeightNormal, "#334156"), b))
	}
	return hbFold(sum, 12, false, "#334156", func() { h.openFold(label, ui.VBox(8, hbLine(sum, ui.ToneMuted), body()), ui.DrawerWide+120) })
}

func hbCell(w ui.Widget, width float64) ui.Widget {
	if width > 0 {
		w.Base().FixedW = width
		return w
	}
	return grow(w)
}

// checksTable is hbChecksTable: each check with its result, computer,
// expected and found values, its evidence and Fix.
func (h *HvBuild) checksTable(results []map[string]any) ui.Widget {
	var rows [][]any
	var olds []ui.Widget
	for _, r := range sortChecks(results) {
		r := r
		w := hbWordsFor(r)
		old := hbStr(r, "old") != ""
		title := hbStr(r, "title")
		if title == "" {
			title = hbStr(r, "id")
		}
		if n := hbNum(r, "number"); n > 0 {
			title = fmt.Sprintf("%d. %s", int(n), title)
		}
		if it := hbStr(r, "item"); it != "" {
			title += ": " + it
		}
		check := ui.VBox(2, vmLine(title))
		if hbStr(r, "test") != "" || hbStr(r, "section") != "" {
			tl := ui.HBox(6)
			if tt := hbStr(r, "test"); tt != "" {
				tl.Children = append(tl.Children, bodyText("Test: "+tt, 12, ui.WeightNormal, "#5b6575"))
			}
			bt := "Open full report"
			if hbStr(r, "section") != "" {
				bt = "Open its section"
			}
			sec, test := hbStr(r, "section"), hbStr(r, "test")
			tl.Children = append(tl.Children, ui.NewLinkButton(bt, func() { h.openValReport(sec, test) }), ui.Spacer())
			tl.Align = ui.AlignCenter
			check.Children = append(check.Children, tl)
		}
		if old {
			check.Children = append(check.Children, bodyText(hbStr(r, "old"), 12, ui.WeightNormal, "#5b6575"))
		}
		var evidence []string
		for _, x := range hbStrs(r, "evidence") {
			if x != "" {
				evidence = append(evidence, x)
			}
		}
		caps := hbMaps(r, "caps")
		var ev ui.Widget
		if len(evidence) > 0 || len(caps) > 0 {
			eb := ui.VBox(4)
			for _, x := range evidence {
				eb.Children = append(eb.Children, vmFinding("note", x, ""))
			}
			if len(caps) > 0 {
				eb.Children = append(eb.Children, capsTable(caps))
			}
			ev = eb
		}
		st := hbStr(r, "status")
		showEv := ev != nil && (st == "fail" || st == "warn") && !old
		fix := ui.HBox(0)
		f := h.fixFor(hbStr(r, "fixId"))
		evTitle := title
		switch {
		case st == "waiting":
			b := ui.SecondaryButton("What to do", "", func() {
				if ev != nil {
					h.openFold(evTitle, ev, ui.DrawerWide)
				}
				h.openOwner(hbStr(r, "owner"))
			})
			b.Tooltip = hbStr(r, "waiting")
			fix.Children = append(fix.Children, b)
		case f != nil && st != "pass" && st != "skip":
			label := "Fix…"
			if hbStr(f, "kind") == "guidance" {
				label = "What to do"
			}
			b := ui.SecondaryButton(label, "", func() {
				if hbStr(f, "kind") == "guidance" && ev != nil && !showEv {
					h.openFold(evTitle, ev, ui.DrawerWide)
					return
				}
				h.doFix(r)
			})
			b.Tooltip = hbStr(f, "title")
			b.Disabled = hbStr(f, "kind") != "guidance" && h.locked()
			fix.Children = append(fix.Children, b)
		case ev != nil && !showEv:
			fix.Children = append(fix.Children, ui.SecondaryButton("Evidence", "", func() { h.openFold(evTitle, ev, ui.DrawerWide) }))
		}
		chip := runChip(w[0], w[1])
		chip.minW = 0 // .hb-check-table
		row := []any{chip, check, hbStr(r, "target"), hbStr(r, "expected"), hbStr(r, "actual"), fix}
		if old { // .hb-old
			olds = append(olds, check.Children[0])
			for i := 2; i < 5; i++ {
				l := vmLine(row[i].(string))
				row[i], olds = l, append(olds, l)
			}
		}
		rows = append(rows, row)
		if showEv {
			rows = append(rows, []any{vmSpan{ev}})
		}
	}
	for _, w := range olds {
		if l, ok := w.(*ui.Label); ok {
			l.ColorFn = hbInk("#76818f")
		}
	}
	t := vmTable([]string{"", "Check", "Computer", "Expected", "Found", ""}, rows)
	t.Cols.Class, t.Fixed, t.Plain = "hb-check-table", []float64{92, 0, 0, 0, 0, 150}, true
	return t
}

// capsTable is hbCapsTable: each processor setting per computer, values
// that differ from the existing nodes marked.
func capsTable(caps []map[string]any) ui.Widget {
	var cols []string
	for _, c := range caps {
		var ks []string
		for k := range hbObj(c, "values") {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			if indexStr(cols, k) < 0 {
				cols = append(cols, k)
			}
		}
	}
	var rows [][]any
	fill := map[ui.Widget]string{}
	for _, c := range caps {
		title := hbStr(c, "title")
		if title == "" {
			title = hbStr(c, "key")
		}
		where := "Windows"
		switch hbStr(c, "where") {
		case "bios":
			where = "BIOS"
		case "info":
			where = "Windows (shown only)"
		}
		row := []any{title, where}
		differs := hbStrs(c, "differs")
		for _, k := range cols {
			l := vmLine(hbStr(hbObj(c, "values"), k))
			if indexStr(differs, k) >= 0 {
				l.Weight, fill[l] = ui.WeightSemibold, "#fff1d6"
				l.Tooltip = "Differs from the existing nodes"
			}
			row = append(row, l)
		}
		rows = append(rows, row)
	}
	t := vmTable(append([]string{"Setting", "Where"}, cols...), rows)
	t.Cols.NoSort, t.Plain, t.CellFill = true, true, fill
	return t
}

func (h *HvBuild) fixFor(id string) map[string]any {
	if id == "" {
		return nil
	}
	return hbObjOf(hbObjOf(h.s["checkFixes"])[id])
}

// doFix is hbDoFix: a guidance fix shows its evidence, an endpoint fix
// previews first, and a step fix previews the step that fixes it.
func (h *HvBuild) doFix(r map[string]any) {
	f := h.fixFor(hbStr(r, "fixId"))
	if f == nil {
		return
	}
	switch hbStr(f, "kind") {
	case "guidance":
		return
	case "endpoint":
		body := map[string]any{"fixId": hbStr(r, "fixId"), "target": hbStr(r, "target"), "node": hbStr(r, "node"), "item": hbStr(r, "item")}
		ep := hbStr(f, "endpoint")
		h.post(ep, body, func(err error, data map[string]any) {
			if err != nil {
				return
			}
			pv := hbObjOf(data["preview"])
			if pv == nil {
				m := hbStr(data, "message")
				if m == "" {
					m = "Opened " + hbStr(f, "title") + "."
				}
				h.say(m, false)
				return
			}
			req := hbObjOf(pv["req"])
			who := hbStr(pv, "expected")
			for _, x := range []string{hbStr(req, "node"), hbStr(r, "node"), hbStr(r, "target")} {
				if who == "" {
					who = x
				}
			}
			send := map[string]any{}
			for k, v := range body {
				send[k] = v
			}
			for _, k := range []string{"key", "planId", "resourceId"} {
				if v, ok := pv[k]; ok {
					send[k] = v
				}
			}
			for k, v := range req {
				send[k] = v
			}
			send["hash"] = pv["hash"]
			var list []string
			for _, x := range hbArr(pv, "steps") {
				switch v := x.(type) {
				case string:
					list = append(list, v)
				case map[string]any:
					t := hbStr(v, "text")
					if t == "" {
						t = hbStr(v, "title")
					}
					list = append(list, t)
				}
			}
			title := hbStr(pv, "title")
			if title == "" {
				title = hbStr(f, "title")
			}
			h.lastTick = openMigrateDialog(h.ctx, h.api, h.onUI, h.relayout, migrateDialog{Title: title, Understand: "I understand these changes are made on " + who + " now", Path: ep, Body: send,
				Expected: who, Label: "Type the name to approve", Button: "Apply", Paras: []string{"These changes are made, in this order, and nothing else."}, List: list,
				Failed: func(e string) { h.say(e, true); h.relayout() }})
		})
		return
	}
	step := strings.Replace(hbStr(f, "step"), "%s", hbStr(r, "node"), 1)
	if step == "" || strings.HasSuffix(step, ":") {
		h.say("This fix needs a node.", true)
		h.relayout()
		return
	}
	if hbStr(r, "fixId") == "updates" && h.plan != nil && hbStr(hbObj(h.plan, "settings"), "updatePackage") == "" {
		h.showPage(4)
		h.say("Choose the update package in Host settings first: Windows Update cannot install from a remote session, so the node installs the file you downloaded.", true)
		h.openFold("Change recommended host settings", h.settingsForm(h.plan), ui.DrawerWide)
		return
	}
	if hbStr(r, "fixId") == "timezone" && h.plan != nil {
		h.setTimeZone(hbStr(r, "expected"))
	}
	inList := false
	for _, x := range hbSteps(h.s) {
		if hbStr(x, "id") == step {
			inList = true
		}
	}
	if !inList {
		title := hbStr(f, "title")
		if n := hbStr(r, "node"); n != "" {
			title += " on " + n
		}
		h.nodeFix = &hbFixPend{owner: step, title: title, recheck: hbStr(hbResult(h.s, step), "at")}
		h.preview(step)
		return
	}
	h.showPage(5)
	h.openSteps[step] = true
	h.preview(step)
}

// openOwner is hbOpenOwner: shows the step that owns a waiting check.
func (h *HvBuild) openOwner(step string) {
	if step == "" {
		return
	}
	h.showPage(5)
	h.openSteps[step] = true
	h.renderSteps()
	h.relayout()
}

// verify is hbVerify.
func (h *HvBuild) verify(step string) {
	if step == "" {
		step = "all"
	}
	h.saveThen(func() {
		h.post("/api/hvbuild/verify", map[string]any{"step": step}, func(err error, _ map[string]any) {
			if err == nil {
				h.verifyMsg = "Verifying. Nothing is changed."
				h.renderVerifyBody()
				h.relayout()
			}
		})
	})
}

// renderVerify is the Verify section; its body is drawn again on every
// state change (renderVerifyBody).
func (h *HvBuild) renderVerify() *ui.Box {
	box := hbSectionBox("7. Verify", "Read only", "Built-in checks read each node, the existing nodes and the cluster, and say Pass, Review or Fail with the value expected, the value found and the evidence. They never change anything. A check that fails before a step stops it from being applied; one that fails after a step keeps it from Done. A Fix opens the step that fixes it, to preview and approve as usual.")
	h.verifyBox = hbStack()
	h.renderVerifyBody()
	box.Children = append(box.Children, h.verifyBox)
	return box
}

func (h *HvBuild) renderVerifyBody() {
	if h.verifyBox == nil {
		return
	}
	s := h.s
	b := h.verifyBox
	b.Children = nil
	verifying := hbBool(s, "verifying")
	vt := "Verify everything"
	if verifying && (hbStr(s, "verifyStep") == "" || hbStr(s, "verifyStep") == "all") {
		vt = "Verifying…"
	}
	all := ui.SecondaryButton(vt, "", func() { h.verify("all") })
	all.Disabled = s["plan"] == nil || verifying || s["live"] != nil
	stop := ui.SecondaryButton("Stop verifying", "", func() { h.post("/api/hvbuild/verifystop", map[string]any{}, nil) })
	stop.Kind = ui.BtnDanger
	stop.Disabled = !verifying
	if !verifying && strings.HasPrefix(h.verifyMsg, "Verifying") {
		h.verifyMsg = ""
	}
	b.Children = append(b.Children, over(8, ui.HBox(8, all, stop, ui.Spacer())))
	if h.verifyMsg != "" {
		b.Children = append(b.Children, hbLine(h.verifyMsg, ui.ToneMuted))
	}
	if run := hbCheckRun(s, "all"); run != nil {
		b.Children = append(b.Children, h.checksBox(run, "all", "Verify everything"))
	} else {
		b.Children = append(b.Children, hbLine("Not verified yet. Verify everything reads every node and existing node, and the cluster when there is one.", ui.ToneMuted))
	}
	cmp := ui.NewLinkButton("Compare the nodes side by side", func() {
		h.openFold("Compare the nodes side by side", h.compareView(), ui.DrawerWide+200)
	})
	cmp.Fold, cmp.Strong, cmp.Quiet = true, true, func(x *ui.Ctx) ui.Color { return x.Theme.Text }
	b.Children = append(b.Children, over(5.6, ui.HBox(0, cmp, ui.Spacer())))
	if h.plan != nil && hbClusterPlan(h.plan) {
		b.Children = append(b.Children, hbCard(hbHead("Make a VM highly available"), formHelpWrap("Keep the VM configuration and virtual disks on storage accessible to every node. In Failover Cluster Manager, open Roles, select Configure Role, then Virtual Machine and choose the VM. Confirm its role is Running and check the Owner Node. For a planned move, use a test VM in the live migration test below.")))
	}
	if h.showAll || h.plan != nil && hbClusterPlan(h.plan) {
		b.Children = append(b.Children, h.lmTestCard())
	}
	b.Children = append(b.Children, h.watchCard(), h.reportCard())
}

var hbCompareIDs = []string{"identity", "updates", "adapters", "mpio", "host-settings", "svm-certs"}

// compareView is hbRenderCompare: every computer's facts side by side.
func (h *HvBuild) compareView() ui.Widget {
	s := h.s
	if cmp := hbObjOf(hbObjOf(s["checks"])["compare"]); cmp != nil && len(hbArr(cmp, "computers")) > 0 {
		comps := hbMaps(cmp, "computers")
		heads := []string{"Setting"}
		for _, c := range comps {
			l := hbStr(c, "label")
			if l == "" {
				l = hbStr(c, "name")
			}
			kind := " new"
			if hbBool(c, "existing") {
				kind = " existing"
			}
			heads = append(heads, h.labelFor(l)+kind)
		}
		var rows [][]any
		fill := map[ui.Widget]string{}
		for _, g := range hbMaps(cmp, "groups") {
			rows = append(rows, hbGroupRow(hbStr(g, "title"), fill))
			for _, row := range hbMaps(g, "rows") {
				r := []any{hbStr(row, "label")}
				for _, c := range hbMaps(row, "cells") {
					c := c
					v := hbStr(c, "value")
					if v == "" {
						v = hbStr(c, "missing")
					}
					l := vmLine(v)
					if hbBool(c, "differs") {
						l.Tooltip = "Unlike most of the computers"
						if e := hbStr(c, "expected"); e != "" {
							l.Tooltip += ": they have " + e
						}
					}
					if hbStr(c, "missing") != "" {
						l.ColorFn = hbInk("#6b7280")
					}
					cell := ui.HBox(4, l)
					cell.Wrap, cell.Align = true, ui.AlignCenter
					if hbBool(c, "differs") {
						fill[cell] = "#fff4d6"
					}
					if fid := hbStr(c, "fixId"); fid != "" && h.fixFor(fid) != nil {
						fb := ui.SecondaryButton("Fix…", "", func() {
							h.doFix(map[string]any{"fixId": fid, "node": hbStr(c, "node"), "target": hbStr(c, "node"), "expected": hbStr(c, "expected"), "status": "warn"})
						})
						fb.Tooltip = hbStr(h.fixFor(fid), "title")
						fb.Disabled = h.locked()
						cell.Children = append(cell.Children, fb)
					}
					r = append(r, cell)
				}
				rows = append(rows, r)
			}
		}
		t := ui.VBox(4, hbCompareTable(heads, rows, fill, true))
		when := ""
		if at := hbStr(cmp, "at"); at != "" {
			when = "Read " + h.when(at) + "."
		}
		for _, x := range hbStrs(cmp, "notes") {
			when += " " + x
		}
		if w := strings.TrimSpace(when); w != "" {
			t.Children = append(t.Children, hbLine(w, ui.ToneMuted))
		}
		return t
	}
	// The newest result of every compared check, by computer.
	type crow struct {
		title, item string
		number      float64
		cells       map[string]map[string]any
	}
	latest := map[string]map[string]any{}
	for _, run := range hbObjOf(hbObjOf(s["checks"])["runs"]) {
		for _, r := range hbMaps(hbObjOf(run), "results") {
			k := hbStr(r, "id") + "\x00" + hbStr(r, "target") + "\x00" + hbStr(r, "item")
			if o := latest[k]; o == nil || hbT(hbStr(r, "at")).After(hbT(hbStr(o, "at"))) {
				latest[k] = r
			}
		}
	}
	rows := map[string]*crow{}
	var order, cols []string
	for _, r := range latest {
		if indexStr(hbCompareIDs, hbStr(r, "id")) < 0 || hbStr(r, "target") == "" {
			continue
		}
		if indexStr(cols, hbStr(r, "target")) < 0 {
			cols = append(cols, hbStr(r, "target"))
		}
		title := hbStr(r, "title")
		if title == "" {
			title = hbStr(r, "id")
		}
		key := fmt.Sprint(hbNum(r, "number")) + "\x00" + title + "\x00" + hbStr(r, "item")
		if rows[key] == nil {
			rows[key] = &crow{title: title, item: hbStr(r, "item"), number: hbNum(r, "number"), cells: map[string]map[string]any{}}
			order = append(order, key)
		}
		rows[key].cells[hbStr(r, "target")] = r
	}
	if len(order) == 0 {
		return hbLine("Verify to compare the nodes: Windows build and updates, firmware, processors, time zone, adapters, Multipath I/O, Hyper-V settings and Shielded VM certificates, side by side.", ui.ToneMuted)
	}
	sort.Strings(cols)
	sort.Slice(order, func(i, j int) bool {
		a, b := rows[order[i]], rows[order[j]]
		if a.number != b.number {
			return a.number < b.number
		}
		return a.item < b.item
	})
	var out [][]any
	fill := map[ui.Widget]string{}
	last := ""
	for _, k := range order {
		row := rows[k]
		if row.title != last {
			last = row.title
			out = append(out, hbGroupRow(row.title, fill))
		}
		lab := row.item
		if lab == "" {
			lab = row.title
		}
		r := []any{lab}
		for _, c := range cols {
			x := row.cells[c]
			l := vmLine(hbStr(x, "actual"))
			switch hbStr(x, "status") {
			case "pass":
				fill[l] = "#f1faf4"
			case "warn":
				fill[l] = "#fff7e6"
			case "fail":
				fill[l] = "#fdf0ef"
			}
			r = append(r, l)
		}
		out = append(out, r)
	}
	return hbCompareTable(append([]string{"Setting"}, cols...), out, fill, false)
}

// hbGroupRow is .hb-check-group: a group's title across the table.
func hbGroupRow(title string, fill map[ui.Widget]string) []any {
	l := vmLine(title)
	l.Weight, fill[l] = ui.WeightBold, "#f5f7fb"
	return []any{vmSpan{l}}
}

// hbCompareTable is .hb-cmp-table.
func hbCompareTable(heads []string, rows [][]any, fill map[ui.Widget]string, noSort bool) *vmTableW {
	t := vmTable(heads, rows)
	t.Cols.Class, t.Cols.NoSort = "hb-cmp-table", noSort
	t.Plain, t.CellFill, t.MinCol = true, fill, 120
	return t
}

// The live migration test (check 16).
var (
	hbDcName = regexp.MustCompile(`(?i)(^|[-_.])(dc|ad|pdc|adc)\d*([-_.]|$)`)
	hbDbName = regexp.MustCompile(`(?i)sql|db\d*([-_.]|$)`)
)

func hbLmCritical(name string) bool { return hbDcName.MatchString(name) || hbDbName.MatchString(name) }
func hbLmSame(a, b string) bool     { return strings.EqualFold(hbShortName(a), hbShortName(b)) }
func hbLmMB(mb float64) string {
	switch {
	case mb >= 1024:
		return fmt.Sprintf("%g GB", float64(int(mb/102.4+0.5))/10)
	case mb > 0:
		return fmt.Sprintf("%d MB", int(mb))
	}
	return ""
}

func (h *HvBuild) planNodeNames() []string {
	var out []string
	for _, n := range hbMaps(hbObjOf(h.s["plan"]), "nodes") {
		if hbStr(n, "name") != "" && !hbBool(n, "later") {
			out = append(out, hbStr(n, "name"))
		}
	}
	return out
}

func (h *HvBuild) lmTargets(owner string) [][2]string {
	s := h.s
	plan := h.planNodeNames()
	inPlan := func(x string) bool {
		for _, p := range plan {
			if hbLmSame(p, x) {
				return true
			}
		}
		return false
	}
	var members []string
	addM := func(m string) {
		if m == "" || inPlan(m) {
			return
		}
		for _, x := range members {
			if hbLmSame(x, m) {
				return
			}
		}
		members = append(members, m)
	}
	for _, g := range hbMaps(hbObjOf(s["checks"]), "clusterVMs") {
		addM(hbStr(g, "owner"))
	}
	for _, m := range hbArr(hbObjOf(hbObjOf(s["plan"])["existing"]), "nodes") {
		switch v := m.(type) {
		case string:
			addM(v)
		case map[string]any:
			addM(hbStr(v, "name"))
		}
	}
	var out [][2]string
	for _, n := range plan {
		if !hbLmSame(n, owner) {
			out = append(out, [2]string{n, h.labelFor(n)})
		}
	}
	sort.Strings(members)
	for _, m := range members {
		if !hbLmSame(m, owner) {
			out = append(out, [2]string{m, m + " (existing node)"})
		}
	}
	return out
}

func (h *HvBuild) lmDefault(vms []map[string]any) string {
	plan := h.planNodeNames()
	onNew := func(o string) int {
		for _, p := range plan {
			if hbLmSame(p, o) {
				return 1
			}
		}
		return 0
	}
	l := append([]map[string]any(nil), vms...)
	key := func(g map[string]any) (int, int, float64, string) {
		c := 0
		if hbLmCritical(hbStr(g, "name")) {
			c = 1
		}
		mem := hbNum(g, "memoryMB")
		if mem <= 0 {
			mem = 1e9
		}
		return c, onNew(hbStr(g, "owner")), mem, strings.ToLower(hbStr(g, "name"))
	}
	sort.SliceStable(l, func(i, j int) bool {
		a1, a2, a3, a4 := key(l[i])
		b1, b2, b3, b4 := key(l[j])
		if a1 != b1 {
			return a1 < b1
		}
		if a2 != b2 {
			return a2 < b2
		}
		if a3 != b3 {
			return a3 < b3
		}
		return a4 < b4
	})
	if len(l) == 0 {
		return ""
	}
	return hbStr(l[0], "name")
}

func pickIn(vals [][2]string, want string, touched bool, pick string) string {
	has := func(v string) bool {
		for _, x := range vals {
			if x[0] == v {
				return true
			}
		}
		return false
	}
	if !touched && pick != "" {
		want = pick
	}
	if has(want) {
		return want
	}
	if has(pick) {
		return pick
	}
	if len(vals) > 0 {
		return vals[0][0]
	}
	return ""
}

func (h *HvBuild) lmID() string {
	if h.lmVM == "" || h.lmNode == "" {
		return ""
	}
	stay := ""
	if h.lmStay {
		stay = "!"
	}
	return "lmtest:" + h.lmNode + stay + "|" + h.lmVM
}

func hbLmReport(res map[string]any) []string {
	var lines []string
	for _, r := range hbMaps(res, "runs") {
		lm := hbObjOf(hbObjOf(r["output"])["liveMigration"])
		if lm == nil {
			continue
		}
		for _, l := range hbMaps(lm, "legs") {
			t := hbStr(l, "from") + " → " + hbStr(l, "to") + ": "
			if hbBool(l, "ok") {
				t += fmt.Sprintf("moved in %g s", hbNum(l, "seconds"))
			} else {
				t += fmt.Sprintf("did not move after %g s", hbNum(l, "seconds"))
			}
			if hbStr(lm, "address") != "" {
				t += fmt.Sprintf(", %d of %d pings lost (longest gap %g s)", int(hbNum(l, "lost")), int(hbNum(l, "sent")), float64(int(hbNum(l, "longestGapMs")/100+0.5))/10)
			}
			if o := hbStr(l, "owner"); o != "" {
				t += ", on " + o + " after the move"
			}
			if !hbBool(l, "ok") && hbStr(l, "error") != "" {
				t += ". " + hbStr(l, "error")
			}
			lines = append(lines, t+".")
		}
		if fo := hbStr(lm, "finalOwner"); fo != "" {
			lines = append(lines, hbStr(lm, "vm")+" is on "+fo+" now.")
		}
	}
	return lines
}

// hbPart is .hb-lmtest and .hb-watch: a bold line and what belongs to it.
func hbPart(title string, kids ...ui.Widget) *ui.Box {
	return ui.VBox(5, append([]ui.Widget{ui.Text(title, 12.5, ui.WeightBold, ui.ToneText)}, kids...)...)
}

// hbActions is .hb-actions: buttons and lists in a row that wraps.
func hbActions(kids ...ui.Widget) *ui.Box {
	row := ui.HBox(8, kids...)
	row.Align, row.Wrap, row.RowGap = ui.AlignCenter, true, 6
	return row
}

// upTo280 is a list of the Verify step (max-width:280px).
func upTo280(s *ui.Select) ui.Widget {
	s.FixedW = 280
	return s
}

// lmTestCard is hbRenderLmTest.
func (h *HvBuild) lmTestCard() ui.Widget {
	s := h.s
	var groups []map[string]any
	for _, g := range hbMaps(hbObjOf(s["checks"]), "clusterVMs") {
		if hbStr(g, "state") == "Online" {
			groups = append(groups, g)
		}
	}
	var vms [][2]string
	for _, g := range groups {
		var tags []string
		if o := hbStr(g, "owner"); o != "" {
			tags = append(tags, "on "+o)
		}
		if m := hbLmMB(hbNum(g, "memoryMB")); m != "" {
			tags = append(tags, m)
		}
		if hbLmCritical(hbStr(g, "name")) {
			tags = append(tags, "domain controller or SQL Server, not suggested")
		}
		t := hbStr(g, "name")
		if len(tags) > 0 {
			t += " (" + strings.Join(tags, ", ") + ")"
		}
		vms = append(vms, [2]string{hbStr(g, "name"), t})
	}
	h.lmVM = pickIn(vms, h.lmVM, h.lmVMTouched, h.lmDefault(groups))
	owner := ""
	for _, g := range groups {
		if hbStr(g, "name") == h.lmVM {
			owner = hbStr(g, "owner")
		}
	}
	targets := h.lmTargets(owner)
	plan := h.planNodeNames()
	firstNew := ""
	for _, t := range targets {
		for _, p := range plan {
			if firstNew == "" && hbLmSame(p, t[0]) {
				firstNew = t[0]
			}
		}
	}
	h.lmNode = pickIn(targets, h.lmNode, h.lmNodeTouched, firstNew)
	toMember := h.lmNode != ""
	for _, p := range plan {
		if hbLmSame(p, h.lmNode) {
			toMember = false
		}
	}
	mkSel := func(vals [][2]string, empty, cur string, fn func(string)) *ui.Select {
		var opts []ui.Option
		if len(vals) == 0 {
			opts = append(opts, ui.Option{Value: "", Text: empty})
		}
		for _, v := range vals {
			opts = append(opts, ui.Option{Value: v[0], Text: v[1]})
		}
		sel := ui.NewSelect(opts, cur, func(v string) { fn(v); h.renderVerifyBody(); h.relayout() })
		sel.PageLook = true
		return sel
	}
	vmSel := mkSel(vms, "Verify everything to list the cluster’s running VMs", h.lmVM, func(v string) { h.lmVM, h.lmVMTouched, h.lmNodeTouched = v, true, false })
	emptyN := "No node in this plan"
	if owner != "" {
		emptyN = "No other node to move it to"
	}
	nodeSel := mkSel(targets, emptyN, h.lmNode, func(v string) { h.lmNode, h.lmNodeTouched = v, true })
	on := h.lmNode
	if on == "" {
		on = "that node"
	}
	stay := hbTick("Leave it on "+on, h.lmStay, func(v bool) { h.lmStay = v; h.renderVerifyBody(); h.relayout() })
	stay.Disabled = h.lmNode == ""
	id := h.lmID()
	res := hbResult(s, id)
	if id == "" {
		res = nil
	}
	ok := res != nil && hbStr(res, "mode") == "preview" && hbBool(res, "approvable") && hbStr(res, "revision") == hbStr(s, "revision") && !h.dirty
	locked := h.locked()
	clustered := hbBool(hbObjOf(hbObjOf(s["plan"])["cluster"]), "enabled")
	pv := ui.SecondaryButton("Preview the test", "", func() {
		if id := h.lmID(); id != "" {
			h.preview(id)
		}
	})
	pv.Disabled = id == "" || locked || !clustered
	vmName, node := h.lmVM, h.lmNode
	ap := ui.PrimaryButton("Approve and run…", func() {
		h.apply(id, "Live migration test: "+vmName+" to "+node+" and back", res, nil)
	})
	ap.Disabled = !ok || locked
	var line string
	switch {
	case !clustered:
		line = "The plan has no cluster."
	case len(vms) == 0:
		line = "No running VM role is known yet. Verify everything reads the cluster’s roles."
	case h.lmNode == "":
		line = vmName + " runs on the only node there is to test. Pick a VM that runs on another node."
	default:
		line = "Preview first: it reads where " + vmName + " runs, the memory " + node + " can give, processor compatibility, a virtual TPM and the live migration networks, and lists the one change."
		if toMember {
			line += " " + vmName + " already runs on a node of this plan, so the test moves it to " + node + " and back."
		}
	}
	warn := false
	if res != nil {
		changes, blocks, notes, errs, _ := hbStepTexts(res)
		warn = len(errs) > 0 || len(blocks) > 0
		switch {
		case warn:
			line = strings.Join(append(errs, blocks...), "\n")
			if len(notes) > 0 {
				line += "\n" + strings.Join(notes, "\n")
			}
			if len(errs) > 0 {
				line += "\nPress Preview the test again to re-run it, or open Messages for the whole output."
			}
		case hbStr(res, "mode") == "preview":
			if len(changes) > 0 {
				line = "Preview: " + strings.Join(changes, " · ") + "."
			} else {
				line = "Nothing to do."
			}
			if len(notes) > 0 {
				line += "\n" + strings.Join(notes, "\n")
			}
		default:
			rep := hbLmReport(res)
			if len(rep) > 0 {
				line = strings.Join(rep, "\n")
			} else {
				line = "Ran the test."
			}
			line += "\nThe checks below have the result."
		}
	}
	st := dcWhy()
	st.Text = line
	if warn {
		st.Tone = ui.ToneWarn
	}
	why := dcWhy()
	why.Text = "Moves one running clustered VM to a node of this plan and back while pinging it, then reports each move. Nothing else changes."
	card := hbPart("Live migration test", why, hbActions(upTo280(vmSel), upTo280(nodeSel), stay, pv, ap), st)
	if lm := hbCheckRun(s, id); id != "" && lm != nil {
		card.Children = append(card.Children, h.checksBox(lm, id, "Live migration test"))
	}
	return card
}

// watchCard is hbRenderWatch: the checks gated at "watch" again on a
// schedule while the plan is open.
func (h *HvBuild) watchCard() ui.Widget {
	s := h.s
	w := hbObjOf(hbObjOf(s["checks"])["watch"])
	live := w != nil && hbT(hbStr(w, "until")).After(h.Now())
	if !h.watchTouched {
		d := "0"
		if live {
			d = fmt.Sprint(int(hbT(hbStr(w, "until")).Sub(hbT(hbStr(w, "started"))).Hours()/24 + 0.5))
			if indexStr([]string{"1", "3", "7", "14", "30"}, d) < 0 {
				d = "7"
			}
			h.watchMins = fmt.Sprint(int(hbNum(w, "minutes")))
		}
		h.watchDays = d
	}
	if h.watchMins == "" || h.watchMins == "0" {
		h.watchMins = "15"
	}
	days := ui.NewSelect([]ui.Option{{Value: "0", Text: "Off"}, {Value: "1", Text: "For 1 day"}, {Value: "3", Text: "For 3 days"}, {Value: "7", Text: "For 7 days"}, {Value: "14", Text: "For 14 days"}, {Value: "30", Text: "For 30 days"}}, h.watchDays, func(v string) {
		h.watchDays, h.watchTouched = v, true
		h.renderVerifyBody()
		h.relayout()
	})
	days.PageLook = true
	mins := ui.NewSelect([]ui.Option{{Value: "15", Text: "Every 15 minutes"}, {Value: "30", Text: "Every 30 minutes"}, {Value: "60", Text: "Every hour"}, {Value: "240", Text: "Every 4 hours"}, {Value: "1440", Text: "Every day"}}, h.watchMins, func(v string) {
		h.watchMins, h.watchTouched = v, true
		h.renderVerifyBody()
		h.relayout()
	})
	mins.PageLook = true
	mins.Disabled = h.watchDays == "0"
	label := "Start watching"
	switch {
	case h.watchDays == "0" && live:
		label = "Stop watching"
	case live:
		label = "Change the watch"
	}
	save := ui.SecondaryButton(label, "", func() {
		var d, m int
		fmt.Sscan(h.watchDays, &d)
		fmt.Sscan(h.watchMins, &m)
		h.post("/api/hvbuild/watch", map[string]any{"days": d, "minutes": m}, func(err error, _ map[string]any) {
			if err == nil {
				h.watchTouched = false
			}
		})
	})
	save.Disabled = s["plan"] == nil || (h.watchDays == "0" && !live)
	text := hbStr(s, "watchText")
	if text == "" {
		text = "Off. Network, iSCSI paths, SAN disks, multipath, Shielded VM certificates, cluster health and backups run again on a schedule, and anything newly failing is listed here and in the messages."
	}
	st := dcWhy()
	st.Text = text
	if w != nil && len(hbArr(w, "new")) > 0 {
		st.Tone = ui.ToneWarn
	}
	card := hbPart("Keep checking after the build", hbActions(upTo280(days), upTo280(mins), save), st)
	if run := hbCheckRun(s, "watch"); run != nil {
		card.Children = append(card.Children, h.checksBox(run, "watch", "Last watch run"))
	}
	return card
}

// reportCard is the verification report: write it for the whole plan or
// one computer, open it in the app's formats, and copy a ticket note.
func (h *HvBuild) reportCard() ui.Widget {
	s := h.s
	opts := []ui.Option{{Value: "", Text: "Whole plan and cluster"}}
	scopes := hbStrs(s, "reportScopes")
	if indexStr(scopes, h.reportScope) < 0 {
		h.reportScope = ""
	}
	for _, n := range scopes {
		opts = append(opts, ui.Option{Value: n, Text: h.labelFor(n)})
	}
	scope := ui.NewSelect(opts, h.reportScope, func(v string) { h.reportScope = v })
	scope.PageLook = true
	has := len(hbObjOf(hbObjOf(s["checks"])["runs"])) > 0
	write := func(done func()) {
		h.post("/api/hvbuild/verifyreport", map[string]any{"scope": h.reportScope}, func(err error, data map[string]any) {
			if err != nil {
				return
			}
			h.lastNote = hbStr(data, "note")
			h.reportMsg = "Report written: " + hbStr(data, "path") + "."
			if done != nil {
				done()
			}
			h.renderVerifyBody()
			h.relayout()
		})
	}
	wb := ui.SecondaryButton("Write report", "", func() { write(nil) })
	nb := ui.SecondaryButton("Copy ticket note", "", func() {
		write(func() {
			if h.ctx != nil && h.ctx.Host != nil && h.ctx.Host.SetClipboardText(h.lastNote) {
				h.reportMsg = "Ticket note copied."
			}
		})
	})
	wb.Disabled, nb.Disabled = s["plan"] == nil || !has, s["plan"] == nil || !has
	vr := hbStr(s, "verifyReport") == ""
	ob := ui.SecondaryButton("Open report", "", func() { h.open("hvcheckreport") })
	wd := ui.SecondaryButton("Open in Word", "", func() { h.open("hvcheckreportdocx") })
	pd := ui.SecondaryButton("Open PDF", "", func() { h.open("hvcheckreportpdf") })
	ob.Disabled, wd.Disabled, pd.Disabled = vr, vr, vr
	card := ui.VBox(5, hbActions(upTo280(scope), wb, ob, wd, pd, nb))
	if h.reportMsg != "" {
		card.Children = append(card.Children, hbLine(h.reportMsg, ui.ToneMuted))
	}
	if h.lastNote != "" {
		l := hbLine(h.lastNote, ui.ToneText)
		l.Mono = true
		card.Children = append(card.Children, noteIn(l, "#f8fafc", "#dbe3ee"))
	}
	return card
}

var _ = time.Second
