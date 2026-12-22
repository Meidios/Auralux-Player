package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Compile only inside the temporary test runtime. Never install the fixture,
// replace a shipped DLL, or select a device without verifying the test export.
func TestASIORecoveryFixture(t *testing.T) {
	compiler := os.Getenv("AURALUX_TEST_CL")
	if compiler == "" || os.Getenv("AURALUX_AUDIO_SMOKE") != "1" {
		t.Skip("requires x64 MSVC cl.exe (AURALUX_TEST_CL) and AURALUX_AUDIO_SMOKE=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir := t.TempDir()
	for _, name := range []string{"bass.dll", "bassloud.dll"} {
		data, err := os.ReadFile(filepath.Join("runtime", name))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	src, err := filepath.Abs("testdata/asio_fixture.c")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(compiler, "/nologo", "/LD", "/GS-", "/Febassasio.dll", src, "/link", "/NOENTRY", "/NODEFAULTLIB")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(compiler)+";"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture build %s: %v", out, err)
	}
	e := newAudioEngine()
	if err = e.Load(dir, 0); err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if !e.ASIOAvailable() {
		t.Fatal("fixture unavailable")
	}
	disconnect, err := e.asioDLL.FindProc("FixtureDisconnect")
	if err != nil {
		t.Fatal("unverified ASIO fixture", err)
	}
	e.SetVolume(0)
	path := filepath.Join(dir, "loop.wav")
	if err = os.WriteFile(path, silentWAV(48000, 2, 48000*8), 0600); err != nil {
		t.Fatal(err)
	}
	if err = e.ReplaceAndPlay(path, true); err != nil {
		t.Fatal(err)
	}
	e.SeekSeconds(1.5)
	system, original := e.CurrentDevice(), e.stream
	failures := []string{"", "connect ASIO output", "start ASIO output", "initialize ASIO device"}
	for device := 1; device <= 3; device++ {
		err = e.SwitchASIODevice(device)
		if err == nil || !strings.Contains(err.Error(), failures[device]) || e.stream != original || !e.IsPlaying() || e.OutputMode() != OUTPUT_SYSTEM || e.asioInitialized || e.PositionSeconds() < 1.49 {
			t.Fatalf("system -> %d: %v", device, err)
		}
		t.Logf("system -> %d: retained Windows stream after %v", device, err)
	}
	if err = e.SwitchASIODevice(0); err != nil {
		t.Fatal(err)
	}
	original = e.stream
	pos := e.PositionSeconds()
	for device := 1; device <= 3; device++ {
		err = e.SwitchASIODevice(device)
		if err == nil || !strings.Contains(err.Error(), failures[device]) || e.stream != original || !e.IsPlaying() || e.CurrentASIODevice() != 0 || e.PositionSeconds() != pos || !e.currentLoop || e.Volume() != 0 {
			t.Fatalf("ASIO -> %d: %v", device, err)
		}
		t.Logf("ASIO -> %d: %v", device, err)
	}
	if err = e.SwitchASIODevice(4); err != nil || e.CurrentASIODevice() != 4 || !e.IsPlaying() {
		t.Fatal("second driver", err)
	}
	rejectInput, err := e.asioDLL.FindProc("FixtureRejectInput")
	if err != nil {
		t.Fatal(err)
	}
	rejectInput.Call(1)
	if err = e.StartASIOInput(4); err == nil || !e.IsPlaying() || e.InputActive() || e.stream != original || e.dspChannel != e.stream {
		t.Fatal("failed input bind interrupted playback", err)
	}
	rejectInput.Call(0)
	if err = e.PlayPause(); err != nil {
		t.Fatal(err)
	}
	if err = e.StartASIOInput(4); err != nil || e.IsPlaying() || !e.InputActive() {
		t.Fatal("input start changed paused state", err)
	}
	if err = e.PlayPause(); err != nil || !e.IsPlaying() {
		t.Fatal("resume while monitoring", err)
	}
	e.StopInput()
	if err = e.StartASIOInput(4); err != nil {
		t.Fatal(err)
	}
	e.Stop()
	if running, _, _ := e.pASIOIsStarted.Call(); running == 0 || !e.InputActive() || e.IsPlaying() {
		t.Fatal("Stop interrupted monitoring")
	}
	if err = e.Play(); err != nil || !e.IsPlaying() {
		t.Fatal("duplex resume", err)
	}
	e.SeekSeconds(2.25)
	disconnect.Call(1)
	if output, input := e.checkDevices(); !output || !input || e.IsPlaying() || e.InputActive() {
		t.Fatal("shared driver disconnect")
	}
	if output, input := e.checkDevices(); output || input {
		t.Fatal("duplicate disconnect")
	}
	if err = e.SwitchASIODevice(0); err == nil || !e.outputInterrupted || e.OutputMode() != OUTPUT_ASIO || e.stream != original || e.PositionSeconds() != 2.25 {
		t.Fatal("both drivers offline", err)
	}
	disconnect.Call(0)
	if err = e.SwitchASIODevice(4); err != nil || e.outputInterrupted || e.IsPlaying() || e.PositionSeconds() != 2.25 {
		t.Fatal("explicit retry", err)
	}
	if err = e.Play(); err != nil {
		t.Fatal(err)
	}
	if err = e.ASIOControlPanel(); err != nil || !e.IsPlaying() || e.PositionSeconds() != 2.25 {
		t.Fatal("control panel restore", err)
	}
	if err = e.SwitchDevice(system); err != nil || !e.IsPlaying() || e.PositionSeconds() < 2.24 || !e.currentLoop || e.asioInitialized {
		t.Fatal("back to Windows output", err)
	}
	e.Stop()
	if err = e.SwitchASIODevice(0); err != nil {
		t.Fatal(err)
	}
	if err = e.StartASIOInput(0); err != nil || e.IsPlaying() {
		t.Fatal("opening IN started the stopped track", err)
	}
	if err = e.Open(path, true); err != nil || e.IsPlaying() || !e.InputActive() {
		t.Fatal("opening a file started playback or dropped input", err)
	}
	if running, _, _ := e.pASIOIsStarted.Call(); running == 0 {
		t.Fatal("opening a file stopped the input clock")
	}
	if err = e.Play(); err != nil || !e.IsPlaying() {
		t.Fatal("resume after Open", err)
	}
	e.StopInput()
	if err = e.SwitchDevice(system); err != nil {
		t.Fatal(err)
	}
	e.Stop()
	if err = e.StartASIOInput(0); err != nil {
		t.Fatal(err)
	}
	if err = e.SwitchASIODevice(0); err != nil || e.IsPlaying() || !e.InputActive() {
		t.Fatal("output selection started the stopped track", err)
	}
	if err = e.Play(); err != nil || !e.IsPlaying() {
		t.Fatal("play after input-first startup", err)
	}
	notify, err := e.asioDLL.FindProc("FixtureNotify")
	if err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 5; round++ {
		if err = e.StartASIOInput(0); err != nil {
			t.Fatal(err)
		}
		notify.Call(0, 1)
		if out, in := e.checkDevices(); out || in {
			t.Fatal("unexpected reset on rate notification")
		}
		pos := e.PositionSeconds()
		if ok, _, _ := notify.Call(0, 2); ok == 0 {
			t.Fatal("reset callback missing")
		}
		if !e.asioInitialized {
			t.Fatal("driver freed in callback")
		}
		if e.MatchesPlaybackEnd(e.streamGeneration, e.stream) {
			t.Fatal("pending reset allowed a track change before device polling")
		}
		if out, in := e.checkDevices(); !out || !in || e.asioInitialized || e.InputActive() || e.IsPlaying() {
			t.Fatal("reset missed")
		}
		if out, in := e.checkDevices(); out || in {
			t.Fatal("duplicate reset")
		}
		if e.Play() == nil || e.MatchesPlaybackEnd(e.streamGeneration, e.stream) {
			t.Fatal("transport active during disconnect")
		}
		if err = e.SwitchASIODevice(0); err != nil || e.IsPlaying() || e.PositionSeconds() != pos {
			t.Fatal("unsafe restart", err)
		}
		if err = e.Play(); err != nil {
			t.Fatal(err)
		}
		notify.Call(1, 2)
		if out, in := e.checkDevices(); out || in || !e.IsPlaying() {
			t.Fatal("stale callback broke new session")
		}
	}
	// A hung driver can report running while consuming no output buffers.
	e.asioOutputWatch = asioWatch{seen: e.outputBlocks.Load(), since: time.Now().Add(-3 * time.Second), polls: 3}
	if out, in := e.checkDevices(); !out || in || e.asioInitialized {
		t.Fatal("output stall missed")
	}
	if err = e.SwitchDevice(system); err != nil || e.IsPlaying() {
		t.Fatal("system recovery", err)
	}
	if err = e.StartASIOInput(0); err != nil {
		t.Fatal(err)
	}
	e.asioInputWatch = asioWatch{seen: e.samplesSeen.Load(), since: time.Now().Add(-3 * time.Second), polls: 3}
	if out, in := e.checkDevices(); out || !in || e.asioInitialized || e.outputInterrupted {
		t.Fatal("input stall affected Windows output")
	}
	t.Log("5 resets, stale notifications, stalled output and input verified")
	t.Log("duplex stop/resume, simultaneous loss, failed rollback, manual retry and return to Windows verified")
}

func TestASIOClockWatch(t *testing.T) {
	var w asioWatch
	now := time.Now()
	check := func(seconds int, active bool, n uint64, want bool) {
		t.Helper()
		if got := w.stalled(now.Add(time.Duration(seconds)*time.Second), active, n); got != want {
			t.Fatalf("t=%d, got stall %v", seconds, got)
		}
	}
	check(0, true, 1, false)
	check(10, true, 1, false)
	check(11, true, 2, false)
	check(12, false, 2, false)
	check(40, true, 2, false)
	check(41, true, 2, false)
	check(42, true, 2, false)
	check(43, true, 2, true)
	check(44, true, 3, false)
}
