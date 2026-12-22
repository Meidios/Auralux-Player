package main

import (
	"unsafe"
)

const playlistFocus = "Playlist · Up / Down to select, Enter to play"

func (a *App) focusPlaylist() {
	p := a.activePlaylist()
	if a.libraryHidden || p == nil || len(p.Tracks) == 0 {
		a.clearNavigation()
		return
	}
	p.Selected = max(0, min(p.Selected, len(p.Tracks)-1))
	p.Scroll = min(p.Selected, max(p.Scroll, p.Selected-a.playlistVisibleRows()+1))
	a.clampPlaylistScroll()
	a.hoverDirty = false
	a.nav = navigation{focus: playlistFocus, tip: controlRef{a.playlistRowRect(p.Selected), playlistFocus}, shown: true}
	if a.hwnd != 0 {
		invalidate(a.hwnd)
	}
}

// Keep keyboard modifiers separate from mouse commands that reuse onKey.
func (a *App) workspaceKey(key uint32, ctrl, shift bool) {
	if activePopup != nil || currentNameDialog != nil || currentNotice != nil || a.dragOutActive {
		return
	}
	if a.dragMode != 0 {
		if key == VK_ESCAPE {
			a.cancelPlaylistGesture()
		}
		return
	}
	if a.playlistMenuOpen {
		if !ctrl {
			a.playlistMenuKey(key)
		}
		return
	}
	p := a.activePlaylist()
	list := !a.libraryHidden && p != nil && len(p.Tracks) > 0
	if ctrl {
		if list && !shift {
			switch key {
			case 'C':
				a.copySelectedTracksToClipboard()
			case 'A':
				a.playlistSel.clickSingle(p.ID, 0)
				a.playlistSel.clickRange(p.ID, len(p.Tracks)-1, 0)
				a.focusPlaylist()
			}
		}
		return
	}
	if key == 0x5d || key == 0x79 && shift { // Apps or Shift+F10
		if list && (a.nav.focus == "" || a.nav.focus == playlistFocus) {
			a.focusPlaylist()
			r := a.nav.tip.r
			a.clearNavigation()
			a.showPlaylistMenu(r.Left+24, r.Top+rectH(r)/2)
		}
		return
	}
	if list && a.nav.focus == playlistFocus {
		next := p.Selected
		switch key {
		case VK_UP:
			next--
		case VK_DOWN:
			next++
		case VK_HOME:
			next = 0
		case VK_END:
			next = len(p.Tracks) - 1
		case VK_DELETE:
			if !shift {
				a.removeSelected()
				a.focusPlaylist()
			}
			return
		default:
			a.onKey(key)
			return
		}
		a.applyPlaylistRowClick(p, max(0, min(next, len(p.Tracks)-1)), false, shift)
		a.focusPlaylist()
		return
	}
	if key == VK_DELETE && (!list || shift || a.nav.focus != "") {
		return
	}
	a.onKey(key)
}

