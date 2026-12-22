package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func gestureFixture(n int) *App {
	a := newPlaylistTestApp()
	a.engine = newAudioEngine()
	p := a.activePlaylist()
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("Hit_%02d", i+1)
		p.Tracks = append(p.Tracks, Track{Name: name, Path: name + ".wav"})
	}
	p.Selected = 0
	a.layout = a.calculateLayout(RECT{Right: 1180, Bottom: 720})
	return a
}

func TestPlaylistGestureCommit(t *testing.T) {
	a := gestureFixture(6)
	p := a.activePlaylist()
	a.current = 2
	x := int32(40)
	for _, pair := range [][2]int{{0, 3}, {3, 0}, {2, 5}, {5, 1}} {
		from, to := pair[0], pair[1]
		src := a.playlistRowRect(from)
		dst := a.playlistRowRect(to)
		y := dst.Top + 6
		if to > from {
			y = dst.Bottom - 5
		}
		before := append([]Track(nil), p.Tracks...)
		a.beginPlaylistGesture(p, from, x, src.Top+20, false, false)
		a.updatePlaylistGesture(x+1, src.Top+21)
		if a.rowDrag.moved {
			t.Fatal("jitter started drag")
		}
		a.updatePlaylistGesture(x, y)
		if a.rowDrag.slot < 0 || !reflect.DeepEqual(p.Tracks, before) {
			t.Fatal("premature edit", pair)
		}
		if !a.finishPlaylistGesture(x, y) || p.Selected != to || p.Tracks[to] != before[from] || p.Tracks[a.current].Name != "Hit_03" {
			t.Fatal(pair, p.Tracks, a.current)
		}
		a.dragMode = 0
	}
}

func TestPlaylistGestureCancel(t *testing.T) {
	for _, mode := range []string{"escape", "capture", "outside", "changed", "focus"} {
		a := gestureFixture(6)
		p := a.activePlaylist()
		x, y := int32(55), a.playlistRowRect(3).Top+4
		a.beginPlaylistGesture(p, 0, x, a.playlistRowRect(0).Top+8, false, false)
		a.updatePlaylistGesture(x, y)
		if a.rowDrag.slot != 3 {
			t.Fatal(a.rowDrag)
		}
		switch mode {
		case "escape":
			a.workspaceKey(VK_ESCAPE, false, false)
		case "capture":
			a.handleMessage(0, 0x215, 0, 0)
		case "focus":
			a.handleMessage(0, WM_KILLFOCUS, 0, 0)
		case "outside":
			if a.finishPlaylistGesture(a.layout.Center.Left+10, y) {
				t.Fatal("outside reordered")
			}
		case "changed":
			p.Tracks[0].Path = "different.wav"
			if a.finishPlaylistGesture(x, y) {
				t.Fatal("stale reorder")
			}
		}
		if p.Tracks[0].Name != "Hit_01" || a.rowDrag.moved {
			t.Fatal(mode)
		}
	}
	a := gestureFixture(2)
	for _, dpi := range []uint32{96, 120, 144, 168, 192} {
		a.dpi = dpi
		x, y := a.mousePoint(0xffe0ffff)
		if x >= 0 || y >= 0 {
			t.Fatal("capture lost sign", x, y)
		}
	}
}

func TestMultiRowDragAndClick(t *testing.T) {
	a := gestureFixture(7)
	p := a.activePlaylist()
	a.applyPlaylistRowClick(p, 2, true, false)
	a.applyPlaylistRowClick(p, 5, true, false)
	a.applyPlaylistRowClick(p, 2, true, false)
	if !a.playlistSel.containsRow(p.ID, p.Selected) {
		t.Fatal("inspector follows deselected row")
	}
	x, y := int32(58), a.playlistRowRect(5).Top+14
	a.beginPlaylistGesture(p, 5, x, y, false, false)
	a.updatePlaylistGesture(x, y-128)
	if a.rowDrag.slot >= 0 || !reflect.DeepEqual(a.selectedTrackPaths(), []string{"Hit_01.wav", "Hit_06.wav"}) {
		t.Fatal(a.selectedTrackPaths())
	}
	if a.finishPlaylistGesture(x, y-128) {
		t.Fatal("sorted group")
	}
	a.beginPlaylistGesture(p, 5, x, y, false, false)
	if a.finishPlaylistGesture(x, y) || a.playlistMultiSelectActive() || p.Selected != 5 {
		t.Fatal("plain click failed")
	}
}

