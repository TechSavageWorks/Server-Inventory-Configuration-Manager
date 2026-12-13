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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32       = syscall.NewLazyDLL("user32.dll")
	gdi32        = syscall.NewLazyDLL("gdi32.dll")
	kernel       = syscall.NewLazyDLL("kernel32.dll")
	comctl       = syscall.NewLazyDLL("comctl32.dll")
	dwmapi       = syscall.NewLazyDLL("dwmapi.dll")
	pReg         = user32.NewProc("RegisterClassExW")
	pCreate      = user32.NewProc("CreateWindowExW")
	pDef         = user32.NewProc("DefWindowProcW")
	pShow        = user32.NewProc("ShowWindow")
	pUpdate      = user32.NewProc("UpdateWindow")
	pGetMsg      = user32.NewProc("GetMessageW")
	pTrans       = user32.NewProc("TranslateMessage")
	pDisp        = user32.NewProc("DispatchMessageW")
	pIsDlg       = user32.NewProc("IsDialogMessageW")
	pQuit        = user32.NewProc("PostQuitMessage")
	pSend        = user32.NewProc("SendMessageW")
	pSetTxt      = user32.NewProc("SetWindowTextW")
	pGetTxt      = user32.NewProc("GetWindowTextW")
	pGetLen      = user32.NewProc("GetWindowTextLengthW")
	pMove        = user32.NewProc("MoveWindow")
	pIcon        = user32.NewProc("LoadIconW")
	pCursor      = user32.NewProc("LoadCursorW")
	pSetCur      = user32.NewProc("SetCursor")
	pSetPos      = user32.NewProc("SetWindowPos")
	pZoomed      = user32.NewProc("IsZoomed")
	pMonitor     = user32.NewProc("MonitorFromWindow")
	pMonitorInfo = user32.NewProc("GetMonitorInfoW")
	pDrawIcon    = user32.NewProc("DrawIconEx")
	pEnable      = user32.NewProc("EnableWindow")
	pGetDC       = user32.NewProc("GetDC")
	pRelDC       = user32.NewProc("ReleaseDC")
	pAdjust      = user32.NewProc("AdjustWindowRectEx")
	pSysMet      = user32.NewProc("GetSystemMetrics")
	pFocus       = user32.NewProc("SetFocus")
	pGetFoc      = user32.NewProc("GetFocus")
	pKeySt       = user32.NewProc("GetKeyState")
	pDPIOn       = user32.NewProc("SetProcessDPIAware")
	pBegin       = user32.NewProc("BeginPaint")
	pEnd         = user32.NewProc("EndPaint")
	pFill        = user32.NewProc("FillRect")
	pDraw        = user32.NewProc("DrawTextW")
	pInval       = user32.NewProc("InvalidateRect")
	pRedraw      = user32.NewProc("RedrawWindow")
	pWinRc       = user32.NewProc("GetWindowRect")
	pPlace       = user32.NewProc("GetWindowPlacement")
	pCopyMem     = kernel.NewProc("RtlMoveMemory")
	pTimer       = user32.NewProc("SetTimer")
	pKill        = user32.NewProc("KillTimer")
	pOpenCb      = user32.NewProc("OpenClipboard")
	pEmptCb      = user32.NewProc("EmptyClipboard")
	pSetCb       = user32.NewProc("SetClipboardData")
	pClosCb      = user32.NewProc("CloseClipboard")
	pCaps        = gdi32.NewProc("GetDeviceCaps")
	pFont        = gdi32.NewProc("CreateFontW")
	pStock       = gdi32.NewProc("GetStockObject")
	pBkMode      = gdi32.NewProc("SetBkMode")
	pBkCol       = gdi32.NewProc("SetBkColor")
	pTxtCol      = gdi32.NewProc("SetTextColor")
	pBrush       = gdi32.NewProc("CreateSolidBrush")
	pPen         = gdi32.NewProc("CreatePen")
	pSelect      = gdi32.NewProc("SelectObject")
	pDelete      = gdi32.NewProc("DeleteObject")
	pRound       = gdi32.NewProc("RoundRect")
	pModule      = kernel.NewProc("GetModuleHandleW")
	pGAlloc      = kernel.NewProc("GlobalAlloc")
	pGLock       = kernel.NewProc("GlobalLock")
	pGUnl        = kernel.NewProc("GlobalUnlock")
	pGFree       = kernel.NewProc("GlobalFree")
	pInitCC      = comctl.NewProc("InitCommonControlsEx")
	pDwmSet      = dwmapi.NewProc("DwmSetWindowAttribute")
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
	odsSelected, odsDisabled, odsFocus     = 1, 4, 0x0010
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
	light                                = theme{rgb(0xFFFFFF), rgb(0xFFFFFF), rgb(0xCFDDEE), rgb(0x152640), rgb(0x50637E), rgb(0xEDF2F8), rgb(0xFFFFFF), rgb(0x1854BB), rgb(0xFFFFFF), rgb(0xEDF5FF), rgb(0x087762)}
	dark                                 = theme{rgb(0x172338), rgb(0x172338), rgb(0x3B506D), rgb(0xE6EEFC), rgb(0xB2C2DA), rgb(0x101C2F), rgb(0x294467), rgb(0x92BFFF), rgb(0x172338), rgb(0x1D3450), rgb(0x62DDB5)}
	th                                   = light
	isDark                               bool
	bgBr, cardBr, inputBr, softBr, segBr uintptr
)

