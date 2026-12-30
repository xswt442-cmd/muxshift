package main

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The console under the picture is a set of panels that sit side by side, the
// way a capture program arranges its docks: sources, the mixer and the sync
// controls are visible at the same time instead of hiding behind tabs.
const (
	dockSources = "sources"
	dockMixer   = "mixer"
	dockSync    = "sync"
)

// dockOrder is the left-to-right order of the panels.
var dockOrder = []string{dockSources, dockMixer, dockSync}

func (a *appState) dockTitle(id string) string {
	switch id {
	case dockSources:
		return a.tr("Sources", "来源")
	case dockMixer:
		return a.tr("Mixer", "混音")
	default:
		return a.tr("Sync", "同步")
	}
}

func (a *appState) dockShown(id string) bool {
	return a.dockHidden == nil || !a.dockHidden[id]
}

// narrowDock says whether the console has to fold into tabs. The width is the
// one the shell last drew at, so a resize is picked up on the next frame.
func (a *appState) narrowDock() bool {
	return a.winW > 0 && a.winW < 900
}

func (a *appState) toggleDockPanel(id string) {
	if a.dockHidden == nil {
		a.dockHidden = make(map[string]bool)
	}
	a.dockHidden[id] = !a.dockHidden[id]
	if !a.dockHidden[id] {
		a.dockUp = true
	} else if id == dockSources {
		a.closeMediaMenus()
	}
	a.invalidate()
}

// dockArea draws the console. Its height is dragged at the top edge; the whole
// thing folds into a bar when the picture needs the room.
// eyeIcon and eyeTip are the one eye the window draws: dock rows, the compact
// source rows and the row layout all ask for the same pair.
func (a *appState) pictureRequested(it *item) bool {
	if it.shown || a.pendingBindings[a.scene][it.persistentID].video {
		return true
	}
	if it.player == nil && it.video != "" && a.session != nil {
		scene, err := a.session.Scene(a.scene)
		return err == nil && containsTrack(scene.Video, it.video)
	}
	return false
}

func (a *appState) eyeIcon(it *item) *ui.SVG {
	if a.pictureRequested(it) {
		return iconEye()
	}
	return iconEyeOff()
}

func (a *appState) eyeTip(it *item) string {
	if a.pictureRequested(it) {
		return a.tr("Hide picture", "取下舞台")
	}
	return a.tr("Show picture", "放上舞台")
}

func (a *appState) eyeTint(it *item) s.Color {
	if a.pictureRequested(it) {
		return colorTextDim
	}
	return colorDim
}

// rowFacts is the quiet second line of a console row: what the file is and how
// far it has got. The numbers the engine does not know are left out instead of
// being guessed.
func (a *appState) rowFacts(it *item) string {
	parts := make([]string, 0, 4)
	parts = append(parts, a.audioRouteLabel(it))
	if a.sourceMuted(it) {
		parts = append(parts, a.tr("source muted", "本路静音"))
	} else {
		parts = append(parts, a.tr("source unmuted", "本路未静音"))
	}
	if facts := a.sourceFacts(it); facts != "" {
		parts = append(parts, facts)
	}
	if p := rawPlayer(it.player); p != nil && p.Ready() {
		parts = append(parts, formatEvent(p.Position())+" / "+formatEvent(p.Duration()))
	}
	return strings.Join(parts, " · ")
}

func (a *appState) dockArea(sizeReader ui.Reader[ui.Size]) {
	if a.dockHidden == nil {
		a.dockHidden = make(map[string]bool)
	}
	draggableBottomPanel(a.dockHeightSig, a.dockUpSig, bottomPanelOptions{
		minSize:           140,
		maxSize:           520,
		collapseThreshold: 110,
		onChange: func(h float32, open bool) {
			a.dockHeight = h
			a.dockUp = open
		},
	}, func() {
		ui.Dynamic(func() {
			a.uiRev.Get()
			_ = sizeReader.Get()
			a.dockBody()
		})
	})
}

