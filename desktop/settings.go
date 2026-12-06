package main

import (
	"fmt"
	"log"
	"strconv"
	"time"

	settingsstore "github.com/xswt442-cmd/muxshift/desktop/internal/settings"
)

type settings = settingsstore.Settings
type dvrBudget = settingsstore.DVRBudget

const (
	minRetentionSeconds = settingsstore.MinRetentionSeconds
	maxRetentionSeconds = settingsstore.MaxRetentionSeconds
	maxBudgetBytes      = settingsstore.MaxBudgetBytes
	bytesPerMiB         = settingsstore.BytesPerMiB
)

func builtinDVRBudget() dvrBudget {
	return settingsstore.BuiltinDVRBudget()
}

func validateDVRBudget(b dvrBudget) error {
	return b.Validate()
}

func dvrBudgetInForce(from settings, explicit map[string]bool, flags dvrBudget) (dvrBudget, string, error) {
	return settingsstore.BudgetInForce(from.DVR, explicit, flags)
}

func bytesLine(n int64) string {
	return settingsstore.BytesLine(n)
}

// defaultSettings is both the first-run state and what Reset restores.
func defaultSettings() settings {
	return settingsstore.Default()
}

// cloneSettings copies the only slice-backed part of the settings value.
func cloneSettings(st settings) settings {
	return st.Clone()
}

// sameSettings compares every stored choice, including remembered entries.
func sameSettings(a, b settings) bool {
	return settingsstore.Same(a, b)
}

// settingsSummary describes settings for the log without printing addresses.
func settingsSummary(st settings) string {
	return fmt.Sprintf("start page %q, console %q, nudge %.2fs, default volume %.2f, master %.2f, mute unaligned %v, dock %v, compact %v, language %q, theme %q, text scale %q, font %q, dvr %s, source memory %d entr(ies) on=%v remember=%v set=%s",
		st.StartPage, st.ConsoleLayout, st.NudgeStep, st.DefaultVolume, st.MasterVolume,
		st.MuteUnaligned, st.DockOpen, st.Compact, st.Language, st.Theme,
		st.TextScale, st.FontFamily, st.DVR.Line(), len(st.SourceMemory.Entries),
		st.SourceMemory.On, st.SourceMemory.Remember, memoryDigest(st.SourceMemory))
}

// validateSettings rejects a complete value the rest of the code cannot honour.
func validateSettings(st settings) error {
	return st.Validate()
}

func oneLine(data []byte) string {
	return settingsstore.OneLine(data)
}

func settingsPath(override string) string {
	return settingsstore.Path(override)
}

func loadSettings(path string) (settings, string) {
	return settingsstore.Load(path)
}

// saveSettingsSerialized keeps snapshots built on the drawing thread and by
// source-memory goroutines from racing or rolling each other back.
func (a *appState) saveSettingsSerialized(st settings, ticket uint64) error {
	a.settingsSave.Lock()
	defer a.settingsSave.Unlock()
	if ticket < a.saveDone.Load() {
		return nil
	}
	err := saveSettings(a.settingsPath, st)
	if err == nil {
		a.saveDone.Store(ticket)
	}
	return err
}

func (a *appState) saveTicket() uint64 {
	return a.saveSeq.Add(1)
}

func saveSettings(path string, st settings) error {
	return settingsstore.Save(path, st)
}

// volumeFor is the level a player gets for a scene level.
func (a *appState) volumeFor(level float64) float64 {
	v := level * a.settings.MasterVolume
	return min(max(v, 0), 1)
}

// logState writes the read-only state the Diagnostics section shows.
func (a *appState) logState() {
	snap := a.snapshot()
	log.Printf("state: scene=%s event=%s playing=%v picture=%v sound=%d sources=%d",
		snap.Scene, formatEvent(snap.Event), snap.Playing, snap.Picture, len(snap.Sound), len(snap.Sources))
	log.Printf("settings: %s", settingsSummary(a.settings))
}

// space picks tight spacing when the settings ask for it.
func (a *appState) space(tight, loose float32) float32 {
	if a.settings.Compact {
		return tight
	}
	return loose
}

func (a *appState) settingsSourceVolume() float64 {
	return min(max(a.settings.DefaultVolume, 0), 1)
}

func (a *appState) settingsNudge(sign time.Duration) time.Duration {
	step := a.settings.NudgeStep
	return sign * time.Duration(step*float64(time.Second))
}

func (a *appState) bytesLabel(n int64) string {
	if n == 0 {
		return a.tr("no limit", "不限制")
	}
	return strconv.FormatFloat(float64(n)/float64(bytesPerMiB), 'f', -1, 64) + " MiB"
}
