package main

import (
	"math"
	"os"
	"testing"
	"time"
)

func TestAnalysisQueueAndSourceChange(t *testing.T) {
	e := newAudioEngine()
	p := &analysisPipeline{}
	a := &App{engine: e, analysis: p}
	cfg := a.analysisSettings(true, false)
	p.configure(cfg)
	v := p.version
	e.peakLBits.Store(math.Float32bits(.98))
	e.clipCount.Store(9)
	a.historyClock.pending = 3
	for i := 1; i <= 50; i++ {
		p.publish(v, &analysisFrame{sequence: uint64(i), valid: true, correlation: .65, rate: 48000})
	}
	if p.count != analysisQueueSize || p.queue[p.head].sequence != 50-analysisQueueSize+1 {
		t.Fatal("queue unbounded or oldest frame retained")
	}
	a.consumeAnalysis(cfg)
	if a.stereoSequence != 50 || !a.correlationValid || a.correlation != .65 || p.count != 0 {
		t.Fatal("scope did not catch up")
	}
	l, _, _, _, overs := e.MeterSnapshot()
	if l != .98 || overs != 9 || a.historyClock.pending != 3 {
		t.Fatal("display consumed measurement state")
	}
	p.publish(v, &analysisFrame{sequence: 51})
	cfg.live = true
	p.configure(cfg)
	p.publish(v, &analysisFrame{sequence: 52})
	var f analysisFrame
	if p.take(&f) {
		t.Fatal("accepted playback after switching to input")
	}
	v = p.version
	cfg.live = false
	p.configure(cfg)
	p.publish(v, &analysisFrame{sequence: 53})
	if p.take(&f) {
		t.Fatal("accepted old source on return")
	}
	v = p.version
	e.ResetMeters()
	p.configure(a.analysisSettings(true, false))
	p.publish(v, &analysisFrame{sequence: 54})
	if p.take(&f) {
		t.Fatal("accepted frame before reset")
	}
}

func TestAnalysisCadenceModes(t *testing.T) {
	e := newAudioEngine()
	e.analysisRate.Store(48000)
	var sampler analysisSampler
	var f analysisFrame
	for _, size := range []int{2048, 4096, 8192, 16384} {
		cfg := analysisSettings{fftSize: size, bands: 96, view: analyzerViewSpectrum}
		for _, view := range []analyzerDisplayView{analyzerViewSpectrum, analyzerViewLiveSpectrogram} {
			cfg.view = view
			for i := uint64(0); i < 120; i++ {
				sampler.capture(e, cfg, i, &f)
				if f.hasTarget != (view == analyzerViewSpectrum && spectrumCaptureDue(i, size)) || f.hasColumn != (view == analyzerViewLiveSpectrogram && spectrumCaptureDue(i, size)) || f.measured != (i%6 == 0) {
					t.Fatalf("view %v size %d tick %d", view, size, i)
				}
			}
		}
	}
	cfg := analysisSettings{fftSize: 4096, bands: 96, live: true, mode: spectrumModeFreeze, frozen: true}
	for _, view := range []analyzerDisplayView{analyzerViewSpectrum, analyzerViewLiveSpectrogram} {
		cfg.view = view
		sampler.capture(e, cfg, 0, &f)
		if f.hasTarget || f.hasColumn || !f.hasWave || f.updateSpectrum {
			t.Fatal("freeze must preserve live waveform")
		}
	}
	cfg.minimized = true
	sampler.capture(e, cfg, 0, &f)
	if f.hasWave || f.hasColumn || f.hasTarget || !f.measured || f.count != 0 {
		t.Fatal("minimized work")
	}
}

func TestAnalysisMappingAndColumnOwnership(t *testing.T) {
	var m spectrumMapping
	var bins [2048]float32
	var target [384]float32
	cfg := analysisSettings{fftSize: 4096, bands: 96}
	bins[85] = 1
	m.project(cfg, 48000, bins[:], &target)
	if target[54] != 1 || target[12] != 0 {
		t.Fatal("1 kHz tone mapped incorrectly")
	}
	cfg.tilt = 4.5
	cfg.bands = 384
	m.project(cfg, 96000, bins[:], &target)
	if m.rate != 96000 || m.tilt != 4.5 || m.bands != 384 || target[256] != 1 {
		t.Fatal("stale frequency map")
	}
	var old, now liveSpectrogramState
	old.appendFFT(bins[:], 48000, 2)
	var column [spectrogramBandCount]uint8
	spectrogramColumnFromFFT(column[:], bins[:], 48000)
	now.appendColumn(&column, 2)
	clear(column[:])
	if old != now {
		t.Fatal("spectrogram changed or borrowed scratch memory")
	}
}

