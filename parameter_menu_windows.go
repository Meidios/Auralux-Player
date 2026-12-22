package main

import (
	"fmt"
	"unsafe"
)

type parameterMenu struct {
	label    string
	bounds   RECT
	choices  []string
	selected int
	commit   func(int)
}

// Only currently visible controls take part in pointer and keyboard navigation.
func (a *App) parameters() []parameterMenu {
	l := a.layout
	values := []parameterMenu{
		{"Target loudness · wheel for custom", l.LoudnessTargetBtn, []string{"-14 LUFS", "-16 LUFS", "-23 LUFS", fmt.Sprintf("Custom   %.1f LUFS", a.loudnessCustomTarget)}, a.loudnessTargetMode, func(i int) { a.loudnessTargetMode = i }},
		{"Analyzer view   V", l.AnalyzerViewBtn, []string{"Spectrum", "Spectrogram"}, int(a.analyzerView), func(i int) { a.analyzerView = analyzerDisplayView(i); a.inputForcedAnalyzer = false }},
	}
	if a.analyzerView != analyzerViewTrackSpectrogram {
		values = append(values, parameterMenu{"FFT size   F", l.SpectrumFFTBtn, []string{"2,048", "4,096", "8,192", "16,384"}, a.spectrumFFT, func(i int) {
			a.spectrumFFT = i
			a.resetSpectrumState()
			if a.analyzerView == analyzerViewLiveSpectrogram {
				a.resetLiveSpectrogram()
			}
		}})
	}
	if a.analyzerView == analyzerViewSpectrum {
		values = append(values,
			parameterMenu{"Smoothing", l.SpectrumSmoothBtn, []string{"Fast", "Medium", "Slow"}, a.spectrumSmoothing, func(i int) { a.spectrumSmoothing = i; a.resetSpectrumState() }},
			parameterMenu{"Spectral tilt", l.SpectrumTiltBtn, []string{"0 dB/oct", "3 dB/oct", "4.5 dB/oct"}, a.spectrumTilt, func(i int) { a.spectrumTilt = i; a.resetSpectrumState() }},
			parameterMenu{"Band count", l.SpectrumBandBtn, []string{"96 bands", "256 bands", "384 bands"}, a.spectrumBandMode, func(i int) { a.spectrumBandMode = i; a.resetSpectrumState() }},
		)
	} else {
		values = append(values, parameterMenu{"Frequency scale", l.SpectrogramScaleBtn, []string{"Mel", "Logarithmic", "Linear"}, int(a.spectrogramScale), func(i int) { a.spectrogramScale = spectrogramFrequencyScale(i) }})
		if a.analyzerView == analyzerViewLiveSpectrogram {
			values = append(values, parameterMenu{"Time window", l.SpectrogramTimeBtn, []string{"3 seconds", "6 seconds", "12 seconds", "30 seconds"}, a.spectrogramTimeWindow, func(i int) { a.spectrogramTimeWindow = i }})
		}
		values = append(values, parameterMenu{"Dynamic range", l.SpectrogramRangeBtn, []string{"60 dB", "90 dB", "120 dB"}, (a.spectrogramRange - 60) / 30, func(i int) { a.spectrogramRange = 60 + i*30 }})
	}
	return append(values,
		parameterMenu{"Scope style", l.StereoStyleBtn, []string{"Line", "Dot", "Ray"}, a.stereoStyle, func(i int) { a.stereoStyle = i; a.stereoPhosphor.reset() }},
		parameterMenu{"Projection   G", l.StereoModeBtn, []string{"Goniometer", "Lissajous", "Polar"}, a.stereoMode, func(i int) { a.stereoMode = i; a.stereoPhosphor.reset() }},
	)
}
func (a *App) openParameter(x, y int32) bool {
	for _, param := range a.parameters() {
		if !pointInRect(x, y, param.bounds) {
			continue
		}
		menu, _, _ := procCreatePopupMenu.Call()
		if menu == 0 {
			return true
		}
		defer procDestroyMenu.Call(menu)
		for i, label := range param.choices {
			flags := uintptr(MF_STRING)
			if i == param.selected {
				flags |= MF_CHECKED
			}
			procAppendMenuW.Call(menu, flags, uintptr(i+1), uintptr(unsafe.Pointer(utf16Ptr(label))))
		}
		r := a.logicalToPhysicalRect(param.bounds)
		pt := POINT{r.Left, r.Bottom}
		procClientToScreen.Call(a.hwnd, uintptr(unsafe.Pointer(&pt)))
		result := int(a.trackPopup(menu, TPM_LEFTALIGN|TPM_TOPALIGN|TPM_RETURNCMD, pt)) - 1
		if result >= 0 && result < len(param.choices) && result != param.selected {
			param.commit(result)
			a.saveLayoutConfig()
			invalidate(a.hwnd)
		}
		return true
	}
	return false
}
