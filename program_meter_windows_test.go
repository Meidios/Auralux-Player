package main

import (
	"crypto/sha256"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Only read WAVs explicitly staged in the test directory. Never emit PCM or
// original library paths. Read in 10 ms blocks and include the partial tail.
func TestProgramMeters(t *testing.T) {
	dir := os.Getenv("AURALUX_PROGRAM_WAV")
	if dir == "" {
		t.Skip("set AURALUX_PROGRAM_WAV to a staged PCM directory")
	}
	if !filepath.IsAbs(dir) || os.Getenv("AURALUX_AUDIO_SMOKE") != "1" {
		t.Fatal("expected absolute path and AURALUX_AUDIO_SMOKE=1")
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, file := range files {
		if !file.Type().IsRegular() || !strings.EqualFold(filepath.Ext(file.Name()), ".wav") {
			continue
		}
		count++
		id := strings.TrimSuffix(file.Name(), filepath.Ext(file.Name()))
		t.Run(id, func(t *testing.T) {
			path := filepath.Join(dir, file.Name())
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
			if !useRangeMeter(rate, ch) || rate%100 != 0 || e.totalBytes == 0 || e.totalBytes == ^uint64(0) || e.totalBytes%uint64(4*ch) != 0 {
				t.Fatal("unexpected PCM format or length")
			}
			buf := make([]float32, rate/100*ch)
			samples := e.totalBytes / 4
			var shortTerm []float64
			for left := samples; left > 0; {
				n := min(left, uint64(len(buf)))
				qcRead(t, e, buf[:n])
				left -= n
				// 3 s full windows, spaced 100 ms apart. This is a diagnostic
				// on the DSP timeline, independent of the UI refresh rate.
				frames := (samples - left) / uint64(ch)
				if frames >= 3*uint64(rate) && frames%uint64(rate/10) == 0 {
					shortTerm = append(shortTerm, float64(readLoudness(e).s))
				}
			}
			_, _, i, lra, tp, ok := e.Loudness()
			l, r, _, _, _ := e.MeterSnapshot()
			if !ok || e.samplesSeen.Load() != samples || math.IsNaN(float64(i)) || math.IsNaN(float64(tp)) {
				t.Fatal("incomplete measurement")
			}
			v := readLoudness(e)
			if len(shortTerm) > 0 {
				one, slow := rangeAtCadence(shortTerm, 10)
				ten, fast := rangeAtCadence(shortTerm, 1)
				got, kept := e.rangeMeter.Load().reading()
				if int(kept) != ten || ten >= 2 && !(math.Abs(float64(got)-fast) <= .011) {
					t.Fatalf("10 Hz gated windows %d/%d, LRA %.5f/%.5f", kept, ten, got, fast)
				}
				if v.window.validLRA != (ten >= 2) {
					t.Fatal("LRA availability mismatch")
				}
				t.Logf("CADENCE,%s,%d,%.5f,%d,%.5f", id, one, slow, ten, fast)
			}
			t.Logf("PROGRAM,%s,%d,%d,%d,%.6f,%.6f,%.6f,%.6f,%t,%t,%t,%x", id, rate, ch, samples/uint64(ch), i, lra, ampToDB(max(l, r)), tp, v.window.shortI, v.window.shortLRA, v.window.validLRA, sum.Sum(nil))
			if os.Getenv("AURALUX_PROGRAM_REALTIME") == "1" {
				e.Close()
				verifyLiveProgram(t, id, path, samples, v, ampToDB(max(l, r)))
			}
		})
	}
	if count == 0 {
		t.Fatal("no WAV files")
	}
}

// EBU Tech 3342 section 5, using only the live programme (no appended tail).
func rangeAtCadence(levels []float64, step int) (int, float64) {
	var kept []float64
	var energy float64
	for i := 0; i < len(levels); i += step {
		x := levels[i]
		if x >= -70 {
			kept = append(kept, x)
			energy += math.Pow(10, x/10)
		}
	}
	if len(kept) == 0 {
		return 0, math.NaN()
	}
	gate := 10*math.Log10(energy/float64(len(kept))) - 20
	kept = slices.DeleteFunc(kept, func(x float64) bool { return x < gate })
	slices.Sort(kept)
	last := float64(len(kept) - 1)
	return len(kept), kept[int(math.Round(last*.95))] - kept[int(math.Round(last*.10))]
}

func TestRangeCadence(t *testing.T) {
	for _, tc := range []struct {
		in      []float64
		step, n int
		want    float64
	}{
		{[]float64{-23, -70, -80, -33}, 1, 2, 10},
		{[]float64{-20, -30, -40}, 2, 2, 20},
		{[]float64{-30, -80, -90}, 1, 1, 0},
	} {
		if n, r := rangeAtCadence(tc.in, tc.step); n != tc.n || math.Abs(r-tc.want) > 1e-6 || math.IsNaN(r) {
			t.Fatal(tc, n, r)
		}
	}
	if n, r := rangeAtCadence([]float64{-90}, 1); n != 0 || !math.IsNaN(r) {
		t.Fatal(n, r)
	}
}

// Check the final, pre-gain reading against the same WAV decoded offline.
// No UI meter reset or seek during this run.
func verifyLiveProgram(t *testing.T, id, path string, samples uint64, ref loudnessReading, peak float32) {
	t.Helper()
	e := qcEngine(t)
	if e.Volume() != 0 {
		t.Fatal("muted playback required")
	}
	if name := os.Getenv("AURALUX_LIVE_ENDPOINT"); name != "" {
		index := -1
		for _, device := range e.Devices() {
			if strings.EqualFold(name, device.Name) {
				if index >= 0 {
					t.Fatal("ambiguous render endpoint")
				}
				index = device.Index
			}
		}
		if index < 0 {
			t.Fatal("requested render endpoint unavailable", name)
		}
		if err := e.SwitchDevice(index); err != nil {
			t.Fatal(err)
		}
		if e.CurrentDevice() != index || e.Volume() != 0 {
			t.Fatal("render endpoint or mute mismatch")
		}
		t.Log("Muted render endpoint", index, name)
	}
	if err := e.ReplaceAndPlay(path, false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Duration((e.DurationSeconds() + 5) * float64(time.Second)))
	for e.IsPlaying() && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	got := readLoudness(e)
	l, r, _, _, _ := e.MeterSnapshot()
	sp := ampToDB(max(l, r))
	t.Logf("LIVE,%s,%d,%.6f,%.6f,%.6f,%.6f", id, e.samplesSeen.Load(), got.i, got.lra, sp, got.tp)
	if e.IsPlaying() || e.samplesSeen.Load() != samples || got.window != ref.window {
		t.Fatal("real-time coverage mismatch")
	}
	for _, pair := range [][2]float32{{got.i, ref.i}, {got.tp, ref.tp}, {got.lra, ref.lra}, {sp, peak}} {
		if pair[0] != pair[1] && !(math.Abs(float64(pair[0]-pair[1])) < .001) {
			t.Fatalf("real-time vs offline delta: %v", pair)
		}
	}
}
