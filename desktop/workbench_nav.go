// The workbench is arranged the way a live mixer is: a scene and source list on
// the left, the picture in the middle, and the selected source's properties with
// the audio levels on the right. Pages (sources, diagnostics, settings, mixer)
// take the middle column instead of replacing the window, so the scene list and
// the picture stay where they are.
//
// The shell folds by width, not by a pile of toggles. At 900px and up all three
// columns are drawn; below that the scene list folds into a drawer and the
// properties open over the picture; below 747px even the drawers give way to the
// picture, a bottom bar and the page menu. Nothing here is hidden without a way
// to reach it.
package main

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	// The three columns. 240 + 608 + 300 is the 1150-wide case in the review;
	// the middle column is whatever is left.
	sceneWidth      = 240
	propertiesWidth = 300
	drawerWidth     = 300

	// Kept for the scale walk and the workspace memory: the folds they describe
	// no longer decide the layout, but a saved pane name must still parse.
	topBarHeight                = 48
	statusHeight                = 26
	dockHeight                  = 168
	inspectorWidth              = 300
	railWidth                   = 240
	railFoldWidth               = 64
	inspectorAutoWidth          = 1600
	railAutoWidth               = 1600
	dockAutoHeight              = 660
	brandAutoWidth              = 760
	transportLabelWidth         = 760
	statusQuietWidth    float32 = 1280
	compactButtonWidth  float32 = 1200
)

// paneMode says whether a pane follows the window-size rule or a person's
// explicit choice. Auto is the zero value, so a state built before P15 keeps
// the automatic behaviour.
type paneMode int8

const (
	paneAuto paneMode = iota
	paneOpen
	paneClosed
)

// shown reports whether a pane is visible at this window size.
func (m paneMode) shown(autoOpen bool) bool {
	switch m {
	case paneOpen:
		return true
	case paneClosed:
		return false
	}
	return autoOpen
}

// toggled turns a press into the opposite of what is on screen.
func (m paneMode) toggled(open bool) paneMode {
	if open {
		return paneClosed
	}
	return paneOpen
}

// The shell's own sizes follow the type scale: a larger type gets taller rows
// and buttons, not text squeezed into the same box.
func (a *appState) barHeight() float32 {
	switch currentScale.name {
	case "compact":
		return 36
	case "large":
		return 48
	}
	return 40
}

func (a *appState) statusBarHeight() float32 {
	switch currentScale.name {
	case "compact":
		return 24
	case "large":
		return 28
	}
	return 26
}

// controlHeight is the height of an ordinary button or field.
func (a *appState) controlHeight() float32 {
	switch currentScale.name {
	case "compact":
		return 28
	case "large":
		return 36
	}
	return 32
}

// rowHeight is the height of one source row or one mixer channel.
func (a *appState) rowHeight() float32 {
	switch currentScale.name {
	case "compact":
		return 32
	case "large":
		return 40
	}
	return 36
}

