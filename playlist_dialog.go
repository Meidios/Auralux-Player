//go:build windows

package main

import (
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	nameDialogClass = "AuraluxPlaylistNameDialog"
	nameEditID      = 6101
	emSetSel        = 0x00B1
)

type nameDialogState struct {
	hwnd             uintptr
	edit             uintptr
	confirm, dismiss uintptr
	result           string
	errorMessage     string
	done             bool
	accepted         bool
	dpi              uint32
	editBrush        uintptr
	fontBody         uintptr
	fontSmall        uintptr
	fontButton       uintptr
	validate         func(string) string
}

var (
	nameDialogOnce     sync.Once
	nameDialogReady    bool
	nameDialogCallback uintptr
	currentNameDialog  *nameDialogState
)

func registerNameDialogClass() bool {
	nameDialogOnce.Do(func() {
		nameDialogCallback = syscall.NewCallback(nameDialogWndProc)
		wc := WNDCLASSEX{
			CbSize:        uint32(unsafe.Sizeof(WNDCLASSEX{})),
			LpfnWndProc:   nameDialogCallback,
			HInstance:     getModuleHandle(),
			HCursor:       mustLoadCursor(IDC_ARROW),
			LpszClassName: utf16Ptr(nameDialogClass),
		}
		r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		nameDialogReady = r != 0
	})
	return nameDialogReady
}

func nameDialogText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	buf := make([]uint16, int(n)+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

func nameDialogInputRect(dpi uint32) RECT {
	return makeRect(scaleDPI(20, dpi), scaleDPI(46, dpi), scaleDPI(380, dpi), scaleDPI(36, dpi))
}

func nameDialogButtonRects(dpi uint32) (RECT, RECT) {
	ok := makeRect(scaleDPI(234, dpi), scaleDPI(116, dpi), scaleDPI(78, dpi), scaleDPI(32, dpi))
	cancel := makeRect(scaleDPI(322, dpi), scaleDPI(116, dpi), scaleDPI(78, dpi), scaleDPI(32, dpi))
	return ok, cancel
}

func submitNameDialog(state *nameDialogState) {
	if state == nil || state.done {
		return
	}
	value := nameDialogText(state.edit)
	if state.validate != nil {
		if reason := state.validate(value); reason != "" {
			state.errorMessage = reason
			invalidate(state.hwnd)
			procSetFocus.Call(state.edit)
			procSendMessageW.Call(state.edit, emSetSel, 0, ^uintptr(0))
			return
		}
	}
	state.result = strings.TrimSpace(value)
	state.accepted = true
	state.done = true
	procDestroyWindow.Call(state.hwnd)
}

func cancelNameDialog(state *nameDialogState) {
	if state == nil || state.done {
		return
	}
	state.done = true
	procDestroyWindow.Call(state.hwnd)
}

func paintNameDialog(hwnd uintptr, state *nameDialogState) {
	var ps PAINTSTRUCT
	dc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	var client RECT
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client)))
	fill(dc, client, cBG)
	dpi := state.dpi
	text(dc, tr("Playlist 名称"), makeRect(scaleDPI(20, dpi), scaleDPI(17, dpi), scaleDPI(380, dpi), scaleDPI(22, dpi)), state.fontBody, cMuted, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
	input := nameDialogInputRect(dpi)
	fillRound(dc, input, scaleDPI(6, dpi), cCard)
	edge := cBorder
	if focus, _, _ := getFocusWindow.Call(); focus == state.edit {
		edge = cText
	}
	strokeRound(dc, input, scaleDPI(6, dpi), edge, 1)
	message := tr("最长 64 个字符，名称不可重复")
	messageColor := cFaint
	if state.errorMessage != "" {
		message = state.errorMessage
		messageColor = cDanger
	}
	text(dc, message, makeRect(scaleDPI(22, dpi), scaleDPI(87, dpi), scaleDPI(376, dpi), scaleDPI(20, dpi)), state.fontSmall, messageColor, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
}

func nameDialogWndProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	state := currentNameDialog
	switch msg {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		if state != nil {
			paintNameDialog(hwnd, state)
			return 0
		}
	case WM_CTLCOLOREDIT:
		if state != nil {
			procSetTextColor.Call(wparam, uintptr(cText))
			procSetBkColor.Call(wparam, uintptr(cCard))
			return state.editBrush
		}
	case 0x2b: // WM_DRAWITEM
		if state != nil && ownerButton(lparam, state.dpi) {
			return 1
		}
	case WM_COMMAND:
		// The edit sends EN_SETFOCUS / EN_KILLFOCUS to its parent.
		if state != nil && lparam == state.edit && (wparam>>16 == 0x100 || wparam>>16 == 0x200) {
			invalidate(hwnd)
		}
		if state != nil && wparam>>16 == 0 {
			switch wparam & 0xffff {
			case IDOK:
				submitNameDialog(state)
				return 0
			case IDCANCEL:
				cancelNameDialog(state)
				return 0
			}
		}
	case WM_CLOSE:
		cancelNameDialog(state)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wparam, lparam)
	return r
}

func createDialogControl(parent uintptr, className, textValue string, style, exStyle uintptr, x, y, w, h int32, id uintptr) uintptr {
	r, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(utf16Ptr(className))),
		uintptr(unsafe.Pointer(utf16Ptr(textValue))),
		style,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		parent, id, getModuleHandle(), 0,
	)
	return r
}

