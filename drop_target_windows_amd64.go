package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

// One main window, on the OLE apartment thread. The static target lives for
// the process lifetime. Do not retain the source's IDataObject between calls.
var fileTarget struct {
	comObject
	app          *App
	acceptsFiles bool
}

var iidIDropTarget = oleGUID{0x122, 0, 0, iidIUnknown.Data4}

func init() {
	fileTarget.install(targetQueryInterface, comAddRef, comRelease, targetEnter, targetOver, targetLeave, targetDrop)
}

func (a *App) registerFileTarget() bool {
	if fileTarget.app != nil || a.hwnd == 0 {
		return false
	}
	hr, _, _ := modOle32.NewProc("RegisterDragDrop").Call(a.hwnd, fileTarget.ptr())
	if hr != hrSOK {
		return false
	}
	fileTarget.app = a
	return true
}

func (a *App) revokeFileTarget() {
	if fileTarget.app != a {
		return
	}
	fileTarget.app = nil
	fileTarget.acceptsFiles = false
	modOle32.NewProc("RevokeDragDrop").Call(a.hwnd)
}

func targetQueryInterface(this, iid, out uintptr) uintptr {
	if out == 0 {
		return hrEInvalidArg
	}
	result := (*uintptr)(unsafe.Pointer(out))
	*result = 0
	if !iidIUnknown.equals(iid) && !iidIDropTarget.equals(iid) {
		return hrENoInterface
	}
	*result = this
	return hrSOK
}

// POINTL is passed as one eight-byte argument on Windows x64.
func targetEnter(this, data, keys, point, effect uintptr) uintptr {
	fileTarget.acceptsFiles = false
	if effect == 0 {
		return hrEInvalidArg
	}
	if a := fileTarget.app; a != nil && !a.dragOutActive && data != 0 {
		fileTarget.acceptsFiles = requestFileData(data, nil)
	}
	return targetOver(this, keys, point, effect)
}

func targetOver(this, keys, point, effect uintptr) uintptr {
	if effect == 0 {
		return hrEInvalidArg
	}
	flags := (*uint32)(unsafe.Pointer(effect))
	const link = 4
	if !fileTarget.acceptsFiles || fileTarget.app == nil || fileTarget.app.dragOutActive {
		*flags = DROPEFFECT_NONE
	} else if *flags&DROPEFFECT_COPY != 0 {
		*flags = DROPEFFECT_COPY
	} else {
		*flags &= link // Never tell the source to remove the original.
	}
	return hrSOK
}

func targetLeave(this uintptr) uintptr {
	fileTarget.acceptsFiles = false
	return hrSOK
}

func targetDrop(this, data, keys, point, effect uintptr) uintptr {
	defer targetLeave(this)
	if hr := targetOver(this, keys, point, effect); hr != hrSOK {
		return hr
	}
	flags := (*uint32)(unsafe.Pointer(effect))
	allowed := *flags
	*flags = DROPEFFECT_NONE
	a := fileTarget.app
	if allowed == 0 || data == 0 {
		return hrSOK
	}
	var medium stgMedium
	if !requestFileData(data, &medium) {
		return hrSOK
	}
	defer modOle32.NewProc("ReleaseStgMedium").Call(uintptr(unsafe.Pointer(&medium)))
	// The remote GetData can pump messages, including window close.
	if medium.Tymed != TYMED_HGLOBAL || medium.Value == 0 || a != fileTarget.app {
		return hrSOK
	}
	paths := dropPaths(medium.Value)
	if len(paths) != 0 {
		a.importDrop(paths)
		*flags = allowed
	}
	return hrSOK
}

func requestFileData(data uintptr, medium *stgMedium) bool {
	format := formatEtc{CfFormat: CF_HDROP, DwAspect: DVASPECT_CONTENT, Lindex: -1, Tymed: TYMED_HGLOBAL}
	var pin runtime.Pinner
	pin.Pin(&format)
	defer pin.Unpin()
	vt := *(*uintptr)(unsafe.Pointer(data))
	const stride = unsafe.Sizeof(data)
	if medium == nil {
		query := *(*uintptr)(unsafe.Pointer(vt + 5*stride))
		hr, _, _ := syscall.SyscallN(query, data, uintptr(unsafe.Pointer(&format)))
		return uint32(hr) == hrSOK
	}
	pin.Pin(medium)
	get := *(*uintptr)(unsafe.Pointer(vt + 3*stride))
	hr, _, _ := syscall.SyscallN(get, data, uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(medium)))
	return uint32(hr) == hrSOK
}
