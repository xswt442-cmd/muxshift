package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
func (a *appState) sourceDot(it *item) s.Color {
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
func (a *appState) sourceEntry(it *item, index int, compact bool, placement ...map[*item]bool) {
	active := a.selected == itemKey(it)
	attrs := []s.Attr{s.Width(s.Percent(100)), s.Gap(spaceXs), s.Align(s.Center)}
	if compact {
		baseFill := colorRow
		if active {
			baseFill = colorSelected
		}
		attrs = append(attrs,
			s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.rowHeight()) }),
			s.Padding(0, 10), s.Radius(radiusMd),
			s.Background(baseFill), s.BorderWidth(1), s.BorderColor(colorRowEdge),
			s.Hover(s.Background(colorHover)),
			s.Pressed(s.Background(colorPressed)),
		)
	} else {
		attrs = append(attrs,
			s.Wrap(true), s.Gap(spaceSm), s.Padding(spaceSm, spaceMd), s.Radius(radiusCard),
			s.Background(colorPanel), s.BorderWidth(1), s.BorderColor(colorLineSoft),
		)
	}
	row := ui.Row().Key("source-row-" + string(itemKey(it))).Style(attrs...)
	if compact {
		row.OnClick(func() { a.selectStageSource(it) })
	}
	nameSize := textBody
	subSize := textMicro
	nameWeight := 500
	if compact && !active {
		nameWeight = 400
	}
	row.Children(func() {
		if !compact {
			ui.Text(itoa(index+1)).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.Width(16), s.FontFeatures("tnum"))
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
			ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Width(5), s.Height(5), s.Radius(2.5), s.Background(func() s.Color { a.uiRev.Get(); return a.sourceDot(it) }))
				ui.Text(sourceDisplayName(it)).Style(s.FontSize(nameSize), s.FontWeight(s.Weight(nameWeight)), s.TextColor(colorText), s.SingleLine(true))
				if !compact {
					a.sourceMarks(it)
				}
			})
			factsText := a.sourceSub(it)
			factsAttrs := []s.Attr{s.FontSize(subSize), s.FontWeight(400), s.TextColor(colorDim), s.SingleLine(true)}
			if compact {
				factsText = a.sourceRowStatus(it, placement)
				factsAttrs = append(factsAttrs, s.PaddingStart(13))
			}
			facts := ui.Text(factsText).Style(factsAttrs...)
			if compact {
				facts.Key("source-state-" + string(itemKey(it))).Tooltip(factsText)
			}
		})
		if compact {
			a.sourceCompactActions(it, index)
			return
		}
		a.sourceActions(it, index)
	})
	if compact && it.openErr != nil {
		ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
			ui.Button(a.tr("Retry", "重试")).Key("compact-retry-" + string(itemKey(it))).
				Style(s.Height(24)).Disabled(a.importing != "").OnClick(func() {
				a.setSelectedSource(itemKey(it))
				a.runCommand(command{Kind: commandRetry, Source: itemKey(it)})
			})
			ui.Button(a.tr("Choose address", "重新选择地址")).Key("compact-reselect-" + string(itemKey(it))).
				Style(s.Height(24)).OnClick(func() {
				a.setSelectedSource(itemKey(it))
				a.reselectSource = itemKey(it)
				a.reselectText = ""
				a.reselectProblem = ""
				a.reselectTextSig.Set("")
				a.invalidate()
			})
			ui.Button(a.tr("Remove", "移除")).Key("compact-remove-" + string(itemKey(it))).
				Style(s.Height(24)).OnClick(func() {
				a.unlinkStageMember(it)
			})
		})
	}
	if compact && a.reselectSource == itemKey(it) {
		submit := func() {
			a.reselectText = a.reselectTextSig.Peek()
			if strings.TrimSpace(a.reselectText) != "" && a.importing == "" {
				a.submitReselect(itemKey(it))
			}
		}
		ui.Row().Style(s.Width(s.Percent(100)), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
			a.field(a.reselectTextSig).
				Placeholder(`https://… .m3u8  or  C:\path\file.mp4`).
				OnSubmit(submit).
				Key("compact-reselect-input-" + string(itemKey(it))).
				Style(a.fieldStyle(s.Grow(1))...).
				Description(a.tr("Choose an address for ", "为此来源选择地址：") + sourceDisplayName(it)).
				OnChange(func() { a.reselectText = a.reselectTextSig.Peek() })
			ui.Button(a.tr("Cancel", "取消")).Key("compact-reselect-cancel").Style(s.Height(26)).OnClick(func() {
				a.reselectSource = ""
				a.reselectText = ""
				a.reselectProblem = ""
				a.reselectTextSig.Set("")
				a.invalidate()
			})
			ui.Button(a.tr("Use address", "使用地址")).Key("compact-reselect-apply").Style(s.Height(26)).OnClick(submit)
		})
		if a.reselectProblem != "" {
			ui.Text(a.reselectProblem).Style(s.FontSize(textMicro), s.TextColor(colorBad))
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
func (a *appState) sourceMarks(it *item) {
	if it.openErr != nil {
		pill(a.tr("error", "错误"), colorBad, false)
		return
	}
	if it.video != "" {
		pill("PICTURE", colorAccent, false)
	}
	if it.audio != "" {
		pill("SOUND", colorSound, false)
	}
}

func (a *appState) sourceCompactActions(it *item, index int) {
	key := string(itemKey(it))
	if player := it.outputPlayer(); player != nil {
		kind, icon, label := commandSourcePlay, iconPlay(), a.tr("Play", "播放")
		if player.Playing() {
			kind, icon, label = commandSourcePause, iconPause(), a.tr("Pause", "暂停")
		}
		if a.sourceInExplicitGroup(it) {
			ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(colorDim)).
				Tooltip(a.tr("Play or pause the whole sync group", "这一路随同步组播放或暂停"))
		} else {
			a.quietIconButton("source-play-"+key, icon, label, colorTextDim, func() {
				a.runCommand(command{Kind: kind, Source: itemKey(it)})
			})
		}
	}
	if it.source.ID != "" && it.player != nil && it.shown {
		a.quietIconButton("source-primary-"+key, iconCrosshair(),
			a.tr("Make this the primary picture", "设为主画面"), colorTextDim, func() {
				a.runCommand(command{Kind: commandPrimary, Source: itemKey(it)})
			})
		if a.selected == itemKey(it) {
			label, tint := a.tr("Lock position", "锁定摆位"), colorTextDim
			if a.stageLocked(it.source.ID) {
				label, tint = a.tr("Unlock position", "解锁摆位"), colorAccent
			}
			a.quietIconButton("source-lock-"+key, iconLock(), label, tint, func() {
				a.toggleStageLock(it.source.ID)
			})
		}
	}
	a.sourceRenameButton(it)
	if it.video != "" || it.canRestoreOnDemand() || a.pictureRequested(it) {
		a.quietIconButton("source-visible-"+key, a.eyeIcon(it), a.eyeTip(it), a.eyeTint(it), func() {
			a.setSelectedSource(itemKey(it))
			a.toggleVideo(index)
		})
	}
}

