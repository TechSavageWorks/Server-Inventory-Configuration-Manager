//go:build windows

package win32

import (
	"hash/fnv"
	"math"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

// The window drawn by nativeui, as Windows' UI Automation sees it, which is
// how Narrator and other screen readers read a window: every AccNode is an
// element. Nothing here runs, and UIAutomationCore is not even loaded, until
// a program asks the window for its elements (WM_GETOBJECT).

const (
	wmGetObject     = 0x003D
	uiaRootObjectID = -25

	hrOK            uintptr = 0
	hrFail          uintptr = 0x80004005
	hrBadPointer    uintptr = 0x80004003
	hrNoInterface   uintptr = 0x80004002
	uiaNotEnabled   uintptr = 0x80040200
	uiaNotAvailable uintptr = 0x80040201

	uiaFocusEvent  = 20005
	uiaLiveEvent   = 20024
	uiaLayoutEvent = 20008

	propControlType = 30003
	propLocalType   = 30004
	propName        = 30005
	propHasFocus    = 30008
	propFocusable   = 30009
	propEnabled     = 30010
	propHelp        = 30013
	propControl     = 30016
	propContent     = 30017
	propPassword    = 30019
	propOffscreen   = 30022
	propFramework   = 30024
	propValue       = 30045
	propExpand      = 30070
	propSelected    = 30079
	propToggle      = 30086
	propLive        = 30135
	propPosition    = 30152
	propSetSize     = 30153
	propLevel       = 30154
	propDialog      = 30174
)

var (
	uiaDLL             = systemDLL("uiautomationcore.dll")
	pUiaReturn         = uiaDLL.NewProc("UiaReturnRawElementProvider")
	pUiaHost           = uiaDLL.NewProc("UiaHostProviderFromHwnd")
	pUiaRaise          = uiaDLL.NewProc("UiaRaiseAutomationEvent")
	pUiaRaiseProperty  = uiaDLL.NewProc("UiaRaiseAutomationPropertyChangedEvent")
	pUiaListening      = uiaDLL.NewProc("UiaClientsAreListening")
	oleautDLL          = systemDLL("oleaut32.dll")
	pSysAllocStringLen = oleautDLL.NewProc("SysAllocStringLen")
	pSafeArrayVector   = oleautDLL.NewProc("SafeArrayCreateVector")
	pSafeArrayPut      = oleautDLL.NewProc("SafeArrayPutElement")
	pGetFocus          = user32.NewProc("GetFocus")
	pSetFocus          = user32.NewProc("SetFocus")
	pCurrentThread     = systemDLL("kernel32.dll").NewProc("GetCurrentThreadId")
)

// The interfaces an element answers to.
const (
	faceSimple = iota
	faceFragment
	faceRoot
	faceInvoke
	faceToggle
	faceValue
	faceSelectItem
	faceSelection
	faceExpand
	faceCount
)

var accIIDs = [faceCount]syscall.GUID{
	{Data1: 0xd6dd68d1, Data2: 0x86fd, Data3: 0x4332, Data4: [8]byte{0x86, 0x66, 0x9a, 0xbe, 0xde, 0xa2, 0xd2, 0x4c}},
	{Data1: 0xf7063da8, Data2: 0x8359, Data3: 0x439c, Data4: [8]byte{0x92, 0x97, 0xbb, 0xc5, 0x29, 0x9a, 0x7d, 0x87}},
	{Data1: 0x620ce2a5, Data2: 0xab8f, Data3: 0x40a9, Data4: [8]byte{0x86, 0xcb, 0xde, 0x3c, 0x75, 0x59, 0x9b, 0x58}},
	{Data1: 0x54fcb24b, Data2: 0xe18e, Data3: 0x47a2, Data4: [8]byte{0xb4, 0xd3, 0xec, 0xcb, 0xe7, 0x75, 0x99, 0xa2}},
	{Data1: 0x56d00bd0, Data2: 0xc4f4, Data3: 0x433c, Data4: [8]byte{0xa8, 0x36, 0x1a, 0x52, 0xa5, 0x7e, 0x08, 0x92}},
	{Data1: 0xc7935180, Data2: 0x6fb3, Data3: 0x4201, Data4: [8]byte{0xb1, 0x74, 0x7d, 0xf7, 0x3a, 0xdb, 0xf6, 0x4a}},
	{Data1: 0x2acad808, Data2: 0xb2d4, Data3: 0x452d, Data4: [8]byte{0xa4, 0x07, 0x91, 0xff, 0x1a, 0xd1, 0x67, 0xb2}},
	{Data1: 0xfb8b03af, Data2: 0x3bdf, Data3: 0x48d4, Data4: [8]byte{0xbd, 0x36, 0x1a, 0x65, 0x79, 0x3b, 0xe1, 0x68}},
	{Data1: 0xd847d3a5, Data2: 0xcab0, Data3: 0x4a98, Data4: [8]byte{0x8c, 0x32, 0xec, 0xb4, 0x5c, 0x59, 0xad, 0x24}},
}

// accPatterns are the pattern ids and the interface of each.
var accPatterns = map[int32]int{10000: faceInvoke, 10001: faceSelection, 10002: faceValue, 10005: faceExpand, 10010: faceSelectItem, 10015: faceToggle}

// accFace is what a COM interface pointer of an element points at.
type accFace struct {
	vtable *[10]uintptr
	el     *accElement
}

// accElement is one element, for as long as anybody holds it. It says what
// the node of its key is now, or that the node is gone.
type accElement struct {
	faces [faceCount]accFace
	refs  atomic.Int32
	win   *Window
	key   string
}

// accState is a window's side of it.
type accState struct {
	thread uintptr
	hear   *nativeui.Hearing // nil until somebody asked
	view   *nativeui.AccView
	old    bool // the window was drawn since view was made
	mark   string
	focus  string
	last   nativeui.AccNode // the focused node as it was last told
	live   map[string]bool
	mu     sync.Mutex
	held   map[string]*accElement
}

var (
	accOnce       sync.Once
	accTables     [faceCount][10]uintptr
	pointCallback uintptr // read by pointEntry (access_windows_amd64.s)
)

func pointEntryPC() uintptr

// pointEntry is only called by Windows, through pointEntryPC. Go 1.20's
// linker stops when an assembly function has no declaration.
func pointEntry()

func accSetup() {
	accOnce.Do(func() {
		cb := syscall.NewCallback
		qi, add, rel := cb(accQuery), cb(accAddRef), cb(accRelease)
		pointCallback = cb(accFromPoint)
		for i, own := range [faceCount][]uintptr{
			faceSimple:     {cb(accOptions), cb(accPattern), cb(accProperty), cb(accHost)},
			faceFragment:   {cb(accNavigate), cb(accRuntimeID), cb(accBounds), cb(accEmbedded), cb(accSetFocus), cb(accRoot)},
			faceRoot:       {pointEntryPC(), cb(accGetFocus)},
			faceInvoke:     {cb(accInvoke)},
			faceToggle:     {cb(accToggle), cb(accToggleState)},
			faceValue:      {cb(accSetValue), cb(accGetValue), cb(accIsReadOnly)},
			faceSelectItem: {cb(accSelect), cb(accSelect), cb(accUnselect), cb(accIsSelected), cb(accContainer)},
			faceSelection:  {cb(accSelection), cb(accNo), cb(accNo)},
			faceExpand:     {cb(accExpand), cb(accCollapse), cb(accExpandState)},
		} {
			copy(accTables[i][:], append([]uintptr{qi, add, rel}, own...))
		}
	})
}

// getObject answers WM_GETOBJECT; false leaves it to Windows.
func (w *Window) getObject(wp, lp uintptr) (uintptr, bool) {
	// Without its own COM apartment the calls could come on any thread.
	if int32(lp) != uiaRootObjectID || !w.dropApartment || pUiaReturn.Find() != nil {
		return 0, false
	}
	accSetup()
	a := &w.acc
	a.thread = call(pCurrentThread)
	if a.hear == nil {
		a.hear = &nativeui.Hearing{}
		w.paint.hear = a.hear
		w.Invalidate()
		call(pUpdateWindow, w.hwnd)
	}
	root := w.element(a.now(w).Root.Key)
	defer accReleaseOf(root)
	return call(pUiaReturn, w.hwnd, wp, lp, uintptr(unsafe.Pointer(&root.faces[faceSimple]))), true
}

// closeAccess lets the programs that read the window know it is gone.
func (w *Window) closeAccess() {
	if w.acc.hear == nil {
		return
	}
	call(pUiaReturn, w.hwnd, 0, 0, 0)
	w.acc.mu.Lock()
	for _, el := range w.acc.held {
		el.win = nil
	}
	w.acc.mu.Unlock()
	w.acc.hear, w.acc.view, w.paint.hear = nil, nil, nil
}

// now is the window as it is.
func (a *accState) now(w *Window) *nativeui.AccView {
	if a.view == nil || a.old {
		a.view, a.old = w.UI.Access(a.hear), false
	}
	return a.view
}

// element is the element of a key, held once more for the caller.
func (w *Window) element(key string) *accElement {
	a := &w.acc
	a.mu.Lock()
	defer a.mu.Unlock()
	el := a.held[key]
	if el == nil {
		el = &accElement{win: w, key: key}
		for i := range el.faces {
			el.faces[i] = accFace{&accTables[i], el}
		}
		if a.held == nil {
			a.held = map[string]*accElement{}
		}
		a.held[key] = el
	}
	el.refs.Add(1)
	return el
}

func accReleaseOf(el *accElement) uintptr {
	w := el.win
	if w == nil {
		return uintptr(el.refs.Add(-1))
	}
	w.acc.mu.Lock()
	defer w.acc.mu.Unlock()
	n := el.refs.Add(-1)
	if n <= 0 && w.acc.held[el.key] == el {
		delete(w.acc.held, el.key)
	}
	return uintptr(n)
}

// afterPaint tells the screen reader what changed.
func (w *Window) afterPaint() {
	a := &w.acc
	if a.hear == nil {
		return
	}
	a.old = true
	mark := w.UI.AccMark()
	if mark == a.mark {
		return
	}
	a.mark = mark
	if call(pUiaListening) == 0 {
		return
	}
	v := a.now(w)
	raise := func(n *nativeui.AccNode, event uintptr) {
		el := w.element(n.Key)
		call(pUiaRaise, uintptr(unsafe.Pointer(&el.faces[faceSimple])), event)
		accReleaseOf(el)
	}
	live := map[string]bool{}
	for key, n := range v.By {
		if n.Live {
			live[key] = true
		}
	}
	was := a.live
	a.live = live
	for key := range live {
		if !was[key] {
			raise(v.By[key], uiaLiveEvent)
		}
	}
	f := v.Focus
	if f == nil {
		a.focus = ""
		return
	}
	if f.Key != a.focus {
		a.focus, a.last = f.Key, *f
		raise(f, uiaFocusEvent)
		return
	}
	last := a.last
	a.last = *f
	changed := func(id int32, from, to variant) {
		el := w.element(f.Key)
		call(pUiaRaiseProperty, uintptr(unsafe.Pointer(&el.faces[faceSimple])), uintptr(id), uintptr(unsafe.Pointer(&from)), uintptr(unsafe.Pointer(&to)))
		accReleaseOf(el)
		from.clear()
		to.clear()
	}
	if last.Tick != f.Tick {
		changed(propToggle, accInt(accOn(last.Tick)), accInt(accOn(f.Tick)))
	}
	if last.Fold != f.Fold {
		changed(propExpand, accInt(accOn(last.Fold)), accInt(accOn(f.Fold)))
	}
	if last.Picked != f.Picked {
		changed(propSelected, accBool(last.Picked), accBool(f.Picked))
	}
	if last.Value != f.Value && !f.Password {
		changed(propValue, accText(last.Value), accText(f.Value))
	}
}

func accOn(s nativeui.AccState) int32 {
	if s == nativeui.AccOn {
		return 1
	}
	return 0
}

// variant is a VARIANT.
type variant struct {
	kind  uint16
	_     [3]uint16
	value uintptr
	_     uintptr
}

var pVariantClear = oleautDLL.NewProc("VariantClear")

func (v *variant) clear() { call(pVariantClear, uintptr(unsafe.Pointer(v))) }

func accInt(n int32) variant { return variant{kind: 3, value: uintptr(uint32(n))} }

func accBool(on bool) variant {
	if on {
		return variant{kind: 11, value: 0xFFFF}
	}
	return variant{kind: 11}
}

func accText(s string) variant { return variant{kind: 8, value: accBSTR(s)} }

func accBSTR(s string) uintptr {
	u := syscall.StringToUTF16(cutNUL(s))
	return call(pSysAllocStringLen, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
}

func cutNUL(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return s[:i]
		}
	}
	return s
}

