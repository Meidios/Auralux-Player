package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func dawSignal(ms int, dynamic bool) []byte {
	data := silentWAV(48000, 2, ms*48)
	for i := 0; i < ms*48; i++ {
		amp := .25
		if dynamic {
			amp = []float64{.25, .0625, .125, .5, .125, .25}[i/(48000*5)]
		}
		sample := uint16(int16(math.Round(amp * 32768 * math.Sin(float64(i)*math.Pi/24))))
		for ch := 0; ch < 2; ch++ {
			binary.LittleEndian.PutUint16(data[44+i*4+ch*2:], sample)
		}
	}
	return data
}

// Synthetic cases 1-4 in EBU Tech 3342 (2023), table 1.
var lraCases = []struct {
	levels []float64
	want   float64
}{
	{[]float64{-20, -30}, 10},
	{[]float64{-20, -15}, 5},
	{[]float64{-40, -20}, 20},
	{[]float64{-50, -35, -20, -35, -50}, 15},
}

func lraWAV(levels []float64) []byte {
	const frames = 20 * 48000
	data := silentWAV(48000, 2, frames*len(levels))
	for k, db := range levels {
		amp := math.Pow(10, db/20)
		for i := 0; i < frames; i++ {
			sample := uint16(int16(math.Round(amp * 32768 * math.Sin(float64(i%48)*math.Pi/24))))
			offset := 44 + 4*(k*frames+i)
			binary.LittleEndian.PutUint16(data[offset:], sample)
			binary.LittleEndian.PutUint16(data[offset+2:], sample)
		}
	}
	return data
}

