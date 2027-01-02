package screens

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Rule 562: a failed log copy that is tried again says so, and a copy after a
// roll back that moved nothing is given up only after a question.
func TestSqlFailedCopySaysWhenItTriesAgain(t *testing.T) {
	soon := time.Now().Add(5 * time.Minute).UTC().Format(time.RFC3339)
	d := SqDB{Name: "Finance", Method: "logship", State: "failed", Seeded: "2026-12-27T10:00:00Z", Error: "The new server did not answer.", NextTry: soon}
	_, next := sqTrack(d)
	if hint := sqRowHint(d); !strings.HasPrefix(hint, "Tries again ") || !strings.HasPrefix(next, "The log copy is tried again by itself ") {
		t.Fatalf("%q %q", hint, next)
	}
	for name, change := range map[string]func(*SqDB){
		"gap": func(d *SqDB) { d.Gap = true }, "held": func(d *SqDB) { d.SourceHeld = "offline" }, "never copied": func(d *SqDB) { d.Seeded = "" }, "time gone": func(d *SqDB) { d.NextTry = "2026-01-01T00:00:00Z" },
	} {
		x := d
		change(&x)
		if hint := sqRowHint(x); hint != "Failed" {
			t.Errorf("%s: %q", name, hint)
		}
	}

	s, _, u, _ := newSqTest(t, `"plans":[{"id":"q1","name":"Move","source":{"server":"SQL01"},"target":{"server":"SQL02"},"databases":[{"name":"Finance","method":"logship","state":"failed","seeded":"2026-12-27T10:00:00Z","nextTry":"`+soon+`"}]}]`)
	p, one, _ := s.db("q1", "Finance")
	windows := len(u.Overlays())
	for _, b := range s.dbActions(p, []SqDB{one}, false, false) {
		if b.Label == "Copy again" {
			b.OnClick()
		}
	}
	if len(u.Overlays()) != windows+1 {
		t.Fatal("Copy again did not ask")
	}
}

type startAPI struct {
	rpAPI
	err error
}

func (a *startAPI) Post(ctx context.Context, path string, in, out any) error {
	err := a.rpAPI.Post(ctx, path, in, out)
	if path == "/api/repl/push" && a.err != nil {
		return a.err
	}
	return err
}

// Rule 563: with a sufficient sign-in Start agent opens no form; only a
// failed start opens its small window, with why.
func TestStartAgentOpensNoForm(t *testing.T) {
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	defer func() { ui.Motion.Setting = was }()
	for _, fail := range []error{nil, errors.New("Access is denied on APP09.")} {
		r, _, u, q := newRpTest(t)
		r.ctx = &u.Ctx
		api := &startAPI{err: fail}
		r.api = api
		r.repair(RpAgentRow{ID: "a9", Address: "APP09:44390", OS: "Windows"}, "start")
		if len(u.Overlays()) != 0 || r.note != "Starting the agent on APP09…" {
			t.Fatalf("%d windows, %q", len(u.Overlays()), r.note)
		}
		if fail == nil {
			q.drain(func() bool { return len(api.posted()) > 0 && r.note != "Starting the agent on APP09…" })
			if b := api.posted()[0]; b["start"] != true || b["hosts"] != "APP09" || b["user"] != "" || len(u.Overlays()) != 0 {
				t.Fatalf("sent %v, %d windows", b, len(u.Overlays()))
			}
			continue
		}
		q.drain(func() bool { return len(u.Overlays()) == 1 })
		if got := hbTexts(u.Overlays()[0].Widget); !strings.Contains(got, "Start the agent on APP09") || !strings.Contains(got, "Access is denied on APP09.") {
			t.Fatalf("%q", got)
		}
	}
}

// Rule 564: the plan's count tiles stay equally wide at 1024x768, and a long
// label takes two lines.
func TestPlanTilesWrapTheirLabel(t *testing.T) {
	s := &StatTiles{Dock: true, Wrap: true, Tiles: planTilesFor(PlanSummary{}), Counts: map[string]int{"total": 3}, hover: -1}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 737, H: 900})
	u.Layout()
	two := false
	for i, r := range s.rects() {
		if math.Abs(r.W-s.rects()[0].W) > 0.5 || r.Y != 0 || r.H < 60 {
			t.Fatal(planTilesFor(PlanSummary{})[i], r)
		}
		two = two || len(s.label(&u.Ctx, i, r.W)) == 2
	}
	if !two {
		t.Fatal("no label takes two lines")
	}
}
