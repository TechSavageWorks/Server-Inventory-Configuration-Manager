package screens

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The Now column (asRowState): a running step stacked as its label, a thin
// bar and the percentage, speed and time left (dpStack); else a status
// chip when the row has no step strip, and a few words colored by how much
// they need you (asRowHint, asReadyHint).

// Step is mpLivePhase's answer for a row's running copy round.
type Step struct {
	Text, Short string
	// Sub, when set, is the small line under the bar as it is (the role
	// checks' try count, rcRowProgress).
	Sub          string
	Pct          int
	Busy, Verify bool
	Own          bool
	Bits         []string
}

func num(m map[string]any, k string) float64 {
	v, _ := m[k].(float64)
	return v
}

// BytesShort is formatBytesShort.
func BytesShort(v float64) string {
	units := []string{"bytes", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%d %s", int(math.Round(v)), units[i])
	case v >= 100:
		return fixed(v, 0) + " " + units[i]
	}
	return fixed(v, 1) + " " + units[i]
}

// XferDuration is xferDuration.
func XferDuration(sec float64) string {
	s := int(math.Round(sec))
	if s <= 0 {
		return ""
	}
	if s < 60 {
		return "under a minute"
	}
	m := int(math.Round(float64(s) / 60))
	if m < 60 {
		return fmt.Sprintf("about %d min", m)
	}
	h := m / 60
	m %= 60
	if m > 0 {
		return fmt.Sprintf("about %d h %d min", h, m)
	}
	return fmt.Sprintf("about %d h", h)
}

// mpDuration is the page's mpDuration.
func mpDuration(sec float64) string {
	s := int(math.Round(sec))
	if s < 60 {
		return fmt.Sprintf("%d s", s)
	}
	if s < 3600 {
		return fmt.Sprintf("%d min", int(math.Round(float64(s)/60)))
	}
	m := int(math.Round(float64(s%3600) / 60))
	if m > 0 {
		return fmt.Sprintf("%d h %d min", s/3600, m)
	}
	return fmt.Sprintf("%d h", s/3600)
}

// verifyBits is the page's verifyBits.
func verifyBits(done, total, rate, left float64) []string {
	var b []string
	if total > 0 {
		b = append(b, BytesShort(done)+" of "+BytesShort(total)+" checked")
	} else {
		b = append(b, "Reading the new disks back to check every block")
	}
	if rate > 0 {
		b = append(b, BytesShort(rate)+"/s")
	} else {
		b = append(b, "measuring speed")
	}
	if left > 0 {
		b = append(b, XferDuration(left)+" left")
	}
	return b
}

