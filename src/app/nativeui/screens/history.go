package screens

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// History is Build & Move > History (#tabHistory, migration_history.go):
// totals, filters, every migration with its syncs, time, last sync,
// errors and cutover estimate, and the selected one's details. It opens
// as a pane drawer over the Jobs list (sdPaneDrawer).

// Migration is mhMigration, the fields the screen reads.
type Migration struct {
	ID                 string         `json:"id"`
	Kind               string         `json:"kind"`
	Name               string         `json:"name"`
	Source             string         `json:"source"`
	Target             string         `json:"target"`
	PlanName           string         `json:"planName"`
	Method             string         `json:"method"`
	State              string         `json:"state"`
	LastSyncAt         string         `json:"lastSyncAt"`
	TotalWallSeconds   float64        `json:"totalWallSeconds"`
	TotalActiveSeconds float64        `json:"totalActiveSeconds"`
	TotalDriveSeconds  float64        `json:"totalDriveSeconds"`
	SyncCount          int            `json:"syncCount"`
	FailedSyncCount    int            `json:"failedSyncCount"`
	ErrorCount         int            `json:"errorCount"`
	Drives             []HistoryDrive `json:"drives"`
	Syncs              []HistorySync  `json:"syncs"`
	Cutovers           []struct {
		StartedAt  string         `json:"startedAt"`
		FinishedAt string         `json:"finishedAt"`
		Errors     []HistoryError `json:"errors"`
	} `json:"cutovers"`
}

// HistoryDrive is mhDriveSummary.
type HistoryDrive struct {
	Key                string  `json:"key"`
	Label              string  `json:"label"`
	ShadowStorageBytes int64   `json:"shadowStorageBytes"`
	SyncCount          int     `json:"syncCount"`
	FailedCount        int     `json:"failedCount"`
	TotalSeconds       float64 `json:"totalSeconds"`
	InitialSeconds     float64 `json:"initialSeconds"`
	LastSeconds        float64 `json:"lastSeconds"`
	MedianDeltaSeconds float64 `json:"medianDeltaSeconds"`
	LastSyncAt         string  `json:"lastSyncAt"`
	LastError          string  `json:"lastError"`
}

// HistorySync is mhSyncRun.
type HistorySync struct {
	Seq              int            `json:"seq"`
	Kind             string         `json:"kind"`
	StartedAt        string         `json:"startedAt"`
	FinishedAt       string         `json:"finishedAt"`
	DurationSeconds  float64        `json:"durationSeconds"`
	Status           string         `json:"status"`
	BytesTransferred int64          `json:"bytesTransferred"`
	Errors           []HistoryError `json:"errors"`
	Drives           []struct {
		Key             string  `json:"key"`
		Error           string  `json:"error"`
		FilesFailed     int64   `json:"filesFailed"`
		StartedAt       string  `json:"startedAt"`
		FinishedAt      string  `json:"finishedAt"`
		Status          string  `json:"status"`
		DurationSeconds float64 `json:"durationSeconds"`
	} `json:"drives"`
}

// HistoryError is mhError.
type HistoryError struct {
	At          string   `json:"at"`
	Drive       string   `json:"drive"`
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	FilesCount  int64    `json:"filesCount"`
	SampleFiles []string `json:"sampleFiles"`
	RunLabel    string   `json:"-"`
}

// Estimate is ceResult's total.
type Estimate struct {
	TotalSeconds float64 `json:"totalSeconds"`
	Insufficient bool    `json:"insufficient"`
	Capped       bool    `json:"capped"`
}

// HistoryState is GET /api/history/migrations.
type HistoryState struct {
	OK         *bool       `json:"ok"`
	Migrations []Migration `json:"migrations"`
	Summary    struct {
		TotalSyncs           int     `json:"totalSyncs"`
		TotalActiveSeconds   float64 `json:"totalActiveSeconds"`
		TotalDriveSeconds    float64 `json:"totalDriveSeconds"`
		MigrationsWithErrors *int    `json:"migrationsWithErrors"`
	} `json:"summary"`
	Estimates map[string]Estimate `json:"estimates"`
}

// MhDur is mhDur.
func MhDur(sec float64) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 {
		return "0 s"
	}
	s := int(math.Round(sec))
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d min", int(math.Round(float64(s)/60)))
	case s < 86400:
		h, m := s/3600, int(math.Round(float64(s%3600)/60))
		if m == 60 {
			h, m = h+1, 0
		}
		if m > 0 {
			return fmt.Sprintf("%d h %d min", h, m)
		}
		return fmt.Sprintf("%d h", h)
	}
	d, hr := s/86400, int(math.Round(float64(s%86400)/3600))
	if hr == 24 {
		d, hr = d+1, 0
	}
	if hr > 0 {
		return fmt.Sprintf("%d d %d h", d, hr)
	}
	return fmt.Sprintf("%d d", d)
}

