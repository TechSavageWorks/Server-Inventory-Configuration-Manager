package screens

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The rest of the after-cutover checklist: the first-start checkpoint
// (acCpItem), Fix up without an account (fxOfflineAsk), Mark as fixed up
// (fxMarkButton), Review DNS changes (cxReviewDNS) and Run the script
// again (cxRunPost).

// Checkpoint is tcRecord: a checkpoint this application made of a new VM.
type Checkpoint struct {
	ID        string `json:"id"`
	VM        string `json:"vm"`
	HyperVID  string `json:"hyperVId"`
	Name      string `json:"name"`
	Created   string `json:"created"`
	State     string `json:"state"`
	Note      string `json:"note"`
	Updated   string `json:"updated"`
	Hold      string `json:"hold"`
	RemovedAt string `json:"removedAt"`
	Busy      string `json:"busy"`
	Percent   int    `json:"percent"`
	Old       bool   `json:"old"`
	Host      string `json:"host"`
}

const tcOldWhy = "This checkpoint is now a data-loss risk if applied, and it blocks application-aware backups. Remove it."

var tcHandRe = regexp.MustCompile(`failed|Not removed`)

// tcPlain is tcPlain: the checkpoint names without the short product name.
func tcPlain(t string) string {
	t = strings.ReplaceAll(t, "SIMM before first start", "Before first start (Server Inventory and Migration Manager)")
	return strings.ReplaceAll(t, "SIMM before fix-up", "Before fix-up (Server Inventory and Migration Manager)")
}

func (c *acCtx) checkpoints() []Checkpoint {
	if c.j.after == nil {
		return nil
	}
	var out []Checkpoint
	for _, x := range c.j.after.Checkpoints {
		if strings.EqualFold(x.VM, c.name) && (c.hyperVID == "" || x.HyperVID == "" || strings.EqualFold(x.HyperVID, c.hyperVID)) {
			out = append(out, x)
		}
	}
	return out
}

// cpItem is acCpItem.
func (c *acCtx) cpItem() *acItem {
	list := c.checkpoints()
	if len(list) == 0 {
		return nil
	}
	cp := list[len(list)-1]
	for _, x := range list {
		if x.State == "kept" || x.State == "restored" {
			cp = x
			break
		}
	}
	it := &acItem{key: "checkpoint", label: "First-start checkpoint"}
	switch {
	case cp.State == "removed":
		at := cp.RemovedAt
		if !when(at) {
			at = cp.Updated
		}
		w := FmtWhen(at, c.now, false)
		if w != "" {
			w = " " + w
		}
		it.state, it.text = "ok", "Removed"+w+"; no .avhdx disk is left."
		return it
	case cp.State == "gone":
		it.state, it.text = "skip", acFirst(cp.Note)
		if it.text == "" {
			it.text = "No longer on the VM."
		}
		return it
	case cp.State != "kept" && cp.State != "restored":
		it.state, it.text = "skip", acFirst(cp.Note)
		if it.text == "" {
			it.text = "Not kept."
		}
		return it
	case cp.Busy != "":
		it.state = "run"
		if cp.Busy == "going back" {
			it.text = "Going back to it…"
		} else if cp.Busy == "removing" {
			it.text = "Checking whether it can be removed." // the merge hasn't started (rule 601)
		} else if cp.Percent > 0 {
			it.text = "Hyper-V is merging it into the disks: " + itoa(cp.Percent) + "%."
		} else {
			it.text = "Hyper-V is merging it into the disks."
		}
		return it
	}
	remove := &acAction{label: "Remove now…", key: "tcremove|" + cp.ID, title: "Merges the checkpoint into the disks while the VM runs", fn: func() { c.j.tcRemoveAsk(cp) }}
	switch {
	case c.fx != nil && (c.fx.State == "waiting" || c.fx.State == "running"):
		// The way back stays the way back while a fix-up runs (rule 596).
		it.state, it.wait, it.text = "run", true, "Kept until the fix-up finishes and passes."
	case c.j.after.tcOfRolledBack(cp):
		it.state, it.text = "skip", cp.Hold
	case cp.Old:
		age := ""
		if t, err := time.Parse(time.RFC3339Nano, cp.Created); err == nil && when(cp.Created) {
			age = mpDuration(math.Max(0, c.now.Sub(t).Seconds()))
		}
		it.state, it.text, it.action = "warn", "Kept "+age+". "+tcOldWhy, remove
	case c.rollingBack():
		it.state, it.wait, it.text = "run", true, "Left alone while the VM is rolled back."
	case tcNeedsHand(cp):
		t := cp.Note
		if t == "" {
			t = cp.Hold
		}
		it.state, it.text, it.action, it.plain = "warn", acFirst(t), remove, true
	default:
		it.state, it.text, it.action = "run", acFirst(cp.Hold), remove
		if it.text == "" {
			it.text = "Removed once the VM passed its checks."
		}
		it.wait = true
	}
	return it
}