// sourceRenameButton is the pencil each source row carries, so a person can give
// a source their own name without leaving the list.
func (a *appState) sourceRenameButton(it *item) {
	if it.source.ID == "" {
		return
	}
	a.quietIconButton("sc-rename-"+string(itemKey(it)), iconPencil(),
		a.tr("Rename", "重命名"), colorDim, func() {
			a.openRenameSource(it.source.ID)
		})
}

// sourceActions is the card density's control row.
func (a *appState) sourceActions(it *item, index int) {
	ui.Row().Style(s.Gap(spaceXs)).Children(func() {
		if it.source.ID != "" {
			ui.Button(a.tr("Rename", "重命名")).Key("card-rename-"+string(itemKey(it))).Style(s.Height(28)).OnClick(func() {
				a.openRenameSource(it.source.ID)
			})
		}
		show := a.tr("Hide", "隐藏")
		if !it.shown {
			show = a.tr("Show", "显示")
		}
		ui.Button(show).Key("card-show-" + string(itemKey(it))).Style(s.Height(28)).OnClick(func() {
			a.toggleVideo(index)
		})
		ui.Button(a.tr("Hear", "试听")).Key("card-hear-" + string(itemKey(it))).Style(s.Height(28)).OnClick(func() {
			a.selectAudio(it)
		})
		if it.audio != "" {
			ui.Button(a.shortAllowLabel(it)).Key("card-allow-" + string(it.source.ID)).Style(s.Height(28)).OnClick(func() {
				a.runCommand(command{Kind: commandAllow, Source: it.source.ID})
			})
		}
		if it.openErr != nil {
			ui.Button(a.tr("Retry", "重试")).Key("card-retry-" + string(itemKey(it))).Style(s.Height(28)).OnClick(func() {
				a.runCommand(command{Kind: commandRetry, Source: itemKey(it)})
			})
			ui.Button(a.tr("Choose address", "重新选择地址")).Key("card-reselect-" + string(itemKey(it))).Style(s.Height(28)).OnClick(func() {
				a.setSelectedSource(itemKey(it))
				a.reselectSource = itemKey(it)
				a.reselectText = ""
				a.reselectProblem = ""
				a.invalidate()
			})
		}
		ui.Button(a.tr("Remove", "移除")).Key("card-remove-" + string(itemKey(it))).Style(s.Height(28)).OnClick(func() {
			a.unlinkStageMember(it)
		})
	})
}

