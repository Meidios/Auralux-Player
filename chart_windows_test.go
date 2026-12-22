package main

import (
	"math/rand"
	"runtime"
	"testing"
)

func TestChartSpectrumBounds(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for _, n := range []int{96, 192, 384} {
		live, hold := make([]chartPoint, n), make([]chartPoint, n)
		a, b := make([]chartBezier, n-1), make([]chartBezier, n-1)
		for i := range live {
			x := float32(i) * 727 / float32(n-1)
			y := 400 + 200*rng.Float32()
			gap := 100 * rng.Float32()
			switch i % 9 {
			case 0, 1:
				y, gap = 500, 0
			case 2:
				y, gap = 300, 0
			case 4, 5:
				gap = .001
			}
			live[i], hold[i] = chartPoint{x, y}, chartPoint{x, y - gap}
		}
		spectrumSplines(live, hold, a, b)
		for i, seg := range a {
			check := func(start, end chartPoint, s chartBezier) {
				t.Helper()
				if s.end != end || !(start.x < s.a.x && s.a.x < s.b.x && s.b.x < end.x) ||
					!((start.y <= s.a.y && s.a.y <= s.b.y && s.b.y <= end.y) ||
						(start.y >= s.a.y && s.a.y >= s.b.y && s.b.y >= end.y)) {
					t.Fatalf("%d bands, bin %d: nonmonotone %v %v %v", n, i, start, s, end)
				}
			}
			check(live[i], live[i+1], seg)
			check(hold[i], hold[i+1], b[i])
			// Cubic Bernstein weights are nonnegative. Ordering all four
			// control points at matching x prevents crossing anywhere.
			if seg.a.x != b[i].a.x || seg.b.x != b[i].b.x || seg.a.y < b[i].a.y || seg.b.y < b[i].b.y {
				t.Fatalf("live and hold crossed at %d/%d", i, n)
			}
		}
	}
}

func TestChartLoudnessSubpixelAndSeek(t *testing.T) {
	samples := []LoudnessSample{
		{1.125, -15, -15, -15, 1}, {1.625, -16, -16, -16, 1},
		{2.25, -15.6, -15.6, -15.6, 1},
		{3.25, -30, -30, -30, 2}, {4.25, -31, -31, -31, 2},
	}
	data := buildHistoryWindows(samples[:1], samples[1:], 0, 10, makeRect(20, 10, 11, 60), -60, 0)
	for _, c := range []historyCurve{data.momentary, data.shortTerm, data.integrated} {
		if len(c.segments) != 2 || len(c.segments[0]) != 2 || len(c.segments[1]) != 2 {
			t.Fatal("lost segment boundary", c.segments)
		}
		p, q := c.segments[0][0], c.segments[0][1]
		if p != (chartPoint{21.375, 25.5}) || q.x != 22.25 || q.y <= p.y || q.y-p.y > .11 {
			t.Fatal("rounded away a shallow slope", p, q)
		}
		if c.ranges[0] != (historyRange{21, 25, 26}) || data.buckets[1].time != 1.625 {
			t.Fatal("lost range or timestamp")
		}
	}
}

func TestChartBackground(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	dc, pix := testSurface(t, 120, 120)
	var c nativeCanvas
	defer c.close()
	r := makeRect(6, 6, 90, 90)
	for _, v := range []byte{70, 130, 190} {
		fill(dc, r, rgb(10, 15, v))
		if !c.plot(dc, r, 96, func(p *nativeCanvas) { p.circle(chartPoint{35, 35}, 3, rgb(100, 150, 200), true) }) {
			t.Fatal("DC")
		}
		modGdi32.NewProc("GdiFlush").Call()
		if got := pix[(15*120+15)*4]; got != v {
			t.Fatalf("background %d want %d", got, v)
		}
		if pix[(35*120+35)*4] != 200 {
			t.Fatal("misplaced peak marker")
		}
	}
}

func TestChartAntialiasingAtScale(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	defer setTheme(0)
	var a App
	defer a.scopeCanvas.close()
	defer a.scopeGrid.close()
	defer a.historyCanvas.close()
	defer a.spectrumCanvas.close()
	const size = 256
	dc, pixels := testSurface(t, size, size)
	flush := modGdi32.NewProc("GdiFlush")
	for _, dpi := range []uint32{96, 120, 144, 168, 192} {
		a.dpi = dpi
		scale := func(x int32) int32 { return scaleDPI(x, dpi) }
		checkEdge := func(label string, box RECT, solid ...uint32) {
			t.Helper()
			flush.Call()
			mixed := 0
			for y := scale(box.Top); y < scale(box.Bottom); y++ {
			nextPixel:
				for x := scale(box.Left); x < scale(box.Right); x++ {
					i := (y*size + x) * 4
					color := rgb(pixels[i+2], pixels[i+1], pixels[i])
					for _, col := range solid {
						if color == col {
							continue nextPixel
						}
					}
					mixed++
				}
			}
			if mixed < 6 {
				t.Fatalf("%s at %d DPI: only %d blended pixels", label, dpi, mixed)
			}
		}
		for _, theme := range []int{0, 1} {
			setTheme(theme)
			fill(dc, makeRect(0, 0, size, size), cSurfaceDeep)
			for mode := 0; mode <= 2; mode++ {
				a.stereoMode = mode
				a.drawScopeGrid(dc, 64, 64, 52)
				if a.scopeGrid.dc == 0 {
					t.Fatal("scope fallback")
				}
				checkEdge("scope", RECT{13, 13, 115, 60}, cSurfaceDeep, cGrid, cGridStrong)
				if mode == 2 {
					for y := scale(67); y < scale(114); y++ {
						for x := scale(15); x < scale(114); x++ {
							i := (y*size + x) * 4
							if rgb(pixels[i+2], pixels[i+1], pixels[i]) != cSurfaceDeep {
								t.Fatalf("polar grid below baseline at %d DPI", dpi)
							}
						}
					}
				}
			}
			fill(dc, makeRect(0, 0, size, size), cSurfaceDeep)
			if !a.historyCanvas.plot(dc, RECT{8, 8, 120, 45}, dpi, func(c *nativeCanvas) {
				c.historyTrace(historyCurve{segments: [][]chartPoint{{{12, 28.4}, {115, 21.15}}}}, cText, 1.15)
			}) || !a.spectrumCanvas.plot(dc, RECT{8, 48, 120, 120}, dpi, func(c *nativeCanvas) {
				c.spectrumTrace(chartPoint{12, 102}, []chartBezier{{chartPoint{35, 102}, chartPoint{65, 60}, chartPoint{95, 60}}}, 112, cSpecLine, true)
				c.circle(chartPoint{95, 60}, 3, cLink, true)
			}) {
				t.Fatal("chart fallback")
			}
			checkEdge("history", RECT{15, 16, 110, 35}, cSurfaceDeep, cText, cHistoryOutline)
			checkEdge("spectrum", RECT{16, 55, 87, 110}, cSurfaceDeep, cSpecLine, cSpecFill)
			checkEdge("peak", RECT{91, 56, 100, 65}, cSurfaceDeep, cSpecLine, cSpecFill, cLink)
		}
		a.historyCanvas.discard()
		a.spectrumCanvas.discard()
	}
}
