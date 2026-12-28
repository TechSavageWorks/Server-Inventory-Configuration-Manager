//go:build drivetoolkit

package main

// Every page stays open while work runs (rule 473). A strip under the pages'
// names shows work that belongs to another page, and leads there.

import (
	"fmt"
	"math"

	ui "serverinventory/src/app/nativeui"
)

// mvEnded is work that ended while another page was open.
type mvEnded struct {
	name, how string
	tab       int
	tone      ui.Tone
}

// mvWork is one piece of work as the strip shows it.
type mvWork struct {
	tab         int
	title, note string
	part        float64 // -1 when nobody can say
}

type mvStripe struct {
	note *ui.Label
	bar  *mvBar
}

func (s *mvScreen) partWork() bool { return s.shift.st.Running || s.part.st.Running }

// work lists what runs now. One change at a time can run.
func (s *mvScreen) work() []mvWork {
	var out []mvWork
	if st := s.st; st.Running {
		title, done, all := "Copying Windows to "+mvDriveName(s.plan.Target), st.Copied+st.Checked, 2*st.Total
		if st.Catching {
			title = "Catching up " + mvDriveName(s.target)
			if st.Step < mvCatchCopy {
				all = st.Total
			}
		}
		out = append(out, mvWorkOf(mvTabMove, title, st, done, all))
	}
	if st := s.shift.st; st.Running {
		done := st.Copied
		if st.Step == shStepRead {
			done = st.Checked
		}
		w := mvWorkOf(mvTabParts, "Moving a partition", mvStatus{Rate: st.Rate}, done, st.Total)
		out = append(out, w)
	}
	if st := s.part.st; st.Running {
		out = append(out, mvWork{mvTabParts, ptNames[st.Do], "", -1})
	}
	if s.space.clean.Cleaning {
		out = append(out, mvWork{mvTabSpace, "Cleaning up " + spPlace(s.space.letter), "", -1})
	}
	if st := s.files.st; st.changing() {
		w := mvWork{mvTabFiles, "Organizing files", fmt.Sprintf("%s of %s done", hpNumber(int64(st.Steps)), hpNumber(int64(st.Of))), -1}
		if st.OfBytes > 0 {
			w.part = float64(st.Bytes) / float64(st.OfBytes)
		} else if st.Of > 0 {
			w.part = float64(st.Steps) / float64(st.Of)
		}
		out = append(out, w)
	}
	return out
}

func mvWorkOf(tab int, title string, st mvStatus, done, all int64) mvWork {
	w := mvWork{tab: tab, title: title, part: -1}
	if st.Running && st.Step < len(st.steps()) {
		w.note = st.steps()[st.Step]
	}
	if all > 0 {
		w.part = math.Min(1, float64(done)/float64(all))
		w.note += mvIf(w.note != "", "  ·  ") + fmt.Sprintf("%d%%", int(w.part*100))
		if st.Rate > 0 && all > done {
			w.note += "  ·  about " + mvTimeLeft(float64(all-done)/st.Rate) + " left"
		}
	}
	return w
}

// showStrip builds the strip for the page that is open.
func (s *mvScreen) showStrip() {
	if s.ended.tab == s.tab {
		s.ended = mvEnded{}
	}
	s.strip.Children, s.stripes = nil, nil
	add := func(tab int, title, note string, tone ui.Tone, icon string) *ui.Label {
		n := mvText(note, 12.5, ui.WeightNormal, ui.ToneMuted)
		n.Grow, n.Shrink = 1, true
		s.strip.Children = append(s.strip.Children, ui.HBox(9, mvIcon(icon, tone), ui.Text(title, 13, ui.WeightSemibold, ui.ToneText), n,
			ui.SecondaryButton("Show", "", func() { s.showWork(tab) })))
		return n
	}
	for _, w := range s.work() {
		if w.tab == s.tab {
			continue
		}
		note := add(w.tab, w.title, w.note, ui.ToneAccent, "refresh")
		bar := &mvBar{Part: math.Max(0, w.part)}
		bar.Hidden = w.part < 0
		s.stripes = append(s.stripes, mvStripe{note, bar})
		s.strip.Children = append(s.strip.Children, bar)
	}
	if s.ended.name != "" {
		add(s.ended.tab, s.ended.name, s.ended.how, s.ended.tone, mvIf(s.ended.tone == ui.ToneGood, "check")+mvIf(s.ended.tone != ui.ToneGood, "safetyWarn"))
	}
	s.strip.Hidden = len(s.strip.Children) == 0
}

// stripNumbers shows how far the work is, without drawing the page again.
func (s *mvScreen) stripNumbers() {
	at := 0
	for _, w := range s.work() {
		if w.tab == s.tab {
			continue
		}
		if at < len(s.stripes) { // the button stays the same one while it is pressed
			s.stripes[at].note.Text, s.stripes[at].bar.Part = w.note, math.Max(0, w.part)
			s.stripes[at].bar.Hidden = w.part < 0
		}
		at++
	}
	if at != len(s.stripes) {
		s.render()
		return
	}
	s.Relay()
}

// showWork opens the page that work belongs to.
func (s *mvScreen) showWork(tab int) {
	if tab == mvTabSpace {
		s.space.view = spViewClean
	}
	s.ended = mvEnded{}
	s.tabs.Pick(tab)
}

// ends keeps how work ended for the strip, unless its own page shows it.
func (s *mvScreen) ends(tab int, name, err string, canceled bool) {
	if s.tab == tab {
		return
	}
	s.ended = mvEnded{name, "Finished.", tab, ui.ToneGood}
	if canceled {
		s.ended.how, s.ended.tone = "You stopped it.", ui.ToneMuted
	} else if err != "" {
		s.ended.how, s.ended.tone = "It did not finish. "+err, ui.ToneBad
	}
}

// hold turns off a button that would change a drive while work runs, and says
// why.
func (s *mvScreen) hold(b *ui.Button) {
	if !s.busy() {
		return
	}
	what := "the work on the drives"
	if w := s.work(); len(w) > 0 {
		what = map[int]string{mvTabMove: "the copy of Windows", mvTabParts: "the change to a partition", mvTabSpace: "the clean-up", mvTabFiles: "the work on your files"}[w[0].tab]
	}
	b.Disabled, b.Tooltip = true, "Wait until "+what+" is finished"
}