// sceneColumnBody draws the left rail. Expanded it shows the scene, the source
// list and the way into settings; folded it becomes a strip of icons, because
// Chinese labels do not fit a 64 pixel rail (see the console prototype).
func (a *appState) sceneColumnBody(expanded bool) {
	ui.Column().Style(s.Width(s.Percent(100)), s.Height(s.Percent(100)), s.Align(s.Stretch)).
		Children(func() {
			if !expanded {
				ui.Column().Style(s.Width(s.Percent(100)), s.Padding(spaceXs, spaceSm), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
					ui.Button("＋").Key("rail-add").Style(s.Width(28), s.Height(26)).
						Tooltip(a.tr("add a source", "添加来源")).OnClick(func() {
						a.openAddSource()
					})
					for _, it := range a.items {
						if !a.isStageMember(it) {
							continue
						}
						ui.Button("▢").Key("rail-src-"+string(itemKey(it))).Style(s.Width(28), s.Height(26)).
							Tooltip(sourceDisplayName(it)).OnClick(func() {
							a.setSelectedSource(itemKey(it))
							a.invalidate()
						})
						if it.shown {
							ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(colorAccent))
						}
					}
				})
				return
			}
			ui.Row().Style(s.Padding(spaceSm, 18), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
				ui.Text(a.tr("Scene", "场景")).Style(s.FontSize(textCaption), s.FontWeight(600), s.TextColor(colorTextDim))
				ui.Box().Style(s.Grow(1))
			})
			a.sceneList()
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0))
		})
}

