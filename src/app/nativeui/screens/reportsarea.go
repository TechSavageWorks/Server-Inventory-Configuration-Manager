package screens

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/htmlview"
)

// ReportsArea is the top bar's Reports (#tabReport): the head with Hide
// library, the title and the three views (Report Viewer, Generate reports,
// Compare before & after). Report Viewer is the saved reports library
// (#repLib, GET /api/reports/list) beside the viewer canvas: the loaded
// report's name and path, its Open, Save a copy, Close and Collapse
// controls, the search row (viewerSearch) and the report itself, read by
// the report viewer (htmlview) from /report/current.
// Generate reports holds the Write reports wizard (srOpenEmbedded);
// Compare before & after holds Discovery's compare view (Compare, set by
// the Discovery screens).
type ReportsArea struct {
	// onLib runs after the saved reports were read (the Search window).
	onLib  func()
	chosen bool // a view was asked for, so the remembered one stays out
	ui.Node
	api      API
	Places   *Places
	Post     func(func())
	Relayout func()
	Now      func() time.Time
	// Compare is Discovery's Compare before & after view, when built.
	Compare ui.Widget

	ctx  *ui.Ctx
	stop chan struct{}

	View  string
	state *RepState
	lib   *repLibState
	// reader is the open report; doc the read for serial.
	reader      *htmlview.View
	readSerial  uint64
	reading     bool
	readErr     string
	viewerOpen  bool
	shownSerial uint64
	collapsed   bool
	pdfBusy     bool
	placed      bool

	head     *ui.Box
	libBtn   *ui.Button
	tabs     *srvSwitch
	libPane  *repLibPane
	toolbar  *ui.Box
	name     *ui.Label
	path     *ui.Label
	copyPath *ui.LinkButton
	pathRow  *ui.Box
	low      bool
	actions  *ui.Box
	// ident and topRow are .report-ident and its row with the actions.
	ident, topRow *ui.Box
	btn           map[string]*ui.Button
	search        *ui.TextField
	sBtn          *ui.Button
	sPrev         *ui.Button
	sNext         *ui.Button
	sClear        *ui.Button
	sStatus       *ui.Label
	sRow          *ui.Box
	// short is a window 580 px tall or less; headH the head's height then.
	short     bool
	headH     float64
	emptyPad  ui.Insets
	emptyIcon ui.Widget
	emptyNote ui.Widget
	empty     *ui.Box
	emptyTxt  *ui.Label
	emptyBtn  map[string]*ui.Button
	canvasW   ui.Widget
	canvasR   ui.Rect // the viewer's card, right of the library
	notice    *ui.Label
	// noticeRow is the Details link of a refusal that has some.
	noticeRow     *ui.Box
	noticeMore    ui.Widget
	noticeDetails string
	gen           *Reports
	genCard       *ui.ToolCard
	cmpHold       *ui.Box
}

// RepState is what the Reports area reads from GET /api/state.
type RepState struct {
	LoadedReportAvailable   bool   `json:"loadedReportAvailable"`
	LoadedReportPath        string `json:"loadedReportPath"`
	LoadedReportDocxPath    string `json:"loadedReportDocxPath"`
	LoadedReportSummaryPath string `json:"loadedReportSummaryPath"`
	LoadedReportName        string `json:"loadedReportName"`
	LoadedReportSerial      uint64 `json:"loadedReportSerial"`
	UI                      struct {
		ConfirmStyle string `json:"confirmStyle"`
	} `json:"ui"`
}

// SavedReport is one /api/reports/list entry (savedReportEntry).
type SavedReport struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Group       string `json:"group"`
	GroupLabel  string `json:"groupLabel"`
	Server      string `json:"server"`
	ModifiedAt  string `json:"modifiedAt"`
	Folder      string `json:"folder"`
	HTMLPath    string `json:"htmlPath"`
	WordPath    string `json:"wordPath"`
	PDFPath     string `json:"pdfPath"`
	SummaryPath string `json:"summaryPath"`
}

type repLibState struct {
	loading, loaded bool
	err             string
	root            string
	truncated       bool
	reports         []SavedReport
	filter          string
	activeID        string
}

// repGroupOrder is REP_GROUP_ORDER.
var repGroupOrder = [][2]string{
	{"server", "Server inventories"},
	{"discovery", "Discovery and readiness"},
	{"directory", "Directory and Exchange"},
	{"migration", "Migration and operations"},
	{"compare", "Comparisons"},
}

// streamer is the engine client's raw read (the report's own HTML).
type streamer interface {
	Stream(ctx context.Context, method, path string, body any) (io.ReadCloser, error)
}

