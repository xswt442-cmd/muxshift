package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

type dvrField struct {
	key, label, labelZH   string
	scale, min, max, step int64
}

var dvrFields = [...]dvrField{
	{"dvr-ret", "Keep this much history", "保留时长", 1, minRetentionSeconds, maxRetentionSeconds, 60},
	{"dvr-max", "Segment cache limit", "分片缓存上限", bytesPerMiB, 0, maxBudgetBytes, 64 * bytesPerMiB},
	{"dvr-rec", "Recording limit", "录制上限", bytesPerMiB, 0, maxBudgetBytes, 64 * bytesPerMiB},
}

type dvrDraftInput struct {
	text string
	base string
}

func (f dvrField) format(value int64) string {
	number := float64(value) / float64(f.scale)
	if number > 0 && number < .01 {
		return strconv.FormatFloat(number, 'g', 8, 64)
	}
	return strconv.FormatFloat(number, 'f', -1, 64)
}

func (f dvrField) parse(text string) (int64, bool) {
	text = strings.TrimSpace(text)
	if strings.ContainsAny(text, "_xX") || strings.HasPrefix(text, "-") {
		return 0, false
	}
	if f.scale == 1 {
		n, err := strconv.ParseInt(text, 10, 64)
		return n, err == nil && n >= f.min && n <= f.max
	}
	n, err := strconv.ParseFloat(text, 64)
	scaled := n * float64(f.scale)
	if err != nil || !(scaled >= float64(f.min) && scaled <= float64(f.max)) {
		return 0, false
	}
	bytes := int64(scaled + 0.5)
	if bytes == 0 && n > 0 {
		bytes = 1
	}
	return bytes, true
}

// dvrLimitSummary states the budget in force in the window's language.
func (a *appState) dvrLimitSummary(b dvrBudget) string {
	return a.tr(
		fmt.Sprintf("in force now: keep %ds · buffer %s · recordings %s",
			b.RetentionSeconds, a.bytesLabel(b.MaxBytes), a.bytesLabel(b.RecordingBytes)),
		fmt.Sprintf("当前生效：保留 %d 秒 · 缓存 %s · 录制 %s",
			b.RetentionSeconds, a.bytesLabel(b.MaxBytes), a.bytesLabel(b.RecordingBytes)),
	)
}

func (a *appState) budgetSourceLabel() string {
	switch {
	case a.budgetFrom == "the built-in defaults":
		return a.tr("built-in defaults", "内置默认")
	case a.budgetFrom == "the settings file":
		return a.tr("the settings file", "设置文件")
	case strings.HasPrefix(a.budgetFrom, "the command line"):
		return a.tr("the command line", "命令行")
	}
	return a.budgetFrom
}

// settingsSections names the page's sections in display order.
var settingsSections = []string{"General", "Playback", "Appearance", "Sources", "DVR", "Diagnostics", "About"}

func (a *appState) settingsSectionLabel(name string) string {
	switch name {
	case "General":
		return a.tr("General", "通用")
	case "Playback":
		return a.tr("Playback", "播放")
	case "Appearance":
		return a.tr("Appearance", "外观")
	case "Sources":
		return a.tr("Sources", "来源")
	case "DVR":
		return a.tr("DVR", "回放缓存")
	case "Diagnostics":
		return a.tr("Diagnostics", "诊断")
	case "About":
		return a.tr("About", "关于")
	}
	return name
}

type choiceOption struct {
	value string
	label string
}

