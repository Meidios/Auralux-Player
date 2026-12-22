package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"
)

func TestAppIconFrames(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	path, err := filepath.Abs("Auralux.ico")
	if err != nil {
		t.Fatal(err)
	}
	destroyIcon := modUser32.NewProc("DestroyIcon")
	flush := modGdi32.NewProc("GdiFlush")
	for _, px := range []int32{16, 20, 24, 32, 48, 64, 128, 256} {
		config, err := png.DecodeConfig(bytes.NewReader(appIconFrame(px)))
		if err != nil || config.Width != int(px) || config.Height != int(px) {
			t.Fatalf("missing %dpx ICO frame: %v %v", px, config, err)
		}
		want, _, _ := procLoadImageW.Call(0, uintptr(unsafe.Pointer(utf16Ptr(path))), IMAGE_ICON, uintptr(px), uintptr(px), LR_LOADFROMFILE)
		got := appIcon(px)
		if want == 0 || got == 0 || got != appIcon(px) {
			t.Fatalf("cannot load or reuse %dpx icon", px)
		}
		dc, buf := testSurface(t, px, px)
		reference, ref := testSurface(t, px, px)
		drawIconEx.Call(reference, 0, 0, want, uintptr(px), uintptr(px), 0, 0, 3)
		drawAppIcon(dc, 0, 0, px)
		flush.Call()
		destroyIcon.Call(want)
		if !bytes.Equal(buf, ref) {
			t.Errorf("%dpx app icon differs from the Windows ICO", px)
		}
		// A leftover .syso can silently add a localized icon group that
		// takes precedence over the neutral group in packaged builds.
		if linked, _, _ := procLoadImageW.Call(getModuleHandle(), 1, IMAGE_ICON, uintptr(px), uintptr(px), 0); linked != 0 {
			clear(buf)
			drawIconEx.Call(dc, 0, 0, linked, uintptr(px), uintptr(px), 0, 0, 3)
			flush.Call()
			destroyIcon.Call(linked)
			if !bytes.Equal(buf, ref) {
				t.Errorf("stale %dpx Windows icon resource: check for an old .syso", px)
			}
		}
		// The antialiased 16px frame has an almost transparent corner (alpha 1).
		if buf[3] > 1 || buf[(px*px/2+px/2)*4] < 200 {
			t.Errorf("%dpx lost transparency or play symbol", px)
		}
	}
}

func TestAppIconDPI(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const w, h = 400, 160
	dc, buf := testSurface(t, w, h)
	for row, bg := range []uint32{rgb(31, 32, 35), rgb(239, 242, 246)} {
		y := int32(row * h / 2)
		fill(dc, makeRect(0, y, w, h/2), bg)
		x := int32(16)
		for _, px := range []int32{16, 20, 24, 28, 32, 40, 48, 64} {
			if appIcon(px) == 0 {
				t.Fatalf("cannot load %dpx icon", px)
			}
			drawAppIcon(dc, x, y+(h/2-px)/2, px)
			x += px + 16
		}
	}
	if out := os.Getenv("AURALUX_PREVIEW_DIR"); out != "" {
		exportWorkspace(t, out, "app-icons.png", w, h, buf)
	}
}
