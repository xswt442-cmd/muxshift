// P10: the four viewing states. A person edits in the workbench and watches in
// cinema, full screen or a small compact window. The states are orthogonal to
// the scene layout and to the pages: nothing here changes which source the
// scene shows, which sounds it plays, or how the players are timed.
package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type viewingMode int8

const (
	viewWorkbench viewingMode = iota
	viewCinema
	viewFullscreen
	viewCompact
)

// viewingModes is the order the page reports, so a log line reads the same way
// twice.
var viewingModes = []viewingMode{viewWorkbench, viewCinema, viewFullscreen, viewCompact}

func (m viewingMode) String() string {
	switch m {
	case viewCinema:
		return "cinema"
	case viewFullscreen:
		return "fullscreen"
	case viewCompact:
		return "compact"
	default:
		return "workbench"
	}
}

// editing says whether the mode lays the workbench out. Only the workbench does:
// the other three are for watching, so their carriers are a picture and a small
// overlay instead of a page.
func (m viewingMode) editing() bool { return m == viewWorkbench }

// viewingWindow is the part of the window the state machine touches. It is an
// interface so the transitions can be tested without opening a window; mygo's
// *Window already satisfies it.
type viewingWindow interface {
	Bounds() mygo.Rectangle
	SetBounds(mygo.Rectangle)
	IsMaximized() bool
	Maximize()
	Unmaximize()
	SetFullScreen(bool)
	IsFullScreen() bool
	SetAlwaysOnTop(bool)
}

// viewingSaved is everything a viewing mode overwrites, remembered so leaving
// puts the window back where the person left it. The bool says a save exists;
// entering from another viewing mode keeps the original one.
type viewingSaved struct {
	saved      bool
	bounds     mygo.Rectangle
	maximized  bool
	fullscreen bool
	onTop      bool
	workspace  workspace
	rail       paneMode
	inspector  paneMode
	dock       paneMode
}

// compactSize is the window size compact mode opens at, in DIP. It is a
// fraction of the workbench, with a floor: a smaller window would letterbox a
// 16:9 picture into a stripe.
func compactSize(saved mygo.Rectangle) mygo.Rectangle {
	// Two fifths of the workbench, within limits: a maximized window would
	// otherwise give a "small" window a metre across, and a nearly square one
	// would give a strip too small to hold the overlay.
	width := clampInt(saved.Width*2/5, 420, 720)
	height := clampInt(saved.Height*2/5, 236, 460)
	return mygo.Rectangle{X: saved.X + 40, Y: saved.Y + 40, Width: width, Height: height}
}

// enterViewing switches to a watching mode, saving the workbench state the first
// time. Entering the mode already in use does nothing, so a repeated keypress or
// double click cannot save the viewing geometry as if it were the workbench.
func (a *appState) enterViewing(mode viewingMode, w viewingWindow) {
	if w == nil || mode == viewWorkbench || a.viewing == mode {
		return
	}
	if a.viewing == viewWorkbench {
		a.savedForViewing = viewingSaved{
			saved:      true,
			bounds:     w.Bounds(),
			maximized:  w.IsMaximized(),
			fullscreen: w.IsFullScreen(),
			onTop:      a.onTop,
			workspace:  a.workspace,
			rail:       a.rail,
			inspector:  a.inspector,
			dock:       a.dock,
		}
	}
	if mode == viewFullscreen && a.viewing != viewFullscreen {
		a.viewingReturn = a.viewing
	}
	previous := a.viewing
	a.viewing = mode
	// Entering a mode shows the overlay once, then it must fade on its own.
	// Setting the flag without arming the timer leaves the bar on screen
	// forever for anyone who clicks a button and then stops moving the mouse.
	a.showControls()
	switch mode {
	case viewFullscreen:
		w.SetFullScreen(true)
	case viewCinema:
		if previous == viewWorkbench {
			break
		}
		if w.IsFullScreen() {
			w.SetFullScreen(false)
		}
		if a.onTop != a.savedForViewing.onTop {
			a.onTop = a.savedForViewing.onTop
			w.SetAlwaysOnTop(a.onTop)
		}
		if a.savedForViewing.maximized {
			w.Maximize()
		} else if a.savedForViewing.saved {
			w.SetBounds(a.savedForViewing.bounds)
		}
	case viewCompact:
		if w.IsFullScreen() {
			w.SetFullScreen(false)
		}
		if w.IsMaximized() {
			w.Unmaximize()
		}
		w.SetBounds(compactSize(a.savedForViewing.bounds))
	}
	a.invalidate()
}

