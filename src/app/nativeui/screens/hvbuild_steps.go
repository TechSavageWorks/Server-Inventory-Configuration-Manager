package screens

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Build Hyper-V hosts, step 6: Review and build. The plan's summary, Save
// plan, Check every step and Stop, and the step list with each step's
// status, reason, preview, approval and live progress (hbRenderSteps).

var hbWhereText = map[string]string{"each": "On each node", "first": "On the first node", "here": "On this computer", "restart": "On each node"}

// runChip is the page's .run-chip in its class's colors.
func runChip(text, cls string) *vmPillW {
	fill, ink := "#edf1f7", "#52647c"
	switch cls {
	case "run-succeeded", "run-ready":
		fill, ink = "#e8f7ef", "#1d6b43"
	case "run-failed":
		fill, ink = "#fceceb", "#a33b3b"
	case "run-canceled", "run-attention", "run-skipped":
		fill, ink = "#fff1d8", "#8a5612"
	case "run-waiting":
		fill, ink = "#eef1f5", "#4b5563"
	case "run-restoring", "run-verifying":
		fill, ink = "#e8f0fe", "#245eae"
	}
	return &vmPillW{text: text, bg: ui.Hex(fill), fg: ui.Hex(ink), weight: ui.WeightBold, minW: 96}
}

// hbStepDone is hbStepDone.
func hbStepDone(result, s map[string]any) bool {
	if result == nil || hbStr(result, "revision") != hbStr(s, "revision") || hbBool(result, "failed") {
		return false
	}
	if hbStr(result, "mode") == "apply" {
		return hbBool(result, "done")
	}
	if hbNum(result, "changes") != 0 {
		return false
	}
	for _, r := range hbMaps(result, "runs") {
		if len(hbArr(hbObjOf(r["output"]), "blocks")) > 0 {
			return false
		}
	}
	return true
}

// hbFirstBlock is hbFirstBlock.
func hbFirstBlock(result map[string]any) string {
	for _, r := range hbMaps(result, "runs") {
		if e := hbStr(r, "error"); e != "" {
			return e
		}
		if o := hbObjOf(r["output"]); o != nil {
			if b := hbStrs(o, "blocks"); len(b) > 0 {
				return b[0]
			}
			if e := hbStr(o, "error"); e != "" {
				return e
			}
			if e := hbStr(o, "refused"); e != "" {
				return e
			}
		}
	}
	return ""
}

func hbResult(s map[string]any, id string) map[string]any {
	return hbObjOf(hbObjOf(s["results"])[id])
}

func hbSteps(s map[string]any) []map[string]any { return hbMaps(s, "steps") }

// hbFail is hbFirstFailure's answer.
type hbFail struct {
	text, err, raw, code, where string
	done, skipped               int
}

// hbFirstFailure is the change that failed in a step's apply (or the apply
// its automatic preview followed).
func hbFirstFailure(result map[string]any) *hbFail {
	r := result
	if hbStr(result, "mode") != "apply" {
		r = hbObjOf(result["lastApply"])
	}
	if r == nil || !hbBool(r, "failed") {
		return nil
	}
	var f *hbFail
	done, skipped := 0, 0
	for _, run := range hbMaps(hbObjOf(r["live"]), "runs") {
		for _, it := range hbMaps(run, "items") {
			switch hbStr(it, "state") {
			case "done":
				done++
			case "skipped":
				skipped++
			case "failed":
				if f == nil {
					raw := hbStr(it, "raw")
					if raw == hbStr(it, "error") {
						raw = ""
					}
					where := hbStr(run, "label")
					if where == "" {
						where = hbStr(run, "computer")
					}
					f = &hbFail{text: hbStr(it, "text"), err: hbStr(it, "error"), raw: raw, code: hbStr(it, "code"), where: where}
				}
			}
		}
	}
	if f == nil {
		for _, run := range hbMaps(r, "runs") {
			if f != nil {
				break
			}
			o := hbObjOf(run["output"])
			if e := hbStr(o, "error"); e != "" {
				text, rest := e, ""
				if i := strings.Index(e, ": "); i > 0 {
					text, rest = e[:i], e[i+2:]
				}
				f = &hbFail{text: text, err: rest, raw: hbStr(o, "errorDetail"), code: hbStr(o, "errorCode"), where: hbStr(run, "computer")}
				done += len(hbArr(o, "applied"))
				skipped += len(hbArr(o, "skipped"))
			} else if e := hbStr(run, "error"); e != "" {
				f = &hbFail{err: e, where: hbStr(run, "computer")}
			}
		}
	}
	if f != nil {
		f.done, f.skipped = done, skipped
	}
	return f
}

// hbVal is hbValState: the latest validation run's counts.
type hbVal struct {
	run                       map[string]any
	headline, key             string
	fail, warn, expected, old int
	reviewed                  bool
}

func hbCheckRun(s map[string]any, key string) map[string]any {
	return hbObjOf(hbObjOf(hbObjOf(s["checks"])["runs"])[key])
}

func hbValHeadline(run map[string]any) string {
	for _, r := range hbMaps(run, "results") {
		if h := hbStr(r, "headline"); h != "" {
			return h
		}
	}
	return ""
}

func (h *HvBuild) valState(s map[string]any) *hbVal {
	run := hbCheckRun(s, "validate")
	if run == nil || hbStr(run, "error") != "" || s["plan"] == nil {
		return nil
	}
	var res, cur []map[string]any
	for _, r := range hbMaps(run, "results") {
		if hbStr(r, "id") == "validation" && (hbStr(r, "status") != "skip" || hbStr(r, "old") != "") {
			res = append(res, r)
			if hbStr(r, "old") == "" {
				cur = append(cur, r)
			}
		}
	}
	if len(res) == 0 {
		return nil
	}
	v := &hbVal{run: run, headline: hbValHeadline(run), old: len(res) - len(cur)}
	at := ""
	for _, r := range cur {
		switch hbStr(r, "status") {
		case "fail":
			v.fail++
		case "warn":
			v.warn++
		case "expected":
			v.expected++
		}
		if a := hbStr(r, "at"); a > at {
			at = a
		}
	}
	if at == "" {
		at = hbStr(run, "at")
	}
	v.key = "hbval:" + hbStr(hbObjOf(s["plan"]), "name") + "|" + at
	v.reviewed = v.warn == 0 || h.infoSet(v.key)
	return v
}

// infoSet is place.info[key]: a remembered tick (the validation review).
func (h *HvBuild) infoSet(key string) bool {
	if h.Places == nil {
		return h.info[key]
	}
	var m map[string]any
	_ = json.Unmarshal(h.Places.Raw("info"), &m)
	return m[key] != nil
}

func (h *HvBuild) setInfo(key string, on bool) {
	if h.info == nil {
		h.info = map[string]bool{}
	}
	h.info[key] = on
	if h.Places == nil {
		return
	}
	var m map[string]any
	_ = json.Unmarshal(h.Places.Raw("info"), &m)
	if m == nil {
		m = map[string]any{}
	}
	if on {
		m[key] = 1
	} else {
		delete(m, key)
	}
	raw, _ := json.Marshal(m)
	h.Places.SetRaw("info", raw)
}

func (h *HvBuild) valDone(s map[string]any) bool {
	v := h.valState(s)
	return v != nil && hbStr(v.run, "revision") == hbStr(s, "revision") && v.fail == 0 && v.reviewed
}

func hbValUnfinished(s map[string]any) map[string]any {
	run := hbCheckRun(s, "validate")
	if run != nil && hbStr(run, "error") != "" && hbStr(run, "revision") == hbStr(s, "revision") {
		return run
	}
	return nil
}

