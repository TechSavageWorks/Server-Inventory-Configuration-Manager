package screens

import (
	"math"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The State column has room for its chip, the missed time and Cut over now…
// (lab, 1920x1080: the button covered the chip and the time was gone).
func TestMissedSqlCutoverFitsItsColumn(t *testing.T) {
	was := ui.Motion.Setting
	defer func() { ui.Motion.Setting = was }()
	s, _, u, _ := newSqTest(t, `"plans":[{"id":"q1","name":"Finance","databases":[
	 {"name":"Done","method":"logship","state":"ready"},
	 {"name":"Late","method":"logship","state":"ready","cutoverMissed":"2026-12-22T05:17:00Z","seeded":"2026-12-21T05:17:00Z"}]}]`)
	var state *ui.ListColumn
	for _, c := range s.columns("q1") {
		if c.Key == "state" {
			state = c
		}
	}
	plain, late := state.FitW(&u.Ctx, "Done"), state.FitW(&u.Ctx, "Late")
	_, d, ok := s.db("q1", "Late")
	if !ok {
		t.Fatal("no database")
	}
	if h := s.stateHint(d); !strings.HasPrefix(h, "Cutover missed ") {
		t.Fatalf("hint %q of %+v", h, d)
	}
	if need := plain + fixW(&u.Ctx, sqMissedFix) + 100; late < need {
		t.Fatalf("the State column asks for %v, needs %v", late, need)
	}
}

// A job opened from the search stands in the middle of the list, so the
// heading of its plan shows too.
func TestJobOpenedFromTheSearchStandsInTheMiddle(t *testing.T) {
	keys := make([]string, 60)
	for i := range keys {
		keys[i] = "r" + string(rune('a'+i/26)) + string(rune('a'+i%26))
	}
	l := ui.NewList([]*ui.ListColumn{{Key: "a", Title: "Server", Text: func(k string) string { return k }}}, nil)
	l.Rows = func() []string { return keys }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), l)
	u.Resize(ui.Size{W: 800, H: 400})
	u.Layout()
	l.SelectMiddle(keys[30])
	u.Layout()
	// The rows are 30 of 60: the list scrolled to its middle, not to the row.
	middle := l.ScrollTop()
	l.SetScrollTop(0)
	l.Select(keys[59])
	if end := l.ScrollTop(); l.Selected != keys[59] || middle < 0.4*end || middle > 0.65*end {
		t.Fatalf("scrolled to %v of %v", middle, end)
	}
}

// The two boxes of an account share the row, as in the page: a long name
// was cut off in a narrow box beside a wide password.
func TestAddAServerHasEqualAccountBoxes(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	a := r.openAdd("source", "")
	a.userF.Base().Hidden, a.sign.passF.Base().Hidden = false, false
	u.Layout()
	if n, p := a.user.Bounds, a.pass.Bounds; math.Abs(n.W-p.W) > 0.5 || n.W < 200 || n.Y != p.Y {
		t.Fatal(n, p)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "addserver")
	if a.port.Bounds.W != a.user.Bounds.W {
		t.Fatal(a.port.Bounds, a.user.Bounds)
	}
}

// A job that is cut over: its way back leads the right-click menu, and
// Finish the cutover stands in bold before Delete job.
func TestMenuOfACutOverJob(t *testing.T) {
	var in []rowAct
	for _, l := range []string{"History…", "Verification…", "Recovery trends…", "Finish the cutover…", "Finish the move…", "Job details", "Open in Jobs", "Show log", "Roll back the move…", "Delete job"} {
		in = append(in, rowAct{label: l})
	}
	got := ""
	for _, a := range (&Replicate{}).menuOrder("", in) {
		got += a.label
		if a.first {
			got += "*"
		}
		got += "|"
	}
	if got != "Roll back the move…|Finish the move…|History…|Verification…|Recovery trends…|Job details|Open in Jobs|Show log|Finish the cutover…*|Delete job|" {
		t.Fatal(got)
	}
}

// Open on an agent's row in Jobs, pressed before Replicate servers has its
// first answer, opens the job window once the agents are known, never Add a
// server (T62).
func TestOpenOnAnAgentWaitsForTheFirstAnswer(t *testing.T) {
	r, _, _, q := newRpTest(t)
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	r.state = nil
	r.NewJobOn("a4")
	if r.add != nil || r.editor != nil {
		t.Fatal("a window opened before the agents were known")
	}
	go r.load()
	q.drain(func() bool { return r.editor != nil })
	if r.add != nil || r.editor == nil || r.editor.agent != "a4" {
		t.Fatal("the job window did not open for the agent")
	}
}

// Add a server keeps the page's spacing, and a target's two ways stand
// beside each other.
func TestAddAServerSpacing(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	a := r.openAdd("source", "")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "addserver-source")
	// 47 px from box to box over a line, a help text and a button (page: 66, 131).
	if d := a.platform.Bounds.Y - a.findHost.Bounds.Y; d < 60 || d > 70 {
		t.Fatal("find to platform", d)
	}
	a.setRole("target")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "addserver-target")
	if h, p := a.tHost.Bounds, a.tFields.Address.Bounds; p.X < h.Right() || math.Abs(p.Y-h.Y) > 60 {
		t.Fatal("cards not beside each other", h, p)
	}
}

// History's tools stay on one line at 1024 wide, its search giving way, and
// Close has the focus as in the page.
func TestHistoryToolbarAt1024(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	j := NewJobs(&historyAPI{fakeAPI: fakeAPI{rows: sampleRows()}})
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1024, H: 768})
	h := j.openHistory()
	q.drain(func() bool { return h.loaded })
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 768}, "history-1024")
	if s, f := h.search.Bounds, h.refresh.Bounds; math.Abs(s.Y-f.Y) > 2 || s.W < 220 || s.W > 420 {
		t.Fatal(s, f)
	}
	b, ok := u.Focus().(*ui.Button)
	if !ok || b.Text != "Close" {
		t.Fatalf("focus on %T", u.Focus())
	}
}

// Lines in the page's var(--muted) are darker in the dark look than text
// that names the same color itself, and a warning keeps its own color.
func TestMutedVarInDark(t *testing.T) {
	x := &ui.Ctx{Theme: ui.Dark.Classic()}
	l := mutedVar(formHelp("Look at the old server first"))
	if got := l.ColorFn(x); got != ui.Hex("#8092a7") {
		t.Fatalf("dark: %v", got)
	}
	l.Tone = ui.ToneWarn
	if got := l.ColorFn(x); got != ui.ToneWarn.Color(x.Theme) {
		t.Fatalf("a warning is %v", got)
	}
	x.Theme, l.Tone = ui.Light, ui.ToneMuted
	if got := l.ColorFn(x); got != ui.Hex("#596b80") {
		t.Fatalf("light: %v", got)
	}
}