func (a *App) onKey(key uint32) {
	if a.playlistMenuOpen {
		a.playlistMenuKey(key)
		return
	}
	if a.navigate(key, key == 9 && keyDown(VK_SHIFT)) {
		return
	}
	if key == 0x70 {
		a.openSettings(settingsGuide)
		return
	}
	switch key {
	case VK_SPACE:
		if a.disabledReason(a.layout.PlayBtn) != "" {
			return
		}
		p := a.activePlaylist()
		if a.current < 0 && p != nil && len(p.Tracks) > 0 {
			a.loadTrack(maxi(p.Selected, 0), true)
		} else {
			a.togglePlayback()
		}
	case VK_LEFT:
		a.markLoudnessDiscontinuity()
		a.engine.SeekSeconds(a.engine.PositionSeconds() - 5)
	case VK_RIGHT:
		a.markLoudnessDiscontinuity()
		a.engine.SeekSeconds(a.engine.PositionSeconds() + 5)
	case VK_UP:
		a.setPlaybackVolume(a.engine.Volume() + 0.05)
	case VK_DOWN:
		a.setPlaybackVolume(a.engine.Volume() - 0.05)
	case VK_DELETE:
		a.removeSelected()
	case VK_HOME:
		if p := a.activePlaylist(); p != nil && len(p.Tracks) > 0 {
			p.Selected = 0
			a.playlistSel.reset()
			p.Scroll = 0
		}
	case VK_END:
		if p := a.activePlaylist(); p != nil && len(p.Tracks) > 0 {
			p.Selected = len(p.Tracks) - 1
			p.Scroll = a.playlistMaxScroll()
			a.playlistSel.reset()
		}
	case 'O':
		a.openFilesDialog()
	case 'L':
		a.loop = !a.loop
		a.engine.SetLoop(a.loop)
	case 'C':
		a.continuousPlay = !a.continuousPlay
		a.saveLayoutConfig()
	case 'H':
		a.setLoudnessWindow((a.loudnessWindow + 1) % 5)
	case 'Z':
		if a.engine.InputActive() {
			break
		}
		start, end := a.waveView()
		if a.waveZoom >= 16 {
			a.waveZoom = 1
			a.waveOffset = 0
		} else {
			a.zoomWave(1, start+(end-start)/2)
		}
	case 'F':
		a.cycleSpectrumFFT()
	case 'G':
		a.cycleStereoMode()
	case 'V':
		a.cycleAnalyzerView()
	}
	invalidate(a.hwnd)
}
func (a *App) onMouseDown(x, y int32) {
	l := a.layout
	if a.nav.shown {
		a.clearNavigation()
	}
	if a.handlePlaylistSelectorMenuClick(x, y) {
		return
	}
	for _, r := range []RECT{l.InputBtn, l.DeviceBtn, l.PrevBtn, l.PlayBtn, l.NextBtn, l.StopBtn} {
		if pointInRect(x, y, r) && a.disabledReason(r) != "" {
			return
		}
	}
	switch {
	case a.notice != "" && pointInRect(x, y, l.noticeRect()):
		a.openNotice()
	case pointInRect(x, y, l.SplitWave):
		a.dragMode = dragSplitWaveMode
		procSetCapture.Call(a.hwnd)
	case pointInRect(x, y, l.FileInfoFolderBtn):
		if t, _ := a.selectedFileInfoTrack(); t != nil {
			a.openSelectedFileFolder()
		}
	case pointInRect(x, y, l.FileInfoCopyBtn):
		if t, _ := a.selectedFileInfoTrack(); t != nil {
			a.copySelectedFilePath()
		}
	case pointInRect(x, y, l.SplitPlaylist):
		a.dragMode = dragSplitPlaylistMode
		procSetCapture.Call(a.hwnd)
	case pointInRect(x, y, l.SplitRight):
		a.dragMode = dragSplitRightMode
		procSetCapture.Call(a.hwnd)
	case pointInRect(x, y, l.SplitLoudnessSpectrum):
		a.dragMode = dragSplitLoudnessMode
		procSetCapture.Call(a.hwnd)
	case pointInRect(x, y, l.SplitMeterStereo):
		a.dragMode = dragSplitStereoMode
		procSetCapture.Call(a.hwnd)
	case pointInRect(x, y, l.SplitPlaylistInfo):
		a.dragMode = dragSplitPlaylistInfoMode
		procSetCapture.Call(a.hwnd)
	case pointInRect(x, y, l.PlaylistSelector):
		a.showPlaylistSelectorMenu()
	case pointInRect(x, y, l.OpenBtn) || len(a.activePlaylist().Tracks) == 0 && pointInRect(x, y, a.emptyAddRect()):
		a.openFilesDialog()
	case pointInRect(x, y, l.NewListBtn):
		a.createPlaylist()

	case pointInRect(x, y, l.PrevBtn):
		a.prevTrack()
	case pointInRect(x, y, l.PlayBtn):
		a.onKey(VK_SPACE)
		return
	case pointInRect(x, y, l.StopBtn):
		a.manualStop = true
		a.historyClock.pending = 0
		a.engine.Stop()
	case pointInRect(x, y, l.NextBtn):
		a.nextTrack(false)
	case pointInRect(x, y, l.LoopBtn):
		a.onKey('L')
		return
	case pointInRect(x, y, l.PlayModeBtn):
		a.onKey('C')
		return
	case pointInRect(x, y, l.LibraryBtn):
		a.toggleLibrary()
		return
	case pointInRect(x, y, l.UpdateBtn):
		a.activateUpdate()
		return
	case pointInRect(x, y, l.SettingsBtn):
		a.openSettings(settingsGeneral)
		return
	case pointInRect(x, y, l.Loudness5Btn):
		a.setLoudnessWindow(0)
	case pointInRect(x, y, l.Loudness15Btn):
		a.setLoudnessWindow(1)
	case pointInRect(x, y, l.Loudness30Btn):
		a.setLoudnessWindow(2)
	case pointInRect(x, y, l.Loudness60Btn):
		a.setLoudnessWindow(3)
	case pointInRect(x, y, l.LoudnessFullBtn):
		a.setLoudnessWindow(4)
	case a.openParameter(x, y):
		return
	case a.analyzerView == analyzerViewSpectrum && pointInRect(x, y, l.SpectrumHoldBtn):
		a.toggleSpectrumMode(spectrumModeHold)
	case a.analyzerView == analyzerViewSpectrum && pointInRect(x, y, l.SpectrumFreezeBtn):
		a.toggleSpectrumMode(spectrumModeFreeze)
	case a.analyzerView == analyzerViewLiveSpectrogram && pointInRect(x, y, l.SpectrogramFreezeBtn):
		a.liveSpectrogram.frozen = !a.liveSpectrogram.frozen
		a.invalidateDynamic(dirtySpectrum, a.layout.Spectrum)
	case a.analyzerView != analyzerViewSpectrum && pointInRect(x, y, a.spectrogramFrequencyRulerRect()):
		a.dragMode = dragSpectrogramFreqMode
		a.spectrogramFreqDragY = y
		procSetCapture.Call(a.hwnd)
	case pointInRect(x, y, l.StereoColorBtn):
		a.stereoPhosphor.blue = !a.stereoPhosphor.blue
		if a.stereoPhosphor.composedFrameValid && !a.stereoPhosphor.composedBlank {
			a.stereoPhosphor.renderStereoColors()
		}
		a.saveLayoutConfig()
		a.invalidateDynamic(dirtyStereo, a.layout.Stereo)
	case pointInRect(x, y, l.StereoNormalizeBtn):
		a.toggleStereoNormalize()
	case pointInRect(x, y, l.ResetBtn):
		a.engine.ResetMeters()
		a.peakL, a.peakR = 0, 0
		a.rmsL, a.rmsR = 0, 0
		a.vuHoldL, a.vuHoldR = 0, 0
		a.vuHoldAgeL, a.vuHoldAgeR = 0, 0
		a.clips = 0
		a.lufsM = -120
		a.lufsS = -120
		a.lufsI = -120
		a.lra = 0
		a.truePeak = -120
		a.meterDisplayInit = false
		a.measuredWindow, a.displayWindow = meterWindow{}, meterWindow{}
		a.pendingSamplePeak = 0
		a.loudnessHistory = sampleHistory{}
		a.loudnessLoopMarkers = nil
		a.loudnessElapsed = 0
		a.loudnessRenderElapsed = 0
		a.historyClock = historyClock{}
		a.loudnessSegment = 0
		a.correlation = 0
		a.correlationDisplay = 0
		a.correlationValid = false
		a.stereoPointCount = 0
		a.stereoNormalizeGain = 1
		a.stereoPhosphor.reset()
		a.resetLiveSpectrogram()
	case pointInRect(x, y, l.DeviceBtn):
		a.showDeviceMenu()
	case pointInRect(x, y, l.InputBtn):
		a.showInputMenu()
	case pointInRect(x, y, l.Speaker):
		a.toggleMute()
	case a.current >= 0 && pointInRect(x, y, l.progressHit()):
		a.markLoudnessDiscontinuity()
		a.dragMode = dragSeekMode
		a.dragSeekWave = false
		a.dragSeek = l.Progress
		procSetCapture.Call(a.hwnd)
		a.seekAt(x, a.dragSeek)
	case a.current >= 0 && pointInRect(x, y, a.wavePlotRect()):
		if a.engine.InputActive() {
			break
		}
		a.markLoudnessDiscontinuity()
		a.dragMode = dragSeekMode
		a.dragSeekWave = true
		a.dragSeek = a.wavePlotRect()
		procSetCapture.Call(a.hwnd)
		a.seekWaveAt(x)
	case a.analyzerView == analyzerViewTrackSpectrogram && pointInRect(x, y, analyzerPlotRect(l.Spectrum)):
		if a.engine.InputActive() || a.current < 0 {
			break
		}
		a.markLoudnessDiscontinuity()
		a.dragMode = dragSeekMode
		a.dragSeekTrack = true
		procSetCapture.Call(a.hwnd)
		a.seekSpectrogramAt(x)
	case pointInRect(x, y, l.volumeHit()):
		a.dragMode = dragVolumeMode
		a.volumeDragStart = a.engine.Volume()
		if a.volumeDragStart > 0.001 {
			a.lastNonZeroVolume = a.volumeDragStart
		}
		procSetCapture.Call(a.hwnd)
		a.volumeAt(x)
	case a.playlistScrollbarHit(x, y):
		track, thumb, ok := a.playlistScrollRects()
		if ok {
			if pointInRect(x, y, inflateRect(thumb, 5, 2)) {
				a.dragMode = dragPlaylistScrollMode
				a.playlistScrollDragOffset = y - thumb.Top
				procSetCapture.Call(a.hwnd)
			} else {
				page := a.playlistVisibleRows()
				if page < 1 {
					page = 1
				}
				if p := a.activePlaylist(); p != nil {
					if y < thumb.Top {
						p.Scroll -= page
					} else if y > thumb.Bottom {
						p.Scroll += page
					}
				}
				a.clampPlaylistScroll()
			}
			_ = track
		}
	case pointInRect(x, y, l.Playlist):
		idx := a.playlistIndexAt(x, y)
		if idx >= 0 {
			p := a.activePlaylist()
			row := a.playlistRowRect(idx)
			if pointInRect(x, y, playlistRemoveRect(row)) {
				a.removeTrackAt(idx)
			} else if p != nil {
				a.beginPlaylistGesture(p, idx, x, y, keyDown(VK_CONTROL), keyDown(VK_SHIFT))
				procSetCapture.Call(a.hwnd)
			}
		} else if a.playlistMultiSelectActive() {
			// Clicking the empty area under the rows drops a multi-selection, the
			// same way Explorer does. A single selection is left untouched, which
			// keeps this branch invisible to the historic behaviour.
			a.playlistSel.reset()
		}
	}
	invalidate(a.hwnd)
}

