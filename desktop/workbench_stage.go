package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/xswt442-cmd/muxshift/core"
)

// sceneLabelText is the core's scene name in the window's language. The name is
// a description, not data: "picture 1 · sound 1 at 0.30" reads as gibberish to a
// Chinese user, so the three words are translated while the numbers stay.
// sceneLabelText names the scene the way the sidebar lists it. The core name
// ("main", or "scene 2") describes the scene's audio, not the scene, and reads
// as gibberish in the sidebar; its position is what a person points at.
func (a *appState) sceneLabelText() string {
	for i, scene := range a.session.Scenes() {
		if scene.ID == a.scene {
			return a.sceneDisplayName(scene, i)
		}
	}
	return a.tr("Scene", "场景")
}

// sceneColumn is the left column: the scene list, the source list and the page
// shortcuts at the bottom.
// sourceDot is the colour of the state mark: red for a source that failed,
// pale for one that has no player yet, green once it is on the stage.
func (a *appState) sourceDot(it *item) ui.Color {
	switch {
	case it.openErr != nil:
		return colorBad
	case it.player == nil:
		return colorLine
	case it.shown:
		return colorGood
	}
	return colorDim
}

// sourceEntry is the only place a source is drawn. It comes in two densities —
// a row inside the scene column and a card on the Sources page — but the state
// mark, the name and the second line are the same code in both, so the two
// views cannot drift apart.
func (a *appState) sourceEntry(c *ui.Context, it *item, index int, compact bool, placement ...map[*item]bool) {
	active := a.selected == itemKey(it)
	c.Key("source-row-" + string(itemKey(it)))
	row := ui.Row(c).WidthPercent(100).Gap(spaceXs).AlignItems(ui.Center)
	if compact {
		row = row.Height(a.rowHeight()).Padding(0, 10).Radius(radiusMd).
			OnClick(func() { a.selectStageSource(it) })
		fill := colorRow
		if row.Pressed() {
			fill = colorPressed
		} else if active {
			fill = colorSelected
		} else if row.Hovered() {
			fill = colorHover
		}
		row = row.Background(fill).Border(1, colorRowEdge)
	} else {
		row = row.Wrap().Gap(spaceSm).Padding(spaceSm, spaceMd).Radius(radiusCard).
			Background(colorPanel).Border(1, colorLineSoft)
	}
	nameSize := textBody
	subSize := textMicro
	nameWeight := 500
	if compact && !active {
		nameWeight = 400
	}
	row.Children(func() {
		if !compact {
			ui.Text(c, itoa(index+1)).FontSize(textMicro).TextColor(colorDim).
				Width(16).FontFeatures("tnum")
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(0).Children(func() {
			ui.Row(c).Gap(spaceSm).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Width(5).Height(5).Radius(2.5).Background(a.sourceDot(it))
				ui.Text(c, sourceDisplayName(it)).FontSize(nameSize).FontWeight(nameWeight).
					TextColor(colorText).SingleLine()
				if !compact {
					a.sourceMarks(c, it)
				}
			})
			factsText := a.sourceSub(it)
			if compact {
				factsText = a.sourceRowStatus(it, placement)
				c.Key("source-state-" + string(itemKey(it)))
			}
			facts := ui.Text(c, factsText).FontSize(subSize).FontWeight(400).
				TextColor(colorDim).SingleLine()
			if compact {
				facts.PaddingStart(13).Tooltip(factsText)
			}
		})
		if compact {
			a.sourceCompactActions(c, it, index)
			return
		}
		a.sourceActions(c, it, index)
	})
	if compact && it.openErr != nil {
		ui.Row(c).WidthPercent(100).Wrap().Gap(spaceXs).AlignItems(ui.Center).Children(func() {
			if ui.Button(c.Key("compact-retry-"+string(itemKey(it))), a.tr("Retry", "重试")).
				Height(24).Disabled(a.importing != "").Clicked() {
				a.setSelectedSource(itemKey(it))
				a.runCommand(command{Kind: commandRetry, Source: itemKey(it)})
			}
			if ui.Button(c.Key("compact-reselect-"+string(itemKey(it))), a.tr("Choose address", "重新选择地址")).
				Height(24).Clicked() {
				a.setSelectedSource(itemKey(it))
				a.reselectSource = itemKey(it)
				a.reselectText = ""
				a.reselectProblem = ""
			}
			if ui.Button(c.Key("compact-remove-"+string(itemKey(it))), a.tr("Remove", "移除")).
				Height(24).Clicked() {
				a.unlinkStageMember(it)
			}
		})
	}
	if compact && a.reselectSource == itemKey(it) {
		ui.Row(c).WidthPercent(100).Gap(spaceXs).AlignItems(ui.Center).Children(func() {
			c.Key("compact-reselect-input-" + string(itemKey(it)))
			field := a.field(c, &a.reselectText).Grow(1).
				Placeholder(`https://… .m3u8  or  C:\path\file.mp4`).
				Description(a.tr("Choose an address for ", "为此来源选择地址：") + sourceDisplayName(it))
			submit := field.Submitted()
			if ui.Button(c.Key("compact-reselect-cancel"), a.tr("Cancel", "取消")).Height(26).Clicked() {
				a.reselectSource = ""
				a.reselectText = ""
				a.reselectProblem = ""
			}
			if ui.Button(c.Key("compact-reselect-apply"), a.tr("Use address", "使用地址")).Height(26).Clicked() {
				submit = true
			}
			if submit && strings.TrimSpace(a.reselectText) != "" && a.importing == "" {
				a.submitReselect(itemKey(it))
			}
		})
		if a.reselectSource == itemKey(it) && a.reselectProblem != "" {
			ui.Text(c, a.reselectProblem).FontSize(textMicro).TextColor(colorBad).Wrap()
		}
	}
}

