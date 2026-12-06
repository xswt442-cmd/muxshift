package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceMemoryNormalizesIPv6DefaultPortAndRoundTripsSettings(t *testing.T) {
	cases := map[string]string{
		"http://[::1]:80/a.m3u8":      "http://[::1]/a.m3u8",
		"https://[2001:db8::1]:443/b": "https://[2001:db8::1]/b",
		"http://[::1]:8080/a.m3u8":    "http://[::1]:8080/a.m3u8",
	}
	for input, want := range cases {
		got, err := normalizeSourceIdentity(input)
		if err != nil {
			t.Fatalf("normalize %q: %v", input, err)
		}
		if got != want {
			t.Fatalf("normalize %q = %q, want %q", input, got, want)
		}
	}

	path := filepath.Join(t.TempDir(), "settings.json")
	want := defaultSettings()
	want.SourceMemory = sourceMemory{
		On:       true,
		Remember: true,
		Entries: []sourceMemoryEntry{{
			Address: "http://[::1]/a.m3u8",
			Volume:  0.35,
			Muted:   true,
		}},
	}
	if err := saveSettings(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, note := loadSettings(path)
	if note != "" {
		t.Fatalf("load reported %q", note)
	}
	if !sameSettings(got, want) {
		t.Fatalf("loaded %s, want %s", settingsSummary(got), settingsSummary(want))
	}
}

func TestLoadSettingsRejectsTopLevelNullAndTrailingGarbage(t *testing.T) {
	cases := map[string]string{
		"null":             "null\n",
		"trailing JSON":    "{\"language\":\"zh\"}\n{\"language\":\"en\"}\n",
		"trailing garbage": "{\"language\":\"zh\"}\nnot json\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			got, note := loadSettings(path)
			if note == "" {
				t.Fatal("damaged settings were accepted")
			}
			if !sameSettings(got, defaultSettings()) {
				t.Fatalf("damaged settings were used: %s", settingsSummary(got))
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read back: %v", err)
			}
			if !bytes.Equal(after, []byte(body)) {
				t.Fatalf("the damaged file changed: %q", after)
			}
		})
	}

	path := filepath.Join(t.TempDir(), "settings.json")
	valid := "{\"language\":\"zh-tw\"}\n \t"
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatalf("write valid: %v", err)
	}
	got, note := loadSettings(path)
	if note != "" {
		t.Fatalf("trailing whitespace made valid settings untrusted: %q", note)
	}
	if got.Language != "zh-tw" {
		t.Fatalf("language = %q, want zh-tw", got.Language)
	}
}

func TestValidateSettingsRejectsUnknownLanguage(t *testing.T) {
	unknown := defaultSettings()
	unknown.Language = "fr"
	if err := validateSettings(unknown); err == nil || !strings.Contains(err.Error(), "language") {
		t.Fatalf("unknown language was accepted: %v", err)
	}
	for _, language := range []string{"auto", "zh", "en", "zh-cn", "zh-hans", "zh-tw", "zh-hant"} {
		valid := defaultSettings()
		valid.Language = language
		if err := validateSettings(valid); err != nil {
			t.Fatalf("valid language %q was rejected: %v", language, err)
		}
	}
	legacy := defaultSettings()
	legacy.Language = "zh-hant"
	if got := normalizeLanguage(legacy.Language); got != languageZH {
		t.Fatalf("normalize zh-hant = %q, want zh", got)
	}
}

func TestPersistedValidatorsAcceptCurrentSettingsChoices(t *testing.T) {
	app := &appState{}
	check := func(field string, choices []choiceOption, assign func(*settings, string)) {
		for _, choice := range choices {
			value := defaultSettings()
			assign(&value, choice.value)
			if err := validateSettings(value); err != nil {
				t.Errorf("%s UI choice %q is rejected: %v", field, choice.value, err)
			}
		}
	}
	check("theme", app.themeChoices(), func(s *settings, value string) { s.Theme = value })
	check("font", app.fontChoices(), func(s *settings, value string) { s.FontFamily = value })
	check("text scale", app.textScaleChoices(), func(s *settings, value string) { s.TextScale = value })
	check("console layout", app.consoleLayoutChoices(), func(s *settings, value string) { s.ConsoleLayout = value })
	check("start page", app.startPageChoices(), func(s *settings, value string) { s.StartPage = value })
	for _, page := range workspaceNames {
		value := defaultSettings()
		value.Workspace = settingsWorkspaceForTest(page.id)
		if err := validateSettings(value); err != nil {
			t.Errorf("workspace UI page %q is rejected: %v", page.id, err)
		}
	}
}

func settingsWorkspaceForTest(page string) workspaceMemory {
	return workspaceMemory{On: true, Page: page, Width: 800, Height: 600, Rail: "auto", Inspector: "auto", Dock: "auto"}
}

func TestAboutVersionComparisonAndReleaseURLValidation(t *testing.T) {
	cases := []struct {
		current string
		latest  string
		want    int
	}{
		{"0.0.5", "0.0.5-dev", 1},
		{"0.0.5-dev", "0.0.5", -1},
		{"0.0.5-alpha.2", "0.0.5-alpha.10", -1},
		{"0.0.5", "0.0.4", 1},
		{"0.0.5+local", "0.0.5", 0},
	}
	for _, tc := range cases {
		got, err := compareVersions(tc.current, tc.latest)
		if err != nil {
			t.Fatalf("compare %q and %q: %v", tc.current, tc.latest, err)
		}
		if got != tc.want {
			t.Fatalf("compare %q and %q = %d, want %d", tc.current, tc.latest, got, tc.want)
		}
	}
	if !validReleasePageURL("https://github.com/xswt442-cmd/muxshift/releases/tag/v0.0.5") {
		t.Fatal("the MuxShift release URL was rejected")
	}
	for _, address := range []string{
		"http://github.com/xswt442-cmd/muxshift/releases/tag/v0.0.5",
		"https://github.com/other/muxshift/releases/tag/v0.0.5",
		"https://github.com/xswt442-cmd/muxshift.evil/releases/tag/v0.0.5",
	} {
		if validReleasePageURL(address) {
			t.Fatalf("release URL %q was accepted", address)
		}
	}
}

func TestAboutReleaseResponseIsLimited(t *testing.T) {
	var body strings.Builder
	body.WriteString(`{"tag_name":"v0.0.5","html_url":"https://github.com/xswt442-cmd/muxshift/releases/tag/v0.0.5","padding":"`)
	body.WriteString(strings.Repeat("x", maxLatestReleaseBytes))
	body.WriteString(`"}`)
	if _, err := decodeLatestRelease(strings.NewReader(body.String())); err == nil {
		t.Fatal("an oversized release response was accepted")
	}
}