// NewReportsArea builds the area; Start begins reading.
func NewReportsArea(api API, places *Places) *ReportsArea {
	a := &ReportsArea{api: api, Places: places, View: "viewer", lib: &repLibState{}, Now: time.Now, btn: map[string]*ui.Button{}, emptyBtn: map[string]*ui.Button{}}
	a.collapsed = places != nil && places.Raw("repLibCollapsed") != nil && string(places.Raw("repLibCollapsed")) == "true"

	// Head (.rep-pillar-head).
	a.libBtn = ui.SecondaryButton("Hide library", "collapseSidebar", func() { a.setCollapsed(!a.collapsed) })
	a.libBtn.Height, a.libBtn.ExactHeight, a.libBtn.Gap = 28, true, 6
	title := ui.Text("Reports", 13.5, 650, ui.ToneText)
	a.tabs = &srvSwitch{Items: []string{"Report Viewer", "Generate reports", "Compare before & after"}, ItemH: 24, hover: -1, OnIndex: func(i int) {
		a.SetView([]string{"viewer", "generate", "compare"}[i])
	}}
	a.tabs.Focusable, a.tabs.Cursor = true, ui.CursorHand
	a.head = ui.HBox(7, a.libBtn, title, ui.Spacer(), a.tabs)
	a.head.Align = ui.AlignCenter
	a.head.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 5.6, Right: 9.8, Bottom: 5.6, Left: 9.8}}
	}

	a.libPane = newRepLibPane(a)

	// Viewer toolbar (#reportToolbar).
	a.name = inked(ui.Text("No report loaded", 11.5, ui.WeightBold, ui.ToneText), "#22324a")
	a.path = inked(ui.Text("Run an inventory, pick a report from the library, or load a previous inventory package.", 10.5, ui.WeightNormal, ui.ToneMuted), "#7b8798")
	a.path.Shrink = true
	a.copyPath = ui.NewLinkButton("Copy path", a.doCopyPath)
	a.copyPath.Tooltip = "Copy the report file path"
	a.pathRow = ui.HBox(1, a.path, a.copyPath, ui.Spacer())
	a.pathRow.Align = ui.AlignCenter
	mk := func(id, text string, fn func()) *ui.Button {
		b := ui.SecondaryButton(text, "", fn)
		b.Height = 28
		a.btn[id] = b
		return b
	}
	a.actions = ui.HBox(4.9,
		mk("html", "Open HTML externally", func() { a.openKind("loadedhtml") }),
		mk("word", "Open Word", func() { a.openKind("loadeddocx") }),
		mk("pdf", "Open PDF", a.openPdf),
		mk("summary", "Open summary", func() { a.openKind("loadedsummary") }),
		mk("copy", "Save a copy…", a.openSaveCopy),
		mk("folder", "Open folder", func() { a.openKind("loadedfolder") }),
		mk("toggle", "Close report", a.toggleViewer),
		mk("collapse", "Collapse controls", func() { a.collapseControls(!a.controlsCollapsed()) }),
	)
	a.actions.Wrap, a.actions.RowGap = true, 4.9
	a.btn["pdf"].Tooltip = "Prints the report's own print layout, every section open, to a PDF in the output folder's Report-PDFs"
	a.btn["copy"].Tooltip = "Save a copy of this report (web page, Word, PDF or summary) where you choose"
	a.search = ui.NewTextField("Search the entire loaded report (Enter for next match)", nil)
	a.search.Height, a.search.Grow = 28, 1
	a.search.OnEnter = a.searchEnter
	a.sBtn = mk("search", "Search", a.doSearch)
	a.sPrev = mk("prev", "Previous", func() { a.reveal(-1) })
	a.sNext = mk("next", "Next", func() { a.reveal(1) })
	a.sClear = mk("clear", "Clear", func() { a.clearSearch(false) })
	a.sStatus = ui.Text("Load a report to search it.", 10.5, ui.WeightNormal, ui.ToneMuted)
	a.sStatus.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#69788d"), ui.TwinText) }
	a.sRow = ui.HBox(4.2, a.search, a.sBtn, a.sPrev, a.sNext, a.sClear, a.sStatus)
	a.sRow.Align = ui.AlignCenter
	a.sRow.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Border: x.Theme.LineToken, BorderW: 1, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 8}}
	}
	a.notice = ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	a.notice.Wrap, a.notice.Hidden = true, true
	a.ident = ui.VBox(0, a.name, a.pathRow)
	a.topRow = ui.HBox(6, a.ident, a.actions)
	a.topRow.Align, a.actions.Justify = ui.AlignCenter, ui.AlignEnd
	a.noticeMore = detailsLink(func() { openDetails(a.ctx, "Details", a.noticeDetails) })
	a.noticeRow = ui.HBox(0, a.noticeMore, ui.Spacer())
	a.noticeRow.Hidden = true
	a.toolbar = ui.VBox(6, a.topRow, a.sRow, a.notice, a.noticeRow)
	a.toolbar.Style.Padding = ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}

	// Empty state (.report-empty .empty-modern).
	icon := &repIcon{name: "reportsLibrary"}
	et := ui.Text("No report is currently open", 14, ui.WeightSemibold, ui.ToneText)
	a.emptyTxt = ui.Text("Pick a saved report from the library, generate status or environment reports, or load an earlier inventory package folder.", 12.5, ui.WeightNormal, ui.ToneMuted)
	a.emptyTxt.Wrap, a.emptyTxt.Center = true, true
	a.emptyTxt.FixedW = 340
	eb := func(id, text string, primary bool, fn func()) *ui.Button {
		var b *ui.Button
		if primary {
			b = ui.PrimaryButton(text, fn)
		} else {
			b = ui.SecondaryButton(text, "", fn)
		}
		b.Height = 28
		a.emptyBtn[id] = b
		return b
	}
	row := ui.HBox(8,
		eb("generate", "Generate reports…", true, func() { a.SetView("generate") }),
		eb("previous", "Load previous report", false, a.loadPrevious),
		eb("reopen", "Reopen loaded report", false, func() { a.openViewer() }),
		eb("library", "Show saved library", false, func() { a.setCollapsed(false) }),
	)
	row.Wrap, row.RowGap, row.Justify = true, 8, ui.AlignCenter
	note := ui.Text("Reports generated by this application provide section navigation inside the viewer. The search bar above searches across all sections, including previous reports.", 10.5, ui.WeightNormal, ui.ToneMuted)
	note.Wrap, note.Center = true, true
	note.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#7b8798"), ui.TwinText) }
	a.emptyIcon, a.emptyNote = centered(icon), mvTop(9, note)
	a.empty = ui.VBox(8, a.emptyIcon, centered(et), centered(a.emptyTxt), mvTopPx(17.2, row), a.emptyNote)
	a.empty.FixedW = 420
	a.empty.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, Radius: 8, Padding: a.emptyPad}
	}

	// Generate reports (#repViewGenerate).
	a.gen = NewEmbeddedReports(api, places, func(fn func()) { a.onUI(fn) })
	a.gen.OnDone = func() { a.SetView("viewer"); a.loadLib(true) }
	a.genCard = ui.NewToolCard("Generate reports", a.openGenAbout, genFrame(a.gen.Frame()))
	a.genCard.Grow = 1

	a.cmpHold = ui.VBox(8)
	a.Grow = 1
	a.render()
	return a
}

// genFrame is the wizard's own 10 px inside the card (.wz-body).
func genFrame(w ui.Widget) ui.Widget {
	b := ui.VBox(0, grow(w))
	b.Grow = 1
	b.Style.Padding = ui.Uniform(10)
	return b
}

func centered(w ui.Widget) ui.Widget {
	b := ui.HBox(0, ui.Spacer(), w, ui.Spacer())
	return b
}

func (a *ReportsArea) onUI(fn func()) {
	if a.Post != nil {
		a.Post(fn)
	} else {
		fn()
	}
}

func (a *ReportsArea) relayout() {
	if a.Relayout != nil {
		a.Relayout()
	} else if a.ctx != nil && a.ctx.UI != nil {
		a.ctx.UI.Layout()
	}
}

