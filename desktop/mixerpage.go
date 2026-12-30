// The mixer page is the listening overlay's face: one row per source showing
// what the scene says about it, and the three things the overlay adds on top of
// that (a mute of its own, a master mute, and one solo). Nothing here shapes
// sound: there is no shared PCM bus in this build, so the page says what is
// unavailable instead of offering it.
package main

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// mixerPage draws the overlay. Every button goes through the same command entry
// as the rest of the window, so what the page shows and what the log records are
// the same action.
func (a *appState) mixerPage() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Gap(spaceSm), s.Padding(spaceMd)).Children(func() {
		ui.Column().Style(s.Width(s.Percent(100)), s.Padding(spaceSm, spaceMd), s.Gap(spaceXs), s.Radius(radiusCard), s.Background(colorPanel), s.BorderWidth(1), s.BorderColor(colorLineSoft)).
			Children(func() {
				ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
					ui.Text(a.tr("Output", "输出")).Style(s.Width(70), s.FontSize(textSmall), s.TextColor(colorTextDim))
					ui.Text(a.tr("system default", "系统默认设备")).
						Style(s.FontSize(textSmall), s.SingleLine(true), s.TextColor(colorTextDim))
				})
				ui.Text(a.overlayLine()).Style(s.FontSize(textSmall), s.TextColor(colorText))

				ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
					label := a.tr("Mute all", "全部静音")
					if a.masterMute {
						label = a.tr("Unmute all", "取消全部静音")
					}
					a.mixerAction("mixer-master", label, 150, 30, a.masterMute,
						s.RGBA(228, 182, 109, 0.14), colorWarn, func() {
							a.report(a.runCommand(command{Kind: commandMasterMute}))
						})
					ui.Text(a.masterNote()).Style(s.FontSize(textSmall), s.TextColor(colorTextDim))
				})
			})

		ui.ScrollView().Style(s.Grow(1), s.Width(s.Percent(100))).Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Gap(spaceSm)).Children(func() {
				for i, it := range a.items {
					a.mixerRow(i, it)
				}
				if len(a.items) == 0 {
					ui.Text(a.tr("No sources are open.", "还没有打开的来源。")).
						Style(s.FontSize(textSmall), s.TextColor(colorTextDim))
				}
			})
		})

		ui.Text(a.tr("Each source plays through its own player into the system default device.",
			"每个来源用自己的播放器输出到系统默认设备。")).
			Style(s.FontSize(textMicro), s.TextColor(colorDim))
	})
}

// mixerAction is the overlay's one button shape: quiet until hover, a soft
// state while it applies, and the same pressed step as every other control.
func (a *appState) mixerAction(key, label string, width, height float32, active bool, activeFill, activeInk s.Color, onClick func()) ui.Element {
	baseFill, baseInk := s.Transparent, colorTextDim
	hoverFill := colorHover
	if active {
		baseFill, baseInk = activeFill, activeInk
		hoverFill = activeFill
	}
	button := ui.ButtonBase().Key(key).Style(
		s.Width(width), s.Height(height), s.Padding(0, spaceSm), s.Radius(radiusSm), s.Align(s.Center),
		s.Background(baseFill), s.TextColor(baseInk),
		s.Hover(s.Background(hoverFill), s.TextColor(colorText)),
		s.Pressed(s.Background(colorPressed), s.TextColor(colorText)),
	)
	if onClick == nil {
		button = button.Disabled(true)
	}
	button.Children(func() {
		ui.Text(label).Style(s.FontSize(textMicro), s.FontWeight(500), s.SingleLine(true))
	})
	if onClick != nil {
		button.OnClick(onClick)
	}
	return button
}

