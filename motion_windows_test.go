package main

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func TestMotionContinuityAndIdle(t *testing.T) {
	a := gestureFixture(4)
	a.motion.enabled = true
	r := a.layout.LoopBtn
	at := time.Unix(1, 0)
	a.motion.hover(r, at)
	before := a.motion.buttons[r].hover.value(at.Add(26 * time.Millisecond))
	a.motion.hover(RECT{}, at.Add(26*time.Millisecond))
	after := a.motion.buttons[r].hover.from
	if before <= 0 || before >= 1 || before != after {
		t.Fatal("hover reversal jumped", before, after)
	}
	a.motion.hover(r, at.Add(39*time.Millisecond))
	a.motion.press(r, at.Add(50*time.Millisecond))
	if a.feedback(r, cPanel, false) == cPanel {
		t.Fatal("no immediate feedback")
	}
	a.motion.release(at.Add(61 * time.Millisecond))
	if !a.advanceMotion(at.Add(72*time.Millisecond)) || a.advanceMotion(at.Add(time.Second)) || len(a.motion.buttons) > 0 {
		t.Fatal("did not settle after coalesced ticks")
	}
	a.motion.reset(false)
	a.hover = POINT{r.Left + 1, r.Top + 1}
	a.motion.press(r, at)
	if a.feedback(r, cPanel, false) != cPressed || a.advanceMotion(at) {
		t.Fatal("reduced motion press")
	}
	a.motion.release(at)
	if a.feedback(r, cPanel, true) != selectionOn(cHover) || a.advanceMotion(at) {
		t.Fatal("reduced motion selection")
	}
}

func TestMotionControlsAndHints(t *testing.T) {
	a := gestureFixture(0)
	l := a.layout
	for _, r := range []RECT{l.InputBtn, l.DeviceBtn, l.PrevBtn, l.NextBtn, l.StopBtn, l.PlayBtn} {
		if a.disabledReason(r) == "" {
			t.Fatal("startup", r)
		}
		for _, v := range a.controls() {
			if v.r == r {
				t.Fatal("disabled in Tab order", v)
			}
		}
	}
	a.engineReady.Store(true)
	if a.disabledReason(l.InputBtn) != "" || a.disabledReason(l.PlayBtn) == "" {
		t.Fatal("empty playlist")
	}
	a.hover = POINT{l.PlayBtn.Left + 5, l.PlayBtn.Top + 5}
	a.trackHint()
	if a.nav.tip.hint != "Add audio to start playback" || a.nav.shown {
		t.Fatal(a.nav)
	}
	a.activePlaylist().Tracks = []Track{{Name: "Test", Path: "Test.wav"}}
	if a.disabledReason(l.PlayBtn) != "" || a.disabledReason(l.StopBtn) == "" {
		t.Fatal("loaded playlist")
	}
	a.clearNavigation()
	a.motion.enabled = true
	a.hover = POINT{l.LoopBtn.Left + 2, l.LoopBtn.Top + 2}
	a.trackHint()
	if a.nav.due.IsZero() || a.nav.shown {
		t.Fatal("first tooltip")
	}
	a.nav.shown = true
	a.hover = POINT{l.PlayModeBtn.Left + 2, l.PlayModeBtn.Top + 2}
	a.trackHint()
	if !a.nav.shown || a.nav.tip.r != l.PlayModeBtn {
		t.Fatal("sibling tooltip")
	}
	a.motion.reset(true)
	a.clearNavigation()
	a.nav = navigation{focus: "Show or hide playlist and file info", shown: true, tip: controlRef{r: l.LibraryBtn}}
	a.navigate(VK_RETURN, false)
	if !a.libraryHidden || a.nav.tip.r != l.LibraryBtn || a.nav.focus == "" || a.advanceMotion(time.Now()) {
		t.Fatal("keyboard must be immediate")
	}
}

func motionSurface(t *testing.T, a *App, dpi uint32) (uintptr, []byte, RECT) {
	t.Helper()
	w, h := scaleDPI(1180, dpi), scaleDPI(720, dpi)
	dc, pix := testSurface(t, w, h)
	a.setDPI(dpi)
	if !a.ensureBackBuffer(dc, w, h) {
		t.Fatal("backbuffer")
	}
	return dc, pix, RECT{Right: w, Bottom: h}
}

