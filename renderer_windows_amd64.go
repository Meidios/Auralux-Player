package main

import (
	"math"
	"syscall"
	"unsafe"
)

// Windows SDK d2d1.h / dwrite.h. All objects belong to the Win32 message
// thread. Only DC targets and brushes depend on the current device.
type nativeObject struct{ v *[58]uintptr }

func (p *nativeObject) addr() uintptr { return uintptr(unsafe.Pointer(p)) }
func releaseNative(p *nativeObject) {
	if p != nil {
		syscall.SyscallN(p.v[2], p.addr())
	}
}
func failed(hr uintptr) bool { return int32(hr) < 0 }

var (
	d2dCreate       = syscall.NewLazyDLL("d2d1.dll").NewProc("D2D1CreateFactory")
	dwCreate        = syscall.NewLazyDLL("dwrite.dll").NewProc("DWriteCreateFactory")
	iidD2DFactory   = syscall.GUID{Data1: 0x06152247, Data2: 0x6f50, Data3: 0x465a, Data4: [8]byte{0x92, 0x45, 0x11, 0x8b, 0xfd, 0x3b, 0x60, 0x07}}
	iidWriteFactory = syscall.GUID{Data1: 0xb859ee5a, Data2: 0xd838, Data3: 0x4b5b, Data4: [8]byte{0xa2, 0xe8, 0x1a, 0xdc, 0x7d, 0x93, 0xdb, 0x48}}
)

type textStyle struct {
	size, weight, alignment int
	numeric                 bool
}
type nativeCanvas struct {
	factory, writer, target *nativeObject
	formats                 map[textStyle]*nativeObject
	brushes                 map[uint32]*nativeObject
	bounds                  RECT
	dpi                     uint32
	unavailable, drawFailed bool
}

