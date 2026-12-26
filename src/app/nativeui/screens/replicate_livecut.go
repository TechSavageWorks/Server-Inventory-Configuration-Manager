package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The live cutover timeline (lcTimeline, rules 295, 296, 299, 303, 305,
// 306) and the card of a cutover that waits for a person (cfPauseCard), in
// the job pane under Cut over, and a source agent's own held cutover
// (renderRpHold). The view comes from the target that runs the cutover:
// this computer's GET /api/repl/volsync or the paired target's live info.

// LcView is lcView.
type LcView struct {
	Agent      string   `json:"agent"`
	Job        string   `json:"job"`
	Running    bool     `json:"running"`
	Done       bool     `json:"done"`
	Error      string   `json:"error"`
	Steps      []LcStep `json:"steps"`
	Started    string   `json:"started"`
	Finished   string   `json:"finished"`
	RolledBack string   `json:"rolledBack"`
	Paused     *CfPause `json:"paused"`
	// The runs before this one of a cutover that was continued (rule 405).
	EarlierSeconds float64 `json:"earlierSeconds"`
	EarlierRuns    int     `json:"earlierRuns"`
	// HeardAt: the end was only heard of afterwards (rule 446). DownSince:
	// the old server's services stopped then (rule 437). StopAsked: the
	// target was told to stop, so it never restarts (rule 447).
	HeardAt   string `json:"heardAt"`
	DownSince string `json:"downSince"`
	StopAsked string `json:"stopAsked"`
	// Armed: the next start of the target is the moved server's.
	Armed bool `json:"armed"`
}

// LcStep is lcStep.
type LcStep struct {
	ID              string        `json:"id"`
	Title           string        `json:"title"`
	State           string        `json:"state"`
	Detail          string        `json:"detail"`
	StartedAt       string        `json:"startedAt"`
	FinishedAt      string        `json:"finishedAt"`
	DurationSeconds float64       `json:"durationSeconds"`
	Drives          []LcDrive     `json:"drives"`
	About           string        `json:"about"`
	Checks          []LcCheck     `json:"checks"`
	Stages          []LcStageItem `json:"stages"`
	Stage           *LcStage      `json:"stage"`
	Warnings        *struct {
		Count int      `json:"count"`
		Items []string `json:"items"`
	} `json:"warnings"`
	Reused []struct {
		Check  string `json:"check"`
		Label  string `json:"label"`
		At     string `json:"at"`
		Reused bool   `json:"reused"`
		Why    string `json:"why"`
	} `json:"reused"`
}

// LcDrive is lcDrive: one drive of the final copy.
type LcDrive struct {
	Letter           string `json:"letter"`
	Method           string `json:"method"`
	Reason           string `json:"reason"`
	State            string `json:"state"`
	FilesChecked     int64  `json:"filesChecked"`
	FilesTotal       int64  `json:"filesTotal"`
	FilesChanged     int64  `json:"filesChanged"`
	FilesCopied      int64  `json:"filesCopied"`
	BytesDone        int64  `json:"bytesDone"`
	BytesTotal       int64  `json:"bytesTotal"`
	RateBps          int64  `json:"rateBps"`
	EtaSec           int64  `json:"etaSec"`
	Error            string `json:"error"`
	Kept             bool   `json:"kept"`
	CopiedAt         string `json:"copiedAt"`
	Again            string `json:"again"`
	Permissions      string `json:"permissions"`
	PermissionsState string `json:"permissionsState"`
}

// LcCheck is lcCheck.
type LcCheck struct {
	ID     string `json:"id"`
	Letter string `json:"letter"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Kept   bool   `json:"kept"`
}

// LcStageItem is lcStageItem.
type LcStageItem struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	State string `json:"state"`
}

// LcStage is lcStage: the running step's part.
type LcStage struct {
	Name       string        `json:"name"`
	Label      string        `json:"label"`
	Detail     string        `json:"detail"`
	Done       int64         `json:"done"`
	Total      int64         `json:"total"`
	Unit       string        `json:"unit"`
	RatePerSec float64       `json:"ratePerSec"`
	EtaSec     int64         `json:"etaSec"`
	StartedAt  string        `json:"startedAt"`
	Items      []LcStageItem `json:"items"`
}

// CfPause is cutPause: a part that waits for a person.
type CfPause struct {
	Step        string      `json:"step"`
	Part        string      `json:"part"`
	Title       string      `json:"title"`
	Summary     string      `json:"summary"`
	Findings    []CfFinding `json:"findings"`
	CanContinue bool        `json:"canContinue"`
	OffWait     *CfOffWait  `json:"offWait"`
}

// CfFinding is cutFinding.
type CfFinding struct {
	ID       string       `json:"id"`
	Severity string       `json:"severity"`
	Title    string       `json:"title"`
	Detail   string       `json:"detail"`
	Path     string       `json:"path"`
	Old      *CfFileFacts `json:"old"`
	New      *CfFileFacts `json:"new"`
	Why      string       `json:"why"`
	Evidence string       `json:"evidence"`
	Fixes    []struct {
		ID      string `json:"id"`
		Label   string `json:"label"`
		Service string `json:"service"`
	} `json:"fixes"`
}

// CfFileFacts is cutFileFacts.
type CfFileFacts struct {
	Exists   bool   `json:"exists"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// CfOffWait is lcOffWaitInfo: the old server still answers (rule 305).
type CfOffWait struct {
	AskedAt        string   `json:"askedAt"`
	Answering      string   `json:"answering"`
	AnsweringSince string   `json:"answeringSince"`
	AgentSays      string   `json:"agentSays"`
	WaitedSec      int64    `json:"waitedSec"`
	Windows        int      `json:"windows"`
	Quiet          bool     `json:"quiet"`
	Services       []string `json:"services"`
	Ways           []struct {
		ID          string `json:"id"`
		Label       string `json:"label"`
		NeedsSignIn bool   `json:"needsSignIn"`
	} `json:"ways"`
	CanTypeBMC bool `json:"canTypeBmc"`
}

var lcShortNames = map[string]string{"cutover": "Stop services", "drives": "Final copy", "shutdown": "Shut down old server", "prepare": "Prepare", "dns": "DNS records", "restart": "Restart"}

var lcWait = map[string]string{"cutover": "Waiting for the old server's agent to stop the job's services.", "drives": "Waiting for the final copy of the drives to start.", "shutdown": "Waiting for the old server to shut down.", "prepare": "Preparing this server with the old server's Windows.", "dns": "Changing the DNS records.", "restart": "Asking Windows to restart into the moved server."}

func lcShort(st LcStep) string {
	if t := lcShortNames[st.ID]; t != "" {
		return t
	}
	t := st.Title
	if t == "" {
		t = st.ID
	}
	if t == "" {
		t = "Step"
	}
	if r := []rune(t); len(r) > 24 {
		s := string(r[:23])
		if i := strings.LastIndexAny(s, " \t"); i > 0 {
			s = s[:i]
		}
		return s + "…"
	}
	return t
}

func lcClock(sec float64) string {
	s := int(math.Max(0, math.Round(sec)))
	h, m, ss := s/3600, s%3600/60, s%60
	p := func(n int) string {
		if n < 10 {
			return "0" + itoa(n)
		}
		return itoa(n)
	}
	if h > 0 {
		return itoa(h) + ":" + p(m) + ":" + p(ss)
	}
	return itoa(m) + ":" + p(ss)
}

func lcParse(t string) (time.Time, bool) { return vsParse(t) }

func lcStepSecs(st LcStep, now time.Time) float64 {
	a, okA := lcParse(st.StartedAt)
	b, okB := lcParse(st.FinishedAt)
	if st.State == "running" {
		if okA {
			return now.Sub(a).Seconds()
		}
		return -1
	}
	if st.DurationSeconds > 0 {
		return st.DurationSeconds
	}
	if okA && okB && !b.Before(a) {
		return b.Sub(a).Seconds()
	}
	return -1
}

func lcDriveFrac(d LcDrive) float64 {
	switch {
	case d.State == "done":
		return 1
	case d.BytesTotal > 0:
		return math.Min(1, float64(d.BytesDone)/float64(d.BytesTotal))
	case d.FilesTotal > 0:
		return math.Min(1, float64(d.FilesChecked)/float64(d.FilesTotal))
	}
	return 0
}

func lcStageFrac(st *LcStage) float64 {
	if st == nil || st.Total <= 0 {
		return -1
	}
	return math.Max(0, math.Min(1, float64(st.Done)/float64(st.Total)))
}

// lcProg is lcProgress's result.
type lcProg struct {
	Pct          int
	Eta          float64
	Run          *LcStep
	Index, Total int
}

func lcProgress(cv *LcView) lcProg {
	steps := cv.Steps
	n := len(steps)
	if n == 0 {
		n = 1
	}
	done, part, eta := 0, 0.0, -1.0
	var run *LcStep
	cur := 0
	for i := range steps {
		st := &steps[i]
		if st.State == "done" || st.State == "skipped" {
			done++
		}
		if run == nil && (st.State == "running" || st.State == "failed" || st.State == "needs-you") {
			run, cur = st, i
		}
	}
	if run != nil && run.State == "running" {
		if sf := lcStageFrac(run.Stage); sf >= 0 {
			part = sf
		}
		if run.Stage != nil && run.Stage.EtaSec > 0 && run.ID != "drives" {
			eta = float64(run.Stage.EtaSec)
		}
		if len(run.Drives) > 0 {
			bd := 0.0
			for _, d := range run.Drives {
				bd += lcDriveFrac(d)
			}
			part = bd / float64(len(run.Drives))
			var runEta, waitEta int64
			known := false
			for _, d := range run.Drives {
				if d.State == "done" || d.EtaSec <= 0 {
					continue
				}
				known = true
				if d.State == "running" {
					if d.EtaSec > runEta {
						runEta = d.EtaSec
					}
				} else {
					waitEta += d.EtaSec
				}
			}
			if known {
				eta = float64(runEta + waitEta)
			}
		}
	}
	if cv.Done {
		done, part = n, 0
	}
	p := lcProg{Pct: int(math.Max(0, math.Min(100, math.Round((float64(done)+part)*100/float64(n))))), Eta: eta, Run: run, Total: len(steps)}
	switch {
	case run != nil:
		p.Index = cur
	case cv.Done:
		p.Index = n - 1
	default:
		p.Index = done
		if p.Index > n-1 {
			p.Index = n - 1
		}
	}
	return p
}

func lcStateText(st LcStep, next bool) string {
	if t := map[string]string{"done": "Done", "failed": "Failed", "running": "Running", "skipped": "Skipped", "needs-you": "Needs you"}[st.State]; t != "" {
		return t
	}
	if next {
		return "Next"
	}
	return "Not started"
}

// lcStageOf is lcStageOf: the part a running step shows.
func lcStageOf(st LcStep) LcStage {
	if st.Stage != nil && st.Stage.Label != "" {
		return *st.Stage
	}
	var ds []LcDrive
	for _, d := range st.Drives {
		if d.State != "done" && d.State != "failed" && !d.Kept {
			ds = append(ds, d)
		}
	}
	if len(ds) > 0 {
		lab := map[string]string{"snapshot": "Take snapshots", "reading": "Read changes", "verifying": "Check the copy"}[ds[0].State]
		if lab == "" {
			lab = "Copy changes"
		}
		var bd, bt int64
		for _, d := range ds {
			bd += d.BytesDone
			bt += d.BytesTotal
		}
		return LcStage{Name: ds[0].State, Label: lab, Done: bd, Total: bt, Unit: "bytes", Detail: st.Detail}
	}
	d := st.Detail
	if d == "" {
		d = lcWait[st.ID]
	}
	if d == "" {
		d = "Waiting for this step to report."
	}
	return LcStage{Name: "wait", Label: lcShort(st), Detail: d}
}

func lcAmount(n int64, unit string) string {
	if unit == "bytes" {
		return BytesShort(float64(n))
	}
	s := formatCount(int(n))
	if unit != "" {
		s += " " + unit
	}
	return s
}

func lcOf(st LcStage) string {
	if st.Unit == "bytes" {
		return BytesShort(float64(st.Done)) + " of " + BytesShort(float64(st.Total))
	}
	s := formatCount(int(st.Done)) + " of " + formatCount(int(st.Total))
	if st.Unit != "" {
		s += " " + st.Unit
	}
	return s
}

func lcRate(st LcStage) string {
	r := st.RatePerSec
	if r <= 0 {
		return ""
	}
	if st.Unit == "bytes" {
		if r >= 1024 {
			return BytesShort(r) + "/s"
		}
		return ""
	}
	if r < 1 {
		return formatCount(int(math.Round(r*60))) + " " + st.Unit + " a minute"
	}
	return formatCount(int(math.Round(r))) + " " + st.Unit + " a second"
}

func lcLeft(sec int64) string {
	switch {
	case sec <= 0:
		return ""
	case sec < 60:
		return itoa(int(sec)) + " s left"
	}
	return rpAge(float64(sec)) + " left"
}

// rpLiveCutoverFor is rpLiveCutoverFor: the cutover view that runs for
// the job, from its target's live info or this computer's drive plan.
func (r *Replicate) rpLiveCutoverFor(agent, job string) *LcView {
	_, j, ok := r.job(agent, job)
	if !ok {
		return nil
	}
	if r.state != nil {
		if t := rpTargetForJob(r.state, j); t != nil {
			if t.Live.Info != nil && t.Live.Info.LiveCut != nil && (t.Live.Info.LiveCut.Job == "" || t.Live.Info.LiveCut.Job == job) {
				return t.Live.Info.LiveCut
			}
			return nil
		}
	}
	if r.vs != nil && r.vs.Cutover != nil && (r.vs.Cutover.Job == "" || r.vs.Cutover.Job == job) {
		return r.vs.Cutover
	}
	if r.state != nil {
		for _, t := range r.state.Targets {
			if t.Live.Info != nil && t.Live.Info.LiveCut != nil && t.Live.Info.LiveCut.Job == job {
				return t.Live.Info.LiveCut
			}
		}
	}
	return nil
}

// lcPost is lcPost: an answer goes to the computer that runs the cutover.
func (r *Replicate) lcPost(agent, job string, body map[string]any, done func(err error, out map[string]any)) {
	body["agent"], body["job"] = agent, job
	path := "/api/repl/volsync"
	if _, j, ok := r.job(agent, job); ok && r.state != nil {
		if t := rpTargetForJob(r.state, j); t != nil && t.ID != "" {
			path += "?target=" + url.QueryEscape(t.ID)
		}
	}
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		var out map[string]any
		err := r.api.Post(ctx, path, body, &out)
		r.onUI(func() {
			if err != nil {
				r.setNote(err.Error(), true)
			}
			if done != nil {
				done(err, out)
			}
		})
		r.load()
	}()
}

// ask is cfmAsk with force: one question and its answer.
func (r *Replicate) ask(title string, text []string, button string, danger bool, fn func()) {
	askDialog(r.ctx, title, text, button, danger, fn)
}

// askCfm is cfmAsk without force: it asks only when Settings' style is a
// question in a dialog; otherwise the box beside the button was enough.
func (r *Replicate) askCfm(title string, text []string, button string, danger bool, fn func()) {
	if ui.ConfirmStyle != "prompt" {
		fn()
		return
	}
	r.ask(title, text, button, danger, fn)
}

func askDialog(x *ui.Ctx, title string, text []string, button string, danger bool, fn func()) {
	if x == nil {
		return
	}
	var d *ui.Dialog
	ok := ui.PrimaryButton(button, func() {
		d.Close()
		fn()
	})
	ok.DangerFill = danger
	cancel := ui.SecondaryButton("Cancel", "", func() { d.Close() })
	body := ui.VBox(8)
	for _, t := range text {
		body.Children = append(body.Children, vrText(t))
	}
	d = ui.NewDialog(title, body, cancel, ok)
	d.Show(x)
}

// lcOpts is lcTimeline's o.
type lcOpts struct {
	Agent, Job     string
	Compact, NoFix bool
}

// lcStepPill is one .wz-stepper-item of the timeline.
func lcStepPill(i int, st LcStep, next, lost bool, now time.Time) ui.Widget {
	num := itoa(i + 1)
	switch st.State {
	case "done":
		num = "✓"
	case "failed", "needs-you":
		num = "!"
	}
	sum := lcStateText(st, next)
	if st.State == "running" {
		sum = lcStageOf(st).Label
		if sum == "" {
			sum = "Working"
		}
	}
	lost = lost && st.State == "running"
	if lost {
		sum = "Last heard here"
	}
	if secs := lcStepSecs(st, now); secs >= 0 && st.State != "skipped" && !lost {
		sum += " · " + lcClock(secs)
	}
	look, known := lcPillLooks[st.State]
	dot := &ui.Label{Text: num, Size: 11.5, Weight: ui.WeightBold, ColorFn: func(x *ui.Ctx) ui.Color {
		if known {
			return ui.Hex("#ffffff")
		}
		return x.Theme.Muted
	}}
	dotBox := ui.HBox(0, dot)
	dotBox.StyleFn = func(x *ui.Ctx) ui.Style {
		s := ui.Style{Background: x.Theme.Panel, Border: x.Theme.Line, BorderW: 1, Radius: 9, Padding: ui.Insets{Top: 1, Right: 6, Bottom: 1, Left: 6}}
		if known {
			s.Background, s.Border = look.num, look.num
		}
		return s
	}
	name, sub := ui.Text(lcShort(st), 12, ui.WeightSemibold, ui.ToneText), ui.Text(sum, 11, ui.WeightNormal, ui.ToneMuted)
	if known {
		name.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(look.text, ui.TwinText) }
		sub.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(look.sum, ui.TwinText) }
	}
	pill := ui.HBox(7, dotBox, ui.VBox(0, name, sub))
	pill.Align = ui.AlignCenter
	tip := st.Title
	if st.About != "" {
		tip += " (" + st.About + ")"
	}
	if st.Detail != "" {
		tip += ": " + st.Detail
	}
	pill.Tooltip = tip
	pill.StyleFn = func(x *ui.Ctx) ui.Style {
		s := ui.Style{Background: x.Theme.Themed(ui.Hex("#f4f6f9"), ui.TwinFill), Radius: 18, Padding: ui.Insets{Top: 5, Right: 12, Bottom: 5, Left: 6}}
		switch {
		case known:
			s.Background, s.Border, s.BorderW = x.Theme.Themed(look.fill, ui.TwinFill), x.Theme.Themed(look.line, ui.TwinFill), 1
		case st.State == "skipped":
			s.Background = x.Theme.Panel
		}
		return s
	}
	return pill
}

