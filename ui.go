//go:build windows

package main

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"sync/atomic"
	"syscall"
	"unsafe"
)

func rectsOverlap(a, b RECT) bool {
	return a.Left < b.Right && a.Right > b.Left && a.Top < b.Bottom && a.Bottom > b.Top
}

func (a *App) ensureBackBuffer(hdc uintptr, w, h int32) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	if a.backDC == 0 {
		dc, _, _ := procCreateCompatibleDC.Call(hdc)
		if dc == 0 {
			return false
		}
		a.backDC = dc
	}
	if a.backBitmap != 0 && a.backW == w && a.backH == h {
		return true
	}
	if a.backBitmap != 0 {
		if a.backOldBitmap != 0 {
			procSelectObject.Call(a.backDC, a.backOldBitmap)
		}
		procDeleteObject.Call(a.backBitmap)
		a.backBitmap = 0
	}
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	if bmp == 0 {
		return false
	}
	old, _, _ := procSelectObject.Call(a.backDC, bmp)
	if a.backOldBitmap == 0 {
		a.backOldBitmap = old
	}
	a.backBitmap = bmp
	a.backW, a.backH = w, h
	return true
}

func (a *App) destroyBackBuffer() {
	if a.backDC != 0 {
		if a.backBitmap != 0 {
			if a.backOldBitmap != 0 {
				procSelectObject.Call(a.backDC, a.backOldBitmap)
			}
			procDeleteObject.Call(a.backBitmap)
		}
		procDeleteDC.Call(a.backDC)
	}
	a.backDC, a.backBitmap, a.backOldBitmap = 0, 0, 0
	a.backW, a.backH = 0, 0
}

func (a *App) paint(hwnd uintptr) {
	var ps PAINTSTRUCT
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	var physicalClient RECT
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&physicalClient)))
	pw, ph := rectW(physicalClient), rectH(physicalClient)
	if pw <= 0 || ph <= 0 || !a.ensureBackBuffer(hdc, pw, ph) {
		return
	}
	a.paintWorkspace(hdc, physicalClient, ps.RcPaint)
}

func (a *App) paintWorkspace(hdc uintptr, physicalClient, paintRect RECT) {
	pw, ph := rectW(physicalClient), rectH(physicalClient)
	dpi := a.currentDPI()
	logicalClient := RECT{0, 0, unscaleDPI(pw, dpi), unscaleDPI(ph, dpi)}
	if logicalClient.Right <= 0 || logicalClient.Bottom <= 0 {
		return
	}

	if rectW(paintRect) <= 0 || rectH(paintRect) <= 0 {
		paintRect = physicalClient
	}
	logicalPaint := a.physicalToLogicalRect(paintRect)
	logicalPaint = inflateRect(logicalPaint, 2, 2)
	if logicalPaint.Left < 0 {
		logicalPaint.Left = 0
	}
	if logicalPaint.Top < 0 {
		logicalPaint.Top = 0
	}
	if logicalPaint.Right > logicalClient.Right {
		logicalPaint.Right = logicalClient.Right
	}
	if logicalPaint.Bottom > logicalClient.Bottom {
		logicalPaint.Bottom = logicalClient.Bottom
	}

	mem := a.backDC
	saved, _, _ := procSaveDC.Call(mem)
	if saved != 0 {
		defer procRestoreDC.Call(mem, saved)
	}
	procSetMapMode.Call(mem, MM_ANISOTROPIC)
	procSetWindowExtEx.Call(mem, uintptr(logicalClient.Right), uintptr(logicalClient.Bottom), 0)
	procSetViewportExtEx.Call(mem, uintptr(pw), uintptr(ph), 0)
	procSetStretchBltMode.Call(mem, HALFTONE)
	procIntersectClipRect.Call(mem, uintptr(logicalPaint.Left), uintptr(logicalPaint.Top), uintptr(logicalPaint.Right), uintptr(logicalPaint.Bottom))

	a.layout = a.calculateLayout(logicalClient)
	a.frame = a.engine.transportSnapshot()
	if t, _ := a.selectedFileInfoTrack(); t != nil {
		a.requestDetails(t.Path)
	}
	dirty := a.paintDirty
	fullPaint := paintRect.Left <= physicalClient.Left && paintRect.Top <= physicalClient.Top && paintRect.Right >= physicalClient.Right && paintRect.Bottom >= physicalClient.Bottom
	useDirty := dirty != 0 && !fullPaint
	shouldDraw := func(bit uint32, r RECT) bool {
		if rectW(r) <= 0 || rectH(r) <= 0 {
			return false
		}
		if useDirty {
			return dirty&bit != 0
		}
		return rectsOverlap(logicalPaint, r)
	}

	if !useDirty {
		fill(mem, logicalPaint, cBG)
	}
	if shouldDraw(dirtyHeader, a.layout.Header) {
		a.drawHeader(mem)
	}
	if shouldDraw(dirtyPlaylist, a.layout.Playlist) {
		a.drawPlaylistPanel(mem)
	}
	if shouldDraw(dirtyInfo, a.layout.FileInfo) {
		a.drawFileInfoPanel(mem)
	}
	if shouldDraw(dirtyWave, a.layout.Wave) {
		a.drawWavePanel(mem)
	}
	if shouldDraw(dirtyLoudness, a.layout.Loudness) {
		a.drawLoudnessHistory(mem)
	}
	if shouldDraw(dirtySpectrum, a.layout.Spectrum) {
		if a.analyzerView == analyzerViewSpectrum {
			a.drawSpectrumPanel(mem)
		} else {
			a.drawSpectrogramPanel(mem)
		}
	}
	if shouldDraw(dirtyMeter, a.layout.Meter) {
		a.drawMeterPanel(mem)
	}
	if shouldDraw(dirtyStereo, a.layout.Stereo) {
		a.drawStereoPanel(mem)
	}
	if shouldDraw(dirtyLevel, a.layout.VU) {
		a.drawLevelMeterPanel(mem)
	}
	if shouldDraw(dirtyRouting, a.layout.Routing) {
		a.drawRoutes(mem)
	}
	if shouldDraw(dirtyControls, a.layout.Controls) {
		a.drawControls(mem)
	}
	if useDirty {
		if dirty&dirtySplitters != 0 {
			a.drawSplitters(mem)
		}
	} else if rectsOverlap(logicalPaint, a.layout.SplitWave) || rectsOverlap(logicalPaint, a.layout.SplitPlaylist) || rectsOverlap(logicalPaint, a.layout.SplitRight) || rectsOverlap(logicalPaint, a.layout.SplitPlaylistInfo) || rectsOverlap(logicalPaint, a.layout.SplitLoudnessSpectrum) || rectsOverlap(logicalPaint, a.layout.SplitMeterStereo) {
		a.drawSplitters(mem)
	}

	a.drawNavigation(mem)
	procSetMapMode.Call(mem, MM_TEXT)
	procBitBlt.Call(hdc, uintptr(paintRect.Left), uintptr(paintRect.Top), uintptr(rectW(paintRect)), uintptr(rectH(paintRect)), mem, uintptr(paintRect.Left), uintptr(paintRect.Top), SRCCOPY)
	if p := &a.motion.overlay; p.dc != 0 {
		p.present(a, hdc, paintRect, p.fade.value(a.motion.now))
	}
	if dirty != 0 {
		a.paintDirty &^= dirty
	}
}

const (
	playlistDropdownRowHeight int32 = 30
	playlistDropdownPadding   int32 = 6
	playlistDropdownSeparator int32 = 9
)

type playlistDropdownLayout struct {
	Rect             RECT
	ListTop          int32
	VisiblePlaylists int
	AddAudio         RECT
	Rename           RECT
	Delete           RECT
}

func (a *App) playlistDropdownGeometry() playlistDropdownLayout {
	left := a.layout.Playlist.Left + 8
	right := a.layout.Playlist.Right - 8
	top := a.layout.Playlist.Top + 54
	maxBottom := a.layout.Playlist.Bottom - 8
	fixedHeight := playlistDropdownPadding*2 + playlistDropdownSeparator + playlistDropdownRowHeight*3
	visible := int((maxBottom - top - fixedHeight) / playlistDropdownRowHeight)
	if visible < 1 {
		visible = 1
	}
	if visible > len(a.playlists) {
		visible = len(a.playlists)
	}
	listTop := top + playlistDropdownPadding
	actionsTop := listTop + int32(visible)*playlistDropdownRowHeight + playlistDropdownSeparator
	return playlistDropdownLayout{
		Rect:             RECT{left, top, right, actionsTop + playlistDropdownRowHeight*3 + playlistDropdownPadding},
		ListTop:          listTop,
		VisiblePlaylists: visible,
		AddAudio:         makeRect(left+playlistDropdownPadding, actionsTop, right-left-playlistDropdownPadding*2, playlistDropdownRowHeight),
		Rename:           makeRect(left+playlistDropdownPadding, actionsTop+playlistDropdownRowHeight, right-left-playlistDropdownPadding*2, playlistDropdownRowHeight),
		Delete:           makeRect(left+playlistDropdownPadding, actionsTop+playlistDropdownRowHeight*2, right-left-playlistDropdownPadding*2, playlistDropdownRowHeight),
	}
}

func (a *App) clampPlaylistMenuScroll(visible int) {
	maxScroll := len(a.playlists) - visible
	if maxScroll < 0 {
		maxScroll = 0
	}
	if a.playlistMenuScroll < 0 {
		a.playlistMenuScroll = 0
	}
	if a.playlistMenuScroll > maxScroll {
		a.playlistMenuScroll = maxScroll
	}
}

func (a *App) playlistDropdownIndexAt(x, y int32, geometry playlistDropdownLayout) int {
	listBottom := geometry.ListTop + int32(geometry.VisiblePlaylists)*playlistDropdownRowHeight
	if x < geometry.Rect.Left || x >= geometry.Rect.Right || y < geometry.ListTop || y >= listBottom {
		return -1
	}
	index := a.playlistMenuScroll + int((y-geometry.ListTop)/playlistDropdownRowHeight)
	if index < 0 || index >= len(a.playlists) {
		return -1
	}
	return index
}

