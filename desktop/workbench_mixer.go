package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// propertiesTabs are the three things a source has: a picture, a sound and a
// place on the timeline.
func (a *appState) propertiesTabs(c *ui.Context) {
	labels := [3]string{a.tr("Picture", "画面"), a.tr("Sound", "音频"), a.tr("Time", "时间")}
	track := a.segmentTrack(c)
	track.WidthPercent(100).Children(func() {
		for i, label := range labels {
			idx := i
			a.segmentedOption(c, "props-tab-"+itoa(idx), label, a.propsTab == idx, true, func() {
				a.propsTab = idx
			})
		}
	})
}

// propertiesBody switches on the tab. Without a selection it shows the session
// summary, which is the honest answer to "what is this window doing".
func (a *appState) propertiesBody(c *ui.Context) {
	it, index, ok := a.selectedSource()
	if !ok {
		a.sessionSummary(c)
		return
	}
	switch a.propsTab {
	case 0:
		a.pictureTab(c, it)
	case 1:
		a.soundTab(c, it, index)
	case 2:
		a.timeTab(c, it, index)
	}
}

// sessionSummary answers "what is this window doing" when nothing is selected.
func (a *appState) sessionSummary(c *ui.Context) {
	ui.Text(c, a.tr("No source selected", "未选中来源")).FontSize(textBody).TextColor(colorText)
	ui.Text(c, a.tr("Pick one in the list on the left to see its picture, sound and timing.",
		"在左侧列表选一个来源，查看它的画面、音频与时间。")).
		FontSize(textCaption).TextColor(colorDim).Wrap()
	snap := a.snapshot()
	a.detailRow(c, a.tr("Scene", "场景"), a.sceneLabelText())
	a.detailRow(c, a.tr("Event", "时间轴"), formatEvent(snap.Event))
	a.detailRow(c, a.tr("Playing", "播放"), boolLine(snap.Playing, a))
	a.detailRow(c, a.tr("Sources", "来源"), itoa(len(a.items)))
	a.detailRow(c, a.tr("Picture", "画面"), itoa(len(snap.Picture)))
	a.detailRow(c, a.tr("Sound", "声音"), itoa(len(snap.Sound)))
	if a.syncNote != "" {
		ui.Text(c, a.syncNote).FontSize(textMicro).TextColor(colorWarn).Wrap()
	}
}

// pictureTab is the source's place on the stage: the box fields, the layer and
// the placement buttons.
func (a *appState) pictureTab(c *ui.Context, it *item) {
	if _, on := a.stageBoxOf(it); !on {
		ui.Text(c, a.tr("This source is not on the stage.", "此来源不在舞台上。")).
			FontSize(textCaption).TextColor(colorDim).Wrap()
		if ui.Button(c.Key("pic-show"), a.tr("Show picture", "放上舞台")).Height(30).Clicked() {
			a.selectVideo(it)
		}
		return
	}
	a.editControls(c, it)
}