// LiveStep is asLiveStep for a row with a live round (mpLivePhase). Rows
// without one have no step here; a plan VM's other work (rowWork) comes
// with the Migration plans screen.
func LiveStep(r JobRow) *Step {
	l, ok := r.Live.(map[string]any)
	if !ok {
		return nil
	}
	ph, _ := l["phase"].(string)
	if ph == "" {
		ph = "copy"
	}
	cut, _ := l["cutover"].(bool)
	st := &Step{Pct: int(num(l, "percent"))}
	switch ph {
	case "shutdown":
		st.Text, st.Pct, st.Busy = "Cutting over: shutting the guest down", 0, true
	case "checks":
		// The old server still runs in these two (rule 608).
		st.Text, st.Pct, st.Busy = "Cutting over: checking first", 0, true
	case "sync":
		st.Text = fmt.Sprintf("Cutting over: copying the changes first %d%%", st.Pct)
		st.Bits = append(st.Bits, "The old VM is not touched yet")
		if v := num(l, "bytesPerSecond"); v > 0 {
			st.Bits = append(st.Bits, BytesShort(v)+"/s")
		}
		if v := num(l, "secondsLeft"); v > 0 {
			st.Bits = append(st.Bits, mpDuration(v)+" left")
		}
	case "script":
		st.Text, st.Pct, st.Busy = "Cutting over: running your script before cutover", 0, true
	case "verify":
		st.Pct = int(num(l, "verifyPercent"))
		st.Text = fmt.Sprintf("Cutting over: verifying the copy %d%%", st.Pct)
		st.Bits = verifyBits(num(l, "verifyBytes"), num(l, "verifyTotalBytes"), num(l, "verifyBytesPerSecond"), num(l, "verifySecondsLeft"))
		st.Verify = true
	case "create":
		st.Text, st.Pct, st.Busy = "Cutting over: creating the new VM", 100, true
		st.Bits = append(st.Bits, "Final copy verified")
	case "snapshot", "cleanup":
		sp := -1.0
		if v, ok := l["stagePercent"].(float64); ok {
			sp = v
		}
		st.Busy = sp < 0
		st.Pct = int(math.Max(0, sp))
		pre := ""
		if cut {
			pre = "Cutting over: "
		}
		what := "taking the replication snapshot"
		if ph == "cleanup" {
			what = "removing the replication snapshot"
		}
		st.Text = pre + what
		if sp >= 0 {
			st.Text += fmt.Sprintf(" %d%%", int(sp))
			st.Bits = append(st.Bits, "As vSphere reports it")
		} else {
			st.Bits = append(st.Bits, "Waiting for vSphere to report how far it is")
		}
		if ph == "cleanup" {
			st.Bits = append(st.Bits, "vSphere merges what changed during the copy into the disks")
		}
	default:
		word := "Seeding"
		if cut {
			word = "Cutting over: final copy"
		} else if r.Seeded {
			word = "Syncing"
		}
		st.Text = fmt.Sprintf("%s %d%%", word, st.Pct)
		st.Bits = append(st.Bits, BytesShort(num(l, "bytesRead"))+" read")
		if v := num(l, "bytesPerSecond"); v > 0 {
			st.Bits = append(st.Bits, BytesShort(v)+"/s")
		}
		if v := num(l, "secondsLeft"); v > 0 {
			st.Bits = append(st.Bits, mpDuration(v)+" left")
		}
	}
	if e := num(l, "elapsed"); ph != "copy" && e > 0 {
		st.Bits = append(st.Bits, mpDuration(e)+" so far")
	}
	st.Short = map[string]string{"checks": "Checking first", "sync": "Syncing first", "script": "Running script", "shutdown": "Shutting down", "verify": "Verifying", "create": "Creating VM", "snapshot": "Snapshot", "cleanup": "Removing snapshot"}[ph]
	if st.Short == "" {
		switch {
		case cut:
			st.Short = "Final copy"
		case r.Seeded:
			st.Short = "Syncing"
		default:
			st.Short = "Seeding"
		}
	}
	if stop, _ := l["stopping"].(string); stop != "" && !cut {
		why := "Pausing"
		if stop == "install" {
			why = "Stopping for the update"
		}
		st.Text = why + ": stopping the copy safely. It carries on from where it stopped when resumed."
		st.Short, st.Busy = why+"…", true
	}
	st.Own = ph == "checks" || ph == "script" || ph == "shutdown" || ph == "snapshot" || ph == "cleanup" || ph == "create"
	return st
}

// NowCell is what the Now cell shows.
type NowCell struct {
	// Stack: a running step (Top over a bar over Sub).
	Stack           bool
	Top, Sub, Title string
	Pct             int
	Busy, Verify    bool
	Danger          bool
	// Chip is the status chip of a row without a step strip.
	Chip     string
	ChipTone ui.ChipTone
	// Hint is a few words; Tone is "", "good", "warn" or "bad".
	Hint, Tone, HintTitle string
}

// hasTrack is rowTrack's states: rows with a step strip.
var hasTrack = map[string]bool{"seeding": true, "behind": true, "insync": true, "syncing": true, "paused": true, "testing": true, "cuttingover": true, "cutover": true, "rolledback": true, "failed": true}

// StateTone is asStateClass.
var StateTone = map[string]ui.ChipTone{"rolledback": ui.ChipWarning, "insync": ui.ChipGood, "syncing": ui.ChipActive, "cutover": ui.ChipGood, "seeding": ui.ChipActive, "cuttingover": ui.ChipActive, "behind": ui.ChipWarning, "testing": ui.ChipWarning, "unreachable": ui.ChipWarning, "failed": ui.ChipDanger}