// Start reads /api/state now and every 2 seconds, and the library once.
func (a *ReportsArea) Start() {
	if a.stop != nil {
		return
	}
	a.stop = make(chan struct{})
	stop := a.stop
	a.loadLib(false)
	if a.Places != nil && !a.placed {
		// The page remembers the library fold and the open view.
		go func() {
			if a.Places.Load() != nil {
				return
			}
			a.onUI(func() {
				a.placed = true
				a.collapsed = string(a.Places.Raw("repLibCollapsed")) == "true"
				if v := a.Places.Pick("repView"); v != "" && v != a.View && !a.chosen {
					a.SetView(v)
					return
				}
				a.render()
				a.relayout()
			})
		}()
	}
	a.syncCompare()
	go func() {
		for {
			a.load()
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (a *ReportsArea) Stop() {
	if a.stop != nil {
		close(a.stop)
		a.stop = nil
	}
	a.syncCompare()
}

// syncCompare runs the Compare view's own reads only while it shows.
func (a *ReportsArea) syncCompare() {
	s, ok := a.Compare.(interface {
		Start()
		Stop()
	})
	if !ok {
		return
	}
	if a.stop != nil && a.View == "compare" {
		s.Start()
	} else {
		s.Stop()
	}
}

func (a *ReportsArea) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var st RepState
	err := a.api.Get(ctx, "/api/state", &st)
	a.onUI(func() {
		if err == nil {
			a.state = &st
			noteConfirmStyle(st.UI.ConfirmStyle)
			a.refreshLoaded(false)
			a.render()
			a.relayout()
		}
	})
}

// refreshLoaded is refreshLoadedReport: a new serial opens the viewer.
func (a *ReportsArea) refreshLoaded(autoOpen bool) {
	st := a.state
	if st == nil {
		return
	}
	if st.LoadedReportAvailable && st.LoadedReportSerial != a.shownSerial {
		a.shownSerial = st.LoadedReportSerial
		a.viewerOpen = true
		a.readReport(true)
	} else if st.LoadedReportAvailable && autoOpen && !a.viewerOpen {
		a.openViewer()
	}
	if !st.LoadedReportAvailable {
		a.viewerOpen = false
		a.reader = nil
	}
}

// readReport reads /report/current and parses it.
func (a *ReportsArea) readReport(force bool) {
	st := a.state
	if st == nil || !st.LoadedReportAvailable {
		return
	}
	if !force && a.reader != nil && a.readSerial == st.LoadedReportSerial {
		return
	}
	s, ok := a.api.(streamer)
	if !ok {
		a.readErr = "This window cannot read the report's file. Open HTML externally shows it."
		return
	}
	serial := st.LoadedReportSerial
	a.reading, a.readErr = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var page *htmlview.View
		body, err := s.Stream(ctx, "GET", "/report/current?serial="+itoa64(serial), nil)
		if err == nil {
			data, rerr := io.ReadAll(io.LimitReader(body, 256<<20))
			body.Close()
			err = rerr
			if err == nil {
				page = htmlview.Open(string(data))
			}
		}
		a.onUI(func() {
			a.reading = false
			if err != nil {
				a.readErr = "The report could not be read: " + err.Error()
				a.sStatus.Text = "The report could not be opened. Load it again."
			} else {
				a.readSerial = serial
				a.reader = page
				a.reader.Print = a.printReport
				a.clearSearch(true)
			}
			a.render()
			a.relayout()
		})
	}()
}

func itoa64(n uint64) string {
	b := []byte{}
	if n == 0 {
		return "0"
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// SetView is setReportView.
func (a *ReportsArea) SetView(v string) {
	if v != "viewer" && v != "generate" && v != "compare" {
		v = "viewer"
	}
	a.View, a.chosen = v, true
	a.tabs.Active = map[string]int{"viewer": 0, "generate": 1, "compare": 2}[v]
	if v == "generate" && a.ctx != nil {
		a.gen.Open(a.ctx)
	}
	if a.Places != nil {
		a.Places.SetPick("repView", v)
	}
	a.syncCompare()
	a.render()
	a.relayout()
}

func (a *ReportsArea) setCollapsed(c bool) {
	a.collapsed = c
	if a.Places != nil {
		a.Places.SetRaw("repLibCollapsed", c)
	}
	a.render()
	a.relayout()
}

func (a *ReportsArea) controlsCollapsed() bool { return a.btn["collapse"].Text == "Expand controls" }

// collapseControls is setReportHeaderCollapsed.
func (a *ReportsArea) collapseControls(c bool) {
	if c {
		a.btn["collapse"].Text = "Expand controls"
	} else {
		a.btn["collapse"].Text = "Collapse controls"
	}
	a.render()
	a.relayout()
}

func (a *ReportsArea) say(s string) {
	a.notice.Text, a.notice.Hidden = s, s == ""
	a.noticeRow.Hidden = true
}

func (a *ReportsArea) post(path string, body any, then func(raw json.RawMessage, err error)) {
	api := a.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out json.RawMessage
		err := api.Post(ctx, path, body, &out)
		a.onUI(func() {
			if then != nil {
				then(out, err)
			} else if err != nil {
				a.say(err.Error())
			}
			a.render()
			a.relayout()
		})
	}()
}

// openKind is openKind: /api/open by kind.
func (a *ReportsArea) openKind(kind string) {
	a.say("")
	a.post("/api/open", map[string]any{"kind": kind}, nil)
}

// printReport is the report's own Print buttons. A report prints from the
// browser, whose print window has the preview and the choice of printer.
func (a *ReportsArea) printReport() {
	a.openKind("loadedhtml")
	a.say("The report opened in your browser. Print it from there, or use Open PDF here.")
}

// openPdf is openReportPdf.
func (a *ReportsArea) openPdf() {
	if a.pdfBusy {
		return
	}
	a.pdfBusy = true
	a.render()
	a.post("/api/open", map[string]any{"kind": "loadedpdf"}, func(_ json.RawMessage, err error) {
		a.pdfBusy = false
		if err != nil {
			a.say(err.Error())
			var eb interface{ ErrBody() []byte }
			var out struct {
				Details string `json:"details"`
			}
			if errors.As(err, &eb) && readJSON(eb.ErrBody(), &out) == nil && out.Details != "" {
				a.noticeDetails, a.noticeRow.Hidden = out.Details, false
			}
		}
	})
}

func (a *ReportsArea) doCopyPath() {
	if a.state == nil || a.state.LoadedReportPath == "" || a.ctx == nil {
		return
	}
	ok := a.ctx.Host != nil && a.ctx.Host.SetClipboardText(a.state.LoadedReportPath)
	if ok {
		a.copyPath.Text = "Copied"
	} else {
		a.copyPath.Text = "Copy failed"
		a.say("The path could not be copied automatically. Select it and press Ctrl+C.")
	}
	a.relayout()
	go func() {
		time.Sleep(1600 * time.Millisecond)
		a.onUI(func() { a.copyPath.Text = "Copy path"; a.relayout() })
	}()
}

// loadPrevious is loadPrevious: Windows' own folder window, then the
// state read opens the new report.
func (a *ReportsArea) loadPrevious() {
	a.say("")
	a.post("/api/browse-report", map[string]any{}, func(raw json.RawMessage, err error) {
		if err != nil {
			a.say(err.Error())
			return
		}
		var out struct {
			Selected bool `json:"selected"`
		}
		_ = readJSON(raw, &out)
		if out.Selected {
			a.SetView("viewer")
			go a.loadThen(true)
		}
	})
}

// loadThen reads the state and opens the viewer.
func (a *ReportsArea) loadThen(open bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var st RepState
	err := a.api.Get(ctx, "/api/state", &st)
	a.onUI(func() {
		if err != nil {
			return
		}
		a.state = &st
		a.refreshLoaded(open)
		if open {
			a.openViewer()
		}
		a.render()
		a.relayout()
	})
}

func (a *ReportsArea) openViewer() {
	if a.state == nil || !a.state.LoadedReportAvailable {
		return
	}
	a.viewerOpen = true
	a.readReport(false)
	a.render()
	a.relayout()
}

func (a *ReportsArea) toggleViewer() {
	if a.viewerOpen {
		a.viewerOpen = false
		a.clearSearch(true)
		a.emptyTxt.Text = "The report is still loaded. Reopen it when you want to continue reviewing it."
	} else {
		a.openViewer()
	}
	a.render()
	a.relayout()
}

// openSaveCopy is the Save a copy window (rcOpen) for the loaded report.
func (a *ReportsArea) openSaveCopy() {
	if a.ctx == nil || a.state == nil {
		return
	}
	items := [][3]string{{"loadedhtml", "Inventory report", "Web page"}}
	if a.state.LoadedReportDocxPath != "" {
		items = append(items, [3]string{"loadeddocx", "Inventory report", "Word"})
	}
	items = append(items, [3]string{"loadedpdf", "Inventory report", "PDF"})
	if a.state.LoadedReportSummaryPath != "" {
		items = append(items, [3]string{"loadedsummary", "Summary", "Text"})
	}
	OpenSaveCopy(a.ctx, a.api, a.onUI, "Save a copy of the report", items)
}

// OpenSaveCopy is #rcDialog: one Save as… per report file, through
// Windows' own Save as box (/api/report/savecopy, by kind only).
func OpenSaveCopy(x *ui.Ctx, api API, onUI func(func()), title string, items [][3]string) {
	status := ui.Text(" ", 12, ui.WeightNormal, ui.ToneMuted)
	status.Wrap = true
	list := ui.VBox(8)
	for _, it := range items {
		it := it
		name := ui.Text(it[1], 12.5, ui.WeightSemibold, ui.ToneText)
		what := ui.Text(it[2], 12, ui.WeightNormal, ui.ToneMuted)
		b := ui.SecondaryButton("Save as…", "", func() {
			status.Text, status.Tone = "Choose where to save the copy…", ui.ToneMuted
			x.Invalidate()
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				defer cancel()
				var out struct {
					Cancelled bool   `json:"cancelled"`
					Path      string `json:"path"`
				}
				err := api.Post(ctx, "/api/report/savecopy", map[string]any{"kind": it[0]}, &out)
				onUI(func() {
					switch {
					case err != nil:
						status.Text, status.Tone = err.Error(), ui.ToneBad
					case out.Cancelled:
						status.Text, status.Tone = "Nothing was saved.", ui.ToneMuted
					default:
						status.Text, status.Tone = "Saved a copy to "+out.Path+".", ui.ToneMuted
					}
					if x.UI != nil {
						x.UI.Layout()
					}
					x.Invalidate()
				})
			}()
		})
		b.Small = true
		row := ui.HBox(10, ui.VBox(0, name, what), ui.Spacer(), b)
		row.Align = ui.AlignCenter
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{Border: x.Theme.LineToken, BorderW: 1, BorderSides: ui.Sides(false, false, true, false), Padding: ui.Insets{Top: 4, Bottom: 8}}
		}
		list.Children = append(list.Children, row)
	}
	closeB := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDialog(title, ui.VBox(10, list, status), closeB)
	d.Width = 460
	closeB.OnClick = d.Close
	d.Show(x)
}

