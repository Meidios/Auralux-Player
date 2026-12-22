package main

import "time"

func (a *App) updateMeterDisplay() {
	// Keep every attack until the next card refresh, even if the faster
	// level bars have already begun to decay.
	peak := ampToDB(max(a.pendingSamplePeak, a.peakL, a.peakR))
	a.pendingSamplePeak = 0
	a.displayWindow = a.measuredWindow
	if !a.meterDisplayInit {
		a.meterDisplayPeak = peak
		a.meterDisplayTruePeak = a.truePeak
		a.meterDisplayM = a.lufsM
		a.meterDisplayS = a.lufsS
		a.meterDisplayI = a.lufsI
		a.meterDisplayLRA = a.lra
		a.meterDisplayInit = true
		return
	}
	// Immediate attack, with the existing release for falling levels.
	if peak >= a.meterDisplayPeak {
		a.meterDisplayPeak = peak
	} else {
		a.meterDisplayPeak += (peak - a.meterDisplayPeak) * .18
	}
	// True peak is already a held maximum. A final transient has no next frame.
	a.meterDisplayTruePeak = a.truePeak
	a.meterDisplayM = a.lufsM
	a.meterDisplayS = a.lufsS
	a.meterDisplayI = a.lufsI
	a.meterDisplayLRA = a.lra
}

func (a *App) applyLoudness(v loudnessReading) {
	m, st, i, lra, tp := v.m, v.s, v.i, v.lra, v.tp
	a.measuredWindow = v.window
	a.lufsM = safeMeter(m)
	a.lufsS = safeMeter(st)
	a.lufsI = safeMeter(i)
	// Match the meter cards even when the integrated window first becomes
	// valid. Interpolating from the silence floor reports a fictitious level.
	a.loudnessLabelInit = a.lufsM > -100 || a.lufsS > -100 || a.lufsI > -100
	a.lra = lra
	if !(a.lra >= 0 && a.lra <= 100) {
		a.measuredWindow.validLRA = false
		a.lra = 0
	}
	a.truePeak = safeMeter(tp)
}

func loudnessMeterRefreshDue(previous, tick uint64, wasActive, active bool) bool {
	return (active && crossedSlot(previous, tick, 6)) || (wasActive && !active)
}