func (a *appState) sourceRowStatus(it *item, placement []map[*item]bool) string {
	player := it.outputPlayer()
	if it.openErr != nil || player == nil || !player.Ready() || player.Buffering() {
		return a.sourceSub(it)
	}
	status := a.tr("Picture hidden", "画面已隐藏")
	if it.shown {
		switch {
		case len(placement) > 0 && !placement[0][it]:
			status = a.tr("Outside this layout", "当前布局未显示")
		case a.firstShown() == it && (a.layout == layoutFocus || a.layout == layoutPip || a.layout == layoutHero):
			status = a.tr("Primary picture", "主画面")
		default:
			status = a.tr("Picture shown", "画面已显示")
		}
	}
	if player.Playing() {
		return status + a.tr(" · Playing", " · 播放中")
	}
	return status + a.tr(" · Paused", " · 已暂停")
}

// sourceMarks says, in a card, what the source contributes to the scene.
func (a *appState) sourceMarks(c *ui.Context, it *item) {
	if it.openErr != nil {
		pill(c, a.tr("error", "错误"), colorBad, false)
		return
	}
	if it.video != "" {
		pill(c, "PICTURE", colorAccent, false)
	}
	if it.audio != "" {
		pill(c, "SOUND", colorSound, false)
	}
}

func (a *appState) sourceCompactActions(c *ui.Context, it *item, index int) {
	key := string(itemKey(it))
	if player := it.outputPlayer(); player != nil {
		kind, icon, label := commandSourcePlay, lucide.Play(), a.tr("Play", "播放")
		if player.Playing() {
			kind, icon, label = commandSourcePause, lucide.Pause(), a.tr("Pause", "暂停")
		}
		if a.sourceInExplicitGroup(it) {
			ui.Icon(c, icon).Size(16, 16).TextColor(colorDim).
				Tooltip(a.tr("Play or pause the whole sync group", "这一路随同步组播放或暂停"))
		} else {
			a.quietIconButton(c, "source-play-"+key, icon, label, colorTextDim, func() {
				a.runCommand(command{Kind: kind, Source: itemKey(it)})
			})
		}
	}
	if it.source.ID != "" && it.player != nil && it.shown {
		a.quietIconButton(c, "source-primary-"+key, lucide.Crosshair(),
			a.tr("Make this the primary picture", "设为主画面"), colorTextDim, func() {
				a.runCommand(command{Kind: commandPrimary, Source: itemKey(it)})
			})
		if a.selected == itemKey(it) {
			label, tint := a.tr("Lock position", "锁定摆位"), colorTextDim
			if a.stageLocked(it.source.ID) {
				label, tint = a.tr("Unlock position", "解锁摆位"), colorAccent
			}
			a.quietIconButton(c, "source-lock-"+key, lucide.Lock(), label, tint, func() {
				a.toggleStageLock(it.source.ID)
			})
		}
	}
	a.sourceRenameButton(c, it)
	if it.video != "" || it.canRestoreOnDemand() || a.pictureRequested(it) {
		a.quietIconButton(c, "source-visible-"+key, a.eyeIcon(it), a.eyeTip(it), a.eyeTint(it), func() {
			a.setSelectedSource(itemKey(it))
			a.toggleVideo(index)
		})
	}
}

