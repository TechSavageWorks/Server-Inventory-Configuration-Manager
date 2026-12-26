package screens

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The drive plan's Real-time copy (vsRenderRealtime, rule 271) and Network
// adapters at cutover (vsNet*) folds, opened as right-side drawers (rule
// 330). Both read both servers; only Save adapter choices changes the plan,
// and only with the reviewed MAC pairs (never an IP configuration).

// RtCheck is one graded check of a real-time method.
type RtCheck struct {
	Grade    string `json:"grade"`
	Title    string `json:"title"`
	Expected string `json:"expected"`
	Found    string `json:"found"`
	Fix      string `json:"fix"`
}

// RtMethod is one real-time copy method for a drive or the server.
type RtMethod struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Grade     string    `json:"grade"`
	Summary   string    `json:"summary"`
	Automatic bool      `json:"automatic"`
	Checks    []RtCheck `json:"checks"`
}

// RtReadiness is POST volsync realtime's answer.
type RtReadiness struct {
	Checked string `json:"checked"`
	Source  struct {
		Error string `json:"error"`
	} `json:"source"`
	Drives []struct {
		Letter  string     `json:"letter"`
		Chosen  string     `json:"chosen"`
		Summary string     `json:"summary"`
		Methods []RtMethod `json:"methods"`
	} `json:"drives"`
	Server []RtMethod `json:"server"`
}

func rtGrade(g string) (string, ui.Tone) {
	switch g {
	case "pass":
		return "Pass", ui.ToneGood
	case "warn":
		return "Review", ui.ToneWarn
	case "fail":
		return "Fail", ui.ToneBad
	case "na":
		return "Not applicable", ui.ToneMuted
	}
	return "Unknown", ui.ToneMuted
}

func rtCheckLines(m RtMethod) []string {
	var out []string
	for _, c := range m.Checks {
		g, _ := rtGrade(c.Grade)
		t := g + ": " + c.Title
		if c.Expected != "" {
			t += " · expected " + c.Expected
		}
		if c.Found != "" {
			t += " · found " + c.Found
		}
		if c.Fix != "" {
			t += " · " + c.Fix
		}
		out = append(out, t)
	}
	return out
}

// vsPostRaw posts one volsync action for the editor's target.
func (f *rpFiles) vsPostRaw(body map[string]any, done func(error, json.RawMessage)) {
	e, tid := f.e, f.e.tid()
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 3*time.Minute)
		defer c()
		var raw json.RawMessage
		err := e.r.api.Post(ctx, vsURL(tid, ""), body, &raw)
		e.r.onUI(func() {
			if !e.closed {
				done(err, raw)
			}
		})
	}()
}

// openRealtime is the Real-time copy fold.
func (f *rpFiles) openRealtime() {
	e := f.e
	if e.r.ctx == nil {
		return
	}
	status := formHelp("")
	table := ui.VBox(6)
	apps := ui.VBox(6)
	var check *ui.Button
	check = ui.SecondaryButton("Check now", "", func() {
		check.Disabled = true
		status.Text, status.Tone = "Checking both servers…", ui.ToneMuted
		e.r.relayout()
		f.vsPostRaw(map[string]any{"action": "realtime"}, func(err error, raw json.RawMessage) {
			check.Disabled = false
			if err != nil {
				status.Text, status.Tone = err.Error(), ui.ToneBad
				e.r.relayout()
				return
			}
			var r RtReadiness
			_ = json.Unmarshal(raw, &r)
			f.rt = &r
			f.drawRealtime(table, apps, status)
		})
	})
	native := ui.SecondaryButton("Native replication…", "", func() {
		// vsNative: the saved job, with the destination it was saved with.
		if e.job == nil || e.job.Spec.ID == "" {
			status.Text, status.Tone = "Save the live file job before setting up native replication.", ui.ToneBad
			e.r.relayout()
			return
		}
		saved, _, _ := e.r.growJobInfo(e.agent, e.job.Spec.ID)
		if saved == "_local" {
			saved = ""
		}
		if e.tid() != saved {
			status.Text, status.Tone = "Save the changed destination first or return to the original target.", ui.ToneBad
			e.r.relayout()
			return
		}
		e.r.openNative(e.agent, e.job.Spec.ID)
	})
	native.Tooltip = "Review a saved file job and set up a Windows, SQL Server or Exchange copy."
	row := ui.HBox(8, check, native, grow(status))
	row.Align = ui.AlignCenter
	body := ui.VBox(12,
		formHelp("Check both servers without changing the job. Quick file copies can follow the Windows journal automatically. Open Native replication to review a saved file job and set up a Windows, SQL Server or Exchange copy."),
		row, table, apps)
	d := ui.NewDrawer("Real-time copy", body)
	d.Width = 760
	d.Open(e.r.ctx)
	if f.rt != nil {
		f.drawRealtime(table, apps, status)
	}
}

