package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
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

// view builds the window's interface from the state on every frame.
//
// The videos sit directly in the column. A video nested in a Box did not get
// its first picture for a network source in this MyGo build: the player stayed
// not ready with a black area while its clock ran, and the same address played
// once the video was a direct child.
func (a *appState) view(c *ui.Context) {
	defer a.signalFrame()
	if a.closed {
		return
	}
	// P9: the canvas experiment draws the two probe players and nothing else.
	// Keeping it above the workbench is the point — a picture that never
	// arrives here cannot be excused by the layout around it.
	if a.probe != nil {
		a.probe.view(c)
		return
	}
	// P15.5: the display-scale walk. A zoom lays the view out in a window 1/z
	// its size and draws it z times larger, which is what a larger display scale
	// does to the same window pixels; 0 leaves the scale alone.
	if a.zoom > 0 {
		c.SetZoom(a.zoom)
	}
	a.detectLocale(c.Locale())
	a.syncAppearance()
	c.SetTheme(muxshiftTheme())
	// P10: a watching mode draws the picture and its overlay instead of the
	// workbench. The keys stay available there, because a mode that can only be
	// left with the mouse is a trap.
	if !a.viewing.editing() {
		a.viewingShortcuts(c)
		a.viewingView(c)
		return
	}
	// P15.4: window shortcuts. They are declared every pass because ui actions
	// live one frame; each one sends the same command a button would, against
	// whatever source is selected when the key is pressed.
	//
	// P18.1: none of them fire while a text field has the focus. Ctrl+S in the
	// import box is part of typing, not a request to show a source, and the
	// page keys would move a person away from the text they are in the middle
	// of entering.
	typing := c.FocusTakesText()
	if typing && !a.keysTyping {
		a.typingEdges++
	}
	a.keysTyping = typing
	a.keysSeen++
	if !a.keysTyping && !a.addOpen && !a.renameOpen && !a.errorOpen {
		c.OnWindowShortcut(ui.Ctrl, ui.KeyS, func() { a.shortcutCommand(commandShow) })
		c.OnWindowShortcut(ui.Ctrl, ui.KeyH, func() { a.shortcutCommand(commandHear) })
		c.OnWindowShortcut(ui.Ctrl, ui.KeyR, func() { a.shortcutCommand(commandRetry) })
		c.OnWindowShortcut(ui.Ctrl, ui.Key1, func() { a.navigateWorkspace(workspaceStage) })
		c.OnWindowShortcut(ui.Ctrl, ui.Key2, func() { a.navigateWorkspace(workspaceDiagnostics) })
		c.OnWindowShortcut(ui.Ctrl, ui.Key3, func() { a.navigateToSettings("") })
		// P10.3: F11 is the standard full-screen key and works from the
		// workbench too, so a person does not have to find Cinema first.
		c.OnWindowShortcut(0, ui.KeyF11, func() { a.enterViewing(viewFullscreen, a.windowRef()) })
		// P12: the arrow keys place the selected picture without a drag, so a
		// fine adjustment does not depend on the pointer's precision. Shift
		// takes a larger step; neither key is bound elsewhere in the workbench.
		c.OnWindowShortcut(0, ui.KeyLeft, func() { a.nudgeSelected(-nudgeStep, 0) })
		c.OnWindowShortcut(0, ui.KeyRight, func() { a.nudgeSelected(nudgeStep, 0) })
		c.OnWindowShortcut(0, ui.KeyUp, func() { a.nudgeSelected(0, -nudgeStep) })
		c.OnWindowShortcut(0, ui.KeyDown, func() { a.nudgeSelected(0, nudgeStep) })
		c.OnWindowShortcut(ui.Shift, ui.KeyLeft, func() { a.nudgeSelected(-nudgeStepFast, 0) })
		c.OnWindowShortcut(ui.Shift, ui.KeyRight, func() { a.nudgeSelected(nudgeStepFast, 0) })
		c.OnWindowShortcut(ui.Shift, ui.KeyUp, func() { a.nudgeSelected(0, -nudgeStepFast) })
		c.OnWindowShortcut(ui.Shift, ui.KeyDown, func() { a.nudgeSelected(0, nudgeStepFast) })
	}
	// P15.1: the workbench. The top bar and the status bar always exist; the
	// rail, the inspector and the dock fold away by window size, and each can
	// be switched by hand. The panes sit beside the stage, never on top of it,
	// so the picture is never covered.
	width, height := c.Size()
	a.lastWidth, a.lastHeight = width, height
	a.shell(c, width, height)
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

// stage draws every player in one frame. The scene hides the players it does
// not show instead of removing their elements: the window stops repainting
// when a video element is added or removed while it is running.
//
// P9: a shown source's picture is placed by its own rect, so two shown sources
// put two pictures on the stage at once. A single shown source keeps filling
// the stage exactly as before; the rect path is only entered when the scene
// shows more than one.
func (a *appState) stage(c *ui.Context) {
	stage := ui.Box(c).Fill().Grow(1).Radius(radiusLg).Border(1, colorLine).Background(colorPanel)
	// The box's own size, from the frame before this one. Absolute children
	// placed with percentages resolve against a taller containing box than the
	// one the stage is clipped to, so the arrangement is worked out in pixels.
	bounds := stage.Bounds()
	a.stageW, a.stageH = bounds.W, bounds.H
	a.stageAt = stageBox{X: bounds.X, Y: bounds.Y}
	stage.Children(func() {
		// The arrangement is read once and used both to draw the pictures and
		// to draw their frames: a picture and its handles can never disagree
		// about where it is.
		geometry := a.stageGeometry()
		shown := make([]*item, 0, len(geometry))
		placed := map[*item]slotRect{}
		for i, spot := range geometry {
			shown = append(shown, spot.item)
			placed[spot.item] = slotRect{
				left:   spot.box.X * 100,
				top:    spot.box.Y * 100,
				width:  spot.box.W * 100,
				height: spot.box.H * 100,
				z:      i,
			}
		}
		// A source the arrangement cannot hold stays in the tree — removing a
		// video element while the window runs stops it repainting — but it
		// draws nothing, and it must not fall back to the whole stage: that
		// would paint a picture over the ones the layout did place.
		onStage := map[*item]bool{}
		for _, it := range shown {
			onStage[it] = true
		}
		// place gives one video element its rectangle. The picture ignores the
		// pointer so the stage hears the click: a click lands on the element
		// that draws the video, and the double click asking for full screen is
		// counted on the stage, not below the picture.
		place := func(e ui.Element, it *item, p *ui.VideoPlayer) ui.Element {
			e = e.IgnoreInput(true)
			if !onStage[it] {
				// Hiding alone is not enough: the engine composites a video
				// element on its own and keeps drawing its last frame in the
				// flow. A source the arrangement cannot hold is moved out of
				// the stage and shrunk to nothing as well as hidden.
				return e.Absolute().Left(-4000).Top(-4000).Width(1).Height(1).Hidden(true)
			}
			r := placed[it]
			if bounds.W < 1 || bounds.H < 1 {
				return e.Absolute().LeftPercent(r.left).TopPercent(r.top).
					WidthPercent(r.width).HeightPercent(r.height).Fit(ui.Contain).ZIndex(r.z)
			}
			if len(shown) <= 1 && a.layout == layoutFocus && !a.manualBox(it.source.ID) {
				// Contain, not the raw Fill: a picture stretched to the
				// window's own ratio is not the picture. The stage keeps the
				// bars at the edges instead.
				return e.Fill().Fit(ui.Contain)
			}
			shapeW, shapeH := 0, 0
			if p != nil {
				shapeW, shapeH = p.Size()
			}
			px := slotPixels(r, bounds.W, bounds.H, shapeW, shapeH)
			return e.Absolute().Left(px.left).Top(px.top).
				Width(px.width).Height(px.height).Fit(ui.Contain).ZIndex(px.z)
		}
		for _, it := range a.items {
			if it.player == nil {
				continue
			}
			// A replacement waiting for its first picture is drawn under the
			// picture the item already shows, so a viewer sees the old one
			// until the switch commits and never a black stage.
			if it.swap != nil {
				// The replacement follows the source's visibility: a switch of a
				// source that is not in the scene must not take over the stage
				// while it is still waiting. The element stays in the tree
				// either way, because adding and removing video elements while
				// the window runs stops it repainting.
				place(ui.Video(c, it.swap.player), it, it.swap.player).Hidden(!it.shown)
			}
			if it.previous != nil {
				place(ui.Video(c, rawPlayer(it.previous)), it, rawPlayer(it.previous))
			}
			if pending := a.pendingSeekPlayer(it); pending != nil {
				// The replacement is drawn for the same reason the swap
				// candidate is: a player that is never drawn never produces its
				// first frame, and the transaction waits for one. The source
				// keeps its old picture until the commit.
				place(ui.Video(c, rawPlayer(pending)), it, rawPlayer(pending)).Hidden(!it.shown)
			}
			place(ui.Video(c, rawPlayer(it.player)), it, rawPlayer(it.player)).Hidden(!it.shown)
		}
		// A player that has not produced its first frame draws at a size of its
		// own — a thumbnail in the middle of its slot. The element has to keep
		// being drawn or it never produces that frame, so the stage covers it
		// with a placeholder instead of leaving a stray picture.
		for _, it := range shown {
			if it.previous != nil || it.swap != nil || a.pendingSeekPlayer(it) != nil {
				continue
			}
			if p := rawPlayer(it.player); p != nil {
				if w, h := p.Size(); w > 0 && h > 0 {
					continue
				}
			}
			r := placed[it]
			if bounds.W < 1 || bounds.H < 1 {
				continue
			}
			px := slotPixels(r, bounds.W, bounds.H, 0, 0)
			ui.Box(c).Absolute().Left(px.left).Top(px.top).
				Width(px.width).Height(px.height).ZIndex(r.z + 1).
				Background(colorPanel2).Padding(spaceSm).Children(func() {
				ui.Text(c, a.tr("waiting for the first picture", "等待第一帧画面")+"\n"+a.name(it)).
					FontSize(textSmall).TextColor(colorTextDim)
			})
		}
		// The frames and handles only exist while the workbench is editing; a
		// watching mode has no editable border at all.
		if a.viewing.editing() {
			a.stageEditing(c, geometry, bounds.W, bounds.H)
		}
		if len(shown) == 0 {
			// An empty stage asks for the one thing it needs. When the session
			// already holds sources, opening another one is the wrong offer:
			// this scene is simply empty, and the console is where a picture
			// comes from.
			hasSources := len(a.items) > 0
			ui.Column(c).Fill().Center().Gap(spaceSm).Children(func() {
				ui.Text(c, a.tr("No picture yet", "还没有画面")).
					FontSize(textTitle).TextColor(colorText)
				if hasSources {
					ui.Text(c, a.tr("Show a source or add an existing source from the console.",
						"可在控制台显示来源，或添加已有来源。")).
						FontSize(textSmall).TextColor(colorDim)
					if ui.Button(c.Key("empty-console"), a.tr("Show the sources", "显示来源")).Height(26).
						Padding(0, spaceMd).Background(colorAccent).TextColor(colorAccentText).Clicked() {
						a.showSourcesPanel()
					}
					return
				}
				ui.Text(c, a.tr("Drop in a file, or paste an address that plays.",
					"打开一个文件，或粘贴一个能播放的地址。")).
					FontSize(textSmall).TextColor(colorDim)
				ui.Row(c).Gap(spaceSm).Padding(0, spaceSm).Children(func() {
					if ui.Button(c.Key("empty-open"), a.tr("Open a file\u2026", "打开文件\u2026")).
						Height(a.controlHeight()).Padding(0, spaceMd).
						Background(colorAccent).TextColor(colorAccentText).Clicked() {
						a.startFilePick()
					}
					if ui.Button(c.Key("empty-address"), a.tr("Add an address\u2026", "添加地址\u2026")).
						Height(a.controlHeight()).Padding(0, spaceMd).Clicked() {
						a.openAddSource()
					}
				})
			})
		}
	})
	// A double click on the picture is the third way into full screen, and it
	// has to work from the workbench too, not only from a watching mode.
	if stage.DoubleClicked() && a.viewing.editing() {
		a.enterViewing(viewFullscreen, a.windowRef())
	}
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
