package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

func clockLabel(seconds float64, precise bool) string {
	if seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		seconds = 0
	}
	ms := int64(math.Round(seconds * 1000))
	h, m, s := ms/3600000, ms/60000%60, ms/1000%60
	var label string
	if h > 0 {
		label = fmt.Sprintf("%d:%02d:%02d", h, m, s)
	} else {
		label = fmt.Sprintf("%02d:%02d", m, s)
	}
	if precise {
		label += fmt.Sprintf(".%03d", ms%1000)
	}
	return label
}
func formatTime(sec float64) string     { return clockLabel(sec, true) }
func axisTime(sec, span float64) string { return clockLabel(sec, span < 10) }
func spectrumCaptureDue(tick uint64, size int) bool {
	return tick%2 == 0 && (size < 8192 || tick%4 == 0)
}
func allowKeyRepeat(key uint32) bool {
	return key == VK_LEFT || key == VK_RIGHT || key == VK_UP || key == VK_DOWN
}

func (l Layout) progressHit() RECT { return inflateRect(l.Progress, 9, 10) }
func (l Layout) volumeHit() RECT   { return inflateRect(l.Volume, 8, 11) }
func (l Layout) noticeRect() RECT {
	return RECT{l.Wave.Left + 140, l.Wave.Top + 5, l.Wave.Right - 14, l.Wave.Top + 35}
}

func (a *App) presentStatus() {
	s, fail := a.getStatus()
	a.notice, a.noticeError = s, fail
	a.noticeUntil = time.Time{}
	if !fail && a.engineReady.Load() {
		a.noticeUntil = time.Now().Add(2600 * time.Millisecond)
	}
}
func (a *App) openNotice() {
	body := a.notice
	if a.noticeError && !a.engineReady.Load() {
		if messageBoxResult(a.hwnd, body+"\n\n"+tr("Retry audio initialization?"), appTitle, MB_YESNO|MB_ICONQUESTION) == IDYES {
			a.noticeError = false
			a.notice = "Preparing audio engine…"
			invalidate(a.hwnd)
			a.startEngineSetup()
		}
		return
	}
	flag := uint32(MB_ICONINFORMATION)
	if a.noticeError {
		flag = MB_ICONERROR
	}
	a.notice, a.noticeError = "", false
	invalidate(a.hwnd)
	messageBox(a.hwnd, body, appTitle, flag)
}
func (a *App) drawNotice(dc uintptr) {
	if a.notice == "" {
		return
	}
	r := a.layout.noticeRect()
	label := strings.ReplaceAll(strings.ReplaceAll(a.notice, "\r", " "), "\n", " ")
	col := cMuted
	if a.noticeError {
		col = cDanger
		action := "Details"
		if !a.engineReady.Load() {
			action = "Retry…"
			label = strings.TrimPrefix(label, "Audio engine failed to start: ")
		}
		button := makeRect(r.Right-68, r.Top+2, 68, rectH(r)-4)
		fillRound(dc, button, controlRadius, a.feedback(r, cCard, false))
		text(dc, action, button, a.fontSmall, cText, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		r.Right = button.Left - 8
	} else if bg := a.feedback(r, cPanel, false); bg != cPanel {
		fillRound(dc, r, controlRadius, bg)
	}
	text(dc, label, r, a.fontSmall, col, DT_RIGHT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
}

func (a *App) playlistMenuKey(key uint32) {
	n := len(a.playlists)
	end := n
	if a.activePlaylistID != defaultPlaylistID {
		end += 2
	}
	switch key {
	case VK_ESCAPE:
		a.playlistMenuOpen = false
		if v := a.layout.playlistControl(); rectW(v.r) > 0 {
			a.focusControl(v)
		}
	case VK_UP:
		a.menuIndex = max(0, a.menuIndex-1)
	case VK_DOWN:
		a.menuIndex = min(end, a.menuIndex+1)
	case VK_HOME:
		a.menuIndex = 0
	case VK_END:
		a.menuIndex = end
	case VK_RETURN, VK_SPACE:
		a.playlistMenuOpen = false
		switch a.menuIndex {
		case n:
			a.openFilesDialog()
		case n + 1:
			a.renameActivePlaylist()
		case n + 2:
			a.deleteActivePlaylist()
		default:
			if a.menuIndex >= 0 && a.menuIndex < n {
				a.switchActivePlaylist(a.playlists[a.menuIndex].ID)
			}
		}
	default:
		return
	}
	if a.menuIndex < n {
		visible := a.playlistDropdownGeometry().VisiblePlaylists
		a.playlistMenuScroll = min(a.menuIndex, max(a.playlistMenuScroll, a.menuIndex-visible+1))
		a.clampPlaylistMenuScroll(visible)
	}
	if a.hwnd != 0 {
		invalidate(a.hwnd)
	}
}

func scopeLabel(corr float32, valid, mono bool) (string, uint32) {
	if !valid {
		return "NO SIGNAL", cMuted
	}
	if mono {
		return "MONO", cMuted
	}
	label, color := stereoStatus(corr)
	return fmt.Sprintf("%+.2f   %s", corr, label), color
}
