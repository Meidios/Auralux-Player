package main

import "fmt"

type transportButton struct {
	bounds RECT
	icon   string
	active bool
}

func (a *App) transportButtons() [6]transportButton {
	l := a.layout
	play, loop, mode := "play", "loop", "playmode_single"
	if a.frame.playing {
		play = "pause"
	}
	if a.loop {
		loop = "loop_on"
	}
	if a.continuousPlay {
		mode = "playmode_continuous"
	}
	return [6]transportButton{
		{l.PrevBtn, "prev", false}, {l.PlayBtn, play, true}, {l.NextBtn, "next", false}, {l.StopBtn, "stop", false},
		{l.LoopBtn, loop, a.loop}, {l.PlayModeBtn, mode, a.continuousPlay},
	}
}
func (a *App) drawControls(dc uintptr) {
	l, f := a.layout, a.frame
	r := l.Controls
	pos := 0.0
	if f.duration > 0 {
		pos = max(0, min(1, f.position/f.duration))
	}
	v := max(float32(0), min(1, f.volume))
	buttons := a.transportButtons()
	hit := func(r RECT) bool { return pointInRect(a.hover.X, a.hover.Y, r) }
	a.paintPanel(dc, r, func(p panelPainter) {
		p.solid(r, cHeader, 0)
		slider := func(track RECT, ratio float64, active bool) {
			p.solid(track, cBorder, 2)
			end := track.Left + int32(float64(rectW(track))*ratio)
			if end > track.Left {
				p.solid(RECT{track.Left, track.Top, end, track.Bottom}, cAction, 2)
			}
			rad := int32(6)
			if active {
				rad = 7
			}
			p.solid(makeRect(end-rad, (track.Top+track.Bottom)/2-rad, 2*rad, 2*rad), cText, rad)
		}
		if f.duration > 0 {
			slider(l.Progress, pos, hit(l.progressHit()) || a.dragMode == dragSeekMode)
		} else {
			p.solid(l.Progress, cGridStrong, 2)
		}
		slider(l.Volume, float64(v), hit(l.volumeHit()) || a.dragMode == dragVolumeMode)
		width := l.PrevBtn.Left - r.Left - 16
		size := 20
		if width < 110 || f.duration >= 3600 {
			size = 15
		}
		if width < 110 && f.duration >= 3600 {
			size = 13
		}
		p.readout(makeRect(r.Left+16, r.Top+25, width, 26), formatTime(f.position), cText, size, 600, alignLeft)
		p.readout(makeRect(r.Left+16, r.Top+50, width, 19), formatTime(f.duration), cMuted, 13, 400, alignLeft)
		p.solid(makeRect(l.StopBtn.Right+5, l.StopBtn.Top+7, 1, 20), cEdge, 0)
		if f.duration > 0 && (hit(l.progressHit()) || a.dragMode == dragSeekMode && !a.dragSeekTrack && !a.dragSeekWave) {
			x := min(l.Progress.Right, max(l.Progress.Left, a.hover.X))
			label := formatTime(f.duration * float64(x-l.Progress.Left) / float64(max(int32(1), rectW(l.Progress))))
			// Keep pointer and control targets clear even at the ends.
			bubble := makeRect(max(l.Progress.Left, min(l.Progress.Right-96, x-48)), r.Top, 96, 24)
			p.solid(bubble, cHover, 5)
			p.label(bubble, label, cLink, 13, 600, alignCenter)
		}
		p.label(makeRect(l.Volume.Right+9, l.Volume.Top-10, 42, 24), fmt.Sprintf("%.0f%%", v*100), cMuted, 13, 500, alignRight)
		for _, b := range buttons {
			if a.disabledReason(b.bounds) != "" {
				if b.bounds == l.PlayBtn {
					p.solid(inflateRect(b.bounds, -2, -2), cHover, 20)
				}
				continue
			}
			if b.bounds == l.PlayBtn {
				p.solid(inflateRect(b.bounds, -2, -2), a.feedback(b.bounds, cAction, false), 20)
			} else if bg := a.toolFeedback(b.bounds, cHeader, b.active); bg != cHeader {
				p.solid(b.bounds, bg, controlRadius)
			}
		}
		if bg := a.feedback(l.Speaker, cHeader, false); bg != cHeader {
			p.solid(l.Speaker, bg, controlRadius)
		}
	})
	for _, b := range buttons {
		col := cMuted
		if hit(b.bounds) {
			col = cText
		}
		if b.active {
			col = cActiveInk
		}
		if b.bounds == l.PlayBtn {
			col = cOnAction
		}
		if a.disabledReason(b.bounds) != "" {
			col = cDisabled
		}
		fallback := b.icon + "_normal"
		if b.icon == "loop_on" {
			fallback = b.icon
		}
		a.vector(dc, b.icon, fallback, b.bounds, 24, col)
	}
	speaker := "speaker_high"
	switch {
	case v <= .001:
		speaker = "speaker_mute"
	case v < .34:
		speaker = "speaker_low"
	case v < .7:
		speaker = "speaker_mid"
	}
	a.vector(dc, speaker, speaker, l.Speaker, 24, cMuted)
}