func (a *appState) dockBody() {
	fold := func() {
		a.closeMediaMenus()
		a.dockUp = false
		a.invalidate()
	}
	ui.Column().Style(s.Width(s.Percent(100)), s.Height(s.Fill), s.Background(colorBg)).Children(func() {
		if normalizeConsoleLayout(a.settings.ConsoleLayout) == consoleRows {
			// The row layout is the setting's alternative to the panels: the
			// same sources with their level, stack place and offset on one line
			// each, instead of three separate panels.
			ui.Row().Style(s.Width(s.Percent(100)), s.Height(30), s.Padding(spaceSm, spaceXs), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
				ui.Text(a.tr("Console", "控制台")).Style(s.FontSize(textMicro), s.TextColor(colorDim))
				ui.Box().Style(s.Grow(1))
				a.iconButtonSized("dock-fold", iconChevronDown(), a.tr("fold the console", "收起控制台"), 24, colorTextDim, false, fold)
			})
			ui.Box().Style(s.Width(s.Percent(100)), s.Height(1), s.Background(colorLine))
			ui.ScrollView().Style(s.Width(s.Percent(100)), s.Grow(1)).Children(func() { a.dockRowsBody() })
			return
		}
		if a.narrowDock() {
			// A narrow console is tabs and nothing else: one row of labels with
			// the fold button on its right, then the panel those tabs chose.
			ids := make([]string, 0, len(dockOrder))
			labels := make([]string, 0, len(dockOrder))
			for _, id := range dockOrder {
				if !a.dockShown(id) {
					continue
				}
				ids = append(ids, id)
				labels = append(labels, a.dockTitle(id))
			}
			ui.Row().Style(s.Width(s.Percent(100)), s.Height(34), s.Padding(spaceSm, spaceXs), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
				if len(ids) == 0 {
					ui.Text(a.tr("Every panel is hidden.", "所有面板都被隐藏了。")).
						Style(s.FontSize(textCaption), s.TextColor(colorDim))
					ui.Box().Style(s.Grow(1))
				} else {
					if a.dockTab < 0 || a.dockTab >= len(ids) {
						a.dockTab = 0
					}
					track := a.segmentTrack()
					track.Children(func() {
						for i, label := range labels {
							idx := i
							a.segmentedOption("dock-tab-"+ids[idx], label, a.dockTab == idx, false, func() {
								if a.dockTab != idx {
									a.closeMediaMenus()
								}
								a.dockTab = idx
								a.invalidate()
							})
						}
					})
					ui.Box().Style(s.Grow(1))
				}
				a.iconButtonSized("dock-fold", iconChevronDown(), a.tr("fold the console", "收起控制台"), 24, colorTextDim, false, fold)
			})
			if len(ids) == 0 {
				return
			}
			ui.Row().Style(s.Width(s.Percent(100)), s.Grow(1), s.Align(s.Stretch)).Children(func() {
				a.dockPanel(ids[a.dockTab])
			})
			return
		}
		ui.Row().Style(s.Width(s.Percent(100)), s.Height(30), s.Padding(0, spaceSm), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
			ui.Text(a.tr("Console", "控制台")).Style(s.FontSize(textMicro), s.TextColor(colorDim))
			ui.Box().Style(s.Grow(1))
			track := a.segmentTrack()
			track.Children(func() {
				for _, id := range dockOrder {
					a.segmentedOption("dock-toggle-"+id, a.dockTitle(id), a.dockShown(id), false, func() {
						a.toggleDockPanel(id)
					})
				}
			})
			a.iconButtonSized("dock-fold", iconChevronDown(),
				a.tr("fold the console", "收起控制台"), 24, colorTextDim, false, fold)
		})
		ui.Box().Style(s.Width(s.Percent(100)), s.Height(1), s.Background(colorLine))
		row := ui.Row().Style(s.Width(s.Percent(100)), s.Grow(1), s.Align(s.Stretch))
		rowSize := row.Size()
		ui.Effect(func() {
			if w := rowSize.Get().Width; w > 0 {
				a.dockW = w
			}
		})
		row.Children(func() {
			shown := make([]string, 0, len(dockOrder))
			for _, id := range dockOrder {
				if a.dockShown(id) {
					shown = append(shown, id)
				}
			}
			if len(shown) == 0 {
				ui.Text(a.tr("Every panel is hidden.", "所有面板都被隐藏了。")).
					Style(s.FontSize(textCaption), s.TextColor(colorDim), s.Padding(spaceSm, spaceSm))
				return
			}
			a.normalizeDockWidths(shown)
			first := true
			for i, id := range shown {
				if !first {
					a.dockSplitter(shown[i-1], id)
				}
				first = false
				a.dockPanel(id)
			}
		})
	})
}

