package main

import (
	"embed"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed docs/releases/v*.md
var notesFS embed.FS

func noteVersions() []string {
	files, _ := notesFS.ReadDir("docs/releases")
	var all []string
	for _, f := range files {
		v := strings.TrimSuffix(strings.TrimPrefix(f.Name(), "v"), ".md")
		if stableVersion.MatchString(v) {
			all = append(all, v)
		}
	}
	sort.Slice(all, func(i, j int) bool { return newer(all[i], all[j]) })
	return all
}
func noteText(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	// Keep unsectioned third-party text as supplied; never display another version's notes.
	headers := map[string]language{"简体中文": simplified, "English": english, "繁體中文": traditional}
	sections := map[language][]string{}
	var current language
	seen := false
	for _, line := range strings.Split(s, "\n") {
		if lang, ok := headers[strings.TrimSpace(line)]; ok {
			current = lang
			seen = true
			continue
		}
		if seen {
			sections[current] = append(sections[current], line)
		}
	}
	if seen {
		s = ""
		for _, lang := range []language{displayLanguage, simplified, english, traditional} {
			if v := strings.TrimSpace(strings.Join(sections[lang], "\n")); v != "" {
				s = v
				break
			}
		}
	}
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if s == "" {
		return tr("此版本未提供更新说明。")
	}
	return s
}
func localNotes(v string) string {
	b, _ := notesFS.ReadFile("docs/releases/v" + v + ".md")
	return noteText(string(b))
}

type updatePrefs struct {
	DisableAuto bool
	Skipped     string
	LastRun     string
}

func loadUpdatePrefs(dir string) updatePrefs {
	var p updatePrefs
	if b, e := os.ReadFile(filepath.Join(dir, "updates.json")); e == nil {
		if json.Unmarshal(b, &p) != nil {
			p = updatePrefs{}
		}
	}
	return p
}
func (p updatePrefs) save(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "updates-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), filepath.Join(dir, "updates.json"))
}
func recordLaunch(dir, v string) (updatePrefs, string, error) {
	p := loadUpdatePrefs(dir)
	old := p.LastRun
	if old == "" {
		if b, e := os.ReadFile(filepath.Join(dir, "previous-version.txt")); e == nil {
			old = strings.TrimSpace(string(b))
		}
	}
	if p.LastRun != v {
		p.LastRun = v
		if err := p.save(dir); err != nil {
			return p, "", err
		}
	}
	// Consume the installer's one-time fallback only after a durable baseline.
	// Resetting preferences later must not replay the original upgrade.
	_ = os.Remove(filepath.Join(dir, "previous-version.txt"))
	if newer(v, old) {
		return p, old, nil
	}
	return p, "", nil
}

func (p updatePrefs) offer(r stableRelease, manual bool) bool {
	return supported(r.version()) && newer(r.version(), appVersion) && (manual || (!p.DisableAuto && r.version() != p.Skipped))
}