func TestPlaylistReorderDuplicatePath(t *testing.T) {
	a := gestureFixture(5)
	p := a.activePlaylist()
	p.Tracks[2].Path = p.Tracks[0].Path
	a.current = 2
	a.moveTrack(1, 4)
	if a.current != 1 || p.Tracks[a.current].Name != "Hit_03" {
		t.Fatal("wrong duplicate", a.current)
	}
}

func TestWorkspacePlaylistKeys(t *testing.T) {
	a := gestureFixture(50)
	p := a.activePlaylist()
	for i := 0; i < len(a.controls()) && a.nav.focus != playlistFocus; i++ {
		a.workspaceKey(9, false, false)
	}
	if a.nav.focus != playlistFocus {
		t.Fatal("list missing from Tab order")
	}
	a.workspaceKey(VK_END, false, false)
	if p.Scroll != a.playlistMaxScroll() || p.Selected != 49 {
		t.Fatal(p.Scroll, p.Selected)
	}
	a.workspaceKey(VK_UP, false, true)
	a.workspaceKey(VK_UP, false, true)
	if !reflect.DeepEqual(a.selectedRows(), []int{47, 48, 49}) {
		t.Fatal(a.selectedRows())
	}
	a.workspaceKey('A', true, false)
	if len(a.selectedRows()) != 50 {
		t.Fatal("select all")
	}
	a.workspaceKey('L', true, false)
	if a.loop {
		t.Fatal("Ctrl+L reached loop")
	}
	a.playlistMenuOpen = true
	a.workspaceKey(VK_DELETE, false, false)
	a.workspaceKey('C', true, false)
	a.workspaceKey(VK_ESCAPE, false, false)
	if a.playlistMenuOpen || len(p.Tracks) != 50 || a.continuousPlay {
		t.Fatal("menu leaked input")
	}
	a.libraryHidden = true
	a.workspaceKey(VK_DELETE, false, false)
	if len(p.Tracks) != 50 {
		t.Fatal("hidden deletion")
	}
	old := currentNameDialog
	defer func() { currentNameDialog = old }()
	currentNameDialog = &nameDialogState{}
	a.workspaceKey('L', false, false)
	if a.loop {
		t.Fatal("modal leaked input")
	}
}

func TestInspectorOfflineRecovery(t *testing.T) {
	a := gestureFixture(1)
	track := &a.activePlaylist().Tracks[0]
	track.Path = filepath.Join(t.TempDir(), "restored.wav")
	track.Missing = true
	a.inspector.pending = make(chan fileDetails, 1)
	a.inspector.pending <- probeDetails(a.engine, track.Path)
	a.acceptDetails()
	if !a.trackOffline(*track) {
		t.Fatal("missed offline")
	}
	if err := os.WriteFile(track.Path, silentWAV(48000, 2, 1920), 0600); err != nil {
		t.Fatal(err)
	}
	a.inspector.pending = make(chan fileDetails, 1)
	a.inspector.pending <- probeDetails(a.engine, track.Path)
	a.acceptDetails()
	if a.trackOffline(*track) {
		t.Fatal("file remains offline")
	}
}

func TestLongRoutingHint(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	dc, _ := testSurface(t, 620, 180)
	font := createFont(13, FW_NORMAL)
	defer deleteObject(font)
	for _, label := range []string{strings.Repeat("Studio Interface · ", 9) + "Output 23/24", strings.Repeat("音效素材库\\", 24) + "木门关_004.wav"} {
		lines := wrapHint(dc, label, font, 540)
		if len(lines) < 2 || strings.Join(lines, "") != label {
			t.Fatal(lines)
		}
		for _, line := range lines {
			if measureTextWidth(dc, line, font) > 540 {
				t.Fatal(line)
			}
		}
	}
}

