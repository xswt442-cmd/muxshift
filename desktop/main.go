// Command muxshift-desktop runs the native MuxShift client.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core/dvr"
	"github.com/xswt442-cmd/muxshift/desktop/internal/version"
	"github.com/xswt442-cmd/muxshift/desktop/internal/win"
	"github.com/xswt442-cmd/muxshift/internal/filelock"
)

func main() {
	win.AttachConsole()
	runtime := defaultRuntimeConfig()
	var media multiFlag
	flag.Var(&media, "media", "local file or http(s) address to play; may be repeated")
	replay := flag.String("replay", "", "play one joined recording as the only source, in a window labelled as a recording")
	shot := flag.String("shot", "", "write a PNG of the window here and quit")
	shotDelay := flag.Duration("shot-delay", 6*time.Second, "how long to let the first picture arrive before -shot")
	trace := flag.Bool("trace", false, "log every player's state twice a second")
	flag.StringVar(&runtime.wakeMode, "wake", runtime.wakeMode, "nudge a network player once for its first frame, or none to record what happens without it")
	flag.DurationVar(&runtime.handoverWait, "handover", runtime.handoverWait, "how long a reopened player may take to show a picture before the previous one is kept")
	settingsFile := flag.String("settings", "", "settings file to read and write; empty uses the per-user configuration directory")
	frameFlag := flag.String("frame", "", "place the window at x,y,width,height instead of restoring it (a check's starting point)")
	flag.StringVar(&dvrDir, "dvr-dir", dvrDir, "directory the replay buffer keeps its segments in")
	handoffPort := flag.Int("handoff-port", 8731, "loopback port the browser extension pairs with; the extension supports 8731 only")
	flag.DurationVar(&runtime.dvrRetention, "dvr-retention", runtime.dvrRetention, "how much history the replay buffer keeps")
	flag.Int64Var(&runtime.dvrMaxBytes, "dvr-max-bytes", runtime.dvrMaxBytes, "byte limit of the replay buffer; 0 keeps only the retention limit")
	flag.Int64Var(&runtime.dvrRecordingBytes, "dvr-recording-bytes", runtime.dvrRecordingBytes,
		"bytes of recordings one buffer may keep; 0 means no limit and may fill the disk")
	showVersion := flag.Bool("version", false, "print the build and exit")
	silent := flag.Bool("silent", false, "start with the master mute on, for checks that should not play sound")
	registerScenarioFlags(flag.CommandLine)
	flag.Parse()
	if *handoffPort != 8731 {
		log.Fatalf("handoff: the extension pairs with 127.0.0.1:8731; -handoff-port %d is not supported", *handoffPort)
	}
	if *showVersion {
		// Before every other check: asking a binary what it is must not need a
		// media address, a window, or a display.
		fmt.Println(version.BuildLine())
		return
	}
	// Before the first request: the streams a browser can open are the ones this
	// window can open, and on this kind of machine that includes the proxy.
	if proxy := win.ApplyProxy(); proxy != "" {
		log.Printf("proxy: using the Windows Internet Settings proxy %s", proxy)
	}
	if err := validateScenarioRun(&runtime); err != nil {
		log.Fatalf("muxshift-desktop: %v", err)
	}
	if *replay != "" {
		// A recording is played by a process of its own: this build cannot put a
		// recording on screen inside a session that already presents sources, but
		// it does play one as the only source. The mode is labelled so nobody
		// mistakes it for replay inside a running session.
		if len(media) > 0 {
			log.Fatal("muxshift-desktop: -replay cannot be combined with -media")
		}
		if _, err := os.Stat(*replay); err != nil {
			log.Fatalf("muxshift-desktop: %v", err)
		}
		media = append(media, *replay)
		replayMode = true
	}
	// No media is a real state: first run shows the empty stage with one way
	// in, instead of refusing to open a window.
	for _, uri := range media {
		if scenarioActive() && !isNetworkAddress(uri) {
			if _, err := os.Stat(uri); err != nil {
				log.Fatalf("muxshift-desktop: %v", err)
			}
		}
	}

	// Settings are read before the first source is opened, so a remembered level
	// and mute are in force from the first frame rather than applied on top of a
	// source that already spoke. A file that does not validate is reported and
	// the defaults stay in memory; the file is left alone so it can be read,
	// and a failed read never becomes a write.
	path := settingsPath(*settingsFile)
	loaded, note := loadSettings(path)
	sessionPath := sessionStorePath(path)
	if scenarioActive() {
		isolated, err := scenarioSessionPath()
		if err != nil {
			log.Fatalf("muxshift-desktop: %v", err)
		}
		sessionPath = isolated
	}
	var sessionLock *filelock.Lock
	var lockNote string
	if len(media) == 0 && sessionPath != "" {
		lock, err := lockSessionStore(sessionPath)
		switch {
		case err == nil:
			sessionLock = lock
			defer sessionLock.Close()
		case errors.Is(err, filelock.ErrLocked):
			lockNote = "another MuxShift window owns this session; session saving is disabled"
		default:
			lockNote = "could not lock the session file; session saving is disabled"
			log.Printf("session: lock failed: %v", err)
		}
	}
	// The command line wins when it names sources: those are what the run is
	// about. Without it the saved arrangement comes back, and one source that
	// cannot reopen keeps its error instead of stopping the start.
	var s *appState
	var err error
	var startupMedia []string
	storeNote := ""
	if len(media) > 0 {
		if !scenarioActive() {
			s, err = newAppStateWithSettings(nil, loaded, runtime)
			startupMedia = append([]string(nil), media...)
		} else {
			s, err = newAppStateWithSettings(media, loaded, runtime)
		}
	} else {
		snap, note := loadSessionStore(sessionPath)
		storeNote = note
		if storeNote != "" {
			log.Printf("session: %s", storeNote)
		}
		if !scenarioActive() {
			s, err = newAppStateFromStoreDeferred(loaded, snap, runtime)
		} else {
			s, err = newAppStateFromStore(loaded, snap, runtime)
		}
	}
	if err != nil {
		log.Fatalf("muxshift-desktop: %v", err)
	}
	s.settingsPath = path
	s.settingsTrusted = note == ""
	s.sessionPath = sessionPath
	// A temporary -media run is isolated from the saved arrangement. A session
	// file that failed to load is likewise protected until the user can recover
	// it; startup must never replace either with an empty/default snapshot.
	s.sessionWriteEnabled = sessionLock != nil && storeNote == ""
	if storeNote != "" {
		s.sessionErr = storeNote + "; saving is disabled to preserve the original session file"
	} else if lockNote != "" {
		s.sessionErr = lockNote
		log.Printf("session: %s", lockNote)
	}
	// A check that takes pictures should not take sound with it: the same master
	// mute the overlay offers is switched on before the first source is opened,
	// so nothing has to be turned down on the machine that runs it.
	if *silent {
		s.masterMute = true
		log.Printf("silent: master mute is on, sound stays off for this run")
	}
	if note != "" {
		log.Printf("settings: %s", note)
	}
	setStartPage := func(page string) {
		switch page {
		case "sources":
			s.navigateWorkspace(workspaceSources)
		case "diagnostics":
			s.navigateWorkspace(workspaceDiagnostics)
		case "settings":
			s.navigateToSettings("")
		}
	}
	setStartPage(loaded.StartPage)
	// The DVR cache root belongs to this process: a sweep collects only the
	// directories of runs that are gone, and the session opened right after keeps
	// this run's own cache distinguishable while it lives.
	s.dvrRoot = dvrDir
	if sweep, err := dvr.SweepSessions(s.dvrRoot); err != nil {
		log.Printf("dvr: sweep %s: %v", s.dvrRoot, err)
	} else {
		log.Printf("dvr: sweep %s: removed %d stale, %d live, %d kept",
			s.dvrRoot, len(sweep.Removed), len(sweep.Live), len(sweep.Kept))
		for _, kept := range sweep.Kept {
			log.Printf("dvr: kept %s: %s", kept.Path, kept.Reason)
		}
	}
	session, err := dvr.OpenSession(s.dvrRoot)
	if err != nil {
		log.Fatalf("muxshift-desktop: %v", err)
	}
	s.dvrSession = session
	log.Printf("dvr: session %s under %s", session.ID, s.dvrRoot)
	// P18.2: a buffer opened now gets the budget from "explicit flag > settings
	// file > built-in defaults". Which flags were actually typed matters, so it
	// is read from flag.Visit rather than by comparing values with the defaults:
	// "-dvr-max-bytes 0" is an explicit choice and must stay one.
	explicit := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	s.budgetFlags = explicit
	s.flagBudget = dvrBudget{
		RetentionSeconds: int(runtime.dvrRetention / time.Second),
		MaxBytes:         runtime.dvrMaxBytes,
		RecordingBytes:   runtime.dvrRecordingBytes,
	}
	if err := s.resolveBudget(); err != nil {
		log.Fatalf("muxshift-desktop: %v", err)
	}
	s.apply()
	log.Printf("settings: start page %q, file %s", loaded.StartPage, s.settingsPath)
	for i, it := range s.items {
		log.Printf("source %d: %s · video=%q audio=%q open=%v", i+1, shortURI(it.uri), it.video, it.audio, errorString(it.openErr))
	}
	log.Printf("scene %s: %s", s.scene, s.sceneLabel())
	// The shared event clock is wall time while the group plays and stands
	// still while it is paused; Core's Playhead owns that rule.
	go runEvery(s.closeDone, 200*time.Millisecond, func() {
		s.mainDo(func() {
			if !s.closed {
				if err := s.sync.tick(time.Now()); err != nil {
					log.Printf("sync clock: %v", err)
				}
				s.bumpClock()
			}
		})
	})
	if *trace {
		go runEvery(s.closeDone, 500*time.Millisecond, func() {
			s.mainDo(func() {
				if !s.closed {
					for i, it := range s.items {
						if it.player == nil {
							log.Printf("trace %d: no player", i+1)
							continue
						}
						p := it.player
						log.Printf("trace %d: ready=%v playing=%v muted=%v buffering=%v duration=%s position=%s err=%v",
							i+1, p.Ready(), p.Playing(), p.Muted(), p.Buffering(), p.Duration(), p.Position(), safeOpenError(p.Err()))
					}
				}
			})
		})
	}

	mountWebPanelIfEnabled(s)

	mygo.App.WhenReady(func() {
		title := "MuxShift"
		if replayMode {
			title = "MuxShift replay (recording)"
		}
		height := scenarioWindowHeight(600, len(media))
		window := mygo.NewWindow(mygo.WindowOptions{
			Title:   title,
			Width:   1180,
			Height:  height,
			Content: ui.View(s.view),
		})
		win.InstallWindowIcon(window)
		s.window = window
		s.sessionSaveMu.Lock()
		s.sessionSaveNotify = mygoRunOnMain
		s.sessionSaveMu.Unlock()
		// P5.3: the browser's only way in is a loopback socket this window
		// owns. It starts with the window and stops with it; a port already in
		// use is a visible reason, never a quiet move to another port.
		if handoff, err := startHandoff(s, *handoffPort); err != nil {
			s.handoffErr = err.Error()
			log.Printf("handoff: %v", err)
		} else {
			s.handoff = handoff
		}
		// A scripted run says what size it needs; a person's window comes back
		// the way they left it (P18.1). The restore check is the one scripted
		// run that has to see the restore itself. A frame given on the command
		// line is where a check starts, so the window goes there and the saved
		// frame is left alone.
		switch {
		case *frameFlag != "" && !scenarioActive():
			if frame, ok := parseFrame(*frameFlag); ok {
				window.SetBounds(frame)
				log.Printf("window: placed at %d,%d %dx%d from -frame", frame.X, frame.Y, frame.Width, frame.Height)
			} else {
				log.Printf("window: -frame %q is not x,y,width,height", *frameFlag)
			}
		case !scenarioActive() || scenarioName() == "workspace-restore":
			s.restoreWorkspace(window, mygo.Screen.Displays())
		}
		mountScenarioWebViewIfEnabled(s, window)
		replayDraining := false
		window.OnClose(func(event *mygo.CloseEvent) {
			if replayDraining {
				event.PreventDefault()
				return
			}
			if !s.closed {
				s.closed = true
				s.cancelRecording()
				s.stopControlsTimer()
				s.advanceStageGeneration()
				if s.importCancel != nil {
					s.importCancel()
					s.importCancel = nil
				}
				s.closeImportTicker()
				s.handoff.stop()
				if txn := s.seekInFlight(); txn != nil {
					// Replay preparation can still need the UI thread to
					// return a player it was opening. Keep that thread
					// available until the transaction gives its files back.
					event.PreventDefault()
					replayDraining = true
					go func() {
						s.shutdownReplayTxn()
						<-txn.done
						window.Update(func() {
							replayDraining = false
							window.Close()
						})
					}()
					return
				}
			}
			if s.closes != 0 {
				return
			}
			s.closes++
			log.Printf("focus: the window closed (%d time(s) so far)", s.closes)
			// The window is still the window here, so this is the last moment
			// its bounds can be read; a scripted run leaves the file alone.
			if !scenarioActive() {
				s.saveWorkspaceOnExit(window)
				// Save the arrangement last, while the session and the players
				// are still alive, so the next start comes back to it.
				s.saveSession()
			}
			if err := s.flushSessionSave(); err != nil {
				log.Printf("session: final save failed (%v)", err)
			}
		})
		window.OnClosed(s.release)
		if *shot != "" {
			time.AfterFunc(*shotDelay, func() {
				// The window and the players belong to the main thread: capturing and
				// closing from the timer's goroutine races a frame that is drawing.
				mygoRunOnMain(func() {
					capture(window, *shot)
					window.Close()
				})
			})
		}
		if scenarioActive() {
			startScenarioIfRequested(s, window)
		} else if len(startupMedia) > 0 {
			s.startCommandLineSources(startupMedia)
		} else {
			s.startStoredSourceRestores()
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	finishScenarioRun()
}

// multiFlag collects a flag given more than once, in order.
type multiFlag []string

// String is the addresses joined for printing.
func (m *multiFlag) String() string { return strings.Join(*m, ", ") }

// Set adds one address.
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}
