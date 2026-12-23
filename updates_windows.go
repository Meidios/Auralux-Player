package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Keep a read-only handle denying write/delete sharing through CreateProcess.
// Never trust a path retained from a previous session without a fresh release.
func verifiedInstaller(dir string, r stableRelease) *os.File {
	asset, ok := r.setup()
	if !ok || !newer(r.version(), appVersion) {
		return nil
	}
	path := filepath.Join(dir, asset.Name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != asset.Size {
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
	n, err := io.Copy(h, io.LimitReader(f, asset.Size+1))
	if err != nil || n != asset.Size || !strings.EqualFold(fmt.Sprintf("sha256:%x", h.Sum(nil)), asset.Digest) {
		f.Close()
		return nil
	}
	return f
}

func (h *helpController) updateLabel() string {
	switch {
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
	case h.failure != "":
		return h.failure, cDanger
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
	if !ok || h.job != "" || h.readyPath != "" || !newer(r.version(), appVersion) {
		return
	}
	h.manual, h.job, h.percent, h.retry, h.failure = manual, "download", 0, false, ""
	if h.page == "offer" {
		a.closeHelp()
	}
	a.refreshUpdates()
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	hwnd, out := a.hwnd, h.results
	go func() {
		last := -1
		path, err := fetchSetup(ctx, updateClient(true), r, cacheSetupDir(), func(n int64) {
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
		a.refreshUpdates()
	}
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
	if res.err != nil {
		h.readyPath = ""
		if job == "check" {
			h.release = stableRelease{}
		}
		h.retry = job == "download"
		label := tr("检查更新失败")
		if h.retry {
			label = tr("更新未安装")
		}
		h.failure = label + " · " + updateFailure(res.err)
		return
	}
	if job == "check" {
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
	if h.manual && h.readyPath != "" {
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
	body := tr("当前版本 ") + appVersion + tr("    →    正式版 ") + r.version() + "\n\n" + noteText(r.Body)
	a.displayHelp("offer", tr("发现新版本"), body,
		helpAction{tr("立即下载"), func() { a.downloadUpdate(true) }},
		helpAction{tr("跳过此版本"), func() {
			p := h.prefs
			p.Skipped = r.version()
			if a.savePrefs(p) {
				h.release, h.retry, h.failure, h.status = stableRelease{}, false, "", tr("跳过此版本")+" · "+r.version()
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
	a.displayHelp("install", tr("安装包已就绪"), "Auralux Player "+h.release.version()+tr("\n\n安装前播放器会保存播放列表和布局并关闭，播放将中断。"), helpAction{tr("立即安装"), a.installUpdate})
}

func (a *App) activateUpdate() {
	h := &a.help
	if h.job != "" || h.page == "offer" || h.page == "install" {
		return
	}
	if h.readyPath != "" {
		a.installUpdate()
		return
	}
	a.downloadUpdate(false)
}

func (a *App) installUpdate() {
	h := &a.help
	if h.readyPath == "" || h.job != "" || h.installer != nil {
		return
	}
	if h.page == "install" {
		a.closeHelp()
	}
	s := &a.settings
	if s.hasPendingEdits(a) {
		messageBox(s.hwnd, tr("保存后再更新"), tr("重启更新"), MB_OK)
		return
	}
	a.captureWindowPlacement(a.hwnd)
	if s.hwnd != 0 {
		s.captureBounds()
	}
	err := a.writeLayoutConfig(stateConfigDir(), a.themeMode)
	if err == nil {
		err = a.savePlaylistState()
	}
	if err != nil {
		messageBox(a.hwnd, tr("无法保存设置：")+err.Error(), tr("更新未安装"), MB_OK|MB_ICONERROR)
		return
	}
	f := verifiedInstaller(cacheSetupDir(), h.release)
	if f == nil {
		h.readyPath, h.retry, h.failure = "", true, tr("安装包校验失败")
		a.refreshUpdates()
		messageBox(a.hwnd, h.failure, tr("更新未安装"), MB_OK|MB_ICONERROR)
		return
	}
	h.installer = f
	procSendMessageW.Call(a.hwnd, WM_CLOSE, 0, 0)
}

func (a *App) launchPendingInstaller() {
	if f := a.help.installer; f != nil {
		defer f.Close()
		cmd := exec.Command(f.Name(), "/DIR="+executableDir())
		if err := cmd.Start(); err != nil {
			messageBox(0, tr("启动安装失败")+"\n"+err.Error(), tr("更新未安装"), MB_OK|MB_ICONERROR)
			return
		}
		_ = cmd.Process.Release()
	}
}
