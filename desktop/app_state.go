package main

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/dvr"
)

// appState is a Core session plus the players it is mapped onto.
type appState struct {
	runtimeConfig
	stageState
	playerLifecycle
	replayState
	uiChrome
	settingsState

	// bgMu guards the background failure ledger: bgFailures counts what went
	// wrong away from the drawing thread this run, bgLast keeps the newest one.
	// Clearing the status bar's message leaves both alone; see background.go.
	bgMu       sync.Mutex
	bgFailures int
	bgLast     backgroundFailure

	// lastCommand is the outcome of the last command that came through
	// runCommand, kept so the window and a scenario can read what happened
	// instead of parsing the status line. See controller.go.
	lastCommand commandResult
	// importFailure remains available to the Sources dock even after another
	// command replaces lastCommand.
	importFailureURI string
	importFailureErr error

	// importToken tells a landing read from a cancelled one: Cancel bumps it,
	// and a result carrying an older token is dropped without touching the
	// session, so a slow origin cannot add a source after Cancel.
	importToken int
	// importSince is when the read started, for the seconds beside Reading….
	importSince time.Time
	// importCancel stops the probe; importDone ends the repaint ticker that
	// keeps the elapsed seconds moving while the read is in flight.
	importCancel context.CancelFunc
	importDone   chan struct{}

	// sync is the shared event clock and the per-track offsets the panel
	// edits; see sync.go.
}

// stageState holds sources, routes and alignment. The drawing thread owns this state, except for the atomic decoder PID.
type stageState struct {
	session *core.Session
	scene   core.SceneID
	output  core.OutputID
	items   []*item
	lastErr error

	// solo names the one source the mixer keeps audible, empty when nobody is
	// soloed. masterMute silences everything while it is on. Both are listening
	// overlays: neither edits the scene's routing or any source's own state.
	solo       core.SourceID
	masterMute bool

	// syncNote is the outcome of the last sync command, so a refused seek stays
	// visible in the window instead of only in the log.
	syncNote string

	// lastSeek is the most recent seek with what was requested, what the player
	// reported, the playable window, and both wall-clock readings. It is the
	// adapter's answer to "did the seek land where the clock said".
	lastSeek       seekOutcome
	lastSeekSource core.SourceID

	// selected is the source the inspector follows. The empty ID means nothing
	// is selected, and the inspector shows the session summary instead.
	selected core.SourceID

	// importing is the address being read right now, or empty. The field is the
	// first thing checked so a second Add cannot start a second read.
	importing           string
	retryTargetID       string
	reselectSource      core.SourceID
	reselectText        string
	reselectProblem     string
	startupMediaQueue   []string
	startupMediaScene   core.SceneID
	pendingImportOrigin sourceOrigin
	importScene         core.SceneID

	// editMode is the stage's editing switch: handles and the properties
	// form are live while it is on.
	editMode bool

	// layout is how the stage arranges the pictures the scene shows; see
	// layout.go. It never changes which sources are in the scene, what the
	// output hears, or where the players are — only where the pictures sit.
	layout layoutKind

	// layoutTaken holds the sources a person explicitly asked to see, in the
	// order they asked. When it is empty the stage falls back to the scene
	// order, so a scene edited elsewhere still draws something.
	layoutTaken []core.SourceID

	// edits holds each stage's picture positions, stacking order and locks.
	// Session snapshots use stable scene and source IDs for this arrangement.
	edits map[core.SceneID]*stageEdits

	// drag is the gesture in progress: which source, which handle, and the
	// stage size the press happened in, so a drag keeps following the hand
	// even if the window is resized mid-gesture.
	drag       dragState
	freeRatio  bool
	editNote   string
	hoverX     float32
	hoverY     float32
	hoverKnown bool
	boxFields  boxFields

	// stageW and stageH are the stage's size in the frame just built, kept so
	// a keyboard nudge or a gesture can turn a pixel step into a fraction.
	// stageAt is where the stage sits in the window, which is what a mouse
	// script needs to aim at a picture.
	stageW  float32
	stageH  float32
	stageAt stageBox

	// audible holds the audio tracks a person has explicitly allowed to be heard
	// while their place on the shared timeline is still unknown.
	audible map[core.TrackID]bool
	sync    *syncState

	// probeRunning and lastProbe describe the one alignment comparison that may
	// be in flight: the button refuses a second one, and a scenario reads the
	// finished suggestion here instead of parsing the status line.
	probeRunning bool
	alignRow     alignRowResult
	lastProbe    alignSuggestion
	// lastProbeErr is why the newest comparison did not finish. It is kept
	// beside lastProbe, not instead of it: an older proposal may still describe
	// the session, but a failed attempt must be the first thing the report says.
	lastProbeErr string
	// lastProbeFail keeps the identity of the attempt that failed, so the failure
	// is named after its own sources instead of borrowing the older proposal's.
	lastProbeFail *probeFailure
	// probeAttempt counts started comparisons and probeDone the newest one that
	// finished, so a caller can tell "my attempt finished" from "an attempt once
	// finished".
	probeAttempt uint64
	probeDone    uint64
	// probeCtx and probeCancel own the comparison in flight. Closing the session
	// cancels it, so the ffmpeg child ends with the window instead of decoding
	// three more minutes against a session nobody can see. probeChild is the
	// child's pid, written by the goroutine that starts it: the checks read it to
	// prove the process is really gone, which a "cancelled" string cannot.
	probeCtx    context.Context
	probeCancel context.CancelFunc
	probeChild  atomic.Int64
}

