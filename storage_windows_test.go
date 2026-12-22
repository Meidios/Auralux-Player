package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallStorage(t *testing.T) {
	original := installMode
	t.Cleanup(func() { installMode = original })
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	installMode = "portable"
	if got := stateConfigDir(); got != filepath.Join(executableDir(), "runtime", "config") {
		t.Fatalf("portable config: %s", got)
	}
	app := t.TempDir()
	runtime := filepath.Join(app, "runtime")
	if got := audioRuntimeDir(app); got != runtime {
		t.Fatalf("portable runtime: %s", got)
	}
	installMode = "installed"
	user := filepath.Join(local, "AuraluxPlayer", "runtime")
	if got := stateConfigDir(); got != filepath.Join(user, "config") {
		t.Fatalf("installed config: %s", got)
	}
	if got := audioRuntimeDir(app); got != user {
		t.Fatalf("missing runtime should install per user: %s", got)
	}
	if err := os.MkdirAll(runtime, 0755); err != nil {
		t.Fatal(err)
	}
	for _, pkg := range runtimePackages {
		if err := os.WriteFile(filepath.Join(runtime, pkg.DLL), []byte("MZ-test"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if got := audioRuntimeDir(app); got != runtime {
		t.Fatalf("offline runtime: %s", got)
	}
	if err := importInstalledConfig(app, stateConfigDir()); err != nil {
		t.Fatal(err)
	}
	if _, prev, err := recordLaunch(stateConfigDir(), appVersion); err != nil || prev != "" {
		t.Fatalf("fresh profile: %q, %v", prev, err)
	}
	if err := (&App{}).savePlaylistState(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "config")); !os.IsNotExist(err) {
		t.Fatal("installed player wrote into application directory")
	}
}

func TestInstallImportsInPlaceOnce(t *testing.T) {
	app, dest := t.TempDir(), filepath.Join(t.TempDir(), "config")
	old := filepath.Join(app, "runtime", "config")
	if err := os.MkdirAll(old, 0755); err != nil {
		t.Fatal(err)
	}
	put := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, want string) {
		t.Helper()
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("%s: %q, %v", path, data, err)
		}
	}
	put(filepath.Join(app, playlistConfigName), "legacy")
	put(filepath.Join(old, layoutConfigName), "layout")
	put(filepath.Join(old, "language.txt"), "en")
	put(filepath.Join(old, "previous-version.txt"), "1.5.79")
	put(filepath.Join(old, "ignore.tmp"), "unrelated")
	if err := importInstalledConfig(app, dest); err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(dest, playlistConfigName), "legacy")
	check(filepath.Join(dest, layoutConfigName), "layout")
	check(filepath.Join(dest, "language.txt"), "en")
	if _, prev, err := recordLaunch(dest, appVersion); err != nil || prev != "1.5.79" {
		t.Fatalf("upgrade: %q, %v", prev, err)
	}
	put(filepath.Join(dest, "language.txt"), "zh-CN")
	if err := importInstalledConfig(app, dest); err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(dest, "language.txt"), "zh-CN")
	check(filepath.Join(old, "language.txt"), "en")
	check(filepath.Join(app, playlistConfigName), "legacy")
	for _, name := range []string{"ignore.tmp", "previous-version.txt"} {
		if _, err := os.Stat(filepath.Join(dest, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected import: %s", name)
		}
	}
}