func (h *HvBuild) valReason(s, result map[string]any) string {
	if u := hbValUnfinished(s); u != nil {
		return hbStr(u, "error")
	}
	v := h.valState(s)
	if v != nil && hbStr(v.run, "revision") == hbStr(s, "revision") {
		if v.fail > 0 {
			return "ran " + h.when(hbStr(v.run, "at")) + ": " + v.headline
		}
		if !v.reviewed {
			return plural(v.warn, "warning") + " not reviewed yet"
		}
		return ""
	}
	if (result != nil && hbStr(result, "revision") != hbStr(s, "revision")) || v != nil {
		return "not run since the plan changed"
	}
	return "not run yet"
}

func hbBlocked(result map[string]any) bool {
	for _, r := range hbMaps(result, "runs") {
		if len(hbArr(hbObjOf(r["output"]), "blocks")) > 0 {
			return true
		}
	}
	return false
}

func (h *HvBuild) valChip(s, result map[string]any) (string, string) {
	if hbValUnfinished(s) != nil {
		return "Did not finish", "run-failed"
	}
	v := h.valState(s)
	if v != nil && hbStr(v.run, "revision") == hbStr(s, "revision") {
		if v.fail > 0 {
			need := " need"
			if v.fail == 1 {
				need = " needs"
			}
			return fmt.Sprintf("%d%s fixing", v.fail, need), "run-failed"
		}
		if !v.reviewed {
			return plural(v.warn, "warning") + " to review", "run-skipped"
		}
		return "Done", "run-succeeded"
	}
	if hbBool(result, "failed") {
		return "Failed", "run-failed"
	}
	if hbBlocked(result) && hbStr(result, "revision") == hbStr(s, "revision") {
		return "Blocked", "run-failed"
	}
	if v != nil || (result != nil && hbStr(result, "revision") != hbStr(s, "revision")) {
		return "Not run since the plan changed", "run-skipped"
	}
	return "Not run", "run-skipped"
}

// hbWait is what a step waits for.
type hbWait struct {
	n             int
	title, reason string
	text          string
	finding       map[string]any
}

func (w *hbWait) line() string {
	if w.text != "" {
		return w.text
	}
	return fmt.Sprintf("Waits for step %d (%s): %s", w.n, w.title, w.reason)
}

var hbWaitPrefix = regexp.MustCompile(`^Waits for step \d+ \([^)]*\):\s*`)

// waits is hbWaits: the first earlier step this one needs that is not
// done yet.
func (h *HvBuild) waits(step, s map[string]any) *hbWait {
	steps := hbSteps(s)
	if hbStepDone(hbResult(s, hbStr(step, "id")), s) {
		return nil
	}
	var found *hbWait
	for _, id := range hbStrs(step, "depends") {
		if found != nil {
			break
		}
		idx := -1
		for i, x := range steps {
			if hbStr(x, "id") == id {
				idx = i
			}
		}
		if idx < 0 {
			continue
		}
		r := hbResult(s, id)
		notDone := !hbStepDone(r, s)
		if id == "validate" {
			notDone = !h.valDone(s)
		}
		if !notDone {
			continue
		}
		why := hbFirstBlock(r)
		if id == "validate" && why == "" {
			why = h.valReason(s, r)
		}
		if why == "" && r != nil && hbStr(r, "revision") == hbStr(s, "revision") {
			if ff := hbFirstFailure(r); ff != nil {
				why = `its last apply failed at "` + ff.text + `"`
			}
		}
		if why == "" {
			switch {
			case r == nil || hbStr(r, "revision") != hbStr(s, "revision"):
				why = "not checked yet"
			case hbStr(r, "mode") == "preview" && hbNum(r, "changes") > 0:
				why = plural(int(hbNum(r, "changes")), "change") + " not applied yet"
			case hbStr(r, "mode") == "apply":
				why = "applied, preview it to confirm"
			default:
				why = "not done"
			}
		}
		found = &hbWait{n: idx + 1, title: hbStr(steps[idx], "title"), reason: why}
	}
	if found == nil && hbStr(step, "id") == "validate" {
		if cb := hbCompareBlock(s); cb != nil {
			ci := -1
			for i, x := range steps {
				if hbStr(x, "id") == "compare" {
					ci = i
				}
			}
			title := "Compare"
			if ci >= 0 {
				title = hbStr(steps[ci], "title")
			}
			text := "Validate is waiting on: " + h.findingShort(cb)
			if o := hbStr(cb, "owner"); o != "" {
				text += ". Fix it in " + h.ownerTitle(o, s) + "."
			} else {
				text += ". See Compare."
			}
			return &hbWait{n: ci + 1, title: title, reason: h.findingShort(cb), finding: cb, text: text}
		}
	}
	if found != nil {
		if own := hbFirstBlock(hbResult(s, hbStr(step, "id"))); own != "" {
			found.reason = hbWaitPrefix.ReplaceAllString(strings.TrimPrefix(own, "Install roles first: "), "")
		}
	}
	return found
}

// earlierUnfinished is hbEarlierUnfinished.
func (h *HvBuild) earlierUnfinished(step, s map[string]any) *hbWait {
	var found *hbWait
	for i, x := range hbSteps(s) {
		if hbStr(x, "id") == hbStr(step, "id") {
			break
		}
		r := hbResult(s, hbStr(x, "id"))
		if r != nil && hbStr(r, "revision") == hbStr(s, "revision") && !hbStepDone(r, s) {
			if ff := hbFirstFailure(r); ff != nil {
				found = &hbWait{n: i + 1, title: hbStr(x, "title"), reason: `its last apply failed at "` + ff.text + `"; retry it first`}
			}
		}
	}
	return found
}

// stepChip is hbStepChip.
func (h *HvBuild) stepChip(step, result, s map[string]any, w *hbWait) (string, string) {
	if w != nil {
		return fmt.Sprintf("Waits for step %d", w.n), "run-skipped"
	}
	if hbStr(step, "id") == "validate" {
		return h.valChip(s, result)
	}
	if result == nil {
		return "Not checked", "run-skipped"
	}
	if hbStr(result, "revision") != hbStr(s, "revision") {
		return "Plan changed after this preview: preview again", "run-skipped"
	}
	if hbBool(result, "failed") {
		return "Failed", "run-failed"
	}
	ch := int(hbNum(result, "changes"))
	if hbStr(result, "mode") == "preview" && hbFirstFailure(result) != nil {
		for _, r := range hbMaps(result, "runs") {
			if hbStr(r, "error") != "" || len(hbArr(hbObjOf(r["output"]), "blocks")) > 0 {
				return "Failed: fix first", "run-failed"
			}
		}
		if ch > 0 {
			return fmt.Sprintf("Partly applied: %d left", ch), "run-failed"
		}
	}
	if hbStr(result, "mode") == "preview" {
		if hbBlocked(result) {
			return "Blocked", "run-failed"
		}
		if ch > 0 {
			return plural(ch, "change") + " to review", "run-snapshot"
		}
		return "Done", "run-succeeded"
	}
	if hbBool(result, "done") {
		return "Applied: preview to confirm", "run-succeeded"
	}
	return "Partly applied", "run-failed"
}

// hbCompareBlock is Compare's first blocking finding.
func hbCompareBlock(s map[string]any) map[string]any {
	r := hbResult(s, "compare")
	if r == nil || hbStr(r, "revision") != hbStr(s, "revision") {
		return nil
	}
	for _, run := range hbMaps(r, "runs") {
		for _, f := range hbMaps(hbObjOf(run["output"]), "findings") {
			if hbBool(f, "blocks") {
				return f
			}
		}
	}
	return nil
}

func (h *HvBuild) ownerTitle(owner string, s map[string]any) string {
	if strings.HasPrefix(owner, "updates:") {
		return "Install updates on " + h.labelFor(owner[8:])
	}
	for _, x := range hbSteps(s) {
		if hbStr(x, "id") == owner {
			return hbStr(x, "title")
		}
	}
	return owner
}

