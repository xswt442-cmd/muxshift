// Package settings owns the desktop settings schema, validation and file I/O.
package settings

import (
	"fmt"
	"math"
	"strings"
)

const (
	ConsolePanels = "panels"
	ConsoleRows   = "rows"

	LanguageAuto   = "auto"
	LanguageZH     = "zh"
	LanguageEN     = "en"
	LanguageZHHans = "zh-hans"
)

var (
	fontNames  = []string{"auto", "segoe", "yahei", "cascadia", "inter"}
	themeNames = []string{
		"midnight", "graphite", "daylight", "celadon", "noir",
	}
	scaleNames = []string{"compact", "standard", "large"}
)

// Settings is the complete object stored in settings.json.
type Settings struct {
	StartPage     string  `json:"startPage"`
	DefaultVolume float64 `json:"defaultVolume"`
	NudgeStep     float64 `json:"nudgeStep"`
	MuteUnaligned bool    `json:"muteUnaligned"`
	MasterVolume  float64 `json:"masterVolume"`
	DockOpen      bool    `json:"dockOpen"`
	ConsoleLayout string  `json:"consoleLayout"`
	Compact       bool    `json:"compact"`
	Language      string  `json:"language"`
	Theme         string  `json:"theme"`
	TextScale     string  `json:"textScale"`
	FontFamily    string  `json:"fontFamily"`

	Workspace    WorkspaceMemory `json:"workspace"`
	DVR          DVRBudget       `json:"dvr"`
	SourceMemory SourceMemory    `json:"sourceMemory"`
}

// Default is the first-run value and what Reset restores.
func Default() Settings {
	return Settings{
		StartPage:     "stage",
		DefaultVolume: 1,
		NudgeStep:     0.1,
		MuteUnaligned: false,
		MasterVolume:  1,
		DockOpen:      true,
		ConsoleLayout: ConsolePanels,
		Compact:       false,
		Language:      LanguageAuto,
		Theme:         "midnight",
		TextScale:     "standard",
		FontFamily:    "auto",
		DVR:           BuiltinDVRBudget(),
		SourceMemory:  SourceMemory{On: false, Remember: false},
	}
}

// Clone copies the slice-backed source-memory entries.
func (v Settings) Clone() Settings {
	next := v
	next.SourceMemory = v.SourceMemory.Clone()
	return next
}

// Same reports whether two settings values contain the same choices.
func Same(a, b Settings) bool {
	return a.StartPage == b.StartPage &&
		a.DefaultVolume == b.DefaultVolume &&
		a.NudgeStep == b.NudgeStep &&
		a.MuteUnaligned == b.MuteUnaligned &&
		a.MasterVolume == b.MasterVolume &&
		a.DockOpen == b.DockOpen &&
		a.ConsoleLayout == b.ConsoleLayout &&
		a.Compact == b.Compact &&
		a.Language == b.Language &&
		a.Theme == b.Theme &&
		a.TextScale == b.TextScale &&
		a.FontFamily == b.FontFamily &&
		a.Workspace == b.Workspace &&
		a.DVR == b.DVR &&
		a.SourceMemory.Same(b.SourceMemory)
}

// ValidLanguage accepts the stored spellings supported by the window.
func ValidLanguage(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", LanguageAuto, LanguageZH, LanguageEN,
		"zh-cn", LanguageZHHans, "zh-tw", "zh-hant":
		return true
	}
	return false
}

// Validate rejects a settings value the window cannot honour.
func (v Settings) Validate() error {
	if !ValidLanguage(v.Language) {
		return fmt.Errorf("language %q is not auto, zh, en, zh-cn, zh-hans, zh-tw or zh-hant", v.Language)
	}
	if v.ConsoleLayout != "" {
		switch v.ConsoleLayout {
		case ConsolePanels, ConsoleRows:
		default:
			return fmt.Errorf("consoleLayout %q is not panels or rows", v.ConsoleLayout)
		}
	}
	switch v.StartPage {
	case "stage", "sources", "diagnostics", "settings":
	default:
		return fmt.Errorf("startPage %q is not a page, want stage, sources, diagnostics or settings", v.StartPage)
	}
	if v.Theme != "" && !contains(themeNames, v.Theme) {
		return fmt.Errorf("theme %q is not one of the packs this build carries", v.Theme)
	}
	if v.TextScale != "" && !contains(scaleNames, v.TextScale) {
		return fmt.Errorf("textScale %q is not compact, standard or large", v.TextScale)
	}
	if v.FontFamily != "" && !contains(fontNames, v.FontFamily) {
		return fmt.Errorf("fontFamily %q is not a family the Appearance page offers", v.FontFamily)
	}
	if math.IsNaN(v.DefaultVolume) || v.DefaultVolume < 0 || v.DefaultVolume > 1 {
		return fmt.Errorf("defaultVolume %.3f is not a level between 0 and 1", v.DefaultVolume)
	}
	if math.IsNaN(v.NudgeStep) || v.NudgeStep < 0.02 || v.NudgeStep > 1 {
		return fmt.Errorf("nudgeStep %.3fs is not between 0.02s and 1s", v.NudgeStep)
	}
	if math.IsNaN(v.MasterVolume) || v.MasterVolume < 0 || v.MasterVolume > 1 {
		return fmt.Errorf("masterVolume %.3f is not a level between 0 and 1", v.MasterVolume)
	}
	if err := v.Workspace.Validate(); err != nil {
		return err
	}
	if err := v.DVR.Validate(); err != nil {
		return err
	}
	return ValidateSourceMemory(v.SourceMemory)
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// OneLine flattens file contents for one log line.
func OneLine(data []byte) string {
	return strings.ReplaceAll(strings.TrimSpace(string(data)), "\n", " ")
}
