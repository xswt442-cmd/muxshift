package main

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// propertiesTabs are the three things a source has: a picture, a sound and a
// place on the timeline.
func (a *appState) propertiesTabs() {
	labels := [3]string{a.tr("Picture", "画面"), a.tr("Sound", "音频"), a.tr("Time", "时间")}
	track := a.segmentTrack().Style(s.Width(s.Percent(100)))
	track.Children(func() {
		ui.Dynamic(func() {
			a.uiRev.Get()
			for i, label := range labels {
				idx := i
				a.segmentedOption("props-tab-"+itoa(idx), label, a.propsTab == idx, true, func() {
					a.propsTab = idx
					a.invalidate()
				})
			}
		})
	})
}

// propertiesBody switches on the tab. Without a selection it shows the session
// summary, which is the honest answer to "what is this window doing".
func (a *appState) propertiesBody() {
	it, index, ok := a.selectedSource()
	if !ok {
		a.sessionSummary()
		return
	}
	switch a.propsTab {
	case 0:
		a.pictureTab(it)
	case 1:
		a.soundTab(it, index)
	case 2:
		a.timeTab(it, index)
	}
}

// sessionSummary answers "what is this window doing" when nothing is selected.
func (a *appState) sessionSummary() {
	ui.Text(a.tr("No source selected", "未选中来源")).Style(s.FontSize(textBody), s.TextColor(colorText))
	ui.Text(a.tr("Pick one in the list on the left to see its picture, sound and timing.",
		"在左侧列表选一个来源，查看它的画面、音频与时间。")).
		Style(s.FontSize(textCaption), s.TextColor(colorDim))
	snap := a.snapshot()
	a.detailRow(a.tr("Scene", "场景"), a.sceneLabelText())
	a.detailRow(a.tr("Event", "时间轴"), formatEvent(snap.Event))
	a.detailRow(a.tr("Playing", "播放"), boolLine(snap.Playing, a))
	a.detailRow(a.tr("Sources", "来源"), itoa(len(a.items)))
	a.detailRow(a.tr("Picture", "画面"), itoa(len(snap.Picture)))
	a.detailRow(a.tr("Sound", "声音"), itoa(len(snap.Sound)))
	if a.syncNote != "" {
		ui.Text(a.syncNote).Style(s.FontSize(textMicro), s.TextColor(colorWarn))
	}
}

// pictureTab is the source's place on the stage: the box fields, the layer and
// the placement buttons.
func (a *appState) pictureTab(it *item) {
	if _, on := a.stageBoxOf(it); !on {
		ui.Text(a.tr("This source is not on the stage.", "此来源不在舞台上。")).
			Style(s.FontSize(textCaption), s.TextColor(colorDim))
		ui.Button(a.tr("Show picture", "放上舞台")).Key("pic-show").Style(s.Height(30)).OnClick(func() {
			a.selectVideo(it)
		})
		return
	}
	a.editControls(it)
}

// soundTab is the per-source audio: level, mute, what the scene allows, and the
// nudge buttons that move the source against the shared clock.
func (a *appState) soundTab(it *item, index int) {
	a.detailRow(a.tr("State", "状态"), a.soundState(a.entryOf(it)))
	ui.Row().Style(s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
		ui.Text(a.tr("Level", "音量")).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.Width(52))
		level := a.mixerLevel(it)
		if it.audio != "" {
			levelSig := ui.NewSignal(level)
			a.rangeSlider("snd-vol", levelSig, 0, 1, 160, func(v float64) {
				a.runCommand(command{Kind: commandVolume, Source: itemKey(it), Volume: v})
			})
		}
		ui.Textf("%.2f", level).Style(s.Width(40), s.FontSize(textSmall), s.TextColor(colorText), s.FontFeatures("tnum"))
	})
	ui.Row().Style(s.Wrap(true), s.Gap(spaceXs)).Children(func() {
		ui.Button(a.muteLabel(it)).Key("snd-mute").Style(s.Height(26)).Disabled(it.audio == "").OnClick(func() {
			a.runCommand(command{Kind: commandMute, Source: itemKey(it)})
		})
		if it.audio != "" {
			ui.Button(a.shortAllowLabel(it)).Key("snd-allow").Style(s.Height(26)).OnClick(func() {
				a.runCommand(command{Kind: commandAllow, Source: it.source.ID})
			})
		}
		if it.openErr != nil {
			ui.Button(a.tr("Retry", "重试")).Key("snd-retry").Style(s.Height(26)).OnClick(func() {
				a.runCommand(command{Kind: commandRetry, Source: itemKey(it)})
			})
		}
		ui.Button(a.tr("Remove", "移除")).Key("snd-remove").Style(s.Height(26)).OnClick(func() {
			a.unlinkStageMember(it)
		})
	})
	a.detailRow(a.tr("Align", "对齐"), a.alignedState(a.entryOf(it)))
	if it.source.ID == "" {
		return
	}
	ui.Row().Style(s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
		ui.Text(a.tr("Offset", "偏移")).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.Width(52))
		a.offsetStepper("snd-step", a.entryOf(it).Offset, a.settingsNudge(1),
			func(delta time.Duration) {
				a.report(a.runCommand(command{Kind: commandNudge, Source: it.source.ID, Delta: delta}))
			})
		if offset := a.entryOf(it).Offset; offset != 0 {
			a.iconButton("snd-reset", iconRotateCcw(),
				a.tr("set this offset back to zero", "把这一路的偏移复位"), false, func() {
					a.report(a.runCommand(command{Kind: commandNudge, Source: it.source.ID, Delta: -offset}))
				})
		}
	})
	if it.audio != "" && a.hasCommonClock(it) {
		ui.Button(a.tr("Try to align", "尝试对齐")).Key("snd-try-align").Style(s.Height(26)).OnClick(func() {
			if ref := a.syncReference(); ref != nil && ref != it {
				a.probeAsync(a.indexOf(ref), index)
			}
		})
	}
}

