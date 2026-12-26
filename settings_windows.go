package main

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

const (
	settingsGeneral = iota
	settingsUpdates
	settingsGuide
	settingsFeedback
	settingsAbout
)
const (
	navBase    = 900
	idLanguage = 920 + iota
	idLayout
	idCheck
	idAutomatic
	idVersion
	idNotes
	idGuide
	idIssues
	idLogs
	idProject
	idTheme
	idWebsite
	idReleases
	idUpdateSite
	idUpdateScroll
)

var settingsPages = [...]struct{ title, icon string }{
	{"常规", "work_settings"}, {"更新", "work_update"}, {"使用帮助", "work_book"}, {"问题反馈", "work_feedback"}, {"关于", "work_auralux"},
}

type settingsWindow struct {
	hwnd, font, title, heading, small, bold, product uintptr
	dpi                                              uint32
	page, theme                                      int
	controls                                         map[int]uintptr
	bounds                                           RECT
	language, version, failure                       string
	automatic, reset, keyboard                       bool
	scroll, notesHeight                              int32
}

const settingsClass = "AuraluxPlayerSettings"

var registerSettings = sync.OnceValue(func() bool {
	wc := WNDCLASSEX{CbSize: uint32(unsafe.Sizeof(WNDCLASSEX{})), Style: CS_HREDRAW | CS_VREDRAW, LpfnWndProc: syscall.NewCallback(settingsProc), HInstance: getModuleHandle(), HCursor: mustLoadCursor(IDC_ARROW), LpszClassName: utf16Ptr(settingsClass)}
	v, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	return v != 0
})
var getMonitorInfo = modUser32.NewProc("GetMonitorInfoW")

func settingsWorkArea(r RECT) RECT {
	var m struct {
		size         uint32
		screen, work RECT
		flags        uint32
	}
	m.size = uint32(unsafe.Sizeof(m))
	monitor, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), 2)
	if ok, _, _ := getMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&m))); ok != 0 {
		return m.work
	}
	return primaryWorkArea()
}

func (s *settingsWindow) scale(n int32) int32 { return scaleDPI(n, s.dpi) }

func (s *settingsWindow) captureBounds() {
	procGetWindowRect.Call(s.hwnd, uintptr(unsafe.Pointer(&s.bounds)))
}

func (a *App) openSettings(page int) {
	s := &a.settings
	if s.hwnd == 0 {
		var owner RECT
		procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&owner)))
		r := s.bounds
		s.dpi = a.currentDPI()
		if rectW(r) < 580 || rectH(r) < 390 || !windowRectTouchesMonitor(r) {
			w, h := s.scale(820), s.scale(700)
			r = makeRect(owner.Left+(rectW(owner)-w)/2, owner.Top+(rectH(owner)-h)/2, w, h)
		}
		work := settingsWorkArea(r)
		w, h := min(rectW(work), max(s.scale(580), rectW(r))), min(rectH(work), max(s.scale(390), rectH(r)))
		r = makeRect(max(work.Left, min(r.Left, work.Right-w)), max(work.Top, min(r.Top, work.Bottom-h)), w, h)
		if !a.createSettings(page, r) {
			messageBox(a.hwnd, tr("打开失败"), tr("设置"), MB_OK|MB_ICONERROR)
			return
		}
	} else {
		s.changePage(page)
	}
	s.keyboard = page == settingsGuide || a.nav.focus != ""
	procShowWindow.Call(s.hwnd, SW_SHOW)
	procSetForegroundWindow.Call(s.hwnd)
	procSetFocus.Call(s.controls[navBase+page])
}

