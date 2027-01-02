package screens

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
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
	// Disarmed: only the Restart button starts it as the moved server, as a
	// restart in Windows would start its own Windows. StartedAgain: the old
	// server was seen running after its last copy (rule 672).
	Disarmed     bool   `json:"disarmed"`
	StartedAgain string `json:"startedAgain"`
	// CameBack: the old server answered again during this cutover.
	CameBack string `json:"cameBack"`
	// Failover: the old server was down, so its job knows no cutover.
	Failover bool `json:"failover"`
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
		Files []string `json:"files"` // every late file, where Items name a few (rule 742)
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
	// NoAnswer is since when the old server is silent (rule 709).
	NoAnswer string `json:"noAnswer"`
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
	case d.BytesDone > 0 && d.FilesChanged > 0:
		// More was copied than was counted, so the files say how far it is.
		return math.Min(1, float64(d.FilesCopied)/float64(d.FilesChanged))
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
			for _, d := range run.Drives {
				if rpTime(d.NoAnswer) != "" {
					eta = -1 // nothing is estimated while the old server is silent
				}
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

// lcStopAsked is a step that a person's Stop the cutover ended: stopped, not
// failed (rule 493).
func lcStopAsked(st LcStep) bool {
	return st.State == "failed" && strings.HasPrefix(st.Detail, "it was stopped as asked")
}

func lcStateText(st LcStep, next bool) string {
	if lcStopAsked(st) {
		return "Stopped"
	}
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
	return XferDuration(float64(sec)) + " left"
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
			// The page says it in a notice: the details may be scrolled away
			// from their own line, and a press would seem to do nothing.
			if err != nil {
				r.notice(err.Error(), true)
			}
			if done != nil {
				done(err, out)
			}
		})
		r.load()
	}()
}

// notice says text in a notice; a bad one stays until it is dismissed.
func (r *Replicate) notice(text string, bad bool) {
	if r.ctx != nil && r.ctx.UI != nil && r.ctx.UI.Notice != nil {
		r.ctx.UI.Notice(text, bad)
		return
	}
	r.setNote(text, bad)
}