func (h *HvBuild) findingShort(f map[string]any) string {
	n := h.labelFor(hbStr(f, "node"))
	switch hbStr(f, "kind") {
	case "timezone":
		return "time zone differs on " + n
	case "virt":
		return "processor virtualization is off on " + n
	case "unread":
		return n + " could not be read"
	case "updates":
		return "update level differs on " + n
	case "bios":
		return "BIOS differs on " + n
	case "cpu":
		return "processors differ on " + n
	}
	return hbStr(f, "text")
}

// hbAgo is hbAgo.
func hbAgo(d time.Duration) string {
	sec := int(d.Seconds() + 0.5)
	if sec < 0 {
		sec = 0
	}
	if sec < 60 {
		return fmt.Sprintf("%d s", sec)
	}
	return fmt.Sprintf("%d min %d s", sec/60, sec%60)
}

// hbT is hbT: Go's zero time reads as none.
func hbT(v string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil || t.Year() < 2 {
		return time.Time{}
	}
	return t
}

// clock is fmtClock with seconds: a local time.
func (h *HvBuild) clock(v string, seconds bool) string {
	t := hbT(v)
	if t.IsZero() {
		return ""
	}
	return clockOf(t.Local(), seconds)
}

// renderBuild is the Review and build section; its step list is drawn by
// renderSteps (again on every state change).
func (h *HvBuild) renderBuild() *ui.Box {
	box := hbSectionBox("6. Review and build", "Preview, check, approve", "Review the plan below. Select Check every step to see proposed changes and anything that needs attention. Start with the step marked Next. Read its preview, then use Approve and apply when you are ready.")
	h.review = ui.VBox(8)
	h.review.Above = 12
	h.reviewPlan()
	h.buildTop = ui.VBox(8)
	h.buildTop.Above = 12
	box.Children = append(box.Children, h.review, h.buildTop)
	h.stepsBox = ui.VBox(5.6)
	h.stepsBox.Above = 5.6
	h.renderSteps()
	box.Children = append(box.Children, h.stepsBox)
	return box
}

func (h *HvBuild) open(kind string) {
	h.post("/api/open", map[string]any{"kind": kind}, nil)
}

func (h *HvBuild) checkAll() {
	h.saveThen(func() {
		h.post("/api/hvbuild/checkall", map[string]any{}, func(err error, _ map[string]any) {
			if err == nil {
				h.markRunning("Checking every step. Nothing is changed.")
			}
		})
	})
}

// reviewPlan is hbReviewPlan: the plan in a few lines.
func (h *HvBuild) reviewPlan() {
	if h.review == nil {
		return
	}
	h.review.Children = nil
	p := h.plan
	if p == nil {
		return
	}
	cl, st, se := hbObj(p, "cluster"), hbObj(p, "storage"), hbObj(p, "settings")
	var keys, vals []ui.Widget
	row := func(k, v string) {
		keys = append(keys, bodyText(k, 14, 650, "#1b2333"))
		l := bodyText(v, 14, ui.WeightNormal, "#1b2333")
		vals = append(vals, l)
	}
	var names []string
	for i, n := range hbMaps(p, "nodes") {
		t := hbStr(n, "name")
		if t == "" {
			t = fmt.Sprintf("Name needed for node %d", i+1)
		}
		if hbBool(n, "later") {
			t += " (later)"
		}
		names = append(names, t)
	}
	row("Servers", strings.Join(names, ", "))
	var sws []string
	for _, sw := range hbMaps(p, "switches") {
		t := hbStr(sw, "name")
		if hbBool(sw, "managementOs") {
			if v := hbStr(sw, "managementVlan"); v != "" {
				t += " (management VLAN " + v + ")"
			} else {
				t += " (management untagged)"
			}
		}
		sws = append(sws, t)
	}
	if len(sws) == 0 {
		row("Networking", "No virtual switch selected")
	} else {
		row("Networking", strings.Join(sws, ", "))
	}
	for i, n := range hbMaps(p, "nodes") {
		if hbBool(n, "later") {
			continue
		}
		var cs []string
		for _, sw := range hbMaps(p, "switches") {
			ports := hbStrs(hbObjOf(n["switches"]), hbStr(sw, "name"))
			if len(ports) > 0 {
				cs = append(cs, hbStr(sw, "name")+": "+strings.Join(ports, ", "))
			} else {
				cs = append(cs, hbStr(sw, "name")+": read the server and select physical ports in Networking")
			}
		}
		row(fmt.Sprintf("Node %d ports", i+1), strings.Join(cs, ". "))
	}
	switch hbStr(st, "kind") {
	case "iscsi":
		row("Storage", "iSCSI SAN")
	case "fc":
		row("Storage", "Fibre Channel SAN")
	default:
		if hbClusterPlan(p) {
			row("Storage", "Shared VM storage prepared separately")
		} else {
			row("Storage", "Local or separately prepared storage")
		}
	}
	if hbStr(st, "kind") == "iscsi" {
		if pt := hbStrs(st, "portals"); len(pt) > 0 {
			row("Array portals", strings.Join(pt, ", "))
		} else {
			row("Array portals", "Enter the array addresses in Storage")
		}
	}
	if ds := hbMaps(st, "disks"); len(ds) > 0 {
		var t []string
		for _, d := range ds {
			l := hbStr(d, "label")
			if l == "" {
				l = hbStr(d, "uniqueId")
			}
			use := map[string]string{"csv": "shared VM storage", "witness": "witness", "volume": "data volume"}[hbStr(d, "use")]
			if use == "" {
				use = hbStr(d, "use")
			}
			t = append(t, l+" ("+use+")")
		}
		row("Selected disks", strings.Join(t, ", "))
	}
	if hbClusterPlan(p) {
		named := 0
		for _, n := range hbMaps(p, "nodes") {
			if !hbBool(n, "later") && strings.TrimSpace(hbStr(n, "name")) != "" {
				named++
			}
		}
		if ex := hbObjOf(p["existing"]); ex != nil && hbBool(cl, "join") {
			named += len(hbArr(ex, "members"))
		}
		if named < 2 {
			row("Failover readiness", "Two available nodes are needed for a VM to restart on another host.")
		}
	}
	if v := hbStr(se, "vmPath"); v != "" {
		row("VM folder", v)
	}
	if v := hbStr(se, "vhdPath"); v != "" {
		row("Virtual disk folder", v)
	}
	if hbClusterPlan(p) {
		name := hbStr(cl, "name")
		if name == "" {
			name = "(name needed)"
		}
		if hbBool(cl, "join") {
			row("Cluster", "Join "+name)
			row("Witness", "Keep the existing witness")
		} else {
			row("Cluster", "Create "+name)
			if a := hbStrs(cl, "addresses"); len(a) > 0 {
				row("Cluster address", strings.Join(a, ", "))
			} else {
				row("Cluster address", "Review the address in High availability")
			}
			share := hbStr(cl, "witnessShare")
			if share == "" {
				share = "(path needed)"
			}
			w := map[string]string{"fileshare": "File share " + share, "disk": "Witness disk", "cloud": "Azure cloud witness", "none": "No witness"}[hbStr(cl, "witness")]
			if w == "" {
				w = "Choose a witness"
			}
			row("Witness", w)
		}
	} else {
		row("Build type", "Standalone Hyper-V host")
	}
	for i := range keys {
		h.review.Children = append(h.review.Children, &hbReviewRow{Node: ui.Node{Children: []ui.Widget{keys[i], vals[i]}}, keys: keys})
	}
}

// hbReviewRow is a line of .hb-review: the names' column is as wide as the
// longest of them.
type hbReviewRow struct {
	ui.Node
	keys []ui.Widget
	gap  float64 // 8 when 0
}

func (r *hbReviewRow) space() float64 {
	if r.gap > 0 {
		return r.gap
	}
	return 8
}