// shell draws the whole window: bar, three columns, status, and whichever
// overlay is open.
func (a *appState) shell(sizeReader ui.Reader[ui.Size]) {
	ui.Effect(func() {
		sz := sizeReader.Get()
		a.winW = sz.Width
		a.frameWidth, a.frameHeight = sz.Width, sz.Height
		a.lastWidth, a.lastHeight = sz.Width, sz.Height
		if sz.Width >= 900 {
			a.drawerOpen = false
		}
		if a.workspace == workspaceSources {
			a.showSourcesPanel()
		}
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(colorBg)).Children(func() {
		ui.Dynamic(func() {
			a.uiRev.Get()
			sz := sizeReader.Get()
			a.workspaceNavigation(sz.Width)
		})
		ui.Row().Style(s.Width(s.Percent(100)), s.Grow(1), s.Align(s.Stretch)).Children(func() {
			// The scene column is a draggable rail the way a capture program
			// has one: it starts open, keeps its own width, and folds to icons.
			ui.Show(func() bool {
				a.uiRev.Get()
				sz := sizeReader.Get()
				return sz.Width >= 900 && a.editingShell && a.workspace == workspaceStage
			}, func() {
				draggableSideNav(a.navWidthSig, a.navUpSig, sideNavOptions{
					minWidth:   64,
					maxWidth:   360,
					background: colorPanel,
					onChange: func(w float32, open bool) {
						a.navWidth = w
						a.navUp = open
					},
				}, func(expanded bool) {
					ui.Dynamic(func() {
						a.uiRev.Get()
						a.sceneColumnBody(expanded)
					})
				})
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Width(s.Percent(100)), s.MinHeight(0)).Hidden(func() bool {
					a.uiRev.Get()
					return a.workspace != workspaceStage
				}).Children(func() {
					a.preview(sizeReader)
					a.dockArea(sizeReader)
				})
				ui.Show(func() bool {
					a.uiRev.Get()
					return a.workspace != workspaceStage
				}, func() {
					ui.Dynamic(func() {
						a.uiRev.Get()
						sz := sizeReader.Get()
						a.pageBody(sz.Width, sz.Height)
					})
				})
			})
			ui.Show(func() bool {
				a.uiRev.Get()
				sz := sizeReader.Get()
				return sz.Width < 900 && a.drawerOpen
			}, func() {
				ui.Dynamic(func() {
					a.uiRev.Get()
					sz := sizeReader.Get()
					a.drawer(sz.Height)
				})
			})
		})
		ui.Dynamic(func() {
			a.uiRev.Get()
			sz := sizeReader.Get()
			a.statusBar(sz.Width)
		})
		ui.Show(func() bool {
			a.uiRev.Get()
			return a.errorOpen
		}, func() {
			ui.Dynamic(func() {
				a.uiRev.Get()
				sz := sizeReader.Get()
				a.errorReport(sz.Width, sz.Height)
			})
		})
		ui.Show(func() bool {
			a.uiRev.Get()
			return a.pageMenu
		}, func() {
			ui.Dynamic(func() {
				a.uiRev.Get()
				sz := sizeReader.Get()
				a.pageMenuPanel(sz.Width)
			})
		})
		ui.Show(func() bool {
			a.uiRev.Get()
			return a.sceneMenu
		}, func() {
			ui.Dynamic(func() {
				a.uiRev.Get()
				sz := sizeReader.Get()
				a.sceneMenuPanel(sz.Width)
			})
		})
		a.addSourceDialog()
		a.renameDialog()
	})
}

func (a *appState) workspaceNavigation(width float32) {
	ui.Row().Style(s.Width(s.Percent(100)), s.Height(a.barHeight()), s.Padding(0, spaceMd), s.Gap(spaceXs), s.Align(s.Center), s.Background(colorPanel)).Children(func() {
		if width < 900 {
			label := a.pageLabel(a.topWorkspacePage())
			ui.Button(a.tr("Pages", "页面")+" · "+label).Key("corner-pages").
				Style(s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }), s.Padding(0, spaceSm)).OnClick(func() {
				a.pageMenu = !a.pageMenu
				a.invalidate()
			})
			if a.workspace == workspaceStage && a.editingShell {
				name := a.sceneLabelText()
				ui.Button(name+" ▾").Key("stage-scenes-menu").Style(s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }), s.MaxWidth(200)).Tooltip(a.tr("Switch scenes", "切换场景")).OnClick(func() {
					a.sceneMenu = !a.sceneMenu
					a.invalidate()
				})
			}
			return
		}
		for _, page := range []workspace{workspaceStage, workspaceDiagnostics, workspaceSettings} {
			p := page
			active := a.workspacePageActive(p)
			attrs := []s.Attr{s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }), s.Padding(0, spaceSm)}
			if active {
				attrs = append(attrs, s.Background(colorSelected), s.TextColor(colorSelectedText))
			}
			button := ui.Button(a.pageLabel(p)).Key("workspace-nav-"+p.title()).Style(attrs...)
			button.OnClick(func() {
				if p == workspaceSettings {
					a.navigateToSettings("")
				} else {
					a.navigateWorkspace(p)
				}
			})
		}
		ui.Box().Style(s.Grow(1))
		if a.workspace == workspaceStage && a.editingShell {
			label := a.tr("Collapse scenes", "收起场景栏")
			if !a.navUp {
				label = a.tr("Expand scenes", "展开场景栏")
			}
			a.secondaryButton("stage-rail-toggle", label, 128, true, func() {
				a.navUp = !a.navUp
				a.invalidate()
			})
		}
	})
}