// tcRemoveAsk is tcRemoveAsk.
func (j *Jobs) tcRemoveAsk(cp Checkpoint) {
	cn := tcPlain(cp.Name)
	j.confirmTo("/api/target-checkpoints", "Remove the checkpoint of "+cp.VM, "Remove checkpoint", []string{
		"Hyper-V merges \"" + cn + "\" into the disks of " + cp.VM + " while it keeps running. The merge shows its progress here, and the step is done only once Hyper-V lists no checkpoint and no .avhdx disk for it.",
		"Only this checkpoint, made by this application, is removed; nothing else on the VM or the host changes."},
		"I understand "+cp.VM+" can no longer go back to \""+cn+"\"", map[string]any{"action": "remove", "id": cp.ID, "confirm": cp.VM})
}

// fxOfflineAsk is fxOfflineAsk.
func (j *Jobs) fxOfflineAsk(name, hyperVID, host string) {
	j.confirmTo("/api/vmware/guest-auto/offline", "Fix up "+name+" without an account", "Fix up without an account", []string{
		"Windows in " + name + " is asked to shut down (never turned off). From the Hyper-V host its disk then gets the recorded IP settings and the fix-up as a one-time startup script of its own local Group Policy, and the VM starts again. The script runs as SYSTEM before anyone signs in, puts that policy back as it was, removes itself and reports here.",
		"No account or password is created or changed. A checkpoint is taken first when none is kept. A disk protected by BitLocker cannot be fixed up this way."},
		"I understand "+name+" is shut down through Windows once and started again", map[string]any{"vm": name, "hyperVId": hyperVID, "host": host, "confirm": name})
}

// fxMarkAsk is fxMarkButton's confirmation.
func (j *Jobs) fxMarkAsk(name, hyperVID, host string) {
	j.planAsk("/api/vmware/guest-auto/mark", "Mark "+name+" as fixed up?", "Mark as fixed up", "Its row shows Fixed up. Nothing is changed on the VM, so check its IP settings, disks and activation first.", map[string]any{"vm": name, "hyperVId": hyperVID, "host": host})
}

// cxReviewDNS is cxReviewDNS: the DNS server is read now, and the changes
// are listed before they are made.
func (j *Jobs) cxReviewDNS(vm string) {
	api := j.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		var out struct {
			Preview struct {
				Changes []struct {
					Op, Type, Name, Zone, Data string
				} `json:"changes"`
				Block string   `json:"block"`
				Hash  string   `json:"hash"`
				Notes []string `json:"notes"`
			} `json:"preview"`
		}
		err := api.Post(ctx, "/api/cutover", map[string]any{"action": "previewVM", "vm": vm}, &out)
		j.onUI(func() {
			x := out.Preview
			if err != nil {
				j.answer("The DNS server could not be read for "+vm+": "+err.Error(), true)
				j.refresh()
				return
			}
			var lines []string
			for _, ch := range x.Changes {
				op := "Remove "
				if ch.Op == "add" {
					op = "Add "
				}
				n := ch.Name
				if ch.Zone != "" {
					n += "." + ch.Zone
				}
				lines = append(lines, op+ch.Type+" "+n+" → "+ch.Data)
			}
			if x.Block != "" {
				j.answer("DNS for "+vm+" cannot be changed: "+x.Block, true)
				j.refresh()
				return
			}
			if len(lines) == 0 {
				j.answer("DNS for "+vm+" already holds the new records; nothing to change.", false)
				j.refresh()
				return
			}
			paras := append([]string{"Read from the DNS server just now. The records are saved before anything changes, and Roll back puts them back."}, x.Notes...)
			paras = append(paras, lines...)
			j.confirmTo("/api/cutover", "Change DNS records for "+vm, "Change DNS records", paras, "I understand these DNS records change now",
				map[string]any{"action": "applyDNS", "vm": vm, "hash": x.Hash, "confirm": vm})
		})
	}()
}