// MhState is mhStateMeta: the badge's words and tone.
func MhState(st string) (string, string) {
	switch s := strings.ToLower(st); s {
	case "completed", "cut-over", "done", "ok":
		return "Completed", "good"
	case "failed", "error":
		return "Failed", "danger"
	case "warning":
		return "Warning", "warning"
	case "running", "cutting", "cutting-over":
		return "Running", "active"
	case "active":
		return "Active", "active"
	case "paused":
		return "Paused", "neutral"
	case "rolledback", "rolled-back":
		return "Rolled back", "warning"
	case "":
		return "Waiting", "neutral"
	}
	return st, "neutral"
}

// MhKind is mhKindLabel.
func MhKind(kind, method string) string {
	switch strings.ToLower(kind) {
	case "volsync", "live-files", "live-vhdx":
		return "Live target"
	case "agent":
		return "Replication agent"
	case "vmplan", "plan":
		return "Migration plan"
	case "shares":
		return "Move file shares"
	case "files", "filejob", "filejobs":
		return "Folder replication"
	case "movevms", "move":
		return "Move VMs"
	case "sqlmove", "sql":
		return "Move SQL"
	case "dcmove", "dc":
		return "Move DC"
	}
	if method != "" {
		return method
	}
	if kind != "" {
		return kind
	}
	return "Migration"
}

// CeTime is ceTimeText.
func CeTime(e *Estimate) string {
	if e == nil {
		return "—"
	}
	if e.Insufficient {
		return "Not enough data yet"
	}
	s := MhDur(e.TotalSeconds)
	if e.Capped {
		return "More than " + s
	}
	return s
}

// HistoryMatches is mhMatchesFilters.
func HistoryMatches(m Migration, q, kind, state string, errOnly bool) bool {
	if errOnly && !(m.ErrorCount > 0 || m.FailedSyncCount > 0) {
		return false
	}
	mk := strings.ToLower(m.Kind)
	switch kind {
	case "":
	case "volsync":
		if mk != "volsync" && mk != "live-files" && mk != "live-vhdx" {
			return false
		}
	case "vmplan":
		if mk != "vmplan" && mk != "plan" {
			return false
		}
	case "files":
		if mk != "files" && mk != "filejob" && mk != "filejobs" {
			return false
		}
	default:
		if mk != kind {
			return false
		}
	}
	if state != "" && strings.ToLower(m.State) != state {
		return false
	}
	if q = strings.ToLower(strings.TrimSpace(q)); q != "" {
		hay := strings.ToLower(strings.Join([]string{m.Name, m.Source, m.Target, m.PlanName, m.Kind, m.Method, m.State}, " "))
		if !strings.Contains(hay, q) {
			return false
		}
	}
	return true
}

// HistoryErrors is mhCollectAllErrors: every recorded error, newest first.
func HistoryErrors(m Migration) []HistoryError {
	var out []HistoryError
	for _, c := range m.Cutovers {
		for _, e := range c.Errors {
			if e.At == "" {
				e.At = c.FinishedAt
				if e.At == "" {
					e.At = c.StartedAt
				}
			}
			e.RunLabel = "Cutover"
			out = append(out, e)
		}
	}
	for _, s := range m.Syncs {
		label := "Sync"
		if s.Seq > 0 {
			label = fmt.Sprintf("Sync #%d", s.Seq)
		}
		if len(s.Errors) > 0 {
			for _, e := range s.Errors {
				if e.At == "" {
					e.At = s.FinishedAt
					if e.At == "" {
						e.At = s.StartedAt
					}
				}
				e.RunLabel = label
				out = append(out, e)
			}
			continue
		}
		for _, d := range s.Drives {
			if d.Error != "" {
				at := d.FinishedAt
				if at == "" {
					at = s.FinishedAt
				}
				out = append(out, HistoryError{At: at, Drive: d.Key, Message: d.Error, FilesCount: d.FilesFailed, RunLabel: label})
			}
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].At > out[b].At })
	return out
}

// badge tones (.mh-badge.tone-*).
var mhBadge = map[string]ui.ChipColors{
	"good":    {Ink: ui.Hex("#166534"), Fill: ui.Hex("#e9f6ee"), Border: ui.Hex("#a7d8b8")},
	"warning": {Ink: ui.Hex("#74551f"), Fill: ui.Hex("#fff9ea"), Border: ui.Hex("#f0cf8a")},
	"danger":  {Ink: ui.Hex("#9b2c22"), Fill: ui.Hex("#fff4f3"), Border: ui.Hex("#f1b3ad")},
	"active":  {Ink: ui.Hex("#1d4ed8"), Fill: ui.Hex("#edf3fe"), Border: ui.Hex("#b9cdf2")},
	"neutral": {Ink: ui.Hex("#334155"), Fill: ui.Hex("#f1f5f9"), Border: ui.Hex("#cbd5e1")},
}