// --- Search (viewerSearch) ---

func (a *ReportsArea) searchEnter() {
	q := strings.TrimSpace(a.search.Value)
	if a.reader != nil && q != "" && q == a.reader.Query && len(a.reader.Matches) > 0 {
		a.reveal(1)
		return
	}
	a.doSearch()
}

func (a *ReportsArea) doSearch() {
	if !a.viewerOpen || a.reader == nil {
		return
	}
	q := strings.TrimSpace(a.search.Value)
	if q == "" {
		a.reader.ClearSearch()
		a.sStatus.Text = "Enter text to search the report."
		a.render()
		return
	}
	n := a.reader.Search(q)
	if n == 0 {
		a.sStatus.Text = "No matches for \"" + q + "\"."
	} else {
		a.sStatus.Text = "Match 1 of " + itoa(n) + "."
	}
	a.render()
	a.relayout()
}

func (a *ReportsArea) reveal(step int) {
	if a.reader == nil || len(a.reader.Matches) == 0 {
		return
	}
	a.reader.Reveal(a.reader.Current + step)
	a.sStatus.Text = "Match " + itoa(a.reader.Current+1) + " of " + itoa(len(a.reader.Matches)) + "."
	a.render()
	a.relayout()
}

// clearSearch is clearViewerSearch.
func (a *ReportsArea) clearSearch(silent bool) {
	if a.reader != nil {
		a.reader.ClearSearch()
	}
	if !silent {
		a.search.SetValue("")
	}
	if a.state != nil && a.state.LoadedReportAvailable {
		a.sStatus.Text = "Search the complete loaded report."
	} else {
		a.sStatus.Text = "Load a report to search it."
	}
	a.render()
}

// --- Library (#repLib) ---

// loadLib is repLibLoad.
func (a *ReportsArea) loadLib(force bool) {
	l := a.lib
	if l.loading || (l.loaded && !force) {
		return
	}
	l.loading, l.err = true, ""
	a.libPane.status = "Scanning output folder…"
	api := a.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			Root      string        `json:"root"`
			Reports   []SavedReport `json:"reports"`
			Truncated bool          `json:"truncated"`
		}
		err := api.Get(ctx, "/api/reports/list", &out)
		a.onUI(func() {
			l.loading = false
			if err != nil {
				l.err = err.Error()
				a.libPane.status = "Saved report list is unavailable right now."
			} else {
				l.loaded, l.root, l.reports, l.truncated = true, out.Root, out.Reports, out.Truncated
				base := ""
				if l.root != "" {
					base = "Saved in " + l.root
				}
				if l.truncated {
					a.libPane.status = "Showing newest " + itoa(len(l.reports)) + " reports"
					if base != "" {
						a.libPane.status += " · " + base
					}
				} else {
					a.libPane.status = base
				}
			}
			a.libPane.dirty = true
			a.render()
			a.relayout()
			if a.onLib != nil {
				a.onLib()
			}
		})
	}()
}

// openItem is repLibOpenItem.
func (a *ReportsArea) openItem(r SavedReport) {
	a.lib.activeID = r.ID
	if a.lib.activeID == "" {
		a.lib.activeID = r.HTMLPath + r.Folder
	}
	a.libPane.dirty = true
	mode := "external"
	if r.HTMLPath != "" {
		mode = "viewer"
	}
	target := r.HTMLPath
	for _, p := range []string{r.WordPath, r.PDFPath, r.Folder} {
		if target == "" {
			target = p
		}
	}
	a.say("")
	a.post("/api/reports/open", map[string]any{"id": r.ID, "path": target, "mode": mode}, func(raw json.RawMessage, err error) {
		if err != nil {
			a.say(err.Error())
			return
		}
		var out struct {
			Mode   string `json:"mode"`
			Loaded bool   `json:"loaded"`
		}
		_ = readJSON(raw, &out)
		if out.Mode == "external" || !out.Loaded {
			name := r.Title
			if name == "" {
				name = "the report"
			}
			a.notice.Tone = ui.ToneMuted
			a.say("Opened " + name + ".")
			return
		}
		a.notice.Tone = ui.ToneBad
		a.SetView("viewer")
		go a.loadThen(true)
	})
}

