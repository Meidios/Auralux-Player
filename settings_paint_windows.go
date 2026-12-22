package main

import (
	"syscall"
	"unsafe"
)

type settingsLayout struct {
	client, nav, pane, first, second, third, notes RECT
	items                                          map[int]RECT
	scrollMax                                      int32
	viewport                                       RECT
}

func (s *settingsWindow) layout() settingsLayout {
	var client RECT
	procGetClientRect.Call(s.hwnd, uintptr(unsafe.Pointer(&client)))
	u := s.scale
	w, h := rectW(client), rectH(client)
	l := settingsLayout{
		client: client,
		nav:    RECT{u(12), u(settingsTitleHeight + 4), u(172), h - u(12)},
		pane:   RECT{u(182), u(settingsTitleHeight + 4), w - u(12), h - u(12)},
		items:  map[int]RECT{},
	}
	for i := range settingsPages {
		l.items[navBase+i] = makeRect(u(18), u(int32(49+i*41)), u(148), u(37))
	}
	left, right := l.pane.Left+u(13), l.pane.Right-u(13)
	foot := l.pane.Bottom - u(12)
	l.items[IDOK] = RECT{right - u(64), foot - u(29), right, foot}
	l.items[IDCANCEL] = RECT{right - u(134), foot - u(29), right - u(70), foot}
	top, bottom := l.pane.Top+u(12), foot-u(41)
	if s.failure != "" {
		bottom -= u(40)
	}
	// Each ordinary group has its own label above the card. At minimum
	// height tighten the gaps instead of moving the footer off screen.
	caption, gap := u(27), u(14)
	if bottom-top < u(310) {
		caption, gap = u(23), u(7)
	}
	atRight := func(r RECT, width, height int32) RECT {
		return makeRect(right-u(16+width), r.Top+(rectH(r)-u(31))/2, u(width), u(height))
	}
	switch s.page {
	case settingsGeneral:
		row := min(u(85), (bottom-top-3*caption-2*gap)/3)
		l.first = makeRect(left, top+caption, right-left, row)
		l.second = makeRect(left, l.first.Bottom+gap+caption, right-left, row)
		l.third = makeRect(left, l.second.Bottom+gap+caption, right-left, row)
		l.items[idLanguage] = atRight(l.first, 150, 170)
		l.items[idTheme] = atRight(l.second, 150, 110)
		l.items[idLayout] = atRight(l.third, 132, 31)
	case settingsUpdates:
		s.updateLayout(&l, left, top+caption, right, bottom)
	case settingsGuide:
		l.first = RECT{left, top + caption, right, bottom}
		l.items[idGuide] = inflateRect(l.first, -u(16), -u(14))
	case settingsFeedback:
		l.first = makeRect(left, top+caption, right-left, u(85))
		l.second = makeRect(left, l.first.Bottom+gap+caption, right-left, u(85))
		l.items[idIssues] = atRight(l.first, 142, 31)
		l.items[idLogs] = atRight(l.second, 142, 31)
	case settingsAbout:
		l.first = RECT{left, top, right, bottom}
		compact := bottom-top < u(277)
		intro, gap, row := u(106), u(14), u(78)
		if compact {
			intro, gap, row = u(94), u(7), min(u(69), (bottom-top-u(94)-u(14))/2)
		}
		l.first.Bottom = top + intro
		l.second = makeRect(left, l.first.Bottom+gap, right-left, row)
		l.third = makeRect(left, l.second.Bottom+gap, right-left, row)
		l.items[idWebsite], l.items[idProject] = l.second, l.third
	}
	return l
}

