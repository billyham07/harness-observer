//go:build windows

package gpui

import (
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jchv/go-webview2"
)

// baseDPI is 100% scaling. Every size constant in this package is written at
// that scale and multiplied by the monitor's before it reaches Win32.
const baseDPI = 96

const (
	wmDPIChanged       = 0x02E0
	spiGetWorkArea     = 0x0030
	wsOverlappedWindow = 0x00CF0000
	swpNoZOrder        = 0x0004
	swpNoActivate      = 0x0010
)

// Negative Win32 constants, spelled as the two's complement a uintptr carries.
const (
	dpiAwarenessPerMonitorV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, -4
	gwlpWndProc              = ^uintptr(3) // GWLP_WNDPROC, -4
)

var (
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	procGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	procSystemParametersInfo          = user32.NewProc("SystemParametersInfoW")
	procAdjustWindowRectEx            = user32.NewProc("AdjustWindowRectEx")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procSetWindowLongPtr              = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc                = user32.NewProc("CallWindowProcW")
)

// enableDPIAwareness tells Windows this process draws at the monitor's real
// resolution. Without it the window is rendered at 96 DPI and stretched, which
// blurs every glyph on a scaled display. It has to run before the first window
// exists. Windows older than 10 1703 lacks the call and keeps the old
// behaviour: the DPI reads below then answer 96 and nothing is scaled.
func enableDPIAwareness() {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		_, _, _ = procSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	}
}

func systemDPI() int32 {
	if procGetDpiForSystem.Find() != nil {
		return baseDPI
	}
	dpi, _, _ := procGetDpiForSystem.Call()
	return orBaseDPI(dpi)
}

func windowDPI(hwnd uintptr) int32 {
	if procGetDpiForWindow.Find() != nil {
		return baseDPI
	}
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	return orBaseDPI(dpi)
}

func orBaseDPI(dpi uintptr) int32 {
	if dpi == 0 {
		return baseDPI
	}
	return int32(dpi)
}

func scale(size, dpi int32) int32 {
	return size * dpi / baseDPI
}

// workArea is the primary monitor without its taskbar.
func workArea() (windows.Rect, bool) {
	var r windows.Rect
	ok, _, _ := procSystemParametersInfo.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&r)), 0)
	return r, ok != 0 && r.Right > r.Left && r.Bottom > r.Top
}

// windowSize is the outer size whose client area is the default size at dpi.
func windowSize(dpi int32) (width, height int32) {
	r := windows.Rect{Right: scale(defaultWidth, dpi), Bottom: scale(defaultHeight, dpi)}
	_, _, _ = procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0, 0)
	return r.Right - r.Left, r.Bottom - r.Top
}

// centered fits a window into area, shrinking it when the area is smaller. A
// scaled laptop panel can be smaller than the default window, and an oversized
// one opens with its title bar or its bottom edge out of reach.
func centered(area windows.Rect, width, height int32) windows.Rect {
	width = min(width, area.Right-area.Left)
	height = min(height, area.Bottom-area.Top)
	left := area.Left + (area.Right-area.Left-width)/2
	top := area.Top + (area.Bottom-area.Top-height)/2
	return windows.Rect{Left: left, Top: top, Right: left + width, Bottom: top + height}
}

func setMinSize(w webview2.WebView, dpi int32) {
	width, height := scale(minWidth, dpi), scale(minHeight, dpi)
	if area, ok := workArea(); ok {
		width = min(width, area.Right-area.Left)
		height = min(height, area.Bottom-area.Top)
	}
	w.SetSize(int(width), int(height), webview2.HintMin)
}

func moveWindow(hwnd uintptr, r windows.Rect) {
	_, _, _ = procSetWindowPos.Call(hwnd, 0,
		uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
		swpNoZOrder|swpNoActivate)
}

// placeWindow gives a new window its scaled size and minimum, then keeps both
// right when it is dragged to a monitor with a different scale. go-webview2
// ignores WM_DPICHANGED, so the window would otherwise keep its pixel size and
// appear to grow or shrink. WebView2 follows the monitor by itself.
func placeWindow(w webview2.WebView) {
	hwnd := uintptr(w.Window())
	dpi := windowDPI(hwnd)

	setMinSize(w, dpi)
	if area, ok := workArea(); ok {
		width, height := windowSize(dpi)
		moveWindow(hwnd, centered(area, width, height))
	}

	var next uintptr
	next, _, _ = procSetWindowLongPtr.Call(hwnd, gwlpWndProc, windows.NewCallback(
		func(h, msg, wp, lp uintptr) uintptr {
			if msg == wmDPIChanged {
				setMinSize(w, int32(wp&0xffff))
				// lParam points at the rectangle Windows suggests for the new scale.
				moveWindow(h, **(**windows.Rect)(unsafe.Pointer(&lp)))
				return 0
			}
			r, _, _ := procCallWindowProc.Call(next, h, msg, wp, lp)
			return r
		}))
}
