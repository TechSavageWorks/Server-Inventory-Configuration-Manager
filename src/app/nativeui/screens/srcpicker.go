package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The source picker (the page's srcPicker, rule 197): where the VMs come
// from, chosen inside the screen that needs them. The list is the open
// Discovery connections from GET /api/state, then the saved reads and
// recorded hosts of GET /api/vmware/sources; choosing one shows it
// (/api/vmware/switch), opens its saved read (/api/vmware/open-inventory)
// or asks for its sign-in in the picker itself, as Read again and Connect
// to another host or vCenter do. With nothing to choose the sign-in shows
// by itself.

// SourceEntry is one entry of GET /api/vmware/sources (vmSourceEntry).
type SourceEntry struct {
	Key        string `json:"key"`
	Server     string `json:"server"`
	Kind       string `json:"kind"`
	ServerType string `json:"serverType"`
	Open       bool   `json:"open"`
	Active     bool   `json:"active"`
	SignedIn   bool   `json:"signedIn"`
	Account    string `json:"account"`
	VMs        int    `json:"vms"`
	Hosts      int    `json:"hosts"`
	ReadAt     string `json:"readAt"`
	Saved      bool   `json:"saved"`
	Folder     string `json:"folder"`
	SavedAt    string `json:"savedAt"`
	Recorded   int    `json:"recorded"`
	Removed    int    `json:"removed"`
}

func srcKeyOf(kind, server string) string {
	if kind == "" {
		kind = "vsphere"
	}
	return kind + ":" + strings.ToLower(server)
}

// SourceEntries is srcEntries: the open connections first, then the rest
// of the saved list, limited to kinds when given.
func SourceEntries(st SignInState, list []SourceEntry, kinds []string) []SourceEntry {
	seen := map[string]int{}
	var out []SourceEntry
	for _, c := range st.VMware.Connections {
		if c.Server == "" {
			continue
		}
		e := SourceEntry{Key: srcKeyOf(c.Kind, c.Server), Server: c.Server, Kind: c.Kind, ServerType: c.ServerType, Open: true, Active: c.Active, SignedIn: c.SignedIn, Account: c.Account, VMs: c.VMs, Hosts: c.Hosts, ReadAt: c.ReadAt}
		seen[e.Key] = len(out)
		out = append(out, e)
	}
	for _, e := range list {
		k := srcKeyOf(e.Kind, e.Server)
		if i, ok := seen[k]; ok {
			out[i].Saved, out[i].Folder, out[i].Recorded, out[i].Removed = e.Saved, e.Folder, e.Recorded, e.Removed
			continue
		}
		seen[k] = len(out)
		e.Key, e.Open, e.Active = k, false, false
		out = append(out, e)
	}
	if len(kinds) > 0 {
		var keep []SourceEntry
		for _, e := range out {
			if contains(kinds, e.Kind) {
				keep = append(keep, e)
			}
		}
		out = keep
	}
	return out
}

// SourceKindName is srcKindName.
func SourceKindName(e SourceEntry) string {
	switch {
	case e.Kind == "kvm":
		if e.ServerType != "" {
			return e.ServerType
		}
		return "KVM"
	case e.Kind == "hyperv":
		return "Hyper-V"
	case strings.Contains(e.ServerType, "ESX"):
		return "ESXi"
	}
	return "vCenter"
}

// sourceLine is srcLine.
func sourceLine(e SourceEntry, when func(string) string) string {
	var bits []string
	switch {
	case e.Open:
		if e.Active {
			bits = append(bits, "shown now")
		} else {
			bits = append(bits, "open in Discovery")
		}
		if e.Kind == "vsphere" {
			if e.SignedIn {
				bits = append(bits, "signed in")
			} else {
				bits = append(bits, "not signed in")
			}
		}
	case e.Saved:
		b := "saved read"
		if e.SavedAt != "" {
			b += " of " + when(e.SavedAt)
		}
		bits = append(bits, b)
	default:
		b := plural(e.Recorded, "recorded host")
		if e.Removed > 0 {
			b += fmt.Sprintf(" (%d removed)", e.Removed)
		}
		bits = append(bits, b)
	}
	if e.VMs > 0 {
		bits = append(bits, plural(e.VMs, "VM"))
	}
	return strings.Join(bits, " · ")
}

// sourceActionText is srcActionText: what choosing e does.
func sourceActionText(e *SourceEntry) string {
	switch {
	case e == nil:
		return ""
	case e.Active:
		if e.Kind == "vsphere" && !e.SignedIn {
			return "Its read is open. Sign in below to copy from it."
		}
		return ""
	case e.Open:
		return "Shows its Discovery tab. Nothing is read again."
	case e.Saved:
		if e.Kind == "vsphere" {
			return "Opens its saved read; copying needs its sign-in, asked for next."
		}
		return "Opens its saved read."
	}
	return "No saved read on this computer. Sign in to read it."
}

// vmReadActions are the VMware steps that only read (vmReadActions).
var vmReadActions = map[string]bool{"connect": true, "hyperv": true, "open": true, "kvmread": true, "inventory": true}

// SourcePicker is the picker.
type SourcePicker struct {
	ui.Box
	api   API
	post  func(func())
	label string
	why   string
	kinds []string
	now   func() time.Time
	// Changed runs when the source shown changed or was read again, so the
	// screen reads its VMs again.
	Changed func()
	// Relayout lays the window out again.
	Relayout func()
	// Live says, on the UI thread, whether the picker still shows; reads
	// stop once it doesn't.
	Live func() bool

	st       SignInState
	list     []SourceEntry
	read     bool
	serial   int64
	sig      string
	switched bool
	msg      string
	msgErr   bool
	stop     chan struct{}
	// addBelow gives "Connect to another host or vCenter…" its own line, as
	// it always has in the plan form.
	addBelow bool
	mu       sync.Mutex
	lastSig  string
	// shown is the open inventory's server while the state names no
	// connection (inventoryConn).
	shown *VMConn

	// signIn is the sign-in form (srcConnectPanel), shown while connect is
	// set; from says a read was started here, so its failure and the
	// certificate it met show here.
	signIn  *SignInWindow
	connect bool
	from    bool
	filled  bool // the last server read was filled in

	sel    *ui.Select
	again  *ui.Button
	add    *ui.Button
	info   *ui.Label
	status *ui.Label
}

// NewSourcePicker makes the picker and starts reading; Stop ends that.
func NewSourcePicker(api API, post func(func()), label, why string, kinds []string) *SourcePicker {
	if post == nil {
		post = func(f func()) { f() }
	}
	p := &SourcePicker{api: api, post: post, label: label, why: why, kinds: kinds, now: time.Now, stop: make(chan struct{})}
	p.Axis, p.Gap = ui.AxisColumn, 6
	p.signIn = &SignInWindow{in: p, kind: "vsphere", current: true, remember: true, chooseKind: len(kinds) != 1}
	if len(kinds) == 1 {
		p.signIn.kind = kinds[0]
	}
	p.build()
	p.poll(true)
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-t.C:
				p.poll(false)
			}
		}
	}()
	return p
}

