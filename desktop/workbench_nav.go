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

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/layout"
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
func (a *appState) shell(c *ui.Context, width, height float32) {
	narrow := width < 900
	a.winW = width
	a.frameWidth, a.frameHeight = width, height
	if !narrow {
		a.drawerOpen = false
	}
	// The source list lives in the console now. Anything that still asks for
	// the old page (a shortcut, a scenario, a settings file) lands on the stage
	// with that panel in front instead of a second copy of the list.
	if a.workspace == workspaceSources {
		a.showSourcesPanel()
	}
	ui.Column(c).Fill().Background(colorBg).Children(func() {
		a.workspaceNavigation(c, width)
		ui.Row(c).WidthPercent(100).Grow(1).AlignItems(ui.Stretch).Children(func() {
			// The scene column is a draggable rail the way a capture program
			// has one: it starts open, keeps its own width, and folds to icons.
			if !narrow && a.editingShell && a.workspace == workspaceStage {
				layout.DraggableSideNav(c, &a.navWidth, &a.navUp, layout.DraggableSideNavProps{
					MinWidth: 64, MaxWidth: 360, ShowHandleWhenCollapsed: true, Background: colorPanel,
				}, func(nav layout.SideNavState) {
					a.sceneColumnBody(c, nav.Expanded)
				})
			}
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				if a.workspace == workspaceStage {
					a.preview(c, width, height)
					a.dockArea(c)
					return
				}
				// Another page keeps the picture mounted and hidden, so the
				// media keeps running and the stage comes back current.
				a.parkedStage(c)
				a.pageBody(c, width, height)
			})
			if narrow && a.drawerOpen {
				a.drawer(c, height)
			}
		})
		// In a narrow window the console already carries the mixer, so the
		// separate strip under it would be the same controls twice.
		a.statusBar(c, width)
		if a.errorOpen {
			a.errorReport(c, width, height)
		}
		if a.pageMenu {
			a.pageMenuPanel(c, width)
		}
		if a.sceneMenu {
			a.sceneMenuPanel(c, width)
		}
		if a.addOpen {
			a.addSourceDialog(c)
		}
		if a.renameOpen {
			a.renameDialog(c)
		}
	})
}

