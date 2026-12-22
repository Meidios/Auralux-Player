package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSettingsDestinations(t *testing.T) {
	for id, want := range map[int]string{
		idWebsite: "https://www.meidios.cc/", idUpdateSite: "https://www.meidios.cc/",
		idProject: projectURL, idIssues: projectURL + "/issues", idReleases: releasesURL,
	} {
		if got := settingsDestination(id); got != want {
			t.Fatalf("control %d opens %q", id, got)
		}
	}
}

func TestUpdateStableEndpoint(t *testing.T) {
	if os.Getenv("AURALUX_CHECK_RELEASE") != "1" {
		t.Skip("requires live GitHub check")
	}
	r, err := fetchRelease(context.Background(), updateClient(false))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("GitHub stable response: tag=%q", r.Tag)
}

func TestUpdateVerifiedCache(t *testing.T) {
	dir := t.TempDir()
	content := []byte("offline test fixture, never executed")
	r := fixtureRelease(content)
	path, err := fetchSetup(context.Background(), fixtureClient(200, content), r, dir, func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, r.Assets[0].Name) {
		t.Fatal(path)
	}
	f := verifiedInstaller(dir, r)
	if f == nil {
		t.Fatal("cached installer not restored")
	}
	if err := os.WriteFile(path, content, 0600); err == nil {
		t.Fatal("file changed while preparing to install")
	}
	f.Close()
	other := fixtureRelease([]byte("wrong digest"))
	other.Assets[0].Size = int64(len(content))
	if verifiedInstaller(dir, other) != nil {
		t.Fatal("accepted a mismatched digest")
	}
	old := r
	old.Tag = "v3.0.0"
	if verifiedInstaller(dir, old) != nil {
		t.Fatal("reused an older package")
	}
	content[0] ^= 1
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	if verifiedInstaller(dir, r) != nil {
		t.Fatal("accepted damaged cache")
	}
	if err := os.WriteFile(path, content[:1], 0600); err != nil {
		t.Fatal(err)
	}
	if verifiedInstaller(dir, r) != nil {
		t.Fatal("accepted truncated cache")
	}
}

func TestUpdateStateAndCaption(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := newWorkspace()
	old := theApp
	theApp = a
	h := &a.help
	defer func() {
		if h.hwnd != 0 {
			a.closeHelp()
		}
		if a.settings.hwnd != 0 {
			procDestroyWindow.Call(a.settings.hwnd)
		}
		a.releaseGraphics()
		theApp = old
	}()
	h.initialized, h.startChecked = true, true
	h.results = make(chan jobResult, 1)
	r := fixtureRelease([]byte("test"))
	finish := func(job string, manual bool, res jobResult) {
		h.job, h.manual = job, manual
		h.results <- res
		a.finishUpdateJob()
	}
	if !a.createSettings(settingsUpdates, makeRect(10, 10, 820, 700)) {
		t.Fatal("create settings")
	}
	check := a.settings.controls[idCheck]
	h.job = "check"
	a.refreshUpdates()
	if on, _, _ := modUser32.NewProc("IsWindowEnabled").Call(check); on != 0 {
		t.Fatal("check enabled while busy")
	}
	finish("check", false, jobResult{release: r})
	if h.hwnd != 0 || h.updateLabel() != tr("发现新版本") {
		t.Fatal("automatic update interrupted playback")
	}
	l := a.calculateLayout(makeRect(0, 0, 1064, 583))
	if l.headerHit(l.UpdateBtn.Left+5, 18) != htClient || l.headerHit(l.UpdateBtn.Left-5, 18) != htCaption || l.UpdateBtn.Right >= l.SettingsBtn.Left {
		t.Fatal("incorrect update capsule hit target")
	}
	h.job = "download"
	a.showDownloadProgress(37)
	if h.percent != 37 || nameDialogText(check) != h.updateLabel() {
		t.Fatal("progress out of sync")
	}
	a.activateUpdate()
	if h.job != "download" || h.percent != 37 || h.manual {
		t.Fatal("duplicate download")
	}
	procDestroyWindow.Call(a.settings.hwnd)
	a.showDownloadProgress(100)
	if h.updateLabel() != tr("正在校验") || h.readyPath != "" {
		t.Fatal("premature install")
	}
	finish("download", false, jobResult{err: errors.New("test failure")})
	if h.updateLabel() != tr("重新下载") || h.hwnd != 0 || h.failure == "" {
		t.Fatal("no retry state")
	}
	h.retry, h.failure = false, ""
	finish("download", false, jobResult{release: r, path: "test"})
	if h.updateLabel() != tr("重启更新") || h.hwnd != 0 || h.installer != nil {
		t.Fatal("automatic install or dialog")
	}
	h.readyPath = ""
	finish("check", true, jobResult{release: r})
	if h.page != "offer" || nameDialogText(h.initialFocus()) != tr("暂不下载") {
		t.Fatal("missing manual download confirmation")
	}
	a.closeHelp()
	if h.updateLabel() != tr("发现新版本") {
		t.Fatal("postponed update lost")
	}
	finish("download", true, jobResult{release: r, path: "test"})
	if h.page != "install" || nameDialogText(h.initialFocus()) != tr("稍后安装") {
		t.Fatal("missing install confirmation")
	}
	a.closeHelp()
	if h.readyPath == "" || h.installer != nil {
		t.Fatal("cancel did not retain package")
	}
	finish("check", true, jobResult{release: r, path: "test"})
	if h.page != "install" {
		t.Fatal("prompted to download cached update")
	}
	a.closeHelp()
	h.readyPath, h.release = "", stableRelease{}
	finish("check", true, jobResult{err: errors.New("offline")})
	if h.failure == "" || h.hwnd != 0 || h.updateLabel() != "" {
		t.Fatal("stale update after failed check")
	}
}