func (c *nativeCanvas) discard() {
	for _, b := range c.brushes {
		releaseNative(b)
	}
	c.brushes = nil
	releaseNative(c.target)
	c.target = nil
}
func (c *nativeCanvas) close() {
	c.discard()
	for _, f := range c.formats {
		releaseNative(f)
	}
	releaseNative(c.writer)
	releaseNative(c.factory)
	*c = nativeCanvas{}
}
func (c *nativeCanvas) init() bool {
	if c.unavailable {
		return false
	}
	if c.factory == nil {
		c.unavailable = true
		if d2dCreate.Find() != nil || dwCreate.Find() != nil {
			return false
		}
		hr, _, _ := d2dCreate.Call(0, uintptr(unsafe.Pointer(&iidD2DFactory)), 0, uintptr(unsafe.Pointer(&c.factory)))
		if failed(hr) {
			return false
		}
		hr, _, _ = dwCreate.Call(0, uintptr(unsafe.Pointer(&iidWriteFactory)), uintptr(unsafe.Pointer(&c.writer)))
		if failed(hr) {
			return false
		}
		c.formats = make(map[textStyle]*nativeObject)
		c.unavailable = false
	}
	if c.target == nil {
		// D2D1_RENDER_TARGET_PROPERTIES: B8G8R8A8_UNORM, alpha ignored on a GDI DC.
		// These small CPU-backed panels are copied back into a Win32 bitmap.
		// Prefer software D2D here to avoid a GPU round trip. Leave the choice
		// of target for future full-window charts independent of this DC path.
		const d2dRenderTargetSoftware = 1
		props := [7]uint32{d2dRenderTargetSoftware, 87, 3, 0, 0, 0, 0}
		hr, _, _ := syscall.SyscallN(c.factory.v[16], c.factory.addr(), uintptr(unsafe.Pointer(&props)), uintptr(unsafe.Pointer(&c.target)))
		if failed(hr) {
			return false
		}
		c.brushes = make(map[uint32]*nativeObject)
	}
	return true
}
func (c *nativeCanvas) brush(col uint32) *nativeObject {
	if b := c.brushes[col]; b != nil {
		return b
	}
	rgba := [4]float32{float32(col&255) / 255, float32((col>>8)&255) / 255, float32((col>>16)&255) / 255, 1}
	var b *nativeObject
	hr, _, _ := syscall.SyscallN(c.target.v[8], c.target.addr(), uintptr(unsafe.Pointer(&rgba)), 0, uintptr(unsafe.Pointer(&b)))
	if failed(hr) {
		c.drawFailed = true
		return nil
	}
	c.brushes[col] = b
	return b
}
func (c *nativeCanvas) format(style textStyle) *nativeObject {
	if f := c.formats[style]; f != nil {
		return f
	}
	var f *nativeObject
	family := workspaceFace
	if style.numeric {
		family = readoutFace
	}
	face := utf16Ptr(family)
	locale := utf16Ptr("en-US")
	hr, _, _ := syscall.SyscallN(c.writer.v[15], c.writer.addr(), uintptr(unsafe.Pointer(face)), 0, uintptr(style.weight), 0, 5, uintptr(math.Float32bits(float32(style.size))), uintptr(unsafe.Pointer(locale)), uintptr(unsafe.Pointer(&f)))
	if failed(hr) {
		c.drawFailed = true
		return nil
	}
	for _, setting := range [][2]uintptr{{3, uintptr(style.alignment)}, {4, 2}, {5, 1}} {
		hr, _, _ = syscall.SyscallN(f.v[setting[0]], f.addr(), setting[1])
		if failed(hr) {
			releaseNative(f)
			c.drawFailed = true
			return nil
		}
	}
	// Character trimming, with a native ellipsis for long names.
	var sign *nativeObject
	hr, _, _ = syscall.SyscallN(c.writer.v[20], c.writer.addr(), f.addr(), uintptr(unsafe.Pointer(&sign)))
	if !failed(hr) {
		trim := [3]uint32{1, 0, 0}
		syscall.SyscallN(f.v[9], f.addr(), uintptr(unsafe.Pointer(&trim)), sign.addr())
		releaseNative(sign)
	}
	c.formats[style] = f
	return f
}
func (c *nativeCanvas) draw(dc uintptr, bounds RECT, dpi uint32, paint func(*nativeCanvas)) bool {
	if rectW(bounds) <= 0 || rectH(bounds) <= 0 || !c.init() {
		return false
	}
	saved, _, _ := procSaveDC.Call(dc)
	if saved == 0 {
		return false
	}
	defer procRestoreDC.Call(dc, saved)
	procSetMapMode.Call(dc, MM_TEXT)
	r := RECT{scaleDPI(bounds.Left, dpi), scaleDPI(bounds.Top, dpi), scaleDPI(bounds.Right, dpi), scaleDPI(bounds.Bottom, dpi)}
	t := c.target
	hr, _, _ := syscall.SyscallN(t.v[57], t.addr(), dc, uintptr(unsafe.Pointer(&r)))
	if failed(hr) {
		c.discard()
		return false
	}
	c.bounds, c.dpi, c.drawFailed = bounds, dpi, false
	d := uintptr(math.Float32bits(float32(dpi)))
	syscall.SyscallN(t.v[51], t.addr(), d, d)
	syscall.SyscallN(t.v[48], t.addr())
	paint(c)
	hr, _, _ = syscall.SyscallN(t.v[49], t.addr(), 0, 0)
	if failed(hr) || c.drawFailed {
		c.discard()
		return false
	}
	return true
}
func (c *nativeCanvas) rect(r RECT) [4]float32 {
	return [4]float32{float32(r.Left - c.bounds.Left), float32(r.Top - c.bounds.Top), float32(r.Right - c.bounds.Left), float32(r.Bottom - c.bounds.Top)}
}
func (c *nativeCanvas) solid(r RECT, color uint32, radius float32) {
	b := c.brush(color)
	if b == nil {
		return
	}
	box := struct {
		R    [4]float32
		X, Y float32
	}{c.rect(r), radius, radius}
	method := 17
	if radius > 0 {
		method = 19
	}
	syscall.SyscallN(c.target.v[method], c.target.addr(), uintptr(unsafe.Pointer(&box)), b.addr())
}
func (c *nativeCanvas) label(r RECT, s string, col uint32, size, weight, alignment int) {
	c.drawText(r, s, col, textStyle{size, weight, alignment, false})
}
func (c *nativeCanvas) drawText(r RECT, s string, col uint32, style textStyle) {
	if s == "" || rectW(r) <= 0 || rectH(r) <= 0 {
		return
	}
	f := c.format(style)
	b := c.brush(col)
	if f == nil || b == nil {
		return
	}
	u := syscall.StringToUTF16(s)
	box := c.rect(r)
	syscall.SyscallN(c.target.v[27], c.target.addr(), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), f.addr(), uintptr(unsafe.Pointer(&box)), b.addr(), 2, 0)
}
