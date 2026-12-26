package main

import (
	"context"
	"sync"
	"sync/atomic"
)

// Published by the window thread. The worker never reads mutable App fields.
type analysisSettings struct {
	epoch, revision         uint64
	active, live, minimized bool
	view                    analyzerDisplayView
	mode                    spectrumDisplayMode
	frozen                  bool
	fftSize, bands          int
	tilt                    float64
}

func (a *App) analysisSettings(active, live bool) analysisSettings {
	return analysisSettings{
		epoch: a.engine.analysisEpoch.Load(), revision: a.analysisRevision, active: active, live: live, minimized: a.minimized,
		view: a.analyzerView, mode: a.spectrumMode, frozen: a.liveSpectrogram.frozen,
		fftSize: a.spectrumFFTSize(), bands: a.spectrumBandCount(), tilt: a.spectrumTiltDB(),
	}
}

type loudnessReading struct {
	m, s, i, lra, tp float32
	window           meterWindow
}

// Distinguish incomplete measurements from silence and a valid zero range.
type meterWindow struct{ shortI, shortLRA, validLRA, legacyLRA bool }

func measuredWindow(samples uint64, rate, channels uint32, mapped bool) meterWindow {
	if samples == 0 || rate == 0 || channels == 0 {
		return meterWindow{}
	}
	frames := samples / uint64(channels)
	need := 4 * uint64(rate)
	legacy := !mapped
	if !legacy {
		// Second complete 3 s window, using the same rounding as nextHop.
		need = (31*uint64(rate) + 5) / 10
	}
	return meterWindow{shortI: frames < (uint64(rate)*2+2)/5, shortLRA: frames < need, legacyLRA: legacy}
}

func readLoudness(e *AudioEngine) loudnessReading {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, s, i, lra, tp, ok, validRange := e.loudnessLocked()
	v := loudnessReading{m: m, s: s, i: i, lra: lra, tp: tp}
	if ok {
		v.window = measuredWindow(e.samplesSeen.Load(), e.analysisRate.Load(), e.analysisChans.Load(), e.rangeMeter.Load() != nil)
		v.window.validLRA = validRange
	}
	return v
}

type analysisFrame struct {
	levels                                                  loudnessReading
	measured, updateSpectrum, hasTarget, hasColumn, hasWave bool
	target                                                  [384]float32
	column                                                  [spectrogramBandCount]uint8
	wave                                                    [waveformBandCount]float32
	rate                                                    uint32
	mono, valid                                             bool
	points                                                  [960]StereoPoint
	count                                                   int
	correlation                                             float32
	sequence                                                uint64
}

// Keep at most 100 ms at 120 Hz. A blocked window must not stall capture or
// replay seconds of stale graphics. Peaks, overs and END events stay in their
// original accumulators and are never consumed by this lossy queue.
const analysisQueueSize = 12

type analysisPipeline struct {
	mu               sync.Mutex
	cfg              analysisSettings
	version          uint64
	queue            [analysisQueueSize]analysisFrame
	head, count      int
	active           atomic.Bool
	wake, stop, done chan struct{}
	idleAck          chan chan struct{}
	once             sync.Once
}

func startAnalysis(e *AudioEngine) *analysisPipeline {
	p := &analysisPipeline{idleAck: make(chan chan struct{}), wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	go p.run(e)
	return p
}

// Wait for the current capture to return without permanently closing the
// pipeline. A resumed UI tick configures it again after an aborted update.
func (p *analysisPipeline) pauseForUpdate(ctx context.Context) {
	p.configure(analysisSettings{})
	ack := make(chan struct{})
	select {
	case p.idleAck <- ack:
	case <-ctx.Done():
		return
	case <-p.done:
		return
	}
	select {
	case <-ack:
	case <-ctx.Done():
	case <-p.done:
	}
}
func (p *analysisPipeline) shutdown() {
	if p == nil {
		return
	}
	p.once.Do(func() { close(p.stop); <-p.done })
}
func (p *analysisPipeline) pulse() {
	if p == nil || !p.active.Load() {
		return
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}
func (p *analysisPipeline) configure(cfg analysisSettings) {
	p.mu.Lock()
	changed := cfg != p.cfg
	if changed {
		p.cfg = cfg
		p.version++
		p.head, p.count = 0, 0
		p.active.Store(cfg.active)
	}
	p.mu.Unlock()
	if changed {
		p.pulse()
	}
}
func (p *analysisPipeline) publish(version uint64, f *analysisFrame) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if version != p.version || !p.cfg.active {
		return
	}
	if p.count == len(p.queue) {
		p.head = (p.head + 1) % len(p.queue)
		p.count--
	}
	p.queue[(p.head+p.count)%len(p.queue)] = *f
	p.count++
}
func (p *analysisPipeline) take(f *analysisFrame) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.count == 0 {
		return false
	}
	*f = p.queue[p.head]
	p.head = (p.head + 1) % len(p.queue)
	p.count--
	return true
}

