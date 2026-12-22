package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func TestSettingsNavigationAndPersistence(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	old, lang, pref := theApp, displayLanguage, languagePreference
	a := newWorkspace()
	theApp = a
	s := &a.settings
	defer func() {
		if s.hwnd != 0 {
			procDestroyWindow.Call(s.hwnd)
		}
		a.releaseGraphics()
		theApp, displayLanguage, languagePreference = old, lang, pref
		setTheme(0)
	}()
	click := func(id int) { procSendMessageW.Call(s.controls[id], 0xf5, 0, 0) }
	selectIndex := func(id int, index int) {
		h := s.controls[id]
		procSendMessageW.Call(h, 0x14e, uintptr(index), 0)
		procSendMessageW.Call(s.hwnd, WM_COMMAND, uintptr(id)|1<<16, h)
	}
	dir := t.TempDir()
	languagePreference = "system"
	for _, lng := range []language{simplified, english, traditional} {
		displayLanguage = lng
		if !a.createSettings(settingsGeneral, makeRect(30, 40, 820, 700)) {
			t.Fatal("settings")
		}
		if s.version != appVersion || nameDialogText(s.controls[idVersion]) != appVersion {
			t.Fatal("initial release")
		}
		if s.theme != a.themeMode {
			t.Fatal("initial theme")
		}
		selectIndex(idTheme, 1-a.themeMode)
		selectIndex(idLanguage, 1)
		click(idLayout)
		click(navBase + settingsUpdates)
		click(idAutomatic)
		selectIndex(idVersion, 1)
		if s.theme == a.themeMode || s.automatic || !s.reset || s.language != "en" || s.version != noteVersions()[1] || nameDialogText(s.controls[idNotes]) != windowsLines(localNotes(s.version)) {
			t.Fatal("lost edits or wrong release", s)
		}
		if lng == simplified {
			// Render the initial values for the default settings preview.
			selectIndex(idVersion, 0)
			click(idAutomatic)
			click(navBase + settingsGeneral)
			selectIndex(idLanguage, 0)
			click(idLayout)
		}
		for _, theme := range []int{0, 1} {
			a.themeMode = theme
			a.applyTheme()
			selectIndex(idTheme, theme)
			for _, dpi := range []uint32{96, 120, 144, 168, 192} {
				for _, size := range [][2]int32{{580, 390}, {820, 700}} {
					r := makeRect(0, 0, scaleDPI(size[0], dpi), scaleDPI(size[1], dpi))
					procSendMessageW.Call(s.hwnd, WM_DPICHANGED, uintptr(dpi)|uintptr(dpi)<<16, uintptr(unsafe.Pointer(&r)))
					for i := range settingsPages {
						click(navBase + i)
						if s.page != i {
							t.Fatal("navigation", i)
						}
						l := s.layout()
						if i == settingsGeneral {
							u := s.scale
							w, h := rectW(l.client), rectH(l.client)
							if l.nav != (RECT{u(12), u(42), u(172), h - u(12)}) || l.pane != (RECT{u(182), u(42), w - u(12), h - u(12)}) {
								t.Fatalf("settings columns at %d DPI: %v %v", dpi, l.nav, l.pane)
							}
							save, cancel := l.items[IDOK], l.items[IDCANCEL]
							if save.Right != l.first.Right || save.Bottom != l.pane.Bottom-u(12) || rectH(save) != u(29) || cancel.Right != save.Right-u(70) || l.third.Bottom > save.Top-u(12) {
								t.Fatalf("settings footer at %d DPI: %v %v", dpi, cancel, save)
							}
							if lng == simplified && size[0] == 820 && (dpi == 96 || dpi == 144) {
								dc, buf := testSurface(t, w, u(70))
								procSendMessageW.Call(s.hwnd, 0x318, dc, 4)
								modGdi32.NewProc("GdiFlush").Call()
								for y := int32(0); y < u(70); y++ {
									x := u(400)
									if y >= u(42) {
										x = u(177)
									}
									k := (w*y + x) * 4
									if rgb(buf[k+2], buf[k+1], buf[k]) != cHeader || (y < u(38) && buf[k+3] != 255) {
										t.Fatalf("non-continuous title at %d DPI (%d,%d) %v", dpi, x, y, buf[k:k+4])
									}
								}
							}
						}
						if i == settingsAbout {
							if l.third.Bottom > l.pane.Bottom || l.items[idProject].Top <= l.items[idWebsite].Bottom {
								t.Fatal("overlapping website cards", l)
							}
						}
						if i == settingsUpdates {
							if l.items[idReleases].Right > l.items[idUpdateSite].Left {
								t.Fatal("overlapping update links", l)
							}
							if l.scrollMax > 0 {
								s.scrollUpdatePage(7, 0)
								end := s.layout()
								if end.items[idNotes].Bottom > end.viewport.Bottom || end.items[IDOK] != l.items[IDOK] || end.notes.Bottom != l.viewport.Bottom {
									t.Fatal("notes unreachable or footer moved", end)
								}
								s.scrollUpdatePage(6, 0)
							}
						}
						if i == settingsGeneral && (l.third.Bottom > l.pane.Bottom || l.second.Top <= l.first.Bottom || l.third.Top <= l.second.Bottom || rectH(l.third) < s.scale(48)) {
							t.Fatal("general settings overlap", l)
						}
						for id, box := range l.items {
							if id == idVersion || id == idLanguage || id == idTheme {
								box.Bottom = box.Top + s.scale(32)
							}
							if l.scrollMax > 0 && updateBodyControl(id) {
								if box.Top < l.viewport.Top || box.Bottom > l.viewport.Bottom+l.scrollMax || box.Right > l.items[idUpdateScroll].Left || rectH(box) < s.scale(16) {
									t.Fatalf("update content outside scrollable range: %d %v", id, box)
								}
								continue
							}
							if rectH(box) < s.scale(16) || box.Bottom > l.client.Bottom || box.Right > l.client.Right || box.Left < 0 || box.Top < 0 {
								t.Fatalf("dpi=%d page=%d id=%d box=%v client=%v", dpi, i, id, box, l.client)
							}
						}
						if out := os.Getenv("AURALUX_PREVIEW_DIR"); out != "" && ((lng == simplified && theme == 0 && dpi == 96 && size[0] == 820) || (lng == english && theme == 1 && dpi == 144 && size[0] == 580)) {
							w, h := rectW(l.client), rectH(l.client)
							dc, pix := testSurface(t, w, h)
							procSendMessageW.Call(s.hwnd, 0x318, dc, 4)
							for id := range l.items {
								h := s.controls[id]
								var rect RECT
								procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&rect)))
								pt := POINT{rect.Left, rect.Top}
								procScreenToClient.Call(s.hwnd, uintptr(unsafe.Pointer(&pt)))
								saved, _, _ := procSaveDC.Call(dc)
								if updateBodyControl(id) {
									v := l.viewport
									procIntersectClipRect.Call(dc, uintptr(v.Left), uintptr(v.Top), uintptr(v.Right), uintptr(v.Bottom))
								}
								modGdi32.NewProc("SetViewportOrgEx").Call(dc, uintptr(pt.X), uintptr(pt.Y), 0)
								procIntersectClipRect.Call(dc, 0, 0, uintptr(rectW(rect)), uintptr(rectH(rect)))
								procSendMessageW.Call(h, 0x317, dc, 4|8|2)
								procRestoreDC.Call(dc, saved)
							}
							exportWorkspace(t, out, fmt.Sprintf("settings-%d-%d.png", theme, i), w, h, pix)
							if i == settingsAbout {
								for _, icon := range []string{"work_github", "work_website"} {
									if a.vectors[vectorKey{icon, s.scale(24), cText}] == nil {
										t.Fatal("missing link icon", icon)
									}
								}
							}
						}
					}
				}
			}
		}
		if lng != simplified && (!s.reset || s.automatic || s.language != "en") {
			t.Fatal("lost changes on resize")
		}
		selectIndex(idTheme, 0)
		if lng == traditional {
			a.help.prefs.Skipped = "3.5.0"
			if err := s.save(a, dir); err != nil {
				t.Fatal(err)
			}
			var layout layoutConfig
			data, err := os.ReadFile(filepath.Join(dir, layoutConfigName))
			if err != nil || json.Unmarshal(data, &layout) != nil || layout.ThemeMode != 0 || a.themeMode != 0 {
				t.Fatal("theme not applied or saved", err)
			}
			p := loadUpdatePrefs(dir)
			b, _ := os.ReadFile(filepath.Join(dir, "language.txt"))
			if string(b) != "en\n" || !p.DisableAuto || p.Skipped != "3.5.0" || languagePreference != "en" || displayLanguage != traditional {
				t.Fatal("preferences", p)
			}
		}
		if !a.settingsMessage(&MSG{Hwnd: s.hwnd, Message: WM_KEYDOWN, WParam: VK_ESCAPE}) || s.hwnd != 0 || s.font != 0 {
			t.Fatal("close")
		}
		if lng != traditional && (a.themeMode != 1 || languagePreference != "system" || a.help.prefs.DisableAuto) {
			t.Fatal("cancel committed edits")
		}
	}
}

