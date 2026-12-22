package main

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"
)

func testSurface(t *testing.T, w, h int32) (uintptr, []byte) {
	t.Helper()
	dc, _, _ := procCreateCompatibleDC.Call(0)
	bmi := BITMAPINFO{}
	bmi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bmi.BmiHeader))
	bmi.BmiHeader.BiWidth = w
	bmi.BmiHeader.BiHeight = -h
	bmi.BmiHeader.BiPlanes = 1
	bmi.BmiHeader.BiBitCount = 32
	var ptr unsafe.Pointer
	bm, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&ptr)), 0, 0)
	if dc == 0 || bm == 0 || ptr == nil {
		t.Fatal("DIB creation failed")
	}
	old := selectObject(dc, bm)
	t.Cleanup(func() { selectObject(dc, old); deleteObject(bm); procDeleteDC.Call(dc) })
	return dc, unsafe.Slice((*byte)(ptr), int(w*h*4))
}

func TestDirectWritePixelsAndRecovery(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	dc, buf := testSurface(t, 600, 256)
	var c nativeCanvas
	defer c.close()
	for _, dpi := range []uint32{96, 120, 144, 168, 192} {
		clear(buf)
		ok := c.draw(dc, RECT{20, 10, 240, 110}, dpi, func(p *nativeCanvas) {
			p.solid(p.bounds, rgb(21, 31, 41), 0)
			p.label(RECT{30, 20, 212, 85}, "-12.3 dBTP", rgb(255, 255, 255), 18, 600, alignLeft)
		})
		if !ok {
			t.Fatalf("D2D/DC failed at %d", dpi)
		}
		modGdi32.NewProc("GdiFlush").Call()
		light := 0
		for i := 0; i < len(buf); i += 4 {
			if buf[i] > 125 {
				light++
			}
		}
		off := 4 * (int(scaleDPI(15, dpi))*600 + int(scaleDPI(25, dpi)))
		if light < 30 || buf[off] != 41 || buf[off+2] != 21 || buf[0] != 0 {
			t.Fatalf("dpi %d, ink=%d, background=%v", dpi, light, buf[off:off+4])
		}
		c.discard()
	}
	c.close()
	if c.writer != nil || c.target != nil {
		t.Fatal("objects still held")
	}
}

func TestWorkspaceRender(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	old := theApp
	a := newWorkspace()
	theApp = a
	if os.Getenv("AURALUX_AUDIO_SMOKE") == "1" {
		loadWorkspaceFixture(t, a)
		defer a.engine.Close()
	}
	defer func() { a.releaseGraphics(); theApp = old; setTheme(0) }()
	if a.uiImages["work_library"] != nil {
		t.Fatal("workspace vectors must be loaded on demand at the target DPI")
	}
	for _, tc := range []struct {
		w, h  int32
		dpi   uint32
		theme int
	}{{1500, 900, 96, 0}, {1180, 720, 120, 1}, {1180, 720, 144, 0}, {1180, 720, 168, 1}, {1180, 720, 192, 0}} {
		w, h := scaleDPI(tc.w, tc.dpi), scaleDPI(tc.h, tc.dpi)
		dc, buf := testSurface(t, w, h)
		a.setDPI(tc.dpi)
		a.themeMode = tc.theme
		setTheme(tc.theme)
		a.backDC = dc
		r := RECT{Right: w, Bottom: h}
		a.paintWorkspace(dc, r, r)
		a.backDC = 0
		if a.canvas.target == nil || a.infoCanvas.target == nil || a.meterCanvas.target == nil || a.spectrumCanvas.target == nil || a.scopeGrid.dc == 0 {
			t.Fatal("unexpected fallback")
		}
		// Sample flat areas in the final DIB after both renderers have painted.
		modGdi32.NewProc("GdiFlush").Call()
		checkSurface := func(name string, box RECT, want uint32) {
			x, y := scaleDPI(box.Left+3, tc.dpi), scaleDPI(box.Top+5, tc.dpi)
			i := 4 * (y*w + x)
			if got := rgb(buf[i+2], buf[i+1], buf[i]); got != want {
				t.Errorf("%s at %d DPI: got COLORREF %06x, want %06x", name, tc.dpi, got, want)
			}
		}
		checkSurface("toolbar", a.layout.Header, cHeader)
		checkSurface("library button", a.layout.LibraryBtn, cHeader)
		checkSurface("settings button", toolbarButtonFace(a.layout.SettingsBtn), cHeader)
		for _, icon := range []string{"work_library", "work_settings"} {
			if a.vectors[vectorKey{icon, scaleDPI(18, tc.dpi), cText}] == nil {
				t.Errorf("incorrect toolbar icon size or color: %s at %d DPI", icon, tc.dpi)
			}
		}
		checkSurface("transport", a.layout.Controls, cHeader)
		checkSurface("playlist", a.layout.Playlist, cPanel)
		checkSurface("routing", a.layout.Routing, cPanel)
		routeBG := cCard
		if !a.engineReady.Load() {
			routeBG = cDisabledFill
		}
		checkSurface("input", a.layout.InputBtn, routeBG)
		checkSurface("output", a.layout.DeviceBtn, routeBG)
		checkSurface("meters", a.layout.Meter, cPanel)
		checkSurface("waveform", a.wavePlotRect(), cSurfaceDeep)
		checkSurface("new playlist", a.layout.NewListBtn, cCard)
		for k, img := range a.vectors {
			if img == nil || img.Width != k.size {
				t.Fatalf("SVG fallback: %+v", k)
			}
		}
		if dir := os.Getenv("AURALUX_PREVIEW_DIR"); dir != "" {
			exportWorkspace(t, dir, fmt.Sprintf("workspace-%d.png", tc.dpi), w, h, buf)

		}
	}
}

