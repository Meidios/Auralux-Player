package main

import "fmt"

// Keep the source stable while the pointer crosses rows on its way to a DAW.
// Only mouse-up in the list can commit a new order.
type playlistGesture struct {
	id, path          string
	start             POINT
	source, slot      int
	moved, deferClick bool
}

func (a *App) mousePoint(lp uintptr) (int32, int32) {
	// Captured mouse coordinates may be negative, including on a left-hand monitor.
	signed := func(n int16) int32 {
		v := int32(n)
		if v < 0 {
			return -max(1, unscaleDPI(-v, a.currentDPI()))
		}
		return unscaleDPI(v, a.currentDPI())
	}
	return signed(int16(lp)), signed(int16(lp >> 16))
}

func (a *App) beginPlaylistGesture(p *Playlist, idx int, x, y int32, ctrl, shift bool) {
	deferClick := !ctrl && !shift && a.playlistSel.activeFor(p.ID) && a.playlistSel.containsRow(p.ID, idx)
	if !deferClick {
		a.applyPlaylistRowClick(p, idx, ctrl, shift)
	}
	a.rowDrag = playlistGesture{id: p.ID, path: p.Tracks[idx].Path, source: idx, start: POINT{x, y}, slot: -1, deferClick: deferClick}
	a.dragMode = dragPlaylistTrackMode
}

func (g playlistGesture) matches(p *Playlist) bool {
	return p != nil && p.ID == g.id && g.source >= 0 && g.source < len(p.Tracks) && p.Tracks[g.source].Path == g.path
}

func (a *App) cancelPlaylistGesture() {
	if a.dragMode != dragPlaylistTrackMode {
		return
	}
	a.dragMode = 0
	a.rowDrag = playlistGesture{}
	if a.hwnd != 0 {
		procReleaseCapture.Call()
		invalidate(a.hwnd)
	}
}

func (a *App) playlistSlot(x, y int32) int {
	p := a.activePlaylist()
	top, bottom := a.playlistListBounds()
	if !a.rowDrag.matches(p) || a.playlistMultiSelectActive() || !pointInRect(x, y, a.layout.Playlist) || y < top || y >= bottom || a.playlistScrollbarHit(x, y) {
		return -1
	}
	slot := min(len(p.Tracks), p.Scroll+min(a.playlistVisibleRows(), int((y-top+playlistRowHeight/2)/playlistRowHeight)))
	if slot == a.rowDrag.source || slot == a.rowDrag.source+1 {
		return -1
	}
	return slot
}

func (a *App) updatePlaylistGesture(x, y int32) {
	g := &a.rowDrag
	p := a.activePlaylist()
	if !g.matches(p) || (a.playlistMultiSelectActive() && !a.playlistSel.containsRow(p.ID, g.source)) || (!a.playlistMultiSelectActive() && g.source != p.Selected) {
		a.cancelPlaylistGesture()
		return
	}
	if !g.moved && absInt(int(x-g.start.X)) < 4 && absInt(int(y-g.start.Y)) < 4 {
		return
	}
	g.moved = true
	if !pointInRect(x, y, a.layout.Client) {
		a.exportPlaylistGesture()
		return
	}
	top, bottom := a.playlistListBounds()
	if pointInRect(x, y, a.layout.Playlist) && !a.playlistMultiSelectActive() {
		if y >= top && y < top+14 {
			p.Scroll = max(0, p.Scroll-1)
		}
		if y < bottom && y >= bottom-14 {
			p.Scroll = min(a.playlistMaxScroll(), p.Scroll+1)
		}
	}
	g.slot = a.playlistSlot(x, y)
	if a.hwnd != 0 {
		a.invalidateDynamic(dirtyPlaylist, a.layout.Playlist)
	}
}

func (a *App) finishPlaylistGesture(x, y int32) bool {
	g, p := a.rowDrag, a.activePlaylist()
	slot := a.playlistSlot(x, y)
	a.rowDrag = playlistGesture{}
	if !g.matches(p) {
		return false
	}
	if !g.moved {
		if g.deferClick && a.playlistIndexAt(x, y) == g.source {
			a.applyPlaylistRowClick(p, g.source, false, false)
		}
		return false
	}
	if slot < 0 || slot != g.slot {
		return false
	}
	if slot > g.source {
		slot--
	}
	a.moveTrack(g.source, slot)
	return true
}

func (a *App) exportPlaylistGesture() {
	paths := a.selectedTrackPaths()
	a.cancelPlaylistGesture()
	if len(paths) == 0 || a.dragOutActive {
		return
	}
	if !a.oleReady {
		a.setStatus("File drag and drop is unavailable.", true)
		return
	}
	a.dragOutActive = true
	effect := doDragDropFiles(paths)
	a.dragOutActive = false
	a.clearMouseHover()
	if effect&DROPEFFECT_COPY != 0 {
		a.setStatus(fmt.Sprintf("Dragged out %d files.", len(paths)), false)
	} else {
		a.setStatus("No files dropped.", false)
	}
	invalidate(a.hwnd)
}
