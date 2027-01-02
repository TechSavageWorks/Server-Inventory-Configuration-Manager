package screens

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// localTargetID is this computer in the Targets list, as the page names it.
const localTargetID = "_local"

// rpFlow is rpRecvFlow: copies of a server arriving at this computer's
// receiver now.
type rpFlow struct {
	count int
	bps   float64
}

// rpHostOf is rpHostOf: an address without its port, in small letters.
func rpHostOf(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(s, "[") {
		if i := strings.Index(s, "]"); i > 1 {
			return s[1:i]
		}
	}
	if strings.Count(s, ":") == 1 {
		return s[:strings.Index(s, ":")]
	}
	return s
}

// baseName is the last part of a path.
func baseName(p string) string { return p[strings.LastIndexAny(p, `\/`)+1:] }

// rpFlowOf is rpRecvFlow for one server. The receiver knows a sender only
// by its IP address, and agents found by name are kept by name, so a copy
// also counts as this agent's when its target is one of its jobs' disks.
func rpFlowOf(rx *ReceiverNow, a RpAgentRow, now time.Time) *rpFlow {
	if rx == nil || !rx.Running {
		return nil
	}
	mine := map[string]bool{}
	for _, j := range a.Live.Jobs {
		for _, d := range j.Status.Disks {
			if t := strings.ToLower(d.Target); t != "" {
				mine[t], mine[baseName(t)] = true, true
			}
		}
	}
	host, name := rpHostOf(a.Address), rpHostOf(a.Name)
	var out *rpFlow
	for _, t := range rx.Transfers {
		if t.State != "running" {
			continue
		}
		peer, target := rpHostOf(t.Peer), strings.ToLower(t.Target)
		if !(peer != "" && (peer == host || peer == name)) && !(target != "" && (mine[target] || mine[baseName(target)])) {
			continue
		}
		when, err := time.Parse(time.RFC3339, t.Updated)
		if err != nil || now.Sub(when) > 2*time.Minute {
			continue
		}
		if out == nil {
			out = &rpFlow{}
		}
		out.count++
		out.bps += t.BytesPerSecond
	}
	return out
}

// attachFlows gives every server and its jobs what this computer's receiver
// takes in from it.
func (r *Replicate) attachFlows() {
	if r.state == nil {
		return
	}
	for i := range r.state.Agents {
		a := &r.state.Agents[i]
		a.flow = rpFlowOf(r.rx, *a, r.Now())
		a.cutRuns = false
		for _, j := range a.Live.Jobs {
			if cv := r.lcRowView(a.ID, j); cv != nil && (cv.Running || r.lcRestartOf(a.ID, cv) != "") {
				a.cutRuns = true
			}
		}
		rpSettleAway(a, r.Now())
		text := rpAwayText(*a)
		for k := range a.Live.Jobs {
			j := &a.Live.Jobs[k]
			cv := r.lcRowView(a.ID, *j)
			j.cutRuns = cv != nil && cv.Running
			j.flow, j.away, j.awayText = a.flow, rpAway(*a, j.Status.State), text
			j.offline = !a.Live.Reachable && !a.Live.Pending
		}
	}
}

// localTarget is rpLocalTargetEntry: this computer as a target while its
// receiver runs, or nil.
func (r *Replicate) localTarget() *RpTargetRow {
	if r.state == nil {
		return nil
	}
	loc, rx := r.state.localReceiver(), ReceiverNow{}
	if r.rx != nil {
		rx = *r.rx
	}
	if !loc.Running && !rx.Running && !rx.ServiceRunning {
		return nil
	}
	t := RpTargetRow{ID: localTargetID, IsLocal: true, Name: r.state.Computer, Folder: loc.Folder}
	if t.Name == "" {
		t.Name = "this server"
	}
	if t.Folder == "" {
		t.Folder = rx.Folder
	}
	port := loc.Port
	if port == 0 {
		port = rx.Port
	}
	if port == 0 {
		port = 44380
	}
	t.Address = t.Name
	if len(loc.Addresses) > 0 && loc.Addresses[0] != "" {
		t.Address = loc.Addresses[0]
	}
	if !strings.Contains(t.Address, ":") {
		t.Address += ":" + strconv.Itoa(port)
	}
	t.Live.Reachable = true
	info := &RpTargetInfo{Computer: t.Name, IsHyperV: loc.HyperV, Folder: t.Folder}
	if r.vs != nil {
		info.VolSyncRunning, info.VolSyncPlan = r.vs.Running, r.vs.Plan
		info.LiveCutRunning = r.vs.Cutover != nil && r.vs.Cutover.Running
	}
	t.Live.Info = info
	return &t
}

