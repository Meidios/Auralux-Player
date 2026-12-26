package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var errUpdateStopTimeout = errors.New("后台任务停止超时")
var moveFileExW = modKernel32.NewProc("MoveFileExW")

const (
	moveFileReplaceExisting = 0x1
	moveFileWriteThrough    = 0x8
)

func replaceInstallerCache(from, to string) error {
	source, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	destination, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if ok, _, callErr := moveFileExW.Call(uintptr(unsafe.Pointer(source)), uintptr(unsafe.Pointer(destination)), moveFileReplaceExisting|moveFileWriteThrough); ok == 0 {
		return callErr
	}
	return nil
}

// Keep a read-only handle denying write/delete sharing through CreateProcess.
// Never trust a path retained from a previous session without a fresh release.
func verifiedInstallerFile(path string, size int64, digest string) *os.File {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return nil
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil
	}
	f := os.NewFile(uintptr(handle), path)
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, size+1))
	if err != nil || n != size || !strings.EqualFold(fmt.Sprintf("sha256:%x", h.Sum(nil)), digest) {
		f.Close()
		return nil
	}
	return f
}

func verifiedInstaller(dir string, r stableRelease) *os.File {
	asset, ok := r.setup()
	if !ok || !newer(r.version(), appVersion) {
		return nil
	}
	return verifiedInstallerFile(filepath.Join(dir, asset.Name), asset.Size, asset.Digest)
}

func (h *helpController) updateLabel() string {
	switch {
	case h.job == "prepare":
		return tr("正在校验")
	case h.job == "save":
		return tr("正在保存工作区…")
	case h.updateCloseReady:
		return tr("正在关闭播放器…")
	case h.updateStopRequested && !h.updateCloseReady:
		return tr("正在停止后台任务并重启…")
	case h.job == "check" || h.release.Tag == "":
		return ""
	case h.job == "download":
		if h.percent >= 100 {
			return tr("正在校验")
		}
		return fmt.Sprintf(tr("下载中 %d%%"), h.percent)
	case h.readyPath != "":
		return tr("重启更新")
	case h.retry:
		return tr("重新下载")
	}
	if _, ok := h.release.setup(); !ok {
		return ""
	}
	return tr("发现新版本")
}

func (h *helpController) updateStatus() (string, uint32) {
	switch {
	case h.job == "prepare" || h.job == "save":
		return h.updateLabel(), cMuted
	case h.failure != "":
		return h.failure, cDanger
	case h.updateStopRequested && !h.updateCloseReady:
		return tr("正在停止后台任务并重启…"), cMuted
	case h.updateCloseReady:
		return tr("正在关闭播放器…"), cMuted
	case h.job == "check":
		return tr("正在检查官方正式版…"), cMuted
	case h.readyPath != "":
		return tr("安装包已就绪") + "   ·   " + h.release.version(), cReady
	case h.updateLabel() != "":
		return h.updateLabel() + "   ·   " + h.release.version(), cLink
	case h.status != "":
		return h.status, cMuted
	}
	return tr("检查正式版"), cMuted
}

func (a *App) refreshUpdates() {
	a.refreshSettingsCheck()
	if a.hwnd != 0 {
		a.layout.updateButton(a.help.updateLabel())
		a.invalidateDynamic(dirtyHeader, a.layout.Header)
	}
}

func (a *App) checkUpdates(manual bool) {
	h := &a.help
	if !h.initialized {
		a.initUpdates()
	}
	if h.job != "" {
		if manual && h.job == "check" {
			h.manual = true
		}
		return
	}
	if h.page == "offer" || h.page == "install" {
		procSetForegroundWindow.Call(h.hwnd)
		return
	}
	h.confirmed, h.canceled = false, false
	h.manual, h.job, h.release, h.readyPath, h.status, h.failure, h.retry = manual, "check", stableRelease{}, "", "", "", false
	a.refreshUpdates()
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	hwnd, out := a.hwnd, h.results
	go func() {
		r, err := fetchRelease(ctx, updateClient(false))
		res := jobResult{release: r, err: err}
		if err == nil {
			if f := verifiedInstaller(cacheSetupDir(), r); f != nil {
				res.path = f.Name()
				f.Close()
			}
		}
		out <- res
		postMessage(hwnd, msgUpdateEvent, 0, 0)
	}()
}

