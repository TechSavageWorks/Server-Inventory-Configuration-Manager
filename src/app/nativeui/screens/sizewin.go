package screens

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Size on Hyper-V (the page's #szDialog, sz*; movebatch_size.go): memory,
// dynamic memory and processors of the new VM only; empty keeps the
// old VM's sizes.

// VMSize is a new VM's size (mbSize).
type VMSize struct {
	MemoryMB int  `json:"memoryMB,omitempty"`
	CPUs     int  `json:"cpus,omitempty"`
	Dynamic  bool `json:"dynamic,omitempty"`
	MinMB    int  `json:"minMB,omitempty"`
	MaxMB    int  `json:"maxMB,omitempty"`
}

// SizeSource is what the old VM has.
type SizeSource struct {
	MemoryMB int `json:"memoryMB"`
	CPUs     int `json:"cpus"`
	// Dynamic and its range: the Dynamic Memory a Hyper-V VM has.
	Dynamic bool `json:"dynamic"`
	MinMB   int  `json:"minMB"`
	MaxMB   int  `json:"maxMB"`
}

// SizeOpen is szOpen's argument.
type SizeOpen struct {
	Plan, VM, Name, Server string
	Size                   *VMSize
	Source                 *SizeSource
	// OnSave gets the size (nil for the same as the old VM); without it the
	// size is saved to the plan with setSize.
	OnSave func(*VMSize)
	// Saved runs after setSize saved it.
	Saved func()
}

// sizeTextWas is szText for a VM that had Dynamic Memory: a size that turns
// it off says so.
func sizeTextWas(s *VMSize, wasDynamic bool) string {
	t := SizeText(s)
	if s != nil && s.MemoryMB > 0 && wasDynamic && !s.Dynamic {
		t = strings.Replace(t, " of memory", " of memory, fixed (dynamic memory is turned off)", 1)
	}
	return t
}

// chosenSizeText is szText without what the old VM had: fixed memory is
// called so.
func chosenSizeText(s *VMSize) string {
	t := SizeText(s)
	if s != nil && s.MemoryMB > 0 && !s.Dynamic {
		t = strings.Replace(t, " of memory", " of fixed memory", 1)
	}
	return t
}

// SizeText is szText for a VM without Dynamic Memory.
func SizeText(s *VMSize) string {
	if s == nil {
		return "the same as the old VM"
	}
	var b []string
	if s.MemoryMB > 0 {
		b = append(b, plGB(int64(s.MemoryMB))+" of memory")
	}
	if s.Dynamic {
		d := "dynamic memory"
		if s.MinMB > 0 || s.MaxMB > 0 {
			lo, hi := "default", "default"
			if s.MinMB > 0 {
				lo = plGB(int64(s.MinMB))
			}
			if s.MaxMB > 0 {
				hi = plGB(int64(s.MaxMB))
			}
			d += " (" + lo + " to " + hi + ")"
		}
		b = append(b, d)
	}
	if s.CPUs > 0 {
		b = append(b, plural(s.CPUs, "processor"))
	}
	if len(b) == 0 {
		return "the same as the old VM"
	}
	return strings.Join(b, ", ")
}

func szGB(mb int) string {
	return strconv.FormatFloat(math.Round(float64(mb)/1024*100)/100, 'f', -1, 64)
}

func szEmpty(s *VMSize) bool { return s == nil || (s.MemoryMB == 0 && s.CPUs == 0 && !s.Dynamic) }

// SizeWindow is the open window.
type SizeWindow struct {
	o                   SizeOpen
	api                 API
	post                func(func())
	dlg                 *ui.Dialog
	src                 *ui.Label
	mem, cpus, min, max *ui.TextField
	dyn                 *ui.Checkbox
	warn                *ui.Box
	why                 *ui.Label
	save                *ui.Button
	seq                 int
	timer               *time.Timer
	relayout            func()
}

// OpenSizeWindow is szOpen.
func OpenSizeWindow(x *ui.Ctx, api API, post func(func()), o SizeOpen) *SizeWindow {
	if x == nil {
		return nil
	}
	if post == nil {
		post = func(f func()) { f() }
	}
	if o.Name == "" {
		o.Name = "the VM"
	}
	w := &SizeWindow{o: o, api: api, post: post}
	w.relayout = func() {
		if x.UI != nil {
			x.UI.Layout()
		}
	}
	w.src = formHelp("Reading what the old VM " + o.Name + " has…")
	if o.Source != nil {
		w.src.Text = "The old VM has " + plGB(int64(o.Source.MemoryMB)) + " of memory and " + plural(o.Source.CPUs, "processor") + "."
	}
	field := func() *ui.TextField {
		f := formInput("", 0)
		f.Grow = 1
		f.OnChange = func(string) { w.check(false) }
		return f
	}
	w.mem, w.cpus, w.min, w.max = field(), field(), field(), field()
	w.dyn = ui.NewCheckbox("Dynamic memory: it starts with the memory above, Hyper-V takes it down to the minimum when it is idle and gives it up to the maximum when it is busy", false, func(on bool) {
		w.min.Disabled, w.max.Disabled = !on, !on
		w.check(false)
	})
	w.warn = ui.VBox(4)
	w.why = formHelp("")
	w.why.Tone = ui.ToneBad
	same := ui.SecondaryButton("Same as now", "", func() { w.fill(nil); w.check(true) })
	w.save = ui.PrimaryButton("Use this size", w.doSave)
	two := func(a, b ui.Widget) ui.Widget {
		r := ui.HBox(12, a, b)
		return r
	}
	mf, cf := formField("Memory (GB)", w.mem), formField("Processors", w.cpus)
	nf, xf := formField("Minimum (GB)", w.min), formField("Maximum (GB)", w.max)
	for _, f := range []ui.Widget{mf, cf, nf, xf} {
		if b, ok := f.(*ui.Box); ok {
			b.Grow = 1
		}
	}
	body := ui.VBox(10, w.src, two(mf, cf), w.dyn, two(nf, xf),
		formHelp("Only the new Hyper-V VM gets this size, for its test and its cutover. The old VM is not changed."),
		w.warn, ui.HBox(8, ui.Spacer(), same, w.save), w.why)
	w.dlg = ui.NewDialog("Size of "+o.Name+" on Hyper-V", body)
	w.dlg.Width = 560
	w.dlg.UseCloseText("Close")
	w.fill(o.Size)
	w.dlg.Show(x)
	x.Focus(w.mem)
	w.check(true)
	return w
}

// fill is szFill.
func (w *SizeWindow) fill(s *VMSize) {
	gb := func(mb int, def string) string {
		if mb > 0 {
			return szGB(mb)
		}
		return def
	}
	srcMem, srcCPU := "", ""
	if w.o.Source != nil {
		srcMem, srcCPU = szGB(w.o.Source.MemoryMB), strconv.Itoa(w.o.Source.CPUs)
	}
	if s == nil {
		s = &VMSize{}
	}
	// A size that says nothing about memory keeps the old VM's own, so a
	// Hyper-V VM keeps its Dynamic Memory (rule 629).
	if o := w.o.Source; o != nil && o.Dynamic && s.MemoryMB == 0 && !s.Dynamic {
		s = &VMSize{MemoryMB: o.MemoryMB, CPUs: s.CPUs, Dynamic: true, MinMB: o.MinMB, MaxMB: o.MaxMB}
	}
	w.mem.SetValue(gb(s.MemoryMB, srcMem))
	if s.CPUs > 0 {
		w.cpus.SetValue(strconv.Itoa(s.CPUs))
	} else {
		w.cpus.SetValue(srcCPU)
	}
	w.dyn.Checked = s.Dynamic
	w.min.SetValue(gb(s.MinMB, ""))
	w.max.SetValue(gb(s.MaxMB, ""))
	w.min.Disabled, w.max.Disabled = !s.Dynamic, !s.Dynamic
}

// read is szRead.
func (w *SizeWindow) read() (*VMSize, string) {
	num := func(s string) (float64, bool) {
		f, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
		return f, err == nil
	}
	out := &VMSize{Dynamic: w.dyn.Checked}
	if strings.TrimSpace(w.mem.Value) != "" {
		gb, ok := num(w.mem.Value)
		if !ok || gb <= 0 {
			return nil, "Type the memory in GB, such as 8 or 12.5."
		}
		out.MemoryMB = int(math.Round(gb * 1024))
	}
	if out.Dynamic {
		for _, l := range []struct {
			f    *ui.TextField
			dst  *int
			name string
		}{{w.min, &out.MinMB, "minimum"}, {w.max, &out.MaxMB, "maximum"}} {
			raw := strings.TrimSpace(l.f.Value)
			if raw == "" {
				continue
			}
			g, ok := num(raw)
			if !ok || g <= 0 {
				return nil, "Type the " + l.name + " memory in GB, such as 4 or 16, or leave it empty for the suggested amount."
			}
			*l.dst = int(math.Round(g * 1024))
		}
	}
	if strings.TrimSpace(w.cpus.Value) != "" {
		c, err := strconv.Atoi(strings.TrimSpace(w.cpus.Value))
		if err != nil || c < 1 || c > 240 {
			return nil, "Type a whole number of processors from 1 to 240."
		}
		out.CPUs = c
	}
	if o := w.o.Source; o != nil {
		// A box that still shows the old amount means exactly that amount, not
		// the rounded one (rule 635).
		for _, x := range []struct {
			mb  *int
			own int
		}{{&out.MemoryMB, o.MemoryMB}, {&out.MinMB, o.MinMB}, {&out.MaxMB, o.MaxMB}} {
			if *x.mb != 0 && szGB(*x.mb) == szGB(x.own) {
				*x.mb = x.own
			}
		}
		if o.memAsBefore(out) {
			out.MemoryMB = 0
			if o.Dynamic {
				out.Dynamic, out.MinMB, out.MaxMB = false, 0, 0
			}
		} else if o.Dynamic && out.MemoryMB == 0 {
			out.MemoryMB = o.MemoryMB
		}
		if out.CPUs == o.CPUs {
			out.CPUs = 0
		}
	}
	if bad := szLimit(out, w.o.Source); bad != "" {
		return nil, bad
	}
	return out, ""
}

// memAsBefore reports that x has the old VM's memory (szMemAsBefore), compared
// as shown: a box rounds to 0.01 GB.
func (o *SizeSource) memAsBefore(x *VMSize) bool {
	near := func(mb, own int) bool { return mb != 0 && szGB(mb) == szGB(own) }
	return (x.MemoryMB == 0 || near(x.MemoryMB, o.MemoryMB)) &&
		(!o.Dynamic || x.Dynamic && near(x.MinMB, o.MinMB) && near(x.MaxMB, o.MaxMB))
}

// szLimit is szLimit: the limits of mbCheckSize, said while typing (rule 622).
func szLimit(x *VMSize, src *SizeSource) string {
	off := func(mb int) bool { return mb != 0 && (mb < 512 || mb > 12582912) }
	mem := x.MemoryMB
	if mem == 0 && src != nil {
		mem = src.MemoryMB
	}
	switch {
	case off(x.MemoryMB):
		return "Give the VM between 0.5 GB and 12,288 GB of memory."
	case off(x.MinMB) || off(x.MaxMB):
		return "Give the minimum and the maximum between 0.5 GB and 12,288 GB."
	case mem > 0 && x.MinMB > mem:
		return "The minimum memory is above the memory it starts with. Make it the same or less."
	case mem > 0 && x.MaxMB > 0 && x.MaxMB < mem:
		return "The maximum memory is below the memory it starts with. Make it the same or more."
	case x.MaxMB > 0 && x.MinMB > x.MaxMB:
		return "The minimum memory is above the maximum."
	}
	return ""
}

// check is szCheck: the size is checked by the plan's sizeInfo after a
// short pause.
func (w *SizeWindow) check(now bool) {
	if w.timer != nil {
		w.timer.Stop()
	}
	size, bad := w.read()
	// What it says about the size is about the last one that was allowed, so
	// it hides, in its place, while a value is refused.
	for _, c := range w.warn.Children {
		if l, ok := c.(*ui.Label); ok {
			l.ColorFn = nil
			if bad != "" {
				l.ColorFn = func(*ui.Ctx) ui.Color { return ui.Transparent }
			}
		}
	}
	if bad != "" {
		w.why.Text, w.save.Disabled = bad, true
		w.relayout()
		return
	}
	w.why.Text, w.save.Disabled = "", false
	w.seq++
	seq := w.seq
	d := 250 * time.Millisecond
	if now {
		d = 0
	}
	ask := func() {
		var body = map[string]any{"action": "sizeInfo", "id": w.o.Plan, "server": w.o.Server, "vmIds": []string{w.o.VM}, "size": nil}
		if !szEmpty(size) {
			body["size"] = size
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			Source   *SizeSource `json:"source"`
			Text     string      `json:"text"`
			Warnings []string    `json:"warnings"`
			Dynamic  *struct {
				MinMB int `json:"minMB"`
				MaxMB int `json:"maxMB"`
			} `json:"dynamic"`
		}
		err := w.api.Post(ctx, "/api/plans", body, &out)
		w.post(func() {
			if seq != w.seq {
				return
			}
			if err != nil {
				w.why.Text = err.Error()
				w.relayout()
				return
			}
			first := w.o.Source == nil
			if out.Source != nil {
				w.o.Source = out.Source
				w.src.Text = fmt.Sprintf("Now: %s of memory and %s. On Hyper-V: %s.", plGB(int64(out.Source.MemoryMB)), plural(out.Source.CPUs, "processor"), out.Text)
			}
			if first && w.o.Source != nil && w.o.Source.Dynamic && size.MemoryMB == 0 && !size.Dynamic {
				w.fill(size)
			}
			if first && w.o.Source != nil {
				// A size saved for one of the two leaves the other empty until
				// now (rule 615).
				if strings.TrimSpace(w.mem.Value) == "" {
					w.mem.SetValue(szGB(w.o.Source.MemoryMB))
				}
				if strings.TrimSpace(w.cpus.Value) == "" {
					w.cpus.SetValue(strconv.Itoa(w.o.Source.CPUs))
				}
			}
			if out.Dynamic != nil {
				if out.Dynamic.MinMB > 0 {
					w.min.Placeholder = szGB(out.Dynamic.MinMB) + " (suggested)"
				}
				if out.Dynamic.MaxMB > 0 {
					w.max.Placeholder = szGB(out.Dynamic.MaxMB) + " (suggested)"
				}
			}
			w.warn.Children = nil
			if len(out.Warnings) == 0 {
				t := "Nothing to watch for at this size."
				if szEmpty(size) {
					t = "The new VM gets the same size as the old one."
				}
				l := formHelp(t)
				l.Tone = ui.ToneGood
				w.warn.Children = append(w.warn.Children, l)
			}
			for _, t := range out.Warnings {
				l := formHelp("• " + t)
				l.Tone = ui.ToneWarn
				w.warn.Children = append(w.warn.Children, l)
			}
			w.relayout()
		})
	}
	if now {
		go ask()
		return
	}
	w.timer = time.AfterFunc(d, ask)
}

// doSave is szSave.
func (w *SizeWindow) doSave() {
	size, bad := w.read()
	if bad != "" {
		w.why.Text = bad
		w.relayout()
		return
	}
	var keep *VMSize
	if !szEmpty(size) {
		keep = size
	}
	if w.o.OnSave != nil {
		w.o.OnSave(keep)
		w.dlg.Close()
		return
	}
	w.save.Disabled = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := w.api.Post(ctx, "/api/plans", map[string]any{"action": "setSize", "id": w.o.Plan, "vmIds": []string{w.o.VM}, "size": keep}, nil)
		w.post(func() {
			w.save.Disabled = false
			if err != nil {
				w.why.Text = err.Error()
				w.relayout()
				return
			}
			w.dlg.Close()
			if w.o.Saved != nil {
				w.o.Saved()
			}
		})
	}()
}
