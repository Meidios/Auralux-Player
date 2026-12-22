package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestAcceptanceAudioLifecycle(t *testing.T) {
	if os.Getenv("AURALUX_AUDIO_SMOKE") != "1" {
		t.Skip("local BASS and Windows output required")
	}
	dir := t.TempDir()
	// The second module is loadable, but deliberately lacks the loudness exports.
	dll, err := os.ReadFile(filepath.Join("runtime", "bass.dll"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bass.dll", "bassloud.dll"} {
		if err := os.WriteFile(filepath.Join(dir, name), dll, 0600); err != nil {
			t.Fatal(err)
		}
	}
	e := newAudioEngine()
	defer e.Close()
	if err := e.Load(dir, 0); err == nil || e.bassDLL != nil || e.loudDLL != nil || e.asioDLL != nil || e.ready.Load() {
		t.Fatal("partial load leaked runtime", err)
	}
	if err := e.Load("runtime", 0); err != nil {
		t.Fatal(err)
	}
	t.Logf("device counts: Windows output=%d, input=%d, ASIO=%d", len(e.Devices()), len(e.InputDevices()), len(e.ASIODevices()))
	path := filepath.Join(dir, "lifecycle.wav")
	if err := os.WriteFile(path, silentWAV(48000, 2, 48000*5), 0600); err != nil {
		t.Fatal(err)
	}
	e.SetVolume(0)
	if err := e.ReplaceAndPlay(path, true); err != nil {
		t.Fatal(err)
	}
	original, gen := e.selectedDevice, e.streamGeneration
	for _, change := range []func(int) error{e.SwitchDevice, e.SwitchASIODevice, e.StartSystemInput, e.StartASIOInput} {
		if err := change(65534); err == nil || !e.IsPlaying() || e.selectedDevice != original || e.streamGeneration != gen {
			t.Fatal("invalid device interrupted playback", err)
		}
	}
	a := &App{engine: e, outputDeviceName: "Auralux QA missing output"}
	a.engineReady.Store(true)
	for _, mode := range []int{OUTPUT_SYSTEM, OUTPUT_ASIO} {
		a.outputBackend = mode
		if a.restoreOutputSelection() == nil {
			t.Fatal("missing endpoint not reported")
		}
		a.refreshDeviceName()
		if a.outputDeviceName != "Auralux QA missing output" || a.outputBackend != mode || a.deviceName == a.outputDeviceName || !e.IsPlaying() {
			t.Fatal("lost output preference or playback")
		}
	}
	canceled := false
	if _, _, err := e.decodeVisuals(path, 512, func(float64) { canceled = true }, func() bool { return canceled }); err == nil || !canceled || !e.IsPlaying() {
		t.Fatal("superseded waveform request")
	}
	// Pause the worker inside the stream lifetime, request shutdown and ensure
	// the deferred StreamFree runs before the runtime is unloaded.
	done := make(chan struct{})
	started := false
	_, _, err = e.GenerateTrackVisuals(path, 512, func(float64) {
		if started {
			return
		}
		started = true
		go func() { e.Close(); close(done) }()
		deadline := time.Now().Add(time.Second)
		for !e.closing.Load() && time.Now().Before(deadline) {
			runtime.Gosched()
		}
		if !e.closing.Load() {
			t.Fatal("shutdown never started")
		}
		select {
		case <-done:
			t.Fatal("unloaded DLL during decode")
		default:
		}
	})
	if err == nil || !started {
		t.Fatal("background decode not canceled")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown stalled")
	}
	e.Close()
	if e.ready.Load() || len(e.initializedDevices) != 0 || len(e.Devices()) != 0 || len(e.InputDevices()) != 0 {
		t.Fatal("stale device handles")
	}
	if _, err := e.GenerateWaveform(path, 512, nil); err == nil {
		t.Fatal("decode after shutdown")
	}
}

func TestHelpKeyboardAndDPI(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	proc, _ := syscall.GetCurrentProcess()
	resources := modUser32.NewProc("GetGuiResources")
	handles := func(kind uintptr) int {
		n, _, _ := resources.Call(uintptr(proc), kind)
		return int(n)
	}
	var warmGDI, warmUSER int
	old, lang := theApp, displayLanguage
	a := newWorkspace()
	theApp = a
	defer func() { a.closeHelp(); a.releaseGraphics(); theApp = old; displayLanguage = lang; setTheme(0) }()
	h := &a.help
	next := modUser32.NewProc("GetNextDlgTabItem")
	for _, lng := range []language{simplified, english, traditional} {
		displayLanguage = lng
		for _, theme := range []int{0, 1} {
			a.themeMode = theme
			a.applyTheme()
			h.version = appVersion
			if !a.layoutHelp(96, "history", tr("更新记录"), localNotes(appVersion)) {
				t.Fatal("history")
			}
			if h.initialFocus() != h.combo || nameDialogText(h.combo) != appVersion {
				t.Fatal("version focus", nameDialogText(h.combo))
			}
			for _, dpi := range []uint32{96, 120, 144, 168, 192, 96} {
				a.resizeHelp(dpi, RECT{Left: 20, Top: 20})
				if h.dpi != dpi || h.combo == 0 || nameDialogText(h.body) == "" || nameDialogText(h.combo) != appVersion {
					t.Fatal("history content", dpi)
				}
				cycle := []uintptr{h.combo, h.body, h.controls[len(h.controls)-1]}
				for i, v := range cycle {
					for rev := 0; rev <= 1; rev++ {
						got, _, _ := next.Call(h.hwnd, v, uintptr(rev))
						if got != cycle[(i+4-rev*2)%3] {
							t.Fatal("Tab/Shift+Tab", lng, dpi, i, rev)
						}
					}
				}
			}
			for _, page := range []string{"guide", "about", "checking", "download", "offer", "error"} {
				invoked := 0
				actions := []helpAction{{tr("下载并更新"), func() { invoked++ }}, {tr("跳过此版本"), func() { invoked++ }}, {tr("打开发布页"), func() { invoked++ }}}
				if page != "offer" && page != "error" {
					actions = nil
				}
				if !a.layoutHelp(96, page, tr("检查更新"), strings.Repeat("Reader\r\n", 20), actions...) {
					t.Fatal(page)
				}
				for _, dpi := range []uint32{96, 120, 144, 168, 192} {
					a.resizeHelp(dpi, RECT{Left: 20, Top: 20})
					want := h.controls[len(h.controls)-1]
					if page == "guide" || page == "about" {
						want = h.body
					}
					if h.initialFocus() != want {
						t.Fatal("unsafe initial focus", page)
					}
					var outer, box RECT
					procGetWindowRect.Call(h.hwnd, uintptr(unsafe.Pointer(&outer)))
					for _, w := range h.controls {
						procGetWindowRect.Call(w, uintptr(unsafe.Pointer(&box)))
						if w == 0 || rectW(box) < 1 || box.Left < outer.Left || box.Right > outer.Right || box.Top < outer.Top || box.Bottom > outer.Bottom {
							t.Fatal("control clipped", lng, page, dpi, outer, box)
						}
					}
				}
				if !a.helpMessage(&MSG{Hwnd: h.body, Message: WM_KEYDOWN, WParam: VK_RETURN}) || invoked != 0 {
					t.Fatal("Enter from text")
				}
				if len(actions) > 0 {
					msg := MSG{Hwnd: h.controls[1], Message: WM_KEYDOWN, WParam: VK_RETURN}
					a.helpMessage(&msg)
					msg.LParam = 1 << 30
					a.helpMessage(&msg)
					if invoked != 1 {
						t.Fatal("Enter activation", invoked)
					}
				}
				if !a.helpMessage(&MSG{Hwnd: h.body, Message: WM_KEYDOWN, WParam: VK_ESCAPE}) || h.hwnd != 0 || h.body != 0 || h.font != 0 || h.actions != nil {
					t.Fatal("Esc cleanup", page)
				}
			}
			if lng == simplified && theme == 1 {
				warmGDI, warmUSER = handles(0), handles(1)
			}
		}
	}
	gdi, user := handles(0), handles(1)
	t.Logf("help resources GDI=%d->%d USER=%d->%d", warmGDI, gdi, warmUSER, user)
	if gdi > warmGDI+3 || user > warmUSER+2 {
		t.Fatal("reopening help leaked window resources")
	}
}

func TestAccessKeyboardModel(t *testing.T) {
	a := gestureFixture(3)
	a.current = -1
	a.engineReady.Store(true)
	a.loop = true
	a.activePlaylist().Selected = 2
	a.focusPlaylist()
	nodes := a.accessibleControls()
	focus := a.accessibleFocus(nodes)
	if focus == 0 || nodes[focus].role != accList || !strings.Contains(nodes[focus].value, "3 / 3") {
		t.Fatal("playlist focus", focus)
	}
	for _, n := range nodes {
		if n.name == "" || rectW(n.r) <= 0 {
			t.Fatal("empty child", n)
		}
		if n.r == a.layout.StopBtn && (n.name != "Stop" || n.state != accUnavailable || n.description == "") {
			t.Fatal(n)
		}
		if n.r == a.layout.LoopBtn && (n.state&accChecked == 0 || n.shortcut != "L") {
			t.Fatal(n)
		}
	}
	a.playlistMenuOpen = true
	a.menuIndex = 0
	entries := a.accessibleControls()
	if len(entries) != len(a.playlists)+4 || entries[1].role != accMenuItem || entries[len(entries)-1].state != accUnavailable {
		t.Fatal("menu", entries)
	}
	a.playlistMenuKey(VK_ESCAPE)
	if a.nav.tip.r != a.layout.PlaylistSelector {
		t.Fatal("lost focus after escape")
	}
	a.handleMessage(0, WM_MOUSELEAVE, 0, 0)
	a.trackHint()
	if a.nav.focus == "" {
		t.Fatal("mouse leave dropped keyboard focus")
	}
}

func TestAcceptanceWorkspaceStress(t *testing.T) {
	if os.Getenv("AURALUX_TIMING") != "1" {
		t.Skip("set AURALUX_TIMING=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	old := theApp
	a := newWorkspace()
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old; setTheme(0) }()
	a.hwnd, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))), 0, 0x80000000, 0, 0, 1500, 900, 0, 0, getModuleHandle(), 0)
	if a.hwnd == 0 {
		t.Fatal("test window")
	}
	defer procDestroyWindow.Call(a.hwnd)
	p := a.activePlaylist()
	for i := 1; i <= 10000; i++ {
		name := fmt.Sprintf("FX_Impact_Long_Metal_Variation_%05d.wav", i)
		p.Tracks = append(p.Tracks, Track{Name: name, Path: name, Missing: true})
	}
	dc, pix := testSurface(t, 1500, 900)
	flush := modGdi32.NewProc("GdiFlush")
	proc, _ := syscall.GetCurrentProcess()
	resources := modUser32.NewProc("GetGuiResources")
	gdi := func() int { n, _, _ := resources.Call(uintptr(proc), 0); return int(n) }
	render := func(w, h int32) {
		if !a.ensureBackBuffer(dc, w, h) {
			t.Fatal("resize")
		}
		r := RECT{Right: w, Bottom: h}
		a.paintWorkspace(dc, r, r)
		flush.Call()
		if a.layout.Center.Left < a.layout.Playlist.Right || a.layout.Center.Right > a.layout.Right.Left || rectW(a.layout.Center) < 520 {
			t.Fatal("layout overlap", w, h)
		}
	}
	render(1500, 900)
	if name := fitTrackName(dc, p.Tracks[9999].Name, 150, a.fontBody); !strings.HasSuffix(name, "10000.wav") || measureTextWidth(dc, name, a.fontBody) > 150 {
		t.Fatal("variation suffix", name)
	}
	a.motion.reset(true)
	a.pointerDown(a.layout.LibraryBtn.Left+2, a.layout.LibraryBtn.Top+2)
	a.motion.enabled = !clientAnimationsEnabled()
	a.handleMessage(a.hwnd, 0x1a, 0, 0)
	if a.motion.enabled != clientAnimationsEnabled() || a.motion.overlay.dc != 0 || a.motion.down != (RECT{}) {
		t.Fatal("setting change did not clear old transition")
	}
	a.toggleLibrary()
	a.focusPlaylist()
	a.workspaceKey(VK_END, false, false)
	if p.Selected != 9999 || p.Scroll != a.playlistMaxScroll() {
		t.Fatal(p.Selected, p.Scroll)
	}
	render(1500, 900)
	if dir := os.Getenv("AURALUX_PREVIEW_DIR"); dir != "" {
		exportWorkspace(t, dir, "long-list.png", 1500, 900, pix)
	}
	for _, phase := range []string{"resize", "divider", "scroll"} {
		var samples []int64
		var before int
		for i := 0; i < 180; i++ {
			pos := int32(i % 60)
			if pos > 30 {
				pos = 60 - pos
			}
			if i == 60 {
				before = gdi()
			}
			t0 := time.Now()
			switch phase {
			case "resize":
				a.handleMessage(a.hwnd, WM_SIZE, 0, 0)
				render(1080+14*pos, 622+9*pos)
			case "divider":
				a.dragMode = dragSplitPlaylistMode
				a.onMouseDrag(210+pos*7, 200)
				render(1500, 900)
				a.dragMode = 0
			case "scroll":
				p.Scroll = int(pos) * a.playlistMaxScroll() / 30
				a.paintDirty = dirtyPlaylist
				a.paintWorkspace(dc, RECT{Right: 1500, Bottom: 900}, a.layout.Playlist)
				flush.Call()
			}
			if i >= 60 {
				samples = append(samples, time.Since(t0).Microseconds())
			}
		}
		slices.Sort(samples)
		after := gdi()
		t.Logf("stress %s frames=%d p50/p95_us=%d/%d GDI=%d->%d", phase, len(samples), samples[60], samples[113], before, after)
		if before == 0 || after > before+3 {
			t.Fatal("unexpected GDI growth", phase)
		}
	}
	if p.Selected != 9999 || len(p.Tracks) != 10000 {
		t.Fatal("list changed during stress")
	}
}
