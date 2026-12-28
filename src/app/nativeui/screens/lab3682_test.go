package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A database whose name is taken on the new server can move once the name
// typed is free there (rule 515).
func TestSQLANameThatIsTakenNeedsAnother(t *testing.T) {
	s, _, u, _ := newSqTest(t, `"plans":[],"read":`+sqReadJSON)
	s.step = 1
	s.syncStepper()
	v := s.view()
	name := ""
	for _, d := range v.Source.Databases {
		if s.canPick(d.Name) {
			name = d.Name
			break
		}
	}
	if name == "" {
		t.Fatal("nothing can move")
	}
	all := len(s.picked())
	if all == 0 {
		s.pickAll.OnChange(true)
		all = len(s.picked())
	}
	if v.Reasons == nil {
		v.Reasons = map[string]SqDbReason{}
	}
	v.Reasons[name] = SqDbReason{Off: "The new server already has a database with this name."}
	v.Target.Databases = []SqDbFacts{{Name: strings.ToUpper(name)}, {Name: "Other"}}
	s.dbSig = ""
	s.renderDbs()
	u.Layout()
	row := func() (*ui.Checkbox, *ui.TextField, *ui.Label) {
		for _, r := range s.dbBox.Children[0].(*vmTableW).cells {
			if cb, ok := r[0].(*ui.Checkbox); ok && cb.Label == "Move "+name {
				col := r[6].(*ui.Box)
				return cb, col.Children[0].(*ui.TextField), col.Children[1].(*ui.Label)
			}
		}
		t.Fatal("no row")
		return nil, nil, nil
	}
	cb, nm, why := row()
	s.pickAll.OnChange(true)
	cb, nm, why = row()
	if !cb.Disabled || cb.Checked || why.Hidden || len(s.picked()) != all-1 || !s.pickAll.Checked {
		t.Fatalf("taken: %v %v %v, %d picked, all %v", cb.Disabled, cb.Checked, why.Hidden, len(s.picked()), s.pickAll.Checked)
	}
	nm.OnChange("other")
	if !cb.Disabled {
		t.Fatal("the other name is taken, too")
	}
	nm.OnChange("Sample2")
	if cb.Disabled || !why.Hidden {
		t.Fatal("a free name lets it move")
	}
	cb.OnChange(true)
	if len(s.picked()) != all {
		t.Fatalf("%d picked, want %d", len(s.picked()), all)
	}
}

func TestSQLTheTickSaysWhatTheActionDoes(t *testing.T) {
	p := &SqPlan{Databases: []SqDB{{Name: "A", State: "done"}, {Name: "B", State: "failed", SourceHeld: "restoring"}}}
	for _, c := range []struct {
		act   string
		names []string
		want  string
	}{
		{"cutover", []string{"A"}, "I understand the ticked database stops on the old server and then runs on the new one"},
		{"schedule", []string{"A", "B"}, "I understand the 2 ticked databases stop on the old server and then run on the new one"},
		{"rollback", []string{"B"}, "I understand the ticked database runs on the old server again"},
		{"rollback", []string{"A", "B"}, "I understand the 2 ticked databases run on the old server again, without the changes made on the new one"},
	} {
		if got := sqUnderstand(c.act, p, c.names); got != c.want {
			t.Errorf("%s: %q", c.act, got)
		}
	}
}

// "Roll back started." must not stand beside its failure (rule 516).
func TestSQLAnAnswerGoesWhenItsStepHasEnded(t *testing.T) {
	s, _, _, _ := newSqTest(t, `"plans":[],"read":`+sqReadJSON)
	s.setPlanStatus("p1")("Roll back started.", false)
	s.planSaid["p1"] = time.Now().Add(-2 * time.Minute)
	s.state.Running = map[string]string{"p1|app": "rollback"}
	s.renderPlans()
	if s.planStatus["p1"] == "" {
		t.Fatal("it stays while the step runs")
	}
	s.planSaid["p1"] = time.Now()
	s.state.Running = nil
	s.renderPlans()
	if s.planStatus["p1"] != "" {
		t.Fatal("it goes with the step")
	}
	s.setPlanStatus("p1")("Cutover set.", false)
	s.renderPlans()
	if s.planStatus["p1"] == "" {
		t.Fatal("a new answer stays")
	}
}
