//go:build windows

// Disk-Size-Calculator.exe is a small standalone Windows window with the same
// disk size sums as the application's Tools > Disk size calculator
// (AGENTS rule 228). It is native Win32 drawn with GDI (no browser, no
// WebView), so it opens on any Windows from Server 2012. It follows the
// look of the owner's other apps: light and dark themes with a sun/moon
// toggle (remembered, else following Windows), rounded cards, segmented
// choices, a large live result and click-to-copy values. It saves only its
// theme and window position under LocalAppData, needs no administrator
// rights and makes no network request.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel   = syscall.NewLazyDLL("kernel32.dll")
	comctl   = syscall.NewLazyDLL("comctl32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	pReg     = user32.NewProc("RegisterClassExW")
	pCreate  = user32.NewProc("CreateWindowExW")
	pDef     = user32.NewProc("DefWindowProcW")
	pShow    = user32.NewProc("ShowWindow")
	pUpdate  = user32.NewProc("UpdateWindow")
	pGetMsg  = user32.NewProc("GetMessageW")
	pTrans   = user32.NewProc("TranslateMessage")
	pDisp    = user32.NewProc("DispatchMessageW")
	pIsDlg   = user32.NewProc("IsDialogMessageW")
	pQuit    = user32.NewProc("PostQuitMessage")
	pSend    = user32.NewProc("SendMessageW")
	pSetTxt  = user32.NewProc("SetWindowTextW")
	pGetTxt  = user32.NewProc("GetWindowTextW")
	pGetLen  = user32.NewProc("GetWindowTextLengthW")
	pMove    = user32.NewProc("MoveWindow")
	pIcon    = user32.NewProc("LoadIconW")
	pCursor  = user32.NewProc("LoadCursorW")
	pSetCur  = user32.NewProc("SetCursor")
	pGetDC   = user32.NewProc("GetDC")
	pRelDC   = user32.NewProc("ReleaseDC")
	pAdjust  = user32.NewProc("AdjustWindowRectEx")
	pSysMet  = user32.NewProc("GetSystemMetrics")
	pFocus   = user32.NewProc("SetFocus")
	pGetFoc  = user32.NewProc("GetFocus")
	pKeySt   = user32.NewProc("GetKeyState")
	pDPIOn   = user32.NewProc("SetProcessDPIAware")
	pBegin   = user32.NewProc("BeginPaint")
	pEnd     = user32.NewProc("EndPaint")
	pFill    = user32.NewProc("FillRect")
	pDraw    = user32.NewProc("DrawTextW")
	pInval   = user32.NewProc("InvalidateRect")
	pRedraw  = user32.NewProc("RedrawWindow")
	pWinRc   = user32.NewProc("GetWindowRect")
	pPlace   = user32.NewProc("GetWindowPlacement")
	pCopyMem = kernel.NewProc("RtlMoveMemory")
	pTimer   = user32.NewProc("SetTimer")
	pKill    = user32.NewProc("KillTimer")
	pOpenCb  = user32.NewProc("OpenClipboard")
	pEmptCb  = user32.NewProc("EmptyClipboard")
	pSetCb   = user32.NewProc("SetClipboardData")
	pClosCb  = user32.NewProc("CloseClipboard")
	pCaps    = gdi32.NewProc("GetDeviceCaps")
	pFont    = gdi32.NewProc("CreateFontW")
	pStock   = gdi32.NewProc("GetStockObject")
	pBkMode  = gdi32.NewProc("SetBkMode")
	pBkCol   = gdi32.NewProc("SetBkColor")
	pTxtCol  = gdi32.NewProc("SetTextColor")
	pBrush   = gdi32.NewProc("CreateSolidBrush")
	pPen     = gdi32.NewProc("CreatePen")
	pSelect  = gdi32.NewProc("SelectObject")
	pDelete  = gdi32.NewProc("DeleteObject")
	pRound   = gdi32.NewProc("RoundRect")
	pModule  = kernel.NewProc("GetModuleHandleW")
	pGAlloc  = kernel.NewProc("GlobalAlloc")
	pGLock   = kernel.NewProc("GlobalLock")
	pGUnl    = kernel.NewProc("GlobalUnlock")
	pGFree   = kernel.NewProc("GlobalFree")
	pInitCC  = comctl.NewProc("InitCommonControlsEx")
	pDwmSet  = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	wsChild, wsVisible, wsTabStop, wsGroup = 0x40000000, 0x10000000, 0x00010000, 0x00020000
	wsCaption, wsSysMenu, wsMinimize       = 0x00C00000, 0x00080000, 0x00020000
	wsClipChildren                         = 0x02000000
	wsThickFrame, wsMaximizeBox            = 0x00040000, 0x00010000
	wmSize, wmGetMinMaxInfo                = 0x0005, 0x0024
	esAutoHScroll                          = 0x0080
	bsOwnerDraw                            = 0x000B
	ssLeft, ssRight, ssNotify, ssEndEll    = 0x0000, 0x0002, 0x0100, 0x4000
	wmCommand, wmDestroy, wmSetFont        = 0x0111, 0x0002, 0x0030
	wmPaint, wmEraseBkgnd, wmDrawItem      = 0x000F, 0x0014, 0x002B
	wmSetCursor, wmTimer, wmSettingChange  = 0x0020, 0x0113, 0x001A
	wmCtlColorStatic, wmCtlColorEdit       = 0x0138, 0x0133
	wmKeyDown                              = 0x0100
	enChange, enSetFocus, enKillFocus      = 0x0300, 0x0100, 0x0200
	bnClicked                              = 0
	odsFocus                               = 0x0010
	logPixelsY                             = 90
	dtCenter, dtVCenter, dtSingle, dtWord  = 0x01, 0x04, 0x20, 0x10
	dtEndEllipsis, dtNoPrefix              = 0x8000, 0x0800
)