// playerLifecycle owns playback retirement and shutdown. The drawing thread owns the queues unless a field has its own mutex.
type playerLifecycle struct {
	// releaseOnce makes shutdown run once even though a scenario and the window
	// both ask for it.
	releaseOnce sync.Once

	// closed is set by the window's close handler. A landing that arrives after
	// it has nothing to write into: the session and the players were released.
	closed bool

	// openPlayerForImport lets a test make the player open fail at a known
	// point; the real path opens the player on the drawing thread.
	openPlayerForImport func(string) (*ui.VideoPlayer, error)

	// frameCount counts the frames built by the window.
	frameCount int

	// pending holds players that were removed while no other player was alive.
	// See close for why they cannot be released at that moment. A player that
	// was showing a recording carries the lease that keeps its file alive until
	// the player is really closed.
	pendingMu sync.Mutex
	pending   []pendingClose
	retiring  map[*mediaRetirement]struct{}
	closeDone chan struct{}
	closeWait sync.WaitGroup

	mediaCloseQueue     []queuedMediaClose
	mediaCloseScheduled  bool
	lifecyclePumpRunning bool
	leaseCloseWait      sync.WaitGroup
	replayCloseMu       sync.Mutex
	replayCloses        []pendingClose
}

// replayState holds buffers and replay transactions. The drawing thread owns buffer membership, and the replay locks guard transaction state and lease counts.
type replayState struct {
	// dvrRoot is the cache root the DVR directories live under, and dvrSession
	// is this run's own directory in it. The session holds a lock for as long as
	// the process runs, so a later run can tell this one's leftovers from a live
	// one's and only collect the former.
	dvrRoot    string
	dvrSession *dvr.Session
	// runners are the replay buffers this run opened, in the order they started.
	// Shutdown walks them first: recording stops before any player closes.
	runners []trackedRunner

	// leaseMu guards the counters the replay scenario uses to show that every
	// recording a player was handed was given back: leasesOpen is what players
	// hold now, leasesGiven how many were taken over the whole run.
	leaseMu     sync.Mutex
	leasesOpen  int
	leasesGiven int

	// openReplay and replayStarted are the seams desktop/replay_swap.go uses in
	// its scenario: a run can stand in for a player that cannot open a file, or
	// for one that never shows a picture. Production leaves both nil.
	openReplay    func(path string) (*ui.VideoPlayer, error)
	replayStarted func(player *ui.VideoPlayer) bool

	// The replay transaction has its own seams: a unit test drives it without a
	// window, standing in for the file it opens, the picture that player would
	// show, and the moment between preparing and committing.
	openSeek         func(recording dvr.Recording) (desktopPlayer, error)
	seekStarted      func(player desktopPlayer) bool
	beforeSeekCommit func()
	afterSeekCommit  func()

	// seek is the replay transaction in flight, nil when none is running. The
	// window keeps the player it has until that transaction commits.
	seek    *seekTxn
	seekMu  sync.Mutex
	settled []seekLanding
	// notice is the newest account of a replay transaction, kept as a value so
	// a reader never sees it change under a caller.
	notice replayReport
	// seekStart serialises the decision to start a transaction, so two requests
	// that arrive together cannot both find the field empty and both plan.
	seekStart sync.Mutex
	// seekMain runs the commit step where players may be touched. Tests run
	// without a window and call the step directly.
	seekMain func(func())
	// requestFrame asks for a frame where a window exists. Tests run without
	// one and count the requests instead; see invalidate.
	requestFrame func()

	// seekText and seekNote belong to the inspector's replay seek entry: the
	// first is what the small field holds, the second the sentence the last
	// attempt produced. Neither is a decision; PlanSeek still decides.
	seekText string
	seekNote string

	// budget is the DVR budget a buffer opened now would get, and budgetFrom
	// names the rule that produced it: the command line, the settings file or
	// the built-in defaults. flagBudget and budgetFlags keep what the flags were
	// and which of them a person actually typed, because a flag left at its
	// default is not an override (P18.2).
	budget      dvrBudget
	budgetFrom  string
	flagBudget  dvrBudget
	budgetFlags map[string]bool
	// dvrNote is the outcome of the last cleanup pass, kept beside the button so
	// a file that stayed on disk says why it stayed.
	dvrNote string
}