// soundTab is the per-source audio: level, mute, what the scene allows, and the
// nudge buttons that move the source against the shared clock.
func (a *appState) soundTab(c *ui.Context, it *item, index int) {
	a.detailRow(c, a.tr("State", "状态"), a.soundState(a.entryOf(it)))
	ui.Row(c).Gap(spaceXs).AlignItems(ui.Center).Children(func() {
		ui.Text(c, a.tr("Level", "音量")).FontSize(textMicro).TextColor(colorDim).Width(52)
		level := a.mixerLevel(it)
		if it.audio != "" && a.rangeSlider(c, "snd-vol", &level, 0, 1, 160) {
			a.runCommand(command{Kind: commandVolume, Source: itemKey(it), Volume: level})
		}
		ui.Text(c, fmt.Sprintf("%.2f", level)).Width(40).FontSize(textSmall).
			TextColor(colorText).FontFeatures("tnum")
	})
	ui.Row(c).Wrap().Gap(spaceXs).Children(func() {
		if ui.Button(c.Key("snd-mute"), a.muteLabel(it)).Height(26).Disabled(it.audio == "").Clicked() {
			a.runCommand(command{Kind: commandMute, Source: itemKey(it)})
		}
		if it.audio != "" {
			if ui.Button(c.Key("snd-allow"), a.shortAllowLabel(it)).Height(26).Clicked() {
				a.runCommand(command{Kind: commandAllow, Source: it.source.ID})
			}
		}
		if it.openErr != nil {
			if ui.Button(c.Key("snd-retry"), a.tr("Retry", "重试")).Height(26).Clicked() {
				a.runCommand(command{Kind: commandRetry, Source: itemKey(it)})
			}
		}
		if ui.Button(c.Key("snd-remove"), a.tr("Remove", "移除")).Height(26).Clicked() {
			a.unlinkStageMember(it)
		}
	})
	a.detailRow(c, a.tr("Align", "对齐"), a.alignedState(a.entryOf(it)))
	if it.source.ID == "" {
		return
	}
	ui.Row(c).Gap(spaceXs).AlignItems(ui.Center).Children(func() {
		ui.Text(c, a.tr("Offset", "偏移")).FontSize(textMicro).TextColor(colorDim).Width(52)
		a.offsetStepper(c, "snd-step", a.entryOf(it).Offset, a.settingsNudge(1),
			func(delta time.Duration) {
				a.report(a.runCommand(command{Kind: commandNudge, Source: it.source.ID, Delta: delta}))
			})
		if offset := a.entryOf(it).Offset; offset != 0 {
			a.iconButton(c, "snd-reset", lucide.RotateCcw(),
				a.tr("set this offset back to zero", "把这一路的偏移复位"), false, func() {
					a.report(a.runCommand(command{Kind: commandNudge, Source: it.source.ID, Delta: -offset}))
				})
		}
	})
	if it.audio != "" && a.hasCommonClock(it) {
		if ui.Button(c.Key("snd-try-align"), a.tr("Try to align", "尝试对齐")).Height(26).Clicked() {
			if ref := a.syncReference(); ref != nil && ref != it {
				a.probeAsync(a.indexOf(ref), index)
			}
		}
	}
}

// timeTab is the source's own clock and the replay seek.
func (a *appState) timeTab(c *ui.Context, it *item, index int) {
	a.detailRow(c, a.tr("Position", "位置"), a.positionLine(it))
	a.detailRow(c, a.tr("Duration", "时长"), a.durationLine(it))
	if it.openErr != nil {
		ui.Text(c, it.openErr.Error()).FontSize(textMicro).TextColor(colorBad).Wrap()
	}
	a.inspectorSeek(c)
	a.inspectorAccount(c)
	a.inspectorAlign(c)
}

// mixerChannel is one strip in the mixer: name, mute, level.
func (a *appState) mixerChannel(c *ui.Context, it *item) {
	ui.Column(c).WidthPercent(100).Padding(spaceXs, spaceSm).Radius(radiusMd).
		Gap(spaceXs).Background(colorRow).Border(1, colorRowEdge).Children(func() {
		ui.Row(c).WidthPercent(100).Gap(spaceXs).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(6).Height(6).Radius(3).Background(colorSound)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, sourceDisplayName(it)).FontSize(textSmall).FontWeight(400).
					TextColor(colorText).SingleLine()
				ui.Text(c, a.mixerChannelRouteLabel(it)).FontSize(textMicro).TextColor(colorTextDim).
					SingleLine().Tooltip(a.localizedMixerLine(it))
			})
			if it.audio == "" {
				return
			}
			a.mixerActions(c, it, "mix")
		})
		if it.audio == "" {
			return
		}
		a.mixerLevelControl(c, it, "mix-vol-", 118, 42)
		if level, routed := a.sceneLevel(it); routed && level.Muted {
			if ui.Button(c.Key("mix-clear-scene-mute-"+string(itemKey(it))), a.tr("Clear scene mute", "取消场景静音")).Height(26).Clicked() {
				if err := a.clearSceneMute(it); err != nil {
					a.lastErr = safeOpenError(err)
					a.invalidate()
				}
			}
		}
	})
}

