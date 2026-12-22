package main

import (
	"sort"
	"time"
)

type controlRef struct {
	r    RECT
	hint string
}
type navigation struct {
	focus    string
	tip      controlRef
	due      time.Time
	shown    bool
	lines    []string
	tipWidth int32
}

func (l Layout) playlistControl() controlRef {
	return controlRef{l.PlaylistSelector, "Switch or manage playlists"}
}
func (a *App) controls() []controlRef { return a.controlList(false) }
func (a *App) visibleControls() []controlRef {
	l := a.layout
	items := []controlRef{
		{l.LibraryBtn, "Show or hide playlist and file info"},
		{l.UpdateBtn, a.help.updateLabel() + " · " + a.help.release.version()},
		{l.SettingsBtn, tr("设置")},
		{l.InputBtn, "Input · " + a.inputButtonLabel()}, {l.DeviceBtn, "Output · " + a.deviceButtonLabel()},
		l.playlistControl(),
		{l.NewListBtn, "New playlist"},
		{l.OpenBtn, "Add audio files   O"},
	}
	if p := a.activePlaylist(); !a.libraryHidden && p != nil && len(p.Tracks) > 0 {
		items = append(items, controlRef{a.playlistRowRect(max(p.Scroll, min(p.Selected, p.Scroll+a.playlistVisibleRows()-1))), playlistFocus})
	}
	if a.notice != "" {
		hint := "Show details"
		if a.noticeError && !a.engineReady.Load() {
			hint = "Audio engine unavailable · Open details to retry"
		}
		items = append(items, controlRef{l.noticeRect(), hint})
	}
	if t, _ := a.selectedFileInfoTrack(); t != nil {
		items = append(items, controlRef{l.FileInfoCopyBtn, "Copy file path"}, controlRef{l.FileInfoFolderBtn, "Open containing folder"})
	}
	items = append(items, controlRef{l.PrevBtn, "Previous track"}, controlRef{l.PlayBtn, "Play / pause   Space"}, controlRef{l.NextBtn, "Next track"}, controlRef{l.StopBtn, "Stop"}, controlRef{l.LoopBtn, "Loop track   L"}, controlRef{l.PlayModeBtn, "Continuous / single play   C"}, controlRef{l.Speaker, "Mute / restore volume"})
	for _, v := range a.parameters() {
		items = append(items, controlRef{v.bounds, v.label})
	}
	if a.analyzerView == analyzerViewSpectrum {
		items = append(items, controlRef{l.SpectrumHoldBtn, "Peak hold"}, controlRef{l.SpectrumFreezeBtn, "Freeze spectrum"})
	}
	if a.analyzerView == analyzerViewLiveSpectrogram {
		items = append(items, controlRef{l.SpectrogramFreezeBtn, "Freeze spectrogram"})
	}
	for i, r := range []RECT{l.Loudness5Btn, l.Loudness15Btn, l.Loudness30Btn, l.Loudness60Btn, l.LoudnessFullBtn} {
		items = append(items, controlRef{r, "Loudness history · " + []string{"5 s", "15 s", "30 s", "60 s", "Full"}[i]})
	}
	items = append(items, controlRef{l.ResetBtn, "Reset meters and history"}, controlRef{l.StereoColorBtn, "Switch scope palette"}, controlRef{l.StereoNormalizeBtn, "Normalize scope display"})
	visible := items[:0]
	for _, v := range items {
		if rectW(v.r) > 0 && rectH(v.r) > 0 {
			visible = append(visible, v)
		}
	}
	return visible
}
func (a *App) controlList(includeDisabled bool) []controlRef {
	items := a.visibleControls()
	enabled := items[:0]
	for _, v := range items {
		if reason := a.disabledReason(v.r); reason != "" {
			if !includeDisabled {
				continue
			}
			v.hint = reason
		}
		enabled = append(enabled, v)
	}
	return enabled
}

