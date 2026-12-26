package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var getControlID = modUser32.NewProc("GetDlgCtrlID")
var getFocusWindow = modUser32.NewProc("GetFocus")
var isHelpChild = modUser32.NewProc("IsChild")
var setWinText = modUser32.NewProc("SetWindowTextW")
var shellOpen = modShell32.NewProc("ShellExecuteW")
var helpCallback uintptr

func init() { helpCallback = syscall.NewCallback(helpProc) }

const helpClass = "AuraluxHelpWindow"

// Loading a fresh icon for an already registered class leaked an HICON
// and its backing bitmaps each time the help window was reopened.
var registerHelpClass = sync.OnceValue(func() bool {
	wc := WNDCLASSEX{CbSize: uint32(unsafe.Sizeof(WNDCLASSEX{})), LpfnWndProc: helpCallback, HInstance: getModuleHandle(), HCursor: mustLoadCursor(IDC_ARROW), LpszClassName: utf16Ptr(helpClass)}
	atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	return atom != 0
})

type jobResult struct {
	session *installerSession
	release stableRelease
	path    string
	err     error
}
type helpController struct {
	engineResultPending                                                         bool
	engineResult                                                                uintptr
	dpi                                                                         uint32
	title, text                                                                 string
	buttons                                                                     []helpAction
	hwnd, body, combo, font, titleFont                                          uintptr
	controls                                                                    []uintptr
	actions                                                                     map[int]func()
	page, version, upgradeFrom, job                                             string
	prefs                                                                       updatePrefs
	release                                                                     stableRelease
	initialized, engineSetupDone, startChecked, manual, retry                   bool
	confirmed, canceled, updateStopRequested, updateCloseReady, updateDestroyed bool
	readyPath, status, failure                                                  string
	percent                                                                     int
	installer                                                                   *installerSession
	cancel                                                                      context.CancelFunc
	results                                                                     chan jobResult
	updateStopResults                                                           chan error
}

func setText(h uintptr, s string) { setWinText.Call(h, uintptr(unsafe.Pointer(utf16Ptr(s)))) }
func openOfficial(a *App, u string) {
	ret, _, _ := shellOpen.Call(a.hwnd, 0, uintptr(unsafe.Pointer(utf16Ptr(u))), 0, 0, SW_SHOW)
	if ret <= 32 {
		messageBox(a.hwnd, tr("请在浏览器中打开：")+u, tr("无法打开浏览器"), MB_OK)
	}
}
func cacheSetupDir() string { return filepath.Join(os.TempDir(), "AuraluxPlayer-updates") }
func (a *App) initUpdates() {
	h := &a.help
	if h.initialized {
		return
	}
	h.initialized = true
	h.results = make(chan jobResult, 1)
	var err error
	h.prefs, h.upgradeFrom, err = recordLaunch(stateConfigDir(), appVersion)
	if err != nil {
		a.setStatus("Could not save update preferences: "+err.Error(), true)
	}
	if h.upgradeFrom != "" {
		a.showHelpPage("upgraded")
	}
	a.autoCheckWhenReady()
}
func (a *App) autoCheckWhenReady() {
	h := &a.help
	if !h.initialized || !h.engineSetupDone || h.startChecked || h.page == "upgraded" || h.updateStopRequested || h.job == "prepare" || h.readyPath != "" {
		return
	}
	h.startChecked = true
	if !h.prefs.DisableAuto {
		a.checkUpdates(false)
	}
}
func (a *App) savePrefs(p updatePrefs) bool {
	if e := p.save(stateConfigDir()); e != nil {
		messageBox(a.hwnd, tr("无法保存设置：")+e.Error(), "Auralux Player", MB_OK|MB_ICONERROR)
		return false
	}
	a.help.prefs = p
	return true
}

type helpAction struct {
	label string
	run   func()
}

