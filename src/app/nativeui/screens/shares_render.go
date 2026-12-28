package screens

import (
	"encoding/json"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// render is renderMigrate: the facts, the shares, the run rows, the steps
// after cutover and the log, then the buttons (syncMigrateShares).
func (s *MoveShares) render() {
	m := s.mig()
	admin := s.isAdmin()
	s.admin.Hidden = s.st == nil || admin || s.remoteChosen() || m.Target != ""
	here := s.computerName()
	if here == "" {
		here = "this computer"
	}
	s.tHere.Text = "This computer (" + here + ")"
	s.aCur.Text = s.signInLabel()
	s.taCur.Text = s.aCur.Text
	if m.Target != "" && s.target.Value == "" && !s.focused(s.target) {
		s.target.SetValue(m.Target)
		s.tHere.On, s.tOther.On = false, true
	}
	if m.Target != "" && m.TargetAccount != "" && s.tUser.Value == "" {
		s.tUser.SetValue(m.TargetAccount)
		if !strings.EqualFold(m.TargetAccount, m.Account) {
			s.taSame.On, s.taCur.On, s.taOther.On = false, false, true
		}
	}
	if s.wantRemote && m.Source == "" && !m.Running {
		s.wantRemote = false
		s.tHere.On, s.tOther.On = false, true
	}
	s.message.Say(m.Message, m.Status == "failed" || m.Status == "discoverfailed")
	if m.Source != "" && s.source.Value == "" && !s.focused(s.source) {
		s.source.SetValue(m.Source)
	}
	if m.Account != "" && s.user.Value == "" && !s.focused(s.user) {
		s.user.SetValue(m.Account)
		s.aCur.On, s.aOther.On = false, true
	}
	if m.AccessDenied && !m.Running {
		key := strconv.FormatInt(m.EndedAtUnixMs, 10)
		if m.EndedAtUnixMs == 0 {
			key = "1"
		}
		if key != s.accessKey {
			s.accessKey = key
			s.aCur.On, s.aOther.On = false, true
		}
	}
	d := s.discovery()
	if d != nil {
		b, _ := json.Marshal(struct {
			S  string
			Sh []MgShare
		}{d.Source, d.Shares})
		if key := string(b); key != s.discKey {
			s.discKey = key
			s.buildShares(d)
		}
		src := d.Source
		if d.SourceFqdn != "" && d.SourceFqdn != d.Source {
			src += " (" + d.SourceFqdn + ")"
		}
		s.factSource.Text = src
		cur := d.CurrentComputer
		if cur == "" {
			cur = s.computerName()
		}
		if cur == "" {
			cur = "This server"
		}
		if m.Target != "" {
			s.factTarget.Text = cur + " (copies straight from the old server)"
		} else {
			s.factTarget.Text = cur + " (this computer)"
		}
		s.chooseHelp.Text = "Check the plan: it measures each share on " + s.targetLabel() + " and checks free space and permissions. Nothing is copied yet."
		s.factShares.Text = strconv.Itoa(len(d.Shares))
		copied := 0
		for _, p := range m.Plan {
			if p.PreviouslySynced {
				copied++
			}
		}
		s.factCopies.Text = strconv.Itoa(copied) + " of " + strconv.Itoa(len(m.Plan))
		s.sourceWarn.Children = nil
		for _, w := range d.Warnings {
			s.sourceWarn.Children = append(s.sourceWarn.Children, mgNote(w, "warn"))
		}
		s.sourceWarn.Hidden = len(d.Warnings) == 0
		s.facts.Hidden, s.shares.Hidden = false, false
	} else {
		s.discKey, s.sel, s.order, s.rows = "", map[string]*mgSel{}, nil, map[string]*mgRow{}
		s.shares.Children = nil
		s.shares.Hidden, s.facts.Hidden, s.sourceWarn.Hidden = true, true, true
	}
	s.space.Children = nil
	for _, sp := range m.Space {
		t := "Drive " + strings.TrimSuffix(sp.Drive, ":") + ": needs about " + formatBytesShort(sp.NeededBytes) + ", " + formatBytesShort(sp.FreeBytes) + " free"
		tone := ui.ToneText
		if sp.OK {
			t += "."
		} else {
			t += ". Not enough space."
			tone = ui.ToneBad
		}
		l := ui.Text(t, 12.5, ui.WeightNormal, tone)
		l.Wrap = true
		s.space.Children = append(s.space.Children, l)
	}
	s.space.Hidden = len(m.Space) == 0 || d == nil
	s.renderRun(m)
	s.renderAfter(m)
	if s.logW != nil {
		s.logW.set(s.logLines())
	}
	s.sync()
}

func (s *MoveShares) focused(f *ui.TextField) bool {
	return s.ctx != nil && s.ctx.UI != nil && s.ctx.UI.Focus() == ui.Widget(f)
}

func (s *MoveShares) signInLabel() string {
	if s.st == nil {
		return "My current sign-in"
	}
	return s.st.SignInLabel()
}

// mgNote is a .migrate-notes line: problem (red), warn (amber) or plain.
func mgNote(text, kind string) ui.Widget {
	tone := ui.ToneText
	switch kind {
	case "problem":
		tone = ui.ToneBad
	case "warn":
		tone = ui.ToneWarn
	}
	l := ui.Text("•  "+text, 12, ui.WeightNormal, tone)
	l.Wrap = true
	return l
}

// buildShares is buildMigrateShares: one row per share, with its tick
// box, its new folder and share name, the overwrite tick and its notes.
func (s *MoveShares) buildShares(d *MgDiscovery) {
	drive, saved := mgDefaultDrive(d), s.mig().Plan
	s.sel, s.order, s.rows = map[string]*mgSel{}, nil, map[string]*mgRow{}
	s.shares.Children = nil
	for _, sh := range d.Shares {
		sh := sh
		name := sh.Name
		plan := s.planFor(name)
		selectable := sh.RemotePath != ""
		sel := &mgSel{on: selectable && !sh.System, destName: name, destPath: drive + `\Shares\` + strings.TrimSuffix(name, "$")}
		if len(saved) > 0 {
			sel.on = selectable && plan != nil
		}
		if plan != nil {
			sel.destName, sel.destPath, sel.allowOverwrite = plan.DestName, plan.DestPath, plan.AllowOverwrite
		}
		s.order = append(s.order, name)
		s.sel[name] = sel
		r := &mgRow{share: sh}
		r.tick = ui.NewCheckbox("", sel.on, func(on bool) { sel.on = on; s.sync(); s.relayout() })
		r.tick.Disabled = !selectable
		head := ui.HBox(5, bodyText(name, 13, ui.WeightBold, "#1b2942"))
		head.Align = ui.AlignCenter
		if sh.System {
			head.Children = append(head.Children, &vmPillW{text: "System share", bg: ui.Hex("#fff1d8"), fg: ui.Hex("#8a5612"), weight: ui.WeightBold})
		}
		oldPath := sh.Path
		if oldPath == "" {
			oldPath = "unknown"
		}
		old := bodyText("Old folder: "+oldPath, 12, ui.WeightNormal, "#596b80")
		old.Wrap = true
		main := ui.VBox(1, head, old)
		tick := ui.VBox(0, r.tick)
		tick.Style.Padding = ui.Insets{Left: 4}
		top := ui.HBox(9, tick, grow(main))
		top.Align = ui.AlignStart
		r.pathL = mgLabel("New folder on " + s.targetLabel())
		r.path = formInput("", 0)
		r.path.SetValue(sel.destPath)
		r.path.OnChange = func(v string) { sel.destPath = v; s.sync(); s.relayout() }
		r.browse = ui.SecondaryButton("Browse…", "", func() { s.browse(name) })
		r.browse.Tooltip = "Browse for the new folder of " + name
		r.dname = formInput("", 0)
		r.dname.SetValue(sel.destName)
		r.dname.OnChange = func(v string) { sel.destName = v; s.sync(); s.relayout() }
		pathRow := ui.HBox(4, grow(r.path), r.browse)
		pathRow.Align = ui.AlignCenter
		// .migrate-dest: the folder gets two thirds, the name one.
		folder, dname := ui.VBox(3, r.pathL, pathRow), ui.VBox(3, mgLabel("New share name"), r.dname)
		fields := newEqualCols(3, 8.4)
		fields.spans, fields.Top = []int{2, 1}, true
		fields.Children = []ui.Widget{folder, dname}
		r.over = ui.NewCheckbox("Allow overwrite of an existing destination", sel.allowOverwrite, func(on bool) { sel.allowOverwrite = on; s.sync(); s.relayout() })
		r.over.FontSize, r.over.FzMin, r.over.Weight, r.over.Gap, r.over.Height = 12, 10.5, ui.WeightSemibold, 5, 16
		r.over.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#334156"), ui.TwinText) }
		note := "Existing destination files will be replaced or deleted to match the old server. An existing SMB share with this name may be replaced at cutover. This does not back up files."
		if sh.System {
			note = "System share: replacing its name or files can disrupt Active Directory or another Windows role. Make sure this is intentional and you have a separate backup."
		}
		r.overNote = bodyText(note, 12, ui.WeightNormal, "#8c3b2c")
		r.overNote.Wrap = true
		r.dest = ui.VBox(5.6, fields, r.over, r.overNote)
		r.dest.Style.Padding = ui.Insets{Left: 17.5}
		kids := []ui.Widget{top, r.dest}
		if len(sh.Warnings) > 0 {
			w := ui.VBox(3)
			for _, t := range sh.Warnings {
				w.Children = append(w.Children, mgNote(t, "warn"))
			}
			w.Style.Padding = ui.Insets{Left: 17.5}
			kids = append(kids, w)
		}
		r.check = ui.VBox(4)
		r.check.Style.Padding = ui.Insets{Left: 17.5}
		kids = append(kids, r.check)
		r.box = ui.VBox(5.6, kids...)
		s.rows[name] = r
		s.shares.Children = append(s.shares.Children, r.box)
	}
	if len(d.Shares) == 0 {
		s.shares.Children = []ui.Widget{formHelp("No file shares were found on the old server.")}
	}
}

// renderCheck is renderMigrateCheck: the precheck's chip, size and notes.
func (s *MoveShares) renderCheck(name string, r *mgRow) {
	r.check.Children = nil
	plan, sel := s.planFor(name), s.sel[name]
	if plan == nil || plan.Precheck == nil || sel == nil || !sel.on {
		r.check.Hidden = true
		return
	}
	c := plan.Precheck
	chip := ui.NewChip("Needs attention", ui.ChipDanger)
	if c.OK {
		chip = ui.NewChip("Ready", ui.ChipGood)
	}
	line := ui.HBox(8, chip, formHelp(formatCount(int(c.Files))+" files, "+formatBytesShort(c.Bytes)))
	line.Align = ui.AlignCenter
	r.check.Children = append(r.check.Children, line)
	shown := map[string]bool{}
	for _, w := range r.share.Warnings {
		shown[w] = true
	}
	for _, p := range c.Problems {
		r.check.Children = append(r.check.Children, mgNote(p, "problem"))
	}
	for _, w := range c.Warnings {
		if !shown[w] {
			r.check.Children = append(r.check.Children, mgNote(w, "warn"))
		}
	}
	r.check.Hidden = false
}

// mgRunChip is .run-chip in its state's color.
func mgRunChip(status, text string) ui.Widget {
	cls := ""
	switch status {
	case "ready", "succeeded", "done", "pass", "live":
		cls = "run-succeeded"
	case "copying", "checking", "sharing", "verifying":
		cls = "run-restoring"
	case "blocked", "attention", "warn", "readonly":
		cls = "run-attention"
	case "failed", "fail":
		cls = "run-failed"
	}
	return runChip(text, cls)
}

var mgCheckWords = map[string]string{"pass": "Pass", "warn": "Review", "fail": "Fail"}

// checkBox is migrateCheckBox: Pass, Review or Fail with what was
// copied, the same or removed, and the files not copied in a right-side
// drawer (rule 330) instead of the page's fold.
func (s *MoveShares) checkBox(c *MgCheck) ui.Widget {
	word := mgCheckWords[c.Result]
	if word == "" {
		word = c.Result
	}
	text := formHelp(mgCheckText(c, s.Now()))
	line := ui.HBox(8, mgRunChip(c.Result, word), grow(text))
	line.Align = ui.AlignStart
	box := ui.VBox(4, line)
	if files := c.FailedFiles; len(files) > 0 {
		total := c.FailedTotal
		if total < len(files) {
			total = len(files)
		}
		cc := c
		box.Children = append(box.Children, ui.HBox(0, foldText("Files not copied ("+formatCount(total)+")", 12, false, "#334156", func() { s.openFailed(cc) }), ui.Spacer()))
	}
	return box
}

func (s *MoveShares) openFailed(c *MgCheck) {
	if s.ctx == nil {
		return
	}
	body := ui.VBox(6)
	for _, f := range c.FailedFiles {
		why := f.Error
		if why == "" {
			why = "Windows error " + strconv.Itoa(f.Code)
		}
		l := ui.Text(f.Path+": "+why, 12, ui.WeightNormal, ui.ToneWarn)
		l.Wrap = true
		body.Children = append(body.Children, l)
	}
	more := "Files that were open are usually copied by the next pass."
	if c.FailedTotal > len(c.FailedFiles) {
		more = "And " + formatCount(c.FailedTotal-len(c.FailedFiles)) + " more. " + more
	}
	body.Children = append(body.Children, formHelp(more))
	dr := ui.NewDrawer("Files not copied", body)
	dr.Kind = ui.DrawerFold
	dr.Open(s.ctx)
}

// renderRun is renderMigrateRun: each share's copy and, after cutover,
// each new share.
func (s *MoveShares) renderRun(m *MgState) {
	b, _ := json.Marshal(m.Plan)
	key := string(b) + s.targetName()
	s.run.Hidden = len(m.Plan) == 0
	var created []MgPlanShare
	for _, p := range m.Plan {
		if p.CreatedShare {
			created = append(created, p)
		}
	}
	s.cutRun.Hidden = len(created) == 0
	if key == s.runKey {
		return
	}
	s.runKey = key
	now := s.Now()
	s.run.Children = nil
	for _, p := range m.Plan {
		status := p.Status
		if status == "" {
			status = "planned"
		}
		if status == "planned" && p.PreviouslySynced {
			status = "succeeded"
		}
		label := mgStatusLabels[status]
		if label == "" {
			label = status
		}
		top := ui.HBox(8, mgRunChip(status, label), bodyText(p.Name+" → "+p.DestPath, 12, 650, "#23334b"))
		top.Align, top.Wrap, top.RowGap = ui.AlignCenter, true, 4
		detail := p.Message
		if w := mgMsTime(p.LastSyncUnixMs, now); w != "" {
			if detail != "" {
				detail += " "
			}
			detail += "Last copied " + w + "."
		}
		if detail != "" {
			top.Children = append(top.Children, grow(formHelp(detail)))
		}
		row := ui.VBox(6, top)
		if p.Check != nil && status != "copying" {
			row.Children = append(row.Children, s.checkBox(p.Check))
		}
		if status == "copying" {
			pct := int(p.Percent)
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			t := formatCount(int(p.Processed))
			if p.Expected > 0 {
				t += " of about " + formatCount(int(p.Expected))
			}
			row.Children = append(row.Children, &progressBar{Pct: pct}, formHelp(t+" files processed"))
		}
		s.run.Children = append(s.run.Children, row)
	}
	computer := s.targetName()
	s.cutRun.Children = nil
	for _, p := range created {
		chip := mgRunChip("attention", "Check again")
		text := p.Message
		if text == "" && (p.Status == "planned" || p.Status == "checking" || p.Status == "ready") {
			// Check plan alone compares nothing, so it finds no difference either (rule 551).
			chip, text = mgRunChip("ready", "Live"), "Not compared since the plan was checked."
		} else if text == "" {
			text = "Some files differ from the old share. Compare them before users save files here: a new cutover also removes files saved since."
		}
		if p.Verified {
			chip, text = mgRunChip("done", "Live and verified"), "Matches the old share."
			if len(p.NotApplied) > 0 {
				chip, text = mgRunChip("attention", "Live, check who has access"), "The files match the old share."
			}
		}
		top := ui.HBox(8, chip, bodyText(`\\`+computer+`\`+p.DestName, 12, 650, "#23334b"), grow(formHelp(text)))
		top.Align = ui.AlignCenter
		row := ui.VBox(6, top)
		if p.Check != nil && p.Check.Kind == "cutover" {
			row.Children = append(row.Children, s.checkBox(p.Check))
		}
		if len(p.NotApplied) > 0 {
			// Rule 540: these people may have lost their access.
			var lost []ui.Widget
			for _, t := range p.NotApplied {
				lost = append(lost, vmFinding("warning", t, ""))
			}
			row.Children = append(row.Children, formHelp("These share permissions could not be carried over, so these people may not get in:"), vmFindings(lost...),
				formHelp("Accounts and groups that exist only on the old server are unknown on "+computer+". Give a domain group, or a group on "+computer+", access to the share and to its folder."))
		}
		s.cutRun.Children = append(s.cutRun.Children, row)
	}
}

// renderAfter is renderMigrateAfter: DFS links, the old name and the
// read-only card's words.
func (s *MoveShares) renderAfter(m *MgState) {
	s.dfsResult.Children = nil
	if m.Dfs != nil {
		if m.Dfs.Message != "" {
			s.dfsResult.Children = append(s.dfsResult.Children, formHelp(m.Dfs.Message))
		}
		if ts := m.Dfs.Targets; len(ts) > 0 {
			t := ui.NewTable([]ui.Column{{Title: "DFS link", Flex: 2}, {Title: "Points at now", Flex: 2}, {Title: "Change to", Flex: 2}}, func() int { return len(ts) }, func(r, c int) string {
				switch c {
				case 0:
					return ts[r].NamespacePath
				case 1:
					return ts[r].Target
				}
				if ts[r].Suggested == "" {
					return "Not part of this move"
				}
				return ts[r].Suggested
			})
			t.RowH, t.Grow = 30, 0
			s.dfsResult.Children = append(s.dfsResult.Children, t)
		}
	}
	s.aliasRes.Children = nil
	switch {
	case m.AliasAdded != "":
		s.aliasRes.Children = append(s.aliasRes.Children, formHelp("The new server now also answers to "+m.AliasAdded+". Restart the new server for it to take effect."))
	case m.Alias != nil && m.Alias.Possible:
		s.aliasRes.Children = append(s.aliasRes.Children, formHelp("Ready: the new server can take the name "+m.Alias.OldName+"."))
	case m.Alias != nil:
		for _, r := range m.Alias.Reasons {
			s.aliasRes.Children = append(s.aliasRes.Children, mgNote(r, "problem"))
		}
	}
	if m.SourceReadOnly {
		s.roText.Text = "The old shares are read-only. Their previous permissions are saved; Undo puts them back."
	} else {
		s.roText.Text = "Stops anyone saving new files on the old server by mistake. The old permissions are saved so you can undo this."
	}
}

// sync is syncMigrateShares and syncMigrateButtons: what each control
// allows now, the automatic copies, the bandwidth row and the steps.
func (s *MoveShares) sync() {
	if s.connectB == nil {
		return
	}
	m := s.mig()
	locked, d, dirty, chosen := s.locked(), s.discovery(), s.planDirty(), s.selected()
	count := 0
	for _, name := range s.order {
		r, sel := s.rows[name], s.sel[name]
		if r == nil || sel == nil {
			continue
		}
		r.tick.Checked = sel.on
		r.tick.Disabled = locked || r.share.RemotePath == ""
		if sel.on {
			count++
		}
		r.dest.Hidden = !sel.on
		r.over.Checked = sel.allowOverwrite
		r.overNote.Hidden = !sel.allowOverwrite
		r.pathL.Text = "New folder on " + s.targetLabel()
		for _, w := range []*ui.Node{r.path.Base(), r.dname.Base(), r.browse.Base(), r.over.Base()} {
			w.Disabled = locked
		}
		s.renderCheck(name, r)
	}
	switch count {
	case 0:
		s.selSummary.Text = "No shares selected."
	case 1:
		s.selSummary.Text = "1 share selected."
	default:
		s.selSummary.Text = strconv.Itoa(count) + " shares selected."
	}
	anySynced, anyCreated := false, false
	for _, p := range m.Plan {
		anySynced = anySynced || p.PreviouslySynced
		anyCreated = anyCreated || p.CreatedShare
	}
	remote, busy, connected := s.remoteChosen(), s.busyNow(), m.Source != "" || d != nil
	s.source.Disabled = locked
	s.connectB.Disabled = locked || strings.TrimSpace(s.source.Value) == "" || (remote && strings.TrimSpace(s.target.Value) == "")
	s.tHere.Disabled, s.tOther.Disabled, s.target.Disabled = busy || connected, busy || connected, busy || connected
	s.targetBox.Hidden = !remote
	for _, o := range []*radioOpt{s.taSame, s.taCur, s.taOther} {
		o.Disabled = locked
	}
	s.tUser.Disabled, s.tPass.Disabled = locked, locked
	s.taFields.Hidden = !s.taOther.On
	if remote && s.aCur.On {
		s.aCur.On, s.aOther.On = false, true
	}
	s.accountWhy.Hidden = !remote
	if remote {
		s.accountDetail.Text = "An administrator on the old server. The new server uses it to read the old server, because Windows cannot pass your sign-in on from one server to another. The password is kept in memory until you close the application or start over, and is never saved."
	} else {
		s.accountDetail.Text = "An administrator on the old server. Used only to reach the old server, for every step. The password is kept in memory until you close the application or start over, and is never saved."
	}
	s.aCur.Disabled, s.aOther.Disabled, s.aCur.Dim = locked || remote, locked, remote
	s.user.Disabled, s.pass.Disabled = locked, locked
	s.aFields.Hidden = !s.aOther.On
	held := m.Account != "" && s.aOther.On && strings.EqualFold(strings.TrimSpace(s.user.Value), m.Account)
	s.pass.Placeholder = "Password"
	if held {
		s.pass.Placeholder = "Password (kept for this session)"
	}
	s.resetB.Hidden = !connected
	s.resetB.Disabled = locked
	s.parentRow.Hidden = d == nil || len(d.Shares) == 0
	s.parentB.Disabled = locked || len(chosen) == 0
	s.checkB.Disabled = locked || d == nil || len(chosen) == 0
	s.checkB.Text = "Check plan"
	if m.Prechecked && !dirty {
		s.checkB.Text = "Check plan again"
	}
	s.copyB.Disabled = locked || !m.CanCopy || dirty
	s.copyB.Text = "Copy now"
	if anySynced {
		s.copyB.Text = "Copy again"
	}
	switch {
	case dirty && d != nil:
		s.copyB.Tooltip = "Check the plan after changing it."
	case !m.CanCopy:
		s.copyB.Tooltip = "Check the plan, and fix any problem it finds, first."
	default:
		s.copyB.Tooltip = ""
	}
	s.cutB.Disabled = locked || !m.CanCutover || dirty
	s.cutB.Tooltip = ""
	if !m.CanCutover {
		s.cutB.Tooltip = "Copy every selected share at least once first."
	}
	s.syncAuto(m, locked, dirty)
	s.syncBw(m)
	s.stopB.Hidden = !(m.Running && mgCancelable[m.Action])
	s.stopB.Disabled = m.CancelRequested
	s.stopB.Text = "Stop"
	if m.CancelRequested {
		s.stopB.Text = "Stopping…"
	}
	s.openJobsB.Hidden = s.OpenJobs == nil || !(m.Running || anySynced || anyCreated || (m.EndedAtUnixMs > 0 && m.Source != ""))
	s.logsB.Disabled = m.WorkPath == ""
	s.after.Hidden = !anyCreated
	s.roB.Hidden, s.roB.Disabled = m.SourceReadOnly, locked
	s.roUndo.Hidden, s.roUndo.Disabled = !m.SourceReadOnly, locked
	s.dfsB.Disabled, s.aliasCheck.Disabled = locked, locked
	s.aliasB.Hidden = !(m.Alias != nil && m.Alias.Possible && m.AliasAdded == "")
	s.aliasB.Disabled = locked
	s.syncSteps(m, d, dirty, anyCreated)
}

// syncAuto is syncMigrateAuto.
func (s *MoveShares) syncAuto(m *MgState, locked, dirty bool) {
	on, plan, anyCreated := m.AutoSyncMinutes > 0, len(m.Plan) > 0, false
	for _, p := range m.Plan {
		anyCreated = anyCreated || p.CreatedShare
	}
	s.autoRow.Hidden = !plan
	s.auto.Checked = on
	if on {
		s.autoMins.Value = strconv.Itoa(m.AutoSyncMinutes)
	}
	s.auto.Disabled = (locked && !m.Running) || s.busy || !plan || (dirty && !on)
	s.autoMins.Disabled = s.auto.Disabled
	text := ""
	switch {
	case on:
		text = m.AutoSyncWaiting
		if text == "" && m.NextAutoSyncMs > 0 {
			text = "Next copy about " + mgClock(m.NextAutoSyncMs, s.Now()) + ". "
		}
		here := s.computerName()
		if here == "" {
			here = "this computer"
		}
		text += "Runs while this application stays open on " + here + "."
	case anyCreated:
	case dirty:
		text = "Check the plan first."
	}
	s.autoNote.Text = text
	s.autoNote.Tone = ui.ToneMuted
	if on && m.AutoSyncWaiting != "" {
		s.autoNote.Tone = ui.ToneWarn
	}
}

// syncBw is syncMigrateBw.
func (s *MoveShares) syncBw(m *MgState) {
	s.bwRow.Hidden = len(m.Plan) == 0
	t := m.Throttle
	if !s.bwDirty {
		s.bwBiz.SetValue(strconv.Itoa(t.BusinessMbps))
		s.bwOff.SetValue(strconv.Itoa(t.LimitMbps))
		if t.BusinessStart != t.BusinessEnd {
			s.bwStart.Value, s.bwEnd.Value = strconv.Itoa(t.BusinessStart), strconv.Itoa(t.BusinessEnd)
		}
		if m.ThrottleNow > 0 {
			s.bwNote.Text = "Copies now run at about " + strconv.Itoa(m.ThrottleNow) + " Mbps (this limit or this computer's, whichever is lower). The final pass at cutover runs at full speed."
		} else {
			s.bwNote.Text = "No limit now. The final pass at cutover always runs at full speed."
		}
	}
	s.bwSave.Disabled = s.busy
}

// syncSteps is syncMigrateStepper: the milestone moves the step on once.
func (s *MoveShares) syncSteps(m *MgState, d *MgDiscovery, dirty, anyCreated bool) {
	mile := 0
	discovered := d != nil
	checked := m.Prechecked && m.CanCopy && !dirty
	copied := m.CanCutover && !dirty
	if discovered {
		mile = 1
	}
	if discovered && checked {
		mile = 2
	}
	if discovered && copied {
		mile = 3
	}
	if mile == 0 && s.lastMile > 0 {
		s.step = 0
	} else if mile > s.lastMile && !s.showAll {
		s.step = mile
	}
	s.lastMile = mile
	done := []bool{discovered, checked, copied, anyCreated}
	for i, st := range s.stepper.Steps {
		switch {
		case i == s.step:
			st.State = ui.StepCurrent
		case i > 0 && !discovered:
			st.State = ui.StepTodo
		case done[i]:
			st.State = ui.StepDone
		default:
			st.State = ui.StepOpen
		}
	}
	s.syncStepper()
}

func (s *MoveShares) goStep(i int) {
	if i < 0 || i >= len(s.panes) || (i > 0 && s.discovery() == nil) {
		return
	}
	s.step = i
	s.sync()
	s.relayout()
}

// syncStepper shows the current step (or all of them) and the footer.
func (s *MoveShares) syncStepper() {
	d := s.discovery()
	if d == nil && s.step > 0 {
		s.step = 0
	}
	for i, p := range s.panes {
		p.Hidden = !s.showAll && i != s.step
	}
	if s.showAll {
		s.viewB.Text = "Use guided setup"
	} else {
		s.viewB.Text = "Show all steps"
	}
	s.back.Hidden = s.showAll || s.step == 0
	last := len(s.panes) - 1
	s.next.Hidden = s.showAll || s.step >= last
	s.next.Disabled = d == nil
	if s.step < last {
		s.next.Text = "Next: " + mgStepNames[s.step+1]
	}
	m := s.mig()
	cut := false
	for _, p := range m.Plan {
		cut = cut || p.CreatedShare
	}
	switch {
	case s.showAll:
		s.why.Text = "All four steps are open on one page."
	case s.step == 0 && d == nil:
		s.why.Text = "Type the old server name and select Connect to continue."
	case s.step == 1 && !(m.Prechecked && m.CanCopy && !s.planDirty()):
		s.why.Text = "Choose shares and select Check plan before copying."
	case s.step == 2 && !(m.CanCutover && !s.planDirty()):
		s.why.Text = "Run Copy now at least once before cutting over."
	case s.step == 3 && !cut:
		s.why.Text = "Ask users to stop using the old shares, then select Cut over."
	case s.step == 3:
		s.why.Text = "Cutover finished. Optional after-cutover steps are listed above."
	default:
		s.why.Text = ""
	}
}