// lcPillLooks is .lc-tl-steps' colors by step state.
var lcPillLooks = map[string]struct{ fill, line, text, num, sum ui.Color }{
	"done":      {ui.Hex("#e9f6ee"), ui.Hex("#a7d8b8"), ui.Hex("#1d6b43"), ui.Hex("#1d8a52"), ui.Hex("#1d6b43")},
	"running":   {ui.Hex("#eff6ff"), ui.Hex("#2563eb"), ui.Hex("#1d4ed8"), ui.Hex("#2563eb"), ui.Hex("#1d4ed8")},
	"failed":    {ui.Hex("#fff4f3"), ui.Hex("#f1b3ad"), ui.Hex("#9b2c22"), ui.Hex("#c2413a"), ui.Hex("#9b2c22")},
	"needs-you": {ui.Hex("#fff8e6"), ui.Hex("#e8c36a"), ui.Hex("#7a4b00"), ui.Hex("#a15c00"), ui.Hex("#7a4b00")},
}

func lcBar(pct int, tone string) ui.Widget {
	return &progressBar{Pct: pct, Tone: tone, Known: true}
}

// lcDone is lcDone: a cutover that finished here and was not rolled back.
func lcDone(cv *LcView) bool { return cv != nil && cv.Done && rpTime(cv.RolledBack) == "" }