func destroyNameDialogResources(state *nameDialogState) {
	deleteObject(state.editBrush)
	for _, font := range []uintptr{state.fontBody, state.fontSmall, state.fontButton} {
		deleteObject(font)
	}
}

func newNameDialog(app *App, title, initial string, validate func(string) string) *nameDialogState {
	if app == nil || app.hwnd == 0 || !registerNameDialogClass() {
		return nil
	}
	dpi := app.currentDPI()
	w, h := scaleDPI(420, dpi), scaleDPI(190, dpi)
	var owner RECT
	procGetWindowRect.Call(app.hwnd, uintptr(unsafe.Pointer(&owner)))
	x := owner.Left + (rectW(owner)-w)/2
	y := owner.Top + (rectH(owner)-h)/2
	state := &nameDialogState{
		dpi:        dpi,
		validate:   validate,
		editBrush:  newBrush(cCard),
		fontBody:   createFont(scaleDPI(14, dpi), FW_NORMAL),
		fontSmall:  createFont(scaleDPI(12, dpi), FW_NORMAL),
		fontButton: createFont(scaleDPI(13, dpi), FW_SEMIBOLD),
	}
	currentNameDialog = state
	hwnd, _, _ := procCreateWindowExW.Call(
		WS_EX_DLGMODALFRAME,
		uintptr(unsafe.Pointer(utf16Ptr(nameDialogClass))),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		WS_CAPTION|WS_SYSMENU|0x02000000, // WS_CLIPCHILDREN
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		app.hwnd, 0, getModuleHandle(), 0,
	)
	if hwnd == 0 {
		currentNameDialog = nil
		destroyNameDialogResources(state)
		return nil
	}
	state.hwnd = hwnd
	var client RECT
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client)))
	w += scaleDPI(420, dpi) - rectW(client)
	h += scaleDPI(166, dpi) - rectH(client)
	procSetWindowPos.Call(hwnd, 0, uintptr(owner.Left+(rectW(owner)-w)/2), uintptr(owner.Top+(rectH(owner)-h)/2), uintptr(w), uintptr(h), SWP_NOZORDER|SWP_NOACTIVATE)
	setWindowThemeMode(hwnd, app.themeMode == 0)

	input := nameDialogInputRect(dpi)
	state.edit = createDialogControl(
		hwnd, "EDIT", initial,
		WS_CHILD|WS_VISIBLE|WS_TABSTOP|ES_AUTOHSCROLL, 0,
		input.Left+scaleDPI(8, dpi), input.Top+scaleDPI(6, dpi), rectW(input)-scaleDPI(16, dpi), rectH(input)-scaleDPI(12, dpi), nameEditID,
	)
	ok, cancel := nameDialogButtonRects(dpi)
	add := func(r RECT, label string, id uintptr) uintptr {
		b := createDialogControl(hwnd, "BUTTON", label, WS_CHILD|WS_VISIBLE|WS_TABSTOP|0xb, 0, r.Left, r.Top, rectW(r), rectH(r), id)
		if b != 0 {
			procSendMessageW.Call(b, WM_SETFONT, state.fontButton, 1)
			subclassButton.Call(b, buttonCallback, 1, 0)
		}
		return b
	}
	state.confirm = add(ok, tr("确定"), IDOK)
	state.dismiss = add(cancel, tr("取消"), IDCANCEL)
	if state.edit == 0 || state.confirm == 0 || state.dismiss == 0 {
		procDestroyWindow.Call(hwnd)
		currentNameDialog = nil
		destroyNameDialogResources(state)
		return nil
	}
	procSendMessageW.Call(state.edit, WM_SETFONT, state.fontBody, 1)

	return state
}

func promptPlaylistName(app *App, title, initial string, validate func(string) string) (string, bool) {
	state := newNameDialog(app, title, initial, validate)
	if state == nil {
		return "", false
	}
	hwnd := state.hwnd
	procEnableWindow.Call(app.hwnd, 0)
	procShowWindow.Call(hwnd, SW_SHOW)
	procUpdateWindow.Call(hwnd)
	procSetForegroundWindow.Call(hwnd)
	procSetFocus.Call(state.edit)
	procSendMessageW.Call(state.edit, emSetSel, 0, ^uintptr(0))

	quitRequested := false
	for !state.done {
		var msg MSG
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			quitRequested = r == 0
			break
		}
		if msg.Hwnd == hwnd || msg.Hwnd == state.edit || msg.Hwnd == state.confirm || msg.Hwnd == state.dismiss {
			if msg.Message == WM_KEYDOWN {
				switch msg.WParam {
				case VK_ESCAPE:
					cancelNameDialog(state)
					continue
				case VK_RETURN:
					if msg.Hwnd == state.dismiss {
						cancelNameDialog(state)
					} else {
						submitNameDialog(state)
					}
					continue
				}
			}
			if handled, _, _ := procIsDialogMessageW.Call(hwnd, uintptr(unsafe.Pointer(&msg))); handled != 0 {
				continue
			}
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	if !state.done {
		procDestroyWindow.Call(hwnd)
	}
	procEnableWindow.Call(app.hwnd, 1)
	procSetForegroundWindow.Call(app.hwnd)
	currentNameDialog = nil
	destroyNameDialogResources(state)
	if quitRequested {
		procPostQuitMessage.Call(0)
	}
	return state.result, state.accepted
}
