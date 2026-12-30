package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core"
)

// status is one player's state as a line, so the window reports what actually
// happened: an opening error, buffering, or the position it reached.
func status(it *item) string {
	var playerErr error
	if it.player != nil {
		playerErr = it.player.Err()
	}
	switch {
	case it.openErr != nil:
		return "error: " + it.openErr.Error()
	case it.player == nil:
		return "not shown yet"
	case playerErr != nil:
		return "error: " + redactSecrets(playerErr.Error())
	case !it.player.Ready():
		return "opening"
	case it.player.Buffering():
		return "buffering"
	}
	return fmt.Sprintf("%s / %s", clock(it.player.Position()), clock(it.player.Duration()))
}

// clock is a duration as minutes and seconds.
func clock(d time.Duration) string {
	sec := int(d.Round(time.Second) / time.Second)
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// view mounts the window's retained interface once and reacts to signals.
func (a *appState) view() {
	c := ui.Current()
	a.uiCtx = c
	defer a.signalFrame()
	if a.closed {
		return
	}
	if a.probe != nil {
		a.probe.view()
		return
	}
	ui.Effect(func() {
		a.uiRev.Get()
		if a.zoom > 0 {
			c.SetZoom(a.zoom)
		}
		a.detectLocale(c.Locale())
		a.syncAppearance()
		c.SetTheme(muxshiftTheme())
	})
	sizeReader := c.Size()
	ui.Effect(func() {
		sz := sizeReader.Get()
		a.lastWidth, a.lastHeight = sz.Width, sz.Height
	})
	ui.Show(func() bool {
		a.uiRev.Get()
		return !a.viewing.editing()
	}, func() {
		a.viewingShortcuts()
		a.viewingView()
	})
	ui.Show(func() bool {
		a.uiRev.Get()
		return a.viewing.editing()
	}, func() {
		a.registerWorkbenchShortcuts(c)
		a.shell(sizeReader)
	})
}

func (a *appState) registerWorkbenchShortcuts(c *ui.Context) {
	canAct := func() bool {
		if a.closed || a.probe != nil || !a.viewing.editing() {
			return false
		}
		typing := c.FocusTakesText()
		if typing && !a.keysTyping {
			a.typingEdges++
		}
		a.keysTyping = typing
		a.keysSeen++
		return !typing && !a.addOpen && !a.renameOpen && !a.errorOpen
	}
	ui.Shortcut(ui.Ctrl, ui.KeyS, func() {
		if canAct() {
			a.shortcutCommand(commandShow)
		}
	})
	ui.Shortcut(ui.Ctrl, ui.KeyH, func() {
		if canAct() {
			a.shortcutCommand(commandHear)
		}
	})
	ui.Shortcut(ui.Ctrl, ui.KeyR, func() {
		if canAct() {
			a.shortcutCommand(commandRetry)
		}
	})
	ui.Shortcut(ui.Ctrl, ui.Key1, func() {
		if canAct() {
			a.navigateWorkspace(workspaceStage)
		}
	})
	ui.Shortcut(ui.Ctrl, ui.Key2, func() {
		if canAct() {
			a.navigateWorkspace(workspaceDiagnostics)
		}
	})
	ui.Shortcut(ui.Ctrl, ui.Key3, func() {
		if canAct() {
			a.navigateToSettings("")
		}
	})
	ui.Shortcut(0, ui.KeyF11, func() {
		if canAct() {
			a.enterViewing(viewFullscreen, a.windowRef())
		}
	})
	ui.Shortcut(0, ui.KeyLeft, func() {
		if canAct() {
			a.nudgeSelected(-nudgeStep, 0)
		}
	})
	ui.Shortcut(0, ui.KeyRight, func() {
		if canAct() {
			a.nudgeSelected(nudgeStep, 0)
		}
	})
	ui.Shortcut(0, ui.KeyUp, func() {
		if canAct() {
			a.nudgeSelected(0, -nudgeStep)
		}
	})
	ui.Shortcut(0, ui.KeyDown, func() {
		if canAct() {
			a.nudgeSelected(0, nudgeStep)
		}
	})
	ui.Shortcut(ui.Shift, ui.KeyLeft, func() {
		if canAct() {
			a.nudgeSelected(-nudgeStepFast, 0)
		}
	})
	ui.Shortcut(ui.Shift, ui.KeyRight, func() {
		if canAct() {
			a.nudgeSelected(nudgeStepFast, 0)
		}
	})
	ui.Shortcut(ui.Shift, ui.KeyUp, func() {
		if canAct() {
			a.nudgeSelected(0, -nudgeStepFast)
		}
	})
	ui.Shortcut(ui.Shift, ui.KeyDown, func() {
		if canAct() {
			a.nudgeSelected(0, nudgeStepFast)
		}
	})
}

// stagePictures is the list of sources the stage draws in this frame: the ones
// the scene shows, in the order the layout places them. A layout that holds
// fewer pictures than the scene shows keeps the extra ones off the stage — it
// never draws the same picture twice to fill a slot.
func (a *appState) stagePictures() []*item {
	var shown []*item
	for _, it := range a.items {
		if it.player != nil && it.shown {
			shown = append(shown, it)
		}
	}
	if len(shown) == 0 {
		return nil
	}
	// The order a person asked for wins; sources not named there follow in
	// scene order, so a scene edited elsewhere still has an order.
	if len(a.layoutTaken) > 0 {
		ordered := make([]*item, 0, len(shown))
		taken := map[*item]bool{}
		for _, id := range a.layoutTaken {
			for _, it := range shown {
				if it.source.ID != id || taken[it] {
					continue
				}
				ordered = append(ordered, it)
				taken[it] = true
			}
		}
		for _, it := range shown {
			if !taken[it] {
				ordered = append(ordered, it)
			}
		}
		shown = ordered
	}
	if max := a.layout.slots(); max > 0 && len(shown) > max {
		shown = shown[:max]
	}
	return shown
}

// setLayout switches the stage arrangement. The scene, the players, the sound
// and the shared clock are untouched: a layout only says where pictures sit.
func (a *appState) setLayout(kind layoutKind) {
	if a.layout == kind {
		return
	}
	a.layout = kind
	a.invalidate()
	a.saveSession()
}

// setPrimary puts a source first in the arrangement, so the layout that has one
// large slot — pip and hero — gives it to that source. The rest keep the order
// the scene already has.
func (a *appState) setPrimary(id core.SourceID) {
	reference := a.syncReference()
	defer a.invalidateChangedAlignmentReference(reference)
	primary := a.itemOf(id)
	if primary == nil {
		return
	}
	if primary.persistentID == "" {
		primary.persistentID = a.nextPersistentSourceID()
	}
	order := a.captureSceneLayout().LayoutOrder
	taken := []core.SourceID{id}
	for _, it := range a.items {
		if it.source.ID != id && it.player != nil && it.shown {
			taken = append(taken, it.source.ID)
		}
	}
	a.layoutTaken = taken
	a.pendingLayoutOrder = append([]string{primary.persistentID}, removeString(order, primary.persistentID)...)
	a.projectLayoutOrder()
	a.invalidate()
	a.saveSession()
}

type videoSlot struct {
	ptr    uintptr
	player *ui.VideoPlayer
}

func equalVideoSlots(a, b []videoSlot) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ptr != b[i].ptr {
			return false
		}
	}
	return true
}