func (a *App) onMouseDrag(x, y int32) {
	switch a.dragMode {
	case dragSeekMode:
		if a.dragSeekTrack {
			a.seekSpectrogramAt(x)
		} else if a.dragSeekWave {
			a.seekWaveAt(x)
		} else {
			a.seekAt(x, a.dragSeek)
		}
	case dragVolumeMode:
		a.volumeAt(x)
	case dragSplitWaveMode:
		a.wavePanelHeight = max(122, min(y-a.layout.Center.Top-rectH(a.layout.Controls), rectH(a.layout.Center)-rectH(a.layout.Controls)-312))
	case dragSplitPlaylistMode:
		a.resizePlaylist(x)
	case dragSplitRightMode:
		a.resizeRight(x)
	case dragSplitLoudnessMode:
		a.resizeLoudness(y)
	case dragSplitStereoMode:
		a.resizeMeter(y)
	case dragSplitPlaylistInfoMode:
		a.resizeFileInfo(y)
	case dragPlaylistTrackMode:
		a.updatePlaylistGesture(x, y)
		return
	case dragPlaylistScrollMode:
		a.dragPlaylistScrollbar(y)
	case dragSpectrogramFreqMode:
		a.panSpectrogramFrequency(y)
	}
	invalidate(a.hwnd)
}