func (s *settingsWindow) arrange() {
	l := s.layout()
	if s.page == settingsUpdates {
		reader := s.controls[idNotes]
		if l.scrollMax > 0 {
			dc, _, _ := windowDC.Call(s.hwnd)
			old := selectObject(dc, s.font)
			r := makeRect(0, 0, rectW(l.items[idNotes])-s.scale(18), 0)
			procDrawTextW.Call(dc, uintptr(unsafe.Pointer(utf16Ptr(nameDialogText(reader)))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), 0x10|DT_CALCRECT|DT_NOPREFIX)
			selectObject(dc, old)
			releaseDC.Call(s.hwnd, dc)
			s.notesHeight = rectH(r) + s.scale(24)
			l = s.layout()
		}
		if s.scroll > l.scrollMax {
			s.scroll = l.scrollMax
			l = s.layout()
		}
		s.positionScrollBar(l)
	}
	for id, h := range s.controls {
		r, show := l.items[id]
		if !show {
			procShowWindow.Call(h, 0)
			continue
		}
		procSetWindowPos.Call(h, 0, uintptr(r.Left), uintptr(r.Top), uintptr(rectW(r)), uintptr(rectH(r)), SWP_NOZORDER|SWP_NOACTIVATE|0x40)
		if id == idTheme || id == idLanguage || id == idVersion {
			// Native theme changes can reset the selection field height.
			// CB_SETITEMHEIGHT excludes the border, whose size varies by DPI.
			procSendMessageW.Call(h, 0x153, 0, uintptr(s.scale(26)))
			var outer RECT
			procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&outer)))
			field, _, _ := procSendMessageW.Call(h, 0x154, ^uintptr(0), 0)
			if delta := s.scale(31) - rectH(outer); delta != 0 && int32(field)+delta > 0 {
				procSendMessageW.Call(h, 0x153, ^uintptr(0), uintptr(int32(field)+delta))
			}
		}
		if s.page == settingsUpdates && updateBodyControl(id) {
			if id == idNotes {
				if l.scrollMax > 0 {
					showReaderBar.Call(h, 1, 0)
					procSendMessageW.Call(h, 0x115, 6, 0)
				} else {
					showReaderBar.Call(h, 1, 1)
				}
			}
			s.clipUpdateControl(h, r, l.viewport)
		}
	}
	popupRedraw.Call(s.hwnd, 0, 0, 0x1|0x4|0x80)
}

func (s *settingsWindow) drawOption(a *App, it *drawItem) {
	if it.state&0x1000 != 0 {
		return
	} // The closed field is handled by comboFaceProc.
	r, u := it.rect, s.scale
	fill(it.dc, r, cCard)
	if int32(it.id) < 0 {
		return
	}
	n, _, _ := procSendMessageW.Call(it.hwnd, 0x149, uintptr(it.id), 0) // CB_GETLBTEXTLEN
	if int32(n) <= 0 {
		return
	}
	label := make([]uint16, n+1)
	procSendMessageW.Call(it.hwnd, 0x148, uintptr(it.id), uintptr(unsafe.Pointer(&label[0])))
	if it.state&1 != 0 {
		fillRound(it.dc, inflateRect(r, -u(3), -u(1)), u(5), selectionOn(cCard))
	}
	current, _, _ := procSendMessageW.Call(it.hwnd, 0x147, 0, 0)
	if current == uintptr(it.id) {
		a.vectorAt(it.dc, "work_check", "", makeRect(r.Left+u(6), r.Top, u(14), rectH(r)), u(13), u(13), cText)
	}
	r.Left += u(24)
	r.Right -= u(8)
	text(it.dc, syscall.UTF16ToString(label), r, s.font, cText, DT_SINGLELINE|DT_VCENTER|DT_END_ELLIPSIS)
}

func (s *settingsWindow) drawButton(a *App, it *drawItem) {
	u := s.scale
	id := int(it.ctl)
	dc, r := it.dc, it.rect
	if id == idWebsite || id == idProject || id == idReleases || id == idUpdateSite {
		s.drawLink(a, it, id)
		return
	}
	bg, fg := cCard, cText
	hover, pressed, focused := hotButton == it.hwnd, it.state&1 != 0, it.state&16 != 0
	nav := id >= navBase && id < navBase+len(settingsPages)
	base := cPanel
	if nav {
		base = cCard
		fg = cMuted
	}
	if id == IDOK || id == IDCANCEL {
		base = cSurfaceDeep
	}
	if hover {
		bg, fg = cHover, cText
	}
	if pressed {
		bg = cPressed
	}
	if nav && id-navBase == s.page {
		bg, fg = cEdge, cText
		if a.themeMode == 1 {
			bg = selectionOn(base)
		}
	}
	primary := id == IDOK && a.themeMode == 1
	if primary {
		bg, fg = cAction, cOnAction
		if hover {
			bg = cActionHover
		}
		if pressed {
			bg = cActionPressed
		}
	}
	if it.state&4 != 0 {
		bg, fg = cDisabledFill, cDisabled
	}
	fill(dc, r, base)
	fillRound(dc, r, u(7), bg)
	if !nav && !primary {
		edge := cBorder
		if hover {
			edge = cText
		}
		if it.state&4 != 0 {
			edge = cDisabledEdge
		}
		strokeRound(dc, r, u(7), edge, 1)
	}
	if focused && s.keyboard {
		strokeRound(dc, r, u(7), cText, max(1, u(1)))
		if primary {
			strokeRound(dc, inflateRect(r, -u(2), -u(2)), u(5), cOnAction, 1)
		}
	}
	flags := uint32(DT_CENTER | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS)
	if nav {
		icon := settingsPages[id-navBase].icon
		a.vectorAt(dc, icon, icon, makeRect(r.Left+u(13), r.Top, u(17), rectH(r)), u(17), u(17), fg)
		r.Left += u(40)
		flags = DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS
	}
	text(dc, nameDialogText(it.hwnd), r, s.font, fg, flags)
}

