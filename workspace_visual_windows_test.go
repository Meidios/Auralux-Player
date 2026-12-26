package main

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func TestWorkspaceSidePanels(t *testing.T) {
	a := newPlaylistTestApp()
	a.engine = newAudioEngine()
	a.playlistWidth, a.rightWidth = 282, 414
	for _, width := range []int32{1064, 1180, 1500, 2140} {
		for _, height := range []int32{583, 720, 900} {
			a.layout = a.calculateLayout(RECT{Right: width, Bottom: height})
			original := a.layout
			for _, hidden := range []bool{true, false} {
				a.toggleLibrary()
				l := a.layout
				if rectW(l.Center) < 520 || l.Center.Top != toolbarHeight || l.Routing.Left != l.Right.Left || l.Routing.Right != l.Right.Right || l.PlayModeBtn.Right >= l.Speaker.Left {
					t.Fatal(l)
				}
				if rectW(l.Right) < 318 || rectW(l.Meter) == 0 || a.libraryHidden != hidden || hidden != (rectW(l.Playlist) == 0) {
					t.Fatal("panel status")
				}
				if _, _, _, ok := stereoLineGeometry(l.Stereo, 96); !ok {
					t.Fatal("no scope", l.Stereo)
				}
				for _, v := range a.controls() {
					if rectW(v.r) < 1 || rectH(v.r) < 1 || v.r.Right > width || v.r.Bottom > height {
						t.Fatal("invalid keyboard target", v)
					}
				}
			}
			if a.layout != original {
				t.Fatal("panel widths changed on toggle")
			}
		}
	}
}

func TestDeviceStripLayout(t *testing.T) {
	for _, width := range []int32{1064, 1180, 1500, 2160} {
		for _, height := range []int32{583, 622, 720, 900} {
			for _, hidden := range []bool{false, true} {
				a := App{libraryHidden: hidden, playlistWidth: 420, rightWidth: 620, meterHeight: 306}
				client := makeRect(0, 0, width, height)
				l := a.calculateLayout(client)
				if l.Routing.Top != l.Header.Bottom || l.Routing.Bottom != l.Meter.Top || l.Meter.Top != l.VU.Top ||
					l.InputBtn.Left != l.Right.Left+10 || l.DeviceBtn.Right != l.Right.Right-10 ||
					l.DeviceBtn.Left-l.InputBtn.Right != 8 || rectW(l.InputBtn) < 145 || rectW(l.DeviceBtn) < 145 {
					t.Fatal("device strip outside analysis column", l)
				}
				for _, r := range []RECT{l.InputBtn, l.DeviceBtn} {
					if rectH(r) != 28 || r.Top-l.Routing.Top != 10 || l.Routing.Bottom-r.Bottom != 10 ||
						rectsOverlap(r, l.Header) || rectsOverlap(r, l.ResetBtn) {
						t.Fatal("device control bounds", r)
					}
				}
				a.layout = l
				for _, y := range []int32{l.Meter.Bottom, l.Meter.Top + 240, client.Bottom} {
					a.resizeMeter(y)
					next := a.calculateLayout(client)
					if next.Routing != l.Routing || next.InputBtn != l.InputBtn || next.DeviceBtn != l.DeviceBtn ||
						rectH(next.Meter) < 230 || rectH(next.Stereo) < 253 || (y == l.Meter.Bottom && next.Meter != l.Meter) {
						t.Fatal("meter splitter changed device strip or jumped", y, next)
					}
				}
			}
		}
	}
}

func TestWorkspaceTextContrast(t *testing.T) {
	defer setTheme(0)
	relative := func(color uint32) float64 {
		channel := func(shift int) float64 { return srgbToLinear(float64((color>>shift)&255) / 255) }
		return .2126*channel(0) + .7152*channel(8) + .0722*channel(16)
	}
	for _, theme := range []int{0, 1} {
		setTheme(theme)
		if theme == 0 {
			for _, surface := range []uint32{cBG, cHeader, cPanel, cSurfaceDeep, cCard, cHover, cPressed} {
				r, g, b := byte(surface), byte(surface>>8), byte(surface>>16)
				if max(r, g, b)-min(r, g, b) > 4 {
					t.Errorf("tinted dark surface #%02x%02x%02x", r, g, b)
				}
			}
		}
		check := func(name string, ink, surface uint32, minRatio float64) {
			a, b := relative(ink), relative(surface)
			ratio := (max(a, b) + .05) / (min(a, b) + .05)
			if ratio < minRatio {
				t.Errorf("theme %d %s %06x/%06x %.2f", theme, name, ink, surface, ratio)
			}
		}
		for _, bg := range []uint32{cBG, cPanel, cSurfaceDeep, cHeader, cCard, cHover, cPressed} {
			for _, ink := range []uint32{cText, cMuted, cLink} {
				check("label", ink, bg, 4.5)
			}
		}
		for _, ink := range []uint32{cFaint, cReady, cWarn, cDanger} {
			check("readout", ink, cPanel, 4.5)
			check("plot", ink, cSurfaceDeep, 4.5)
		}
		for _, base := range []uint32{cPanel, cCard, cHeader, cHover} {
			check("selection", cText, selectionOn(base), 4.5)
			check("active tool", cLink, selectionOn(base), 4.5)
		}
		for _, fill := range []uint32{cAction, cActionHover, cActionPressed} {
			check("primary", cOnAction, fill, 4.5)
		}
		check("focus", cText, cHover, 3)
		check("spectrum", cSpecLine, cSpecFill, 3)
		check("slider", cLink, cHeader, 3)
	}
}