var pctOnly = regexp.MustCompile(`^(Verifying\s+)?\d+%$`)

var pctEnd = regexp.MustCompile(`\s+\d+%$`)

// pctParts is dpPctParts: the percentage, speed and time left stay.
func pctParts(parts []string, pct int) []string {
	var keep []string
	for _, p := range parts {
		if pctOnly.MatchString(p) {
			continue
		}
		if (strings.HasSuffix(p, " left") || strings.HasSuffix(p, "/s")) && len(keep) < 3 {
			keep = append(keep, p)
		}
	}
	if pct >= 0 {
		keep = append([]string{fmt.Sprintf("%d%%", pct)}, keep...)
	}
	return keep
}

// RowHint is asRowHint for the rows this screen has (plan-only cases come
// with the Migration plans screen).
func RowHint(r JobRow) (text, tone string) {
	switch {
	case halfRow(r) && r.rollsNow:
		return "Rolling back", "warn"
	case halfRow(r):
		return bothOffText, "bad"
	case r.mayBeDown:
		return "Server may be down", "bad"
	case r.RolledBack != nil && r.Kind == "plan":
		return rbOldHint(r.RolledBack)
	case r.Placement != nil && r.Kind == "plan" && r.Placement.Chosen == "":
		return noRoomText(r.Paused), "bad"
	case r.Down != nil && r.Kind == "plan":
		return downHint(r.Down)
	case r.CutoverBlocked != "":
		return "Cutover overdue", "warn"
	case r.CutoverMissed != "":
		if strings.HasPrefix(r.CutoverMissed, "The cutover of ") && strings.Contains(r.CutoverMissed, " stopped before ") {
			return "Cutover stopped", "warn"
		}
		if strings.Contains(r.CutoverMissed, " started and then stopped: ") {
			return "Scheduled cutover stopped", "warn"
		}
		return "Scheduled cutover not started", "warn"
	case r.Check != "":
		return r.Check, "warn"
	case r.StillOn && r.BackOn:
		return backOnText, "bad"
	case r.StillOn:
		return stillOnText, "bad"
	case r.RestartReady:
		return restartReady, "warn"
	case r.CopiesEnded:
		return "Drive copies stopped", "warn"
	case r.PasswordFor != "":
		return "Password needed", "warn"
	case r.Attention != "" && r.State != "failed":
		return "Needs attention", "warn"
	case r.Reason != "" && (r.State == "failed" || r.State == "unreachable"):
		if r.State == "unreachable" {
			return "Not answering", "bad"
		}
		if cutNotStarted(r.Reason) {
			return "Cutover did not start", "bad"
		}
		if r.StateText == cutStoppedText {
			return cutStoppedText, "bad"
		}
		return "Failed", "bad"
	case r.Reason != "":
		t := r.StateText
		if t == "" {
			t = "See details"
		}
		if r.State == "behind" || r.State == "paused" {
			return t, "warn"
		}
		return t, ""
	}
	return "", ""
}

// needTitle is the tooltip of a hint that needs you.
func needTitle(r JobRow) string {
	if r.CutoverMissed != "" {
		return r.CutoverMissed
	}
	return r.Reason
}

// tip is the title of the cell's words: the whole step with its figures,
// or the sentence behind a short hint.
func (n NowCell) tip() string {
	hint := n.HintTitle
	if hint == "" {
		hint = n.Hint
	}
	if !n.Stack {
		return hint
	}
	t := n.Title
	if hint != "" {
		t += "\n" + hint
	}
	return t
}

// ReadyHint is asReadyHint: a job's shared cutover readiness (rule 260).
func ReadyHint(r JobRow) (text, tone, title string) {
	x := r.Readiness
	if r.Kind != "job" || r.State == "cutover" || x == nil || x.Decision == "done" {
		return "", "", ""
	}
	text = map[string]string{"ready": "Ready to cut over", "review": "Cutover needs review", "blocked": "Cutover blocked"}[x.Decision]
	tone = map[string]string{"ready": "good", "review": "warn", "blocked": "bad"}[x.Decision]
	title = x.Summary
	if x.Fix != "" {
		title = strings.TrimSpace(title + " To fix: " + x.Fix)
	}
	return
}