// A segmented choice: owner-drawn buttons in one rounded container.
type segment struct {
	btns []uintptr
	sel  int
	box  [4]int // logical x, y, w, h; w == 0 when hidden
}

var (
	dpi                                                 = 96
	font, small, semi, titleF, heroF, glyphF            uintptr
	win, inst, icon                                     uintptr
	modes, disks, plats                                 segment
	themeBtn, resetBtn, copyBtn, compareBtn, detailsBtn uintptr
	lValue, eValue, eReverse, lDisk, lPlat              uintptr
	lUsed, eUsed, lOS, eOS, lRAM, eRAM                  uintptr
	lHead, lHero, lSummary, lStatus, lNote              uintptr
	hdr                                                 [3]uintptr
	rows                                                [len(platforms)][3]uintptr
	editBox                                             = map[uintptr][4]int{}
	focused                                             uintptr
	saved                                               settings
)

// Only the selected result is visible on launch. An expanded comparison
// or explanation uses the extra height below the two disclosure buttons.
const (
	minW, minH = 660, 464
	moreH      = 190
	resultH    = 124
	rowH       = 28
)

var (
	winW, winH                         = 700, minH
	cardW, cardX, top, resultY, panelY int
	panel                              uintptr
	compact                            bool
	beforeExpand                       int
)

func px(v int) int32 { return int32(v * dpi / 96) }
func dr(x, y, w, h int) rect {
	return rect{px(x), px(y), px(x + w), px(y + h)}
}

type settings struct {
	Theme         string `json:"theme,omitempty"` // "", "light" or "dark"
	X             *int32 `json:"x,omitempty"`
	Y             *int32 `json:"y,omitempty"`
	W             int    `json:"w,omitempty"` // client size of the restored window, logical pixels
	H             int    `json:"h,omitempty"`
	Max           bool   `json:"max,omitempty"`
	CompactLayout bool   `json:"compactLayout,omitempty"`
}

