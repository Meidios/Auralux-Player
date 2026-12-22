package main

import (
	"time"
	"unsafe"
)

const (
	hoverTime   = 100 * time.Millisecond
	pressTime   = 55 * time.Millisecond
	releaseTime = 80 * time.Millisecond
	switchTime  = 135 * time.Millisecond
	menuTime    = 130 * time.Millisecond
	panelTime   = 180 * time.Millisecond
	hintDelay   = 400 * time.Millisecond
)

func clientAnimationsEnabled() bool {
	const spiGetClientAreaAnimation = 0x1042
	var enabled int32
	ok, _, _ := procSystemParametersInfoW.Call(spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&enabled)), 0)
	return ok != 0 && enabled != 0
}

// A transition is evaluated from elapsed time, never from the number of
// rendered frames. Retargeting starts at the currently visible value.
type transition struct {
	start    time.Time
	duration time.Duration
	from, to float64
}

func (t transition) running(now time.Time) bool {
	return t.duration > 0 && now.Sub(t.start) < t.duration
}
func (t transition) value(now time.Time) float64 {
	if !t.running(now) {
		return t.to
	}
	left := 1 - max(0, float64(now.Sub(t.start))/float64(t.duration))
	return t.to + (t.from-t.to)*left*left*left
}
func (t *transition) target(now time.Time, d time.Duration, from, to float64) {
	if t.running(now) {
		from = t.value(now)
	}
	*t = transition{now, d, from, to}
}

type buttonMotion struct{ hover, press, selected transition }
type workspaceMotion struct {
	enabled   bool
	now       time.Time
	hot, down RECT
	hintGroup RECT
	hintUntil time.Time
	buttons   map[RECT]*buttonMotion
	overlay   panelTransition
}

func (m *workspaceMotion) reset(enabled bool) {
	m.overlay.close()
	*m = workspaceMotion{enabled: enabled}
}
func (m *workspaceMotion) button(r RECT) *buttonMotion {
	if m.buttons == nil {
		m.buttons = make(map[RECT]*buttonMotion)
	}
	if m.buttons[r] == nil {
		m.buttons[r] = &buttonMotion{}
	}
	return m.buttons[r]
}
func (m *workspaceMotion) hover(r RECT, now time.Time) {
	if m.hot == r {
		return
	}
	if m.enabled {
		if m.hot != (RECT{}) {
			m.button(m.hot).hover.target(now, releaseTime, 1, 0)
		}
		if r != (RECT{}) {
			m.button(r).hover.target(now, hoverTime, 0, 1)
		}
	}
	m.hot = r
	m.now = now
}
func (m *workspaceMotion) press(r RECT, now time.Time) {
	m.hover(r, now)
	m.down = r
	if m.enabled && r != (RECT{}) {
		m.button(r).press.target(now, pressTime, .55, 1)
	}
	m.now = now
}
func (m *workspaceMotion) release(now time.Time) {
	if m.down == (RECT{}) {
		return
	}
	if m.enabled {
		m.button(m.down).press.target(now, releaseTime, 1, 0)
	}
	m.down = RECT{}
	m.now = now
}

func (a *App) releaseFeedback() {
	r := a.motion.down
	if r == (RECT{}) {
		return
	}
	a.motion.release(time.Now())
	a.invalidateButton(r)
	a.wakeFrames()
}

func (a *App) disabledReason(r RECT) string {
	l := a.layout
	if rectW(r) <= 0 || rectH(r) <= 0 {
		return ""
	}
	switch r {
	case l.InputBtn, l.DeviceBtn, l.PlayBtn, l.StopBtn, l.PrevBtn, l.NextBtn:
		if !a.engineReady.Load() {
			if a.noticeError {
				return "Audio unavailable · Open error details to retry"
			}
			return "Preparing audio engine"
		}
		if r == l.InputBtn || r == l.DeviceBtn {
			return ""
		}
		if r == l.StopBtn && a.current < 0 {
			return "No track loaded"
		}
		p := a.activePlaylist()
		if a.current < 0 && (p == nil || len(p.Tracks) == 0) {
			return "Add audio to start playback"
		}
	}
	return ""
}

func (a *App) hoverButton() RECT {
	if a.playlistMenuOpen || a.dragMode != 0 || activePopup != nil {
		return RECT{}
	}
	if !a.libraryHidden && a.over(a.emptyAddRect()) {
		if p := a.activePlaylist(); p != nil && len(p.Tracks) == 0 {
			return a.emptyAddRect()
		}
	}
	for _, c := range a.controls() {
		if c.hint != playlistFocus && a.over(c.r) {
			return c.r
		}
	}
	return RECT{}
}

// Only sustained states need an additional fade. Playback commands, seek,
// meter updates and keyboard navigation never wait for a transition.
func (a *App) toggleStates() map[RECT]bool {
	l := a.layout
	states := map[RECT]bool{l.LoopBtn: a.loop, l.PlayModeBtn: a.continuousPlay,
		l.LibraryBtn:         !a.libraryHidden,
		l.StereoNormalizeBtn: a.stereoNormalize}
	if a.analyzerView == analyzerViewSpectrum {
		states[l.SpectrumHoldBtn] = a.spectrumMode == spectrumModeHold
		states[l.SpectrumFreezeBtn] = a.spectrumMode == spectrumModeFreeze
	} else if a.analyzerView == analyzerViewLiveSpectrogram {
		states[l.SpectrogramFreezeBtn] = a.liveSpectrogram.frozen
	}
	for i, r := range []RECT{l.Loudness5Btn, l.Loudness15Btn, l.Loudness30Btn, l.Loudness60Btn, l.LoudnessFullBtn} {
		states[r] = a.loudnessWindow == i
	}
	return states
}