// timeTab is the source's own clock and the replay seek.
func (a *appState) timeTab(it *item, index int) {
	a.detailRow(a.tr("Position", "位置"), a.positionLine(it))
	a.detailRow(a.tr("Duration", "时长"), a.durationLine(it))
	if it.openErr != nil {
		ui.Text(it.openErr.Error()).Style(s.FontSize(textMicro), s.TextColor(colorBad))
	}
	a.inspectorSeek()
	a.inspectorAccount()
	a.inspectorAlign()
}

// mixerChannel is one strip in the mixer: name, mute, level.
func (a *appState) mixerChannel(it *item) {
	ui.Column().Style(s.Width(s.Percent(100)), s.Padding(spaceXs, spaceSm), s.Radius(radiusMd), s.Gap(spaceXs), s.Background(colorRow), s.BorderWidth(1), s.BorderColor(colorRowEdge)).Children(func() {
		ui.Row().Style(s.Width(s.Percent(100)), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(colorSound))
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(sourceDisplayName(it)).Style(s.FontSize(textSmall), s.FontWeight(400), s.TextColor(colorText), s.SingleLine(true))
				ui.Text(a.mixerChannelRouteLabel(it)).Style(s.FontSize(textMicro), s.TextColor(colorTextDim), s.SingleLine(true)).Tooltip(a.localizedMixerLine(it))
			})
			if it.audio == "" {
				return
			}
			a.mixerActions(it, "mix")
		})
		if it.audio == "" {
			return
		}
		a.mixerLevelControl(it, "mix-vol-", 118, 42)
		if level, routed := a.sceneLevel(it); routed && level.Muted {
			ui.Button(a.tr("Clear scene mute", "取消场景静音")).Key("mix-clear-scene-mute-" + string(itemKey(it))).Style(s.Height(26)).OnClick(func() {
				if err := a.clearSceneMute(it); err != nil {
					a.lastErr = safeOpenError(err)
					a.invalidate()
				}
			})
		}
	})
}

func (a *appState) mixerActions(it *item, keyPrefix string) {
	if it == nil || it.audio == "" {
		return
	}
	muted := a.sourceMuted(it)
	icon, tint := iconVolume2(), colorTextDim
	if muted {
		icon, tint = iconVolumeX(), colorDim
	}
	a.quietIconButton(keyPrefix+"-mute-"+string(it.source.ID), icon,
		a.muteLabel(it), tint, func() {
			a.report(a.runCommand(command{Kind: commandMute, Source: it.source.ID}))
		})
	soloTint := colorTextDim
	soloTip := a.tr("Solo", "独听")
	if a.solo != "" && a.solo == it.source.ID {
		soloTint = colorAccent
		soloTip = a.tr("Stop solo", "取消独听")
	}
	routed := a.routed(it)
	if !routed {
		soloTip = a.tr("Add this source to the mix before soloing", "接入混音后才能独听")
	}
	solo := ui.ButtonBase().Key(keyPrefix+"-solo-"+string(it.source.ID)).
		Style(
			s.Width(28), s.Height(28), s.Radius(radiusMd), s.Padding(0),
			s.Background(s.Transparent), s.TextColor(soloTint),
			s.Hover(s.Background(colorHover)),
			s.Pressed(s.Background(colorPressed)),
		).Tooltip(soloTip)
	if !routed {
		solo = solo.Disabled(true)
	}
	solo.Children(func() { ui.Icon(iconHeadphones()).Style(s.Width(16), s.Height(16)) })
	solo.OnClick(func() {
		a.report(a.runCommand(command{Kind: commandSolo, Source: it.source.ID}))
	})
	a.quietIconButton(keyPrefix+"-route-"+string(it.source.ID), iconListMusic(),
		a.tr("Use only this source for stage audio", "舞台只保留这路声音"),
		colorTextDim, func() {
			a.report(a.runCommand(command{Kind: commandHear, Source: it.source.ID}))
		})
}

