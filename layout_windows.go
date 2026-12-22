package main

const (
	toolbarHeight       int32 = 40
	toolbarButtonWidth  int32 = 34
	toolbarButtonHeight int32 = 30
	toolbarIconSize     int32 = 18
	sectionHeight       int32 = 40
	panelInset          int32 = 14
	controlRadius       int32 = 6
)

type Layout struct {
	LibraryBtn, SettingsBtn, UpdateBtn RECT

	Client, Header, Content, Playlist, FileInfo, Center, Right, Routing, SplitWave, Wave, Loudness, Spectrum, Meter, Stereo, VU, Controls                 RECT
	Loudness5Btn, Loudness15Btn, Loudness30Btn, Loudness60Btn, LoudnessFullBtn, LoudnessTargetBtn                                                         RECT
	AnalyzerViewBtn, SpectrumFFTBtn, SpectrumSmoothBtn, SpectrumTiltBtn, SpectrumBandBtn, SpectrumHoldBtn, SpectrumFreezeBtn                              RECT
	SpectrogramScaleBtn, SpectrogramTimeBtn, SpectrogramRangeBtn, SpectrogramFreezeBtn, StereoModeBtn, StereoStyleBtn, StereoNormalizeBtn, StereoColorBtn RECT
	PlaylistSelector, OpenBtn, NewListBtn, PrevBtn, PlayBtn, StopBtn, NextBtn, LoopBtn, PlayModeBtn, ResetBtn, DeviceBtn, InputBtn                        RECT
	Progress, Volume, Speaker, FileInfoCopyBtn, FileInfoFolderBtn, FileInfoPath, PlaylistScrollTrack, PlaylistScrollThumb                                 RECT
	SplitPlaylist, SplitRight, SplitPlaylistInfo, SplitLoudnessSpectrum, SplitMeterStereo                                                                 RECT
}