func (a *App) releaseLink(u string) helpAction {
	return helpAction{tr("打开发布页"), func() { openOfficial(a, u) }}
}
func (a *App) closeHelp() {
	h := &a.help
	if h.page == "download" && (h.job == "download" || h.job == "prepare") {
		h.confirmed = false
		h.canceled = true
		if h.cancel != nil {
			h.cancel()
		}
	}
	if h.hwnd != 0 {
		procDestroyWindow.Call(h.hwnd)
	}
	a.autoCheckWhenReady()
}
func guideText() string {
	return tr("Auralux Player 用于连续试听音效、对比混音并观察波形、频谱、响度和声场。\n\n试听一组音效\n1. 把音频文件或文件夹拖进播放器。\n2. 双击列表中的曲目播放，按空格暂停或继续。\n3. 点击波形定位瞬态，在频谱和声场面板查看它的频率分布和立体声关系。\n4. 双击下一条音效进行对比。Delete 仅从列表移除选中项。") + "\n\n" + tr("播放列表操作")
}

func (a *App) showHelpPage(page string) {
	h := &a.help
	switch page {
	case "guide":
		a.displayHelp(page, tr("使用帮助"), guideText())
	case "history", "upgraded":
		title := tr("更新记录")
		if page == "upgraded" {
			title = tr("已从 ") + h.upgradeFrom + tr(" 更新到 ") + appVersion
		}
		h.version = appVersion
		a.displayHelp(page, title, localNotes(appVersion))
	}
}

func helpProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	if theApp != nil {
		a := theApp
		h := &a.help
		switch msg {
		case WM_DPICHANGED:
			if h.hwnd == hwnd && h.body != 0 && lp != 0 {
				a.resizeHelp(uint32(loword(wp)), *(*RECT)(unsafe.Pointer(lp)))
				return 0
			}
		case WM_CLOSE:
			a.closeHelp()
			return 0
		case WM_COMMAND:
			id := int(wp & 0xffff)
			if id == IDCANCEL {
				a.closeHelp()
				return 0
			}
			if id == 700 && wp>>16 == 1 {
				index, _, _ := procSendMessageW.Call(h.combo, 0x147, 0, 0)
				all := noteVersions()
				if index < uintptr(len(all)) {
					h.version = all[index]
					setText(h.body, windowsLines(localNotes(h.version)))
					invalidate(h.combo)
				}
				return 0
			}
			if f := h.actions[id]; f != nil && wp>>16 == 0 {
				f()
				return 0
			}
		case WM_ERASEBKGND:
			var r RECT
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
			fill(wp, r, cBG)
			return 1
		case 0x2b:
			if ownerButton(lp, h.dpi) {
				return 1
			}
		case 0x0134, 0x0138, WM_CTLCOLOREDIT:
			procSetTextColor.Call(wp, uintptr(cText))
			procSetBkColor.Call(wp, uintptr(cBG))
			return cachedBrush(cBG)
		case WM_DESTROY:
			h.hwnd = 0
			h.body = 0
			h.combo = 0
			h.controls = nil
			h.actions = nil
			h.buttons = nil
			h.title, h.text = "", ""
			h.page = ""
			deleteObject(h.titleFont)
			deleteObject(h.font)
			h.titleFont = 0
			h.font = 0
			return 0
		}
	}
	v, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return v
}
func windowsLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}
func (a *App) displayHelp(page, title, body string, buttons ...helpAction) {
	h := &a.help
	dpi := h.dpi
	if h.hwnd == 0 {
		dpi = a.currentDPI()
		if a.settings.hwnd != 0 && (page == "offer" || page == "install") {
			dpi = a.settings.dpi
		}
	}
	if !a.layoutHelp(dpi, page, title, body, buttons...) {
		return
	}
	procShowWindow.Call(h.hwnd, SW_SHOW)
	procSetForegroundWindow.Call(h.hwnd)
	procSetFocus.Call(h.initialFocus())
}

func (h *helpController) initialFocus() uintptr {
	if h.combo != 0 {
		return h.combo
	}
	if h.page == "guide" || h.page == "about" {
		return h.body
	}
	// Never default to download, skip, or a link on an update offer.
	return h.controls[len(h.controls)-1]
}

