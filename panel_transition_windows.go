package main

import "time"

// A temporary presentation layer covers only the affected strip. Never
// composite it into the analysis backbuffer, or into a cached waveform.
type panelTransition struct {
	dc, bitmap, original uintptr
	bounds, pixels       RECT
	fade                 transition
	direction            int32
	opening              bool
	panel                bool
	shown                float64
}

func (p *panelTransition) close() {
	if p.dc != 0 {
		if p.original != 0 {
			selectObject(p.dc, p.original)
		}
		procDeleteDC.Call(p.dc)
	}
	deleteObject(p.bitmap)
	*p = panelTransition{}
}
func (a *App) startPanelTransition(bounds RECT, direction int32, opening bool, d time.Duration, now time.Time) {
	p := &a.motion.overlay
	previous := *p
	*p = panelTransition{}
	defer previous.close()
	if !a.motion.enabled || a.backDC == 0 || a.backBitmap == 0 || a.minimized {
		return
	}
	r := a.logicalToPhysicalRect(bounds)
	r.Left = max(0, r.Left)
	r.Top = max(0, r.Top)
	r.Right = min(a.backW, r.Right)
	r.Bottom = min(a.backH, r.Bottom)
	w, h := rectW(r), rectH(r)
	if w <= 0 || h <= 0 || int64(w)*int64(h) > 4*1024*1024 {
		return
	}
	p.dc, _, _ = procCreateCompatibleDC.Call(a.backDC)
	if p.dc == 0 {
		return
	}
	p.bitmap, _, _ = procCreateCompatibleBitmap.Call(a.backDC, uintptr(w), uintptr(h))
	if p.bitmap == 0 {
		p.close()
		return
	}
	p.original = selectObject(p.dc, p.bitmap)
	if p.original == 0 {
		p.close()
		return
	}
	p.panel = direction != 0
	reversing := previous.dc != 0 && previous.pixels == r && previous.opening != opening
	if reversing {
		// Reuse the last presented pixels without applying a second translation.
		direction = 0
	}
	if !opening || direction == 0 {
		ok, _, _ := procBitBlt.Call(p.dc, 0, 0, uintptr(w), uintptr(h), a.backDC, uintptr(r.Left), uintptr(r.Top), SRCCOPY)
		if ok == 0 {
			p.close()
			return
		}
	}
	if reversing {
		ok, _, _ := setViewportOrigin.Call(p.dc, uintptr(-r.Left), uintptr(-r.Top), 0)
		if ok == 0 {
			p.close()
			return
		}
		previous.present(a, p.dc, r, previous.shown)
		setViewportOrigin.Call(p.dc, 0, 0, 0)
	}
	if !opening {
		d = d * 4 / 5
	}
	p.bounds, p.pixels, p.direction, p.opening = bounds, r, direction, opening
	p.fade = transition{now, d, 0, 1}
}

func (p *panelTransition) present(a *App, dc uintptr, paint RECT, t float64) {
	if p.dc == 0 || dc == a.backDC || !rectsOverlap(p.pixels, paint) {
		return
	}
	p.shown = t
	if t >= 1 {
		return
	}
	r := p.pixels
	x, y, w, h := r.Left, r.Top, rectW(r), rectH(r)
	src, sx, sy := p.dc, int32(0), int32(0)
	opacity := 1 - t
	saved, _, _ := procSaveDC.Call(dc)
	if saved == 0 {
		return
	}
	defer procRestoreDC.Call(dc, saved)
	procIntersectClipRect.Call(dc, uintptr(paint.Left), uintptr(paint.Top), uintptr(paint.Right), uintptr(paint.Bottom))
	procIntersectClipRect.Call(dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
	if p.panel {
		// The old text and newly expanded graph must never share a frame.
		// At cubic ease-out .65 is about 30% of the elapsed duration.
		const split = .65
		fill(dc, r, cBG)
		switch {
		case p.opening && p.direction != 0:
			src, sx, sy = a.backDC, x, y
			opacity = t
			x += p.direction * int32(float64(scaleDPI(12, a.currentDPI()))*(1-t)+.5)
		case t < split:
			opacity = 1 - t/split
			x += p.direction * int32(float64(scaleDPI(8, a.currentDPI()))*t/split+.5)
		default:
			src, sx, sy = a.backDC, x, y
			opacity = (t - split) / (1 - split)
		}
	}
	// AC_SRC_OVER, uniform opacity, no per-pixel alpha in a Win32 DDB.
	alpha := uintptr(opacity*255+.5) << 16
	ok, _, _ := procAlphaBlend.Call(dc, uintptr(x), uintptr(y), uintptr(w), uintptr(h), src, uintptr(sx), uintptr(sy), uintptr(w), uintptr(h), alpha)
	if ok == 0 {
		procBitBlt.Call(dc, uintptr(r.Left), uintptr(r.Top), uintptr(w), uintptr(h), a.backDC, uintptr(r.Left), uintptr(r.Top), SRCCOPY)
		p.close()
	}
}