func (a *App) onDoubleClick(x, y int32) {
	if a.playlistMenuOpen {
		return
	}
	l := a.layout
	if pointInRect(x, y, l.SplitWave) || pointInRect(x, y, l.SplitPlaylist) || pointInRect(x, y, l.SplitRight) || pointInRect(x, y, l.SplitLoudnessSpectrum) || pointInRect(x, y, l.SplitMeterStereo) || pointInRect(x, y, l.SplitPlaylistInfo) {
		a.resetDivider(x, y)
		invalidate(a.hwnd)
		return
	}
	if a.analyzerView != analyzerViewSpectrum && pointInRect(x, y, a.spectrogramFrequencyRulerRect()) {
		a.resetSpectrogramFrequencyView()
		return
	}
	if pointInRect(x, y, a.layout.Playlist) {
		idx := a.playlistIndexAt(x, y)
		if p := a.activePlaylist(); p != nil && idx >= 0 {
			p.Selected = idx
			a.loadTrack(idx, true)
		}
	}
}

func (a *App) setResizeCursor(hwnd uintptr) bool {
	var pt POINT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	pt.X, pt.Y = a.physicalToLogicalPoint(pt.X, pt.Y)
	if pointInRect(pt.X, pt.Y, a.layout.SplitPlaylist) || pointInRect(pt.X, pt.Y, a.layout.SplitRight) {
		procSetCursor.Call(mustLoadCursor(IDC_SIZEWE))
		return true
	}
	if pointInRect(pt.X, pt.Y, a.layout.SplitWave) || pointInRect(pt.X, pt.Y, a.layout.SplitLoudnessSpectrum) || pointInRect(pt.X, pt.Y, a.layout.SplitMeterStereo) || pointInRect(pt.X, pt.Y, a.layout.SplitPlaylistInfo) {
		procSetCursor.Call(mustLoadCursor(IDC_SIZENS))
		return true
	}
	if a.analyzerView != analyzerViewSpectrum && pointInRect(pt.X, pt.Y, a.spectrogramFrequencyRulerRect()) {
		procSetCursor.Call(mustLoadCursor(IDC_SIZENS))
		return true
	}
	return false
}