// sourceRenameButton is the pencil each source row carries, so a person can give
// a source their own name without leaving the list.
func (a *appState) sourceRenameButton(c *ui.Context, it *item) {
	if it.source.ID == "" {
		return
	}
	a.quietIconButton(c, "sc-rename-"+string(itemKey(it)), lucide.Pencil(),
		a.tr("Rename", "重命名"), colorDim, func() {
			a.openRenameSource(it.source.ID)
		})
}

// sourceActions is the card density's control row.
func (a *appState) sourceActions(c *ui.Context, it *item, index int) {
	ui.Row(c).Gap(spaceXs).Children(func() {
		if it.source.ID != "" && ui.Button(c.Key("card-rename-"+string(itemKey(it))), a.tr("Rename", "重命名")).Height(28).Clicked() {
			a.openRenameSource(it.source.ID)
		}
		show := a.tr("Hide", "隐藏")
		if !it.shown {
			show = a.tr("Show", "显示")
		}
		if ui.Button(c.Key("card-show-"+string(itemKey(it))), show).Height(28).Clicked() {
			a.toggleVideo(index)
		}
		if ui.Button(c.Key("card-hear-"+string(itemKey(it))), a.tr("Hear", "试听")).Height(28).Clicked() {
			a.selectAudio(it)
		}
		if it.audio != "" {
			if ui.Button(c.Key("card-allow-"+string(it.source.ID)), a.shortAllowLabel(it)).Height(28).Clicked() {
				a.runCommand(command{Kind: commandAllow, Source: it.source.ID})
			}
		}
		if it.openErr != nil {
			if ui.Button(c.Key("card-retry-"+string(itemKey(it))), a.tr("Retry", "重试")).Height(28).Clicked() {
				a.runCommand(command{Kind: commandRetry, Source: itemKey(it)})
			}
			if ui.Button(c.Key("card-reselect-"+string(itemKey(it))), a.tr("Choose address", "重新选择地址")).Height(28).Clicked() {
				a.setSelectedSource(itemKey(it))
				a.reselectSource = itemKey(it)
				a.reselectText = ""
				a.reselectProblem = ""
				a.invalidate()
			}
		}
		if ui.Button(c.Key("card-remove-"+string(itemKey(it))), a.tr("Remove", "移除")).Height(28).Clicked() {
			a.unlinkStageMember(it)
		}
	})
}

