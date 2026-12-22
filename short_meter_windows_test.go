package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestMeterWindowBoundaries(t *testing.T) {
	for _, rate := range []uint32{44100, 48000, 96000} {
		for _, ch := range []uint32{1, 2} {
			for _, frames := range []uint32{rate*2/5 - 1, rate * 2 / 5, rate*2/5 + 1, 31*rate/10 - 1, 31 * rate / 10, 31*rate/10 + 1} {
				got := measuredWindow(uint64(frames*ch), rate, ch, true)
				if got.shortI != (frames < rate*2/5) || got.shortLRA != (frames < 31*rate/10) {
					t.Fatal(rate, ch, frames, got)
				}
			}
		}
	}
}

// Abrupt changes after the first full 400 ms block must not alter I until
// the next complete 100 ms hop. Use non-aligned read sizes for the final block.
func TestShortGateAndRange(t *testing.T) {
	for _, ms := range []int{399, 400, 401, 499, 500, 3099, 3100, 3999, 4000} {
		t.Run(fmt.Sprint(ms), func(t *testing.T) {
			e := qcEngine(t)
			data := dawSignal(ms, false)
			if ms <= 500 {
				for i := 44 + 400*48*4; i < len(data); i += 2 {
					binary.LittleEndian.PutUint16(data[i:], uint16(2*int16(binary.LittleEndian.Uint16(data[i:]))))
				}
			}
			path := filepath.Join(t.TempDir(), "gate.wav")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			qcDecode(t, e, path, false)
			buf := make([]float32, 1024)
			for left := ms * 96; left > 0; left -= len(buf) {
				qcRead(t, e, buf[:min(left, len(buf))])
			}
			v := readLoudness(e)
			var a App
			a.applyLoudness(v)
			a.updateMeterDisplay()
			items := a.meterItems()
			t.Logf("gate %dms I=%.4f display=%s %s LRA=%s %s", ms, v.i, items[2].value, items[2].unit, items[5].value, items[5].unit)
			if (items[2].value == "<400") != (ms < 400) || (items[5].value == "<3.1") != (ms < 3100) || (ms >= 3100 && items[5].value != "0.0") {
				t.Fatal(items)
			}
			if ms >= 400 {
				want := -12.04
				if ms == 500 {
					want += 10 * math.Log10((1+1.75)/2)
				}
				if !(math.Abs(float64(v.i)-want) < .2) {
					t.Fatalf("I=%f want %f", v.i, want)
				}
			}
			e.ResetMeters()
			if got := readLoudness(e); got.window != (meterWindow{}) {
				t.Fatal("stale measurement after reset")
			}
		})
	}
}

func TestFullWindowSilence(t *testing.T) {
	e := qcEngine(t)
	path := filepath.Join(t.TempDir(), "silence.wav")
	if err := os.WriteFile(path, silentWAV(44100, 1, 44100*4), 0600); err != nil {
		t.Fatal(err)
	}
	qcDecode(t, e, path, false)
	qcRead(t, e, make([]float32, 44100*4))
	var a App
	a.applyLoudness(readLoudness(e))
	a.updateMeterDisplay()
	if got := a.meterItems(); got[2].value != dbText(-120) || got[2].unit != "LUFS" || got[5].unit != "LU" || got[5].value != "--" {
		t.Fatal(got)
	}
}

// A transient in the first 100 ms occupies just one full 3 s window.
// A second, independent measurement on the same stream must not inherit it.
func TestRangeResetAfterIsolatedAttack(t *testing.T) {
	e := qcEngine(t)
	path := filepath.Join(t.TempDir(), "attack.wav")
	data := dawSignal(9000, false)
	clear(data[44+48*50*4 : 44+48*5000*4])
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	qcDecode(t, e, path, false)
	var a App
	read := func(ms int) string {
		qcRead(t, e, make([]float32, ms*96))
		a.applyLoudness(readLoudness(e))
		a.updateMeterDisplay()
		item := a.meterItems()[5]
		t.Logf("%dms range %s %s", ms, item.value, item.unit)
		return item.value
	}
	if read(5000) != "--" {
		t.Fatal("single gated window reported a numeric range")
	}
	if _, n := e.rangeMeter.Load().reading(); n != 1 {
		t.Fatal("gated count", n)
	}
	e.ResetMeters()
	if read(3000) != "<3.1" || read(1000) != "0.0" {
		t.Fatal("stale range after reset")
	}
	if _, n := e.rangeMeter.Load().reading(); n != 11 {
		t.Fatal("gated count", n)
	}
}
