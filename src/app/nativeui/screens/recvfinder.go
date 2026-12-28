package screens

import (
	"context"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A receiver's connection details as the page's vmFinder, vmAcceptReceiverPaste
// and vmPickReachable fill them: Find receivers on this network or one
// computer on another subnet, Use this receiver, Ask to pair (the receiver
// allows the request on its Receive panel and the pairing code fills in),
// and a paste of the copied connection details fills every field at once.

// RecvFields are the address, thumbprint and pairing code inputs, with the
// other addresses the receiver answers on (vmSetAlternates).
type RecvFields struct {
	Address, Thumb, Code *ui.TextField
	Alt                  []string
	// Changed runs after any field changes: typed, pasted, found or paired.
	Changed func()
}

// NewRecvFields makes the three inputs (the code is a password field).
func NewRecvFields() *RecvFields {
	f := &RecvFields{}
	f.Address = ui.NewTextField("Paste copied connection details, or type 192.0.2.50:44380", nil)
	f.Thumb = ui.NewTextField("64-character SHA-256 thumbprint", nil)
	f.Code = ui.NewTextField("20-character pairing code", nil)
	f.Code.Password = true
	for _, t := range []*ui.TextField{f.Address, f.Thumb, f.Code} {
		t.Height = 28
		t.OnChange = func(string) { f.changed() }
	}
	return f
}

func (f *RecvFields) changed() {
	if f.Changed != nil {
		f.Changed()
	}
}

// Fill sets the given fields (vmFinderFill) and reports the change once.
func (f *RecvFields) Fill(address, thumb, code *string) {
	set := func(t *ui.TextField, v *string) {
		if v != nil {
			cb := t.OnChange
			t.OnChange = nil
			t.SetValue(*v)
			t.OnChange = cb
		}
	}
	set(f.Address, address)
	set(f.Thumb, thumb)
	set(f.Code, code)
	f.changed()
}

// Values are the trimmed address, the thumbprint's hex digits and the code.
func (f *RecvFields) Values() (string, string, string) {
	return strings.TrimSpace(f.Address.Value), thumbHex(f.Thumb.Value), strings.TrimSpace(f.Code.Value)
}

// SetAlternates is vmSetAlternates: loopback addresses are never kept.
func (f *RecvFields) SetAlternates(list []string) {
	f.Alt = nil
	seen := map[string]bool{}
	for _, a := range list {
		k := strings.ToLower(strings.TrimSpace(a))
		if k == "" || loopbackAddr(a) || seen[k] {
			continue
		}
		seen[k] = true
		f.Alt = append(f.Alt, strings.TrimSpace(a))
	}
}

// Alternates is vmAlternatesOf: the other addresses, never the typed one.
func (f *RecvFields) Alternates() []string {
	cur := strings.ToLower(strings.TrimSpace(f.Address.Value))
	var out []string
	for _, a := range f.Alt {
		if strings.ToLower(a) != cur {
			out = append(out, a)
		}
	}
	return out
}

// thumbHex is vmThumbHex: only the hexadecimal digits.
func thumbHex(v string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'A' && r <= 'F' || r >= 'a' && r <= 'f' {
			return r
		}
		return -1
	}, v)
}

var codeJunk = regexp.MustCompile(`[^0-9A-Za-z]`)

// receiverReady is vmReceiverReady.
func receiverReady(address, thumb, code string) bool {
	return strings.TrimSpace(address) != "" && len(thumbHex(thumb)) == 64 && len(codeJunk.ReplaceAllString(code, "")) == 20
}

var (
	rdAddr   = regexp.MustCompile(`(?i)Receiver\s*:\s*([^\s,]+)`)
	rdOthers = regexp.MustCompile(`(?i)Other addresses\s*:\s*([^\r\n]+)`)
	rdThumb  = regexp.MustCompile(`\b([0-9A-Fa-f]{2}(?::?[0-9A-Fa-f]{2}){31})\b`)
	rdCode   = regexp.MustCompile(`\b([A-Za-z0-9]{5}(?:-[A-Za-z0-9]{5}){3})\b`)
	rdSplit  = regexp.MustCompile(`[\s,]+`)
)

// RecvDetails is vmParseReceiverDetails' answer.
type RecvDetails struct {
	Address, Thumbprint, Code string
	Others                    []string
}