func (a *App) createSettings(page int, r RECT) bool {
	if !registerSettings() {
		return false
	}
	s := &a.settings
	*s = settingsWindow{bounds: s.bounds, dpi: a.currentDPI(), page: page, theme: a.themeMode, language: languagePreference, automatic: !a.help.prefs.DisableAuto, version: appVersion}
	s.hwnd, _, _ = procCreateWindowExW.Call(WS_EX_DLGMODALFRAME, uintptr(unsafe.Pointer(utf16Ptr(settingsClass))), uintptr(unsafe.Pointer(utf16Ptr(tr("设置")))), WS_CAPTION|WS_SYSMENU|WS_THICKFRAME|0x02000000, uintptr(r.Left), uintptr(r.Top), uintptr(rectW(r)), uintptr(rectH(r)), a.hwnd, 0, getModuleHandle(), 0)
	if s.hwnd == 0 {
		return false
	}
	if procGetDpiForWindow.Find() == nil {
		if v, _, _ := procGetDpiForWindow.Call(s.hwnd); v >= 96 {
			s.dpi = uint32(v)
		}
	}
	s.controls = make(map[int]uintptr)
	create := func(id int, kind, label string, style uintptr) uintptr {
		h := createDialogControl(s.hwnd, kind, label, WS_CHILD|WS_TABSTOP|style, 0, 0, 0, 1, 1, uintptr(id))
		s.controls[id] = h
		return h
	}
	button := func(id int, label string) {
		b := create(id, "BUTTON", label, 0xb)
		subclassButton.Call(b, buttonCallback, 1, 0)
	}
	combo := func(id int, items []string, index int) {
		// The system manages focus, scrolling and selection. Paint list rows
		// with the same palette as the field while retaining accessible strings.
		h := create(id, "COMBOBOX", "", 3|0x200000|0x10|0x200) // DROPDOWNLIST, OWNERDRAWFIXED, HASSTRINGS
		subclassButton.Call(h, comboCallback, 1, 1)
		for _, v := range items {
			procSendMessageW.Call(h, 0x143, 0, uintptr(unsafe.Pointer(utf16Ptr(v))))
		}
		procSendMessageW.Call(h, 0x14e, uintptr(index), 0)
	}
	for i, p := range settingsPages {
		button(navBase+i, tr(p.title))
	}
	langIndex := 0
	for i, v := range localeCodes {
		if v == s.language {
			langIndex = i
		}
	}
	combo(idLanguage, []string{tr("Follow Windows"), "English", "简体中文", "繁體中文"}, langIndex)
	combo(idTheme, []string{tr("深色"), tr("浅色")}, s.theme)
	button(idLayout, tr("恢复默认布局"))
	button(idCheck, tr("检查更新"))
	button(idReleases, "GitHub Releases")
	button(idUpdateSite, tr("官方网站"))
	s.controls[idUpdateScroll] = createDialogControl(s.hwnd, "SCROLLBAR", "", WS_CHILD|1, 0, 0, 0, 1, 1, idUpdateScroll)
	auto := create(idAutomatic, "BUTTON", tr("启动时检查更新"), 3) // BS_AUTOCHECKBOX
	subclassButton.Call(auto, buttonCallback, 1, 0)
	subclassButton.Call(auto, settingsCheckCallback, 1, 0)
	if s.automatic {
		procSendMessageW.Call(auto, 0xf1, 1, 0)
	}
	versions := noteVersions()
	idx := 0
	for i, v := range versions {
		if v == appVersion {
			idx = i
		}
	}
	if len(versions) > 0 {
		s.version = versions[idx]
	}
	combo(idVersion, versions, idx)
	const reader = 0x0800 | 0x0004 | 0x0040 | 0x00200000
	create(idNotes, "EDIT", windowsLines(localNotes(s.version)), reader)
	create(idGuide, "EDIT", windowsLines(guideText()), reader)
	button(idIssues, tr("前往 GitHub"))
	button(idLogs, tr("打开日志目录"))
	button(idWebsite, tr("官方网站"))
	button(idProject, tr("GitHub 项目"))
	button(IDCANCEL, tr("取消"))
	button(IDOK, tr("保存"))
	for _, h := range s.controls {
		if h == 0 {
			procDestroyWindow.Call(s.hwnd)
			return false
		}
	}
	s.updateFonts()
	a.refreshSettingsCheck()
	a.refreshSettingsTheme()
	return true
}

func (s *settingsWindow) updateFonts() {
	old := s.font
	deleteObject(s.title)
	deleteObject(s.heading)
	deleteObject(s.small)
	deleteObject(s.bold)
	deleteObject(s.product)
	s.font = createFont(s.scale(14), FW_NORMAL)
	s.title = createFont(s.scale(19), FW_SEMIBOLD)
	s.heading = createFont(s.scale(18), FW_SEMIBOLD)
	s.bold = createFont(s.scale(15), FW_SEMIBOLD)
	s.product = createFont(s.scale(20), FW_SEMIBOLD)
	s.small = createFont(s.scale(13), FW_NORMAL)
	for _, h := range s.controls {
		procSendMessageW.Call(h, WM_SETFONT, s.font, 1)
	}
	deleteObject(old)
}