// sceneList draws every scene as a row: the current one carries the accent
// dot, a press switches to it, and the cross removes it when more than one is
// left. A scene is where a different arrangement of the same sources lives, so
// the list is the only place that can bring one forward.
func (a *appState) sceneList() {
	scenes := a.session.Scenes()
	ui.Column().Style(s.Width(s.Percent(100)), s.Gap(spaceXs), s.Padding(0, spaceSm)).Children(func() {
		for i, scene := range scenes {
			sc := scene
			current := sc.ID == a.scene
			baseFill := s.Transparent
			barFill := s.Transparent
			labelInk := colorTextDim
			if current {
				baseFill = colorSelected
				barFill = colorSelectedText
				labelInk = colorSelectedText
			}
			row := ui.Row().Style(
				s.Width(s.Percent(100)), s.Height(36), s.Padding(0, 10), s.Gap(spaceSm), s.Align(s.Center), s.Radius(radiusMd),
				s.Background(baseFill),
				s.Hover(s.Background(colorHover)),
				s.Pressed(s.Background(colorPressed)),
			).OnClick(func() { a.selectScene(sc.ID) })
			row.Children(func() {
				ui.Box().Style(s.Width(2), s.Height(14), s.Radius(1), s.Background(barFill))
				ui.Text(a.sceneDisplayName(sc, i)).Style(s.FontSize(textBody), s.FontWeight(500), s.TextColor(labelInk))
				ui.Box().Style(s.Grow(1))
				ui.Text(itoa(len(sc.Video))).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.FontFeatures("tnum"))
				a.iconButton("scene-rename-"+string(sc.ID), iconPencil(),
					a.tr("rename this scene", "重命名这个场景"), false, func() {
						a.openRenameScene(sc.ID)
					})
				if len(scenes) > 1 {
					a.iconButton("scene-drop-"+string(sc.ID), iconX(),
						a.tr("remove this scene", "删除这个场景"), false, func() {
							a.removeScene(sc.ID)
						})
				}
			})
		}
		add := ui.ButtonBase().Key("scene-add").Style(
			s.Width(s.Percent(100)), s.Height(36), s.Padding(0, 10), s.Gap(spaceSm), s.Justify(s.Start), s.Radius(radiusMd),
			s.Background(s.Transparent), s.TextColor(colorTextDim),
			s.Hover(s.Background(colorHover), s.TextColor(colorText)),
			s.Pressed(s.Background(colorPressed), s.TextColor(colorText)),
		)
		add.Children(func() {
			ui.Icon(iconPlus()).Style(s.Width(16), s.Height(16))
			ui.Text(a.tr("Add scene", "添加场景")).Style(s.FontSize(textBody), s.FontWeight(500))
		})
		add.OnClick(func() {
			a.addScene()
		})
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
func (a *appState) sceneRow() {
	ui.Row().Style(s.Width(s.Percent(100)), s.Height(38), s.Padding(0, spaceMd), s.Gap(spaceXs), s.Align(s.Center), s.Background(colorPanel2)).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(colorAccent))
		ui.Text(a.sceneLabelText()).Style(s.FontSize(textBody), s.TextColor(colorText), s.SingleLine(true))
		ui.Box().Style(s.Grow(1))
		members := 0
		for _, it := range a.items {
			if a.isStageMember(it) {
				members++
			}
		}
		ui.Text(itoa(members)).Style(s.FontSize(textMicro), s.TextColor(colorDim))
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

func (a *appState) previewDimensions(width, height float32) (available, pictureWidth, pictureCap float32) {
	available = width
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
	pictureCap = available * 9 / 16
	if !a.editingShell {
		pictureCap = height
	}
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
	pictureWidth = pictureCap * 16 / 9
	if pictureWidth > width {
		pictureWidth = width
		pictureCap = width * 9 / 16
	}
	return available, pictureWidth, pictureCap
}

// preview is the stage page in the middle column: the picture and transport.
func (a *appState) preview(sizeReader ui.Reader[ui.Size]) {
	ui.Column().Style(s.Width(s.Percent(100)), s.Grow(1)).Children(func() {
		ui.Box().Style(s.Grow(1))
		ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Grow(1))
			ui.Box().Style(s.Dynamic(func() s.Attr {
				a.uiRev.Get()
				sz := sizeReader.Get()
				_ = a.dockHeightSig.Get()
				_ = a.dockUpSig.Get()
				_ = a.navWidthSig.Get()
				_ = a.navUpSig.Get()
				_, pw, ph := a.previewDimensions(sz.Width, sz.Height)
				return s.Of(s.Width(pw), s.Height(ph), s.MaxHeight(ph), s.BorderWidth(1), s.BorderColor(colorLineSoft))
			})).Children(func() {
				a.stage()
				ui.Dynamic(func() {
					a.uiRev.Get()
					_ = sizeReader.Get()
					if a.firstShown() != nil {
						a.stageCorner()
					}
				})
			})
			ui.Box().Style(s.Grow(1))
		})
		ui.Box().Style(s.Grow(1))
	})
	ui.Dynamic(func() {
		a.uiRev.Get()
		sz := sizeReader.Get()
		_ = a.navWidthSig.Get()
		_ = a.navUpSig.Get()
		avail, _, _ := a.previewDimensions(sz.Width, sz.Height)
		a.transportBar(avail)
	})
	ui.Show(func() bool {
		a.uiRev.Get()
		return a.webView != nil
	}, func() {
		ui.Column().Style(s.Height(300)).Children(func() {
			ui.WebView(a.webView).Style(s.Grow(1))
		})
	})
}