// paintBadge draws .mh-badge at x, centered in r; it returns its width.
func paintBadge(x *ui.Ctx, c ui.Canvas, text, tone string, xx float64, r ui.Rect) float64 {
	cc := mhBadge[tone].Themed(x.Theme)
	f := x.Theme.SansFont(10.5, ui.WeightSemibold)
	w := badgeW(x, text)
	b := ui.Rect{X: xx, Y: r.Y + (r.H-19.2)/2, W: w, H: 19.2}
	c.FillRoundRect(b, 9.6, cc.Fill)
	c.StrokeRoundRect(b, 9.6, 1, cc.Border)
	ui.TextCentered(c, f, cc.Ink, xx+8, b, text)
	return w
}

func badgeW(x *ui.Ctx, text string) float64 {
	return x.Measure(x.Theme.SansFont(10.5, ui.WeightSemibold), text).W + 16
}

func newBadge(text, tone string) *ui.Chip {
	ch := ui.NewChip(text, ui.ChipNeutral)
	ch.Colors = mhBadge[tone]
	return ch
}

// KpiStrip is .mh-kpi-strip: equal tiles of a value over its label.
type KpiStrip struct {
	ui.Node
	Tiles [][3]string // label, value, tone ("", blue, good, warning)
}

var kpiTone = map[string][3]ui.Color{
	"":        {ui.Hex("#ffffff"), ui.Hex("#e4e8ef"), ui.Hex("#101828")},
	"blue":    {ui.Hex("#f5f8ff"), ui.Hex("#b9cdf2"), ui.Hex("#1f4fa8")},
	"good":    {ui.Hex("#e9f6ee"), ui.Hex("#a7d8b8"), ui.Hex("#166534")},
	"warning": {ui.Hex("#fff9ea"), ui.Hex("#f0cf8a"), ui.Hex("#74551f")},
}

// grid is .mh-kpi-strip's repeat(auto-fit, minmax(168px, 1fr)): as many
// columns as fit at 168 px, never more than the tiles.
func (k *KpiStrip) grid(w float64) (cols, rows int) {
	n := len(k.Tiles)
	if n == 0 {
		return 0, 0
	}
	cols = int((w + 8) / (168 + 8))
	if cols < 1 {
		cols = 1
	}
	if cols > n {
		cols = n
	}
	return cols, (n + cols - 1) / cols
}

func (k *KpiStrip) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	_, rows := k.grid(avail.W)
	if rows < 1 {
		rows = 1
	}
	return ui.Size{W: avail.W, H: float64(rows)*42.5 + float64(rows-1)*8}
}
func (k *KpiStrip) Layout(_ *ui.Ctx, r ui.Rect)   { k.Bounds = r }
func (k *KpiStrip) Event(*ui.Ctx, *ui.Event) bool { return false }

func (k *KpiStrip) Paint(x *ui.Ctx, c ui.Canvas) {
	cols, _ := k.grid(k.Bounds.W)
	if cols == 0 {
		return
	}
	gap := 8.0
	w := (k.Bounds.W - gap*float64(cols-1)) / float64(cols)
	t := x.Theme
	for i, tl := range k.Tiles {
		col := kpiTone[tl[2]]
		r := ui.Rect{X: k.Bounds.X + float64(i%cols)*(w+gap), Y: k.Bounds.Y + float64(i/cols)*(42.5+gap), W: w, H: 42.5}
		c.FillRoundRect(r, 9, t.Themed(col[0], ui.TwinFill))
		c.StrokeRoundRect(r, 9, 1, t.Themed(col[1], ui.TwinFill))
		ink := t.Themed(col[2], ui.TwinText)
		label := ink
		if tl[2] == "" {
			label = t.Themed(ui.Hex("#344054"), ui.TwinText)
		}
		vf, lf := t.MonoFont(13, ui.WeightBold), t.SansFont(10.5, ui.WeightSemibold)
		ui.TextCentered(c, vf, ink, r.X+8, ui.Rect{X: r.X, Y: r.Y + 5.9, W: r.W, H: 15.6}, ui.TextFits(c, vf, tl[1], r.W-16))
		ui.TextCentered(c, lf, label, r.X+8, ui.Rect{X: r.X, Y: r.Y + 23.5, W: r.W, H: 13.1}, ui.TextFits(c, lf, tl[0], r.W-16))
	}
}

// HistoryView is the screen.
type HistoryView struct {
	// Places remembers the details pane's size, dock and Hide details.
	Places *Places
	ui.Node
	api  API
	Post func(func())
	Now  func() time.Time

	mu      sync.Mutex
	state   *HistoryState
	err     string
	loaded  bool
	detail  map[string]*Migration
	keys    []string
	byID    map[string]Migration
	q, kind string
	st      string
	errOnly bool

	kpis    *KpiStrip
	search  *ui.TextField
	refresh *ui.Button
	list    *ui.List
	pane    *ui.DetailsPane
	body    *ui.Box
	count   *ui.Label
	errLine *ui.Label
	ctx     *ui.Ctx

	exportStatus, paneStatus *ui.Label
	paneExport               *ui.Button
}