// Render the shipping UI against a muted BASS stream. Use the channel's
// output gain after analysis, so the test never changes system volume.
func TestWorkspacePlayingPreview(t *testing.T) {
	dir := os.Getenv("AURALUX_PREVIEW_DIR")
	if dir == "" || os.Getenv("AURALUX_AUDIO_SMOKE") != "1" {
		t.Skip("requires audio smoke and preview directory")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	prev := theApp
	a := newWorkspace()
	theApp = a
	defer func() { a.releaseGraphics(); theApp = prev; setTheme(0) }()
	a.hwnd, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))), 0, 0x80000000, 0, 0, 1500, 900, 0, 0, getModuleHandle(), 0)
	if a.hwnd == 0 {
		t.Fatal("hidden test window")
	}
	defer procDestroyWindow.Call(a.hwnd)
	render := func(name string, w, h int32) {
		dc, pix := testSurface(t, w, h)
		if !a.ensureBackBuffer(dc, w, h) {
			t.Fatal("backbuffer")
		}
		r := RECT{Right: w, Bottom: h}
		a.paintWorkspace(dc, r, r)
		exportWorkspace(t, dir, name+".png", w, h, pix)
	}
	render("empty", 1180, 720)
	loadWorkspaceFixture(t, a)
	e := a.engine
	defer e.Close()
	const rate = 48000
	const frames = rate * 6
	data := silentWAV(rate, 2, frames)
	for i := 0; i < frames; i++ {
		x := float64(i) / rate
		beat := math.Mod(x, .5)
		for ch := 0; ch < 2; ch++ {
			ph := float64(ch)
			v := .38 * math.Sin(2*math.Pi*(94*x+beat*3)) * math.Exp(-4*beat)
			v += .24 * math.Sin(2*math.Pi*(247+ph)*x+.25*ph) * (.55 + .42*math.Sin(2*x))
			v += .23 * math.Sin(2*math.Pi*(1290+ph*63)*x) * math.Exp(-24*math.Mod(x, .25))
			v += .13 * math.Sin(2*math.Pi*(5070+ph*37)*x) * math.Exp(-45*math.Mod(x, .125))
			binary.LittleEndian.PutUint16(data[44+4*i+2*ch:], uint16(int16(v*32767)))
		}
	}
	// Exercise mixed-script names in the GDI header/list and DirectWrite inspector.
	const trackName = "立体声脉冲 Stereo Pulse 48k"
	path := filepath.Join(t.TempDir(), trackName+".wav")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.Open(path, true); err != nil {
		t.Fatal(err)
	}
	gain, err := e.bassDLL.FindProc("BASS_ChannelSetAttribute")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _, _ := gain.Call(uintptr(e.stream), 2, 0); ok == 0 {
		t.Fatal("failed to mute the test stream")
	}
	p := a.activePlaylist()
	p.Tracks = append(p.Tracks, Track{Name: trackName, Path: path})
	a.current = 3
	p.Selected = 3
	a.inspector.entries[path] = probeDetails(e, path)
	wave, err := e.GenerateWaveform(path, 4096, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.waveform, a.waveChannels = wave.Points, wave.Channels
	a.analysis = startAnalysis(e)
	defer a.analysis.shutdown()
	a.loudnessWindow = 0
	a.layout = a.calculateLayout(RECT{Right: 1500, Bottom: 900})
	if err := e.Play(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	// Let the 3 s short-term and range meters populate before capture.
	const previewTicks = 4 * 120
	for i := 1; i <= previewTicks; i++ {
		a.analysis.pulse()
		a.onTick(uint64(i))
		time.Sleep(time.Until(start.Add(time.Duration(i) * time.Second / 120)))
	}
	if !a.correlationValid || a.stereoPointCount == 0 || a.lufsM <= -100 || a.spectrumTarget == [384]float32{} {
		t.Fatal("missing live results", a.correlationValid, a.stereoPointCount, a.lufsM)
	}
	render("playing", 1500, 900)
	if a.historyCanvas.target == nil || a.spectrumCanvas.target == nil || a.scopeGrid.dc == 0 {
		t.Fatal("expected antialiased charts during playback")
	}
	a.libraryHidden = true
	render("focus", 1180, 720)
	a.libraryHidden = false
	a.themeMode = 1
	a.applyTheme()
	a.layout = a.calculateLayout(RECT{Right: 1064, Bottom: 583})
	for i := previewTicks + 1; i <= previewTicks+24; i++ {
		a.analysis.pulse()
		a.onTick(uint64(i))
		time.Sleep(time.Second / 120)
	}
	render("compact", 1064, 583)
	// Recompose the scope at the full window size before capturing it.
	a.layout = a.calculateLayout(RECT{Right: 1500, Bottom: 900})
	for i := previewTicks + 25; i <= previewTicks+48; i++ {
		a.analysis.pulse()
		a.onTick(uint64(i))
		time.Sleep(time.Second / 120)
	}
	render("playing-light", 1500, 900)
}
