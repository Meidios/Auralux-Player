package main

import (
	_ "embed"
	"encoding/binary"
	"unsafe"
)

// The installer and Embed_Windows_Icon.ps1 use this same ICO. Keep go run
// and test binaries independent of the EXE resource post-processing step.
//
//go:embed Auralux.ico
var appIconData []byte

var (
	createIconFromResource = modUser32.NewProc("CreateIconFromResourceEx")
	drawIconEx             = modUser32.NewProc("DrawIconEx")
	// Window classes and STATIC controls borrow these handles for the process
	// lifetime. Only the UI thread accesses the cache.
	appIcons = make(map[int32]uintptr)
)

// Prefer the exact PNG frame or the next larger one at fractional scales.
func appIconFrame(px int32) []byte {
	le := binary.LittleEndian
	count := int(le.Uint16(appIconData[4:]))
	var best int32
	var frame []byte
	for i := 0; i < count; i++ {
		entry := appIconData[6+i*16:]
		size := int32(entry[0])
		if size == 0 {
			size = 256
		}
		if (best < px && size > best) || (best >= px && size >= px && size < best) {
			best = size
			offset, length := le.Uint32(entry[12:]), le.Uint32(entry[8:])
			frame = appIconData[offset : offset+length]
		}
	}
	return frame
}

func appIcon(px int32) uintptr {
	if icon := appIcons[px]; icon != 0 {
		return icon
	}
	data := appIconFrame(px)
	icon, _, _ := createIconFromResource.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x30000, uintptr(px), uintptr(px), 0)
	if icon != 0 {
		appIcons[px] = icon
	}
	return icon
}

func drawAppIcon(dc uintptr, x, y, px int32) {
	drawIconEx.Call(dc, uintptr(x), uintptr(y), appIcon(px), uintptr(px), uintptr(px), 0, 0, 3)
}

func setWindowIcons(hwnd uintptr, dpi uint32) {
	const wmSetIcon = 0x0080
	procSendMessageW.Call(hwnd, wmSetIcon, 0, appIcon(scaleDPI(16, dpi)))
	procSendMessageW.Call(hwnd, wmSetIcon, 1, appIcon(scaleDPI(32, dpi)))
}