// settingsPage draws the Global Settings page.
func (a *appState) settingsPage(c *ui.Context) {
	ui.Row(c).WidthPercent(100).AlignItems(ui.Start).Gap(spaceLg).Padding(spaceMd).Children(func() {
		ui.Column(c).Width(190).Gap(spaceXs).Padding(spaceSm).Children(func() {
			a.overlineLabel(c, a.tr("settings", "设置"))
			for _, section := range settingsSections {
				name := section
				selected := name == a.settingsSection
				row := ui.ButtonBase(c.Key("settings-tab-"+name)).Width(170).Height(a.controlHeight()).
					Padding(0, controlPadX).Gap(spaceSm).Radius(radiusMd).Justify(ui.Start)
				row = row.Background(stateFill(row.Hovered(), row.Pressed(), selected))
				ink := colorTextDim
				if selected {
					ink = colorSelectedText
				}
				row = row.TextColor(ink)
				row.Children(func() {
					ui.Text(c, a.settingsSectionLabel(name)).FontSize(textBody).FontWeight(500).TextColor(ink)
				})
				if row.Clicked() {
					a.settingsSection = name
					a.settingsErr = ""
					a.settingsNote = ""
					if name == "About" && !a.updateSnapshot().checked {
						a.checkForUpdates()
					}
				}
			}
			ui.Box(c).Grow(1)
			if a.settingsPath == "" {
				ui.Text(c, a.settingsBoundary()).FontSize(textMicro).TextColor(colorDim).Wrap()
			}
		})
		ui.Column(c).Grow(1).Gap(spaceSm).Padding(spaceXl).Radius(radiusLg).
			Background(colorPanel).Border(1, colorLineSoft).
			Shadow(0, 2, 8, 0, shadowCard).Children(func() {
			ui.Text(c, a.settingsSectionLabel(a.settingsSection)).FontSize(textTitle).FontWeight(600)
			a.settingsForm(c)
			if a.settingsErr != "" {
				ui.Text(c, a.settingsErr).TextColor(colorBad).Wrap()
			}
			if a.settingsNote != "" {
				ui.Text(c, a.settingsNote).TextColor(colorTextDim).Wrap()
			}
			if a.settingsSection != "About" && a.settingsSection != "Diagnostics" {
				dirty := !sameSettings(a.settingsDraft, a.settings)
				for _, input := range a.dvrInputs {
					dirty = dirty || input.text != input.base
				}
				ui.Row(c).Gap(spaceSm).Padding(0, spaceSm).Children(func() {
					a.primaryButton(c, "settings-apply", a.tr("Apply", "应用"), 100, dirty || a.settingsSaveDirty, func() {
						a.applySettingsCommand()
					})
					a.secondaryButton(c, "settings-cancel", a.tr("Cancel", "取消"), 100, dirty, func() {
						a.cancelSettingsDraft()
					}).Border(1, colorLineSoft)
					a.secondaryButton(c, "settings-reset", a.tr("Restore defaults", "恢复默认"), 180, true, func() {
						a.resetSettingsDraft()
					}).Border(1, colorLineSoft)
					if dirty {
						ui.Text(c, a.tr("unsaved changes", "有未应用的更改")).FontSize(textMicro).TextColor(colorWarn)
					}
				})
			}
		})
	})
}

func (a *appState) settingsBoundary() string {
	switch {
	case !a.settingsTrusted:
		return a.tr("the original settings file is protected", "原设置文件受保护")
	case a.settingsPath == "":
		return a.tr("this start will not save", "本次启动不会保存")
	case a.settingsSaved.Load():
		return a.tr("saved to the settings file", "已保存到设置文件")
	default:
		return a.tr("changes save to the settings file", "更改会保存到设置文件")
	}
}