// NewHistory builds the screen; call Load to read it.
func NewHistory(api API) *HistoryView {
	h := &HistoryView{api: api, Now: time.Now, detail: map[string]*Migration{}, byID: map[string]Migration{}}
	h.kpis = &KpiStrip{}
	h.search = ui.NewTextField("Filter by server, plan, or state", func(s string) { h.q = s; h.apply() })
	h.search.Height, h.search.FixedW = 28, 420
	kind := pageSelect([]ui.Option{{Value: "", Text: "All kinds"}, {Value: "volsync", Text: "Live target"}, {Value: "agent", Text: "Replication agent"}, {Value: "vmplan", Text: "Migration plan"}, {Value: "shares", Text: "Move file shares"}, {Value: "files", Text: "Folder replication"}, {Value: "movevms", Text: "Move VMs"}}, "")
	kind.OnChange = func(v string) { h.kind = v; h.apply() }
	kind.Label = "Filter by kind"
	state := pageSelect([]ui.Option{{Value: "", Text: "All states"}, {Value: "active", Text: "Active"}, {Value: "completed", Text: "Completed"}, {Value: "failed", Text: "Failed"}, {Value: "paused", Text: "Paused"}}, "")
	state.OnChange = func(v string) { h.st = v; h.apply() }
	state.Label = "Filter by state"
	errs := ui.NewCheckbox("Errors only", false, func(on bool) { h.errOnly = on; h.apply() })
	errs.FontSize = 10.5
	h.refresh = ui.SecondaryButton("Refresh", "refresh", func() { h.Load() })
	export := ui.SecondaryButton("Export report…", "report", nil)
	export.Tooltip = "Write the migration history and cutover estimate as a web page, PDF, Word and Excel report"
	h.exportStatus = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	h.exportStatus.Wrap, h.exportStatus.Hidden = true, true
	export.OnClick = func() { h.exportReport("", export, h.exportStatus) }
	h.paneExport = ui.SecondaryButton("Export report…", "report", nil)
	h.paneExport.Tooltip = "Write this migration's history and cutover estimate as a web page, PDF, Word and Excel report"
	h.paneStatus = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	h.paneStatus.Wrap, h.paneStatus.Hidden = true, true
	h.paneExport.OnClick = func() {
		m := h.detail[h.list.Selected]
		if m == nil || m.ID == "" {
			h.say(h.paneStatus, "There is no history for this item yet, so there is nothing to export.", true)
			return
		}
		h.exportReport(m.ID, h.paneExport, h.paneStatus)
	}
	inline := func(label string, w ui.Widget) ui.Widget {
		return ui.HBox(6, ui.Text(label, 10.5, ui.WeightNormal, ui.ToneText), w)
	}
	bar := ui.HBox(8, h.search, inline("Kind", kind), inline("State", state), errs, h.refresh, export)
	// The row wraps in a narrow window rather than running off its edge.
	bar.Align, bar.Wrap, bar.RowGap = ui.AlignCenter, true, 6
	h.errLine = ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	h.errLine.Wrap = true
	h.errLine.Hidden = true
	h.list = ui.NewList(h.columns(), func() []string { return h.keys })
	h.list.RowH, h.list.Grow, h.list.Spread = 41, 1, true
	remember(h.list, "mhTable", func() *Places { return h.Places })
	h.list.Empty = "Loading migration history…"
	h.list.OnSelect = func(id string) { h.pick(id) }
	h.body = ui.VBox(10)
	h.pane = ui.NewDetailsPane(h.body, nil)
	pagePane(h.pane, "mh", func() *Places { return h.Places }, h.relayout)
	rowMenus{ctx: func() *ui.Ctx { return h.ctx }, list: h.list, pane: h.pane}.attach()
	h.count = ui.Text("", 11.5, ui.WeightSemibold, ui.ToneText)
	root := ui.VBox(8, h.kpis, bar, h.exportStatus, h.errLine, h.list, h.pane, h.count)
	h.Children = []ui.Widget{root}
	h.Grow = 1
	h.showPane()
	return h
}

func (h *HistoryView) post(fn func()) {
	if h.Post != nil {
		h.Post(fn)
	} else {
		fn()
	}
}

func (h *HistoryView) relayout() {
	if h.ctx != nil && h.ctx.UI != nil {
		h.ctx.UI.Layout()
	}
}

// Load is mhLoad.
func (h *HistoryView) Load() {
	h.refresh.Disabled = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var st HistoryState
		err := h.api.Get(ctx, "/api/history/migrations", &st)
		h.post(func() {
			h.refresh.Disabled = false
			h.loaded = true
			if err != nil || (st.OK != nil && !*st.OK) {
				msg := ""
				if err != nil {
					msg = ": " + err.Error()
				}
				h.err = "Could not load migration history from this server" + msg + ". Try Refresh once the connection is back."
			} else {
				h.err = ""
				h.state = &st
				h.detail = map[string]*Migration{}
			}
			h.apply()
		})
	}()
}