// uiChrome holds window layout, controls and diagnostics. The drawing thread owns view state, and updateMu guards release checks.
type uiChrome struct {
	// Retained-mode reactive signals (MyGo 1.0).
	uiCtx                *ui.Context
	uiRev                *ui.Signal[uint64]
	clockRev             *ui.Signal[uint64]
	videoSlots           *ui.Signal[[]videoSlot]
	dockHeightSig        *ui.Signal[float32]
	dockUpSig            *ui.Signal[bool]
	navWidthSig          *ui.Signal[float32]
	navUpSig             *ui.Signal[bool]
	addOpenSig           *ui.Signal[bool]
	renameOpenSig        *ui.Signal[bool]
	errorOpenSig         *ui.Signal[bool]
	importTextSig        *ui.Signal[string]
	renameTextSig        *ui.Signal[string]
	seekTextSig          *ui.Signal[string]
	reselectTextSig      *ui.Signal[string]
	addSiteTextSig       *ui.Signal[string]
	dvrRetentionSig      *ui.Signal[string]
	dvrMaxBytesSig       *ui.Signal[string]
	dvrRecordingBytesSig *ui.Signal[string]

	// zoom is the content zoom the frame asks for (0 = the display's own scale)
	// and lastWidth/lastHeight are the DIPs it last laid out at. The P15.5
	// scale walk sets the first and reports the second.
	zoom                  float32
	lastWidth, lastHeight float32

	// keysTyping is whether the last pass found a text field holding the
	// keyboard focus, which is when the window's shortcuts stay silent, and
	// keysSeen counts the passes that asked. typingEdges counts the passes
	// where the keyboard newly entered a text field. The focus scenario reads
	// all three.
	keysTyping       bool
	keysSeen         int
	typingEdges      int
	shortcutFires    int
	firesWhileTyping int
	closes           int

	// probe, when set, replaces the whole workbench with the canvas
	// experiment: two videos, two rectangles, nothing else. Only the -scenario
	// canvas run sets it, so a person's window never sees this branch.
	probe *canvasProbe

	// panel is the page the window shows below its native stage in the P13.3
	// experiment, and webView draws it. They stay nil unless the webview
	// scenario asks for them, so an ordinary run never starts a second engine.
	panel   *Panel
	webView *mygo.WebView

	// workspace is the page the rail shows. The stage page is the default so a
	// window opened without a scenario looks exactly as it did before the rail.
	workspace workspace

	// importText is what the Sources page's address field holds. It lives here
	// so a redraw does not lose what was typed.
	importText string

	// The shell's own state. systemLang is the window's locale, resolved once on
	// the first frame, and is what "follow the system" means. applied* remember
	// which appearance the token vars were last rebuilt from, so a settings
	// change is noticed once instead of every frame.
	systemLang   string
	appliedTheme string
	appliedScale string

	// The panels the shell can show without a page change: the error report, the
	// page menu, the scene menu and the narrow window's properties drawer.
	errorOpen  bool
	pageMenu   bool
	sceneMenu  bool
	drawerOpen bool

	// The shell's three parts are sized by the person using them: the scene
	// column keeps its own width, the console keeps its own height, and each
	// console panel can be hidden on its own.
	navWidth   float32
	navUp      bool
	dockHeight float32
	dockUp     bool
	dockHidden map[string]bool
	// syncRef is the source the other ones are lined up against. Empty means
	// "the first picture on the stage", which is what the console shows.
	syncRef core.SourceID
	// winW is the width the shell drew at last frame; the console uses it to
	// decide between three panels and tabs.
	winW    float32
	dockTab int
	// dockWidths is the share of the console each panel holds, and dockW is the
	// console's width in DIP, so a dragged seam can turn pixels into a share.
	dockWidths map[string]float32
	dockW      float32
	// dockSeam remembers how far each dragged seam has travelled, so only the
	// new part of the travel moves the panels.
	dockSeam map[string]float32
	// editingShell mounts the editing columns. The workbench is what the window
	// is: the scene list, the picture and the console are the product, and the
	// bare player is a mode the person switches to.
	editingShell bool
	// propsTab is the properties panel's tab: 0 picture, 1 sound, 2 time.
	propsTab int

	// addOpen, addChoice, addNote and addSiteText belong to the "add a source"
	// chooser P1 puts behind both the top bar's Open… and the Sources page's
	// Add. The chooser asks what a person has instead of guessing from the
	// text: a file, a media address, or a website a browser opens. The file
	// choice opens the desktop's picker (P2), the media choice reaches the add
	// command, and the website choice says what this build does not do yet.
	// See addsource.go.
	addOpen     bool
	addChoice   addChoice
	addNote     string
	addNoteBad  bool
	addSiteText string
	// siteOpened records that the last website attempt did reach a browser, so
	// the panel can say where the media still is instead of looking finished.
	siteOpened bool

	// pickingFile is true while the desktop file picker is open, so one
	// picker at a time. pickFile is the seam tests use: it returns the path
	// the picker would have returned, or "" when cancelled.
	pickingFile bool
	pickFile    func() (string, error)
	// onMain runs the picker's answer on the drawing thread; tests have no
	// window loop and replace it with a direct call.
	onMain func(func())
	// openURL asks the system browser for a page; a test can put a recorder in
	// its place, and contextOpenURL is what the panel hands over each frame.
	openURL        func(string, func(error))
	contextOpenURL func(string, func(error))
	// openFolder shows the browser extension's directory in the shell. It is a
	// test seam like openURL; exeDir overrides where this build says it runs
	// from, which only a test needs, and extensionDir caches the folder once it
	// has been found so the About page need not stat the disk every frame.
	openFolder   func(string) error
	exeDir       string
	extensionDir string

	// handoff is the loopback listener a browser extension pairs with; it is
	// nil when that listener could not start, and handoffErr says why (P5).
	handoff    *handoffServer
	handoffErr string

	// The About page's update check runs off the drawing thread; these fields
	// are read through updateMu.
	updateMu      sync.Mutex
	updateBusy    bool
	updateChecked bool
	updateLatest  string
	updateURL     string
	updateErr     string

	// window is the one window this session draws into. The import ticker asks
	// it for frames while a read is in flight; it is set once, before the view
	// runs, and only touched on the drawing thread.
	window *mygo.Window

	// The rename dialog edits one scene's or one source's display name. It is
	// kept here so a redraw does not lose what was typed; see rename.go.
	renameOpen bool
	renameKind renameTarget
	renameID   string
	renameText string

	// rail, inspector and dock say whether each pane follows the window-size
	// rule or a person's explicit choice; see workbench.go. The zero value is
	// paneAuto, so an untouched window behaves as the size rule says.
	rail      paneMode
	inspector paneMode
	dock      paneMode

	// viewing is the P10 watching state and savedForViewing is what the
	// workbench looked like when a watching mode was entered, so leaving can
	// put the window back. onTop is compact mode's switch, kept here so the
	// exit path can restore the state the window had before.
	viewing         viewingMode
	viewingReturn   viewingMode
	savedForViewing viewingSaved
	onTop           bool

	// The overlay in a watching mode hides itself after controlsIdle without a
	// pointer move. controlsShown is what the last frame drew, controlsAt when
	// the pointer last moved, controlsHovered whether the pointer rests on the
	// bar itself, controlsFocused whether a keyboard user has a button in it,
	// and idleTick makes an older hide timer harmless.
	controlsShown      bool
	controlsAt         time.Time
	controlsHovered    bool
	controlsFocused    bool
	controlsTimer      *time.Timer
	focusControls      bool
	idleTick           uint64
	pointerX, pointerY float32
	pointerKnown       bool

	// frameWidth and frameHeight are the size the last frame laid out at, so
	// a scenario log can name the size it actually drew instead of the size
	// it asked the window for.
	frameWidth, frameHeight float32
}

