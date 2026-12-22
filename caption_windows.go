package main

import "unsafe"

const (
	captionWidth int32 = 46
	htClient           = 1
	htCaption          = 2
	htMinButton        = 8
	htMaxButton        = 9
	htClose            = 20
)

var windowZoomed = modUser32.NewProc("IsZoomed")

func maximized(hwnd uintptr) bool {
	ok, _, _ := windowZoomed.Call(hwnd)
	return ok != 0
}

var captionHits = [...]uintptr{htMinButton, htMaxButton, htClose}

func (l Layout) captionButton(i int) RECT {
	return makeRect(l.SettingsBtn.Right+int32(i)*captionWidth, 0, captionWidth, toolbarHeight)
}

func (l Layout) headerHit(x, y int32) uintptr {
	if !pointInRect(x, y, l.Header) {
		return htClient
	}
	for i, hit := range captionHits {
		if pointInRect(x, y, l.captionButton(i)) {
			return hit
		}
	}
	for _, r := range []RECT{l.SettingsBtn, l.LibraryBtn, l.UpdateBtn} {
		if pointInRect(x, y, r) {
			return htClient
		}
	}
	return htCaption
}

func (a *App) drawWindowButtons(dc uintptr) {
	l := a.layout
	names := [...]string{"work_minimize", "work_maximize", "work_close"}
	if maximized(a.hwnd) {
		names[1] = "work_restore"
	}
	for i, hit := range captionHits {
		box := l.captionButton(i)
		ink := cText
		if a.captionHot == hit {
			bg := cHover
			if a.captionDown == hit {
				bg = cPressed
			}
			if hit == htClose {
				bg, ink = rgb(196, 43, 28), rgb(255, 255, 255)
				if a.captionDown == hit {
					bg = rgb(157, 34, 22)
				}
			}
			fill(dc, box, bg)
		}
		a.vector(dc, names[i], names[i], box, 16, ink)
	}
}

func (a *App) captionHover(hit uintptr) {
	if hit != htMinButton && hit != htMaxButton && hit != htClose {
		hit = 0
	}
	if a.captionHot != hit {
		a.captionHot = hit
		a.invalidateDynamic(dirtyHeader, a.layout.Header)
	}
}

// Keep WS_OVERLAPPEDWINDOW for native resizing, Snap, system commands and
// placement. Only the title strip becomes part of the painted client area.
func (a *App) frameMessage(hwnd uintptr, msg uint32, wp, lp uintptr) (bool, uintptr) {
	switch msg {
	case 0x83: // WM_NCCALCSIZE
		if lp != 0 {
			r := (*RECT)(unsafe.Pointer(lp))
			outer := *r
			procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
			r.Top = outer.Top
			if maximized(hwnd) {
				r.Top += outer.Bottom - r.Bottom
			}
			return true, 0
		}
	case 0x84: // WM_NCHITTEST
		pt := POINT{int32(int16(lp)), int32(int16(lp >> 16))}
		procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
		var client RECT
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client)))
		if !pointInRect(pt.X, pt.Y, client) {
			break
		}
		x, y := a.physicalToLogicalPoint(pt.X, pt.Y)
		if y < 5 && !maximized(hwnd) {
			if x < 7 {
				return true, 13
			}
			if x >= a.layout.Client.Right-7 {
				return true, 14
			}
			return true, 12
		}
		if y < toolbarHeight {
			return true, a.layout.headerHit(min(x, a.layout.Header.Right-1), y)
		}
		return true, htClient
	case 0xa0: // WM_NCMOUSEMOVE
		if a.captionHot == 0 && (wp == htMinButton || wp == htMaxButton || wp == htClose) {
			t := TRACKMOUSEEVENT{DwFlags: TME_LEAVE | 0x10, HwndTrack: hwnd}
			t.CbSize = uint32(unsafe.Sizeof(t))
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&t)))
		}
		a.captionHover(wp)
	case 0x2a2: // WM_NCMOUSELEAVE
		a.captionHover(0)
	case 0xa1, 0xa3: // WM_NCLBUTTONDOWN / WM_NCLBUTTONDBLCLK
		if wp == htMinButton || wp == htMaxButton || wp == htClose {
			a.captionDown, a.captionHot = wp, wp
			procSetCapture.Call(hwnd)
			a.invalidateDynamic(dirtyHeader, a.layout.Header)
			return true, 0
		}
	case WM_MOUSEMOVE, WM_LBUTTONUP:
		if a.captionDown != 0 {
			x, y := a.mousePoint(lp)
			hit := a.layout.headerHit(x, y)
			a.captionHover(hit)
			if msg == WM_LBUTTONUP {
				down := a.captionDown
				procReleaseCapture.Call()
				if hit == down {
					cmd := uintptr(0xf020) // SC_MINIMIZE
					if hit == htClose {
						cmd = 0xf060
					}
					if hit == htMaxButton {
						cmd = 0xf030
						if maximized(hwnd) {
							cmd = 0xf120
						}
					}
					postMessage(hwnd, 0x112, cmd, 0)
				}
			}
			return true, 0
		}
	case 0x215: // WM_CAPTURECHANGED, including cancellation
		if a.captionDown != 0 {
			a.captionDown, a.captionHot = 0, 0
			a.invalidateDynamic(dirtyHeader, a.layout.Header)
		}
	}
	return false, 0
}