func (a *App) refreshSettingsCheck() {
	h := a.settings.controls[idCheck]
	if h == 0 {
		return
	}
	label, enabled := tr("检查更新"), uintptr(1)
	if a.help.job == "check" {
		label, enabled = tr("正在检查"), 0
	} else if a.help.job != "" || a.help.updateStopRequested {
		label, enabled = a.help.updateLabel(), 0
	} else if a.help.readyPath != "" {
		label = tr("重启更新")
	} else if a.help.retry {
		label = tr("重新下载")
	}
	setText(h, label)
	procEnableWindow.Call(h, enabled)
	invalidate(h)
	if a.settings.page == settingsUpdates {
		invalidate(a.settings.hwnd)
	}
}

func (a *App) refreshSettingsTheme() {
	s := &a.settings
	if s.hwnd == 0 {
		return
	}
	setWindowThemeMode(s.hwnd, a.themeMode == 0)
	s.extendFrame()
	for _, id := range []int{idGuide, idNotes, idLanguage, idTheme, idVersion, idAutomatic, idUpdateScroll} {
		themeChild(s.controls[id], a.themeMode == 0)
	}
	s.arrange()
	popupRedraw.Call(s.hwnd, 0, 0, 0x1|0x4|0x80|0x100)
}

func (s *settingsWindow) changePage(page int) {
	if s.page == page {
		return
	}
	s.page = page
	s.scroll = 0
	s.arrange()
}

func (s *settingsWindow) hasPendingEdits(a *App) bool {
	return s.hwnd != 0 && (s.reset || s.language != languagePreference || s.theme != a.themeMode || s.automatic != !a.help.prefs.DisableAuto)
}

func (s *settingsWindow) save(a *App, dir string) error {
	p := a.help.prefs
	p.DisableAuto = !s.automatic
	changed := p.DisableAuto != a.help.prefs.DisableAuto
	if changed {
		if err := p.save(dir); err != nil {
			return err
		}
	}
	if s.language != languagePreference {
		err := os.MkdirAll(dir, 0755)
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "language.txt"), []byte(s.language+"\n"), 0644)
		}
		if err != nil {
			if changed {
				if rollback := a.help.prefs.save(dir); rollback != nil {
					a.help.prefs = p
					return rollback
				}
			}
			return err
		}
		languagePreference = s.language
	}
	a.help.prefs = p
	if s.theme != a.themeMode {
		if err := a.writeLayoutConfig(dir, s.theme); err != nil {
			return err
		}
		a.themeMode = s.theme
		a.applyTheme()
		a.stereoPhosphor.reset()
	}
	return nil
}

func (s *settingsWindow) command(a *App, id int, notice uintptr) {
	h := s.controls[id]
	if h == 0 {
		return
	}
	if (id == idLanguage || id == idTheme || id == idVersion) && notice == 1 {
		i, _, _ := procSendMessageW.Call(h, 0x147, 0, 0)
		if id == idLanguage && i < uintptr(len(localeCodes)) {
			s.language = localeCodes[i]
		}
		if id == idTheme && i < 2 {
			s.theme = int(i)
		}
		if id == idVersion {
			if versions := noteVersions(); i < uintptr(len(versions)) {
				s.version = versions[i]
				setText(s.controls[idNotes], windowsLines(localNotes(s.version)))
				procSendMessageW.Call(s.controls[idNotes], 0xb1, 0, 0)
				procSendMessageW.Call(s.controls[idNotes], 0xb7, 0, 0)
				s.arrange()
			}
		}
		invalidate(h)
		return
	}
	if notice != 0 {
		return
	}
	if id >= navBase && id < navBase+len(settingsPages) {
		s.changePage(id - navBase)
		return
	}
	switch id {
	case IDCANCEL:
		procDestroyWindow.Call(s.hwnd)
	case IDOK:
		if err := s.save(a, stateConfigDir()); err != nil {
			s.failure = tr("无法保存设置：") + err.Error()
			s.arrange()
			return
		}
		if s.reset {
			a.resetLayoutConfig()
			invalidate(a.hwnd)
		}
		procDestroyWindow.Call(s.hwnd)
	case idAutomatic:
		v, _, _ := procSendMessageW.Call(h, 0xf0, 0, 0)
		s.automatic = v == 1
		invalidate(h)
	case idLayout:
		s.reset = !s.reset
		label := tr("恢复默认布局")
		if s.reset {
			label = tr("撤销恢复")
		}
		setText(h, label)
		invalidate(h)
		invalidate(s.hwnd)
	case idCheck:
		if a.help.readyPath != "" {
			a.promptInstall()
		} else if a.help.retry {
			a.offerDownload()
		} else {
			a.checkUpdates(true)
		}
	case idIssues, idLogs, idProject, idWebsite, idReleases, idUpdateSite:
		target := settingsDestination(id)
		result, _, _ := shellOpen.Call(s.hwnd, 0, uintptr(unsafe.Pointer(utf16Ptr(target))), 0, 0, SW_SHOW)
		s.failure = ""
		if result <= 32 {
			s.failure = tr("打开失败")
		}
		s.arrange()
	}
}

