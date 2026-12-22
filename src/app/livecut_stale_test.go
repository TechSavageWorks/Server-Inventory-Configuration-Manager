package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The mark of a last copy keeps every automatic copy away, for good and also
// after a restart: the new server may be live on that drive.
func TestNothingCopiesADriveByItselfAfterItsLastCopy(t *testing.T) {
	now := time.Now()
	for _, ago := range []time.Duration{0, time.Hour, 30 * 24 * time.Hour} {
		at := now.Add(-ago)
		for _, state := range []string{"done", "failed", "waiting", "running", ""} {
			for _, resume := range []bool{false, true} {
				plan := &vsPlan{Source: "OLDSRV", Agent: "a1", Job: "j1", Every: 15, Watch: true, Pairs: []vsPair{{
					Letter: "D", Dest: `X:\`, FileSystem: "NTFS", State: state, Resume: resume, FinalOK: true, LastFinal: true, FinalAt: at, LastPass: at, LastOK: at,
					SnapMissed: true, SnapMissDown: true, Failed: 3, Journal: vsCursor{ID: "1", Next: 5}}}}
				// As the plan is read again after a restart.
				data, _ := json.Marshal(plan)
				again := &vsPlan{}
				if err := json.Unmarshal(data, again); err != nil {
					t.Fatal(err)
				}
				vsNormalizeLoadedPlan(again)
				for _, pl := range []*vsPlan{plan, again} {
					p := pl.Pairs[0]
					catchUp, _ := vsCatchUpDue(pl, p, now)
					if vsDue(p, pl.Every, now) || vsFirstPassDue(pl, p, now) || catchUp || vsSnapRetryDue(p, true, now) || vsUpgradeLeftover(p, 1) {
						t.Errorf("a copy started by itself: %s, %s ago, resume %v", state, ago, resume)
					}
				}
			}
		}
	}
}

// Start drive copies is refused by any sign that this computer took over.
func TestStartDriveCopiesIsRefusedOnATargetThatTookOver(t *testing.T) {
	view := func(change func(*lcView)) *lcView {
		v := &lcView{Agent: "a1", Job: "j1"}
		change(v)
		return v
	}
	failed := view(func(v *lcView) { v.Error = "stopped" })
	rolled := view(func(v *lcView) { v.Done, v.RolledBack = true, time.Now() })
	for name, c := range map[string]struct {
		v               *lcView
		prepared, moved bool
		refused         bool
	}{
		"no cutover":             {nil, false, false, false},
		"another job's cutover":  {&lcView{Job: "j2", Done: true}, false, false, false},
		"stopped before the end": {failed, false, false, false},
		"rolled back":            {rolled, true, false, false},
		"running":                {view(func(v *lcView) { v.Running = true }), false, false, true},
		"waiting":                {view(func(v *lcView) { v.Paused = &cutPause{} }), false, false, true},
		"finished":               {view(func(v *lcView) { v.Done = true }), false, false, true},
		"prepared, no record":    {nil, true, false, true},
		"prepared, then failed":  {failed, true, false, true},
		"runs as the old server": {rolled, false, true, true},
	} {
		if why := lcCopiesWhyNot(c.v, "j1", c.prepared, c.moved); (why != "") != c.refused {
			t.Errorf("%s: %q", name, why)
		}
	}
}

func TestTheRowSaysThatDriveCopiesStopped(t *testing.T) {
	plan := &vsPlan{Agent: "a1", Job: "j1", Every: 15, Pairs: []vsPair{{Letter: "D", Dest: `X:\`, State: "done", FinalOK: true}}}
	rows := func(state string) []asRow { return []asRow{{Kind: asKindJob, Agent: "a1", Job: "j1", State: state}} }
	r := rows(asInSync)
	asNoteCopiesEnded(r, plan, nil)
	if !r[0].CopiesEnded || r[0].Reason == "" {
		t.Fatal("the row says nothing")
	}
	for name, quiet := range map[string]func() []asRow{
		"cut over": func() []asRow { r := rows(asCutOver); asNoteCopiesEnded(r, plan, nil); return r },
		"cutting": func() []asRow {
			r := rows(asInSync)
			asNoteCopiesEnded(r, plan, &lcView{Job: "j1", Running: true})
			return r
		},
		"copying": func() []asRow {
			r := rows(asInSync)
			asNoteCopiesEnded(r, &vsPlan{Agent: "a1", Job: "j1", Every: 15, Pairs: []vsPair{{Letter: "D", Dest: `X:\`, State: "done"}}}, nil)
			return r
		},
		"another job": func() []asRow { r := rows(asInSync); r[0].Job = "j2"; asNoteCopiesEnded(r, plan, nil); return r },
	} {
		if quiet()[0].CopiesEnded {
			t.Errorf("%s: marked", name)
		}
	}
}

// Carrying on a stopped cutover skips the last copy of the drives, so it is
// refused or started over once the old server ran again.
func TestAStoppedCutoverIsNotCarriedOnAfterTheOldServerRanAgain(t *testing.T) {
	view := func(shutdown string) *lcView {
		return &lcView{Agent: "a1", Job: "j1", Steps: []lcStep{{ID: "cutover", State: "done"}, {ID: "drives", State: "done"}, {ID: "shutdown", State: shutdown}, {ID: "prepare", State: "failed"}}}
	}
	for _, state := range []string{replStateIdle, replStateSyncing, replStatePaused, replStateError} {
		if again, why := lcCarriedState(view("done"), "a1", "j1", state, time.Time{}, false); !again || why != "" {
			t.Errorf("%s: %v %q", state, again, why)
		}
	}
	if again, why := lcCarriedState(view("done"), "a1", "j1", replStateCutDone, time.Time{}, false); again || !strings.Contains(why, "started again") {
		t.Errorf("on again after it was seen off: %v %q", again, why)
	}
	// It never went off: the same stop goes on.
	if again, why := lcCarriedState(view("failed"), "a1", "j1", replStateCutDone, time.Time{}, false); again || why != "" {
		t.Errorf("still on: %v %q", again, why)
	}
	// Off, so nobody can tell: a person says that it stayed off.
	if again, why := lcCarriedState(view("done"), "a1", "j1", "", time.Time{}, false); again || !strings.HasPrefix(why, lcOffUnsure) {
		t.Errorf("off: %v %q", again, why)
	}
	if again, why := lcCarriedState(view("done"), "a1", "j1", "", time.Time{}, true); again || why != "" {
		t.Errorf("stayed off: %v %q", again, why)
	}
	if again, why := lcCarriedState(view("pending"), "a1", "j1", replStateIdle, time.Time{}, false); again || why != "" {
		t.Errorf("stopped before the shutdown: %v %q", again, why)
	}
}

// Sync now asks the same question as every scheduled copy.
func TestAnOrdinaryCopyIsRefusedOnlyOnATargetThatMayHaveTakenOver(t *testing.T) {
	copied := []vsPair{{Letter: "D", Dest: `X:\`, State: "done", FinalOK: true, LastFinal: true}}
	regular := []vsPair{{Letter: "D", Dest: `X:\`, State: "done"}}
	done := &lcView{Job: "j1", Done: true}
	for name, c := range map[string]struct {
		pairs           []vsPair
		v               *lcView
		prepared, moved bool
		refused         bool
	}{
		"before any cutover":              {regular, nil, false, false, false},
		"a target that starts from a VHD": {regular, nil, false, true, false},
		"prepared ahead":                  {regular, nil, true, false, false},
		"the cutover's own copies":        {copied, &lcView{Job: "j1", Running: true}, true, false, false},
		"finished":                        {copied, done, false, false, true},
		"finished, marks lost":            {regular, done, false, false, true},
		"record lost, prepared":           {copied, nil, true, false, true},
		"record lost, moved server":       {copied, nil, false, true, true},
		"stopped before taking over":      {copied, &lcView{Job: "j1", Error: "x"}, false, false, false},
		"rolled back":                     {copied, &lcView{Job: "j1", Done: true, RolledBack: time.Now()}, false, false, false},
		"another job's cutover":           {regular, &lcView{Job: "j2", Done: true}, false, false, false},
	} {
		plan := &vsPlan{Job: "j1", Pairs: c.pairs}
		if why := lcPassWhyNot(plan, c.v, c.prepared, c.moved); (why != "") != c.refused {
			t.Errorf("%s: %q", name, why)
		}
	}
}