func (a *appState) mixerLevel(it *item) float64 {
	if level, ok := a.sceneLevel(it); ok {
		return level.Volume
	}
	return it.volume
}

func (a *appState) mixerLevelControl(it *item, keyPrefix string, width, readoutWidth float32) {
	if it == nil || it.audio == "" {
		return
	}
	level := a.mixerLevel(it)
	ui.Row().Style(s.Width(s.Percent(100)), s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Grow(1))
		a.volumeSlider(keyPrefix+string(it.source.ID), &level, width, func(v float64) {
			a.report(a.runCommand(command{Kind: commandVolume, Source: it.source.ID, Volume: v}))
		})
		a.numericReadout(fmt.Sprintf("%.0f%%", level*100), readoutWidth)
	})
}

func (a *appState) mixerChannelRouteLabel(it *item) string {
	label := a.audioRouteLabel(it)
	if solo := a.mixerChannelSoloLabel(it); solo != "" {
		label += " · " + solo
	}
	if reasons := a.silences(it); len(reasons) > 0 && reasons[0] != "not in the scene" {
		label += " · " + a.shortMixerReason(reasons[0])
	}
	return label
}

func (a *appState) shortMixerReason(reason string) string {
	switch reason {
	case "its player did not open":
		return a.tr("Could not open media", "媒体打开失败")
	case "muted":
		return a.tr("source muted", "本路静音")
	case "the scene's own mute":
		return a.tr("scene muted", "场景静音")
	case "master mute":
		return a.tr("master muted", "总静音")
	case "another source is soloed":
		return a.tr("another source soloed", "另一来源独听")
	case "the unaligned protection":
		return a.tr("unaligned", "尚未对齐")
	case "volume is zero":
		return a.tr("zero volume", "音量为零")
	default:
		return a.localizedSilenceReason(reason)
	}
}

func (a *appState) mixerChannelSoloLabel(it *item) string {
	if it != nil && a.solo != "" && a.solo == it.source.ID {
		return a.tr("Solo active", "独听中")
	}
	return ""
}

// drawer is the properties column of a narrow window: it opens over the picture
// from the right and closes with its own button.
func (a *appState) drawer(height float32) {
	ui.Column().Style(
		s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Width(drawerWidth),
		s.Left(s.Percent(100)), s.TranslatePercent(-100, 0),
		s.ZIndex(30), s.Background(colorPanel), s.BorderWidth(1), s.BorderColor(colorLine),
	).Children(func() {
		ui.Row().Style(s.Padding(spaceSm, spaceMd), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
			ui.Text(a.tr("Properties", "属性")).Style(s.FontSize(textMicro), s.TextColor(colorDim))
			ui.Box().Style(s.Grow(1))
			ui.Button(a.tr("Close", "关闭")).Key("drawer-close").Style(s.Height(24), s.Padding(0, spaceSm)).OnClick(func() {
				a.drawerOpen = false
				a.invalidate()
			})
		})
			a.propertiesTabs()
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Percent(100))).Children(func() {
				ui.Column().Style(s.Width(s.Percent(100)), s.Padding(0, spaceMd), s.Gap(spaceSm)).Children(func() {
					a.propertiesBody()
				})
			})
		})
}

// sourceCard is the Sources page's row: the whole width, the file, its state and
// the actions that do not belong in the scene list.
// pill is a small label in a source card. The fill is the colour at a low alpha
// and the text is the colour itself, so the pair keeps its contrast in every
// theme pack.
func pill(label string, tint s.Color, strong bool) {
	background := colorPanel2
	if strong {
		background = colorAccentSoft
	}
	ui.Box().Style(s.Padding(2, 6), s.Radius(4), s.Background(background)).Children(func() {
		ui.Text(label).Style(s.FontSize(textMicro), s.TextColor(tint), s.SingleLine(true))
	})
}

// detailRow is one label/value line in the properties column.
func (a *appState) detailRow(label, value string) {
	ui.Row().Style(s.Width(s.Percent(100)), s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(s.Width(76), s.FontSize(textMicro), s.TextColor(colorDim))
		ui.Text(value).Style(s.FontSize(textSmall), s.TextColor(colorText), s.FontFeatures("tnum"), s.SingleLine(true), s.Grow(1))
	})
}

// boolLine spells a boolean for a detail row.
func boolLine(v bool, a *appState) string {
	if v {
		return a.tr("yes", "是")
	}
	return a.tr("no", "否")
}