// Now works out the Now cell for a row.
func Now(r JobRow) NowCell {
	var n NowCell
	track := hasTrack[r.State]
	step := LiveStep(r)
	if step == nil && r.Work != nil {
		// A plan VM's own work (rowWork) shows whatever the row's state.
		w := r.Work
		n.Stack, n.Top, n.Pct, n.Busy, n.Verify = true, w.Short, w.Pct, w.Busy, w.Verify
		pct := w.Pct
		if w.Busy {
			pct = -1
		}
		keep := pctParts(w.Bits, pct)
		n.Sub = strings.Join(keep, " · ")
		if len(keep) == 0 && w.Busy {
			n.Sub = "Working…"
		}
		if w.Sub != "" {
			n.Sub = w.Sub
		}
		n.Title = w.Text
		return n
	}
	if (step != nil || r.Percent >= 0) && r.State != "failed" {
		n.Stack = true
		own := step != nil && step.Own
		vf := false
		var bits []string
		switch {
		case own:
			n.Pct, bits = step.Pct, step.Bits
		default:
			n.Pct = int(math.Max(0, math.Min(100, float64(r.Percent))))
		}
		if !own {
			switch {
			case r.Phase == "verify":
				vf = true
				bits = verifyBits(float64(r.BytesRead), float64(r.BytesTotal), float64(r.BytesPerSecond), float64(r.SecondsLeft))
			case step != nil:
				bits = step.Bits
			default:
				if v := r.speed(); v > 0 {
					bits = append(bits, BytesShort(v)+"/s")
				} else {
					bits = append(bits, "measuring speed")
				}
				if r.Kind == "job" && r.BytesTotal > 0 {
					bits = append(bits, BytesShort(float64(r.BytesRead))+" of "+BytesShort(float64(r.BytesTotal)))
				}
				if r.SecondsLeft > 0 {
					bits = append(bits, XferDuration(float64(r.SecondsLeft))+" left")
				}
			}
		}
		switch {
		case step != nil:
			n.Top = step.Short
			if n.Top == "" {
				n.Top = strings.TrimSpace(pctEnd.ReplaceAllString(step.Text, ""))
			}
		case vf:
			n.Top = "Verifying"
		case r.StateText != "":
			n.Top = r.StateText
		default:
			n.Top = "Working"
		}
		n.Busy = (own && step.Busy) || (!own && r.Percent < 0)
		n.Verify = vf || (step != nil && step.Verify)
		pct := n.Pct
		if n.Busy {
			pct = -1
		}
		keep := pctParts(bits, pct)
		n.Sub = strings.Join(keep, " · ")
		if len(keep) == 0 && n.Busy {
			n.Sub = "Working…"
		}
		n.Title = n.Top
		if step != nil {
			n.Title = step.Text
		}
		if len(bits) > 0 {
			n.Title += " · " + strings.Join(bits, " · ")
		}
		if r.CopiesEnded || r.PasswordFor != "" || r.CutoverMissed != "" {
			// A running round never hides what a cutover needs (rule 381).
			n.Hint, n.Tone = RowHint(r)
			n.HintTitle = needTitle(r)
			if n.HintTitle == "" {
				n.HintTitle = n.Hint
			}
		}
		return n
	}
	if !track {
		n.Chip, n.ChipTone = r.StateText, rowTone(r, StateTone)
	}
	n.Hint, n.Tone = RowHint(r)
	if r.CopiesEnded || r.PasswordFor != "" || r.CutoverMissed != "" || r.RestartReady || r.StillOn {
		n.HintTitle = needTitle(r)
	}
	if r.PlanHint != "" && (r.PlanTone != "" || n.Tone == "") {
		n.Hint, n.Tone, n.HintTitle = r.PlanHint, r.PlanTone, r.PlanTitle
	}
	if !track && n.Hint == r.StateText {
		n.Hint = ""
	}
	if n.Hint == "" {
		n.Hint, n.Tone, n.HintTitle = ReadyHint(r)
	}
	if n.Hint == "" && track && r.StateText != "" {
		n.Hint, n.Tone = r.StateText, ""
	}
	if n.HintTitle == "" {
		n.HintTitle = n.Hint
	}
	return n
}

