package main

import (
	"encoding/binary"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func TestWorkspaceFonts(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc, _ := testSurface(t, 320, 60)
	for _, weight := range []int32{FW_NORMAL, FW_SEMIBOLD} {
		font := createFont(20, weight)
		defer deleteObject(font)
		old := selectObject(dc, font)
		var face [32]uint16
		modGdi32.NewProc("GetTextFaceW").Call(dc, 32, uintptr(unsafe.Pointer(&face[0])))
		var w [2]byte
		// Read usWeightClass from the selected font's OS/2 table.
		modGdi32.NewProc("GetFontData").Call(dc, 0x322f534f, 4, uintptr(unsafe.Pointer(&w[0])), 2)
		s := syscall.StringToUTF16("Inter 48 kHz 时间码 采样率 响度 響度")
		glyphs := make([]uint16, len(s)-1)
		n, _, _ := modGdi32.NewProc("GetGlyphIndicesW").Call(dc, uintptr(unsafe.Pointer(&s[0])), uintptr(len(glyphs)), uintptr(unsafe.Pointer(&glyphs[0])), 1)
		selectObject(dc, old)
		if syscall.UTF16ToString(face[:]) != workspaceFace || int32(binary.BigEndian.Uint16(w[:])) != weight {
			t.Errorf("weight %d resolved to %q %d", weight, syscall.UTF16ToString(face[:]), binary.BigEndian.Uint16(w[:]))
		}
		if int(n) != len(glyphs) {
			t.Fatal("glyph lookup failed")
		}
		for i, g := range glyphs {
			if g == 0xffff || g == 0 {
				t.Errorf("missing glyph %U", s[i])
			}
		}
		want := measureTextWidth(dc, "00:00.000", font)
		for _, label := range []string{"11:11.111", "23:45.678", "59:59.999"} {
			if got := measureTextWidth(dc, label, font); got != want {
				t.Errorf("width of %q = %d, want %d", label, got, want)
			}
		}
	}
	c := uiCollection()
	if c == nil {
		t.Fatal("DirectWrite private collection unavailable")
	}
	var index, exists uint32
	hr, _, _ := syscall.SyscallN(c.v[5], c.addr(), uintptr(unsafe.Pointer(utf16Ptr(workspaceFace))), uintptr(unsafe.Pointer(&index)), uintptr(unsafe.Pointer(&exists)))
	if failed(hr) || exists == 0 {
		t.Fatal("DirectWrite family unavailable")
	}
	var family *nativeObject
	hr, _, _ = syscall.SyscallN(c.v[4], c.addr(), uintptr(index), uintptr(unsafe.Pointer(&family)))
	if failed(hr) {
		t.Fatal("DirectWrite family lookup failed")
	}
	defer releaseNative(family)
	// Collections may also expose simulated oblique styles. Check the
	// actual upright matches used by the renderer.
	for _, weight := range []uintptr{FW_NORMAL, FW_SEMIBOLD} {
		var font *nativeObject
		hr, _, _ := syscall.SyscallN(family.v[7], family.addr(), weight, 5, 0, uintptr(unsafe.Pointer(&font))) // GetFirstMatchingFont
		if failed(hr) {
			t.Fatalf("DirectWrite weight %d unavailable", weight)
		}
		got, _, _ := syscall.SyscallN(font.v[4], font.addr()) // GetWeight
		releaseNative(font)
		if got != weight {
			t.Errorf("DirectWrite weight %d resolved to %d", weight, got)
		}
	}
}