func (h *HistoryView) columns() []*ui.ListColumn {
	m := func(id string) Migration { return h.byID[id] }
	small := func(x *ui.Ctx) ui.Font { return x.Theme.SansFont(10.5, ui.WeightNormal) }
	ink := func(x *ui.Ctx) ui.Color { return x.Theme.Themed(srvInk, ui.TwinText) }
	plain := func(key, title string, w float64, fn func(Migration) string) *ui.ListColumn {
		c := &ui.ListColumn{Key: key, Title: title, Width: w, Text: func(id string) string { return fn(m(id)) }}
		c.Paint = func(x *ui.Ctx, cv ui.Canvas, id string, r ui.Rect) {
			f := small(x)
			ui.TextCentered(cv, f, ink(x), r.X, r, ui.TextFits(cv, f, fn(m(id)), r.W))
		}
		return c
	}
	metric := func(key, title string, w float64, fn func(Migration) string) *ui.ListColumn {
		c := plain(key, title, w, fn)
		c.Paint = func(x *ui.Ctx, cv ui.Canvas, id string, r ui.Rect) {
			f := x.Theme.MonoFont(11, ui.WeightBold)
			ui.TextCentered(cv, f, ink(x), r.X, r, ui.TextFits(cv, f, fn(m(id)), r.W))
		}
		// .mh-num never wraps, so the longest one shows whole.
		c.Least = func(x *ui.Ctx) float64 {
			w := 0.0
			for _, k := range h.keys {
				w = math.Max(w, x.Measure(x.Theme.MonoFont(11, ui.WeightBold), fn(m(k))).W+2)
			}
			return w
		}
		return c
	}
	name := plain("name", "Migration", 171, func(v Migration) string { return v.Name })
	name.Paint = func(x *ui.Ctx, c ui.Canvas, id string, r ui.Rect) {
		v := m(id)
		nm := v.Name
		if nm == "" {
			nm = v.ID
		}
		top := mhLine(r, 0)
		f := x.Theme.SansFont(10.5, ui.WeightBold)
		text, tone := MhState(v.State)
		nm = ui.TextFits(c, f, nm, r.W-badgeW(x, text)-6)
		ui.TextCentered(c, f, ink(x), r.X, top, nm)
		paintBadge(x, c, text, tone, r.X+c.MeasureText(f, nm).W+6, top)
		if route := mhRoute(v); route != "" {
			sf := small(x)
			ui.TextCentered(c, sf, x.Theme.Themed(metaLabel, ui.TwinText), r.X, mhLine(r, 1), ui.TextFits(c, sf, route, r.W))
		}
	}
	kind := plain("kind", "Kind", 135, func(v Migration) string { return MhKind(v.Kind, v.Method) })
	syncs := plain("syncs", "Syncs", 74, func(v Migration) string { return formatCount(v.SyncCount) })
	syncs.Less = func(a, b string) bool { return m(a).SyncCount < m(b).SyncCount }
	total := metric("time", "Total time", 199, func(v Migration) string {
		t := MhDur(v.TotalActiveSeconds)
		if v.TotalDriveSeconds > v.TotalActiveSeconds+5 {
			t += " (" + MhDur(v.TotalDriveSeconds) + " drives)"
		}
		return t
	})
	total.Less = func(a, b string) bool { return m(a).TotalActiveSeconds < m(b).TotalActiveSeconds }
	last := plain("last", "Last sync", 136, func(v Migration) string { return h.when(v.LastSyncAt, "Never") })
	last.Less = func(a, b string) bool { return m(a).LastSyncAt < m(b).LastSyncAt }
	errs := plain("errors", "Errors", 73, func(v Migration) string { return errText(v.ErrorCount) })
	errs.Paint = func(x *ui.Ctx, c ui.Canvas, id string, r ui.Rect) {
		v := m(id)
		tone := "good"
		if v.ErrorCount > 0 {
			tone = "danger"
		}
		paintBadge(x, c, errText(v.ErrorCount), tone, r.X, r)
	}
	errs.Less = func(a, b string) bool { return m(a).ErrorCount < m(b).ErrorCount }
	est := metric("est", "Est. cutover", 147, func(v Migration) string { return CeTime(h.estimate(v.ID)) })
	return []*ui.ListColumn{name, kind, syncs, total, last, errs, est}
}

// mhLine is the first (19.2 px) or second (15.2 px) line of a history row,
// the two centered in the row whatever the list's padding.
func mhLine(cell ui.Rect, i int) ui.Rect {
	y := cell.Y + (cell.H-19.2-15.2)/2
	if i == 1 {
		return ui.Rect{X: cell.X, Y: y + 19.2, W: cell.W, H: 15.2}
	}
	return ui.Rect{X: cell.X, Y: y, W: cell.W, H: 19.2}
}