// drawRealtime is vsRenderRealtime.
func (f *rpFiles) drawRealtime(table, apps *ui.Box, status *ui.Label) {
	e, r := f.e, f.rt
	var rows [][]ui.Widget
	live, sr := 0, 0
	for _, d := range r.Drives {
		d := d
		srm := RtMethod{Grade: "na"}
		for _, m := range d.Methods {
			if m.ID == "storage-replica" {
				srm = m
			}
		}
		if d.Chosen == "journal" {
			live++
		}
		if srm.Automatic {
			sr++
		}
		now := ui.Text("Scheduled copies", 12.5, ui.WeightNormal, ui.ToneText)
		if d.Chosen == "journal" {
			now = ui.Text("Within seconds", 12.5, ui.WeightSemibold, ui.ToneGood)
		}
		g, tone := rtGrade(srm.Grade)
		switch {
		case srm.Grade == "pass" || srm.Grade == "warn":
			g = "Review setup"
		case g == "Fail":
			g = "Not available"
		}
		srl := ui.Text(g, 12.5, ui.WeightNormal, tone)
		srl.Tooltip = srm.Summary
		view := ui.SecondaryButton("View checks", "", func() {
			var lines []string
			for _, m := range d.Methods {
				lines = append(lines, m.Name+": "+m.Summary)
				for _, l := range rtCheckLines(m) {
					lines = append(lines, "  "+l)
				}
			}
			text := strings.Join(lines, "\n")
			if d.Summary != "" {
				text = d.Summary + "\n\n" + text
			}
			openDetails(e.r.ctx, "Drive "+d.Letter+": real-time copy checks", text)
		})
		view.Small = true
		rows = append(rows, []ui.Widget{ui.Text(d.Letter+":", 12.5, ui.WeightSemibold, ui.ToneText), now, srl, view})
	}
	table.Children = nil
	if len(rows) > 0 {
		table.Children = []ui.Widget{simpleTable([]string{"Drive", "Now", "Storage Replica", "Checks"}, []float64{70, 150, 0, 120}, rows)}
	}
	apps.Children = nil
	for _, m := range r.Server {
		l := formHelp(m.Name + ". " + m.Summary)
		l.Wrap = true
		row := ui.HBox(8, ui.NewChip("Ask first", ui.ChipWarning), grow(l))
		row.Align = ui.AlignStart
		apps.Children = append(apps.Children, row)
	}
	sum := "No mapped drives"
	if len(r.Drives) > 0 {
		sum = itoa(live) + " of " + itoa(len(r.Drives)) + " within seconds"
		if sr > 0 {
			sum += " · Check Storage Replica setup for " + plural(sr, "drive")
		}
	}
	f.realtime.Text = "Real-time copy: " + sum + "…"
	st := ""
	if r.Source.Error != "" {
		st = r.Source.Error + " "
	}
	if w := FmtWhen(r.Checked, time.Now(), false); w != "" {
		st += "Checked " + w + "."
	}
	status.Text, status.Tone = st, ui.ToneMuted
	e.r.relayout()
}

// --- Network adapters at cutover ---

// NicAddr is one IPv4 address of an adapter.
type NicAddr struct {
	Address      string `json:"Address"`
	PrefixLength int    `json:"PrefixLength"`
}

// Nic is one adapter read from a server.
type Nic struct {
	Name        string    `json:"Name"`
	Description string    `json:"Description"`
	MacAddress  string    `json:"MacAddress"`
	Status      string    `json:"Status"`
	Static      bool      `json:"Static"`
	Dhcp        bool      `json:"Dhcp"`
	Addresses   []NicAddr `json:"Addresses"`
	Gateways    []struct {
		NextHop string `json:"NextHop"`
	} `json:"Gateways"`
	DnsServers []string `json:"DnsServers"`
	DnsSuffix  string   `json:"DnsSuffix"`
}