// --- Rendering ---

func (a *ReportsArea) render() {
	st := a.state
	avail := st != nil && st.LoadedReportAvailable
	a.libBtn.Hidden = a.View != "viewer"
	if a.collapsed {
		a.libBtn.Text, a.libBtn.Icon = "Show library", "expandSidebar"
		a.libBtn.Tooltip = "Show the saved reports library"
	} else {
		a.libBtn.Text, a.libBtn.Icon = "Hide library", "collapseSidebar"
		a.libBtn.Tooltip = "Collapse the saved reports library"
	}
	if avail {
		a.name.Text = st.LoadedReportName
		if a.name.Text == "" {
			a.name.Text = "Loaded inventory report"
		}
		a.path.Text = st.LoadedReportPath
	} else {
		a.name.Text = "No report loaded"
		a.path.Text = "Run an inventory or load a previous inventory package."
	}
	a.copyPath.Hidden = !(avail && st.LoadedReportPath != "")
	// setReportButtons.
	a.btn["html"].Disabled = !avail
	a.btn["folder"].Disabled = !avail
	a.btn["word"].Disabled = !(avail && st.LoadedReportDocxPath != "")
	a.btn["pdf"].Disabled = !avail || a.pdfBusy
	if a.pdfBusy {
		a.btn["pdf"].Text = "Making the PDF…"
	} else {
		a.btn["pdf"].Text = "Open PDF"
	}
	a.btn["summary"].Disabled = !(avail && st.LoadedReportSummaryPath != "")
	a.btn["copy"].Disabled = !avail
	a.btn["toggle"].Disabled = !avail
	if a.viewerOpen {
		a.btn["toggle"].Text = "Close report"
	} else {
		a.btn["toggle"].Text = "Reopen report"
	}
	a.sBtn.Disabled = !avail || !a.viewerOpen
	a.sClear.Disabled = !avail || !a.viewerOpen
	has := a.reader != nil && len(a.reader.Matches) > 0
	a.sPrev.Disabled, a.sNext.Disabled = !has, !has
	if !has && a.sStatus.Text == "" {
		a.sStatus.Text = "Load a report to search it."
	}
	if !avail && !strings.HasPrefix(a.sStatus.Text, "Load") {
		a.sStatus.Text = "Load a report to search it."
	}
	coll := a.controlsCollapsed()
	a.pathRow.Hidden, a.sRow.Hidden = coll || a.low, coll
	for id, b := range a.btn {
		switch id {
		case "html", "word", "pdf", "summary", "copy", "folder", "toggle":
			b.Hidden = coll
		}
	}
	a.emptyBtn["reopen"].Hidden = !(avail && !a.viewerOpen)
	a.emptyBtn["library"].Hidden = !a.collapsed
	if !avail {
		a.emptyTxt.Text = "Pick a saved report from the library, generate status or environment reports, or load an earlier inventory package folder."
	}
	a.libPane.dirty = true
	// Children for the current view.
	kids := []ui.Widget{a.head}
	switch a.View {
	case "generate":
		kids = append(kids, a.genCard)
	case "compare":
		if a.Compare != nil {
			kids = append(kids, a.Compare)
		} else {
			kids = append(kids, a.cmpHold)
		}
	default:
		if !a.collapsed {
			kids = append(kids, a.libPane)
		}
		kids = append(kids, a.toolbar)
		switch {
		case a.viewerOpen && a.reader != nil:
			kids = append(kids, a.reader)
		case a.viewerOpen && (a.reading || a.readErr != ""):
			kids = append(kids, a.readingNote())
		default:
			kids = append(kids, a.empty)
		}
	}
	a.Children = kids
}

func (a *ReportsArea) readingNote() ui.Widget {
	t := "Reading the report…"
	tone := ui.ToneMuted
	if a.readErr != "" {
		t, tone = a.readErr, ui.ToneBad
	}
	l := ui.Text(t, 12.5, ui.WeightNormal, tone)
	l.Wrap = true
	b := ui.VBox(8, l)
	b.FixedW = 420
	return b
}

func (a *ReportsArea) openGenAbout() {
	if a.ctx == nil {
		return
	}
	closeBtn := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("About Generate reports", ui.VBox(10,
		formHelp("Build migration, environment, and operations deliverables in HTML, Word, PDF, Excel, CSV, Markdown, or JSON and save them to Status-Reports.")), closeBtn)
	closeBtn.OnClick = d.Open(a.ctx)
}

func (a *ReportsArea) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

// Layout: the head (49 px) over the view, 8 px apart; the viewer is the
// 260 px library and the canvas (toolbar over the reader or empty state).
func (a *ReportsArea) Layout(x *ui.Ctx, r ui.Rect) {
	if a.ctx == nil && a.View == "generate" {
		// Chosen before the area was ever shown (Ctrl+K, a link).
		defer func() { a.gen.Open(x) }()
	}
	a.ctx = x
	a.Bounds = r
	in := r // .rep-pillar-shell reaches the window's edges
	// A short window (the page's @media (max-height:580px)): a lower head
	// and toolbar, and an empty state without its icon and note.
	win := x.WindowSize()
	a.short = win.H > 0 && win.H <= 580
	// Up to 720 px high the line under the report's name gives its room up.
	if low := win.H > 0 && win.H <= 720; low != a.low {
		a.low = low
		a.pathRow.Hidden = low || a.sRow.Hidden
	}
	hh, tbPad := 49.0, ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}
	a.emptyPad = ui.Insets{Top: 16, Right: 20, Bottom: 16, Left: 20}
	a.empty.Gap = 8
	if a.short {
		hh, tbPad = 41, ui.Insets{Top: 4, Right: 8, Bottom: 4, Left: 8}
		a.emptyPad, a.empty.Gap = ui.Insets{Top: 10, Right: 14, Bottom: 10, Left: 14}, 6
	}
	a.headH, a.toolbar.Style.Padding = hh, tbPad
	a.emptyIcon.Base().Hidden, a.emptyNote.Base().Hidden = a.short, a.short
	a.head.Layout(x, ui.Rect{X: in.X, Y: in.Y, W: in.W, H: hh})
	body := ui.Rect{X: in.X, Y: in.Y + hh + 8, W: in.W, H: math.Max(0, in.H-hh-8)}
	switch a.View {
	case "generate":
		body.H -= 10
		a.genCard.Layout(x, body)
		return
	case "compare":
		if a.Compare != nil {
			a.Compare.Layout(x, body)
		} else {
			a.cmpHold.Layout(x, body)
		}
		return
	}
	cv := body
	if !a.collapsed {
		lw := 260.0
		switch {
		case win.W > 0 && win.W <= 820:
			lw = 196
		case win.W > 0 && win.W <= 1100:
			lw = 220
		}
		if a.short && win.W <= 820 {
			lw = 170
		}
		a.libPane.Layout(x, ui.Rect{X: body.X, Y: body.Y, W: lw, H: body.H})
		cv = ui.Rect{X: body.X + lw + 8, Y: body.Y, W: body.W - lw - 8, H: body.H}
	}
	a.canvasW, a.canvasR = nil, cv
	a.fitTop(x, cv.W-26)
	a.fitSearch(x, cv.W-26)
	tb := ui.MeasureOf(x, a.toolbar, ui.Size{W: cv.W - 2, H: cv.H})
	a.toolbar.Layout(x, ui.Rect{X: cv.X + 1, Y: cv.Y + 1, W: cv.W - 2, H: tb.H})
	view := ui.Rect{X: cv.X + 1, Y: cv.Y + 1 + tb.H, W: cv.W - 2, H: math.Max(0, cv.H-2-tb.H)}
	switch {
	case a.viewerOpen && a.reader != nil:
		a.reader.Layout(x, view)
	case a.viewerOpen && (a.reading || a.readErr != ""):
		w := a.Children[len(a.Children)-1]
		m := ui.MeasureOf(x, w, ui.Size{W: 420, H: view.H})
		w.Layout(x, ui.Rect{X: view.X + (view.W-420)/2, Y: view.Y + (view.H-m.H)/2, W: 420, H: m.H})
	default:
		w := math.Min(420, view.W-24)
		a.empty.FixedW = w
		m := ui.MeasureOf(x, a.empty, ui.Size{W: w, H: view.H})
		a.empty.Layout(x, ui.Rect{X: view.X + (view.W-w)/2, Y: a.emptyY(view, m.H), W: w, H: math.Min(m.H, math.Max(0, view.H-10))})
	}
}