func errText(n int) string {
	switch {
	case n == 1:
		return "1 error"
	case n > 1:
		return formatCount(n) + " errors"
	}
	return "None"
}

func (h *HistoryView) estimate(id string) *Estimate {
	if h.state == nil {
		return nil
	}
	if e, ok := h.state.Estimates[id]; ok {
		return &e
	}
	return nil
}

// when is mhFmtWhen.
func (h *HistoryView) when(ts, empty string) string {
	if rpTime(ts) == "" {
		return empty
	}
	if s := FmtWhen(ts, h.Now(), false, false); s != "" {
		return s
	}
	return empty
}

// apply is mhRenderList: the totals, the shown rows and the pane.
func (h *HistoryView) apply() {
	h.errLine.Text, h.errLine.Hidden = h.err, h.err == ""
	var all []Migration
	if h.state != nil {
		all = h.state.Migrations
	}
	h.keys = h.keys[:0]
	h.byID = map[string]Migration{}
	withErr := 0
	for _, m := range all {
		h.byID[m.ID] = m
		if m.ErrorCount > 0 {
			withErr++
		}
		if HistoryMatches(m, h.q, h.kind, h.st, h.errOnly) {
			h.keys = append(h.keys, m.ID)
		}
	}
	var sum struct {
		syncs        int
		active, disk float64
	}
	if h.state != nil {
		sum.syncs, sum.active, sum.disk = h.state.Summary.TotalSyncs, h.state.Summary.TotalActiveSeconds, h.state.Summary.TotalDriveSeconds
		if p := h.state.Summary.MigrationsWithErrors; p != nil {
			withErr = *p
		}
	}
	tone := "good"
	if withErr > 0 {
		tone = "warning"
	}
	h.kpis.Tiles = [][3]string{
		{"Migrations", formatCount(len(all)), ""},
		{"Active sync time", MhDur(sum.active), "blue"},
		{"Drive cumulative time", MhDur(sum.disk), ""},
		{"Sync runs", formatCount(sum.syncs), ""},
		{"With errors", formatCount(withErr), tone},
	}
	h.count.Text = ""
	if len(all) > 0 {
		h.count.Text = formatCount(len(h.keys)) + " of " + formatCount(len(all)) + " migrations"
	}
	switch {
	case len(all) == 0 && h.loaded:
		h.list.Empty = "No migration history is recorded yet. Start a replication job, migration plan, or file share move to track sync times, per-drive durations, errors, and cutover estimates."
	case len(all) == 0:
		h.list.Empty = "Loading migration history…"
	default:
		h.list.Empty = "No migrations match the current filter. Clear the filter to show all records."
	}
	if _, ok := h.byID[h.list.Selected]; !ok {
		h.list.Selected = ""
	}
	h.showPane()
	h.relayout()
}

// pick is mhSelectRow: the details are read for the picked migration.
func (h *HistoryView) pick(id string) {
	h.showPane()
	if _, ok := h.detail[id]; ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Migration *Migration `json:"migration"`
			Estimate  *Estimate  `json:"estimate"`
		}
		err := h.api.Get(ctx, "/api/history/migrations?key="+url.QueryEscape(id), &out)
		h.post(func() {
			if err == nil && out.Migration != nil {
				h.detail[id] = out.Migration
				if out.Estimate != nil && h.state != nil {
					if h.state.Estimates == nil {
						h.state.Estimates = map[string]Estimate{}
					}
					h.state.Estimates[id] = *out.Estimate
				}
			} else if err != nil {
				h.detail[id] = nil
				h.err = "Could not load details: " + err.Error()
			}
			h.showPane()
			h.relayout()
		})
	}()
}

// showPane is mhRenderPane and mhRenderDetail.
func (h *HistoryView) showPane() {
	id := h.list.Selected
	if id == "" {
		h.pane.SetHead("No migration selected", "")
		h.body.Children = []ui.Widget{formHelp("Select a migration above to view per-drive times, sync runs, recorded errors, and the 4-phase cutover estimate.")}
		return
	}
	m, ok := h.detail[id]
	if !ok || m == nil {
		row := h.byID[id]
		h.pane.SetHead(row.Name, "")
		h.body.Children = []ui.Widget{formHelp("Loading migration details…")}
		return
	}
	text, tone := MhState(m.State)
	route := []string{}
	for _, s := range []string{m.Source, m.Target} {
		if s != "" {
			route = append(route, s)
		}
	}
	h.pane.SetHead(m.Name, strings.Join(route, " → "), newBadge(text, tone), newBadge(MhKind(m.Kind, m.Method), "neutral"))
	exp := ui.HBox(10, h.paneExport, grow(h.paneStatus))
	exp.Align = ui.AlignCenter
	h.body.Children = h.detailKids(m, h.estimate(m.ID), exp)
}

