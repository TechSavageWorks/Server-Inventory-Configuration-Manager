//go:build drivetoolkit

package main

// Links and shortcuts on the Organize page, under Move to another place
// (rule 460): move a folder and leave a link, make a link, look after the
// links in a folder.

import (
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// What the page under Move to another place shows.
const (
	flwMove = iota
	flwMake
	flwLinks
)

var flWays = []string{"Move a folder", "Create a link", "Links in a folder"}

// What is done with the links of a folder.
const (
	flvLook = iota
	flvDrop
	flvAim
)

type flLinks struct {
	way  int
	stay int      // 0 as it fits, 1 leave nothing, 2 leave a link
	back *flFound // the link whose folder goes back to its place
	left bool     // the plan leaves a link

	to, in, name string // a link that is to be made
	kind         int    // 0 the one that fits
	spot         flSpot
	spotFor      string // the two places it is about, "" while they are looked at
	asking       string

	found    []flFound
	show, do int
	old, now string
	picked   string // the selected one
	open     *ui.Button
	home     *ui.Button
}

var flShows = []struct {
	Name string
	Fits func(flFound) bool
}{
	{"All", func(flFound) bool { return true }},
	{"Not working", func(f flFound) bool { return f.State == flsBroken || f.State == flsAway }},
	{"Links", func(f flFound) bool { return f.Link.Kind != flkShortcut }},
	{"Shortcuts", func(f flFound) bool { return f.Link.Kind == flkShortcut }},
}

func (h *flScreen) at(way int) bool { return h.do == flMove && h.links.way == way }

func (h *flScreen) shownLinks() (out []flFound) {
	for _, f := range h.links.found {
		if flShows[h.links.show].Fits(f) {
			out = append(out, f)
		}
	}
	return out
}

// planMove plans the move of a folder, with a link in its place where the
// person wants one or where programs need it.
func (s *mvScreen) planMove(g flGuard) (plan flPlan, err error) {
	h := &s.files
	k := &h.links
	k.left = false
	if b := k.back; b != nil {
		h.there = s.eng.FilesThere(h.root, flParent(b.At))
		return flPlanTrip(*h.look, g, b.At, h.there, &b.Link)
	}
	if h.dest == "" {
		return plan, nil
	}
	h.there = s.eng.FilesThere(h.root, h.dest)
	trip := func() (flPlan, error) {
		return flPlanTrip(*h.look, g, flJoin(h.dest, flBase(h.root)), h.there, nil)
	}
	now := time.Now()
	switch {
	case h.some:
		return flPlanMove(*h.look, g, h.dest, h.there, &h.filter, now)
	case k.stay == 2 || h.there.Link != nil:
		k.left = true
		return trip()
	}
	plan, err = flPlanMove(*h.look, g, h.dest, h.there, nil, now)
	if err != nil && k.stay == 0 {
		if with, bad := trip(); bad == nil {
			k.left = true
			return with, nil
		} else if g.closed(h.root) != "" {
			k.left = true
			return with, bad // it says more about folders of programs
		}
	}
	return plan, err
}

// moveBack opens the move of a folder back to where the link to it is.
func (s *mvScreen) moveBack(f flFound) {
	h := &s.files
	if s.busy() {
		return
	}
	h.do, h.links.way, h.links.back, h.some = flMove, flwMove, &f, false
	h.root, h.st = flResolve(f.At, f.Link.To), flStatus{}
	s.lookFiles()
}

// linkTo opens the page that makes a link, from another page.
func (s *mvScreen) linkTo(to string) {
	s.tabs.Pick(mvTabFiles)
	if h := &s.files; !s.busy() {
		h.do, h.st, h.links.way, h.links.back = flMove, flStatus{}, flwMake, nil
		s.pointTo(to)
		s.render()
	}
}

func (s *mvScreen) pointTo(to string) {
	k := &s.files.links
	k.to, k.name, k.kind = to, "", 0
	if f := s.files.fields["link name"]; f != nil {
		f.SetValue("")
	}
	s.planFiles()
}

// linkName is the name the link gets when the person writes none.
func (k *flLinks) linkName() string {
	if n := strings.TrimSpace(k.name); n != "" {
		return n
	}
	if len(strings.TrimSuffix(k.to, `\`)) == 2 {
		return "Drive " + strings.ToUpper(k.to[:1])
	}
	return flBase(k.to)
}

func (s *mvScreen) planLink(g flGuard) (flPlan, error) {
	k := &s.files.links
	if k.to == "" || k.in == "" {
		return flPlan{}, nil
	}
	at, to := flJoin(k.in, k.linkName()), k.to
	if k.kind == flkShortcut {
		at += ".lnk"
	}
	key := at + "|" + to
	if k.spotFor != key {
		k.spotFor = ""
		k.spot = flSpot{}
		s.lookSpot(key, at, to)
		return flPlan{}, nil
	}
	return flPlanLink(g, k.in, k.linkName(), to, k.fits(), k.spot)
}

func (k *flLinks) fits() int {
	if k.kind != 0 {
		return k.kind
	}
	return flKindFor(k.to, k.spot)
}

// lookSpot asks about the two places beside the window, because a server may
// take its time.
func (s *mvScreen) lookSpot(key, at, to string) {
	k := &s.files.links
	if k.asking == key {
		return
	}
	k.asking = key
	go func() {
		spot := s.eng.LinkSpot(at, to)
		s.Post(func() {
			if k.asking != key {
				return
			}
			k.asking, k.spot, k.spotFor = "", spot, key
			s.replan()
		})
	}()
}

func (s *mvScreen) planLinks() (flPlan, error) {
	h := &s.files
	switch h.links.do {
	case flvDrop:
		p := flPlanUnlink(h.root, h.shownLinks())
		for _, step := range p.Steps {
			h.off[step.From] = true // the person ticks what goes
		}
		return p, nil
	case flvAim:
		return flPlanAim(h.root, h.shownLinks(), h.links.old, h.links.now, s.eng.PathThere)
	}
	return flPlan{}, nil
}

// flShared is the folder that all of these lie in, or "".
func flShared(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	at := paths[0]
	for _, p := range paths[1:] {
		for !flInside(p, at) {
			up := flParent(at)
			if len(up) >= len(at) || len(up) < 2 {
				return ""
			}
			at = up
		}
	}
	return at
}

func (s *mvScreen) pickVerb(i int) {
	h := &s.files
	h.links.do = i
	if i == flvAim && h.links.old == "" {
		var lost []string
		for _, f := range h.links.found {
			if f.Why == "" && f.State == flsBroken {
				lost = append(lost, f.Link.To)
			}
		}
		h.links.old = flShared(lost)
		if f := h.fields["aim old"]; f != nil {
			f.SetValue(h.links.old)
		}
	}
	s.replan()
}

// moveOptions are the rows under Move to another place.
func (s *mvScreen) moveOptions() []ui.Widget {
	h := &s.files
	k := &h.links
	ways := flSeg(flWays, k.way, func(i int) {
		k.way, k.back, h.st = i, nil, flStatus{}
		s.lookFiles()
	})
	out := []ui.Widget{ui.HBox(12, ways, ui.Spacer())}
	switch k.way {
	case flwMake:
		return append(out, s.makeOptions()...)
	case flwLinks:
		return append(out, s.flPlace("Folder", h.root, "Choose the folder or drive to look for links in", s.pickRoot))
	}
	out = append(out, s.flPlace("Folder", h.root, "Choose the folder to organize", s.pickRoot))
	if k.back != nil {
		return append(out, s.flOption("Goes back to", mvText(k.back.At, 13, ui.WeightNormal, ui.ToneText),
			ui.NewLinkButton("Choose another place", func() { k.back = nil; s.replan() })))
	}
	out = append(out, s.flPlace("New place", h.dest, "Choose the folder to move it into", func(p string) { h.dest = p; s.planFiles() }),
		s.flOption("What", flSeg([]string{"The whole folder", "Only some files"}, map[bool]int{true: 1}[h.some], func(i int) { h.some = i == 1; s.lookFiles() })))
	if h.some {
		return append(out, s.flFilter(&h.filter))
	}
	left := k.stay == 2 || k.stay == 0 && k.left
	return append(out, s.flOption("Old place", flSeg([]string{"Leave nothing", "Leave a link"}, map[bool]int{true: 1}[left], func(i int) { k.stay = i + 1; s.replan() }),
		mvText("With a link, programs and shortcuts still find the folder.", 12.5, ui.WeightNormal, ui.ToneMuted)))
}

func (s *mvScreen) makeOptions() []ui.Widget {
	h := &s.files
	k := &h.links
	to := s.flPlace("Points to", k.to, "Choose the folder the link points to", s.pointTo)
	file := ui.SecondaryButton("Choose a file…", "file", func() {
		go func() {
			p, err := s.eng.PickFile("Choose the file the link points to", k.to)
			s.Post(func() {
				if err != nil {
					s.tell(err.Error(), ui.ToneBad)
				} else if p != "" {
					s.pointTo(p)
				}
				s.render()
			})
		}()
	})
	file.Disabled = s.busy()
	row := to.(*ui.Box)
	row.Children = append(row.Children, file)
	name := s.flText("link name", "", k.name, 320, func(v string) { k.name = v; s.replan() })
	name.Placeholder = "Name of the link"
	if k.to != "" {
		name.Placeholder = flBase(k.linkName())
	}
	out := []ui.Widget{to,
		s.flPlace("Put it in", k.in, "Choose the folder the link goes into", func(p string) { k.in = p; s.planFiles() }),
		s.flOption("Name", name)}
	if k.to == "" || k.in == "" || k.spotFor == "" {
		return out
	}
	kind := k.fits()
	return append(out, s.flOption("Kind", flSeg(flkNames[1:], kind-1, func(i int) { k.kind = i + 1; s.replan() })),
		mvText(flkAbout[kind], 12.5, ui.WeightNormal, ui.ToneMuted))
}

// makePage is what follows the choices for a new link.
func (s *mvScreen) makePage() (page, foot []ui.Widget) {
	h := &s.files
	k := &h.links
	switch {
	case k.to == "" || k.in == "":
		if h.st.Done {
			return nil, nil
		}
		return []ui.Widget{mvText("Choose what the link points to and the folder it goes into.", 13, ui.WeightNormal, ui.ToneMuted)}, nil
	case k.spotFor == "":
		return []ui.Widget{mvText("Looking at both places…", 13, ui.WeightNormal, ui.ToneMuted)}, nil
	case h.planErr == flNeedsAdmin:
		page = append(page, ui.Notice("safetyWarn", h.planErr+". A folder link and a shortcut need no such rights.", ui.ToneWarn))
		if s.shell.Limited {
			page = append(page, ui.HBox(8, s.adminButton(false)))
		}
		return page, nil
	case h.planErr != "":
		return []ui.Widget{ui.Notice("safetyWarn", h.planErr+".", ui.ToneWarn)}, nil
	case len(h.plan.Steps) == 0:
		return nil, nil
	}
	step := h.plan.Steps[0]
	if flNetwork(step.To) && step.Now.Kind != flkShortcut {
		page = append(page, ui.Notice("about", "The link works while the network folder can be reached and you are signed in to it.", ui.ToneMuted))
	}
	return append(page, mvCard(mvText(step.From, 13, ui.WeightSemibold, ui.ToneText),
		mvText("will lead to "+step.To, 13, ui.WeightNormal, ui.ToneMuted))), s.filesFoot()
}

// linksPage is what follows the choice of a folder whose links are shown.
func (s *mvScreen) linksPage() (page, foot []ui.Widget) {
	h := &s.files
	k := &h.links
	if len(k.found) == 0 {
		return []ui.Widget{ui.Notice("check", "There are no links or shortcuts in this folder.", ui.ToneMuted)}, nil
	}
	var names []string
	for _, w := range flShows {
		n := 0
		for _, f := range k.found {
			if w.Fits(f) {
				n++
			}
		}
		names = append(names, fmt.Sprintf("%s (%s)", w.Name, hpNumber(int64(n))))
	}
	row := ui.HBox(12, flSeg([]string{"Look", "Remove", "Point elsewhere"}, k.do, s.pickVerb), ui.Spacer(),
		flSeg(names, k.show, func(i int) { k.show = i; s.replan() }))
	row.Wrap = true
	page = append(page, row)
	switch k.do {
	case flvDrop:
		page = append(page, ui.Notice("about", "Only the links go. The files and folders they point to are not touched.", ui.ToneMuted))
	case flvAim:
		old := s.flText("aim old", `Such as D:\Games`, k.old, 260, func(v string) { k.old = v; s.replan() })
		now := s.flText("aim now", `Such as E:\Games`, k.now, 260, func(v string) { k.now = v; s.replan() })
		page = append(page, s.flOption("Instead of", old, mvText("now", 12.5, ui.WeightSemibold, ui.ToneText), now, ui.SecondaryButton("Browse…", "folder", func() {
			go func() {
				p, err := s.eng.PickFolder("Choose the new place", k.now)
				s.Post(func() {
					if err != nil {
						s.tell(err.Error(), ui.ToneBad)
					} else if p != "" {
						k.now = p
						now.SetValue(p)
					}
					s.replan()
				})
			}()
		})))
		if h.planErr != "" {
			return append(page, ui.Notice("safetyWarn", h.planErr+".", ui.ToneWarn)), nil
		}
		if len(h.plan.Steps) == 0 && len(h.plan.Skips) == 0 {
			text := "Write how the places begin now and how they are to begin. The list then shows every link that changes."
			if k.old != "" && k.now != "" {
				text = "No link shown here points to " + k.old + "."
			}
			return append(page, mvText(text, 13, ui.WeightNormal, ui.ToneMuted)), nil
		}
		if n := len(h.plan.Skips); n > 0 {
			names := []string{fmt.Sprintf("What changes (%s)", hpNumber(int64(len(h.plan.Steps)))), fmt.Sprintf("Left alone (%s)", hpNumber(int64(n)))}
			page = append(page, ui.HBox(12, flSeg(names, map[bool]int{true: 1}[h.why], func(i int) { h.why = i == 1; s.render() }), ui.Spacer()))
		} else {
			h.why = false
		}
		if h.why {
			return append(page, s.filesList()), s.filesFoot()
		}
	}
	return append(page, s.linksList()), s.linksFoot()
}

// linksFoot has the buttons for the selected link, or for the ticked ones.
func (s *mvScreen) linksFoot() []ui.Widget {
	h := &s.files
	k := &h.links
	if k.do != flvLook {
		return s.filesFoot()
	}
	h.total = mvText("", 13, ui.WeightSemibold, ui.ToneText)
	h.total.Grow, h.total.Shrink = 1, true
	k.open = ui.SecondaryButton("Show what it points to", "external", func() {
		if f := k.selected(); f != nil {
			s.showPlace(flResolve(f.At, f.Link.To))
		}
	})
	k.home = ui.SecondaryButton("Move the folder back here…", "", func() {
		if f := k.selected(); f != nil {
			s.moveBack(*f)
		}
	})
	s.linkPicked()
	return []ui.Widget{h.total, k.open, k.home}
}

func (k *flLinks) selected() *flFound {
	for i := range k.found {
		if k.found[i].At == k.picked {
			return &k.found[i]
		}
	}
	return nil
}

func (f *flFound) canGoBack() bool {
	return f.Why == "" && f.Link.Dir && f.Link.Kind != flkShortcut && f.State == flsWorks
}

func (s *mvScreen) linkPicked() {
	h := &s.files
	k := &h.links
	if k.open == nil || k.home == nil || h.total == nil {
		return
	}
	f := k.selected()
	k.open.Disabled = f == nil || f.State == flsBroken || f.State == flsAway
	k.home.Disabled = f == nil || !f.canGoBack()
	switch {
	case f == nil:
		h.total.Text = spCount(int64(len(h.shownLinks())), "link")
	case f.Why != "":
		h.total.Text = f.Why + ", so it is left alone."
	default:
		h.total.Text = flShort(f.At, h.root)
	}
}

func (s *mvScreen) showPlace(place string) {
	if err := s.eng.Show(place); err != nil {
		s.tell(err.Error(), ui.ToneBad)
		s.render()
	}
}

func (s *mvScreen) linksList() ui.Widget {
	h := &s.files
	k := &h.links
	by := map[string]*flFound{}
	var keys []string
	n := 0
	add := func(f *flFound) {
		if n++; n <= flMostRows {
			by[f.At] = f
			keys = append(keys, f.At)
		}
	}
	if k.do == flvLook {
		all := h.shownLinks()
		for i := range all {
			add(&all[i])
		}
	} else {
		all := map[string]*flFound{}
		for i := range k.found {
			all[k.found[i].At] = &k.found[i]
		}
		for _, step := range h.plan.Steps {
			if f := all[step.From]; f != nil {
				add(f)
			}
		}
	}
	steps := map[string]string{}
	for _, step := range h.plan.Steps {
		steps[step.From] = step.To
	}
	cols := []*ui.ListColumn{
		{Key: "at", Title: "Link", Width: 300, Text: func(a string) string { return flShort(a, h.root) }},
		{Key: "kind", Title: "Kind", Width: 130, Text: func(a string) string { return flkNames[by[a].Link.Kind] }},
		{Key: "to", Title: "Points to", Width: 280, Text: func(a string) string { return by[a].Link.To }},
	}
	if k.do == flvAim {
		cols = append(cols, &ui.ListColumn{Key: "new", Title: "New place", Width: 300, Text: func(a string) string { return steps[a] }})
	} else {
		cols = append(cols, &ui.ListColumn{Key: "state", Title: "State", Width: 200, Text: func(a string) string { return flsNames[by[a].State] }})
	}
	l := ui.NewList(cols, func() []string { return keys })
	l.RowH, l.Squeeze = 28, 0.5
	if k.do != flvLook {
		l.Checks, l.Checked = true, map[string]bool{}
		for _, a := range keys {
			l.Checked[a] = !h.off[a]
		}
		l.OnChecked = func() {
			h.tick(l, keys, func(a string) string { return a }, h.plan.Steps)
			s.filesTotal()
			s.Relay()
		}
	} else {
		l.Selected = k.picked
		l.OnSelect = func(a string) { k.picked = a; s.linkPicked(); s.Relay() }
	}
	l.OnContext = func(a string, at ui.Point) {
		f := by[a]
		items := []ui.MenuItem{{Text: "Show the link in Explorer", Icon: "external", Action: func() { s.showPlace(a) }}}
		if f.State == flsWorks {
			items = append(items, ui.MenuItem{Text: "Show what it points to", Icon: "external", Action: func() { s.showPlace(flResolve(a, f.Link.To)) }})
		}
		if f.canGoBack() {
			items = append(items, ui.MenuItem{Text: "Move the folder back here…", Icon: "forward", Action: func() { s.moveBack(*f) }})
		}
		items = append(items, ui.MenuItem{Text: "Copy path of the link", Icon: "copy", Action: func() { ui.CopyNotice(s.Ctx(), a, "Path") }},
			ui.MenuItem{Text: "Copy where it points", Icon: "copy", Action: func() { ui.CopyNotice(s.Ctx(), f.Link.To, "Path") }})
		ui.OpenRowMenu(s.Ctx(), at, items, nil)
	}
	h.list = l
	l.Base().Grow, l.Base().Shrink = 1, true
	l.Base().FixedH = 190
	return s.flMore(l, n)
}

// tripNotes says what a move that leaves or takes back a link does.
func (s *mvScreen) tripNotes() []ui.Widget {
	h := &s.files
	var out []ui.Widget
	text := "Everything is copied, read back from the new drive and compared. Then a link takes the old place, so programs still find the folder, and the old files are removed."
	switch {
	case h.plan.Trip == flReturn && h.there.Together:
		text = "The folder goes back to where the link is. The link goes."
	case h.plan.Trip == flReturn:
		text = "Everything is copied back, read again and compared. Then the folder takes the place of the link, and the files on the other drive are removed."
	case h.there.Together:
		text = "The folder moves, and a link takes its old place, so programs still find it."
	}
	out = append(out, ui.Notice("about", text+" Close programs that use the folder first.", ui.ToneMuted))
	if h.there.Loose && h.plan.Trip == flLeave {
		out = append(out, ui.Notice("safetyWarn", "The new drive can be unplugged. Without it the link leads nowhere, and programs do not find the folder.", ui.ToneWarn))
	}
	if s.shell.Limited && s.eng.FilesGuard().closed(h.plan.Root) != "" || s.shell.Limited && h.plan.Trip == flReturn && s.eng.FilesGuard().closed(h.plan.To) != "" {
		out = append(out, ui.Notice("safetyWarn", "This folder belongs to a program. Moving it needs administrator rights.", ui.ToneWarn), ui.HBox(8, s.adminButton(false)))
	}
	return out
}

// unfinished says whether the last change is a move that was ended halfway.
func (h *flScreen) unfinished() bool {
	return h.last != "" && h.lastDo.Trip != 0 && h.lastDo.Phase != flDoneTrip
}

// tripNews offers to bring a move that was ended halfway to an end.
func (s *mvScreen) tripNews() ui.Widget {
	h := &s.files
	head, text, verb := "The move of "+h.lastDo.From+" did not finish", "Nothing is lost. Finish brings it to an end.", "Finish"
	if h.lastDo.Phase == "" || h.lastDo.Phase == flFilling {
		text, verb = "The folder is where it was, with everything in it. Only an unfinished copy is left in the new place.", "Remove the unfinished copy"
	}
	about := ui.VBox(4, mvText(head, 13, ui.WeightSemibold, ui.ToneText), mvText(text, 12.5, ui.WeightNormal, ui.ToneMuted))
	about.Grow, about.Shrink = 1, true
	do := ui.PrimaryButton(verb, s.undoFiles)
	do.Disabled = s.busy()
	return mvCard(ui.HBox(10, about, do))
}

func flLinkDone(st flStatus, head flLine) string {
	n := spCount(int64(st.Of), "link")
	switch {
	case head.Trip == flReturn:
		return "Finished. The folder is back in its old place."
	case head.Trip == flLeave:
		return "Finished. The folder is in its new place, and a link in the old one leads there."
	case st.Do == flMakeLink:
		return "Finished. The link is made."
	case st.Do == flDropLinks:
		return "Finished. " + n + " removed. What they pointed to is untouched."
	case st.Do == flAimLinks:
		return "Finished. " + n + " changed."
	}
	return ""
}

func flLinkWhat(l flLine) string {
	switch {
	case l.Trip == flReturn:
		return "Moved " + l.From + " back to " + l.To
	case l.Trip == flLeave:
		return "Moved " + l.From + " to " + l.To + ", with a link"
	case *l.Do == flMakeLink:
		return "Link made in " + l.Root
	case *l.Do == flDropLinks:
		return "Links removed in " + l.Root
	case *l.Do == flAimLinks:
		return "Links in " + l.Root + " changed"
	}
	return ""
}

func (h *flScreen) verb() string {
	if h.do == flMove {
		switch {
		case h.links.way == flwMake:
			return "Create"
		case h.links.way == flwLinks && h.links.do == flvAim:
			return "Change"
		case h.links.way == flwLinks:
			return "Remove"
		case h.plan.Trip == flReturn:
			return "Move back"
		}
	}
	return []string{"Move", "Sort", "Rename", "Set aside", "Remove"}[h.do]
}