// Offline fixture generated only by the integration test. No playback or user data.
func loadWorkspaceFixture(t *testing.T, a *App) {
	t.Helper()
	if err := a.engine.Load("runtime", 0); err != nil {
		t.Fatal(err)
	}
	a.engineReady.Store(true)
	dir := t.TempDir()
	a.inspector.entries = map[string]fileDetails{}
	p := a.activePlaylist()
	for i, frames := range []int{16704, 960, 36000} {
		channels := 1 + i%2
		wav := silentWAV(48000, channels, frames)
		for n := 0; n < frames; n++ {
			x := float64(n) / 48000
			amp := math.Exp(-x*9) * (.6*math.Sin(2*math.Pi*(120*x+180*x*x)) + .2*math.Sin(2*math.Pi*1253*x))
			for ch := 0; ch < channels; ch++ {
				binary.LittleEndian.PutUint16(wav[44+2*(n*channels+ch):], uint16(int16(amp*32767)))
			}
		}
		name := fmt.Sprintf("FX_Metal_Impact_Short_Variation_%02d", i+1)
		path := filepath.Join(dir, name+".wav")
		if err := os.WriteFile(path, wav, 0600); err != nil {
			t.Fatal(err)
		}
		details := probeDetails(a.engine, path)
		if details.channels != uint32(channels) || details.seconds != float64(frames)/48000 || details.rate != 48000 || details.depth != "16-bit PCM" {
			t.Fatal(details)
		}
		a.inspector.entries[path] = details
		p.Tracks = append(p.Tracks, Track{Path: path, Name: name})
	}
	p.Selected = 1
	a.current = 0
	if err := a.engine.Open(p.Tracks[0].Path, false); err != nil {
		t.Fatal(err)
	}
	wave, err := a.engine.GenerateWaveform(p.Tracks[0].Path, 4096, func(float64) {})
	if err != nil {
		t.Fatal(err)
	}
	a.waveform, a.waveChannels = wave.Points, wave.Channels
}

func TestWorkspaceFallbackAndKeyboard(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	a := newWorkspace()
	old := theApp
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old }()
	dc, pixels := testSurface(t, 1064, 583)
	a.backDC = dc
	defer func() { a.backDC = 0 }()
	a.canvas.unavailable = true
	a.meterCanvas.unavailable = true
	a.infoCanvas.unavailable = true
	a.historyCanvas.unavailable, a.spectrumCanvas.unavailable, a.scopeCanvas.unavailable = true, true, true
	r := RECT{Right: 1064, Bottom: 583}
	a.paintWorkspace(dc, r, r)
	modGdi32.NewProc("GdiFlush").Call()
	if pixels[4*(1064*100+10)] == 0 || a.canvas.target != nil {
		t.Fatal("GDI fallback failed")
	}
	a.engineReady.Store(true)
	for _, want := range []RECT{a.layout.LibraryBtn, a.layout.SettingsBtn, a.layout.InputBtn, a.layout.DeviceBtn} {
		if !a.navigate(9, false) || a.nav.tip.r != want {
			t.Fatal("toolbar and routing tab order", a.nav.tip, want)
		}
	}
	a.navigate(VK_ESCAPE, false)
	a.navigate(9, false)
	if !a.navigate(9, true) || a.nav.tip.r != a.layout.StereoNormalizeBtn {
		t.Fatal("reverse focus")
	}
	a.navigate(VK_ESCAPE, false)
	if a.nav.shown {
		t.Fatal("focus retained")
	}
}

func exportWorkspace(t *testing.T, dir, name string, w, h int32, buf []byte) {
	t.Helper()
	modGdi32.NewProc("GdiFlush").Call()
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	for i := 0; i < len(buf); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = buf[i+2], buf[i+1], buf[i], 255
	}
	file, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(file, img)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
}