// sceneColumnBody draws the left rail. Expanded it shows the scene, the source
// list and the way into settings; folded it becomes a strip of icons, because
// Chinese labels do not fit a 64 pixel rail (see the console prototype).
func (a *appState) sceneColumnBody(c *ui.Context, expanded bool) {
	ui.Column(c).Fill().WidthPercent(100).HeightPercent(100).AlignItems(ui.Stretch).
		Children(func() {
			if !expanded {
				ui.Column(c).WidthPercent(100).Padding(spaceXs, spaceSm).Gap(spaceXs).
					AlignItems(ui.Center).Children(func() {
					if ui.Button(c.Key("rail-add"), "＋").Width(28).Height(26).
						Tooltip(a.tr("add a source", "添加来源")).Clicked() {
						a.openAddSource()
					}
					for _, it := range a.items {
						if !a.isStageMember(it) {
							continue
						}
						if ui.Button(c.Key("rail-src-"+string(itemKey(it))), "▢").Width(28).Height(26).
							Tooltip(sourceDisplayName(it)).Clicked() {
							a.setSelectedSource(itemKey(it))
							a.invalidate()
						}
						if it.shown {
							ui.Box(c).Width(6).Height(6).Radius(3).Background(colorAccent)
						}
					}
				})
				return
			}
			ui.Row(c).Padding(spaceSm, 18).Gap(spaceXs).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.tr("Scene", "场景")).FontSize(textCaption).FontWeight(600).
					TextColor(colorTextDim)
				ui.Box(c).Grow(1)
			})
			a.sceneList(c)
			ui.Box(c).Fill().Grow(1).MinHeight(0)
		})
}

// sceneList draws every scene as a row: the current one carries the accent
// dot, a press switches to it, and the cross removes it when more than one is
// left. A scene is where a different arrangement of the same sources lives, so
// the list is the only place that can bring one forward.
func (a *appState) sceneList(c *ui.Context) {
	scenes := a.session.Scenes()
	ui.Column(c).WidthPercent(100).Gap(spaceXs).Padding(0, spaceSm).Children(func() {
		for i, scene := range scenes {
			sc := scene
			current := sc.ID == a.scene
			row := ui.Row(c).WidthPercent(100).Height(36).Padding(0, 10).Gap(spaceSm).
				AlignItems(ui.Center).Radius(radiusMd).
				OnClick(func() { a.selectScene(sc.ID) })
			row = row.Background(stateFill(row.Hovered(), row.Pressed(), current))
			row.Children(func() {
				bar := ui.Box(c).Width(2).Height(14).Radius(1).Background(ui.Transparent)
				if current {
					bar = bar.Background(colorSelectedText)
				}
				label := ui.Text(c, a.sceneDisplayName(sc, i)).FontSize(textBody).
					FontWeight(500)
				if current {
					label = label.TextColor(colorSelectedText)
				} else {
					label = label.TextColor(colorTextDim)
				}
				ui.Box(c).Grow(1)
				ui.Text(c, itoa(len(sc.Video))).FontSize(textMicro).TextColor(colorDim).
					FontFeatures("tnum")
				a.iconButton(c, "scene-rename-"+string(sc.ID), lucide.Pencil(),
					a.tr("rename this scene", "重命名这个场景"), false, func() {
						a.openRenameScene(sc.ID)
					})
				if len(scenes) > 1 {
					a.iconButton(c, "scene-drop-"+string(sc.ID), lucide.X(),
						a.tr("remove this scene", "删除这个场景"), false, func() {
							a.removeScene(sc.ID)
						})
				}
			})
		}
		// A new scene is a row like the others, not a filled button under
		// them: it is the same kind of thing, so it looks the same.
		add := ui.ButtonBase(c.Key("scene-add")).WidthPercent(100).Height(36).
			Padding(0, 10).Gap(spaceSm).Justify(ui.Start).Radius(radiusMd)
		add = add.Background(stateFill(add.Hovered(), add.Pressed(), false))
		ink := colorTextDim
		if add.Hovered() {
			ink = colorText
		}
		add = add.TextColor(ink)
		add.Children(func() {
			ui.Icon(c, lucide.Plus()).Size(16, 16)
			ui.Text(c, a.tr("Add scene", "添加场景")).FontSize(textBody).FontWeight(500).TextColor(ink)
		})
		if add.Clicked() {
			a.addScene()
		}
	})
}

