package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A drive set to "Not copied" is named, and a job whose drives must be
// compared first doesn't say it is ready (rule 741).
func TestALeftOutDriveIsNamed(t *testing.T) {
	pl := &VSPlan{Source: "SQL01", Pairs: []VSPair{{Letter: "C", System: true, Dest: `C:\`}, {Letter: "D"}}}
	d := &rpDrives{plan: pl, pairs: pl.Pairs[:1], seeded: true, dest: "TGT01", at: time.Now()}
	if s := d.leftOut(); s != " D: is set to Not copied." {
		t.Errorf("%q", s)
	}
	pl.Pairs = append(pl.Pairs, VSPair{Letter: "E:"})
	if s := d.leftOut(); s != " D:, E: are set to Not copied." {
		t.Errorf("%q", s)
	}
	pl.Pairs = []VSPair{{Letter: "C", System: true}}
	pl.SystemMethod = "vhdx"
	if s := d.leftOut(); s != "" {
		t.Errorf("Windows as a virtual disk: %q", s)
	}
	pl.Pairs, pl.SystemMethod = []VSPair{{Letter: "C", System: true, Dest: `C:\`}, {Letter: "D"}}, "files"
	j := RpJob{files: d}
	j.Spec.FilesOnly, j.Status.State = true, "idle"
	if s := filesMessage(j); s != "Every drive with a destination finished its first copy on TGT01. D: is set to Not copied." {
		t.Error(s)
	}
	if p, ok := filesProgress(j); !ok || p.Word != "Ready to cut over" || !strings.HasSuffix(p.Line, "Ready to cut over. D: is set to Not copied.") {
		t.Errorf("%+v", p)
	}
	j.Recovery = &RpRecovery{AgeSeconds: -1, Hold: "Run a full comparison."}
	if p, _ := filesProgress(j); p.Word != "Needs a comparison" || p.Line != j.Recovery.Hold || filesMessage(j) != j.Recovery.Hold || filesAdvice(j, "behind", "", false) != j.Recovery.Hold {
		t.Errorf("unproven: %+v", p)
	}
	j.cutRuns = true
	if j.unproven() {
		t.Error("while the cutover runs")
	}
}

func TestWebServersInTheServicePicker(t *testing.T) {
	for n, want := range map[string]string{"W3SVC": "Stops by itself", "SMTPSVC": "Stops by itself", "WAS": "Check whether hosted"} {
		if _, tag, why := SvcAdvice(SvcRow{Name: n, State: "Running"}); tag != "Review" || !strings.HasPrefix(why, want) {
			t.Errorf("%s: %q", n, why)
		}
	}
}

// The check after a cutover has every late file under Details (rule 740).
func TestAllLateFilesUnderDetails(t *testing.T) {
	rpMotionOff(t)
	r, _, u, _, _ := newCpTest(t, true)
	r.ctx = &u.Ctx
	c := &rpcoCtx{r: r, post: &rpcoPost{auto: ui.VBox(0), manual: ui.VBox(0)}}
	c.acDraw(&acAnswer{At: r.Now(), Checks: []acCheck{{ID: "left-behind", Name: "Changed on the old server after its last copy", Result: "warn", Evidence: "6 files.", List: []string{`D:\a.txt`, `D:\f.txt`}}}})
	ui.Walk(c.post.auto, func(w ui.Widget) bool {
		if l, ok := w.(*ui.LinkButton); ok && l.Text == "Details" {
			l.OnClick()
		}
		return true
	})
	s := ""
	for _, o := range u.Overlays() {
		s += hbTexts(o.Widget)
	}
	if !strings.Contains(s, "D:\\a.txt\nD:\\f.txt") {
		t.Errorf("%q", s)
	}
}