func (r *hbReviewRow) cols(x *ui.Ctx, w float64) (float64, ui.Size, ui.Size) {
	kw := 0.0
	for _, k := range r.keys {
		kw = math.Max(kw, math.Ceil(ui.MeasureOf(x, k, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W)+1)
	}
	return kw, ui.MeasureOf(x, r.Children[0], ui.Size{W: kw, H: math.Inf(1)}), ui.MeasureOf(x, r.Children[1], ui.Size{W: math.Max(1, w-kw-r.space()), H: math.Inf(1)})
}
func (r *hbReviewRow) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	_, k, v := r.cols(x, a.W)
	return ui.Size{W: a.W, H: math.Max(k.H, v.H)}
}
func (r *hbReviewRow) Layout(x *ui.Ctx, b ui.Rect) {
	r.Bounds = b
	kw, k, v := r.cols(x, b.W)
	r.Children[0].Layout(x, ui.Rect{X: b.X, Y: b.Y, W: kw, H: k.H})
	r.Children[1].Layout(x, ui.Rect{X: b.X + kw + r.space(), Y: b.Y, W: math.Max(1, b.W-kw-r.space()), H: v.H})
}
func (r *hbReviewRow) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &r.Node) }
func (r *hbReviewRow) Event(*ui.Ctx, *ui.Event) bool { return false }

// buildActions is Save plan, Check every step, Stop and the reports.
func (h *HvBuild) buildActions() {
	saveB := ui.PrimaryButton("Save plan", func() { h.doSave(nil) })
	if h.dirty {
		saveB.Text = "Save plan (changed)"
	}
	saveB.Disabled = h.locked() || h.plan == nil
	checkB := ui.SecondaryButton("Check every step", "", h.checkAll)
	checkB.Disabled = h.locked() || h.plan == nil
	row := ui.HBox(8, saveB, checkB)
	if h.running() && !hbBool(h.vm, "cancelRequested") {
		row.Children = append(row.Children, ui.SecondaryButton("Stop", "", func() {
			h.post("/api/vmware/cancel", map[string]any{}, nil)
		}))
	}
	if hbStr(h.s, "report") != "" {
		row.Children = append(row.Children, ui.SecondaryButton("Open validation report", "", func() { h.open("hvbuildreport") }))
	}
	if hbStr(h.s, "folder") != "" {
		row.Children = append(row.Children, ui.SecondaryButton("Open build log folder", "", func() { h.open("hvbuildfolder") }))
	}
	row.Children = append(row.Children, ui.Spacer())
	h.buildTop.Children = []ui.Widget{row}
	if h.dirty {
		h.buildTop.Children = append(h.buildTop.Children, warnAlert("Unsaved changes. Save and preview saves the plan first, so every step is checked with them."))
	}
}

// renderSteps is hbRenderSteps.
func (h *HvBuild) renderSteps() {
	if h.stepsBox == nil {
		return
	}
	h.buildActions()
	s := h.s
	h.stepsBox.Children, h.since = nil, nil
	defer func() { h.ticking.Store(len(h.since) > 0) }()
	if s["plan"] == nil {
		h.stepsBox.Children = append(h.stepsBox.Children, formHelpWrap("Draft, open or start a plan above."))
		return
	}
	steps := hbSteps(s)
	next := -1
	for i, st := range steps {
		r := hbResult(s, hbStr(st, "id"))
		if t, _ := h.stepChip(st, r, s, h.waits(st, s)); t != "Done" {
			next = i
			break
		}
	}
	for i, st := range steps {
		h.stepsBox.Children = append(h.stepsBox.Children, h.stepRow(st, i, next, steps))
	}
}