// allTargets are the rows of the Targets view: this computer first while it
// receives, then the paired target servers.
func (r *Replicate) allTargets() []RpTargetRow {
	if r.state == nil {
		return nil
	}
	if t := r.localTarget(); t != nil {
		return append([]RpTargetRow{*t}, r.state.Targets...)
	}
	return r.state.Targets
}

// rpTargetDrive is one drive a target takes in as files.
type rpTargetDrive struct {
	Letter, Label, Dest string
	// Tone is run, ok, bad or "", State what the drive does now.
	Tone, State string
}

func (d rpTargetDrive) text() string {
	if d.Letter != "" {
		return d.Letter + ": → " + d.Dest
	}
	return d.Dest
}

// rpTargetStore is rpTargetStorage: where a target puts what it receives.
type rpTargetStore struct {
	Source, ImageFolder, Summary, Tip string
	Drives                            []rpTargetDrive
}

var reDriveColon = regexp.MustCompile(`:+$`)

func rpTargetStorage(st *RpFull, t RpTargetRow) rpTargetStore {
	var s rpTargetStore
	var plan *VSPlan
	if t.Live.Info != nil {
		s.ImageFolder, plan = strings.TrimSpace(t.Live.Info.Folder), t.Live.Info.VolSyncPlan
	}
	if s.ImageFolder == "" {
		s.ImageFolder = strings.TrimSpace(t.Folder)
	}
	if plan != nil {
		s.Source = strings.TrimSpace(plan.Source)
		for _, p := range plan.Pairs {
			if d, ok := rpTargetDriveOf(plan, p); ok {
				s.Drives = append(s.Drives, d)
			}
		}
	}
	if len(s.Drives) == 0 {
		s.Summary = s.ImageFolder
		if s.ImageFolder != "" {
			s.Tip = "Virtual disk image folder: " + s.ImageFolder
		}
		return s
	}
	var parts []string
	for _, d := range s.Drives {
		parts = append(parts, d.text())
	}
	s.Summary = strings.Join(parts, ", ")
	s.Tip = "Live drive destinations: " + s.Summary
	if s.ImageFolder != "" {
		s.Tip += "\nVirtual disk image folder: " + s.ImageFolder
		for _, j := range rpTargetJobs(st, t) {
			if len(j.Spec.Disks) > 0 {
				s.Summary += " · " + s.ImageFolder + " (disk images)"
				break
			}
		}
	}
	return s
}

func rpTargetDriveOf(plan *VSPlan, p VSPair) (rpTargetDrive, bool) {
	if p.System && plan.SystemMethod == "vhdx" {
		return rpTargetDrive{}, false
	}
	d := rpTargetDrive{Dest: strings.TrimSpace(p.Dest), Label: strings.TrimSpace(p.Label)}
	if d.Dest == "" && p.System && plan.SystemMethod == "files" {
		d.Dest = "Moved server folder"
	}
	if d.Dest == "" {
		return d, false
	}
	d.Letter = reDriveColon.ReplaceAllString(strings.ToUpper(strings.TrimSpace(p.Letter)), "")
	fails := p.Failed
	if fails == 0 {
		fails = int64(len(p.FailedFiles))
	}
	switch {
	case p.State == "running":
		d.Tone, d.State = "run", "Copying"
		if p.Step == "final copy" {
			d.State = "Final copy"
		}
	case p.State == "failed":
		d.Tone, d.State = "bad", "Failed"
	case fails > 0:
		d.Tone, d.State = "bad", strconv.FormatInt(fails, 10)+" skipped"
	case p.State == "waiting" && p.Full:
		d.Tone, d.State = "bad", "Drive full"
	case halfText(p, time.Time{}) != "":
		d.Tone, d.State = "bad", "Not finished"
	case p.State == "waiting":
		d.Tone, d.State = "run", "Queued"
	case p.FinalOK:
		d.Tone, d.State = "ok", "Final copy"
	case p.State == "done":
		d.Tone, d.State = "ok", "In sync"
		if p.SnapMissed {
			d.State = "Shadow pending"
		}
	}
	return d, true
}

// drivePills is .rp-target-drives: the drives a target takes in as files,
// with what each does now.
type drivePills struct {
	ui.Node
	title  string
	drives []rpTargetDrive
	at     []ui.Rect
}