// lcProof is the final copy's checks of a finished cutover.
func lcProof(cv *LcView) []LcCheck {
	if !cv.Done {
		return nil
	}
	for _, s := range cv.Steps {
		if s.ID == "drives" && len(s.Checks) > 0 {
			return s.Checks
		}
	}
	return nil
}

// cutCarries is rpCutCarries: a cutover that stopped after it saw the old
// server off, while that server still does not answer. Nothing is copied or
// shut down again, so continuing asks only whether it stayed off (rule 382).
func (r *Replicate) cutCarries(agent string, j RpJob) *LcView {
	a, ok := r.agent(agent)
	cv := r.rpLiveCutoverFor(agent, j.Spec.ID)
	if !ok || a.Live.Reachable || cv == nil || cv.Running || cv.Done || rpTime(cv.RolledBack) != "" {
		return nil
	}
	for _, s := range cv.Steps {
		if s.ID == "shutdown" && s.State == "done" {
			return cv
		}
	}
	return nil
}

// cutAway is the target of a running cutover that does not answer now: it
// restarts at the end of one, and what it said last is not what happens now.
func (r *Replicate) cutAway(j RpJob) string {
	if r.state == nil {
		return ""
	}
	t := rpTargetForJob(r.state, j)
	if t == nil || t.IsLocal || t.Live.Reachable {
		return ""
	}
	if t.Name != "" {
		return t.Name
	}
	return t.Address
}