// stepRow is one step of the list.
func (h *HvBuild) stepRow(step map[string]any, index, next int, steps []map[string]any) ui.Widget {
	s := h.s
	id := hbStr(step, "id")
	locked := h.locked()
	live := hbObjOf(s["live"])
	running := live != nil && hbStr(live, "step") == id
	result := hbResult(s, id)
	w := h.waits(step, s)
	if w == nil && (result == nil || hbStr(result, "revision") != hbStr(s, "revision") || (hbBool(result, "auto") && hbFirstFailure(result) == nil)) {
		w = h.earlierUnfinished(step, s)
	}
	chipT, chipC := h.stepChip(step, result, s, w)
	crun := hbCheckRun(s, id)
	if id != "validate" && crun != nil && hbStr(crun, "revision") == hbStr(s, "revision") && (hbStr(crun, "worst") == "fail" || hbStr(crun, "error") != "") && w == nil {
		if hbStr(crun, "phase") == "pre" {
			chipT, chipC = "Blocked by a check", "run-failed"
		} else {
			chipT, chipC = "Check failed", "run-failed"
		}
	}
	// The head: number, title, where, After the join, Next and the chip.
	name := bodyText(hbStr(step, "title"), 13, ui.WeightBold, "#1b2333")
	name.Wrap = false
	head := ui.HBox(5.6, &hbNumber{text: fmt.Sprint(index + 1)}, name)
	if where := hbWhereText[hbStr(step, "where")]; where != "" {
		head.Children = append(head.Children, hbWhere(where))
	}
	head.Align, head.Wrap = ui.AlignCenter, true
	if hbBool(step, "postJoin") {
		head.Children = append(head.Children, hbTag("After the join", "#eef1f5", "#4b5563", "Runs once the cluster exists; it is not needed before the join."))
	}
	head.Children = append(head.Children, ui.Spacer())
	if index == next {
		head.Children = append(head.Children, hbTag("Next", "#1d4ed8", "#ffffff", ""))
	}
	head.Children = append(head.Children, runChip(chipT, chipC))
	card := hbStack(head)
	current := index == next
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		fill, line := "#fbfcfe", "#e0e6ee"
		if current {
			fill, line = "#f4f8ff", "#93b4ef"
		}
		if running {
			line = "#7aa2ea"
		}
		return ui.Style{Background: x.Theme.Themed(ui.Hex(fill), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex(line), ui.TwinFill), Radius: 9,
			Padding: ui.Insets{Top: 1 + 8*x.Sp(), Bottom: 1 + 8*x.Sp(), Left: 1 + 10*x.Sp(), Right: 1 + 10*x.Sp()}}
	}
	// The reason on the row itself, one line.
	reason := ""
	switch {
	case w != nil:
		reason = w.line()
	case result != nil && hbStr(result, "revision") == hbStr(s, "revision") && chipT == "Blocked":
		reason = hbFirstBlock(result)
	case chipT == "Check failed" || chipT == "Blocked by a check":
		reason = hbStr(crun, "error")
		if reason == "" {
			for _, r := range hbMaps(crun, "results") {
				if hbStr(r, "status") == "fail" {
					t := hbStr(r, "title")
					if t == "" {
						t = hbStr(r, "id")
					}
					if it := hbStr(r, "item"); it != "" {
						t += " (" + it + ")"
					}
					reason = t + " on " + hbStr(r, "target") + ": found " + hbStr(r, "actual") + ", expected " + hbStr(r, "expected")
					break
				}
			}
		}
	}
	var val *hbVal
	if id == "validate" {
		val = h.valState(s)
		if w == nil && reason == "" {
			reason = h.valReason(s, result)
			if reason == "" && val != nil && val.old > 0 && val.fail == 0 && val.warn == 0 {
				reason = val.headline
			}
			if reason != "" {
				reason = strings.ToUpper(reason[:1]) + reason[1:]
			}
		}
	}
	// A later step is approved only once validation is done.
	valGate := ""
	if id != "validate" {
		before := false
		for i, x := range steps {
			if hbStr(x, "id") == "validate" && i < index {
				before = true
			}
		}
		if before {
			if vv := h.valState(s); vv != nil && hbStr(vv.run, "revision") == hbStr(s, "revision") {
				if vv.fail > 0 {
					valGate = "Validate the cluster has " + plural(vv.fail, "finding") + " that need fixing. Fix them and validate again."
				} else if !vv.reviewed {
					valGate = "Review the warnings of Validate the cluster first and tick I’ve reviewed these."
				}
			}
			if valGate == "" && !h.valDone(s) {
				valGate = "Run Validate the cluster for the plan as it is now first."
			}
		}
	}
	if reason != "" {
		rl := bodyText(reason, 14, ui.WeightNormal, "#1b2333")
		rl.Above = -1
		if w != nil && w.finding != nil && hbStr(w.finding, "fix") != "" && hbStr(w.finding, "owner") != "" {
			f := w.finding
			fb := ui.SecondaryButton("Fix…", "", func() { h.fixHere(f, "compare") })
			fb.Disabled = locked || live != nil
			r := ui.HBox(8, grow(rl), fb)
			r.Align, r.Above = ui.AlignCenter, -1
			card.Children = append(card.Children, r)
		} else {
			card.Children = append(card.Children, rl)
		}
	}
	// The change that failed, on the row itself.
	var fail *hbFail
	if w == nil && result != nil && hbStr(result, "revision") == hbStr(s, "revision") {
		fail = hbFirstFailure(result)
	}
	if fail != nil {
		lead := "Failed"
		if fail.text != "" {
			lead = `"` + fail.text + `" failed`
		}
		if fail.where != "" && fail.where != "." {
			lead += " on " + h.labelFor(fail.where)
		}
		e := fail.err
		if e == "" {
			e = "no reason given"
		}
		fe := ui.VBox(2, hbBold(lead+":", e, "#b42318", 12.5))
		if fail.raw != "" {
			t := "Windows said: " + fail.raw
			if fail.code != "" && !strings.Contains(fail.raw, fail.code) {
				t += " (0x" + fail.code + ")"
			}
			fe.Children = append(fe.Children, bodyText(t, 11.5, ui.WeightNormal, "#52647c"))
		}
		fe.Children = append(fe.Children, bodyText(fmt.Sprintf("%s done, %d not run. Changes already done count as done when you retry.", plural(fail.done, "change"), fail.skipped), 11.5, ui.WeightNormal, "#52647c"))
		card.Children = append(card.Children, over(4, fe))
	}
	detail := hbStr(step, "detail")
	if h.dirty {
		detail += " (as last saved)"
	}
	card.Children = append(card.Children, formHelpWrap(detail))
	if m := hbStr(step, "missing"); m != "" && !h.dirty {
		card.Children = append(card.Children, hbWarnLine(m))
	}
	if running {
		card.Children = append(card.Children, h.liveBox(live))
	}
	// Preview, Approve and apply, Verify and the reports.
	pvText := "Preview"
	if h.dirty {
		pvText = "Save and preview"
	}
	pv := ui.SecondaryButton(pvText, "", func() { h.preview(id) })
	pv.Disabled = locked || (hbStr(step, "missing") != "" && !h.dirty)
	var cmpBlock map[string]any
	if id == "validate" {
		cmpBlock = hbCompareBlock(s)
	}
	ok := result != nil && hbStr(result, "mode") == "preview" && hbBool(result, "approvable") && hbStr(result, "revision") == hbStr(s, "revision") && !h.dirty && cmpBlock == nil
	retry := ok && hbNum(result, "changes") > 0 && hbFirstFailure(result) != nil
	apText := "Approve and apply…"
	if retry {
		apText = fmt.Sprintf("Retry remaining changes (%d)…", int(hbNum(result, "changes")))
	}
	title := hbStr(step, "title")
	ap := ui.PrimaryButton(apText, func() { h.apply(id, title, result, nil) })
	ap.Disabled = locked || !ok || valGate != ""
	apWhy := ""
	switch {
	case valGate != "" && !locked:
		apWhy = valGate
	case !ok && !locked && result != nil:
		switch {
		case cmpBlock != nil:
			apWhy = "Fix Compare's blocking difference first: " + h.findingShort(cmpBlock) + "."
		case h.dirty:
			apWhy = "Save and preview first: the plan has unsaved changes."
		case hbStr(result, "revision") != hbStr(s, "revision"):
			apWhy = "Preview again first: the plan changed after this preview."
		case hbStr(result, "mode") == "apply" && hbBool(result, "failed"):
			apWhy = "Preview again first: it reads what is already done and lists what is left to retry."
		case hbStr(result, "mode") == "apply":
			apWhy = "Applied. Preview to confirm nothing is left."
		case hbStepDone(result, s):
			apWhy = "Nothing to apply."
		case !hbBool(result, "approvable"):
			if fb := hbFirstBlock(result); fb != "" {
				apWhy = "Fix this first, then preview again: " + fb
			} else {
				apWhy = "Preview again first: not every computer answered."
			}
		case hbNum(result, "changes") == 0:
			apWhy = "Nothing to apply."
		}
	}
	ap.Tooltip = apWhy
	verifying := hbBool(s, "verifying")
	vfText := "Verify"
	if verifying && hbStr(s, "verifyStep") == id {
		vfText = "Verifying…"
	}
	gated := h.checkGated(id)
	vf := ui.SecondaryButton(vfText, "", func() {
		if gated {
			h.verify(id)
		} else {
			h.preview(id)
		}
	})
	vf.Disabled = verifying || live != nil
	if !gated {
		vf.Tooltip = "No built-in check covers this step, so Verify reads the computers again and shows whether the step is done. It changes nothing."
	}
	row := ui.HBox(8, pv, ap)
	row.Align, row.Wrap = ui.AlignCenter, true
	if apWhy != "" {
		aw := formHelp(apWhy)
		aw.Wrap = true
		row.Children = append(row.Children, grow(aw), ui.Spacer())
	}
	row.Children = append(row.Children, vf)
	if id == "validate" && (val != nil || hbStr(result, "reportPath") != "") {
		row.Children = append(row.Children, ui.SecondaryButton("Open full report", "", func() { h.open("hvbuildreport") }))
	} else if hbStr(result, "reportPath") != "" {
		row.Children = append(row.Children, ui.SecondaryButton("Open validation report", "", func() { h.open("hvbuildreport") }))
	}
	if id == "validate" && val != nil {
		t := "Validate again…"
		if val.old > 0 {
			t = "Run validation again…"
		}
		at := hbStr(result, "at")
		again := ui.SecondaryButton(t, "", func() {
			h.valAgain = &at
			h.preview("validate")
		})
		again.Disabled = locked
		row.Children = append(row.Children, again)
	}
	if hbStr(result, "storageReportPath") != "" {
		row.Children = append(row.Children, ui.SecondaryButton("Open storage test report", "", func() { h.open("hvbuildstoragereport") }))
	}
	if apWhy == "" {
		row.Children = append(row.Children, ui.Spacer())
	}
	card.Children = append(card.Children, row)
	// Validate again: once the new preview arrives, its approval opens.
	if id == "validate" && h.valAgain != nil && result != nil && hbStr(result, "at") != *h.valAgain && hbStr(result, "mode") == "preview" {
		h.valAgain = nil
		if ok && !locked {
			h.onUI(func() { h.apply(id, title, result, nil) })
		} else {
			h.say("The new preview of Validate the cluster cannot be applied yet: see the step for why.", true)
		}
	}
	if id == "validate" && val != nil {
		if val.headline != "" {
			card.Children = append(card.Children, over(4, bodyText(val.headline, 14, ui.WeightSemibold, "#1b2333")))
		}
		if val.warn > 0 && hbStr(val.run, "revision") == hbStr(s, "revision") {
			key := val.key
			card.Children = append(card.Children, hbTick("I’ve reviewed these "+plural(val.warn, "warning")+". Expected-before-join rows need nothing.", val.reviewed, func(on bool) {
				h.setInfo(key, on)
				h.renderSteps()
				h.relayout()
			}))
		}
	}
	if crun != nil {
		label := "Verified"
		switch hbStr(crun, "phase") {
		case "pre":
			label = "Checks before this step"
		case "post":
			label = "Checks after this step"
		}
		card.Children = append(card.Children, h.checksBox(crun, id, label))
	}
	if result != nil {
		card.Children = append(card.Children, h.resultFold(step, result, fail != nil))
	}
	return card
}

