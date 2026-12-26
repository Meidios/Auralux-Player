package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Respect a relocated Downloads folder. Failure to resolve it only disables reuse.
func downloadsFolder() string {
	id := oleGUID{0x374de290, 0x123f, 0x4565, [8]byte{0x91, 0x64, 0x39, 0xc4, 0x92, 0x5e, 0x46, 0x7b}}
	var path *uint16
	hr, _, _ := modShell32.NewProc("SHGetKnownFolderPath").Call(uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&path)))
	if path == nil {
		return ""
	}
	defer modOle32.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(path)))
	if hr != 0 {
		return ""
	}
	n, _, _ := modKernel32.NewProc("lstrlenW").Call(uintptr(unsafe.Pointer(path)))
	if n == 0 || n > 32767 {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice(path, n))
}

func processImage(h syscall.Handle) (string, error) {
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	ok, _, err := modKernel32.NewProc("QueryFullProcessImageNameW").Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return "", err
	}
	path := syscall.UTF16ToString(buf[:size])
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Base(path), "AuraluxPlayer.exe") {
		return "", errInvalid
	}
	return path, nil
}

// Read the fixed VS_VERSION_INFO embedded by Embed_Windows_Icon.ps1.
func playerFileVersion(path string) (string, error) {
	var sys [32768]uint16
	n, _, e := modKernel32.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&sys[0])), uintptr(len(sys)))
	if n == 0 || n >= uintptr(len(sys)) {
		return "", e
	}
	dll, err := syscall.LoadDLL(filepath.Join(syscall.UTF16ToString(sys[:n]), "version.dll"))
	if err != nil {
		return "", err
	}
	defer dll.Release()
	size := dll.MustFindProc("GetFileVersionInfoSizeW")
	get := dll.MustFindProc("GetFileVersionInfoW")
	query := dll.MustFindProc("VerQueryValueW")
	name := utf16Ptr(path)
	length, _, err := size.Call(uintptr(unsafe.Pointer(name)), 0)
	if length == 0 {
		return "", err
	}
	if length > 1<<20 {
		return "", errInvalid
	}
	data := make([]byte, length)
	ok, _, err := get.Call(uintptr(unsafe.Pointer(name)), 0, length, uintptr(unsafe.Pointer(&data[0])))
	if ok == 0 {
		return "", err
	}
	var info *[4]uint32
	var count uint32
	ok, _, _ = query.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(utf16Ptr("\\"))), uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&count)))
	if ok == 0 || count < 16 || info == nil || info[0] != 0xfeef04bd || info[3]&0xffff != 0 {
		return "", errInvalid
	}
	version := fmt.Sprintf("%d.%d.%d", info[2]>>16, info[2]&0xffff, info[3]>>16)
	runtime.KeepAlive(data)
	return version, nil
}

func waitForExit(h syscall.Handle, timeout time.Duration) error {
	event, err := syscall.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
	if err != nil {
		return err
	}
	if event != syscall.WAIT_OBJECT_0 {
		return errors.New("process exit timed out")
	}
	var code uint32
	if err = syscall.GetExitCodeProcess(h, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("process exited with code %d", code)
	}
	return nil
}

// A normal double click has none of these switches. In-app updates keep the
// installed directory, suppress the wizard and never reboot Windows.
func updateSetupArgs(dir string) string {
	return "/SP- /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /RESTARTEXITCODE=3010 /NOCLOSEAPPLICATIONS /NORESTARTAPPLICATIONS /DIR=\"" + dir + "\""
}

type shellExecuteInfo struct {
	Size, Mask                        uint32
	Window                            uintptr
	Verb, File, Parameters, Directory *uint16
	Show                              int32
	Instance, IDList, Class, ClassKey uintptr
	HotKey                            uint32
	Icon                              uintptr
	Process                           syscall.Handle
}

func runSilentSetup(path, dir string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !oleInitialize() {
		return errors.New("cannot initialize the Windows shell")
	}
	defer modOle32.NewProc("OleUninitialize").Call()
	// Let the original installer request elevation. The helper stays unelevated
	// and restarts the player in the original user's session.
	info := shellExecuteInfo{Mask: 0x40 | 0x100 | 0x400, Verb: utf16Ptr("open"), File: utf16Ptr(path), Parameters: utf16Ptr(updateSetupArgs(dir)), Directory: utf16Ptr(dir), Show: SW_SHOW}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, err := modShell32.NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return err
	}
	if info.Process == 0 {
		return errors.New("installer process unavailable")
	}
	defer syscall.CloseHandle(info.Process)
	return waitForExit(info.Process, 15*time.Minute)
}

func regularPlayer(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && strings.EqualFold(filepath.Base(path), "AuraluxPlayer.exe")
}