func (s *settingsWindow) paint(dc uintptr, glass bool) {
	l := s.layout()
	u := s.scale
	fill(dc, RECT{0, u(settingsTitleHeight), l.client.Right, l.client.Bottom}, cHeader)
	s.paintTitle(dc, l.client, glass)
	panel := func(r RECT, col uint32, radius int32) {
		fillRound(dc, r, u(radius), col)
		strokeRound(dc, r, u(radius), cEdge, 1)
	}
	panel(l.nav, cCard, 12)
	panel(l.pane, cSurfaceDeep, 12)
	if s.page != settingsAbout && s.page != settingsUpdates {
		panel(l.first, cPanel, 9)
	}
	if s.page == settingsGeneral || s.page == settingsFeedback {
		panel(l.second, cPanel, 9)
	}
	const flags = DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS
	group := func(box RECT, name string) {
		text(dc, tr(name), RECT{box.Left, box.Top - u(24), box.Right, box.Top - u(5)}, s.small, cMuted, flags)
	}
	pair := func(box RECT, id int, label, detail string) {
		x := box.Left + u(16)
		end := l.items[id].Left - u(6)
		mid := (box.Top + box.Bottom) / 2
		text(dc, label, RECT{x, mid - u(22), end, mid}, s.font, cText, flags)
		text(dc, detail, RECT{x, mid + u(2), end, mid + u(23)}, s.small, cMuted, flags)
	}
	switch s.page {
	case settingsGeneral:
		group(l.first, "Language")
		group(l.second, "外观")
		group(l.third, "工作区")
		pair(l.first, idLanguage, tr("界面语言"), tr("下次启动时生效"))
		pair(l.second, idTheme, tr("颜色主题"), tr("保存后立即生效"))
		panel(l.third, cPanel, 9)
		hint := tr("面板尺寸和可见性")
		if s.reset {
			hint = tr("保存后恢复默认布局")
		}
		pair(l.third, idLayout, tr("工作区布局"), hint)
	case settingsUpdates:
		group(l.viewport, "版本更新")
		s.paintUpdates(dc, l, panel)
	case settingsGuide:
		group(l.first, "使用帮助")
		text(dc, "F1", makeRect(l.first.Right-u(54), l.first.Top-u(24), u(54), u(19)), s.small, cMuted, DT_RIGHT|flags)
	case settingsFeedback:
		group(l.first, "反馈渠道")
		group(l.second, "诊断")
		info := l.first
		if rectW(info) >= u(410) {
			aBox := makeRect(info.Left+u(16), (info.Top+info.Bottom-u(30))/2, u(30), u(30))
			theApp.vectorAt(dc, "work_github", "", aBox, u(30), u(30), cText)
			info.Left += u(43)
		}
		pair(info, idIssues, "GitHub Issues", tr("报告问题或建议"))
		pair(l.second, idLogs, tr("运行日志"), tr("仅在本机查看"))
	case settingsAbout:
		r := l.first
		x, y := r.Left+u(5), r.Top+(rectH(r)-u(64))/2
		drawAppIcon(dc, x-u(4), y, u(64))
		start := x + u(70)
		y = r.Top + (rectH(r)-u(86))/2 - u(3)
		text(dc, "Auralux Player", RECT{start, y, r.Right, y + u(26)}, s.product, cText, flags)
		text(dc, tr("音频试听与分析"), RECT{start, y + u(29), r.Right, y + u(65)}, s.small, cMuted, 0x10)
		version := appVersion + "  ·  Windows x64  ·  Meidios"
		if measureTextWidth(dc, version, s.small) > r.Right-start {
			version = appVersion + " · Win x64 · Meidios"
		}
		meta := y + u(64)
		if measureTextWidth(dc, tr("音频试听与分析"), s.small) <= r.Right-start {
			meta = y + u(51)
		}
		text(dc, version, RECT{start, meta, r.Right, meta + u(20)}, s.small, cMuted, flags)
		line(dc, r.Left, r.Bottom-1, r.Right, r.Bottom-1, cEdge, 1)
	}
	if s.failure != "" {
		y := l.items[IDOK].Top
		text(dc, s.failure, RECT{l.pane.Left + u(13), y - u(44), l.pane.Right - u(13), y - u(4)}, s.small, cDanger, 0x10|DT_END_ELLIPSIS)
	}
}