// The previous layout always saved its 720 × 700 default on exit. Remove
// the unused comparison space once. Respect a size chosen in this layout.
func (s *settings) useCompactLayout() {
	if !s.CompactLayout && s.W == 720 && s.H == 700 {
		s.H = minH
	}
	s.CompactLayout = true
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
		if beforeExpand > 0 && winH == minH+moreH {
			saved.H = beforeExpand
		}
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

// Match the calculator's left/right controls without taking the arrow
// keys from an edit field or changing its text selection.
func changeSegment(h uintptr, forward bool) bool {
	for _, s := range []*segment{&modes, &disks, &plats} {
		if i := s.index(h); i >= 0 {
			if forward {
				i++
			} else {
				i--
			}
			b := s.btns[(i+len(s.btns))%len(s.btns)]
			pSend.Call(b, 0x00F5, 0, 0) // BM_CLICK
			pFocus.Call(b)
			return true
		}
	}
	return false
}

// Expand below the inputs when this monitor has room. On short displays
// the extra view temporarily takes the place of the fields. The same
// control always returns to the inputs, without pushing actions off screen.
func setPanel(next uintptr) {
	if panel == next {
		next = 0
	}
	panel = next
	maximized, _, _ := pZoomed.Call(win)
	if maximized == 0 && ((panel != 0 && winH < minH+moreH) || (panel == 0 && beforeExpand > 0)) {
		var r rect
		var info struct {
			Size          uint32
			Monitor, Work rect
			Flags         uint32
		}
		info.Size = uint32(unsafe.Sizeof(info))
		mon, _, _ := pMonitor.Call(win, 2) // MONITOR_DEFAULTTONEAREST
		ok, _, _ := pMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&info)))
		if got, _, _ := pWinRc.Call(win, uintptr(unsafe.Pointer(&r))); got != 0 && ok != 0 {
			h := beforeExpand
			if panel != 0 {
				h = minH + moreH
			}
			want := r.B - r.T + px(h) - px(winH)
			if want <= info.Work.B-info.Work.T {
				y := r.T
				if y+want > info.Work.B {
					y = info.Work.B - want
				}
				if y < info.Work.T {
					y = info.Work.T
				}
				if panel != 0 {
					beforeExpand = winH
				}
				pSetPos.Call(win, 0, uintptr(r.L), uintptr(y), uintptr(r.R-r.L), uintptr(want), 0x14) // retain activation and z-order
			}
		}
	}
	if panel == 0 {
		beforeExpand = 0
	}
	relayout()
}

func layoutFields() {
	for _, h := range []uintptr{lValue, eValue, eReverse, lDisk, lUsed, eUsed, lOS, eOS, lRAM, eRAM, lPlat} {
		show(h, false)
	}
	editBox = map[uintptr][4]int{}
	if compact {
		modes.hide()
		disks.hide()
		plats.hide()
		return
	}
	modes.place(cardX, top+63, cardW, 42)
	y := top + 124
	field := func(l, e uintptr, x, w int) {
		place(l, x, y, w, 19)
		show(l, true)
		editBox[e] = [4]int{x, y + 23, w, 38}
		place(e, x+11, y+32, w-22, 20)
		show(e, true)
	}
	setText(lPlat, "Target platform")
	switch modes.sel {
	case toPlatform, toWindows:
		setText(lValue, "Windows size (GiB)")
		input := eValue
		if modes.sel == toWindows {
			setText(lPlat, "Source platform")
			input = eReverse
		}
		w := cardW * 40 / 100
		field(lValue, input, cardX, w)
		place(lDisk, cardX+w+18, y, cardW-w-18, 19)
		show(lDisk, true)
		disks.place(cardX+w+18, y+23, cardW-w-18, 38)
	case liveMove:
		w := (cardW - 28) / 3
		field(lUsed, eUsed, cardX, w)
		field(lOS, eOS, cardX+w+14, w)
		field(lRAM, eRAM, cardX+2*(w+14), w)
		disks.hide()
	}
	y += 74
	place(lPlat, cardX, y, cardW, 19)
	show(lPlat, true)
	plats.place(cardX, y+23, cardW, 39)
}