// settingsState holds preferences and session persistence. Save locks and atomics guard asynchronous writes.
type settingsState struct {
	// settings is what is applied and running; settingsDraft is what the Settings
	// page edits. Appearance controls update both through their immediate path;
	// the other draft values wait for Apply. settingsPath is where applied values
	// are written, and settingsSaved says this start has written that file, so the
	// page can be exact about the persistence boundary.
	settings          settings
	settingsDraft     settings
	dvrInputs         [3]dvrDraftInput
	settingsPath      string
	settingsSaved     atomic.Bool
	settingsSaveDirty bool
	settingsErr       string
	settingsNote      string
	// draftCleared marks a Settings draft that asked to forget the remembered
	// sources. Only such a draft may apply an empty list; every other Apply
	// merges what the live settings hold instead of deleting what was
	// remembered while the page was open.
	draftCleared    bool
	settingsSection string
	// settingsTrusted says the file on disk was read and understood. A start
	// that fell back to the defaults must not write over the person's file with
	// its defaults, so the workspace memory checks this before saving.
	settingsTrusted bool
	// settingsSave serializes the two writers: Apply on the drawing thread and
	// a remembered preference saving from its goroutine. saveSeq hands out the
	// order of snapshots and saveDone is the last ticket actually written, so a
	// write that lost the race cannot replace a newer file.
	settingsSave sync.Mutex
	saveSeq      atomic.Uint64
	saveDone     atomic.Uint64

	// Session snapshots are coalesced off the drawing thread. The mutex protects
	// the newest pending copy and its debounce timer; timer and shutdown writes
	// share this one serialized path.
	sessionSaveMu         sync.Mutex
	sessionSavePending    *storedSession
	sessionSavePendingSeq uint64
	sessionSaveTimer      *time.Timer
	sessionSaveWriteMu    sync.Mutex
	sessionStoreWriter    func(string, storedSession) error
	sessionSaveNotify     func(func())
	sessionSaveSeq        uint64
	sessionSaveDone       uint64

	// sessionPath is where the session snapshot lives, derived from the settings
	// path so the two files sit together; empty when there is nowhere to write.
	// See session_store.go.
	sessionPath         string
	sessionWriteEnabled bool
	sessionErr          string
	sourceIdentitySeq   uint64
	pendingBindings     map[core.SceneID]map[string]pendingSceneBinding
	pendingStageEdits   []storedStageEdits
	pendingSyncGroups   []storedSyncGroup
	pendingShifts       []storedShift
	persistentSceneIDs  map[string]core.SceneID
	scenePersistentIDs  map[core.SceneID]string
	pendingLayoutOrder  []string
	sceneLayouts        map[core.SceneID]storedSceneLayout
	// sceneMembers records linked sources independently from video visibility
	// and audio routing. Each scene maps persistent source IDs to membership.
	sceneMembers         map[core.SceneID]map[string]bool
	stageCatalogOpen     bool
	startupSources       []storedSource
	startupRestoreCancel context.CancelFunc
	startupRestoreToken  uint64
	stageGeneration      uint64
	retryScene           core.SceneID
	retryStageGeneration uint64
}