func TestLegacyHiddenAnalysisLayout(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, layoutConfigName)
	legacy := []byte(`{"layout_version":15,"analysis_hidden":true,"library_hidden":true,"right_width":462,"theme_mode":1}`)
	if err := os.WriteFile(path, legacy, 0644); err != nil {
		t.Fatal(err)
	}
	a := newWorkspace()
	defer a.releaseGraphics()
	a.readLayoutConfig(dir)
	a.layout = a.calculateLayout(makeRect(0, 0, 1500, 900))
	if !a.libraryHidden || a.themeMode != 1 || rectW(a.layout.Right) != 462 || rectW(a.layout.Meter) == 0 || rectW(a.layout.Stereo) == 0 {
		t.Fatal("legacy layout", a.layout)
	}
	a.navigate(9, false)
	if a.nav.tip.r != a.layout.LibraryBtn {
		t.Fatal("first tab stop should be the library")
	}
	a.navigate(VK_RETURN, false)
	if a.libraryHidden || rectW(a.layout.Right) != 462 {
		t.Fatal("library toggle changed the analysis column")
	}
	if err := a.writeLayoutConfig(dir, a.themeMode); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || bytes.Contains(data, []byte("analysis_hidden")) {
		t.Fatal("obsolete flag persisted", err)
	}
}