// selectScene makes an existing scene the one the stage draws.
func (a *appState) selectScene(id core.SceneID) {
	a.sceneMenu = false
	if id == a.scene {
		return
	}
	if _, err := a.session.Scene(id); err != nil {
		a.lastErr = safeOpenError(err)
		a.invalidate()
		return
	}
	if _, err := a.session.SetOutputScene(a.output, id); err != nil {
		a.lastErr = safeOpenError(err)
		a.invalidate()
		return
	}
	a.invalidateAlignmentRow()
	a.advanceStageGeneration()
	a.activateSceneLayout(id)
	a.reconcileStageSelection()
	a.apply()
	a.reconcileScenePlayers(id, a.stageGeneration)
	a.invalidate()
	a.saveSession()
}

// removeScene drops a scene and stays on a scene that exists.
func (a *appState) removeScene(id core.SceneID) {
	active := id == a.scene
	if active {
		scenes := a.session.Scenes()
		var next core.SceneID
		for _, scene := range scenes {
			if scene.ID != id {
				next = scene.ID
				break
			}
		}
		if next == "" {
			a.lastErr = safeOpenError(core.ErrInvalid)
			a.invalidate()
			return
		}
		if _, err := a.session.SetOutputScene(a.output, next); err != nil {
			a.lastErr = safeOpenError(err)
			a.invalidate()
			return
		}
		a.invalidateAlignmentRow()
		a.advanceStageGeneration()
		a.activateSceneLayout(next)
		a.reconcileStageSelection()
	}
	if err := a.session.RemoveScene(id); err != nil {
		a.lastErr = safeOpenError(err)
		a.invalidate()
		return
	}
	delete(a.edits, id)
	delete(a.sceneLayouts, id)
	delete(a.sceneMembers, id)
	a.forgetPendingStageEdits(id)
	if persistent := a.scenePersistentIDs[id]; persistent != "" {
		delete(a.persistentSceneIDs, persistent)
		delete(a.scenePersistentIDs, id)
	}
	delete(a.pendingBindings, id)
	for i := len(a.items) - 1; i >= 0; i-- {
		it := a.items[i]
		if it.stageOnly && !a.sourceHasStageMember(it.persistentID) {
			a.removeCatalogSource(it)
		}
	}
	a.pruneStageEdits()
	a.apply()
	if active {
		a.reconcileScenePlayers(a.scene, a.stageGeneration)
	}
	a.invalidate()
	a.saveSession()
}

// sceneRow is the single-line scene label used where only the current scene
// matters, such as the stage's own caption.
func (a *appState) sceneRow(c *ui.Context) {
	ui.Row(c).WidthPercent(100).Height(38).Padding(0, spaceMd).Gap(spaceXs).
		AlignItems(ui.Center).Background(colorPanel2).Children(func() {
		ui.Box(c).Width(6).Height(6).Radius(3).Background(colorAccent)
		ui.Text(c, a.sceneLabelText()).FontSize(textBody).TextColor(colorText).SingleLine()
		ui.Box(c).Grow(1)
		members := 0
		for _, it := range a.items {
			if a.isStageMember(it) {
				members++
			}
		}
		ui.Text(c, itoa(members)).FontSize(textMicro).TextColor(colorDim)
	})
}

// sourceSub is the second line of a source row: the shortest true account of
// what the player is doing.
func (a *appState) sourceSub(it *item) string {
	player := it.outputPlayer()
	switch {
	case it.openErr != nil:
		return a.tr("failed to open", "打开失败")
	case it.restoring:
		return a.tr("opening", "正在打开")
	case player == nil:
		return a.tr("not opened yet", "尚未打开")
	case !player.Ready():
		return a.tr("opening", "正在打开")
	case player.Buffering():
		return a.tr("buffering", "缓冲中")
	case !it.shown:
		return a.tr("off the stage", "不在舞台上")
	}
	return clock(player.Position()) + " / " + clock(player.Duration())
}

