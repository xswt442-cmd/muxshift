package main

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
func (a *appState) settingsPage() {
	ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Start), s.Gap(spaceLg), s.Padding(spaceMd)).Children(func() {
		ui.Column().Style(s.Width(190), s.Gap(spaceXs), s.Padding(spaceSm)).Children(func() {
			a.overlineLabel(a.tr("settings", "设置"))
			for _, section := range settingsSections {
				name := section
				selected := name == a.settingsSection
				baseFill, ink := s.Transparent, colorTextDim
				if selected {
					baseFill, ink = colorSelected, colorSelectedText
				}
				row := ui.ButtonBase().Key("settings-tab-"+name).Style(
					s.Width(170), s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }),
					s.Padding(0, controlPadX), s.Gap(spaceSm), s.Radius(radiusMd), s.Justify(s.Start),
					s.Background(baseFill), s.TextColor(ink),
					s.Hover(s.Background(colorHover)),
					s.Pressed(s.Background(colorPressed)),
				)
				row.Children(func() {
					ui.Text(a.settingsSectionLabel(name)).Style(s.FontSize(textBody), s.FontWeight(500))
				})
				row.OnClick(func() {
					a.settingsSection = name
					a.settingsErr = ""
					a.settingsNote = ""
					if name == "About" && !a.updateSnapshot().checked {
						a.checkForUpdates()
					}
					a.invalidate()
				})
			}
			ui.Box().Style(s.Grow(1))
			if a.settingsPath == "" {
				ui.Text(a.settingsBoundary()).Style(s.FontSize(textMicro), s.TextColor(colorDim))
			}
		})
		ui.Column().Style(s.Grow(1), s.Gap(spaceSm), s.Padding(spaceXl), s.Radius(radiusLg), s.Background(colorPanel), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: shadowCard})).Children(func() {
			ui.Text(a.settingsSectionLabel(a.settingsSection)).Style(s.FontSize(textTitle), s.FontWeight(600))
			a.settingsForm()
			if a.settingsErr != "" {
				ui.Text(a.settingsErr).Style(s.TextColor(colorBad))
			}
			if a.settingsNote != "" {
				ui.Text(a.settingsNote).Style(s.TextColor(colorTextDim))
			}
			if a.settingsSection != "About" && a.settingsSection != "Diagnostics" {
				dirty := !sameSettings(a.settingsDraft, a.settings)
				for _, input := range a.dvrInputs {
					dirty = dirty || input.text != input.base
				}
				ui.Row().Style(s.Gap(spaceSm), s.Padding(0, spaceSm)).Children(func() {
					a.primaryButton("settings-apply", a.tr("Apply", "应用"), 100, dirty || a.settingsSaveDirty, func() {
						a.applySettingsCommand()
					})
					a.secondaryButton("settings-cancel", a.tr("Cancel", "取消"), 100, dirty, func() {
						a.cancelSettingsDraft()
					}).Style(s.BorderWidth(1), s.BorderColor(colorLineSoft))
					a.secondaryButton("settings-reset", a.tr("Restore defaults", "恢复默认"), 180, true, func() {
						a.resetSettingsDraft()
					}).Style(s.BorderWidth(1), s.BorderColor(colorLineSoft))
					if dirty {
						ui.Text(a.tr("unsaved changes", "有未应用的更改")).Style(s.FontSize(textMicro), s.TextColor(colorWarn))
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

func (a *appState) settingsForm() {
	switch a.settingsSection {
	case "General":
		a.choiceRow(a.tr("Language", "语言"), "settings-language", &a.settingsDraft.Language, []choiceOption{
			{"auto", a.tr("System", "跟随系统")},
			{"zh", "中文"},
			{"en", "English"},
		})
		a.choiceRow(a.tr("Open on", "启动页"), "settings-start", &a.settingsDraft.StartPage, a.startPageChoices())
		a.settingsSlider(a.tr("Nudge step", "微调步长"), &a.settingsDraft.NudgeStep, 0.02, 1)
		a.checkboxRow(&a.settingsDraft.Workspace.On, a.tr("Reopen the window where I left it", "记住窗口位置与页面"), false, "")
		ui.Text(a.tr("Keys", "快捷键")).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.Padding(spaceSm, 0))
		a.shortcutLine("Ctrl+S", a.tr("show or hide the selected source", "显示/隐藏选中来源"))
		a.shortcutLine("Ctrl+H", a.tr("hear the selected source", "试听选中来源"))
		a.shortcutLine("Ctrl+R", a.tr("retry the selected player", "重试选中来源的播放器"))
		a.shortcutLine("Ctrl+1 … 3", a.tr("stage, diagnostics, settings", "舞台、诊断、设置"))
		a.shortcutLine("F11 / Esc", a.tr("window full screen, back to editing", "窗口全屏、返回编辑"))
	case "Playback":
		a.settingsSlider(a.tr("Default volume for new sources", "新来源的默认音量"), &a.settingsDraft.DefaultVolume, 0, 1)
		a.settingsSlider(a.tr("Master volume", "总音量"), &a.settingsDraft.MasterVolume, 0, 1)
		a.checkboxRow(&a.settingsDraft.MuteUnaligned, a.tr("Keep an unplaced source silent until it is allowed", "共同时间轴未确定的来源先静音"), false, "")
	case "Sources":
		a.checkboxRow(&a.settingsDraft.SourceMemory.On, a.tr("Reuse the level and mute I set for a source", "来源再次出现时沿用音量和静音"), false, "")
		a.checkboxRow(&a.settingsDraft.SourceMemory.Remember, a.tr("Remember new sources' level and mute", "记住新来源的音量与静音"), !a.settingsDraft.SourceMemory.On,
			a.tr("memory is off, so nothing new is remembered", "记忆已关闭，不会记录新来源"))
		a.settingsHint(a.tr("only level and mute; never reopens or authorises a source", "只记住音量与静音；不会重新打开或授权来源"))
		entries := a.settingsDraft.SourceMemory.Entries
		if len(entries) == 0 {
			ui.Text(a.tr("no remembered address", "没有记住的地址")).Style(s.FontSize(textMicro), s.TextColor(colorDim))
		} else {
			ui.Text(strconv.Itoa(len(entries))+a.tr(" remembered address(es), newest first", " 个地址已记住，最近的在前")).
				Style(s.FontSize(textMicro), s.TextColor(colorDim))
			for i, entry := range entries {
				if i >= 4 {
					ui.Text("… "+strconv.Itoa(len(entries)-4)+a.tr(" more", " 个")).Style(s.FontSize(textMicro), s.TextColor(colorDim))
					break
				}
				muted := ""
				if entry.Muted {
					muted = a.tr(", muted", "，已静音")
				}
				ui.Textf("%s  %.0f%%%s", identityDigest(entry.Address), entry.Volume*100, muted).
					Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
			}
			ui.Button(a.tr("Forget every remembered address", "清除所有记住的地址")).Key("settings-memory-clear").Style(s.Width(280)).OnClick(func() {
				forgotten := a.settingsDraft.SourceMemory.Clear()
				a.draftCleared = true
				a.settingsNote = a.tr("forgot ", "已清除 ") + strconv.Itoa(forgotten) + a.tr(" remembered source(s); Apply writes the empty list", " 个记住的来源；应用后写入空列表")
			})
		}
	case "Appearance":
		ui.Text(a.tr("These appearance controls apply and save immediately. Resetting the settings draft does not change them.",
			"这些外观选项会立即生效并保存。重置设置草稿不会更改它们。")).
			Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
		before := appearanceOf(a.settingsDraft)
		a.choiceRow(a.tr("Colour theme", "配色"), "settings-theme", &a.settingsDraft.Theme, a.themeChoices())
		a.choiceRow(a.tr("Text size", "字号"), "settings-scale", &a.settingsDraft.TextScale, a.textScaleChoices())
		a.choiceRow(a.tr("Font", "字体"), "settings-font", &a.settingsDraft.FontFamily, a.fontChoices())
		a.checkboxRow(&a.settingsDraft.Compact, a.tr("Tighter spacing", "更紧凑的间距"), false, "")
		a.checkboxRow(&a.settingsDraft.DockOpen, a.tr("Show the timeline under the stage", "在画布下方显示时间线"), false, "")
		if appearanceOf(a.settingsDraft) != before {
			a.applyAppearanceNow()
		}
		ui.Button(a.tr("Reset appearance now", "立即恢复外观默认值")).Key("settings-appearance-reset").Style(s.Height(28)).OnClick(func() {
			a.resetAppearanceNow()
		})
		ui.Text(a.tr("Console layout is saved with Apply.", "控制台布局会随“应用”保存。")).
			Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
		a.choiceRow(a.tr("Console layout", "控制台布局"), "settings-console", &a.settingsDraft.ConsoleLayout, a.consoleLayoutChoices())
	case "DVR":
		ui.Text(a.tr("These limits apply to newly opened replay buffers.", "这些设置适用于新开的回放缓存。"))
		values := a.settingsDraft.DVR.FieldValues()
		for i, field := range dvrFields {
			a.dvrStepper(field, &a.dvrInputs[i], values[i])
		}
		a.settingsHint(a.dvrLimitSummary(a.budget) + a.tr(" (from ", "（来自 ") + a.budgetSourceLabel() + a.tr(")", "）"))
		a.settingsHint(a.tr("Enter 0 for an unlimited cache or recording size.", "缓存或录制上限填 0 表示不限制。"))
	case "Diagnostics":
		ui.Text(strconv.Itoa(a.eventCount()) + a.tr(" event(s) in the session, ", " 个事件，") + strconv.Itoa(len(a.items)) + a.tr(" source(s)", " 个来源"))
	case "About":
		a.aboutPage()
	}
}

func (a *appState) choiceRow(label, key string, current *string, options []choiceOption) {
	ui.Column().Style(s.Gap(spaceXs), s.Width(s.Percent(100))).Children(func() {
		ui.Text(label).Style(s.FontSize(textMicro), s.TextColor(colorDim))
		track := a.segmentTrack().Style(s.AlignSelf(s.Start))
		track.Children(func() {
			for _, option := range options {
				opt := option
				a.segmentedOption(key+"-"+opt.value, opt.label, *current == opt.value, false, func() {
					*current = opt.value
					a.invalidate()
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

func (a *appState) settingsRow(label string, control func()) {
	ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(s.Width(260), s.FontSize(textBody), s.TextColor(colorText))
		control()
	})
}

func (a *appState) dvrStepper(field dvrField, input *dvrDraftInput, fallback int64) {
	if input.text == input.base {
		input.base = field.format(fallback)
		input.text = input.base
	}
	name := a.tr(field.label, field.labelZH)
	unit := a.dvrFieldUnit(field)
	value, valid := field.parse(input.text)
	textSig := ui.NewSignal(input.text)
	change := func(delta int64) {
		input.text = field.format(min(field.max, max(field.min, value+delta)))
		textSig.Set(input.text)
		a.invalidate()
	}
	step := field.format(field.step) + " " + unit
	ui.Column().Style(s.Gap(spaceXs), s.Width(s.Percent(100))).Children(func() {
		ui.Text(name).Style(s.FontSize(textMicro), s.TextColor(colorDim))
		ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
			a.secondaryButton(field.key+"-less", "−", 36, valid && value > field.min,
				func() { change(-field.step) }).Tooltip("−" + step)
			styleAttrs := []s.Attr{s.Width(100), s.TextAlign(s.End), s.FontSize(textBody), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(colorText)}
			if !valid {
				styleAttrs = append(styleAttrs, s.BorderWidth(1), s.BorderColor(colorBad))
			}
			a.field(textSig).
				Key(field.key + "-value").
				Style(a.fieldStyle(styleAttrs...)...).
				Description(name + " (" + unit + ")").
				OnChange(func() { input.text = textSig.Peek() })
			ui.Text(unit).Style(s.Width(34), s.FontSize(textMicro), s.TextColor(colorTextDim), s.SingleLine(true))
			a.secondaryButton(field.key+"-more", "+", 36, valid && value < field.max,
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

func (a *appState) settingsSlider(label string, value *float64, lo, hi float64) {
	sig := ui.NewSignal(*value)
	ui.Row().Style(s.Gap(spaceSm), s.Padding(0, spaceSm), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(s.FontSize(textBody), s.TextColor(colorText))
		ui.Box().Style(s.Grow(1))
		ui.Text(func() string { return fmt.Sprintf("%.2f", sig.Get()) }).Style(s.Width(64), s.FontSize(textSmall), s.FontWeight(500), s.TextColor(colorTextDim), s.TextAlign(s.End), s.FontFeatures("tnum"), s.SingleLine(true))
	})
	a.rangeSlider("settings-"+label, sig, lo, hi, 0, func(v float64) {
		*value = v
	})
}

func (a *appState) settingsHint(text string) {
	ui.Text(text).Style(s.FontSize(textMicro), s.TextColor(colorDim))
}

func (a *appState) checkboxRow(checked *bool, label string, disabled bool, tip string) ui.Element {
	sig := ui.NewSignal(*checked)
	ui.Effect(func() {
		*checked = sig.Get()
	})
	row := ui.CheckboxBase(sig).Style(s.Gap(spaceSm), s.Align(s.Center)).FocusRing(false)
	if disabled {
		row = row.Disabled(true)
	}
	if tip != "" {
		row = row.Tooltip(tip)
	}
	ink := colorText
	if disabled {
		ink = colorDim
	}
	row.Children(func() {
		box := ui.Box().Style(s.Dynamic(func() s.Attr {
			fill, edge := colorPanel2, colorCheckEdge
			if disabled {
				fill, edge = colorPanel2, colorLine
			} else if sig.Get() {
				fill, edge = colorAccent, colorAccent
			}
			return s.Of(s.Width(18), s.Height(18), s.Radius(5), s.NoShrink(true), s.Background(fill), s.BorderWidth(1), s.BorderColor(edge), s.Align(s.Center), s.Justify(s.Center))
		}))
		box.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if row.FocusVisible() {
				p.FocusRing(r, 5)
			}
		})
		box.Children(func() {
			ui.Show(func() bool { return sig.Get() }, func() {
				ui.Icon(iconCheck()).Style(s.Width(12), s.Height(12), s.TextColor(colorAccentText))
			})
		})
		ui.Text(label).Style(s.FontSize(textBody), s.TextColor(ink))
	})
	return row
}

func (a *appState) shortcutLine(keys, what string) {
	ui.Row().Style(s.Gap(12), s.Width(s.Percent(100)), s.Align(s.Center)).Children(func() {
		ui.Row().Style(s.Width(150), s.Gap(4), s.Align(s.Center)).Children(func() {
			a.shortcutKeys(keys)
		})
		ui.Text(what).Style(s.FontSize(textCaption), s.TextColor(colorTextDim))
	})
}

func (a *appState) shortcutKeys(keys string) {
	if parts := strings.Split(keys, " / "); len(parts) == 2 {
		a.keycap(parts[0])
		ui.Text("/").Style(s.FontSize(textMicro), s.TextColor(colorDim))
		a.keycap(parts[1])
		return
	}
	parts := strings.Split(keys, "+")
	for i, part := range parts {
		if i > 0 {
			ui.Text("+").Style(s.FontSize(textMicro), s.TextColor(colorDim))
		}
		a.keycap(strings.TrimSpace(part))
	}
}

func (a *appState) keycap(label string) {
	ui.Box().Style(s.Height(22), s.MinWidth(22), s.Padding(0, 6), s.Radius(4), s.Background(colorPanel2), s.BorderWidth(1), s.BorderColor(colorLine), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(label).Style(s.FontSize(textMicro), s.FontWeight(500), s.TextColor(colorText), s.SingleLine(true))
	})
}

func (a *appState) eventCount() int {
	if a.session == nil {
		return 0
	}
	return len(a.session.Events())
}