func (a *appState) syncVideoSlots() {
	if a.videoSlots == nil {
		return
	}
	var slots []videoSlot
	seen := make(map[uintptr]struct{})
	add := func(p *ui.VideoPlayer) {
		if p == nil {
			return
		}
		ptr := uintptr(unsafe.Pointer(p))
		if _, ok := seen[ptr]; ok {
			return
		}
		seen[ptr] = struct{}{}
		slots = append(slots, videoSlot{ptr: ptr, player: p})
	}
	for _, it := range a.items {
		if it.player == nil {
			continue
		}
		if it.swap != nil {
			add(it.swap.player)
		}
		if it.previous != nil {
			add(rawPlayer(it.previous))
		}
		if pending := a.pendingSeekPlayer(it); pending != nil {
			add(rawPlayer(pending))
		}
		add(rawPlayer(it.player))
	}
	a.videoSlots.Set(slots)
}

func (a *appState) videoSlotOwner(p *ui.VideoPlayer) (it *item, isPrevious bool) {
	for _, cand := range a.items {
		if cand.player == nil {
			continue
		}
		if cand.swap != nil && cand.swap.player == p {
			return cand, false
		}
		if cand.previous != nil && rawPlayer(cand.previous) == p {
			return cand, true
		}
		if pending := a.pendingSeekPlayer(cand); pending != nil && rawPlayer(pending) == p {
			return cand, false
		}
		if rawPlayer(cand.player) == p {
			return cand, false
		}
	}
	return nil, false
}