func (a *appState) topWorkspacePage() workspace {
	if a.currentWorkspacePage() == workspaceSources {
		return workspaceStage
	}
	return a.currentWorkspacePage()
}

func (a *appState) currentWorkspacePage() workspace {
	if a.workspace == workspaceStage && a.dockUp && a.narrowDock() &&
		normalizeConsoleLayout(a.settings.ConsoleLayout) == consolePanels && a.dockShown(dockSources) && a.dockTab == 0 {
		return workspaceSources
	}
	return a.workspace
}

func (a *appState) workspacePageActive(page workspace) bool {
	if page == workspaceSources {
		return a.currentWorkspacePage() == workspaceSources
	}
	return a.workspace == page
}

func (a *appState) navigateWorkspace(page workspace) {
	a.closeMediaMenus()
	a.pageMenu = false
	a.drawerOpen = false
	if page == workspaceSources {
		a.showSourcesPanel()
		return
	}
	// Old menu, shortcut and saved-workspace routes now land on the stage
	// console, where source and mixer controls remain available.
	if page == workspaceMixer {
		a.workspace = workspaceStage
		a.dockUp = true
		delete(a.dockHidden, dockMixer)
		a.dockTab = 0
		if a.dockShown(dockSources) {
			a.dockTab++
		}
		a.invalidate()
		return
	}
	a.workspace = page
	a.invalidate()
}

func (a *appState) navigateToSettings(section string) {
	if section != "" {
		for _, available := range settingsSections {
			if available == section {
				a.settingsSection = section
				break
			}
		}
	}
	a.navigateWorkspace(workspaceSettings)
}

// pageBody draws a page in the middle column, with the padding the page's own
// rows expect.
func (a *appState) pageBody(width, height float32) {
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(spaceMd)).Children(func() {
		switch a.workspace {
		case workspaceDiagnostics:
			ui.ScrollView().Style(s.Width(s.Percent(100)), s.Height(s.Fill)).Children(func() {
				a.diagnosticsPage()
			})
		case workspaceSettings:
			ui.ScrollView().Style(s.Width(s.Percent(100)), s.Height(s.Fill)).Children(func() {
				a.settingsPage()
			})
		case workspaceMixer:
			a.mixerPage()
		}
	})
}

// stripStatus is the one-line account of the session in the bar and the status
// bar: what is playing, the event time, and how many sources are ready.
func (a *appState) stripStatus() string {
	playing := a.tr("paused", "已暂停")
	if a.playing() {
		playing = a.tr("playing", "播放中")
	}
	ready := 0
	for _, it := range a.items {
		if it.player != nil && it.shown {
			ready++
		}
	}
	snap := a.eventTime()
	return fmt.Sprintf("%s · %s · %s", playing, formatEvent(snap), itoa(len(a.items))+" "+a.tr("sources", "个来源"))
}

func (a *appState) showSourcesPanel() {
	delete(a.dockHidden, dockSources)
	a.dockUp = true
	a.dockTab = 0
	a.workspace = workspaceStage
	a.invalidate()
}

// pageLabel names a page in the window's language.
func (a *appState) pageLabel(page workspace) string {
	switch page {
	case workspaceStage:
		return a.tr("Stage", "舞台")
	case workspaceSources:
		return a.tr("Sources", "来源")
	case workspaceDiagnostics:
		return a.tr("Diagnostics", "诊断")
	case workspaceSettings:
		return a.tr("Settings", "设置")
	case workspaceMixer:
		return a.tr("Mixer", "混音器")
	}
	return a.tr("Page", "页面")
}

