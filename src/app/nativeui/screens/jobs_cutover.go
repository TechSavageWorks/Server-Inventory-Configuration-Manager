package screens

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// cutWave is one line of the Cut over form's preview (asCutTimes).
type cutWave struct {
	Wave  int
	Names []string
	At    time.Time
}

// CutTimes is asCutTimes: the rows the cutover applies to grouped by wave,
// each wave starting stagger minutes after the one before.
func CutTimes(rows []JobRow, start time.Time, staggerMinutes int) []cutWave {
	names := map[int][]string{}
	var waves []int
	for _, r := range rows {
		if _, ok := names[r.Wave]; !ok {
			waves = append(waves, r.Wave)
		}
		names[r.Wave] = append(names[r.Wave], r.Name)
	}
	sort.Ints(waves)
	out := make([]cutWave, len(waves))
	for i, w := range waves {
		out[i] = cutWave{w, names[w], start.Add(time.Duration(i*staggerMinutes) * time.Minute)}
	}
	return out
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// parseLocal reads a time typed as 2026-12-22 6:00 PM (or 18:00), or in the
// order the empty box shows: 12/22/2026 6:00 PM.
func parseLocal(s string, loc *time.Location) (time.Time, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", " "))
	s = strings.Join(strings.Fields(s), " ")
	for _, layout := range []string{"2006-01-02 3:04 PM", "2006-01-02 3:04PM", "2006-01-02 15:04", "2006-01-02T15:04", "1/2/2006 3:04 PM", "1/2/2006 3:04PM", "1/2/2006 15:04"} {
		if t, err := time.ParseInLocation(layout, strings.ToUpper(s), loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// openCutover is #asFormCutover as a right-side drawer (rule 330): when,
// the gap between waves, the preview of each wave and a tick-box
// confirmation (rule 55); it posts {action:"cutover", keys, staggerMinutes,
// confirm, at} as asRun does.
func (j *Jobs) openCutover(x *ui.Ctx, rows []JobRow) {
	if len(rows) == 0 {
		return
	}
	n := len(rows)
	// off is what the window says about the plan VMs besides what it does
	// (rules 568 and 590).
	var off []string
	net := formHelp("")
	net.Hidden = true
	sync, closed := func() {}, false
	var planVMs []string
	for _, r := range rows {
		if r.Kind == "plan" {
			planVMs = append(planVMs, r.VM)
		}
	}
	if len(planVMs) > 0 {
		readCutNotes(j.api, j.onUI, planVMs, func() bool { return !closed }, func(t []string) { off = t; sync() })
	}
	when := ui.NewSelect([]ui.Option{{Value: "now", Text: "Now"}, {Value: "at", Text: "At a time I choose"}}, "now", nil)
	at := asWhen(ui.NewTextField("", nil))
	at.Label = "First wave at (this computer's time)"
	stagger := ui.NewSelect([]ui.Option{{Value: "0", Text: "None: all at once"}, {Value: "15", Text: "15 minutes"}, {Value: "30", Text: "30 minutes"}, {Value: "60", Text: "1 hour"}, {Value: "120", Text: "2 hours"}, {Value: "240", Text: "4 hours"}, {Value: "1440", Text: "1 day"}}, "60", nil)
	when.PageLook, stagger.PageLook = true, true
	at.Search, at.Height = false, 28
	preview := ui.VBox(4)
	tick := typedAs(ui.NewConfirmTick(fmt.Sprintf("I understand %s will be cut over", plural(n, "server")), nil), strconv.Itoa(n), countLabel(n, "servers"))
	help := ui.Text("Agent replication: the services you listed stop, a final round copies the last changes and the server shuts down if the job says so; a failure restarts the services and replication carries on. Migration plans: Windows or Linux in the VM is shut down cleanly, never by force, a final verified copy runs and the Hyper-V VM is created; a VM whose final copy fails is never created. Test first.", 12, ui.WeightNormal, ui.ToneMuted)
	help.Wrap = true
	status := ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	field := func(label string, w ui.Widget) ui.Widget {
		return ui.VBox(4, ui.Text(label, 12, ui.WeightSemibold, ui.ToneText), w)
	}
	atField := field("First wave at (this computer's time)", at)
	body := ui.VBox(12, help, ui.HBox(12, field("When", when), atField, field("Gap between waves", stagger)), preview, net)
	run := ui.PrimaryButton("Cut over now", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Cut over the selected servers", body, run, cancel).Center(520).KeepConfirm(tick, status)
	d.OnClose = func() { closed = true }
	var closeFn func()
	start := func() (time.Time, bool) {
		if when.Value == "at" {
			return parseLocal(at.Value, j.Now().Location())
		}
		return j.Now(), true
	}
	sync = func() {
		isAt := when.Value == "at"
		atField.Base().Hidden = !isAt
		preview.Children = nil
		t, ok := start()
		mins, _ := strconv.Atoi(stagger.Value)
		if ok {
			for i, g := range CutTimes(rows, t, mins) {
				name := "No wave"
				if g.Wave != 0 {
					name = fmt.Sprintf("Wave %d", g.Wave)
				}
				when := "now"
				if i > 0 || isAt {
					when = "at " + FmtWhen(g.At.UTC().Format(time.RFC3339), j.Now(), false)
				}
				who, n := strings.Join(g.Names, ", "), len(g.Names)
				if n > 12 {
					who = strings.Join(g.Names[:12], ", ") + fmt.Sprintf(" and %d more", n-12)
				}
				line := ui.Text(fmt.Sprintf("%s: %s %s: %s", name, plural(n, "server"), when, who), 12, ui.WeightNormal, ui.ToneText)
				line.Wrap = true
				preview.Children = append(preview.Children, line)
			}
		}
		net.Text = strings.Join(cutParas(append(off[:len(off):len(off)], pausedRowsText(rows, isAt, mins)...)...), " ")
		net.Hidden = net.Text == ""
		run.Text = "Cut over now"
		if isAt {
			run.Text = "Schedule cutover"
		}
		run.Disabled = j.busy || !tick.Checked
		if isAt && !ok && strings.TrimSpace(at.Value) != "" {
			status.Text = "Type the date and time like 12/22/2026 6:00 PM."
		} else if !strings.HasPrefix(status.Text, "The cutover") {
			status.Text = ""
		}
		if j.Relayout != nil {
			j.Relayout()
		}
	}
	when.OnChange = func(string) { sync() }
	stagger.OnChange = func(string) { sync() }
	at.OnChange = func(string) { sync() }
	tick.OnChange = func(bool) { sync() }
	cancel.OnClick = func() { closeFn() }
	var send func(map[string]any)
	run.OnClick = func() {
		t, ok := start()
		if !tick.Checked {
			return
		}
		if !ok {
			status.Text = "Choose the date and time of the first wave."
			if j.Relayout != nil {
				j.Relayout()
			}
			return
		}
		mins, _ := strconv.Atoi(stagger.Value)
		from, button := ", starting now", run.Text
		if when.Value == "at" {
			from = ", starting at " + FmtWhen(t.UTC().Format(time.RFC3339), j.Now(), false)
		}
		body := map[string]any{"action": "cutover", "keys": keysOf(rows), "staggerMinutes": mins, "confirm": strconv.Itoa(n)}
		if when.Value == "at" {
			body["at"] = t.UTC().Format(time.RFC3339)
		}
		cfmAsk(x, "Cut over "+plural(n, "server"), cutParas("Each server is cut over through its own job or plan, wave by wave"+from+". Replication jobs stop the listed services and send a last verified round; plan VMs are shut down and created on Hyper-V.", net.Text, cfmNames(rowNames(rows))), button, func() { send(body) })
	}
	send = func(body map[string]any) {
		j.busy = true
		run.Disabled = true
		status.Text = ""
		d.SetStatus("Starting…")
		go func() {
			ctx, cancelCtx := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancelCtx()
			err := j.api.Post(ctx, "/api/servers", body, nil)
			done := func() {
				j.busy = false
				d.SetStatus("")
				if err != nil {
					status.Text = "The cutover did not start: " + err.Error()
					sync()
					return
				}
				closeFn()
				j.bulkStarted("cutover", keysOf(rows))
			}
			if j.Post != nil {
				j.Post(done)
			} else {
				done()
			}
			j.load()
		}()
	}
	sync()
	closeFn = d.Open(x)
}

// pausedRowsText names the ticked plan VMs that are paused: those that Cut
// over now resumes by itself, and those that a set time does not start
// (asCutNotes, rules 581 and 654). A later wave starts at a set time.
func pausedRowsText(rows []JobRow, at bool, gap int) []string {
	if len(rows) == 0 {
		return nil
	}
	first := rows[0].Wave
	for _, r := range rows {
		if r.Wave < first {
			first = r.Wave
		}
	}
	var now, later []string
	for _, r := range rows {
		switch {
		case r.Kind != "plan" || r.State != "paused":
		case at || gap > 0 && r.Wave > first:
			later = append(later, r.Name)
		default:
			now = append(now, r.Name)
		}
	}
	var out []string
	if len(now) > 0 {
		out = append(out, "Paused: "+sixNames(now)+". Cut over now resumes "+themOrIt(len(now))+" by itself.")
	}
	if len(later) > 0 {
		out = append(out, "Paused: "+sixNames(later)+". A cutover at a set time does not start until you press Resume.")
	}
	return out
}

func themOrIt(n int) string {
	if n > 1 {
		return "them"
	}
	return "it"
}

func keysOf(rows []JobRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Key
	}
	return out
}