type wndClassEx struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	IconSm                             uintptr
}
type msgT struct {
	Hwnd           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	X, Y           int32
	Private        uint32
}
type rect struct{ L, T, R, B int32 }
type paintStruct struct {
	HDC             uintptr
	Erase           int32
	Paint           rect
	Restore, IncUpd int32
	Reserved        [32]byte
}
type drawItem struct {
	CtlType, CtlID, ItemID, ItemAction, ItemState uint32
	Hwnd, HDC                                     uintptr
	Rc                                            rect
	Data                                          uintptr
}

func u(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

// Theme colours.
type theme struct {
	bg, card, border, text, muted, seg, pill, accent, input, soft, ok uint32
}

func rgb(c uint32) uint32 { return (c>>16)&0xFF | (c>>8&0xFF)<<8 | (c&0xFF)<<16 }

var (
	light  = theme{rgb(0xF4F5F7), rgb(0xFFFFFF), rgb(0xE1E4EA), rgb(0x1B1F24), rgb(0x5B6370), rgb(0xECEEF2), rgb(0xFFFFFF), rgb(0x1F5FD6), rgb(0xF8F9FB), rgb(0xEAF1FE), rgb(0x15803D)}
	dark   = theme{rgb(0x0F1115), rgb(0x191C22), rgb(0x2C313A), rgb(0xE8EAED), rgb(0xA3AAB5), rgb(0x23272F), rgb(0x363C48), rgb(0x7DB0FF), rgb(0x12151A), rgb(0x1F2A3D), rgb(0x4ADE80)}
	th     = light
	isDark bool
	// brushes of the current theme
	bgBr, cardBr, inputBr, softBr, segBr uintptr
)

// A segmented choice: owner-drawn buttons in one rounded container.
type segment struct {
	btns []uintptr
	sel  int
	box  [4]int // logical x, y, w, h; w == 0 when hidden
}

var (
	dpi                                      = 96
	font, small, semi, titleF, heroF, glyphF uintptr
	win, inst                                uintptr
	modes, disks, plats                      segment
	themeBtn                                 uintptr
	lValue, eValue, lDisk, lPlat             uintptr
	lUsed, eUsed, lOS, eOS, lRAM, eRAM       uintptr
	lHead, lHero, lStatus, lNote             uintptr
	hdr                                      [3]uintptr
	rows                                     [5][3]uintptr
	editBox                                  = map[uintptr][4]int{}
	focused                                  uintptr
	saved                                    settings
)

// Layout (logical pixels). The window can be resized and maximized; relayout
// works every position out from the client size.
const (
	minW, minH = 720, 660
	cardX      = 24
	cardAY     = 124
	cardAH     = 164
	cardBY     = 302
	rowTop     = cardBY + 132
	rowH       = 26
)

var (
	winW, winH    = 720, 700
	cardW, cardBH = winW - 48, winH - cardBY - 20
)

func px(v int) int32 { return int32(v * dpi / 96) }
func dr(x, y, w, h int) rect {
	return rect{px(x), px(y), px(x + w), px(y + h)}
}

type settings struct {
	Theme string `json:"theme,omitempty"` // "", "light" or "dark"
	X     *int32 `json:"x,omitempty"`
	Y     *int32 `json:"y,omitempty"`
	W     int    `json:"w,omitempty"` // client size of the restored window, logical pixels
	H     int    `json:"h,omitempty"`
	Max   bool   `json:"max,omitempty"`
}

// windowPlacement matches Windows' 44-byte WINDOWPLACEMENT.
type windowPlacement struct {
	Length, Flags, ShowCmd uint32
	MinPos, MaxPos         [2]int32
	Normal                 rect
}

func settingsPath() string {
	d := os.Getenv("LOCALAPPDATA")
	if d == "" {
		return ""
	}
	return filepath.Join(d, "Disk Size Calculator", "settings.json")
}
func loadSettings() {
	if p := settingsPath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &saved)
		}
	}
}
func saveSettings() {
	p := settingsPath()
	if p == "" {
		return
	}
	wp := windowPlacement{}
	wp.Length = uint32(unsafe.Sizeof(wp))
	if ok, _, _ := pPlace.Call(win, uintptr(unsafe.Pointer(&wp))); ok != 0 {
		x, y := wp.Normal.L, wp.Normal.T
		saved.X, saved.Y = &x, &y
		saved.Max = wp.ShowCmd == 3
	} else {
		var r rect
		pWinRc.Call(win, uintptr(unsafe.Pointer(&r)))
		saved.X, saved.Y = &r.L, &r.T
	}
	if !saved.Max {
		saved.W, saved.H = winW, winH
	}
	b, _ := json.MarshalIndent(saved, "", "  ")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

// systemDark reads Windows' app theme (dark when AppsUseLightTheme is 0).
func systemDark() bool {
	var k syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, u(`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`), 0, syscall.KEY_READ, &k) != nil {
		return false
	}
	defer syscall.RegCloseKey(k)
	var v, typ, n uint32 = 1, 0, 4
	if syscall.RegQueryValueEx(k, u("AppsUseLightTheme"), nil, &typ, (*byte)(unsafe.Pointer(&v)), &n) != nil {
		return false
	}
	return v == 0
}