func TestNativePlaylistMenus(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	old := displayLanguage
	defer func() { displayLanguage = old; setTheme(0) }()
	for _, lang := range []language{simplified, english, traditional} {
		displayLanguage = lang
		if !strings.Contains(tr("播放列表操作"), "Shift+F10") {
			t.Fatal(lang)
		}
		for _, dpi := range []uint32{96, 120, 144, 168, 192} {
			verifyNativeMenu(t, lang, dpi)
		}
	}
}

func verifyNativeMenu(t *testing.T, lang language, dpi uint32) {
	t.Helper()
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		t.Fatal("create menu")
	}
	defer procDestroyMenu.Call(menu)
	for _, item := range []struct {
		id, flags uintptr
		title     string
	}{
		{0, MF_GRAYED, tr("系统输出设备")}, {1001, MF_CHECKED, "Studio A & B  ·  Monitor 1/2"}, {1002, 0, strings.Repeat("Audio Interface ", 12) + "Channel 23/24"}, {0, MF_SEPARATOR, ""}, {2101, 0, tr("播放")}, {2107, 0, tr("复制文件到剪贴板")}, {2104, 0, tr("从播放列表移除")},
	} {
		ok, _, _ := procAppendMenuW.Call(menu, item.flags, item.id, uintptr(unsafe.Pointer(utf16Ptr(item.title))))
		if ok == 0 {
			t.Fatal("append menu")
		}
	}
	s := func(v int32) int32 { return scaleDPI(v, dpi) }
	skin := popupSkin{dpi: dpi, font: createFont(s(14), FW_NORMAL), small: createFont(s(12), FW_SEMIBOLD)}
	defer deleteObject(skin.font)
	defer deleteObject(skin.small)
	skin.prepare(menu)
	if len(skin.rows) != 7 || !skin.rows[0].heading || skin.rows[5].shortcut != "Ctrl+C" || !skin.rows[3].separator {
		t.Fatal(skin.rows)
	}
	var w, h int32
	var heights []int32
	for i := range skin.rows {
		mi := measureItem{kind: 1, data: uintptr(i + 1)}
		if !skin.handle(0, 0x2c, uintptr(unsafe.Pointer(&mi))) || mi.width > uint32(s(620)) || mi.height == 0 {
			t.Fatal("measure failed", mi)
		}
		w = max(w, int32(mi.width))
		h += int32(mi.height)
		heights = append(heights, int32(mi.height))
	}
	dc, pix := testSurface(t, w, h)
	for _, theme := range []int{0, 1} {
		setTheme(theme)
		y := int32(0)
		for i, dy := range heights {
			it := drawItem{kind: 1, dc: dc, data: uintptr(i + 1), rect: makeRect(0, y, w, dy)}
			if i == 1 {
				it.state = 8
			}
			if i == 5 {
				it.state = 1
			}
			if !skin.handle(0, 0x2b, uintptr(unsafe.Pointer(&it))) {
				t.Fatal("paint failed")
			}
			y += dy
		}
		if dir := os.Getenv("AURALUX_PREVIEW_DIR"); dir != "" && dpi == 144 && theme == 0 && lang == simplified {
			exportWorkspace(t, dir, "menu-sample.png", w, h, pix)
		}
	}
}

func TestNativeNameDialogControls(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	old := displayLanguage
	defer func() { displayLanguage = old; setTheme(0) }()
	owner, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))), 0, 0x80000000, 0, 0, 1280, 800, 0, 0, getModuleHandle(), 0)
	if owner == 0 {
		t.Fatal("hidden owner")
	}
	defer procDestroyWindow.Call(owner)
	for _, lang := range []language{simplified, english, traditional} {
		displayLanguage = lang
		for i, dpi := range []uint32{96, 120, 144, 168, 192} {
			setTheme(i % 2)
			verifyNameDialog(t, &App{hwnd: owner, dpi: dpi, themeMode: i % 2}, i%2 == 0)
		}
	}
}