// leaveViewing returns to the workbench and undoes everything a viewing mode
// did to the window. It is safe to call from the workbench: nothing is restored
// that was never saved.
func (a *appState) leaveViewing(w viewingWindow) {
	if w == nil {
		return
	}
	if !a.savedForViewing.saved {
		a.viewing = viewWorkbench
		return
	}
	saved := a.savedForViewing
	a.viewing = viewWorkbench
	if w.IsFullScreen() {
		w.SetFullScreen(false)
	}
	w.SetAlwaysOnTop(saved.onTop)
	a.onTop = saved.onTop
	if saved.maximized {
		// The window was maximized when the person started watching, so the
		// way back is the maximize state, not the rectangle it happened to
		// report while maximized.
		w.Maximize()
	} else {
		w.SetBounds(saved.bounds)
	}
	a.workspace = saved.workspace
	a.rail = saved.rail
	a.inspector = saved.inspector
	a.dock = saved.dock
	a.savedForViewing = viewingSaved{}
	a.stopControlsTimer()
	a.invalidate()
}

// toggleFullscreen is the F11 key and the double click: from any watching mode
// it goes to full screen, and from full screen it goes back to the mode the
// person was watching in (cinema, or the workbench).
// toggleFullscreen goes full screen from wherever the viewer is, and comes
// back to that same mode. The spec asks for "the previous non-full-screen
// mode, geometry and panels", so Esc in a full screen entered from cinema
// must not dump the viewer into the workbench.
func (a *appState) toggleFullscreen(w viewingWindow) {
	if a.viewing == viewFullscreen {
		a.leaveFullscreen(w)
		return
	}
	a.enterViewing(viewFullscreen, w)
}

// leaveFullscreen returns to the mode that was showing before the full
// screen. From the workbench that is the way out of watching altogether.
func (a *appState) leaveFullscreen(w viewingWindow) {
	if w == nil {
		return
	}
	back := a.viewingReturn
	a.viewingReturn = viewWorkbench
	if back == viewWorkbench || back == viewFullscreen {
		a.leaveViewing(w)
		return
	}
	a.viewing = back
	if w.IsFullScreen() {
		w.SetFullScreen(false)
	}
	a.showControls()
	a.invalidate()
}

// toggleOnTop is compact mode's own switch: the small window is easy to lose
// behind the browser the stream came from. Leaving compact restores whatever
// the window had before, so the switch never outlives the mode that offered it.
func (a *appState) toggleOnTop(w viewingWindow) {
	if w == nil {
		return
	}
	a.onTop = !a.onTop
	w.SetAlwaysOnTop(a.onTop)
	a.invalidate()
}

// controlsIdle is how long the overlay stays after the pointer's last move.
const controlsIdle = 2500 * time.Millisecond

// notePointer records a pointer position and keeps the overlay awake when the
// pointer moved. It reports whether this was a move, so the caller can avoid
// scheduling a second hide timer.
func (a *appState) notePointer(x, y float32) bool {
	moved := !a.pointerKnown ||
		x < a.pointerX-2 || x > a.pointerX+2 ||
		y < a.pointerY-2 || y > a.pointerY+2
	a.pointerX, a.pointerY, a.pointerKnown = x, y, true
	if !moved {
		return false
	}
	a.showControls()
	return true
}

// showControls wakes the overlay and arms one hide timer. The token makes an
// older timer harmless when the pointer moved again in the meantime.
func (a *appState) showControls() {
	a.showControlsFor(controlsIdle)
}

