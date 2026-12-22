package main

import (
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// One IAccessible for the process's one STA workspace. COM marshals client
// calls back to the UI thread. The static owner keeps one reference until exit.
// On Windows x64, by-value VARIANT arguments are passed indirectly.
const objClient = 0xfffffffc

type accVariant struct {
	vt       uint16
	reserved [3]uint16
	number   int32
	pad      [12]byte
}

var (
	iidAccessible    = oleGUID{0x618736e0, 0x3c3d, 0x11cf, [8]byte{0x81, 0x0c, 0, 0xaa, 0, 0x38, 0x9b, 0x71}}
	iidDispatch      = oleGUID{0x00020400, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	oleAcc           = syscall.NewLazyDLL("oleacc.dll")
	objectResult     = oleAcc.NewProc("LresultFromObject")
	windowAccessible = oleAcc.NewProc("AccessibleObjectFromWindow")
	allocAccString   = syscall.NewLazyDLL("oleaut32.dll").NewProc("SysAllocString")
	workspaceAcc     comObject
	accOnce          sync.Once
	accRefs          atomic.Int32
)

func accAddRef(this uintptr) uintptr  { return uintptr(accRefs.Add(1)) }
func accRelease(this uintptr) uintptr { return uintptr(accRefs.Add(-1)) }
func accQuery(this, iid, out uintptr) uintptr {
	if out == 0 {
		return hrEInvalidArg
	}
	p := (*uintptr)(unsafe.Pointer(out))
	*p = 0
	if !iidAccessible.equals(iid) && !iidDispatch.equals(iid) && !iidIUnknown.equals(iid) {
		return hrENoInterface
	}
	*p = this
	accAddRef(this)
	return hrSOK
}
func accNumber(out uintptr, n int32) uintptr {
	if out == 0 {
		return hrEInvalidArg
	}
	*(*accVariant)(unsafe.Pointer(out)) = accVariant{vt: 3, number: n}
	return hrSOK
}
func accNode(arg uintptr) (accessibleControl, bool) {
	if theApp == nil || theApp.hwnd == 0 || arg == 0 {
		return accessibleControl{}, false
	}
	v := (*accVariant)(unsafe.Pointer(arg))
	if v.vt != 3 || v.number < 0 {
		return accessibleControl{}, false
	}
	nodes := theApp.accessibleControls()
	if int(v.number) >= len(nodes) {
		return accessibleControl{}, false
	}
	return nodes[v.number], true
}
func accString(get func(accessibleControl) string) func(uintptr, uintptr, uintptr) uintptr {
	return func(this, arg, out uintptr) uintptr {
		if out == 0 {
			return hrEInvalidArg
		}
		dest := (*uintptr)(unsafe.Pointer(out))
		*dest = 0
		n, ok := accNode(arg)
		if !ok {
			return hrEInvalidArg
		}
		value := get(n)
		if value == "" {
			return hrSFalse
		}
		ptr, err := syscall.UTF16PtrFromString(value)
		if err != nil {
			return hrEInvalidArg
		}
		*dest, _, _ = allocAccString.Call(uintptr(unsafe.Pointer(ptr)))
		if *dest == 0 {
			return hrEOutOfMemory
		}
		return hrSOK
	}
}
func accParent(this, out uintptr) uintptr {
	if out == 0 {
		return hrEInvalidArg
	}
	*(*uintptr)(unsafe.Pointer(out)) = 0
	if theApp == nil || theApp.hwnd == 0 {
		return hrSFalse
	}
	hr, _, _ := windowAccessible.Call(theApp.hwnd, 0, uintptr(unsafe.Pointer(&iidAccessible)), out)
	return hr
}
func accCount(this, out uintptr) uintptr {
	if out == 0 {
		return hrEInvalidArg
	}
	var count int32
	if theApp != nil && theApp.hwnd != 0 {
		count = int32(len(theApp.accessibleControls()) - 1)
	}
	*(*int32)(unsafe.Pointer(out)) = count
	return hrSOK
}
func accChild(this, arg, out uintptr) uintptr {
	if out == 0 {
		return hrEInvalidArg
	}
	*(*uintptr)(unsafe.Pointer(out)) = 0
	return hrSFalse
}
func accRole(this, arg, out uintptr) uintptr {
	n, ok := accNode(arg)
	if !ok {
		return hrEInvalidArg
	}
	return accNumber(out, n.role)
}
func accState(this, arg, out uintptr) uintptr {
	n, ok := accNode(arg)
	if !ok {
		return hrEInvalidArg
	}
	focus, _, _ := getFocusWindow.Call()
	if focus != theApp.hwnd {
		n.state &^= accFocused
	} else if n.role == accClient && theApp.nav.focus == "" && !theApp.playlistMenuOpen {
		n.state |= accFocused
	}
	return accNumber(out, n.state)
}
func accFocus(this, out uintptr) uintptr {
	if out == 0 {
		return hrEInvalidArg
	}
	*(*accVariant)(unsafe.Pointer(out)) = accVariant{}
	focus, _, _ := getFocusWindow.Call()
	if theApp == nil || focus == 0 || focus != theApp.hwnd {
		return hrSFalse
	}
	return accNumber(out, int32(theApp.accessibleFocus(theApp.accessibleControls())))
}
func accSelectFocus(this, flags, arg uintptr) uintptr {
	n, ok := accNode(arg)
	if !ok || flags != 1 || n.state&accUnavailable != 0 {
		return hrEInvalidArg
	}
	a := theApp
	if currentNotice != nil || currentNameDialog != nil || activePopup != nil || a.dragMode != 0 {
		return hrSFalse
	}
	procSetFocus.Call(a.hwnd)
	if n.role == accClient {
		a.clearNavigation()
	} else if n.role == accMenuItem {
		a.menuIndex = n.menu
		invalidate(a.hwnd)
	} else {
		a.focusControl(n.controlRef)
	}
	a.announceFocus()
	return hrSOK
}
func accLocation(this, x, y, w, h, arg uintptr) uintptr {
	n, ok := accNode(arg)
	if !ok || x == 0 || y == 0 || w == 0 || h == 0 {
		return hrEInvalidArg
	}
	r := theApp.accessibleBounds(n)
	*(*int32)(unsafe.Pointer(x)) = r.Left
	*(*int32)(unsafe.Pointer(y)) = r.Top
	*(*int32)(unsafe.Pointer(w)) = rectW(r)
	*(*int32)(unsafe.Pointer(h)) = rectH(r)
	return hrSOK
}
func accHitTest(this, x, y, out uintptr) uintptr {
	if out == 0 {
		return hrEInvalidArg
	}
	*(*accVariant)(unsafe.Pointer(out)) = accVariant{}
	if theApp == nil || theApp.hwnd == 0 {
		return hrSFalse
	}
	nodes := theApp.accessibleControls()
	for i := len(nodes) - 1; i >= 0; i-- {
		if pointInRect(int32(x), int32(y), theApp.accessibleBounds(nodes[i])) {
			return accNumber(out, int32(i))
		}
	}
	return hrSFalse
}
func workspaceObject(wp uintptr) uintptr {
	accOnce.Do(func() {
		accRefs.Store(1)
		// IUnknown, IDispatch, then IAccessible in the Windows SDK's oleacc.h order.
		// x64 uses caller cleanup for all the unused optional members.
		unsupported := func(this uintptr) uintptr { return hrENotImpl }
		workspaceAcc.install(accQuery, accAddRef, accRelease,
			func(this, out uintptr) uintptr {
				if out == 0 {
					return hrEInvalidArg
				}
				*(*uint32)(unsafe.Pointer(out)) = 0
				return hrSOK
			},
			unsupported, unsupported, unsupported,
			accParent, accCount, accChild,
			accString(func(n accessibleControl) string { return n.name }),
			accString(func(n accessibleControl) string { return n.value }),
			accString(func(n accessibleControl) string { return n.description }),
			accRole, accState, unsupported, unsupported,
			accString(func(n accessibleControl) string { return n.shortcut }), accFocus,
			unsupported, unsupported, accSelectFocus, accLocation, unsupported, accHitTest, unsupported, unsupported, unsupported)
	})
	result, _, _ := objectResult.Call(uintptr(unsafe.Pointer(&iidAccessible)), wp, workspaceAcc.ptr())
	return result
}