// statusBar is the one line that must never disappear: what the session is
// statusBar answers "is anything wrong" and nothing else when the transport
// already reads out the clock: repeating 0.0s here was the third place the same
// number appeared.
func (a *appState) statusBar(width float32) {
	line := a.stripStatus()
	if a.firstShown() != nil {
		line = a.tr("ready", "就绪") + " · " + itoa(len(a.items)) + " " + a.tr("sources", "个来源")
	}
	ui.Row().Style(s.Width(s.Percent(100)), s.Height(a.statusBarHeight()), s.Padding(0, spaceMd), s.Gap(spaceSm), s.Align(s.Center), s.Background(colorBg)).Children(func() {
		ui.Text(line).Style(s.FontSize(textMicro), s.TextColor(colorDim), s.FontFeatures("tnum"), s.SingleLine(true), s.Grow(1))
		if saveErr := a.sessionSaveError(); saveErr != "" {
			ui.Text(a.tr("session save failed", "会话保存失败")).
				Style(s.FontSize(textMicro), s.TextColor(colorBad), s.SingleLine(true)).Tooltip(saveErr)
		}
		if a.lastErr != nil {
			ui.Button("!").Key("status-error").Style(s.Width(22), s.Height(18), s.BorderWidth(1), s.BorderColor(colorBad), s.TextColor(colorBad)).
				Tooltip(a.tr("open the error report", "打开错误报告")).OnClick(func() {
				a.errorOpen = true
			})
		}
		if a.importing != "" {
			ui.Text(a.tr("reading ", "正在读取 ")+stripSecrets(a.importing)).Style(s.FontSize(textMicro), s.TextColor(colorWarn), s.SingleLine(true))
			ui.Button(a.tr("Cancel", "取消")).Key("status-cancel").Style(s.Height(18), s.Padding(0, spaceXs), s.FontSize(textMicro)).OnClick(func() {
				a.runCommand(command{Kind: commandCancelImport})
			})
		}
		ui.Show(func() bool {
			a.uiRev.Get()
			return a.startupRestoreCancel != nil
		}, func() {
			ui.Button(a.tr("Cancel recovery", "取消恢复")).Key("restore-cancel").Style(s.Height(18), s.Padding(0, spaceXs), s.FontSize(textMicro)).OnClick(func() {
				a.report(a.runCommand(command{Kind: commandCancelRestore}))
			})
		})
	})
}

// errorReport is the one place a failure is spelled out: a short sentence, the
// raw detail, and the two things a person can do about it.
func (a *appState) errorReport(width, height float32) {
	ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center), s.Background(s.RGBA(0, 0, 0, 0.55))).Children(func() {
		ui.Column().Style(s.Width(560), s.MaxWidth(width-40), s.Padding(spaceXl), s.Gap(spaceMd), s.Radius(radiusLg), s.Background(colorPanel2), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Shadow(s.BoxShadow{X: 0, Y: 20, Blur: 48, Spread: 0, Color: shadowDialog})).Children(func() {
			ui.Text(a.tr("Something went wrong", "出错了")).Style(s.FontSize(textTitle), s.FontWeight(600), s.TextColor(colorText))
			ui.Text(a.errorShort()).Style(s.FontSize(textBody), s.TextColor(colorText))
			if a.lastErr != nil {
				ui.ScrollView().Style(s.Width(s.Percent(100)), s.MaxHeight(140)).Children(func() {
					ui.Text(a.lastErr.Error()).Style(s.FontSize(textMicro), s.FontWeight(400), s.TextColor(colorDim))
				})
			}
			ui.Row().Style(s.Gap(spaceSm)).Children(func() {
				a.secondaryButton("err-diagnostics", a.tr("Open diagnostics", "打开诊断"), 0, true, func() {
					a.navigateWorkspace(workspaceDiagnostics)
					a.errorOpen = false
					a.invalidate()
				})
				if a.lastErr != nil && a.importFailureErr != nil &&
					a.lastErr.Error() == a.importFailureErr.Error() && a.importRetryTarget() != "" {
					a.secondaryButton("err-retry", a.tr("Retry", "重试"), 0, true, func() {
						a.retryImport()
						a.errorOpen = false
						a.invalidate()
					})
				}
				ui.Box().Style(s.Grow(1))
				a.primaryButton("err-close", a.tr("Close", "关闭"), 0, true, func() {
					a.errorOpen = false
					a.invalidate()
				})
			})
		})
	})
}

// errorShort is the sentence a person reads first: what failed, in one line,
// without the URL and without the Go error text.
func (a *appState) errorShort() string {
	if a.lastErr != nil && a.importFailureErr != nil && a.importFailureURI != "" && a.lastErr.Error() == a.importFailureErr.Error() {
		return a.importFailureCause(a.importFailureErr)
	}
	if a.lastErr == nil {
		return ""
	}
	msg := a.tr("The last import did not finish.", "上一次导入没有完成。")
	if a.lastCommand.Command.Kind == commandAdd && a.lastCommand.Err != nil {
		msg = a.importFailureCause(a.lastCommand.Err)
	} else {
		msg = redactSecrets(a.lastErr.Error())
	}
	return msg
}