// preview is the stage page in the middle column: the layout switches, the
// picture, and the transport under it.
func (a *appState) preview(c *ui.Context, width, height float32) {
	// The P16 shell has one rail on the left and no properties column on the
	// right, so the picture may use everything after the rail and its gap.
	// Subtracting a right column that is no longer drawn was what kept the
	// canvas at half the window.
	available := width
	if width >= 900 {
		rail := a.navWidth
		if rail <= 0 {
			rail = sceneWidth
		}
		if !a.navUp {
			rail = railFoldWidth
		}
		available -= rail + spaceSm
	}
	if available < 320 {
		available = 320
	}
	// The picture keeps 16:9 before anything else, and never grows taller than
	// the room left after the bar, the transport and the status line.
	pictureCap := available * 9 / 16
	if !a.editingShell {
		pictureCap = height
	}
	// The console takes its own height out of the window; the picture must not
	// be measured against the whole window or it is drawn under the dock.
	room := height
	if a.editingShell {
		room = height - a.barHeight() - a.statusBarHeight() - 44 - 12
		if a.dockUp {
			room -= a.dockHeight
		}
	}
	if room > 120 && pictureCap > room {
		pictureCap = room
	}
	if room <= 120 {
		if room < 0 {
			room = 0
		}
		if pictureCap > room {
			pictureCap = room
		}
	}
	// The picture is 16:9, so the box that holds it is too. Without this the
	// box takes the whole width and the video is letterboxed inside it, which
	// reads as two dead columns rather than as a picture with room around it.
	pictureWidth := pictureCap * 16 / 9
	if pictureWidth > width {
		pictureWidth = width
		pictureCap = width * 9 / 16
	}
	ui.Column(c).WidthPercent(100).Grow(1).Children(func() {
		ui.Box(c).Grow(1)
		ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1)
			ui.Box(c).Width(pictureWidth).Height(pictureCap).MaxHeight(pictureCap).
				Border(1, colorLineSoft).Children(func() {
				a.stage(c)
				if a.firstShown() != nil {
					a.stageCorner(c)
				}
			})
			ui.Box(c).Grow(1)
		})
		ui.Box(c).Grow(1)
	})
	a.transportBar(c, available)
	if a.webView != nil {
		ui.Column(c).Height(300).Children(func() {
			ui.WebView(c, a.webView).Grow(1)
		})
	}
}

// stageCorner is the small cluster in the picture's top-right corner: the
// working controls that belong to the picture itself. They are icons because
// five words over a picture is what this window is trying not to be, and the
// tooltip carries the name for anyone who needs it.
func (a *appState) stageCorner(c *ui.Context) {
	ui.Row(c).Absolute().Top(spaceSm).Right(spaceSm).Gap(2).AlignItems(ui.Center).
		Padding(spaceXs, spaceXs).Radius(radiusLg).Background(colorPanel2).
		Border(1, colorLineSoft).Shadow(0, 8, 24, 0, shadowFloat).Children(func() {
		next := a.layout.next()
		a.iconButtonSized(c, "corner-layout", lucide.Grid2x2(),
			a.tr("layout: ", "布局：")+a.layoutLabel(a.layout)+a.tr(" → next ", "，下一个：")+a.layoutLabel(next),
			30, colorText, false, func() { a.setLayout(next) })
		editInk := colorText
		if a.editMode {
			editInk = colorAccent
		}
		a.iconButtonSized(c, "corner-edit", lucide.Move(),
			a.tr("edit the picture's place", "编辑画面位置"), 30, editInk, a.editMode, a.toggleStageEdit)
		ui.Box(c).Width(1).Height(18).Background(colorLineSoft)
		a.iconButtonSized(c, "corner-cinema", lucide.MonitorPlay(),
			a.tr("watch in cinema", "沉浸观看"), 30, colorText, false, func() {
				a.enterViewing(viewCinema, a.windowRef())
				a.invalidate()
			})
		a.iconButtonSized(c, "corner-full", lucide.Maximize(),
			a.tr("window full screen", "窗口全屏"), 30, colorText, false, func() {
				a.enterViewing(viewFullscreen, a.windowRef())
				a.invalidate()
			})
		if a.winW < 900 {
			a.iconButtonSized(c, "corner-props", lucide.PanelRight(),
				a.tr("properties", "属性"), 30, colorText, false, func() {
					a.drawerOpen = !a.drawerOpen
				})
		}
	})
}