func (a *App) onWheel(delta int32, flags uint16, x, y int32) {
	if delta == 0 || a.dragMode == dragPlaylistTrackMode {
		return
	}
	if a.playlistMenuOpen && pointInRect(x, y, a.playlistDropdownGeometry().Rect) {
		steps := int(delta / 120)
		if steps == 0 {
			if delta > 0 {
				steps = 1
			} else {
				steps = -1
			}
		}
		a.playlistMenuScroll -= steps
		a.clampPlaylistMenuScroll(a.playlistDropdownGeometry().VisiblePlaylists)
		a.invalidateDynamic(dirtyPlaylist, a.layout.Playlist)
		return
	}
	if a.playlistMenuOpen {
		return
	}
	if pointInRect(x, y, a.layout.PlaylistSelector) {
		a.switchPlaylistByWheel(delta)
		return
	}
	if pointInRect(x, y, inflateRect(a.layout.LoudnessTargetBtn, 4, 4)) {
		a.adjustCustomLoudnessTarget(delta)
		return
	}
	if pointInRect(x, y, loudnessPlotRect(a.layout.Loudness)) {
		if keyDown(VK_MENU) {
			a.adjustLoudnessVerticalZoom(delta, y)
		} else {
			a.adjustLoudnessHorizontalZoom(delta)
		}
		return
	}
	if a.analyzerView != analyzerViewSpectrum && (pointInRect(x, y, a.spectrogramFrequencyRulerRect()) || flags&MK_CONTROL != 0 && pointInRect(x, y, analyzerPlotRect(a.layout.Spectrum))) {
		a.adjustSpectrogramFrequencyZoom(delta, y)
		return
	}
	if a.analyzerView == analyzerViewTrackSpectrogram && pointInRect(x, y, analyzerPlotRect(a.layout.Spectrum)) {
		if a.engine.InputActive() || a.current < 0 {
			return
		}
		if flags&MK_SHIFT != 0 {
			direction := 1
			if delta > 0 {
				direction = -1
			}
			a.panWave(direction)
		} else {
			step := -1
			if delta > 0 {
				step = 1
			}
			a.zoomWave(step, a.spectrogramRatioAtX(x))
		}
		a.invalidateDynamic(dirtyWave|dirtySpectrum, a.layout.Center)
		return
	}
	if pointInRect(x, y, a.layout.Playlist) {
		p := a.activePlaylist()
		if p == nil {
			return
		}
		step := 1
		if delta > 0 {
			step = -1
		}
		p.Scroll += step * 3
		max := a.playlistMaxScroll()
		if p.Scroll < 0 {
			p.Scroll = 0
		}
		if p.Scroll > max {
			p.Scroll = max
		}
		a.invalidateDynamic(dirtyPlaylist, a.layout.Playlist)
		return
	}

	if pointInRect(x, y, a.layout.Wave) {
		if a.engine.InputActive() {
			return
		}
		if flags&MK_SHIFT != 0 {
			direction := 1
			if delta > 0 {
				direction = -1
			}
			a.panWave(direction)
		} else {
			step := -1
			if delta > 0 {
				step = 1
			}
			a.zoomWave(step, a.waveRatioAtX(x))
		}
		invalidateArea(a.hwnd, a.layout.Wave)
		return
	}

	// Volume changes are accepted only while the pointer is over the visible
	// volume slider hit area. Scrolling elsewhere must not alter playback level.
	volumeHit := a.layout.volumeHit()
	if !pointInRect(x, y, volumeHit) {
		return
	}

	steps := float32(delta) / 120.0
	if steps > 4 {
		steps = 4
	}
	if steps < -4 {
		steps = -4
	}
	v := a.engine.Volume() + steps*0.04
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	a.setPlaybackVolume(v)
	a.invalidateDynamic(dirtyControls, a.layout.Controls)
}