// stage draws every player in one retained box. Players stay mounted in ui.For
// keyed by pointer identity and update their geometry reactively.
func (a *appState) stage() {
	stage := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Radius(radiusLg), s.BorderWidth(1), s.BorderColor(colorLine), s.Background(colorPanel))
	stageSize := stage.Size()
	ui.Effect(func() {
		sz := stageSize.Get()
		a.stageW, a.stageH = sz.Width, sz.Height
	})
	stage.Children(func() {
		ui.For(a.videoSlots, func(slot videoSlot) uintptr { return slot.ptr }, func(slot videoSlot) {
			el := ui.Video(slot.player).Fit(ui.Contain).IgnoreInput(true)
			el.Hidden(func() bool {
				a.uiRev.Get()
				it, isPrev := a.videoSlotOwner(slot.player)
				if it == nil {
					return true
				}
				if isPrev {
					return false
				}
				return !it.shown
			})
			el.Style(s.Dynamic(func() s.Attr {
				a.uiRev.Get()
				sz := stageSize.Get()
				a.stageW, a.stageH = sz.Width, sz.Height
				it, _ := a.videoSlotOwner(slot.player)
				geometry := a.stageGeometry()
				placed := map[*item]slotRect{}
				shownCount := len(geometry)
				for i, spot := range geometry {
					placed[spot.item] = slotRect{
						left:   spot.box.X * 100,
						top:    spot.box.Y * 100,
						width:  spot.box.W * 100,
						height: spot.box.H * 100,
						z:      i,
					}
				}
				if it == nil {
					return s.Of(s.Position(s.Absolute), s.Left(-4000), s.Top(-4000), s.Width(1), s.Height(1))
				}
				r, ok := placed[it]
				if !ok {
					return s.Of(s.Position(s.Absolute), s.Left(-4000), s.Top(-4000), s.Width(1), s.Height(1))
				}
				if sz.Width < 1 || sz.Height < 1 {
					return s.Of(s.Position(s.Absolute), s.Left(s.Percent(r.left)), s.Top(s.Percent(r.top)), s.Width(s.Percent(r.width)), s.Height(s.Percent(r.height)), s.ZIndex(r.z))
				}
				if shownCount <= 1 && a.layout == layoutFocus && !a.manualBox(it.source.ID) {
					return s.Of(s.Width(s.Fill), s.Height(s.Fill))
				}
				shapeW, shapeH := 0, 0
				if slot.player != nil {
					shapeW, shapeH = slot.player.Size()
				}
				px := slotPixels(r, sz.Width, sz.Height, shapeW, shapeH)
				return s.Of(s.Position(s.Absolute), s.Left(px.left), s.Top(px.top), s.Width(px.width), s.Height(px.height), s.ZIndex(px.z))
			}))
		})
		ui.Dynamic(func() {
			a.uiRev.Get()
			sz := stageSize.Get()
			geometry := a.stageGeometry()
			for i, spot := range geometry {
				it := spot.item
				if it.previous != nil || it.swap != nil || a.pendingSeekPlayer(it) != nil {
					continue
				}
				if p := rawPlayer(it.player); p != nil {
					if w, h := p.Size(); w > 0 && h > 0 {
						continue
					}
				}
				if sz.Width < 1 || sz.Height < 1 {
					continue
				}
				r := slotRect{
					left:   spot.box.X * 100,
					top:    spot.box.Y * 100,
					width:  spot.box.W * 100,
					height: spot.box.H * 100,
					z:      i,
				}
				px := slotPixels(r, sz.Width, sz.Height, 0, 0)
				ui.Box().Style(s.Position(s.Absolute), s.Left(px.left), s.Top(px.top), s.Width(px.width), s.Height(px.height), s.ZIndex(r.z+1), s.Background(colorPanel2), s.Padding(spaceSm)).Children(func() {
					ui.Text(a.tr("waiting for the first picture", "等待第一帧画面")+"\n"+a.name(it)).
						Style(s.FontSize(textSmall), s.TextColor(colorTextDim))
				})
			}
			if a.viewing.editing() {
				a.stageEditing(geometry, sz.Width, sz.Height)
			}
			if len(geometry) == 0 {
				hasSources := len(a.items) > 0
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceSm)).Children(func() {
					ui.Text(a.tr("No picture yet", "还没有画面")).
						Style(s.FontSize(textTitle), s.TextColor(colorText))
					if hasSources {
						ui.Text(a.tr("Show a source or add an existing source from the console.",
							"可在控制台显示来源，或添加已有来源。")).
							Style(s.FontSize(textSmall), s.TextColor(colorDim))
						ui.Button(a.tr("Show the sources", "显示来源")).Key("empty-console").Style(s.Height(26), s.Padding(0, spaceMd), s.Background(colorAccent), s.TextColor(colorAccentText)).OnClick(func() {
							a.showSourcesPanel()
						})
						return
					}
					ui.Text(a.tr("Drop in a file, or paste an address that plays.",
						"打开一个文件，或粘贴一个能播放的地址。")).
						Style(s.FontSize(textSmall), s.TextColor(colorDim))
					ui.Row().Style(s.Gap(spaceSm), s.Padding(0, spaceSm)).Children(func() {
						ui.Button(a.tr("Open a file\u2026", "打开文件\u2026")).Key("empty-open").
							Style(s.Height(a.controlHeight()), s.Padding(0, spaceMd), s.Background(colorAccent), s.TextColor(colorAccentText)).OnClick(func() {
							a.startFilePick()
						})
						ui.Button(a.tr("Add an address\u2026", "添加地址\u2026")).Key("empty-address").
							Style(s.Height(a.controlHeight()), s.Padding(0, spaceMd)).OnClick(func() {
							a.openAddSource()
						})
					})
				})
			}
		})
	})
	stage.OnPointer(func(e ui.PointerEvent) {
		if e.Kind == ui.PointerPress && e.Clicks == 2 && a.viewing.editing() {
			a.enterViewing(viewFullscreen, a.windowRef())
		}
	})
}