// Hint colors (.dp-hint and its tones).
var (
	hintInk  = ui.Hex("#52647c")
	hintBad  = ui.Hex("#9b2c22")
	hintWarn = ui.Hex("#8a5a00")
	hintGood = ui.Hex("#1f6a3a")
	stackTop = ui.Hex("#1b2942")
	barTrack = ui.Hex("#e6ebf2")
	barFill  = ui.Hex("#2563eb")
	barCheck = ui.Hex("#0f7f74")
	barBad   = ui.Hex("#c2413a")
	barWarn  = ui.Hex("#d08a14")
)

// paintStack draws a running step in one row (dpStack): its label, a thin
// bar and what is left under it.
func paintStack(x *ui.Ctx, c ui.Canvas, n NowCell, tone string, cell ui.Rect) {
	t, fs := x.Theme, math.Max(10.5, 12*x.Fz())
	small := t.SansFont(10.5, ui.WeightNormal)
	top := t.SansFont(math.Max(10.5, 11.5*x.Fz()), ui.WeightSemibold)
	w := c.MeasureText(top, n.Top).W
	w = math.Max(w, c.MeasureText(small, n.Sub).W)
	w = math.Min(cell.W, math.Max(w, stackLeast(x)))
	f := t.SansFont(fs, ui.WeightNormal)
	if n.Hint != "" {
		w = math.Min(w, math.Max(60, cell.W-c.MeasureText(f, n.Hint).W-8))
		at := cell.X + w + 8
		ui.TextCentered(c, f, t.Themed(hintWarn, ui.TwinText), at, cell, ui.TextFits(c, f, n.Hint, math.Max(0, cell.Right()-at)))
	}
	const lh = 12.075 // 10.5 px at line-height 1.15
	h := lh*2 + 4 + 4
	y := cell.Y + (cell.H-h)/2
	ui.TextCentered(c, top, t.Themed(stackTop, ui.TwinText), cell.X, ui.Rect{X: cell.X, Y: y, W: w, H: lh}, ui.TextFits(c, top, n.Top, w))
	bar := ui.Rect{X: cell.X, Y: y + lh + 2, W: w, H: 4}
	c.FillRoundRect(bar, 2, t.Themed(barTrack, ui.TwinFill))
	fill := barFill
	switch {
	case n.Verify:
		fill = barCheck
	case tone == "danger":
		fill = barBad
	case tone == "warning":
		fill = barWarn
	}
	if n.Busy {
		// The page's bar without animation: a piece of it would read as 30%.
		c.FillRoundRect(bar, 2, fill.WithAlpha(0.55))
	} else if n.Pct > 0 {
		c.FillRoundRect(ui.Rect{X: bar.X, Y: bar.Y, W: bar.W * float64(n.Pct) / 100, H: 4}, 2, fill)
	}
	ui.TextCentered(c, small, t.Themed(hintInk, ui.TwinText), cell.X, ui.Rect{X: cell.X, Y: bar.Bottom() + 2, W: w, H: lh}, ui.TextFits(c, small, n.Sub, w))
}

// stackLeast is the least width of a progress stack: clamp(90px, 8vw, 150px).
func stackLeast(x *ui.Ctx) float64 { return math.Max(90, math.Min(150, 0.08*x.ViewW())) }

// nowW is the width the whole Now cell takes.
func nowW(x *ui.Ctx, r JobRow, fix string) float64 {
	t, n, w := x.Theme, Now(r), 0.0
	hint := t.SansFont(math.Max(10.5, 12*x.Fz()), ui.WeightNormal)
	if n.Stack {
		w = math.Max(x.Measure(t.SansFont(math.Max(10.5, 11.5*x.Fz()), ui.WeightSemibold), n.Top).W,
			x.Measure(t.SansFont(10.5, ui.WeightNormal), n.Sub).W)
		w = math.Max(w, stackLeast(x))
	} else if n.Chip != "" {
		w = ui.NewChip(n.Chip, n.ChipTone).Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W
	}
	if n.Hint == "" {
		return w
	}
	if w > 0 {
		w += 8
	}
	w += x.Measure(hint, n.Hint).W
	if !n.Stack && fix != "" && (n.Tone == "bad" || n.Tone == "warn") {
		w += 8 + fixW(x, fix)
	}
	return w
}

