package screens

import (
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The right-click menus follow the page's buttons as they stand in a row's
// details, not the Tasks column, which sorts them by what comes next.

// diagPlace is where the Start problem box's buttons stand for a VM that is
// cut over: the page draws the box under everything else of its details.
const diagPlace = "Start problem"

var (
	planMenuOrder = []string{"Log", "Open in Roll back", "Plan settings", "Usable copy", clearMissed, clearStopped, "Copy it while it runs instead", "Remove now…", "Open in Discovery",
		"Size on Hyper-V…", "*", diagPlace, "Reset change tracking and copy every block…", "Test", "End test", "Verify copy", "Start from a restored copy…",
		"Pause", "Resume", "Sync now", "Read this server", "Give this VM its own settings…", "Run replica check now",
		"Cut over…", "Settings…", "Take out of the plan", "History…"}
	replicateMenuOrder = []string{"Roll back the move…", "Finish the move…", "Move finished", "Finish the rollback…", "Test failover", "Sync now", "Pause", "Resume", "History…", "Change", "Verification…", "Recovery trends…",
		"Native replication…", "Native copy status…", "Extend target drive…", "*", "Application recovery tests…", "Client isolation…", "Failover monitoring…", "Fail over now…", "Watch again", "Cut over…", "Finish the cutover…", "Continue the cutover…", "Delete job"}
	cutOverStrong = []string{"Cut over…", "Finish the cutover…", "Continue the cutover…"}
)

// menuOrder is the page's order for a Jobs row. A ticked row that is not a
// plan's VM lists every action for the ticked rows, those that do not apply
// grayed out (#asBulkActs in its details).
func (j *Jobs) menuOrder(key string, acts []rowAct) []rowAct {
	r := j.row(key)
	if r.Kind == "plan" {
		if _, v := j.planVM(r); v != nil {
			// The Usable copy pill is a button as well.
			ui.Walk(j.body, func(w ui.Widget) bool {
				if p, ok := w.(*usablePill); ok && p.OnClick != nil {
					acts = append(acts, rowAct{label: p.Text + p.Small, tip: p.Tooltip, run: p.OnClick, place: "Usable copy"})
				}
				return true
			})
			if v.State == "done" && v.Leftover == nil && !v.isRolledBack() {
				if db := j.diagBox(r); db != nil {
					in := map[string]bool{}
					widgetActs(db, func(a rowAct) { in[a.label] = true })
					for i := range acts {
						if in[acts[i].label] {
							acts[i].place = diagPlace
						}
					}
				}
				if c := j.acContext(r); c != nil {
					have := map[string]bool{}
					for _, a := range acts {
						have[strings.ToLower(a.label)] = true
					}
					widgetActs(ui.VBox(0, j.acDetailParts(c)...), func(a rowAct) {
						if k := strings.ToLower(a.label); !have[k] {
							have[k], a.first = true, false
							acts = append(acts, a)
						}
					})
				}
			}
			return orderActs(acts, planMenuOrder, cutOverStrong)
		}
	}
	if sel := j.ticked(); len(sel) != 1 || sel[0].Key != key {
		return acts
	}
	have := map[string]bool{}
	for _, a := range acts {
		have[a.label] = true
	}
	can := map[string]paneTask{}
	tasks := j.bulkTasks([]JobRow{r}, "")
	for _, t := range tasks {
		can[t.Text] = t
	}
	put := func(a rowAct) {
		if !have[a.label] {
			acts = append(acts, a)
		}
	}
	why := j.bulkWhy([]JobRow{r})
	for _, b := range bulkActs {
		label := b.text
		if nativeForms[b.act] {
			label += "…"
		}
		if t, ok := can[label]; ok {
			put(rowAct{label: label, tip: t.Tooltip, off: t.Disabled, first: b.act == "cutover", run: t.OnClick})
		} else {
			put(rowAct{label: label, tip: why, off: true, run: func() {}})
		}
	}
	add := tasks[len(tasks)-1]
	put(rowAct{label: add.Text, tip: add.Tooltip, off: add.Disabled, run: add.OnClick})
	return acts
}

// menuOrder is the page's order for a folder replication job: the buttons in
// its folder list come before the job's own.
func (f *ReplicateFolders) menuOrder(_ string, acts []rowAct) []rowAct {
	var view, rest []rowAct
	for _, a := range acts {
		if strings.HasPrefix(a.label, "View ") && strings.HasSuffix(a.label, " not copied") {
			view = append(view, a)
		} else {
			rest = append(rest, a)
		}
	}
	return append(view, rest...)
}

// menuOrder is the page's order for a Replicate servers row.
func (r *Replicate) menuOrder(key string, acts []rowAct) []rowAct {
	var out []rowAct
	for _, a := range acts {
		// The password row's button is no action of the list's menu.
		if a.label != "Use this password" {
			out = append(out, a)
		}
	}
	return orderActs(out, replicateMenuOrder, cutOverStrong)
}