// NicPair is one saved source-to-target adapter choice.
type NicPair struct {
	Capture string `json:"capture"`
	MAC     string `json:"mac"`
}

type nicInventory struct {
	OK       bool      `json:"ok"`
	Revision string    `json:"revision"`
	Warning  string    `json:"warning"`
	Network  []NicPair `json:"network"`
	Source   struct {
		Adapters []Nic `json:"adapters"`
	} `json:"source"`
	Target struct {
		Adapters []Nic `json:"adapters"`
	} `json:"target"`
}

func nicIPs(n Nic) string {
	var out []string
	for _, a := range n.Addresses {
		out = append(out, a.Address+"/"+itoa(a.PrefixLength))
	}
	if len(out) == 0 {
		return "No IPv4 address"
	}
	return strings.Join(out, ", ")
}

// nicDetails is vsNicDetails, in a right-side drawer (rule 330).
func nicDetails(n Nic) string {
	var lines []string
	line := func(k, v string) {
		if v != "" {
			lines = append(lines, k+" "+v)
		}
	}
	var masks, gws []string
	for _, a := range n.Addresses {
		if a.PrefixLength >= 1 && a.PrefixLength <= 32 {
			masks = append(masks, IPMaskOf(a.PrefixLength))
		}
	}
	for _, g := range n.Gateways {
		gws = append(gws, g.NextHop)
	}
	line("MAC", n.MacAddress)
	line("Mask", strings.Join(masks, ", "))
	line("Gateway", strings.Join(gws, ", "))
	line("DNS", strings.Join(n.DnsServers, ", "))
	line("DNS suffix", n.DnsSuffix)
	line("Adapter", n.Description)
	line("Link", n.Status)
	return strings.Join(lines, "\n")
}

// netPlan is vsNetPlan.
func (f *rpFiles) netPlan() *VSPlan {
	e := f.e
	pl := e.editPlan()
	if pl == nil || pl.Agent != e.agent {
		return nil
	}
	if pl.Job != "" && (e.job == nil || pl.Job != e.job.Spec.ID) {
		return nil
	}
	return pl
}

func (f *rpFiles) netKey(pl *VSPlan) string {
	if pl == nil {
		return ""
	}
	b, _ := json.Marshal([]any{f.e.tid(), pl.Source, pl.Agent, pl.Job, pl.Network})
	return string(b)
}

// netLabel is the button's words (vsNetMode).
func (f *rpFiles) netLabel() {
	pl := f.netPlan()
	f.network.Tooltip = "Pair each static IPv4 adapter with the target's adapter."
	mode := "Automatic"
	if pl != nil && len(pl.Network) > 0 {
		mode = itoa(len(pl.Network)) + " mapped"
	}
	f.network.Text = "Network adapters at cutover: " + mode + "…"
}

type nicRow struct {
	src    Nic
	sel    *ui.Select
	result *ui.Label
	note   *ui.Label
}

