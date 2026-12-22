package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

func TestFLACLayout(t *testing.T) {
	for n, want := range []uint32{0, 0, 0, 7, 0x33, 0x37, 0x3f, 0x70f, 0x63f, 0} {
		if got := flacSpeakerMask(uint32(n), nil); got != want {
			t.Fatalf("%d: %x", n, got)
		}
	}
	const key = "WAVEFORMATEXTENSIBLE_CHANNEL_MASK="
	for tags, want := range map[string]uint32{
		"ENCODER=test": 7,
		"title=track\x00" + strings.ToLower(key) + "0X000B\x00artist=test": 11,
		key + "0x0": 0, key + "0x3f": 0, key + "0x7z": 0, key + "7": 0, key + "0x": 0, key + "0x100000007": 0,
		key + "0x7\x00" + key + "0xb": 0, strings.Repeat("a", 256<<10): 0,
	} {
		b := []byte(tags + "\x00\x00")
		if got := flacSpeakerMask(3, unsafe.Pointer(&b[0])); got != want {
			t.Fatalf("%.80q: %x", tags, got)
		}
	}
}

func TestImmersiveFiles(t *testing.T) {
	dir := os.Getenv("AURALUX_IMMERSIVE_DIR")
	if dir == "" {
		t.Skip("set AURALUX_IMMERSIVE_DIR to staged native programmes")
	}
	if !filepath.IsAbs(dir) {
		t.Fatal("expected absolute fixture directory")
	}
	for _, name := range []string{"programme71.wav", "programme714.wav", "swapped714.wav"} {
		t.Run(name, func(t *testing.T) { measureSurround(t, name, filepath.Join(dir, name)) })
	}
	t.Run("unlabelled", func(t *testing.T) {
		e := qcEngine(t)
		qcDecode(t, e, filepath.Join(dir, "plain", "unlabelled.wav"), false)
		if e.analysisMask != 0 || e.channels != 12 || e.sampleRate != 48000 || e.totalBytes != 60*48000*12*4 {
			t.Fatal("unexpected plain 12-channel stream", e.analysisMask, e.channels, e.sampleRate, e.totalBytes)
		}
		buf := make([]float32, 4800*12)
		for i := 0; i < 600; i++ {
			qcRead(t, e, buf)
		}
		v := readLoudness(e)
		if !v.window.legacyLRA || e.samplesSeen.Load() != 60*48000*12 {
			t.Fatal("unexpected fallback or coverage")
		}
		t.Logf("UNLABELLED,12,0x0,legacy,I=%.6f,LRA=%.6f,TP=%.6f", v.i, v.lra, v.tp)
	})
}

func TestNativeFiles(t *testing.T) {
	dir := os.Getenv("AURALUX_NATIVE_DIR")
	if dir == "" {
		t.Skip("set AURALUX_NATIVE_DIR to staged WAV and FLAC files")
	}
	files, err := os.ReadDir(dir)
	if err != nil || !filepath.IsAbs(dir) {
		t.Fatal(dir, err)
	}
	count := 0
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f.Name()))
		if !f.Type().IsRegular() || (ext != ".wav" && ext != ".flac") {
			continue
		}
		count++
		t.Run(f.Name(), func(t *testing.T) { measureSurround(t, f.Name(), filepath.Join(dir, f.Name())) })
	}
	if count == 0 {
		t.Fatal("no test files")
	}
}

// Reuse one engine across explicit, invalid and absent masks.
func TestFLACSwitch(t *testing.T) {
	dir := os.Getenv("AURALUX_NATIVE_DIR")
	if dir == "" {
		t.Skip("set AURALUX_NATIVE_DIR")
	}
	e := qcEngine(t)
	for _, tc := range []struct {
		file string
		want uint32
	}{
		{"explicit51.flac", 0x60f}, {"../isolated/0x0.flac", 0}, {"voice71.flac", 0x63f},
		{"../isolated/broken.flac", 0}, {"../isolated/0x7.flac", 0}, {"../isolated/0x63f.flac", 0},
		{"lfe21_2.flac", 0xb}, {"front30_2.flac", 7}, {"wide71_7.flac", 0xff},
	} {
		qcDecode(t, e, filepath.Join(dir, tc.file), false)
		qcRead(t, e, make([]float32, 4800*e.channels))
		if e.analysisMask != tc.want || (e.rangeMeter.Load() == nil) != (tc.want == 0) || readLoudness(e).window.legacyLRA != (tc.want == 0) {
			t.Fatalf("%s: got mask %#x", tc.file, e.analysisMask)
		}
		e.freeStreamLocked()
		if e.analysisMask != 0 {
			t.Fatal("stale layout")
		}
	}
}