const websiteURL = "https://www.meidios.cc/"

func settingsDestination(id int) string {
	switch id {
	case idWebsite, idUpdateSite:
		return websiteURL
	case idProject:
		return projectURL
	case idIssues:
		return projectURL + "/issues"
	case idReleases:
		return releasesURL
	case idLogs:
		return appDataDir()
	}
	return ""
}

func settingsProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	if a := theApp; a != nil {
		s := &a.settings
		switch msg {
		case 0x83: // WM_NCCALCSIZE
			return 0
		case 0x84, 0xa0, 0xa1, 0xa2, 0xa3, 0x2a2: // Native caption hit testing and mouse tracking
			var result uintptr
			if handled, _, _ := dwmWindowProc.Call(hwnd, uintptr(msg), wp, lp, uintptr(unsafe.Pointer(&result))); handled != 0 {
				return result
			}
			if msg == 0x84 {
				return s.frameHit(hwnd, lp)
			}
		}
		if msg == WM_GETMINMAXINFO {
			m := (*MINMAXINFO)(unsafe.Pointer(lp))
			m.PtMinTrackSize = POINT{s.scale(580), s.scale(390)}
			return 0
		}
		if s.hwnd == hwnd {
			switch msg {
			case WM_LBUTTONDOWN:
				if a.help.hwnd != 0 && (a.help.page == "offer" || a.help.page == "install" || a.help.page == "download") {
					a.closeHelp()
					return 0
				}
			case 0x115: // WM_VSCROLL
				if lp == s.controls[idUpdateScroll] && lp != 0 {
					s.scrollUpdatePage(int(loword(wp)), int32(wp>>16))
					return 0
				}
			case WM_SIZE:
				if s.font != 0 && wp != 1 {
					s.arrange()
				}
				return 0
			case WM_DPICHANGED:
				s.dpi = uint32(loword(wp))
				s.extendFrame()
				s.updateFonts()
				r := *(*RECT)(unsafe.Pointer(lp))
				procSetWindowPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(rectW(r)), uintptr(rectH(r)), SWP_NOZORDER|SWP_NOACTIVATE)
				s.arrange()
				return 0
			case WM_ERASEBKGND:
				return 1
			case WM_PAINT, 0x318:
				var ps PAINTSTRUCT
				dc := wp
				if msg == WM_PAINT {
					dc, _, _ = procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
					defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
				}
				s.paint(dc, msg == WM_PAINT)
				return 0
			case 0x2c: // WM_MEASUREITEM
				it := (*measureItem)(unsafe.Pointer(lp))
				if it.kind == 3 {
					it.height = uint32(s.scale(26))
					return 1
				}
			case 0x2b:
				it := (*drawItem)(unsafe.Pointer(lp))
				if it.kind == 3 {
					s.drawOption(a, it)
					return 1
				}
				if it.kind == 4 {
					s.drawButton(a, it)
					return 1
				}
			case WM_CTLCOLOREDIT, 0x134, 0x138, 0x135:
				bg := cPanel
				if msg == 0x134 {
					bg = cCard
				}
				procSetTextColor.Call(wp, uintptr(cText))
				procSetBkColor.Call(wp, uintptr(bg))
				return cachedBrush(bg)
			case WM_COMMAND:
				s.command(a, int(wp&0xffff), wp>>16)
				return 0
			case WM_CLOSE:
				procDestroyWindow.Call(hwnd)
				return 0
			case WM_DESTROY:
				s.captureBounds()
				deleteObject(s.title)
				deleteObject(s.heading)
				deleteObject(s.small)
				deleteObject(s.bold)
				deleteObject(s.product)
				deleteObject(s.font)
				*s = settingsWindow{bounds: s.bounds}
				return 0
			}
		}
	}
	v, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return v
}