// openNetwork is the Network adapters at cutover fold.
func (f *rpFiles) openNetwork() {
	e := f.e
	pl := f.netPlan()
	if e.r.ctx == nil {
		return
	}
	// Without the drives read, only the explanation shows and Read adapters
	// is off, as on the page.
	mapped := pl != nil && len(pl.Network) > 0
	key := f.netKey(pl)
	if f.netKeyAt != key {
		f.netKeyAt, f.netWarn, f.netInv = key, "", nil
	}
	msg := formHelp("")
	grid := ui.VBox(6)
	var rows []*nicRow
	var pending bool
	var read, reset, save *ui.Button
	check := func() bool {
		inv := f.netInv
		bad := ""
		var targets []Nic
		if inv != nil {
			targets = inv.Target.Adapters
		}
		var sources []Nic
		if inv != nil {
			for _, n := range inv.Source.Adapters {
				if n.Static {
					sources = append(sources, n)
				}
			}
		}
		for i, r := range rows {
			src := r.src
			var dest []Nic
			for _, t := range targets {
				if t.MacAddress == r.sel.Value {
					dest = append(dest, t)
				}
			}
			problem := ""
			switch {
			case i >= len(sources) || sources[i].MacAddress != src.MacAddress || src.MacAddress == "" || src.Dhcp || src.Status != "Up" || len(src.Addresses) == 0:
				problem = "Check this source adapter and read both servers again."
			case r.sel.Value == "":
				problem = "Choose a target for each static IPv4 adapter."
			case len(dest) != 1 || dest[0].Status != "Up":
				problem = "Choose a connected target with a unique MAC address."
			default:
				for j, o := range rows {
					if j != i && o.sel.Value == r.sel.Value {
						problem = "Choose a different target for each source."
					}
				}
				if problem == "" {
					for _, addr := range src.Addresses {
						for _, n := range sources {
							if n.MacAddress == src.MacAddress {
								continue
							}
							for _, a := range n.Addresses {
								if a.Address == addr.Address {
									problem = addr.Address + " is assigned to multiple source adapters."
								}
							}
						}
						for _, t := range targets {
							if t.MacAddress == r.sel.Value {
								continue
							}
							for _, a := range t.Addresses {
								if a.Address == addr.Address {
									problem = addr.Address + " already belongs to " + t.Name + " on the target."
								}
							}
						}
					}
				}
			}
			if problem != "" && bad == "" {
				bad = problem
			}
			if problem != "" {
				r.result.Text, r.result.Tone = problem, ui.ToneBad
				r.note.Text = ""
			} else {
				r.result.Text, r.result.Tone = dest[0].Name+" will use "+nicIPs(src)+".", ui.ToneText
				r.note.Text = "Review DNS after startup."
				if len(src.DnsServers) > 0 {
					r.note.Text = "Source DNS: " + strings.Join(src.DnsServers, ", ")
				}
			}
		}
		if save != nil {
			save.Disabled = len(rows) == 0 || bad != "" || pending || inv == nil || inv.Revision == ""
		}
		switch {
		case len(rows) == 0:
			msg.Text = "No static IPv4 adapters to map. Automatic matching is available."
		case bad != "":
			msg.Text = bad
		default:
			msg.Text = "Save to use these choices at cutover. No address changes now."
		}
		msg.Tone = ui.ToneMuted
		if bad != "" {
			msg.Tone = ui.ToneBad
		}
		e.r.relayout()
		return bad == ""
	}
	populate := func(inv *nicInventory) {
		f.netInv, f.netWarn = inv, inv.Warning
		rows = nil
		var trs [][]ui.Widget
		for _, n := range inv.Source.Adapters {
			n := n
			name := ui.Text(n.Name, 12.5, ui.WeightSemibold, ui.ToneText)
			ips := formHelp(nicIPs(n))
			srcCell := ui.VBox(2, name, ips, ui.HBox(0, ui.NewLinkButton("Adapter details", func() { openDetails(e.r.ctx, n.Name, nicDetails(n)) }), ui.Spacer()))
			if !n.Static {
				res := "No static IPv4 address"
				if n.Dhcp {
					res = "DHCP stays automatic"
				}
				trs = append(trs, []ui.Widget{srcCell, formHelp("Automatic"), formHelp(res)})
				continue
			}
			opts := []ui.Option{{Value: "", Text: "Choose target adapter"}}
			for _, t := range inv.Target.Adapters {
				txt := t.Name + " (" + nicIPs(t) + ")"
				if t.Status != "Up" {
					txt += " - disconnected"
				}
				opts = append(opts, ui.Option{Value: t.MacAddress, Text: txt, Disabled: t.Status != "Up"})
			}
			val := ""
			for _, m := range inv.Network {
				if m.Capture == n.MacAddress {
					val = m.MAC
				}
			}
			r := &nicRow{src: n, sel: pageSelect(opts, val), result: formHelp(""), note: formHelp("")}
			r.sel.Base().FixedW = 250
			r.result.Wrap, r.note.Wrap = true, true
			r.sel.OnChange = func(string) { check() }
			tgtCell := ui.VBox(4, r.sel, ui.HBox(0, ui.NewLinkButton("Adapter details", func() {
				for _, t := range inv.Target.Adapters {
					if t.MacAddress == r.sel.Value {
						openDetails(e.r.ctx, t.Name, nicDetails(t))
					}
				}
			}), ui.Spacer()))
			rows = append(rows, r)
			trs = append(trs, []ui.Widget{srcCell, tgtCell, ui.VBox(2, r.result, r.note)})
		}
		grid.Children = nil
		if len(trs) > 0 {
			grid.Children = []ui.Widget{simpleTable([]string{"Source settings", "Target adapter now", "At cutover"}, []float64{220, 260, 0}, trs)}
		}
		save.Hidden = len(rows) == 0
		valid := check()
		if inv.Warning != "" {
			msg.Text = inv.Warning
		} else if valid && len(inv.Network) > 0 && len(inv.Network) == len(rows) {
			msg.Text = "Saved adapter choices match the current servers."
		}
		e.renderChecks()
		e.r.relayout()
	}
	action := func(act string) {
		pl := f.netPlan()
		if pl == nil || pending || f.netKey(pl) != key {
			msg.Text = "The drive plan changed. Close this and open it again."
			e.r.relayout()
			return
		}
		body := map[string]any{"action": act, "agent": pl.Agent, "job": pl.Job, "source": pl.Source}
		if act == "saveAdapters" {
			if !check() || f.netInv == nil || f.netInv.Revision == "" {
				return
			}
			var ch []map[string]any
			for _, r := range rows {
				ch = append(ch, map[string]any{"capture": r.src.MacAddress, "mac": r.sel.Value})
			}
			body["revision"], body["choices"] = f.netInv.Revision, ch
		}
		pending = true
		read.Disabled, save.Disabled, reset.Disabled = true, true, true
		msg.Tone = ui.ToneMuted
		msg.Text = "Saving choices..."
		if act == "readAdapters" {
			msg.Text = "Reading both servers..."
		}
		e.r.relayout()
		f.vsPostRaw(body, func(err error, raw json.RawMessage) {
			pending = false
			read.Disabled, reset.Disabled = false, false
			var inv nicInventory
			if err == nil {
				_ = json.Unmarshal(raw, &inv)
			}
			if err != nil || !inv.OK {
				f.netInv, f.netWarn = nil, "Adapter settings could not be verified. Read both servers again."
				grid.Children, rows = nil, nil
				save.Disabled = true
				msg.Text, msg.Tone = "Update both services to review adapters.", ui.ToneBad
				if err != nil {
					msg.Text = err.Error()
				}
				e.renderChecks()
				e.r.relayout()
				return
			}
			if act == "readAdapters" {
				populate(&inv)
				return
			}
			pl.Network = inv.Network
			key = f.netKey(pl)
			f.netKeyAt, f.netWarn, f.netInv = key, "", nil
			grid.Children, rows = nil, nil
			save.Hidden = true
			reset.Hidden = len(pl.Network) == 0
			msg.Tone = ui.ToneMuted
			msg.Text = "Automatic matching restored."
			if act == "saveAdapters" {
				msg.Text = "Saved on the target. Both servers will be checked again before cutover."
			}
			f.netLabel()
			e.renderChecks()
			f.load(e.tid(), false)
			e.r.relayout()
		})
	}
	read = ui.SecondaryButton("Read adapters", "", func() { action("readAdapters") })
	reset = ui.SecondaryButton("Use automatic matching", "", func() { action("resetAdapters") })
	reset.Hidden = !mapped
	if pl == nil {
		read.Disabled, read.Tooltip = true, "Read this source server's drives first."
	}
	save = ui.PrimaryButton("Save adapter choices", func() { action("saveAdapters") })
	save.Hidden = true
	if mapped {
		msg.Text = "Saved on the target. Read adapters to review the mapping."
	}
	body := ui.VBox(12,
		formHelp("Automatic matching uses the original MAC or a single available adapter. If the server has several networks, pair each static IPv4 adapter with the correct target. The moved server applies the settings on first boot."),
		ui.HBox(8, read, reset, ui.Spacer()), grid, msg)
	cl := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("Network adapters at cutover", body, save, cl)
	d.Width = 860
	closeFn := d.Open(e.r.ctx)
	cl.OnClick = func() { closeFn() }
	if f.netInv != nil {
		populate(f.netInv)
	}
}

// netCheck is the job checks' Network plan line.
func (f *rpFiles) netCheck(pl *VSPlan, add func(level, title, detail string, focus ui.Widget, action string)) {
	if pl == nil || f.netPlan() == nil {
		return
	}
	mapped := len(pl.Network)
	review := ""
	if f.netKeyAt == f.netKey(f.netPlan()) {
		review = f.netWarn
	}
	switch {
	case review != "":
		add("warn", "Network plan", review, f.network, "")
	case mapped > 0:
		add("pass", "Network plan", plural(mapped, "adapter")+" mapped. The settings will be checked again at cutover.", f.network, "")
	default:
		add("unknown", "Network plan", "Automatic matching. Review static addresses if the server has multiple networks.", f.network, "")
	}
}