// resultFold is the step's Preview or Applied fold: open in place after a
// failure, otherwise a link that opens it as a right-side drawer.
func (h *HvBuild) resultFold(step, result map[string]any, failed bool) ui.Widget {
	s := h.s
	id := hbStr(step, "id")
	mode := hbStr(result, "mode")
	sum := "Applied"
	switch {
	case mode == "preview" && hbBool(result, "auto") && result["lastApply"] != nil:
		sum = "Checked again after applying"
	case mode == "preview" && hbBool(result, "auto"):
		sum = "Checked again by itself"
	case mode == "preview":
		sum = "Preview"
	case hbBool(result, "failed"):
		sum = "Applied, stopped at a failure"
	}
	sum += " " + h.clock(hbStr(result, "at"), true)
	body := func() ui.Widget {
		b := ui.VBox(8)
		live := hbObjOf(s["live"])
		if rl := hbObjOf(result["live"]); rl != nil && !(live != nil && hbStr(live, "step") == id) {
			b.Children = append(b.Children, h.liveBox(rl))
		}
		if la := hbObjOf(result["lastApply"]); la != nil && la["live"] != nil && !(live != nil && hbStr(live, "step") == id) {
			t := "Last apply, "
			parts := []ui.Widget{h.liveBox(hbObjOf(la["live"]))}
			if hbOnlyCheckFailed(la) {
				t = "Last apply, every change was made, but a check afterwards failed, "
				for _, r := range hbMaps(la, "runs") {
					if vf := hbObjOf(r["verify"]); vf != nil && !hbBool(vf, "ok") {
						hbVerifyLines(vf, func(line string, tone ui.Tone) { parts = append(parts, hbMarked(hbSev(tone), line)) })
					}
				}
			} else if hbBool(la, "failed") {
				t = "Last apply, stopped at a failure, "
			}
			b.Children = append(b.Children, hbResultBox(t+h.clock(hbStr(la, "at"), true), parts...))
		}
		for _, r := range hbMaps(result, "runs") {
			b.Children = append(b.Children, h.runBox(step, result, r))
		}
		return b
	}
	open, known := h.openSteps[id]
	if (known && open) || (!known && failed) {
		return over(0, ui.VBox(8, hbRoundFold(sum, true, func() {
			h.openSteps[id] = false
			h.renderSteps()
			h.relayout()
		}), body()))
	}
	return hbRoundFold(sum, false, func() { h.openFold(hbStr(step, "title")+": "+sum, body(), ui.DrawerWide) })
}

// runBox is one computer's part of a preview or apply.
func (h *HvBuild) runBox(step, result, r map[string]any) ui.Widget {
	s := h.s
	mode := hbStr(result, "mode")
	who := "this computer"
	if here := hbStr(s, "here"); here != "" {
		who += " (" + here + ")"
	}
	if c := hbStr(r, "computer"); c != "" && c != "." {
		who = h.labelFor(c)
	}
	var items []ui.Widget
	add := func(text string, tone ui.Tone) {
		items = append(items, hbMarked(hbSev(tone), text))
	}
	if hbBool(r, "skipped") {
		add("Not run: an earlier computer stopped the step.", ui.ToneWarn)
	}
	if e := hbStr(r, "error"); e != "" {
		add(e, ui.ToneBad)
	}
	if o := hbObjOf(r["output"]); o != nil {
		switch {
		case mode == "apply" && hbStr(step, "where") == "restart" && !hbBool(r, "restarted"):
			for _, t := range hbStrs(o, "applied") {
				add("Not confirmed: "+t+". The node did not report a new boot time.", ui.ToneWarn)
			}
		case mode == "apply":
			for _, t := range hbStrs(o, "applied") {
				add("Done: "+t, ui.ToneGood)
			}
		}
		if mode == "apply" {
			for _, t := range hbStrs(o, "skipped") {
				add("Not run (an earlier change failed): "+t, ui.ToneWarn)
			}
		} else {
			for _, t := range hbStrs(o, "changes") {
				if t != "" {
					add("Will "+strings.ToLower(t[:1])+t[1:], ui.ToneText)
				}
			}
			if len(hbArr(o, "changes")) == 0 && len(hbArr(o, "blocks")) == 0 && len(hbArr(o, "met")) == 0 {
				add("Nothing to change.", ui.ToneGood)
			}
		}
		for _, t := range hbStrs(o, "met") {
			add(t, ui.ToneGood)
		}
		for _, t := range hbStrs(o, "blocks") {
			add(t, ui.ToneBad)
		}
		if e := hbStr(o, "error"); e != "" {
			add("Failed: "+e, ui.ToneBad)
			if d := hbStr(o, "errorDetail"); d != "" {
				add("Windows said: "+d, ui.ToneMuted)
			}
		}
		if e := hbStr(o, "refused"); e != "" {
			add(e, ui.ToneBad)
		}
		notes := hbStrs(o, "notes")
		if mode == "apply" && len(notes) > 0 {
			add("From the preview at "+h.clock(hbStr(result, "at"), false)+", before applying. Preview again for the current state.", ui.ToneMuted)
		}
		for _, t := range notes {
			add(t, ui.ToneMuted)
		}
		ftext := map[string]bool{}
		for _, f := range hbMaps(o, "findings") {
			ftext[hbStr(f, "text")] = true
			items = append(items, h.findingRow(f, hbStr(step, "id")))
		}
		for _, t := range hbStrs(o, "warnings") {
			if !ftext[t] {
				add(t, ui.ToneWarn)
			}
		}
		if hbStr(step, "id") == "storage" && hbStr(r, "computer") != "" && hbStr(r, "computer") != "." {
			dup := hbResult(s, "iscsidedupe:"+hbStr(r, "computer")) != nil
			for _, t := range notes {
				if strings.HasPrefix(t, "Duplicate persistent logins") {
					dup = true
				}
			}
			if dup {
				items = append(items, h.dedupeBox(hbStr(r, "computer")))
			}
		}
		if o["storageReport"] != nil && o["storageReport"] != "" {
			sw := hbStrs(o, "storageWarnings")
			if len(sw) > 0 {
				add(fmt.Sprintf("Storage tests on the test disk: %d warning(s).", len(sw)), ui.ToneWarn)
			} else {
				add("Storage tests on the test disk: no warnings.", ui.ToneGood)
			}
			for _, t := range sw {
				add("Storage test: "+t, ui.ToneWarn)
			}
		}
		if hbBool(o, "restart") && hbStr(step, "where") != "here" {
			add("Waits for a restart: run Restart nodes that need it.", ui.ToneWarn)
		}
	}
	if hbBool(r, "restarted") {
		t := "Restarted and answering over WinRM again"
		if bt := hbStr(r, "bootTime"); bt != "" {
			t += " (started at " + FmtWhen(bt, h.Now(), true) + ")"
		}
		add(t+".", ui.ToneGood)
	}
	if vf := hbObjOf(r["verify"]); vf != nil {
		hbVerifyLines(vf, add)
	}
	return hbResultBox(who, items...)
}

// hbVerifyLines is hbVerifyLines: what the check after the network step found.
func hbVerifyLines(vf map[string]any, add func(string, ui.Tone)) {
	waited := time.Duration(hbNum(vf, "waited")) * time.Second
	if hbBool(vf, "reachable") {
		add("Answers over WinRM again after "+hbAgo(waited)+".", ui.ToneGood)
	} else {
		add("Did not answer over WinRM within "+hbAgo(waited)+".", ui.ToneBad)
	}
	for _, c := range hbMaps(vf, "checks") {
		tone := ui.ToneBad
		if hbBool(c, "ok") {
			tone = ui.ToneGood
		}
		add(hbStr(c, "detail"), tone)
	}
	if a := hbStr(vf, "advice"); a != "" {
		add(a, ui.ToneWarn)
	}
}

