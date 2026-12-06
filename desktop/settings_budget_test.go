package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
)

func TestDVRBudgetRejectsWhatTheBufferCannotRun(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*dvrBudget)
		field string
	}{
		{"no history", func(b *dvrBudget) { b.RetentionSeconds = 0 }, "retentionSeconds"},
		{"a day of history", func(b *dvrBudget) { b.RetentionSeconds = 86400 }, "retentionSeconds"},
		{"negative cache", func(b *dvrBudget) { b.MaxBytes = -1 }, "maxBytes"},
		{"cache beyond a terabyte", func(b *dvrBudget) { b.MaxBytes = maxBudgetBytes + 1 }, "maxBytes"},
		{"negative recording", func(b *dvrBudget) { b.RecordingBytes = -1 }, "recordingBytes"},
		{"recording beyond a terabyte", func(b *dvrBudget) { b.RecordingBytes = maxBudgetBytes + 1 }, "recordingBytes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := defaultSettings()
			tc.edit(&st.DVR)
			err := validateSettings(st)
			if err == nil {
				t.Fatalf("a budget of %+v was accepted", st.DVR)
			}
			if !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("error %q does not name %s", err, tc.field)
			}
		})
	}
}

// TestDVRBudgetAcceptsNoLimit is the other half: zero bytes is legal and means
// the limit is gone, not that nothing may be stored.
func TestDVRBudgetAcceptsNoLimit(t *testing.T) {
	st := defaultSettings()
	st.DVR = dvrBudget{RetentionSeconds: minRetentionSeconds, MaxBytes: 0, RecordingBytes: 0}
	if err := validateSettings(st); err != nil {
		t.Fatalf("a budget with no byte limits was refused: %v", err)
	}
	if got := bytesLine(0); got != "no limit" {
		t.Fatalf("zero bytes reads as %q, want %q", got, "no limit")
	}
}

// TestDVRBudgetComesFromAnExplicitFlag pins the precedence: a flag a person
// actually typed wins, including when it sets a limit to zero, and the file
// wins when no flag was typed. Comparing the flag's value with its default
// would get the zero case wrong, which is exactly what this guards.
func TestDVRBudgetComesFromAnExplicitFlag(t *testing.T) {
	fromFile := defaultSettings()
	fromFile.DVR = dvrBudget{RetentionSeconds: 300, MaxBytes: 8 << 20, RecordingBytes: 1 << 30}

	flags := dvrBudget{RetentionSeconds: 60, MaxBytes: 0, RecordingBytes: 64 << 20}

	got, from, err := dvrBudgetInForce(fromFile, map[string]bool{}, flags)
	if err != nil {
		t.Fatalf("the file's budget was refused: %v", err)
	}
	if got != fromFile.DVR {
		t.Fatalf("without any flag the budget is %+v, want the file's %+v", got, fromFile.DVR)
	}
	if !strings.Contains(from, "settings file") {
		t.Fatalf("the rule that won reads %q, want the settings file", from)
	}

	got, from, err = dvrBudgetInForce(fromFile, map[string]bool{"dvr-max-bytes": true}, flags)
	if err != nil {
		t.Fatalf("an explicit zero was refused: %v", err)
	}
	if got.MaxBytes != 0 {
		t.Fatalf("an explicit -dvr-max-bytes 0 gave %d, want no limit", got.MaxBytes)
	}
	if got.RetentionSeconds != 300 || got.RecordingBytes != 1<<30 {
		t.Fatalf("one flag changed the other two limits: %+v", got)
	}
	if !strings.Contains(from, "-dvr-max-bytes") {
		t.Fatalf("the rule that won reads %q, want the flag named", from)
	}
}

// TestAnImpossibleFlagIsRefused is the other edge the flag path opened: a flag
// is as able to ask for a budget the buffer cannot run with as a file is, so it
// goes through the same validation and names the flag in the refusal.
func TestAnImpossibleFlagIsRefused(t *testing.T) {
	fromFile := defaultSettings()
	flags := dvrBudget{RetentionSeconds: 1, MaxBytes: 0, RecordingBytes: 256 << 20}
	if _, _, err := dvrBudgetInForce(fromFile, map[string]bool{"dvr-retention": true}, flags); err == nil {
		t.Fatal("a one second retention was accepted")
	} else {
		if !strings.Contains(err.Error(), "-dvr-retention") || !strings.Contains(err.Error(), "retentionSeconds") {
			t.Fatalf("the refusal %q does not name the flag and the field", err)
		}
	}

	a := &appState{replayState: replayState{
		budgetFlags: map[string]bool{"dvr-retention": true},
		flagBudget:  flags,
	}, runtimeConfig: defaultRuntimeConfig()}
	a.settings = fromFile
	retention := a.runtimeConfig.dvrRetention
	if err := a.resolveBudget(); err == nil {
		t.Fatal("resolveBudget accepted a budget that cannot run")
	}
	if a.runtimeConfig.dvrRetention != retention {
		t.Fatalf("a refused budget changed the running retention to %s", a.runtimeConfig.dvrRetention)
	}
}