// The calls. Each is on the window's thread, guarded like the window's own
// messages; one whose node is gone says so.

func accOf(p uintptr) *accElement { return (*accFace)(ptrOf(p)).el }

// accWith runs fn on p's node.
func accWith(p uintptr, fn func(w *Window, el *accElement, n *nativeui.AccNode) uintptr) (hr uintptr) {
	el := accOf(p)
	w := el.win
	if w == nil || w.acc.hear == nil || call(pCurrentThread) != w.acc.thread {
		return uiaNotAvailable
	}
	hr = hrFail
	defer w.fault()
	n := w.acc.now(w).By[el.key]
	if n == nil {
		return uiaNotAvailable
	}
	return fn(w, el, n)
}

// accRun has the node do something once this call has returned, so a
// window it opens never holds the screen reader up.
func accRun(p uintptr, pick func(*nativeui.AccNode) func()) uintptr {
	return accWith(p, func(w *Window, el *accElement, n *nativeui.AccNode) uintptr {
		if n.Disabled || pick(n) == nil {
			return uiaNotEnabled
		}
		key := el.key
		w.Post(func() {
			w.acc.old = true
			if n := w.acc.now(w).By[key]; n != nil && !n.Disabled {
				if do := pick(n); do != nil {
					do()
				}
			}
		})
		return hrOK
	})
}

