package main

import "unsafe"

var (
	setPageScroll    = modUser32.NewProc("SetScrollInfo")
	setControlRegion = modUser32.NewProc("SetWindowRgn")
	createClipRegion = modGdi32.NewProc("CreateRectRgn")
	showReaderBar    = modUser32.NewProc("ShowScrollBar")
)

func updateBodyControl(id int) bool {
	switch id {
	case idCheck, idReleases, idUpdateSite, idAutomatic, idVersion, idNotes:
		return true
	}
	return false
}

// A short window scrolls all three cards together. Otherwise only the
// release notes scroll and both update controls remain visible.
func (s *settingsWindow) updateLayout(l *settingsLayout, left, top, right, bottom int32) {
	u := s.scale
	l.viewport = RECT{left, top, right, bottom}
	short := bottom-top < u(380)
	if short {
		right -= u(19)
	}
	start := top - s.scroll
	w := right - left
	narrow := w < u(440)
	h := u(122)
	if narrow {
		h = u(133)
	}
	l.first = makeRect(left, start, w, h)
	l.items[idCheck] = makeRect(right-u(158), start+u(12), u(144), u(34))
	l.items[idReleases] = makeRect(left+u(70), start+u(48), u(143), u(28))
	l.items[idUpdateSite] = makeRect(right-u(111), start+u(48), u(97), u(28))
	l.second = makeRect(left, l.first.Bottom+u(14), w, u(58))
	l.items[idAutomatic] = makeRect(left+u(16), l.second.Top+u(12), w-u(32), u(34))
	l.notes = RECT{left, l.second.Bottom + u(14), right, bottom}
	if short {
		l.notes.Bottom = l.notes.Top + u(118) + max(u(90), s.notesHeight)
		l.scrollMax = max(0, l.notes.Bottom+s.scroll-bottom)
		l.items[idUpdateScroll] = makeRect(right+u(5), top, u(14), bottom-top)
	}
	l.items[idVersion] = makeRect(left+u(16), l.notes.Top+u(48), w-u(32), u(230))
	l.items[idNotes] = RECT{left + u(16), l.notes.Top + u(96), right - u(14), l.notes.Bottom - u(14)}
}

func (s *settingsWindow) positionScrollBar(l settingsLayout) {
	if l.scrollMax == 0 {
		return
	}
	type scrollInfo struct {
		size, mask                 uint32
		min, max, page, pos, track int32
	}
	height := rectH(l.viewport)
	info := scrollInfo{mask: 7, max: l.scrollMax + height - 1, page: height, pos: s.scroll}
	info.size = uint32(unsafe.Sizeof(info))
	setPageScroll.Call(s.controls[idUpdateScroll], 2, uintptr(unsafe.Pointer(&info)), 1)
}

func (s *settingsWindow) clipUpdateControl(h uintptr, r, view RECT) {
	if h == s.controls[idVersion] {
		r.Bottom = r.Top + s.scale(34)
	}
	if r.Top >= view.Top && r.Bottom <= view.Bottom {
		setControlRegion.Call(h, 0, 1)
		return
	}
	top, bottom := max(0, view.Top-r.Top), min(rectH(r), view.Bottom-r.Top)
	if bottom <= top {
		top, bottom = 0, 0
	}
	region, _, _ := createClipRegion.Call(0, uintptr(top), uintptr(rectW(r)), uintptr(bottom))
	if region != 0 {
		if ok, _, _ := setControlRegion.Call(h, region, 1); ok == 0 {
			deleteObject(region)
		}
	}
}

func (s *settingsWindow) scrollUpdatePage(action int, pos int32) {
	l := s.layout()
	step := rectH(l.viewport) - s.scale(30)
	switch action {
	case 0:
		pos = s.scroll - s.scale(24)
	case 1:
		pos = s.scroll + s.scale(24)
	case 2:
		pos = s.scroll - step
	case 3:
		pos = s.scroll + step
	case 4, 5:
	case 6:
		pos = 0
	case 7:
		pos = l.scrollMax
	default:
		return
	}
	if pos = min(l.scrollMax, max(0, pos)); pos != s.scroll {
		s.scroll = pos
		s.arrange()
	}
}

func (s *settingsWindow) revealFocusedUpdate() {
	focus, _, _ := getFocusWindow.Call()
	id, _, _ := getControlID.Call(focus)
	if !updateBodyControl(int(id)) {
		return
	}
	l := s.layout()
	r := l.items[int(id)]
	if id == idVersion {
		r.Bottom = r.Top + s.scale(34)
	}
	if r.Top < l.viewport.Top || rectH(r) > rectH(l.viewport) {
		s.scrollUpdatePage(4, s.scroll+r.Top-l.viewport.Top)
	} else if r.Bottom > l.viewport.Bottom {
		s.scrollUpdatePage(4, s.scroll+r.Bottom-l.viewport.Bottom)
	}
}

func (s *settingsWindow) paintUpdates(dc uintptr, l settingsLayout, panel func(RECT, uint32, int32)) {
	saved, _, _ := procSaveDC.Call(dc)
	if saved == 0 {
		return
	}
	defer procRestoreDC.Call(dc, saved)
	v := l.viewport
	procIntersectClipRect.Call(dc, uintptr(v.Left), uintptr(v.Top), uintptr(v.Right), uintptr(v.Bottom))
	u := s.scale
	for _, r := range []RECT{l.first, l.second, l.notes} {
		panel(r, cPanel, 9)
	}
	const flags = DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS
	x, y := l.first.Left+u(16), l.first.Top
	vtext := appVersion
	if rectW(l.first) >= u(440) {
		vtext = tr("当前版本") + "   " + vtext
	}
	text(dc, vtext, RECT{x, y + u(12), l.items[idCheck].Left - u(4), y + u(46)}, s.bold, cText, flags)
	text(dc, tr("更新来源"), RECT{x, y + u(48), l.items[idReleases].Left, y + u(76)}, s.small, cMuted, flags)
	h := &theApp.help
	status, ink := h.updateStatus()
	text(dc, status, RECT{x, y + u(81), l.first.Right - u(12), l.first.Bottom - u(8)}, s.small, ink, 0x10)
	if h.job == "download" {
		track := makeRect(x, l.first.Bottom-u(12), rectW(l.first)-u(32), u(5))
		fillRound(dc, track, u(2), cEdge)
		track.Right = track.Left + rectW(track)*int32(h.percent)/100
		if rectW(track) > 0 {
			fillRound(dc, track, u(2), cLink)
		}
	}
	text(dc, tr("更新记录"), makeRect(x, l.notes.Top+u(10), rectW(l.notes)-u(32), u(32)), s.heading, cText, flags)
}
