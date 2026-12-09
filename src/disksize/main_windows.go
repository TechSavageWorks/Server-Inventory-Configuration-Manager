//go:build windows

// Disk-Size-Calculator.exe is a small standalone Windows window with the same
// disk size sums as the application's Tools > Disk size calculator
// (AGENTS rule 225). It is plain Win32 controls only (no browser, no WebView),
// so it opens on any Windows from Server 2012; it reads and writes nothing,
// needs no administrator rights and makes no network request.
package main

import (
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32  = syscall.NewLazyDLL("user32.dll")
	gdi32   = syscall.NewLazyDLL("gdi32.dll")
	kernel  = syscall.NewLazyDLL("kernel32.dll")
	comctl  = syscall.NewLazyDLL("comctl32.dll")
	pReg    = user32.NewProc("RegisterClassExW")
	pCreate = user32.NewProc("CreateWindowExW")
	pDef    = user32.NewProc("DefWindowProcW")
	pShow   = user32.NewProc("ShowWindow")
	pUpdate = user32.NewProc("UpdateWindow")
	pGetMsg = user32.NewProc("GetMessageW")
	pTrans  = user32.NewProc("TranslateMessage")
	pDisp   = user32.NewProc("DispatchMessageW")
	pIsDlg  = user32.NewProc("IsDialogMessageW")
	pQuit   = user32.NewProc("PostQuitMessage")
	pSend   = user32.NewProc("SendMessageW")
	pSetTxt = user32.NewProc("SetWindowTextW")
	pGetTxt = user32.NewProc("GetWindowTextW")
	pGetLen = user32.NewProc("GetWindowTextLengthW")
	pMove   = user32.NewProc("MoveWindow")
	pIcon   = user32.NewProc("LoadIconW")
	pCursor = user32.NewProc("LoadCursorW")
	pGetDC  = user32.NewProc("GetDC")
	pRelDC  = user32.NewProc("ReleaseDC")
	pAdjust = user32.NewProc("AdjustWindowRectEx")
	pSysMet = user32.NewProc("GetSystemMetrics")
	pFocus  = user32.NewProc("SetFocus")
	pDPIOn  = user32.NewProc("SetProcessDPIAware")
	pCaps   = gdi32.NewProc("GetDeviceCaps")
	pFont   = gdi32.NewProc("CreateFontW")
	pBrush  = gdi32.NewProc("GetStockObject")
	pBkMode = gdi32.NewProc("SetBkMode")
	pTxtCol = gdi32.NewProc("SetTextColor")
	pModule = kernel.NewProc("GetModuleHandleW")
	pInitCC = comctl.NewProc("InitCommonControlsEx")
)