func applyTheme() {
	switch saved.Theme {
	case "dark":
		isDark = true
	case "light":
		isDark = false
	default:
		isDark = systemDark()
	}
	th = light
	if isDark {
		th = dark
	}
	for _, b := range []uintptr{bgBr, cardBr, inputBr, softBr, segBr} {
		if b != 0 {
			pDelete.Call(b)
		}
	}
	mk := func(c uint32) uintptr { b, _, _ := pBrush.Call(uintptr(c)); return b }
	bgBr, cardBr, inputBr, softBr, segBr = mk(th.bg), mk(th.card), mk(th.input), mk(th.soft), mk(th.seg)
	if win != 0 {
		if pDwmSet.Find() == nil {
			on := uint32(0)
			if isDark {
				on = 1
			}
			// 20 is DWMWA_USE_IMMERSIVE_DARK_MODE; older Windows 10 used 19.
			if r, _, _ := pDwmSet.Call(win, 20, uintptr(unsafe.Pointer(&on)), 4); r != 0 {
				pDwmSet.Call(win, 19, uintptr(unsafe.Pointer(&on)), 4)
			}
		}
		setText(themeBtn, map[bool]string{true: "Light theme", false: "Dark theme"}[isDark])
		pRedraw.Call(win, 0, 0, 0x1|0x4|0x80) // invalidate, erase, all children
	}
}

func ctl(class, text string, style uint32, id int, f uintptr) uintptr {
	h, _, _ := pCreate.Call(0, uintptr(unsafe.Pointer(u(class))), uintptr(unsafe.Pointer(u(text))),
		uintptr(wsChild|wsVisible|style), 0, 0, 10, 10, win, uintptr(id), inst, 0)
	pSend.Call(h, wmSetFont, f, 1)
	return h
}
func place(h uintptr, x, y, w, hh int) {
	pMove.Call(h, uintptr(px(x)), uintptr(px(y)), uintptr(px(w)), uintptr(px(hh)), 1)
}
func show(h uintptr, on bool) {
	v := uintptr(0)
	if on {
		v = 5
	}
	pShow.Call(h, v)
}
func setText(h uintptr, s string) {
	if getText(h) != s {
		pSetTxt.Call(h, uintptr(unsafe.Pointer(u(s))))
	}
}
func getText(h uintptr) string {
	n, _, _ := pGetLen.Call(h)
	b := make([]uint16, n+1)
	pGetTxt.Call(h, uintptr(unsafe.Pointer(&b[0])), n+1)
	return syscall.UTF16ToString(b)
}