// lcTimeline is lcTimeline.
func (r *Replicate) lcTimeline(cv *LcView, o lcOpts) ui.Widget {
	now := r.Now()
	pr := lcProgress(cv)
	waits := cv.Paused != nil && !cv.Running && !cv.Done && rpTime(cv.RolledBack) == ""
	rolled := !cv.Running && rpTime(cv.RolledBack) != ""
	lost, ready := r.lcAway(o.Agent, cv), r.lcRestartOf(o.Agent, cv)
	state := "Not started"
	switch {
	case lost != nil:
		state = "No answer"
	case cv.Running:
		state = "Running"
	case rolled:
		state = "Rolled back"
	case ready != "":
		state = "Needs you"
	case cv.Done:
		state = "Finished"
	case waits:
		state = "Needs you"
	case cv.Error != "":
		state = "Stopped"
	}
	runName := "a step"
	if pr.Run != nil {
		runName = lcShort(*pr.Run)
	}
	title := "Cutover"
	switch {
	case lost != nil:
		title = "Cutover: last heard at step " + itoa(pr.Index+1) + " of " + itoa(pr.Total)
	case rolled:
		title = "Cutover rolled back"
	case ready != "":
		title = "Prepared: waits for your restart"
	case cv.Done:
		title = "Cutover finished"
	case cv.Running:
		title = "Cutover step " + itoa(pr.Index+1) + " of " + itoa(pr.Total)
	case waits:
		title = "Cutover waits for you at " + runName
	case cv.Error != "":
		title = "Cutover stopped at " + runName
	}
	tone := ""
	switch {
	case rolled || ready != "":
		tone = "warning"
	case cv.Done:
		tone = "good"
	case waits || lost != nil:
		tone = "warning"
	case cv.Error != "" && !cv.Running:
		tone = "danger"
	case cv.Running:
		tone = "active"
	}
	chipTone := map[string]string{"good": "good", "warning": "warning", "danger": "danger", "active": "active"}[tone]
	if chipTone == "" {
		chipTone = "neutral"
	}
	when := ""
	sa, okA := lcParse(cv.Started)
	ea, okE := lcParse(cv.Finished)
	if lost != nil {
		when = "Last heard " + rpClock(lost.At, now)
	} else if rpTime(cv.HeardAt) != "" {
		when = "Finished before " + rpClock(cv.Finished, now)
	} else if cv.Running {
		if okA {
			when = "Running for " + lcClock(now.Sub(sa).Seconds())
		}
	} else if okA && okE && !ea.Before(sa) {
		w := "Ran for "
		if cv.Done {
			w = "Took "
		}
		when = w + lcClock(ea.Sub(sa).Seconds()+cv.EarlierSeconds)
		if cv.EarlierRuns > 0 {
			when += fmt.Sprintf(" in %d runs", cv.EarlierRuns+1)
		}
	}
	right := when
	if cv.Running && lost == nil && pr.Eta > 0 {
		right = "Final copy " + rpAge(pr.Eta) + " left"
	}
	rt := ui.Text(right, 12, ui.WeightNormal, ui.ToneMuted)
	rt.Base().Tooltip = when
	head := ui.HBox(10, ui.Text(title, 13, ui.WeightBold, ui.ToneText), newBadge(state, chipTone), ui.Spacer(), rt)
	head.Align = ui.AlignCenter
	barTone := map[string]string{"good": "good", "warning": "warning", "danger": "danger"}[tone]
	box := ui.VBox(9, head)
	// The button itself is in the pane's head, which never scrolls.
	if !o.Compact && lost == nil {
		if v := r.lcStopPart(o.Agent, cv); v != nil && (v.Bad || !v.Go) {
			box.Children = append(box.Children, lcStopNote(v))
		}
	}
	if down := r.lcDownNote(cv, o.Agent, lost != nil, rolled); down != "" {
		if cv.Done || cv.Running {
			box.Children = append(box.Children, formHelp(down))
		} else {
			box.Children = append(box.Children, rdyText(down, ui.ToneBad))
		}
	}
	box.Children = append(box.Children, lcBar(pr.Pct, barTone))
	steps := ui.HBox(6)
	steps.Wrap = true
	nextSeen := false
	for i, st := range cv.Steps {
		next := !nextSeen && (st.State == "" || st.State == "pending") && cv.Error == ""
		if next {
			nextSeen = true
		}
		steps.Children = append(steps.Children, lcStepPill(i, st, next, lost != nil, now))
	}
	box.Children = append(box.Children, steps)
	if lost != nil {
		box.Children = append(box.Children, r.lcAwayBox(o.Agent, cv.Job, lost))
	} else if ready != "" && !o.Compact {
		box.Children = append(box.Children, r.lcRestartBox(o.Agent, cv, ready))
	} else if run := pr.Run; run != nil {
		nb := ui.VBox(8, ui.Text(run.Title, 13, ui.WeightSemibold, ui.ToneText))
		if run.About != "" {
			nb.Children = append(nb.Children, formHelp(run.About))
		}
		if run.State == "running" || run.State == "needs-you" {
			nb.Children = append(nb.Children, r.lcStageBox(*run, o, cv.Job))
		} else if run.Detail != "" {
			nb.Children = append(nb.Children, formHelp(run.Detail))
		}
		if len(run.Drives) > 0 && !o.Compact {
			var cards []ui.Widget
			for _, d := range run.Drives {
				cards = append(cards, lcDriveCard(d, now))
			}
			nb.Children = append(nb.Children, newAutoGrid(220, 8, cards...))
		}
		if len(run.Checks) > 0 && !o.Compact {
			nb.Children = append(nb.Children, lcChecksList(run.Checks))
		}
		if ru := lcReusedList(cv.Steps, now); ru != nil && !o.Compact {
			nb.Children = append(nb.Children, ru)
		}
		if run.State == "needs-you" && waits {
			nb.Children = append(nb.Children, r.cfPauseCard(cv.Paused, cfOpts{ReadOnly: o.NoFix || o.Agent == "", Agent: o.Agent, Job: cv.Job, Post: func(body map[string]any, done func(error, map[string]any)) {
				r.lcPost(o.Agent, cv.Job, body, done)
			}}))
		} else if run.State == "failed" && rolled {
			nb.Children = append(nb.Children, formHelp("Rolled back "+FmtWhen(cv.RolledBack, now, false)+": the old server runs again. The next Cut over runs every step from the start."))
		} else if run.State == "failed" && cv.Error != "" && !cv.Running {
			msg := "Cut over stopped: " + cv.Error
			if !strings.Contains(cv.Error, "Continue the cutover") {
				msg += " Fix it and choose Continue the cutover: done steps are skipped."
			}
			nb.Children = append(nb.Children, rdyText(msg, ui.ToneBad))
			if !o.NoFix && o.Agent != "" {
				nb.Children = append(nb.Children, r.lcFixButton(o.Agent, cv.Job))
			}
		}
		nb.StyleFn = lcNowStyle
		box.Children = append(box.Children, nb)
	} else if rolled {
		box.Children = append(box.Children, formHelp("Rolled back "+FmtWhen(cv.RolledBack, now, false)+": the old server runs again. The next Cut over runs every step from the start."))
	} else if proof := lcProof(cv); proof != nil && !o.Compact {
		// The proof stays: when each drive had its last copy and what was
		// checked after it (rule 381).
		pf := ui.VBox(8, ui.Text("Final copy of the drives", 13, ui.WeightSemibold, ui.ToneText), lcChecksList(proof))
		pf.StyleFn = lcNowStyle
		box.Children = append(box.Children, pf)
	} else if cv.Error != "" && !cv.Running {
		box.Children = append(box.Children, rdyText("Cut over stopped: "+cv.Error, ui.ToneBad))
		if !o.NoFix && o.Agent != "" {
			box.Children = append(box.Children, r.lcFixButton(o.Agent, cv.Job))
		}
	}
	if !o.Compact {
		all := cv.Steps
		box.Children = append(box.Children, ui.NewLinkButton("Every step in full", func() {
			list := ui.VBox(6)
			for _, st := range all {
				t := st.Title
				if st.About != "" {
					t += " (" + st.About + ")"
				}
				if st.Detail != "" {
					t += ": " + st.Detail
				}
				list.Children = append(list.Children, lcCheckLine(map[string]string{"done": "ok", "failed": "block", "running": "unknown"}[st.State], lcStateText(st, false), t))
			}
			d := ui.NewDrawer("Every cutover step", list)
			d.Width = 560
			d.Open(r.ctx)
		}))
	}
	return box
}

func rdyText(t string, tone ui.Tone) ui.Widget {
	l := ui.Text(t, 12.5, ui.WeightNormal, tone)
	l.Wrap = true
	return l
}

// lcCheckLine is a .rp-live-step line: its status word and text.
func lcCheckLine(tone, word, text string) ui.Widget {
	if tone == "" {
		tone = "unknown"
	}
	return rdyRow(tone, word, text, "")
}

// lcFixButton is lcFix's one button: Continue whenever the job's own Cut
// over button would open its window, otherwise Roll back or Check again.
func (r *Replicate) lcFixButton(agent, job string) ui.Widget {
	_, j, ok := r.job(agent, job)
	var b *ui.Button
	switch {
	case ok && r.canOpenCut(agent, job, j):
		b = ui.PrimaryButton("Continue the cutover…", func() {
			if _, now, ok := r.job(agent, job); ok && r.canOpenCut(agent, job, now) {
				r.openCutForm(agent, job)
			}
		})
	case j.Status.State == "cut-over":
		b = ui.PrimaryButton("Roll back the move…", func() { r.openRollback(agent, job) })
	default:
		b = ui.PrimaryButton("Check again", func() { go r.load() })
	}
	return ui.HBox(8, b)
}

// canOpenCut is rpCutOpen shown and enabled.
func (r *Replicate) canOpenCut(agent, job string, j RpJob) bool {
	carries := r.cutCarries(agent, j) != nil
	done, busy := j.Status.State == "cut-over" || carries, j.Status.State == "cutting-over" && !carries
	can, _ := r.canCutNow(agent, job, j)
	_, resume := r.cutOpenText(agent, job, j)
	return can && (!done || resume) && !busy && !r.busy && !rpCutAsked(j) && !r.lvRunning(agent, job, j)
}

// lvRunning says this job's own live cutover runs now.
func (r *Replicate) lvRunning(agent, job string, j RpJob) bool {
	cv, pl := r.rpLiveCutoverFor(agent, job), r.net.livePlanFor(agent, j)
	return cv != nil && pl != nil && cv.Agent == pl.Agent && cv.Job == pl.Job && cv.Running
}

