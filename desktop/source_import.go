package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core/hls"
)

// landImport ends an import on the drawing thread: it adds the source when the
// read worked, reports either outcome, and asks for a frame. The window shows
// the Sources page while the read runs, so without that frame it keeps showing
// "Reading…" and the old source count until something else happens to draw.
func (a *appState) landImport(token int, uri string, stream hls.Stream, mode importMode, live bool, probeErr error) {
	a.landImportPlan(token, importPlan{uri: uri, stream: stream, mode: mode, live: live}, probeErr)
}

func (a *appState) landImportPlan(token int, plan importPlan, probeErr error) {
	uri, stream, mode, live := plan.uri, plan.stream, plan.mode, plan.live
	if token != a.importToken {
		// Cancel already cleared the busy state and said so; this landing is
		// from the read it stopped and must not add anything.
		return
	}
	if a.closed {
		// The window is gone: its session and players were released, so there
		// is nothing left to import into and nothing to report to.
		a.closeImportTicker()
		a.importing = ""
		return
	}
	origin := a.pendingImportOrigin
	a.pendingImportOrigin = originAdded
	target := a.importScene
	a.importScene = ""
	if target == "" {
		target = a.scene
	}
	_, targetErr := a.session.Scene(target)
	targetAvailable := targetErr == nil
	it := &item{uri: uri, volume: a.settingsSourceVolume(), origin: origin, stageOnly: targetAvailable, playlistMaster: plan.master}
	var err error
	switch {
	case probeErr != nil:
		err = probeErr
	case mode == importProbed:
		err = a.attachStream(it, stream)
	case mode == importDirect:
		err = a.addDirect(it)
	default:
		err = a.addLocal(it)
	}
	if err == nil {
		// An imported address is a source somebody added, so it comes back
		// with its remembered sound, and changing that sound may be
		// remembered in turn.
		a.applySourceMemory(it)
		// The player opens at import, as it does for a source given on the
		// command line: the stage builds a video for every source with a
		// player, and a player created later, in the same pass that first
		// shows it, stayed unready in this build. Opening it here gives it
		// the frames that come before the user shows it.
		var player *ui.VideoPlayer
		// A completed read still registers its source against the stage where
		// the import began, but opening it after that stage was left would start
		// an invisible background player. The active-stage reconciler opens it
		// later if the user returns and the scene consumes it.
		if target == a.scene {
			player, err = a.openImportedPlayer(uri)
		}
		if err == nil {
			if player != nil {
				it.player = player
				it.generation++
				a.wakeNetworkPlayer(it.uri, rawPlayer(player), a.generationIs(it, it.generation))
			}
			a.items = append(a.items, it)
			if target == a.scene {
				a.setSelectedSource(it.source.ID)
			}
			// A source the user just imported is audible by default: route its
			// audio into the scene at its own level, exactly the way a source
			// given on the command line is routed at startup.
			if _, sceneErr := a.session.Scene(target); sceneErr == nil {
				a.materializeStageMembers(target)[a.stageSourceID(it)] = true
				if it.audio != "" {
					if _, err := a.session.SetSceneAudio(target, it.audio, it.volume, false); err != nil {
						a.lastErr = safeOpenError(err)
					}
				}
			}
			if origin == originCommandLine && targetAvailable {
				a.selectStartupPicture(target)
			}
			a.apply()
			a.saveSession()
			if live && it.player != nil {
				// A live stream arrives without a timeline to align against:
				// the picture is already moving, so the shared clock starts
				// with it. Without this the top bar called a running stream
				// "paused" and its event time stayed at zero.
				if _, grouped := a.existingGroup(); !grouped {
					a.sync.playhead.Play()
				}
				it.player.Play()
				a.invalidate()
			}
			a.closePendingWhenReady()
			// The open returned nil, but this engine reports a file it cannot
			// decode a moment later; the item is watched until it has shown a
			// frame or reported that it never will. A test without a window has
			// no loop for the watch to run on, so it only starts where the
			// window (or the test's own seam) can take a callback.
			if it.player != nil && (a.window != nil || a.onMain != nil) {
				go a.watchFirstOpen(it, it.generation, false)
			}
		} else {
			// The session accepted the source and its tracks before the player
			// was opened. An import that cannot be shown is not an import, so
			// the source goes back out; otherwise the window would count a
			// source nothing can play, and the next scene would pick it up.
			a.dropUnreachableSource(it)
		}
	}
	a.closeImportTicker()
	a.importing = ""
	a.importText = ""
	result := commandResult{Command: command{Kind: commandAdd, URI: uri}, At: time.Now()}
	if err != nil {
		it.openErr = safeOpenError(err)
		result.Err = safeOpenError(err)
		result.Message = fmt.Sprintf("could not import %s", shortURI(uri))
		a.lastErr = safeOpenError(err)
	} else {
		result.Message = fmt.Sprintf("imported %s as %s; it is selected, Show puts it on the stage", shortURI(uri), it.source.ID)
		if !targetAvailable {
			result.Message = fmt.Sprintf("imported %s as %s into the shared catalog; the starting stage was deleted", shortURI(uri), it.source.ID)
		} else if target != a.scene {
			stage, _ := a.session.Scene(target)
			if stage.Name != "" {
				result.Message = fmt.Sprintf("imported %s into stage %s; switch back to that stage to use it", shortURI(uri), stage.Name)
			} else {
				result.Message = fmt.Sprintf("imported %s into its starting stage; switch back to that stage to use it", shortURI(uri))
			}
		}
	}
	a.lastCommand = result
	if err != nil {
		a.importFailureURI = uri
		a.importFailureErr = safeOpenError(err)
	} else {
		a.importFailureURI = ""
		a.importFailureErr = nil
	}
	a.report(result)
	a.invalidate()
}

// tickImport keeps the window repainting while a read is in flight, so the
// elapsed seconds beside Reading… actually move. It runs off the drawing thread
// and asks for a frame on it, which is the only thread allowed to do that.
func (a *appState) tickImport(done chan struct{}) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			mygoRunOnMain(func() {
				if !a.closed {
					a.invalidate()
				}
			})
		}
	}
}

// closeImportTicker stops the repaint loop, if one is running. Safe to call
// when it never started; closing the same channel twice is not, so the field is
// cleared as it is closed.
func (a *appState) closeImportTicker() {
	if a.importDone != nil {
		close(a.importDone)
		a.importDone = nil
	}
	if a.importCancel != nil {
		a.importCancel()
		a.importCancel = nil
	}
}