func relayout() {
	cardW = winW - 44
	if cardW > 840 {
		cardW = 840
	}
	cardX = (winW - cardW) / 2
	compact = panel != 0 && winH < minH+moreH
	height := minH
	if panel != 0 {
		height += moreH
	}
	if compact {
		height -= 215
	}
	top = (winH - height) / 2
	if top < 0 {
		top = 0
	}
	resultY = top + 278
	if compact {
		resultY -= 215
	}
	panelY = resultY + resultH + 48
	place(themeBtn, cardX+cardW-36, top+14, 36, 35)
	place(resetBtn, cardX+cardW-114, top+14, 70, 35)
	layoutFields()
	place(lHead, cardX+19, resultY+15, cardW-169, 20)
	place(lHero, cardX+19, resultY+34, cardW-176, 50)
	place(lSummary, cardX+19, resultY+87, cardW-235, 23)
	place(copyBtn, cardX+cardW-145, resultY+41, 125, 41)
	place(lStatus, cardX+cardW-215, resultY+88, 195, 22)
	place(compareBtn, cardX, resultY+resultH+9, 185, 34)
	place(detailsBtn, cardX+cardW-151, resultY+resultH+9, 151, 34)
	compare, details := "Compare platforms", "How it works"
	if panel == compareBtn {
		compare = "Hide comparison"
		if compact {
			compare = "Back to inputs"
		}
	}
	if panel == detailsBtn {
		details = "Hide explanation"
		if compact {
			details = "Back to inputs"
		}
	}
	setText(compareBtn, compare)
	setText(detailsBtn, details)
	inner := cardW - 32
	for c := 0; c < 3; c++ {
		x := cardX + 16
		w := inner * 40 / 100
		if c > 0 {
			x += w + (c-1)*(inner*30/100)
			w = inner * 30 / 100
		}
		place(hdr[c], x, panelY+10, w-4, 20)
		show(hdr[c], panel == compareBtn)
		for i := range rows {
			place(rows[i][c], x, panelY+37+i*rowH, w-4, 22)
			show(rows[i][c], panel == compareBtn)
		}
	}
	place(lNote, cardX+16, panelY+12, cardW-32, moreH-18)
	show(lNote, panel == detailsBtn)
	compute()
	pRedraw.Call(win, 0, 0, 0x1|0x4|0x80)
}

func flag(v bool) uintptr {
	if v {
		return 1
	}
	return 0
}

func compute() {
	if lNote == 0 {
		return
	}
	value := getText(eValue)
	if modes.sel == toWindows {
		value = getText(eReverse)
		setText(lValue, "Disk size ("+platforms[plats.sel].sizeUnit()+")")
	}
	r := calculate(modes.sel, plats.sel, disks.sel == 0, value, getText(eUsed), getText(eOS), getText(eRAM))
	setText(lHead, r.label)
	setText(lHero, r.size)
	setText(lSummary, r.note)
	setText(lNote, r.details)
	setText(lStatus, "")
	setText(copyBtn, "Copy size")
	pInval.Call(copyBtn, 0, 1)
	show(copyBtn, r.size != "")
	show(lHero, r.size != "")
	show(lSummary, r.size != "")
	pEnable.Call(compareBtn, flag(r.size != "" || panel == compareBtn))
	for i, p := range platforms {
		name := p.Name
		if r.size == "" {
			name = ""
		}
		setText(rows[i][0], name)
		setText(rows[i][1], r.rows[i][0])
		setText(rows[i][2], r.rows[i][1])
	}
	if r.size == "" {
		place(lHead, cardX+19, resultY+48, cardW-38, 30)
	} else {
		place(lHead, cardX+19, resultY+15, cardW-169, 20)
	}
}

func changeMode(i int) {
	if i == toWindows && modes.sel != i && getText(eReverse) == "" {
		if f := strings.Fields(getText(lHero)); len(f) > 0 {
			setText(eReverse, f[0])
		}
	}
	modes.choose(i)
	relayout()
	pFocus.Call([]uintptr{eValue, eReverse, eUsed}[i])
}

