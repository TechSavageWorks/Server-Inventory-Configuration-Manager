package screens

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Make the target server the moved server (#bhCard): GET and POST
// /api/repl/boothere. A running Windows target starts from the copy it
// received through Windows' own boot from a virtual disk, and can later
// move onto its physical disks for good (Make it permanent).

// BhState is /api/repl/boothere.
type BhState struct {
	Computer       string    `json:"computer"`
	Administrator  bool      `json:"administrator"`
	Folder         string    `json:"folder"`
	Running        string    `json:"running"`
	RunningCopy    string    `json:"runningCopy"`
	RunningFromVhd bool      `json:"runningFromVhd"`
	Lines          []string  `json:"lines"`
	LastError      string    `json:"lastError"`
	Copies         []FvCopy  `json:"copies"`
	Record         *BhRecord `json:"record"`
	Last           *BhLast   `json:"last"`
	Permanent      BhPerm    `json:"permanent"`
	OldFiles       []string  `json:"oldFiles"`
	raw            json.RawMessage
}

// BhRecord is the prepared boot entry.
type BhRecord struct {
	Copy       string   `json:"copy"`
	PreparedAt string   `json:"preparedAt"`
	Removed    bool     `json:"removed"`
	Data       []string `json:"data"`
}

// BhLast is the last check or preparation.
type BhLast struct {
	OK           bool     `json:"ok"`
	Entry        Truthy   `json:"entry"` // the boot entry's id
	Drivers      int      `json:"drivers"`
	GuestDrivers []any    `json:"guestDrivers"`
	Facts        *BhFacts `json:"facts"`
}

// BhFacts is what Check found about the copy and this computer.
type BhFacts struct {
	Blocks         []string `json:"blocks"`
	Notes          []string `json:"notes"`
	Windows        string   `json:"windows"`
	UEFI           bool     `json:"uefi"`
	Volume         string   `json:"volume"`
	FileSystem     string   `json:"fileSystem"`
	ImageBytes     float64  `json:"imageBytes"`
	VirtualBytes   float64  `json:"virtualBytes"`
	FreeBytes      float64  `json:"freeBytes"`
	NeedBytes      float64  `json:"needBytes"`
	RunningFromVhd bool     `json:"runningFromVhd"`
	Computer       string   `json:"computer"`
	GuestDrivers   *struct {
		Platform string `json:"platform"`
	} `json:"guestDrivers"`
	Disks []struct {
		Image        string  `json:"image"`
		ImageBytes   float64 `json:"imageBytes"`
		VirtualBytes float64 `json:"virtualBytes"`
		Volume       string  `json:"volume"`
		Windows      bool    `json:"windows"`
	} `json:"disks"`
}

// BhPerm is the permanent move's state.
type BhPerm struct {
	Check     *BhPermCheck `json:"check"`
	Record    *BhPermRec   `json:"record"`
	Lines     []string     `json:"lines"`
	LastError string       `json:"lastError"`
}

// BhPermCheck is Check again's answer for Make it permanent.
type BhPermCheck struct {
	OK             *bool    `json:"ok"`
	RunningFromVhd bool     `json:"runningFromVhd"`
	Blocks         []string `json:"blocks"`
	Notes          []string `json:"notes"`
	Windows        string   `json:"windows"`
	UEFI           bool     `json:"uefi"`
	BootVhdx       string   `json:"bootVhdx"`
	HostVolume     string   `json:"hostVolume"`
	HostFileSystem string   `json:"hostFileSystem"`
	VhdUsedBytes   float64  `json:"vhdUsedBytes"`
	HostFreeBytes  float64  `json:"hostFreeBytes"`
	HostTotalBytes float64  `json:"hostTotalBytes"`
	NeedBytes      float64  `json:"needBytes"`
	DataDisks      []struct {
		Image     string  `json:"image"`
		Relative  string  `json:"relative"`
		Letters   string  `json:"letters"`
		UsedBytes float64 `json:"usedBytes"`
		NeedBytes float64 `json:"needBytes"`
	} `json:"dataDisks"`
	EmptyDisks []struct {
		Number       int     `json:"number"`
		FriendlyName string  `json:"friendlyName"`
		Model        string  `json:"model"`
		SizeBytes    float64 `json:"sizeBytes"`
	} `json:"emptyDisks"`
}

// BhPermRec is the permanent move's record.
type BhPermRec struct {
	State      string `json:"state"`
	Removed    bool   `json:"removed"`
	Cleaned    bool   `json:"cleaned"`
	PutBack    bool   `json:"putBack"`
	Error      string `json:"error"`
	BootVhdx   string `json:"bootVhdx"`
	HostVolume string `json:"hostVolume"`
	PreparedAt string `json:"preparedAt"`
}

// BhGB is bhGB.
func BhGB(n float64) string { return strconv.FormatFloat(n/1073741824, 'f', 1, 64) + " GB" }

// BhServers is bhServers: the copies grouped by round, one server each.
func BhServers(copies []FvCopy) [][]FvCopy {
	idx := map[string]int{}
	var out [][]FvCopy
	for _, c := range copies {
		k := "n:" + c.Name
		if c.Round != "" {
			k = "r:" + c.Round
		}
		i, ok := idx[k]
		if !ok {
			i = len(out)
			idx[k] = i
			out = append(out, nil)
		}
		out[i] = append(out[i], c)
	}
	return out
}

var bhVhdx = regexp.MustCompile(`(?i)\.vhdx$`)

func (s *BhState) vhdxCopies() []FvCopy {
	var out []FvCopy
	for _, c := range s.Copies {
		if bhVhdx.MatchString(c.Name) {
			out = append(out, c)
		}
	}
	return out
}

// BhParseDisks is bhPermParseDisks: "1, 2" or "disk 1 disk 2", sorted.
func BhParseDisks(raw string) []int {
	txt := strings.TrimSpace(regexp.MustCompile(`(?i)\bdisk\s*`).ReplaceAllString(raw, ""))
	if txt == "" {
		return nil
	}
	seen := map[int]bool{}
	var out []int
	for _, p := range regexp.MustCompile(`[\s,;]+`).Split(txt, -1) {
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || strings.ContainsAny(p, "+-") {
			return nil
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

type bootHere struct {
	f       *CopiesFailover
	st      *BhState
	loadErr bool
	poll    time.Time
	sig     string

	card    *ui.Box
	copySel *ui.Select
	check   *ui.Button
	prepare *ui.Button
	restart *ui.Button
	undo    *ui.Button
	permB   *ui.Button
	permUn  *ui.Button
	cleanB  *ui.Button
	vssB    *ui.Button
	why     *ui.Label
	facts   *ui.Box
	status  *ui.Label

	perm *bhPermWin
}

func newBootHere(f *CopiesFailover) *bootHere {
	b := &bootHere{f: f}
	b.copySel = fvSelect(nil, "", nil)
	b.check = ui.SecondaryButton("Check", "", b.doCheck)
	b.prepare = ui.PrimaryButton("Prepare…", b.doPrepare)
	b.restart = ui.SecondaryButton("Restart into it…", "", b.doRestart)
	b.undo = ui.SecondaryButton("Remove the boot entry…", "", b.doUndo)
	b.permB = ui.PrimaryButton("Make it permanent…", b.openPerm)
	b.permUn = ui.SecondaryButton("Undo permanent move…", "", b.doPermUndo)
	b.cleanB = ui.PrimaryButton("Remove old VHDX copies…", b.doCleanup)
	b.vssB = ui.SecondaryButton("Shadow copies…", "", b.openVSS)
	btns := ui.HBox(8, b.check, b.prepare, b.restart, b.undo, b.permB, b.permUn, b.cleanB, b.vssB)
	btns.Align, btns.Wrap = ui.AlignCenter, true
	b.copySel.FixedW = 0
	row := fvTwo(ui.VBox(4, formHelp("Copy of the server"), capWide(520, b.copySel)), wideField(" ", btns))
	// The buttons wrap on a narrow window; the list box stays by the first line.
	row.Children[0].(*equalCols).Top = true
	b.why = inked(formHelp(""), "#7a5410")
	b.facts = ui.VBox(4)
	b.status = formHelp("")
	b.status.Hidden = true
	b.card = mgCard("Make the target server the moved server",
		formHelp("For a running Windows target server, chosen in Manage target server above, that received a whole server's copy, on any platform. Restarting starts the target server from the copy with Windows' own boot from a virtual disk: the copy gets the target server's drivers, takes the old server's IP settings and becomes the default once it starts. The target server's own Windows stays in its boot menu as the way back. A server with several disks moves whole: the disk holding Windows is started from, and its other disks stay as copies on the target server and are attached at every start with their own drive letters. The volume holding the copy needs room for the old server's used data, some for growth and a page file the size of the target server's memory; Windows is set not to grow the copy to its full disk size."),
		row, b.why, b.facts, b.status).(*ui.Box)
	b.render()
	return b
}

func (b *bootHere) reset() {
	b.st, b.sig = nil, ""
	b.say("", false)
	b.render()
}

func (b *bootHere) say(text string, bad bool) {
	b.status.Text, b.status.Hidden = text, text == ""
	b.status.Tone = ui.ToneMuted
	if bad {
		b.status.Tone = ui.ToneBad
	}
}

func (b *bootHere) tick(now time.Time) {
	every := 5 * time.Second
	if b.st != nil && b.st.Running != "" {
		every = time.Second
	}
	if now.Sub(b.poll) >= every {
		b.load()
	}
}

// load is bhLoad: a failed refresh shows until one succeeds (rule 354).
func (b *bootHere) load() {
	b.poll = time.Now()
	api, path, target := b.f.api, "/api/repl/boothere"+b.f.targetQuery(false), b.f.target
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var raw json.RawMessage
		err := api.Get(ctx, path, &raw)
		b.f.onUI(func() {
			if target != b.f.target {
				return
			}
			if err != nil {
				b.loadErr = true
				b.say(err.Error(), true)
				b.f.relayout()
				return
			}
			if b.loadErr {
				b.loadErr = false
				b.say("", false)
			}
			var st BhState
			_ = readJSON(raw, &st)
			st.raw = raw
			b.st = &st
			b.render()
			b.f.relayout()
		})
	}()
}

func (b *bootHere) post(body map[string]any, done func(error)) {
	api, path := b.f.api, "/api/repl/boothere"+b.f.targetQuery(false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err := api.Post(ctx, path, body, nil)
		b.f.onUI(func() { done(err) })
	}()
}

func (b *bootHere) computer() string {
	if b.st != nil && b.st.Computer != "" {
		return b.st.Computer
	}
	return "this computer"
}

func (b *bootHere) label() string {
	if b.f.target != "" {
		return "Type the target computer's name"
	}
	return "Type this computer's name"
}

func (b *bootHere) dialog(d migrateDialog) {
	if b.f.ctx == nil {
		return
	}
	d.Path, d.Field = "/api/repl/boothere"+b.f.targetQuery(false), "confirm"
	if d.Label == "" {
		d.Label = b.label()
	}
	if d.Failed == nil {
		d.Failed = func(e string) { b.say(e, true); b.f.relayout() }
	}
	openMigrateDialog(b.f.ctx, b.f.api, b.f.onUI, b.f.relayout, d)
}

func (b *bootHere) doCheck() {
	b.say("", false)
	st := b.st
	if st == nil {
		st = &BhState{}
	}
	c := b.copySel.Value
	body := map[string]any{"action": "check", "copy": c}
	if st.RunningFromVhd && c == "" {
		body = map[string]any{"action": "check-permanent"}
	}
	b.post(body, func(err error) {
		if err != nil {
			b.say(err.Error(), true)
		}
		b.load()
	})
}

// diskCount is bhDiskCount.
func (b *bootHere) diskCount(name string) int {
	if b.st == nil {
		return 1
	}
	for _, g := range BhServers(b.st.vhdxCopies()) {
		for _, c := range g {
			if c.Name == name {
				return len(g)
			}
		}
	}
	return 1
}

func (b *bootHere) doPrepare() {
	c, comp := b.copySel.Value, b.computer()
	first := ""
	if n := b.diskCount(c); n > 1 {
		first = "The server has " + strconv.Itoa(n) + " disk copies. The one holding Windows is started from; the others stay on " + comp + " and are attached at every start with their own drive letters, and services that use them are started then. "
	}
	b.dialog(migrateDialog{Title: "Prepare " + comp + " to start as the moved server",
		Paras: []string{first + "The copy " + c + " gets " + comp + "'s drivers and a one-time fix-up that puts the old server's IP settings on " + comp + "'s network adapter. A boot entry for the copy is added for the next start only; " + comp + "'s own Windows stays the default until the copy has started once.",
			"Replication into this copy stops now. Cut the job over in Replicate servers first, so the copy holds the old server's last state and the old server is shut down."},
		Understand: "I understand the old server is shut down and " + comp + " will start as it",
		Body:       map[string]any{"action": "prepare", "copy": c, "sourceDown": true}, Expected: b.st.Computer, Button: "Prepare",
		After: b.load})
}

func (b *bootHere) doRestart() {
	st, comp := b.st, b.computer()
	pr := st.Permanent.Record
	ready := pr != nil && pr.State == "prepared" && !pr.Removed
	title, para := "Restart "+comp+" into the moved server", comp+" restarts in 30 seconds and starts from the copy. The first start installs devices and can restart once more. If the copy does not start, the next start goes back to "+comp+"'s own Windows."
	if ready {
		title, para = "Restart "+comp+" to finish making it permanent", comp+" restarts in 30 seconds into Windows Recovery to copy the running Windows volume onto its physical volume, then starts from it. The virtual disk fallback stays in the boot menu until the physical start succeeds."
	}
	b.dialog(migrateDialog{Title: title, Paras: []string{para}, Understand: "I understand " + comp + " restarts now",
		Body: map[string]any{"action": "restart"}, Expected: st.Computer, Button: "Restart",
		After: func() { b.say("Restarting in 30 seconds.", false); b.f.relayout() }})
}

func (b *bootHere) doUndo() {
	rec := b.st.Record
	if rec == nil {
		rec = &BhRecord{}
	}
	b.dialog(migrateDialog{Title: "Remove the boot entry for " + rec.Copy,
		Paras:      []string{"Only the boot entry this application added is removed. The copy keeps the drivers and fix-up, and replication into it starts again on its next round."},
		Understand: "I understand the boot entry for the copy is removed", Body: map[string]any{"action": "undo"},
		Expected: rec.Copy, Label: "Type the copy's name", Button: "Remove", After: b.load})
}

func (b *bootHere) doPermUndo() {
	b.dialog(migrateDialog{Title: "Undo permanent move preparation",
		Paras:      []string{"Removes the temporary Windows Recovery boot entry and reattaches any detached data virtual disks with their startup script. Your physical data disks are not erased and your virtual disk files stay intact."},
		Understand: "I understand the temporary permanent-move settings are removed and data virtual disks are reattached",
		Body:       map[string]any{"action": "undo-permanent"}, Expected: b.st.Computer, Button: "Undo permanent move", After: b.load})
}

func (b *bootHere) doCleanup() {
	comp := b.st.Computer
	if comp == "" {
		comp = "This computer"
	}
	b.dialog(migrateDialog{Title: "Remove old virtual disk copies",
		Paras:      []string{comp + " now runs from its physical volume. Removes only the recorded virtual disk fallback boot entry and deletes only these recorded .vhdx files:"},
		List:       b.st.OldFiles,
		Understand: "I understand the old virtual disk copies and fallback boot entry are deleted now",
		Body:       map[string]any{"action": "cleanup-permanent"}, Expected: b.st.Computer, Button: "Remove old copies", After: b.load})
}

// openVSS is Shadow copies…: the source server of the chosen copy.
func (b *bootHere) openVSS() {
	if b.f.ctx == nil {
		return
	}
	st := b.st
	if st == nil {
		st = &BhState{}
	}
	name := b.copySel.Value
	if name == "" {
		name = st.RunningCopy
	}
	src := ""
	for _, c := range st.Copies {
		if c.Name == name && c.Machine != nil {
			src = c.Machine.Name
		}
	}
	if src == "" && st.Last != nil && st.Last.Facts != nil {
		src = st.Last.Facts.Computer
	}
	if src == "" {
		src = regexp.MustCompile(`(?i)(?:-[A-Za-z0-9]+)?\.vhdx$`).ReplaceAllString(name, "")
	}
	agent := ""
	if src != "" && b.f.rp != nil {
		for _, a := range b.f.rp.Agents {
			nm := a.Live.Computer
			if nm == "" {
				nm = a.Name
			}
			if strings.EqualFold(nm, src) {
				agent = a.ID
			}
		}
	}
	target := st.Computer
	if target == "" {
		target = "local"
	}
	OpenVSSWindow(b.f.ctx, b.f.api, b.f.onUI, b.f.relayout, agent, src, target)
}

func (b *bootHere) render() {
	st := b.st
	if st == nil {
		st = &BhState{}
	}
	var rec *BhRecord
	if st.Record != nil && !st.Record.Removed {
		rec = st.Record
	}
	perm := st.Permanent
	pr := perm.Record
	copies := st.vhdxCopies()
	servers := BhServers(copies)
	var sig []string
	for _, c := range copies {
		s := c.Name + map[bool]string{true: "1", false: "0"}[c.Complete] + c.Held
		if c.Busy {
			s += "b"
		}
		sig = append(sig, s)
	}
	if k := strings.Join(sig, "|"); k != b.sig || b.copySel.Options == nil {
		b.sig = k
		keep := b.copySel.Value
		var opts []ui.Option
		if len(copies) == 0 {
			folder := st.Folder
			if folder == "" {
				folder = "the receive folder"
			}
			opts = append(opts, ui.Option{Value: "", Text: "No copies in " + folder})
		}
		for _, g := range servers {
			c, t := g[0], g[0].Name
			if len(g) > 1 {
				t += " (" + strconv.Itoa(len(g)) + " disks)"
			}
			done, held := true, false
			for _, x := range g {
				done = done && x.Complete
				held = held || x.Held != ""
			}
			if !done {
				t += " (not finished)"
			}
			if held {
				t += " (held)"
			}
			opts = append(opts, ui.Option{Value: c.Name, Text: t})
		}
		b.copySel.Options = opts
		pick := func(name string) {
			n := strings.ToLower(name)
			for _, g := range servers {
				for _, c := range g {
					if strings.ToLower(c.Name) == n {
						b.copySel.Value = g[0].Name
					}
				}
			}
		}
		b.copySel.Value = ""
		if len(opts) > 0 {
			b.copySel.Value = opts[0].Value
		}
		if keep != "" {
			pick(keep)
		}
		if rec != nil {
			pick(rec.Copy)
		}
	}
	var last *BhLast = st.Last
	var facts *BhFacts
	if last != nil {
		facts = last.Facts
	}
	running := st.Running != ""
	runningFromVhd := st.RunningFromVhd || (facts != nil && facts.RunningFromVhd) || (perm.Check != nil && perm.Check.RunningFromVhd)
	permPrepared := pr != nil && pr.State == "prepared" && !pr.Removed
	permFailed := pr != nil && pr.State == "failed" && !pr.Removed
	permBooted := pr != nil && (pr.State == "booted" || pr.State == "finished") && !pr.Cleaned
	permCleaned := pr != nil && (pr.Cleaned || pr.State == "cleaned")
	var list []ui.Widget
	line := func(s string, bad bool) {
		tone := ui.ToneText
		if bad {
			tone = ui.ToneBad
		}
		l := ui.Text("• "+s, 12.5, ui.WeightNormal, tone)
		l.Wrap = true
		list = append(list, l)
	}
	if facts != nil {
		for _, x := range facts.Blocks {
			line(x, true)
		}
		win := facts.Windows
		if win == "" {
			win = "Windows"
		}
		fw := "BIOS"
		if facts.UEFI {
			fw = "UEFI"
		}
		line("This computer: "+win+", "+fw+". Copy on "+facts.Volume+" ("+facts.FileSystem+"), "+BhGB(facts.ImageBytes)+" of data on a "+BhGB(facts.VirtualBytes)+" disk.", false)
		line(facts.Volume+" has "+BhGB(facts.FreeBytes)+" free; "+BhGB(facts.NeedBytes)+" more are needed for growth and the page file.", false)
		if facts.NeedBytes > facts.FreeBytes {
			list = append(list, b.growLine(facts))
		}
		for _, d := range facts.Disks {
			what := "attached at every start with its own drive letters."
			if d.Windows {
				what = "holds Windows and starts the moved server."
			}
			parts := strings.Split(d.Image, `\`)
			line(parts[len(parts)-1]+": "+BhGB(d.ImageBytes)+" of data on a "+BhGB(d.VirtualBytes)+" disk on "+d.Volume+", "+what, false)
		}
		for _, n := range facts.Notes {
			line(n, false)
		}
	}
	if last != nil && last.Entry && rec != nil && len(rec.Data) > 0 {
		line("The moved server attaches "+strings.Join(rec.Data, ", ")+" at every start.", false)
	}
	if last != nil && last.Entry && rec != nil {
		g := ""
		if len(last.GuestDrivers) > 0 {
			g = " and " + strconv.Itoa(len(last.GuestDrivers)) + " signed guest driver package(s) for this platform"
		}
		line("Ready: "+strconv.Itoa(last.Drivers)+" driver package(s) of "+b.computer()+g+" were added to the copy and its boot entry is set for the next start only.", false)
	}
	if permPrepared {
		line("Permanent move prepared for "+firstNonEmpty(pr.BootVhdx, "the boot copy")+" onto "+firstNonEmpty(pr.HostVolume, "the physical volume")+". Restart to copy it in Windows Recovery.", false)
	}
	if permFailed {
		pb := ""
		if pr.PutBack {
			pb = " (the original volume was put back)"
		}
		line("Permanent move did not complete"+pb+": "+firstNonEmpty(pr.Error, "see logs."), true)
	}
	if permBooted {
		t := "Running from the permanent physical volume."
		if len(st.OldFiles) > 0 {
			t += " Old virtual disk files remaining: " + strings.Join(st.OldFiles, ", ")
		}
		line(t, false)
	}
	if permCleaned {
		line("Old virtual disk copies and the virtual disk fallback boot entry were removed.", false)
	}
	b.facts.Children = list
	b.facts.Hidden = len(list) == 0
	ok := facts != nil && len(facts.Blocks) == 0 && last.OK && st.LastError == ""
	why := ""
	now := b.f.Now()
	switch {
	case b.st != nil && !st.Administrator:
		who := "this computer's"
		if st.Computer != "" {
			who = st.Computer + "'s"
		}
		why = "Starting from a copy changes " + who + " boot settings, so the application must run as an administrator."
	case running:
		lines := st.Lines
		if strings.Contains(st.Running, "-permanent") {
			lines = perm.Lines
		}
		verb := map[string]string{"prepare": "Preparing ", "check-permanent": "Checking permanent move", "prepare-permanent": "Preparing permanent move", "undo-permanent": "Undoing permanent move", "cleanup-permanent": "Removing old virtual disk copies"}[st.Running]
		if verb == "" {
			verb = "Checking " + st.RunningCopy
		}
		why = verb + "…"
		if len(lines) > 0 {
			why += " " + lines[len(lines)-1]
		}
	case perm.LastError != "":
		why = perm.LastError
	case st.LastError != "":
		why = st.LastError
	case permPrepared:
		why = "Permanent move prepared " + FmtWhen(pr.PreparedAt, now, false) + ". Restart to finish moving onto physical disks."
	case permFailed:
		why = "Permanent move did not finish: " + firstNonEmpty(pr.Error, "check the logs.")
	case permBooted:
		why = "This computer now runs from its physical volume. Remove old virtual disk copies when ready."
	case permCleaned:
		why = "Permanent move complete. Old virtual disk copies were removed."
	case rec != nil:
		why = "Prepared " + FmtWhen(rec.PreparedAt, now, false) + ". Restart to start as the moved server."
	case runningFromVhd:
		why = "Running from a virtual disk copy. Choose Make it permanent… to move onto physical disks."
	case facts == nil:
		why = "Check the copy first."
	}
	b.why.Text, b.why.Hidden = why, why == ""
	admin := st.Administrator
	b.check.Disabled = running || !admin || (len(copies) == 0 && !runningFromVhd)
	b.prepare.Disabled = running || rec != nil || !ok || !admin
	if b.st == nil {
		// Not read yet, or the target does not answer: the page leaves its
		// box as it starts, with an empty list, no words and Check on.
		b.copySel.Options, b.copySel.Value = nil, ""
		b.why.Text, b.why.Hidden = "", true
		b.check.Disabled = false
	}
	b.restart.Disabled = running || (rec == nil && !permPrepared)
	b.undo.Disabled = running || rec == nil
	b.permB.Hidden = !runningFromVhd && !permPrepared && !permFailed
	b.permB.Disabled = running || !admin || permPrepared
	b.permUn.Hidden = !(runningFromVhd && (permPrepared || permFailed))
	b.permUn.Disabled = running || !admin
	b.cleanB.Hidden = !permBooted
	b.cleanB.Disabled = running || !admin || !permBooted
	if b.perm != nil {
		b.perm.render()
	}
}

// growLine is the page's "Grow X by at least N GB" line, with the Disk
// size calculator and Extend X:… buttons.
func (b *bootHere) growLine(facts *BhFacts) ui.Widget {
	short := (facts.NeedBytes - facts.FreeBytes) / dsGiB
	growGB := math.Ceil(short + 1)
	plat := ""
	if facts.GuestDrivers != nil {
		plat = facts.GuestDrivers.Platform
	}
	p := dsPlatform(plat)
	text := "• Grow " + facts.Volume + " by at least " + strconv.FormatFloat(growGB, 'f', -1, 64) + " GB in Windows"
	if p != nil {
		unit := "GB"
		if p.ID == "scale" {
			unit = "GB (decimal)"
		}
		text += ": on " + p.Name + " that is " + strconv.FormatFloat(math.Ceil(growGB*dsGiB/p.Bytes), 'f', -1, 64) + " " + unit + " more on the disk."
	} else {
		text += "."
	}
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
	l.Wrap, l.Grow, l.Shrink = true, 1, true
	platID := "scale"
	if p != nil {
		platID = p.ID
	}
	calc := ui.NewLinkButton("Disk size calculator…", func() {
		if b.f.ctx != nil {
			OpenDiskSize(b.f.ctx, &DsOpts{Mode: "win", Extra: growGB, System: "1", Plat: platID})
		}
	})
	row := ui.HBox(8, l, calc)
	row.Align = ui.AlignCenter
	letter := strings.ToUpper(string([]rune(facts.Volume + " ")[0]))
	if letter >= "A" && letter <= "Z" {
		target := b.f.target
		if target == "" {
			target = "_local"
		}
		ext := ui.SecondaryButton("Extend "+letter+":…", "", func() {
			if b.f.ctx != nil {
				OpenGrowWindow(b.f.ctx, b.f.api, b.f.onUI, b.f.relayout, GrowOpts{Target: target, Letter: letter, Add: int64(growGB * dsGiB),
					Context: "Space for the moved server and its page file.", OnDone: func(GrowActivity) { b.load() }})
			}
		})
		ext.Tooltip = "Use free space or expand the Scale disk"
		row.Children = append(row.Children, ext)
	}
	return row
}

// --- Make it permanent (#bhPermDialog) ---

type bhPermWin struct {
	b       *bootHere
	dlg     *ui.Dialog
	scan    *ui.Label
	cap     *ui.Box
	facts   *ui.Box
	dataBox *ui.Box
	dataLst *ui.Box
	dataSig string
	disks   map[string]string
	numsBox *ui.Box
	nums    *ui.TextField
	tick    *ui.ConfirmTick
	why     *ui.Label
	status  *ui.Label
	start   *ui.Button
	recheck *ui.Button
	tickKey string
}

func (b *bootHere) openPerm() {
	if b.f.ctx == nil {
		return
	}
	w := &bhPermWin{b: b, disks: map[string]string{}}
	b.perm = w
	w.scan = formHelp("")
	w.cap = ui.VBox(0)
	w.facts = ui.VBox(4)
	w.dataLst = ui.VBox(10)
	w.dataBox = ui.VBox(6, ui.Text("Data virtual disks to copy onto empty physical disks", 12.5, ui.WeightBold, ui.ToneText),
		formHelp("Choose an empty unpartitioned physical disk for each attached data virtual disk. Each chosen disk is formatted NTFS and receives a mirror copy with its permissions, then gets its drive letter."), w.dataLst)
	w.dataBox.Hidden = true
	w.nums = formInput("1, 2", 0)
	w.nums.OnChange = func(string) { w.sync() }
	w.numsBox = ui.VBox(4, ui.Text("Type the empty physical disk number(s) to format", 12, ui.WeightSemibold, ui.ToneText), w.nums)
	w.numsBox.Hidden = true
	w.tick = ui.NewConfirmTick("", func(bool) { w.sync() })
	w.tick.TypedLabel = "Type the target server's name to confirm"
	w.why = formHelp("")
	w.status = formHelp("")
	w.status.Hidden = true
	banner := warnAlert("Permanent physical move: chosen empty disks will be formatted. Moves Windows onto the physical volume and formats every selected empty data disk as NTFS. The virtual disk fallback entry stays intact until the physical start succeeds.")
	body := ui.VBox(10, banner,
		formHelp("Moves the running server from its virtual disk copies onto the target server's own physical disks so the virtual disk files are no longer needed. Windows Recovery copies the running Windows drive onto its physical NTFS volume, keeping existing files in a \"Before permanent\" folder, and leaves the old virtual disk fallback entry intact until the physical start succeeds."),
		w.scan, w.cap, w.facts, w.dataBox, w.numsBox, w.tick, w.why, w.status)
	w.start = ui.PrimaryButton("Prepare permanent move", w.doStart)
	w.recheck = ui.SecondaryButton("Check again", "", w.doRecheck)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	w.dlg = webDialog("Make the move permanent", body, 680, w.start, w.recheck, cancel)
	cancel.OnClick = w.dlg.Close
	w.dlg.OnClose = func() {
		if b.perm == w {
			b.perm = nil
		}
	}
	b.say("", false)
	w.dlg.Show(b.f.ctx)
	if b.st == nil || b.st.Permanent.Check == nil {
		w.doRecheck()
	}
	w.render()
}

func (w *bhPermWin) say(text string, bad bool) {
	w.status.Text, w.status.Hidden = text, text == ""
	w.status.Tone = ui.ToneMuted
	if bad {
		w.status.Tone = ui.ToneBad
	}
}

func (w *bhPermWin) doRecheck() {
	w.say("", false)
	w.b.post(map[string]any{"action": "check-permanent"}, func(err error) {
		if err != nil {
			w.say(err.Error(), true)
		}
		w.b.load()
	})
}

type bhPermSel struct {
	mappings  []map[string]any
	nums      []int
	valid     bool
	why       string
	dataCount int
}

// selected is bhPermSelected.
func (w *bhPermWin) selected() bhPermSel {
	var out bhPermSel
	st := w.b.st
	if st == nil || st.Permanent.Check == nil {
		return out
	}
	chk := st.Permanent.Check
	out.dataCount = len(chk.DataDisks)
	seen := map[int]bool{}
	for _, dd := range chk.DataDisks {
		short := lastPart(firstNonEmpty(dd.Image), "each data disk")
		raw, ok := w.disks[dd.Image]
		if !ok || raw == "" {
			out.why = "Choose an empty physical disk for " + short + "."
			break
		}
		n, _ := strconv.Atoi(raw)
		found := -1
		for i, e := range chk.EmptyDisks {
			if e.Number == n {
				found = i
			}
		}
		if found < 0 {
			out.why = "Disk " + raw + " is not an empty physical disk."
			break
		}
		if chk.EmptyDisks[found].SizeBytes < dd.NeedBytes {
			out.why = "Disk " + raw + " is too small for " + lastPart(dd.Image, "that data disk") + "."
			break
		}
		if seen[n] {
			out.why = "Disk " + raw + " was chosen more than once. Choose a separate empty disk for each data disk."
			break
		}
		seen[n] = true
		out.nums = append(out.nums, n)
		out.mappings = append(out.mappings, map[string]any{"image": dd.Image, "diskNumber": n})
	}
	sort.Ints(out.nums)
	out.valid = out.why == "" && len(out.mappings) == out.dataCount
	return out
}

func lastPart(p, or string) string {
	parts := strings.Split(p, `\`)
	if s := parts[len(parts)-1]; s != "" {
		return s
	}
	return or
}

func joinInts(ns []int, sep string) string {
	var s []string
	for _, n := range ns {
		s = append(s, strconv.Itoa(n))
	}
	return strings.Join(s, sep)
}

// sync is bhPermSyncConfirm.
func (w *bhPermWin) sync() {
	st := w.b.st
	if st == nil {
		st = &BhState{}
	}
	perm := st.Permanent
	chk := perm.Check
	running := st.Running != ""
	pr := perm.Record
	prepared := pr != nil && pr.State == "prepared" && !pr.Removed
	sel := w.selected()
	var blocks []string
	if chk != nil {
		blocks = chk.Blocks
	}
	name := st.Computer
	if sel.dataCount > 0 {
		dn := "the chosen empty physical disk(s)"
		if len(sel.nums) > 0 {
			var parts []string
			for _, n := range sel.nums {
				parts = append(parts, "Disk "+strconv.Itoa(n))
			}
			dn = strings.Join(parts, ", ")
		}
		w.tick.Text = "I understand " + name + " will format " + dn + ", move data virtual disks there, and prepare to copy the running system onto its physical disk on restart"
	} else {
		w.tick.Text = "I understand " + name + " will prepare to copy the running system onto its physical disk on restart (virtual disk files stay until I remove them later)"
	}
	// The tick confirms the disks chosen now: choosing others asks again.
	key := joinInts(sel.nums, ",")
	if w.tick.Expected != "" && w.tickKey != key && !w.tick.Typed() {
		w.tick.Checked = false
	}
	w.tickKey = key
	w.tick.Expected = st.Computer
	w.tick.Hidden = ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"
	nameOK := fvTickOK(w.tick)
	typedDisksOK := true
	typed := ui.ConfirmStyle == "typed"
	w.numsBox.Hidden = !(sel.dataCount > 0 && typed)
	if sel.dataCount > 0 && typed {
		got := BhParseDisks(w.nums.Value)
		typedDisksOK = got != nil && sel.valid && joinInts(got, ",") == key
	}
	canStart := !running && st.Administrator && !prepared && chk != nil && (chk.OK == nil || *chk.OK) && chk.RunningFromVhd && len(blocks) == 0 && sel.valid && nameOK && typedDisksOK
	comp := firstNonEmpty(st.Computer, "this computer")
	why := ""
	switch {
	case !st.Administrator:
		why = "Making " + comp + " permanent changes disks and boot settings, so the application must run as an administrator."
	case st.Running == "check-permanent":
		why = "Checking " + comp + "…"
	case st.Running == "prepare-permanent":
		why = "Preparing permanent move…"
		if len(perm.Lines) > 0 {
			why += " " + perm.Lines[len(perm.Lines)-1]
		}
	case running:
		why = "Wait for the running step to finish first."
	case prepared:
		why = "Already prepared. Close this window and choose Restart into it…"
	case perm.LastError != "":
		why = perm.LastError
	case chk == nil:
		why = "Checking " + comp + " first."
	case !chk.RunningFromVhd:
		why = firstNonEmpty(st.Computer, "This computer") + " is not running from a virtual disk copy now."
	case len(blocks) > 0:
		why = blocks[0]
	case !sel.valid:
		why = sel.why
	case !nameOK || !typedDisksOK:
		if typed {
			if sel.dataCount > 0 {
				ns := joinInts(sel.nums, ", ")
				if ns == "" {
					ns = "none"
				}
				why = "Type the computer's name (" + st.Computer + ") and the empty disk number(s) (" + ns + ") to confirm."
			} else {
				why = "Type the computer's name (" + st.Computer + ") to confirm."
			}
		} else {
			why = "Tick the confirmation box above."
		}
	}
	w.why.Text, w.why.Hidden = why, why == ""
	w.start.Disabled = !canStart
	w.recheck.Disabled = running || !st.Administrator
}

// render is bhPermRender.
func (w *bhPermWin) render() {
	st := w.b.st
	if st == nil {
		st = &BhState{}
	}
	chk := st.Permanent.Check
	comp := firstNonEmpty(st.Computer, "this computer")
	w.scan.Text = ""
	if st.Running == "check-permanent" {
		w.scan.Text = "Checking the host volume, Windows Recovery image and attached disks…"
	} else if chk == nil {
		w.scan.Text = "Click Check again to inspect " + comp + "."
	}
	w.scan.Hidden = w.scan.Text == ""
	var facts []ui.Widget
	add := func(s string, bad bool) {
		tone := ui.ToneText
		if bad {
			tone = ui.ToneBad
		}
		l := ui.Text("• "+s, 12.5, ui.WeightNormal, tone)
		l.Wrap = true
		facts = append(facts, l)
	}
	w.cap.Children = nil
	if chk != nil {
		for _, x := range chk.Blocks {
			add(x, true)
		}
		fw := "BIOS"
		if chk.UEFI {
			fw = "UEFI"
		}
		add(firstNonEmpty(st.Computer, "This computer")+": "+firstNonEmpty(chk.Windows, "Windows")+", "+fw+".", false)
		if chk.BootVhdx != "" {
			add("Running boot virtual disk: "+chk.BootVhdx+" on "+chk.HostVolume+" ("+chk.HostFileSystem+"), "+BhGB(chk.VhdUsedBytes)+" to copy, "+BhGB(chk.HostFreeBytes)+" free ("+BhGB(chk.NeedBytes)+" needed).", false)
			// renderBhPermCap.
			free, copyB := math.Max(0, chk.HostFreeBytes), math.Max(0, chk.VhdUsedBytes)
			need := math.Max(copyB, chk.NeedBytes)
			total := chk.HostTotalBytes
			if total <= 0 {
				total = math.Max(free+copyB, need)
			}
			label := "Physical volume " + chk.HostVolume
			if chk.HostFileSystem != "" {
				label += " (" + chk.HostFileSystem + ")"
			}
			w.cap.Children = []ui.Widget{CapBar(CapBarOpts{Label: label, Used: math.Max(0, total-free), Growth: copyB, Total: total, Reserve: math.Max(0, need-copyB), UsedLabel: "Host used", GrowthLabel: "Windows copy"})}
		}
		for _, n := range chk.Notes {
			add(n, false)
		}
	}
	w.cap.Hidden = len(w.cap.Children) == 0
	w.facts.Children = facts
	if chk != nil {
		w.dataBox.Hidden = len(chk.DataDisks) == 0
		sigB, _ := json.Marshal([]any{chk.DataDisks, chk.EmptyDisks})
		if string(sigB) != w.dataSig {
			w.dataSig = string(sigB)
			w.dataLst.Children = nil
			for _, dd := range chk.DataDisks {
				img := dd.Image
				opts := []ui.Option{{Value: "", Text: "Choose an empty unpartitioned disk…"}}
				for _, e := range chk.EmptyDisks {
					fits := e.SizeBytes >= dd.NeedBytes
					t := "Disk " + strconv.Itoa(e.Number) + " — " + firstNonEmpty(e.FriendlyName, e.Model, "Physical disk") + ", " + BhGB(e.SizeBytes)
					if !fits {
						t += " (too small)"
					}
					opts = append(opts, ui.Option{Value: strconv.Itoa(e.Number), Text: t, Disabled: !fits})
				}
				sel := fvSelect(opts, w.disks[img], func(v string) { w.disks[img] = v; w.sync() })
				meta := ui.Text(lastPart(firstNonEmpty(dd.Image, dd.Relative), "")+" ("+firstNonEmpty(dd.Letters, "?")+": — "+BhGB(dd.UsedBytes)+" used, needs at least "+BhGB(dd.NeedBytes)+")", 12.5, ui.WeightNormal, ui.ToneText)
				meta.Wrap = true
				w.dataLst.Children = append(w.dataLst.Children, ui.VBox(4, meta, formField("Target empty physical disk", sel)))
			}
		}
	} else {
		w.dataBox.Hidden = true
	}
	w.sync()
}

func (w *bhPermWin) doStart() {
	st := w.b.st
	sel := w.selected()
	if st == nil || !sel.valid {
		w.sync()
		return
	}
	text := []string{"Windows Recovery will copy the running system drive onto its physical NTFS volume at the next restart, keeping existing files in a \"Before permanent\" folder."}
	if sel.dataCount > 0 {
		text = append(text, "Empty physical disk(s) "+joinInts(sel.nums, ", ")+" will be initialized, formatted NTFS, and given the data virtual disks' files and drive letters right now (existing data virtual disk files stay untouched).")
	}
	cfmAsk(w.b.f.ctx, "Prepare "+st.Computer+" to make it permanent?", text, "Prepare permanent move", func() {
		w.say("", false)
		w.start.Disabled = true
		confirm := w.tick.Value()
		if ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt" {
			confirm = st.Computer
		}
		maps := append([]map[string]any{}, sel.mappings...)
		nums := append([]int{}, sel.nums...)
		w.b.post(map[string]any{"action": "prepare-permanent", "confirm": confirm, "mappings": maps, "confirmDisks": nums}, func(err error) {
			if err != nil {
				w.say(err.Error(), true)
				w.sync()
				w.b.f.relayout()
				return
			}
			w.dlg.Close()
			w.b.load()
		})
	})
}