func newDrivePills(s rpTargetStore) *drivePills {
	p := &drivePills{title: "Live drive destinations", drives: s.Drives}
	if s.Source != "" {
		p.title += " (from " + s.Source + ")"
	}
	return p
}

func (p *drivePills) fonts(x *ui.Ctx) (title, name, state ui.Font) {
	big := x.FzSize(12, 11.5)
	return x.Theme.SansFont(big, ui.WeightSemibold), x.Theme.SansFont(big, ui.WeightSemibold), x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightSemibold)
}

// place sets the pills in lines of width w and returns the box's height.
func (p *drivePills) place(x *ui.Ctx, w float64) float64 {
	tf, nf, sf := p.fonts(x)
	padX, padY, gap := 12*x.Sp(), 10*x.Sp(), math.Max(6, 6*x.Sp())
	lh := x.Measure(nf, "Ag").H + 10
	px, py, right := padX, padY+x.Measure(tf, p.title).H+gap, w-padX
	p.at = p.at[:0]
	for _, d := range p.drives {
		pw := x.Measure(nf, d.text()).W + 20
		if d.State != "" {
			pw += x.Measure(sf, d.State).W + 6
		}
		pw = math.Min(pw, right-padX)
		if px > padX && px+pw > right {
			px, py = padX, py+lh+gap
		}
		p.at = append(p.at, ui.Rect{X: px, Y: py, W: pw, H: lh})
		px += pw + gap
	}
	return py + lh + padY
}

func (p *drivePills) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: p.place(x, avail.W)}
}

func (p *drivePills) Layout(x *ui.Ctx, r ui.Rect) {
	p.Bounds = r
	p.place(x, r.W)
}

// pillTone is a drive pill's border, fill and state words.
var pillTone = map[string][3]string{
	"":    {"#d7dfeb", "#ffffff", "#475569"},
	"run": {"#9dc2f5", "#eef5ff", "#1659b5"},
	"ok":  {"#9fd8b5", "#eefaf3", "#116b3b"},
	"bad": {"#efb2b2", "#fef1f1", "#a82020"},
}

func (p *drivePills) Paint(x *ui.Ctx, c ui.Canvas) {
	tf, nf, sf := p.fonts(x)
	fill := func(h string) ui.Color { return x.Theme.Themed(ui.Hex(h), ui.TwinFill) }
	ink := func(h string) ui.Color { return x.Theme.Themed(ui.Hex(h), ui.TwinText) }
	b := p.Bounds
	c.FillRoundRect(b, 9, fill("#f8f9fb"))
	c.StrokeRoundRect(b, 9, 1, fill("#e4e8ef"))
	c.Text(tf, ink("#101828"), b.X+12*x.Sp(), b.Y+10*x.Sp(), ui.TextFits(c, tf, p.title, b.W-24*x.Sp()))
	for n, d := range p.drives {
		if n >= len(p.at) {
			break
		}
		r := p.at[n]
		r.X, r.Y = r.X+b.X, r.Y+b.Y
		t := pillTone[d.Tone]
		c.FillRoundRect(r, 6, fill(t[1]))
		c.StrokeRoundRect(r, 6, 1, fill(t[0]))
		room := r.W - 20
		if d.State != "" {
			sw := c.MeasureText(sf, d.State).W
			room -= sw + 6
			ui.TextCentered(c, sf, ink(t[2]), r.Right()-10-sw, r, d.State)
		}
		ui.TextCentered(c, nf, ink("#0f172a"), r.X+10, r, ui.TextFits(c, nf, d.text(), room))
	}
}

func (p *drivePills) Event(*ui.Ctx, *ui.Event) bool { return false }

// TipAt says which drive a pill is.
func (p *drivePills) TipAt(at ui.Point) string {
	for i, r := range p.at {
		r.X, r.Y = r.X+p.Bounds.X, r.Y+p.Bounds.Y
		if d := p.drives[i]; r.Contains(at) && d.Label != "" {
			return d.Letter + ": " + d.Label
		}
	}
	return ""
}

// openFailoverOn is Failover & prep: Start VMs from copies on that target
// ("" is this computer).
func (r *Replicate) openFailoverOn(target string) {
	if target == localTargetID {
		target = ""
	}
	if r.OpenFailover != nil {
		r.OpenFailover(target)
		return
	}
	r.openFailover()
}