// fitTop puts the buttons beside the report's name where both fit
// (.report-ident { flex: 1 1 340px }), and under it where they don't.
func (a *ReportsArea) fitTop(x *ui.Ctx, w float64) {
	a.actions.Wrap = false
	need := ui.MeasureOf(x, a.actions, ui.Size{W: 1e4, H: 40}).W
	a.actions.Wrap = true
	if beside := 340+a.topRow.Gap+need <= w; beside {
		a.topRow.Axis, a.ident.Grow, a.ident.Shrink, a.actions.FixedW = ui.AxisRow, 1, true, math.Ceil(need)
		a.actions.Justify = ui.AlignEnd
		a.topRow.Align = ui.AlignCenter
	} else {
		a.topRow.Axis, a.ident.Grow, a.ident.Shrink, a.actions.FixedW = ui.AxisColumn, 0, false, 0
		a.actions.Justify = ui.AlignStart
		a.topRow.Align = ui.AlignStretch
	}
}

// fitSearch gives the search status its own line (.search-status { min-width:
// 175px }): it wraps only where the field next to it needs the room.
func (a *ReportsArea) fitSearch(x *ui.Ctx, w float64) {
	s := a.sStatus
	s.Wrap, s.Right, s.FixedW = false, true, 0
	need := math.Ceil(ui.MeasureOf(x, s, ui.Size{W: 1e4, H: 40}).W)
	free := w - 5*a.sRow.Gap
	for _, b := range []*ui.Button{a.sBtn, a.sPrev, a.sNext, a.sClear} {
		free -= ui.MeasureOf(x, b, ui.Size{W: w, H: 40}).W
	}
	const field = 340 // .viewer-search input { flex: 1 1 340px }
	if over := field + need - free; over > 0 {
		need -= over * need / (field + need)
	}
	least := 175.0
	if w < 614 {
		least = 96
	}
	s.Wrap, s.FixedW = true, math.Max(least, need)
}

// emptyY centers the empty state; on a short window it starts at the top
// (.report-empty { align-items:flex-start; padding:8px }).
func (a *ReportsArea) emptyY(view ui.Rect, h float64) float64 {
	if a.short {
		return view.Y + 8
	}
	return view.Y + math.Max(8, (view.H-h)/2)
}

func (a *ReportsArea) Paint(x *ui.Ctx, c ui.Canvas) {
	if a.View == "viewer" {
		cv := a.canvasR
		c.FillRoundRect(cv, 10, x.Theme.Surface)
		// The viewer's empty area (.report-empty) is surface-2.
		if !(a.viewerOpen && a.reader != nil) {
			tb := a.toolbar.Bounds
			c.PushClip(cv)
			c.FillRect(ui.Rect{X: cv.X, Y: tb.Bottom(), W: cv.W, H: cv.Bottom() - tb.Bottom()}, x.Theme.Themed(ui.Hex("#f7f9fc"), ui.TwinFill))
			c.PopClip()
		}
		c.FillRect(ui.Rect{X: cv.X + 1, Y: a.toolbar.Bounds.Bottom() - 1, W: cv.W - 2, H: 1}, x.Theme.LineToken)
		ui.PaintChildren(x, c, &a.Node)
		c.StrokeRoundRect(cv, 10, 1, x.Theme.LineToken)
		return
	}
	ui.PaintChildren(x, c, &a.Node)
	if a.View == "compare" && a.Compare == nil {
		f := x.Theme.SansFont(12.5, ui.WeightNormal)
		r := a.cmpHold.Bounds
		ui.TextCentered(c, f, x.Theme.Muted, r.X+16, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 40}, "Compare before & after comes with the native Discovery screens.")
	}
}

func (a *ReportsArea) Event(*ui.Ctx, *ui.Event) bool { return false }

// repIcon is .empty-modern-icon: a 44 px soft-blue tile with the icon.
type repIcon struct {
	ui.Node
	name string
}

func (i *repIcon) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 44, H: 44} }
func (i *repIcon) Layout(_ *ui.Ctx, r ui.Rect)      { i.Bounds = r }
func (i *repIcon) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (i *repIcon) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(i.Bounds, 12, x.Theme.Themed(ui.Hex("#eff6ff"), ui.TwinFill))
	c.StrokeRoundRect(i.Bounds, 12, 1, x.Theme.Themed(ui.Hex("#b9cdf2"), ui.TwinFill))
	ui.Icon(c, i.name, ui.Rect{X: i.Bounds.X + 11, Y: i.Bounds.Y + 11, W: 22, H: 22}, x.Theme.Themed(x.Theme.Primary, ui.TwinText))
}

// ---- Library pane ----

type libRow struct {
	group  string
	report *SavedReport
	y, h   float64
	meta   []string
}

type repLibPane struct {
	ui.Node
	a      *ReportsArea
	status string
	filter *ui.TextField
	refB   *ui.Button
	openB  *ui.Button
	genB   *ui.Button
	rows   []libRow
	total  float64
	offset float64
	dirty  bool
	listR  ui.Rect
	lastW  float64
	// dy is how much the rows start lower when the two buttons stack.
	dy float64
}