// hbOnlyCheckFailed is hbOnlyCheckFailed: every change of the apply ran and
// only the check afterwards found something, so nothing was stopped (rule 531).
func hbOnlyCheckFailed(r map[string]any) bool {
	if !hbBool(r, "failed") {
		return false
	}
	check := false
	for _, x := range hbMaps(r, "runs") {
		o := hbObjOf(x["output"])
		if hbBool(x, "skipped") || hbStr(x, "error") != "" || o == nil || hbStr(o, "error") != "" || hbStr(o, "refused") != "" || len(hbArr(o, "skipped")) > 0 {
			return false
		}
		if vf := hbObjOf(x["verify"]); vf != nil && !hbBool(vf, "ok") {
			check = true
		}
	}
	return check
}

// findingRow is hbFindingRow: a Compare finding with Fix in its step.
func (h *HvBuild) findingRow(f map[string]any, stepID string) ui.Widget {
	tone := ui.ToneWarn
	chip := runChip("Not blocking", "run-skipped")
	if hbBool(f, "blocks") {
		tone, chip = ui.ToneBad, runChip("Blocks Validate", "run-failed")
	}
	row := ui.HBox(8, grow(hbMarked(hbSev(tone), hbStr(f, "text"))), chip)
	row.Align = ui.AlignCenter
	if hbStr(f, "fix") != "" && hbStr(f, "owner") != "" {
		b := ui.SecondaryButton("Fix in "+h.ownerTitle(hbStr(f, "owner"), h.s)+"…", "", func() { h.fixHere(f, stepID) })
		b.Disabled = h.locked() || h.s["live"] != nil
		row.Children = append(row.Children, b)
	}
	return row
}

// fixHere is hbFixHere: previews the owning step with the fix; its
// approval opens once the preview arrives (fixWatch).
func (h *HvBuild) fixHere(f map[string]any, recheck string) {
	s := h.s
	if s == nil || h.plan == nil || hbStr(f, "owner") == "" {
		return
	}
	se := hbObj(h.plan, "settings")
	if hbStr(f, "fix") == "updates" && hbStr(se, "updatePackage") == "" {
		h.doFix(map[string]any{"fixId": "updates", "node": hbStr(f, "node")})
		return
	}
	if hbStr(f, "fix") == "timezone" && hbStr(f, "value") != "" {
		h.setTimeZone(hbStr(f, "value"))
	}
	owner := hbStr(f, "owner")
	h.fixPending = &hbFixPend{owner: owner, recheck: recheck, since: h.Now().Add(-5 * time.Second), title: h.ownerTitle(owner, s)}
	h.openSteps[owner] = true
	h.preview(owner)
	h.say("Previewing "+h.fixPending.title+" with the fix. Its approval opens here when the preview is ready.", false)
}

func (h *HvBuild) setTimeZone(tz string) {
	se := hbObj(h.plan, "settings")
	se["timeZone"] = tz
	if ex := hbObjOf(h.plan["existing"]); ex != nil && len(hbArr(ex, "members")) > 0 {
		se["timeZoneFrom"] = "the existing nodes"
	} else {
		se["timeZoneFrom"] = "the computers compared"
	}
	hbMine(h.plan, "set:timeZone")
	h.dirty = true
}

type hbFixPend struct {
	owner, recheck, title string
	since                 time.Time
}

// fixWatch is hbFixWatch: opens the owning step's approval once its
// preview for the fix arrives.
func (h *HvBuild) fixWatch() {
	p, s := h.fixPending, h.s
	if p == nil || s["results"] == nil {
		return
	}
	r := hbResult(s, p.owner)
	if r == nil || hbStr(r, "mode") != "preview" || hbStr(r, "revision") != hbStr(s, "revision") || hbT(hbStr(r, "at")).Before(p.since) {
		return
	}
	if live := hbObjOf(s["live"]); live != nil && hbStr(live, "step") == p.owner {
		return
	}
	h.fixPending = nil
	title := p.title
	for _, x := range hbSteps(s) {
		if hbStr(x, "id") == p.owner {
			title = hbStr(x, "title")
		}
	}
	if hbBool(r, "approvable") && hbNum(r, "changes") > 0 {
		h.apply(p.owner, title, r, map[string]any{"recheck": p.recheck})
		return
	}
	if hbNum(r, "changes") == 0 && hbFirstBlock(r) == "" {
		h.say(p.title+" has nothing left to change. Checking again.", false)
		h.preview(p.recheck)
		return
	}
	fb := hbFirstBlock(r)
	if fb == "" {
		fb = "see its preview."
	}
	h.say(p.title+" cannot apply the fix yet: "+fb, true)
}

// fixFollow is hbFixFollow: the approval of a per-node fix step outside
// the step list opens as soon as its new preview arrives.
func (h *HvBuild) fixFollow() {
	p, s := h.nodeFix, h.s
	if p == nil {
		return
	}
	res := hbResult(s, p.owner)
	if res == nil || hbStr(res, "at") == p.recheck || hbStr(res, "mode") != "preview" || hbStr(res, "revision") != hbStr(s, "revision") {
		return
	}
	h.nodeFix = nil
	_, blocks, _, errs, _ := hbStepTexts(res)
	errs = append(errs, blocks...)
	switch {
	case len(errs) > 0:
		h.say(p.title+": "+strings.Join(errs, " "), true)
	case hbNum(res, "changes") == 0:
		h.say(p.title+": nothing to change.", false)
	case !hbBool(res, "approvable") || h.dirty:
		h.say(p.title+": the preview cannot be applied yet. Save the plan and try the Fix again.", true)
	default:
		h.apply(p.owner, p.title, res, nil)
	}
}