// detailKids is mhRenderDetail without its header: the totals, the
// export row (when given), the cutover estimate, each drive, the recorded
// errors and the sync runs.
func (h *HistoryView) detailKids(m *Migration, est *Estimate, exportRow ui.Widget) []ui.Widget {
	var kids []ui.Widget
	errTone := "good"
	if m.ErrorCount > 0 {
		errTone = "warning"
	}
	runs := formatCount(m.SyncCount)
	if m.FailedSyncCount > 0 {
		runs += " (" + formatCount(m.FailedSyncCount) + " failed)"
	}
	kids = append(kids, &KpiStrip{Tiles: [][3]string{
		{"Active time", MhDur(m.TotalActiveSeconds), "blue"},
		{"All drives sum", MhDur(m.TotalDriveSeconds), ""},
		{"Elapsed span", MhDur(m.TotalWallSeconds), ""},
		{"Sync runs", runs, ""},
		{"Errors", formatCount(m.ErrorCount), errTone},
		{"Last sync", h.when(m.LastSyncAt, "Never"), ""},
	}})
	if exportRow != nil {
		kids = append(kids, exportRow)
	}
	if est != nil {
		kids = append(kids, ui.Text("Estimated cutover time (4 phases): "+CeTime(est), 12, ui.WeightSemibold, ui.ToneText))
	}
	kids = append(kids, ui.Text(fmt.Sprintf("Time per drive (%s)", formatCount(len(m.Drives))), 12.5, ui.WeightSemibold, ui.ToneText))
	if len(m.Drives) == 0 {
		kids = append(kids, formHelp("No per-drive timings are recorded yet."))
	}
	for _, d := range m.Drives {
		title := d.Key
		if d.Label != "" && d.Label != d.Key {
			title += " (" + d.Label + ")"
		}
		bt, btone := "Ready", "good"
		if d.FailedCount > 0 {
			bt, btone = formatCount(d.FailedCount)+" failed", "danger"
		}
		facts := fmt.Sprintf("Total drive time %s · Initial copy %s · Last pass %s · Median delta %s · Sync passes %s · Last synced %s",
			MhDur(d.TotalSeconds), MhDur(d.InitialSeconds), MhDur(d.LastSeconds), MhDur(d.MedianDeltaSeconds), formatCount(d.SyncCount), h.when(d.LastSyncAt, "Never"))
		card := []ui.Widget{ui.HBox(8, ui.Text(title, 12, ui.WeightBold, ui.ToneText), newBadge(bt, btone)), formHelp(facts)}
		if d.ShadowStorageBytes > 0 {
			card = append(card, formHelp(BytesShort(float64(d.ShadowStorageBytes))+" Volume Shadow Copies excluded on source"))
		}
		if d.LastError != "" {
			l := ui.Text(d.LastError, 12, ui.WeightNormal, ui.ToneBad)
			l.Wrap = true
			card = append(card, l)
		}
		kids = append(kids, ui.VBox(4, card...))
	}
	errs := HistoryErrors(*m)
	if len(errs) > 0 || m.ErrorCount > 0 {
		n := len(errs)
		if m.ErrorCount > n {
			n = m.ErrorCount
		}
		kids = append(kids, ui.Text(fmt.Sprintf("Recorded errors (%s)", formatCount(n)), 12.5, ui.WeightSemibold, ui.ToneText))
		if len(errs) == 0 {
			kids = append(kids, formHelp("Errors were counted during earlier runs before detailed logs were retained."))
		}
		if len(errs) > 80 {
			errs = errs[:80]
		}
		for _, e := range errs {
			top := []ui.Widget{ui.Text(h.when(e.At, "Unknown time"), 11, ui.WeightNormal, ui.ToneMuted)}
			if e.RunLabel != "" {
				top = append(top, newBadge(e.RunLabel, "neutral"))
			}
			if e.Drive != "" {
				top = append(top, newBadge(e.Drive, "warning"))
			}
			if e.Code != "" {
				top = append(top, newBadge("Error "+e.Code, "danger"))
			}
			item := []ui.Widget{ui.HBox(6, top...)}
			if e.Message != "" {
				item = append(item, formHelp(e.Message))
			}
			if e.FilesCount > 0 {
				item = append(item, formHelp(formatCount(int(e.FilesCount))+" files affected"))
			}
			if len(e.SampleFiles) > 0 {
				l := &ui.Label{Text: strings.Join(e.SampleFiles, "\n"), Size: 11, Mono: true, Tone: ui.ToneMuted, Wrap: true}
				item = append(item, l)
			}
			kids = append(kids, ui.VBox(3, item...))
		}
	}
	n := m.SyncCount
	if n == 0 {
		n = len(m.Syncs)
	}
	kids = append(kids, ui.Text(fmt.Sprintf("Sync runs (%s)", formatCount(n)), 12.5, ui.WeightSemibold, ui.ToneText))
	for i := len(m.Syncs) - 1; i >= 0 && i >= len(m.Syncs)-50; i-- {
		s := m.Syncs[i]
		label := "Sync"
		if s.Seq > 0 {
			label = fmt.Sprintf("Sync #%d", s.Seq)
		}
		st, tone := MhState(s.Status)
		if s.Status == "ok" || s.Status == "done" {
			st, tone = "Done", "good"
		}
		kids = append(kids, ui.HBox(8, ui.Text(label, 11.5, ui.WeightSemibold, ui.ToneText), newBadge(st, tone),
			ui.Text(h.when(s.StartedAt, h.when(s.FinishedAt, "Unknown time")), 11, ui.WeightNormal, ui.ToneMuted),
			&ui.Label{Text: MhDur(s.DurationSeconds), Size: 11, Mono: true, Weight: ui.WeightBold, Tone: ui.ToneText},
			ui.Text(BytesShort(float64(s.BytesTransferred))+" sent", 11, ui.WeightNormal, ui.ToneMuted)))
	}
	return kids
}

