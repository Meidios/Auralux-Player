package main

import "path/filepath"

func (a *App) over(r RECT) bool {
	return rectW(r) > 0 && rectH(r) > 0 && pointInRect(a.hover.X, a.hover.Y, r)
}

func toolbarButtonFace(r RECT) RECT {
	const w, h = toolbarButtonWidth, toolbarButtonHeight
	return makeRect(r.Left+(rectW(r)-w)/2, r.Top+(rectH(r)-h)/2, w, h)
}

func (a *App) drawToolbarButton(dc uintptr, target RECT, icon string) {
	face := toolbarButtonFace(target)
	if bg := a.feedback(target, cHeader, false); bg != cHeader {
		fillRound(dc, face, controlRadius, bg)
	}
	a.vector(dc, icon, icon, face, toolbarIconSize, cText)
}

func (a *App) drawHeader(dc uintptr) {
	l := a.layout
	r := l.Header
	fill(dc, r, cHeader)
	line(dc, 0, r.Bottom-1, r.Right, r.Bottom-1, cEdge, 1)
	a.drawToolbarButton(dc, l.LibraryBtn, "work_library")
	end := l.SettingsBtn.Left
	if b := l.UpdateBtn; rectW(b) > 0 {
		end = b.Left
		bg := selectionOn(cHeader)
		if a.over(b) && a.help.job == "" {
			bg = selectionOn(cHover)
		}
		fillRound(dc, b, rectH(b)/2, bg)
		if a.help.job == "download" && a.help.percent > 0 {
			if saved, _, _ := procSaveDC.Call(dc); saved != 0 {
				procIntersectClipRect.Call(dc, uintptr(b.Left), uintptr(b.Top), uintptr(b.Left+rectW(b)*int32(a.help.percent)/100), uintptr(b.Bottom))
				fillRound(dc, b, rectH(b)/2, lerpColor(bg, cLink, .19))
				procRestoreDC.Call(dc, saved)
			}
		}
		text(dc, a.help.updateLabel(), b, a.fontSmall, cText, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	}
	if path := a.currentTrackPath(); path != "" {
		fileBox := RECT{l.LibraryBtn.Right + 10, 0, end - 24, toolbarHeight}
		text(dc, fitTrackName(dc, filepath.Base(path), rectW(fileBox), a.fontBody), fileBox, a.fontBody, cText, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
	a.drawToolbarButton(dc, l.SettingsBtn, "work_settings")
	a.drawWindowButtons(dc)
}

func (l *Layout) updateButton(label string) {
	l.UpdateBtn = RECT{}
	if label != "" {
		width := int32(112)
		if displayLanguage == english {
			width = 152
		}
		if label == tr("正在停止后台任务并重启…") {
			width = 202
			if displayLanguage == english {
				width = 292
			}
		}
		l.UpdateBtn = makeRect(l.SettingsBtn.Left-width-6, 6, width, toolbarHeight-12)
	}
}

func (a *App) drawRoutes(dc uintptr) {
	strip := a.layout.Routing
	fill(dc, strip, cPanel)
	line(dc, strip.Left, strip.Bottom-1, strip.Right, strip.Bottom-1, cEdge, 1)
	row := func(r RECT, role, label string, active bool) {
		bg, tint, labelTint := a.feedback(r, cCard, false), cMuted, cText
		if active {
			tint = cLink
		}
		if a.over(r) {
			tint = cText
		}
		edge := cBorder
		if a.disabledReason(r) != "" {
			bg, tint, labelTint, edge = cDisabledFill, cDisabled, cDisabled, cDisabledEdge
		}
		fillRound(dc, r, controlRadius, bg)
		if a.themeMode == 1 {
			strokeRound(dc, r, controlRadius, edge, 1)
		}
		divider, padding, arrow := int32(40), int32(8), int32(24)
		if rectW(r) < 164 {
			divider, padding, arrow = 34, 6, 19
		}
		text(dc, role, makeRect(r.Left, r.Top, divider, rectH(r)), a.fontTiny, tint, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		line(dc, r.Left+divider, r.Top+7, r.Left+divider, r.Bottom-7, cEdge, 1)
		text(dc, label, RECT{r.Left + divider + padding, r.Top, r.Right - arrow, r.Bottom}, a.fontSmall, labelTint, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
		a.vector(dc, "work_down", "chevron_down", makeRect(r.Right-arrow, r.Top, arrow, rectH(r)), 14, cMuted)
	}
	row(a.layout.InputBtn, "IN", a.inputButtonLabel(), a.frame.live)
	row(a.layout.DeviceBtn, "OUT", a.deviceButtonLabel(), true)
}

func (a *App) toggleLibrary() {
	a.clearNavigation()
	a.playlistMenuOpen = false
	a.libraryHidden = !a.libraryHidden
	a.layout = a.calculateLayout(a.layout.Client)
	if a.hwnd != 0 {
		a.saveLayoutConfig()
		invalidate(a.hwnd)
	}
}