// stageCorner is the small cluster in the picture's top-right corner: the
// working controls that belong to the picture itself. They are icons because
// five words over a picture is what this window is trying not to be, and the
// tooltip carries the name for anyone who needs it.
func (a *appState) stageCorner() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(spaceSm), s.Right(spaceSm), s.Gap(2), s.Align(s.Center), s.Padding(spaceXs, spaceXs), s.Radius(radiusLg), s.Background(colorPanel2), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: shadowFloat})).Children(func() {
		next := a.layout.next()
		a.iconButtonSized("corner-layout", iconGrid2x2(),
			a.tr("layout: ", "布局：")+a.layoutLabel(a.layout)+a.tr(" → next ", "，下一个：")+a.layoutLabel(next),
			30, colorText, false, func() { a.setLayout(next) })
		editInk := colorText
		if a.editMode {
			editInk = colorAccent
		}
		a.iconButtonSized("corner-edit", iconMove(),
			a.tr("edit the picture's place", "编辑画面位置"), 30, editInk, a.editMode, a.toggleStageEdit)
		ui.Box().Style(s.Width(1), s.Height(18), s.Background(colorLineSoft))
		a.iconButtonSized("corner-cinema", iconMonitorPlay(),
			a.tr("watch in cinema", "沉浸观看"), 30, colorText, false, func() {
				a.enterViewing(viewCinema, a.windowRef())
				a.invalidate()
			})
		a.iconButtonSized("corner-full", iconMaximize(),
			a.tr("window full screen", "窗口全屏"), 30, colorText, false, func() {
				a.enterViewing(viewFullscreen, a.windowRef())
				a.invalidate()
			})
		if a.winW < 900 {
			a.iconButtonSized("corner-props", iconPanelRight(),
				a.tr("properties", "属性"), 30, colorText, false, func() {
					a.drawerOpen = !a.drawerOpen
					a.invalidate()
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

func (a *appState) toolbar(width float32) {
	ui.Row().Style(s.Width(s.Percent(100)), s.Height(36), s.Padding(0, spaceSm), s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
		for _, kind := range layoutKinds {
			k := kind
			attrs := []s.Attr{s.Height(28), s.Padding(0, spaceSm)}
			if k == a.layout {
				attrs = append(attrs, s.BorderWidth(1), s.BorderColor(colorAccent), s.Background(colorPanel2))
			}
			ui.Button(a.layoutLabel(k)).Key("layout-"+k.String()).Style(attrs...).OnClick(func() {
				a.setLayout(k)
			})
		}
		ui.Box().Style(s.Grow(1))
		if note := a.layoutNote(); note != "" {
			ui.Text(note).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.SingleLine(true))
		}
		editAttrs := []s.Attr{s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }), s.Padding(0, spaceSm)}
		if a.editMode {
			editAttrs = append(editAttrs, s.Background(colorAccentSoft), s.TextColor(colorAccent))
		}
		ui.Button(a.tr("Edit", "编辑")).Key("stage-edit").Style(editAttrs...).OnClick(func() {
			a.toggleStageEdit()
		})
		if width < 900 {
			ui.Button(a.tr("Properties", "属性")).Key("stage-props").Style(s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }), s.Padding(0, spaceSm)).OnClick(func() {
				a.drawerOpen = !a.drawerOpen
				a.invalidate()
			})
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
func (a *appState) transportBar(width float32) {
	compact := width < transportLabelWidth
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
	ui.Row().Style(s.Width(s.Percent(100)), s.Height(44), s.Padding(0, spaceSm), s.Gap(spaceSm), s.Background(colorBg), s.BorderWidth(0), s.BorderColor(colorBg), s.Align(s.Center)).Children(func() {
		ui.Row().Style(s.Grow(1), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
				playAttrs := []s.Attr{
					s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }),
					s.Radius(radiusMd), s.Align(s.Center), s.NoShrink(true), s.AlignSelf(s.Center),
				}
				if compact {
					playAttrs = append(playAttrs, s.Width(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }), s.Padding(0), s.Justify(s.Center))
				} else {
					playAttrs = append(playAttrs, s.Width(180), s.Padding(0, controlPadX))
				}
				if len(plan.items) == 0 {
					playAttrs = append(playAttrs, s.Background(colorPanel2), s.TextColor(colorDim))
				} else {
					playAttrs = append(playAttrs,
						s.Background(colorEnabled), s.TextColor(colorSelectedText),
						s.Hover(s.Background(colorEnabledHover), s.TextColor(colorText)),
						s.Pressed(s.Background(colorEnabledPress), s.TextColor(colorText)),
					)
				}
				playButton := ui.ButtonBase().Key("transport-play").Style(playAttrs...).Label(transportLabel).Tooltip(transportTip)
				if len(plan.items) == 0 {
					playButton = playButton.Disabled(true)
				}
				playIcon := iconPlay()
				if playing {
					playIcon = iconPause()
				}
				playButton.Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Icon(playIcon).Style(s.Width(14), s.Height(14))
						if !compact {
							ui.Text(transportLabel).Style(s.FontSize(textSmall), s.FontWeight(500), s.SingleLine(true))
						}
					})
				})
				playButton.OnClick(func() {
					if playing {
						a.runCommand(command{Kind: commandPause})
					} else {
						a.runCommand(command{Kind: commandPlay})
					}
				})
				mute := a.tr("Mute", "静音")
				muteIcon := iconVolumeX()
				if a.masterMute {
					mute = a.tr("Unmute", "取消静音")
					muteIcon = iconVolume2()
				}
				a.ghostIconButton("transport-mute", mute, muteIcon, 0, compact, func() {
					a.runCommand(command{Kind: commandMasterMute})
				})
				a.ghostIconButton("transport-reload", a.tr("Reload", "重载"), iconRotateCcw(), 0, compact, func() {
					if first != nil {
						a.runCommand(command{Kind: commandReload, Source: itemKey(first)})
					}
				})
				ui.Box().Style(s.Width(1), s.Height(20), s.Background(colorLineSoft))
				if first != nil {
					name := sourceDisplayName(first)
					ui.Text(name).Style(s.FontSize(textCaption), s.TextColor(colorTextDim), s.MinWidth(0), s.MaxWidth(220), s.SingleLine(true)).Tooltip(name)
				}
				ui.Show(func() bool {
					a.clockRev.Get()
					a.uiRev.Get()
					return a.eventTime() > 0
				}, func() {
					label := func() string {
						a.clockRev.Get()
						a.uiRev.Get()
						return formatEvent(a.eventTime())
					}
					ui.Text(label).Style(s.FontSize(textBody), s.TextColor(colorText), s.FontFeatures("tnum"), s.MinWidth(0), s.SingleLine(true)).Tooltip(label)
				})
				ui.Show(func() bool {
					a.uiRev.Get()
					return first != nil && first.outputPlayer() != nil
				}, func() {
					ui.Text(func() string {
						a.clockRev.Get()
						a.uiRev.Get()
						if first != nil {
							if player := first.outputPlayer(); player != nil {
								return clock(player.Position()) + " / " + clock(player.Duration())
							}
						}
						return ""
					}).Key("transport-position").
						Style(s.FontSize(textBody), s.TextColor(colorTextDim), s.FontFeatures("tnum"), s.NoWrap(true), s.NoShrink(true), s.Padding(spaceSm, 0))
				})
			})
			// One way in to watching. Cinema is the windowed form; the
			// overlay inside it already offers full screen, so the workbench
			// does not need two buttons that both mean "stop editing".
			ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Box().Style(s.Width(1), s.Height(20), s.Background(colorLineSoft))
				a.ghostIconButton("transport-cinema", a.tr("Watch", "沉浸观看"), iconMonitorPlay(), 104, compact, func() {
					a.enterViewing(viewCinema, a.windowRef())
				})
			})
		})
	})
}