func accQuery(p, iid, out uintptr) uintptr {
	if out == 0 || iid == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	id, el := *(*syscall.GUID)(ptrOf(iid)), accOf(p)
	if id == dropUnknownIID {
		id = accIIDs[faceSimple]
	}
	for i, have := range accIIDs {
		if have != id {
			continue
		}
		if i == faceRoot && el.key != nativeui.AccRootKey {
			break
		}
		el.refs.Add(1)
		*o = uintptr(unsafe.Pointer(&el.faces[i]))
		return hrOK
	}
	return hrNoInterface
}

func accAddRef(p uintptr) uintptr  { return uintptr(accOf(p).refs.Add(1)) }
func accRelease(p uintptr) uintptr { return accReleaseOf(accOf(p)) }

func accOptions(_, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	*(*int32)(ptrOf(out)) = 0x2 | 0x20 // server side, on COM's threading
	return hrOK
}

// accCan reports whether n does what an interface is for.
func accCan(n *nativeui.AccNode, face int) bool {
	switch face {
	case faceInvoke:
		return n.Act != nil && n.Role != nativeui.AccCheck && n.Role != nativeui.AccRadio && n.Role != nativeui.AccTab && n.Role != nativeui.AccCombo && (n.Fold == nativeui.AccNone || n.Role == nativeui.AccButton)
	case faceToggle:
		return n.Tick != nativeui.AccNone && (n.Act != nil || n.Flip != nil || n.Disabled)
	case faceValue:
		return n.Role == nativeui.AccEdit || n.Role == nativeui.AccCombo || n.Role == nativeui.AccSlider
	case faceSelectItem:
		return n.Picks
	case faceSelection:
		return n.Role == nativeui.AccList || n.Role == nativeui.AccTabs || n.Role == nativeui.AccTree
	case faceExpand:
		return n.Fold != nativeui.AccNone && n.Act != nil
	}
	return false
}