func (a *App) focusControl(v controlRef) {
	if v.hint == playlistFocus {
		a.focusPlaylist()
		return
	}
	a.hoverDirty = false
	a.nav = navigation{focus: v.hint, tip: v, shown: true}
	if a.hwnd != 0 {
		invalidate(a.hwnd)
	}
}
func (a *App) clearNavigation() {
	visible := a.nav.shown || a.nav.focus != ""
	a.nav = navigation{}
	if visible && a.hwnd != 0 {
		invalidate(a.hwnd)
	}
}
func (a *App) navigate(key uint32, reverse bool) bool {
	if key == VK_ESCAPE {
		a.clearNavigation()
		return true
	}
	if key != 9 && key != VK_RETURN {
		return false
	}
	items := a.controls()
	index := -1
	for i, v := range items {
		if v.hint == a.nav.focus || a.nav.focus != "" && (v.r == a.layout.DeviceBtn || v.r == a.layout.InputBtn) && v.r == a.nav.tip.r {
			index = i
			break
		}
	}
	if key == VK_RETURN {
		if a.nav.focus == playlistFocus {
			if p := a.activePlaylist(); p != nil && p.Selected >= 0 {
				a.loadTrack(p.Selected, true)
			}
			return true
		}
		if a.nav.focus != "" && index < 0 {
			a.clearNavigation()
			return true
		}
		if index >= 0 {
			r := items[index].r
			if r == a.layout.SettingsBtn {
				a.openSettings(settingsGeneral)
				return true
			}
			a.onMouseDown((r.Left+r.Right)/2, (r.Top+r.Bottom)/2)
			if !a.playlistMenuOpen && a.nav.focus == "" {
				for _, v := range a.controls() {
					if v.r == r {
						a.focusControl(v)
						break
					}
				}
			}
		} else if p := a.activePlaylist(); p != nil && p.Selected >= 0 {
			a.loadTrack(p.Selected, true)
		}
		return true
	}
	if reverse {
		if index <= 0 {
			index = len(items)
		}
		index--
	} else {
		index = (index + 1) % len(items)
	}
	a.focusControl(items[index])
	return true
}
func (a *App) hintGroup(r RECT) RECT {
	l := a.layout
	for _, part := range []RECT{l.Header, l.Routing, l.Controls, l.Playlist, l.Spectrum, l.Stereo, l.Loudness, l.FileInfo} {
		if pointInRect(r.Left, r.Top, part) {
			return part
		}
	}
	return RECT{}
}
func (a *App) trackHint() {
	if a.dragMode != 0 || a.playlistMenuOpen || a.nav.focus != "" && a.hover == hoverOutsidePoint() {
		return
	}
	if a.nav.focus == "" && pointInRect(a.hover.X, a.hover.Y, a.nav.tip.r) {
		return
	}
	now := time.Now()
	if a.nav.focus == "" && a.nav.shown {
		a.motion.hintGroup = a.hintGroup(a.nav.tip.r)
		a.motion.hintUntil = now.Add(220 * time.Millisecond)
	}
	a.clearNavigation()
	arm := func(v controlRef) {
		a.nav.tip = v
		if now.Before(a.motion.hintUntil) && a.motion.hintGroup != (RECT{}) && a.hintGroup(v.r) == a.motion.hintGroup && !rectsOverlap(v.r, a.layout.Playlist) {
			a.nav.shown = true
			if a.hwnd != 0 {
				invalidate(a.hwnd)
			}
		} else {
			a.nav.due = now.Add(hintDelay)
		}
	}
	var hot RECT
	defer func() { a.motion.hover(hot, now) }()
	if a.over(a.emptyAddRect()) {
		if p := a.activePlaylist(); p != nil && len(p.Tracks) == 0 {
			hot = a.emptyAddRect()
			return
		}
	}
	for _, v := range a.controlList(true) {
		if v.hint != playlistFocus && a.over(v.r) {
			if a.disabledReason(v.r) == "" {
				hot = v.r
			}
			arm(v)
			return
		}
	}
	if a.over(a.layout.Wave) && !a.over(a.wavePlotRect()) && a.hover.Y < a.layout.Wave.Top+sectionHeight {
		arm(controlRef{makeRect(a.layout.Wave.Left, a.layout.Wave.Top, 135, sectionHeight), "Waveform · Wheel to zoom, Shift + wheel to pan"})
		return
	}
	if a.over(makeRect(a.layout.Loudness.Left, a.layout.Loudness.Top, 112, sectionHeight)) {
		arm(controlRef{makeRect(a.layout.Loudness.Left, a.layout.Loudness.Top, 112, sectionHeight), "History · Wheel for time, Alt + wheel for level"})
		return
	}
	if idx := a.playlistIndexAt(a.hover.X, a.hover.Y); idx >= 0 {
		row := a.playlistRowRect(idx)
		t := a.activePlaylist().Tracks[idx]
		hint := t.Path
		if a.trackOffline(t) {
			hint = "Offline · " + hint
		}
		if pointInRect(a.hover.X, a.hover.Y, playlistRemoveRect(row)) {
			arm(controlRef{playlistRemoveRect(row), "Remove from playlist"})
			return
		}
		row.Right -= 28
		arm(controlRef{row, hint})
	}
}