// lcStageBox is lcStageBox: the running step's part.
func (r *Replicate) lcStageBox(run LcStep, o lcOpts, job string) ui.Widget {
	now := r.Now()
	st := lcStageOf(run)
	box := ui.VBox(7)
	if len(run.Stages) > 1 {
		row := ui.HBox(6)
		row.Wrap = true
		for i, it := range run.Stages {
			s := it.State
			if s == "" {
				s = "pending"
			}
			mark := itoa(i + 1)
			switch s {
			case "done":
				mark = "✓"
			case "failed", "needs-you":
				mark = "!"
			case "skipped":
				mark = "–"
			}
			lab := it.Label
			if lab == "" {
				lab = it.Name
			}
			tone := ui.ToneMuted
			switch s {
			case "done":
				tone = ui.ToneGood
			case "running":
				tone = ui.ToneAccent
			case "failed", "needs-you":
				tone = ui.ToneBad
			}
			t := ui.Text(mark+" "+lab, 11.5, ui.WeightSemibold, tone)
			t.Base().Tooltip = lab + ": " + map[string]string{"done": "done", "running": "running now", "skipped": "not needed", "failed": "stopped", "needs-you": "needs you"}[s]
			row.Children = append(row.Children, t)
		}
		box.Children = append(box.Children, row)
	}
	lab := st.Label
	if lab == "" {
		lab = "Working"
	}
	head := ui.HBox(8, ui.Text(lab, 12.5, ui.WeightBold, ui.ToneText))
	head.Align = ui.AlignCenter
	if w := run.Warnings; w != nil && w.Count > 0 {
		ww := *w
		chip := ui.SecondaryButton(rpPlural(int64(w.Count), "warning"), "", func() {
			sub := rpPlural(int64(ww.Count), "warning")
			if ww.Count > len(ww.Items) {
				sub += " · the first " + itoa(len(ww.Items)) + " are listed; the job log has every one"
			}
			list := ui.VBox(5)
			for _, t := range ww.Items {
				list.Children = append(list.Children, rdyText(t, ui.ToneText))
			}
			var foot []ui.Widget
			if o.Agent != "" {
				foot = append(foot, ui.SecondaryButton("Show log", "", func() { r.openJobLog(o.Agent, job, true) }))
			}
			d := ui.NewDrawer("Warnings: "+lcShort(run), list, foot...).Cross(false)
			d.SetHead(nil, nil)
			d.SetSub(sub)
			d.Width = 520
			d.Open(r.ctx)
		})
		chip.Small = true
		head.Children = append(head.Children, chip)
	}
	if o.Agent != "" && !o.Compact {
		head.Children = append(head.Children, ui.NewLinkButton("Show log", func() { r.openJobLog(o.Agent, job, true) }))
	}
	box.Children = append(box.Children, head)
	frac := lcStageFrac(&st)
	running := run.State == "running"
	tone := "active"
	switch run.State {
	case "needs-you":
		tone = "warning"
	case "failed":
		tone = "danger"
	}
	pct := 0
	if frac >= 0 {
		pct = int(math.Round(frac * 100))
	}
	box.Children = append(box.Children, &progressBar{Pct: pct, Tone: map[string]string{"warning": "warning", "danger": "danger"}[tone], Known: frac >= 0 || !running})
	var facts []string
	switch {
	case st.Total > 0:
		facts = append(facts, lcOf(st)+" ("+itoa(int(math.Round(frac*100)))+"%)")
	case st.Done > 0:
		facts = append(facts, lcAmount(st.Done, st.Unit)+" so far")
	}
	if running {
		if v := lcRate(st); v != "" {
			facts = append(facts, v)
		}
		if v := lcLeft(st.EtaSec); v != "" {
			facts = append(facts, v)
		}
		if t, ok := lcParse(st.StartedAt); ok {
			facts = append(facts, lcClock(now.Sub(t).Seconds())+" in this part")
		}
	}
	if len(facts) > 0 {
		box.Children = append(box.Children, ui.Text(strings.Join(facts, "   "), 12, ui.WeightNormal, ui.ToneText))
	}
	text := st.Detail
	if text == "" {
		text = run.Detail
	}
	if text == "" {
		text = lcWait[run.ID]
	}
	if text != "" {
		box.Children = append(box.Children, formHelp(text))
	}
	if len(st.Items) > 0 {
		row := ui.HBox(10)
		row.Wrap = true
		items := st.Items
		if len(items) > 30 {
			items = items[:30]
		}
		for _, it := range items {
			s := it.State
			mark := map[string]string{"done": "✓", "failed": "!", "running": "…"}[s]
			if mark == "" {
				mark = "·"
			}
			lab := it.Label
			if lab == "" {
				lab = it.Name
			}
			t := ui.Text(mark+" "+lab, 11.5, ui.WeightNormal, ui.ToneText)
			t.Base().Tooltip = lab + ": " + map[string]string{"done": "stopped", "running": "stopping now", "failed": "did not stop"}[s]
			if t.Base().Tooltip == lab+": " {
				t.Base().Tooltip = lab + ": waiting"
			}
			row.Children = append(row.Children, t)
		}
		box.Children = append(box.Children, row)
	}
	return box
}

// lcDriveCard is lcDriveCard: one drive of the final copy.
func lcDriveCard(d LcDrive, now time.Time) ui.Widget {
	walk := d.Method == "walk"
	m := newBadge("Change journal", "good")
	m.Tooltip = "Only the files Windows recorded as changed are read."
	if walk {
		m = newBadge("Full check", "warning")
		m.Tooltip = "Every file is compared."
		if d.Reason != "" {
			m.Tooltip = "Every file is compared: " + d.Reason
		}
	}
	word := map[string]string{"done": "Done", "failed": "Failed", "running": "Copying", "snapshot": "Taking a snapshot", "reading": "Reading changes", "copying": "Copying", "verifying": "Checking"}[d.State]
	if word == "" {
		word = "Waiting"
	}
	if d.Kept {
		word = "Kept"
	}
	stTone := map[string]string{"done": "good", "failed": "danger"}[d.State]
	if stTone == "" {
		stTone = "neutral"
	}
	head := ui.HBox(6, ui.Text(strings.ToUpper(d.Letter)+":", 13, ui.WeightBold, ui.ToneText), m, newBadge(word, stTone))
	head.Align = ui.AlignCenter
	box := ui.VBox(6, head)
	if d.Kept {
		at := "an earlier attempt"
		if t := rpTime(d.CopiedAt); t != "" {
			at = FmtWhen(t, now, true)
		}
		box.Children = append(box.Children, formHelp("Copied at "+at+", kept: the old server's services stayed stopped and nothing changed on it since."))
	} else if d.Again != "" {
		box.Children = append(box.Children, formHelp("Copying again: "+d.Again+"."))
	}
	box.Children = append(box.Children, lcBar(int(math.Round(lcDriveFrac(d)*100)), map[string]string{"done": "good", "failed": "danger"}[d.State]))
	var kv [][2]string
	add := func(k, v string) {
		if v != "" {
			kv = append(kv, [2]string{k, v})
		}
	}
	switch {
	case d.FilesTotal > 0:
		add("Files checked", formatCount(int(d.FilesChecked))+" of "+formatCount(int(d.FilesTotal)))
	case d.FilesChecked > 0:
		add("Files checked", formatCount(int(d.FilesChecked)))
	default:
		add("Files checked", "0")
	}
	ch := formatCount(int(d.FilesChanged))
	if d.FilesCopied > 0 {
		ch += " (" + formatCount(int(d.FilesCopied)) + " copied)"
	}
	add("Files changed", ch)
	if d.BytesTotal > 0 || d.BytesDone > 0 {
		v := BytesShort(float64(d.BytesDone))
		if d.BytesTotal > 0 {
			v += " of " + BytesShort(float64(d.BytesTotal))
		}
		add("Copied", v)
	}
	busy := d.State == "running" || d.State == "copying" || d.State == "reading" || d.State == "verifying"
	if busy && d.RateBps >= 1024 {
		add("Speed", BytesShort(float64(d.RateBps))+"/s")
	}
	if d.State != "done" && d.EtaSec > 0 {
		add("Time left", rpAge(float64(d.EtaSec)))
	}
	if d.PermissionsState != "" {
		v := map[string]string{"passed": "Passed", "failed": "Failed", "running": "Checking", "pending": "Not run yet"}[d.PermissionsState]
		if v == "" {
			v = "Waiting for you"
		}
		if d.Permissions != "" {
			v += ": " + d.Permissions
		}
		add("Permissions", v)
	}
	for _, f := range kv {
		k := ui.Text(f[0], 12, ui.WeightNormal, ui.ToneMuted)
		k.Base().FixedW = 96
		v := ui.Text(f[1], 12, ui.WeightSemibold, ui.ToneText)
		v.Wrap = true
		row := ui.HBox(8, k, grow(v))
		row.Align = ui.AlignStart
		box.Children = append(box.Children, row)
	}
	if walk && d.Reason != "" {
		box.Children = append(box.Children, formHelp("Full check: "+d.Reason))
	}
	if d.State == "failed" && d.Error != "" {
		box.Children = append(box.Children, rdyText(d.Error, ui.ToneBad))
	}
	box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Border: x.Theme.Line, BorderW: 1, Radius: 9, Padding: ui.Insets{Top: 9, Right: 11, Bottom: 9, Left: 11}}
	}
	return box
}