func (a *App) calculateLayout(c RECT) Layout {
	l := Layout{Client: c}
	headerH := toolbarHeight
	controlsH := int32(82)
	split := int32(6)
	controlsTop := c.Bottom
	contentW := rectW(c)
	playlistW := a.playlistWidth
	if playlistW < 210 {
		playlistW = 210
	}
	if playlistW > 420 {
		playlistW = 420
	}
	rightW := a.rightWidth
	if rightW < 360 {
		rightW = 360
	}
	if rightW > 620 {
		rightW = 620
	}
	minCenter := int32(520)
	if !a.libraryHidden && playlistW+rightW+split*2+minCenter > contentW {
		over := playlistW + rightW + split*2 + minCenter - contentW
		cutP := over / 2
		cutR := over - cutP
		playlistW -= cutP
		rightW -= cutR
		if playlistW < 210 {
			playlistW = 210
		}
		rightW = max(318, min(rightW, contentW-playlistW-split*2-minCenter))
		playlistW = max(210, min(playlistW, contentW-rightW-split*2-minCenter))
	}

	if a.libraryHidden {
		playlistW = 0
		rightW = min(rightW, contentW-split-minCenter)
	}
	l.Header = makeRect(0, 0, c.Right, headerH)
	l.SettingsBtn = makeRect(c.Right-4*captionWidth, 0, captionWidth, headerH)
	l.updateButton(a.help.updateLabel())
	buttonY := (headerH - toolbarButtonHeight) / 2
	l.LibraryBtn = makeRect(10, buttonY, toolbarButtonWidth, toolbarButtonHeight)
	l.Content = RECT{0, headerH, c.Right, controlsTop}
	minPlaylistH := int32(214)
	minInfoH := int32(194)
	fileInfoH := a.fileInfoHeight
	maxInfoH := controlsTop - headerH - split - minPlaylistH
	if maxInfoH < minInfoH {
		maxInfoH = minInfoH
	}
	if fileInfoH < minInfoH {
		fileInfoH = minInfoH
	}
	if fileInfoH > maxInfoH {
		fileInfoH = maxInfoH
	}
	l.FileInfo = RECT{0, controlsTop - fileInfoH, playlistW, controlsTop}
	l.FileInfoFolderBtn = makeRect(playlistW-44, l.FileInfo.Top+6, 32, 28)
	l.FileInfoCopyBtn = makeRect(playlistW-80, l.FileInfo.Top+6, 32, 28)
	l.FileInfoPath = RECT{}
	l.SplitPlaylistInfo = RECT{0, l.FileInfo.Top - split, playlistW, l.FileInfo.Top}
	l.Playlist = RECT{0, headerH, playlistW, l.SplitPlaylistInfo.Top}
	l.SplitPlaylist = RECT{playlistW, headerH, playlistW + split, c.Bottom}
	if a.libraryHidden {
		l.SplitPlaylist = RECT{}
	}
	l.Right = RECT{c.Right - rightW, headerH, c.Right, c.Bottom}
	l.SplitRight = RECT{l.Right.Left - split, headerH, l.Right.Left, c.Bottom}
	l.Center = RECT{l.SplitPlaylist.Right, headerH, l.SplitRight.Left, c.Bottom}

	// Center column order: waveform, loudness history, spectrum.
	waveH := a.wavePanelHeight
	if waveH == 0 {
		waveH = max(162, rectH(l.Center)*29/100)
	}
	minWave := int32(122)
	minHistory := int32(130)
	minSpec := int32(170)
	maxWave := rectH(l.Center) - controlsH - 2*split - minHistory - minSpec
	if maxWave < minWave {
		maxWave = minWave
	}
	if waveH < minWave {
		waveH = minWave
	}
	if waveH > maxWave {
		waveH = maxWave
	}
	l.Wave = RECT{l.Center.Left, l.Center.Top, l.Center.Right, l.Center.Top + waveH}

	l.Controls = makeRect(l.Center.Left, l.Wave.Bottom, rectW(l.Center), controlsH)
	l.SplitWave = makeRect(l.Center.Left, l.Controls.Bottom, rectW(l.Center), split)
	historyH := a.loudnessHeight
	if historyH == 0 {
		historyH = (l.Center.Bottom - l.SplitWave.Bottom - split) * 46 / 100
	}
	maxHistory := l.Center.Bottom - l.SplitWave.Bottom - split - minSpec
	if historyH < minHistory {
		historyH = minHistory
	}
	if historyH > maxHistory {
		historyH = maxHistory
	}
	l.Loudness = RECT{l.Center.Left, l.SplitWave.Bottom, l.Center.Right, l.SplitWave.Bottom + historyH}
	l.SplitLoudnessSpectrum = RECT{l.Center.Left, l.Loudness.Bottom, l.Center.Right, l.Loudness.Bottom + split}
	l.Spectrum = RECT{l.Center.Left, l.SplitLoudnessSpectrum.Bottom, l.Center.Right, l.Center.Bottom}

	// Keep device selectors independent of the resizable meter and scope.
	const routeH, routePad, routeGap = 28, 10, 8
	l.Routing = makeRect(l.Right.Left, l.Right.Top, rightW, routeH+2*routePad)
	routeMid := l.Routing.Left + (rightW-routeGap)/2
	l.InputBtn = RECT{l.Routing.Left + routePad, l.Routing.Top + routePad, routeMid, l.Routing.Bottom - routePad}
	l.DeviceBtn = RECT{routeMid + routeGap, l.InputBtn.Top, l.Routing.Right - routePad, l.InputBtn.Bottom}
	meterTop := l.Routing.Bottom
	meterH := fitMeterHeight(a.meterHeight, l.Right.Bottom-meterTop-split)
	vuW := int32(96)
	analysisRight := l.Right.Right - vuW - split
	if analysisRight < l.Right.Left+250 {
		analysisRight = l.Right.Left + 250
		vuW = l.Right.Right - analysisRight - split
		if vuW < 88 {
			vuW = 88
			analysisRight = l.Right.Right - vuW - split
		}
	}
	l.Meter = RECT{l.Right.Left, meterTop, analysisRight, meterTop + meterH}
	l.SplitMeterStereo = RECT{l.Right.Left, l.Meter.Bottom, analysisRight, l.Meter.Bottom + split}
	l.Stereo = RECT{l.Right.Left, l.SplitMeterStereo.Bottom, analysisRight, l.Right.Bottom}
	l.VU = RECT{analysisRight + split, meterTop, l.Right.Right, l.Right.Bottom}

	// Playlist header actions.
	l.OpenBtn = makeRect(l.Playlist.Right-55, l.Playlist.Top+13, 44, 28)
	l.NewListBtn = makeRect(l.Playlist.Right-105, l.Playlist.Top+13, 44, 28)
	l.PlaylistSelector = RECT{l.Playlist.Left + 12, l.Playlist.Top + 9, l.NewListBtn.Left - 6, l.Playlist.Top + 45}

	// The transport stays attached to the waveform regardless of panel visibility.
	r := l.Controls
	l.Progress = makeRect(r.Left+42, r.Top+10, rectW(r)-42-panelInset, 4)
	cy := r.Top + 49
	wide := rectW(r) >= 650
	x := r.Left + rectW(r)/2 - 122
	if !wide {
		x = r.Left + 108
	}
	l.PrevBtn = makeRect(x, cy-17, 32, 34)
	l.PlayBtn = makeRect(x+36, cy-22, 44, 44)
	l.NextBtn = makeRect(x+84, cy-17, 32, 34)
	l.StopBtn = makeRect(x+121, cy-17, 32, 34)
	l.LoopBtn = makeRect(x+164, cy-17, 34, 34)
	l.PlayModeBtn = makeRect(x+200, cy-17, 34, 34)
	volumeWidth := min(int32(126), max(60, min(rectW(r)/6, r.Right-l.PlayModeBtn.Right-110)))
	l.Volume = makeRect(r.Right-57-volumeWidth, cy-2, volumeWidth, 4)
	l.Speaker = makeRect(l.Volume.Left-36, cy-16, 30, 32)
	l.ResetBtn = makeRect(l.Meter.Right-67, l.Meter.Top+6, 56, 26)

	historyPanelTop := l.Loudness.Top + 8
	l.LoudnessFullBtn = makeRect(l.Loudness.Right-56, historyPanelTop, 42, 24)
	l.Loudness60Btn = makeRect(l.LoudnessFullBtn.Left-40, historyPanelTop, 36, 24)
	l.Loudness30Btn = makeRect(l.Loudness60Btn.Left-40, historyPanelTop, 36, 24)
	l.Loudness15Btn = makeRect(l.Loudness30Btn.Left-40, historyPanelTop, 36, 24)
	l.Loudness5Btn = makeRect(l.Loudness15Btn.Left-36, historyPanelTop, 32, 24)
	l.LoudnessTargetBtn = makeRect(l.Loudness5Btn.Left-82, historyPanelTop, 76, 24)
	controlY := l.Spectrum.Top + 8
	selectorWidth := int32(96)
	if rectW(l.Spectrum) >= 555 {
		selectorWidth = 126
	}
	l.AnalyzerViewBtn = makeRect(l.Spectrum.Left+12, controlY, selectorWidth, 24)
	l.SpectrumFreezeBtn = makeRect(l.Spectrum.Right-70, controlY, 58, 24)
	l.SpectrumHoldBtn = makeRect(l.SpectrumFreezeBtn.Left-54, controlY, 48, 24)
	l.SpectrumBandBtn = makeRect(l.SpectrumHoldBtn.Left-76, controlY, 70, 24)
	l.SpectrumTiltBtn = makeRect(l.SpectrumBandBtn.Left-70, controlY, 64, 24)
	l.SpectrumSmoothBtn = makeRect(l.SpectrumTiltBtn.Left-60, controlY, 54, 24)
	l.SpectrumFFTBtn = makeRect(l.SpectrumSmoothBtn.Left-60, controlY, 54, 24)
	l.SpectrogramFreezeBtn = l.SpectrumFreezeBtn
	l.SpectrogramRangeBtn = makeRect(l.SpectrogramFreezeBtn.Left-78, controlY, 72, 24)
	l.SpectrogramTimeBtn = makeRect(l.SpectrogramRangeBtn.Left-70, controlY, 64, 24)
	l.SpectrogramScaleBtn = makeRect(l.SpectrogramTimeBtn.Left-80, controlY, 74, 24)
	if a.analyzerView == analyzerViewLiveSpectrogram {
		l.SpectrumFFTBtn = makeRect(l.SpectrogramScaleBtn.Left-60, controlY, 54, 24)
	}
	// Keep the display mode on the title row. Put secondary settings
	// below the scope, away from the correlation scale.
	l.StereoModeBtn = makeRect(l.Stereo.Right-panelInset-60, l.Stereo.Top+8, 60, 24)
	bw := min(int32(82), (rectW(l.Stereo)-2*panelInset-12)/3)
	bx := l.Stereo.Left + (rectW(l.Stereo)-3*bw-12)/2
	by := l.Stereo.Bottom - 36
	l.StereoColorBtn = makeRect(bx, by, bw, 24)
	l.StereoNormalizeBtn = makeRect(bx+bw+6, by, bw, 24)
	l.StereoStyleBtn = makeRect(bx+2*(bw+6), by, bw, 24)
	if a.libraryHidden {
		l.Playlist, l.FileInfo, l.SplitPlaylistInfo = RECT{}, RECT{}, RECT{}
		l.FileInfoCopyBtn, l.FileInfoFolderBtn, l.PlaylistSelector, l.NewListBtn, l.OpenBtn = RECT{}, RECT{}, RECT{}, RECT{}, RECT{}
	}
	return l
}