// dockPanel is one panel: a sticky title and a body that scrolls. Panels keep
// the share the person gave them by dragging the divider beside them.
func (a *appState) dockPanel(id string) {
	share := a.dockWidths[id]
	if share <= 0 {
		share = 1 / float32(len(dockOrder))
	}
	// In a narrow window the tabs show one panel, so it takes the whole width:
	// keeping its third-panel share would leave two thirds of the console as a
	// dark empty strip.
	widthPercent := share * 100
	if a.narrowDock() {
		widthPercent = 100
	}
	var result alignRowResult
	if id == dockSync {
		result = a.alignmentRowResult()
	}
	ui.Box().Style(s.Width(s.Percent(widthPercent)), s.MinWidth(120), s.Height(s.Percent(100)), s.Padding(spaceSm, spaceSm)).
		Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Grow(1), s.Padding(spaceMd, spaceMd, spaceSm, spaceMd), s.Gap(spaceXs), s.Radius(radiusCard), s.Background(colorPanel), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: shadowCard})).Children(func() {
				ui.Row().Style(s.Width(s.Percent(100)), s.Height(22), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
					a.sectionTitle(a.dockTitle(id))
					ui.Box().Style(s.Grow(1))
					if result.Text != "" {
						target := a.find(result.Target)
						name := syncSourceLabel(a.indexOf(target), target)
						ui.Text(name).Key("sync-result-target").Style(s.FontSize(textMicro), s.TextColor(colorTextDim), s.MinWidth(0), s.SingleLine(true)).Tooltip(name)
					}
				})
				ui.Box().Style(s.Width(s.Percent(100)), s.Height(1), s.Background(colorLineSoft))
				// Keep feedback outside the scroll area and give it the full width.
				if result.Text != "" {
					ui.Text(result.Text).Key("sync-result").Style(s.Width(s.Percent(100)), s.NoShrink(true), s.FontSize(textSmall), s.TextColor(colorText))
				}
				ui.ScrollView().Key("dock-panel-scroll-"+id).Style(s.Width(s.Percent(100)), s.Grow(1), s.MinHeight(0)).Children(func() {
					ui.Column().Style(s.Width(s.Percent(100)), s.Gap(spaceXs)).Children(func() {
						switch id {
						case dockSources:
							a.dockSourcesBody()
						case dockMixer:
							a.dockMixerBody()
						default:
							a.dockSyncBody()
						}
					})
				})
			})
		})
}

// normalizeDockWidths gives every shown panel a share and rescales the shares
// so they fill the console after a panel was hidden or shown.
func (a *appState) normalizeDockWidths(ids []string) {
	if len(ids) == 0 {
		return
	}
	if a.dockWidths == nil {
		a.dockWidths = make(map[string]float32)
	}
	var total float32
	for _, id := range ids {
		if a.dockWidths[id] <= 0 {
			a.dockWidths[id] = 1 / float32(len(ids))
		}
		total += a.dockWidths[id]
	}
	for _, id := range ids {
		a.dockWidths[id] /= total
	}
}