// newAppState builds a session with one scene per given source set, opens a
// player for every source, and applies the first scene.
func newAppState(uris []string) (*appState, error) {
	return newAppStateWithSettings(uris, defaultSettings())
}

// newAppStateWithSettings is the real constructor. The settings have to exist
// before the first source is opened: a remembered level and mute are installed
// while the source is added, and applying them afterwards would let a source
// speak at the default volume for a frame before its own level came back.
func newAppStateWithSettings(uris []string, loaded settings, configs ...runtimeConfig) (*appState, error) {
	// The command line decides which sources exist; the settings file only
	// carries their sound, so a remembered address never opens anything.
	session := core.NewSession("desktop")
	scene, err := session.AddScene("")
	if err != nil {
		return nil, err
	}
	output, err := session.AddOutput(core.OutputDesktopWindow, scene.ID)
	if err != nil {
		return nil, err
	}
	app := newAppShell(session, scene.ID, output.ID, loaded, configs...)
	for _, uri := range uris {
		it, err := app.addFrom(uri, originCommandLine)
		if err != nil {
			// One unreachable source does not take the session down: the item
			// keeps its open error so the window can report it.
			app.lastErr = safeOpenError(err)
		}
		app.items = append(app.items, it)
	}
	// The first source that opened is what the window shows and hears until a
	// button says otherwise. Without a video track in the scene nothing is
	// drawn, and a player that is not drawn does not advance in this MyGo
	// build, so this is not cosmetic.
	for _, it := range app.items {
		if it.video != "" {
			if _, err := session.SetSceneVideo(app.scene, it.video); err != nil {
				app.lastErr = safeOpenError(err)
			}
			break
		}
	}
	for _, it := range app.items {
		if it.audio != "" {
			// Each source is routed at its own level, which is where a
			// remembered preference already sits. Routing at 1 here would make
			// the memory a decoration: the scene would say 100% and the player
			// would be told 100%, whatever the file remembered. Every source is
			// routed, not just the first, so several command-line sources mix
			// together instead of only the first one being heard (P0-1).
			if _, err := session.SetSceneAudio(app.scene, it.audio, it.volume, false); err != nil {
				app.lastErr = safeOpenError(err)
			}
		}
	}
	app.apply()
	return app, nil
}