// showControlsFor is the timer seam used by the idle regression test. The
// production path above always uses controlsIdle.
func (a *appState) showControlsFor(idle time.Duration) {
	if a.closed {
		return
	}
	a.controlsShown = true
	a.controlsAt = time.Now()
	a.idleTick++
	tick := a.idleTick
	a.armControlsTimer(idle, func() {
		if a.viewing.editing() || a.idleTick != tick {
			return
		}
		// A pointer resting on the bar is not idle: hiding the button under
		// the cursor would be a trap, not a tidy screen.
		if a.controlsHovered || a.controlsFocused {
			a.armControlsTimer(idle, func() { a.hideControls(tick) })
			return
		}
		a.hideControls(tick)
	})
}

// hideControls takes the overlay away unless a newer wake-up exists.
func (a *appState) hideControls(tick uint64) {
	if a.idleTick != tick || a.viewing.editing() {
		return
	}
	if a.controlsHovered || a.controlsFocused {
		return
	}
	a.controlsShown = false
	a.invalidate()
}

// viewingView draws a watching mode: the picture filling the window, and the
// overlay of controls that the workbench would otherwise carry.
func (a *appState) viewingView() {
	c := ui.Current()
	sizeReader := c.Size()
	outer := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(colorBg))
	outer.Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.stage()
		})
		ui.Show(func() bool {
			a.uiRev.Get()
			return a.lastErr != nil
		}, func() {
			a.viewingError()
		})
		ui.Show(func() bool {
			a.uiRev.Get()
			return a.controlsShown || a.controlsHovered || a.controlsFocused
		}, func() {
			ui.Dynamic(func() {
				a.uiRev.Get()
				sz := sizeReader.Get()
				a.lastWidth, a.lastHeight = sz.Width, sz.Height
				bar := a.viewingControls(sz.Width, sz.Height)
				bar.OnHover(func(in bool) {
					a.controlsHovered = in
				})
				ui.Effect(func() {
					a.uiRev.Get()
					a.controlsFocused = bar.FocusWithin()
				})
			})
		})
	})
	outer.OnPointerMove(func(x, y float32) {
		a.notePointer(x, y)
	})
	outer.OnPointer(func(e ui.PointerEvent) {
		if e.Kind == ui.PointerPress && e.Clicks == 2 {
			a.toggleFullscreen(a.windowRef())
		}
	})
}

// windowRef is the window the state machine drives. It is nil in tests that only
// exercise the view, which is why every transition above takes the interface.
func (a *appState) windowRef() viewingWindow {
	if a.window == nil {
		return nil
	}
	return a.window
}

// viewingError keeps the newest error readable while the workbench is away. It
// repeats what statusBar says, with the same dismiss, because a viewer who
// cannot see the failure cannot decide whether to keep watching.
func (a *appState) viewingError() {
	ui.Row().Style(
		s.Position(s.Absolute), s.Top(func() s.Length { a.uiRev.Get(); return s.Px(a.space(10, 10)) }),
		s.Left(s.Percent(2)), s.Right(s.Percent(2)),
		s.Padding(a.space(8, 12)), s.Radius(radiusMd), s.Background(colorPanel2),
		s.Align(s.Center), s.Gap(spaceSm),
	).Children(func() {
		ui.Icon(iconAlertTriangle()).Style(s.Width(16), s.Height(16), s.TextColor(colorBad))
		ui.Text(func() string { a.uiRev.Get(); return a.errorShort() }).Style(s.FontSize(textSmall), s.TextColor(colorText), s.SingleLine(true), s.Grow(1))
		dismiss := ui.ButtonBase().Key("view-dismiss").Style(
			s.Height(24), s.Padding(0, spaceSm), s.Radius(radiusMd), s.Align(s.Center),
			s.Background(s.Transparent), s.TextColor(colorTextDim),
			s.Hover(s.Background(colorHover), s.TextColor(colorText)),
			s.Pressed(s.Background(colorPressed), s.TextColor(colorText)),
		)
		dismiss.Children(func() {
			ui.Text(a.tr("Dismiss", "关闭")).Style(s.FontSize(textSmall), s.FontWeight(500), s.SingleLine(true))
		})
		dismiss.Tooltip(a.tr("hides the message; the log keeps it", "只隐藏这条消息，日志里仍然保留")).
			OnClick(func() {
				a.dismissError()
				a.showControls()
			})
	})
}