func verifyNameDialog(t *testing.T, a *App, ok bool) {
	t.Helper()
	d := newNameDialog(a, tr("新建 Playlist"), "Foley", func(name string) string {
		if name == "Foley" {
			return "Duplicate"
		}
		return ""
	})
	if d == nil {
		t.Fatal("failed to create dialog")
	}
	defer func() {
		if !d.done {
			procDestroyWindow.Call(d.hwnd)
		}
		currentNameDialog = nil
		destroyNameDialogResources(d)
	}()
	var client RECT
	procGetClientRect.Call(d.hwnd, uintptr(unsafe.Pointer(&client)))
	_, cancel := nameDialogButtonRects(d.dpi)
	if cancel.Bottom > client.Bottom || cancel.Right > client.Right || nameDialogText(d.dismiss) != tr("取消") || nameDialogText(d.confirm) != tr("确定") {
		t.Fatal(client, cancel)
	}
	next := modUser32.NewProc("GetNextDlgTabItem")
	for _, pair := range [][2]uintptr{{d.edit, d.confirm}, {d.confirm, d.dismiss}, {d.dismiss, d.edit}} {
		got, _, _ := next.Call(d.hwnd, pair[0], 0)
		if got != pair[1] {
			t.Fatal("native Tab order", got, pair)
		}
	}
	procSendMessageW.Call(d.confirm, 0xf5, 0, 0) // BM_CLICK
	if d.done || d.errorMessage == "" {
		t.Fatal("validation ignored")
	}
	setText(d.edit, " Layers 02 ")
	if ok {
		procSendMessageW.Call(d.confirm, 0xf5, 0, 0)
	} else {
		procSendMessageW.Call(d.dismiss, 0xf5, 0, 0)
	}
	if !d.done || d.accepted != ok || ok && d.result != "Layers 02" {
		t.Fatal(d)
	}
}

func TestPlaylistInteractionPreviews(t *testing.T) {
	dir := os.Getenv("AURALUX_PREVIEW_DIR")
	if dir == "" {
		t.Skip("set AURALUX_PREVIEW_DIR")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	old := theApp
	a := newWorkspace()
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old; setTheme(0) }()
	p := a.activePlaylist()
	a.inspector.entries = map[string]fileDetails{}
	for i, name := range []string{"Forest_Wind_Bed_Loop", "Wood_Impact_Close_01", "Wood_Impact_Close_02", "Wood_Impact_Close_03", "Foley_Bag_Drop_Heavy", "Leaves_Rustle_Long", "Branch_Snap_Dry_01", "Branch_Snap_Dry_02", "Footstep_Gravel_01", "Footstep_Gravel_02"} {
		path := "D:\\SFX\\Outdoor\\" + name + ".wav"
		p.Tracks = append(p.Tracks, Track{Path: path, Name: name, Missing: i == 4})
		a.inspector.entries[path] = fileDetails{path: path, missing: i == 4, rate: 48000, channels: 2, depth: "24-bit PCM", seconds: float64(170+i*70) / 1000, scanned: time.Now(), modified: "2026-12-01 12:00", size: 46080}
	}
	p.Selected = 1
	a.playlistWidth = 308
	a.engineReady.Store(true)
	a.layout = a.calculateLayout(RECT{Right: 1500, Bottom: 900})
	a.applyPlaylistRowClick(p, 4, false, true)
	for _, name := range []string{"selection", "reorder"} {
		if name == "reorder" {
			a.themeMode = 1
			a.applyTheme()
			a.beginPlaylistGesture(p, 6, 54, a.playlistRowRect(6).Top+17, false, false)
			a.updatePlaylistGesture(54, a.playlistRowRect(1).Top+7)
		}
		dc, pix := testSurface(t, 1500, 900)
		r := RECT{Right: 1500, Bottom: 900}
		a.backDC = dc
		a.paintWorkspace(dc, r, r)
		a.backDC = 0
		exportWorkspace(t, dir, name+".png", 1500, 900, pix)
	}
}
