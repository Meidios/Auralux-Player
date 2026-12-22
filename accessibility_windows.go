package main

import (
	"fmt"
	"strings"
	"unsafe"
)

// MSAA simple children follow the keyboard model. Keep names independent of
// availability so a disabled Play button is still identifiable by a reader.
const (
	accUnavailable = 1
	accFocused     = 4
	accChecked     = 0x10
	accFocusable   = 0x100000
	accMenuItem    = 0xc
	accClient      = 0xa
	accList        = 0x21
	accPush        = 0x2b
	accToggle      = 0x2c
	accMenuButton  = 0x39
)

type accessibleControl struct {
	controlRef
	name, description, value, shortcut string
	role, state                        int32
	menu                               int
}

func (a *App) accessibleControls() []accessibleControl {
	l := a.layout
	nodes := []accessibleControl{{controlRef: controlRef{r: l.Client}, name: "Auralux Player", role: accClient, state: accFocusable}}
	if a.playlistMenuOpen {
		g := a.playlistDropdownGeometry()
		add := func(i int, r RECT, name string, enabled bool) {
			n := accessibleControl{controlRef: controlRef{r, name}, name: name, role: accMenuItem, menu: i, state: accFocusable}
			if !enabled {
				n.state = accUnavailable
			} else if i == a.menuIndex {
				n.state |= accFocused
			}
			if i < len(a.playlists) && a.playlists[i].ID == a.activePlaylistID {
				n.state |= accChecked
			}
			nodes = append(nodes, n)
		}
		for i := 0; i < g.VisiblePlaylists; i++ {
			idx := i + a.playlistMenuScroll
			if idx < 0 || idx >= len(a.playlists) {
				continue
			}
			r := g.AddAudio
			r.Top = g.ListTop + int32(i)*playlistDropdownRowHeight
			r.Bottom = r.Top + playlistDropdownRowHeight
			add(idx, r, playlistDisplayName(a.playlists[idx]), true)
		}
		n := len(a.playlists)
		custom := a.activePlaylistID != defaultPlaylistID
		add(n, g.AddAudio, tr("添加音频…"), true)
		add(n+1, g.Rename, tr("重命名当前 Playlist…"), custom)
		add(n+2, g.Delete, tr("删除当前 Playlist…"), custom)
		return nodes
	}
	toggles := a.toggleStates()
	params := a.parameters()
	for _, v := range a.visibleControls() {
		name, key, _ := strings.Cut(v.hint, "   ")
		n := accessibleControl{controlRef: v, name: name, shortcut: key, role: accPush, state: accFocusable}
		if reason := a.disabledReason(v.r); reason != "" {
			n.description = reason
			n.state = accUnavailable
		} else if a.nav.focus != "" && a.nav.tip.r == v.r {
			n.state |= accFocused
		}
		if on, ok := toggles[v.r]; ok {
			n.role = accToggle
			if on {
				n.state |= accChecked
			}
		}
		for _, p := range params {
			if p.bounds == v.r {
				n.role = accMenuButton
				if p.selected >= 0 && p.selected < len(p.choices) {
					n.value = p.choices[p.selected]
				}
				break
			}
		}
		switch v.r {
		case l.PlaylistSelector, l.InputBtn, l.DeviceBtn:
			n.role = accMenuButton
			if p := a.activePlaylist(); v.r == l.PlaylistSelector && p != nil {
				n.value = playlistDisplayName(*p)
			}
		case l.PlayBtn:
			n.name = "Play"
			if a.frame.playing {
				n.name = "Pause"
			}
		case l.Speaker:
			n.role = accToggle
			n.value = fmt.Sprintf("%.0f%%", 100*a.engine.Volume())
			if a.engine.Volume() <= .001 {
				n.state |= accChecked
			}
		case l.noticeRect():
			n.description = a.notice
		}
		if v.hint == playlistFocus {
			n.role = accList
			if p := a.activePlaylist(); p != nil && p.Selected >= 0 && p.Selected < len(p.Tracks) {
				track := p.Tracks[p.Selected]
				n.value = fmt.Sprintf("%d / %d · %s", p.Selected+1, len(p.Tracks), track.Name)
				if a.trackOffline(track) {
					n.value += " · Offline"
				}
			}
		}
		nodes = append(nodes, n)
	}
	return nodes
}

func (a *App) accessibleFocus(nodes []accessibleControl) int {
	for id, n := range nodes {
		if n.state&accFocused != 0 {
			return id
		}
	}
	return 0
}

var notifyWinEvent = modUser32.NewProc("NotifyWinEvent")
var isWinEventHookInstalled = modUser32.NewProc("IsWinEventHookInstalled")

func (a *App) announceFocus() {
	const eventFocus = 0x8005
	if a.hwnd == 0 {
		return
	}
	if ok, _, _ := isWinEventHookInstalled.Call(eventFocus); ok == 0 {
		return
	}
	if focus, _, _ := getFocusWindow.Call(); focus != a.hwnd {
		return
	}
	id := a.accessibleFocus(a.accessibleControls())
	notifyWinEvent.Call(eventFocus, a.hwnd, objClient, uintptr(id))
}

func (a *App) accessibleBounds(n accessibleControl) RECT {
	var pt POINT
	procClientToScreen.Call(a.hwnd, uintptr(unsafe.Pointer(&pt)))
	r := a.logicalToPhysicalRect(n.r)
	return RECT{r.Left + pt.X, r.Top + pt.Y, r.Right + pt.X, r.Bottom + pt.Y}
}