// next names the arrangement a second press of the layout button reaches, so
// the button can say what it will do before it does it.
func (k layoutKind) next() layoutKind {
	for i, kind := range layoutKinds {
		if kind == k {
			return layoutKinds[(i+1)%len(layoutKinds)]
		}
	}
	return layoutFocus
}

func (a *appState) toolbar(c *ui.Context, width float32) {
	ui.Row(c).WidthPercent(100).Height(36).Padding(0, spaceSm).Gap(spaceXs).
		AlignItems(ui.Center).Children(func() {
		for _, kind := range layoutKinds {
			button := ui.Button(c.Key("layout-"+kind.String()), a.layoutLabel(kind)).
				Height(28).Padding(0, spaceSm)
			if kind == a.layout {
				button = button.Border(1, colorAccent).Background(colorPanel2)
			}
			if button.Clicked() {
				a.setLayout(kind)
			}
		}
		ui.Box(c).Grow(1)
		if note := a.layoutNote(); note != "" {
			ui.Text(c, note).FontSize(textMicro).TextColor(colorDim).SingleLine()
		}
		edit := ui.Button(c.Key("stage-edit"), a.tr("Edit", "编辑")).Height(a.controlHeight()).Padding(0, spaceSm)
		if a.editMode {
			edit = edit.Background(colorAccentSoft).TextColor(colorAccent)
		}
		if edit.Clicked() {
			a.toggleStageEdit()
		}
		if width < 900 {
			if ui.Button(c.Key("stage-props"), a.tr("Properties", "属性")).Height(a.controlHeight()).Padding(0, spaceSm).Clicked() {
				a.drawerOpen = !a.drawerOpen
			}
		}
	})
}

// layoutLabel names an arrangement in the window's language.
func (a *appState) layoutLabel(kind layoutKind) string {
	switch kind {
	case layoutFocus:
		return a.tr("Focus", "聚焦")
	case layoutSplit:
		return a.tr("Split", "分屏")
	case layoutPip:
		return a.tr("PiP", "画中画")
	case layoutGrid:
		return a.tr("Grid", "网格")
	case layoutHero:
		return a.tr("Hero", "主次")
	case layoutFree:
		return a.tr("Free", "自由布局")
	}
	return kind.label()
}

// layoutNote explains what the arrangement cannot show, instead of leaving a
// person to wonder why a source is missing from the stage.
func (a *appState) layoutNote() string {
	shown := 0
	for _, it := range a.items {
		if it.player != nil && it.shown {
			shown++
		}
	}
	if slots := a.layout.slots(); slots > 0 && shown > slots {
		return a.tr("Use Free layout to place all shown sources.", "切换到「自由布局」可摆放所有已显示的画面。")
	}
	return ""
}