func (a *App) layoutHelp(dpi uint32, page, title, body string, buttons ...helpAction) bool {
	h := &a.help
	scale := func(n int32) int32 { return scaleDPI(n, dpi) }
	if h.hwnd == 0 {
		if !registerHelpClass() {
			return false
		}
		var owner RECT
		parent := a.hwnd
		if a.settings.hwnd != 0 && (page == "offer" || page == "install") {
			parent = a.settings.hwnd
		}
		procGetWindowRect.Call(parent, uintptr(unsafe.Pointer(&owner)))
		w, yh := scale(562), scale(364)
		x, y := owner.Left+(rectW(owner)-w)/2, owner.Top+(rectH(owner)-yh)/2
		h.hwnd, _, _ = procCreateWindowExW.Call(WS_EX_DLGMODALFRAME, uintptr(unsafe.Pointer(utf16Ptr(helpClass))), uintptr(unsafe.Pointer(utf16Ptr(title))), WS_CAPTION|WS_SYSMENU, uintptr(x), uintptr(y), uintptr(w), uintptr(yh), parent, 0, getModuleHandle(), 0)
		if h.hwnd == 0 {
			return false
		}
		setWindowThemeMode(h.hwnd, a.themeMode == 0)
	} else {
		for _, c := range h.controls {
			procDestroyWindow.Call(c)
		}
		h.controls = nil
		setText(h.hwnd, title)
	}
	if h.font == 0 || h.dpi != dpi {
		setWindowIcons(h.hwnd, dpi)
		deleteObject(h.titleFont)
		deleteObject(h.font)
		h.titleFont = createFont(scale(22), FW_SEMIBOLD)
		h.font = createFont(scale(15), FW_NORMAL)
	}
	h.dpi, h.title, h.text = dpi, title, body
	h.buttons = append([]helpAction(nil), buttons...)
	h.page = page
	h.actions = map[int]func(){}
	h.combo = 0
	ctrl := func(class, label string, style uintptr, x, y, w, ht int32, id int) uintptr {
		v := createDialogControl(h.hwnd, class, label, WS_CHILD|WS_VISIBLE|style, 0, scale(x), scale(y), scale(w), scale(ht), uintptr(id))
		h.controls = append(h.controls, v)
		procSendMessageW.Call(v, WM_SETFONT, h.font, 1)
		return v
	}
	// Short notices use a compact window; long notes retain a scrollable reader.
	width, height := int32(550), int32(328)
	short := page == "checking" || page == "current" || page == "download"
	if short {
		width, height = 470, 142
	} else if page == "about" {
		width, height = 500, 260
	}
	var outer, client RECT
	procGetWindowRect.Call(h.hwnd, uintptr(unsafe.Pointer(&outer)))
	procGetClientRect.Call(h.hwnd, uintptr(unsafe.Pointer(&client)))
	w := scale(width) + rectW(outer) - rectW(client)
	ht := scale(height) + rectH(outer) - rectH(client)
	procSetWindowPos.Call(h.hwnd, 0, uintptr(outer.Left+(rectW(outer)-w)/2), uintptr(outer.Top+(rectH(outer)-ht)/2), uintptr(w), uintptr(ht), SWP_NOZORDER|SWP_NOACTIVATE)
	y := int32(18)
	if page == "about" {
		img := ctrl("STATIC", "", 3|0x40, 20, y, 42, 42, 710)
		procSendMessageW.Call(img, 0x170, appIcon(scale(42)), 0)
		heading := ctrl("STATIC", "Auralux Player", 0, 72, y, 360, 32, 711)
		procSendMessageW.Call(heading, WM_SETFONT, h.titleFont, 1)
		parts := strings.SplitN(body, "\n\n", 2)
		ctrl("STATIC", strings.TrimPrefix(parts[0], "Auralux Player "), 0, 72, y+32, 360, 23, 712)
		if len(parts) == 2 {
			body = parts[1]
		}
		y += 70
	}
	if page == "history" || page == "upgraded" {
		h.combo = ctrl("COMBOBOX", "", WS_TABSTOP|0x0003|0x00200000, 18, y, 190, 140, 700)
		subclassButton.Call(h.combo, comboCallback, 1, 0)
		for i, v := range noteVersions() {
			procSendMessageW.Call(h.combo, 0x143, 0, uintptr(unsafe.Pointer(utf16Ptr(v))))
			if v == h.version {
				procSendMessageW.Call(h.combo, 0x14e, uintptr(i), 0)
			}
		}
		y += 38
	}
	style := uintptr(WS_TABSTOP | 0x0800 | 0x0004 | 0x0040)
	if !short && page != "about" {
		style |= 0x00200000
	}
	bodyX := int32(20)
	if short {
		img := ctrl("STATIC", "", 3|0x40, 18, y, 32, 32, 713)
		ico, _, _ := procLoadIconW.Call(0, 32516)
		procSendMessageW.Call(img, 0x170, ico, 0)
		bodyX = 64
	}
	h.body = ctrl("EDIT", windowsLines(body), style, bodyX, y, width-bodyX-20, height-66-y, 701)
	closeLabel := tr("关闭")
	if page == "offer" {
		closeLabel = tr("暂不下载")
	} else if page == "install" {
		closeLabel = tr("稍后安装")
	}
	if page == "download" {
		closeLabel = tr("取消下载")
	}
	buttons = append(buttons, helpAction{closeLabel, a.closeHelp})
	// Measure translated captions, keeping each action within the client area.
	dc, _, _ := windowDC.Call(h.hwnd)
	widths := make([]int32, len(buttons))
	total := int32(0)
	for i, b := range buttons {
		widths[i] = max(84, unscaleDPI(measureTextWidth(dc, b.label, h.font), dpi)+26)
		total += widths[i] + 8
	}
	releaseDC.Call(h.hwnd, dc)
	x := width - 18 - total + 8
	if x < 18 {
		x = 18
		for i := range widths {
			widths[i] = (width-28)/int32(len(buttons)) - 8
		}
	}
	for i, b := range buttons {
		id := 720 + i
		h.actions[id] = b.run
		bw := widths[i]
		button := ctrl("BUTTON", b.label, WS_TABSTOP|0xb, x, height-48, bw, 32, id)
		subclassButton.Call(button, buttonCallback, 1, 0)
		x += bw + 8
	}
	a.refreshHelpTheme()
	invalidate(h.hwnd)
	return true
}