func (a *appState) mixerActions(c *ui.Context, it *item, keyPrefix string) {
	if it == nil || it.audio == "" {
		return
	}
	muted := a.sourceMuted(it)
	icon, tint := lucide.Volume2(), colorTextDim
	if muted {
		icon, tint = lucide.VolumeX(), colorDim
	}
	a.quietIconButton(c, keyPrefix+"-mute-"+string(it.source.ID), icon,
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
	solo := ui.ButtonBase(c.Key(keyPrefix + "-solo-" + string(it.source.ID))).
		Width(28).Height(28).Radius(radiusMd).Padding(0).Tooltip(soloTip)
	if !routed {
		solo = solo.Disabled(true)
	}
	solo = solo.Background(stateFill(solo.Hovered(), solo.Pressed(), false)).TextColor(soloTint)
	solo.Children(func() { ui.Icon(c, lucide.Headphones()).Size(16, 16) })
	if solo.Clicked() {
		a.report(a.runCommand(command{Kind: commandSolo, Source: it.source.ID}))
	}
	a.quietIconButton(c, keyPrefix+"-route-"+string(it.source.ID), lucide.ListMusic(),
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

func (a *appState) mixerLevelControl(c *ui.Context, it *item, keyPrefix string, width, readoutWidth float32) {
	if it == nil || it.audio == "" {
		return
	}
	level := a.mixerLevel(it)
	ui.Row(c).WidthPercent(100).Gap(spaceSm).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Grow(1)
		if a.volumeSlider(c, keyPrefix+string(it.source.ID), &level, width) {
			a.report(a.runCommand(command{Kind: commandVolume, Source: it.source.ID, Volume: level}))
		}
		a.numericReadout(c, fmt.Sprintf("%.0f%%", level*100), readoutWidth)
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
func (a *appState) drawer(c *ui.Context, height float32) {
	ui.Column(c).Absolute().Top(0).Bottom(0).Width(drawerWidth).
		LeftPercent(100).TranslatePercent(-100, 0).ZIndex(30).
		Background(colorPanel).Border(1, colorLine).Children(func() {
		ui.Row(c).Padding(spaceSm, spaceMd).Gap(spaceXs).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.tr("Properties", "属性")).FontSize(textMicro).TextColor(colorDim)
			ui.Box(c).Grow(1)
			if ui.Button(c.Key("drawer-close"), a.tr("Close", "关闭")).Height(24).Padding(0, spaceSm).Clicked() {
				a.drawerOpen = false
			}
		})
		a.propertiesTabs(c)
		ui.Scroll(c).Grow(1).WidthPercent(100).Children(func() {
			ui.Column(c).WidthPercent(100).Padding(0, spaceMd).Gap(spaceSm).Children(func() {
				a.propertiesBody(c)
			})
		})
	})
}

// sourceCard is the Sources page's row: the whole width, the file, its state and
// the actions that do not belong in the scene list.
// pill is a small label in a source card. The fill is the colour at a low alpha
// and the text is the colour itself, so the pair keeps its contrast in every
// theme pack.
func pill(c *ui.Context, label string, tint ui.Color, strong bool) {
	background := colorPanel2
	if strong {
		background = colorAccentSoft
	}
	ui.Box(c).Padding(2, 6).Radius(4).Background(background).Children(func() {
		ui.Text(c, label).FontSize(textMicro).TextColor(tint).SingleLine()
	})
}

// detailRow is one label/value line in the properties column.
func (a *appState) detailRow(c *ui.Context, label, value string) {
	ui.Row(c).WidthPercent(100).Gap(spaceSm).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Width(76).FontSize(textMicro).TextColor(colorDim)
		ui.Text(c, value).FontSize(textSmall).TextColor(colorText).FontFeatures("tnum").SingleLine().Grow(1)
	})
}

// boolLine spells a boolean for a detail row.
func boolLine(v bool, a *appState) string {
	if v {
		return a.tr("yes", "是")
	}
	return a.tr("no", "否")
}