func (a *App) resizePlaylist(x int32) {
	w := x - a.layout.Content.Left
	if w < 210 {
		w = 210
	}
	maxW := rectW(a.layout.Content) - rectW(a.layout.Right) - 532
	if maxW > 420 {
		maxW = 420
	}
	if maxW < 210 {
		maxW = 210
	}
	if w > maxW {
		w = maxW
	}
	a.playlistWidth = w
}

func (a *App) resizeRight(x int32) {
	w := a.layout.Content.Right - x
	if w < 360 {
		w = 360
	}
	maxW := rectW(a.layout.Content) - rectW(a.layout.Playlist) - 532
	if maxW > 620 {
		maxW = 620
	}
	if maxW < 360 {
		maxW = 360
	}
	if w > maxW {
		w = maxW
	}
	a.rightWidth = w
}

func (a *App) resizeLoudness(y int32) {
	height := y - a.layout.Loudness.Top
	if height < 130 {
		height = 130
	}
	maxHeight := a.layout.Center.Bottom - a.layout.Loudness.Top - 170 - rectH(a.layout.SplitLoudnessSpectrum)
	if height > maxHeight {
		height = maxHeight
	}
	a.loudnessHeight = height
}

func fitMeterHeight(requested, available int32) int32 {
	// At minimum window height the scope can shrink below 292 px, while
	// six compact meter rows still need 230 px to keep their labels legible.
	return max(230, min(requested, available-292))
}

