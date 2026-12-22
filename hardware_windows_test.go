package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Explicit opt-in. Never fall back to a different ASIO endpoint or record PCM.
func TestHardwareASIO(t *testing.T) {
	name := os.Getenv("AURALUX_ASIO_NAME")
	if os.Getenv("AURALUX_ASIO_SOAK") != "" && (name == "" || os.Getenv("AURALUX_ASIO_DUPLEX") != "1") {
		t.Fatal("soak requires an explicit ASIO device and duplex opt-in")
	}
	media := os.Getenv("AURALUX_USB_MEDIA")
	if media != "" && (name == "" || os.Getenv("AURALUX_ASIO_SOAK") != "" || os.Getenv("AURALUX_ASIO_RESET") == "1") {
		t.Fatal("USB test requires explicit ASIO and cannot run with soak or injected reset")
	}
	if name == "" {
		t.Skip("requires explicit AURALUX_ASIO_NAME")
	}
	e := qcEngine(t)
	hr, _, _ := procOleInitialize.Call(0)
	if int32(hr) < 0 {
		t.Fatalf("OLE init: %x", hr)
	}
	defer modOle32.NewProc("OleUninitialize").Call()
	// Supply a real window just as the application does. Some hosts also
	// require a message queue on the thread owning the ASIO driver.
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))), 0, 0x80000000, 0, 0, 320, 180, 0, 0, getModuleHandle(), 0)
	if hwnd == 0 {
		t.Fatal("test host window unavailable")
	}
	defer procDestroyWindow.Call(hwnd)
	e.hwnd = hwnd
	defer e.Close()
	index := -1
	for _, d := range e.ASIODevices() {
		if strings.EqualFold(d.Name, name) {
			if index != -1 {
				t.Fatal("ambiguous ASIO name")
			}
			index = d.Index
		}
	}
	if index < 0 {
		t.Fatal("selected ASIO not found", name)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	peek := modUser32.NewProc("PeekMessageW")
	pump := func(d time.Duration) {
		var msg MSG
		until := time.Now().Add(d)
		for time.Now().Before(until) {
			ptr := uintptr(unsafe.Pointer(&msg))
			if ok, _, _ := peek.Call(ptr, 0, 0, 0, 1); ok != 0 {
				procTranslateMessage.Call(ptr)
				procDispatchMessageW.Call(ptr)
			} else {
				time.Sleep(5 * time.Millisecond)
			}
			if e.InputActive() {
				e.consumeBackgroundInput()
			}
		}
	}
	run := func(d time.Duration) {
		pump(d)
		if out, in := e.checkDevices(); out || in {
			t.Fatalf("driver stopped output=%t input=%t", out, in)
		}
	}
	dir := t.TempDir()
	system := e.CurrentDevice()
	path := filepath.Join(dir, "silence.wav")
	check(os.WriteFile(path, silentWAV(48000, 2, 48000*8), 0600))
	check(e.Open(path, true))
	t.Log("opening", name)
	if err := e.SwitchASIODevice(index); err != nil {
		if e.asioInitialized || e.outputMode == OUTPUT_ASIO || e.CurrentDevice() != system || e.IsPlaying() {
			t.Fatalf("failed switch changed the previous output: %v", err)
		}
		check(e.Play())
		run(350 * time.Millisecond)
		if !e.IsPlaying() || e.PositionSeconds() < .1 {
			t.Fatalf("system output stalled after failed ASIO switch: %v", err)
		}
		t.Log("previous Windows output remains playable")
		t.Fatal(err)
	}
	infoProc, err := e.asioDLL.FindProc("BASS_ASIO_GetInfo")
	check(err)
	latency, err := e.asioDLL.FindProc("BASS_ASIO_GetLatency")
	check(err)
	var info struct {
		Name                                          [32]byte
		Version, Inputs, Outputs, Min, Max, Preferred uint32
		Gran                                          int32
		Flags                                         uint32
	}
	if ok, _, _ := infoProc.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		t.Fatal(e.lastASIOError())
	}
	t.Logf("inputs=%d outputs=%d buffer=%d..%d preferred=%d flags=%d", info.Inputs, info.Outputs, info.Min, info.Max, info.Preferred, info.Flags)
	if e.IsPlaying() || e.Volume() != 0 {
		t.Fatal("unexpected start")
	}
	check(e.Play())
	run(850 * time.Millisecond)
	delay, _, _ := latency.Call(0)
	t.Logf("ASIO 48k stereo pos=%.4f samples=%d driverOutputLatencySamples=%d", e.PositionSeconds(), e.samplesSeen.Load(), int32(delay))
	if !e.IsPlaying() || e.PositionSeconds() < .35 || e.samplesSeen.Load() == 0 {
		t.Fatal("no output clock")
	}
	check(e.PlayPause())
	run(70 * time.Millisecond)
	pos := e.PositionSeconds()
	run(250 * time.Millisecond)
	if e.IsPlaying() || e.PositionSeconds() != pos {
		t.Fatal("pause drift")
	}
	e.SeekSeconds(1.5)
	check(e.Play())
	run(350 * time.Millisecond)
	if e.PositionSeconds() < 1.65 {
		t.Fatal("resume stalled")
	}
	if e.SwitchASIODevice(65534) == nil || !e.IsPlaying() {
		t.Fatal("invalid switch broke output")
	}
	for _, rate := range []int{44100, 96000, 48000} {
		file := filepath.Join(dir, strings.Repeat("x", rate/1000)+".wav")
		check(os.WriteFile(file, silentWAV(rate, 2, rate*4), 0600))
		check(e.ReplaceAndPlay(file, true))
		start := time.Now()
		run(520 * time.Millisecond)
		elapsed := time.Since(start).Seconds()
		t.Logf("hot switch rate=%d pos=%.4f wall=%.4f", rate, e.PositionSeconds(), elapsed)
		if !e.IsPlaying() || math.Abs(e.PositionSeconds()-elapsed) > .15 {
			t.Fatal("source rate drift")
		}
	}
	if root := os.Getenv("AURALUX_ASIO_SURROUND_CHECK"); root != "" {
		if !filepath.IsAbs(root) {
			t.Fatal("expected absolute surround fixture directory")
		}
		channelInfo, err := e.asioDLL.FindProc("BASS_ASIO_ChannelGetInfo")
		check(err)
		for i := uint32(0); i < info.Outputs; i++ {
			var ch struct {
				Group, Format uint32
				Name          [32]byte
			}
			if ok, _, _ := channelInfo.Call(0, uintptr(i), uintptr(unsafe.Pointer(&ch))); ok == 0 {
				t.Fatal("ASIO channel query", i, e.lastASIOError())
			}
			t.Logf("ASIO output %d group=%d format=%d name=%s", i+1, ch.Group, ch.Format, strings.TrimRight(string(ch.Name[:]), "\x00"))
		}
		for _, file := range []string{"programme71.wav", "programme714.wav"} {
			old := e.stream
			before := e.PositionSeconds()
			err := e.ReplaceAndPlay(filepath.Join(root, file), false)
			if err == nil || !strings.Contains(err.Error(), "ASIO supports mono or stereo") {
				t.Fatalf("unexpected ASIO result for %s: %v", file, err)
			}
			run(180 * time.Millisecond)
			if e.stream != old || e.Volume() != 0 || !e.IsPlaying() || e.PositionSeconds() <= before {
				t.Fatal("stereo transport lost on rejected source", file)
			}
			t.Log(file, err, "muted stereo transport retained")
		}
	}
	if os.Getenv("AURALUX_ASIO_DUPLEX") == "1" {
		if info.Inputs == 0 {
			t.Fatal("no driver inputs")
		}
		check(e.StartASIOInput(index))
		run(400 * time.Millisecond)
		if !e.IsPlaying() || !e.InputActive() || e.samplesSeen.Load() == 0 {
			t.Fatal("duplex stalled")
		}
		e.Stop()
		n := e.samplesSeen.Load()
		run(300 * time.Millisecond)
		if e.IsPlaying() || e.PositionSeconds() != 0 || e.samplesSeen.Load() <= n {
			t.Fatal("stop lost input clock or leaked output")
		}
		check(e.Play())
		run(300 * time.Millisecond)
		if e.PositionSeconds() < .1 {
			t.Fatal("resume under monitoring stalled")
		}
		if duration := os.Getenv("AURALUX_ASIO_SOAK"); duration != "" {
			d, err := time.ParseDuration(duration)
			if err != nil || d <= 0 {
				t.Fatal("invalid AURALUX_ASIO_SOAK", duration)
			}
			runDuplexSoak(t, e, d, run)
		}
		e.StopInput()
		run(240 * time.Millisecond)
		if !e.IsPlaying() || e.samplesSeen.Load() == 0 {
			t.Fatal("analysis not restored")
		}
		t.Log("duplex stop, resume and analysis return passed")
	}
	pos = e.PositionSeconds()
	check(e.SwitchDevice(system))
	if !e.IsPlaying() || math.Abs(pos-e.PositionSeconds()) > .20 || !e.currentLoop || e.asioInitialized {
		t.Fatal("ASIO to system transport")
	}
	e.Stop()
	check(e.SwitchASIODevice(index))
	run(120 * time.Millisecond)
	if e.IsPlaying() {
		t.Fatal("reopening auto-played")
	}
	check(e.Play())
	run(350 * time.Millisecond)
	if !e.IsPlaying() || e.PositionSeconds() < .1 {
		t.Fatal("reopening stalled")
	}
	t.Log("Windows return and driver reopen passed")
	if media != "" {
		runPhysicalDisconnect(t, e, name, media, pump)
		return
	}
	if os.Getenv("AURALUX_ASIO_RESET") == "1" {
		// Exercise real teardown/rebind, without changing the physical USB link.
		if os.Getenv("AURALUX_ASIO_DUPLEX") == "1" {
			check(e.StartASIOInput(index))
			run(250 * time.Millisecond)
		}
		duplex := e.InputActive()
		token := e.asioSession.Load()
		if token == 0 {
			t.Fatal("driver notification hook unavailable")
		}
		syscall.SyscallN(asioNotifyCallback, 2, uintptr(token))
		if out, in := e.checkDevices(); !out || in != duplex || e.asioInitialized || e.IsPlaying() || e.InputActive() {
			t.Fatal("reset failed")
		}
		saved := e.PositionSeconds()
		check(e.SwitchASIODevice(index))
		if e.IsPlaying() || e.InputActive() || math.Abs(e.PositionSeconds()-saved) > .001 {
			t.Fatal("reset changed transport")
		}
		check(e.Play())
		run(450 * time.Millisecond)
		if !e.IsPlaying() || e.PositionSeconds() < saved+.2 {
			t.Fatal("reset recovery stalled")
		}
		t.Logf("injected reset on real driver: duplex=%v, retained %.4fs, resumed %.4fs", duplex, saved, e.PositionSeconds())
	}
}