func (a *App) downloadUpdate(manual bool) {
	h := &a.help
	r := h.release
	asset, ok := r.setup()
	if !ok || h.job != "" || h.readyPath != "" || h.updateStopRequested || !newer(r.version(), appVersion) {
		return
	}
	h.manual, h.job, h.percent, h.retry, h.failure, h.canceled = manual, "download", 0, false, "", false
	a.displayHelp("download", tr("下载更新"), updateDownloadText(0, asset.Size))
	a.refreshUpdates()
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	hwnd, out := a.hwnd, h.results
	go func() {
		last := -1
		path, err := fetchSetupFrom(ctx, updateClient(true), r, cacheSetupDir(), downloadsFolder(), func(n int64) {
			percent := int(n * 100 / asset.Size)
			if percent != last && percent <= 100 {
				postMessage(hwnd, msgUpdateProgress, uintptr(percent), 0)
				last = percent
			}
		})
		out <- jobResult{release: r, path: path, err: err}
		postMessage(hwnd, msgUpdateEvent, 0, 0)
	}()
}

func (a *App) showDownloadProgress(n int) {
	if a.help.job == "download" {
		a.help.percent = min(100, max(0, n))
		if a.help.body != 0 {
			asset, ok := a.help.release.setup()
			if ok {
				setText(a.help.body, windowsLines(updateDownloadText(a.help.percent, asset.Size)))
				a.help.text = updateDownloadText(a.help.percent, asset.Size)
			}
		}
		a.refreshUpdates()
	}
}

func updateDownloadText(percent int, size int64) string {
	if percent >= 100 {
		return tr("正在校验") + "\n\n" + tr("校验后将自动安装并重启播放器。")
	}
	return fmt.Sprintf(tr("下载中 %d%%"), percent) + "  ·  " + formatBytes(size) + "\n\n" + tr("校验后将自动安装并重启播放器。")
}

func updateOfferText(r stableRelease) string {
	asset, ok := r.setup()
	if !ok {
		return tr("缺少安装包")
	}
	source := "Unknown"
	switch {
	case r.github && r.cos:
		source = "GitHub + COS"
	case r.cos:
		source = "COS"
	case r.github:
		source = "GitHub"
	}
	return tr("当前版本 ") + appVersion +
		tr("\n目标版本 ") + r.version() +
		tr("\n平台 ") + updatePlatform +
		tr("\n安装包大小 ") + formatBytes(asset.Size) +
		tr("\n更新来源 ") + source +
		tr("\nSHA-256 ") + r.target.SHA256 +
		"\n\n" + tr("已验签更新说明") + "\n" + noteText(r.Body)
}

func updateFailure(err error) string {
	if errors.Is(err, errInvalid) {
		return tr(errInvalid.Error())
	}
	var network net.Error
	if errors.As(err, &network) || errors.Is(err, context.Canceled) || errors.Is(err, io.ErrUnexpectedEOF) {
		return tr("更新连接失败")
	}
	return tr(err.Error())
}

func (a *App) finishUpdateJob() {
	h := &a.help
	var res jobResult
	select {
	case res = <-h.results:
	default:
		return
	}
	job := h.job
	h.job = ""
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	defer a.refreshUpdates()
	// Cancel wins even if the worker has already queued a successful result.
	if (job == "download" || job == "prepare") && h.canceled {
		res.err = context.Canceled
	}
	if res.err != nil {
		res.session.abort()
		h.readyPath = ""
		if job == "check" {
			h.release = stableRelease{}
		}
		h.retry = job == "download" || job == "prepare"
		wasCanceled := h.canceled
		h.canceled, h.confirmed = false, false
		label := tr("检查更新失败")
		if h.retry {
			label = tr("更新未安装")
		}
		if wasCanceled && errors.Is(res.err, context.Canceled) {
			h.failure = tr("已取消下载")
		} else {
			h.failure = label + " · " + updateFailure(res.err)
		}
		if h.retry && h.page == "download" {
			a.closeHelp()
		}
		return
	}
	if job == "prepare" {
		if h.page == "download" {
			a.closeHelp()
		}
		h.confirmed = false
		if res.session == nil || a.settings.hasPendingEdits(a) {
			res.session.abort()
			h.failure = tr("保存后再更新")
			messageBox(a.hwnd, h.failure, tr("更新未安装"), MB_OK)
			return
		}
		h.installer = res.session
		a.beginUpdateShutdown()
		return
	}
	if job == "check" {
		h.confirmed = false
		if !h.prefs.offer(res.release, h.manual) {
			switch {
			case res.release.Tag == "":
				h.status = tr("尚无正式版")
			case newer(res.release.version(), appVersion):
				h.status = tr("跳过此版本") + " · " + res.release.version()
			default:
				source := "GitHub"
				if res.release.cos {
					source = "COS"
					if res.release.github {
						source = "GitHub + COS"
					}
				}
				h.status = tr("当前已是最新版本") + "   ·   " + source
			}
			return
		}
		h.release = res.release
		if _, ok := h.release.setup(); !ok {
			h.failure = tr("缺少安装包")
			return
		}
		if res.path == "" {
			if h.manual {
				a.offerDownload()
			}
			return
		}
	}
	h.readyPath = res.path
	if h.readyPath != "" && h.confirmed {
		// The offer dialog is the single user confirmation for this update
		// session. Once the package is verified, immediately enter the restart
		// shutdown path instead of asking for a second installation prompt.
		a.installUpdate()
	} else if h.manual && h.readyPath != "" {
		a.promptInstall()
	}
}