const (
	wsChild, wsVisible, wsTabStop, wsGroup = 0x40000000, 0x10000000, 0x00010000, 0x00020000
	wsCaption, wsSysMenu, wsMinimize       = 0x00C00000, 0x00080000, 0x00020000
	wsBorder                               = 0x00800000
	wsExClientEdge                         = 0x00000200
	esAutoHScroll                          = 0x0080
	cbsDropDownList                        = 0x0003
	bsAutoRadio                            = 0x0009
	ssLeft, ssRight                        = 0x0000, 0x0002
	wmCommand, wmDestroy, wmSetFont        = 0x0111, 0x0002, 0x0030
	wmCtlColorStatic, wmCtlColorBtn        = 0x0138, 0x0135
	cbAddString, cbSetCurSel, cbGetCurSel  = 0x0143, 0x014E, 0x0147
	bmSetCheck, bmGetCheck                 = 0x00F1, 0x00F0
	enChange, cbnSelChange, bnClicked      = 0x0300, 1, 0
	logPixelsY                             = 90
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

func u(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

var (
	dpi                                = 96
	font, bold                         uintptr
	win                                uintptr
	inst                               uintptr
	rWin, rPlat, rMove                 uintptr
	lValue, eValue, lDisk, cDisk       uintptr
	lPlat, cPlat                       uintptr
	lUsed, eUsed, lOS, eOS, lRAM, eRAM uintptr
	hdr                                [3]uintptr
	rows                               [5][3]uintptr
	lHead, lNote                       uintptr
)

func px(v int) int32 { return int32(v * dpi / 96) }

func ctl(class, text string, style uint32, ex uint32, id int, f uintptr) uintptr {
	h, _, _ := pCreate.Call(uintptr(ex), uintptr(unsafe.Pointer(u(class))), uintptr(unsafe.Pointer(u(text))),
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
func setText(h uintptr, s string) { pSetTxt.Call(h, uintptr(unsafe.Pointer(u(s)))) }
func getText(h uintptr) string {
	n, _, _ := pGetLen.Call(h)
	b := make([]uint16, n+1)
	pGetTxt.Call(h, uintptr(unsafe.Pointer(&b[0])), n+1)
	return syscall.UTF16ToString(b)
}
func checked(h uintptr) bool { r, _, _ := pSend.Call(h, bmGetCheck); return r == 1 }
func sel(h uintptr) int      { r, _, _ := pSend.Call(h, cbGetCurSel); return int(int32(r)) }
func combo(h uintptr, items []string, cur int) {
	for _, s := range items {
		pSend.Call(h, cbAddString, 0, uintptr(unsafe.Pointer(u(s))))
	}
	pSend.Call(h, cbSetCurSel, uintptr(cur))
}

func mode() string {
	switch {
	case checked(rPlat):
		return "plat"
	case checked(rMove):
		return "move"
	}
	return "win"
}

// layout puts the fields of the chosen way in place and works the sums out.
func layout() {
	m := mode()
	y := 52
	for _, h := range []uintptr{lValue, eValue, lDisk, cDisk, lPlat, cPlat, lUsed, eUsed, lOS, eOS, lRAM, eRAM} {
		show(h, false)
	}
	field := func(l, e uintptr, x, w int) {
		place(l, x, y, w, 18)
		place(e, x, y+20, w, 24)
		show(l, true)
		show(e, true)
	}
	switch m {
	case "win":
		setText(lValue, "Windows should show (GB)")
		field(lValue, eValue, 16, 190)
		field(lDisk, cDisk, 220, 190)
	case "plat":
		setText(lValue, "Number typed on the platform")
		field(lValue, eValue, 16, 190)
		field(lPlat, cPlat, 220, 190)
		field(lDisk, cDisk, 424, 160)
	case "move":
		field(lUsed, eUsed, 16, 190)
		field(lOS, eOS, 220, 160)
		field(lRAM, eRAM, 394, 190)
	}
	y += 60
	place(lHead, 16, y, 568, 22)
	y += 28
	cols := []int{16, 220, 400}
	widths := []int{200, 170, 184}
	for c := 0; c < 3; c++ {
		place(hdr[c], cols[c], y, widths[c], 18)
	}
	y += 22
	for r := range rows {
		for c := 0; c < 3; c++ {
			place(rows[r][c], cols[c], y, widths[c], 20)
		}
		y += 22
	}
	place(lNote, 16, y+8, 568, 52)
	compute()
}

func compute() {
	system := sel(cDisk) != 1
	var head string
	pick := -1
	switch mode() {
	case "win":
		win := num(getText(eValue))
		head = fmt.Sprintf("For Windows to show %s GB, type:", trim(win))
		setText(hdr[1], "Type this")
		setText(hdr[2], "Windows shows")
		for i, p := range platforms {
			n := toType(win, system, p)
			if win == 0 {
				n = 0
			}
			fill(i, p, fmt.Sprintf("%d %s", n, p.Unit), fmt.Sprintf("%.1f GB", winShows(float64(n), system, p)))
		}
	case "plat":
		n := num(getText(eValue))
		pick = sel(cPlat)
		if pick < 0 {
			pick = 0
		}
		p := platforms[pick]
		w := winShows(n, system, p)
		head = fmt.Sprintf("%s %s on %s shows about %.1f GB in Windows. The same size on each platform:", trim(n), p.Unit, p.Name, w)
		setText(hdr[1], "Type this")
		setText(hdr[2], "Windows shows")
		for i, q := range platforms {
			t := toType(w, system, q)
			if n == 0 {
				t = 0
			}
			fill(i, q, fmt.Sprintf("%d %s", t, q.Unit), fmt.Sprintf("%.1f GB", winShows(float64(t), system, q)))
		}
	case "move":
		used, os, ram := num(getText(eUsed)), num(getText(eOS)), num(getText(eRAM))
		need := moveSize(used, os, ram)
		if used == 0 {
			need = 0
		}
		head = fmt.Sprintf("The new drive needs about %s GB in Windows (data plus 5%%, OS, growth, memory and page file). Type:", trim(need))
		setText(hdr[1], "Type this")
		setText(hdr[2], "Windows shows")
		for i, p := range platforms {
			t := toType(need, true, p)
			if need == 0 {
				t = 0
			}
			fill(i, p, fmt.Sprintf("%d %s", t, p.Unit), fmt.Sprintf("%.1f GB", winShows(float64(t), true, p)))
		}
	}
	setText(lHead, head)
	for i := range platforms {
		name := platforms[i].Name
		if i == pick {
			name = "▶ " + name
		}
		setText(rows[i][0], name)
	}
}
func fill(i int, p platform, a, b string) { setText(rows[i][1], a); setText(rows[i][2], b) }
func trim(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

func wndProc(h, m, w, l uintptr) uintptr {
	switch m {
	case wmCommand:
		code := w >> 16
		if code == enChange || code == cbnSelChange || (code == bnClicked && (l == rWin || l == rPlat || l == rMove)) {
			if code == bnClicked {
				layout()
			} else {
				compute()
			}
		}
		return 0
	case wmCtlColorStatic, wmCtlColorBtn:
		pBkMode.Call(w, 1)
		pTxtCol.Call(w, 0x202020)
		b, _, _ := pBrush.Call(0) // white brush
		return b
	case wmDestroy:
		pQuit.Call(0)
		return 0
	}
	r, _, _ := pDef.Call(h, m, w, l)
	return r
}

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
	mk := func(size, weight int) uintptr {
		f, _, _ := pFont.Call(uintptr(-int(px(size))), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(u("Segoe UI"))))
		return f
	}
	font, bold = mk(15, 400), mk(15, 600)
	inst, _, _ = pModule.Call(0)
	icon, _, _ := pIcon.Call(inst, 1)
	cur, _, _ := pCursor.Call(0, 32512)
	white, _, _ := pBrush.Call(0)
	wc := wndClassEx{WndProc: syscall.NewCallback(wndProc), Instance: inst, Icon: icon, IconSm: icon, Cursor: cur, Background: white, ClassName: u("DiskSizeCalculator")}
	wc.Size = uint32(unsafe.Sizeof(wc))
	pReg.Call(uintptr(unsafe.Pointer(&wc)))
	style := uint32(wsCaption | wsSysMenu | wsMinimize | wsBorder)
	r := rect{0, 0, px(600), px(400)}
	pAdjust.Call(uintptr(unsafe.Pointer(&r)), uintptr(style), 0, 0)
	w, hgt := r.R-r.L, r.B-r.T
	sw, _, _ := pSysMet.Call(0)
	sh, _, _ := pSysMet.Call(1)
	win, _, _ = pCreate.Call(0, uintptr(unsafe.Pointer(wc.ClassName)), uintptr(unsafe.Pointer(u("Disk Size Calculator"))),
		uintptr(style), uintptr((int32(sw)-w)/2), uintptr((int32(sh)-hgt)/2), uintptr(w), uintptr(hgt), 0, 0, inst, 0)

	rWin = ctl("BUTTON", "Windows should show", bsAutoRadio|wsTabStop|wsGroup, 0, 101, font)
	rPlat = ctl("BUTTON", "I typed this on a platform", bsAutoRadio, 0, 102, font)
	rMove = ctl("BUTTON", "Size for a live move", bsAutoRadio, 0, 103, font)
	place(rWin, 16, 14, 170, 24)
	place(rPlat, 192, 14, 200, 24)
	place(rMove, 400, 14, 180, 24)
	pSend.Call(rWin, bmSetCheck, 1)

	edit := func(id int, v string) uintptr {
		return ctl("EDIT", v, wsTabStop|wsGroup|esAutoHScroll, wsExClientEdge, id, font)
	}
	lValue = ctl("STATIC", "", ssLeft, 0, 0, font)
	eValue = edit(201, "600")
	lDisk = ctl("STATIC", "Disk", ssLeft, 0, 0, font)
	cDisk = ctl("COMBOBOX", "", cbsDropDownList|wsTabStop|wsGroup|0x00200000, 0, 202, font)
	combo(cDisk, []string{"System disk (C:)", "Data disk"}, 0)
	lPlat = ctl("STATIC", "Platform", ssLeft, 0, 0, font)
	cPlat = ctl("COMBOBOX", "", cbsDropDownList|wsTabStop|wsGroup|0x00200000, 0, 203, font)
	names := make([]string, len(platforms))
	for i, p := range platforms {
		names[i] = p.Name + " (" + p.Unit + ")"
	}
	combo(cPlat, names, 0)
	lUsed = ctl("STATIC", "Old drive's used space (GB)", ssLeft, 0, 0, font)
	eUsed = edit(204, "")
	lOS = ctl("STATIC", "OS and apps (GB)", ssLeft, 0, 0, font)
	eOS = edit(205, "40")
	lRAM = ctl("STATIC", "Server memory (GB)", ssLeft, 0, 0, font)
	eRAM = edit(206, "16")
	lHead = ctl("STATIC", "", ssLeft, 0, 0, bold)
	for c, t := range []string{"Platform", "Type this", "Windows shows"} {
		hdr[c] = ctl("STATIC", t, ssLeft, 0, 0, bold)
	}
	for i := range rows {
		for c := 0; c < 3; c++ {
			rows[i][c] = ctl("STATIC", "", ssLeft, 0, 0, font)
		}
	}
	lNote = ctl("STATIC", unitsNote, ssLeft, 0, 0, font)
	layout()
	pShow.Call(win, 5)
	pUpdate.Call(win)
	pFocus.Call(eValue)

	var m msgT
	for {
		r, _, _ := pGetMsg.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		if d, _, _ := pIsDlg.Call(win, uintptr(unsafe.Pointer(&m))); d != 0 {
			continue
		}
		pTrans.Call(uintptr(unsafe.Pointer(&m)))
		pDisp.Call(uintptr(unsafe.Pointer(&m)))
	}
}