// importFailureCause gives the report a short, localized cause. The complete
// redacted error remains visible below it for diagnosis.
func (a *appState) importFailureCause(err error) string {
	if err == nil {
		return a.tr("The source could not be opened.", "无法打开此来源。")
	}
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "404 not found"), strings.Contains(text, "not found"), strings.Contains(text, "no such file"):
		return a.tr("The file or address was not found.", "找不到此文件或地址。")
	case strings.Contains(text, "unsupported"), strings.Contains(text, "not supported"):
		return a.tr("This media format is not supported.", "不支持此媒体格式。")
	case strings.Contains(text, "timeout"), strings.Contains(text, "connection"), strings.Contains(text, "network"):
		return a.tr("The source could not be reached.", "无法连接到此来源。")
	case strings.Contains(text, "invalid"), strings.Contains(text, "malformed"):
		return a.tr("The address or media is invalid.", "地址或媒体无效。")
	default:
		return a.tr("The source could not be opened.", "无法打开此来源。")
	}
}

// pageMenuPanel is the page list and the way out of the window, in one place.
func (a *appState) pageMenuPanel(width float32) {
	ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.ZIndex(19)).
		OnClick(func() { a.pageMenu = false; a.invalidate() })
	ui.Column().Style(s.Position(s.Absolute), s.Top(a.barHeight()+4), s.Right(12), s.Width(220), s.Padding(4), s.Gap(2), s.Radius(radiusCard), s.Background(colorPanel2), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.ZIndex(20), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: shadowFloat})).Children(func() {
		for _, page := range []workspace{workspaceStage, workspaceDiagnostics, workspaceSettings} {
			p := page
			active := a.workspacePageActive(p)
			attrs := []s.Attr{s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }), s.Padding(0, spaceSm)}
			if active {
				attrs = append(attrs, s.Background(colorSelected), s.TextColor(colorSelectedText))
			}
			button := ui.Button(a.pageLabel(p)).Key("menu-"+itoa(int(p))).Style(attrs...)
			button.OnClick(func() {
				if p == workspaceSettings {
					a.navigateToSettings("")
				} else {
					a.navigateWorkspace(p)
				}
			})
		}
		ui.Box().Style(s.Width(s.Percent(100)), s.Height(1), s.Background(colorLine))
		ui.Button(a.tr("Quit MuxShift", "退出 MuxShift")).Key("menu-quit").Style(s.Height(func() s.Length { a.uiRev.Get(); return s.Px(a.controlHeight()) }), s.Padding(0, spaceSm), s.TextColor(colorBad)).OnClick(func() {
			a.pageMenu = false
			a.invalidate()
			if a.window != nil {
				a.window.Update(a.window.Close)
			}
		})
	})
}

// sceneMenuPanel gives a narrow window access to the scene list.
func (a *appState) sceneMenuPanel(width float32) {
	ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.ZIndex(19)).
		OnClick(func() { a.sceneMenu = false; a.invalidate() })
	ui.Column().Style(s.Position(s.Absolute), s.Top(a.barHeight()+4), s.Left(spaceMd), s.Width(290), s.MaxWidth(width-2*spaceMd), s.Padding(4), s.Gap(2), s.Radius(radiusCard), s.Background(colorPanel2), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.ZIndex(20), s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: shadowFloat})).Children(func() {
		ui.ScrollView().Style(s.Width(s.Percent(100)), s.MaxHeight(320)).Children(func() {
			a.sceneList()
		})
	})
}

// addSourceDialog replaces the stock modal, whose panel was drawn in the page's
// own colour and whose scrim was a 40% black that a dark page swallows: here the
// backdrop is deeper and the panel has a border, so the dialog reads as a layer.
func (a *appState) addSourceDialog() {
	ui.DialogBase(a.addOpenSig, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.55)))
		panel.Style(
			s.Background(colorPanel2), s.BorderWidth(1), s.BorderColor(colorLine),
			s.Radius(radiusLg), s.Padding(spaceXl), s.Gap(spaceMd),
			s.Shadow(s.BoxShadow{X: 0, Y: 20, Blur: 48, Spread: 0, Color: shadowDialog}),
		)
		panel.Children(func() { a.addSourcePanel() })
	})
}