// Windows replaces the second press in a rapid pair with WM_LBUTTONDBLCLK.
// Only repeat reversible controls. Preserve row playback and divider resets.
func (a *App) repeatToggle(x, y int32) bool {
	if pointInRect(x, y, a.layout.PlaylistSelector) {
		return true
	}
	if a.playlistMenuOpen {
		return false
	}
	for r := range a.toggleStates() {
		if pointInRect(x, y, r) {
			return true
		}
	}
	return false
}

func (a *App) pointerDown(x, y int32) {
	m := &a.motion
	now := time.Now()
	a.hover = POINT{x, y}
	// Keep a reversing panel available until its last visible frame is captured.
	l := a.layout
	if m.overlay.dc != 0 && !(a.over(l.LibraryBtn) || a.over(l.PlaylistSelector)) {
		m.overlay.close()
		if a.hwnd != 0 {
			invalidate(a.hwnd)
		}
	}
	r := a.hoverButton()
	m.press(r, now)
	wasOpen := a.playlistMenuOpen
	old := a.layout
	var before map[RECT]bool
	if m.enabled && r != (RECT{}) {
		before = a.toggleStates()
	}
	a.onMouseDown(x, y)
	if !m.enabled || a.minimized {
		return
	}
	now = time.Now()
	m.now = now
	if _, ok := before[r]; ok && r != old.LibraryBtn {
		after := a.toggleStates()
		for box, on := range before {
			if next, ok := after[box]; ok && next != on && rectW(box) > 0 {
				m.button(box).selected.target(now, switchTime, unit(on), unit(next))
			}
		}
	}
	switch {
	case old.Center != a.layout.Center && r == old.LibraryBtn:
		panel := old
		if !a.libraryHidden {
			panel = a.layout
		}
		area := RECT{0, panel.Header.Bottom, panel.Playlist.Right, panel.Client.Bottom}
		a.startPanelTransition(area, -1, !a.libraryHidden, panelTime, now)
	case wasOpen != a.playlistMenuOpen && old.Playlist == a.layout.Playlist:
		area := inflateRect(a.playlistDropdownGeometry().Rect, 5, 5)
		a.startPanelTransition(area, 0, a.playlistMenuOpen, menuTime, now)
	}
}

func unit(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

// Quantize the interpolation to avoid caching a new native brush for every
// sub-millisecond timestamp. SVGs only use semantic endpoint colors.
func tone(a, b uint32, t float64) uint32 {
	if a == b || t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	n := uint32(t*8 + .5)
	channel := func(shift uint) byte { return byte((((a>>shift)&255)*(8-n) + ((b>>shift)&255)*n + 4) / 8) }
	return rgb(channel(0), channel(8), channel(16))
}

func (a *App) feedback(r RECT, base uint32, selected bool) uint32 {
	m := &a.motion
	primary := base == cAction
	hot, press, level := unit(a.over(r) && !a.playlistMenuOpen), unit(m.down == r), unit(selected)
	if b := m.buttons[r]; b != nil {
		if b.hover.duration > 0 {
			hot = b.hover.value(m.now)
		}
		if b.press.duration > 0 {
			press = b.press.value(m.now)
		}
		if b.selected.duration > 0 && b.selected.to == level {
			level = b.selected.value(m.now)
		}
	}
	if primary {
		return tone(tone(base, cActionHover, hot), cActionPressed, press)
	}
	col := tone(base, cHover, hot)
	if level > 0 {
		col = tone(col, tone(selectionOn(base), selectionOn(cHover), hot), level)
	}
	return tone(col, cPressed, press)
}

// Persistently enabled tools use the accent button palette in light mode.
// List rows and open selectors keep the separate selection treatment.
func (a *App) toolFeedback(r RECT, base uint32, active bool) uint32 {
	if a.themeMode == 1 && active {
		return a.feedback(r, cAction, false)
	}
	return a.feedback(r, base, active)
}

func (a *App) invalidateButton(r RECT) {
	if a.hwnd == 0 {
		return
	}
	l := a.layout
	for _, part := range []struct {
		bounds RECT
		mask   uint32
	}{
		{l.Header, dirtyHeader}, {l.Routing, dirtyRouting}, {l.Controls, dirtyControls}, {l.Wave, dirtyWave}, {l.Playlist, dirtyPlaylist},
		{l.FileInfo, dirtyInfo}, {l.Spectrum, dirtySpectrum}, {l.Stereo, dirtyStereo},
		{l.Loudness, dirtyLoudness}, {l.Meter, dirtyMeter},
	} {
		if pointInRect(r.Left, r.Top, part.bounds) {
			a.invalidateDynamic(part.mask, inflateRect(r, 2, 2))
			return
		}
	}
}

func (a *App) advanceMotion(now time.Time) bool {
	m := &a.motion
	m.now = now
	for r, b := range m.buttons {
		a.invalidateButton(r)
		if !b.hover.running(now) && !b.press.running(now) && !b.selected.running(now) {
			delete(m.buttons, r)
		}
	}
	if m.overlay.dc != 0 {
		if a.hwnd != 0 {
			a.invalidateDynamic(dirtyOverlay, m.overlay.bounds)
		}
		if !m.overlay.fade.running(now) {
			m.overlay.close()
		}
	}
	return len(m.buttons) > 0 || m.overlay.dc != 0
}