func (a *appState) workspaceNavigation(c *ui.Context, width float32) {
	ui.Row(c).WidthPercent(100).Height(a.barHeight()).Padding(0, spaceMd).
		Gap(spaceXs).AlignItems(ui.Center).Background(colorPanel).Children(func() {
		if width < 900 {
			label := a.pageLabel(a.topWorkspacePage())
			if ui.Button(c.Key("corner-pages"), a.tr("Pages", "页面")+" · "+label).
				Height(a.controlHeight()).Padding(0, spaceSm).Clicked() {
				a.pageMenu = !a.pageMenu
			}
			if a.workspace == workspaceStage && a.editingShell {
				name := a.sceneLabelText()
				if ui.Button(c.Key("stage-scenes-menu"), name+" ▾").Height(a.controlHeight()).
					MaxWidth(200).Tooltip(a.tr("Switch scenes", "切换场景")).Clicked() {
					a.sceneMenu = !a.sceneMenu
				}
			}
			return
		}
		for _, page := range []workspace{workspaceStage, workspaceDiagnostics, workspaceSettings} {
			p := page
			button := ui.Button(c.Key("workspace-nav-"+p.title()), a.pageLabel(p)).
				Height(a.controlHeight()).Padding(0, spaceSm)
			if a.workspacePageActive(p) {
				button = button.Background(colorSelected).TextColor(colorSelectedText)
			}
			if button.Clicked() {
				if p == workspaceSettings {
					a.navigateToSettings("")
				} else {
					a.navigateWorkspace(p)
				}
			}
		}
		ui.Box(c).Grow(1)
		if a.workspace == workspaceStage && a.editingShell {
			label := a.tr("Collapse scenes", "收起场景栏")
			if !a.navUp {
				label = a.tr("Expand scenes", "展开场景栏")
			}
			a.secondaryButton(c, "stage-rail-toggle", label, 128, true, func() {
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
func (a *appState) pageBody(c *ui.Context, width, height float32) {
	ui.Box(c).Fill().Padding(spaceMd).Children(func() {
		switch a.workspace {
		case workspaceDiagnostics:
			ui.Scroll(c).Fill().WidthPercent(100).Children(func() {
				a.diagnosticsPage(c)
			})
		case workspaceSettings:
			ui.Scroll(c).Fill().WidthPercent(100).Children(func() {
				a.settingsPage(c)
			})
		case workspaceMixer:
			a.mixerPage(c)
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
func (a *appState) statusBar(c *ui.Context, width float32) {
	line := a.stripStatus()
	if a.firstShown() != nil {
		line = a.tr("ready", "就绪") + " · " + itoa(len(a.items)) + " " + a.tr("sources", "个来源")
	}
	ui.Row(c).WidthPercent(100).Height(a.statusBarHeight()).Padding(0, spaceMd).
		Gap(spaceSm).AlignItems(ui.Center).Background(colorBg).Children(func() {
		ui.Text(c, line).FontSize(textMicro).TextColor(colorDim).
			FontFeatures("tnum").SingleLine().Grow(1)
		if saveErr := a.sessionSaveError(); saveErr != "" {
			ui.Text(c, a.tr("session save failed", "会话保存失败")).
				FontSize(textMicro).TextColor(colorBad).SingleLine().Tooltip(saveErr)
		}
		if a.lastErr != nil {
			if ui.Button(c.Key("status-error"), "!").Width(22).Height(18).
				Border(1, colorBad).TextColor(colorBad).
				Tooltip(a.tr("open the error report", "打开错误报告")).Clicked() {
				a.errorOpen = true
			}
		}
		if a.importing != "" {
			ui.Text(c, a.tr("reading ", "正在读取 ")+stripSecrets(a.importing)).FontSize(textMicro).
				TextColor(colorWarn).SingleLine()
			if ui.Button(c.Key("status-cancel"), a.tr("Cancel", "取消")).Height(18).
				Padding(0, spaceXs).FontSize(textMicro).Clicked() {
				a.report(a.runCommand(command{Kind: commandCancelImport}))
			}
		}
		if a.startupRestoreCancel != nil && ui.Button(c.Key("restore-cancel"), a.tr("Cancel recovery", "取消恢复")).Height(18).
			Padding(0, spaceXs).FontSize(textMicro).Clicked() {
			a.report(a.runCommand(command{Kind: commandCancelRestore}))
		}
	})
}

// errorReport is the one place a failure is spelled out: a short sentence, the
// raw detail, and the two things a person can do about it.
func (a *appState) errorReport(c *ui.Context, width, height float32) {
	ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().
		Background(ui.RGBA(0, 0, 0, 0.55)).Children(func() {
		ui.Column(c).Width(560).MaxWidth(width-40).Padding(spaceXl).Gap(spaceMd).
			Radius(radiusLg).Background(colorPanel2).Border(1, colorLineSoft).
			Shadow(0, 20, 48, 0, shadowDialog).Children(func() {
			ui.Text(c, a.tr("Something went wrong", "出错了")).FontSize(textTitle).
				FontWeight(600).TextColor(colorText)
			ui.Text(c, a.errorShort()).FontSize(textBody).TextColor(colorText).Wrap()
			if a.lastErr != nil {
				ui.Scroll(c).WidthPercent(100).MaxHeight(140).Children(func() {
					ui.Text(c, a.lastErr.Error()).FontSize(textMicro).FontWeight(400).
						TextColor(colorDim).Wrap()
				})
			}
			ui.Row(c).Gap(spaceSm).Children(func() {
				a.secondaryButton(c, "err-diagnostics", a.tr("Open diagnostics", "打开诊断"), 0, true, func() {
					a.navigateWorkspace(workspaceDiagnostics)
					a.errorOpen = false
				})
				if a.lastErr != nil && a.importFailureErr != nil &&
					a.lastErr.Error() == a.importFailureErr.Error() && a.importRetryTarget() != "" {
					a.secondaryButton(c, "err-retry", a.tr("Retry", "重试"), 0, true, func() {
						a.retryImport()
						a.errorOpen = false
					})
				}
				ui.Box(c).Grow(1)
				a.primaryButton(c, "err-close", a.tr("Close", "关闭"), 0, true, func() {
					a.errorOpen = false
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
func (a *appState) pageMenuPanel(c *ui.Context, width float32) {
	ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).ZIndex(19).
		OnClick(func() { a.pageMenu = false })
	ui.Column(c).Absolute().Top(a.barHeight()+4).Right(12).Width(220).Padding(4).Gap(2).
		Radius(radiusCard).Background(colorPanel2).Border(1, colorLineSoft).ZIndex(20).
		Shadow(0, 8, 24, 0, shadowFloat).Children(func() {
		for _, page := range []workspace{workspaceStage, workspaceDiagnostics, workspaceSettings} {
			p := page
			button := ui.Button(c.Key("menu-"+itoa(int(p))), a.pageLabel(p)).Height(a.controlHeight()).Padding(0, spaceSm)
			if a.workspacePageActive(p) {
				button = button.Background(colorSelected).TextColor(colorSelectedText)
			}
			if button.Clicked() {
				if p == workspaceSettings {
					a.navigateToSettings("")
				} else {
					a.navigateWorkspace(p)
				}
			}
		}
		ui.Box(c).WidthPercent(100).Height(1).Background(colorLine)
		if ui.Button(c.Key("menu-quit"), a.tr("Quit MuxShift", "退出 MuxShift")).Height(a.controlHeight()).
			Padding(0, spaceSm).TextColor(colorBad).Clicked() {
			a.pageMenu = false
			if a.window != nil {
				a.window.Update(a.window.Close)
			}
		}
	})
}

// sceneMenuPanel gives a narrow window access to the scene list.
func (a *appState) sceneMenuPanel(c *ui.Context, width float32) {
	ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).ZIndex(19).
		OnClick(func() { a.sceneMenu = false })
	ui.Column(c).Absolute().Top(a.barHeight()+4).Left(spaceMd).Width(290).MaxWidth(width-2*spaceMd).
		Padding(4).Gap(2).Radius(radiusCard).Background(colorPanel2).Border(1, colorLineSoft).
		ZIndex(20).Shadow(0, 8, 24, 0, shadowFloat).Children(func() {
		ui.Scroll(c).WidthPercent(100).MaxHeight(320).Children(func() {
			a.sceneList(c)
		})
	})
}

// addSourceDialog replaces the stock modal, whose panel was drawn in the page's
// own colour and whose scrim was a 40% black that a dark page swallows: here the
// backdrop is deeper and the panel has a border, so the dialog reads as a layer.
func (a *appState) addSourceDialog(c *ui.Context) {
	ui.DialogBase(c, &a.addOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.55))
		panel = panel.Background(colorPanel2).Border(1, colorLine).Radius(radiusLg).
			Padding(spaceXl).Gap(spaceMd).Shadow(0, 20, 48, 0, shadowDialog)
		panel.Children(func() { a.addSourcePanel(c) })
	})
}