// dockSplitter is the 8px seam between two panels. Dragging it moves width from
// one neighbour to the other; both keep at least 12% so neither can vanish.
func (a *appState) dockSplitter(left, right string) {
	ui.Box().Style(s.Width(8), s.Height(s.Percent(100))).Children(func() {
		seam := ui.Box().Style(s.Width(s.Percent(100)), s.Height(s.Percent(100)), s.Background(colorBg), s.Cursor(s.CursorResizeColumn)).
			Tooltip(a.tr("Drag to resize", "拖动调整宽度"))
		key := left + "|" + right
		var dragging bool
		var startX float32
		seam.OnPointer(func(e ui.PointerEvent) {
			switch e.Kind {
			case ui.PointerPress:
				if e.Button == 0 {
					dragging = true
					startX = e.Window.X
					if a.dockSeam == nil {
						a.dockSeam = make(map[string]float32)
					}
					a.dockSeam[key] = 0
				}
			case ui.PointerMove:
				if !dragging || a.dockW <= 0 {
					return
				}
				dx := e.Window.X - startX
				step := dx - a.dockSeam[key]
				a.dockSeam[key] = dx
				delta := step / a.dockW
				const floor float32 = 0.12
				if delta != 0 && a.dockWidths[left]-delta >= floor && a.dockWidths[right]+delta >= floor {
					a.dockWidths[left] -= delta
					a.dockWidths[right] += delta
					a.invalidate()
				}
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
				delete(a.dockSeam, key)
			}
		})
	})
}

func (a *appState) dockSourcesBody() {
	placed := make(map[*item]bool)
	for _, it := range a.stagePictures() {
		placed[it] = true
	}
	ui.Row().Style(s.Width(s.Percent(100)), s.Height(28), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
		a.iconButton("dock-src-add", iconPlus(), a.tr("add a source", "添加来源"), false,
			a.openAddSource)
		a.iconButton("dock-src-remove", iconMinus(), a.tr("remove from this stage", "从当前舞台移除"), false, func() {
			if it, _, ok := a.selectedSource(); ok {
				a.unlinkStageMember(it)
			}
		})
		a.iconButton("dock-src-up", iconChevronUp(), a.tr("toward the front", "往前一层"), false, func() {
			if it := a.find(a.selected); it != nil && it.source.ID != "" && it.shown {
				a.raiseStage(it.source.ID, false)
			}
		})
		a.iconButton("dock-src-down", iconChevronDown(), a.tr("toward the back", "往后一层"), false, func() {
			if it := a.find(a.selected); it != nil && it.source.ID != "" && it.shown {
				a.lowerStage(it.source.ID, false)
			}
		})
		ui.Box().Style(s.Grow(1))
		if it := a.find(a.selected); it != nil && it.source.ID != "" && it.shown {
			ui.Text(a.layerNote(it)).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.SingleLine(true))
		}
	})
	a.importFailureNotice()
	a.stageCatalog()
	memberCount := 0
	for i, it := range a.items {
		if !a.isStageMember(it) {
			continue
		}
		memberCount++
		row := it
		ui.Row().Style(s.Width(s.Percent(100)), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() { a.sourceEntry(row, i, true, placed) })
			a.iconButton("dock-unlink-"+string(itemKey(row)), iconX(),
				a.tr("remove from this stage", "从当前舞台移除"), false, func() {
					a.unlinkStageMember(row)
				})
		})
		a.stageShareControl(row)
		a.sourceMediaControls(row)
	}
	if memberCount == 0 {
		ui.Text(a.stageSourcesEmptyText()).Style(s.FontSize(textCaption), s.TextColor(colorDim))
	}
}

func (a *appState) stageSourcesEmptyText() string {
	if len(a.items) > 0 {
		return a.tr("No sources on this stage.", "当前舞台没有来源。")
	}
	return a.tr("No sources yet.", "还没有来源。")
}