func (a *App) resizeHelp(dpi uint32, suggested RECT) {
	h := &a.help
	if dpi < 96 || h.dpi == dpi {
		return
	}
	focused, _, _ := getFocusWindow.Call()
	id, _, _ := getControlID.Call(focused)
	if h.combo != 0 || h.page == "download" {
		h.text = nameDialogText(h.body)
	}
	line, _, _ := procSendMessageW.Call(h.body, 0xce, 0, 0) // EM_GETFIRSTVISIBLELINE
	// Rebuild at the destination monitor's DPI, even if the player stays put.
	a.layoutHelp(dpi, h.page, h.title, h.text, h.buttons...)
	procSetWindowPos.Call(h.hwnd, 0, uintptr(suggested.Left), uintptr(suggested.Top), 0, 0, SWP_NOZORDER|SWP_NOACTIVATE|1)
	procSendMessageW.Call(h.body, 0xb6, 0, line) // EM_LINESCROLL
	for _, v := range h.controls {
		if next, _, _ := getControlID.Call(v); id == next && id != 0 {
			procSetFocus.Call(v)
			break
		}
	}
}

func (a *App) helpMessage(m *MSG) bool {
	h := &a.help
	if h.hwnd == 0 {
		return false
	}
	if m.Hwnd != h.hwnd {
		if child, _, _ := isHelpChild.Call(h.hwnd, m.Hwnd); child == 0 {
			return false
		}
	}
	if (m.Message == 0x104 || m.Message == 0x105) && m.WParam == VK_MENU {
		return true
	}
	if m.Message == WM_KEYDOWN && (m.WParam == VK_RETURN || m.WParam == VK_ESCAPE) {
		if h.combo != 0 && m.Hwnd == h.combo {
			if open, _, _ := procSendMessageW.Call(h.combo, 0x157, 0, 0); open != 0 {
				return false
			}
		}
		if m.LParam&(1<<30) != 0 {
			return true
		}
		if m.WParam == VK_ESCAPE {
			a.closeHelp()
			return true
		}
		// Owner-drawn buttons have no default ID. Only invoke the actual focus.
		id, _, _ := getControlID.Call(m.Hwnd)
		if h.actions[int(id)] != nil {
			procSendMessageW.Call(m.Hwnd, 0xf5, 0, 0)
			return true
		}
		if h.combo != 0 && m.Hwnd == h.combo {
			procSendMessageW.Call(h.combo, 0x14f, 1, 0)
		}
		return true
	}
	handled, _, _ := procIsDialogMessageW.Call(h.hwnd, uintptr(unsafe.Pointer(m)))
	return handled != 0
}