// Stop ends the picker's reads (the form closed).
func (p *SourcePicker) Stop() {
	select {
	case <-p.stop:
	default:
		close(p.stop)
	}
}

// Stopped says whether its reads have ended.
func (p *SourcePicker) Stopped() bool {
	select {
	case <-p.stop:
		return true
	default:
		return false
	}
}

func (p *SourcePicker) relayout() {
	if p.Relayout != nil {
		p.Relayout()
	}
}

// poll reads the state; the sources list is asked for again when a read
// ended or the connections changed (srcWatch).
func (p *SourcePicker) poll(first bool) {
	api := p.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var st SignInState
		err := api.Get(ctx, "/api/state", &st)
		v := st.VMware
		run := ""
		if v.Running {
			run = v.Action
		}
		sig := fmt.Sprint(run, "|", v.InventorySerial, "|", v.Status, "|", len(v.Connections))
		var list struct {
			Sources []SourceEntry `json:"sources"`
		}
		listErr := error(nil)
		var fallback *VMConn
		if first || sig != p.peekSig() {
			listErr = api.Get(ctx, "/api/vmware/sources", &list)
		}
		if err == nil && (first || sig != p.peekSig()) {
			fallback = inventoryConn(ctx, api, st)
		}
		p.post(func() {
			select {
			case <-p.stop:
				return
			default:
			}
			if p.Live != nil && !p.Live() {
				p.Stop()
				return
			}
			if err != nil {
				return
			}
			p.watch(st.VMware)
			if !p.read && st.LocalNote() != "" {
				p.signIn.current = false
			}
			changed := p.read && (st.VMware.InventorySerial != p.serial)
			p.st, p.read, p.serial = st, true, st.VMware.InventorySerial
			if first || sig != p.sig {
				if listErr == nil {
					p.list = list.Sources
				}
				p.shown = fallback
				p.sig = sig
				p.mu.Lock()
				p.lastSig = sig
				p.mu.Unlock()
			}
			if len(p.st.VMware.Connections) == 0 && p.shown != nil {
				p.st.VMware.Connections = []VMConn{*p.shown}
			}
			p.build()
			if changed && p.Changed != nil {
				p.Changed()
			}
			p.relayout()
		})
	}()
}