func accPattern(p, id, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	face, ok := accPatterns[int32(id)]
	if !ok {
		return hrOK
	}
	return accWith(p, func(_ *Window, el *accElement, n *nativeui.AccNode) uintptr {
		if accCan(n, face) {
			el.refs.Add(1)
			*o = uintptr(unsafe.Pointer(&el.faces[face]))
		}
		return hrOK
	})
}

var accTypes = map[nativeui.AccRole]int32{
	nativeui.AccGroup: 50026, nativeui.AccWindow: 50033, nativeui.AccText: 50020, nativeui.AccButton: 50000,
	nativeui.AccLink: 50005, nativeui.AccCheck: 50002, nativeui.AccRadio: 50013, nativeui.AccEdit: 50004,
	nativeui.AccCombo: 50003, nativeui.AccSlider: 50015, nativeui.AccTabs: 50018, nativeui.AccTab: 50019,
	nativeui.AccList: 50008, nativeui.AccRow: 50007, nativeui.AccHeader: 50035, nativeui.AccTree: 50023,
	nativeui.AccTreeRow: 50024, nativeui.AccMenu: 50009, nativeui.AccMenuItem: 50011,
	nativeui.AccSplit: 50038,
}

func accProperty(p, id, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	v := (*variant)(ptrOf(out))
	*v = variant{}
	return accWith(p, func(w *Window, el *accElement, n *nativeui.AccNode) uintptr {
		if int32(id) == propFramework {
			*v = accText("nativeui")
			return hrOK
		}
		if n.Up == nil {
			return hrOK // the rest of the window itself Windows knows
		}
		number := func(k int) {
			if k > 0 {
				*v = accInt(int32(k))
			}
		}
		switch int32(id) {
		case propControlType:
			*v = accInt(accTypes[n.Role])
		case propLocalType:
			if n.Role == nativeui.AccWindow {
				*v = accText("dialog")
			}
		case propDialog:
			*v = accBool(n.Role == nativeui.AccWindow)
		case propName:
			*v = accText(n.Name)
		case propHelp:
			if n.Help != "" {
				*v = accText(n.Help)
			}
		case propEnabled:
			*v = accBool(!n.Disabled)
		case propFocusable:
			*v = accBool(n.Focusable && !n.Disabled)
		case propHasFocus:
			*v = accBool(w.acc.view.Focus == n && call(pGetFocus) == w.hwnd)
		case propPassword:
			*v = accBool(n.Password)
		case propOffscreen:
			*v = accBool(n.Off)
		case propControl:
			*v = accBool(true)
		case propContent:
			*v = accBool(n.Role != nativeui.AccHeader)
		case propLive:
			if n.Live {
				*v = accInt(1)
			}
		case propPosition:
			number(n.At)
		case propSetSize:
			number(n.Of)
		case propLevel:
			number(n.Level)
		}
		return hrOK
	})
}

