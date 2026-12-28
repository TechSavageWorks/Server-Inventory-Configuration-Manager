package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

func TestJobsRowShowsItsFailoverWatch(t *testing.T) {
	ch := failoverChip(JobRow{Name: "FS01", Failover: "Network check", FailoverWhy: "The new server did not answer."})
	if ch == nil || ch.Text != "Network check" || ch.Tooltip != "The new server did not answer." {
		t.Fatalf("chip %+v", ch)
	}
	if failoverChip(JobRow{Name: "FS01"}) != nil {
		t.Error("a job without failover watch has a badge")
	}
}

func TestReplicateRowsSayMoreUnderThePointer(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	tip := map[string]string{}
	for _, c := range r.jobColumns() {
		if c.Tip != nil {
			tip[c.Key] = c.Tip("j|a3|j3", ui.Point{}, ui.Rect{W: 200})
		}
	}
	a, j, _ := r.job("a3", "j3")
	if !strings.HasPrefix(tip["server"], a.Address) {
		t.Errorf("server says %q", tip["server"])
	}
	if want := rpJobAdvice(a, j, "", false, r.Now()); tip["state"] != want || want == "" {
		t.Errorf("state says %q, not %q", tip["state"], want)
	}
	if want := rpProgressOf(j, nil, r.Now()).Line; tip["progress"] != want || want == "" {
		t.Errorf("progress says %q, not %q", tip["progress"], want)
	}
}

// Each arrow step and each row button says what the page's title says.
func TestStepsAndRowButtonsHaveTheirOwnTips(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	r.tips.add("state:j|a3|j3", ui.Rect{X: 10, Y: 0, W: 40, H: 18}, "Copy: "+trackWord[trkDone])
	for _, c := range r.jobColumns() {
		if c.Key == "state" {
			if got := c.Tip("j|a3|j3", ui.Point{X: 20, Y: 9}, ui.Rect{}); got != "Copy: done" {
				t.Errorf("the step says %q", got)
			}
		}
	}
	for _, a := range r.state.Agents {
		text, _ := r.agentFix(a)
		if tip := r.agentFixTip(a, text); (text == "Update agent" || text == "Start agent") != (tip != "") {
			t.Errorf("%q says %q", text, tip)
		}
	}
}