func (a *appState) settingsForm(c *ui.Context) {
	switch a.settingsSection {
	case "General":
		a.choiceRow(c, a.tr("Language", "语言"), "settings-language", &a.settingsDraft.Language, []choiceOption{
			{"auto", a.tr("System", "跟随系统")},
			{"zh", "中文"},
			{"en", "English"},
		})
		a.choiceRow(c, a.tr("Open on", "启动页"), "settings-start", &a.settingsDraft.StartPage, a.startPageChoices())
		a.settingsSlider(c, a.tr("Nudge step", "微调步长"), &a.settingsDraft.NudgeStep, 0.02, 1)
		a.checkboxRow(c, &a.settingsDraft.Workspace.On, a.tr("Reopen the window where I left it", "记住窗口位置与页面"), false, "")
		ui.Text(c, a.tr("Keys", "快捷键")).FontSize(textMicro).TextColor(colorDim).Padding(spaceSm, 0)
		a.shortcutLine(c, "Ctrl+S", a.tr("show or hide the selected source", "显示/隐藏选中来源"))
		a.shortcutLine(c, "Ctrl+H", a.tr("hear the selected source", "试听选中来源"))
		a.shortcutLine(c, "Ctrl+R", a.tr("retry the selected player", "重试选中来源的播放器"))
		a.shortcutLine(c, "Ctrl+1 … 3", a.tr("stage, diagnostics, settings", "舞台、诊断、设置"))
		a.shortcutLine(c, "F11 / Esc", a.tr("window full screen, back to editing", "窗口全屏、返回编辑"))
	case "Playback":
		a.settingsSlider(c, a.tr("Default volume for new sources", "新来源的默认音量"), &a.settingsDraft.DefaultVolume, 0, 1)
		a.settingsSlider(c, a.tr("Master volume", "总音量"), &a.settingsDraft.MasterVolume, 0, 1)
		a.checkboxRow(c, &a.settingsDraft.MuteUnaligned, a.tr("Keep an unplaced source silent until it is allowed", "共同时间轴未确定的来源先静音"), false, "")
	case "Sources":
		a.checkboxRow(c, &a.settingsDraft.SourceMemory.On, a.tr("Reuse the level and mute I set for a source", "来源再次出现时沿用音量和静音"), false, "")
		a.checkboxRow(c, &a.settingsDraft.SourceMemory.Remember, a.tr("Remember new sources' level and mute", "记住新来源的音量与静音"), !a.settingsDraft.SourceMemory.On,
			a.tr("memory is off, so nothing new is remembered", "记忆已关闭，不会记录新来源"))
		a.settingsHint(c, a.tr("only level and mute; never reopens or authorises a source", "只记住音量与静音；不会重新打开或授权来源"))
		entries := a.settingsDraft.SourceMemory.Entries
		if len(entries) == 0 {
			ui.Text(c, a.tr("no remembered address", "没有记住的地址")).FontSize(textMicro).TextColor(colorDim)
		} else {
			ui.Text(c, strconv.Itoa(len(entries))+a.tr(" remembered address(es), newest first", " 个地址已记住，最近的在前")).
				FontSize(textMicro).TextColor(colorDim)
			for i, entry := range entries {
				if i >= 4 {
					ui.Text(c, "… "+strconv.Itoa(len(entries)-4)+a.tr(" more", " 个")).FontSize(textMicro).TextColor(colorDim)
					break
				}
				muted := ""
				if entry.Muted {
					muted = a.tr(", muted", "，已静音")
				}
				ui.Text(c, fmt.Sprintf("%s  %.0f%%%s", identityDigest(entry.Address), entry.Volume*100, muted)).
					FontSize(textMicro).TextColor(colorTextDim)
			}
			if ui.Button(c.Key("settings-memory-clear"), a.tr("Forget every remembered address", "清除所有记住的地址")).Width(280).Clicked() {
				forgotten := a.settingsDraft.SourceMemory.Clear()
				a.draftCleared = true
				a.settingsNote = a.tr("forgot ", "已清除 ") + strconv.Itoa(forgotten) + a.tr(" remembered source(s); Apply writes the empty list", " 个记住的来源；应用后写入空列表")
			}
		}
	case "Appearance":
		ui.Text(c, a.tr("These appearance controls apply and save immediately. Resetting the settings draft does not change them.",
			"这些外观选项会立即生效并保存。重置设置草稿不会更改它们。")).
			FontSize(textMicro).TextColor(colorTextDim).Wrap()
		before := appearanceOf(a.settingsDraft)
		a.choiceRow(c, a.tr("Colour theme", "配色"), "settings-theme", &a.settingsDraft.Theme, a.themeChoices())
		a.choiceRow(c, a.tr("Text size", "字号"), "settings-scale", &a.settingsDraft.TextScale, a.textScaleChoices())
		a.choiceRow(c, a.tr("Font", "字体"), "settings-font", &a.settingsDraft.FontFamily, a.fontChoices())
		a.checkboxRow(c, &a.settingsDraft.Compact, a.tr("Tighter spacing", "更紧凑的间距"), false, "")
		a.checkboxRow(c, &a.settingsDraft.DockOpen, a.tr("Show the timeline under the stage", "在画布下方显示时间线"), false, "")
		if appearanceOf(a.settingsDraft) != before {
			a.applyAppearanceNow()
		}
		if ui.Button(c.Key("settings-appearance-reset"), a.tr("Reset appearance now", "立即恢复外观默认值")).Height(28).Clicked() {
			a.resetAppearanceNow()
		}
		ui.Text(c, a.tr("Console layout is saved with Apply.", "控制台布局会随“应用”保存。")).
			FontSize(textMicro).TextColor(colorTextDim).Wrap()
		a.choiceRow(c, a.tr("Console layout", "控制台布局"), "settings-console", &a.settingsDraft.ConsoleLayout, a.consoleLayoutChoices())
	case "DVR":
		ui.Text(c, a.tr("These limits apply to newly opened replay buffers.", "这些设置适用于新开的回放缓存。")).Wrap()
		values := a.settingsDraft.DVR.FieldValues()
		for i, field := range dvrFields {
			a.dvrStepper(c, field, &a.dvrInputs[i], values[i])
		}
		a.settingsHint(c, a.dvrLimitSummary(a.budget)+a.tr(" (from ", "（来自 ")+a.budgetSourceLabel()+a.tr(")", "）"))
		a.settingsHint(c, a.tr("Enter 0 for an unlimited cache or recording size.", "缓存或录制上限填 0 表示不限制。"))
	case "Diagnostics":
		ui.Text(c, strconv.Itoa(a.eventCount())+a.tr(" event(s) in the session, ", " 个事件，")+strconv.Itoa(len(a.items))+a.tr(" source(s)", " 个来源"))
	case "About":
		a.aboutPage(c)
	}
}