func accHost(p, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	*(*uintptr)(ptrOf(out)) = 0
	el := accOf(p)
	if w := el.win; w != nil && el.key == nativeui.AccRootKey {
		return call(pUiaHost, w.hwnd, out)
	}
	return hrOK
}

func accNavigate(p, way, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	return accWith(p, func(w *Window, _ *accElement, n *nativeui.AccNode) uintptr {
		if to := accStep(n, int32(way)); to != nil {
			*o = uintptr(unsafe.Pointer(&w.element(to.Key).faces[faceFragment]))
		}
		return hrOK
	})
}

// accStep is the node one step from n: its parent, the next or the one
// before it, or its first or last child.
func accStep(n *nativeui.AccNode, way int32) *nativeui.AccNode {
	at := func(kids []*nativeui.AccNode, i int) *nativeui.AccNode {
		if i < 0 || i >= len(kids) {
			return nil
		}
		return kids[i]
	}
	switch way {
	case 0:
		return n.Up
	case 1, 2:
		if n.Up == nil {
			return nil
		}
		for i, k := range n.Up.Kids {
			if k == n {
				return at(n.Up.Kids, i+3-2*int(way))
			}
		}
	case 3:
		return at(n.Kids, 0)
	case 4:
		return at(n.Kids, len(n.Kids)-1)
	}
	return nil
}

