package main

import (
	"math"
	"testing"
)

func TestRangeGatesAndPercentiles(t *testing.T) {
	for _, levels := range [][]float64{
		{-71, -90}, {-69, -74}, {-69, -69}, {-50, -50, -15}, {-40, -55, -40, -55, -10, -10},
		{-10, -20, -22, -24, -26, -28, -30, -32, -34, -36, -38, -40, -42, -44, -46, -48, -50, -52, -54, -56, -58},
	} {
		m := newRangeMeter(48000, 1)
		for _, v := range levels {
			m.observe(math.Pow(10, (v+.691)/10))
		}
		n, want := rangeAtCadence(levels, 1)
		got, kept := m.reading()
		if int(kept) != n || n > 1 && math.Abs(float64(got)-want) > .011 {
			t.Fatalf("%v: kept %d/%d range %.2f/%.2f", levels, kept, n, got, want)
		}
	}
}

func TestRangeFrameClock(t *testing.T) {
	for _, rate := range []int{11025, 44100, 48000, 96000, 192000} {
		for _, ch := range []int{1, 2} {
			pcm := make([]float32, rate*6*ch)
			for i := 0; i < rate*6; i++ {
				x := float32(.7 * math.Sin(2*math.Pi*997*float64(i)/float64(rate)) * math.Exp(-float64(i)*8/float64(rate)))
				pcm[i*ch+ch-1] = x // independent right-channel decay
			}
			m := newRangeMeter(uint32(rate), uint32(ch))
			frames := (rate*31 + 5) / 10
			m.push(pcm[:(frames-1)*ch])
			if _, n := m.reading(); n != 1 {
				t.Fatal(rate, ch, "before second window", n)
			}
			m.push(pcm[(frames-1)*ch : frames*ch])
			if _, n := m.reading(); n != 2 {
				t.Fatal(rate, ch, "second window", n)
			}
			for i := frames * ch; i < len(pcm); {
				end := min(i+257*ch, len(pcm))
				m.push(pcm[i:end])
				i = end
			}
			whole := newRangeMeter(uint32(rate), uint32(ch))
			whole.push(pcm)
			got, kept := m.reading()
			if m.result.Load() != whole.result.Load() || m.pos != 0 || got < 10 || kept < 3 {
				t.Fatal(rate, ch, got, kept, m.pos)
			}
		}
	}
}

func TestRangeInsufficientGatedWindows(t *testing.T) {
	m := newRangeMeter(48000, 1)
	pcm := make([]float32, 48000*5)
	pcm[0] = 1
	m.push(pcm)
	if _, n := m.reading(); n != 1 {
		t.Fatal(n)
	}
	var a App
	a.applyLoudness(loudnessReading{window: measuredWindow(uint64(len(pcm)), 48000, 1, true)})
	a.updateMeterDisplay()
	if got := a.meterItems()[5]; got.value != "--" {
		t.Fatal(got)
	}
	if newRangeMeter(48000, 6) != nil || !measuredWindow(6*48000*3, 48000, 6, false).legacyLRA {
		t.Fatal("speaker layout fallback")
	}
}

func TestRangeCallbackAllocations(t *testing.T) {
	m := newRangeMeter(48000, 2)
	samples := make([]float32, 4800*2)
	samples[3] = .5
	samples[4] = float32(math.NaN())
	samples[5] = float32(math.Inf(1))
	m.push(make([]float32, 3*48000*2))
	if allocs := testing.AllocsPerRun(100, func() { m.push(samples) }); allocs != 0 {
		t.Fatal(allocs)
	}
	if _, n := m.reading(); n < 2 {
		t.Fatal("invalid PCM poisoned the filter")
	}
}

func BenchmarkRangeStereo512(b *testing.B) {
	m := newRangeMeter(48000, 2)
	samples := make([]float32, 1024)
	samples[0] = .5
	m.push(make([]float32, 3*48000*2))
	b.ReportAllocs()
	b.ResetTimer()
	for j := 0; j < b.N; j++ {
		m.push(samples)
	}
}