func reset() {
	modes.choose(toPlatform)
	plats.choose(0)
	disks.choose(0)
	setText(eValue, "600")
	setText(eReverse, "")
	setText(eUsed, "")
	setText(eOS, "40")
	setText(eRAM, "16")
	setPanel(0)
	pFocus.Call(eValue)
	pSend.Call(eValue, 0x00B1, 0, ^uintptr(0)) // EM_SETSEL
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
		if h == lHero {
			setText(copyBtn, "Copied")
		} else {
			setText(lStatus, "✓ Copied "+text)
		}
	} else {
		setText(lStatus, "Clipboard unavailable.")
	}
	pInval.Call(copyBtn, 0, 1)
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
	x := cardX
	if icon != 0 {
		pDrawIcon.Call(dc, uintptr(px(x)), uintptr(px(top+16)), icon, uintptr(px(31)), uintptr(px(31)), 0, 0, 3)
		x += 42
	}
	text(dc, "Disk size calculator", dr(x, top+15, cardW-186, 32), titleF, th.text, dtSingle|dtVCenter)
	for _, s := range []*segment{&modes, &disks, &plats} {
		if s.box[2] > 0 {
			rr(dc, dr(s.box[0], s.box[1], s.box[2], s.box[3]), px(18), th.seg, 0, 0)
		}
	}
	for e, b := range editBox {
		col, w := th.border, 1
		if e == focused {
			col, w = th.accent, 2
		}
		rr(dc, dr(b[0], b[1], b[2], b[3]), px(16), th.input, col, int(px(w)))
	}
	rr(dc, dr(cardX, resultY, cardW, resultH), px(24), th.soft, th.border, 1)
	if panel != 0 {
		rr(dc, dr(cardX, panelY, cardW, 1), 0, th.border, 0, 0)
		if panel == compareBtn {
			rr(dc, dr(cardX+2, panelY+34+plats.sel*rowH, cardW-4, rowH), px(13), th.soft, 0, 0)
		}
	}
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
	if d.Hwnd == copyBtn || d.Hwnd == resetBtn || d.Hwnd == compareBtn || d.Hwnd == detailsBtn {
		fill, ink, back := th.bg, th.accent, bgBr
		if d.Hwnd == copyBtn {
			fill, ink, back = rgb(0x205FE3), rgb(0xFFFFFF), softBr
			if getText(copyBtn) == "Copied" {
				fill = rgb(0x087762)
			}
			if d.ItemState&odsSelected != 0 {
				fill = rgb(0x174DBD)
			}
		} else if d.Hwnd == panel || d.ItemState&odsSelected != 0 {
			fill = th.soft
		} else if d.Hwnd == resetBtn {
			ink = th.muted
		}
		if d.ItemState&odsDisabled != 0 {
			ink = th.muted
		}
		pFill.Call(dc, uintptr(unsafe.Pointer(&r)), back)
		rr(dc, r, px(15), fill, 0, 0)
		label := getText(d.Hwnd)
		if d.Hwnd == compareBtn || d.Hwnd == detailsBtn {
			if d.Hwnd == panel {
				label += "  ▴"
			} else {
				label += "  ▾"
			}
		}
		caption := r
		if d.Hwnd == copyBtn {
			// Two sheets repeat the app's copy symbol. Keep the readable
			// control name intact for keyboard and accessibility clients.
			caption.L += px(21)
			if label == "Copied" {
				text(dc, "✓", dr(13, 0, 19, 40), glyphF, ink, dtCenter|dtVCenter|dtSingle)
			} else {
				rr(dc, dr(15, 12, 11, 11), px(2), fill, ink, int(px(1)))
				rr(dc, dr(19, 16, 11, 11), px(2), fill, ink, int(px(1)))
			}
		}
		text(dc, label, caption, semi, ink, dtCenter|dtVCenter|dtSingle)
		if d.ItemState&odsFocus != 0 {
			r.L += px(2)
			r.R -= px(2)
			r.T += px(2)
			r.B -= px(2)
			if d.Hwnd == copyBtn {
				ink = rgb(0xffffff)
			}
			rr(dc, r, px(12), 0xFFFFFFFF, ink, int(px(1)))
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
		col, f = th.accent, semi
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
		case code == bnClicked && l == resetBtn:
			reset()
		case code == bnClicked && l == copyBtn:
			copyValue(lHero)
		case code == bnClicked && (l == compareBtn || l == detailsBtn):
			setPanel(l)
		case code == bnClicked && modes.index(l) >= 0:
			changeMode(modes.index(l))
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
			col, br = th.accent, softBr
		case l == lHead:
			br = softBr
		case l == lSummary:
			col, br = th.muted, softBr
		case l == lStatus:
			col, br = th.ok, softBr
		case l == lNote || l == lValue || l == lDisk || l == lPlat || l == lUsed || l == lOS || l == lRAM:
			col = th.muted
		case l == hdr[0] || l == hdr[1] || l == hdr[2]:
			col = th.muted
		}
		if r := rowOf(l); r >= 0 && r == plats.sel {
			br, col = softBr, th.accent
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
			// Retain the requested size at fractional display scales (125%, 150%).
			winW, winH = (cw*96+dpi/2)/dpi, (ch*96+dpi/2)/dpi
			if w == 0 && beforeExpand > 0 && winH != minH+moreH {
				beforeExpand = 0
			}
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
		setText(copyBtn, "Copy size")
		pInval.Call(copyBtn, 0, 1)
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
	titleF, heroF, glyphF = mk(20, 600, "Segoe UI"), mk(37, 650, "Segoe UI"), mk(17, 400, "Segoe UI Symbol")
	loadSettings()
	saved.useCompactLayout()
	applyTheme()

	inst, _, _ = pModule.Call(0)
	icon, _, _ = pIcon.Call(inst, 1)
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
	resetBtn = ctl("BUTTON", "Reset", bsOwnerDraw|wsTabStop, 104, small)
	modes = newSegment([]string{"Windows → Platform", "Platform → Windows", "Live migration"}, 101, true)

	edit := func(id int, v string) uintptr {
		return ctl("EDIT", v, wsTabStop|wsGroup|esAutoHScroll, id, font)
	}
	lValue = ctl("STATIC", "", ssLeft, 0, small)
	eValue = edit(201, "600")
	eReverse = edit(202, "")
	lDisk = ctl("STATIC", "Disk type", ssLeft, 0, small)
	disks = newSegment([]string{"System (C:)", "Data"}, 210, true)
	lUsed = ctl("STATIC", "Used on source (GiB)", ssLeft, 0, small)
	eUsed = edit(204, "")
	lOS = ctl("STATIC", "OS and apps (GiB)", ssLeft, 0, small)
	eOS = edit(205, "40")
	lRAM = ctl("STATIC", "Memory (GiB)", ssLeft, 0, small)
	eRAM = edit(206, "16")
	lPlat = ctl("STATIC", "Platform", ssLeft, 0, small)
	names := make([]string, len(platforms))
	for i, p := range platforms {
		names[i] = p.Name
	}
	plats = newSegment(names, 220, true)

	lHead = ctl("STATIC", "", ssLeft|ssEndEll, 301, semi)
	lHero = ctl("STATIC", "", ssLeft|ssNotify, 300, heroF)
	lSummary = ctl("STATIC", "", ssLeft|ssEndEll, 302, small)
	lStatus = ctl("STATIC", "", ssRight, 303, small)
	copyBtn = ctl("BUTTON", "Copy size", bsOwnerDraw|wsTabStop|wsGroup, 304, semi)
	compareBtn = ctl("BUTTON", "Compare platforms", bsOwnerDraw|wsTabStop, 305, semi)
	detailsBtn = ctl("BUTTON", "How it works", bsOwnerDraw|wsTabStop, 306, semi)
	for c, t := range []string{"Platform", "Disk size", "Windows shows"} {
		align := uint32(ssRight)
		if c == 0 {
			align = ssLeft
		}
		hdr[c] = ctl("STATIC", t, align, 0, semi)
		for i := range rows {
			f := font
			if c == 1 {
				f = semi
			}
			rows[i][c] = ctl("STATIC", "", align|ssNotify, 400+i*3+c, f)
		}
	}
	lNote = ctl("STATIC", "", ssLeft, 307, font)

	relayout()
	applyTheme()
	if saved.Max {
		pShow.Call(win, 3)
	} else {
		pShow.Call(win, 5)
	}
	pUpdate.Call(win)
	pFocus.Call(eValue)
	pSend.Call(eValue, 0x00B1, 0, ^uintptr(0))

	var m msgT
	for {
		r, _, _ := pGetMsg.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		if m.Message == wmKeyDown && (m.WParam == 0x25 || m.WParam == 0x27) && changeSegment(m.Hwnd, m.WParam == 0x27) {
			continue
		}
		if m.Message == wmKeyDown && m.WParam == 0x1b && panel != 0 {
			setPanel(0)
			continue
		}
		if m.Message == wmKeyDown && m.WParam == 'C' {
			if k, _, _ := pKeySt.Call(0x11); int16(k) < 0 {
				if f, _, _ := pGetFoc.Call(); f != eValue && f != eReverse && f != eUsed && f != eOS && f != eRAM {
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