func (a *App) resizeMeter(y int32) {
	l := a.layout
	a.meterHeight = fitMeterHeight(y-l.Meter.Top, l.Right.Bottom-l.Meter.Top-rectH(l.SplitMeterStereo))
}

func (a *App) resizeFileInfo(y int32) {
	height := a.layout.Content.Bottom - y
	if height < 194 {
		height = 194
	}
	maxHeight := rectH(a.layout.Content) - rectH(a.layout.SplitPlaylistInfo) - 214
	if maxHeight < 194 {
		maxHeight = 194
	}
	if height > maxHeight {
		height = maxHeight
	}
	a.fileInfoHeight = height
}

func (a *App) resetDivider(x, y int32) {
	l := a.layout
	switch {
	case pointInRect(x, y, l.SplitWave):
		a.wavePanelHeight = 0
	case pointInRect(x, y, l.SplitPlaylist):
		a.playlistWidth = 282
	case pointInRect(x, y, l.SplitRight):
		a.rightWidth = 414
	case pointInRect(x, y, l.SplitPlaylistInfo):
		a.fileInfoHeight = 242
	case pointInRect(x, y, l.SplitLoudnessSpectrum):
		a.loudnessHeight = 0
	case pointInRect(x, y, l.SplitMeterStereo):
		a.meterHeight = 306
	default:
		return
	}
	a.saveLayoutConfig()
}
func (a *App) emptyAddRect() RECT {
	if a.libraryHidden {
		return RECT{}
	}
	top, bottom := a.playlistListBounds()
	return makeRect(a.layout.Playlist.Left+(rectW(a.layout.Playlist)-110)/2, (top+bottom)/2+4, 110, 29)
}