func TestAnalysisWorkerWhileUIStalled(t *testing.T) {
	e := newAudioEngine()
	e.ready.Store(true)
	e.inputActive.Store(true)
	e.analysisRate.Store(48000)
	e.analysisChans.Store(2)
	e.stereoPoints = []StereoPoint{{X: .4, Y: .3}}
	e.stereoSequence = 42
	p := startAnalysis(e)
	defer p.shutdown()
	p.configure(analysisSettings{live: true, active: true, fftSize: 4096, bands: 96})
	deadline := time.Now().Add(time.Second)
	for {
		p.mu.Lock()
		full := p.count == analysisQueueSize
		p.mu.Unlock()
		if full {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("capture blocked by UI")
		}
		p.pulse()
		time.Sleep(time.Millisecond)
	}
	var f analysisFrame
	if !p.take(&f) || f.sequence != 42 || f.count != 1 || f.points[0].X != .4 || f.rate != 48000 {
		t.Fatal("missing independent scope data")
	}
	p.shutdown()
	p.shutdown()
}

func TestAnalysisWindowsPlaybackSwitch(t *testing.T) {
	if os.Getenv("AURALUX_AUDIO_SMOKE") != "1" {
		t.Skip("set AURALUX_AUDIO_SMOKE=1")
	}
	a := newWorkspace()
	defer a.releaseGraphics()
	loadWorkspaceFixture(t, a)
	e := a.engine
	defer e.Close()
	e.SetVolume(0)
	p := startAnalysis(e)
	defer p.shutdown()
	paths := a.activePlaylist().Tracks
	var epoch uint64
	for i, index := range []int{0, 1, 2, 1, 0} {
		if err := e.ReplaceAndPlay(paths[index].Path, true); err != nil {
			t.Fatal(err)
		}
		cfg := a.analysisSettings(true, false)
		if i > 0 && epoch == cfg.epoch {
			t.Fatal("same source generation")
		}
		epoch = cfg.epoch
		p.configure(cfg)
		deadline := time.Now().Add(time.Second)
		var f analysisFrame
		for !p.take(&f) || f.count == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("no capture for %d", index)
			}
			p.pulse()
			time.Sleep(time.Millisecond)
		}
		if f.mono != (index != 1) || f.rate != 48000 {
			t.Fatal("incorrect source")
		}
		e.SeekSeconds(.003)
		if e.analysisEpoch.Load() == epoch {
			t.Fatal("seek left stale results")
		}
	}
}

func TestFrameScheduleAcrossCoalescedMessages(t *testing.T) {
	for _, mode := range []struct {
		idle, minimized bool
		hz              int
	}{
		{false, false, 120}, {false, true, 20}, {true, true, 10}, {true, false, 10},
	} {
		interval, step := frameInterval(mode.idle, mode.minimized)
		if interval != time.Second/time.Duration(mode.hz) || step*uint64(mode.hz) != 120 {
			t.Fatal(mode)
		}
	}
	for _, period := range []uint64{2, 4, 6, 12} {
		if !crossedSlot(period-1, period+1, period) || crossedSlot(period, period+1, period) {
			t.Fatal("missed or duplicate refresh", period)
		}
	}
	if !loudnessMeterRefreshDue(11, 13, true, true) {
		t.Fatal("lost meter refresh")
	}
}

func TestAnalysisStartupRetry(t *testing.T) {
	if os.Getenv("AURALUX_AUDIO_SMOKE") != "1" {
		t.Skip("set AURALUX_AUDIO_SMOKE=1")
	}
	e := newAudioEngine()
	if err := e.Load(t.TempDir(), 0); err == nil || e.ready.Load() {
		t.Fatal("missing DLL not reported")
	}
	if err := e.Load("runtime", 0); err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if !e.ready.Load() {
		t.Fatal("retry never became ready")
	}
}