// viewingControls is the overlay: the few actions a viewer needs, laid on top of
// the picture instead of in a row that permanently costs height.
func (a *appState) viewingControls(width, height float32) ui.Element {
	narrow := width < 700
	attrs := []s.Attr{
		s.Position(s.Absolute),
		s.Bottom(func() s.Length { a.uiRev.Get(); return s.Px(a.space(18, 18)) }),
		s.Padding(a.space(6, 6), a.space(10, 14)),
		s.Gap(spaceSm), s.Align(s.Center), s.Radius(radiusLg),
		s.BorderWidth(1), s.BorderColor(colorLine), s.Background(colorPanel2), s.ZIndex(10),
	}
	if narrow {
		attrs = append(attrs, s.Left(s.Percent(2)), s.Right(s.Percent(2)), s.Wrap(true), s.Gap(a.space(4, 4)))
	} else {
		attrs = append(attrs, s.Left(s.Percent(50)), s.TranslatePercent(-50, 0))
	}
	bar := ui.Row().Style(attrs...)
	bar.Children(func() {
		first := a.focusControls
		a.focusControls = false
		plan, planErr := a.stageTransportPlan()
		if planErr != nil {
			plan = transportPlan{}
		}
		playing := a.playingFor(plan)
		label := a.transportActionLabel(plan, playing)
		play := ui.Button(label).Key("view-play").Style(s.Width(180), s.Height(a.controlHeight()-2)).
			Tooltip(a.transportActionTooltip(plan))
		if len(plan.items) == 0 {
			play = play.Disabled(true)
		}
		if first {
			play = play.AutoFocus()
		}
		play.OnClick(func() {
			kind := commandPlay
			if playing {
				kind = commandPause
			}
			a.report(a.runCommand(command{Kind: kind}))
			a.showControls()
		})
		ui.Dynamic(func() {
			a.uiRev.Get()
			if main := a.firstShown(); main != nil {
				muted := a.sourceMuted(main)
				muteText := a.tr("Mute", "静音")
				if muted {
					muteText = a.tr("Unmute", "取消静音")
				}
				ui.Button(muteText).Key("view-mute").Style(s.Width(88), s.Height(a.controlHeight()-2)).Disabled(main.audio == "").OnClick(func() {
					a.report(a.runCommand(command{Kind: commandMute, Source: main.source.ID}))
					a.showControls()
				})
			}
		})
		ui.Box().Style(s.Width(1), s.Height(20), s.Background(colorLine), s.Padding(0, a.space(2, 6)))
		ui.Text(func() string {
			a.clockRev.Get()
			a.uiRev.Get()
			if main := a.firstShown(); main != nil {
				if entry := a.entryOf(main); entry.Player {
					return formatEvent(entry.Position)
				}
			}
			return ""
		}).Style(s.FontSize(textSmall), s.TextColor(colorTextDim), s.FontFeatures("tnum"))
		ui.Box().Style(s.Width(1), s.Height(20), s.Background(colorLine), s.Padding(0, a.space(2, 6)))
		ui.Show(func() bool {
			a.uiRev.Get()
			return a.viewing == viewCompact
		}, func() {
			onTop := func() string {
				a.uiRev.Get()
				if a.onTop {
					return a.tr("Pinned", "已置顶")
				}
				return a.tr("On top", "置顶")
			}
			ui.Button(onTop).Key("view-ontop").Style(s.Width(96), s.Height(a.controlHeight()-2)).OnClick(func() {
				a.toggleOnTop(a.windowRef())
				a.showControls()
			})
		})
		ui.Show(func() bool {
			a.uiRev.Get()
			return a.viewing == viewCinema || a.viewing == viewFullscreen
		}, func() {
			ui.Button(a.tr("Small", "小窗")).Key("view-small").Style(s.Width(72), s.Height(a.controlHeight()-2)).
				Tooltip(a.tr("a small window that can stay on top", "一个可以置顶的小窗口")).
				OnClick(func() {
					a.enterViewing(viewCompact, a.windowRef())
				})
		})
		fullLabel := a.tr("Window full screen", "窗口全屏")
		backLabel := a.tr("Back to editing", "回到编辑")
		fullWidth, backWidth := float32(104), float32(124)
		if narrow {
			fullLabel, fullWidth = a.tr("Full", "全屏"), 64
			backLabel, backWidth = a.tr("Back", "返回"), 64
		}
		ui.Button(fullLabel).Key("view-full").Style(s.Width(fullWidth), s.Height(a.controlHeight()-2)).
			Tooltip(a.tr("F11 or a double click does the same", "F11 或双击画面也可以")).
			OnClick(func() {
				a.toggleFullscreen(a.windowRef())
				a.showControls()
			})
		ui.Button(backLabel).Key("view-back").Style(s.Width(backWidth), s.Height(a.controlHeight()-2)).
			Tooltip(a.tr("Esc returns to the workbench", "Esc 回到工作台")).
			OnClick(func() {
				a.leaveViewing(a.windowRef())
			})
	})
	return bar
}