// Wrap paths and routing labels even when the name has no word breaks.
func wrapHint(dc uintptr, label string, font uintptr, width int32) []string {
	runes := []rune(label)
	lines := make([]string, 0, 2)
	for len(runes) > 0 {
		if len(lines) == 5 {
			lines = append(lines, fitTrackName(dc, string(runes), width, font))
			break
		}
		n := sort.Search(min(len(runes), int(width)+1), func(i int) bool {
			return measureTextWidth(dc, string(runes[:i+1]), font) > width
		})
		n = max(1, n)
		lines = append(lines, string(runes[:n]))
		runes = runes[n:]
	}
	return lines
}

func (a *App) drawNavigation(dc uintptr) {
	if a.playlistMenuOpen || !a.nav.shown {
		return
	}
	tip := a.nav.tip
	if a.nav.focus == playlistFocus {
		if p := a.activePlaylist(); p != nil && p.Selected >= p.Scroll && p.Selected < p.Scroll+a.playlistVisibleRows() && p.Selected < len(p.Tracks) {
			strokeRound(dc, a.playlistRowRect(p.Selected), controlRadius, cText, 1)
		}
		return
	}
	if a.nav.focus != "" {
		r := tip.r
		if r == a.layout.SettingsBtn || r == a.layout.LibraryBtn {
			r = toolbarButtonFace(r)
		}
		strokeRound(dc, inflateRect(r, 2, 2), controlRadius, cText, 1)
	}
	if a.nav.lines == nil {
		w := min(560, rectW(a.layout.Client)-16, measureTextWidth(dc, tip.hint, a.fontSmall)+24)
		a.nav.tipWidth = w
		a.nav.lines = wrapHint(dc, tip.hint, a.fontSmall, max(1, w-20))
	}
	w, h := a.nav.tipWidth, 12+18*int32(len(a.nav.lines))
	x := max(int32(8), min(tip.r.Left, a.layout.Client.Right-w-8))
	y := tip.r.Bottom + 7
	if y+h+4 > a.layout.Client.Bottom {
		y = tip.r.Top - 7 - h
	}
	bubble := makeRect(x, max(4, y), w, h)
	fillRound(dc, bubble, 6, cPanel)
	strokeRound(dc, bubble, 6, cBorder, 1)
	for i, line := range a.nav.lines {
		text(dc, line, makeRect(x+10, bubble.Top+6+int32(i)*18, w-20, 18), a.fontSmall, cText, DT_SINGLELINE|DT_VCENTER|DT_END_ELLIPSIS)
	}
}