func newSegment(names []string, id int, tab bool) segment {
	s := segment{}
	for i, n := range names {
		st := uint32(bsOwnerDraw)
		if i == 0 && tab {
			st |= wsTabStop | wsGroup
		} else if tab {
			st |= wsTabStop
		}
		s.btns = append(s.btns, ctl("BUTTON", n, st, id+i, small))
	}
	return s
}
func (s *segment) place(x, y, w, h int) {
	s.box = [4]int{x, y, w, h}
	bw := (w - 8) / len(s.btns)
	for i, b := range s.btns {
		place(b, x+4+i*bw, y+4, bw, h-8)
		show(b, true)
	}
}
func (s *segment) hide() {
	s.box = [4]int{}
	for _, b := range s.btns {
		show(b, false)
	}
}
func (s *segment) index(h uintptr) int {
	for i, b := range s.btns {
		if b == h {
			return i
		}
	}
	return -1
}
func (s *segment) choose(i int) {
	s.sel = i
	for _, b := range s.btns {
		pInval.Call(b, 0, 1)
	}
}

// layout puts the fields of the chosen way in place and works the sums out.
func layout() {
	m := modes.sel
	for _, h := range []uintptr{lValue, eValue, lDisk, lUsed, eUsed, lOS, eOS, lRAM, eRAM} {
		show(h, false)
	}
	editBox = map[uintptr][4]int{}
	y := cardAY + 18
	field := func(l, e uintptr, x, w int) {
		place(l, x, y, w, 18)
		show(l, true)
		editBox[e] = [4]int{x, y + 22, w, 36}
		place(e, x+12, y+22+8, w-24, 20)
		show(e, true)
	}
	inner := cardW - 40
	switch m {
	case 0, 1:
		if m == 0 {
			setText(lValue, "Windows size (GB)")
			setText(lPlat, "Target platform")
		} else {
			setText(lValue, "Platform disk size")
			setText(lPlat, "Source platform")
		}
		field(lValue, eValue, cardX+20, 240)
		place(lDisk, cardX+280, y, inner-260, 18)
		show(lDisk, true)
		disks.place(cardX+280, y+22, inner-260, 36)
	case 2:
		setText(lPlat, "Target platform")
		w := (inner - 32) / 3
		field(lUsed, eUsed, cardX+20, w)
		field(lOS, eOS, cardX+20+w+16, w)
		field(lRAM, eRAM, cardX+20+2*(w+16), w)
		disks.hide()
	}
	y += 22 + 36 + 14
	place(lPlat, cardX+20, y, inner, 18)
	plats.place(cardX+20, y+22, inner, 40)
	pInval.Call(win, 0, 1)
	compute()
}

// relayout places every control for the current client size, then the fields.
func relayout() {
	cardW, cardBH = winW-48, winH-cardBY-20
	place(themeBtn, winW-24-38, 18, 38, 38)
	modes.place(24, 74, winW-48, 42)
	place(lHead, cardX+20, cardBY+16, cardW-40, 20)
	place(lHero, cardX+20, cardBY+40, cardW-260, 50)
	place(lStatus, cardX+cardW-20-220, cardBY+58, 220, 20)
	inner := cardW - 48
	widths := []int{inner * 40 / 100, inner * 30 / 100, inner - inner*40/100 - inner*30/100}
	cols := []int{cardX + 24, cardX + 24 + widths[0], cardX + 24 + widths[0] + widths[1]}
	for c := 0; c < 3; c++ {
		place(hdr[c], cols[c], cardBY+110, widths[c]-8, 18)
		for i := range rows {
			place(rows[i][c], cols[c], rowTop+i*rowH+1, widths[c]-8, 20)
		}
	}
	place(lNote, cardX+20, rowTop+5*rowH+10, cardW-40, cardBY+cardBH-(rowTop+5*rowH+10)-12)
	layout()
	pRedraw.Call(win, 0, 0, 0x1|0x4|0x80)
}

