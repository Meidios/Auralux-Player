package main

import "math"

type scopeGridKey struct {
	radius                   int32
	dpi                      uint32
	mode                     int
	background, grid, strong uint32
}

type scopeGridCache struct {
	bitmapLayer
	key scopeGridKey
}

// Draw the reference grid separately from the audio-driven phosphor layer.
func (a *App) drawScopeGrid(dc uintptr, cx, cy, rad int32) {
	key := scopeGridKey{rad, a.currentDPI(), a.stereoMode, cSurfaceDeep, cGrid, cGridStrong}
	cache := &a.scopeGrid
	offset := rad + 2
	size := 2*offset + 1
	side := scaleDPI(size, key.dpi)
	if cache.key != key || a.scopeCanvas.unavailable {
		cache.close()
	}
	if cache.dc == 0 && !a.scopeCanvas.unavailable {
		if cache.allocate(dc, side, side) {
			fill(cache.dc, makeRect(0, 0, side, side), cSurfaceDeep)
			if a.scopeCanvas.plot(cache.dc, makeRect(0, 0, size, size), key.dpi, func(c *nativeCanvas) {
				a.renderScopeGrid(cache.dc, c, offset, offset, rad)
			}) {
				cache.key = key
			} else {
				cache.close()
			}
		} else {
			cache.close()
		}
	}
	if cache.dc != 0 {
		// Copy at physical resolution, without filtering the antialiased grid again.
		if saved, _, _ := procSaveDC.Call(dc); saved != 0 {
			procSetMapMode.Call(dc, MM_TEXT)
			x, y := scaleDPI(cx-offset, key.dpi), scaleDPI(cy-offset, key.dpi)
			ok, _, _ := procBitBlt.Call(dc, uintptr(x), uintptr(y), uintptr(side), uintptr(side), cache.dc, 0, 0, SRCCOPY)
			procRestoreDC.Call(dc, saved)
			if ok != 0 {
				return
			}
		}
	}
	a.renderScopeGrid(dc, nil, cx, cy, rad)
}

func (a *App) renderScopeGrid(dc uintptr, c *nativeCanvas, cx, cy, rad int32) {
	center := chartPoint{float32(cx), float32(cy)}
	r := float32(rad)
	point := func(x, y float32) chartPoint { return chartPoint{center.x + x, center.y + y} }
	axis := func(p, q chartPoint, col uint32) {
		if c != nil {
			c.gridLine(p, q, col)
		} else {
			start, end := p.pixel(), q.pixel()
			line(dc, start.X, start.Y, end.X, end.Y, col, 1)
		}
	}
	ring := func(radius float32, col uint32) {
		if c != nil {
			c.circle(center, radius, col, false)
		} else if a.stereoMode == 2 {
			drawArcStroke(dc, float64(cx), float64(cy), float64(radius), math.Pi, 2*math.Pi, col, 1, 40)
		} else {
			rr := int32(radius)
			strokeEllipse(dc, RECT{cx - rr, cy - rr, cx + rr, cy + rr}, col, 1)
		}
	}
	if a.stereoMode == 2 {
		// Clip true circles at the equator for the polar semicircles.
		if c != nil {
			c.clipUpperHalf(cx, cy, rad)
		}
		for _, rr := range []float32{r / 3, 2 * r / 3, r} {
			ring(rr, cGridStrong)
		}
		if c != nil {
			c.popClip()
		}
		axis(point(-r, 0), point(r, 0), cGridStrong)
		for _, deg := range []float64{210, 240, 270, 300, 330} {
			angle := deg * math.Pi / 180
			axis(center, point(r*float32(math.Cos(angle)), r*float32(math.Sin(angle))), cGrid)
		}
		return
	}

	horizontal, diagonal := cGrid, cGridStrong
	if a.stereoMode == 1 {
		horizontal, diagonal = cGridStrong, cGrid
		diamond := func(rr float32, col uint32) {
			top, right, bottom, left := point(0, -rr), point(rr, 0), point(0, rr), point(-rr, 0)
			axis(top, right, col)
			axis(right, bottom, col)
			axis(bottom, left, col)
			axis(left, top, col)
		}
		diamond(r, cGridStrong)
		diamond(r/2, cGrid)
	} else {
		ring(r, cGridStrong)
		ring(r*.58, cGrid)
	}
	axis(point(0, -r), point(0, r), cGridStrong)
	axis(point(-r, 0), point(r, 0), horizontal)
	d := r / math.Sqrt2
	axis(point(-d, -d), point(d, d), diagonal)
	axis(point(-d, d), point(d, -d), diagonal)
}
