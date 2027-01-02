package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A copy that began and is not finished names the files it may have left half
// written, wherever the job or the drive shows (live 3.6.167).
func TestUnfinishedCopyNamesTheHalfWrittenFiles(t *testing.T) {
	now := time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC)
	ok := now.Add(-5 * time.Minute).Format(time.RFC3339)
	p := VSPair{Letter: "d", Dest: `D:\`, FileSystem: "NTFS", State: "waiting", UsedBytes: 100 * drGB, SourceBytes: 100 * drGB, SyncedBytes: 100 * drGB, LastOK: ok, LastPass: ok}
	p.Half = &VSHalf{Own: []string{`db\a.mdf`}, Files: []string{`db\a.mdf`, "b", "c", "d", "e", "f"}, More: 3}
	const text = `The copy of D: is not finished, so 9 files on the new server may be half written: db\a.mdf, b, c, d, e and 4 more. A finished copy puts that right.`
	if got := halfText(p, now); got != text {
		t.Errorf("text %q", got)
	}
	for want, h := range map[string]VSHalf{
		"1 file on the new server may be half written: x. The application is looking for more.":                        {Files: []string{"x"}, Checking: true},
		"1 file on the new server may be half written: x. Some folders could not be read, so there may be more.":       {Files: []string{"x"}, Unsure: true},
		"so files on the new server may be half written. The application is looking for them.":                         {Checking: true},
		"so files on the new server may be half written. Some folders could not be read to find them. A finished copy": {Unsure: true},
		"The copy of D: that began ": {At: ok, More: 1},
	} {
		q := p
		q.Half = &h
		if got := halfText(q, now); !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	run := p
	run.State = "running"
	if halfText(run, now) != "" {
		t.Error("said while a copy runs")
	}

	// What the application sends for an unfinished copy.
	var sent JobRow
	if err := json.Unmarshal([]byte(`{"kind":"job","recovery":{"ageSeconds":60,"half":"The copy of D: is not finished."}}`), &sent); err != nil || lastHalf(sent) != "Partly overwritten" {
		t.Errorf("a row with an unfinished copy: %v %q", err, lastHalf(sent))
	}

	job := func(state string, pl *VSPlan) RpJob {
		j := RpJob{Spec: RpSpec{ID: "j1", FilesOnly: true, RPOMinutes: 15}}
		j.Status.State = state
		j.files = rpPlanDrives(pl, state, now)
		return j
	}
	done := p
	done.State = "done"
	pl := &VSPlan{Agent: "a1", Job: "j1", Watch: true, Pairs: []VSPair{done}}
	j := job("idle", pl)
	if s := filesStateText(j); s != "Copy not finished" {
		t.Errorf("state %q", s)
	}
	if g, _ := filesProgress(j); g.Word != "Copy not finished" || g.Line != text || g.Tone != "warning" {
		t.Errorf("progress %+v", g)
	}
	if s, next := rpJobTrack(j, false); s[1] != trkWarn || next != "Finish the copy" {
		t.Errorf("steps %v %q", s, next)
	}
	j.Recovery = &RpRecovery{AgeSeconds: 300, CopyAt: ok, Half: text}
	tr := rpTransferSnapshot(j, pl, false, now)
	last := ""
	for _, row := range tr.Rows {
		if row[0] == "Last complete copy" {
			last = row[1]
		}
	}
	if tr.Half != text || !strings.HasSuffix(last, " · partly overwritten since") || tr.Live != "" {
		t.Errorf("transfers %+v", tr)
	}
	mixed := job("idle", pl)
	mixed.files, mixed.mixed = nil, mixed.files
	mixed.Status.Rounds = 2
	if g := rpProgressOf(mixed, nil, now); g.Word != "Copy not finished" {
		t.Errorf("a job with disks: %q", g.Word)
	}
	if d, _ := rpTargetDriveOf(pl, p); d.Tone != "bad" || d.State != "Not finished" {
		t.Errorf("target's drive %+v", d)
	}

	held := &VSPlan{Paused: true, Pairs: []VSPair{p}}
	if w, m := rpFileHold(job("paused", held)); w != "Paused" || m != "File copies are paused. Choose Resume to continue. "+text {
		t.Errorf("paused %q %q", w, m)
	}
	it := PairItem(p, "", held, "BIRCH", now)
	if it.Badge != "Paused · not finished" || it.Tone != "warning" || it.Amount != "9 files may be half written" || it.Eta != "" {
		t.Errorf("card %q %q %q %q", it.Badge, it.Tone, it.Amount, it.Eta)
	}
	if tone, title, x := PairDiag(it, "OAK"); tone != "warning" || title != "The last copy of d: is not finished" || x != text+" Choose Resume on the job to finish it." {
		t.Errorf("drawer %q %q %q", tone, title, x)
	}
	if s := stateText(p, held, "BIRCH", now); s.text != "Paused, not finished" || s.cls != "warn" || s.title != text {
		t.Errorf("table %+v", s)
	}
	if it := PairItem(done, "", pl, "BIRCH", now); it.Badge != "Copy not finished" {
		t.Errorf("card %q", it.Badge)
	}
	bad := p
	bad.State, bad.Error = "failed", "The network path was not found"
	gone := bad
	gone.Half = &VSHalf{Gone: []string{"a", "b"}}
	if it := PairItem(gone, "", pl, "BIRCH", now); it.Badge != "Failed" || it.Amount != "2 files missing" {
		t.Errorf("a failed drive's missing files: %q %q", it.Badge, it.Amount)
	}
	gone.Half = &VSHalf{Unsure: true}
	if it := PairItem(gone, "", pl, "BIRCH", now); it.Half != "" {
		t.Errorf("nothing is named: %q", it.Half)
	}
	if it := PairItem(bad, "", pl, "BIRCH", now); it.Badge != "Failed" || it.Half != text || it.Amount != "9 files may be half written" {
		t.Errorf("a failed drive keeps its reason: %q", it.Badge)
	}
}

// The age says "Partly overwritten" under it in both lists, and the line with
// the verified age keeps its room below.
func TestAgeSaysPartlyOverwritten(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	u.Layout()
	jb := &r.state.Agents[0].Live.Jobs[0]
	k := "j|" + r.state.Agents[0].ID + "|" + jb.Spec.ID
	jb.Recovery = &RpRecovery{AgeSeconds: 60, VerifiedAgeSeconds: 120}
	plain := r.list.More(k)
	jb.Recovery.Half = "x"
	if got := r.list.More(k); got <= plain {
		t.Errorf("row %v, before %v", got, plain)
	}
	draw := func(paint func(c ui.Canvas)) string {
		c := &nativeuitest.SVGCanvas{}
		paint(c)
		return c.String()
	}
	for _, col := range r.list.Columns {
		if col.Key == "recovery" {
			if s := draw(func(c ui.Canvas) { col.Paint(&u.Ctx, c, k, ui.Rect{W: 140, H: 60}) }); !strings.Contains(s, "Partly overwritten") || !strings.Contains(s, "Last verified") {
				t.Errorf("Replicate servers: %s", s)
			}
		}
	}
	row := JobRow{Kind: "job", Recovery: jb.Recovery}
	if s := draw(func(c ui.Canvas) { paintLast(&u.Ctx, c, row, "x", ui.Rect{W: 140, H: 60}) }); !strings.Contains(s, "Partly overwritten") {
		t.Errorf("Jobs: %s", s)
	}
	row.State = "cutover"
	if lastHalf(row) != "" {
		t.Error("said after the cutover")
	}
}
