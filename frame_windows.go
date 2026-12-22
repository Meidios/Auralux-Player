package main

import "time"

// A paint pass samples the transport once. Widgets never advance playback,
// consume peak counters or read different clocks for the same frame.
type transportFrame struct {
	position, duration           float64
	rate, channels, analysisRate uint32
	volume                       float32
	playing, live                bool
}

func (e *AudioEngine) transportSnapshot() transportFrame {
	f := transportFrame{volume: e.Volume()}
	if !e.ready.Load() {
		return f
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	f.rate, f.channels = e.sampleRate, e.channels
	f.live = e.inputActive.Load()
	f.analysisRate = e.sampleRate
	if f.live {
		f.analysisRate = e.inputRate
	}
	f.playing = e.isPlayingLocked()
	f.position, f.duration = e.positionSecondsLocked(), e.durationSecondsLocked()
	return f
}

// Use wall-clock slots rather than counting delivered window messages.
// Coalesced ticks can cross a deadline without landing on its exact multiple.
func crossedSlot(previous, current, period uint64) bool {
	return current/period > previous/period
}

func frameInterval(idle, background bool) (time.Duration, uint64) {
	if idle {
		return time.Second / 10, 12
	}
	if background {
		return time.Second / 20, 6
	}
	return time.Second / 120, 1
}

// Keep the 120 Hz sample cadence during playback and the phosphor tail.
// An idle window sleeps between deadlines and wakes on user input.
func (a *App) runFrameClock(hwnd uintptr, stop <-chan struct{}) {
	interval, step := frameInterval(false, false)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-a.wake:
		case <-ticker.C:
		}
		a.analysis.pulse()
		a.renderTickSerial.Add(step)
		next, nextStep := frameInterval(a.idle.Load(), a.background.Load())
		step = nextStep
		if next != interval {
			ticker.Reset(next)
			interval = next
		}
		if a.renderTickQueued.CompareAndSwap(false, true) {
			postMessage(hwnd, msgRenderTick, 0, 0)
		}
	}
}
func (a *App) wakeFrames() {
	if a.idle.Swap(false) {
		select {
		case a.wake <- struct{}{}:
		default:
		}
	}
}