// inventoryConn is vmConnList's fallback: without a connection the server
// whose inventory is open counts as the one shown.
func inventoryConn(ctx context.Context, api API, st SignInState) *VMConn {
	for _, c := range st.VMware.Connections {
		if c.Server != "" {
			return nil
		}
	}
	var r struct {
		Inventory *struct {
			Server     string            `json:"server"`
			ServerType string            `json:"serverType"`
			VMs        []json.RawMessage `json:"vms"`
			Hosts      []json.RawMessage `json:"hosts"`
		} `json:"inventory"`
	}
	if api.Get(ctx, "/api/vmware/inventory", &r) != nil || r.Inventory == nil || r.Inventory.Server == "" {
		return nil
	}
	i := r.Inventory
	c := &VMConn{Server: i.Server, Kind: "vsphere", ServerType: i.ServerType, Active: true, VMs: len(i.VMs), Hosts: len(i.Hosts)}
	if i.ServerType == "Hyper-V host" {
		c.Kind = "hyperv"
	}
	return c
}

// watch is srcWatch for a read that ended: the password is dropped, and
// the sign-in closes when it worked.
func (p *SourcePicker) watch(v VMwareNow) {
	was := p.st.VMware
	if !p.read || v.Running || !was.Running || v.Certificate != nil {
		return
	}
	p.signIn.pass, p.signIn.form = "", nil
	if v.Status != "connectfailed" && (was.Action == "connect" || was.Action == "hyperv") {
		p.connect, p.from = false, false
	}
}

// send posts a read the sign-in started.
func (p *SourcePicker) send(path string, body map[string]any, after func()) {
	p.from = true
	api := p.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		err := api.Post(ctx, path, body, nil)
		p.post(func() {
			if after != nil {
				after()
			}
			if err != nil {
				p.signIn.pass = ""
				p.say(err.Error(), true)
				return
			}
			v := &p.st.VMware
			v.Running, v.Action, v.Status, v.Message = true, "connect", "connecting", "Reading "+hbStr(body, "server")+"."
			if path != "/api/vmware/connect" {
				v.Action, v.Message = "hyperv", "Reading "+hbStr(body, "host")+"."
				p.connect = false
			}
			p.say("", false)
		})
	}()
}

