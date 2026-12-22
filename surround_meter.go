package main

import (
	"math"
	"math/bits"
	"sync/atomic"
)

// WAVEFORMATEXTENSIBLE orders channels by increasing speaker bit.
// A lone BL/BR pair in conventional 4.0/5.x is the surround pair.
// With SL/SR also present BL/BR are the rear pair at +/-135 degrees.
// BS.1770-5 tables 3 and 5 specify POWER weights, after K weighting.
const (
	speakerLFE  = 0x8
	backPair    = 0x30
	sidePair    = 0x600
	maxSpeakers = 18
)

func speakerWeights(mask uint32, channels int) (weights [maxSpeakers]float64, ok bool) {
	if channels < 3 || mask>>maxSpeakers != 0 || bits.OnesCount32(mask) != channels {
		return weights, false
	}
	// Require a conventional front and a known bed. Height positions are
	// weighted at unity. Never infer an LFE index from channel count.
	switch mask & 0x7ff {
	case 0x3, 0x7, 0xb, 0xf, 0x33, 0x37, 0x3f, 0x107, 0x10f, 0x603, 0x607, 0x60f,
		0x707, 0x70f, 0x637, 0x63f, 0xf7, 0xff:
	default:
		return weights, false
	}
	rearIsSurround := mask&sidePair == 0
	for i := 0; mask != 0; i++ {
		bit := mask & -mask
		mask &^= bit
		switch {
		case bit == speakerLFE:
			weights[i] = 0
		case bit&sidePair != 0 || (rearIsSurround && bit&backPair != 0):
			weights[i] = 1.41
		default:
			weights[i] = 1
		}
	}
	return weights, true
}

// BASSloud's default channel map is unsuitable for explicit surround
// layouts. Share the LRA filter bank for M/S/I, retaining its TP detector.
type surroundLevels struct {
	integrated                   rangeHistogram
	sums                         [10001]float64
	momentary, shortTerm, global atomic.Uint32
}

func storeLevel(dst *atomic.Uint32, energy float64) {
	level := float32(10*math.Log10(energy) - .691)
	dst.Store(math.Float32bits(level))
}

func (s *surroundLevels) add(momentary, shortTerm float64, complete bool) {
	storeLevel(&s.momentary, momentary)
	storeLevel(&s.shortTerm, shortTerm)
	if !complete {
		return
	}
	h := &s.integrated
	bin := h.insert(momentary)
	if bin < 0 {
		return
	}
	s.sums[bin] += momentary
	var count uint64
	var total float64
	for j := h.firstBin(10); j <= h.top; j++ {
		count += uint64(h.bins[j])
		total += s.sums[j]
	}
	if count > 0 {
		storeLevel(&s.global, total/float64(count))
	}
}

func (s *surroundLevels) read() (float32, float32, float32) {
	return math.Float32frombits(s.momentary.Load()), math.Float32frombits(s.shortTerm.Load()), math.Float32frombits(s.global.Load())
}
