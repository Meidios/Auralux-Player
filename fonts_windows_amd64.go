package main

import (
	_ "embed"
	"sync"
	"syscall"
	"unsafe"
)

// The private family maps Latin and tabular digits to Inter, and Chinese to
// Noto Sans SC. See assets/fonts/build.py. Native controls use the same cmap.
const workspaceFace = "Auralux UI"

//go:embed assets/fonts/AuraluxUI-Regular.ttf
var uiRegular []byte

//go:embed assets/fonts/AuraluxUI-SemiBold.ttf
var uiSemiBold []byte

// AddFontMemResourceEx fonts are process-private and removed at process exit.
var gdiFamily = sync.OnceValue(func() string {
	add := modGdi32.NewProc("AddFontMemResourceEx")
	for _, data := range [][]byte{uiRegular, uiSemiBold} {
		var count uint32
		h, _, _ := add.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0, uintptr(unsafe.Pointer(&count)))
		if h == 0 || count == 0 {
			return "Microsoft YaHei UI"
		}
	}
	return workspaceFace
})

// All canvases use the shared DirectWrite factory. Create one collection for
// the process, independent of device resets and DPI changes. Older Windows
// versions without IDWriteFactory5 replay text panels through GDI.
var uiCollection = sync.OnceValue(func() *nativeObject {
	iid := syscall.GUID{Data1: 0x958db99a, Data2: 0xbe2a, Data3: 0x4f09, Data4: [8]byte{0xaf, 0x7d, 0x65, 0x18, 0x98, 0x03, 0xd1, 0xd3}}
	var factory, loader, builder, set, collection *nativeObject
	hr, _, _ := dwCreate.Call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&factory)))
	if failed(hr) {
		return nil
	}
	defer releaseNative(factory)
	hr, _, _ = syscall.SyscallN(factory.v[44], factory.addr(), uintptr(unsafe.Pointer(&loader))) // CreateInMemoryFontFileLoader
	if failed(hr) {
		return nil
	}
	defer releaseNative(loader)
	hr, _, _ = syscall.SyscallN(factory.v[13], factory.addr(), loader.addr()) // RegisterFontFileLoader
	if failed(hr) {
		return nil
	}
	defer func() {
		if collection == nil {
			syscall.SyscallN(factory.v[14], factory.addr(), loader.addr())
		}
	}()
	hr, _, _ = syscall.SyscallN(factory.v[43], factory.addr(), uintptr(unsafe.Pointer(&builder))) // CreateFontSetBuilder
	if failed(hr) {
		return nil
	}
	defer releaseNative(builder)
	for _, data := range [][]byte{uiRegular, uiSemiBold} {
		var file *nativeObject
		// A nil owner instructs DirectWrite to copy the supplied bytes.
		hr, _, _ = syscall.SyscallN(loader.v[4], loader.addr(), factory.addr(), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0, uintptr(unsafe.Pointer(&file)))
		if failed(hr) {
			return nil
		}
		hr, _, _ = syscall.SyscallN(builder.v[7], builder.addr(), file.addr()) // AddFontFile
		releaseNative(file)
		if failed(hr) {
			return nil
		}
	}
	hr, _, _ = syscall.SyscallN(builder.v[6], builder.addr(), uintptr(unsafe.Pointer(&set))) // CreateFontSet
	if failed(hr) {
		return nil
	}
	defer releaseNative(set)
	hr, _, _ = syscall.SyscallN(factory.v[37], factory.addr(), set.addr(), uintptr(unsafe.Pointer(&collection))) // CreateFontCollectionFromFontSet
	if failed(hr) {
		return nil
	}
	return collection
})