// lcChecksList is lcChecksList: the checks after the final copy.
func lcChecksList(checks []LcCheck) ui.Widget {
	box := ui.VBox(5)
	for _, c := range checks {
		word := map[string]string{"passed": "Passed", "failed": "Failed", "running": "Checking"}[c.State]
		if c.State == "passed" && c.Kept {
			word = "Passed earlier"
		}
		if word == "" {
			word = "Not run yet"
		}
		t := c.Title
		if t == "" {
			t = c.ID
		}
		if c.Detail != "" {
			t += ": " + c.Detail
		}
		box.Children = append(box.Children, lcCheckLine(map[string]string{"passed": "ok", "failed": "block"}[c.State], word, t))
	}
	return box
}

// lcReusedList is lcReusedList: the checks made ahead (rule 306).
func lcReusedList(steps []LcStep, now time.Time) ui.Widget {
	box := ui.VBox(3)
	for _, st := range steps {
		for _, r := range st.Reused {
			var t string
			tone := ui.ToneText
			if r.Reused {
				t = "✓ " + r.Label + ": checked at " + FmtWhen(r.At, now, true) + ", still valid."
			} else {
				t = "↻ " + r.Label + ": checked again"
				if r.Why != "" {
					t += ": " + r.Why
				}
				t += "."
				tone = ui.ToneWarn
			}
			box.Children = append(box.Children, rdyText(t, tone))
		}
	}
	if len(box.Children) == 0 {
		return nil
	}
	return box
}

// cfOpts is cfPauseCard's o.
type cfOpts struct {
	ReadOnly, NoContinue bool
	Agent, Job           string
	RollText, RollAbout  string
	Post                 func(body map[string]any, done func(error, map[string]any))
}

func cfFacts(x *CfFileFacts, now time.Time) string {
	if x == nil {
		return "not read"
	}
	if !x.Exists {
		return "not there"
	}
	t := BytesShort(float64(x.Size))
	if m, ok := lcParse(rpTime(x.Modified)); ok {
		t += ", changed " + clockOf(m.In(now.Location()), true)
	}
	return t
}

func (r *Replicate) cfFindingItem(f CfFinding, o cfOpts, p *CfPause) ui.Widget {
	now := r.Now()
	sev, tone := "Can accept", "warning"
	if f.Severity == "blocking" {
		sev, tone = "Must fix", "danger"
	}
	t := f.Title
	if t == "" {
		t = f.Path
	}
	title := ui.Text(t, 12.5, ui.WeightSemibold, ui.ToneText)
	title.Wrap = true
	head := ui.HBox(8, newBadge(sev, tone), grow(title))
	head.Align = ui.AlignCenter
	box := ui.VBox(4, head)
	if f.Old != nil || f.New != nil {
		box.Children = append(box.Children, formHelp("Old server: "+cfFacts(f.Old, now)+" · Copy: "+cfFacts(f.New, now)))
	}
	if f.Detail != "" && f.Detail != f.Title {
		box.Children = append(box.Children, formHelp(f.Detail))
	}
	if f.Why != "" {
		box.Children = append(box.Children, formHelp(f.Why))
	}
	if f.Evidence != "" {
		box.Children = append(box.Children, formHelp(f.Evidence))
	}
	if !o.ReadOnly {
		row := ui.HBox(6)
		for _, x := range f.Fixes {
			if x.ID != "stop-service-and-retry" || x.Service == "" {
				continue
			}
			svc, lab := x.Service, x.Label
			if lab == "" {
				lab = "Stop " + svc + " and retry"
			}
			row.Children = append(row.Children, ui.SecondaryButton(lab, "", func() {
				r.ask("Stop "+svc+" and retry?", []string{svc + " runs on the old server and its files changed during the check. It is stopped there and added to the stop list, so a rollback starts it again with the other services. Then this part runs again."}, "Stop and retry", false, func() {
					o.Post(map[string]any{"action": "stop-service-and-retry", "part": p.Part, "service": svc}, nil)
				})
			}))
		}
		if len(row.Children) > 0 {
			box.Children = append(box.Children, row)
		}
	}
	box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderSides: &[4]bool{false, false, true, false}, Border: x.Theme.Line, BorderW: 1, Padding: ui.Insets{Bottom: 6}}
	}
	return box
}

// cfPauseCard is cfPauseCard (rule 299): what the part found, and its
// answers.
func (r *Replicate) cfPauseCard(p *CfPause, o cfOpts) ui.Widget {
	nb := 0
	for _, f := range p.Findings {
		if f.Severity == "blocking" {
			nb++
		}
	}
	nm := len(p.Findings) - nb
	what := p.Title
	if what == "" {
		what = "this part"
	}
	head := ui.HBox(8, ui.Text("Needs you: "+what, 13, ui.WeightBold, ui.ToneText))
	head.Align = ui.AlignCenter
	if nb > 0 {
		head.Children = append(head.Children, newBadge(itoa(nb)+" must be fixed", "danger"))
	}
	if nm > 0 {
		head.Children = append(head.Children, newBadge(itoa(nm)+" can be accepted", "warning"))
	}
	box := ui.VBox(8, head)
	if p.Summary != "" {
		box.Children = append(box.Children, formHelp(p.Summary))
	}
	shown := p.Findings
	if len(shown) > 25 {
		shown = shown[:25]
	}
	for _, f := range shown {
		box.Children = append(box.Children, r.cfFindingItem(f, o, p))
	}
	if len(p.Findings) > 25 {
		rest := p.Findings[25:]
		box.Children = append(box.Children, ui.NewLinkButton(itoa(len(rest))+" more", func() {
			list := ui.VBox(8)
			for _, f := range rest {
				list.Children = append(list.Children, r.cfFindingItem(f, o, p))
			}
			d := ui.NewDrawer("Needs you: "+what, list)
			d.Width = 620
			d.Open(r.ctx)
		}))
	}
	if p.OffWait != nil {
		box.Children = append(box.Children, r.cfOffFacts(p.OffWait))
	}
	if !o.ReadOnly {
		if p.OffWait != nil {
			box.Children = append(box.Children, r.cfOffActions(p, o))
		} else {
			row := ui.HBox(8)
			row.Wrap = true
			row.Children = append(row.Children, ui.PrimaryButton("Retry this part", func() {
				o.Post(map[string]any{"action": "retry-part", "part": p.Part}, nil)
			}))
			if p.CanContinue && !o.NoContinue {
				fs := p.Findings
				row.Children = append(row.Children, ui.SecondaryButton("Continue anyway…", "", func() {
					n := len(fs)
					lines := []string{"The cutover goes on as if \"" + what + "\" passed. These differences are accepted and written to the job log, the cutover record, the migration history and the after-cutover report, with your name and this console:"}
					for i, f := range fs {
						if i == 12 {
							lines = append(lines, "and "+itoa(n-12)+" more")
							break
						}
						t := f.Path
						if t == "" {
							t = f.Title
						}
						lines = append(lines, "• "+t)
					}
					word := "differences"
					if n == 1 {
						word = "difference"
					}
					r.ask("Continue anyway with "+itoa(n)+" "+word+"?", lines, "Continue anyway", false, func() {
						var ids []string
						for _, f := range fs {
							ids = append(ids, f.ID)
						}
						o.Post(map[string]any{"action": "continue-anyway", "part": p.Part, "accept": ids}, nil)
					})
				}))
			}
			rt := o.RollText
			if rt == "" {
				rt = "Roll back…"
			}
			about := o.RollAbout
			if about == "" {
				about = "The old server's services start again and its job pauses. Nothing on this computer is switched. Cut over again later runs every step."
			}
			row.Children = append(row.Children, ui.SecondaryButton(rt, "", func() {
				r.ask("Roll back the cutover?", []string{about}, "Roll back", false, func() {
					o.Post(map[string]any{"action": "roll-back"}, nil)
				})
			}))
			box.Children = append(box.Children, row)
		}
	}
	box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fffaf0"), ui.TwinFill), Border: ui.Hex("#f0cf8a"), BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
	}
	return box
}

