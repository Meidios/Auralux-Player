package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Use a hidden window as the invalidation target and two independent DCs.
// The measurements cover the app's CPU-side work, not desktop presentation.
func TestWorkspaceTiming(t *testing.T) {
	if os.Getenv("AURALUX_TIMING") != "1" {
		t.Skip("set AURALUX_TIMING=1 to measure local playback")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procTimeBeginPeriod.Call(1)
	defer procTimeEndPeriod.Call(1)
	old := theApp
	a := newWorkspace()
	if os.Getenv("AURALUX_TIMING_GDI") == "1" {
		a.canvas.unavailable, a.infoCanvas.unavailable, a.meterCanvas.unavailable = true, true, true
		a.historyCanvas.unavailable, a.spectrumCanvas.unavailable, a.scopeCanvas.unavailable = true, true, true
		t.Log("GDI fallback enabled for this test only")
	}
	theApp = a
	defer func() { a.releaseGraphics(); theApp = old }()
	const w, h = 1500, 900
	a.hwnd, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))), 0, 0x80000000, 0, 0, w, h, 0, 0, getModuleHandle(), 0)
	if a.hwnd == 0 {
		t.Fatal("test window creation")
	}
	defer procDestroyWindow.Call(a.hwnd)
	dc, _ := testSurface(t, w, h)
	if !a.ensureBackBuffer(dc, w, h) {
		t.Fatal("backbuffer")
	}
	if err := a.engine.Load("runtime", 0); err != nil {
		t.Fatal(err)
	}
	defer a.engine.Close()
	a.engineReady.Store(true)
	a.engine.SetVolume(0)
	const frames = 48000 * 4
	data := silentWAV(48000, 2, frames)
	for i := 0; i < frames; i++ {
		phase := float64(i) * 2 * math.Pi / 48000
		for ch, f := range []float64{233, 349} {
			binary.LittleEndian.PutUint16(data[44+i*4+ch*2:], uint16(int16(16000*math.Sin(phase*f))))
		}
	}
	path := filepath.Join(t.TempDir(), "timing.wav")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.engine.Open(path, true); err != nil {
		t.Fatal(err)
	}
	a.activePlaylist().Tracks = []Track{{Name: "timing", Path: path}}
	a.activePlaylist().Selected = 0
	a.current = 0
	wav, err := a.engine.GenerateWaveform(path, 4096, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.waveform, a.waveChannels = wav.Points, wav.Channels
	a.inspector.entries = map[string]fileDetails{path: probeDetails(a.engine, path)}
	a.analysis = startAnalysis(a.engine)
	defer a.analysis.shutdown()
	full := RECT{Right: w, Bottom: h}
	a.paintWorkspace(dc, full, full)
	flush := modGdi32.NewProc("GdiFlush")
	proc, err := syscall.GetCurrentProcess()
	if err != nil {
		t.Fatal(err)
	}
	qpc := modKernel32.NewProc("QueryPerformanceCounter")
	var freq int64
	modKernel32.NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&freq)))
	now := func() int64 {
		var ts int64
		qpc.Call(uintptr(unsafe.Pointer(&ts)))
		return ts
	}
	micros := func(before int64) int64 { return (now() - before) * 1_000_000 / freq }
	cpu := func() float64 {
		var c, x, k, u syscall.Filetime
		if err := syscall.GetProcessTimes(proc, &c, &x, &k, &u); err != nil {
			t.Fatal(err)
		}
		return float64(uint64(k.LowDateTime)+uint64(u.LowDateTime)+(uint64(k.HighDateTime)+uint64(u.HighDateTime))<<32) / 1e7
	}
	gdi := func() uintptr { n, _, _ := modUser32.NewProc("GetGuiResources").Call(uintptr(proc), 0); return n }
	workingSet := func() float64 {
		var counters struct {
			Size, Faults  uint32
			Peak, Current uintptr
			Rest          [6]uintptr
		}
		counters.Size = uint32(unsafe.Sizeof(counters))
		ok, _, _ := modKernel32.NewProc("K32GetProcessMemoryInfo").Call(uintptr(proc), uintptr(unsafe.Pointer(&counters)), uintptr(counters.Size))
		if ok == 0 {
			t.Fatal("working set query")
		}
		return float64(counters.Current) / (1024 * 1024)
	}
	percentiles := func(vals []int64) (int64, int64) {
		if len(vals) == 0 {
			return 0, 0
		}
		slices.Sort(vals)
		return vals[len(vals)/2], vals[(len(vals)*95-1)/100]
	}
	var serial uint64
	sample := func(name string, hz, count int) {
		var ticks, paints []int64
		var advances, updates, checks int
		sample0 := a.engine.samplesSeen.Load()
		pos, seq := a.engine.PositionSeconds(), a.stereoSequence
		var start time.Time
		var cpu0 float64
		var g0 uintptr
		warm := min(hz/4, 36)
		next := time.Now()
		for i := 0; i < count+warm; i++ {
			if i == warm {
				start = time.Now()
				cpu0 = cpu()
				g0 = gdi()
			}
			before := now()
			a.analysis.pulse()
			serial += uint64(120 / hz)
			a.onTick(serial)
			tick := micros(before)
			if i >= warm {
				ticks = append(ticks, tick)
				if hz == 120 && (i-warm+1)%hz == 0 {
					checks++
					current := a.engine.PositionSeconds()
					if math.Abs(current-pos) > 0.01 {
						advances++
					}
					if seq != a.stereoSequence {
						updates++
					}
					pos, seq = current, a.stereoSequence
				}
			}
			if a.paintDirty != 0 && !a.minimized {
				before = now()
				a.paintWorkspace(dc, full, RECT{Left: 1, Right: w, Bottom: h})
				flush.Call()
				if i >= warm {
					paints = append(paints, micros(before))
				}
			}
			next = next.Add(time.Second / time.Duration(hz))
			time.Sleep(time.Until(next))
		}
		wall := time.Since(start).Seconds()
		load := 100 * (cpu() - cpu0) / wall
		cpuText := "n/a"
		if load > 0 {
			cpuText = fmt.Sprintf("%.2f%%", load)
		}
		p50, p95 := percentiles(ticks)
		r50, r95 := percentiles(paints)
		var total int64
		for _, v := range paints {
			total += v
		}
		t.Logf("%s wall=%.2fs ticks=%d UI_us=%d/%d paints=%d paint_us=%d/%d paint_ms_per_second=%.1f process_cpu_one_core=%s WS=%.1fMiB GDI=%d->%d progress=%d/%d analysis=%d/%d samples=%d", name, wall, len(ticks), p50, p95, len(paints), r50, r95, float64(total)/1000/wall, cpuText, workingSet(), g0, gdi(), advances, checks, updates, checks, a.engine.samplesSeen.Load()-sample0)
		if checks > 0 && (advances == 0 || updates == 0 || a.engine.samplesSeen.Load() <= sample0) {
			t.Fatalf("%s: no transport or analysis progress", name)
		}
	}
	sample("idle", 10, 12)
	if err := a.engine.Play(); err != nil {
		t.Fatal(err)
	}
	if seconds, _ := strconv.Atoi(os.Getenv("AURALUX_SOAK_SECONDS")); seconds >= 10 && seconds <= 3600 {
		for i := 0; i < seconds/10; i++ {
			sample(fmt.Sprintf("playing%03d", i+1), 120, 1200)
			if !a.engine.IsPlaying() || !a.wasPlaying {
				t.Fatal("playback stalled", i)
			}
		}
	} else {
		sample("playing", 120, 300)
	}
	if a.stereoSequence == 0 || !a.wasPlaying {
		t.Fatal("playback not sampled")
	}
	if os.Getenv("AURALUX_PANEL_TIMING") == "1" {
		for _, panel := range []struct {
			name string
			mask uint32
		}{
			{"blit", 1 << 31}, {"level", dirtyLevel}, {"scope", dirtyStereo}, {"spectrum", dirtySpectrum}, {"meters", dirtyMeter}, {"history", dirtyLoudness}, {"wave", dirtyWave}, {"transport", dirtyControls},
		} {
			var values []int64
			for i := 0; i < 50; i++ {
				a.paintDirty = panel.mask
				start := now()
				a.paintWorkspace(dc, full, RECT{Left: 1, Right: w, Bottom: h})
				flush.Call()
				values = append(values, micros(start))
			}
			p50, p95 := percentiles(values)
			t.Logf("%s paint_us=%d/%d", panel.name, p50, p95)
		}
	}
	a.minimized = true
	sample("minimized", 20, 24)
}
