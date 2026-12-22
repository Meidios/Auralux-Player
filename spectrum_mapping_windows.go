package main

import "math"

type spectrumMapping struct {
	size, bands int
	rate        uint32
	tilt        float64
	start, end  [384]int
	offset      [384]float32
}

func (m *spectrumMapping) ensure(cfg analysisSettings, rate uint32) {
	if rate == 0 {
		rate = 48000
	}
	bands, fftSize := cfg.bands, cfg.fftSize
	if m.size == fftSize && m.rate == rate && m.tilt == cfg.tilt && m.bands == bands {
		return
	}
	maxBin := fftSize/2 - 1
	for band := 0; band < bands; band++ {
		f0 := 20 * math.Pow(1000, float64(band)/float64(bands))
		f1 := 20 * math.Pow(1000, float64(band+1)/float64(bands))
		b0 := int(f0 * float64(fftSize) / float64(rate))
		b1 := int(f1 * float64(fftSize) / float64(rate))
		if b0 < 1 {
			b0 = 1
		}
		if b0 > maxBin {
			b0 = maxBin
		}
		if b1 <= b0 {
			b1 = b0 + 1
		}
		if b1 > maxBin {
			b1 = maxBin
		}
		m.start[band] = b0
		m.end[band] = b1
		centerFreq := math.Sqrt(f0 * f1)
		m.offset[band] = float32(cfg.tilt * math.Log2(centerFreq/1000))
	}
	m.size = fftSize
	m.rate = rate
	m.tilt = cfg.tilt
	m.bands = bands
}

func (m *spectrumMapping) project(cfg analysisSettings, rate uint32, fft []float32, target *[384]float32) {
	m.ensure(cfg, rate)
	for band := 0; band < cfg.bands; band++ {
		b0, b1 := m.start[band], m.end[band]
		if b0 < 0 {
			b0 = 0
		}
		if b1 >= len(fft) {
			b1 = len(fft) - 1
		}
		var mx float32
		for j := b0; j <= b1; j++ {
			if fft[j] > mx {
				mx = fft[j]
			}
		}
		db := ampToDB(mx) + m.offset[band]
		norm := (db + 90) / 90
		if norm < 0 {
			norm = 0
		} else if norm > 1 {
			norm = 1
		}
		target[band] = norm
	}
}