// tell is notice for words that name their server: they must not stand under
// another row of the list, so the details' line goes.
func (r *Replicate) tell(text string, bad bool) {
	r.note = ""
	r.notice(text, bad)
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

func askDialog(x *ui.Ctx, title string, text []string, button string, _ bool, fn func()) {
	cfmAskAlert(x, title, "", text, button, fn)
}

// rpLateWords points to the cutover's warnings, which name every late file;
// the agent's own words name only the last drive's (rule 742).
const rpLateWords = "Some files were saved on the old server too late for the copy. The warnings of the cutover name them, for every drive."

var rpLateSaid = regexp.MustCompile(`Saved on this server after [\s\S]*?This server still has it\.`)

// rpLateSteps: the job's cutover lists the late files itself.
func (r *Replicate) rpLateSteps(agent, job string) bool {
	cv := r.rpLiveCutoverFor(agent, job)
	if cv == nil || cv.Job != job {
		return false
	}
	for _, s := range cv.Steps {
		if s.ID == "shutdown" && s.Warnings != nil && s.Warnings.Count > 0 {
			return true
		}
	}
	return false
}

// jobMessage is rpJobMessage with the late files named where they all are.
func (r *Replicate) jobMessage(a RpAgentRow, j RpJob) string {
	m := rpJobMessage(a, j, r.Now())
	if rpLateSaid.MatchString(m) && r.rpLateSteps(a.ID, j.Spec.ID) {
		m = strings.TrimSpace(rpLateSaid.ReplaceAllLiteralString(m, rpLateWords))
	}
	return m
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
	if !known {
		look = lcPillLooks[""]
	}
	if lcStopAsked(st) {
		look = lcPillLooks["needs-you"]
	}
	p := &lcPill{num: num, name: lcShort(st), sum: sum, look: look, dashed: st.State == "skipped"}
	p.Tooltip = st.Title
	if st.About != "" {
		p.Tooltip += " (" + st.About + ")"
	}
	if st.Detail != "" {
		p.Tooltip += ": " + st.Detail
	}
	return p
}

// lcPillLooks is .lc-tl-steps' colors by step state.
var lcPillLooks = map[string]lcPillLook{
	"":          {"#f8f9fb", "#d6dce5", "#344054", "#e8edf4", "#344054", "#52647c"},
	"done":      {"#e9f6ee", "#a7d8b8", "#1d6b43", "#1d8a52", "#ffffff", "#1d6b43"},
	"running":   {"#eff6ff", "#2563eb", "#1d4ed8", "#2563eb", "#ffffff", "#1d4ed8"},
	"skipped":   {"#f6f8fb", "#d6dce5", "#6a7b92", "#e8edf4", "#344054", "#52647c"},
	"failed":    {"#fff4f3", "#f1b3ad", "#9b2c22", "#c2413a", "#ffffff", "#9b2c22"},
	"needs-you": {"#fff8e6", "#e8c36a", "#7a4b00", "#a15c00", "#ffffff", "#7a4b00"},
}

func lcBar(pct int, tone string) ui.Widget {
	return &progressBar{Pct: pct, Tone: tone, Known: true, Thick: true}
}

// lcDone is lcDone: a cutover that finished here and was not rolled back.
func lcDone(cv *LcView) bool { return cv != nil && cv.Done && rpTime(cv.RolledBack) == "" }

// lcCopying is a cutover whose last copy isn't done: nothing to finish yet
// (rule 709).
func lcCopying(cv *LcView) bool {
	if cv == nil || lcDone(cv) {
		return false
	}
	for _, s := range cv.Steps {
		if s.ID == "drives" && s.State != "done" && s.State != "skipped" {
			return true
		}
	}
	return false
}

// calledOff is rpCalledOff: a failover that ended because the old server came
// back before this computer started in its place (rule 710).
func (cv *LcView) calledOff() bool {
	return cv != nil && cv.Failover && !cv.Running && !cv.Done && rpTime(cv.RolledBack) == "" && lcOnAgain(cv) != "|"
}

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
		right = "Final copy " + XferDuration(pr.Eta) + " left"
	}
	rt := lcLine(right, 12, ui.WeightNormal, "#41526a")
	rt.Base().Tooltip = when
	chip := newBadge(state, chipTone)
	if cv.Running && lost == nil {
		chip.Colors = ui.ChipColors{Ink: ui.Hex("#1f4f9d"), Fill: ui.Hex("#eef4ff"), Border: ui.Hex("#b9cdf2")}
	}
	head := ui.HBox(8, lcLine(title, 13.5, ui.WeightBold, "#1b2942"), chip, ui.Spacer(), rt)
	head.Align = ui.AlignCenter
	if ready != "" {
		tone = "good" // the bar is full and green: only the restart is left
	}
	barTone := map[string]string{"good": "good", "warning": "warning", "danger": "danger"}[tone]
	box := ui.VBox(8, head)
	// The button itself is in the pane's head, which never scrolls.
	if !o.Compact && lost == nil {
		if v := r.lcStopPart(o.Agent, cv); v != nil && (v.Bad || !v.Go) {
			box.Children = append(box.Children, lcStopNote(v))
		}
	}
	if down := r.lcDownNote(cv, o.Agent, lost != nil, rolled); down != "" {
		if cv.Done || cv.Running {
			box.Children = append(box.Children, lcNote(down))
		} else {
			box.Children = append(box.Children, lcBad(down))
		}
	}
	box.Children = append(box.Children, lcBar(pr.Pct, barTone))
	steps := ui.HBox(4.2)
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
	// A step that is over keeps its warnings in sight (rule 729).
	for _, st := range cv.Steps {
		w := st.Warnings
		if w == nil || w.Count <= 0 || st.State == "running" || st.State == "needs-you" || rolled {
			continue
		}
		first := ""
		if len(w.Items) > 0 {
			first = w.Items[0]
		}
		chip := r.lcWarnChip(st, o.Agent, cv.Job)
		row := ui.HBox(6, chip, lcNote(lcShort(st)+": "+first))
		if w.Count > 1 || len(w.Files) > 5 { // the others open from beside the first (rules 732 and 742)
			row.Children = append(row.Children, ui.NewLinkButton("Show all", chip.open))
		}
		row.Align = ui.AlignStart
		box.Children = append(box.Children, row)
	}
	if lost != nil {
		box.Children = append(box.Children, r.lcAwayBox(o.Agent, cv.Job, lost))
	} else if ready != "" && !o.Compact {
		box.Children = append(box.Children, r.lcRestartBox(o.Agent, cv, ready))
	} else if run := pr.Run; run != nil {
		nb := ui.VBox(4, bodyText(run.Title, 14, ui.WeightSemibold, "#1b2942"))
		if run.About != "" {
			nb.Children = append(nb.Children, lcNote(run.About))
		}
		if run.State == "running" || run.State == "needs-you" {
			nb.Children = append(nb.Children, r.lcStageBox(*run, o, cv.Job))
		} else if run.Detail != "" {
			nb.Children = append(nb.Children, lcNote(run.Detail))
		}
		if len(run.Drives) > 0 && !o.Compact {
			var cards []ui.Widget
			for _, d := range run.Drives {
				cards = append(cards, lcDriveCard(d, now))
			}
			nb.Children = append(nb.Children, newAutoGrid(210, 8, cards...))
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
			nb.Children = append(nb.Children, lcNote("Rolled back "+FmtWhen(cv.RolledBack, now, false)+": the old server runs again. The next Cut over runs every step from the start."))
		} else if run.State == "failed" && cv.Error != "" && !cv.Running {
			msg := "Cut over stopped: " + lcEnded(cv.Error)
			if !strings.Contains(cv.Error, "Continue the cutover") && !strings.Contains(cv.Error, "Choose Roll back the move") && !strings.Contains(cv.Error, "Choose Start drive copies") {
				msg += " Fix it and choose Continue the cutover: done steps are skipped."
			}
			nb.Children = append(nb.Children, lcBad(msg))
			if !o.NoFix && o.Agent != "" {
				nb.Children = append(nb.Children, r.lcFixButton(o.Agent, cv.Job))
			}
		}
		nb.StyleFn = lcNowStyle(run.State)
		box.Children = append(box.Children, nb)
	} else if rolled {
		box.Children = append(box.Children, lcNote("Rolled back "+FmtWhen(cv.RolledBack, now, false)+": the old server runs again. The next Cut over runs every step from the start."))
	} else if proof := lcProof(cv); proof != nil && !o.Compact {
		// The proof stays: when each drive had its last copy and what was
		// checked after it (rule 381).
		pf := ui.VBox(4, bodyText("Final copy of the drives", 14, ui.WeightSemibold, "#1b2942"), lcChecksList(proof))
		pf.StyleFn = lcNowStyle("done")
		box.Children = append(box.Children, pf)
	} else if cv.Error != "" && !cv.Running {
		box.Children = append(box.Children, lcBad("Cut over stopped: "+lcEnded(cv.Error)))
		if !o.NoFix && o.Agent != "" {
			box.Children = append(box.Children, r.lcFixButton(o.Agent, cv.Job))
		}
	}
	if !o.Compact {
		all := cv.Steps
		more := foldText("Every step in full", 12, false, "#1f5fbf", func() {
			list := &lcChecks{numbered: true}
			for _, st := range all {
				t := st.Title
				if st.About != "" {
					t += " (" + st.About + ")"
				}
				if st.Detail != "" {
					t += ": " + st.Detail
				}
				mark := map[string]string{"done": "ok", "failed": "fail", "running": "run"}[st.State]
				if lcStopAsked(st) {
					mark = ""
				}
				list.add(mark, lcStateText(st, false), t)
			}
			d := ui.NewDrawer("Every step in full", list)
			d.Width = 560
			d.Open(r.ctx)
		})
		box.Children = append(box.Children, ui.HBox(0, more, ui.Spacer()))
	}
	pad := 10.0
	if o.Compact {
		pad = 8
	}
	lcCard(box, "#fbfcfe", "#dbe3ed", pad)
	if !o.Compact {
		paneIcons(box)
	}
	return box
}

