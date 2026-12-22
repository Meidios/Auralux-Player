package main

import (
	"bytes"
	"math"
	"runtime"
	"testing"
)

func TestWaveCachePixelParity(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	old := theApp
	a := newWorkspace()
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old; setTheme(0) }()
	a.waveform = make([]WavePoint, 1200)
	for i := range a.waveform {
		p := &a.waveform[i]
		amp := float32(.1 + .6*math.Abs(math.Sin(float64(i)*.061)))
		if i%103 == 0 {
			amp = 1
		}
		p.MinL, p.MaxL, p.MinR, p.MaxR = -amp, amp, -amp*.5, amp*.66
		p.Bands[i/77%waveformBandCount] = 1
	}
	for index, dpi := range []uint32{96, 120, 144, 168, 192} {
		a.setDPI(dpi)
		a.themeMode = index % 2
		setTheme(a.themeMode)
		a.destroyWaveBrushes()
		w, h := scaleDPI(1181, dpi), scaleDPI(721, dpi)
		a.backW, a.backH = w, h
		dc, buf := testSurface(t, w, h)
		lw, lh := unscaleDPI(w, dpi), unscaleDPI(h, dpi)
		procSetMapMode.Call(dc, MM_ANISOTROPIC)
		procSetWindowExtEx.Call(dc, uintptr(lw), uintptr(lh), 0)
		procSetViewportExtEx.Call(dc, uintptr(w), uintptr(h), 0)
		a.layout = a.calculateLayout(RECT{Right: lw, Bottom: lh})
		r := a.wavePlotRect()
		a.hover = POINT{r.Left + 70, r.Top + 48}
		for j, pos := range []float64{.0, .417, 1, .62} {
			a.waveChannels = 1 + j%2
			a.waveZoom = 1 + j/3
			a.waveOffset = .23
			a.frame = transportFrame{duration: 1, position: pos}
			a.drawWavePanel(dc)
			modGdi32.NewProc("GdiFlush").Call()
			want := bytes.Clone(buf)
			a.drawWavePanel(dc)
			modGdi32.NewProc("GdiFlush").Call()
			if a.waveLayers.played.dc == 0 {
				t.Fatal("cache not created")
			}
			if !bytes.Equal(want, buf) {
				count, first := 0, -1
				for i := range buf {
					if want[i] != buf[i] {
						if first < 0 {
							first = i
						}
						count++
					}
				}
				t.Errorf("dpi=%d pos=%f mismatched=%d first=%d,%d want=%d got=%d", dpi, pos, count, first/4%int(w), first/4/int(w), want[first], buf[first])
			}
		}
	}
	a.waveLayers.close()
	if a.waveLayers.played.dc != 0 || a.waveLayers.future.bitmap != 0 || a.waveLayers.key.first != nil {
		t.Error("retained resources")
	}
}
