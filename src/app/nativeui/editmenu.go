package nativeui

// The controls that open a menu on a right-click, or close a tab on a
// middle click.

func (l *List) TakesOtherButtons() bool      { return true }
func (t *Tree) TakesOtherButtons() bool      { return true }
func (t *Table) TakesOtherButtons() bool     { return true }
func (t *MiniTable) TakesOtherButtons() bool { return true }
func (t *TabStrip) TakesOtherButtons() bool  { return true }
func (f *TextField) TakesOtherButtons() bool { return true }
func (a *TextArea) TakesOtherButtons() bool  { return true }

// editState is what a text box's right-click menu can do now.
type editState struct {
	undo, redo, sel, text bool
	readOnly, secret      bool
}

// openEditMenu is the menu Windows shows on a right-click in a text box,
// which the page leaves to the browser (allowBrowserMenu). press does the
// shortcut's work with the text that was selected.
func openEditMenu(x *Ctx, at Point, st editState, press func(k Key, mods Mods)) {
	item := func(text, icon, hint string, on bool, k Key) MenuItem {
		return MenuItem{Text: text, Icon: icon, Hint: hint, Disabled: !on, Action: func() { press(k, ModCtrl) }}
	}
	paste := false
	if x.Host != nil && !st.readOnly {
		_, paste = x.Host.ClipboardText()
	}
	var items []MenuItem
	if !st.readOnly {
		items = append(items, item("Undo", "undo", "Ctrl+Z", st.undo, KeyZ), item("Redo", "redo", "Ctrl+Y", st.redo, KeyY), MenuItem{Divider: true},
			item("Cut", "cut", "Ctrl+X", st.sel && !st.secret, KeyX))
	}
	items = append(items, item("Copy", "copy", "Ctrl+C", st.sel && !st.secret, KeyC))
	if !st.readOnly {
		items = append(items, item("Paste", "paste", "Ctrl+V", paste, KeyV))
	}
	items = append(items, MenuItem{Divider: true}, item("Select all", "select", "Ctrl+A", st.text, KeyA))
	OpenRowMenu(x, at, items, nil)
}

// editMenu is the box's menu. A click outside the selection moves the
// caret there first.
func (f *TextField) editMenu(x *Ctx, at Point) {
	i := f.indexAt(x, at.X)
	if lo, hi := f.sel(); lo == hi || i < lo || i > hi {
		f.caret, f.anchor = i, i
	}
	caret, anchor := f.caret, f.anchor
	st := editState{len(f.undo) > 0, len(f.redo) > 0, caret != anchor, len(f.runes) > 0, f.ReadOnly, f.Password}
	openEditMenu(x, at, st, func(k Key, mods Mods) {
		x.Focus(f)
		f.caret, f.anchor = clampInt(caret, 0, len(f.runes)), clampInt(anchor, 0, len(f.runes))
		f.key(x, &Event{Kind: KeyDown, Key: k, Mods: mods})
		x.Invalidate()
	})
}

func (a *TextArea) editMenu(x *Ctx, at Point) {
	i := a.indexAt(x, at)
	if lo, hi := a.sel(); lo == hi || i < lo || i > hi {
		a.caret, a.anchor = i, i
	}
	caret, anchor := a.caret, a.anchor
	st := editState{len(a.undo) > 0, len(a.redo) > 0, caret != anchor, len(a.runes) > 0, a.ReadOnly, false}
	openEditMenu(x, at, st, func(k Key, mods Mods) {
		x.Focus(a)
		a.caret, a.anchor = clampInt(caret, 0, len(a.runes)), clampInt(anchor, 0, len(a.runes))
		a.key(x, &Event{Kind: KeyDown, Key: k, Mods: mods}, false)
		x.Invalidate()
	})
}