func TestMotionPresentation(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	a := newWorkspace()
	old := theApp
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old; setTheme(0) }()
	for i, dpi := range []uint32{96, 120, 144, 168, 192} {
		a.motion.reset(true)
		a.themeMode = i % 2
		a.applyTheme()
		dc, pix, r := motionSurface(t, a, dpi)
		check, checkPix := testSurface(t, r.Right, r.Bottom)
		a.paintWorkspace(dc, r, r)
		for _, open := range []bool{false, true} {
			button := a.layout.LibraryBtn
			a.pointerDown(button.Left+4, button.Top+4)
			if a.motion.overlay.dc == 0 || a.motion.overlay.opening != open {
				t.Fatal("no panel transition", dpi, open)
			}
			start := a.motion.now
			a.motion.release(start)
			fixed := a.layout.Center
			a.advanceMotion(start.Add(38 * time.Millisecond))
			a.paintWorkspace(dc, r, r)
			modGdi32.NewProc("GdiFlush").Call()
			frame := append([]byte(nil), pix...)
			if a.advanceMotion(start.Add(time.Second)) || a.motion.overlay.dc != 0 || a.layout.Center != fixed {
				t.Fatal("did not finish", dpi)
			}
			// A presentation-only repaint must restore the exact backing frame.
			a.paintDirty = dirtyOverlay
			partial := r
			partial.Bottom--
			a.paintWorkspace(dc, r, partial)
			modGdi32.NewProc("GdiFlush").Call()
			if bytes.Equal(frame, pix) {
				t.Fatal("no visible change", dpi, open)
			}
			procBitBlt.Call(check, 0, 0, uintptr(r.Right), uintptr(r.Bottom), a.backDC, 0, 0, SRCCOPY)
			modGdi32.NewProc("GdiFlush").Call()
			if !bytes.Equal(pix[:len(pix)-int(r.Right)*4], checkPix[:len(pix)-int(r.Right)*4]) {
				t.Fatal("overlay residue", dpi)
			}
		}
		a.motion.reset(false)
		b := a.layout.LibraryBtn
		a.pointerDown(b.Left+6, b.Top+6)
		if !a.libraryHidden || a.advanceMotion(time.Now()) {
			t.Fatal("reduced motion panel")
		}
		a.toggleLibrary()
	}
}

func TestMotionRapidToggle(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	a := newWorkspace()
	old := theApp
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old; setTheme(0) }()
	dc, pixels, client := motionSurface(t, a, 144)
	a.motion.reset(true)
	a.paintWorkspace(dc, client, client)
	brushes := len(gdiBrushCache)
	for i := 0; i < 512; i++ {
		fillRound(dc, RECT{1, 1, 16, 16}, 3, uint32(i))
	}
	if len(gdiBrushCache) != brushes {
		t.Fatal("intermediate colors retained GDI brushes")
	}
	btn := a.layout.LibraryBtn
	lp := uintptr(scaleDPI(btn.Left+3, 144)) | uintptr(scaleDPI(btn.Top+4, 144))<<16
	a.handleMessage(0, WM_LBUTTONDOWN, MK_LBUTTON, lp)
	a.handleMessage(0, WM_LBUTTONUP, 0, lp)
	a.advanceMotion(a.motion.now.Add(35 * time.Millisecond))
	a.paintWorkspace(dc, client, client)
	modGdi32.NewProc("GdiFlush").Call()
	// At the crossover the strip must contain neither the old text
	// nor the expanded plot. Compare with a clean background fill.
	check, baseline := testSurface(t, client.Right, client.Bottom)
	p := &a.motion.overlay
	fill(check, p.pixels, cBG)
	modGdi32.NewProc("GdiFlush").Call()
	back := append([]byte(nil), baseline...)
	p.present(a, check, client, .65)
	modGdi32.NewProc("GdiFlush").Call()
	if !bytes.Equal(back, baseline) {
		t.Fatal("panel text overlapped the chart")
	}
	p.shown = p.fade.value(a.motion.now)
	before := append([]byte(nil), pixels...)
	r := a.motion.overlay.pixels
	a.handleMessage(0, WM_LBUTTONDBLCLK, MK_LBUTTON, lp)
	if a.libraryHidden || !a.motion.overlay.opening || a.motion.overlay.pixels != r || rectW(r) <= 0 {
		t.Fatal("second click did not reverse the active panel")
	}
	a.paintWorkspace(dc, client, client)
	modGdi32.NewProc("GdiFlush").Call()
	for y := r.Top; y < r.Bottom; y++ {
		lo, hi := (y*client.Right+r.Left)*4, (y*client.Right+r.Right)*4
		if !bytes.Equal(pixels[lo:hi], before[lo:hi]) {
			t.Fatalf("reversal jumped at row %d of %v", y, r)
		}
	}
	a.handleMessage(0, WM_LBUTTONUP, 0, lp)
	a.motion.reset(true)
	if a.advanceMotion(time.Now()) {
		t.Fatal("overlay not released on reset")
	}
	a.paintWorkspace(dc, client, client)
}