// stageCatalog exposes session sources that are not linked to the active
// stage. Adding one links the shared source and opens it if the stage needs it.
func (a *appState) stageCatalog() {
	ui.Column().Style(s.Width(s.Percent(100)), s.Gap(spaceXs)).Children(func() {
		label := a.tr("Shared source catalog", "共享来源目录")
		if a.stageCatalogOpen {
			label = a.tr("Hide source catalog", "收起来源目录")
		}
		ui.Button(label).Key("stage-catalog-toggle").Style(s.Height(26)).OnClick(func() {
			a.stageCatalogOpen = !a.stageCatalogOpen
		})
		if !a.stageCatalogOpen {
			return
		}
		ui.Text(a.tr("Sources stay here after you remove them from a stage.", "从舞台移除的来源仍保留在这里。")).
			Style(s.FontSize(textMicro), s.TextColor(colorDim))
		for _, it := range a.items {
			if it.stageOnly || a.isStageMember(it) {
				continue
			}
			row := it
			ui.Row().Style(s.Width(s.Percent(100)), s.Height(28), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
				ui.Text(sourceDisplayName(row)).Style(s.FontSize(textSmall), s.TextColor(colorText), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				ui.Button(a.tr("Add to this stage", "添加到此舞台")).Key("stage-link-" + string(itemKey(row))).Style(s.Height(24)).OnClick(func() {
					a.linkStageMember(row)
					a.stageCatalogOpen = false
					a.invalidate()
				})
				if !a.sourceHasStageMember(row.persistentID) {
					ui.Button(a.tr("Delete", "删除")).Key("catalog-delete-"+string(itemKey(row))).Style(s.Height(24)).OnClick(func() {
						a.removeCatalogSource(row)
					})
				}
			})
		}
	})
}

func (a *appState) stageShareControl(it *item) {
	if !it.stageOnly || a.selected != itemKey(it) {
		return
	}
	ui.Button(a.tr("Share source", "共享来源")).Key("share-source-" + string(itemKey(it))).Style(s.Height(24)).
		Tooltip(a.tr("Make this source available in other stages' catalogs", "让其他舞台可以从共享目录添加这一路")).OnClick(func() {
		it.stageOnly = false
		a.saveSession()
		a.invalidate()
	})
}

// syncBadge says, in two words, whether the source shares a clock with the
// reference. The full sentence belongs in the inspector: a dock column is too
// narrow to carry it, and a clipped sentence reads as a layout bug.
func (a *appState) syncAligned(it *item) bool {
	state := a.alignedState(a.entryOf(it))
	return !strings.Contains(state, a.tr("not yet", "还没有")) && !strings.Contains(state, "no common clock")
}

func (a *appState) syncBadge(it *item) string {
	if !a.syncAligned(it) {
		return a.tr("no clock", "未对齐")
	}
	return a.tr("aligned", "已对齐")
}

// layerNote names where the selected source sits in the stack, so the arrows
// have a visible effect even when two pictures do not overlap.
func (a *appState) layerNote(it *item) string {
	if it == nil || it.source.ID == "" || !it.shown {
		return ""
	}
	order := a.currentEdits().ordered(a.shownIDs())
	for i, id := range order {
		if id == it.source.ID {
			return fmt.Sprintf("%d/%d", i+1, len(order))
		}
	}
	return ""
}

const (
	consolePanels = "panels"
	consoleRows   = "rows"
)

// normalizeConsoleLayout reads the stored choice, treating anything unknown as
// the three-panel default.
func normalizeConsoleLayout(v string) string {
	if v == consoleRows {
		return consoleRows
	}
	return consolePanels
}

