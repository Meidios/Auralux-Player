package main

import (
	"fmt"
	"os"
	"runtime"
	"testing"
)

func TestTransportIconStates(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	old := theApp
	a := newWorkspace()
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old; setTheme(0) }()
	a.engineReady.Store(true)
	a.current = 0
	a.layout = a.calculateLayout(makeRect(0, 0, 1064, 583))
	l := a.layout
	a.frame.duration = 6
	states := []struct {
		theme                     int
		playing, loop, continuous bool
		volume                    float32
		speaker                   string
	}{
		{0, true, false, true, 1, "speaker_high"},
		{0, false, true, false, 0, "speaker_mute"},
		{1, true, true, true, .5, "speaker_mid"},
		{1, false, false, false, .2, "speaker_low"},
	}
	for _, dpi := range []uint32{96, 120, 144, 168, 192} {
		a.setDPI(dpi)
		w, h := scaleDPI(l.Controls.Right, dpi), scaleDPI(l.Controls.Bottom, dpi)
		dc, buf := testSurface(t, w, h)
		procSetMapMode.Call(dc, MM_ANISOTROPIC)
		procSetWindowExtEx.Call(dc, 96, 96, 0)
		procSetViewportExtEx.Call(dc, uintptr(dpi), uintptr(dpi), 0)
		strip := a.logicalToPhysicalRect(RECT{l.PrevBtn.Left - 12, l.PlayBtn.Top - 7, l.Volume.Right + 56, l.PlayBtn.Bottom + 7})
		width, height := rectW(strip), rectH(strip)
		var preview []byte
		for _, state := range states {
			a.themeMode = state.theme
			setTheme(state.theme)
			a.loop, a.continuousPlay = state.loop, state.continuous
			a.frame.playing, a.frame.volume = state.playing, state.volume
			a.drawControls(dc)
			check := func(name string, tint uint32) {
				t.Helper()
				if a.vectors[vectorKey{name, scaleDPI(24, dpi), tint}] == nil {
					t.Fatalf("missing %s at %d DPI in theme %d", name, dpi, state.theme)
				}
			}
			for _, b := range a.transportButtons() {
				col := cMuted
				if b.bounds == l.PlayBtn {
					col = cOnAction
				} else if b.active {
					col = cActiveInk
				}
				check(b.icon, col)
			}
			check(state.speaker, cMuted)
			modGdi32.NewProc("GdiFlush").Call()
			if state.volume == 0 {
				// The mute cross must be visible even when the cone path closes.
				x, y := scaleDPI(l.Speaker.Left+21, dpi), scaleDPI(l.Speaker.Top+16, dpi)
				i := (y*w + x) * 4
				if rgb(buf[i+2], buf[i+1], buf[i]) == cHeader {
					t.Fatalf("mute cross missing at %d DPI", dpi)
				}
			}
			if os.Getenv("AURALUX_PREVIEW_DIR") != "" {
				for y := strip.Top; y < strip.Bottom; y++ {
					preview = append(preview, buf[(y*w+strip.Left)*4:(y*w+strip.Right)*4]...)
				}
			}
		}
		if dir := os.Getenv("AURALUX_PREVIEW_DIR"); dir != "" {
			exportWorkspace(t, dir, fmt.Sprintf("transport-%d.png", dpi), width, height*int32(len(states)), preview)
		}
	}
}
