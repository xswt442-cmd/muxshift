package main

import (
	"fmt"
	"log"
	"time"
)

// applySettingsState copies the draft into the live settings and applies it.
func (a *appState) applySettingsState(next settings) error {
	if err := validateSettings(next); err != nil {
		return err
	}
	if next.DockOpen != a.settings.DockOpen {
		a.dockUp = next.DockOpen
	}
	a.settings = cloneSettings(next)
	a.beginDraft(next)
	a.apply()
	return nil
}

// beginDraft starts a fresh draft and clears the explicit-clear mark.
func (a *appState) beginDraft(from settings) {
	a.settingsDraft = cloneSettings(from)
	a.dvrInputs = [3]dvrDraftInput{}
	a.draftCleared = false
}

// mergeMemory preserves entries remembered while the page was open.
func mergeMemory(live, draft sourceMemory) []sourceMemoryEntry {
	merged := make([]sourceMemoryEntry, 0, len(live.Entries)+len(draft.Entries))
	seen := make(map[string]bool, len(live.Entries))
	for _, entry := range live.Entries {
		merged = append(merged, entry)
		seen[entry.Address] = true
	}
	for _, entry := range draft.Entries {
		if seen[entry.Address] {
			continue
		}
		merged = append(merged, entry)
	}
	return merged
}

// resolveBudgetFor works out and stores the budget for these settings.
func (a *appState) resolveBudgetFor(st settings) error {
	effective, from, err := dvrBudgetInForce(st, a.budgetFlags, a.flagBudget)
	if err != nil {
		return err
	}
	a.budget = effective
	a.budgetFrom = from
	a.runtimeConfig.dvrRetention = time.Duration(a.budget.RetentionSeconds) * time.Second
	a.runtimeConfig.dvrMaxBytes = a.budget.MaxBytes
	a.runtimeConfig.dvrRecordingBytes = a.budget.RecordingBytes
	log.Printf("dvr: budget %s from %s", a.budget.Line(), a.budgetFrom)
	return nil
}

// resolveBudget re-resolves the budget for the settings already applied.
func (a *appState) resolveBudget() error {
	return a.resolveBudgetFor(a.settings)
}

// applySettingsCommand is the Apply button: validate, apply, write, report.
func (a *appState) applySettingsCommand() {
	next := cloneSettings(a.settingsDraft)
	values := next.DVR.FieldValues()
	for i, input := range a.dvrInputs {
		if input.text == input.base {
			continue
		}
		field := dvrFields[i]
		value, ok := field.parse(input.text)
		if !ok {
			name := a.tr(field.label, field.labelZH)
			limits := field.format(field.min) + "–" + field.format(field.max) + " " + a.dvrFieldUnit(field)
			a.settingsErr = fmt.Sprintf(a.tr("%s must be within %s.", "%s应在 %s 之间。"), name, limits)
			a.settingsNote = ""
			return
		}
		values[i] = value
	}
	next.DVR = dvrBudget{
		RetentionSeconds: int(values[0]),
		MaxBytes:         values[1],
		RecordingBytes:   values[2],
	}
	if !a.draftCleared {
		next.SourceMemory.Entries = mergeMemory(a.settings.SourceMemory, next.SourceMemory)
	}
	if next.Workspace.On && (next.Workspace.Width == 0 || next.Workspace.Height == 0) {
		next.Workspace = a.workspaceFromWindow(a.window, true)
	}
	if err := validateSettings(next); err != nil {
		a.settingsErr = err.Error()
		return
	}
	if err := a.resolveBudgetFor(next); err != nil {
		a.settingsErr = err.Error()
		return
	}
	a.settingsErr = ""
	if err := a.applySettingsState(next); err != nil {
		a.settingsErr = err.Error()
		return
	}
	a.finishSettingsSave(next, a.tr("applied and saved", "已应用并保存"))
	log.Printf("settings: applied %s", settingsSummary(next))
}

func (a *appState) finishSettingsSave(next settings, savedNote string) {
	defer a.invalidate()
	a.settingsErr, a.settingsNote = "", ""
	a.settingsSaveDirty = false
	if !a.settingsTrusted {
		a.settingsSaved.Store(false)
		a.settingsNote = a.tr("Applied for this run. The original settings file was left untouched.",
			"已在本次运行中应用，原设置文件未改动。")
		return
	}
	if err := a.saveSettingsSerialized(next, a.saveTicket()); err != nil {
		a.settingsSaved.Store(false)
		a.settingsSaveDirty = true
		a.settingsErr = fmt.Sprintf(a.tr("Applied, but saving failed: %v", "已应用，但保存失败：%v"), safeOpenError(err))
		return
	}
	a.settingsSaved.Store(true)
	a.settingsNote = savedNote
}

type appearanceFields struct {
	Theme      string
	TextScale  string
	FontFamily string
	Compact    bool
	DockOpen   bool
}

func appearanceOf(st settings) appearanceFields {
	return appearanceFields{
		Theme:      st.Theme,
		TextScale:  st.TextScale,
		FontFamily: st.FontFamily,
		Compact:    st.Compact,
		DockOpen:   st.DockOpen,
	}
}

func (a *appState) cancelSettingsDraft() {
	a.beginDraft(a.settings)
	a.settingsErr = ""
	a.settingsNote = a.tr("Changes discarded.", "已取消未应用的更改。")
	a.invalidate()
}

func (a *appState) resetSettingsDraft() {
	a.beginDraft(defaultSettings())
	copyAppearance(&a.settingsDraft, a.settings)
	a.settingsErr = ""
	a.settingsNote = a.tr("Defaults loaded. Select Apply to save them. Appearance has its own reset button.",
		"已填入默认值，点击「应用」保存。外观有单独的恢复按钮。")
}

func copyAppearance(target *settings, source settings) {
	target.Theme = source.Theme
	target.TextScale = source.TextScale
	target.FontFamily = source.FontFamily
	target.Compact = source.Compact
	target.DockOpen = source.DockOpen
}

func (a *appState) applyAppearanceNow() {
	draft := cloneSettings(a.settingsDraft)
	dvrInputs := a.dvrInputs
	cleared := a.draftCleared
	next := cloneSettings(a.settings)
	copyAppearance(&next, draft)
	if err := a.applySettingsState(next); err != nil {
		a.settingsErr = err.Error()
		return
	}
	a.settingsDraft = draft
	a.dvrInputs = dvrInputs
	a.draftCleared = cleared
	a.finishSettingsSave(next, a.tr("appearance applied and saved immediately", "外观已立即应用并保存"))
}

func (a *appState) resetAppearanceNow() {
	draft := cloneSettings(a.settingsDraft)
	dvrInputs := a.dvrInputs
	cleared := a.draftCleared
	next := cloneSettings(a.settings)
	copyAppearance(&next, defaultSettings())
	if err := a.applySettingsState(next); err != nil {
		a.settingsErr = err.Error()
		return
	}
	copyAppearance(&draft, next)
	a.settingsDraft = draft
	a.dvrInputs = dvrInputs
	a.draftCleared = cleared
	a.finishSettingsSave(next, a.tr("appearance defaults applied and saved immediately", "外观默认值已立即应用并保存"))
}