// selectVideo shows a source's picture and makes the inspector follow it.
func (a *appState) selectVideo(it *item) {
	a.setSelectedSource(itemKey(it))
	a.report(a.runCommand(command{Kind: commandShow, Source: a.selected}))
}

// toggleVideo is the eye's whole job: showVideo also removes the picture when
// the scene already names it, so showing and hiding are one command.
func (a *appState) toggleVideo(index int) {
	it, err := a.at(index)
	if err != nil {
		a.lastErr = safeOpenError(err)
		a.invalidate()
		return
	}
	a.selectVideo(it)
}

// selectAudio plays a source's sound and makes the inspector follow it.
func (a *appState) selectAudio(it *item) {
	a.setSelectedSource(itemKey(it))
	a.report(a.runCommand(command{Kind: commandHear, Source: a.selected}))
}

// labelWidth estimates the width a one-line label needs. It is deliberately a
// little generous: a label that is short of its box is fine, a truncated count
// is not.
func labelWidth(label string, size float32) float32 {
	return float32(len([]rune(label)))*size*0.62 + size
}

// first is the item the buttons drive: the first one given.
func (a *appState) first() *item {
	if len(a.items) == 0 {
		return nil
	}
	return a.items[0]
}

// status is one line: the clock of every source, then the sync group, then
// whatever the last action had to report.
func (a *appState) status() string {
	parts := make([]string, 0, len(a.items))
	for i, it := range a.items {
		parts = append(parts, fmt.Sprintf("%d: %s", i+1, status(it)))
	}
	line := strings.Join(parts, "   ·  ")
	if line == "" {
		line = "no media"
	}
	if label := a.syncLabel(); label != "" {
		line += "   ·  " + label
	}
	// A probe's own summary is rendered from the report rather than from the
	// text stored when it finished, so a suggestion the session has outgrown
	// reads as expired here too.
	if a.lastProbe.Target.Source != "" {
		if summary := a.alignLine(); summary != "" {
			line += "   ·  " + summary
		}
	} else if a.syncNote != "" {
		line += "   ·  " + a.syncNote
	}
	if a.lastErr != nil {
		line += "   ·  error: " + a.lastErr.Error()
	}
	return line
}

// allowLabel names what the override does next: a source whose offset is
// unknown is held silent until someone says its sound is safe to hear.
func allowLabel(a *appState, it *item) string {
	if it.audio == "" {
		return "No audio"
	}
	if a.audible[it.audio] {
		return "Hold again"
	}
	return "Hear anyway"
}

// muteLabel names what the mute button does next.
func muteLabel(p *ui.VideoPlayer) string {
	if p.Muted() {
		return "Unmute"
	}
	return "Mute"
}

// capture writes a PNG of the window, or reports why it could not.
//
// It recovers from a panic in the rasteriser: with more than one video in the
// window, MyGo's read-back of a frame that was never delivered panics with
// "slice bounds out of range [:2560] with capacity 0" in mfEngine.readBack
// (mf_windows.go:574, reached from Bitmap.showPicture and raster.restorePixels).
// Recovering keeps the rest of a check running, and the failure is reported
// rather than hidden.
func capture(window *mygo.Window, path string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("capture panicked: %v", r)
		}
	}()
	png, err := window.CapturePage()
	if err == nil {
		err = os.WriteFile(path, png, 0o644)
	}
	if err != nil {
		log.Printf("capture %s: %v", path, err)
		return err
	}
	log.Printf("captured %s", path)
	return nil
}