func (h *HistoryView) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (h *HistoryView) Layout(x *ui.Ctx, r ui.Rect) {
	h.ctx = x
	h.Bounds = r
	h.list.Columns[0].Width = h.nameW(x)
	h.Children[0].Layout(x, r)
}

// nameW is the Migration column's width: its widest name with its state, or
// route, as the page's table gives it, between 171 and 300 px.
func (h *HistoryView) nameW(x *ui.Ctx) float64 {
	bold, small := x.Theme.SansFont(10.5, ui.WeightBold), x.Theme.SansFont(10.5, ui.WeightNormal)
	w := 171.0
	for _, k := range h.keys {
		v := h.byID[k]
		nm := v.Name
		if nm == "" {
			nm = v.ID
		}
		text, _ := MhState(v.State)
		w = math.Max(w, x.Measure(bold, nm).W+6+badgeW(x, text)+18)
		w = math.Max(w, x.Measure(small, mhRoute(v)).W+18)
	}
	return math.Min(300, math.Ceil(w))
}

// mhRoute is a migration's line under its name: source → target.
func mhRoute(v Migration) string {
	var route []string
	for _, s := range []string{v.Source, v.Target} {
		if s != "" {
			route = append(route, s)
		}
	}
	return strings.Join(route, " → ")
}

func (h *HistoryView) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &h.Node) }

// OpenHistory opens History as a pane drawer (sdPaneDrawer) and reads it.
func OpenHistory(x *ui.Ctx, api API, post func(func()), places *Places) *HistoryView {
	h := NewHistory(api)
	h.Places = places
	h.Post = post
	d := ui.NewDrawer("History", h)
	d.Kind, d.Fill = ui.DrawerPane, true
	d.Open(x)
	h.Load()
	return h
}

func (h *HistoryView) Event(*ui.Ctx, *ui.Event) bool { return false }

// say sets an export status line.
func (h *HistoryView) say(l *ui.Label, text string, bad bool) {
	l.Text, l.Hidden = text, text == ""
	l.Tone = ui.ToneMuted
	if bad {
		l.Tone = ui.ToneBad
	}
	h.relayout()
}

// exportReport is mhExportReport: the Migration history and cutover
// timing report (status report kind "history") as a web page, PDF, Word
// and Excel in Status-Reports; the web page opens. key "" covers every
// migration.
func (h *HistoryView) exportReport(key string, btn *ui.Button, status *ui.Label) {
	btn.Disabled = true
	h.say(status, "Writing the migration history report…", false)
	opts := map[string]any{}
	if key != "" {
		opts["history"] = key
	}
	body := map[string]any{"customer": "", "kinds": []string{"history"}, "formats": []string{"html", "pdf", "docx", "xlsx"}, "options": opts}
	api := h.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 10*time.Minute)
		defer c()
		var out struct {
			Files []struct {
				Format string `json:"format"`
			} `json:"files"`
			Folder string `json:"folder"`
			Error  string `json:"error"`
		}
		err := api.Post(ctx, "/api/servers/report", body, &out)
		at := -1
		for i, f := range out.Files {
			if at < 0 && f.Format == "html" {
				at = i
			}
		}
		var openErr error
		if err == nil && at >= 0 {
			openErr = api.Post(ctx, "/api/open", map[string]any{"kind": fmt.Sprintf("statusreport:%d", at)}, nil)
		}
		h.post(func() {
			btn.Disabled = false
			switch {
			case err != nil:
				h.say(status, "The report was not written: "+err.Error(), true)
			case at < 0:
				msg := "The report was not written."
				if out.Error != "" {
					msg += " " + out.Error
				}
				h.say(status, msg, true)
			default:
				folder := out.Folder
				if folder == "" {
					folder = "Status-Reports"
				}
				msg := "Wrote the web page, PDF, Word and Excel report to " + folder + ", and opened the web page. Find them later in Reports."
				if openErr != nil {
					msg = "Wrote the web page, PDF, Word and Excel report to " + folder + ". The web page could not be opened: " + openErr.Error()
				}
				h.say(status, msg, openErr != nil)
			}
		})
	}()
}
