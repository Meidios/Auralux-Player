package main

import (
	"math"
	"sync/atomic"
)

// A meter belongs to one analysis DSP. Only that DSP writes its filter,
// rolling energy and histogram. Resets swap the whole instance so an old
// in-flight block can never publish into the new measurement.
type rangeMeter struct {
	rate, channels, phase, left, pos, filled int
	shelf, highpass                          biquadCoeffs
	filters                                  [maxSpeakers][2]biquadState
	current                                  [maxSpeakers]float64
	weights                                  [maxSpeakers]float64
	surround                                 *surroundLevels
	blocks                                   [30]float64
	hist                                     rangeHistogram
	result                                   atomic.Uint64 // high word: gated count, low word: hundredths of a LU
}

type biquadCoeffs struct{ b0, b1, b2, a1, a2 float64 }
type biquadState struct{ d1, d2 float64 }

func (s *biquadState) filter(b *biquadCoeffs, x float64) float64 {
	y := b.b0*x + s.d1
	s.d1 = b.b1*x - b.a1*y + s.d2
	s.d2 = b.b2*x - b.a2*y
	return y
}

func useRangeMeter(rate, channels uint32) bool {
	// Retain BASSloud for unknown speaker maps and unsupported filter rates.
	return rate >= 8000 && (channels == 1 || channels == 2)
}

func newRangeMeter(rate, channels uint32) *rangeMeter {
	return newMappedMeter(rate, channels, 0)
}

func newMappedMeter(rate, channels, mask uint32) *rangeMeter {
	if rate < 8000 {
		return nil
	}
	m := &rangeMeter{rate: int(rate), channels: int(channels)}
	if useRangeMeter(rate, channels) {
		m.weights[0], m.weights[1] = 1, 1
	} else {
		weights, ok := speakerWeights(mask, int(channels))
		if !ok {
			return nil
		}
		m.weights = weights
		m.surround = &surroundLevels{}
		m.surround.add(0, 0, false)
		storeLevel(&m.surround.global, 0)
	}
	// BS.1770 K weighting, sample-rate parametrization as in libebur128.
	k := math.Tan(math.Pi * 1681.974450955533 / float64(rate))
	q := k / 0.7071752369554196
	vh := math.Pow(10, 3.999843853973347/20)
	vb := math.Pow(vh, 0.4996667741545416)
	den := 1 + q + k*k
	m.shelf = biquadCoeffs{(vh + vb*q + k*k) / den, 2 * (k*k - vh) / den, (vh - vb*q + k*k) / den, 2 * (k*k - 1) / den, (1 - q + k*k) / den}
	k = math.Tan(math.Pi * 38.13547087602444 / float64(rate))
	q = k / 0.5003270373238773
	den = 1 + q + k*k
	m.highpass = biquadCoeffs{1, -2, 1, 2 * (k*k - 1) / den, (1 - q + k*k) / den}
	m.nextHop()
	return m
}

// Round cumulative frame boundaries, including for rates like 22050/11025.
func (m *rangeMeter) nextHop() {
	m.phase += m.rate
	m.left = (m.phase + 5) / 10
	m.phase -= m.left * 10
}

func (m *rangeMeter) push(pcm []float32) {
	for len(pcm) >= m.channels {
		n := min(len(pcm)/m.channels, m.left)
		chunk := pcm[:n*m.channels]
		pcm = pcm[len(chunk):]
		for c := 0; c < m.channels; c++ {
			if m.weights[c] == 0 {
				continue
			}
			f := &m.filters[c]
			for j := c; j < len(chunk); j += m.channels {
				x := float64(chunk[j])
				if math.IsNaN(x) || math.IsInf(x, 0) {
					x = 0
				}
				y := f[1].filter(&m.highpass, f[0].filter(&m.shelf, x))
				m.current[c] += y * y
			}
		}
		m.left -= n
		if m.left != 0 {
			continue
		}
		// Flush inaudible filter tails before they decay to subnormals.
		for c := 0; c < m.channels; c++ {
			for i := range m.filters[c] {
				state := &m.filters[c][i]
				if math.Abs(state.d1)+math.Abs(state.d2) < 1e-30 {
					*state = biquadState{}
				}
			}
		}
		var block float64
		for c := 0; c < m.channels; c++ {
			block += m.current[c] * m.weights[c]
			m.current[c] = 0
		}
		m.blocks[m.pos] = block
		m.pos = (m.pos + 1) % len(m.blocks)
		m.nextHop()
		if m.filled < len(m.blocks) {
			m.filled++
		}
		// Re-sum to avoid cancellation after a loud transient.
		var energy float64
		for _, e := range m.blocks {
			energy += e
		}
		short := energy / float64(3*m.rate)
		if m.surround != nil {
			var last4 float64
			for i := 1; i <= 4; i++ {
				last4 += m.blocks[(m.pos+len(m.blocks)-i)%len(m.blocks)]
			}
			m.surround.add(last4/(.4*float64(m.rate)), short, m.filled >= 4)
		}
		if m.filled == len(m.blocks) {
			m.observe(short)
		}
	}
	// Expose short attacks before the first complete hop. Never add partial
	// windows to either gated statistic.
	if m.surround != nil && m.filled == 0 {
		var energy float64
		for c := 0; c < m.channels; c++ {
			energy += m.current[c] * m.weights[c]
		}
		m.surround.add(energy/(.4*float64(m.rate)), energy/float64(3*m.rate), false)
	}
}

// EBU Tech 3342, live measurement. Bounded memory, no tail padding,
// sorting, allocation, DLL calls or reader locks on the audio thread.
type rangeHistogram struct {
	bins   [10001]uint32 // -70 to +30 LUFS, 0.01 LU per bin
	energy float64
	count  uint64
	top    int
}

func (h *rangeHistogram) insert(energy float64) int {
	if energy <= 0 {
		return -1
	}
	level := 10*math.Log10(energy) - .691
	if !(level >= -70) {
		return -1
	}
	bin := int(math.Round(min(level+70, 100) * 100))
	h.bins[bin]++
	h.top = max(h.top, bin)
	h.energy += energy
	h.count++
	return bin
}

func (h *rangeHistogram) firstBin(offset float64) int {
	gate := 10*math.Log10(h.energy/float64(h.count)) - .691 - offset
	return max(0, int(math.Round((gate+70)*100)))
}

func (m *rangeMeter) observe(energy float64) {
	h := &m.hist
	if h.insert(energy) < 0 {
		return
	}
	first := h.firstBin(20)
	var kept uint64
	for j := first; j <= h.top; j++ {
		kept += uint64(h.bins[j])
	}
	if kept < 2 {
		m.result.Store(kept << 32)
		return
	}
	lo, hi := ((kept-1)*10+50)/100, ((kept-1)*95+50)/100
	var seen uint64
	low := -1
	for j := first; j <= h.top; j++ {
		seen += uint64(h.bins[j])
		if low < 0 && seen > lo {
			low = j
		}
		if seen > hi {
			m.result.Store(kept<<32 | uint64(j-low))
			return
		}
	}
}

func (m *rangeMeter) reading() (float32, uint32) {
	v := m.result.Load()
	return float32(uint32(v)) / 100, uint32(v >> 32)
}
