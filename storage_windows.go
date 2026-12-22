package main

import (
	"errors"
	"os"
	"path/filepath"
)

// Only Build_Setup.ps1 changes this at link time. Custom install locations
// have the same permissions model as Program Files, even on another drive.
var installMode = "portable"

const playlistConfigName = "AuraluxPlayer.playlist.json"

func writableRuntimeDir() string {
	if installMode == "installed" {
		if local, err := os.UserCacheDir(); err == nil {
			return filepath.Join(local, "AuraluxPlayer", "runtime")
		}
		return filepath.Join(appDataDir(), "runtime")
	}
	return filepath.Join(executableDir(), "runtime")
}

func audioRuntimeDir(appDir string) string {
	dir := filepath.Join(appDir, "runtime")
	if installMode == "installed" {
		// Reuse a complete offline runtime. Download missing libraries only
		// into a per-user directory, never into the shared install directory.
		for _, pkg := range runtimePackages {
			if !validDLL(filepath.Join(dir, pkg.DLL)) {
				return writableRuntimeDir()
			}
		}
	}
	return dir
}

// On an in-place upgrade, seed a new profile once. A later reset must not
// restore stale preferences from a portable copy.
func importInstalledConfig(appDir, dest string) error {
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	old := filepath.Join(appDir, "runtime", "config")
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, "import-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, name := range []string{layoutConfigName, playlistConfigName, "language.txt", "updates.json", "previous-version.txt"} {
		data, err := os.ReadFile(filepath.Join(old, name))
		if errors.Is(err, os.ErrNotExist) && (name == layoutConfigName || name == playlistConfigName) {
			data, err = os.ReadFile(filepath.Join(appDir, name))
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stage, name), data, 0644); err != nil {
			return err
		}
	}
	return os.Rename(stage, dest)
}