// paintNow draws the Now cell (rule 245: progress shows in the row).
func paintNow(x *ui.Ctx, c ui.Canvas, r JobRow, cell ui.Rect, fix string) (ui.Rect, bool) {
	t := x.Theme
	n := Now(r)
	fs := math.Max(10.5, 12*x.Fz())
	if n.Stack {
		tone := ""
		if r.State == "failed" {
			tone = "danger"
		}
		paintStack(x, c, n, tone, cell)
		return ui.Rect{}, false
	}
	xx := cell.X
	if n.Chip != "" {
		ch := ui.NewChip(n.Chip, n.ChipTone)
		sz := ch.Measure(x, ui.Size{W: cell.W, H: cell.H})
		ch.Layout(x, ui.Rect{X: xx, Y: cell.Y + (cell.H-sz.H)/2, W: math.Min(sz.W, cell.W), H: sz.H})
		ch.Paint(x, c)
		xx += sz.W + 8
	}
	if n.Hint != "" && xx < cell.Right() {
		col := hintInk
		switch n.Tone {
		case "bad":
			col = hintBad
		case "warn":
			col = hintWarn
		case "good":
			col = hintGood
		}
		f := t.SansFont(fs, ui.WeightNormal)
		room := cell.Right() - xx
		withFix := fix != "" && (n.Tone == "bad" || n.Tone == "warn")
		if withFix {
			// The button is whole: the words give way for it (rule 702).
			room = math.Min(room, math.Max(48, room-8-fixW(x, fix)))
		}
		s := ui.TextFits(c, f, n.Hint, math.Max(0, room))
		ui.TextCentered(c, f, t.Themed(col, ui.TwinText), xx, cell, s)
		if withFix {
			// Only a column too narrow for both cuts the button's edge off.
			at := xx + c.MeasureText(f, s).W + 8
			if cell.Right()-at < 24 {
				return ui.Rect{}, false
			}
			wide := cell
			wide.W = math.Max(cell.W, at+fixW(x, fix)-cell.X)
			c.PushClip(cell)
			b := paintFix(x, c, fix, at, wide)
			c.PopClip()
			b.W = math.Min(b.W, cell.Right()-b.X)
			return b, true
		}
	}
	return ui.Rect{}, false
}

// nowText is the Now cell's words, for sorting and the accessible name.
func nowText(r JobRow) string {
	n := Now(r)
	if n.Stack {
		return strings.TrimSpace(strings.TrimSpace(n.Top+" "+n.Sub) + " " + n.Hint)
	}
	return strings.TrimSpace(n.Chip + " " + n.Hint)
}

// ViaText is mpViaText: how the last round read the disks, and whether
// that is good (changed blocks) or worth a look (a full read).
func ViaText(via, mode string) (text, kind string) {
	switch {
	case strings.Contains(mode, "full"):
		return "Full read", "warning"
	case strings.Contains(mode, "seed"):
		return "First copy of the used data", ""
	case via == "vddk":
		return "Changed blocks through VDDK", "good"
	case via == "rct":
		return "Changed blocks through Hyper-V change tracking", "good"
	case via == "datastore":
		return "Changed blocks from the datastore", "good"
	case via == "export":
		return "Changed blocks, read through vSphere's export", "warning"
	case via == "file":
		return "Used data read in full, only changes written", "warning"
	case mode != "":
		if via != "" {
			return "Changed blocks (" + via + ")", ""
		}
		return "Changed blocks", ""
	}
	return "", ""
}

var (
	readGood = ui.Hex("#1d8a52")
	readWarn = ui.Hex("#b26b00")
)