// liveBox is hbLiveBox: each computer's changes as they run.
func (h *HvBuild) liveBox(live map[string]any) ui.Widget {
	box := ui.VBox(8)
	word := map[string]string{"running": "Running", "done": "Done", "failed": "Failed", "skipped": "Not run", "pending": "Waiting"}
	chip := map[string]string{"running": "run-restoring", "done": "run-succeeded", "failed": "run-failed", "skipped": "run-skipped", "pending": "run-skipped"}
	now := h.Now()
	anyFailed := false
	for _, r := range hbMaps(live, "runs") {
		items := hbMaps(r, "items")
		total, fin, run := len(items), 0, false
		for _, it := range items {
			switch hbStr(it, "state") {
			case "done", "failed", "skipped":
				fin++
			case "running":
				run = true
			}
			if hbStr(it, "state") == "failed" {
				anyFailed = true
			}
		}
		st := hbStr(r, "state")
		if st == "" {
			st = "pending"
		}
		if st == "failed" {
			anyFailed = true
		}
		who := "this computer"
		if c := hbStr(r, "computer"); c != "" && c != "." {
			who = hbStr(r, "label")
			if who == "" {
				who = h.labelFor(c)
			}
		}
		w := word[st]
		if w == "" {
			w = st
		}
		name := bodyText(who, 13, ui.WeightBold, "#1b2942")
		head := ui.HBox(8, &hbHostIcon{}, grow(name))
		head.Align = ui.AlignCenter
		if total > 0 {
			count := bodyText(fmt.Sprintf("%d of %s", fin, plural(total, "change")), 12, ui.WeightNormal, "#52647c")
			count.Wrap = false
			head.Children = append(head.Children, count)
		}
		head.Children = append(head.Children, runChip(w, chip[st]))
		rb := ui.VBox(8, head)
		if total > 0 {
			half := 0.0
			if run {
				half = 0.5
			}
			pct := int(100*(float64(fin)+half)/float64(total) + 0.5)
			if st == "running" && pct < 4 {
				pct = 4
			}
			rb.Children = append(rb.Children, &hbLiveBar{pct: pct, state: st})
		}
		list := ui.VBox(0)
		for i, it := range items {
			ist := hbStr(it, "state")
			ink, weight := "#334156", ui.WeightNormal
			switch ist {
			case "failed":
				ink = "#9b2c22"
			case "running":
				ink, weight = "#1b2942", ui.WeightSemibold
			case "pending", "skipped":
				ink = "#6a7a8f"
			}
			text := bodyText(hbStr(it, "text"), 12.5, weight, ink)
			line := ui.HBox(8, text)
			line.Align, line.Wrap, line.RowGap = ui.AlignCenter, true, 2
			if hbBool(it, "restart") {
				line.Children = append(line.Children, hbTag("Needs a restart", "#fff1d8", "#7c4a03", ""))
			}
			if ist == "skipped" {
				line.Children = append(line.Children, hbTag("Not run: an earlier change failed", "#eef2f7", "#52647c", ""))
			}
			body := ui.VBox(4, line)
			st, en := hbT(hbStr(it, "started")), hbT(hbStr(it, "ended"))
			at := bodyText("", 11.5, ui.WeightNormal, "#52647c")
			at.Wrap = false
			if ist == "running" && !st.IsZero() {
				at = bodyText(hbAgo(now.Sub(st)), 11.5, ui.WeightSemibold, "#1d4ed8")
				at.Wrap = false
				h.since = append(h.since, hbSince{at, st})
			} else if !st.IsZero() && !en.IsZero() {
				at.Text = hbAgo(en.Sub(st))
			}
			if ist == "running" && hbStr(it, "detail") != "" {
				body.Children = append(body.Children, bodyText(hbStr(it, "detail"), 11.5, ui.WeightNormal, "#52647c"))
			}
			if e := hbStr(it, "error"); e != "" {
				body.Children = append(body.Children, noteIn(bodyText(e, 11.5, ui.WeightNormal, "#9b2c22"), "#fdf2f1", "#f1c4bf"))
				if raw := hbStr(it, "raw"); raw != "" && raw != e {
					t := "Windows said: " + raw
					if c := hbStr(it, "code"); c != "" && !strings.Contains(raw, c) {
						t += " (0x" + c + ")"
					}
					body.Children = append(body.Children, bodyText(t, 11.5, ui.WeightNormal, "#52647c"))
				}
			} else if out := hbStr(it, "output"); out != "" {
				l := bodyText(out, 11.5, ui.WeightNormal, "#334156")
				l.Mono = true
				body.Children = append(body.Children, noteIn(l, "#f6f8fb", "#e3e9f2"))
			}
			li := newHbLiveItem(ist, body, at)
			li.last = i == len(items)-1
			list.Children = append(list.Children, li)
		}
		if len(list.Children) > 0 {
			rb.Children = append(rb.Children, list)
		}
		if n := hbStr(r, "note"); n != "" && (hbStr(r, "phase") != "" || st != "running") {
			fill, ink := "#f5f8fd", "#334156"
			if st == "failed" {
				fill, ink = "#fff7e6", "#7c4a03"
			}
			rb.Children = append(rb.Children, noteIn(bodyText(n, 12, ui.WeightNormal, ink), fill, fill))
		}
		edge := map[string]string{"running": "#b9cdf2", "failed": "#f1b3ad", "done": "#b9dcc4"}[st]
		if edge == "" {
			edge = "#dbe3ed"
		}
		rb.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex(edge), ui.TwinFill), Radius: 10,
				Padding: ui.Insets{Top: 13, Bottom: 13, Left: 1 + 12*x.Sp(), Right: 1 + 12*x.Sp()}}
		}
		box.Children = append(box.Children, rb)
	}
	if log := hbStrs(live, "log"); len(log) > 0 {
		t := fmt.Sprintf("Step log (%d lines)", len(log))
		if anyFailed {
			box.Children = append(box.Children, bodyText(t, 12, ui.WeightSemibold, "#334156"), h.stepLog(t, log).box)
		} else {
			box.Children = append(box.Children, hbRoundFold(t, false, func() { h.openFold(t, h.stepLog(t, log).box, 0) }))
		}
	}
	return box
}

// stepLog is .hb-live-log's log with its bar.
func (h *HvBuild) stepLog(name string, lines []string) *logPane {
	p := newLogPane(name, h.api, func() *ui.Ctx { return h.ctx }, h.onUI)
	p.text.MinH, p.text.MaxH = 78, 360
	p.set(lines)
	return p
}

// dedupeBox is hbDedupeBox: removes duplicate persistent iSCSI logins on
// one node after a preview and approval.
func (h *HvBuild) dedupeBox(name string) ui.Widget {
	s := h.s
	id := "iscsidedupe:" + name
	res := hbResult(s, id)
	pv := ui.SecondaryButton("Check duplicate logins to remove", "", func() { h.preview(id) })
	pv.Disabled = h.locked()
	ok := res != nil && hbStr(res, "mode") == "preview" && hbBool(res, "approvable") && hbStr(res, "revision") == hbStr(s, "revision") && !h.dirty
	ap := ui.PrimaryButton("Remove duplicate persistent logins (keep one per path)…", func() {
		h.apply(id, "Remove duplicate persistent logins on "+h.labelFor(name), res, nil)
	})
	ap.Disabled = !ok
	box := ui.VBox(6, ui.HBox(8, pv, ap, ui.Spacer()))
	if res == nil {
		box.Children = append(box.Children, hbLine("Nothing is removed until you check and approve. The last login of a path is never removed.", ui.ToneMuted))
		return box
	}
	var rows [][]any
	for _, r := range hbMaps(res, "runs") {
		o := hbObjOf(r["output"])
		if e := hbStr(r, "error"); e != "" {
			box.Children = append(box.Children, hbWarnLine(e))
		}
		if e := hbStr(o, "error"); e != "" {
			box.Children = append(box.Children, hbWarnLine("Failed: "+e))
		}
		for _, n := range hbStrs(o, "notes") {
			box.Children = append(box.Children, hbLine(n, ui.ToneMuted))
		}
		list := hbStrs(o, "changes")
		what := "Will be removed after you approve"
		if hbStr(res, "mode") == "apply" {
			list, what = hbStrs(o, "applied"), "Removed"
		}
		for _, c := range list {
			rows = append(rows, []any{c, what})
		}
	}
	if len(rows) > 0 {
		t := vmTable([]string{"Change", "Result"}, rows)
		t.Cols.Class, t.Plain = "hb-dedupe-table", true
		box.Children = append(box.Children, t)
	}
	return box
}

// sortChecks orders check results as hbChecksTable does: current before
// old, failures first, then by number.
func sortChecks(rs []map[string]any) []map[string]any {
	o := map[string]int{"fail": 0, "warn": 1, "expected": 2, "pass": 3, "waiting": 4, "skip": 5}
	out := append([]map[string]any(nil), rs...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		oa, ob := 0, 0
		if hbStr(a, "old") != "" {
			oa = 6
		}
		if hbStr(b, "old") != "" {
			ob = 6
		}
		if oa != ob {
			return oa < ob
		}
		if o[hbStr(a, "status")] != o[hbStr(b, "status")] {
			return o[hbStr(a, "status")] < o[hbStr(b, "status")]
		}
		return hbNum(a, "number") < hbNum(b, "number")
	})
	return out
}

// noteIn is a NoteBox around w in the given fill and line colors.
func noteIn(w ui.Widget, fill, line string) ui.Widget {
	return &NoteBox{Node: ui.Node{Children: []ui.Widget{w}}, Fill: ui.Hex(fill), Line: ui.Hex(line), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
}