func (a *App) offerDownload() {
	h := &a.help
	if h.job != "" || h.readyPath != "" {
		return
	}
	if h.page == "offer" {
		procSetForegroundWindow.Call(h.hwnd)
		return
	}
	r := h.release
	if _, ok := r.setup(); !ok {
		return
	}
	body := updateOfferText(r) + tr("\n\n确认后将保存工作区，停止播放与分析，自动安装并重启播放器。")
	a.displayHelp("offer", tr("发现新版本"), body,
		helpAction{tr("下载并更新"), func() {
			if a.canConfirmUpdate() {
				h.confirmed = true
				a.downloadUpdate(true)
			}
		}},
		helpAction{tr("跳过此版本"), func() {
			p := h.prefs
			p.Skipped = r.version()
			if a.savePrefs(p) {
				h.release, h.retry, h.failure, h.status, h.confirmed = stableRelease{}, false, "", tr("跳过此版本")+" · "+r.version(), false
				a.closeHelp()
				a.refreshUpdates()
			}
		}}, a.releaseLink(r.page()))
}

func (a *App) promptInstall() {
	h := &a.help
	if h.readyPath == "" || h.job != "" {
		return
	}
	if h.page == "install" {
		procSetForegroundWindow.Call(h.hwnd)
		return
	}
	a.displayHelp("install", tr("安装包已就绪"), updateOfferText(h.release)+tr("\n\n确认后将保存工作区，停止播放与分析，自动安装并重启播放器。"), helpAction{tr("重启更新"), a.installUpdate})
}

func (a *App) activateUpdate() {
	h := &a.help
	if h.job != "" || h.page == "offer" || h.page == "install" || h.page == "download" || h.updateStopRequested {
		return
	}
	if h.readyPath != "" {
		a.promptInstall()
		return
	}
	a.offerDownload()
}

func (a *App) canConfirmUpdate() bool {
	if a.settings.hasPendingEdits(a) {
		messageBox(a.settings.hwnd, tr("保存后再更新"), tr("重启更新"), MB_OK)
		return false
	}
	return true
}

func (a *App) installUpdate() {
	h := &a.help
	if h.readyPath == "" || h.job != "" || h.installer != nil || h.updateStopRequested {
		return
	}
	if !a.canConfirmUpdate() {
		h.confirmed = false
		if h.page == "download" {
			a.closeHelp()
		}
		return
	}
	h.job, h.confirmed, h.canceled, h.failure = "prepare", true, false, ""
	a.displayHelp("download", tr("重启更新"), updateDownloadText(100, h.release.target.Size))
	a.refreshUpdates()
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	hwnd, out, r := a.hwnd, h.results, h.release
	go func() {
		session, err := prepareInstaller(ctx, r)
		out <- jobResult{session: session, err: err}
		postMessage(hwnd, msgUpdateEvent, 0, 0)
	}()
}

// Snapshot the UI-owned state once. The worker writes only immutable copies.
// A failed save never stops playback or commits the prepared installer.
func (a *App) beginUpdateShutdown() {
	h := &a.help
	if h.updateStopRequested || h.installer == nil {
		return
	}
	h.updateStopRequested, h.updateCloseReady, h.job = true, false, "save"
	a.updateClosing = true
	procEnableWindow.Call(a.hwnd, 0)
	a.captureWindowPlacement(a.hwnd)
	if a.settings.hwnd != 0 {
		procEnableWindow.Call(a.settings.hwnd, 0)
		a.settings.captureBounds()
	}
	layout, playlist, dir := a.layoutSnapshot(a.themeMode), a.playlistStateSnapshot(), stateConfigDir()
	a.refreshUpdates()
	a.awaitUpdateStep(func() error {
		if err := writeLayoutSnapshot(dir, layout); err != nil {
			return err
		}
		return writePlaylistSnapshot(dir, playlist)
	})
}