// newAppShell builds the bare application around a session: the fields every
// start needs, and the shell's opening layout (scenes on the left, the console
// under the picture, every panel of it visible). Both the command-line start and
// the saved-session start grow from here, so a restored window looks the same.
func newAppShell(session *core.Session, scene core.SceneID, output core.OutputID, loaded settings, configs ...runtimeConfig) *appState {
	app := &appState{stageState: stageState{
		session: session,
		scene:   scene,
		output:  output,
		sync:    newSyncState(),
		audible: make(map[core.TrackID]bool),
	}, playerLifecycle: playerLifecycle{
		closeDone: make(chan struct{}),
	}, settingsState: settingsState{
		settings:        cloneSettings(loaded),
		settingsDraft:   cloneSettings(loaded),
		settingsSection: "General",
		settingsTrusted: true,
	}, runtimeConfig: defaultRuntimeConfig()}
	if len(configs) != 0 {
		app.runtimeConfig = configs[0]
	}
	app.navWidth = 236
	app.navUp = true
	app.editingShell = true
	app.dockHeight = 240
	app.dockUp = loaded.DockOpen
	app.dockHidden = make(map[string]bool)
	app.initSignals()
	return app
}

// initSignals creates the persistent retained-mode signals once per appState.
func (a *appState) initSignals() {
	if a.uiRev != nil {
		return
	}
	a.uiRev = ui.NewSignal[uint64](0)
	a.clockRev = ui.NewSignal[uint64](0)
	a.videoSlots = ui.NewSignalFunc[[]videoSlot](nil, equalVideoSlots)
	a.dockHeightSig = ui.NewSignal[float32](a.dockHeight)
	a.dockUpSig = ui.NewSignal[bool](a.dockUp)
	a.navWidthSig = ui.NewSignal[float32](a.navWidth)
	a.navUpSig = ui.NewSignal[bool](a.navUp)
	a.addOpenSig = ui.NewSignal[bool](a.addOpen)
	a.renameOpenSig = ui.NewSignal[bool](a.renameOpen)
	a.errorOpenSig = ui.NewSignal[bool](a.errorOpen)
	a.importTextSig = ui.NewSignal[string](a.importText)
	a.renameTextSig = ui.NewSignal[string](a.renameText)
	a.seekTextSig = ui.NewSignal[string](a.seekText)
	a.reselectTextSig = ui.NewSignal[string](a.reselectText)
	a.addSiteTextSig = ui.NewSignal[string](a.addSiteText)
	a.dvrRetentionSig = ui.NewSignal[string]("")
	a.dvrMaxBytesSig = ui.NewSignal[string]("")
	a.dvrRecordingBytesSig = ui.NewSignal[string]("")
}

