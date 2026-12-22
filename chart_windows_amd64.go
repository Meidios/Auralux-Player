package main

import (
	"math"
	"syscall"
	"unsafe"
)

// D2D1_POINT_2F and D2D1_BEZIER_SEGMENT, in logical plot coordinates.
type chartPoint struct{ x, y float32 }
type chartBezier struct{ a, b, end chartPoint }

func (p chartPoint) pixel() POINT {
	return POINT{int32(math.Round(float64(p.x))), int32(math.Round(float64(p.y)))}
}

// Windows x64 passes an eight-byte point by value.
func (p chartPoint) packed() uintptr {
	return uintptr(math.Float32bits(p.x)) | uintptr(math.Float32bits(p.y))<<32
}

// Each chart has its own DC target. Bind only the plot, leaving the GDI
// scales, labels and controls outside it. Integer samples sit at pixel centers.
func (c *nativeCanvas) plot(dc uintptr, bounds RECT, dpi uint32, paint func(*nativeCanvas)) bool {
	return c.draw(dc, bounds, dpi, func(p *nativeCanvas) {
		m := [6]float32{1, 0, 0, 1, .5 - float32(bounds.Left), .5 - float32(bounds.Top)}
		syscall.SyscallN(p.target.v[30], p.target.addr(), uintptr(unsafe.Pointer(&m))) // SetTransform
		paint(p)
	})
}

// ID2D1Factory::CreatePathGeometry, ID2D1PathGeometry::Open and
// ID2D1SimplifiedGeometrySink::Close. Release both interfaces on every frame.
func (c *nativeCanvas) path(build func(*nativeObject), paint func(*nativeObject)) {
	var geometry, sink *nativeObject
	hr, _, _ := syscall.SyscallN(c.factory.v[10], c.factory.addr(), uintptr(unsafe.Pointer(&geometry)))
	if failed(hr) {
		c.drawFailed = true
		return
	}
	defer releaseNative(geometry)
	hr, _, _ = syscall.SyscallN(geometry.v[17], geometry.addr(), uintptr(unsafe.Pointer(&sink)))
	if failed(hr) {
		c.drawFailed = true
		return
	}
	defer releaseNative(sink)
	build(sink)
	hr, _, _ = syscall.SyscallN(sink.v[9], sink.addr())
	if failed(hr) {
		c.drawFailed = true
		return
	}
	paint(geometry)
}

func (c *nativeCanvas) stroke(geometry *nativeObject, col uint32, width float32) {
	if b := c.brush(col); b != nil {
		syscall.SyscallN(c.target.v[22], c.target.addr(), geometry.addr(), b.addr(), uintptr(math.Float32bits(width)), 0)
	}
}

func (c *nativeCanvas) historyTrace(curve historyCurve, col uint32, width float32) {
	if len(curve.segments) == 0 {
		return
	}
	c.path(func(s *nativeObject) {
		syscall.SyscallN(s.v[4], s.addr(), 2) // FORCE_ROUND_LINE_JOIN
		for _, seg := range curve.segments {
			syscall.SyscallN(s.v[5], s.addr(), seg[0].packed(), 1) // hollow
			syscall.SyscallN(s.v[6], s.addr(), uintptr(unsafe.Pointer(&seg[1])), uintptr(len(seg)-1))
			syscall.SyscallN(s.v[8], s.addr(), 0) // open
		}
	}, func(g *nativeObject) {
		c.stroke(g, cHistoryOutline, width+1.5)
		c.stroke(g, col, width)
	})
}

// Limit each tangent to the smaller same-sign step. The resulting cubic
// passes through the measured bin centers without inventing extrema.
func binTangent(points []chartPoint, i int) float32 {
	if i == 0 || i == len(points)-1 {
		return 0
	}
	left, right := points[i].y-points[i-1].y, points[i+1].y-points[i].y
	if left > 0 && right > 0 {
		return min(left, right)
	}
	if left < 0 && right < 0 {
		return max(left, right)
	}
	return 0
}

func spectrumSplines(live, hold []chartPoint, a, b []chartBezier) {
	for i, p := range live {
		q := hold[i]
		d, e := binTangent(live, i)/3, binTangent(hold, i)/3
		// Keep both control polygons ordered even where the traces touch.
		gap := p.y - q.y
		if delta := max(d-e, e-d); delta > gap {
			d, e = d*(gap/delta), e*(gap/delta)
		}
		if i > 0 {
			x := p.x - (p.x-live[i-1].x)/3
			a[i-1].b, a[i-1].end = chartPoint{x, p.y - d}, p
			b[i-1].b, b[i-1].end = chartPoint{x, q.y - e}, q
		}
		if i < len(live)-1 {
			x := p.x + (live[i+1].x-p.x)/3
			a[i].a, b[i].a = chartPoint{x, p.y + d}, chartPoint{x, q.y + e}
		}
	}
}

func (c *nativeCanvas) spectrumTrace(start chartPoint, segments []chartBezier, bottom float32, col uint32, filled bool) {
	c.path(func(s *nativeObject) {
		syscall.SyscallN(s.v[5], s.addr(), start.packed(), 0)
		syscall.SyscallN(s.v[7], s.addr(), uintptr(unsafe.Pointer(&segments[0])), uintptr(len(segments)))
		if filled {
			// The filled area and its contour share exactly the same edge.
			base := [2]chartPoint{{segments[len(segments)-1].end.x, bottom}, {start.x, bottom}}
			syscall.SyscallN(s.v[4], s.addr(), 1) // FORCE_UNSTROKED
			syscall.SyscallN(s.v[6], s.addr(), uintptr(unsafe.Pointer(&base)), 2)
			syscall.SyscallN(s.v[8], s.addr(), 1)
		} else {
			syscall.SyscallN(s.v[8], s.addr(), 0)
		}
	}, func(g *nativeObject) {
		if filled {
			if b := c.brush(cSpecFill); b != nil {
				syscall.SyscallN(c.target.v[23], c.target.addr(), g.addr(), b.addr(), 0)
			}
		}
		c.stroke(g, col, 1.15)
	})
}

func (c *nativeCanvas) circle(p chartPoint, radius float32, col uint32, filled bool) {
	b := c.brush(col)
	if b == nil {
		return
	}
	ellipse := [4]float32{p.x, p.y, radius, radius}
	if filled {
		syscall.SyscallN(c.target.v[21], c.target.addr(), uintptr(unsafe.Pointer(&ellipse)), b.addr())
	} else {
		syscall.SyscallN(c.target.v[20], c.target.addr(), uintptr(unsafe.Pointer(&ellipse)), b.addr(), uintptr(math.Float32bits(1)), 0)
	}
}

func (c *nativeCanvas) clipUpperHalf(cx, cy, r int32) {
	clip := [4]float32{float32(cx - r - 2), float32(cy - r - 2), float32(cx + r + 2), float32(cy)}
	syscall.SyscallN(c.target.v[45], c.target.addr(), uintptr(unsafe.Pointer(&clip)), 1)
}

func (c *nativeCanvas) popClip() {
	syscall.SyscallN(c.target.v[46], c.target.addr())
}

func (c *nativeCanvas) gridLine(a, b chartPoint, col uint32) {
	if brush := c.brush(col); brush != nil {
		syscall.SyscallN(c.target.v[15], c.target.addr(), a.packed(), b.packed(), brush.addr(), uintptr(math.Float32bits(1)), 0)
	}
}