func (a *App) onTick(renderTick uint64) {
	if !a.nav.due.IsZero() && !time.Now().Before(a.nav.due) {
		a.nav.shown = true
		a.nav.due = time.Time{}
		invalidate(a.hwnd)
	}
	if !a.noticeUntil.IsZero() && !time.Now().Before(a.noticeUntil) {
		if a.nav.tip.r == a.layout.noticeRect() {
			a.clearNavigation()
		}
		a.notice = ""
		a.noticeUntil = time.Time{}
		a.invalidateDynamic(dirtyWave, a.layout.Wave)
	}
	previous := a.tickCount
	a.tickCount = renderTick
	due := func(period uint64) bool { return crossedSlot(previous, renderTick, period) }
	if a.analyzerView == analyzerViewTrackSpectrogram && due(12) {
		a.spectrogramMu.RLock()
		loading := a.spectrogramLoading
		a.spectrogramMu.RUnlock()
		if loading {
			a.invalidateDynamic(dirtySpectrum, a.layout.Spectrum)
		}
	}
	if !a.volumeSaveAt.IsZero() && !time.Now().Before(a.volumeSaveAt) {
		a.volumeSaveAt = time.Time{}
		a.saveLayoutConfig()
	}
	if !a.engineReady.Load() {
		return
	}

	if due(60) || a.engine.asioSession.Load()&1 != 0 {
		if outputLost, inputLost := a.engine.checkDevices(); outputLost || inputLost {
			if outputLost && a.engine.OutputMode() == OUTPUT_ASIO {
				a.deviceName = "ASIO offline"
			}
			if inputLost {
				a.inputBackend, a.inputDeviceName = INPUT_NONE, "NONE"
				a.resetLiveAnalysisView()
			}
			switch {
			case outputLost && inputLost:
				a.setStatus("Audio disconnected. Choose OUT and IN to reconnect.", true)
			case outputLost:
				a.setStatus(errOutputInterrupted.Error(), true)
			case inputLost:
				a.setStatus("Input disconnected. Analyzing player output. Choose IN to reconnect.", true)
			}
			a.invalidateDynamic(dirtyRouting, a.layout.Routing)
		}
	}
	playing := a.engine.IsPlaying()
	inputActive := a.engine.InputActive()
	analysisActive := playing || inputActive
	analysisStateChanged := a.wasAnalysisActive != analysisActive
	loudnessMeterRefresh := loudnessMeterRefreshDue(previous, renderTick, a.wasAnalysisActive, analysisActive)
	stereoComposed := false
	stereoFading := false
	stereoFadeFinished := false
	pL, pR, rL, rR, clips := a.engine.MeterSnapshot()
	a.pendingSamplePeak = max(a.pendingSamplePeak, pL, pR)
	// Playback may start and finish entirely between two UI ticks. The
	// worker never went active in that case, so collect the DSP result once.
	finishedBetweenTicks := !analysisActive && !a.wasAnalysisActive &&
		(a.pendingSamplePeak > 0 || (!a.meterDisplayInit && a.engine.samplesSeen.Load() > 0))
	a.peakL = maxf(pL, a.peakL*0.9592)
	a.peakR = maxf(pR, a.peakR*0.9592)
	// Fast attack / slower release makes the meter catch a one-shot immediately
	// without making the readout twitchy on the way back down.
	if rL > a.rmsL {
		a.rmsL += (rL - a.rmsL) * 0.384
	} else {
		a.rmsL += (rL - a.rmsL) * 0.046
	}
	if rR > a.rmsR {
		a.rmsR += (rR - a.rmsR) * 0.384
	} else {
		a.rmsR += (rR - a.rmsR) * 0.046
	}
	if a.clips != clips {
		a.clips = clips
		if !a.minimized {
			a.invalidateDynamic(dirtyMeter, a.layout.Meter)
		}
	}

	measured := a.consumeAnalysis(a.analysisSettings(analysisActive, inputActive))
	// A clip can stop before the next 20 Hz background poll. Read its
	// final value once, even if the pending visual queue was invalidated.
	if (analysisStateChanged && !analysisActive) || finishedBetweenTicks {
		loudnessMeterRefresh = true
		a.applyLoudness(readLoudness(a.engine))
	}
	if measured && !a.meterDisplayInit {
		loudnessMeterRefresh = true
	}
	a.loudnessRenderElapsed = a.historyClock.step(time.Now(), analysisActive)
	if a.historyClock.pending != 0 {
		a.loudnessLoopMarkers = a.historyClock.markers(a.loudnessLoopMarkers, a.engine.DurationSeconds(), a.engine.PositionSeconds())
	}
	if analysisActive && due(12) {
		a.appendLoudnessSample()
	}
	if loudnessMeterRefresh {
		a.updateMeterDisplay()
	}

	if !analysisActive {
		a.peakL, a.peakR = 0, 0
		a.rmsL, a.rmsR = 0, 0
		a.vuHoldL, a.vuHoldR = 0, 0
		a.vuHoldAgeL, a.vuHoldAgeR = 0, 0
		a.stereoPointCount = 0
		a.stereoNormalizeGain = 1
		if a.wasAnalysisActive {
			a.stereoLineFadeUntil = stereoStyleFadeUntil(renderTick, a.stereoStyle)
		}
		if stereoLineFadeRunning(renderTick, a.stereoLineFadeUntil) {
			stereoFading = true
			_, width, height, valid := stereoLineGeometry(a.layout.Stereo, a.currentDPI())
			if valid && !a.minimized {
				_, stereoComposed = a.stereoPhosphor.advanceStyle(nil, a.stereoSequence, renderTick, a.stereoMode, a.stereoStyle, width, height)
			}
		} else {
			stereoFadeFinished = a.stereoLineFadeUntil != 0
			a.stereoLineFadeUntil = 0
			if stereoFadeFinished {
				a.stereoPhosphor.reset()
			}
		}
		a.correlation = 0
		a.correlationDisplay = 0
		a.correlationValid = false
		if analysisStateChanged && a.spectrumMode == spectrumModeNormal {
			a.resetSpectrumState()
		}
	} else {
		updateVUHold(&a.vuHoldL, &a.vuHoldAgeL, maxf(pL, a.peakL))
		updateVUHold(&a.vuHoldR, &a.vuHoldAgeR, maxf(pR, a.peakR))
		a.stereoLineFadeUntil = 0
		// The worker snapshots the latest scope independently of WM_PAINT.
		_, width, height, valid := stereoLineGeometry(a.layout.Stereo, a.currentDPI())
		if valid && !a.minimized {
			// LINE ages the trace using the real collection cadence:
			// stereo points are taken every second audio frame (frameStep 2).
			a.stereoPhosphor.setLinePointRate(float32(a.scopeRate) * 0.5)
			_, stereoComposed = a.stereoPhosphor.advanceStyle(a.stereoPoints[:a.stereoPointCount], a.stereoSequence, renderTick, a.stereoMode, a.stereoStyle, width, height)
		}
	}

	if playing {
		a.manualStop = false
	}
	stateChanged := a.wasPlaying != playing || finishedBetweenTicks
	// Pause/resume at the same transport position should stay visually
	// continuous. Real seeks and track changes already create explicit
	// discontinuities elsewhere.
	a.wasPlaying = playing
	a.wasAnalysisActive = analysisActive

	if a.minimized {
		return
	}
	if rectW(a.layout.Center) <= 0 {
		invalidate(a.hwnd)
		return
	}
	if stateChanged || analysisStateChanged {
		a.invalidateDynamic(dirtyHeader, a.layout.Header)
		a.invalidateDynamic(dirtyRouting, a.layout.Routing)
	}
	if analysisActive {
		if stereoComposed {
			a.invalidateDynamic(dirtyStereo, a.layout.Stereo)
		}
		if due(2) {
			if (a.analyzerView == analyzerViewSpectrum && a.spectrumMode != spectrumModeFreeze) ||
				(a.analyzerView == analyzerViewLiveSpectrogram && !a.liveSpectrogram.frozen) ||
				a.analyzerView == analyzerViewTrackSpectrogram {
				a.invalidateDynamic(dirtySpectrum, a.layout.Spectrum)
			}
			a.invalidateDynamic(dirtyLevel, a.layout.VU)
			if inputActive {
				// Live waveform paints at 60 fps; file waveforms retain their
				// lower-cost 30 fps playhead refresh.
				a.invalidateDynamic(dirtyWave, a.layout.Wave)
			}
		}
		if due(4) {
			if !inputActive {
				a.invalidateDynamic(dirtyWave, a.layout.Wave)
			}
			a.invalidateDynamic(dirtyControls, a.layout.Controls)
			// Loudness History remains ~30 fps. Its data still arrives at the
			// analysis cadence, while the rolling time axis is interpolated.
			a.invalidateDynamic(dirtyLoudness, a.layout.Loudness)
		}
		// Numeric cards update at ~20 Hz so the standard loudness windows are
		// shown without adding another noticeable UI delay.
		if due(6) {
			a.invalidateDynamic(dirtyMeter, a.layout.Meter)
		}
	} else if stereoFading {
		if stereoComposed {
			a.invalidateDynamic(dirtyStereo, a.layout.Stereo)
		}
		if stateChanged || analysisStateChanged {
			a.invalidateDynamic(dirtyWave|dirtyLoudness|dirtySpectrum, a.layout.Center)
			a.invalidateDynamic(dirtyMeter|dirtyLevel, a.layout.Right)
			a.invalidateDynamic(dirtyControls, a.layout.Controls)
		}
	} else if stateChanged || analysisStateChanged || stereoFadeFinished {
		a.invalidateDynamic(dirtyWave|dirtyLoudness|dirtySpectrum, a.layout.Center)
		a.invalidateDynamic(dirtyMeter|dirtyStereo|dirtyLevel, a.layout.Right)
		a.invalidateDynamic(dirtyControls, a.layout.Controls)
	}
}

func (a *App) invalidateDynamic(mask uint32, r RECT) {
	if rectW(r) <= 0 || rectH(r) <= 0 {
		return
	}
	a.paintDirty |= mask
	invalidateArea(a.hwnd, r)
}