// tcSlot is tcFillSlot: the new VM's kept checkpoint as a chip, Go back
// to it… and Remove now…, or nil when none is kept.
func (j *Jobs) tcSlot(list []Checkpoint, vm string, now time.Time) ui.Widget {
	var c *Checkpoint
	for i := range list {
		if strings.EqualFold(list[i].VM, vm) && (list[i].State == "kept" || list[i].State == "restored") {
			c = &list[i]
			break
		}
	}
	if c == nil {
		return nil
	}
	cp := *c
	cn := tcPlain(cp.Name)
	label := "Checkpoint \"" + cn + "\" kept"
	switch {
	case cp.Busy == "going back":
		label = "Going back to its checkpoint…"
	case cp.Busy == "removing": // no merge yet (rule 604)
		label = "Checking whether its checkpoint can be removed…"
	case cp.Busy != "":
		label = "Removing its checkpoint"
		if cp.Percent > 0 {
			label += fmt.Sprintf(" (%d%%)", cp.Percent)
		}
		label += "…"
	case cp.Old:
		label = "Checkpoint kept " + tcAgeText(cp.Created, now) + ": remove it"
	}
	tone := ui.ChipNeutral
	if cp.Busy != "" || cp.Old {
		tone = ui.ChipWarning
	}
	chip := ui.NewChip(label, tone)
	switch {
	case cp.Old:
		chip.Tooltip = tcOldWhy
	case cp.Hold != "":
		chip.Tooltip = cp.Hold
	case cp.Note != "":
		chip.Tooltip = cp.Note
	default:
		host := cp.Host
		if host == "" {
			host = "this host"
		}
		chip.Tooltip = "Taken " + FmtWhen(cp.Created, now, true) + " on " + host + "."
	}
	kids := []ui.Widget{chip}
	if cp.Busy == "" && !j.after.rollingBack(cp.VM) && !j.after.tcOfRolledBack(cp) {
		when := FmtWhen(cp.Created, now, true)
		back := ui.SecondaryButton("Go back to it…", "", func() {
			j.confirmTo("/api/target-checkpoints", "Go back to \""+cn+"\"", "Shut down and go back", []string{
				cfmAlert + "Everything written in " + cp.VM + " since " + when + " is lost, including the fix-up. Run Fix up now afterwards.",
				"Windows in " + cp.VM + " is asked to shut down; it is never turned off. Once it is off, the checkpoint \"" + cn + "\" is applied and the VM is started again. A VM that does not shut down within ten minutes is left running and unchanged."},
				"I understand "+cp.VM+" is shut down and loses everything since "+when, map[string]any{"action": "restore", "id": cp.ID, "confirm": cp.VM})
		})
		back.Tooltip = "Shut " + cp.VM + " down through Windows, return it to \"" + cn + "\" and start it again"
		var rm ui.Widget
		if cp.Old {
			b := ui.PrimaryButton("Remove now…", func() { j.tcRemoveAsk(cp) })
			b.Tooltip = "Hyper-V merges the checkpoint into " + cp.VM + "'s disks while it runs; there is then nothing to go back to"
			rm = b
		} else {
			l := ui.NewLinkButton("Remove now…", func() { j.tcRemoveAsk(cp) })
			l.Tooltip = "Hyper-V merges the checkpoint into " + cp.VM + "'s disks while it runs; there is then nothing to go back to"
			rm = l
		}
		kids = append(kids, back, rm)
	}
	out := []ui.Widget{mpRow(kids...)}
	if cp.Busy == "" && tcHandRe.MatchString(cp.Note) {
		out = append(out, mpErrLine(cp.Note, ui.ToneBad))
	}
	return ui.VBox(4, out...)
}