// transportBar is the row a person touches most often: play, mute, reload, then
// where the picture is and how long it runs, and the way into the two watching
// modes. The position is read back from the player rather than from the shared
// clock: this row is about the picture in front of you.
func (a *appState) transportBar(c *ui.Context, width float32) {
	compact := width < transportLabelWidth
	event := a.eventTime()
	first := a.firstShown()
	plan, planErr := a.stageTransportPlan()
	if planErr != nil {
		plan = transportPlan{}
	}
	playing := a.playingFor(plan)
	transportLabel := a.transportActionLabel(plan, playing)
	transportTip := a.transportActionTooltip(plan)
	if compact && len(plan.items) != 0 {
		transportTip = transportLabel + " · " + transportTip
	}
	ui.Row(c).WidthPercent(100).Height(44).Padding(0, spaceSm).Gap(spaceSm).
		Background(colorBg).Border(0, colorBg).
		AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Gap(spaceSm).AlignItems(ui.Center).Children(func() {
				playButton := ui.ButtonBase(c.Key("transport-play")).Width(180).Height(a.controlHeight()).
					Padding(0, controlPadX).Radius(radiusMd).AlignItems(ui.Center).Shrink(0).
					AlignSelf(ui.Center).Label(transportLabel)
				if compact {
					playButton = playButton.Width(a.controlHeight()).Padding(0).Justify(ui.Center)
				}
				fill, ink := colorEnabled, colorSelectedText
				if len(plan.items) == 0 {
					fill, ink = colorPanel2, colorDim
					playButton = playButton.Disabled(true).Tooltip(transportTip)
				} else if playButton.Pressed() {
					fill, ink = colorEnabledPress, colorText
				} else if playButton.Hovered() {
					fill, ink = colorEnabledHover, colorText
				}
				if len(plan.items) != 0 {
					playButton = playButton.Tooltip(transportTip)
				}
				playButton = playButton.Background(fill).TextColor(ink)
				playIcon := lucide.Play()
				if playing {
					playIcon = lucide.Pause()
				}
				playButton.Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, playIcon).Size(14, 14).TextColor(ink)
						if !compact {
							ui.Text(c, transportLabel).FontSize(textSmall).FontWeight(500).TextColor(ink).SingleLine()
						}
					})
				})
				if playButton.Clicked() {
					if playing {
						a.runCommand(command{Kind: commandPause})
					} else {
						a.runCommand(command{Kind: commandPlay})
					}
				}
				mute := a.tr("Mute", "静音")
				muteIcon := lucide.VolumeX()
				if a.masterMute {
					mute = a.tr("Unmute", "取消静音")
					muteIcon = lucide.Volume2()
				}
				a.ghostIconButton(c, "transport-mute", mute, muteIcon, 0, compact, func() {
					a.runCommand(command{Kind: commandMasterMute})
				})
				a.ghostIconButton(c, "transport-reload", a.tr("Reload", "重载"), lucide.RotateCcw(), 0, compact, func() {
					if first != nil {
						a.runCommand(command{Kind: commandReload, Source: itemKey(first)})
					}
				})
				ui.Box(c).Width(1).Height(20).Background(colorLineSoft)
				if first != nil {
					name := sourceDisplayName(first)
					ui.Text(c, name).FontSize(textCaption).TextColor(colorTextDim).
						MinWidth(0).MaxWidth(220).SingleLine().Tooltip(name)
				}
				// The event clock only means something once the shared timeline
				// has been started. A window opened straight onto a file has not
				// started one, and printing 0.0s beside a player at 0:14 would
				// read as a stuck clock rather than as "there is no timeline yet".
				if event > 0 {
					label := formatEvent(event)
					ui.Text(c, label).FontSize(textBody).TextColor(colorText).
						FontFeatures("tnum").MinWidth(0).SingleLine().Tooltip(label)
				}
				if first != nil && first.outputPlayer() != nil {
					player := first.outputPlayer()
					ui.Text(c.Key("transport-position"), clock(player.Position())+" / "+clock(player.Duration())).
						FontSize(textBody).TextColor(colorTextDim).FontFeatures("tnum").
						NoWrap().Shrink(0).Padding(spaceSm, 0)
				}
			})
			// One way in to watching. Cinema is the windowed form; the
			// overlay inside it already offers full screen, so the workbench
			// does not need two buttons that both mean "stop editing".
			ui.Row(c).Gap(spaceSm).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Box(c).Width(1).Height(20).Background(colorLineSoft)
				a.ghostIconButton(c, "transport-cinema", a.tr("Watch", "沉浸观看"), lucide.MonitorPlay(), 104, compact, func() {
					a.enterViewing(viewCinema, a.windowRef())
				})
			})
		})
	})
}