// syncSignals mirrors plain appState fields into their retained-mode signals.
func (a *appState) syncSignals() {
	if a.uiRev == nil {
		return
	}
	a.dockHeightSig.Set(a.dockHeight)
	a.dockUpSig.Set(a.dockUp)
	a.navWidthSig.Set(a.navWidth)
	a.navUpSig.Set(a.navUp)
	a.addOpenSig.Set(a.addOpen)
	a.renameOpenSig.Set(a.renameOpen)
	a.errorOpenSig.Set(a.errorOpen)
	a.syncVideoSlots()
}

// bumpClock wakes only clock/playhead text readouts without rebuilding UI controls.
func (a *appState) bumpClock() {
	if a.clockRev != nil {
		a.clockRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}
func (a *appState) itemBySourceID(id core.SourceID) *item {
	for _, it := range a.items {
		if it.source.ID == id {
			return it
		}
	}
	return nil
}

// mainDo runs fn on the drawing thread. onMain is the seam tests use, because a
// test has no window loop for mygoRunOnMain to reach.
func (a *appState) mainDo(fn func()) {
	if a.onMain != nil {
		a.onMain(fn)
		return
	}
	mygoRunOnMain(fn)
}

// invalidate asks for a frame after the state the window shows has changed. It
// runs on the drawing thread; requestFrame is the seam tests use because they
// have no window.
func (a *appState) invalidate() {
	if a.uiRev != nil && a.window != nil {
		a.syncSignals()
		a.uiRev.Update(func(v uint64) uint64 { return v + 1 })
	}
	if a.requestFrame != nil {
		a.requestFrame()
		return
	}
	if a.window != nil {
		a.window.Invalidate()
	}
}