func (a *appState) choiceRow(c *ui.Context, label, key string, current *string, options []choiceOption) {
	ui.Column(c).Gap(spaceXs).WidthPercent(100).Children(func() {
		ui.Text(c, label).FontSize(textMicro).TextColor(colorDim)
		track := a.segmentTrack(c)
		track.AlignSelf(ui.Start).Children(func() {
			for _, option := range options {
				opt := option
				a.segmentedOption(c, key+"-"+opt.value, opt.label, *current == opt.value, false, func() {
					*current = opt.value
				})
			}
		})
	})
}

func (a *appState) themeChoices() []choiceOption {
	out := make([]choiceOption, 0, len(themePacks))
	for _, pack := range themePacks {
		out = append(out, choiceOption{pack.name, a.tr(pack.label, pack.labelZH)})
	}
	return out
}

func (a *appState) startPageChoices() []choiceOption {
	return []choiceOption{{"stage", a.tr("Stage", "舞台")}, {"sources", a.tr("Sources", "来源")}}
}

func (a *appState) textScaleChoices() []choiceOption {
	return []choiceOption{
		{"compact", a.tr("Compact", "紧凑")},
		{"standard", a.tr("Standard", "标准")},
		{"large", a.tr("Large", "大")},
	}
}

func (a *appState) consoleLayoutChoices() []choiceOption {
	return []choiceOption{
		{consolePanels, a.tr("Panels", "面板")},
		{consoleRows, a.tr("One row per source", "每源一行")},
	}
}

func (a *appState) fontChoices() []choiceOption {
	return []choiceOption{
		{"auto", a.tr("System", "跟随系统")},
		{"yahei", a.tr("YaHei (CJK)", "微软雅黑")},
		{"segoe", "Segoe UI"},
		{"inter", "Inter"},
		{"cascadia", a.tr("Cascadia Mono", "Cascadia 等宽")},
	}
}

func (a *appState) settingsRow(c *ui.Context, label string, control func()) {
	ui.Row(c).Gap(spaceSm).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Width(260).FontSize(textBody).TextColor(colorText)
		control()
	})
}

func (a *appState) dvrStepper(c *ui.Context, field dvrField, input *dvrDraftInput, fallback int64) {
	if input.text == input.base {
		input.base = field.format(fallback)
		input.text = input.base
	}
	name := a.tr(field.label, field.labelZH)
	unit := a.dvrFieldUnit(field)
	value, valid := field.parse(input.text)
	change := func(delta int64) {
		input.text = field.format(min(field.max, max(field.min, value+delta)))
	}
	step := field.format(field.step) + " " + unit
	ui.Column(c).Gap(spaceXs).WidthPercent(100).Children(func() {
		ui.Text(c, name).FontSize(textMicro).TextColor(colorDim)
		ui.Row(c).Gap(spaceSm).AlignItems(ui.Center).Children(func() {
			a.secondaryButton(c, field.key+"-less", "−", 36, valid && value > field.min,
				func() { change(-field.step) }).Tooltip("−" + step)
			c.Key(field.key + "-value")
			number := a.field(c, &input.text).Width(100).TextAlign(ui.End).
				FontSize(textBody).FontWeight(500).FontFeatures("tnum").TextColor(colorText).
				Description(name + " (" + unit + ")")
			if !valid {
				number.Border(1, colorBad)
			}
			ui.Text(c, unit).Width(34).FontSize(textMicro).TextColor(colorTextDim).SingleLine()
			a.secondaryButton(c, field.key+"-more", "+", 36, valid && value < field.max,
				func() { change(field.step) }).Tooltip("+" + step)
		})
	})
}