func (p *analysisPipeline) run(e *AudioEngine) {
	defer close(p.done)
	var sampler analysisSampler
	var last, tick uint64
	var f analysisFrame
	for {
		select {
		case <-p.stop:
			return
		case ack := <-p.idleAck:
			close(ack)
			continue
		case <-p.wake:
		}
		p.mu.Lock()
		cfg, version := p.cfg, p.version
		p.mu.Unlock()
		if !cfg.active || !e.ready.Load() || e.analysisEpoch.Load() != cfg.epoch || e.InputActive() != cfg.live {
			continue
		}
		if version != last {
			tick, last = 0, version
		}
		if !cfg.live && !e.IsPlaying() {
			continue
		}
		sampler.capture(e, cfg, tick, &f)
		tick++
		if cfg.epoch == e.analysisEpoch.Load() && cfg.live == e.InputActive() {
			p.publish(version, &f)
		}
	}
}

// Only the worker borrows FFT buffers. No slice pointing into BASS scratch
// storage survives capture, including when a new input replaces playback.
type analysisSampler struct {
	mapping  spectrumMapping
	combined [8192]float32
}

func (s *analysisSampler) capture(e *AudioEngine, c analysisSettings, tick uint64, f *analysisFrame) {
	*f = analysisFrame{}
	if c.minimized && c.live {
		e.consumeBackgroundInput()
	}
	if c.minimized || tick%6 == 0 {
		f.levels = readLoudness(e)
		f.measured = true
	}
	if c.minimized {
		return
	}
	f.rate = e.analysisRate.Load()
	f.mono = e.analysisChans.Load() == 1
	f.count, f.correlation, f.sequence, f.valid = e.scopeSnapshot(f.points[:])
	if tick%2 != 0 {
		return
	}
	var fft []float32
	due := spectrumCaptureDue(tick, c.fftSize)
	switch c.view {
	case analyzerViewSpectrum:
		f.updateSpectrum = c.mode != spectrumModeFreeze
		if f.updateSpectrum && due {
			fft = e.FFT(c.fftSize)
			s.mapping.project(c, f.rate, fft, &f.target)
			f.hasTarget = true
		}
	case analyzerViewLiveSpectrogram:
		if !c.frozen && due {
			individual, channels := e.FFTIndividual(c.fftSize)
			fft = combineIndividualFFT(s.combined[:], individual, channels)
			spectrogramColumnFromFFT(f.column[:], fft, f.rate)
			f.hasColumn = true
		}
	}
	if c.live {
		// FREEZE and the large-FFT cadence apply only to the analyzer.
		if fft == nil {
			fft = e.FFT(2048)
		}
		f.wave = waveformBandsFromFFT(fft, f.rate)
		f.hasWave = true
	}
}

// Apply time-ordered spectral columns and smoothing, then draw the newest
// scope only once. The envelope ring aggregates all outstanding DSP blocks.
func (a *App) consumeAnalysis(cfg analysisSettings) bool {
	p := a.analysis
	if p == nil {
		return false
	}
	p.configure(cfg)
	var f analysisFrame
	measured, wave := false, false
	n := 0
	for ; n < analysisQueueSize && p.take(&f); n++ {
		if f.measured {
			a.applyLoudness(f.levels)
			measured = true
		}
		if f.hasTarget {
			a.spectrumTarget = f.target
		}
		if f.updateSpectrum {
			a.updateSpectrumFrame()
		}
		if f.hasColumn {
			step := 1.0 / 60
			if cfg.fftSize >= 8192 {
				step = 1.0 / 30
			}
			a.liveSpectrogram.appendColumn(&f.column, a.liveSpectrogram.nextTime(step))
		}
		if f.hasWave {
			a.liveWaveBands = f.wave
			wave = true
		}
	}
	if wave {
		a.updateLiveWaveform(a.liveWaveBands)
	}
	if n > 0 && !cfg.minimized {
		a.stereoPointCount = f.count
		copy(a.stereoPoints[:], f.points[:f.count])
		a.stereoSequence = f.sequence
		a.correlation, a.correlationDisplay = f.correlation, f.correlation
		a.correlationValid, a.scopeMono = f.valid, f.mono
		a.scopeRate = f.rate
		if a.stereoNormalize {
			a.stereoNormalizeGain = normalizeStereoPoints(a.stereoPoints[:f.count], a.stereoNormalizeGain)
		} else {
			a.stereoNormalizeGain = 1
		}
	}
	return measured
}
