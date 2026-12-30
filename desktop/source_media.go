package main

import (
	"context"
	"fmt"
	"net/url"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core"
)

func (a *appState) sourceMediaControls(it *item) {
	if a.selected != itemKey(it) || it.player == nil || !a.isStageMember(it) {
		if it.mediaMenu || it.mediaLoading {
			it.closeMediaMenu()
		}
		return
	}
	key := string(itemKey(it))
	ui.Row().Style(s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
		available := a.canReplaceSourceMedia(it)
		refresh := ui.Button(a.tr("Refresh source", "刷新此来源")).Key("media-refresh-" + key).Style(s.Height(24))
		if !available {
			refresh = refresh.Disabled(true)
		}
		refresh.OnClick(func() {
			a.replaceSourceMedia(it, it.uri)
		})
		ui.Show(func() bool {
			a.uiRev.Get()
			return it.playlistMaster != ""
		}, func() {
			menuOpenSig := ui.NewSignal(it.mediaMenu)
			ui.Effect(func() {
				open := menuOpenSig.Get()
				if !open && it.mediaMenu {
					it.mediaMenu = false
					if it.mediaLoading {
						it.closeMediaMenu()
					}
				}
			})
			quality := ui.Button(a.tr("Quality", "清晰度")).Key("media-quality-" + key).Style(s.Height(24))
			if !available {
				quality = quality.Disabled(true)
			}
			quality.OnClick(func() {
				it.mediaMenu = !it.mediaMenu
				menuOpenSig.Set(it.mediaMenu)
				if it.mediaMenu {
					a.loadSourceQualities(it)
				}
			})
			ui.PopoverBase(quality, menuOpenSig, func(panel ui.Element) {
				panel.Style(
					s.Width(200), s.MaxHeight(220), s.Padding(spaceSm), s.Gap(spaceXs),
					s.Background(colorPanel2), s.BorderWidth(1), s.BorderColor(colorLine), s.Radius(radiusMd),
				).Children(func() {
					ui.ScrollView().Style(s.Width(s.Percent(100)), s.MaxHeight(200)).Children(func() {
						ui.Dynamic(func() {
							a.uiRev.Get()
							a.sourceQualityOptions(it, key)
						})
					})
				})
			})
		})
	})
	ui.Show(func() bool {
		a.uiRev.Get()
		return it.handover != nil && it.handover.retainState
	}, func() {
		ui.Text(a.tr("Opening this source…", "正在打开这一路…")).Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
	})
	ui.Show(func() bool {
		a.uiRev.Get()
		return it.mediaReplaceErr != nil
	}, func() {
		ui.Text(a.tr("Could not replace this source. Try refreshing it again.", "无法替换此来源，可再次刷新。")).
			Style(s.FontSize(textMicro), s.TextColor(colorWarn)).Tooltip(func() string {
			a.uiRev.Get()
			if it.mediaReplaceErr != nil {
				return it.mediaReplaceErr.Error()
			}
			return ""
		})
	})
}

func (a *appState) sourceQualityOptions(it *item, key string) {
	if it.mediaLoading {
		ui.Text(a.tr("Reading available quality levels…", "正在读取清晰度…")).Style(s.FontSize(textMicro))
		return
	}
	if it.mediaError != "" {
		ui.Text(it.mediaError).Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
	}
	current := currentQuality(it.uri, it.mediaChoices)
	for i, variant := range it.mediaChoices {
		label := fmt.Sprintf("%.2f Mbps", float64(variant.bandwidth)/1e6)
		if variant.height > 0 {
			label = fmt.Sprintf("%dp · %s", variant.height, label)
		}
		active := i == current
		attrs := []s.Attr{s.Height(24)}
		if active {
			attrs = append(attrs, s.Background(colorSelected), s.TextColor(colorSelectedText))
		}
		button := ui.Button(label).Key("media-variant-" + key + "-" + itoa(i)).Style(attrs...)
		if active || !a.canReplaceSourceMedia(it) {
			button = button.Disabled(true)
		}
		v := variant
		button.OnClick(func() {
			a.replaceSourceMedia(it, v.address)
		})
	}
}

func currentQuality(address string, variants []liveVariant) int {
	match, matches := -1, 0
	identity := qualityAddress(address)
	for i, variant := range variants {
		if variant.address == address {
			return i
		}
		if identity != "" && qualityAddress(variant.address) == identity {
			match, matches = i, matches+1
		}
	}
	if matches == 1 {
		return match
	}
	return -1
}

// Keep variant selectors when comparing addresses with rotating tokens.
func qualityAddress(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return ""
	}
	query.Del("token")
	parsed.RawQuery = query.Encode()
	parsed.Fragment = ""
	return parsed.String()
}

func (a *appState) canReplaceSourceMedia(it *item) bool {
	return it.player != nil && a.isStageMember(it) &&
		!it.lifecyclePending && it.handover == nil && it.replay == nil && it.swap == nil
}

func (a *appState) replaceSourceMedia(it *item, uri string) {
	if !a.canReplaceSourceMedia(it) {
		return
	}
	it.mediaReplaceErr = nil
	a.openReplacement(it, uri, true)
	a.invalidate()
}

func (it *item) closeMediaMenu() {
	it.mediaMenu = false
	if it.mediaCancel != nil {
		it.mediaCancel()
		it.mediaCancel = nil
		it.mediaLoadSeq++
	}
	it.mediaLoading = false
}

func (a *appState) closeMediaMenus() {
	for _, it := range a.items {
		it.closeMediaMenu()
	}
}

func (a *appState) setSelectedSource(id core.SourceID) {
	if id != a.selected {
		if it := a.find(a.selected); it != nil {
			it.closeMediaMenu()
		}
		a.selected = id
	}
}

func (a *appState) loadSourceQualities(it *item) {
	if it.mediaLoading {
		return
	}
	master, stage, generation := it.playlistMaster, a.stageGeneration, it.generation
	key := itemKey(it)
	ctx, cancel := context.WithTimeout(context.Background(), playlistTimeout)
	it.mediaLoadSeq++
	seq := it.mediaLoadSeq
	it.mediaCancel = cancel
	it.mediaLoading = true
	it.mediaError = ""
	it.mediaChoices = nil
	go func() {
		defer cancel()
		list, err := inspectLivePlaylist(ctx, master)
		a.mainDo(func() {
			if it.mediaLoadSeq != seq {
				return
			}
			it.mediaLoading = false
			it.mediaCancel = nil
			if a.closed || a.stageGeneration != stage {
				return
			}
			current, _, lookupErr := a.itemBySource(key)
			if lookupErr != nil || current != it || !it.mediaMenu {
				return
			}
			if err != nil || it.generation != generation {
				it.mediaError = a.tr("Could not read quality levels. Reopen this menu to retry.", "清晰度读取失败，重新打开菜单可重试。")
			} else {
				for _, variant := range list.variants {
					if variant.live {
						it.mediaChoices = append(it.mediaChoices, variant)
					}
				}
				if len(it.mediaChoices) == 0 || (len(it.mediaChoices) == 1 && currentQuality(it.uri, it.mediaChoices) == 0) {
					it.mediaChoices = nil
					it.mediaError = a.tr("No other playable quality levels.", "没有其他可播放的清晰度。")
				}
			}
			a.invalidate()
		})
	}()
}