func (a *appState) dvrFieldUnit(field dvrField) string {
	if field.scale == 1 {
		return a.tr("s", "秒")
	}
	return "MiB"
}

func (a *appState) settingsSlider(c *ui.Context, label string, value *float64, lo, hi float64) {
	ui.Row(c).Gap(spaceSm).Padding(0, spaceSm).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(textBody).TextColor(colorText)
		ui.Box(c).Grow(1)
		ui.Text(c, fmt.Sprintf("%.2f", *value)).Width(64).FontSize(textSmall).
			FontWeight(500).TextColor(colorTextDim).TextAlign(ui.End).FontFeatures("tnum").SingleLine()
	})
	a.rangeSlider(c, "settings-"+label, value, lo, hi, 0)
}

func (a *appState) settingsHint(c *ui.Context, text string) {
	ui.Text(c, text).FontSize(textMicro).TextColor(colorDim).Wrap()
}

func (a *appState) checkboxRow(c *ui.Context, checked *bool, label string, disabled bool, tip string) ui.Element {
	row := ui.CheckboxBase(c, checked).Gap(spaceSm).AlignItems(ui.Center).FocusRing(false)
	if disabled {
		row = row.Disabled(true)
	}
	if tip != "" {
		row = row.Tooltip(tip)
	}
	fill, edge := colorPanel2, colorCheckEdge
	if disabled {
		fill, edge = colorPanel2, colorLine
	} else if row.Pressed() {
		fill, edge = colorAccentDown, colorAccentDown
	} else if *checked {
		fill, edge = colorAccent, colorAccent
	} else if row.Hovered() {
		fill, edge = colorHover, colorDim
	}
	ink := colorText
	if disabled {
		ink = colorDim
	}
	row.Children(func() {
		box := ui.Box(c).Width(18).Height(18).Radius(5).Shrink(0).
			Background(fill).Border(1, edge).Center()
		box.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if row.FocusVisible() {
				p.FocusRing(r, [4]float32{5, 5, 5, 5})
			}
		})
		box.Children(func() {
			if *checked {
				ui.Icon(c, lucide.Check()).Size(12, 12).TextColor(colorAccentText)
			}
		})
		ui.Text(c, label).FontSize(textBody).TextColor(ink)
	})
	return row
}

func (a *appState) shortcutLine(c *ui.Context, keys, what string) {
	ui.Row(c).Gap(12).WidthPercent(100).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Width(150).Gap(4).AlignItems(ui.Center).Children(func() {
			a.shortcutKeys(c, keys)
		})
		ui.Text(c, what).FontSize(textCaption).TextColor(colorTextDim)
	})
}

func (a *appState) shortcutKeys(c *ui.Context, keys string) {
	if parts := strings.Split(keys, " / "); len(parts) == 2 {
		a.keycap(c, parts[0])
		ui.Text(c, "/").FontSize(textMicro).TextColor(colorDim)
		a.keycap(c, parts[1])
		return
	}
	parts := strings.Split(keys, "+")
	for i, part := range parts {
		if i > 0 {
			ui.Text(c, "+").FontSize(textMicro).TextColor(colorDim)
		}
		a.keycap(c, strings.TrimSpace(part))
	}
}

func (a *appState) keycap(c *ui.Context, label string) {
	ui.Box(c).Height(22).MinWidth(22).Padding(0, 6).Radius(4).
		Background(colorPanel2).Border(1, colorLine).Center().Children(func() {
		ui.Text(c, label).FontSize(textMicro).FontWeight(500).TextColor(colorText).SingleLine()
	})
}

func (a *appState) eventCount() int {
	if a.session == nil {
		return 0
	}
	return len(a.session.Events())
}