func newRepLibPane(a *ReportsArea) *repLibPane {
	p := &repLibPane{a: a, dirty: true}
	p.filter = ui.NewTextField("Filter saved reports…", func(v string) { a.lib.filter = v; p.dirty = true; a.relayout() })
	p.filter.Height = 28
	p.refB = ui.SecondaryButton("Refresh", "", func() { a.loadLib(true) })
	p.refB.Height, p.refB.ExactHeight, p.refB.FontSize, p.refB.PadX = 28, true, 10.5, 8
	p.refB.Tooltip = "Scan the output folder for saved reports"
	p.openB = ui.SecondaryButton("Open saved…", "", a.loadPrevious)
	p.openB.Height, p.openB.ExactHeight = 28, true
	p.openB.Tooltip = "Browse for an inventory or report folder"
	p.genB = ui.PrimaryButton("Generate reports…", func() { a.SetView("generate") })
	p.genB.Height, p.genB.ExactHeight = 28, true
	p.genB.Tooltip = "Open the 5-step report generator"
	p.genB.Grow = 1
	p.Children = []ui.Widget{p.refB, p.filter, p.openB, p.genB}
	return p
}

func (p *repLibPane) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (p *repLibPane) shown() []SavedReport {
	q := strings.Fields(strings.ToLower(strings.TrimSpace(p.a.lib.filter)))
	var out []SavedReport
	for _, r := range p.a.lib.reports {
		hay := strings.ToLower(strings.Join([]string{r.Title, r.Server, r.GroupLabel, r.Group, r.Folder, r.HTMLPath}, " "))
		ok := true
		for _, t := range q {
			if !strings.Contains(hay, t) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, r)
		}
	}
	return out
}

func repFormats(r SavedReport) string {
	var f []string
	if r.HTMLPath != "" {
		f = append(f, "HTML")
	}
	if r.WordPath != "" {
		f = append(f, "Word")
	}
	if r.PDFPath != "" {
		f = append(f, "PDF")
	}
	return strings.Join(f, " · ")
}

// libTime is mpTime: local time (rule 148).
func libTime(s string) string {
	if s == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return whenOf(t.Local(), false)
}

func (p *repLibPane) build(x *ui.Ctx) {
	p.rows = p.rows[:0]
	shown := p.shown()
	w := p.Bounds.W - 2 - 12 - 18
	nameF := x.Theme.SansFont(11, ui.WeightSemibold)
	metaF := x.Theme.SansFont(10.5, ui.WeightNormal)
	monoF := x.Theme.MonoFont(10.5, ui.WeightNormal)
	known := map[string]bool{}
	groups := append([][2]string{}, repGroupOrder...)
	for _, g := range repGroupOrder {
		known[g[0]] = true
	}
	for _, r := range shown {
		g := strings.ToLower(r.Group)
		if g != "" && !known[g] {
			known[g] = true
			label := r.GroupLabel
			if label == "" {
				label = r.Group
			}
			groups = append(groups, [2]string{g, label})
		}
	}
	groups = append(groups, [2]string{"__other", "Other reports"})
	y := 6.0
	for _, g := range groups {
		var items []int
		for i, r := range shown {
			k := strings.ToLower(r.Group)
			if (g[0] == "__other" && (k == "" || !known[k])) || k == g[0] {
				items = append(items, i)
			}
		}
		if len(items) == 0 {
			continue
		}
		label := g[1]
		if l := shown[items[0]].GroupLabel; l != "" && g[0] != "__other" {
			label = l
		}
		p.rows = append(p.rows, libRow{group: strings.ToUpper(label) + " (" + itoa(len(items)) + ")", y: y, h: 25})
		y += 25 + 6
		for _, i := range items {
			r := shown[i]
			left := []string{}
			if r.Server != "" && r.Server != r.Title {
				left = append(left, r.Server)
			}
			if t := libTime(r.ModifiedAt); t != "" {
				left = append(left, t)
			}
			lt := strings.Join(left, " · ")
			if lt == "" {
				lt = "Saved report"
			}
			fm := repFormats(r)
			fw := 0.0
			if fm != "" {
				fw = x.Measure(monoF, fm).W + 6
			}
			ml := ui.WrapText(x, metaF, lt, w-fw)
			nl := 1
			_ = nameF
			h := 16.0 + 16 + 3 + float64(len(ml))*15.2 + float64(nl-1)*16
			rr := r
			p.rows = append(p.rows, libRow{report: &rr, y: y, h: h, meta: ml})
			y += h + 6
		}
	}
	p.total = y
	p.dirty = false
}

func (p *repLibPane) Layout(x *ui.Ctx, r ui.Rect) {
	p.Bounds = r
	in := r.Inset(ui.Uniform(1))
	rw := ui.MeasureOf(x, p.refB, ui.Size{W: 200, H: 28}).W
	p.refB.Layout(x, ui.Rect{X: in.Right() - 12 - rw, Y: in.Y + 9, W: rw, H: 28})
	p.filter.Layout(x, ui.Rect{X: in.X + 8, Y: in.Y + 55, W: in.W - 16, H: 28})
	ow := ui.MeasureOf(x, p.openB, ui.Size{W: 200, H: 28}).W
	p.dy = 0
	if gw := ui.MeasureOf(x, p.genB, ui.Size{W: 200, H: 28}).W; ow+6+gw > in.W-16 {
		// Side by side their words would be cut off: one above the other.
		p.dy = 34
		p.openB.Layout(x, ui.Rect{X: in.X + 8, Y: in.Y + 89, W: in.W - 16, H: 28})
		p.genB.Layout(x, ui.Rect{X: in.X + 8, Y: in.Y + 89 + p.dy, W: in.W - 16, H: 28})
	} else {
		p.openB.Layout(x, ui.Rect{X: in.X + 8, Y: in.Y + 89, W: ow, H: 28})
		p.genB.Layout(x, ui.Rect{X: in.X + 8 + ow + 6, Y: in.Y + 89, W: in.W - 16 - ow - 6, H: 28})
	}
	top := in.Y + 126 + p.dy
	if p.status != "" {
		top += 24.2
	}
	p.listR = ui.Rect{X: in.X, Y: top, W: in.W, H: math.Max(0, in.Bottom()-top)}
	if p.dirty || p.lastW != r.W {
		p.lastW = r.W
		p.build(x)
	}
	p.offset = math.Max(0, math.Min(p.offset, math.Max(0, p.total-p.listR.H)))
}