// cfOffFacts is cfOffFacts (rule 305).
func (r *Replicate) cfOffFacts(w *CfOffWait) ui.Widget {
	now := r.Now()
	when := func(t string) string {
		if rpTime(t) == "" {
			return ""
		}
		return FmtWhen(t, now, true)
	}
	waited := ""
	if w.WaitedSec > 0 {
		waited = rpAge(float64(w.WaitedSec))
		if w.Windows > 1 {
			waited += " (" + itoa(w.Windows) + " waits)"
		}
	}
	box := ui.VBox(4)
	for _, kv := range [][2]string{{"Still answering", w.Answering}, {"Answering since", when(w.AnsweringSince)}, {"Asked to shut down", when(w.AskedAt)}, {"Waited", waited}, {"Its agent says", w.AgentSays}} {
		if kv[1] == "" {
			continue
		}
		k := ui.Text(kv[0], 12, ui.WeightSemibold, ui.ToneMuted)
		k.Base().FixedW = 140
		v := ui.Text(kv[1], 12.5, ui.WeightNormal, ui.ToneText)
		v.Wrap = true
		row := ui.HBox(10, k, grow(v))
		row.Align = ui.AlignStart
		box.Children = append(box.Children, row)
	}
	return box
}

// cfOffActions is cfOffActions: Keep waiting, Force power off, I turned it
// off myself and Roll back.
func (r *Replicate) cfOffActions(p *CfPause, o cfOpts) ui.Widget {
	w := p.OffWait
	wrap := ui.VBox(8)
	row := ui.HBox(8)
	row.Wrap = true
	row.Children = append(row.Children, ui.PrimaryButton("Keep waiting", func() {
		o.Post(map[string]any{"action": "keep-waiting", "part": p.Part}, nil)
	}))
	canForce := len(w.Ways) > 0 || w.CanTypeBMC
	panel := ui.VBox(8)
	panel.Hidden = true
	if canForce {
		row.Children = append(row.Children, ui.SecondaryButton("Force power off…", "", func() {
			panel.Hidden = !panel.Hidden
			r.relayout()
		}))
	}
	row.Children = append(row.Children, ui.SecondaryButton("I turned it off myself", "", func() {
		r.ask("Check that the old server is off?", []string{"The cutover checks three times, ten seconds apart, that nothing of the old server answers, then carries on with the next step. If it still answers, it waits for you again."}, "Check and continue", false, func() {
			o.Post(map[string]any{"action": "turned-off", "part": p.Part}, nil)
		})
	}))
	rb := ui.SecondaryButton("Roll back…", "", func() { r.openRollback(o.Agent, o.Job) })
	row.Children = append(row.Children, rb)
	wrap.Children = append(wrap.Children, row)
	if !canForce {
		wrap.Children = append(wrap.Children, formHelp("This console knows no power control of the old server. Turn it off there (its power button, its iDRAC or iLO, or its host), then choose I turned it off myself."))
		return wrap
	}
	type opt struct {
		id, label   string
		needsSignIn bool
		way         bool
	}
	var opts []opt
	hasRedfish := false
	for _, x := range w.Ways {
		opts = append(opts, opt{x.ID, x.Label, x.NeedsSignIn, true})
		if x.ID == "redfish" {
			hasRedfish = true
		}
	}
	if w.CanTypeBMC && !hasRedfish {
		opts = append(opts, opt{"type", "Type its iDRAC or iLO", false, false})
	}
	pick := opts[0].id
	addr := formInput("", 0)
	user := formInput("", 0)
	pass := formInput("", 0)
	pass.Password = true
	addrF := wideField("iDRAC or iLO address", addr)
	fields := ui.HBox(8, grow(addrF), grow(wideField("User name", user)), grow(wideField("Password", pass)))
	fields.Align = ui.AlignEnd
	keep := formHelp("The account is used for this and kept only while the application runs, unless Remember sign-ins is on. It works from a workgroup computer too.")
	thumb := ""
	cert := ui.NewCheckbox("", false, nil)
	cert.Base().Hidden = true
	var segs []*ui.Button
	sync := func() {
		var cur opt
		for i, x := range opts {
			if x.id == pick {
				cur = x
			}
			if i < len(segs) {
				segs[i].Selected = x.id == pick
			}
		}
		bmc := pick == "type" || pick == "redfish"
		fields.Hidden = !bmc || (pick == "redfish" && cur.way && !cur.needsSignIn)
		addrF.Base().Hidden = pick != "type"
		keep.Base().Hidden = !bmc
		r.relayout()
	}
	if len(opts) > 1 {
		seg := ui.HBox(0)
		for _, x := range opts {
			id := x.id
			b := ui.SecondaryButton(x.label, "", func() { pick = id; sync() })
			segs = append(segs, b)
			seg.Children = append(seg.Children, b)
		}
		panel.Children = append(panel.Children, seg)
	} else {
		panel.Children = append(panel.Children, formHelp(opts[0].label))
	}
	panel.Children = append(panel.Children, fields, keep, cert)
	loss := "No services were stopped for this cutover, so anything written on the old server since its final copy is lost."
	if w.Quiet {
		svc := ""
		if len(w.Services) > 0 {
			svc = " (" + strings.Join(w.Services, ", ") + ")"
		}
		loss = "The old server's services" + svc + " were stopped before its final copy, so the copy has everything they wrote. Data written on it since the final copy is lost only where another program kept writing (logs, for example)."
	}
	goB := ui.PrimaryButton("Turn it off…", func() {
		method := "redfish"
		if pick == "vm" {
			method = "vm"
		}
		body := map[string]any{"action": "force-off", "part": p.Part, "method": method, "confirmed": true}
		if method == "redfish" {
			if pick == "type" {
				a := strings.TrimSpace(addr.Value)
				if a == "" {
					r.setNote("Type the address of its iDRAC or iLO.", true)
					return
				}
				body["bmc"] = a
			}
			if strings.TrimSpace(user.Value) != "" || pass.Value != "" {
				body["bmcUser"], body["bmcPassword"] = strings.TrimSpace(user.Value), pass.Value
			}
			if thumb != "" && cert.Checked {
				body["bmcThumbprint"] = thumb
			}
		}
		r.ask("Turn the old server off now?", []string{"It is turned off at once, like holding its power button: Windows does not finish shutting down.", loss, "Then the cutover checks that nothing of it answers and carries on."}, "Turn it off", true, func() {
			o.Post(body, func(err error, out map[string]any) {
				pass.Value = ""
				if err == nil && out != nil {
					if c, ok := out["certificate"].(map[string]any); ok {
						thumb, _ = c["thumbprint"].(string)
						cert.Checked = false
						cert.Text = "I checked the controller certificate (" + thumb + "). Then choose Turn it off again and type the password again."
						cert.Base().Hidden = false
						r.relayout()
					}
				}
			})
		})
	})
	goB.DangerFill = true
	panel.Children = append(panel.Children, ui.HBox(8, goB))
	wrap.Children = append(wrap.Children, panel)
	sync()
	return wrap
}

// rpLiveSteps is #rpLiveSteps: the cutover of this job, when it is this
// console's live cutover.
func (r *Replicate) rpLiveSteps(agent, job string) []ui.Widget {
	cv := r.rpLiveCutoverFor(agent, job)
	if cv == nil || cv.Job != job {
		return nil
	}
	return []ui.Widget{ui.Text("Cut over", 13, ui.WeightBold, ui.ToneText), r.lcTimeline(cv, lcOpts{Agent: agent, Job: job})}
}

// rpHoldCard is renderRpHold: a source agent's own cutover that waits
// after its final round failed.
func (r *Replicate) rpHoldCard(agent, job string, j RpJob) []ui.Widget {
	if len(j.Status.Hold) == 0 || string(j.Status.Hold) == "null" {
		return nil
	}
	var h CfPause
	if json.Unmarshal(j.Status.Hold, &h) != nil {
		return nil
	}
	return []ui.Widget{r.cfPauseCard(&h, cfOpts{NoContinue: true, RollAbout: "The old server's services start again and the job carries on replicating. Cut over again when the cause is fixed.", Post: func(body map[string]any, done func(error, map[string]any)) {
		r.jobAction(agent, job, body["action"].(string), nil)
	}})}
}