// viewingShortcuts are the keys that work while a picture fills the window.
func (a *appState) viewingShortcuts() {
	c := ui.Current()
	canAct := func() bool {
		return !a.closed && a.probe == nil && !a.viewing.editing() && !c.FocusTakesText()
	}
	ui.Shortcut(0, ui.KeyF11, func() {
		if canAct() {
			a.toggleFullscreen(a.windowRef())
		}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		if !canAct() {
			return
		}
		if a.viewing == viewFullscreen {
			a.leaveFullscreen(a.windowRef())
			return
		}
		a.leaveViewing(a.windowRef())
	})
	ui.Shortcut(0, ui.KeySpace, func() {
		if !canAct() {
			return
		}
		plan, err := a.stageTransportPlan()
		if err != nil || len(plan.items) == 0 {
			return
		}
		kind := commandPlay
		if a.playingFor(plan) {
			kind = commandPause
		}
		a.report(a.runCommand(command{Kind: kind}))
		a.showControls()
	})
	ui.Shortcut(0, ui.KeyTab, func() {
		if !canAct() {
			return
		}
		if !a.controlsShown {
			a.showControls()
			a.focusControls = true
			a.invalidate()
		}
	})
	ui.Shortcut(0, ui.KeyM, func() {
		if !canAct() {
			return
		}
		it := a.firstShown()
		if it == nil || it.player == nil || it.audio == "" {
			return
		}
		a.report(a.runCommand(command{Kind: commandMute, Source: it.source.ID}))
		a.showControls()
	})
	ui.Shortcut(0, ui.KeyUp, func() {
		if canAct() {
			a.stepVolume(0.05)
		}
	})
	ui.Shortcut(0, ui.KeyDown, func() {
		if canAct() {
			a.stepVolume(-0.05)
		}
	})
}

// stepVolume nudges the volume of the picture being watched. The workbench has
// sliders for this; a watching mode has no room for them, so the arrow keys
// are the equivalent.
func (a *appState) stepVolume(delta float32) {
	it := a.firstShown()
	if it == nil || it.player == nil || it.audio == "" || !a.routed(it) {
		return
	}
	level := a.shownLevel(it) + float64(delta)
	if level < 0 {
		level = 0
	}
	if level > 1 {
		level = 1
	}
	a.report(a.runCommand(command{Kind: commandVolume, Source: it.source.ID, Volume: level}))
	a.showControls()
}

// firstShown is the source the watching keys act on: the first one the scene
// shows, because a watching mode draws whoever the scene shows.
func (a *appState) firstShown() *item {
	for _, id := range a.layoutTaken {
		if it := a.find(id); it != nil && it.shown && it.player != nil {
			return it
		}
	}
	for _, it := range a.items {
		if it.shown && it.player != nil {
			return it
		}
	}
	return nil
}

// viewingLabel is the top bar's word for the current mode.
func (a *appState) viewingLabel() string {
	if a.viewing == viewWorkbench {
		return "watch"
	}
	return fmt.Sprintf("%s · back", a.viewing.String())
}