func (s *settingsWindow) drawLink(a *App, it *drawItem, id int) {
	u, dc, r := s.scale, it.dc, it.rect
	card := id == idWebsite || id == idProject
	base, bg := cPanel, cPanel
	if card {
		base = cSurfaceDeep
	}
	if hotButton == it.hwnd {
		bg = cHover
	}
	if it.state&1 != 0 {
		bg = cPressed
	}
	fill(dc, r, base)
	box := r
	fillRound(dc, box, u(9), bg)
	if card {
		strokeRound(dc, box, u(9), cEdge, 1)
	}
	if it.state&16 != 0 && s.keyboard {
		strokeRound(dc, r, u(9), cText, 1)
	}
	const flags = DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS
	cy := (r.Top + r.Bottom) / 2
	label := nameDialogText(it.hwnd)
	end := r.Right - u(6)
	if card {
		icon, detail, domain := "work_website", tr("探索 MEIDIOS"), "meidios.cc"
		if id == idProject {
			icon, detail, domain = "work_github", tr("查看项目源码"), "github.com"
		}
		x := r.Left + u(16)
		a.vectorAt(dc, icon, "", makeRect(x, cy-u(12), u(24), u(24)), u(24), u(24), cText)
		x += u(37)
		end -= u(10)
		right := end - u(108)
		if rectW(r) < u(465) || rectH(r) < u(63) {
			text(dc, label, RECT{x, r.Top, right, r.Bottom}, s.bold, cText, flags)
		} else {
			text(dc, label, RECT{x, cy - u(22), right, cy}, s.bold, cText, flags)
			text(dc, detail, RECT{x, cy + u(2), right, cy + u(22)}, s.small, cMuted, flags)
		}
		label = domain
		r.Left = right
	}
	a.vectorAt(dc, "work_external", "", makeRect(end-u(14), cy-u(7), u(14), u(14)), u(14), u(14), cLink)
	text(dc, label, RECT{r.Left + u(4), r.Top, end - u(19), r.Bottom}, s.small, cLink, flags|DT_RIGHT)
}

var settingsCheckCallback = syscall.NewCallback(settingsCheckProc)

// Let BS_AUTOCHECKBOX handle input, state changes and accessibility.
func settingsCheckProc(hwnd uintptr, msg uint32, wp, lp, id, data uintptr) uintptr {
	if theApp != nil && (msg == WM_PAINT || msg == 0x318) {
		var ps PAINTSTRUCT
		dc := wp
		if msg == WM_PAINT {
			dc, _, _ = procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		s := &theApp.settings
		u := s.scale
		var r RECT
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		fill(dc, r, cPanel)
		box := makeRect(u(2), (rectH(r)-u(13))/2, u(13), u(13))
		on, _, _ := procSendMessageW.Call(hwnd, 0xf0, 0, 0)
		state, _, _ := procSendMessageW.Call(hwnd, 0xf2, 0, 0)
		pressed, hover := state&4 != 0, hotButton == hwnd
		if on == 1 {
			bg := cAction
			if hover {
				bg = cCheckHoverFill
			}
			if pressed {
				bg = cCheckPressFill
			}
			fillRound(dc, box, u(2), bg)
			theApp.vectorAt(dc, "work_check", "work_check", box, u(13), u(13), cCheckGlyph)
		} else {
			edge := cCheckEdge
			if hover {
				edge = cCheckHoverEdge
			}
			if pressed {
				edge = cCheckPressEdge
			}
			fillRound(dc, box, u(2), cCheckFill)
			strokeRound(dc, box, u(2), edge, 1)
		}
		if focus, _, _ := getFocusWindow.Call(); focus == hwnd {
			strokeRound(dc, inflateRect(box, u(2), u(2)), u(3), cText, 1)
		}
		r.Left = u(23)
		text(dc, nameDialogText(hwnd), r, s.font, cText, DT_SINGLELINE|DT_VCENTER|DT_END_ELLIPSIS)
		return 0
	}
	v, _, _ := defaultSubclass.Call(hwnd, uintptr(msg), wp, lp)
	if msg == 7 || msg == 8 || msg == 0xf1 || msg == 0xf3 {
		invalidate(hwnd)
	}
	return v
}
