package main

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func releaseDropInterface(p uintptr) {
	vt := *(*uintptr)(unsafe.Pointer(p))
	syscall.SyscallN(*(*uintptr)(unsafe.Pointer(vt + 2*unsafe.Sizeof(p))), p)
}

func testDropStream(t *testing.T, h uintptr) uintptr {
	var stream uintptr
	if hr, _, _ := modOle32.NewProc("CreateStreamOnHGlobal").Call(h, 1, uintptr(unsafe.Pointer(&stream))); hr != 0 {
		t.Fatalf("stream HRESULT %x", hr)
	}
	return stream
}

// Test the system's COM proxy, including a delayed GetData after another
// drag has started. The child receives only file names and serves no UI.
func TestDropAcrossProcesses(t *testing.T) {
	if paths := os.Getenv("AURALUX_TEST_DROP_SOURCE"); paths != "" {
		serveTestDrop(t, strings.Split(paths, "\n"))
		return
	}
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "Z 中文 02.wav"), filepath.Join(dir, "A 中文 01.wav")}
	for _, path := range paths {
		if err := os.WriteFile(path, silentWAV(48000, 2, 960), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{}
	got := remoteDropPaths(t, paths, a)
	if !slices.Equal(a.pendingOpen, paths) {
		t.Fatalf("OLE order %v", a.pendingOpen)
	}
	a.pendingOpen = nil
	a.onDrop(buildHDROPHandle(dropFilesBytes(got)))
	if !slices.Equal(a.pendingOpen, paths) {
		t.Fatalf("startup order %v", a.pendingOpen)
	}
}

func serveTestDrop(t *testing.T, paths []string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !oleInitialize() {
		t.Fatal("source OLE")
	}
	defer modOle32.NewProc("OleUninitialize").Call()
	obj := newFileDataObject(dropFilesBytes(paths))
	stream := testDropStream(t, 0)
	defer releaseDropInterface(stream)
	hr, _, _ := modOle32.NewProc("CoMarshalInterface").Call(stream, uintptr(unsafe.Pointer(&iidIDataObject)), obj.ptr(), 0, 0, 0)
	dataRelease(obj.ptr())
	if hr != 0 {
		t.Fatalf("marshal HRESULT %x", hr)
	}
	other := newFileDataObject(dropFilesBytes([]string{"C:\\another.wav"}))
	defer dataRelease(other.ptr())
	runtime.GC()
	var h uintptr
	if hr, _, _ := modOle32.NewProc("GetHGlobalFromStream").Call(stream, uintptr(unsafe.Pointer(&h))); hr != 0 {
		t.Fatal(hr)
	}
	size, _, _ := modKernel32.NewProc("GlobalSize").Call(h)
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 || size == 0 {
		t.Fatal("empty stream")
	}
	if err := binary.Write(os.Stdout, binary.LittleEndian, uint32(size)); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stdout.Write(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), size))
	procGlobalUnlock.Call(h)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { io.Copy(io.Discard, os.Stdin); close(done) }()
	peek := modUser32.NewProc("PeekMessageW")
	for {
		select {
		case <-done:
			return
		default:
		}
		var msg MSG
		if ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1); ok != 0 {
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		time.Sleep(time.Millisecond)
	}
}

func remoteDropPaths(t *testing.T, paths []string, a *App) []string {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !oleInitialize() {
		t.Fatal("target OLE")
	}
	defer modOle32.NewProc("OleUninitialize").Call()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDropAcrossProcesses$")
	cmd.Env = append(os.Environ(), "AURALUX_TEST_DROP_SOURCE="+strings.Join(paths, "\n"))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	// Never accept an external file or caller-supplied stream for unmarshalling.
	var size uint32
	if err = binary.Read(out, binary.LittleEndian, &size); err != nil || size == 0 || size > 65536 {
		t.Fatal("invalid COM stream", size, err)
	}
	buf := make([]byte, size)
	if _, err = io.ReadFull(out, buf); err != nil {
		t.Fatal(err)
	}
	h := buildHDROPHandle(buf)
	if h == 0 {
		t.Fatal("allocation")
	}
	stream := testDropStream(t, h)
	defer releaseDropInterface(stream)
	var proxy uintptr
	if hr, _, _ := modOle32.NewProc("CoUnmarshalInterface").Call(stream, uintptr(unsafe.Pointer(&iidIDataObject)), uintptr(unsafe.Pointer(&proxy))); hr != 0 {
		t.Fatalf("unmarshal HRESULT %x", hr)
	}
	defer releaseDropInterface(proxy)
	got := readDropObject(t, proxy, paths)
	if a != nil {
		hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))), 0, 0x80000000, 0, 0, 320, 200, 0, 0, getModuleHandle(), 0)
		if hwnd == 0 {
			t.Fatal("target window")
		}
		defer procDestroyWindow.Call(hwnd)
		a.hwnd = hwnd
		if !a.registerFileTarget() {
			t.Fatal("RegisterDragDrop")
		}
		defer a.revokeFileTarget()
		deliverTestDrop(t, proxy)
	}
	t.Logf("OLE process %d -> %d, delayed GetData preserved %d paths", cmd.Process.Pid, os.Getpid(), len(got))
	return got
}

// Exercise the registered target ABI with the object supplied by the other
// process. The operating system's mouse hit testing is outside this test.
func deliverTestDrop(t *testing.T, obj uintptr) {
	t.Helper()
	var effect uint32
	var pin runtime.Pinner
	pin.Pin(&effect)
	defer pin.Unpin()
	dst := fileTarget.ptr()
	check := func(slot int, want uint32, args ...uintptr) {
		t.Helper()
		hr, _, _ := syscall.SyscallN(fileTarget.callbacks[slot], append([]uintptr{dst}, args...)...)
		if uint32(hr) != hrSOK || effect != want {
			t.Fatalf("IDropTarget slot %d hr=%x effect=%d want=%d", slot, hr, effect, want)
		}
	}
	ptr := uintptr(unsafe.Pointer(&effect))
	effect = 2
	check(3, 0, obj, 0, 0, ptr)
	check(5, 0)
	effect = 4
	check(3, 4, obj, 0, 0, ptr)
	check(5, 4)
	effect = 1
	check(4, 0, 0, 0, ptr)
	effect = 3
	check(3, 1, obj, 0, 0, ptr)
	check(4, 1, 0, 0, ptr)
	check(6, 1, obj, 0, 0, ptr)
	check(4, 0, 0, 0, ptr)
}
