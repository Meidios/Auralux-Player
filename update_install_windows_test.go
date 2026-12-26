package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Only the test executable has a fixture entry point. The production helper
// always uses the embedded pin and the image of its actual parent.
func TestMain(m *testing.M) {
	if os.Getenv("AURALUX_TEST_UPDATE_CHILD") == "1" && len(os.Args) == 2 && os.Args[1] == installerHelperArg {
		publicPin = os.Getenv("AURALUX_TEST_PIN")
		key, err := pinnedUpdateKey()
		if err == nil {
			err = serveUpdate(key, os.Stdin, os.Stdout)
		}
		status := "ok"
		if err != nil {
			status = err.Error()
		}
		_ = os.WriteFile(filepath.Join(os.TempDir(), "helper.result"), []byte(status), 0600)
		return
	}
	os.Exit(m.Run())
}

func TestUpdateIsolatedHost(t *testing.T) {
	if os.Getenv("AURALUX_TEST_UPDATE_CHILD") != "1" {
		t.Skip("child process only")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	publicPin = os.Getenv("AURALUX_TEST_PIN")
	k, err := pinnedUpdateKey()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(os.TempDir(), "fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := checkedRelease(raw, k, true)
	if err != nil {
		t.Fatal(err)
	}
	// A prepared helper must hold the package without installing it until
	// the host explicitly commits after a successful close.
	pending, err := prepareInstaller(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	setup := filepath.Join(cacheSetupDir(), r.target.File)
	if file, e := os.OpenFile(setup, os.O_WRONLY, 0); e == nil {
		file.Close()
		t.Fatal("unlocked installer before commit")
	}
	_ = pending.control.Close()
	if e := pending.cmd.Wait(); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(setup); e != nil {
		t.Fatal("canceled setup not retained", e)
	}
	if e := os.Remove(filepath.Join(os.TempDir(), "helper.result")); e != nil {
		t.Fatal(e)
	}
	a := newWorkspace()
	theApp = a
	a.analysis = startAnalysis(a.engine)
	name := utf16Ptr("AuraluxIsolatedUpdateTest")
	wc := WNDCLASSEX{CbSize: uint32(unsafe.Sizeof(WNDCLASSEX{})), LpfnWndProc: syscall.NewCallback(wndProc), HInstance: getModuleHandle(), LpszClassName: name}
	if ok, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); ok == 0 {
		t.Fatal(e)
	}
	a.hwnd, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), 0, 0x80000000, 0, 0, 1200, 700, 0, 0, getModuleHandle(), 0)
	if a.hwnd == 0 {
		t.Fatal("hidden host")
	}
	h := &a.help
	h.initialized, h.startChecked, h.engineSetupDone = true, true, true
	h.results = make(chan jobResult, 1)
	h.release = r
	// One user action. The verified cache avoids network access.
	a.offerDownload()
	if h.page != "offer" || h.actions[720] == nil {
		t.Fatal("missing update offer")
	}
	h.actions[720]()
	deadline := time.Now().Add(40 * time.Second)
	for !h.updateDestroyed && time.Now().Before(deadline) {
		if len(h.results) > 0 {
			a.finishUpdateJob()
		}
		if len(h.updateStopResults) > 0 {
			a.finishUpdateShutdown()
		}
		if h.failure != "" {
			t.Fatal(h.failure)
		}
		time.Sleep(time.Millisecond * 5)
	}
	if !h.updateDestroyed || !h.updateCloseReady || h.installer == nil {
		t.Fatal("host did not complete", h.job, h.page)
	}
	select {
	case <-a.analysis.done:
	default:
		t.Fatal("analysis still running")
	}
	if err := h.installer.commit(); err != nil {
		t.Fatal(err)
	}
}

