package main

import (
	"math"
	"testing"
)

func TestWorkspaceClockPrecision(t *testing.T) {
	for _, tc := range []struct {
		sec   float64
		label string
	}{{.02, "00:00.020"}, {.48, "00:00.480"}, {.75, "00:00.750"}, {1.35, "00:01.350"}, {59.9999, "01:00.000"}, {3601.05, "1:00:01.050"}, {math.NaN(), "00:00.000"}} {
		if v := formatTime(tc.sec); v != tc.label {
			t.Errorf("%f: %s", tc.sec, v)
		}
	}
	if axisTime(.125, 1) != "00:00.125" || axisTime(3601.2, 40) != "1:00:01" {
		t.Error("zoom precision")
	}
}
func TestWorkspaceSignalValidity(t *testing.T) {
	for _, tc := range []struct {
		v, m bool
		want string
	}{{false, false, "NO SIGNAL"}, {false, true, "NO SIGNAL"}, {true, true, "MONO"}, {true, false, "+0.00   WIDE"}} {
		if got, _ := scopeLabel(0, tc.v, tc.m); got != tc.want {
			t.Error(got)
		}
	}
}
func TestTransportInput(t *testing.T) {
	a := newPlaylistTestApp()
	l := a.calculateLayout(RECT{Right: 1180, Bottom: 720})
	for _, pair := range [][2]RECT{{l.Volume, l.volumeHit()}, {l.Progress, l.progressHit()}} {
		if rectH(pair[1]) < 24 || !pointInRect(pair[0].Left-6, pair[0].Top-5, pair[1]) {
			t.Error(pair)
		}
	}
	for _, k := range []uint32{VK_SPACE, 'T', 'L', 'C', VK_DELETE} {
		if allowKeyRepeat(k) {
			t.Errorf("repeated %d", k)
		}
	}
	a.playlistMenuOpen = true
	a.onKey(VK_UP)
	a.onKey('L')
	a.onKey(VK_ESCAPE)
	if a.playlistMenuOpen || a.loop {
		t.Error("menu leaked input")
	}
}
func TestWorkspaceSelectionAndBatch(t *testing.T) {
	a := newPlaylistTestApp()
	p := a.activePlaylist()
	p.Tracks = []Track{{Path: "a"}, {Path: "b"}, {Path: "c"}, {Path: "d"}, {Path: "e"}}
	p.Selected = 3
	a.current = 2
	if tr, loaded := a.selectedFileInfoTrack(); tr.Path != "d" || loaded {
		t.Fatal(tr, loaded)
	}
	if !a.compactRows([]int{0, 1, 3}) || a.current != 0 || p.Selected != 1 || p.Tracks[0].Path != "c" || p.Tracks[1].Path != "e" {
		t.Fatal(p, a.current)
	}
}
func TestAcquisitionCadenceAndIdle(t *testing.T) {
	for size, want := range map[int]int{2048: 60, 4096: 60, 8192: 30, 16384: 30} {
		n := 0
		for i := uint64(1); i <= 120; i++ {
			if spectrumCaptureDue(i, size) {
				n++
			}
		}
		if n != want {
			t.Fatal(n, size)
		}
	}
	a := &App{engine: newAudioEngine(), layout: Layout{Center: RECT{Right: 100}}}
	a.engineReady.Store(true)
	a.stereoPhosphor.pixels = []byte{42}
	a.onTick(120)
	if a.stereoPhosphor.pixels[0] != 42 {
		t.Error("idle buffer cleared")
	}
	a.stereoLineFadeUntil = 121
	a.onTick(121)
	if a.stereoPhosphor.pixels[0] != 0 {
		t.Error("final frame not cleared")
	}
}

func TestHistoryWrapAndZoom(t *testing.T) {
	var h sampleHistory
	for i := 0; i < 7; i++ {
		h.push(LoudnessSample{Time: float64(i)}, 5)
	}
	a, b := h.visible(3, 5)
	if len(a) != 2 || len(b) != 1 || a[0].Time != 3 || b[0].Time != 5 || h.oldest() != 2 {
		t.Fatal(a, b, h.oldest())
	}
}

func TestWorkspaceLayoutAndParameterRouting(t *testing.T) {
	for _, width := range []int32{1080, 1164, 1180, 1500, 2126} {
		for _, sidebar := range []int32{210, 260, 362, 420} {
			for _, right := range []int32{360, 410, 588, 620} {
				for _, view := range []analyzerDisplayView{analyzerViewSpectrum, analyzerViewLiveSpectrogram} {
					a := &App{playlistWidth: sidebar, rightWidth: right, analyzerView: view, spectrogramRange: 90, fileInfoHeight: 277, loudnessHeight: 257, meterHeight: 398}
					l := a.calculateLayout(RECT{Right: width, Bottom: 656})
					a.layout = l
					if l.Controls.Top != l.Wave.Bottom || rectW(l.Center) < 520 || l.PlayModeBtn.Right >= l.Speaker.Left || l.LoudnessTargetBtn.Left-l.Center.Left < 198 || rectH(l.Spectrum) < 170 || l.FileInfo.Bottom != l.Client.Bottom || l.Routing.Top != l.Header.Bottom || l.Routing.Bottom != l.Meter.Top || l.VU.Top != l.Meter.Top || l.Center.Top != l.Header.Bottom {
						t.Fatal(width, l)
					}
					menus := a.parameters()
					for i, item := range menus {
						if item.selected < 0 || item.selected >= len(item.choices) {
							t.Fatal(item.label)
						}
						for _, other := range menus[:i] {
							if rectsOverlap(item.bounds, other.bounds) {
								t.Fatal(item.label, other.label)
							}
						}
						item.commit(len(item.choices) - 1)
					}
					if a.spectrumFFT != 3 || a.stereoMode != 2 || a.stereoStyle != 2 || a.loudnessTargetMode != 3 {
						t.Fatal("parameter dispatch")
					}
				}
			}
		}
	}
}