func accArray(kind uintptr, n int, put func(i int32, psa uintptr)) uintptr {
	psa := call(pSafeArrayVector, kind, 0, uintptr(n))
	for i := 0; psa != 0 && i < n; i++ {
		put(int32(i), psa)
	}
	return psa
}

func accRuntimeID(p, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	el := accOf(p)
	if el.key == nativeui.AccRootKey {
		return hrOK // the window's own
	}
	h := fnv.New64a()
	h.Write([]byte(el.key))
	sum := h.Sum64()
	id := [3]int32{3, int32(uint32(sum >> 32)), int32(uint32(sum))}
	*o = accArray(3, len(id), func(i int32, psa uintptr) {
		call(pSafeArrayPut, psa, uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&id[i])))
	})
	return hrOK
}

func accBounds(p, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*[4]float64)(ptrOf(out))
	*o = [4]float64{}
	return accWith(p, func(w *Window, _ *accElement, n *nativeui.AccNode) uintptr {
		if n.Up == nil {
			return hrOK
		}
		at := point{int32(math.Floor(n.Bounds.X * w.scale)), int32(math.Floor(n.Bounds.Y * w.scale))}
		call(pClientToScreen, w.hwnd, uintptr(unsafe.Pointer(&at)))
		*o = [4]float64{float64(at.X), float64(at.Y), math.Ceil(n.Bounds.W * w.scale), math.Ceil(n.Bounds.H * w.scale)}
		return hrOK
	})
}

func accEmbedded(_, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	*(*uintptr)(ptrOf(out)) = 0
	return hrOK
}

func accSetFocus(p uintptr) uintptr {
	return accWith(p, func(w *Window, el *accElement, n *nativeui.AccNode) uintptr {
		call(pSetFocus, w.hwnd)
		if n.Focus == nil {
			return hrOK
		}
		return accRun(p, func(n *nativeui.AccNode) func() { return n.Focus })
	})
}

func accRoot(p, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	w := accOf(p).win
	if w == nil {
		return uiaNotAvailable
	}
	*o = uintptr(unsafe.Pointer(&w.element(nativeui.AccRootKey).faces[faceRoot]))
	return hrOK
}

func accFromPoint(p, xBits, yBits, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	return accWith(p, func(w *Window, _ *accElement, _ *nativeui.AccNode) uintptr {
		at := point{int32(math.Float64frombits(uint64(xBits))), int32(math.Float64frombits(uint64(yBits)))}
		call(pScreenToClient, w.hwnd, uintptr(unsafe.Pointer(&at)))
		n := w.acc.view.At(nativeui.Point{X: float64(at.X) / w.scale, Y: float64(at.Y) / w.scale})
		*o = uintptr(unsafe.Pointer(&w.element(n.Key).faces[faceFragment]))
		return hrOK
	})
}

func accGetFocus(p, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	return accWith(p, func(w *Window, _ *accElement, _ *nativeui.AccNode) uintptr {
		if f := w.acc.view.Focus; f != nil {
			*o = uintptr(unsafe.Pointer(&w.element(f.Key).faces[faceFragment]))
		}
		return hrOK
	})
}