// RpAlsoStatus is replTargetStatus: one more target's state.
type RpAlsoStatus struct {
	ID            string `json:"id"`
	Address       string `json:"address"`
	State         string `json:"state"`
	RecoveryPoint string `json:"recoveryPoint"`
	Error         string `json:"error"`
	FullNext      bool   `json:"fullNext"`
	LastSent      int64  `json:"lastSent"`
	Disks         []struct {
		Target  string       `json:"target"`
		Forward *DiskForward `json:"forward"`
	} `json:"disks"`
}

// rpForwardText is rpForwardText.
func rpForwardText(f *DiskForward, now time.Time) string {
	if f == nil {
		return ""
	}
	switch f.State {
	case "done":
		return "Passed on " + FmtWhen(f.At, now, false)
	case "running":
		t := "Passing on now"
		if f.Chunks > 0 {
			t += " (" + itoa(f.Done*100/f.Chunks) + "%)"
		}
		return t
	case "failed":
		return "Not passed on yet; it tries again after the next round"
	case "waiting":
		return "Passed on after its first whole round"
	}
	return f.State
}

// rpAlsoBox is rpRenderAlso: Other targets and their state.
func (r *Replicate) rpAlsoBox(j RpJob) []ui.Widget {
	if len(j.Spec.Also) == 0 {
		return nil
	}
	now := r.Now()
	status := map[string]RpAlsoStatus{}
	for _, s := range j.Status.Also {
		status[s.ID] = s
	}
	var rows [][]ui.Widget
	for _, raw := range j.Spec.Also {
		var t struct {
			ID       string     `json:"id"`
			Name     string     `json:"name"`
			Receiver RpReceiver `json:"receiver"`
		}
		if json.Unmarshal(raw, &t) != nil {
			continue
		}
		s, ok := status[t.ID]
		if !ok {
			s.State = "new"
		}
		name := t.Name
		if name == "" {
			name = "Target"
		}
		addr := s.Address
		if addr == "" {
			addr = t.Receiver.Address
		}
		who := ui.VBox(1, ui.Text(name, 12.5, ui.WeightNormal, ui.ToneText), ui.Text(addr, 11.5, ui.WeightNormal, ui.ToneMuted))
		label := map[string]string{"ok": "In sync", "failed": "Missed the last round", "held": "Held on the target", "new": "Waiting for its first round"}[s.State]
		if label == "" {
			label = s.State
		}
		tone := "warning"
		switch s.State {
		case "ok":
			tone = "good"
		case "failed":
			tone = "danger"
		}
		stc := ui.VBox(3, newBadge(label, tone))
		if s.Error != "" {
			e := s.Error
			stc.Children = append(stc.Children, ui.NewLinkButton("Details", func() {
				d := ui.NewDrawer(name+": last error", rdyText(e, ui.ToneText))
				d.Width = 480
				d.Open(r.ctx)
			}))
		}
		if s.FullNext && s.State != "new" {
			stc.Children = append(stc.Children, formHelp("Its next round compares every chunk, so it catches up by itself."))
		}
		rp := ""
		if rpTime(s.RecoveryPoint) != "" {
			rp = FmtWhen(s.RecoveryPoint, now, false)
		}
		sent := ""
		if s.LastSent > 0 {
			sent = BytesShort(float64(s.LastSent))
		}
		fw := ui.VBox(2)
		if then := t.Receiver.Then; then != nil && then.Address != "" {
			fw.Children = append(fw.Children, ui.Text(then.Address, 12, ui.WeightNormal, ui.ToneText))
			for _, d := range s.Disks {
				if d.Forward != nil {
					l := ui.Text(d.Target+": "+rpForwardText(d.Forward, now), 11.5, ui.WeightNormal, ui.ToneMuted)
					if d.Forward.State == "failed" {
						l.Tone = ui.ToneBad
					}
					l.Base().Tooltip = d.Forward.Error
					fw.Children = append(fw.Children, l)
				}
			}
		} else {
			fw.Children = append(fw.Children, ui.Text("Keeps them", 12, ui.WeightNormal, ui.ToneText))
		}
		rows = append(rows, []ui.Widget{who, stc, ui.Text(rp, 12, ui.WeightNormal, ui.ToneText), ui.Text(sent, 12, ui.WeightNormal, ui.ToneText), fw})
	}
	return []ui.Widget{ui.Text("Other targets", 13, ui.WeightBold, ui.ToneText), simpleTable([]string{"Target", "State", "Recovery point", "Sent last round", "Passes on to"}, rows)}
}

// lcRowView is lcRowView: the live cutover a job row shows, while it runs
// or after it stopped until the job replicates again or is rolled back.
func (r *Replicate) lcRowView(agent string, j RpJob) *LcView {
	cv := r.rpLiveCutoverFor(agent, j.Spec.ID)
	if cv == nil || cv.Job != j.Spec.ID || cv.Agent != "" && cv.Agent != agent {
		return nil
	}
	if cv.Running || r.lcRestartOf(agent, cv) != "" {
		return cv
	}
	s := j.Status.State
	if cv.Error != "" && !cv.Done && rpTime(cv.RolledBack) == "" && (s == "cut-over" || s == "cutting-over" || s == "paused") {
		return cv
	}
	return nil
}

// progressFor is the Progress cell: lcRowCell while a live cutover shows,
// otherwise the job's own progress.
func (r *Replicate) progressFor(agent string, j RpJob, meter *RateMeter) rpProgress {
	cv := r.lcRowView(agent, j)
	if cv == nil {
		return rpProgressOf(j, meter, r.Now())
	}
	pr := lcProgress(cv)
	if lost := r.lcAway(agent, cv); lost != nil {
		return rpProgress{Hide: true, Word: "Cutover: no answer", Line: r.lostText(lost)}
	}
	if away := r.cutAway(j); cv.Running && away != "" {
		last := "starting"
		if pr.Run != nil {
			last = lcShort(*pr.Run)
		}
		return rpProgress{Hide: true, Word: "Target restarting or away", Line: away + " does not answer now. It restarts at the end of a cutover and then runs as the moved server. The last it said was: " + last + "."}
	}
	if name := r.lcRestartOf(agent, cv); name != "" {
		return rpProgress{Hide: true, Word: "Restart target to finish", Line: name + " is prepared to start as the old server. Open the job and choose Restart."}
	}
	stopped := !cv.Running
	waits := cv.Paused != nil && stopped && !cv.Done
	p := rpProgress{Pct: pr.Pct, Tone: "active"}
	var sub *LcStage
	if pr.Run != nil && !stopped {
		s := lcStageOf(*pr.Run)
		sub = &s
	}
	step := "Step " + itoa(pr.Index+1) + " of " + itoa(pr.Total)
	switch {
	case waits:
		p.Word, p.Tone = "Cutover needs you", "warning"
	case stopped:
		p.Word, p.Tone = "Cutover stopped", "danger"
	default:
		p.Word = step
		if sub != nil {
			p.Word += " · " + sub.Label
		}
		p.Keep = []string{itoa(pr.Pct) + "%"}
	}
	line := "Starting the cutover"
	if stopped {
		at := "a step"
		if pr.Run != nil {
			at = pr.Run.Title
		}
		line = "Stopped at " + at + ". " + cv.Error
	} else if pr.Run != nil {
		line = pr.Run.Title
		if sub != nil {
			line += " · " + sub.Label
			if sub.Detail != "" {
				line += ": " + sub.Detail
			}
		} else if pr.Run.Detail != "" {
			line += ": " + pr.Run.Detail
		}
	}
	p.Line = line
	return p
}

// AskCloseDuringCutover asks before the window closes while a live cutover
// runs on this computer (the page's beforeunload): closed runs when the
// question goes away, leave when the person closes anyway.
func AskCloseDuringCutover(x *ui.Ctx, closed, leave func()) {
	var d *ui.Dialog
	stay := ui.SecondaryButton("Keep it open", "", func() { d.Close() })
	ok := ui.PrimaryButton("Close anyway", func() { d.Close(); leave() })
	ok.DangerFill = true
	d = ui.NewDialog("Close during the live cutover?", ui.VBox(8,
		vrText("A live cutover is running. Closing stops it at the current step."),
		vrText("Open the application again to continue it from there.")), stay, ok)
	d.OnClose = closed
	d.Show(x)
}