// count is how many of the three details the text held.
func (d RecvDetails) count() int {
	n := 0
	for _, v := range []string{d.Address, d.Thumbprint, d.Code} {
		if v != "" {
			n++
		}
	}
	return n
}

// ParseRecvDetails is vmParseReceiverDetails: the receiver's copied
// connection details (Receiver:, Other addresses:, thumbprint and code).
func ParseRecvDetails(text string) RecvDetails {
	var d RecvDetails
	if m := rdAddr.FindStringSubmatch(text); m != nil {
		d.Address = m[1]
	}
	if m := rdOthers.FindStringSubmatch(text); m != nil {
		for _, a := range rdSplit.Split(m[1], -1) {
			if a != "" && len(d.Others) < 7 {
				d.Others = append(d.Others, a)
			}
		}
	}
	if m := rdThumb.FindStringSubmatch(text); m != nil {
		d.Thumbprint = m[1]
	}
	if m := rdCode.FindStringSubmatch(text); m != nil {
		d.Code = m[1]
	}
	return d
}

// recvHost is vmReceiverHostOf.
func recvHost(address string) string {
	a := strings.TrimSpace(address)
	if strings.HasPrefix(a, "[") {
		if i := strings.Index(a, "]"); i > 0 {
			return strings.ToLower(a[1:i])
		}
	}
	if p := strings.Split(a, ":"); len(p) == 2 {
		return strings.ToLower(p[0])
	}
	return strings.ToLower(a)
}

// AcceptPaste is vmAcceptReceiverPaste: a paste with two or more of the
// details fills every field instead of landing in one, and when the
// receiver listed several addresses the first one that answers here wins.
func (f *RecvFields) AcceptPaste(api API, post func(func())) {
	hook := func(text string) bool {
		d := ParseRecvDetails(text)
		if d.count() < 2 {
			return false
		}
		var cands []string
		if d.Address != "" {
			cands = append([]string{d.Address}, d.Others...)
		}
		cur := strings.TrimSpace(f.Address.Value)
		addr := d.Address
		if cur != "" {
			for _, c := range cands {
				if recvHost(c) == recvHost(cur) {
					addr = ""
					break
				}
			}
		}
		if len(cands) > 0 {
			f.SetAlternates(append(cands, f.Alt...))
		}
		var a, t, c *string
		if addr != "" {
			a = &addr
		}
		if d.Thumbprint != "" {
			t = &d.Thumbprint
		}
		if d.Code != "" {
			c = &d.Code
		}
		f.Fill(a, t, c)
		if addr != "" && len(d.Others) > 0 && api != nil {
			f.pickReachable(api, post, cands)
		}
		return true
	}
	f.Address.OnPaste, f.Thumb.OnPaste, f.Code.OnPaste = hook, hook, hook
}

// pickReachable is vmPickReachable.
func (f *RecvFields) pickReachable(api API, post func(func()), cands []string) {
	asked := strings.TrimSpace(f.Address.Value)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Reachable []string `json:"reachable"`
		}
		if api.Post(ctx, "/api/receivers/reach", map[string]any{"addresses": cands}, &out) != nil {
			return
		}
		post(func() {
			if strings.TrimSpace(f.Address.Value) != asked || len(out.Reachable) == 0 || out.Reachable[0] == asked {
				return
			}
			a := out.Reachable[0]
			f.Fill(&a, nil, nil)
		})
	}()
}

// finderPair is the Ask to pair request (st.pair).
type finderPair struct {
	address, thumb, fingerprint, name string
	pairing, asking                   bool
	id, check, state, err             string
	started                           time.Time
}

// ReceiverFinder is vmFinder.
type ReceiverFinder struct {
	api      API
	post     func(func())
	relayout func()
	fields   *RecvFields
	// DisksOnly keeps receivers that write disks or a folder (options.disks).
	DisksOnly bool
	// Style, when set, runs over the finder's parts after each redraw
	// (Move VMs scales their text with the window).
	Style func(ui.Widget)
	// Now is the clock (tests).
	Now func() time.Time

	host   *ui.TextField
	busy   bool
	status string
	bad    bool
	found  []Receiver
	chosen string
	pair   *finderPair
	box    *ui.Box
}