// mixerRow is one source: what the scene says, and the overlay's two controls.
func (a *appState) mixerRow(index int, it *item) {
	soloed := a.solo != "" && a.solo == it.source.ID
	hasTrack := it.audio != "" && a.isStageMember(it)
	key := itemKey(it)
	var mute, solo, hearOnly func()
	if hasTrack {
		mute = func() { a.report(a.runCommand(command{Kind: commandMute, Source: key})) }
		solo = func() { a.report(a.runCommand(command{Kind: commandSolo, Source: key})) }
	}
	if hasTrack || (it.canRestoreOnDemand() && a.isStageMember(it)) {
		hearOnly = func() { a.report(a.runCommand(command{Kind: commandHear, Source: key})) }
	}
	ui.Column().Style(s.Width(s.Percent(100)), s.Gap(spaceXs), s.Padding(spaceSm), s.Background(colorPanel), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Radius(radiusMd)).Children(func() {
		ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
			name := sourceDisplayName(it)
			ui.Textf("%d  %s", index+1, name).
				Style(s.FontSize(textSmall), s.SingleLine(true))
			routeColor := colorDim
			if a.routed(it) {
				routeColor = colorAccent
			}
			pill(a.audioRouteLabel(it), routeColor, false)
			if soloed {
				pill(a.tr("Solo", "独听"), colorWarn, false)
			}
			ui.Box().Style(s.Grow(1))
			muteLabel := a.tr("Mute source", "静音本路")
			if it.muted {
				muteLabel = a.tr("Unmute source", "取消本路静音")
			}
			a.mixerAction(fmt.Sprintf("mixer-mute-%d", index), muteLabel, 116, 26,
				it.muted, s.RGBA(228, 182, 109, 0.14), colorWarn, mute)
			a.mixerAction(fmt.Sprintf("mixer-solo-%d", index), a.tr("Solo", "独听"), 76, 26,
				soloed, colorAccentSoft, colorAccent, solo)
			hear := a.mixerAction(fmt.Sprintf("mixer-hear-%d", index), a.tr("Route only", "仅路由此路"), 112, 26,
				false, s.Transparent, colorTextDim, hearOnly)
			hear.Tooltip(a.tr("Replaces this scene's audio routing with this source. This changes the scene; Solo is temporary.",
				"用这一路替换场景的音频路由。这会修改场景；独听是临时操作。"))
		})
		ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
			// Show the level the scene actually holds, so a slider and its label
			// cannot disagree with what is playing after a change.
			level := it.volume
			if current, routed := a.sceneLevel(it); routed {
				level = current.Volume
			}
			if hasTrack {
				levelSig := ui.NewSignal(level)
				a.rangeSlider(fmt.Sprintf("mixer-volume-%d", index), levelSig, 0, 1, 320, func(v float64) {
					a.report(a.runCommand(command{Kind: commandVolume, Source: key, Volume: v}))
				})
			}
			a.numericReadout(fmt.Sprintf("%.0f%%", level*100), 46)
		})
		ui.Show(func() bool {
			a.uiRev.Get()
			sceneLevel, routed := a.sceneLevel(it)
			return routed && sceneLevel.Muted
		}, func() {
			ui.Row().Style(s.Width(s.Percent(100))).Children(func() {
				a.mixerAction(fmt.Sprintf("mixer-scene-unmute-%d", index),
					a.tr("Clear scene mute", "取消场景静音"), 142, 24, false,
					s.Transparent, colorTextDim, func() {
						if err := a.clearSceneMute(it); err != nil {
							a.lastErr = safeOpenError(err)
							a.invalidate()
						}
					})
			})
		})
		ui.Text(a.localizedMixerLine(it)).Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
	})
}

// masterNote says what the master mute would do with what is on screen.
func (a *appState) masterNote() string {
	if a.masterMute {
		return a.tr("Every source is silenced. Each keeps its source mute, scene route and level.",
			"所有来源均已静音；每一路仍保留本路静音、场景路由和音量。")
	}
	audible := 0
	for _, it := range a.items {
		if a.heard(it) {
			audible++
		}
	}
	return fmt.Sprintf(a.tr("%d of %d source(s) would be audible", "%d/%d 路可听"), audible, len(a.items))
}

// overlayLine sums up the overlay for the page header.
func (a *appState) overlayLine() string {
	heard := make([]string, 0, len(a.items))
	for _, it := range a.items {
		if a.heard(it) {
			heard = append(heard, sourceDisplayName(it))
		}
	}
	if a.masterMute {
		return a.tr("Master mute is on; each source keeps its own state.", "总静音已开启；各路仍保留自身状态。")
	}
	if a.solo != "" {
		if it := a.itemOf(a.solo); it != nil {
			return fmt.Sprintf(a.tr("Solo on %s: other routed sources are temporarily silenced.", "%s 正在独听：其他已路由来源暂时静音。"), sourceDisplayName(it))
		}
		return a.tr("Solo target is no longer available.", "独听目标已不可用。")
	}
	if len(heard) == 0 {
		return a.tr("No source is currently audible. Check each row for its reason.", "当前没有可听来源，请查看各行显示的原因。")
	}
	return a.tr("Audible: ", "可听：") + strings.Join(heard, a.tr(", ", "、"))
}
