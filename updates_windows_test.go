package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
		t.Skip("requires live GitHub and COS checks")
	}
	r, err := fetchRelease(context.Background(), updateClient(false))
	if err != nil {
		t.Fatal(err)
	}
	if !r.cos || !r.github {
		t.Fatal("both sources must verify the same stable release", r.Tag, r.cos, r.github)
	}
	for _, cos := range []bool{true, false} {
		single := r
		single.cos, single.github = cos, !cos
		asset, ok := single.setup()
		if !ok {
			t.Fatal("no signed installer")
		}
		if err := streamSetup(context.Background(), updateClient(true), asset, io.Discard, nil); err != nil {
			t.Fatalf("COS=%v failed: %s", cos, updateFailure(err))
		}
		t.Logf("COS=%v %s %d %s", cos, r.Tag, asset.Size, asset.Digest)
	}
}

func TestUpdateVerifiedCache(t *testing.T) {
	dir := t.TempDir()
	content := []byte("offline test fixture, never executed")
	r := fixtureRelease(content)
	path, err := fetchSetup(context.Background(), fixtureClient(200, content), r, dir, func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, r.target.File) {
		t.Fatal(path)
	}
	calls := 0
	reused, err := fetchSetup(context.Background(), &http.Client{Transport: mockReleaseHTTP(func(req *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("cache should avoid a network request")
	})}, r, dir, nil)
	if err != nil || reused != path || calls != 0 {
		t.Fatalf("verified cache was not reused: path=%q err=%v calls=%d", reused, err, calls)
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
	other.target.Size = int64(len(content))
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

func TestUpdateSilentSetupArguments(t *testing.T) {
	dir := "C:\\Program Files\\MEI's Auralux Player"
	args := updateSetupArgs(dir)
	for _, want := range []string{"/VERYSILENT", "/SP-", "/SUPPRESSMSGBOXES", "/NORESTART ", "/NOCLOSEAPPLICATIONS", "/DIR=\"" + dir + "\""} {
		if !strings.Contains(args, want) {
			t.Fatal("missing option", want, args)
		}
	}
}

func TestUpdateCancelQueuedSuccess(t *testing.T) {
	for _, job := range []string{"download", "prepare"} {
		a := &App{}
		h := &a.help
		h.job, h.page, h.confirmed, h.manual = job, "download", true, true
		h.release = fixtureRelease([]byte("test"))
		h.results = make(chan jobResult, 1)
		h.results <- jobResult{release: h.release, path: "would install"}
		a.closeHelp()
		a.finishUpdateJob()
		if h.installer != nil || h.confirmed || h.readyPath != "" || h.updateStopRequested || h.failure != tr("已取消下载") || !h.retry {
			t.Fatal(job, "cancel lost", h.failure)
		}
	}
}

func TestUpdateDownloadsCopy(t *testing.T) {
	for _, good := range []bool{true, false} {
		dir, downloads := t.TempDir(), t.TempDir()
		content := []byte("verified")
		r := fixtureRelease(content)
		original := append([]byte(nil), content...)
		if !good {
			original[1] ^= 1
		}
		source := filepath.Join(downloads, r.target.File)
		if err := os.WriteFile(source, original, 0600); err != nil {
			t.Fatal(err)
		}
		calls := 0
		c := &http.Client{Transport: mockReleaseHTTP(func(req *http.Request) (*http.Response, error) {
			calls++
			return fixtureClient(200, content).Transport.RoundTrip(req)
		})}
		path, err := fetchSetupFrom(context.Background(), c, r, dir, downloads, nil)
		if err != nil || good != (calls == 0) || path != filepath.Join(dir, r.target.File) {
			t.Fatal(err, calls, path)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != string(content) {
			t.Fatal(err, string(data))
		}
		data, err = os.ReadFile(source)
		if err != nil || string(data) != string(original) {
			t.Fatal("modified Downloads", err)
		}
	}
}

func TestUpdateFailureRecovery(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	for _, job := range []string{"save", "stop"} {
		a := &App{engine: newAudioEngine(), updateClosing: true, wake: make(chan struct{}, 1)}
		a.analysis = startAnalysis(a.engine)
		a.analysis.pauseForUpdate(context.Background())
		h := &a.help
		h.engineSetupDone = true
		h.job, h.updateStopRequested, h.readyPath = job, true, "verified-cache"
		h.updateStopResults = make(chan error, 1)
		h.updateStopResults <- errUpdateStopTimeout
		a.finishUpdateShutdown()
		if a.updateClosing || h.updateCloseReady || h.updateStopRequested || h.installer != nil || h.readyPath == "" || h.failure == "" {
			t.Fatal("not recovered", job)
		}
		select {
		case <-a.analysis.done:
			t.Fatal("analysis shutdown on abort")
		default:
		}
		a.analysis.configure(analysisSettings{active: true})
		if !a.analysis.active.Load() {
			t.Fatal("analysis not reactivated")
		}
		a.analysis.shutdown()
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
	for _, tc := range []struct {
		cos, gh bool
		source  string
	}{{true, true, "GitHub + COS"}, {true, false, "COS"}, {false, true, "GitHub"}} {
		finish("check", false, jobResult{release: stableRelease{Tag: "v" + appVersion, cos: tc.cos, github: tc.gh}})
		if h.status != tr("当前已是最新版本")+"   ·   "+tc.source || h.updateLabel() != "" {
			t.Fatal("wrong current channel", h.status)
		}
	}
	finish("check", false, jobResult{release: r})
	if h.hwnd != 0 || h.updateLabel() != tr("发现新版本") {
		t.Fatal("automatic update interrupted playback")
	}
	a.activateUpdate()
	if h.page != "offer" || !strings.Contains(nameDialogText(h.body), updatePlatform) || !strings.Contains(nameDialogText(h.body), r.target.SHA256) {
		t.Fatal("update capsule did not open verified release notes")
	}
	a.closeHelp()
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