func (a *App) settingsMessage(m *MSG) bool {
	s := &a.settings
	if s.hwnd == 0 {
		return false
	}
	if m.Hwnd != s.hwnd {
		if child, _, _ := isHelpChild.Call(s.hwnd, m.Hwnd); child == 0 {
			return false
		}
	}
	if (m.Message == 0x104 || m.Message == 0x105) && m.WParam == VK_MENU {
		return true
	}
	if s.page == settingsUpdates && (m.Message == WM_MOUSEWHEEL || m.Message == WM_KEYDOWN) && s.layout().scrollMax > 0 {
		if m.Message == WM_MOUSEWHEEL {
			if open, _, _ := procSendMessageW.Call(s.controls[idVersion], 0x157, 0, 0); open == 0 {
				s.scrollUpdatePage(4, s.scroll-int32(int16(m.WParam>>16))*s.scale(54)/120)
				return true
			}
			return false
		}
		if m.Message == WM_KEYDOWN && (m.WParam == 0x21 || m.WParam == 0x22) {
			if open, _, _ := procSendMessageW.Call(s.controls[idVersion], 0x157, 0, 0); open == 0 {
				s.scrollUpdatePage(int(m.WParam-0x21)+2, 0)
				return true
			}
		}
	}
	if m.Message == WM_LBUTTONDOWN || m.Message == WM_KEYDOWN {
		keyboard := m.Message == WM_KEYDOWN
		if s.keyboard != keyboard {
			s.keyboard = keyboard
			if h, _, _ := getFocusWindow.Call(); h != 0 {
				invalidate(h)
			}
		}
	}
	if m.Message == 0x101 && m.WParam == VK_SPACE {
		return true
	}
	if m.Message == WM_KEYDOWN {
		id, _, _ := getControlID.Call(m.Hwnd)
		if id == idLanguage || id == idTheme || id == idVersion {
			if open, _, _ := procSendMessageW.Call(m.Hwnd, 0x157, 0, 0); open != 0 {
				return false
			}
		}
		if m.LParam&(1<<30) != 0 && !allowKeyRepeat(uint32(m.WParam)) {
			return true
		}
		switch m.WParam {
		case VK_ESCAPE:
			procDestroyWindow.Call(s.hwnd)
			return true
		case 0x70:
			a.openSettings(settingsGuide)
			return true
		case VK_UP, VK_DOWN:
			if id >= navBase && id < navBase+uintptr(len(settingsPages)) {
				d := 1
				if m.WParam == VK_UP {
					d = -1
				}
				p := (int(id) - navBase + d + len(settingsPages)) % len(settingsPages)
				s.changePage(p)
				procSetFocus.Call(s.controls[navBase+p])
				return true
			}
		case VK_SPACE:
			a.workspaceKey(VK_SPACE, false, false)
			return true
		case VK_RETURN:
			switch id {
			case idLanguage, idTheme, idVersion:
				procSendMessageW.Call(m.Hwnd, 0x14f, 1, 0)
			case idNotes, idGuide:
			default:
				if s.controls[int(id)] == m.Hwnd {
					procSendMessageW.Call(m.Hwnd, 0xf5, 0, 0)
				}
			}
			return true
		}
	}
	ok, _, _ := procIsDialogMessageW.Call(s.hwnd, uintptr(unsafe.Pointer(m)))
	if s.page == settingsUpdates && m.Message == WM_KEYDOWN && m.WParam == 9 {
		s.revealFocusedUpdate()
	}
	return ok != 0
}
