package main

import (
	"strconv"
	"strings"
	"unsafe"
)

// RFC 9639 sections 8.6.2 and 9.1.3. Use these defaults only for a
// confirmed FLAC decoder. A bare WAV with the same channel count may
// contain unrelated stems or ambisonics.
func flacSpeakerMask(channels uint32, tags unsafe.Pointer) uint32 {
	defaults := [...]uint32{3: 0x7, 4: 0x33, 5: 0x37, 6: 0x3f, 7: 0x70f, 8: 0x63f}
	if channels < 3 || channels >= uint32(len(defaults)) {
		return 0
	}
	mask := defaults[channels]
	if tags == nil {
		return mask
	}
	// BASS_TAG_OGG returns a double-NUL terminated list of UTF-8 strings.
	// Bound metadata work under the engine lock. Do not retain DLL memory.
	const maxBytes = 256 << 10
	seen := false
	start := 0
	for i := 0; i < maxBytes; i++ {
		if *(*byte)(unsafe.Add(tags, i)) != 0 {
			continue
		}
		if i == start {
			return mask
		}
		field := unsafe.String((*byte)(unsafe.Add(tags, start)), i-start)
		start = i + 1
		key, value, _ := strings.Cut(field, "=")
		if !strings.EqualFold(key, "WAVEFORMATEXTENSIBLE_CHANNEL_MASK") {
			continue
		}
		// A zero mask explicitly disclaims speaker positions. Never silently
		// substitute defaults on invalid or ambiguous declarations.
		if seen || len(value) < 3 || value[0] != '0' || (value[1] != 'x' && value[1] != 'X') {
			return 0
		}
		n, err := strconv.ParseUint(value[2:], 16, 32)
		if err != nil {
			return 0
		}
		mask = uint32(n)
		if _, ok := speakerWeights(mask, int(channels)); !ok {
			return 0
		}
		seen = true
	}
	return 0
}
