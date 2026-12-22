package main

import (
	"syscall"
	"unsafe"
)

const settingsTitleHeight = 38

var (
	dwmFrame      = modDwmapi.NewProc("DwmExtendFrameIntoClientArea")
	dwmWindowProc = modDwmapi.NewProc("DwmDefWindowProc")
	dwmAttribute  = modDwmapi.NewProc("DwmGetWindowAttribute")
	settingsUX    = syscall.NewLazyDLL("uxtheme.dll")
	beginBuffer   = settingsUX.NewProc("BeginBufferedPaint")
	endBuffer     = settingsUX.NewProc("EndBufferedPaint")
	bufferAlpha   = settingsUX.NewProc("BufferedPaintSetAlpha")
	clearBuffer   = settingsUX.NewProc("BufferedPaintClear")
)

// Keep WS_CAPTION, WS_THICKFRAME and WS_SYSMENU for the native close button,
// resizing and system commands. The title itself belongs to the client.
func (s *settingsWindow) extendFrame() {
	margins := [4]int32{0, 0, s.scale(settingsTitleHeight), 0}
	dwmFrame.Call(s.hwnd, uintptr(unsafe.Pointer(&margins)))
	procDwmSetWindowAttribute.Call(s.hwnd, 35, uintptr(unsafe.Pointer(&cHeader)), unsafe.Sizeof(cHeader))
}

func (s *settingsWindow) frameHit(hwnd, lp uintptr) uintptr {
	pt := POINT{int32(int16(lp)), int32(int16(lp >> 16))}
	procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	var r RECT
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	u := s.scale
	left, right := pt.X < u(6), pt.X >= r.Right-u(6)
	top, bottom := pt.Y < u(5), pt.Y >= r.Bottom-u(6)
	switch {
	case top && left:
		return 13
	case top && right:
		return 14
	case bottom && left:
		return 16
	case bottom && right:
		return 17
	case top:
		return 12
	case bottom:
		return 15
	case left:
		return 10
	case right:
		return 11
	case pt.Y < u(settingsTitleHeight):
		return htCaption
	default:
		return htClient
	}
}

// Only the native caption button is glass. GDI text clears alpha, so make
// the completed title opaque before punching out the DWM-owned rectangle.
func (s *settingsWindow) paintTitle(dc uintptr, client RECT, glass bool) {
	u := s.scale
	bar := RECT{0, 0, client.Right, u(settingsTitleHeight)}
	var mem uintptr
	buf, _, _ := beginBuffer.Call(dc, uintptr(unsafe.Pointer(&bar)), 2, 0, uintptr(unsafe.Pointer(&mem)))
	if buf == 0 {
		mem = dc
	}
	fill(mem, bar, cHeader)
	text(mem, tr("设置"), RECT{u(24), 0, bar.Right - u(50), bar.Bottom}, s.title, cText, DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	if buf == 0 {
		return
	}
	bufferAlpha.Call(buf, 0, 255)
	var button RECT
	if glass {
		// DWM reports an inset for the standard resize frame, even with
		// our edge-to-edge client. Anchor Close to the visible right edge.
		width, height := u(captionWidth), bar.Bottom
		if hr, _, _ := dwmAttribute.Call(s.hwnd, 5, uintptr(unsafe.Pointer(&button)), unsafe.Sizeof(button)); hr == 0 && rectW(button) > 0 && rectH(button) > 0 {
			width = min(width, rectW(button))
			height = min(height, button.Bottom)
		}
		button = RECT{bar.Right - width, 0, bar.Right, height}
		clearBuffer.Call(buf, uintptr(unsafe.Pointer(&button)))
	}
	endBuffer.Call(buf, 1)
}
