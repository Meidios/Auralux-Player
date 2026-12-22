package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"testing"
	"time"
	"unsafe"
)

func qcEngine(t *testing.T) *AudioEngine {
	t.Helper()
	if os.Getenv("AURALUX_AUDIO_SMOKE") != "1" {
		t.Skip("set AURALUX_AUDIO_SMOKE=1 to use BASS")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	e := newAudioEngine()
	if err := e.Load("runtime", 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	e.SetVolume(0)
	return e
}

// Exercise the actual decode and DSP chain without opening an ASIO driver.
func qcDecode(t *testing.T, e *AudioEngine, path string, monitoring bool) {
	t.Helper()
	e.outputMode = OUTPUT_ASIO
	stream, err := e.preparePlaybackStreamLocked(path, false)
	if err != nil {
		t.Fatal(err)
	}
	e.installPreparedStreamLocked(stream)
	e.inputActive.Store(monitoring)
	e.attachCurrentProcessingLocked()
}

func qcRead(t *testing.T, e *AudioEngine, buf []float32) {
	t.Helper()
	n, _, _ := e.pChannelGetData.Call(uintptr(e.stream), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*4))
	if n != uintptr(len(buf)*4) {
		t.Fatalf("got %d bytes, expected %d", n, len(buf)*4)
	}
}

func TestMonitorReturnGain(t *testing.T) {
	e := qcEngine(t)
	path := filepath.Join(t.TempDir(), "level.wav")
	data := silentWAV(48000, 2, 48000)
	for n := 44; n < len(data); n += 2 {
		binary.LittleEndian.PutUint16(data[n:], 16384)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	qcDecode(t, e, path, true)
	e.SetVolume(.5)
	buf := make([]float32, 960)
	qcRead(t, e, buf)
	if buf[0] != .25 {
		t.Fatalf("monitoring gain = %f", buf[0])
	}
	e.StopInput()
	for _, vol := range []float32{.5, 0, 1, 1.25} {
		e.SetVolume(vol)
		qcRead(t, e, buf)
		l, r, _, _, _ := e.MeterSnapshot()
		if buf[0] != .5*vol || l != .5 || r != .5 {
			t.Errorf("gain %g: got output=%g meter=%g/%g want %g and 0.5/0.5", vol, buf[0], l, r, .5*vol)
		}
	}
}

func TestFinalTruePeak(t *testing.T) {
	a := App{meterDisplayInit: true, meterDisplayTruePeak: -30}
	a.applyLoudness(loudnessReading{tp: 1.25})
	a.updateMeterDisplay()
	if math.Abs(float64(a.meterDisplayTruePeak-1.25)) > .001 {
		t.Fatalf("final true peak %.2f, want +1.25 dBTP", a.meterDisplayTruePeak)
	}
}

func TestOutputInterruptionRecovery(t *testing.T) {
	e := qcEngine(t)
	path := filepath.Join(t.TempDir(), "loop.wav")
	if err := os.WriteFile(path, silentWAV(48000, 2, 48000*12), 0600); err != nil {
		t.Fatal(err)
	}
	pause, err := findProc(e.bassDLL, "BASS_Pause")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ReplaceAndPlay(path, true); err != nil {
		t.Fatal(err)
	}
	device, gen, stream := e.selectedDevice, e.streamGeneration, e.stream
	e.SeekSeconds(2)
	// Exercise interruption during playback, after the endpoint has actually
	// started consuming the stream (not during WASAPI initialization).
	deadline := time.Now().Add(time.Second)
	for e.PositionSeconds() < 2.05 {
		if time.Now().After(deadline) {
			t.Fatal("device did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for trial := 0; trial < 20; trial++ {
		paused := trial%2 == 1
		if paused {
			if err := e.PlayPause(); err != nil {
				t.Fatal(err)
			}
		}
		if lost, _ := e.checkDevices(); lost {
			t.Fatal("healthy output reported lost")
		}
		if ok, _, _ := pause.Call(); ok == 0 {
			t.Fatal(e.lastError())
		}
		pos := e.PositionSeconds()
		if lost, _ := e.checkDevices(); !lost || e.IsPlaying() || e.MatchesPlaybackEnd(gen, stream) {
			b, _, _ := e.pIsStarted.Call()
			t.Fatalf("missed device pause trial=%d lost=%t paused=%t active=%d started=%d", trial, lost, paused, e.State(), b)
		}
		if lost, _ := e.checkDevices(); lost {
			t.Fatal("duplicate disconnect")
		}
		if err := e.SwitchDevice(65534); err == nil || !errors.Is(e.PlayPause(), errOutputInterrupted) {
			t.Fatal("invalid device cleared fault")
		}
		if err := e.SwitchDevice(device); err != nil {
			t.Fatalf("trial %d: %v", trial, err)
		}
		if e.IsPlaying() == paused || !e.currentLoop || !e.MatchesPlaybackEnd(gen, stream) || e.Volume() != 0 {
			t.Fatalf("trial %d paused=%t state=%d", trial, paused, e.State())
		}
		if delta := math.Abs(e.PositionSeconds() - pos); delta > .15 {
			t.Fatalf("transport jumped %.6fs", delta)
		}
		if paused {
			if err := e.Play(); err != nil {
				t.Fatal(err)
			}
		}
	}
	start := e.PositionSeconds()
	time.Sleep(180 * time.Millisecond)
	if e.PositionSeconds() <= start {
		t.Fatal("playhead stuck after recovery")
	}
	t.Logf("20 device pauses (10 playing, 10 paused), same stream, continued %.3fs", e.PositionSeconds()-start)

	// Deliberately skip driver initialization to fail at the ASIO bind step
	// after creating a real candidate decode stream. Never open hardware.
	e.mu.Lock()
	err = e.changeBackendLocked(OUTPUT_ASIO, device)
	e.mu.Unlock()
	if err == nil || !e.IsPlaying() || !e.MatchesPlaybackEnd(gen, stream) || e.outputMode != OUTPUT_SYSTEM || !e.currentLoop || e.dspChannel != stream || e.loud == 0 {
		t.Fatal("late bind failure lost Windows transport", err)
	}
	t.Log("late failure rolled back:", err)
	e.Stop()
	if ok, _, _ := pause.Call(); ok == 0 {
		t.Fatal(e.lastError())
	}
	if lost, _ := e.checkDevices(); !lost {
		t.Fatal("device lost while stopped")
	}
	if err := e.SwitchDevice(device); err != nil || e.IsPlaying() {
		t.Fatal("stopped track restarted", err)
	}
}

func TestDecodeToSystemRecovery(t *testing.T) {
	e := qcEngine(t)
	path := filepath.Join(t.TempDir(), "loop.wav")
	if err := os.WriteFile(path, silentWAV(48000, 2, 48000*5), 0600); err != nil {
		t.Fatal(err)
	}
	qcDecode(t, e, path, false)
	e.SetLoop(true)
	e.SeekSeconds(2.25)
	original := e.currentPreparedStreamLocked()
	e.currentFile = path + ".missing"
	if err := e.SwitchDevice(e.selectedDevice); err == nil || e.stream != original.stream || e.outputMode != OUTPUT_ASIO || e.PositionSeconds() != 2.25 {
		t.Fatal("source unavailable: lost previous decode handle", err)
	}
	e.currentFile = path
	if err := e.SwitchDevice(e.selectedDevice); err != nil || e.outputMode != OUTPUT_SYSTEM || e.PositionSeconds() != 2.25 || e.IsPlaying() || !e.currentLoop {
		t.Fatal("retry did not preserve paused transport", err)
	}
}

type referenceTone struct {
	name                                    string
	rate, channels                          int
	frequency, phase, difference, amplitude float64
}

func (c referenceTone) wav() []byte {
	frames := 6 * c.rate
	data := silentWAV(c.rate, c.channels, frames)
	for i := 0; i < frames; i++ {
		amp := c.amplitude
		switch c.name {
		case "gated":
			switch i / c.rate {
			case 0, 1:
				amp = 0
			case 2:
				amp = .0001
			case 3:
				amp = .5
			}
		case "padded":
			if i < c.rate/10 {
				amp = 0
			}
		case "quadrature", "intersample":
			// Taper both ends to avoid comparing filter start/end ringing.
			amp *= min(1, float64(min(i, frames-1-i))/2400)
		}
		for ch := 0; ch < c.channels; ch++ {
			x := amp * math.Sin(float64(i)*2*math.Pi*c.frequency/float64(c.rate)+c.phase+float64(ch)*c.difference)
			binary.LittleEndian.PutUint16(data[44+(i*c.channels+ch)*2:], uint16(int16(math.Round(x*32768))))
		}
	}
	return data
}

func referenceReadings(t *testing.T, path string, pad bool) [5]float64 {
	t.Helper()
	filter := "ebur128=peak=sample+true"
	frames := 60
	if pad {
		filter = "adelay=100:all=1," + filter
		frames++
	}
	out, err := exec.Command("ffmpeg", "-nostdin", "-hide_banner", "-nostats", "-i", path, "-af", filter, "-f", "null", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	var want [5]float64
	for i, key := range []string{"M", "S", "I", "Sample peak", "True peak"} {
		pattern := "\\s" + key + ":\\s*([-+0-9.]+)"
		if i >= 3 {
			pattern = key + ":\\s+Peak:\\s*([-+0-9.]+)"
		}
		values := regexp.MustCompile(pattern).FindAllSubmatch(out, -1)
		if len(values) == 0 || (i < 2 && len(values) != frames) {
			t.Fatalf("missing 6s reference %s (%d values)", key, len(values))
		}
		want[i], err = strconv.ParseFloat(string(values[len(values)-1][1]), 64)
		if err != nil {
			t.Fatal(err)
		}
	}
	return want
}

func referenceTones() []referenceTone {
	return []referenceTone{
		{"mono", 44100, 1, 1000, 0, 0, .125},
		{"inphase", 48000, 2, 1000, 0, 0, .25},
		{"inverted", 96000, 2, 1000, 0, math.Pi, .5},
		{"quadrature", 44100, 2, 400, 0, math.Pi / 2, .1},
		{"abrupt", 44100, 2, 400, 0, math.Pi / 2, .1},
		{"padded", 44100, 2, 400, 0, math.Pi / 2, .1},
		{"gated", 48000, 2, 1000, 0, 0, .125},
		{"intersample", 48000, 2, 12000, math.Pi / 4, 0, 1.12},
	}
}

func TestReferenceMeters(t *testing.T) {
	if os.Getenv("AURALUX_REFERENCE") != "1" {
		t.Skip("set AURALUX_REFERENCE=1 with ffmpeg on PATH")
	}
	for _, c := range referenceTones() {
		t.Run(c.name, func(t *testing.T) {
			e := qcEngine(t)
			data := c.wav()
			path := filepath.Join(t.TempDir(), c.name+".wav")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			want := referenceReadings(t, path, false)
			rawTP := want[4]
			if c.name == "abrupt" {
				// A nonzero first sample has no left context in FFmpeg. Compare
				// the peak with a measured zero-to-signal step, retaining both.
				want[4] = referenceReadings(t, path, true)[4]
				t.Logf("first-sample boundary: FFmpeg raw %.1f dBTP, 100ms zero prefix %.1f dBTP", rawTP, want[4])
			}
			qcDecode(t, e, path, false)
			buf := make([]float32, c.rate*c.channels/100)
			for n := 0; n < 600; n++ {
				qcRead(t, e, buf)
				for _, v := range buf {
					if v != 0 {
						t.Fatal("post-DSP not muted")
					}
				}
			}
			m, s, i, _, tp, ok := e.Loudness()
			l, r, _, _, clips := e.MeterSnapshot()
			_, corr, _, valid := e.scopeSnapshot(nil)
			if !ok || !valid || clips != 0 || math.IsNaN(float64(corr)) || math.Abs(float64(corr)-math.Cos(c.difference)) > .001 {
				t.Errorf("validity %t/%t, correlation %g, sample overs %d", ok, valid, corr, clips)
			}
			got := [5]float32{m, s, i, ampToDB(max(l, r)), tp}
			t.Logf("REF %s %d %d %.4f %.1f %.4f %.1f %.4f %.1f %.4f %.1f %.4f %.1f %.5f %.5f %.1f %x", c.name, c.rate, c.channels, m, want[0], s, want[1], i, want[2], got[3], want[3], tp, want[4], corr, math.Cos(c.difference), rawTP, sha256.Sum256(data))
			// Project regression limits, not a certification tolerance.
			for k, limit := range []float64{.2, .2, .2, .06, .3} {
				if delta := math.Abs(float64(got[k]) - want[k]); math.IsNaN(delta) || delta > limit {
					t.Errorf("%s differs by %.4f (limit %.2f)", []string{"M", "S", "I", "SP", "TP"}[k], delta, limit)
				}
			}
			if c.name == "intersample" && (tp <= 0 || got[3] >= 0) {
				t.Error("missed intersample over")
			}
			e.ResetMeters()
			if v := readLoudness(e); safeMeter(v.i) != -120 || v.tp != -120 {
				t.Fatalf("reset retained measurement %+v", v)
			}
		})
	}
}

func TestMutedWindowsMeters(t *testing.T) {
	e := qcEngine(t)
	path := filepath.Join(t.TempDir(), "steady.wav")
	c := referenceTone{"inphase", 48000, 2, 1000, 0, 0, .25}
	if err := os.WriteFile(path, c.wav(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.ReplaceAndPlay(path, false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(9 * time.Second)
	for e.IsPlaying() && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	got := readLoudness(e)
	if e.IsPlaying() || e.samplesSeen.Load() != 6*48000*2 {
		t.Fatal("incomplete playback", e.samplesSeen.Load())
	}
	for _, v := range []float32{got.m, got.s, got.i, got.tp} {
		if math.IsNaN(float64(v)) || math.Abs(float64(v)+12) > .2 {
			t.Fatalf("pre-gain readings %+v", got)
		}
	}
	t.Logf("Windows muted 6s, pre-gain %+v, samples=%d", got, e.samplesSeen.Load())
}

// Feed the same type of push decoder as ASIO, without recording any input.
func TestMinimizedPushInput(t *testing.T) {
	e := qcEngine(t)
	put, err := findProc(e.bassDLL, "BASS_StreamPutData")
	if err != nil {
		t.Fatal(err)
	}
	h, _, _ := e.pStreamCreate.Call(48000, 2, BASS_SAMPLE_FLOAT|BASS_STREAM_DECODE, ^uintptr(0), 0)
	if h == 0 {
		t.Fatal(e.lastError())
	}
	e.inputMode, e.inputHandle = INPUT_ASIO, uint32(h)
	e.inputActive.Store(true)
	e.attachAnalysisLocked(uint32(h))
	samples := make([]float32, 4800)
	for i := range samples {
		samples[i] = float32(.25 * math.Sin(float64(i/2)*math.Pi/24))
	}
	var sampler analysisSampler
	var frame analysisFrame
	seconds := 60
	if os.Getenv("AURALUX_PUSH_HOUR") == "1" {
		seconds = 3600
	}
	for i := 0; i < seconds*20; i++ {
		n, _, _ := put.Call(h, uintptr(unsafe.Pointer(&samples[0])), uintptr(4*len(samples)))
		if uint32(n) == ^uint32(0) {
			t.Fatal("push", e.lastError())
		}
		sampler.capture(e, analysisSettings{active: true, live: true, minimized: true}, uint64(i), &frame)
	}
	queued, _, _ := put.Call(h, 0, 0)
	t.Logf("%ds simulated push input, queued=%d bytes, samples=%d, I=%.2f", seconds, queued, e.samplesSeen.Load(), frame.levels.i)
	if queued != 0 || e.samplesSeen.Load() != uint64(seconds*20*len(samples)) || math.IsNaN(float64(frame.levels.i)) || math.Abs(float64(frame.levels.i)+12) > .2 {
		t.Fatal("analysis stalled while minimized")
	}
}