// TestAFileWithoutABudgetGetsTheDefaults keeps the upgrade path honest: a file
// written before the budget existed must load as the built-in budget, not fail.
func TestAFileWithoutABudgetGetsTheDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	body := `{"startPage":"sources","defaultVolume":0.4,"nudgeStep":0.2,"muteUnaligned":true,"masterVolume":0.8,"dockOpen":false,"compact":true}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, note := loadSettings(path)
	if note != "" {
		t.Fatalf("an old file was refused: %s", note)
	}
	if got.DVR != builtinDVRBudget() {
		t.Fatalf("an old file got %+v, want the built-in budget %+v", got.DVR, builtinDVRBudget())
	}
	if got.StartPage != "sources" || got.Compact != true {
		t.Fatalf("the rest of the old file was lost: %+v", got)
	}
}

// TestDVRBudgetSurvivesTheFile round-trips all three numbers, because a budget
// that silently comes back as its default would be worse than no budget.
func TestDVRBudgetSurvivesTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	want := defaultSettings()
	want.DVR = dvrBudget{RetentionSeconds: 600, MaxBytes: 3 << 30, RecordingBytes: 512 << 20}
	if err := saveSettings(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, note := loadSettings(path)
	if note != "" {
		t.Fatalf("load reported %q", note)
	}
	if got.DVR != want.DVR {
		t.Fatalf("the budget came back as %+v, want %+v", got.DVR, want.DVR)
	}
}

// TestResolveBudgetReachesTheBuffer proves applying settings changes what the
// next buffer would get, through the same runtime config the scenarios and
// startDVR read.
func TestResolveBudgetReachesTheBuffer(t *testing.T) {
	a := &appState{replayState: replayState{
		budgetFlags: map[string]bool{},
		flagBudget:  dvrBudget{RetentionSeconds: 60, RecordingBytes: 256 << 20},
	}, runtimeConfig: defaultRuntimeConfig()}
	a.settings = defaultSettings()
	a.settings.DVR = dvrBudget{RetentionSeconds: 180, MaxBytes: 0, RecordingBytes: 2 << 30}
	if err := a.resolveBudget(); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if a.budget.RetentionSeconds != 180 || a.budget.RecordingBytes != 2<<30 {
		t.Fatalf("the budget in force is %+v", a.budget)
	}
	if a.runtimeConfig.dvrRetention != 180*time.Second || a.runtimeConfig.dvrRecordingBytes != 2<<30 || a.runtimeConfig.dvrMaxBytes != 0 {
		t.Fatalf("the buffer would run with %s/%d/%d, want the settings file's values",
			a.runtimeConfig.dvrRetention, a.runtimeConfig.dvrMaxBytes, a.runtimeConfig.dvrRecordingBytes)
	}

	a.budgetFlags = map[string]bool{"dvr-recording-bytes": true}
	a.flagBudget = dvrBudget{RetentionSeconds: 60, RecordingBytes: 0}
	if err := a.resolveBudget(); err != nil {
		t.Fatalf("resolve with a zero flag: %v", err)
	}
	if a.runtimeConfig.dvrRecordingBytes != 0 || !strings.Contains(a.budgetFrom, "-dvr-recording-bytes") {
		t.Fatalf("an explicit zero did not win: %d from %q", a.runtimeConfig.dvrRecordingBytes, a.budgetFrom)
	}
}

// TestApplyResolvesTheBudgetEvenWhenTheSaveFails pins the order Apply uses: the
// budget is resolved against the draft, then applied, then written. A save that
// fails leaves the settings and the budget agreeing with each other instead of
// the page describing a budget the buffer never got.
func TestApplyResolvesTheBudgetEvenWhenTheSaveFails(t *testing.T) {
	session := core.NewSession("budget apply test")
	scene, err := session.AddScene("main")
	if err != nil {
		t.Fatalf("scene: %v", err)
	}
	dir := t.TempDir()
	blocked := filepath.Join(dir, "settings.json")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatalf("make the save fail: %v", err)
	}
	a := &appState{
		stageState: stageState{
			session: session,
			scene:   scene.ID,
		},

		settingsState: settingsState{
			settings:        defaultSettings(),
			settingsPath:    blocked,
			settingsTrusted: true,
		},

		replayState: replayState{
			budgetFlags: map[string]bool{},
			flagBudget:  dvrBudget{RetentionSeconds: 60, RecordingBytes: 256 << 20},
		},
		runtimeConfig: defaultRuntimeConfig(),
	}
	a.settingsDraft = a.settings
	a.settingsDraft.DVR = dvrBudget{RetentionSeconds: 120, MaxBytes: 0, RecordingBytes: 64 << 20}

	a.applySettingsCommand()
	if !strings.Contains(a.settingsErr, "saving failed") {
		t.Fatalf("the failure reads %q, want it to name the save", a.settingsErr)
	}
	if a.settings.DVR.RecordingBytes != 64<<20 || a.budget.RecordingBytes != 64<<20 {
		t.Fatalf("the applied settings ask for %d but the budget in force is %d",
			a.settings.DVR.RecordingBytes, a.budget.RecordingBytes)
	}
	if a.runtimeConfig.dvrRecordingBytes != 64<<20 || a.runtimeConfig.dvrRetention != 120*time.Second {
		t.Fatalf("the buffer would run with %s/%d, want the applied budget",
			a.runtimeConfig.dvrRetention, a.runtimeConfig.dvrRecordingBytes)
	}
}

func TestDefaultSettingsValidate(t *testing.T) {
	if err := validateSettings(defaultSettings()); err != nil {
		t.Fatalf("defaults do not validate: %v", err)
	}
}

// TestValidateSettingsRejects keeps each rule pinned to the message a person
// would see, so a value that cannot be honoured never reaches a player.
func TestValidateSettingsRejects(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*settings)
		wants string
	}{
		{"page", func(s *settings) { s.StartPage = "mixer" }, `startPage "mixer"`},
		{"default volume high", func(s *settings) { s.DefaultVolume = 1.5 }, "defaultVolume"},
		{"default volume low", func(s *settings) { s.DefaultVolume = -0.1 }, "defaultVolume"},
		{"nudge step low", func(s *settings) { s.NudgeStep = 0.01 }, "nudgeStep"},
		{"nudge step high", func(s *settings) { s.NudgeStep = 2 }, "nudgeStep"},
		{"master volume", func(s *settings) { s.MasterVolume = 2 }, "masterVolume"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := defaultSettings()
			tc.edit(&s)
			err := validateSettings(s)
			if err == nil {
				t.Fatalf("%s was accepted", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wants) {
				t.Fatalf("error %q does not mention %q", err, tc.wants)
			}
		})
	}
}

// TestSaveLoadSettingsRoundTrip proves the file that Apply writes is the file
// the next start reads, with owner-only permissions and no leftover temp file.
func TestSaveLoadSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "settings.json")
	want := settings{
		StartPage:     "sources",
		DefaultVolume: 0.3,
		NudgeStep:     0.5,
		MuteUnaligned: false,
		MasterVolume:  0.4,
		DockOpen:      false,
		Compact:       true,
		DVR:           dvrBudget{RetentionSeconds: 120, MaxBytes: 4 << 20, RecordingBytes: 64 << 20},
	}
	if err := saveSettings(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	// Windows has no POSIX permission bits; os.Chmod there only toggles the
	// read-only flag, so the owner-only check is a POSIX assertion.
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("permissions are %o, want 600", perm)
		}
	}
	got, note := loadSettings(path)
	if note != "" {
		t.Fatalf("load reported %q", note)
	}
	if !sameSettings(got, want) {
		t.Fatalf("loaded %s, want %s", settingsSummary(got), settingsSummary(want))
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d files left in the directory, want just settings.json", len(entries))
	}
}

// TestLoadSettingsFirstRun treats a missing file as a first run: defaults, no
// complaint, nothing created.
func TestLoadSettingsFirstRun(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	got, note := loadSettings(path)
	if note != "" {
		t.Fatalf("first run reported %q", note)
	}
	if !sameSettings(got, defaultSettings()) {
		t.Fatalf("first run loaded %+v, want the defaults", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the first run created %s", path)
	}
}

// TestLoadSettingsRejectsBrokenFile proves a file is all or nothing: an
// unknown key, a broken value or an out-of-range value falls back to the
// defaults as a whole and says why, and the file is left for inspection.
func TestLoadSettingsRejectsBrokenFile(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"unknown key", `{"startPage":"stage","nudgeStep":0.1,"defaultVolume":1,"masterVolume":1,"muteUnaligned":true,"dockOpen":true,"compact":false,"wat":1}`, "unknown field"},
		{"broken json", `{"startPage":`, "not a settings file"},
		{"out of range", `{"startPage":"stage","defaultVolume":9,"nudgeStep":0.1,"masterVolume":1,"muteUnaligned":true,"dockOpen":true,"compact":false}`, "does not validate"},
		{"bad page", `{"startPage":"dvr","defaultVolume":1,"nudgeStep":0.1,"masterVolume":1,"muteUnaligned":true,"dockOpen":true,"compact":false}`, "does not validate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			got, note := loadSettings(path)
			if !strings.Contains(note, tc.want) {
				t.Fatalf("note %q does not mention %q", note, tc.want)
			}
			if !sameSettings(got, defaultSettings()) {
				t.Fatalf("loaded %+v, want the defaults", got)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != tc.body {
				t.Fatalf("the bad file was changed or removed: %q, %v", data, err)
			}
		})
	}
}

// TestApplySettingsPushesVolumes proves Apply is what moves a value into the
// players: the master multiplies the scene level, and invalid input cannot be
// applied.
func TestApplySettingsPushesVolumes(t *testing.T) {
	newState := func(t *testing.T) *appState {
		t.Helper()
		session := core.NewSession("settings test")
		scene, err := session.AddScene("main")
		if err != nil {
			t.Fatalf("scene: %v", err)
		}
		return &appState{stageState: stageState{
			session: session,
			scene:   scene.ID,
		}, settingsState: settingsState{
			settings: defaultSettings(),
		}}
	}
	a := newState(t)
	if got := a.volumeFor(0.5); got != 0.5 {
		t.Fatalf("default volumeFor(0.5) = %v, want 0.5", got)
	}
	next := defaultSettings()
	next.MasterVolume = 0.5
	if err := a.applySettingsState(next); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := a.volumeFor(0.5); got != 0.25 {
		t.Fatalf("volumeFor(0.5) with a half master = %v, want 0.25", got)
	}
	bad := defaultSettings()
	bad.MasterVolume = 3
	if err := a.applySettingsState(bad); err == nil {
		t.Fatal("an out-of-range master volume was applied")
	}
	if a.settings.MasterVolume != 0.5 {
		t.Fatalf("a refused apply changed the live settings: %+v", a.settings)
	}
}

// TestSettingsNudgeUsesStep keeps the inspector's buttons tied to the setting
// instead of a hard-coded hundred milliseconds.
func TestSettingsNudgeUsesStep(t *testing.T) {
	a := &appState{settingsState: settingsState{
		settings: defaultSettings(),
	}}
	if got := a.settingsNudge(-1); got != -100*time.Millisecond {
		t.Fatalf("default nudge = %v, want -100ms", got)
	}
	a.settings.NudgeStep = 0.5
	if got := a.settingsNudge(1); got != 500*time.Millisecond {
		t.Fatalf("nudge with a half-second step = %v, want 500ms", got)
	}
}

// TestAnOlderSaveCannotReplaceANewerFile is the ordering half of the fix: the
// lock stops two temp files from racing, and the ticket stops a snapshot made
// earlier — whose write happens to run later — from landing on top of a newer
// one.
func TestAnOlderSaveCannotReplaceANewerFile(t *testing.T) {
	dir := t.TempDir()
	app := &appState{settingsState: settingsState{
		settings:     defaultSettings(),
		settingsPath: filepath.Join(dir, "settings.json"),
	}}
	newer := app.settings
	newer.DefaultVolume = 0.8
	older := app.settings
	older.DefaultVolume = 0.2
	olderTicket := app.saveTicket()
	newerTicket := app.saveTicket()
	if err := app.saveSettingsSerialized(newer, newerTicket); err != nil {
		t.Fatalf("the newer save failed: %v", err)
	}
	if err := app.saveSettingsSerialized(older, olderTicket); err != nil {
		t.Fatalf("an older save reported %v, want it skipped", err)
	}
	got, note := loadSettings(app.settingsPath)
	if note != "" {
		t.Fatalf("load reported %q", note)
	}
	if got.DefaultVolume != 0.8 {
		t.Fatalf("an older snapshot replaced the newer file: %.2f", got.DefaultVolume)
	}
	// A ticket newer than the last written one still writes.
	newest := app.settings
	newest.DefaultVolume = 0.6
	if err := app.saveSettingsSerialized(newest, app.saveTicket()); err != nil {
		t.Fatalf("a newer save after the skip failed: %v", err)
	}
	if got, _ := loadSettings(app.settingsPath); got.DefaultVolume != 0.6 {
		t.Fatalf("the newest save did not land: %.2f", got.DefaultVolume)
	}
}