func rdyText(t string, tone ui.Tone) ui.Widget {
	l := ui.Text(t, 12.5, ui.WeightNormal, tone)
	l.Wrap = true
	return l
}

// lcFixButton is lcFix's one button: Continue whenever the job's own Cut
// over button would open its window, otherwise Roll back or Check again.
func (r *Replicate) lcFixButton(agent, job string) ui.Widget {
	_, j, ok := r.job(agent, job)
	var b *ui.Button
	back := j.Status.State == "cut-over"
	was := r.rpLiveCutoverFor(agent, job)
	switch {
	case ok && was.calledOff():
		b = ui.PrimaryButton(r.copiesFix(j), func() { r.startCopies(agent, job) })
	case back && was != nil && rpTime(was.StartedAgain) != "":
		// What it wrote since would be lost by going on (rule 672).
		b = ui.PrimaryButton("Roll back the move…", func() { r.openRollback(agent, job) })
	case ok && r.canOpenCut(agent, job, j):
		b = ui.PrimaryButton("Continue the cutover…", func() {
			if _, now, ok := r.job(agent, job); ok && r.canOpenCut(agent, job, now) {
				r.openCutForm(agent, job)
			}
		})
	case back:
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
	return can && !r.cutOff(agent, job) && (!done || resume) && !busy && !r.busy && !rpCutAsked(j) && !r.lvRunning(agent, job, j)
}

// cutOff hides Cut over after a failover that the old server called off:
// the next step is to go on copying (rules 710, 717).
func (r *Replicate) cutOff(agent, job string) bool {
	return r.rpLiveCutoverFor(agent, job).calledOff()
}

// lvRunning says this job's own live cutover runs now.
func (r *Replicate) lvRunning(agent, job string, j RpJob) bool {
	cv, pl := r.rpLiveCutoverFor(agent, job), r.net.livePlanFor(agent, j)
	return cv != nil && pl != nil && cv.Job == pl.Job && cv.Running
}

// lvCopying is lcCopying for the cutover the job's details show.
func (r *Replicate) lvCopying(agent, job string, j RpJob) bool {
	cv, pl := r.rpLiveCutoverFor(agent, job), r.net.livePlanFor(agent, j)
	return cv != nil && pl != nil && cv.Job == pl.Job && lcCopying(cv)
}

// lcWarnChip is .lc-warn-chip: how many warnings a step has; it opens them.
func (r *Replicate) lcWarnChip(st LcStep, agent, job string) *chipLink {
	w := *st.Warnings
	return newChipLink(rpPlural(int64(w.Count), "warning"), "warning", func() {
		sub := rpPlural(int64(w.Count), "warning")
		if w.Count > len(w.Items) {
			sub += " · the first " + itoa(len(w.Items)) + " are listed; the job log has every one"
		}
		list := ui.VBox(5)
		for _, t := range w.Items {
			list.Children = append(list.Children, rdyText(t, ui.ToneText))
		}
		if len(w.Files) > 0 {
			l := ui.Text(strings.Join(w.Files, "\n"), 12, ui.WeightNormal, ui.ToneText)
			l.Wrap, l.Mono = true, true
			list.Children = append(list.Children, rdyText(rpPlural(int64(len(w.Files)), "file")+" in full:", ui.ToneText), l)
		}
		var foot []ui.Widget
		if agent != "" {
			foot = append(foot, ui.SecondaryButton("Show log", "", func() { r.openJobLog(agent, job, true) }))
		}
		d := ui.NewDrawer("Warnings: "+lcShort(st), list, foot...).Cross(false)
		d.SetHead(nil, nil)
		d.SetSub(sub)
		d.Width = 520
		d.Open(r.ctx)
	})
}

// lcStageBox is lcStageBox: the running step's part.
func (r *Replicate) lcStageBox(run LcStep, o lcOpts, job string) ui.Widget {
	now := r.Now()
	st := lcStageOf(run)
	box := ui.VBox(6)
	if len(run.Stages) > 1 {
		var row []ui.Widget
		for i, it := range run.Stages {
			mark := itoa(i + 1)
			switch it.State {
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
			say := map[string]string{"done": "done", "running": "running now", "skipped": "not needed", "failed": "stopped", "needs-you": "needs you"}[it.State]
			if say == "" {
				say = "next"
			}
			p := &lcSubItem{mark: mark, text: lab, state: it.State}
			p.Tooltip = lab + ": " + say
			row = append(row, p)
		}
		box.Children = append(box.Children, lcSubRow(row))
	}
	lab := st.Label
	if lab == "" {
		lab = "Working"
	}
	head := ui.HBox(8, lcLine(lab, 14, ui.WeightBold, "#1b2942"), ui.Spacer())
	head.Align = ui.AlignCenter
	if w := run.Warnings; w != nil && w.Count > 0 {
		head.Children = append(head.Children, r.lcWarnChip(run, o.Agent, job))
	}
	if o.Agent != "" && !o.Compact {
		log := ui.NewLinkButton("Show log", func() { r.openJobLog(o.Agent, job, true) })
		log.Flush, log.Plain = true, true
		head.Children = append(head.Children, log)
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
	box.Children = append(box.Children, &progressBar{Pct: pct, Tone: map[string]string{"warning": "warning", "danger": "danger"}[tone], Known: frac >= 0 || !running, Thick: true})
	// The line keeps its height without facts, so nothing jumps.
	facts := ui.HBox(10)
	facts.Wrap, facts.RowGap = true, 2
	fact := func(v, ink string) {
		facts.Children = append(facts.Children, lcLine(v, 12, ui.WeightNormal, ink))
	}
	switch {
	case st.Total > 0:
		fact(lcOf(st)+" ("+itoa(int(math.Round(frac*100)))+"%)", "#1b2942")
	case st.Done > 0:
		fact(lcAmount(st.Done, st.Unit)+" so far", "#1b2942")
	}
	if running {
		if v := lcRate(st); v != "" {
			fact(v, "#1b2942")
		}
		if v := lcLeft(st.EtaSec); v != "" {
			fact(v, "#1b2942")
		}
		if t, ok := lcParse(st.StartedAt); ok {
			fact(lcClock(now.Sub(t).Seconds())+" in this part", "#52647c")
		}
	}
	if len(facts.Children) == 0 {
		fact(" ", "#1b2942")
	}
	box.Children = append(box.Children, facts)
	text := st.Detail
	if text == "" {
		text = run.Detail
	}
	if text == "" {
		text = lcWait[run.ID]
	}
	if text != "" {
		box.Children = append(box.Children, lcNote(text))
	}
	if len(st.Items) > 0 {
		var row []ui.Widget
		items := st.Items
		if len(items) > 30 {
			items = items[:30]
		}
		for _, it := range items {
			mark := map[string]string{"done": "✓", "failed": "!", "running": "…"}[it.State]
			if mark == "" {
				mark = "·"
			}
			lab := it.Label
			if lab == "" {
				lab = it.Name
			}
			say := map[string]string{"done": "stopped", "running": "stopping now", "failed": "did not stop"}[it.State]
			if say == "" {
				say = "waiting"
			}
			p := &lcSubItem{mark: mark, text: lab, state: it.State}
			p.Tooltip = lab + ": " + say
			row = append(row, p)
		}
		box.Children = append(box.Children, lcSubRow(row))
	}
	return lcCard(box, "#ffffff", "#dbe3ed", 8)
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
	} else if d.Method == "" && (d.Reason != "" || rpTime(d.NoAnswer) != "") {
		// It compares nothing while the old server is silent (rule 715).
		m = newBadge("No answer", "warning")
		m.Tooltip = "The old server does not answer, so nothing can be read from it."
	}
	word := map[string]string{"done": "Done", "failed": "Failed", "running": "Copying", "snapshot": "Taking a snapshot", "reading": "Reading changes", "copying": "Copying", "verifying": "Checking"}[d.State]
	if word == "" || rpTime(d.NoAnswer) != "" && d.State != "done" && d.State != "failed" {
		word = "Waiting"
	}
	if d.Kept {
		word = "Kept"
	}
	stTone := map[string]string{"done": "good", "failed": "danger"}[d.State]
	if stTone == "" {
		stTone = "neutral"
	}
	head := ui.HBox(4, lcLine(strings.ToUpper(d.Letter)+":", 14, ui.WeightBold, "#1b2942"), ui.Spacer(), m, newBadge(word, stTone))
	head.Align = ui.AlignCenter
	box := ui.VBox(6, head)
	if d.Kept {
		at := "an earlier attempt"
		if t := rpTime(d.CopiedAt); t != "" {
			at = FmtWhen(t, now, true)
		}
		box.Children = append(box.Children, lcNote("Copied at "+at+", kept: the old server's services stayed stopped and nothing changed on it since."))
	} else if d.Again != "" {
		box.Children = append(box.Children, lcNote("Copying again: "+d.Again+"."))
	}
	box.Children = append(box.Children, lcBar(int(math.Round(lcDriveFrac(d)*100)), map[string]string{"done": "good", "failed": "danger"}[d.State]))
	var kv [][2]string
	add := func(k, v string) {
		if v != "" {
			kv = append(kv, [2]string{k, v})
		}
	}
	if at, err := time.Parse(time.RFC3339Nano, rpTime(d.NoAnswer)); err == nil {
		add("Old server", "Not answering since "+clockOf(at.In(now.Location()), false))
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
		add("Time left", XferDuration(float64(d.EtaSec)))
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
	box.Children = append(box.Children, &lcFacts{rows: kv})
	if walk && d.Reason != "" {
		box.Children = append(box.Children, lcNote("Full check: "+d.Reason))
	}
	if d.State == "failed" && d.Error != "" {
		box.Children = append(box.Children, lcNote(d.Error))
	}
	line := map[string]string{"done": "#a7d8b8", "failed": "#f1b3ad"}[d.State]
	if line == "" {
		line = "#dbe3ed"
	}
	return lcCard(box, "#ffffff", line, 8)
}

// lcChecksList is lcChecksList: the checks after the final copy.
func lcChecksList(checks []LcCheck) ui.Widget {
	box := &lcChecks{}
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
		box.add(map[string]string{"passed": "ok", "failed": "fail", "running": "run"}[c.State], word, t)
	}
	return box
}

// lcReusedList is lcReusedList: the checks made ahead (rule 306).
func lcReusedList(steps []LcStep, now time.Time) ui.Widget {
	box := ui.VBox(2.1)
	for _, st := range steps {
		for _, r := range st.Reused {
			var t string
			ink := "#334156"
			if r.Reused {
				t = "✓ " + r.Label + ": checked at " + FmtWhen(r.At, now, true) + ", still valid."
			} else {
				t = "↻ " + r.Label + ": checked again"
				if r.Why != "" {
					t += ": " + r.Why
				}
				t += "."
				ink = "#8a5610"
			}
			box.Children = append(box.Children, bodyText(t, 11.5, ui.WeightNormal, ink))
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
	title := bodyText(t, 14, ui.WeightNormal, "#1b2942")
	head := ui.HBox(4, newBadge(sev, tone), grow(title))
	head.Align = ui.AlignCenter
	box := ui.VBox(2, head)
	if f.Old != nil || f.New != nil {
		box.Children = append(box.Children, lcNote("Old server: "+cfFacts(f.Old, now)+" · Copy: "+cfFacts(f.New, now)))
	}
	if f.Detail != "" && f.Detail != f.Title {
		box.Children = append(box.Children, lcNote(f.Detail))
	}
	if f.Why != "" {
		box.Children = append(box.Children, lcNote(f.Why))
	}
	if f.Evidence != "" {
		box.Children = append(box.Children, lcNote(f.Evidence))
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
	return newFindingBox(box, f.Severity == "blocking")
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
	head := ui.HBox(4, grow(bodyText("Needs you: "+what, 14, ui.WeightBold, "#1b2942")))
	head.Align = ui.AlignCenter
	if nb > 0 {
		head.Children = append(head.Children, newBadge(itoa(nb)+" must be fixed", "danger"))
	}
	if nm > 0 {
		head.Children = append(head.Children, newBadge(itoa(nm)+" can be accepted", "warning"))
	}
	box := ui.VBox(4, head)
	if p.Summary != "" {
		box.Children = append(box.Children, lcNote(p.Summary))
	}
	shown := p.Findings
	if len(shown) > 25 {
		shown = shown[:25]
	}
	if len(shown) > 0 {
		list := ui.VBox(6)
		for _, f := range shown {
			list.Children = append(list.Children, r.cfFindingItem(f, o, p))
		}
		box.Children = append(box.Children, list)
	}
	if len(p.Findings) > 25 {
		rest := p.Findings[25:]
		box.Children = append(box.Children, foldText(itoa(len(rest))+" more", 12, false, "#1f5fbf", func() {
			list := ui.VBox(6)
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
	return lcCard(box, "#ffffff", "#e8c36a", 8)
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
		waited = XferDuration(float64(w.WaitedSec))
		if w.Windows > 1 {
			waited += " (" + itoa(w.Windows) + " waits)"
		}
	}
	facts := &lcFacts{}
	for _, kv := range [][2]string{{"Still answering", w.Answering}, {"Answering since", when(w.AnsweringSince)}, {"Asked to shut down", when(w.AskedAt)}, {"Waited", waited}, {"Its agent says", w.AgentSays}} {
		if kv[1] != "" {
			facts.rows = append(facts.rows, kv)
		}
	}
	// .cf-off-facts stands 4 px lower than the card's other parts.
	box := ui.VBox(0, facts)
	box.Style.Padding.Top = 4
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
	part := ui.VBox(0, bodyText("Cut over", 14, ui.WeightBold, "#23334b"), r.lcTimeline(cv, lcOpts{Agent: agent, Job: job}))
	part.Style.Padding.Top = 7 // .rp-subhead
	return []ui.Widget{part}
}

// rpHoldCard is renderRpHold: a source agent's own cutover that waits
// after its final round failed.
func (r *Replicate) rpHoldCard(agent, job string, j RpJob) []ui.Widget {
	if len(j.Status.Hold) == 0 || string(j.Status.Hold) == "null" {
		return nil
	}
	var h CfPause
	if readJSON(j.Status.Hold, &h) != nil {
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
		if readJSON(raw, &t) != nil {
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
	if cv == nil || cv.Job != j.Spec.ID {
		return nil
	}
	if cv.Running || r.lcRestartOf(agent, cv) != "" {
		return cv
	}
	s := j.Status.State
	if cv.Error != "" && !cv.Done && rpTime(cv.RolledBack) == "" && (s == "cut-over" || s == "cutting-over" || s == "paused" && !r.lcCopiedSince(agent, j, cv)) {
		return cv
	}
	return nil
}

// cutPart is rpCutPart, for RpJob.cutPart.
func (r *Replicate) cutPart(agent string, j RpJob) string {
	if j.Status.State != "cut-over" {
		return ""
	}
	cv := r.lcRowView(agent, j)
	switch {
	case cv == nil || lcDone(cv):
	case cv.Running:
		return "running"
	case cv.Error != "" && r.lcRestartOf(agent, cv) == "":
		return "stopped"
	}
	return ""
}

// lcCopiedSince is lcCopiedSince: a cutover that stopped leaves its job
// paused. Once the job copied again after that, a later pause is the
// person's, not the cutover's (rule 670).
func (r *Replicate) lcCopiedSince(agent string, j RpJob, cv *LcView) bool {
	end, ok := lcParse(rpTime(cv.Finished))
	if !ok {
		return false
	}
	after := func(s string) bool {
		t, ok := lcParse(rpTime(s))
		return ok && t.After(end)
	}
	if after(j.Status.LastStart) {
		return true
	}
	if pl := r.net.livePlanFor(agent, j); pl != nil {
		for _, p := range pl.Pairs {
			if after(p.StartedAt) {
				return true
			}
		}
	}
	return false
}

// lcStartedAgain is since when the old server ran again after its last copy,
// while the job's cutover is neither finished nor rolled back, or "".
func lcStartedAgain(cv *LcView) string {
	if cv == nil || cv.Done || rpTime(cv.RolledBack) != "" {
		return ""
	}
	return rpTime(cv.StartedAgain)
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
		p := rpProgress{Hide: true, Word: restartReady, Line: name + " is prepared to start as the old server."}
		p.Fix, p.Run = r.lcRestartAct(agent, cv, name)
		return p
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
		p.Word, p.Tone = "Cutover needs you", "warning" // it waits, it did not fail (rule 677)
	case stopped:
		p.Word, p.Tone = "Cutover stopped", "danger"
	default:
		p.Word = "Cutover: starting"
		if pr.Run != nil {
			p.Word = "Cutover: " + lcShort(*pr.Run)
		}
		if sub != nil {
			step += " · " + sub.Label
		}
		if pr.Run != nil {
			for _, d := range pr.Run.Drives {
				if at := rpTime(d.NoAnswer); at != "" {
					p.Word, p.Tone = "Cutover: no answer", "warning"
					step = "Old server silent since " + rpClock(at, r.Now())
					break
				}
			}
		}
	}
	p.Side, p.Keep = step, []string{itoa(pr.Pct) + "%"}
	if !stopped && pr.Eta > 0 {
		p.Keep = append(p.Keep, XferDuration(pr.Eta)+" left")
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
	askClose(x, "Close during the live cutover?", []string{"A live cutover is running. Closing stops it at the current step.", "Open the application again to continue it from there."}, closed, leave)
}

// AskCloseBeforeCutover asks the same within the hour before a plan's
// cutover; soon is what CutSoon says (rule 572).
func AskCloseBeforeCutover(x *ui.Ctx, soon string, closed, leave func()) {
	askClose(x, "Close before the cutover?", []string{soon}, closed, leave)
}

func askClose(x *ui.Ctx, title string, paras []string, closed, leave func()) {
	var d *ui.Dialog
	stay := ui.PrimaryButton("Keep it open", func() { d.Close() })
	ok := ui.SecondaryButton("Close anyway", "", func() { d.Close(); leave() })
	body := ui.VBox(8)
	for _, p := range paras {
		body.Children = append(body.Children, vrText(p))
	}
	d = ui.NewDialog(title, body, stay, ok)
	d.OnClose = closed
	d.Show(x)
}
