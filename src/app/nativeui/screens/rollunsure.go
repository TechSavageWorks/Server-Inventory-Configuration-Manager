package screens

import (
	"context"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A roll back that could not read the new VM: the old one was not started,
// so the server may be down (rule 648; rbUnsure in rollback_unsure.go).

func rbUnsure(r *RBRecord) bool {
	return r != nil && r.State == "failed" && (strings.Contains(r.Message, "It isn't known whether the new VM is off") ||
		strings.HasPrefix(r.Message, "The application closed while this roll back ran"))
}

// rbLabel is the one name of a record's Roll back button, wherever it stands.
func rbLabel(r *RBRecord) string {
	if rbUnsure(r) || r != nil && r.State == "partial" {
		return againText
	}
	return "Roll back…"
}

// waitButton shows b as reading until the answer comes.
func waitButton(b *ui.Button, text, tip string) {
	b.Disabled, b.Text, b.Tooltip = true, text, tip
}

// rbCheckButton is Check now of such a roll back.
func rbCheckButton(reading bool, check func()) *ui.Button {
	c := ui.SecondaryButton("Check now", "", check)
	c.Tooltip = "Reads the VMs on their hosts again; nothing is changed"
	if reading {
		waitButton(c, "Checking the VMs…", "Reading the VMs on their hosts. A host that does not answer can take a minute.")
	}
	return c
}

// rbUnsureBox is rbUnsureBox. again opens Roll back and check reads the new
// VM on its host again.
func rbUnsureBox(r RBRecord, reading bool, again, check func()) ui.Widget {
	title := rbTitle("This server may be down: the roll back did not finish")
	title.ColorFn = mvColor("#9b2c22")
	text := ui.Text(flat(r.Message), 12.5, ui.WeightNormal, ui.ToneText)
	text.FzMin, text.Wrap = 10.5, true
	kids := []ui.Widget{title, text}
	for _, s := range r.Steps {
		if s.State == "failed" && s.Message != "" {
			kids = append(kids, inkErrLine(s.Message, mpErrInk))
			break
		}
	}
	a := ui.PrimaryButton(againText, again)
	a.Tooltip = "Start the original " + r.Source.Name + " again once the new VM is off"
	c := rbCheckButton(reading, check)
	return rbPart("#fff4f3", "#f1b3ad", append(kids, stateRow(a, c))...)
}

// rbCheckNew posts Check now of that box.
func rbCheckNew(api API, id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	return api.Post(ctx, "/api/rollback/check", map[string]any{"id": id}, nil)
}

// unsureBox is the box for a cut-over VM in Jobs and in New migration's
// Status, or nil.
func (j *Jobs) unsureBox(name string) ui.Widget {
	r := j.after.rbFor(name)
	if !rbUnsure(r) {
		return nil
	}
	id := r.ID
	return rbUnsureBox(*r, j.rbReads[id], func() { j.openRollback(id) }, func() {
		if j.rbReads[id] {
			return
		}
		if j.rbReads == nil {
			j.rbReads = map[string]bool{}
		}
		j.rbReads[id] = true
		j.refresh()
		go func() {
			err := rbCheckNew(j.api, id)
			j.onUI(func() {
				delete(j.rbReads, id)
				if err != nil {
					j.answer(err.Error(), true)
				}
				j.refresh()
			})
			j.load()
		}()
	})
}
