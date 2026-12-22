package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Set before the UI and audio workers start; language changes apply on restart.
type language int

const (
	simplified language = iota
	english
	traditional
)

var displayLanguage language
var languagePreference = "system"
var localeCodes = []string{"system", "en", "zh-Hans", "zh-Hant"}

func validPreference(s string) bool {
	for _, v := range localeCodes {
		if v == s {
			return true
		}
	}
	return false
}
func windowsDisplayLanguage() string {
	// GetUserDefaultUILanguage returns the UI language, not the region/number format.
	id, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
	var buf [85]uint16
	n, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("LCIDToLocaleName").Call(id, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if n > 0 {
		return syscall.UTF16ToString(buf[:])
	}
	return "en"
}
func resolveLanguage(pref, system string) language {
	if !validPreference(pref) || pref == "system" {
		pref = system
	}
	s := strings.ToLower(strings.ReplaceAll(pref, "_", "-"))
	p := strings.Split(s, "-")
	if p[0] != "zh" {
		return english
	}
	for _, v := range p {
		switch v {
		case "hans":
			return simplified
		case "hant":
			return traditional
		}
	}
	for _, v := range p {
		switch v {
		case "tw", "hk", "mo":
			return traditional
		}
	}
	return simplified
}
func loadLanguage(dir, system string) {
	b, _ := os.ReadFile(filepath.Join(dir, "language.txt"))
	pref := strings.TrimSpace(string(b))
	if !validPreference(pref) {
		pref = "system"
	}
	languagePreference = pref
	displayLanguage = resolveLanguage(pref, system)
}

// Localize menus and dialogs. The player workspace uses English labels directly.
func tr(key string) string {
	if row, ok := messages[key]; ok {
		return row[displayLanguage]
	}
	return key
}
func playlistDisplayName(p Playlist) string {
	if p.ID == defaultPlaylistID {
		return tr("Default playlist")
	}
	return p.Name
}