func (a *App) drawPlaylistDropdown(dc uintptr) {
	if !a.playlistMenuOpen {
		return
	}
	geometry := a.playlistDropdownGeometry()
	a.clampPlaylistMenuScroll(geometry.VisiblePlaylists)
	shadow := RECT{geometry.Rect.Left + 3, geometry.Rect.Top + 4, geometry.Rect.Right + 3, geometry.Rect.Bottom + 4}
	fillRound(dc, shadow, 8, cBG)
	fillRound(dc, geometry.Rect, 8, cCard)
	strokeRound(dc, geometry.Rect, 8, cBorder, 1)

	for row := 0; row < geometry.VisiblePlaylists; row++ {
		index := a.playlistMenuScroll + row
		if index >= len(a.playlists) {
			break
		}
		r := makeRect(geometry.Rect.Left+playlistDropdownPadding, geometry.ListTop+int32(row)*playlistDropdownRowHeight, rectW(geometry.Rect)-playlistDropdownPadding*2, playlistDropdownRowHeight)
		hovered := pointInRect(a.hover.X, a.hover.Y, r) || index == a.menuIndex
		active := a.playlists[index].ID == a.activePlaylistID
		if active {
			fillRound(dc, r, 5, selectionOn(cCard))
		} else if hovered {
			fillRound(dc, r, 5, cHover)
		}
		if active {
			fillRound(dc, makeRect(r.Left+8, r.Top+(rectH(r)-6)/2, 6, 6), 3, cLink)
		}
		color := cMuted
		if active || hovered {
			color = cText
		}
		text(dc, playlistDisplayName(a.playlists[index]), makeRect(r.Left+22, r.Top, rectW(r)-30, rectH(r)), a.fontSmall, color, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
	if a.playlistMenuScroll > 0 {
		drawUIAsset(dc, a.uiImages, "scroll_up", makeRect(geometry.Rect.Right-24, geometry.ListTop+3, 14, 14))
	}
	if a.playlistMenuScroll+geometry.VisiblePlaylists < len(a.playlists) {
		bottomRowTop := geometry.ListTop + int32(geometry.VisiblePlaylists-1)*playlistDropdownRowHeight
		drawUIAsset(dc, a.uiImages, "scroll_down", makeRect(geometry.Rect.Right-24, bottomRowTop+3, 14, 14))
	}

	separatorY := geometry.AddAudio.Top - playlistDropdownSeparator/2
	line(dc, geometry.Rect.Left+12, separatorY, geometry.Rect.Right-12, separatorY, cEdge, 1)
	actionIndex := len(a.playlists) - 1
	drawAction := func(r RECT, label string, enabled bool, danger bool) {
		actionIndex++
		hovered := enabled && (actionIndex == a.menuIndex || pointInRect(a.hover.X, a.hover.Y, r))
		if hovered {
			fillRound(dc, r, 5, cHover)
		}
		color := cText
		if !enabled {
			color = cDisabled
		} else if danger {
			color = cDanger
		} else if hovered {
			color = cLink
		}
		text(dc, label, makeRect(r.Left+12, r.Top, rectW(r)-24, rectH(r)), a.fontSmall, color, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
	custom := a.activePlaylistID != defaultPlaylistID
	drawAction(geometry.AddAudio, tr("添加音频…"), true, false)
	drawAction(geometry.Rename, tr("重命名当前 Playlist…"), custom, false)
	drawAction(geometry.Delete, tr("删除当前 Playlist…"), custom, true)
}

func (a *App) drawPlaylistPanel(dc uintptr) {
	r := a.layout.Playlist
	fill(dc, r, cPanel)
	p := a.activePlaylist()
	a.clampPlaylistScroll()
	selector := a.layout.PlaylistSelector
	if bg := a.feedback(selector, cPanel, a.playlistMenuOpen); bg != cPanel {
		fillRound(dc, selector, controlRadius, bg)
	}
	name := "Default"
	if p != nil && p.ID != defaultPlaylistID {
		name = p.Name
	}
	text(dc, name, RECT{selector.Left + 6, selector.Top, selector.Right - 22, selector.Bottom}, a.fontSection, cText, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	chevronName := "chevron_down"
	if a.playlistMenuOpen {
		chevronName = "chevron_up"
	}
	drawUIAsset(dc, a.uiImages, chevronName, makeRect(selector.Right-20, selector.Top+(rectH(selector)-14)/2, 14, 14))
	a.drawAnalyzerControl(dc, a.layout.NewListBtn, "New", a.fontSmall)
	add := a.layout.OpenBtn
	bg := a.feedback(add, cAction, false)
	fillRound(dc, add, controlRadius, bg)
	text(dc, "Add", add, a.fontSmall, cOnAction, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	line(dc, r.Left+panelInset, r.Top+52, r.Right-panelInset, r.Top+52, cEdge, 1)

	top, bottom := a.playlistListBounds()
	visible := a.playlistVisibleRows()
	if p == nil || len(p.Tracks) == 0 {
		mid := (top + bottom) / 2
		a.vector(dc, "work_upload", "playlist_add", makeRect(r.Left, mid-68, rectW(r), 36), 30, cFaint)
		text(dc, "Drop audio files here", makeRect(r.Left+6, mid-26, rectW(r)-12, 22), a.fontBody, cText, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		add := a.emptyAddRect()
		a.drawAnalyzerControl(dc, add, "    Add audio", a.fontSmall)
		a.vector(dc, "work_add", "playlist_add", makeRect(add.Left+7, add.Top, 22, rectH(add)), 15, cLink)
	} else {
		multi := a.playlistSel.activeFor(p.ID)
		// Reserve a common gutter for all rows, even past track 9999.
		gutter := max(int32(36), measureTextWidth(dc, fmt.Sprintf("%02d", len(p.Tracks)), a.fontTiny)+10)
		for row := 0; row < visible; row++ {
			idx := p.Scroll + row
			if idx >= len(p.Tracks) {
				break
			}
			rr := a.playlistRowRect(idx)
			selected := (!multi && p.Selected == idx) || (multi && a.playlistSel.containsRow(p.ID, idx))
			current := p.ID == a.playbackPlaylistID && idx == a.current
			if selected {
				bg := selectionOn(cPanel)
				if multi && idx != p.Selected {
					bg = cHover
				}
				fillRound(dc, rr, controlRadius, bg)
				if multi {
					fillRound(dc, makeRect(rr.Left+2, rr.Top+8, 3, rectH(rr)-16), 2, cText)
				}
			} else if a.over(rr) {
				fillRound(dc, rr, controlRadius, cHover)
			}
			infoTint := cMuted
			if selected {
				infoTint = cText
			}
			if current {
				a.vector(dc, "work_auralux", "playlist_track_current", makeRect(rr.Left+6, rr.Top, 26, rectH(rr)), 20, cLink)
			} else {
				text(dc, fmt.Sprintf("%02d", idx+1), makeRect(rr.Left+2, rr.Top, gutter-4, rectH(rr)), a.fontTiny, infoTint, DT_CENTER|DT_SINGLELINE|DT_VCENTER)
			}
			t := p.Tracks[idx]
			a.requestDetails(t.Path)
			nameCol := cText
			if current && !selected {
				nameCol = cLink
			}
			offline := a.trackOffline(t)
			if offline && !selected {
				nameCol = cFaint
			}
			nameWidth := rectW(rr) - gutter - 14
			if a.over(rr) {
				nameWidth -= 24
			}
			text(dc, fitTrackName(dc, t.Name, nameWidth, a.fontBody), makeRect(rr.Left+gutter, rr.Top+3, nameWidth, 20), a.fontBody, nameCol, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
			d := a.inspector.entries[t.Path]
			if current {
				d.rate, d.channels = a.frame.rate, a.frame.channels
				d.seconds = a.frame.duration
			}
			info := fileExtLabel(t.Path)
			infoW := rectW(rr) - gutter - 10
			if offline {
				info = "Offline  ·  " + info
				infoTint = cWarn
			} else if d.channels != 0 {
				info += "  ·  " + channelLayoutLabel(int(d.channels))
			}
			if !offline && d.seconds > 0 {
				duration := formatTime(d.seconds)
				dw := measureTextWidth(dc, duration, a.fontTiny) + 2
				infoW -= dw + 6
				text(dc, duration, makeRect(rr.Right-10-dw, rr.Top+23, dw, 18), a.fontTiny, infoTint, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
			}
			text(dc, info, makeRect(rr.Left+gutter, rr.Top+23, max(0, infoW), 18), a.fontTiny, infoTint, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
			removeR := playlistRemoveRect(rr)
			hoverRemove := pointInRect(a.hover.X, a.hover.Y, removeR)
			if a.over(rr) {
				tint := cMuted
				if hoverRemove {
					tint = cDanger
				}
				a.vector(dc, "work_remove", "playlist_remove", removeR, 15, tint)
			}
		}
	}
	dragging := a.dragMode == dragPlaylistTrackMode && a.rowDrag.moved
	if dragging && a.rowDrag.slot >= 0 {
		row := a.playlistRowRect(a.rowDrag.slot)
		fill(dc, makeRect(row.Left, row.Top-2, rectW(row), 2), cLink)
	}
	if track, thumb, ok := a.playlistScrollRects(); ok {
		a.layout.PlaylistScrollTrack = track
		a.layout.PlaylistScrollThumb = thumb
		fillRound(dc, track, 3, cSurfaceDeep)
		thumbCol := cScroll
		if a.dragMode == dragPlaylistScrollMode || pointInRect(a.hover.X, a.hover.Y, inflateRect(thumb, 5, 2)) {
			thumbCol = cMuted
		}
		fillRound(dc, thumb, 3, thumbCol)
	} else {
		a.layout.PlaylistScrollTrack = RECT{}
		a.layout.PlaylistScrollThumb = RECT{}
	}
	itemCount := 0
	if p != nil {
		itemCount = len(p.Tracks)
	}
	caption := fmt.Sprintf("%d files", itemCount)
	if itemCount == 1 {
		caption = "1 file"
	}
	captionColor := cFaint
	if a.playlistMultiSelectActive() {
		captionColor = cLink
		caption = fmt.Sprintf("%d of %d selected", len(a.playlistSel.rows), itemCount)
	}
	if dragging {
		captionColor = cLink
		if a.rowDrag.slot >= 0 {
			caption = "Release to move  ·  Esc cancels"
		} else if a.playlistMultiSelectActive() {
			caption = fmt.Sprintf("Drag %d files outside to copy", len(a.playlistSel.rows))
		} else {
			caption = "Drag outside to copy"
		}
	}
	text(dc, caption, makeRect(r.Left+12, r.Bottom-26, rectW(r)-24, 20), a.fontTiny, captionColor, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	a.drawPlaylistDropdown(dc)
}

type historyBucket struct {
	have                   bool
	segment                uint32
	time                   float64
	xSum, mSum, sSum, iSum float64
	mMin, mMax, sMin, sMax float32
	iMin, iMax             float32
	count                  int
}

type historyRange struct {
	x          int32
	minY, maxY int32
}

type historyCurve struct {
	segments [][]chartPoint
	ranges   []historyRange
}

type historyRenderData struct {
	buckets                          []historyBucket
	momentary, shortTerm, integrated historyCurve
}

func (a *App) drawLoudnessHistory(dc uintptr) {
	r := a.layout.Loudness
	fill(dc, r, cPanel)
	if rectW(r) < 180 || rectH(r) < 70 {
		return
	}

	heading, offset := "Loudness history", int32(178)
	if rectW(r) < 605 {
		heading, offset = "Loudness", 120
	}
	a.sectionTitle(dc, r, "work_history", heading)
	legendX := min(r.Left+offset, a.layout.LoudnessTargetBtn.Left-99)
	drawHistoryLegend(dc, legendX, r.Top+13, "M", cText, a.fontTiny)
	drawHistoryLegend(dc, legendX+32, r.Top+13, "S", cReady, a.fontTiny)
	drawHistoryLegend(dc, legendX+64, r.Top+13, "I", cWarn, a.fontTiny)
	a.drawHistoryWindowButton(dc, a.layout.LoudnessTargetBtn, a.loudnessTargetLabel(), true, a.fontTiny)
	a.drawHistoryWindowButton(dc, a.layout.Loudness5Btn, "5s", a.loudnessWindow == 0, a.fontTiny)
	a.drawHistoryWindowButton(dc, a.layout.Loudness15Btn, "15s", a.loudnessWindow == 1, a.fontTiny)
	a.drawHistoryWindowButton(dc, a.layout.Loudness30Btn, "30s", a.loudnessWindow == 2, a.fontTiny)
	a.drawHistoryWindowButton(dc, a.layout.Loudness60Btn, "60s", a.loudnessWindow == 3, a.fontTiny)
	a.drawHistoryWindowButton(dc, a.layout.LoudnessFullBtn, "Full", a.loudnessWindow == 4, a.fontTiny)

	plot := loudnessPlotRect(r)
	if rectW(plot) < 40 || rectH(plot) < 30 {
		return
	}
	fill(dc, plot, cSurfaceDeep)
	strokeRound(dc, plot, 4, cGrid, 1)
	inner := inflateRect(plot, -3, -3)

	minDB, maxDB := a.loudnessYMin, a.loudnessYMax
	if maxDB-minDB < 6 {
		minDB, maxDB = -60, 0
	}
	gridStep := loudnessGridStep(maxDB - minDB)
	firstGrid := float32(math.Ceil(float64(minDB/gridStep))) * gridStep
	for db := firstGrid; db <= maxDB+0.001; db += gridStep {
		y := loudnessYRange(inner, db, minDB, maxDB)
		col := cGrid
		if math.Abs(float64(db)) < 0.01 || math.Abs(float64(db+60)) < 0.01 {
			col = cGridStrong
		}
		line(dc, inner.Left, y, inner.Right, y, col, 1)
		label := fmt.Sprintf("%.0f", db)
		if gridStep < 5 {
			label = fmt.Sprintf("%.1f", db)
		}
		text(dc, label, makeRect(r.Left+4, y-7, 32, 14), a.fontTiny, cFaint, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
	}

	// One selected delivery target plus a subtle ±1 LU acceptance zone.
	target := a.loudnessTarget()
	yTop := loudnessYRange(inner, target+1, minDB, maxDB)
	yBottom := loudnessYRange(inner, target-1, minDB, maxDB)
	if yTop > yBottom {
		yTop, yBottom = yBottom, yTop
	}
	if target+1 >= minDB && target-1 <= maxDB {
		if yTop < inner.Top {
			yTop = inner.Top
		}
		if yBottom > inner.Bottom {
			yBottom = inner.Bottom
		}
		fill(dc, RECT{inner.Left, yTop, inner.Right, yBottom + 1}, cTargetZone)
	}
	targetY := loudnessYRange(inner, target, minDB, maxDB)
	targetCol := cWarn
	if a.loudnessTargetMode == 1 {
		targetCol = cLink
	} else if a.loudnessTargetMode == 2 {
		targetCol = cFaint
	}
	if target >= minDB && target <= maxDB {
		drawDashedLine(dc, inner.Left, targetY, inner.Right, targetCol)

	}

	startTime, endTime := a.loudnessViewRange()
	drawHistoryTimeLabels(dc, inner, startTime, endTime, a.fontTiny)
	drawHistoryLoopMarkers(dc, inner, a.loudnessLoopMarkers, startTime, endTime, a.fontTiny)
	zoomHint := ""
	if a.loudnessHZoom > 1.001 || minDB > -59.9 || maxDB < -0.1 {
		zoomHint = fmt.Sprintf("H %.1fx  ·  V %.0f…%.0f LUFS", a.loudnessHZoom, minDB, maxDB)
	}
	if zoomHint != "" {
		text(dc, zoomHint, makeRect(inner.Left+6, inner.Bottom-18, 270, 16), a.fontTiny, cFaint, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
	first, second := a.loudnessHistory.visible(startTime, endTime)
	data := buildHistoryWindows(first, second, startTime, endTime, inner, minDB, maxDB)

	// FULL mode preserves local extremes using per-pixel min/max ranges.
	if a.loudnessWindow == 4 {
		drawHistoryRanges(dc, data.momentary.ranges, cFaint)
		drawHistoryRanges(dc, data.shortTerm.ranges, cSpecTrace)
	}
	if len(data.momentary.segments) > 0 && !a.historyCanvas.plot(dc, plot, a.currentDPI(), func(c *nativeCanvas) {
		c.historyTrace(data.momentary, cText, 1.15)
		c.historyTrace(data.shortTerm, cReady, 1.8)
		c.historyTrace(data.integrated, cWarn, 1.8)
	}) {
		drawHistoryCurveCrisp(dc, data.momentary, cText, 1)
		drawHistoryCurveCrisp(dc, data.shortTerm, cReady, 2)
		drawHistoryCurveCrisp(dc, data.integrated, cWarn, 2)
	}

	if a.loudnessLabelInit {
		drawHistoryCurrentLabels(dc, inner, a.lufsM, a.lufsS, a.lufsI, minDB, maxDB, a.fontTiny)
	}
	a.drawLoudnessHover(dc, inner, startTime, endTime, data)
}

func loudnessPlotRect(r RECT) RECT {
	return RECT{r.Left + 42, r.Top + sectionHeight, r.Right - panelInset, r.Bottom - 24}
}

func drawHistoryLegend(dc uintptr, x, y int32, label string, col uint32, font uintptr) {
	line(dc, x, y+7, x+13, y+7, col, 2)
	text(dc, label, makeRect(x+17, y, 18, 14), font, cMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
}

func (a *App) drawHistoryWindowButton(dc uintptr, r RECT, label string, active bool, font uintptr) {
	if a.layout.LoudnessTargetBtn == r {
		a.drawAnalyzerControl(dc, r, label, font)
		return
	}
	col := cMuted
	if bg := a.toolFeedback(r, cPanel, active); bg != cPanel {
		fillRound(dc, r, controlRadius, bg)
	}
	if active {
		col = cActiveInk
	} else if a.over(r) {
		col = cText
	}
	text(dc, label, r, font, col, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
}

func loudnessYRange(r RECT, value, minDB, maxDB float32) int32 {
	return int32(loudnessPosition(r, value, minDB, maxDB))
}

func loudnessPosition(r RECT, value, minDB, maxDB float32) float64 {
	if maxDB <= minDB {
		minDB, maxDB = -60, 0
	}
	if value > maxDB {
		value = maxDB
	}
	if value < minDB {
		value = minDB
	}
	t := float64(maxDB-value) / float64(maxDB-minDB)
	return float64(r.Top) + t*float64(rectH(r))
}

func loudnessGridStep(span float32) float32 {
	switch {
	case span >= 45:
		return 20
	case span >= 24:
		return 10
	case span >= 12:
		return 5
	default:
		return 2
	}
}

func drawDashedLine(dc uintptr, x1, y, x2 int32, col uint32) {
	const dash int32 = 5
	const gap int32 = 4
	for x := x1; x < x2; x += dash + gap {
		end := x + dash
		if end > x2 {
			end = x2
		}
		line(dc, x, y, end, y, col, 1)
	}
}

func drawHistoryTimeLabels(dc uintptr, r RECT, start, end float64, font uintptr) {
	if end < start {
		end = start
	}
	for i := 0; i <= 4; i++ {
		t := start + (end-start)*float64(i)/4
		x := r.Left + int32(i)*rectW(r)/4
		label := formatHistoryTime(t)
		if end-start < 8 && end < 100 {
			label = fmt.Sprintf("%.2fs", t)
		}
		flags := uint32(DT_CENTER | DT_VCENTER | DT_SINGLELINE)
		box := makeRect(x-26, r.Bottom+4, 52, 16)
		if i == 0 {
			flags = DT_LEFT | DT_VCENTER | DT_SINGLELINE
			box = makeRect(x, r.Bottom+4, 52, 16)
		} else if i == 4 {
			flags = DT_RIGHT | DT_VCENTER | DT_SINGLELINE
			box = makeRect(x-52, r.Bottom+4, 52, 16)
		}
		text(dc, label, box, font, cFaint, flags)
	}
}

func drawDashedVerticalLine(dc uintptr, x, y1, y2 int32, col uint32) {
	const dash int32 = 4
	const gap int32 = 4
	for y := y1; y < y2; y += dash + gap {
		end := y + dash
		if end > y2 {
			end = y2
		}
		line(dc, x, y, x, end, col, 1)
	}
}

func drawHistoryLoopMarkers(dc uintptr, plot RECT, markers []float64, start, end float64, font uintptr) {
	if len(markers) == 0 || end <= start {
		return
	}
	span := end - start
	lastLineX, lastLabelX := int32(-1000), int32(-1000)
	for _, t := range markers {
		if t < start || t > end {
			continue
		}
		x := plot.Left + int32((t-start)/span*float64(rectW(plot)-1))
		if x-lastLineX < 3 {
			continue
		}
		lastLineX = x
		drawDashedVerticalLine(dc, x, plot.Top+2, plot.Bottom-2, cFaint)
		if x-lastLabelX >= 42 {
			text(dc, "LOOP", makeRect(x+4, plot.Top+3, 34, 12), font, cFaint, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
			lastLabelX = x
		}
	}
}

func formatHistoryTime(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	if sec >= 3600 {
		h := int(sec) / 3600
		m := (int(sec) / 60) % 60
		return fmt.Sprintf("%d:%02d", h, m)
	}
	m := int(sec) / 60
	s := int(sec) % 60
	return fmt.Sprintf("%d:%02d", m, s)
}

func buildLoudnessRenderData(samples []LoudnessSample, start, end float64, plot RECT, minDB, maxDB float32) historyRenderData {
	return buildHistoryWindows(samples, nil, start, end, plot, minDB, maxDB)
}
func buildHistoryWindows(samples, wrapped []LoudnessSample, start, end float64, plot RECT, minDB, maxDB float32) historyRenderData {
	width := int(rectW(plot))
	data := historyRenderData{}
	if width <= 1 || end <= start || len(samples)+len(wrapped) == 0 {
		return data
	}
	data.buckets = make([]historyBucket, width)
	span := end - start
	for _, part := range [2][]LoudnessSample{samples, wrapped} {
		for _, sample := range part {
			if sample.Time < start || sample.Time > end {
				continue
			}
			position := (sample.Time - start) / span * float64(width-1)
			x := int(position)
			if x < 0 {
				x = 0
			}
			if x >= width {
				x = width - 1
			}
			b := &data.buckets[x]
			m := clampLoudness(sample.Momentary)
			s := clampLoudness(sample.ShortTerm)
			i := clampLoudness(sample.Integrated)
			if !b.have || sample.Segment != b.segment {
				*b = historyBucket{have: true, segment: sample.Segment, time: sample.Time, mMin: m, mMax: m, sMin: s, sMax: s, iMin: i, iMax: i}
			}
			b.time = sample.Time
			b.xSum += position
			b.mSum += float64(m)
			b.sSum += float64(s)
			b.iSum += float64(i)
			if m < b.mMin {
				b.mMin = m
			}
			if m > b.mMax {
				b.mMax = m
			}
			if s < b.sMin {
				b.sMin = s
			}
			if s > b.sMax {
				b.sMax = s
			}
			if i < b.iMin {
				b.iMin = i
			}
			if i > b.iMax {
				b.iMax = i
			}
			b.count++
		}
	}
	data.momentary = buildHistoryCurve(data.buckets, plot, 0, minDB, maxDB)
	data.shortTerm = buildHistoryCurve(data.buckets, plot, 1, minDB, maxDB)
	data.integrated = buildHistoryCurve(data.buckets, plot, 2, minDB, maxDB)
	return data
}

func buildHistoryCurve(buckets []historyBucket, plot RECT, kind int, minDB, maxDB float32) historyCurve {
	curve := historyCurve{}
	var current []chartPoint
	var lastSeg uint32
	haveSeg := false
	for x, b := range buckets {
		if !b.have || b.count == 0 {
			continue
		}
		var avg, minV, maxV float32
		switch kind {
		case 1:
			avg = float32(b.sSum / float64(b.count))
			minV, maxV = b.sMin, b.sMax
		case 2:
			avg = float32(b.iSum / float64(b.count))
			minV, maxV = b.iMin, b.iMax
		default:
			avg = float32(b.mSum / float64(b.count))
			minV, maxV = b.mMin, b.mMax
		}
		if !haveSeg || b.segment != lastSeg {
			if len(current) > 1 {
				curve.segments = append(curve.segments, current)
			}
			current = make([]chartPoint, 0, 64)
			lastSeg = b.segment
			haveSeg = true
		}
		px := plot.Left + int32(x)
		current = append(current, chartPoint{float32(plot.Left) + float32(b.xSum/float64(b.count)), float32(loudnessPosition(plot, avg, minDB, maxDB))})
		curve.ranges = append(curve.ranges, historyRange{px, loudnessYRange(plot, maxV, minDB, maxDB), loudnessYRange(plot, minV, minDB, maxDB)})
	}
	if len(current) > 1 {
		curve.segments = append(curve.segments, current)
	}
	return curve
}

func drawHistoryCurveCrisp(dc uintptr, curve historyCurve, col uint32, width int32) {
	for _, seg := range curve.segments {
		pts := make([]POINT, len(seg))
		for i, p := range seg {
			pts[i] = p.pixel()
		}
		polyline(dc, pts, cHistoryOutline, width+2)
		polyline(dc, pts, col, width)
	}
}

func drawHistoryRanges(dc uintptr, ranges []historyRange, col uint32) {
	if len(ranges) == 0 {
		return
	}
	pts := make([]POINT, 0, len(ranges)*2)
	counts := make([]uint32, 0, len(ranges))
	for _, rr := range ranges {
		if rr.maxY == rr.minY {
			continue
		}
		pts = append(pts, POINT{rr.x, rr.maxY}, POINT{rr.x, rr.minY})
		counts = append(counts, 2)
	}
	if len(counts) == 0 {
		return
	}
	pen := newPen(col, 1)
	old := selectObject(dc, pen)
	procPolyPolyline.Call(dc, uintptr(unsafe.Pointer(&pts[0])), uintptr(unsafe.Pointer(&counts[0])), uintptr(len(counts)))
	selectObject(dc, old)
	deleteObject(pen)
}

func drawHistoryCurrentLabels(dc uintptr, plot RECT, m, s, i, minDB, maxDB float32, font uintptr) {
	type item struct {
		label string
		value float32
		col   uint32
	}
	items := []item{{"M", m, cText}, {"S", s, cReady}, {"I", i, cWarn}}
	type placed struct {
		y  int32
		it item
	}
	p := make([]placed, 0, 3)
	for _, it := range items {
		v := clampLoudness(it.value)
		if v < minDB || v > maxDB {
			continue
		}
		p = append(p, placed{max(plot.Top+8, loudnessYRange(plot, v, minDB, maxDB)), it})
	}
	sort.Slice(p, func(a, b int) bool { return p[a].y < p[b].y })
	for n := 1; n < len(p); n++ {
		if p[n].y-p[n-1].y < 15 {
			p[n].y = p[n-1].y + 15
		}
	}
	for n := len(p) - 1; n >= 0; n-- {
		if p[n].y > plot.Bottom-8 {
			p[n].y = plot.Bottom - 8
		}
		if n > 0 && p[n].y-p[n-1].y < 15 {
			p[n-1].y = p[n].y - 15
		}
	}
	for _, v := range p {
		box := makeRect(plot.Right-72, v.y-7, 68, 14)
		fillRound(dc, box, 4, cCard)
		strokeRound(dc, box, 4, cBorder, 1)
		text(dc, fmt.Sprintf("%s %.1f", v.it.label, clampLoudness(v.it.value)), box, font, v.it.col, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	}
}

func (a *App) drawLoudnessHover(dc uintptr, plot RECT, start, end float64, data historyRenderData) {
	if !pointInRect(a.hover.X, a.hover.Y, plot) || len(data.buckets) == 0 || end <= start {
		return
	}
	x := a.hover.X
	if x < plot.Left {
		x = plot.Left
	}
	if x >= plot.Right {
		x = plot.Right - 1
	}
	idx := int(x - plot.Left)
	best := -1
	for radius := 0; radius <= 10 && best < 0; radius++ {
		for _, cand := range []int{idx - radius, idx + radius} {
			if cand >= 0 && cand < len(data.buckets) && data.buckets[cand].have && data.buckets[cand].count > 0 {
				best = cand
				break
			}
		}
	}
	if best < 0 {
		return
	}
	b := data.buckets[best]
	cursorX := plot.Left + int32(best)
	line(dc, cursorX, plot.Top, cursorX, plot.Bottom, cLink, 1)
	m := float32(b.mSum / float64(b.count))
	s := float32(b.sSum / float64(b.count))
	i := float32(b.iSum / float64(b.count))
	label := fmt.Sprintf("%s   M %.1f   S %.1f   I %.1f LUFS", formatHistoryTimePrecise(b.time), m, s, i)
	boxW := int32(238)
	box := makeRect(cursorX+8, plot.Top+8, boxW, 22)
	if box.Right > plot.Right-4 {
		box.Left = cursorX - boxW - 8
		box.Right = box.Left + boxW
	}
	fillRound(dc, box, 5, cCard)
	strokeRound(dc, box, 5, cBorder, 1)
	text(dc, label, makeRect(box.Left+7, box.Top, rectW(box)-14, rectH(box)), a.fontTiny, cText, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
}

func formatHistoryTimePrecise(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	m := int(sec) / 60
	s := sec - float64(m*60)
	if m >= 60 {
		h := m / 60
		m %= 60
		return fmt.Sprintf("%d:%02d:%04.1f", h, m, s)
	}
	return fmt.Sprintf("%d:%04.1f", m, s)
}

func clampLoudness(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < -60 {
		return -60
	}
	if v > 0 {
		return 0
	}
	return v
}

func (a *App) drawWavePanel(dc uintptr) {
	r := a.layout.Wave
	fill(dc, r, cPanel)
	a.sectionTitle(dc, r, "work_wave", "Waveform")
	live := a.frame.live
	if a.notice != "" {
		a.drawNotice(dc)
	} else {
		meta := ""
		if live {
			meta = "Live input   /   6 s"
		} else if path := a.currentTrackPath(); path != "" {
			meta = fileExtLabel(path)
			if a.frame.rate != 0 {
				meta += fmt.Sprintf("    ·    %g kHz", float64(a.frame.rate)/1000)
			}
			if a.frame.channels > 0 {
				meta += "    ·    " + channelLayoutLabel(int(a.frame.channels))
			}
			if a.waveZoom > 1 {
				meta += fmt.Sprintf("    ·    %dx", a.waveZoom)
			}
		}
		text(dc, meta, RECT{r.Left + 136, r.Top, r.Right - panelInset, r.Top + sectionHeight}, a.fontSmall, cMuted, DT_RIGHT|DT_SINGLELINE|DT_VCENTER|DT_END_ELLIPSIS)
	}
	plot := a.wavePlotRect()
	fill(dc, plot, cSurfaceDeep)
	strokeRound(dc, plot, 4, cGrid, 1)

	var pts []WavePoint
	var channels int
	loading := false
	progress := 0.0
	cacheHit := false
	if live {
		pts = a.liveWaveform
		channels = a.liveWaveChannels
	} else {
		a.waveMu.RLock()
		pts = a.waveform
		channels = a.waveChannels
		loading = a.waveLoading
		progress = a.waveProgress
		cacheHit = a.waveCacheHit
		a.waveMu.RUnlock()
	}

	if len(pts) == 0 {
		a.waveLayers.close()
		message := "Drop audio here or press O to open"
		if a.currentTrackPath() != "" {
			message = "Waveform unavailable"
		}
		if loading {
			message = fmt.Sprintf("Generating waveform… %d%%", int(progress*100))
		}
		text(dc, message, plot, a.fontBody, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		return
	}
	lanes := waveformLanes(plot, channels)
	for i, lane := range lanes {
		midY := lane.Top + rectH(lane)/2
		line(dc, lane.Left, midY, lane.Right, midY, cClipGuide, 1)
		label := "M"
		if len(lanes) > 1 {
			label = []string{"L", "R"}[i]
		}
		text(dc, label, makeRect(r.Left+8, midY-9, 27, 18), a.fontSmall, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	}
	startRatio, endRatio := 0.0, 1.0
	if !live {
		startRatio, endRatio = a.waveView()
	}
	span := endRatio - startRatio
	dur := float64(liveWaveformSeconds)
	posRatio := 1.0
	if !live {
		dur = a.frame.duration
		posRatio = 0
		if dur > 0 {
			posRatio = a.frame.position / dur
		}
	}
	if posRatio < 0 {
		posRatio = 0
	}
	if posRatio > 1 {
		posRatio = 1
	}

	// A screen pixel often represents many cached waveform bins. Sampling only
	// one bin per pixel can completely miss short drum transients. Aggregate
	// the full source range covered by each pixel so min/max peaks are preserved.
	waveRangeAt := func(local0, local1 float64) WavePoint {
		if local0 > local1 {
			local0, local1 = local1, local0
		}
		r0 := startRatio + local0*span
		r1 := startRatio + local1*span
		if r0 < 0 {
			r0 = 0
		}
		if r1 > 1 {
			r1 = 1
		}
		i0 := int(math.Floor(r0 * float64(len(pts)-1)))
		i1 := int(math.Ceil(r1 * float64(len(pts)-1)))
		if i0 < 0 {
			i0 = 0
		}
		if i1 < i0 {
			i1 = i0
		}
		if i1 >= len(pts) {
			i1 = len(pts) - 1
		}
		out := WavePoint{MinL: 1, MaxL: -1, MinR: 1, MaxR: -1}
		for i := i0; i <= i1; i++ {
			p := pts[i]
			if p.MinL < out.MinL {
				out.MinL = p.MinL
			}
			if p.MaxL > out.MaxL {
				out.MaxL = p.MaxL
			}
			if p.MinR < out.MinR {
				out.MinR = p.MinR
			}
			if p.MaxR > out.MaxR {
				out.MaxR = p.MaxR
			}
			for band := range out.Bands {
				out.Bands[band] += p.Bands[band]
			}
		}
		count := float32(i1 - i0 + 1)
		for band := range out.Bands {
			out.Bands[band] /= count
		}
		if out.MinL > out.MaxL {
			out.MinL, out.MaxL = 0, 0
		}
		if out.MinR > out.MaxR {
			out.MinR, out.MaxR = out.MinL, out.MaxL
		}
		return out
	}

	drawBody := func(dc uintptr, posRatio float64) int {
		visibleStart := int(startRatio * float64(len(pts)-1))
		visibleEnd := int(endRatio * float64(len(pts)-1))
		if visibleStart < 0 {
			visibleStart = 0
		}
		if visibleEnd >= len(pts) {
			visibleEnd = len(pts) - 1
		}

		// Gentle display-only auto gain makes quieter recordings easier to read
		// without changing the underlying audio or the dB values shown on hover.
		// It is intentionally capped at +12 dB so noise is never blown up wildly.
		globalPeak := float32(0)
		for i := range pts {
			p := pts[i]
			for _, v := range []float32{p.MinL, p.MaxL, p.MinR, p.MaxR} {
				av := v
				if av < 0 {
					av = -av
				}
				if av > globalPeak {
					globalPeak = av
				}
			}
		}
		displayGain := float32(1)
		if globalPeak > 0.0001 && globalPeak < 0.82 {
			displayGain = 0.82 / globalPeak
			if displayGain > 4 {
				displayGain = 4
			}
		}

		clipVisible := 0
		for i := visibleStart; i <= visibleEnd; i++ {
			p := pts[i]
			if nearFullScale(p.MinL, p.MaxL) || nearFullScale(p.MinR, p.MaxR) {
				clipVisible++
			}
		}

		grayBrush := cachedBrush(cWaveInactive)
		redBrush := cachedBrush(cDanger)
		for li, lane := range lanes {
			height := float32(rectH(lane)-8) / 2
			mid := lane.Top + rectH(lane)/2
			laneW := maxi32(rectW(lane), 1)
			for x := lane.Left; x < lane.Right; x++ {
				px := x - lane.Left
				local0 := float64(px) / float64(laneW)
				local1 := float64(px+1) / float64(laneW)
				p := waveRangeAt(local0, local1)
				mn, mx := p.MinL, p.MaxL
				if li == 1 {
					mn, mx = p.MinR, p.MaxR
				}
				rawMin, rawMax := mn, mx
				mn *= displayGain
				mx *= displayGain
				if mn < -1 {
					mn = -1
				}
				if mx > 1 {
					mx = 1
				}
				globalRatio := startRatio + ((local0+local1)*0.5)*span
				brush := a.waveformColorBrush(p.Bands, globalRatio > posRatio)
				if brush == 0 {
					brush = grayBrush
				}
				if nearFullScale(rawMin, rawMax) {
					brush = redBrush
				}
				y1 := mid - int32(mx*height)
				y2 := mid - int32(mn*height)
				if y1 < lane.Top+2 {
					y1 = lane.Top + 2
				}
				if y2 > lane.Bottom-2 {
					y2 = lane.Bottom - 2
				}
				if y2 <= y1 {
					y2 = y1 + 1
					if y2 > lane.Bottom-2 {
						y1 = y2 - 1
					}
				}
				// One FillRect per column replaces the old
				// SelectObject+MoveTo+LineTo triple and needs no DC pen state.
				// FillRect is right/bottom-exclusive, matching LineTo's endpoint
				// behavior, so the rendered pixels are identical.
				colRect := RECT{Left: x, Top: y1, Right: x + 1, Bottom: y2}
				procFillRect.Call(dc, uintptr(unsafe.Pointer(&colRect)), brush)
			}
		}

		// Explicit clip markers across the top edge of the waveform view.
		clipW := maxi32(rectW(plot)-4, 1)
		for x := plot.Left + 2; x < plot.Right-2; x++ {
			px := x - (plot.Left + 2)
			local0 := float64(px) / float64(clipW)
			local1 := float64(px+1) / float64(clipW)
			p := waveRangeAt(local0, local1)
			if nearFullScale(p.MinL, p.MaxL) || nearFullScale(p.MinR, p.MaxR) {
				line(dc, x, plot.Top+1, x, plot.Top+6, cDanger, 1)
			}
		}

		return clipVisible
	}
	var clipVisible int
	if live || span <= 0 || rectW(plot) < 12 || rectH(plot) < 12 || a.backW == 0 {
		clipVisible = drawBody(dc, posRatio)
	} else {
		k := waveLayerKey{first: &pts[0], count: len(pts), channels: channels, theme: a.themeMode, plot: plot, start: startRatio, end: endRatio, dpi: a.currentDPI(), width: a.backW, height: a.backH}
		clipVisible = a.waveLayers.draw(dc, k, posRatio, drawBody)
	}
	if !live && posRatio >= startRatio && posRatio <= endRatio && span > 0 {
		playX := plot.Left + int32(((posRatio-startRatio)/span)*float64(rectW(plot)))
		line(dc, playX-1, plot.Top, playX-1, plot.Bottom, cLink, 1)
		line(dc, playX, plot.Top, playX, plot.Bottom, cText, 1)
		fillRound(dc, makeRect(playX-3, plot.Top-1, 6, 6), 3, cText)
	}

	// The last tick shifts left at the panel edge. Leave enough space
	// for that shift even when zoomed to milliseconds on an hour-long file.
	labelW, tickSpacing := int32(88), int32(86)
	if !live {
		labelW = measureTextWidth(dc, axisTime(dur*endRatio, dur*span), a.fontTiny) + 2
		edgeShift := max(int32(0), plot.Right+labelW/2+3-r.Right)
		tickSpacing = max(tickSpacing, labelW+edgeShift+6)
	}
	steps := max(1, min(8, int(rectW(plot)/tickSpacing)))
	for i := 0; i <= steps; i++ {
		x := plot.Left + int32(i)*rectW(plot)/int32(steps)
		label := "NOW"
		if live {
			remaining := dur * float64(steps-i) / float64(steps)
			if i < steps {
				label = fmt.Sprintf("-%.1fs", remaining)
			}
		} else {
			ratio := startRatio + span*float64(i)/float64(steps)
			label = axisTime(dur*ratio, dur*span)
		}
		left := max(r.Left+3, min(r.Right-3-labelW, x-labelW/2))
		text(dc, label, makeRect(left, plot.Bottom+4, labelW, 16), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	}

	if cacheHit && a.over(plot) {
		text(dc, "Cached", makeRect(plot.Right-66, plot.Bottom-20, 58, 16), a.fontTiny, cFaint, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
	}
	if clipVisible > 0 {
		box := makeRect(plot.Right-144, plot.Bottom-42, 136, 18)
		fillRound(dc, box, 4, cCard)
		strokeRound(dc, box, 4, cDanger, 1)
		text(dc, fmt.Sprintf("NEAR FS BINS %d", clipVisible), box, a.fontTiny, cDanger, DT_CENTER|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}

	if pointInRect(a.hover.X, a.hover.Y, plot) {
		hx := a.hover.X
		if hx < plot.Left {
			hx = plot.Left
		}
		if hx > plot.Right {
			hx = plot.Right
		}
		plotW := maxi32(rectW(plot), 1)
		local := float64(hx-plot.Left) / float64(plotW)
		local1 := float64(hx-plot.Left+1) / float64(plotW)
		p := waveRangeAt(local, local1)
		ratio := startRatio + local*span
		lAmp := maxf(float32(math.Abs(float64(p.MinL))), float32(math.Abs(float64(p.MaxL))))
		rAmp := maxf(float32(math.Abs(float64(p.MinR))), float32(math.Abs(float64(p.MaxR))))
		line(dc, hx, plot.Top+1, hx, plot.Bottom-1, cMuted, 1)
		label := fmt.Sprintf("%s   L %s dB   R %s dB", formatTime(dur*ratio), dbText(ampToDB(lAmp)), dbText(ampToDB(rAmp)))
		boxW := int32(274)
		if channels == 1 {
			label = fmt.Sprintf("%s   M %s dB", formatTime(dur*ratio), dbText(ampToDB(lAmp)))
			boxW = 200
		}
		boxX := hx + 10
		if boxX+boxW > plot.Right-5 {
			boxX = hx - boxW - 10
		}
		if boxX < plot.Left+5 {
			boxX = plot.Left + 5
		}
		box := makeRect(boxX, plot.Top+38, boxW, 22)
		fillRound(dc, box, 5, cCard)
		strokeRound(dc, box, 5, cBorder, 1)
		text(dc, label, makeRect(box.Left+7, box.Top, rectW(box)-14, rectH(box)), a.fontTiny, cText, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
}

// Spectrum panel geometry cache. The grid x positions, dB row y positions,
// per-band curve x coordinates, and per-band frequency values depend only on
// the plot rectangle and the band count, none of which change frame to frame
// unless the window is resized or the BAND mode is switched. Computing them
// once and reusing them removes all per-frame log10/pow calls from the panel.
type spectrumGridCache struct {
	valid  bool
	left   int32
	width  int32
	top    int32
	height int32
	bands  int
	tonalX [6][2]int32
	freqX  [10]int32
	dbY    [10]int32
	curveX [384]float32
	freqHz [384]float64
}

var spectrumTonalBands = [6]struct {
	f0, f1 float64
	label  string
}{
	{20, 60, "SUB"}, {60, 250, "LOW"},
	{250, 500, "LOW-MID"}, {500, 2000, "MID"},
	{2000, 6000, "PRESENCE"}, {6000, 20000, "AIR"},
}

var spectrumFreqLabels = [10]float64{20, 50, 100, 200, 500, 1000, 2000, 5000, 10000, 20000}

// Smoothing kernel weights 1/(d+1); spectrumSmoothRadius is at most 4.
var spectrumSmoothWeights [8]float64

func init() {
	for i := range spectrumSmoothWeights {
		spectrumSmoothWeights[i] = 1.0 / float64(i+1)
	}
}

func (g *spectrumGridCache) ensure(inner RECT, bands int) {
	w := rectW(inner)
	h := rectH(inner)
	if g.valid && g.left == inner.Left && g.width == w && g.top == inner.Top && g.height == h && g.bands == bands {
		return
	}
	*g = spectrumGridCache{valid: true, left: inner.Left, width: w, top: inner.Top, height: h, bands: bands}
	for bi, b := range spectrumTonalBands {
		g.tonalX[bi][0] = inner.Left + int32((math.Log10(b.f0/20)/3)*float64(w-1))
		g.tonalX[bi][1] = inner.Left + int32((math.Log10(b.f1/20)/3)*float64(w-1))
	}
	for i, f := range spectrumFreqLabels {
		g.freqX[i] = inner.Left + int32((math.Log10(f/20)/3)*float64(w-1))
	}
	for i := 0; i < 10; i++ {
		g.dbY[i] = inner.Top + int32(float64(i)/9*float64(h))
	}
	denom := float64(maxi(bands-1, 1))
	for i := 0; i < bands && i < len(g.curveX); i++ {
		t := float64(i) / denom
		g.curveX[i] = float32(inner.Left) + float32(t*float64(w-1))
		g.freqHz[i] = 20 * math.Pow(10, 3*t)
	}
}

func (a *App) spectrumEmpty() bool {
	for i, v := range a.spectrumHold[:a.spectrumBandCount()] {
		if maxf(v, a.spectrum[i]) > 0.02 {
			return false
		}
	}
	return true
}
func (a *App) drawSpectrumPanel(dc uintptr) {
	r := a.layout.Spectrum
	fill(dc, r, cPanel)
	a.drawAnalyzerSelector(dc)
	a.drawAnalyzerControl(dc, a.layout.SpectrumFFTBtn, a.spectrumFFTLabel(), a.fontTiny)
	a.drawAnalyzerControl(dc, a.layout.SpectrumSmoothBtn, a.spectrumSmoothLabel(), a.fontTiny)
	a.drawAnalyzerControl(dc, a.layout.SpectrumTiltBtn, a.spectrumTiltLabel(), a.fontTiny)
	a.drawAnalyzerControl(dc, a.layout.SpectrumBandBtn, a.spectrumBandLabel(), a.fontTiny)
	a.drawAnalyzerToggle(dc, a.layout.SpectrumHoldBtn, "HOLD", a.fontTiny, a.spectrumMode == spectrumModeHold)
	a.drawAnalyzerToggle(dc, a.layout.SpectrumFreezeBtn, "FREEZE", a.fontTiny, a.spectrumMode == spectrumModeFreeze)

	plot := RECT{r.Left + 42, r.Top + sectionHeight, r.Right - panelInset, r.Bottom - 24}
	fill(dc, plot, cSurfaceDeep)
	strokeRound(dc, plot, 4, cGrid, 1)
	inner := inflateRect(plot, -4, -4)

	bands := a.spectrumBandCount()
	grid := &a.spectrumGrid
	grid.ensure(inner, bands)
	peakHeader := RECT{a.layout.AnalyzerViewBtn.Right + 12, r.Top, a.layout.SpectrumFFTBtn.Left - 6, r.Top + sectionHeight}
	compactPeak := rectW(peakHeader) < 145

	// Tonal-band boundaries are the primary vertical reference lines.
	for bi, b := range spectrumTonalBands {
		x0 := grid.tonalX[bi][0]
		x1 := grid.tonalX[bi][1]
		if bi > 0 {
			line(dc, x0, inner.Top, x0, inner.Bottom, cGrid, 1)
		}
		if compactPeak && x1 > inner.Right-148 && !a.spectrumEmpty() {
			continue
		}
		label := b.label
		if x1-x0 < 64 && bi == 2 {
			label = "LM"
		}
		if x1-x0 < 72 && bi == 4 {
			label = "PRES"
		}
		text(dc, label, makeRect(x0+4, inner.Top+2, maxi32(x1-x0-6, 20), 15), a.fontTiny, cFaint, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}

	// Uniform 10 dB horizontal grid from -90 dB to 0 dB. No special red -60 line.
	for i := 0; i < 10; i++ {
		db := -i * 10
		y := grid.dbY[i]
		col := cGrid

		if i == 0 || i == 9 {
			col = cGridStrong
		}
		if i != 1 || rectH(inner) >= 162 {
			line(dc, inner.Left, y, inner.Right, y, col, 1)
		}
		if rectH(inner) >= 145 || i%3 == 0 {
			text(dc, fmt.Sprintf("%d", db), makeRect(r.Left+6, y-7, 30, 14), a.fontTiny, cFaint, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
		}
	}

	for i, f := range spectrumFreqLabels {
		text(dc, formatFreqCompact(f), makeRect(grid.freqX[i]-20, plot.Bottom+4, 40, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	}

	if bands < 2 {
		return
	}
	var smooth, holdSmooth [384]float64
	radius := a.spectrumSmoothRadius()
	for i := 0; i < bands; i++ {
		sum, holdSum, weight := 0.0, 0.0, 0.0
		for k := -radius; k <= radius; k++ {
			j := i + k
			if j < 0 || j >= bands {
				continue
			}
			w := spectrumSmoothWeights[absInt(k)]
			sum += float64(a.spectrum[j]) * w
			holdSum += float64(a.spectrumHold[j]) * w
			weight += w
		}
		if weight > 0 {
			smooth[i] = sum / weight
			holdSmooth[i] = holdSum / weight
		}
		if smooth[i] < 0 {
			smooth[i] = 0
		}
		if smooth[i] > 1 {
			smooth[i] = 1
		}
		if holdSmooth[i] < smooth[i] {
			holdSmooth[i] = smooth[i]
		}
		if holdSmooth[i] > 1 {
			holdSmooth[i] = 1
		}
	}

	var curve, hold [384]chartPoint
	holdPeakIdx := 0
	for i := 0; i < bands; i++ {
		v := smooth[i]
		hv := holdSmooth[i]
		if hv > holdSmooth[holdPeakIdx] {
			holdPeakIdx = i
		}
		x := grid.curveX[i]
		curve[i] = chartPoint{x, float32(inner.Bottom) - float32(v*float64(rectH(inner)-4))}
		hold[i] = chartPoint{x, float32(inner.Bottom) - float32(hv*float64(rectH(inner)-4))}
	}

	peakFreq := grid.freqHz[holdPeakIdx]
	peakDB := holdSmooth[holdPeakIdx]*90 - 90
	// Frequency markers are detected from the Peak Hold contour, not the live trace.
	type peakMark struct {
		idx int
		mag float64
	}
	var markStore [384]peakMark
	markCount := 0
	for i := 2; i < bands-2; i++ {
		v := holdSmooth[i]
		if v < .25 {
			continue
		}
		if v >= holdSmooth[i-1] && v >= holdSmooth[i+1] && v >= holdSmooth[i-2] && v >= holdSmooth[i+2] {
			// Require a small local prominence so dense high-band modes do not label noise.
			shoulder := math.Max(math.Max(holdSmooth[i-2], holdSmooth[i+2]), math.Max(holdSmooth[i-1], holdSmooth[i+1]))
			if v-shoulder < 0.003 {
				continue
			}
			markStore[markCount] = peakMark{i, v}
			markCount++
		}
	}
	marks := markStore[:markCount]
	sort.Slice(marks, func(i, j int) bool { return marks[i].mag > marks[j].mag })
	if len(marks) > 7 {
		marks = marks[:7]
	}
	sort.Slice(marks, func(i, j int) bool { return marks[i].idx < marks[j].idx })
	lastLabelX := int32(-1000)
	visible := marks[:0]
	for _, m := range marks {
		pt := hold[m.idx].pixel()
		if pt.X-lastLabelX < 46 {
			continue
		}
		visible = append(visible, m)
		if pt.Y >= inner.Top+36 {
			lastLabelX = pt.X
		}
	}
	if !a.spectrumCanvas.plot(dc, plot, a.currentDPI(), func(c *nativeCanvas) {
		var livePath, holdPath [383]chartBezier
		spectrumSplines(curve[:bands], hold[:bands], livePath[:bands-1], holdPath[:bands-1])
		c.spectrumTrace(curve[0], livePath[:bands-1], float32(inner.Bottom), cSpecLine, true)
		c.spectrumTrace(hold[0], holdPath[:bands-1], float32(inner.Bottom), cSpecTrace, false)
		for _, m := range visible {
			c.circle(hold[m.idx], 3, cLink, true)
		}
	}) {
		var area [386]POINT
		var trace [384]POINT
		area[0], area[bands+1] = POINT{inner.Left, inner.Bottom}, POINT{inner.Right, inner.Bottom}
		for i := 0; i < bands; i++ {
			area[i+1], trace[i] = curve[i].pixel(), hold[i].pixel()
		}
		poly(dc, area[:bands+2], cSpecFill)
		polyline(dc, area[1:bands+1], cSpecLine, 1)
		polyline(dc, trace[:bands], cSpecTrace, 1)
		for _, m := range visible {
			pt := trace[m.idx]
			fillRound(dc, makeRect(pt.X-3, pt.Y-3, 6, 6), 3, cLink)
		}
	}
	if holdSmooth[holdPeakIdx] > 0.02 {
		peakText := fmt.Sprintf("Peak  %s Hz    %.1f dB", formatFreqCompact(peakFreq), peakDB)
		if compactPeak {
			peakHeader = makeRect(inner.Right-148, inner.Top+1, 144, 16)
		}
		text(dc, peakText, peakHeader, a.fontTiny, cMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
	for _, m := range visible {
		pt := hold[m.idx].pixel()
		if pt.Y < inner.Top+36 {
			continue
		}
		text(dc, formatFreqCompact(grid.freqHz[m.idx]), makeRect(pt.X-24, pt.Y-20, 48, 14), a.fontTiny, cText, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	}

	// Hover inspector: logarithmic frequency + display dB at the live spectrum.
	if pointInRect(a.hover.X, a.hover.Y, inner) {
		hx := a.hover.X
		if hx < inner.Left {
			hx = inner.Left
		}
		if hx >= inner.Right {
			hx = inner.Right - 1
		}
		xnorm := float64(hx-inner.Left) / float64(maxi32(rectW(inner)-1, 1))
		idx := int(math.Round(xnorm * float64(bands-1)))
		if idx < 0 {
			idx = 0
		}
		if idx >= bands {
			idx = bands - 1
		}
		freq := grid.freqHz[idx]
		db := smooth[idx]*90 - 90
		y := curve[idx].pixel().Y
		line(dc, hx, inner.Top, hx, inner.Bottom, cLink, 1)
		line(dc, inner.Left, y, inner.Right, y, cGridStrong, 1)
		fillRound(dc, makeRect(hx-3, y-3, 6, 6), 3, cLink)
		label := fmt.Sprintf("%s   %.1f dB", formatFreqCompact(freq), db)
		boxW := int32(116)
		box := makeRect(hx+8, inner.Top+32, boxW, 22)
		if box.Right > inner.Right-4 {
			box.Left = hx - boxW - 8
			box.Right = box.Left + boxW
		}
		fillRound(dc, box, 5, cCard)
		strokeRound(dc, box, 5, cBorder, 1)
		text(dc, label, makeRect(box.Left+7, box.Top, rectW(box)-14, rectH(box)), a.fontTiny, cText, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
}

func analyzerPlotRect(r RECT) RECT {
	return RECT{r.Left + 42, r.Top + sectionHeight, r.Right - panelInset, r.Bottom - 24}
}

func (a *App) drawSpectrogramPanel(dc uintptr) {
	r := a.layout.Spectrum
	fill(dc, r, cPanel)
	a.drawAnalyzerSelector(dc)
	if a.analyzerView == analyzerViewLiveSpectrogram {
		a.drawAnalyzerControl(dc, a.layout.SpectrumFFTBtn, a.spectrumFFTLabel(), a.fontTiny)
		a.drawAnalyzerControl(dc, a.layout.SpectrogramScaleBtn, a.spectrogramScaleLabel(), a.fontTiny)
		a.drawAnalyzerControl(dc, a.layout.SpectrogramTimeBtn, a.spectrogramTimeLabel(), a.fontTiny)
		a.drawAnalyzerControl(dc, a.layout.SpectrogramRangeBtn, a.spectrogramRangeLabel(), a.fontTiny)
		a.drawAnalyzerToggle(dc, a.layout.SpectrogramFreezeBtn, "FREEZE", a.fontTiny, a.liveSpectrogram.frozen)
	} else {
		a.drawAnalyzerControl(dc, a.layout.SpectrogramScaleBtn, a.spectrogramScaleLabel(), a.fontTiny)
		a.drawAnalyzerControl(dc, a.layout.SpectrogramRangeBtn, a.spectrogramRangeLabel(), a.fontTiny)
	}

	plot := analyzerPlotRect(r)
	fill(dc, plot, cSurfaceDeep)
	inner := inflateRect(plot, -4, -4)
	rate := a.frame.analysisRate
	if a.analyzerView == analyzerViewTrackSpectrogram {
		a.spectrogramMu.RLock()
		if a.trackSpectrogram.Rate != 0 {
			rate = a.trackSpectrogram.Rate
		}
		a.spectrogramMu.RUnlock()
	}
	if rate == 0 {
		rate = 48000
	}
	maxFreq := math.Min(20000, float64(rate)*0.5)
	minViewFreq, maxViewFreq := a.spectrogramFrequencyView(maxFreq)
	physicalW := int(scaleDPI(rectW(inner), a.currentDPI()))
	physicalH := int(scaleDPI(rectH(inner), a.currentDPI()))
	if a.spectrogramSurface.ensure(physicalW, physicalH, a.themeMode) {
		if a.analyzerView == analyzerViewLiveSpectrogram {
			a.spectrogramSurface.renderLive(&a.liveSpectrogram, a.spectrogramTimeSeconds(), a.spectrogramRange, a.spectrogramScale, minViewFreq, maxViewFreq, maxFreq)
		} else {
			a.spectrogramMu.RLock()
			data := a.trackSpectrogram
			a.spectrogramMu.RUnlock()
			start, end := a.waveView()
			a.spectrogramSurface.renderTrack(data, atomic.LoadUint64(&a.spectrogramToken), start, end, a.spectrogramRange, a.spectrogramScale, minViewFreq, maxViewFreq, maxFreq)
		}
		a.spectrogramSurface.draw(dc, inner)
	}
	strokeRound(dc, plot, 4, cGrid, 1)

	labelMask := spectrogramFrequencyLabelMask(a.spectrogramScale, minViewFreq, maxViewFreq, rectH(inner))
	for i, tick := range spectrogramFrequencyTicks {
		if tick.frequency < minViewFreq || tick.frequency > maxViewFreq {
			continue
		}
		y := inner.Top + spectrogramFrequencyTickOffset(tick.frequency, a.spectrogramScale, minViewFreq, maxViewFreq, rectH(inner))
		if tick.major {
			line(dc, inner.Left, y, inner.Right, y, cGridStrong, 1)
		} else if labelMask[i] {
			line(dc, inner.Left-5, y, inner.Left+4, y, cGridStrong, 1)
		}
		if labelMask[i] {
			labelY := y
			if labelY < inner.Top+7 {
				labelY = inner.Top + 7
			} else if labelY > inner.Bottom-7 {
				labelY = inner.Bottom - 7
			}
			text(dc, formatFreqCompact(tick.frequency), makeRect(r.Left+2, labelY-7, 36, 14), a.fontTiny, cFaint, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
		}
	}

	if a.analyzerView == analyzerViewLiveSpectrogram {
		seconds := a.spectrogramTimeSeconds()
		text(dc, fmt.Sprintf("-%.0fs", seconds), makeRect(inner.Left-4, plot.Bottom+4, 40, 14), a.fontTiny, cMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
		text(dc, fmt.Sprintf("-%.0fs", seconds/2), makeRect(inner.Left+rectW(inner)/2-20, plot.Bottom+4, 40, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		text(dc, "NOW", makeRect(inner.Right-38, plot.Bottom+4, 38, 14), a.fontTiny, cMuted, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
	} else {
		start, end := a.waveView()
		duration := a.frame.duration
		text(dc, formatTime(start*duration), makeRect(inner.Left-4, plot.Bottom+4, 100, 16), a.fontTiny, cMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
		text(dc, formatTime((start+end)*0.5*duration), makeRect(inner.Left+rectW(inner)/2-50, plot.Bottom+4, 100, 16), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		text(dc, formatTime(end*duration), makeRect(inner.Right-100, plot.Bottom+4, 100, 16), a.fontTiny, cMuted, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)

		a.spectrogramMu.RLock()
		loading, progress, specErr := a.spectrogramLoading, a.spectrogramProgress, a.spectrogramError
		ready := len(a.trackSpectrogram.Values) > 0
		a.spectrogramMu.RUnlock()
		if loading {
			label := fmt.Sprintf("ANALYZING %d%%", int(progress*100+0.5))
			text(dc, label, inner, a.fontSmall, cText, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		} else if !ready && specErr != "" {
			text(dc, "SPECTROGRAM UNAVAILABLE", inner, a.fontSmall, cWarn, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		}

		if ready && duration > 0 {
			position := a.frame.position / duration
			if position >= start && position <= end {
				x := inner.Left + int32((position-start)/(end-start)*float64(rectW(inner)))
				line(dc, x, inner.Top, x, inner.Bottom, cLink, 1)
			}
		}
	}

	if pointInRect(a.hover.X, a.hover.Y, inner) {
		hx, hy := a.hover.X, a.hover.Y
		xnorm := float64(hx-inner.Left) / float64(maxi32(rectW(inner), 1))
		ynorm := 1 - float64(hy-inner.Top)/float64(maxi32(rectH(inner), 1))
		freq := spectrogramFrequencyAtNormalized(ynorm, a.spectrogramScale, minViewFreq, maxViewFreq)
		band := int(math.Round(spectrogramLinearBandPosition(freq, maxFreq, spectrogramBandCount)))
		if band < 0 {
			band = 0
		} else if band >= spectrogramBandCount {
			band = spectrogramBandCount - 1
		}
		value := uint8(0)
		timeLabel := ""
		if a.analyzerView == analyzerViewLiveSpectrogram {
			seconds := a.spectrogramTimeSeconds()
			start, count, _, last := a.liveSpectrogram.visibleRange(seconds)
			target := last - seconds + xnorm*seconds
			value = a.liveSpectrogram.valueAtTime(target, start, count, band)
			timeLabel = fmt.Sprintf("%.1fs", -seconds+xnorm*seconds)
		} else {
			a.spectrogramMu.RLock()
			data := a.trackSpectrogram
			a.spectrogramMu.RUnlock()
			start, end := a.waveView()
			ratio := start + xnorm*(end-start)
			column := int(ratio * float64(data.Columns))
			if column >= 0 && column < data.Columns && band < data.Bands && len(data.Values) >= data.Columns*data.Bands {
				value = data.Values[column*data.Bands+band]
			}
			timeLabel = formatTime(ratio * a.frame.duration)
		}
		line(dc, hx, inner.Top, hx, inner.Bottom, cLink, 1)
		line(dc, inner.Left, hy, inner.Right, hy, cGridStrong, 1)
		label := fmt.Sprintf("%s   %s  %s   %.1f dBFS", timeLabel, formatFreqCompact(freq), formatPitch(freq), dequantizeSpectrogramDB(value))
		boxW := measureTextWidth(dc, label, a.fontTiny) + 16
		maxBoxW := rectW(inner) - 8
		if boxW > maxBoxW {
			boxW = maxBoxW
		}
		box := makeRect(hx+8, inner.Top+8, boxW, 22)
		if box.Right > inner.Right-4 {
			box.Left, box.Right = hx-boxW-8, hx-8
		}
		if box.Left < inner.Left+4 {
			box.Left = inner.Left + 4
			box.Right = box.Left + int32(boxW)
		}
		fillRound(dc, box, 5, cCard)
		strokeRound(dc, box, 5, cBorder, 1)
		text(dc, label, makeRect(box.Left+7, box.Top, rectW(box)-14, rectH(box)), a.fontTiny, cText, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
}

func (a *App) drawStereoPanel(dc uintptr) {
	r := a.layout.Stereo
	fill(dc, r, cPanel)
	a.sectionTitle(dc, r, "work_field", "Stereo field")
	colorLabel := "GOLD"
	if a.stereoPhosphor.blue {
		colorLabel = "BLUE"
	}
	a.drawAnalyzerControl(dc, a.layout.StereoColorBtn, colorLabel, a.fontTiny)
	normalizeLabel := "NORMALIZE"
	if rectW(a.layout.StereoNormalizeBtn) < 79 {
		normalizeLabel = "NORM"
	}
	a.drawAnalyzerToggle(dc, a.layout.StereoNormalizeBtn, normalizeLabel, a.fontTiny, a.stereoNormalize)
	a.drawAnalyzerControl(dc, a.layout.StereoStyleBtn, a.stereoStyleLabel(), a.fontTiny)
	a.drawAnalyzerControl(dc, a.layout.StereoModeBtn, a.stereoModeLabel(), a.fontTiny)
	corr := a.correlationDisplay
	statusText, statusCol := scopeLabel(corr, a.correlationValid, a.scopeMono)
	// The scale remains neutral when no correlation is available.
	x, y := r.Left+panelInset, r.Bottom-96
	w := rectW(r) - 2*panelInset
	label := "Correlation"
	text(dc, label, makeRect(x, y, 84, 21), a.fontSmall, cMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
	text(dc, statusText, makeRect(x+79, y, w-79, 21), a.fontTiny, statusCol, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
	bar := makeRect(x+18, y+27, w-36, 5)
	mid := bar.Left + rectW(bar)/2
	fillRound(dc, bar, 2, cGridStrong)
	text(dc, "-1", makeRect(x, y+19, 16, 18), a.fontTiny, cMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
	text(dc, "+1", makeRect(bar.Right+2, y+19, 17, 18), a.fontTiny, cMuted, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
	if a.correlationValid {
		kx := mid + int32(max(float32(-1), min(float32(1), corr))*float32(rectW(bar))/2)
		color := cCorrelationPos
		if kx < mid {
			color = cCorrelationNeg
		}
		if kx != mid {
			fillRound(dc, RECT{min(mid, kx), bar.Top, max(mid, kx), bar.Bottom}, 2, color)
		}
		fillRound(dc, makeRect(kx-2, bar.Top-4, 4, 13), 2, cText)
	}
	line(dc, mid, bar.Top-2, mid, bar.Bottom+2, cMuted, 1)
	plot := stereoScopeRect(r)
	fillRound(dc, plot, controlRadius, cSurfaceDeep)
	plot = inflateRect(plot, -5, -5)
	cx, cy, rad, valid := stereoPlotGeometry(plot)
	if !valid {
		return
	}
	a.drawScopeGrid(dc, cx, cy, rad)
	a.drawStereoVisualization(dc, cx, cy, rad)
	fillRound(dc, makeRect(cx-2, cy-2, 4, 4), 2, cLink)
	switch a.stereoMode {
	case 1:
		d := int32(float64(rad) * 0.70710678)
		text(dc, "L", makeRect(cx-d-18, cy-d-12, 18, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		text(dc, "R", makeRect(cx+d, cy-d-12, 18, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	case 2:
		text(dc, "MONO", makeRect(cx-22, cy-rad-16, 44, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		text(dc, "L", makeRect(cx-rad-12, cy-8, 16, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		text(dc, "R", makeRect(cx+rad-4, cy-8, 16, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	default:
		// Positive mid is up, positive side is left. Single-channel signals
		// follow the two diagonals rather than the horizontal side axis.
		d := int32(float64(rad) * 0.70710678)
		text(dc, "M", makeRect(cx-10, cy-rad-16, 20, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		text(dc, "S", makeRect(cx-rad-16, cy-7, 16, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		text(dc, "L", makeRect(cx-d-16, cy-d-13, 16, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		text(dc, "R", makeRect(cx+d, cy-d-13, 16, 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	}
}

// Fit a square just below the correlation readout even in a tall dock.
func stereoScopeRect(panel RECT) RECT {
	return RECT{panel.Left + panelInset, panel.Top + sectionHeight, panel.Right - panelInset, max(panel.Top+sectionHeight, panel.Bottom-104)}
}

func stereoPlotGeometry(plot RECT) (cx, cy, rad int32, valid bool) {
	cx = (plot.Left + plot.Right) / 2
	cy = (plot.Top + plot.Bottom) / 2
	rad = int32(math.Min(float64(rectW(plot)), float64(rectH(plot)))/2) - 16
	return cx, cy, rad, rad >= 10
}

func stereoLineGeometry(panel RECT, dpi uint32) (destination RECT, width, height int, valid bool) {
	plot := stereoScopeRect(panel)
	plot = inflateRect(plot, -5, -5)
	cx, cy, rad, valid := stereoPlotGeometry(plot)
	if !valid {
		return RECT{}, 0, 0, false
	}
	destination = RECT{Left: cx - rad, Top: cy - rad, Right: cx + rad + 1, Bottom: cy + rad + 1}
	width = int(scaleDPI(rectW(destination), dpi))
	height = int(scaleDPI(rectH(destination), dpi))
	return destination, width, height, width > 0 && height > 0
}

func (a *App) drawStereoVisualization(dc uintptr, cx, cy, rad int32) {
	dpi := a.currentDPI()
	destination := RECT{Left: cx - rad, Top: cy - rad, Right: cx + rad + 1, Bottom: cy + rad + 1}
	width := int(scaleDPI(rectW(destination), dpi))
	height := int(scaleDPI(rectH(destination), dpi))
	if a.stereoPhosphor.surfaceMatches(width, height) {
		a.stereoPhosphor.draw(dc, destination)
	}
}

func mini(a, b int) int {
	if a < b {
		return a
	}
	return b
}

const stereoDisplayGain float32 = 1.35
const stereoPolarDisplayGain float32 = 2.70

func stereoDisplayPoint(x, y float32, cx, cy, rad int32) (int32, int32) {
	// The raw Mid/Side sample cloud is mathematically correct but visually very
	// conservative at normal programme levels. Apply a display-only gain so the
	// field uses more of the available scope area, while preserving direction
	// and aspect ratio. A radial limiter prevents the trace from drawing outside
	// the outer reference circle on near/full-scale transients.
	scale := float32(rad) * 0.82 * stereoDisplayGain
	dx := x * scale
	dy := y * scale
	limit := float32(rad) * 0.94
	mag := float32(math.Sqrt(float64(dx*dx + dy*dy)))
	if mag > limit && mag > 0 {
		k := limit / mag
		dx *= k
		dy *= k
	}
	return cx + int32(dx), cy - int32(dy)
}

func stereoPointForMode(p StereoPoint, mode int, cx, cy, rad int32) (int32, int32) {
	switch mode {
	case 1:
		l := (p.Y + p.X) * 0.70710678
		r := (p.Y - p.X) * 0.70710678
		// Rotate the Lissajous presentation by 45 degrees so the former square
		// becomes a diamond and in-phase mono energy rises vertically. Mirror the
		// horizontal display axis so a left-only signal is drawn on the left and a
		// right-only signal is drawn on the right. The L/R labels themselves stay
		// fixed; only the animated trace direction is corrected here.
		rx := (r - l) * 0.70710678
		ry := (l + r) * 0.70710678
		return stereoDisplayPoint(rx, ry, cx, cy, rad)
	case 2:
		l := (p.Y + p.X) * 0.70710678
		r := (p.Y - p.X) * 0.70710678
		den := float32(math.Abs(float64(l)) + math.Abs(float64(r)) + 0.000001)
		pan := (r - l) / den
		level := float32(math.Sqrt(float64((l*l+r*r)*0.5))) * stereoPolarDisplayGain
		if level > 1 {
			level = 1
		}
		ang := -math.Pi/2 + float64(pan)*(math.Pi/2)
		radius := float64(level * float32(rad) * 0.92)
		return cx + int32(math.Cos(ang)*radius), cy + int32(math.Sin(ang)*radius)
	default:
		// Raw goniometer X is (L-R)/sqrt(2), which points right for a left-only
		// signal in screen coordinates. Mirror X for conventional L-left/R-right
		// presentation without changing the underlying analysis data.
		return stereoDisplayPoint(-p.X, p.Y, cx, cy, rad)
	}
}

func (a *App) drawLevelMeterPanel(dc uintptr) {
	r := a.layout.VU
	fill(dc, r, cPanel)

	header := makeRect(r.Left+2, r.Top+8, rectW(r)-4, 24)
	text(dc, "Peak / RMS", header, a.fontSmall, cText, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	readTop := header.Bottom + 8
	readGap := int32(4)
	readW := rectW(r) - 16
	leftRead := makeRect(r.Left+8, readTop, readW, 36)
	rightRead := makeRect(leftRead.Left, leftRead.Bottom+readGap, readW, 36)
	drawLevelReadout(dc, leftRead, "L", a.peakL, a.rmsL, a.vuHoldL)
	drawLevelReadout(dc, rightRead, "R", a.peakR, a.rmsR, a.vuHoldR)

	plot := RECT{r.Left + 8, rightRead.Bottom + 8, r.Right - 8, r.Bottom - 10}
	scaleW := int32(28)
	gap := int32(5)
	barW := (rectW(plot) - 2*gap - scaleW) / 2
	leftBar := RECT{plot.Left, plot.Top + 16, plot.Left + barW, plot.Bottom - 20}
	scale := RECT{leftBar.Right + gap, leftBar.Top, leftBar.Right + gap + scaleW, leftBar.Bottom}
	rightBar := RECT{scale.Right + gap, leftBar.Top, scale.Right + gap + barW, leftBar.Bottom}
	if rightBar.Right > plot.Right {
		over := rightBar.Right - plot.Right
		leftBar.Left -= over / 2
		leftBar.Right -= over / 2
		scale.Left -= over / 2
		scale.Right -= over / 2
		rightBar.Left -= over / 2
		rightBar.Right -= over / 2
	}
	text(dc, "L", makeRect(leftBar.Left, plot.Top, rectW(leftBar), 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	text(dc, "R", makeRect(rightBar.Left, plot.Top, rectW(rightBar), 14), a.fontTiny, cMuted, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	drawLevelLedBar(dc, leftBar, a.peakL, a.rmsL, a.vuHoldL)
	drawLevelScale(dc, scale)
	drawLevelLedBar(dc, rightBar, a.peakR, a.rmsR, a.vuHoldR)
	text(dc, "dBFS", makeRect(scale.Left-4, scale.Bottom+3, rectW(scale)+8, 14), a.fontTiny, cFaint, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
}

func drawLevelReadout(dc uintptr, r RECT, channel string, peak, rms, hold float32) {
	fillRound(dc, r, 5, cSurfaceDeep)
	peakDB := ampToDB(maxf(peak, hold))
	rmsDB := ampToDB(rms)
	peakCol := cLink
	if peakDB >= -1 {
		peakCol = cDanger
	} else if peakDB >= -6 {
		peakCol = cWarn
	}
	text(dc, channel, makeRect(r.Left+5, r.Top+2, 12, 14), theApp.fontTiny, cMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
	text(dc, "P "+dbText(peakDB), makeRect(r.Left+15, r.Top+2, rectW(r)-18, 15), theApp.fontTiny, peakCol, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
	text(dc, "R "+dbText(rmsDB), makeRect(r.Left+2, r.Top+18, rectW(r)-5, 16), theApp.fontTiny, cText, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
	if peak >= 1 {
		fillRound(dc, makeRect(r.Left+5, r.Top+23, 5, 5), 3, cDanger)
	}
}

func drawLevelLedBar(dc uintptr, r RECT, peak, rms, hold float32) {
	fillRound(dc, r, 5, cSurfaceDeep)
	strokeRound(dc, r, 5, cBorder, 1)
	inner := inflateRect(r, -4, -4)
	segments := 32
	gap := int32(2)
	segH := (rectH(inner) - int32(segments-1)*gap) / int32(segments)
	if segH < 3 {
		segH = 3
	}
	// The illuminated bar follows true digital peak in dBFS. RMS is drawn as
	// a separate marker, and peak hold is a white outline. This avoids the
	// previous arbitrary VU-like gain compensation.
	active := int(levelDBNorm(ampToDB(peak))*float32(segments) + 0.999)
	if active > segments {
		active = segments
	}
	rmsIdx := int(levelDBNorm(ampToDB(rms))*float32(segments) + 0.5)
	if rmsIdx < 0 {
		rmsIdx = 0
	}
	if rmsIdx >= segments {
		rmsIdx = segments - 1
	}
	holdIdx := int(levelDBNorm(ampToDB(hold))*float32(segments) + 0.5)
	if holdIdx < 0 {
		holdIdx = 0
	}
	if holdIdx >= segments {
		holdIdx = segments - 1
	}
	for i := 0; i < segments; i++ {
		idxFromBottom := segments - 1 - i
		top := inner.Top + int32(i)*(segH+gap)
		seg := RECT{inner.Left, top, inner.Right, top + segH}
		segDB := -60 + (float32(idxFromBottom)+0.5)*63/float32(segments)
		onCol := cVUGreenOn
		offCol := cVUGreenOff
		if segDB >= -12 {
			onCol = cVUYellowOn
			offCol = cVUYellowOff
		}
		if segDB >= -3 {
			onCol = cVURedOn
			offCol = cVURedOff
		}
		fillCol := offCol
		if idxFromBottom < active {
			fillCol = onCol
		}
		fillRound(dc, seg, 2, fillCol)
		if idxFromBottom < active {
			line(dc, seg.Left+2, seg.Top+1, seg.Right-2, seg.Top+1, cVUHighlight, 1)
		}
		if idxFromBottom == rmsIdx && rms > 0 {
			line(dc, seg.Left+2, seg.Bottom-1, seg.Right-2, seg.Bottom-1, cLink, 1)
		}
		if idxFromBottom == holdIdx && hold > 0 {
			strokeRound(dc, inflateRect(seg, 1, 1), 2, cText, 1)
		}
	}
}

func drawLevelScale(dc uintptr, r RECT) {
	for _, db := range []float32{3, 0, -3, -6, -12, -18, -24, -36, -48, -60} {
		y := r.Bottom - int32(levelDBNorm(db)*float32(rectH(r)))
		line(dc, r.Left, y, r.Left+5, y, cGridStrong, 1)
		line(dc, r.Right-5, y, r.Right, y, cGridStrong, 1)
		label := fmt.Sprintf("%.0f", db)
		if db > 0 {
			label = "+" + label
		}
		text(dc, label, makeRect(r.Left+3, y-7, rectW(r)-6, 14), theApp.fontTiny, cFaint, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	}
}

func levelDBNorm(db float32) float32 {
	if db <= -60 {
		return 0
	}
	if db >= 3 {
		return 1
	}
	return (db + 60) / 63
}

func (a *App) sectionTitle(dc uintptr, r RECT, asset, label string) {
	a.vector(dc, asset, asset, makeRect(r.Left+panelInset, r.Top, 20, sectionHeight), 19, cMuted)
	text(dc, label, makeRect(r.Left+42, r.Top, 140, sectionHeight), a.fontSection, cText, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
}

func (a *App) drawAnalyzerSelector(dc uintptr) {
	r := a.layout.AnalyzerViewBtn
	if bg := a.feedback(r, cPanel, false); bg != cPanel {
		fillRound(dc, r, controlRadius, bg)
	}
	if rectW(r) > 120 {
		a.vector(dc, "work_spectrum", "work_meter", makeRect(r.Left+2, r.Top, 20, rectH(r)), 19, cMuted)
		r.Left += 28
	}
	label := "Spectrum"
	if a.analyzerView != analyzerViewSpectrum {
		label = "Spectrogram"
	}
	font := a.fontSection
	if a.analyzerView != analyzerViewSpectrum {
		font = a.fontSmall
	}
	text(dc, label, makeRect(r.Left+2, r.Top, rectW(r)-15, rectH(r)), font, cText, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
	a.vector(dc, "work_down", "chevron_down", makeRect(r.Right-17, r.Top, 17, rectH(r)), 14, cMuted)
}
func (a *App) drawAnalyzerControl(dc uintptr, r RECT, label string, font uintptr) {
	a.drawAnalyzerToggle(dc, r, label, font, false)
}
func (a *App) drawAnalyzerToggle(dc uintptr, r RECT, label string, font uintptr, active bool) {
	col, bg := cMuted, a.toolFeedback(r, cCard, active)
	if a.over(r) {
		col = cText
	}
	if active {
		col = cActiveInk
	}
	fillRound(dc, r, controlRadius, bg)
	if a.themeMode == 1 && !active {
		strokeRound(dc, r, controlRadius, cBorder, 1)
	}
	text(dc, label, r, font, col, DT_CENTER|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
}

func stereoStatus(corr float32) (string, uint32) {
	switch {
	case corr < -0.2:
		return "PHASE RISK", cDanger
	case corr < 0.2:
		return "WIDE", cWarn
	case corr < 0.75:
		return "BALANCED", cLink
	default:
		return "MONO-LEAN", cMuted
	}
}

const (
	splitterHandleLength    int32 = 64
	splitterHandleThickness int32 = 11
)

func splitterHandleRect(splitter RECT, vertical bool) RECT {
	halfThickness := splitterHandleThickness / 2
	if vertical {
		axis := splitter.Left + rectW(splitter)/2
		length := splitterHandleLength
		if rectH(splitter) < length {
			length = rectH(splitter)
		}
		top := splitter.Top + (rectH(splitter)-length)/2
		return RECT{axis - halfThickness, top, axis + halfThickness + 1, top + length}
	}
	axis := splitter.Top + rectH(splitter)/2
	length := splitterHandleLength
	if rectW(splitter) < length {
		length = rectW(splitter)
	}
	left := splitter.Left + (rectW(splitter)-length)/2
	return RECT{left, axis - halfThickness, left + length, axis + halfThickness + 1}
}

func (a *App) drawSplitters(dc uintptr) {
	type splitInfo struct {
		r    RECT
		mode int
		hv   bool
	}
	items := []splitInfo{
		{a.layout.SplitPlaylist, dragSplitPlaylistMode, true},
		{a.layout.SplitRight, dragSplitRightMode, true},
		{a.layout.SplitPlaylistInfo, dragSplitPlaylistInfoMode, false},
		{a.layout.SplitWave, dragSplitWaveMode, false},
		{a.layout.SplitLoudnessSpectrum, dragSplitLoudnessMode, false},
		{a.layout.SplitMeterStereo, dragSplitStereoMode, false},
	}
	for _, item := range items {
		if rectW(item.r) <= 0 || rectH(item.r) <= 0 {
			continue
		}
		hovered := pointInRect(a.hover.X, a.hover.Y, inflateRect(item.r, 4, 4))
		active := a.dragMode == item.mode
		fill(dc, item.r, cBG)
		if !hovered && !active {
			continue
		}
		lineCol := cMuted
		if active {
			lineCol = cLink
		}
		if item.hv {
			x := item.r.Left + rectW(item.r)/2
			line(dc, x, item.r.Top, x, item.r.Bottom, lineCol, 1)
			asset := "split_handle_v_normal"
			if hovered {
				asset = "split_handle_v_hover"
			}
			if active {
				asset = "split_handle_v_active"
			}
			drawUIAsset(dc, a.uiImages, asset, splitterHandleRect(item.r, true))
		} else {
			y := item.r.Top + rectH(item.r)/2
			line(dc, item.r.Left, y, item.r.Right, y, lineCol, 1)
			asset := "split_handle_h_normal"
			if hovered {
				asset = "split_handle_h_hover"
			}
			if active {
				asset = "split_handle_h_active"
			}
			drawUIAsset(dc, a.uiImages, asset, splitterHandleRect(item.r, false))
		}
	}
}

func drawArcStroke(dc uintptr, cx, cy, radius, start, end float64, color uint32, width int32, segments int) {
	if segments < 1 {
		segments = 1
	}
	prevX := int32(cx + math.Cos(start)*radius)
	prevY := int32(cy + math.Sin(start)*radius)
	for i := 1; i <= segments; i++ {
		t := float64(i) / float64(segments)
		a := start + (end-start)*t
		x := int32(cx + math.Cos(a)*radius)
		y := int32(cy + math.Sin(a)*radius)
		line(dc, prevX, prevY, x, y, color, width)
		prevX, prevY = x, y
	}
}

func metricColor(v, threshold float32) uint32 {
	if v >= threshold {
		return cDanger
	}
	if v > threshold-3 {
		return cWarn
	}
	return cLink
}
func meterNormVU(vu float32) float32 {
	if vu <= -20 {
		return 0
	}
	if vu >= 3 {
		return 1
	}
	if vu < -10 {
		return (vu + 20) / 10 * .25
	}
	if vu < -3 {
		return .25 + (vu+10)/7*.38
	}
	return .63 + (vu+3)/6*.37
}

func drawDeviceButton(dc uintptr, assets map[string]*UIBitmap, r RECT, label string, font uintptr) {
	hovered := theApp != nil && pointInRect(theApp.hover.X, theApp.hover.Y, r)
	fillCol := cPanel
	border := cBorder
	chevron := "device_chevron"
	if hovered {
		fillCol = cCard
		border = cMuted
		chevron = "device_chevron_hover"
	}
	fillRound(dc, r, 6, fillCol)
	strokeRound(dc, r, 6, border, 1)
	text(dc, label, makeRect(r.Left+12, r.Top, rectW(r)-28, rectH(r)), font, cText, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	drawUIAsset(dc, assets, chevron, makeRect(r.Right-16, r.Top+(rectH(r)-6)/2, 10, 6))
}

func fill(dc uintptr, r RECT, color uint32) {
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), cachedBrush(color))
}

var setDCBrushColor = modGdi32.NewProc("SetDCBrushColor")

func fillRound(dc uintptr, r RECT, radius int32, color uint32) {
	// Animated fills share a stock DC_BRUSH, never cache intermediate GDI handles.
	b, _, _ := procGetStockObject.Call(18)
	oldColor, _, _ := setDCBrushColor.Call(dc, uintptr(color))
	nullPen, _, _ := procGetStockObject.Call(8)
	oldB := selectObject(dc, b)
	oldP := selectObject(dc, nullPen)
	procRoundRect.Call(dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right+1), uintptr(r.Bottom+1), uintptr(radius*2), uintptr(radius*2))
	selectObject(dc, oldP)
	selectObject(dc, oldB)
	setDCBrushColor.Call(dc, oldColor)
}
func strokeRound(dc uintptr, r RECT, radius int32, color uint32, width int32) {
	p := cachedPen(color, width)
	nullBrush, _, _ := procGetStockObject.Call(5)
	oldP := selectObject(dc, p)
	oldB := selectObject(dc, nullBrush)
	procRoundRect.Call(dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom), uintptr(radius*2), uintptr(radius*2))
	selectObject(dc, oldB)
	selectObject(dc, oldP)
}
func strokeEllipse(dc uintptr, r RECT, color uint32, width int32) {
	p := cachedPen(color, width)
	nullBrush, _, _ := procGetStockObject.Call(5)
	oldP := selectObject(dc, p)
	oldB := selectObject(dc, nullBrush)
	procEllipse.Call(dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
	selectObject(dc, oldB)
	selectObject(dc, oldP)
}
func line(dc uintptr, x1, y1, x2, y2 int32, color uint32, width int32) {
	p := cachedPen(color, width)
	old := selectObject(dc, p)
	moveTo(dc, x1, y1)
	procLineTo.Call(dc, uintptr(x2), uintptr(y2))
	selectObject(dc, old)
}
func moveTo(dc uintptr, x, y int32) { procMoveToEx.Call(dc, uintptr(x), uintptr(y), 0) }
func poly(dc uintptr, pts []POINT, color uint32) {
	if len(pts) < 3 {
		return
	}
	b := cachedBrush(color)
	nullPen, _, _ := procGetStockObject.Call(8)
	ob := selectObject(dc, b)
	op := selectObject(dc, nullPen)
	procPolygon.Call(dc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	selectObject(dc, op)
	selectObject(dc, ob)
}
func polyline(dc uintptr, pts []POINT, color uint32, width int32) {
	if len(pts) < 2 {
		return
	}
	p := cachedPen(color, width)
	old := selectObject(dc, p)
	procPolyline.Call(dc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	selectObject(dc, old)
}
func polylineRound(dc uintptr, pts []POINT, color uint32, width int32) {
	if len(pts) < 2 {
		return
	}
	if width <= 1 {
		polyline(dc, pts, color, width)
		return
	}
	p := cachedRoundPen(color, width)
	if p == 0 {
		polyline(dc, pts, color, width)
		return
	}
	old := selectObject(dc, p)
	procPolyline.Call(dc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	selectObject(dc, old)
}

func measureTextWidth(dc uintptr, s string, font uintptr) int32 {
	if s == "" {
		return 0
	}
	old := selectObject(dc, font)
	u := syscall.StringToUTF16(s)
	r := RECT{}
	procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&r)), uintptr(DT_SINGLELINE|DT_CALCRECT|DT_NOPREFIX))
	selectObject(dc, old)
	return rectW(r)
}

func text(dc uintptr, s string, r RECT, font uintptr, color uint32, flags uint32) {
	if s == "" {
		return
	}
	old := selectObject(dc, font)
	procSetBkMode.Call(dc, TRANSPARENT)
	procSetTextColor.Call(dc, uintptr(color))
	u := syscall.StringToUTF16(s)
	procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&r)), uintptr(flags|DT_NOPREFIX))
	selectObject(dc, old)
}
func newBrush(c uint32) uintptr { r, _, _ := procCreateSolidBrush.Call(uintptr(c)); return r }
func newPen(c uint32, w int32) uintptr {
	r, _, _ := procCreatePen.Call(PS_SOLID, uintptr(w), uintptr(c))
	return r
}

// Cached GDI objects. The UI palette is a small finite set of colors and pen
// widths, so caching pens/brushes for the whole frame lifetime turns hundreds
// of Create*/Delete* calls per frame into map lookups. All drawing happens on
// the window thread, so no locking is needed. The caches are flushed on theme
// change and on window destroy (see destroyGDICache call sites in app.go).
var (
	gdiPenCache   = map[uint64]uintptr{}
	gdiBrushCache = map[uint32]uintptr{}
)

func gdiPenKey(color uint32, width int32, geometric bool) uint64 {
	key := uint64(color)<<8 | uint64(uint8(width))
	if geometric {
		key |= 1 << 62
	}
	return key
}

func cachedPen(color uint32, width int32) uintptr {
	key := gdiPenKey(color, width, false)
	if p := gdiPenCache[key]; p != 0 {
		return p
	}
	p := newPen(color, width)
	if p != 0 {
		gdiPenCache[key] = p
	}
	return p
}

func cachedRoundPen(color uint32, width int32) uintptr {
	key := gdiPenKey(color, width, true)
	if p := gdiPenCache[key]; p != 0 {
		return p
	}
	lb := LOGBRUSH{LbStyle: BS_SOLID, LbColor: color}
	style := uintptr(PS_GEOMETRIC | PS_SOLID | PS_ENDCAP_ROUND | PS_JOIN_ROUND)
	p, _, _ := procExtCreatePen.Call(style, uintptr(width), uintptr(unsafe.Pointer(&lb)), 0, 0)
	if p != 0 {
		gdiPenCache[key] = p
	}
	return p
}

func cachedBrush(color uint32) uintptr {
	if b := gdiBrushCache[color]; b != 0 {
		return b
	}
	b := newBrush(color)
	if b != 0 {
		gdiBrushCache[color] = b
	}
	return b
}

func destroyGDICache() {
	for _, p := range gdiPenCache {
		deleteObject(p)
	}
	gdiPenCache = map[uint64]uintptr{}
	for _, b := range gdiBrushCache {
		deleteObject(b)
	}
	gdiBrushCache = map[uint32]uintptr{}
}
func selectObject(dc, obj uintptr) uintptr { r, _, _ := procSelectObject.Call(dc, obj); return r }
func deleteObject(obj uintptr) {
	if obj != 0 {
		procDeleteObject.Call(obj)
	}
}

func waveformLanes(plot RECT, channels int) []RECT {
	inner := RECT{plot.Left + 3, plot.Top + 3, plot.Right - 3, plot.Bottom - 3}
	if channels == 1 {
		return []RECT{inner}
	}
	gap := int32(10)
	half := (rectH(plot) - gap) / 2
	return []RECT{
		{plot.Left + 3, plot.Top + 3, plot.Right - 3, plot.Top + half - 1},
		{plot.Left + 3, plot.Top + half + gap + 1, plot.Right - 3, plot.Bottom - 3},
	}
}

const waveformColorSteps = 12

func quantizeWaveformBands(bands [waveformBandCount]float32) ([waveformBandCount]uint8, bool) {
	var result [waveformBandCount]uint8
	var fractions [waveformBandCount]float32
	bands, ok := dominantWaveformBands(bands)
	if !ok {
		return result, false
	}
	var total float32
	for _, value := range bands {
		if value > 0 {
			total += value
		}
	}
	if total < 0.0001 {
		return result, false
	}
	used := 0
	for i, value := range bands {
		if value < 0 {
			value = 0
		}
		scaled := value / total * waveformColorSteps
		whole := int(scaled)
		result[i] = uint8(whole)
		fractions[i] = scaled - float32(whole)
		used += whole
	}
	for used < waveformColorSteps {
		best := 0
		for i := 1; i < waveformBandCount; i++ {
			if fractions[i] > fractions[best] {
				best = i
			}
		}
		result[best]++
		fractions[best] = -1
		used++
	}
	return result, true
}

func waveformPenKey(counts [waveformBandCount]uint8, inactive bool) uint32 {
	var key uint32
	for _, count := range counts {
		key = key*(waveformColorSteps+1) + uint32(count)
	}
	if inactive {
		key |= 1 << 31
	}
	return key
}

func mixedWaveformColor(counts [waveformBandCount]uint8, inactive bool) uint32 {
	bases := [waveformBandCount][3]float64{
		{24, 116, 255}, // sub: blue
		{125, 52, 255}, // low: purple
		{255, 55, 63},  // mid: red
		{255, 205, 35}, // presence: yellow
		{31, 218, 96},  // high: green
	}
	var linear [3]float64
	total := 0.0
	for band, count := range counts {
		weight := float64(count)
		total += weight
		for component := 0; component < 3; component++ {
			linear[component] += srgbToLinear(bases[band][component]/255) * weight
		}
	}
	if total == 0 {
		return cWaveInactive
	}
	var color [3]float64
	for component := range color {
		color[component] = linearToSRGB(linear[component]/total) * 255
	}
	if inactive {
		luma := color[0]*0.2126 + color[1]*0.7152 + color[2]*0.0722
		brightness := 0.95
		if theApp != nil && theApp.themeMode == 1 {
			brightness = 0.72
		}
		for component := range color {
			color[component] = (luma + (color[component]-luma)*0.55) * brightness
			if theApp != nil && theApp.themeMode == 0 && luma < 145 {
				color[component] += (145 - luma) * .64
			}
		}
	}
	return rgb(byte(clampf64(color[0], 0, 255)+0.5), byte(clampf64(color[1], 0, 255)+0.5), byte(clampf64(color[2], 0, 255)+0.5))
}

func (a *App) waveformColorBrush(bands [waveformBandCount]float32, inactive bool) uintptr {
	counts, ok := quantizeWaveformBands(bands)
	if !ok {
		return 0
	}
	key := waveformPenKey(counts, inactive)
	if brush := a.waveBrushes[key]; brush != 0 {
		return brush
	}
	if a.waveBrushes == nil {
		a.waveBrushes = make(map[uint32]uintptr)
	}
	brush := newBrush(mixedWaveformColor(counts, inactive))
	a.waveBrushes[key] = brush
	return brush
}

func (a *App) destroyWaveBrushes() {
	for _, brush := range a.waveBrushes {
		deleteObject(brush)
	}
	a.waveBrushes = nil
}

func srgbToLinear(value float64) float64 {
	if value <= 0.04045 {
		return value / 12.92
	}
	return math.Pow((value+0.055)/1.055, 2.4)
}

func linearToSRGB(value float64) float64 {
	if value <= 0.0031308 {
		return value * 12.92
	}
	return 1.055*math.Pow(value, 1/2.4) - 0.055
}

func clampf64(value, low, high float64) float64 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
func formatFreqCompact(freq float64) string {
	if freq >= 1000 {
		if math.Abs(math.Mod(freq, 1000)) < 1 {
			return fmt.Sprintf("%dk", int(freq/1000))
		}
		return fmt.Sprintf("%.1fk", freq/1000)
	}
	return fmt.Sprintf("%d", int(freq+0.5))
}

func fitTrackName(dc uintptr, s string, width int32, font uintptr) string {
	if measureTextWidth(dc, s, font) <= width {
		return s
	}
	runes := []rune(s)
	tail := min(8, len(runes)/2)
	// Keep the full variation number before the extension whenever it fits.
	budget := width / 2
	if ext := filepath.Ext(s); len(ext) >= 2 && len(ext) <= 6 {
		end := len(runes) - len([]rune(ext))
		start := end
		for start > 0 && runes[start-1] >= '0' && runes[start-1] <= '9' {
			start--
		}
		if start < end {
			tail = max(tail, min(20, len(runes)-start))
			budget = width * 2 / 3
		}
	}
	for tail > 0 && measureTextWidth(dc, "…"+string(runes[len(runes)-tail:]), font) > budget {
		tail--
	}
	suffix := "…" + string(runes[len(runes)-tail:])
	prefix := sort.Search(len(runes)-tail+1, func(i int) bool { return measureTextWidth(dc, string(runes[:i])+suffix, font) > width })
	return string(runes[:max(0, prefix-1)]) + suffix
}
