package main

import (
	"crypto/sha256"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

func TestWaveSpeakerMask(t *testing.T) {
	var header [40]byte
	for i, v := range []uint32{0x6fffe, 48000, 0, 0, 22, 0x3f, 1, 0x100000, 0xaa000080, 0x719b3800} {
		binary.LittleEndian.PutUint32(header[i*4:], v)
	}
	for _, pos := range []int{0, 2, 16, 24, 28, 32, 36} {
		bad := header
		bad[pos]--
		if waveSpeakerMask(unsafe.Pointer(&bad[0]), 6) != 0 {
			t.Fatal("accepted invalid header", pos)
		}
	}
	for _, format := range []byte{1, 3} {
		header[24] = format
		if waveSpeakerMask(unsafe.Pointer(&header[0]), 6) != 0x3f {
			t.Fatal(format)
		}
	}
}

func TestSpeakerWeights(t *testing.T) {
	for mask, want := range map[uint32][]float64{
		0xb: {1, 1, 0}, 0x7: {1, 1, 1},
		0x3f: {1, 1, 1, 0, 1.41, 1.41}, 0x60f: {1, 1, 1, 0, 1.41, 1.41},
		0x63f: {1, 1, 1, 0, 1, 1, 1.41, 1.41}, 0xff: {1, 1, 1, 0, 1.41, 1.41, 1, 1},
		0x2d63f: {1, 1, 1, 0, 1, 1, 1.41, 1.41, 1, 1, 1, 1},
	} {
		w, ok := speakerWeights(mask, len(want))
		if !ok || !slices.Equal(w[:len(want)], want) {
			t.Fatalf("%x = %v", mask, w)
		}
	}
	for _, pair := range [][2]uint32{{0, 6}, {0x3f, 8}, {0x3ffff, 19}, {0x807, 5}, {0x13, 3}, {0x40007, 4}, {0x80000007, 4}} {
		if newMappedMeter(48000, pair[1], pair[0]) != nil {
			t.Fatal(pair)
		}
	}
}

func TestSurroundGates(t *testing.T) {
	const rate, ch = 48000, 8
	m := newMappedMeter(rate, ch, 0x63f)
	pcm := make([]float32, rate*31/10*ch)
	for i := 0; i < len(pcm); i += ch {
		pcm[i+7] = float32(.1 * math.Sin(2*math.Pi*997*float64(i/ch)/rate))
		pcm[i+3] = 1
	}
	m.push(pcm[:ch*480])
	mm, ss, ii := m.surround.read()
	if math.IsInf(float64(mm), 0) || math.IsInf(float64(ss), 0) || !math.IsInf(float64(ii), -1) {
		t.Fatal(mm, ss, ii)
	}
	end := len(pcm) - ch
	for i := 480 * ch; i < end; i += 137 * ch {
		m.push(pcm[i:min(i+137*ch, end)])
	}
	if _, kept := m.reading(); kept != 1 || !measuredWindow(uint64(end), rate, ch, true).shortLRA {
		t.Fatal(kept)
	}
	m.push(pcm[end:])
	if lra, kept := m.reading(); kept != 2 || lra != 0 || measuredWindow(uint64(len(pcm)), rate, ch, true).shortLRA {
		t.Fatal(kept, lra)
	}
	_, _, ii = m.surround.read()
	if !(math.Abs(float64(ii)-(-23.01+10*math.Log10(1.41))) < .02) {
		t.Fatal(ii)
	}
	if alloc := testing.AllocsPerRun(20, func() { m.push(pcm[:ch*4800]) }); alloc != 0 {
		t.Fatal(alloc)
	}
}

func BenchmarkSurround714(b *testing.B) {
	m := newMappedMeter(48000, 12, 0x2d63f)
	pcm := make([]float32, 480*12)
	for i := range pcm {
		pcm[i] = float32(math.Sin(float64(i)))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for j := 0; j < b.N; j++ {
		m.push(pcm)
	}
}

func TestSurroundSwitch(t *testing.T) {
	dir := os.Getenv("AURALUX_SURROUND_WAV")
	if dir == "" {
		t.Skip("set AURALUX_SURROUND_WAV")
	}
	e := qcEngine(t)
	plain := filepath.Join(t.TempDir(), "plain.wav")
	if err := os.WriteFile(plain, silentWAV(48000, 6, 192000), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path           string
		legacy, silent bool
	}{
		{filepath.Join(dir, "home71_7.wav"), false, false},
		{plain, true, true},
		{filepath.Join(dir, "lfe21_2.wav"), false, true},
		{filepath.Join(dir, "back51_4.wav"), false, false},
	} {
		qcDecode(t, e, test.path, false)
		qcRead(t, e, make([]float32, 48000*4*e.channels))
		v := readLoudness(e)
		if v.window.legacyLRA != test.legacy || (e.rangeMeter.Load() == nil) != test.legacy || (!test.legacy && (v.window.validLRA == test.silent || math.IsInf(float64(v.i), -1) != test.silent)) {
			t.Fatal(test.path, v)
		}
		e.freeStreamLocked()
		if e.rangeMeter.Load() != nil {
			t.Fatal("stale meter")
		}
	}
}

func TestSurroundFiles(t *testing.T) {
	dir := os.Getenv("AURALUX_SURROUND_WAV")
	if dir == "" {
		t.Skip("set AURALUX_SURROUND_WAV to generated WAV directory")
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.wav"))
	if err != nil || len(paths) == 0 || !filepath.IsAbs(dir) {
		t.Fatal(dir, err)
	}
	for _, path := range paths {
		id := strings.TrimSuffix(filepath.Base(path), ".wav")
		t.Run(id, func(t *testing.T) { measureSurround(t, id, path) })
	}
}

func measureSurround(t *testing.T, id, path string) {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.New()
	_, err = io.Copy(sum, f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	e := qcEngine(t)
	qcDecode(t, e, path, false)
	rate, ch := e.sampleRate, e.channels
	meter := e.rangeMeter.Load()
	if meter == nil || meter.surround == nil || e.Volume() != 0 || rate%10 != 0 || e.totalBytes == 0 || e.totalBytes%uint64(4*ch) != 0 {
		t.Fatal("unexpected surround stream", rate, ch)
	}
	mask := e.analysisMask
	samples := e.totalBytes / 4
	buf := make([]float32, rate/10*ch)
	maxM, maxS := float32(math.Inf(-1)), float32(math.Inf(-1))
	// Check interleaved sample order against a second decoder for native fixtures.
	checkPCM := filepath.Ext(id) != ""
	pcm := sha256.New()
	if checkPCM {
		// qcRead returns post-volume samples. This stream is decode-only,
		// without a device. Live playback uses a separate muted engine.
		e.SetVolume(1)
	}
	for left := samples; left > 0; {
		n := min(uint64(len(buf)), left)
		qcRead(t, e, buf[:n])
		if checkPCM {
			if err := binary.Write(pcm, binary.LittleEndian, buf[:n]); err != nil {
				t.Fatal(err)
			}
		}
		left -= n
		v := readLoudness(e)
		maxM = max(maxM, v.m)
		maxS = max(maxS, v.s)
	}
	v := readLoudness(e)
	_, kept := meter.reading()
	if e.samplesSeen.Load() != samples || v.window.legacyLRA || v.window.validLRA != (kept >= 2) || v.window.shortLRA {
		t.Fatal("invalid DSP coverage or timing", v)
	}
	if checkPCM {
		t.Logf("NATIVE_PCM,%s,%x", id, pcm.Sum(nil))
	}
	t.Logf("SURROUND,%s,%d,%d,%d,%#x,%.6f,%.6f,%.6f,%.6f,%.6f,%d,%t,%.6f,%.6f,%x", id, rate, ch, samples/uint64(ch), mask, v.m, v.s, v.i, v.tp, v.lra, kept, v.window.validLRA, maxM, maxS, sum.Sum(nil))
	l, r, _, _, _ := e.MeterSnapshot()
	e.ResetMeters()
	if fresh := e.rangeMeter.Load(); fresh == nil || fresh == meter || fresh.surround == nil || !math.IsInf(float64(readLoudness(e).i), -1) || readLoudness(e).window.validLRA {
		t.Fatal("reset")
	}
	if os.Getenv("AURALUX_SURROUND_REALTIME") == "1" && (id == "back51_step" || id == "home71_mix48000" || id == "programme71.wav" || id == "programme714.wav" || id == "voice71.flac" || id == "float51.wav") {
		e.Close()
		verifyLiveProgram(t, id, path, samples, v, ampToDB(max(l, r)))
	}
}