func TestMotionPreview(t *testing.T) {
	dir := os.Getenv("AURALUX_PREVIEW_DIR")
	if dir == "" || os.Getenv("AURALUX_AUDIO_SMOKE") != "1" {
		t.Skip("requires preview and audio")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	a := newWorkspace()
	old := theApp
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old; setTheme(0) }()
	a.hwnd, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))), 0, 0x80000000, 0, 0, 1180, 720, 0, 0, getModuleHandle(), 0)
	if a.hwnd == 0 {
		t.Fatal("hidden test window")
	}
	defer procDestroyWindow.Call(a.hwnd)
	dc, pix, r := motionSurface(t, a, 96)
	a.notice = "Audio engine failed to start: No output device is available."
	a.noticeError = true
	a.paintWorkspace(dc, r, r)
	exportWorkspace(t, dir, "retry.png", r.Right, r.Bottom, pix)
	a.notice = ""
	a.noticeError = false
	loadWorkspaceFixture(t, a)
	defer a.engine.Close()
	a.motion.reset(true)
	a.paintWorkspace(dc, r, r)
	frames := os.Getenv("AURALUX_MOTION_FRAMES")
	seq := 0
	show := func(at time.Time, count int) {
		for i := 0; i < count; i++ {
			now := at.Add(time.Duration(i) * time.Second / 60)
			if i == 4 {
				a.motion.release(now)
			}
			a.advanceMotion(now)
			a.paintWorkspace(dc, r, r)
			if frames != "" {
				exportWorkspace(t, frames, fmt.Sprintf("%03d.png", seq), r.Right, r.Bottom, pix)
			}
			seq++
		}
	}
	show(time.Now(), 12)
	click := func(b RECT) {
		a.hover = POINT{(b.Left + b.Right) / 2, (b.Top + b.Bottom) / 2}
		a.trackHint()
		show(time.Now(), 8)
		a.clearNavigation()
		a.pointerDown(a.hover.X, a.hover.Y)
		show(a.motion.now, 25)
	}
	click(a.layout.SpectrumHoldBtn)
	if a.spectrumMode != spectrumModeHold {
		t.Fatal("hold not activated")
	}
	click(a.layout.SpectrumFreezeBtn)
	if a.spectrumMode != spectrumModeFreeze {
		t.Fatal("freeze not activated")
	}
	exportWorkspace(t, dir, "freeze.png", r.Right, r.Bottom, pix)
	click(a.layout.SpectrumFreezeBtn)
	click(a.layout.LibraryBtn)
	click(a.layout.LibraryBtn)
	click(a.layout.PlaylistSelector)
	if !a.playlistMenuOpen {
		t.Fatal("menu not opened")
	}
	exportWorkspace(t, dir, "playlist-menu.png", r.Right, r.Bottom, pix)
	click(a.layout.PlaylistSelector)
	if a.playlistMenuOpen || a.motion.overlay.dc != 0 || len(a.motion.buttons) > 0 {
		t.Fatal("menu stale")
	}
}