// lastHint is the Last copy cell's second line: how far a recovery point
// was verified, or why its age can't be trusted.
func lastHint(r JobRow) (text string, warn bool) {
	rc := r.Recovery
	switch {
	case rc == nil || r.State == "cutover":
		return "", false
	case rc.ClockError:
		return "Check clocks", true
	case rc.Stale:
		return "Last known", true
	case rc.VerifiedAgeSeconds < 0:
		return "Verification unknown", false
	case rc.VerifiedCurrent:
		return "Verified " + rpAge(float64(rc.VerifiedAgeSeconds)) + " ago", false
	}
	return "Last verified " + rpAge(float64(rc.VerifiedAgeSeconds)) + " ago", false
}

// lastHalf is the warning above lastHint: a later copy is not finished.
func lastHalf(r JobRow) string {
	if r.State == "cutover" {
		return ""
	}
	return r.Recovery.halfHint()
}

// lastW is the width the whole Last copy cell takes.
func lastW(x *ui.Ctx, r JobRow, text string) float64 {
	f := x.Theme.MonoFont(12.5, ui.WeightNormal)
	hf := x.Theme.SansFont(10.5, ui.WeightNormal)
	w := x.Measure(f, text).W
	if r.LastRound != nil {
		if _, kind := ViaText(r.LastRound.Via, r.LastRound.Mode); kind != "" {
			w += 8 + x.Measure(x.Theme.MonoFont(12.5, ui.WeightBold), "✓").W
		}
	}
	if r.State != "cutover" && r.LimitMinutes > 0 && r.LagSeconds > int64(r.LimitMinutes)*60 {
		w += 4 + x.Measure(hf, asAge(float64(r.LagSeconds))+" old").W
	}
	if hint, _ := lastHint(r); hint != "" {
		w = math.Max(w, x.Measure(hf, hint).W)
	}
	if half := lastHalf(r); half != "" {
		w = math.Max(w, x.Measure(hf, half).W)
	}
	// A hair of room: at 150% the parts' widths round up one by one.
	return w + 3
}

// paintLast draws the Last copy cell: the time, then a check (changed
// blocks) or "!" (a full or slow read) as the page's .dp-read, the age of a
// copy past its limit, and lastHint under them.
func paintLast(x *ui.Ctx, c ui.Canvas, r JobRow, text string, cell ui.Rect) {
	t := x.Theme
	f := t.MonoFont(12.5, ui.WeightNormal)
	hf := t.SansFont(10.5, ui.WeightNormal)
	if hint, warn := lastHint(r); hint != "" {
		h1, h2 := c.MeasureText(f, "Ag").H-2, c.MeasureText(hf, hint).H
		half, extra := lastHalf(r), 0.0
		if half != "" {
			extra = halfLine
		}
		top, ink := cell.Y+(cell.H-h1-extra-h2)/2, hintInk
		if warn {
			ink = hintWarn
		}
		if half != "" {
			c.Text(hf, t.Themed(hintWarn, ui.TwinText), cell.X, top+h1, ui.TextFits(c, hf, half, cell.W))
		}
		c.Text(hf, t.Themed(ink, ui.TwinText), cell.X, top+h1+extra, ui.TextFits(c, hf, hint, cell.W))
		cell.Y, cell.H = top, h1
	}
	ui.TextCentered(c, f, t.Ink, cell.X, cell, ui.TextFits(c, f, text, cell.W))
	at := cell.X + c.MeasureText(f, text).W + 4
	if r.LastRound != nil {
		mark, col := "", readGood
		switch _, kind := ViaText(r.LastRound.Via, r.LastRound.Mode); kind {
		case "":
		case "good":
			mark = "✓"
		default:
			mark, col = "!", readWarn
		}
		if mark != "" && at < cell.Right() {
			bf := t.MonoFont(12.5, ui.WeightBold)
			ui.TextCentered(c, bf, t.Themed(col, ui.TwinText), at, cell, mark)
			at += c.MeasureText(bf, mark).W + 4
		}
	}
	if r.State != "cutover" && r.LimitMinutes > 0 && r.LagSeconds > int64(r.LimitMinutes)*60 && at < cell.Right() {
		ui.TextCentered(c, hf, t.Themed(hintWarn, ui.TwinText), at, cell, ui.TextFits(c, hf, asAge(float64(r.LagSeconds))+" old", cell.Right()-at))
	}
}