// dockRowsBody is the same console as one row per source: the row carries the
// name, the level, the mute, its place in the stack and its offset. It reads
// exactly the state the panels read; only the arrangement differs.
func (a *appState) dockRowsBody() {
	a.importFailureNotice()
	placed := make(map[*item]bool)
	for _, picture := range a.stagePictures() {
		placed[picture] = true
	}
	ui.Column().Style(s.Width(s.Percent(100)), s.Height(s.Fill), s.Padding(spaceSm, spaceSm), s.Gap(spaceXs)).Children(func() {
		ui.Row().Style(s.Width(s.Percent(100)), s.Height(22), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
			ui.Text(a.tr("Source", "来源")).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.Grow(1), s.MinWidth(0))
			ui.Text(a.tr("Level", "音量")).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.Width(220))
			ui.Text(a.tr("Offset", "偏移")).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.Width(190))
		})
		memberCount := 0
		for i, it := range a.items {
			if !a.isStageMember(it) {
				continue
			}
			memberCount++
			row, index := it, i
			ui.Box().Style(s.Width(s.Percent(100)), s.Height(48), s.Radius(radiusCard), s.Background(colorPanel), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Padding(spaceXs, spaceSm)).Children(func() {
				ui.Row().Style(s.Width(s.Percent(100)), s.Height(s.Percent(100)), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(a.sourceDot(row)))
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text(sourceDisplayName(row)).Style(s.FontSize(textBody), s.FontWeight(500), s.TextColor(colorText), s.MinWidth(0), s.SingleLine(true))
						state := a.tr("Picture hidden", "画面已隐藏")
						if row.shown {
							state = a.tr("Picture shown", "画面已显示")
							if !placed[row] {
								state = a.tr("Outside this layout", "当前布局未显示")
							}
						}
						player := row.outputPlayer()
						if player == nil || !player.Ready() || row.openErr != nil || player.Buffering() {
							state += " · " + a.sourceSub(row)
						} else if player.Playing() {
							state += a.tr(" · Playing", " · 播放中")
						} else {
							state += a.tr(" · Paused", " · 已暂停")
						}
						status := a.mixerChannelRouteLabel(row)
						if status != "" {
							status += " · "
						}
						status += state
						ui.Text(status).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.MinWidth(0), s.SingleLine(true)).Tooltip(a.localizedMixerLine(row))
					})
					key := string(itemKey(row))
					visibleLabel := a.tr("Hide", "隐藏")
					if !a.pictureRequested(row) {
						visibleLabel = a.tr("Show", "显示")
					}
					ui.Button(visibleLabel).Key("source-visible-" + key).Style(s.Height(26)).OnClick(func() {
						a.toggleVideo(index)
					})
					if row.shown {
						ui.Button(a.tr("Primary", "主画面")).Key("source-primary-"+key).Style(s.Height(26)).OnClick(func() {
							a.runCommand(command{Kind: commandPrimary, Source: itemKey(row)})
						})
					}
					if player := row.outputPlayer(); player != nil {
						kind, label := commandSourcePause, a.tr("Pause", "暂停")
						if !player.Playing() {
							kind, label = commandSourcePlay, a.tr("Play", "播放")
						}
						playButton := ui.Button(label).Key("source-play-" + key).Style(s.Height(26))
						if a.sourceInExplicitGroup(row) {
							playButton = playButton.Disabled(true).Tooltip(a.tr("Play or pause the whole sync group", "这一路随同步组播放或暂停"))
						}
						playButton.OnClick(func() {
							a.runCommand(command{Kind: kind, Source: itemKey(row)})
						})
					} else {
						ui.Button(a.tr("Opening", "打开中")).Key("source-play-" + key).Style(s.Height(26)).Disabled(true)
					}
					if row.source.ID != "" {
						a.iconButton("row-up-"+key, iconChevronUp(),
							a.tr("toward the front", "往前一层"), false, func() {
								a.raiseStage(row.source.ID, false)
							})
						a.iconButton("row-down-"+key, iconChevronDown(),
							a.tr("toward the back", "往后一层"), false, func() {
								a.lowerStage(row.source.ID, false)
							})
					}
					if row.audio != "" {
						ui.Row().Style(s.Width(220), s.Gap(2), s.Align(s.Center)).Children(func() {
							a.mixerActions(row, "row-mix")
							level := a.mixerLevel(row)
							a.volumeSlider("row-vol-"+key, &level, 72, func(v float64) {
								a.runCommand(command{Kind: commandVolume, Source: itemKey(row), Volume: v})
							})
							a.numericReadout(fmt.Sprintf("%.0f%%", level*100), 38)
						})
					}
					if row.source.ID != "" {
						ui.Row().Style(s.Width(190), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
							a.offsetStepper("row-step-"+key, a.entryOf(row).Offset,
								a.settingsNudge(1), func(delta time.Duration) {
									a.runCommand(command{Kind: commandNudge, Source: itemKey(row), Delta: delta})
								})
							if offset := a.entryOf(row).Offset; offset != 0 {
								a.iconButton("row-reset-"+key, iconRotateCcw(),
									a.tr("Reset offset", "偏移归零"), false, func() {
										a.report(a.runCommand(command{Kind: commandNudge, Source: itemKey(row), Delta: -offset}))
									})
							}
						})
						a.quietIconButton("row-rename-"+key, iconPencil(),
							a.tr("Rename", "重命名"), colorDim, func() {
								a.openRenameSource(row.source.ID)
							})
					}
					a.quietIconButton("row-show-"+key, a.eyeIcon(row),
						a.eyeTip(row), a.eyeTint(row), func() {
							a.toggleVideo(index)
						})
					a.iconButton("row-unlink-"+string(itemKey(row)), iconX(),
						a.tr("remove from this stage", "从当前舞台移除"), false, func() {
							a.unlinkStageMember(row)
						})
				})
			})
		}
		if memberCount == 0 {
			ui.Text(a.stageSourcesEmptyText()).Style(s.FontSize(textCaption), s.TextColor(colorDim), s.Padding(spaceSm, spaceSm))
		}
		for _, it := range a.items {
			if a.isStageMember(it) && a.selected == itemKey(it) {
				a.stageShareControl(it)
				a.sourceMediaControls(it)
				break
			}
		}
		a.stageCatalog()
	})
}