func compute() {
	system := disks.sel != 1
	pi := plats.sel
	p := platforms[pi]
	var head, hero string
	diskWord := "system disk"
	if !system {
		diskWord = "data disk"
	}
	row := func(i int, q platform, n int, sys bool) {
		setText(rows[i][1], fmt.Sprintf("%d %s", n, q.Unit))
		setText(rows[i][2], fmt.Sprintf("%.1f GB", winShows(float64(n), sys, q)))
	}
	switch modes.sel {
	case 0:
		w := num(getText(eValue))
		head = fmt.Sprintf("Platform size required for %s GB in Windows (%s) on %s", trim(w), diskWord, p.Name)
		for i, q := range platforms {
			n := toType(w, system, q)
			if w == 0 {
				n = 0
			}
			row(i, q, n, system)
		}
		hero = getText(rows[pi][1])
	case 1:
		n := num(getText(eValue))
		w := winShows(n, system, p)
		if n == 0 {
			w = 0
		}
		head = fmt.Sprintf("Windows size of %s %s on %s (%s)", trim(n), p.Unit, p.Name, diskWord)
		for i, q := range platforms {
			t := toType(w, system, q)
			if n == 0 {
				t = 0
			}
			row(i, q, t, system)
		}
		hero = fmt.Sprintf("%.1f GB", w)
	case 2:
		used, os, ram := num(getText(eUsed)), num(getText(eOS)), num(getText(eRAM))
		need := moveSize(used, os, ram)
		if used == 0 {
			need = 0
		}
		head = fmt.Sprintf("Required Windows size: %s GB (used + 5%%, OS, growth, memory, page file). Platform size on %s", trim(need), p.Name)
		for i, q := range platforms {
			t := toType(need, true, q)
			if need == 0 {
				t = 0
			}
			row(i, q, t, true)
		}
		hero = getText(rows[pi][1])
	}
	setText(lHead, head)
	setText(lHero, hero)
}
func trim(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

// copyValue puts the number of a result on the clipboard and says so.
func copyValue(h uintptr) {
	f := strings.Fields(getText(h))
	if len(f) == 0 {
		return
	}
	text := f[0]
	b, _ := syscall.UTF16FromString(text)
	ok := false
	for try := 0; try < 5 && !ok; try++ {
		if r, _, _ := pOpenCb.Call(win); r != 0 {
			pEmptCb.Call()
			mem, _, _ := pGAlloc.Call(0x0002, uintptr(len(b)*2)) // GMEM_MOVEABLE
			if mem != 0 {
				dst, _, _ := pGLock.Call(mem)
				if dst != 0 {
					copy(unsafe.Slice(*(**uint16)(unsafe.Pointer(&dst)), len(b)), b)
					pGUnl.Call(mem)
					if r, _, _ := pSetCb.Call(13, mem); r != 0 { // CF_UNICODETEXT
						ok = true
					}
				}
				if !ok {
					pGFree.Call(mem)
				}
			}
			pClosCb.Call()
		}
		if !ok {
			time.Sleep(60 * time.Millisecond)
		}
	}
	if ok {
		setText(lStatus, "✓ Copied "+text)
	} else {
		setText(lStatus, "Clipboard unavailable. Retry.")
	}
	pTimer.Call(win, 1, 1800, 0)
}

func copyable(h uintptr) bool {
	if h == lHero {
		return true
	}
	for i := range rows {
		if h == rows[i][1] || h == rows[i][2] {
			return true
		}
	}
	return false
}
func rowOf(h uintptr) int {
	for i := range rows {
		for c := 0; c < 3; c++ {
			if rows[i][c] == h {
				return i
			}
		}
	}
	return -1
}

// rr draws a rounded rectangle; border 0 means no outline.
func rr(dc uintptr, r rect, radius int32, fill, border uint32, width int) {
	var pen uintptr
	if width > 0 {
		pen, _, _ = pPen.Call(0, uintptr(width), uintptr(border))
	} else {
		pen, _, _ = pStock.Call(8) // NULL_PEN
	}
	var br uintptr
	if fill == 0xFFFFFFFF {
		br, _, _ = pStock.Call(5) // NULL_BRUSH
	} else {
		br, _, _ = pBrush.Call(uintptr(fill))
	}
	op, _, _ := pSelect.Call(dc, pen)
	ob, _, _ := pSelect.Call(dc, br)
	pRound.Call(dc, uintptr(r.L), uintptr(r.T), uintptr(r.R), uintptr(r.B), uintptr(radius), uintptr(radius))
	pSelect.Call(dc, op)
	pSelect.Call(dc, ob)
	if width > 0 {
		pDelete.Call(pen)
	}
	if fill != 0xFFFFFFFF {
		pDelete.Call(br)
	}
}
func text(dc uintptr, s string, r rect, f uintptr, col uint32, flags uintptr) {
	of, _, _ := pSelect.Call(dc, f)
	pBkMode.Call(dc, 1)
	pTxtCol.Call(dc, uintptr(col))
	pDraw.Call(dc, uintptr(unsafe.Pointer(u(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags|dtNoPrefix)
	pSelect.Call(dc, of)
}

func paint(dc uintptr) {
	full := dr(0, 0, winW+2, winH+2)
	pFill.Call(dc, uintptr(unsafe.Pointer(&full)), bgBr)
	text(dc, "Disk Size Calculator", dr(24, 16, 480, 28), titleF, th.text, dtSingle)
	text(dc, "Converts disk sizes between Windows and virtualization platforms.", dr(24, 46, winW-110, 18), small, th.muted, dtSingle|dtEndEllipsis)
	for _, s := range []*segment{&modes, &disks, &plats} {
		if s.box[2] > 0 {
			rr(dc, dr(s.box[0], s.box[1], s.box[2], s.box[3]), px(10), th.seg, 0, 0)
		}
	}
	rr(dc, dr(cardX, cardAY, cardW, cardAH), px(14), th.card, th.border, 1)
	rr(dc, dr(cardX, cardBY, cardW, cardBH), px(14), th.card, th.border, 1)
	for _, s := range []*segment{&disks, &plats} {
		if s.box[2] > 0 {
			rr(dc, dr(s.box[0], s.box[1], s.box[2], s.box[3]), px(10), th.seg, 0, 0)
		}
	}
	for e, b := range editBox {
		col, w := th.border, 1
		if e == focused {
			col, w = th.accent, 2
		}
		rr(dc, dr(b[0], b[1], b[2], b[3]), px(9), th.input, col, int(px(w)))
	}
	line := dr(cardX+20, cardBY+102, cardW-40, 1)
	lb, _, _ := pBrush.Call(uintptr(th.border))
	pFill.Call(dc, uintptr(unsafe.Pointer(&line)), lb)
	pDelete.Call(lb)
	rr(dc, dr(cardX+12, rowTop+plats.sel*rowH-3, cardW-24, rowH), px(8), th.soft, 0, 0)
}

func drawButton(d *drawItem) {
	dc, r := d.HDC, d.Rc
	if d.Hwnd == themeBtn {
		pFill.Call(dc, uintptr(unsafe.Pointer(&r)), bgBr)
		rr(dc, r, r.R-r.L, th.seg, th.border, 1)
		g := "☾"
		if isDark {
			g = "☀"
		}
		text(dc, g, r, glyphF, th.text, dtCenter|dtVCenter|dtSingle)
		if d.ItemState&odsFocus != 0 {
			rr(dc, r, r.R-r.L, 0xFFFFFFFF, th.accent, int(px(2)))
		}
		return
	}
	var s *segment
	for _, c := range []*segment{&modes, &disks, &plats} {
		if c.index(d.Hwnd) >= 0 {
			s = c
		}
	}
	if s == nil {
		return
	}
	pFill.Call(dc, uintptr(unsafe.Pointer(&r)), segBr)
	selected := s.index(d.Hwnd) == s.sel
	col, f := th.muted, small
	if selected {
		rr(dc, r, px(8), th.pill, th.border, 1)
		col, f = th.text, semi
	}
	if d.ItemState&odsFocus != 0 {
		rr(dc, r, px(8), 0xFFFFFFFF, th.accent, int(px(2)))
	}
	pad := rect{r.L + px(4), r.T, r.R - px(4), r.B}
	text(dc, getText(d.Hwnd), pad, f, col, dtCenter|dtVCenter|dtSingle|dtEndEllipsis)
}

func wndProc(h, m, w, l uintptr) uintptr {
	switch m {
	case wmCommand:
		code := w >> 16
		switch {
		case code == enChange:
			compute()
		case code == enSetFocus || code == enKillFocus:
			focused = 0
			if code == enSetFocus {
				focused = l
			}
			pInval.Call(win, 0, 1)
		case code == bnClicked && l == themeBtn:
			if isDark {
				saved.Theme = "light"
			} else {
				saved.Theme = "dark"
			}
			applyTheme()
		case code == bnClicked && modes.index(l) >= 0:
			modes.choose(modes.index(l))
			layout()
			if modes.sel == 2 {
				pFocus.Call(eUsed)
			} else {
				pFocus.Call(eValue)
			}
		case code == bnClicked && disks.index(l) >= 0:
			disks.choose(disks.index(l))
			compute()
		case code == bnClicked && plats.index(l) >= 0:
			plats.choose(plats.index(l))
			pRedraw.Call(win, 0, 0, 0x1|0x4|0x80)
			compute()
		case code == bnClicked && copyable(l):
			copyValue(l)
		case code == bnClicked && rowOf(l) >= 0:
			plats.choose(rowOf(l))
			pRedraw.Call(win, 0, 0, 0x1|0x4|0x80)
			compute()
		}
		return 0
	case wmDrawItem:
		drawButton(*(**drawItem)(unsafe.Pointer(&l)))
		return 1
	case wmCtlColorStatic:
		col, br := th.text, cardBr
		switch {
		case l == lHero:
			col = th.accent
		case l == lStatus:
			col = th.ok
		case l == lHead || l == lNote || l == lValue || l == lDisk || l == lPlat || l == lUsed || l == lOS || l == lRAM:
			col = th.muted
		case l == hdr[0] || l == hdr[1] || l == hdr[2]:
			col = th.muted
		}
		if r := rowOf(l); r >= 0 && r == plats.sel {
			br = softBr
		}
		var bg uint32 = th.card
		if br == softBr {
			bg = th.soft
		}
		pBkMode.Call(w, 2) // opaque, so changed text never leaves old pixels
		pBkCol.Call(w, uintptr(bg))
		pTxtCol.Call(w, uintptr(col))
		return br
	case wmCtlColorEdit:
		pBkCol.Call(w, uintptr(th.input))
		pTxtCol.Call(w, uintptr(th.text))
		return inputBr
	case wmSetCursor:
		if copyable(w) || rowOf(w) >= 0 {
			c, _, _ := pCursor.Call(0, 32649) // IDC_HAND
			pSetCur.Call(c)
			return 1
		}
	case wmSize:
		if lNote != 0 && w != 1 { // 1 is SIZE_MINIMIZED
			cw, ch := int(l&0xFFFF), int((l>>16)&0xFFFF)
			winW, winH = cw*96/dpi, ch*96/dpi
			relayout()
		}
		return 0
	case wmGetMinMaxInfo:
		r := rect{0, 0, px(minW), px(minH)}
		pAdjust.Call(uintptr(unsafe.Pointer(&r)), uintptr(winStyle), 0, 0)
		mm := [10]int32{}
		pCopyMem.Call(uintptr(unsafe.Pointer(&mm[0])), l, unsafe.Sizeof(mm))
		mm[6], mm[7] = r.R-r.L, r.B-r.T // ptMinTrackSize
		pCopyMem.Call(l, uintptr(unsafe.Pointer(&mm[0])), unsafe.Sizeof(mm))
		return 0
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		var ps paintStruct
		dc, _, _ := pBegin.Call(h, uintptr(unsafe.Pointer(&ps)))
		paint(dc)
		pEnd.Call(h, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmTimer:
		pKill.Call(h, 1)
		setText(lStatus, "")
		return 0
	case wmSettingChange:
		if saved.Theme == "" {
			applyTheme()
		}
	case wmDestroy:
		saveSettings()
		pQuit.Call(0)
		return 0
	}
	r, _, _ := pDef.Call(h, m, w, l)
	return r
}

const winStyle = wsCaption | wsSysMenu | wsMinimize | wsMaximizeBox | wsThickFrame | wsClipChildren

func sysMetric(i uintptr) int32 { v, _, _ := pSysMet.Call(i); return int32(v) }

func main() {
	runtime.LockOSThread()
	pDPIOn.Call()
	icc := struct{ Size, ICC uint32 }{8, 0xFF}
	pInitCC.Call(uintptr(unsafe.Pointer(&icc)))
	if dc, _, _ := pGetDC.Call(0); dc != 0 {
		v, _, _ := pCaps.Call(dc, logPixelsY)
		if v >= 96 {
			dpi = int(v)
		}
		pRelDC.Call(0, dc)
	}
	mk := func(size, weight int, face string) uintptr {
		f, _, _ := pFont.Call(uintptr(-int(px(size))), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(u(face))))
		return f
	}
	font, small, semi = mk(15, 400, "Segoe UI"), mk(13, 400, "Segoe UI"), mk(13, 600, "Segoe UI")
	titleF, heroF, glyphF = mk(22, 600, "Segoe UI"), mk(34, 600, "Segoe UI"), mk(17, 400, "Segoe UI Symbol")
	loadSettings()
	applyTheme()

	inst, _, _ = pModule.Call(0)
	icon, _, _ := pIcon.Call(inst, 1)
	cur, _, _ := pCursor.Call(0, 32512)
	wc := wndClassEx{WndProc: syscall.NewCallback(wndProc), Instance: inst, Icon: icon, IconSm: icon, Cursor: cur, ClassName: u("DiskSizeCalculator")}
	wc.Size = uint32(unsafe.Sizeof(wc))
	pReg.Call(uintptr(unsafe.Pointer(&wc)))
	style := uint32(winStyle)
	if saved.W >= minW && saved.H >= minH {
		winW, winH = saved.W, saved.H
	}
	r := rect{0, 0, px(winW), px(winH)}
	pAdjust.Call(uintptr(unsafe.Pointer(&r)), uintptr(style), 0, 0)
	ww, wh := r.R-r.L, r.B-r.T
	vx, vy, vw, vh := sysMetric(76), sysMetric(77), sysMetric(78), sysMetric(79)
	x, y := (sysMetric(0)-ww)/2, (sysMetric(1)-wh)/2
	if saved.X != nil && saved.Y != nil {
		x, y = *saved.X, *saved.Y
	}
	if vw > 0 && vh > 0 { // keep the window on the screens there are now
		if x+ww > vx+vw {
			x = vx + vw - ww
		}
		if y+wh > vy+vh {
			y = vy + vh - wh
		}
		if x < vx {
			x = vx
		}
		if y < vy {
			y = vy
		}
	}
	win, _, _ = pCreate.Call(0, uintptr(unsafe.Pointer(wc.ClassName)), uintptr(unsafe.Pointer(u("Disk Size Calculator"))),
		uintptr(style), uintptr(x), uintptr(y), uintptr(ww), uintptr(wh), 0, 0, inst, 0)

	themeBtn = ctl("BUTTON", "Dark theme", bsOwnerDraw|wsTabStop|wsGroup, 100, small)
	modes = newSegment([]string{"Windows size → Platform", "Platform size → Windows", "Live move sizing"}, 101, true)

	edit := func(id int, v string) uintptr {
		return ctl("EDIT", v, wsTabStop|wsGroup|esAutoHScroll, id, font)
	}
	lValue = ctl("STATIC", "", ssLeft, 0, small)
	eValue = edit(201, "600")
	lDisk = ctl("STATIC", "Disk type", ssLeft, 0, small)
	disks = newSegment([]string{"System disk (C:)", "Data disk"}, 210, true)
	lUsed = ctl("STATIC", "Used space on source (GB)", ssLeft, 0, small)
	eUsed = edit(204, "")
	lOS = ctl("STATIC", "OS and applications (GB)", ssLeft, 0, small)
	eOS = edit(205, "40")
	lRAM = ctl("STATIC", "Memory (GB)", ssLeft, 0, small)
	eRAM = edit(206, "16")
	lPlat = ctl("STATIC", "Platform", ssLeft, 0, small)
	names := make([]string, len(platforms))
	for i, p := range platforms {
		names[i] = p.Name
	}
	plats = newSegment(names, 220, true)

	lHead = ctl("STATIC", "", ssLeft|ssEndEll, 0, small)
	lHero = ctl("STATIC", "", ssLeft|ssNotify, 300, heroF)
	lStatus = ctl("STATIC", "", ssRight, 0, semi)
	for c, t := range []string{"Platform", "Platform size", "Windows size"} {
		hdr[c] = ctl("STATIC", t, ssLeft, 0, semi)
	}
	for i := range rows {
		for c := 0; c < 3; c++ {
			f := font
			if c == 1 {
				f = semi
			}
			rows[i][c] = ctl("STATIC", "", ssLeft|ssNotify, 400+i*3+c, f)
		}
		setText(rows[i][0], platforms[i].Name)
	}
	lNote = ctl("STATIC", unitsNote, ssLeft, 0, small)

	relayout()
	applyTheme()
	if saved.Max {
		pShow.Call(win, 3)
	} else {
		pShow.Call(win, 5)
	}
	pUpdate.Call(win)
	pFocus.Call(eValue)

	var m msgT
	for {
		r, _, _ := pGetMsg.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		if m.Message == wmKeyDown && m.WParam == 'C' {
			if k, _, _ := pKeySt.Call(0x11); int16(k) < 0 {
				if f, _, _ := pGetFoc.Call(); f != eValue && f != eUsed && f != eOS && f != eRAM {
					copyValue(lHero)
					continue
				}
			}
		}
		if d, _, _ := pIsDlg.Call(win, uintptr(unsafe.Pointer(&m))); d != 0 {
			continue
		}
		pTrans.Call(uintptr(unsafe.Pointer(&m)))
		pDisp.Call(uintptr(unsafe.Pointer(&m)))
	}
}