// Export exact source bytes and pre-gain results for a separate DAW process.
// Require a new output directory to avoid overwriting any existing sessions.
func TestDAWReferenceExport(t *testing.T) {
	dir := os.Getenv("AURALUX_DAW_EXPORT")
	if dir == "" || os.Getenv("AURALUX_AUDIO_SMOKE") != "1" {
		t.Skip("set AURALUX_DAW_EXPORT to a new directory and AURALUX_AUDIO_SMOKE=1")
	}
	if !filepath.IsAbs(dir) {
		t.Fatal("absolute path required for DAW transfer")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var paths []string
	run := func(name string, data []byte, wantLRA float64) {
		t.Run(name, func(t *testing.T) {
			e := qcEngine(t)
			path := filepath.Join(dir, name+".wav")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			paths = append(paths, path)
			qcDecode(t, e, path, false)
			rate, ch := int(e.sampleRate), int(e.channels)
			buf := make([]float32, rate*ch/100)
			count := (len(data) - 44) / 2
			for left := count; left > 0; left -= len(buf) {
				qcRead(t, e, buf[:min(left, len(buf))])
			}
			m, s, i, lra, tp, ok := e.Loudness()
			l, r, _, _, _ := e.MeterSnapshot()
			if !ok || e.samplesSeen.Load() != uint64(count) {
				t.Fatal("incomplete DSP measurement")
			}
			if wantLRA > 0 && !(math.Abs(float64(lra)-wantLRA) <= 1) {
				t.Errorf("LRA = %.2f, want %.1f ±1 LU", lra, wantLRA)
			}
			t.Logf("DAW,%s,%d,%d,%d,%.5f,%.5f,%.5f,%.5f,%.5f,%.5f,%x", name, rate, ch, count/ch, m, s, i, lra, ampToDB(max(l, r)), tp, sha256.Sum256(data))
		})
	}
	for _, c := range referenceTones() {
		run(c.name, c.wav(), 0)
	}
	for _, ms := range []int{20, 100, 399, 400, 401, 750, 3000} {
		run(fmt.Sprintf("短音效 %dms", ms), dawSignal(ms, false), 0)
	}
	run("dynamic", dawSignal(30000, true), 0)
	for j, c := range lraCases {
		run(fmt.Sprintf("lra%d", j+1), lraWAV(c.levels), c.want)
	}
	if t.Failed() {
		return
	}
	files := remoteDropPaths(t, paths, nil)
	if err := os.WriteFile(filepath.Join(dir, "sources.txt"), []byte(strings.Join(files, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

// Consume the actual IDataObject payload through the Windows Shell API.
// Neither the system clipboard nor a simulated mouse gesture is involved.
func dawDropPaths(t *testing.T, paths []string) []string {
	t.Helper()
	data := newFileDataObject(dropFilesBytes(paths))
	defer dataRelease(data.ptr())
	return readDropObject(t, data.ptr(), paths)
}
func readDropObject(t *testing.T, obj uintptr, paths []string) []string {
	t.Helper()
	format := formatEtc{CfFormat: CF_HDROP, DwAspect: DVASPECT_CONTENT, Tymed: TYMED_HGLOBAL}
	var medium stgMedium
	// The Go COM callback may grow the caller's stack during GetData.
	var pinned runtime.Pinner
	pinned.Pin(&format)
	pinned.Pin(&medium)
	defer pinned.Unpin()
	vtable := *(*uintptr)(unsafe.Pointer(obj))
	getData := *(*uintptr)(unsafe.Pointer(vtable + 3*unsafe.Sizeof(obj)))
	hr, _, _ := syscall.SyscallN(getData, obj, uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(&medium)))
	if hr != hrSOK || medium.Value == 0 || medium.Tymed != TYMED_HGLOBAL {
		t.Fatalf("GetData hr=%x, medium=%+v", hr, medium)
	}
	defer modOle32.NewProc("ReleaseStgMedium").Call(uintptr(unsafe.Pointer(&medium)))
	n, _, _ := procDragQueryFileW.Call(medium.Value, 0xffffffff, 0, 0)
	if int(n) != len(paths) {
		t.Fatalf("Shell reported %d paths", n)
	}
	var got []string
	for i := uintptr(0); i < n; i++ {
		size, _, _ := procDragQueryFileW.Call(medium.Value, i, 0, 0)
		buf := make([]uint16, size+1)
		procDragQueryFileW.Call(medium.Value, i, uintptr(unsafe.Pointer(&buf[0])), size+1)
		got = append(got, syscall.UTF16ToString(buf))
	}
	if !slices.Equal(paths, got) {
		t.Fatalf("Shell path/order mismatch: %q vs %q", got, paths)
	}
	return got
}

func TestDAWFileList(t *testing.T) {
	dawDropPaths(t, []string{"D:\\音效 02\\尾音.wav", "D:\\音效 01\\攻击.wav"})
}

func TestShortAndDynamicMeters(t *testing.T) {
	for _, ms := range []int{20, 100, 399, 400, 401, 750, 3000, 30000} {
		t.Run(fmt.Sprintf("%dms", ms), func(t *testing.T) {
			e := qcEngine(t)
			path := filepath.Join(t.TempDir(), "短音效 01.wav")
			dynamic := ms == 30000
			if err := os.WriteFile(path, dawSignal(ms, dynamic), 0600); err != nil {
				t.Fatal(err)
			}
			qcDecode(t, e, path, false)
			buf := make([]float32, 960)
			for left := ms * 96; left > 0; left -= len(buf) {
				qcRead(t, e, buf[:min(left, len(buf))])
			}
			_, _, i, lra, tp, ok := e.Loudness()
			if !ok || e.samplesSeen.Load() != uint64(ms*96) {
				t.Fatal("incomplete DSP measurement")
			}
			near := func(value float32, target, tolerance float64) bool {
				return math.Abs(float64(value)-target) <= tolerance
			}
			if dynamic {
				// Independent 10 Hz S series: 271 windows, P10 -22.03483, P95 -6.01388.
				if !near(i, -10.9, .2) || !near(lra, 16.02095, .011) || !near(tp, -6.02, .3) {
					t.Fatalf("I=%f LRA=%f TP=%f", i, lra, tp)
				}
			} else if !near(tp, -12.04, .3) || (ms < 400 && !math.IsInf(float64(i), -1)) || (ms >= 400 && !near(i, -12.04, .2)) {
				t.Fatalf("I=%f TP=%f", i, tp)
			}
		})
	}
}

func TestShortClipBetweenTicks(t *testing.T) {
	e := qcEngine(t)
	path := filepath.Join(t.TempDir(), "20ms.wav")
	if err := os.WriteFile(path, dawSignal(20, false), 0600); err != nil {
		t.Fatal(err)
	}
	a := &App{engine: e}
	a.engineReady.Store(true)
	a.minimized = true
	if err := e.ReplaceAndPlay(path, false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for e.IsPlaying() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if e.IsPlaying() || e.samplesSeen.Load() != 1920 {
		t.Fatal("20ms playback incomplete", e.samplesSeen.Load())
	}
	a.onTick(1)
	a.onTick(2)
	items := a.meterItems()
	if items[0].value != "-12.0" || items[1].value != "-12.0" || items[2].value != "<400" || items[2].unit != "ms" || items[5].value != "<3.1" || items[4].value != "-25.1" {
		t.Fatalf("missed final 20ms readings: %+v", items)
	}
}

func TestSamplePeakBetweenCardRefreshes(t *testing.T) {
	e := qcEngine(t)
	a := &App{engine: e}
	a.engineReady.Store(true)
	a.minimized = true
	a.meterDisplayInit = true
	a.meterDisplayPeak = -30
	e.inputActive.Store(true)
	e.peakLBits.Store(math.Float32bits(.5))
	for tick := uint64(1); tick <= 6; tick++ {
		a.onTick(tick)
	}
	if math.Abs(float64(a.meterDisplayPeak)+6.0206) > .001 {
		t.Fatalf("inter-frame sample peak %.4f dBFS", a.meterDisplayPeak)
	}
	for tick := uint64(7); tick <= 12; tick++ {
		a.onTick(tick)
	}
	if a.meterDisplayPeak >= -6.021 {
		t.Fatal("sample peak did not release")
	}
	e.inputActive.Store(false)
}

// Only run with the 2.5 s muted master generated by daw_acceptance.lua.
func TestDAWRenderReturn(t *testing.T) {
	path := os.Getenv("AURALUX_DAW_RETURN")
	if path == "" {
		t.Skip("set AURALUX_DAW_RETURN to the isolated REAPER render")
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != "回传 01.wav" {
		t.Fatal("unexpected render path")
	}
	t.Setenv("APPDATA", t.TempDir())
	e := qcEngine(t)
	a := newWorkspace()
	defer a.releaseGraphics()
	if _, err := os.Stat(a.playlistStatePath()); !os.IsNotExist(err) {
		t.Fatal("requires an isolated test executable with no existing playlist")
	}
	a.hwnd, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, getModuleHandle(), 0)
	if a.hwnd == 0 {
		t.Fatal("message-only window unavailable")
	}
	defer procDestroyWindow.Call(a.hwnd)
	a.engine = e
	a.engineReady.Store(true)
	procPeekMessageForQA := modUser32.NewProc("PeekMessageW")
	for n := 0; n < 2; n++ {
		if n == 0 {
			h := buildHDROPHandle(dropFilesBytes([]string{path}))
			if h == 0 {
				t.Fatal("no HDROP")
			}
			a.onDrop(h) // consumes the handle
		} else {
			if !oleInitialize() {
				t.Fatal("OLE")
			}
			defer modOle32.NewProc("OleUninitialize").Call()
			if !a.registerFileTarget() {
				t.Fatal("register return window")
			}
			defer a.revokeFileTarget()
			data := newFileDataObject(dropFilesBytes([]string{path}))
			defer dataRelease(data.ptr())
			deliverTestDrop(t, data.ptr())
		}
		rate, ch := e.StreamInfo()
		if a.currentTrackPath() != path || len(a.playbackPlaylist().Tracks) != 1 || rate != 48000 || ch != 2 || math.Abs(e.DurationSeconds()-2.5) > .5/48000 || !e.IsPlaying() || e.Volume() != 0 {
			t.Fatalf("wrong render import %d: %s %d/%d %.6f", n, a.currentTrackPath(), rate, ch, e.DurationSeconds())
		}
		var msg MSG
		deadline := time.Now().Add(5 * time.Second)
		for {
			if ok, _, _ := procPeekMessageForQA.Call(uintptr(unsafe.Pointer(&msg)), a.hwnd, msgWaveReady, msgWaveReady, 1); ok != 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("waveform timeout")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if len(a.waveform) == 0 || a.spectrogramError != "" {
			t.Fatal("missing visuals", a.spectrogramError)
		}
		t.Logf("%s: 48 kHz stereo 2.500 s, tracks=1, waveform=%d cached=%v", []string{"WM_DROPFILES", "OLE IDropTarget"}[n], len(a.waveform), a.waveCacheHit)
	}
}