func (a *App) awaitUpdateStep(step func() error) {
	results := make(chan error, 1)
	a.help.updateStopResults = results
	hwnd := a.hwnd
	go func() { results <- step(); postMessage(hwnd, msgUpdateShutdown, 0, 0) }()
}

func (a *App) stopUpdateWorkers(timeout time.Duration) {
	h := &a.help
	h.job = "stop"
	a.refreshUpdates()
	if a.waveCancel != nil {
		a.waveCancel()
	}
	atomic.AddUint64(&a.waveToken, 1)
	atomic.AddUint64(&a.spectrogramToken, 1)
	if a.workCancel != nil {
		a.workCancel()
	}
	// A timeout may leave one native call draining. Subsequent attempts include
	// that generation and never race Wait with Add on a freshly empty group.
	tasks, prior := a.backgroundTasks, a.updateDrain
	done := make(chan struct{})
	a.updateDrain = done
	a.resetBackgroundTasks()
	pipeline, engine, ready := a.analysis, a.engine, a.engineReady.Load()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	go func() {
		defer close(done)
		if pipeline != nil {
			pipeline.pauseForUpdate(ctx)
		}
		if ready && engine != nil && ctx.Err() == nil {
			engine.StopInput()
			if ctx.Err() == nil {
				engine.Stop()
			}
		}
		if prior != nil {
			<-prior
		}
		if tasks != nil {
			tasks.Wait()
		}
	}()
	a.awaitUpdateStep(func() error {
		defer cancel()
		select {
		case <-done:
			if ctx.Err() == nil {
				return nil
			}
		case <-ctx.Done():
		}
		return errUpdateStopTimeout
	})
}

func (a *App) finishUpdateShutdown() {
	h := &a.help
	if !h.updateStopRequested || h.updateStopResults == nil {
		return
	}
	var err error
	select {
	case err = <-h.updateStopResults:
	default:
		return
	}
	h.updateStopResults = nil
	if err == nil && !h.installer.alive() {
		err = errPrepareUpdate
	}
	if err != nil {
		h.installer.abort()
		h.installer = nil
		stopped := h.job == "stop"
		h.updateStopRequested, h.updateCloseReady, h.confirmed = false, false, false
		h.job, h.status = "", ""
		h.failure = tr("更新未安装") + " · " + tr(err.Error())
		a.updateClosing = false
		procEnableWindow.Call(a.hwnd, 1)
		if a.settings.hwnd != 0 {
			procEnableWindow.Call(a.settings.hwnd, 1)
		}
		if stopped {
			a.recoverUpdateWorkers()
		} else if h.engineResultPending {
			postMessage(a.hwnd, msgEngineReady, h.engineResult, 0)
		}
		h.engineResultPending = false
		a.refreshUpdates()
		a.setStatus(h.failure, true)
		return
	}
	if h.job == "save" {
		a.stopUpdateWorkers(30 * time.Second)
		return
	}
	h.updateCloseReady = true
	h.job, h.status = "", ""
	a.refreshUpdates()
	procSendMessageW.Call(a.hwnd, WM_CLOSE, 0, 0)
}

func (a *App) recoverUpdateWorkers() {
	a.inspector.pending = nil
	a.waveMu.Lock()
	loading := a.waveLoading
	a.waveLoading = false
	a.waveMu.Unlock()
	a.spectrogramMu.Lock()
	a.spectrogramLoading = false
	a.spectrogramMu.Unlock()
	if loading && a.engineReady.Load() {
		if path := a.currentTrackPath(); path != "" {
			a.startWaveform(path)
		}
	} else if a.analyzerView == analyzerViewTrackSpectrogram && a.engineReady.Load() {
		a.ensureTrackSpectrogram()
	}
	if !a.help.engineSetupDone {
		hwnd, done := a.hwnd, a.updateDrain
		go func() {
			if done != nil {
				<-done
			}
			postMessage(hwnd, msgResumeEngine, 0, 0)
		}()
	}
	a.wakeFrames()
}