// NewReceiverFinder makes the finder for fields.
func NewReceiverFinder(api API, post func(func()), relayout func(), fields *RecvFields) *ReceiverFinder {
	f := &ReceiverFinder{api: api, post: post, relayout: relayout, fields: fields, Now: time.Now}
	f.host = ui.NewTextField("Another subnet: one computer name or IP", nil)
	f.host.Height, f.host.MaxW = 24, 300
	f.host.OnEnter = f.find
	f.box = ui.VBox(6)
	f.box.GapFn = func(x *ui.Ctx, _ ui.Widget) float64 { return 6 * x.Sp() }
	// .vm-finder: a dashed box of its own.
	f.box.StyleFn = func(x *ui.Ctx) ui.Style {
		sp := x.Sp()
		return ui.Style{BorderW: 1, Dashed: true, Radius: 8, Border: x.Theme.Themed(ui.Hex("#c9d6ea"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill),
			Padding: ui.Insets{Top: 1 + 7*sp, Right: 1 + 9*sp, Bottom: 1 + 7*sp, Left: 1 + 9*sp}}
	}
	return f
}

// Widget is the finder, drawn as it stands.
func (f *ReceiverFinder) Widget() *ui.Box {
	f.draw()
	return f.box
}

// Bare leaves the finder's own box out: it stands plain in its card.
func (f *ReceiverFinder) Bare() *ReceiverFinder {
	f.box.StyleFn = nil
	return f
}

func (f *ReceiverFinder) redraw() {
	f.draw()
	if f.relayout != nil {
		f.relayout()
	}
}

func (f *ReceiverFinder) find() {
	host := strings.TrimSpace(f.host.Value)
	f.busy, f.bad = true, false
	f.status = "Searching this network…"
	if host != "" {
		f.status = "Asking " + host + "…"
	}
	f.redraw()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Receivers []Receiver `json:"receivers"`
		}
		err := f.api.Post(ctx, "/api/receivers/find", map[string]any{"host": host}, &out)
		f.post(func() {
			f.busy = false
			if err != nil {
				f.status, f.bad = err.Error(), true
			} else {
				f.found = nil
				for _, a := range out.Receivers {
					if !f.DisksOnly || a.Disks > 0 || a.Folder {
						f.found = append(f.found, a)
					}
				}
				f.status, f.bad = "", false
				if len(f.found) == 0 {
					if host != "" {
						f.status = "No receiver answered on " + host + ". Check that its receiver is running and UDP port 44379 is open, or type the details."
					} else {
						f.status = "No receiver answered on this network. Receivers on another subnet: type one computer name or IP and search again, or type the details below."
					}
				}
			}
			f.redraw()
		})
	}()
}

func (f *ReceiverFinder) use(a Receiver) {
	addr := a.Address()
	f.chosen = addr
	f.pair = &finderPair{address: addr, thumb: a.Thumbprint, pairing: a.Pairing, fingerprint: a.Fingerprint, name: a.Name}
	if f.pair.name == "" {
		f.pair.name = "Receiver"
	}
	f.fields.SetAlternates(append(append([]string{}, a.Seen...), a.Addresses...))
	empty := ""
	f.fields.Fill(&addr, &a.Thumbprint, &empty)
	f.redraw()
}

func (f *ReceiverFinder) askPair() {
	p := f.pair
	if p == nil || p.asking {
		return
	}
	p.asking, p.err = true, ""
	f.redraw()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			ID    string `json:"id"`
			Check string `json:"check"`
		}
		err := f.api.Post(ctx, "/api/receivers/pair", map[string]any{"address": p.address, "thumbprint": p.thumb}, &out)
		f.post(func() {
			p.asking = false
			if err != nil {
				p.err = err.Error()
			} else {
				p.id, p.check, p.state, p.started = out.ID, out.Check, "pending", f.Now()
				f.poll(p)
			}
			f.redraw()
		})
	}()
}

// poll is vmFinderPoll: every 2 s until allowed, denied or 5 minutes.
func (f *ReceiverFinder) poll(p *finderPair) {
	if f.pair != p || p.id == "" || p.state != "pending" {
		return
	}
	if f.Now().Sub(p.started) > 5*time.Minute {
		p.state = "expired"
		f.redraw()
		return
	}
	go func() {
		time.Sleep(2 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			State string `json:"state"`
			Code  string `json:"code"`
		}
		err := f.api.Post(ctx, "/api/receivers/pair", map[string]any{"address": p.address, "thumbprint": p.thumb, "id": p.id}, &out)
		f.post(func() {
			if f.pair != p {
				return
			}
			switch {
			case err != nil:
				p.state, p.err = "expired", err.Error()
			case out.State == "allowed" && out.Code != "":
				p.state = "allowed"
				code := out.Code
				f.fields.Fill(nil, nil, &code)
			case out.State != "pending":
				p.state = out.State
			}
			f.redraw()
			if p.state == "pending" {
				f.poll(p)
			}
		})
	}()
}