func TestCaptionButtonsAndGear(t *testing.T) {
	a := newWorkspace()
	defer a.releaseGraphics()
	for _, width := range []int32{1064, 1180, 1500, 2400} {
		l := a.calculateLayout(makeRect(0, 0, width, 720))
		if l.LibraryBtn.Left != 10 || l.headerHit(25, 23) != htClient || l.headerHit(60, 23) != htCaption || l.headerHit(l.SettingsBtn.Left+1, 15) != htClient || l.captionButton(2).Right != width {
			t.Fatal(l)
		}
		if rectH(l.Header) != 40 || l.headerHit(60, l.Header.Bottom) != htClient {
			t.Fatal("caption height or drag boundary", l.Header)
		}
		for _, r := range []RECT{l.LibraryBtn, toolbarButtonFace(l.SettingsBtn)} {
			if r.Top < 5 || r.Top != l.Header.Bottom-r.Bottom || rectW(r) != 34 || rectH(r) != 30 {
				t.Fatal("toolbar alignment", r)
			}
		}
		for i, want := range captionHits {
			if l.headerHit(l.captionButton(i).Left+4, 15) != want {
				t.Fatal(i)
			}
		}
	}
	data, err := embeddedUIAssets.ReadFile("assets/ui/work_settings.svg")
	if err != nil {
		t.Fatal(err)
	}
	gear, err := parseSVGIcon(data)
	if err != nil {
		t.Fatal(err)
	}
	if gear.contains(8, 8) || !gear.contains(8, 6.5) || gear.contains(8, 5) || !gear.contains(8, 2.5) || gear.contains(1, 1) {
		t.Fatal("incorrect Fluent gear contours")
	}
}