// ask opens the sign-in in the picker, filled in.
func (p *SourcePicker) ask(server, kind string) {
	w := p.signIn
	p.connect, w.form = true, nil
	if server != "" {
		w.kind, w.host = "vsphere", server
		if kind == "hyperv" {
			w.kind = "hyperv"
		}
	}
}

func (p *SourcePicker) peekSig() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastSig
}

func (p *SourcePicker) when(t string) string {
	if t == "" {
		return ""
	}
	return FmtWhen(t, p.now(), false)
}

func (p *SourcePicker) say(text string, bad bool) {
	p.msg, p.msgErr = text, bad
	p.build()
	p.relayout()
}

func (p *SourcePicker) entries() ([]SourceEntry, *SourceEntry) {
	list := SourceEntries(p.st, p.list, p.kinds)
	var active *SourceEntry
	for i := range list {
		if list[i].Active {
			active = &list[i]
		}
	}
	return list, active
}

// build is srcDraw.
func (p *SourcePicker) build() {
	v := p.st.VMware
	list, active := p.entries()
	reading := v.Running && (v.Action == "connect" || v.Action == "hyperv" || v.Action == "open")
	busy := reading || p.switched || (v.Running && !vmReadActions[v.Action])
	var opts []ui.Option
	if active == nil {
		first := "Nothing read yet"
		if reading {
			first = "Reading…"
		}
		if len(list) > 0 {
			first = "Choose where the VMs are"
		}
		opts = append(opts, ui.Option{Value: "", Text: first})
	}
	groups := []struct {
		name string
		in   func(SourceEntry) bool
	}{
		{"Open now", func(e SourceEntry) bool { return e.Open }},
		{"Saved reads on this computer", func(e SourceEntry) bool { return !e.Open && e.Saved }},
		{"Recorded hosts (sign in to read)", func(e SourceEntry) bool { return !e.Open && !e.Saved }},
	}
	for _, g := range groups {
		for _, e := range list {
			if g.in(e) {
				opts = append(opts, ui.Option{Value: e.Key, Text: e.Server + " (" + SourceKindName(e) + ") · " + sourceLine(e, p.when), Group: g.name})
			}
		}
	}
	val := ""
	if active != nil {
		val = active.Key
	}
	p.sel = pageSelect(opts, val)
	p.sel.Label = p.label
	p.sel.Disabled = busy
	p.sel.Grow, p.sel.Shrink, p.sel.MaxW = 1, true, 640
	if busy {
		p.sel.Tooltip = "Another step is running. Choosing another waits until it ends."
		if reading {
			p.sel.Tooltip = "Reading. Choosing another waits until it ends."
		}
	}
	p.sel.OnChange = func(key string) {
		for i := range list {
			if list[i].Key == key {
				e := list[i]
				p.choose(&e)
				return
			}
		}
	}
	p.again = ui.SecondaryButton("Read again", "", func() {
		if active == nil {
			return
		}
		c := p.st.ConnFor(active.Server)
		if c == nil {
			c = &VMConn{Server: active.Server, Kind: active.Kind, ServerType: active.ServerType}
		}
		w := p.signIn
		w.server, w.form = active.Server, nil
		p.connect = !(kvmPlatforms[c.ServerType] != "" ||
			c.Kind == "hyperv" && (c.Account == "" || strings.EqualFold(c.Account, p.st.SignedInAccount)) ||
			c.Kind != "hyperv" && c.Account != "" && (c.SignedIn || p.st.RememberedFor(active.Server, c.Account)))
		w.readAgain(*c)
	})
	p.again.Disabled = active == nil || reading || busy
	switch {
	case active == nil:
		p.again.Tooltip = "Choose where the VMs are first"
	case reading:
		p.again.Tooltip = "Reading now"
	case busy:
		p.again.Tooltip = "Another step is running"
	default:
		p.again.Tooltip = "Reads " + active.Server + " again so the list shows its VMs as they are now"
		if active.ReadAt != "" {
			p.again.Tooltip += " (last read " + p.when(active.ReadAt) + ")"
		}
	}
	addText := "Connect to another host or vCenter…"
	if p.connect {
		addText = "Close"
	}
	p.add = ui.SecondaryButton(addText, "", func() {
		if p.connect = !p.connect; p.connect {
			p.ask("", "")
		}
		p.build()
		p.relayout()
	})
	p.add.Disabled = reading
	lab := inked(ui.Text(p.label, 12.5, ui.WeightBold, ui.ToneText), "#243249")
	// .src-row wraps: the list needs 320 px beside the others, else the last
	// button takes a line of its own.
	p.sel.MinW = 320
	row := ui.HBox(8, lab, p.sel, p.again, p.add)
	row.Align, row.Wrap = ui.AlignCenter, true
	if p.addBelow {
		row.Children = row.Children[:3]
		row = ui.VBox(8, row, ui.HBox(0, p.add, ui.Spacer()))
	}
	info := ""
	switch {
	case reading:
		info = v.Message
		if info == "" {
			info = "Reading…"
		}
	case active != nil:
		info = SourceKindName(*active) + " " + active.Server
		if active.ReadAt != "" {
			info += ", read " + p.when(active.ReadAt)
		}
		if active.VMs > 0 {
			info += ", " + plural(active.VMs, "VM")
		}
		info += ". " + sourceActionText(active)
	default:
		info = p.why
		if info == "" {
			info = "Choose where the VMs are, or connect to a host or vCenter."
		}
	}
	p.info = formHelp(strings.TrimSpace(info))
	msg, bad := p.msg, p.msgErr
	if p.from && v.Status == "connectfailed" && !v.Running {
		msg, bad = v.Message, true
	}
	p.status = ui.Text(msg, 12, ui.WeightNormal, ui.ToneMuted)
	p.status.Wrap, p.status.Hidden, p.status.Label = true, msg == "", "status"
	if bad {
		p.status.Tone = ui.ToneBad
	}
	p.Children = []ui.Widget{row, p.info}
	// With nothing open, the sign-in shows by itself.
	if p.read && (p.connect || len(list) == 0 && !reading || v.Certificate != nil && p.from) {
		w := p.signIn
		w.st, w.read = p.st, true
		if !p.filled && w.host == "" && w.user == "" && w.kind != "hyperv" && v.LastServer != "" && p.st.ConnFor(v.LastServer) == nil {
			w.host, w.user, w.form, p.filled = v.LastServer, v.LastUser, nil, true
		}
		p.Children = append(p.Children, &ruleLine{}, w.formNow())
	}
	p.Children = append(p.Children, p.status)
	if !p.read {
		p.info.Text = "Reading what this computer holds…"
	}
}

// choose is srcChoose.
func (p *SourcePicker) choose(e *SourceEntry) {
	p.msg, p.msgErr = "", false
	if e == nil || e.Active {
		p.build()
		return
	}
	api := p.api
	run := func(path string, body map[string]any, ok string) {
		p.switched = true
		p.build()
		p.relayout()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			err := api.Post(ctx, path, body, nil)
			p.post(func() {
				p.switched = false
				if err != nil {
					p.say(err.Error(), true)
					return
				}
				p.msg, p.msgErr = ok, false
				p.poll(true)
				if p.Changed != nil {
					p.Changed()
				}
			})
		}()
	}
	switch {
	case e.Open:
		run("/api/vmware/switch", map[string]any{"server": e.Server}, "Showing "+e.Server+".")
	case e.Saved && e.Folder != "":
		run("/api/vmware/open-inventory", map[string]any{"folder": e.Folder}, "Opened the saved read of "+e.Server+".")
	default:
		// Only recorded: sign in to read it, here.
		p.build()
		p.ask(e.Server, e.Kind)
		p.build()
		p.relayout()
	}
}