func accInvoke(p uintptr) uintptr {
	return accRun(p, func(n *nativeui.AccNode) func() { return n.Act })
}

func accToggle(p uintptr) uintptr {
	return accRun(p, func(n *nativeui.AccNode) func() {
		if n.Flip != nil {
			return n.Flip
		}
		return n.Act
	})
}

func accNumber(p, out uintptr, of func(*nativeui.AccNode) int32) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	return accWith(p, func(_ *Window, _ *accElement, n *nativeui.AccNode) uintptr {
		*(*int32)(ptrOf(out)) = of(n)
		return hrOK
	})
}

func accYes(on bool) int32 {
	if on {
		return 1
	}
	return 0
}

func accToggleState(p, out uintptr) uintptr {
	return accNumber(p, out, func(n *nativeui.AccNode) int32 { return accOn(n.Tick) })
}

func accSetValue(p, text uintptr) uintptr {
	if text == 0 {
		return hrBadPointer
	}
	n := 0
	for *(*uint16)(unsafe.Add(ptrOf(text), 2*n)) != 0 {
		n++
	}
	s := syscall.UTF16ToString(unsafe.Slice((*uint16)(ptrOf(text)), n))
	return accRun(p, func(n *nativeui.AccNode) func() {
		if n.Set == nil {
			return nil
		}
		return func() { n.Set(s) }
	})
}

func accGetValue(p, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	return accWith(p, func(_ *Window, _ *accElement, n *nativeui.AccNode) uintptr {
		*o = accBSTR(n.Value)
		return hrOK
	})
}

func accIsReadOnly(p, out uintptr) uintptr {
	return accNumber(p, out, func(n *nativeui.AccNode) int32 { return accYes(n.Set == nil || n.ReadOnly) })
}

func accSelect(p uintptr) uintptr {
	return accRun(p, func(n *nativeui.AccNode) func() { return n.Pick })
}

func accUnselect(uintptr) uintptr { return uiaNotEnabled }

func accIsSelected(p, out uintptr) uintptr {
	return accNumber(p, out, func(n *nativeui.AccNode) int32 { return accYes(n.Picked) })
}

func accContainer(p, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	return accWith(p, func(w *Window, _ *accElement, n *nativeui.AccNode) uintptr {
		if n.Up != nil && accCan(n.Up, faceSelection) {
			*o = uintptr(unsafe.Pointer(&w.element(n.Up.Key).faces[faceSimple]))
		}
		return hrOK
	})
}

func accSelection(p, out uintptr) uintptr {
	if out == 0 {
		return hrBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	return accWith(p, func(w *Window, _ *accElement, n *nativeui.AccNode) uintptr {
		var on []*nativeui.AccNode
		for _, k := range n.Kids {
			if k.Picked {
				on = append(on, k)
			}
		}
		*o = accArray(13, len(on), func(i int32, psa uintptr) {
			el := w.element(on[i].Key)
			// The array takes its own reference.
			call(pSafeArrayPut, psa, uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&el.faces[faceSimple])))
			accReleaseOf(el)
		})
		return hrOK
	})
}

func accNo(p, out uintptr) uintptr {
	return accNumber(p, out, func(*nativeui.AccNode) int32 { return 0 })
}

func accFold(p uintptr, open bool) uintptr {
	return accRun(p, func(n *nativeui.AccNode) func() {
		if (n.Fold == nativeui.AccOn) == open {
			return func() {}
		}
		return n.Act
	})
}

func accExpand(p uintptr) uintptr   { return accFold(p, true) }
func accCollapse(p uintptr) uintptr { return accFold(p, false) }

func accExpandState(p, out uintptr) uintptr {
	return accNumber(p, out, func(n *nativeui.AccNode) int32 { return accOn(n.Fold) })
}
