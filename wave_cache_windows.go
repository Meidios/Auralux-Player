package main

import "math"

// File waveforms are immutable after publication. The pointer also keeps the
// allocation alive, so a new track can't accidentally reuse the same key.
type waveLayerKey struct {
	first                  *WavePoint
	count, channels, theme int
	plot                   RECT
	start, end             float64
	dpi                    uint32
	width, height          int32
}

type bitmapLayer struct{ dc, bitmap, original uintptr }
type waveLayer struct{ bitmapLayer }
type waveLayers struct {
	key            waveLayerKey
	played, future waveLayer
	clips          int
}

var setViewportOrigin = modGdi32.NewProc("SetViewportOrgEx")

func (l *bitmapLayer) close() {
	if l.dc != 0 {
		if l.original != 0 {
			selectObject(l.dc, l.original)
		}
		procDeleteDC.Call(l.dc)
	}
	if l.bitmap != 0 {
		deleteObject(l.bitmap)
	}
	*l = bitmapLayer{}
}
func (c *waveLayers) close() {
	c.played.close()
	c.future.close()
	c.key = waveLayerKey{}
}

func (l *waveLayer) create(dc uintptr, k waveLayerKey) bool {
	// Match the backbuffer's logical mapping, including fractional DPI.
	// Keep two physical pixels of padding for edge rounding.
	lw, lh := unscaleDPI(k.width, k.dpi), unscaleDPI(k.height, k.dpi)
	if lw <= 0 || lh <= 0 {
		return false
	}
	w := scaleDPI(rectW(k.plot), k.dpi) + 4
	h := scaleDPI(rectH(k.plot), k.dpi) + 4
	if !l.allocate(dc, w, h) {
		return false
	}
	if ok, _, _ := procSetMapMode.Call(l.dc, MM_ANISOTROPIC); ok == 0 {
		return false
	}
	if ok, _, _ := procSetWindowExtEx.Call(l.dc, uintptr(lw), uintptr(lh), 0); ok == 0 {
		return false
	}
	if ok, _, _ := procSetViewportExtEx.Call(l.dc, uintptr(k.width), uintptr(k.height), 0); ok == 0 {
		return false
	}
	x, y := 2-scaleDPI(k.plot.Left, k.dpi), 2-scaleDPI(k.plot.Top, k.dpi)
	ok, _, _ := setViewportOrigin.Call(l.dc, uintptr(x), uintptr(y), 0)
	return ok != 0
}

func (l *bitmapLayer) allocate(dc uintptr, w, h int32) bool {
	if w <= 4 || h <= 4 || int64(w)*int64(h) > 4*1024*1024 {
		return false
	}
	l.dc, _, _ = procCreateCompatibleDC.Call(dc)
	if l.dc == 0 {
		return false
	}
	l.bitmap, _, _ = procCreateCompatibleBitmap.Call(dc, uintptr(w), uintptr(h))
	if l.bitmap == 0 {
		return false
	}
	l.original = selectObject(l.dc, l.bitmap)
	return l.original != 0
}

func (l *waveLayer) blit(dc uintptr, r RECT) bool {
	if rectW(r) <= 0 {
		return true
	}
	ok, _, _ := procBitBlt.Call(dc, uintptr(r.Left), uintptr(r.Top), uintptr(rectW(r)), uintptr(rectH(r)), l.dc, uintptr(r.Left), uintptr(r.Top), SRCCOPY)
	return ok != 0
}

func (c *waveLayers) draw(dc uintptr, k waveLayerKey, pos float64, render func(uintptr, float64) int) int {
	// During resize and pan the key changes every frame. Build layers only
	// once a view is requested twice, so dragging never does double work.
	if c.key != k {
		c.close()
		c.key = k
		return render(dc, pos)
	}
	if c.played.dc == 0 {
		if !c.played.create(dc, k) || !c.future.create(dc, k) {
			c.close()
			return render(dc, pos)
		}
		for _, layer := range []waveLayer{c.played, c.future} {
			fill(layer.dc, k.plot, cSurfaceDeep)
			strokeRound(layer.dc, k.plot, 4, cGrid, 1)
			for _, lane := range waveformLanes(k.plot, k.channels) {
				y := lane.Top + rectH(lane)/2
				line(layer.dc, lane.Left, y, lane.Right, y, cClipGuide, 1)
			}
		}
		c.clips = render(c.played.dc, 1)
		render(c.future.dc, -1)
	}
	// Compare pixel centres just like the uncached path.
	lane := waveformLanes(k.plot, k.channels)[0]
	fraction := max(0.0, min(1.0, (pos-k.start)/(k.end-k.start)))
	boundary := lane.Left + int32(math.Floor(fraction*float64(rectW(lane))+.5))
	left, right := inflateRect(k.plot, -1, -1), inflateRect(k.plot, -1, -1)
	left.Right, right.Left = boundary, boundary
	if !c.played.blit(dc, left) || !c.future.blit(dc, right) {
		c.close()
		return render(dc, pos)
	}
	return c.clips
}