// The fixture is a non-elevating, non-registering Inno installer with a tiny
// versioned marker program. It has no access to the normal player installation.
func TestUpdateIsolatedInno(t *testing.T) {
	if os.Getenv("AURALUX_TEST_INNO") != "1" {
		t.Skip("opt in to local Inno fixture")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "MEI's Test Player")
	for _, name := range []string{"TEMP", "TMP", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(name, root)
	}
	cache := cacheSetupDir()
	if filepath.Dir(cache) != root {
		t.Fatal("cache outside fixture", cache)
	}
	for _, d := range []string{dir, cache} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string, b []byte) {
		t.Helper()
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	run := func(bin string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = root
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v %s", filepath.Base(bin), err, b)
		}
	}
	player := filepath.Join(dir, "AuraluxPlayer.exe")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	write(player, read(self))
	write(filepath.Join(root, "fixture.cs"), []byte(`using System.IO;
[assembly:System.Reflection.AssemblyFileVersion("2.10.0.0")]
class Fixture { static void Main() { File.WriteAllText(Path.Combine(System.AppDomain.CurrentDomain.BaseDirectory, "restarted.txt"),"started"); } }`))
	run(filepath.Join(os.Getenv("SystemRoot"), "Microsoft.NET", "Framework64", "v4.0.30319", "csc.exe"), "/nologo", "/target:winexe", "/out:fixture.exe", "fixture.cs")
	write(filepath.Join(root, "fixture.iss"), []byte(`[Setup]
AppId=AuraluxEphemeralUpdateFixture
AppName=Auralux Ephemeral Update Fixture
AppVersion=2.10.0
PrivilegesRequired=lowest
DefaultDirName={src}\wrong
DisableDirPage=no
UsePreviousAppDir=no
Uninstallable=no
CreateUninstallRegKey=no
OutputDir=.
OutputBaseFilename=fixture-setup
CloseApplications=no
[Files]
Source: "fixture.exe"; DestDir: "{app}"; DestName: "AuraluxPlayer.exe"; Flags: ignoreversion
`))
	iscc := os.Getenv("AURALUX_TEST_ISCC")
	if iscc == "" {
		t.Fatal("provide local ISCC path")
	}
	run(iscc, "/Q", "fixture.iss")
	pkg := read(filepath.Join(root, "fixture-setup.exe"))
	m := testManifest("2.10.0", pkg)
	key := testKey(t)
	write(filepath.Join(root, "fixture.json"), signFixture(t, key, m))
	path := filepath.Join(cache, m.File)
	write(path, pkg)
	t.Setenv("AURALUX_TEST_PIN", fmt.Sprintf("4543533120000000%064X%064X", key.X, key.Y))
	t.Setenv("AURALUX_TEST_UPDATE_CHILD", "1")
	run(player, "-test.run=^TestUpdateIsolatedHost$", "-test.timeout=55s")
	deadline := time.Now().Add(50 * time.Second)
	for time.Now().Before(deadline) {
		report, e := os.ReadFile(filepath.Join(root, "helper.result"))
		if e == nil && len(report) > 0 {
			if string(report) != "ok" {
				t.Fatal("helper", string(report))
			}
			if b, _ := os.ReadFile(filepath.Join(dir, "restarted.txt")); string(b) == "started" {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if string(read(filepath.Join(dir, "restarted.txt"))) != "started" {
		t.Fatal("no restart")
	}
	if v, e := playerFileVersion(player); e != nil || v != m.Version {
		t.Fatal("installed version", v, e)
	}
	if _, e := os.Stat(path); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("cache retained after success", e)
	}
	stateDir := dir
	if installMode == "installed" {
		stateDir = filepath.Join(root, "AuraluxPlayer")
	}
	for _, name := range []string{layoutConfigName, playlistConfigName} {
		if len(read(filepath.Join(stateDir, "runtime", "config", name))) == 0 {
			t.Fatal("missing snapshot", name)
		}
	}
	t.Log("single confirmation, saved workspace, stopped analysis, host exit, silent setup, verified restart and cleanup passed")
}

func TestUpdateRejectsUnverifiedTarget(t *testing.T) {
	key := testKey(t)
	for _, v := range []string{appVersion, "2.0.0", "3.0.0", "2.10.0"} {
		raw := signFixture(t, key, testManifest(v, []byte("test")))
		if _, err := verifiedTarget(raw, &key.PublicKey); (v == "2.10.0") != (err == nil) {
			t.Fatal(v, err)
		}
		raw = []byte(strings.Replace(string(raw), "stable", "tamper", 1))
		if _, err := verifiedTarget(raw, &key.PublicKey); err == nil {
			t.Fatal("unverified target")
		}
	}
}

func TestUpdateStopDeadline(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	a := &App{engine: newAudioEngine(), updateClosing: true, wake: make(chan struct{}, 1)}
	a.resetBackgroundTasks()
	ctx, tasks := a.workCtx, a.backgroundTasks
	tasks.Add(1)
	defer tasks.Done()
	a.analysis = startAnalysis(a.engine)
	defer a.analysis.shutdown()
	a.help.updateStopRequested, a.help.engineSetupDone = true, true
	a.stopUpdateWorkers(30 * time.Millisecond)
	if ctx.Err() == nil {
		t.Fatal("missing cancellation")
	}
	select {
	case result := <-a.help.updateStopResults:
		if !errors.Is(result, errUpdateStopTimeout) {
			t.Fatal(result)
		}
		a.help.updateStopResults <- result
	case <-time.After(2 * time.Second):
		t.Fatal("stop blocked")
	}
	a.finishUpdateShutdown()
	if a.updateClosing || a.help.updateCloseReady || a.workCtx.Err() != nil {
		t.Fatal("timeout did not roll back")
	}
	probe, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	a.analysis.pauseForUpdate(probe)
	if probe.Err() != nil {
		t.Fatal("analysis worker not responding")
	}
}

func TestUpdateInstallerFailurePreservesCache(t *testing.T) {
	dir := t.TempDir()
	host := filepath.Join(dir, "AuraluxPlayer.exe")
	if err := os.WriteFile(host, []byte("old program fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	data := []byte("fixture")
	target := testManifest("2.10.0", data)
	path := filepath.Join(dir, target.File)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, setupErr := range []error{errors.New("declined"), nil} {
		lock := verifiedInstallerFile(path, target.Size, "sha256:"+target.SHA256)
		if lock == nil {
			t.Fatal("lock")
		}
		called := false
		err := applyVerifiedUpdate(host, target, lock, func(name, folder string) error {
			called = true
			if name != path || folder != dir {
				t.Fatal("unexpected target")
			}
			if f, e := os.OpenFile(name, os.O_WRONLY, 0); e == nil {
				f.Close()
				t.Fatal("lock released before launch")
			}
			return setupErr
		}, func(string) error { t.Fatal("restarted without matching version"); return nil })
		lock.Close()
		if !called || err == nil {
			t.Fatal("accepted failed setup or wrong version")
		}
		if _, e := os.Stat(path); e != nil {
			t.Fatal("cache missing", e)
		}
	}
}
