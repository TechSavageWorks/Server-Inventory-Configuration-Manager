//go:build drivetoolkit

package main

// Drive Toolkit opens without administrator rights (rule 455). Space and
// Organize work that way; what changes drives, or reads them directly, offers
// Restart as administrator. A setting starts the app that way every time.

import (
	"strconv"

	ui "serverinventory/src/app/nativeui"
)

const (
	mvPrefAdmin = "alwaysAdministrator"
	// What the copy that opens as administrator goes on with.
	mvTabArg    = "--tab"
	mvUpdateArg = "--download-update"
)

func (p *mvPrefs) alwaysAdmin() bool {
	on := false
	return p.get(mvPrefAdmin, &on) && on
}

// mvTabFrom is the page the copy before this one showed, or -1.
func mvTabFrom(args []string) int {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == mvTabArg {
			if n, err := strconv.Atoi(args[i+1]); err == nil && n >= mvTabMove && n <= mvTabLive {
				return n
			}
		}
	}
	return -1
}

func mvNeedsAdmin(tab int) bool { return tab == mvTabMove || tab == mvTabParts || tab == mvTabHealth }

// elevate opens the app again as administrator, on the same page, and closes
// this copy. After No at Windows' question this one stays open.
func (s *mvScreen) elevate(args ...string) {
	h := s.shell
	if h.asked {
		return
	}
	if err := mvInstallBlock(s.eng, ""); err != nil {
		h.toast.Notice("Wait until the work that is running is finished, then restart as administrator.", true)
		return
	}
	h.asked = true
	args = append([]string{mvTabArg, strconv.Itoa(s.tab)}, args...)
	s.render()
	go func() {
		err := h.Elevate(args...)
		s.Post(func() {
			h.asked = false
			if err == nil {
				h.Quit()
				return
			}
			h.toast.Notice(err.Error(), true)
			s.render()
		})
	}()
}

func (s *mvScreen) adminButton(primary bool) *ui.Button {
	b := ui.SecondaryButton("Restart as administrator", "", func() { s.elevate() })
	if primary {
		b = ui.PrimaryButton("Restart as administrator", func() { s.elevate() })
	}
	if s.shell.asked {
		b.Disabled, b.Text = true, "Waiting for Windows…"
	}
	return b
}

// adminPage stands in for a page that needs administrator rights.
func (s *mvScreen) adminPage() []ui.Widget {
	title := map[int]string{
		mvTabMove:   "Moving Windows needs administrator rights",
		mvTabParts:  "Working with partitions needs administrator rights",
		mvTabHealth: "Reading the health of drives needs administrator rights",
		mvTabSpace:  "Cleaning up Windows needs administrator rights",
	}[s.tab]
	text := "Windows asks for your permission, and Drive Toolkit opens again on this page."
	if s.shell.Pending == s.tab+1 {
		text = "Something started here waits to be finished. " + text
	}
	always := ui.NewCheckbox("Always start as administrator", s.shell.Prefs.alwaysAdmin(), s.setAlwaysAdmin)
	return []ui.Widget{mvCard(
		mvText(title, 14, ui.WeightBold, ui.ToneText),
		mvText(text, 13, ui.WeightNormal, ui.ToneMuted),
		ui.HBox(16, s.adminButton(true), always, ui.Spacer()))}
}

// adminStrip tells what the Space and Organize pages miss.
func (s *mvScreen) adminStrip() ui.Widget {
	text := "Not running as administrator: scans take longer and leave out folders that are closed to you."
	if s.tab == mvTabFiles {
		text = "Not running as administrator: folders that are closed to you are left out."
	} else if s.tab == mvTabLive {
		text = "Not running as administrator: only the drives are shown, not the programs and files that use them."
	} else if h := &s.space; h.x != nil && h.x.unseen > 0 && !h.scan.Running {
		text = "Not running as administrator: " + spSize(h.x.unseen) + " on " + spPlace(h.letter) + " is in folders that are closed to you."
	}
	l := mvText(text, 12.5, ui.WeightNormal, ui.ToneMuted)
	l.Grow, l.Shrink = 1, true
	return ui.HBox(12, l, s.adminButton(false))
}

func (s *mvScreen) setAlwaysAdmin(on bool) {
	if err := s.shell.Prefs.set(mvPrefAdmin, on); err != nil {
		s.shell.toast.Notice("The setting could not be saved: "+err.Error(), true)
	}
}