func (a *appState) dockMixerBody() {
	ui.Row().Style(s.Width(s.Percent(100)), s.Height(28), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
		mute := a.tr("Mute all", "全部静音")
		if a.masterMute {
			mute = a.tr("Unmute all", "取消全部静音")
		}
		baseInk := colorTextDim
		if a.masterMute {
			baseInk = colorWarn
		}
		master := ui.ButtonBase().Key("dock-master").Style(
			s.Height(24), s.Padding(0, spaceSm), s.Radius(radiusSm), s.Align(s.Center),
			s.Background(s.Transparent), s.TextColor(baseInk),
			s.Hover(s.Background(colorHover), s.TextColor(colorText)),
			s.Pressed(s.Background(colorPressed), s.TextColor(colorText)),
		)
		master.Children(func() {
			ui.Text(mute).Style(s.FontSize(textSmall), s.FontWeight(500), s.SingleLine(true))
		})
		master.OnClick(func() {
			a.runCommand(command{Kind: commandMasterMute})
		})
	})
	memberCount := 0
	for _, it := range a.items {
		if a.isStageMember(it) {
			memberCount++
		}
	}
	if memberCount == 0 {
		ui.Text(a.tr("Nothing to mix yet.", "还没有可调的声音。")).Style(s.FontSize(textCaption), s.TextColor(colorDim))
		return
	}
	for _, it := range a.items {
		if a.isStageMember(it) {
			a.mixerChannel(it)
		}
	}
}

// syncReference is the source the others are measured against: the one picked
// in this panel, or the first picture on the stage when nobody picked one.
func (a *appState) syncReference() *item {
	if it := a.find(a.syncRef); it != nil && a.isStageMember(it) {
		return it
	}
	return a.firstShown()
}

func syncSourceLabel(index int, it *item) string {
	return fmt.Sprintf("%d  %s", index+1, sourceDisplayName(it))
}