// Exercise real non-client sizing and screen-to-client hit tests without
// showing a window, touching the audio engine or saving user configuration.
func TestNativeCaption(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := newWorkspace()
	old := theApp
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old }()
	name := utf16Ptr("AuraluxFrameTest")
	callback := syscall.NewCallback(func(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
		if ok, v := theApp.frameMessage(hwnd, msg, wp, lp); ok {
			return v
		}
		v, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
		return v
	})
	wc := WNDCLASSEX{CbSize: uint32(unsafe.Sizeof(WNDCLASSEX{})), Style: CS_DBLCLKS, LpfnWndProc: callback, HInstance: getModuleHandle(), LpszClassName: name}
	if ok, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); ok == 0 {
		t.Fatal("test window class")
	}
	defer modUser32.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(name)), getModuleHandle())
	for _, zoom := range []bool{false, true} {
		style := uintptr(WS_OVERLAPPEDWINDOW)
		if zoom {
			style |= 0x01000000
		}
		h, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), 0, style, 40, 40, 1080, 622, 0, 0, getModuleHandle(), 0)
		if h == 0 {
			t.Fatal("frame creation")
		}
		defer procDestroyWindow.Call(h)
		a.hwnd = h
		var client, outer RECT
		var origin POINT
		procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&outer)))
		procGetClientRect.Call(h, uintptr(unsafe.Pointer(&client)))
		procClientToScreen.Call(h, uintptr(unsafe.Pointer(&origin)))
		if maximized(h) != zoom || origin.Y-outer.Top > origin.X-outer.Left+1 {
			t.Fatal("system caption not removed", zoom, outer, origin, client)
		}
		dc, pix := testSurface(t, rectW(client), rectH(client))
		if !a.ensureBackBuffer(dc, rectW(client), rectH(client)) {
			t.Fatal("frame buffer")
		}
		a.paintWorkspace(dc, client, client)
		l := a.layout
		hit := func(x, y int32, want uintptr) {
			lp := uintptr(uint16(origin.X+x)) | uintptr(uint16(origin.Y+y))<<16
			result, _, _ := procSendMessageW.Call(h, 0x84, 0, lp)
			if result != want {
				t.Errorf("zoom=%v at (%d,%d) got %d, want %d", zoom, x, y, result, want)
			}
		}
		hit(90, 20, htCaption)
		hit(90, 39, htCaption)
		hit(90, 40, htClient)
		hit(l.LibraryBtn.Left+10, 5, htClient)
		hit(l.SettingsBtn.Left+20, 20, htClient)
		hit(l.LibraryBtn.Left+10, 20, htClient)
		hit(l.SettingsBtn.Left-100, 23, htCaption)
		hit(l.SettingsBtn.Left-285, 23, htCaption)
		for _, b := range []RECT{l.InputBtn, l.DeviceBtn} {
			hit(b.Left+10, b.Top+14, htClient)
		}
		for i, want := range captionHits {
			hit(l.captionButton(i).Left+18, 24, want)
		}
		if zoom {
			hit(50, 1, htCaption)
		} else {
			hit(50, 1, 12)
			hit(l.LibraryBtn.Left+10, 4, 12)
		}
		if dir := os.Getenv("AURALUX_PREVIEW_DIR"); dir != "" {
			exportWorkspace(t, dir, fmt.Sprintf("caption-max-%t.png", zoom), rectW(client), toolbarHeight, pix[:4*client.Right*toolbarHeight])
		}
	}
}