// The driver consumes a muted 4s loop. Only counters leave the engine.
func runDuplexSoak(t *testing.T, e *AudioEngine, duration time.Duration, pump func(time.Duration)) {
	t.Helper()
	start := time.Now()
	last, report := start, start
	initialIn, initialOut := e.samplesSeen.Load(), e.outputBlocks.Load()
	in, out := initialIn, initialOut
	var maxGap time.Duration
	var polls int
	ch := e.analysisChans.Load()
	if ch == 0 || e.analysisRate.Load() != 48000 {
		t.Fatal("unexpected ASIO analysis format")
	}
	fmt.Printf("duplex start=%s duration=%s channels=%d rate=48000\n", start.Format(time.RFC3339), duration, ch)
	for time.Since(start) < duration {
		pump(250 * time.Millisecond)
		now := time.Now()
		i, o := e.samplesSeen.Load(), e.outputBlocks.Load()
		polls++
		if !e.IsPlaying() || !e.InputActive() || i <= in || o <= out {
			t.Fatalf("duplex clock stalled at %s samples=%d->%d blocks=%d->%d", now.Sub(start), in, i, out, o)
		}
		maxGap = max(maxGap, now.Sub(last))
		last, in, out = now, i, o
		if polls == 1 || now.Sub(report) >= time.Minute || now.Sub(start) >= duration {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			fmt.Printf("duplex elapsed=%.3f polls=%d inputFrames=%d outputBlocks=%d maxPollMs=%d heapBytes=%d goroutines=%d\n",
				now.Sub(start).Seconds(), polls, (in-initialIn)/uint64(ch), out-initialOut, maxGap.Milliseconds(), m.HeapAlloc, runtime.NumGoroutine())
			report = now
		}
	}
}