func (a *appState) dockSyncBody() {
	memberCount := 0
	for _, it := range a.items {
		if a.isStageMember(it) {
			memberCount++
		}
	}
	if memberCount == 0 {
		ui.Text(a.tr("Nothing to line up yet.", "还没有可对齐的来源。")).Style(s.FontSize(textCaption), s.TextColor(colorDim))
		return
	}
	reference := a.syncReference()
	a.rowSurface().Style(s.Padding(spaceXs, spaceSm), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(a.tr("Current reference", "当前参考")).Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
			name := a.tr("No reference selected", "未选参考来源")
			if reference != nil {
				name = sourceDisplayName(reference)
			}
			ui.Text(name).Style(s.FontSize(textTitle), s.FontWeight(600), s.MinWidth(0), s.SingleLine(true)).Tooltip(name)
		})
		if a.syncRef != "" {
				a.iconButton("sync-ref-clear", iconX(),
					a.tr("Use the first picture as reference", "以第一幅画面为参考"), false, func() {
						a.invalidateAlignmentRow()
						a.syncRef = ""
						a.invalidate()
					})
		}
	})
	for i, it := range a.items {
		if !a.isStageMember(it) {
			continue
		}
		isRef := reference != nil && it.source.ID == reference.source.ID
		row := it
		edge := colorLineSoft
		if isRef {
			edge = colorRowEdge
		}
		ui.Column().Style(s.Width(s.Percent(100)), s.Gap(0), s.Padding(spaceXs, spaceSm), s.Background(colorRow), s.BorderWidth(1), s.BorderColor(edge), s.Radius(radiusMd)).Children(func() {
			// The reference is one line: it has no offset to step, and the
			// second line would only repeat the same word.
			ui.Row().Style(s.Width(s.Percent(100)), s.Height(20), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
				ui.Text(syncSourceLabel(i, row)).Style(s.FontSize(textSmall), s.FontWeight(400), s.TextColor(colorText), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).Tooltip(sourceDisplayName(row))
				if !isRef && row.source.ID != "" {
					a.iconButton("sync-ref-"+string(row.source.ID), iconCrosshair(),
						a.tr("Set as reference", "设为参考"), false, func() {
							a.invalidateAlignmentRow()
							a.syncRef = row.source.ID
							a.invalidate()
						})
				}
				if isRef {
					ui.Text(a.tr("reference", "参考")).Style(s.FontSize(textMicro), s.TextColor(colorAccent), s.SingleLine(true))
					return
				}
				badgeColor := colorDim
				if a.syncAligned(row) {
					badgeColor = colorGood
				}
				ui.Text(a.syncBadge(row)).Style(s.FontSize(textMicro), s.SingleLine(true), s.TextColor(badgeColor))
			})
			if isRef || row.source.ID == "" {
				return
			}
			ui.Row().Style(s.Width(s.Percent(100)), s.Height(28), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
				a.offsetStepper("sync-step-"+string(row.source.ID), a.entryOf(row).Offset,
					a.settingsNudge(1), func(delta time.Duration) {
						a.report(a.runCommand(command{Kind: commandNudge, Source: row.source.ID, Delta: delta}))
					})
				if offset := a.entryOf(row).Offset; offset != 0 {
					a.iconButton("sync-reset-"+string(row.source.ID), iconRotateCcw(),
						a.tr("Reset offset", "偏移归零"), false, func() {
							a.report(a.runCommand(command{Kind: commandNudge, Source: row.source.ID, Delta: -offset}))
						})
				}
				a.iconButton("sync-align-"+string(row.source.ID), iconScanSearch(),
					a.tr("Estimate alignment offset", "估算对齐偏移"), false, func() {
						if reference != nil {
							if refIndex := a.indexOf(reference); refIndex >= 0 {
								a.probeAsync(refIndex, i)
							}
						}
					})
				ui.Box().Style(s.Grow(1))
			})
		})
	}
}

// indexOf is the position of an item in the running list, which is what the
// alignment probe takes.
func (a *appState) indexOf(want *item) int {
	for i, it := range a.items {
		if it == want {
			return i
		}
	}
	return -1
}

// dockStatus is one line for the log: which panels are open and how tall the
// console is, so a capture can prove the state it was taken in.
func (a *appState) dockStatus() string {
	shown := ""
	for _, id := range dockOrder {
		if !a.dockShown(id) {
			continue
		}
		if shown != "" {
			shown += "+"
		}
		shown += id
	}
	return fmt.Sprintf("console open=%v height=%.0f panels=%s", a.dockUp, a.dockHeight, shown)
}