func (p *repLibPane) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	b := p.Bounds
	c.FillRoundRect(b, 10, t.Surface)
	in := b.Inset(ui.Uniform(1))
	// Head: Saved reports and the count pill.
	hf := t.SansFont(12, 650)
	room := p.refB.Bounds.X - 8 - (in.X + 12)
	name := ui.TextFits(c, hf, "Saved reports", room)
	c.Text(hf, t.Ink, in.X+12, in.Y+14, name)
	tw := c.MeasureText(hf, name).W
	cf := t.SansFont(10.5, ui.WeightSemibold)
	cnt := itoa(len(p.a.lib.reports))
	pill := ui.Rect{X: in.X + 12 + tw + 6, Y: in.Y + 15, W: c.MeasureText(cf, cnt).W + 14, H: 18}
	if pill.Right() <= p.refB.Bounds.X-4 {
		c.FillRoundRect(pill, 9, t.Surface3)
		ui.TextCentered(c, cf, t.Muted, pill.X+7, pill, cnt)
	}
	c.FillRect(ui.Rect{X: in.X, Y: in.Y + 46, W: in.W, H: 1}, t.Themed(ui.Hex("#eef1f5"), ui.TwinFill))
	c.FillRect(ui.Rect{X: in.X, Y: in.Y + 125 + p.dy, W: in.W, H: 1}, t.Themed(ui.Hex("#eef1f5"), ui.TwinFill))
	if p.status != "" {
		sf := t.SansFont(10.5, ui.WeightNormal)
		sr := ui.Rect{X: in.X, Y: in.Y + 126 + p.dy, W: in.W, H: 24.2}
		ui.TextCentered(c, sf, t.Themed(hintInk, ui.TwinText), sr.X+10, sr, ui.TextFits(c, sf, p.status, sr.W-20))
		c.FillRect(ui.Rect{X: sr.X, Y: sr.Bottom() - 1, W: sr.W, H: 1}, t.Themed(ui.Hex("#eef1f5"), ui.TwinFill))
	}
	ui.PaintChildren(x, c, &p.Node)
	c.PushClip(p.listR)
	lr := p.listR
	if len(p.rows) == 0 {
		ef := t.SansFont(12, ui.WeightNormal)
		msg := "No saved reports found in the output folder yet."
		if len(p.a.lib.reports) > 0 {
			msg = "No saved reports match that filter."
		}
		for i, l := range ui.WrapText(x, ef, msg, lr.W-20) {
			lw := c.MeasureText(ef, l).W
			c.Text(ef, t.Ink2, lr.X+(lr.W-lw)/2, lr.Y+16+float64(i)*17.4, l)
		}
	}
	gf := t.SansFont(10.5, 650)
	nf := t.MonoFont(11, ui.WeightSemibold)
	mf := t.SansFont(10.5, ui.WeightNormal)
	monoF := t.MonoFont(10.5, ui.WeightNormal)
	cur := ""
	if p.a.state != nil {
		cur = strings.ToLower(p.a.state.LoadedReportPath)
	}
	pt := x.Pointer()
	for _, row := range p.rows {
		y := lr.Y + row.y - p.offset
		if y > lr.Bottom() || y+row.h < lr.Y {
			continue
		}
		if row.report == nil {
			ui.TextSpaced(c, gf, t.Themed(ui.Hex("#8a95a6"), ui.TwinText), lr.X+6+8, y+7, row.group, 0.63)
			continue
		}
		r := row.report
		ir := ui.Rect{X: lr.X + 6, Y: y, W: lr.W - 12, H: row.h}
		active := (p.a.lib.activeID != "" && (r.ID == p.a.lib.activeID || r.HTMLPath+r.Folder == p.a.lib.activeID)) || (cur != "" && r.HTMLPath != "" && strings.ToLower(r.HTMLPath) == cur)
		switch {
		case active:
			c.FillRoundRect(ir, 8, t.Themed(ui.Hex("#e6efff"), ui.TwinFill))
			c.StrokeRoundRect(ir, 8, 1, t.Themed(ui.Hex("#b9cdf2"), ui.TwinFill))
			c.FillRoundRect(ui.Rect{X: ir.X, Y: ir.Y, W: 3, H: ir.H}, 1.5, t.Primary)
		case x.Hovered(p) && ir.Contains(pt):
			c.FillRoundRect(ir, 8, t.Surface2)
		}
		title := r.Title
		if title == "" {
			title = r.Server
		}
		if title == "" {
			title = "Report"
		}
		c.Text(nf, t.Ink, ir.X+10, ir.Y+9, ui.TextFits(c, nf, title, ir.W-20))
		fm := repFormats(*r)
		fw := 0.0
		if fm != "" {
			fw = c.MeasureText(monoF, fm).W
			c.Text(monoF, t.Themed(hintInk, ui.TwinText), ir.Right()-10-fw, ir.Y+9+16+3+(float64(len(row.meta))*15.2-15.2)/2, fm)
		}
		for i, l := range row.meta {
			c.Text(mf, t.Themed(hintInk, ui.TwinText), ir.X+10, ir.Y+9+16+3+float64(i)*15.2, l)
		}
	}
	c.PopClip()
	if p.total > lr.H {
		h := math.Max(24, lr.H*lr.H/p.total)
		y := lr.Y + (lr.H-h)*p.offset/(p.total-lr.H)
		c.FillRoundRect(ui.Rect{X: lr.Right() - 7, Y: y, W: 5, H: h}, 2.5, t.Faint)
	}
	c.StrokeRoundRect(b, 10, 1, t.LineToken)
}

func (p *repLibPane) Event(x *ui.Ctx, e *ui.Event) bool {
	if !p.listR.Contains(e.Pos) {
		return false
	}
	switch e.Kind {
	case ui.MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		if p.total <= p.listR.H {
			return false
		}
		p.offset = math.Max(0, math.Min(p.total-p.listR.H, p.offset-e.Wheel*ui.WheelLine))
		x.Invalidate()
		return true
	case ui.MouseMove, ui.MouseLeave:
		x.Invalidate()
	case ui.MouseDown:
		return e.Button == ui.ButtonLeft
	case ui.MouseUp:
		if e.Button != ui.ButtonLeft {
			return false
		}
		for _, row := range p.rows {
			y := p.listR.Y + row.y - p.offset
			if row.report != nil && e.Pos.Y >= y && e.Pos.Y < y+row.h {
				p.a.openItem(*row.report)
				return true
			}
		}
	}
	return false
}

// KeyParts are the reports in the list.
func (p *repLibPane) KeyParts() []ui.Rect {
	var out []ui.Rect
	for _, row := range p.rows {
		if row.report != nil {
			out = append(out, ui.Rect{X: p.listR.X, Y: p.listR.Y + row.y - p.offset, W: p.listR.W, H: row.h})
		}
	}
	return out
}

// ShowPart scrolls the list to a report.
func (p *repLibPane) ShowPart(_ *ui.Ctx, r ui.Rect) {
	if r.Y < p.listR.Y {
		p.offset -= p.listR.Y - r.Y
	} else if r.Bottom() > p.listR.Bottom() {
		p.offset += r.Bottom() - p.listR.Bottom()
	}
	p.offset = math.Max(0, math.Min(math.Max(0, p.total-p.listR.H), p.offset))
}
