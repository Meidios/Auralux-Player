package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"
	"unsafe"
)

type fileDetails struct {
	path, depth, modified string
	size                  int64
	rate, channels        uint32
	seconds               float64
	scanned               time.Time
	missing               bool
}
type inspectorCache struct {
	entries map[string]fileDetails
	pending chan fileDetails
}

func (a *App) trackOffline(t Track) bool {
	if d, ok := a.inspector.entries[t.Path]; ok {
		return d.missing
	}
	return t.Missing
}

func (a *App) requestDetails(path string) {
	if path == "" || a.hwnd == 0 || a.updateClosing || !a.engineReady.Load() || a.inspector.pending != nil {
		return
	}
	if entry, ok := a.inspector.entries[path]; ok {
		ttl := time.Minute
		if entry.missing {
			ttl = 5 * time.Second
		}
		if time.Since(entry.scanned) < ttl {
			return
		}
	}
	// Only one probe at a time. Re-evaluate visible rows after delivery, so
	// scrolling past a large folder cannot queue thousands of file opens.
	result := make(chan fileDetails, 1)
	a.inspector.pending = result
	hwnd, engine := a.hwnd, a.engine
	tasks, ctx := a.backgroundTasks, a.workCtx
	tasks.Add(1)
	go func() {
		defer tasks.Done()
		info := probeDetailsContext(ctx, engine, path)
		if ctx.Err() != nil {
			return
		}
		result <- info
		postMessage(hwnd, msgDetailsReady, 0, 0)
	}()
}
func (a *App) acceptDetails() {
	if a.inspector.pending == nil {
		return
	}
	select {
	case entry := <-a.inspector.pending:
		if a.inspector.entries == nil || len(a.inspector.entries) >= 1024 {
			a.inspector.entries = make(map[string]fileDetails)
		}
		a.inspector.entries[entry.path] = entry
		a.inspector.pending = nil
		a.invalidateDynamic(dirtyInfo, a.layout.FileInfo)
		a.invalidateDynamic(dirtyPlaylist, a.layout.Playlist)
	default:
	}
}
func probeDetails(e *AudioEngine, path string) fileDetails {
	return probeDetailsContext(context.Background(), e, path)
}
func probeDetailsContext(ctx context.Context, e *AudioEngine, path string) fileDetails {
	d := fileDetails{path: path, modified: "—", depth: "—", scanned: time.Now()}
	if ctx.Err() != nil {
		return d
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		d.missing = true
		return d
	}
	d.size = st.Size()
	d.modified = st.ModTime().Format("2006-01-02 15:04")
	if ctx.Err() != nil {
		return d
	}
	d.depth = formatWAVBitDepth(path)
	// Decode-only stream. Never read from or reposition the playing channel.
	e.probeMu.RLock()
	defer e.probeMu.RUnlock()
	if ctx.Err() != nil || !e.ready.Load() || e.closing.Load() {
		return d
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	e.mu.Lock()
	device := e.selectedDevice
	e.mu.Unlock()
	if device >= 0 {
		e.pSetDevice.Call(uintptr(device))
	}
	stream, _, _ := e.pStreamCreateFile.Call(0, uintptr(unsafe.Pointer(utf16Ptr(path))), 0, 0, BASS_SAMPLE_FLOAT|BASS_STREAM_DECODE|BASS_UNICODE)
	if stream == 0 {
		return d
	}
	defer e.pStreamFree.Call(stream)
	if ctx.Err() != nil {
		return d
	}
	var info bassChannelInfo
	e.pChannelGetInfo.Call(stream, uintptr(unsafe.Pointer(&info)))
	d.rate, d.channels = info.Freq, info.Chans
	n, _, _ := e.pChannelGetLength.Call(stream, BASS_POS_BYTE)
	if n != ^uintptr(0) && d.rate > 0 && d.channels > 0 {
		d.seconds = float64(n) / (float64(d.rate) * float64(d.channels) * 4)
	}
	return d
}

func (a *App) drawFileInfoPanel(dc uintptr) {
	r := a.layout.FileInfo
	t, playing := a.selectedFileInfoTrack()
	var rows [][2]string
	if t != nil {
		d, found := a.inspector.entries[t.Path]
		if playing {
			d.rate, d.channels = a.frame.rate, a.frame.channels
			d.seconds = a.frame.duration
		}
		rate, length, size := "—", "—", "—"
		if d.rate > 0 {
			rate = fmt.Sprintf("%g kHz", float64(d.rate)/1000)
		}
		if d.seconds > 0 {
			length = formatTime(d.seconds)
		}
		if d.size > 0 {
			size = formatBytes(d.size)
		}
		if !found {
			d.depth, d.modified = "—", "—"
		}
		rows = [][2]string{{"Format", fileExtLabel(t.Path)}, {"Duration", length}, {"Sample rate", rate}, {"Bit depth", d.depth}, {"Channels", channelLayoutLabel(int(d.channels))}, {"Size", size}, {"Modified", d.modified}}
		if rectH(r) >= 246 {
			rows = append(rows, [2]string{"Avg bitrate", formatAvgBitrate(d.size, d.seconds)})
		}
	}
	a.paintPanel(dc, r, func(p panelPainter) {
		p.solid(r, cPanel, 0)
		p.label(makeRect(r.Left+41, r.Top, 86, sectionHeight), "File info", cText, 15, 600, alignLeft)
		if t == nil {
			p.label(makeRect(r.Left+14, r.Top+44, rectW(r)-28, 24), "Select a track to inspect it", cMuted, 13, 400, alignLeft)
			return
		}
		for _, btn := range []RECT{a.layout.FileInfoFolderBtn, a.layout.FileInfoCopyBtn} {
			if bg := a.feedback(btn, cPanel, false); bg != cPanel {
				p.solid(btn, bg, controlRadius)
			}
		}
		p.label(makeRect(r.Left+13, r.Top+36, rectW(r)-26, 23), t.Name, cText, 13, 600, alignLeft)
		if a.trackOffline(*t) {
			p.label(makeRect(r.Left+13, r.Top+66, rectW(r)-26, 24), "File offline", cWarn, 14, 600, alignLeft)
			p.label(makeRect(r.Left+13, r.Top+92, rectW(r)-26, 22), "Double-click to retry", cMuted, 13, 400, alignLeft)
			p.label(makeRect(r.Left+13, r.Top+118, rectW(r)-26, 22), t.Path, cText, 12, 400, alignLeft)
			return
		}
		h := min(26, (rectH(r)-62)/int32(len(rows)))
		for i, row := range rows {
			y := r.Top + 58 + int32(i)*h
			p.label(makeRect(r.Left+13, y, 74, h), row[0], cMuted, 13, 400, alignLeft)
			p.label(makeRect(r.Left+88, y, rectW(r)-101, h), row[1], cText, 13, 500, alignRight)
		}
	})
	a.vector(dc, "work_file", "playlist_track", makeRect(r.Left+panelInset, r.Top, 20, sectionHeight), 19, cMuted)
	if t != nil {
		a.vector(dc, "work_folder", "work_folder", a.layout.FileInfoFolderBtn, 19, cMuted)
		a.vector(dc, "work_copy", "work_copy", a.layout.FileInfoCopyBtn, 18, cMuted)
	}
}