// foundRow is .vm-found-item: a found receiver in a box of its own, with
// what to do with it at the right.
func foundRow(chosen bool, text ui.Widget, b *ui.Button) ui.Widget {
	r := ui.HBox(8, grow(text), b)
	r.Align = ui.AlignCenter
	r.StyleFn = func(x *ui.Ctx) ui.Style {
		line, w := ui.Hex("#dbe3ed"), 1.0
		if chosen {
			line, w = ui.Hex("#2563eb"), 2
		}
		sp := x.Sp()
		return ui.Style{BorderW: w, Radius: 7, Border: x.Theme.Themed(line, ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill),
			Padding: ui.Insets{Top: 1 + 6*sp, Right: 1 + 8*sp, Bottom: 1 + 6*sp, Left: 1 + 8*sp}}
	}
	return r
}

func (f *ReceiverFinder) draw() {
	find := ui.SecondaryButton("Find receivers", "", f.find)
	find.Disabled = f.busy
	row := ui.HBox(4.2, find, grow(f.host))
	row.Align = ui.AlignCenter
	kids := []ui.Widget{row}
	if f.status != "" {
		l := formHelp(f.status)
		if f.bad {
			l.Tone = ui.ToneBad
		}
		kids = append(kids, l)
	}
	for _, a := range f.found {
		a := a
		addr := a.Address()
		nm := a.Name
		if nm == "" {
			nm = "Receiver"
		}
		at := bodyText(addr, 12, ui.WeightNormal, "#52647c")
		at.Mono = true
		head := ui.HBox(3, bodyText(nm, 12, ui.WeightBold, "#334156"), at)
		text := ui.VBox(0, head, formHelp(a.What()+". Fingerprint "+a.Fingerprint))
		var b *ui.Button
		if f.chosen == addr {
			b = ui.SecondaryButton("Chosen", "", func() { f.use(a) })
		} else {
			b = ui.PrimaryButton("Use this receiver", func() { f.use(a) })
		}
		kids = append(kids, foundRow(f.chosen == addr, text, b))
	}
	if p := f.pair; p != nil {
		var pk []ui.Widget
		switch {
		case !p.pairing:
			pk = append(pk, wrapText(p.name+" runs from receiver media with no screen to allow requests on. Type the pairing code shown on its console, and check the console shows fingerprint "+p.fingerprint+"."))
		case p.id == "":
			ask := ui.SecondaryButton("Ask to pair", "", f.askPair)
			ask.Disabled = p.asking
			pk = append(pk, wrapText("Get the pairing code from "+p.name+" without typing it: ask to pair, then allow the request on its Receive panel. Or type the code shown there."), ui.HBox(0, ask, ui.Spacer()))
			if p.err != "" {
				e := formHelp(p.err)
				e.Tone = ui.ToneBad
				pk = append(pk, e)
			}
		case p.state == "pending":
			chk := bodyText(p.check, 18, ui.WeightBold, "#1b2942")
			chk.Mono, chk.Spacing = true, 1.2
			pk = append(pk, wrapText("Waiting for approval on "+p.name+". On its Receive panel, allow the request only if it shows this check number:"), chk,
				formHelp("A different number means the connection is not reaching that receiver: deny it there."))
		case p.state == "allowed":
			pk = append(pk, wrapText("Paired with "+p.name+". The pairing code is filled in."))
		default:
			t := "The request expired. Ask to pair again, or type the code."
			if p.state == "denied" {
				t = "The request was denied on " + p.name + "."
			}
			e := formHelp(t)
			e.Tone = ui.ToneBad
			again := ui.SecondaryButton("Ask to pair again", "", func() { p.id, p.state = "", ""; f.redraw() })
			pk = append(pk, e, ui.HBox(0, again, ui.Spacer()))
		}
		nb := &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 4.9, Right: 6.3, Bottom: 4.9, Left: 6.3}}
		nb.Children = []ui.Widget{ui.VBox(6, pk...)}
		kids = append(kids, nb)
	}
	f.box.Children = kids
	if f.Style != nil {
		f.Style(f.box)
	}
}

func wrapText(t string) *ui.Label {
	return formHelp(t)
}
